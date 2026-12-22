package dev.margbug.mydouyin.tv.core

import java.io.IOException
import java.io.PushbackInputStream
import java.net.Proxy
import java.util.concurrent.TimeUnit
import kotlin.coroutines.ContinuationInterceptor
import kotlin.coroutines.coroutineContext
import kotlin.coroutines.resumeWithException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.flow.channelFlow
import kotlinx.coroutines.flow.conflate
import kotlinx.coroutines.isActive
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlinx.serialization.ExperimentalSerializationApi
import kotlinx.serialization.KSerializer
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.decodeFromStream
import kotlinx.serialization.serializer
import okhttp3.Call
import okhttp3.Callback
import okhttp3.ConnectionPool
import okhttp3.Dispatcher
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener

/** A non-2xx reply from the core, carrying the contract's error body (§4). */
class CoreException(val status: Int, val detail: ErrorDetail) :
    IOException(detail.message.ifEmpty { "HTTP $status" })

private val coverDigest = Regex("[0-9a-f]{64}")
private val biliVideo = Regex("BV1[0-9a-zA-Z]{9}")
private val biliSeason = Regex("(ss|ep)[1-9][0-9]{0,18}")
private val youtubeVideo = Regex("[0-9a-zA-Z_-]{11}")

internal const val MAX_SUBTITLE_BYTES = 2L * 1024 * 1024

/** A fixed prefix of an append-only search. Readers never observe newly appended cards. */
internal class SearchSnapshot(private val cards: List<MediaCard>) : AbstractList<MediaCard>(), RandomAccess {
    override val size = cards.size
    override fun get(index: Int): MediaCard {
        if (index !in indices) throw IndexOutOfBoundsException()
        return cards[index]
    }
}

internal enum class PosterWarmResult { STORED, REFRESHING, QUOTA, FAILED }

/**
 * Typed client for the Go core's loopback API (routes verified by internal/core/contract_test.go).
 * Every `/api/v1` request carries `Authorization: Bearer <token>`.
 */
class CoreClient(
    val endpoint: CoreEndpoint,
    http: OkHttpClient = defaultHttp(),
    private val reconnectDelayMs: (attempt: Int) -> Long = { attempt -> (1000L shl attempt.coerceAtMost(4)).coerceAtMost(15_000L) },
) {
    private val api = requireNotNull(coreAddress(endpoint.apiBaseUrl)) { "内核地址必须是本机回环地址" }

    // Playback may follow custom-source redirects. Never put the Core token on this client.
    private val localHttp = http.newBuilder().proxy(Proxy.NO_PROXY).build()

    /**
     * OkHttp client that signs every request to the core's own host:port. It only talks to the core on
     * loopback, so it skips the system proxy (a Wi-Fi or VPN proxy cannot reach this device's 127.0.0.1).
     */
    val http: OkHttpClient = localHttp.newBuilder()
        .followRedirects(false)
        .addInterceptor { chain ->
            val req = chain.request()
            if (isCoreUrl(req.url) && req.header("Authorization") == null) {
                chain.proceed(req.newBuilder().header("Authorization", "Bearer ${endpoint.token}").build())
            } else {
                chain.proceed(req)
            }
        }
        .build()

    /** Shares connection pool with [http] while bounding quick LAN discovery requests to 10s. */
    private val discoverHttp: OkHttpClient = http.newBuilder()
        .readTimeout(10, TimeUnit.SECONDS)
        .callTimeout(12, TimeUnit.SECONDS)
        .build()

    /** Dedicated HTTP client for ExoPlayer media streaming so streams never contend with API or Coil. */
    private val mediaHttpLazy = lazy {
        val (maxReq, maxPerHost) = mediaHttpDispatcherLimits(is64BitRuntime())
        localHttp.newBuilder()
            .dispatcher(Dispatcher().apply {
                maxRequests = maxReq
                maxRequestsPerHost = maxPerHost
            })
            .connectionPool(ConnectionPool(8, 60, TimeUnit.SECONDS))
            .pingInterval(0, TimeUnit.MILLISECONDS)
            .build()
    }
    val mediaHttp: OkHttpClient by mediaHttpLazy

    /** Evicts idle loopback sockets held by API and media HTTP clients under memory pressure. */
    fun evictIdleConnections() {
        runCatching { localHttp.connectionPool.evictAll() }
        runCatching { http.connectionPool.evictAll() }
        if (mediaHttpLazy.isInitialized()) {
            runCatching { mediaHttp.connectionPool.evictAll() }
        }
    }

    /** Releases HTTP connection pools and dispatcher executors when this client is retired. */
    fun close() {
        evictIdleConnections()
        runCatching { http.dispatcher.cancelAll() }
        runCatching { http.dispatcher.executorService.shutdown() }
        runCatching { localHttp.dispatcher.cancelAll() }
        runCatching { localHttp.dispatcher.executorService.shutdown() }
        if (mediaHttpLazy.isInitialized()) {
            runCatching { mediaHttp.dispatcher.cancelAll() }
            runCatching { mediaHttp.dispatcher.executorService.shutdown() }
        }
    }

    fun isCoreUrl(url: HttpUrl): Boolean = url.scheme == api.scheme && url.host == api.host &&
        url.port == api.port && url.username.isEmpty() && url.password.isEmpty()

    /** URL of the core's image proxy for a remote cover (handles Referer, overseas proxy and HEIC). */
    fun imageUrl(url: String, source: Mode): String {
        val parsed = url.toHttpUrlOrNullSafe() ?: return url
        if (isCoreUrl(parsed)) return url
        // Rebind stale loopback /api/v1/image URLs (e.g. from persisted history or
        // after core restart on a new port) instead of double-wrapping them into ?url=.
        if ((parsed.host == "127.0.0.1" || parsed.host == "localhost" || parsed.host == "::1") &&
            parsed.encodedPath == "/api/v1/image"
        ) {
            return parsed.newBuilder()
                .scheme(api.scheme)
                .host(api.host)
                .port(api.port)
                .removeAllQueryParameters("token")
                .build()
                .toString()
        }
        return v1("image").addQueryParameter("url", url).addQueryParameter("source", source.id).build().toString()
    }

    // Only visible cards use this path. Warmups keep imageUrl's local-only
    // binding, even when the same row is carried over into a refreshed page.
    internal fun displayCoverUrl(card: MediaCard): String {
        if (card.cover.isBlank()) return ""
        val source = card.source
        val id = card.id
        val native = card.cover.startsWith("cached-cover:")
        val raw = if (native) card.cover else imageUrl(card.cover, source)
        if (card.isLive || (!native && "preview=1" !in raw)) return raw

        val video = when (source) {
            Mode.BILI -> biliVideo.matches(id)
            Mode.YOUTUBE -> youtubeVideo.matches(id)
            else -> false
        }
        val poster = source == Mode.HONGGUO && id.toULongOrNull() != null
        val target = v1("image").addQueryParameter("source", source.id).addQueryParameter("cover", id)
        if (native) {
            val key = raw.removePrefix("cached-cover:")
            val catalog = when (source) {
                Mode.BILI -> biliSeason.matches(id)
                Mode.RENREN -> id.toULongOrNull() != null
                Mode.DONGPIAN -> id.isNotBlank() && id.length <= 128 && "://" !in id
                else -> false
            }
            if (!coverDigest.matches(key) || !(video || poster || catalog)) return raw
            // Keep Coil's original disk key and let the provider resolve a miss.
            return target.addQueryParameter("ck", key).addQueryParameter("repair", "1").build().toString()
        }

        val url = raw.toHttpUrlOrNullSafe() ?: return raw
        val key = url.queryParameter("ck") ?: return raw
        if (!isCoreUrl(url) || url.encodedPath != "/api/v1/image" || !coverDigest.matches(key) ||
            url.queryParameter("cache") != "thumb-v1" || url.queryParameter("preview") != "1" ||
            url.queryParameterValues("source").any { it != source.id } ||
            url.queryParameterValues("cover").any { it != id }) return raw
        target.addQueryParameter("cache", "thumb-v1").addQueryParameter("ck", key)
        when {
            video -> target.addQueryParameter("preview", "1").addQueryParameter("repair", "1")
            poster && url.queryParameter("source") == source.id && url.queryParameter("cover") == id ->
                url.queryParameter("legacy")?.takeIf(coverDigest::matches)?.let { target.addQueryParameter("legacy", it) }
            else -> return raw
        }
        return target.build().toString()
    }

    // An explicit warm request commits only missing bytes in the shared
    // store. Never ask Coil to decode or persist the entire directory.
    internal suspend fun warmDramaPoster(card: MediaCard): PosterWarmResult {
        val url = card.cover.toHttpUrlOrNullSafe() ?: return PosterWarmResult.FAILED
        if (!isCoreUrl(url) || url.encodedPath != "/api/v1/image" || card.source != Mode.HONGGUO ||
            url.queryParameter("source") != card.source.id || url.queryParameter("cover") != card.id ||
            url.queryParameter("cache") != "thumb-v1" || card.isLive) return PosterWarmResult.FAILED
        return warmReceipt(url.newBuilder().removeAllQueryParameters("preview").removeAllQueryParameters("url"))
    }

    // Only public Bili/YouTube variants are eligible. The core validates the
    // upstream URL against the digest. Never turn a preview into a fetch.
    internal suspend fun warmVideoThumbnail(card: MediaCard): PosterWarmResult {
        val url = card.cover.toHttpUrlOrNullSafe() ?: return PosterWarmResult.FAILED
        val key = url.queryParameter("ck").orEmpty()
        if (!isCoreUrl(url) || url.encodedPath != "/api/v1/image" || card.isLive ||
            (card.source != Mode.BILI && card.source != Mode.YOUTUBE) ||
            url.queryParameter("source") != card.source.id || url.queryParameter("cover") != card.id ||
            url.queryParameter("cache") != "thumb-v1" || url.queryParameter("url").isNullOrEmpty() ||
            "preview" in url.queryParameterNames || "repair" in url.queryParameterNames ||
            !coverDigest.matches(key)) return PosterWarmResult.FAILED
        return warmReceipt(url.newBuilder())
    }

    private suspend fun warmReceipt(builder: HttpUrl.Builder): PosterWarmResult {
        val target = builder.setQueryParameter("prefetch", "1").setQueryParameter("warm", "1").build()
        return withContext(Dispatchers.IO) {
            http.newCall(Request.Builder().url(target).build()).await().use { response ->
                val body = response.peekBody(16).string()
                when {
                    response.code == 200 && body == "ok" -> PosterWarmResult.STORED
                    response.code == 202 && body == "refreshing" -> PosterWarmResult.REFRESHING
                    response.code == 429 && body == "quota" -> PosterWarmResult.QUOTA
                    else -> PosterWarmResult.FAILED
                }
            }
        }
    }

    // --- modes & browsing ---

    suspend fun health(): Health = get(v1("health"))

    suspend fun uploadDiagnosticsSnapshot(snapshot: DiagnosticsSnapshot) {
        post<DiagnosticsSnapshot, Unit>(v1("diagnostics", "snapshot"), snapshot)
    }

    suspend fun modes(): List<ModeInfo> = get<ModesResponse>(v1("modes")).modes
    suspend fun channels(mode: Mode): List<ChannelTab> = get<ChannelsResponse>(v1("modes", mode.id, "channels")).channels

    internal suspend fun warmPlan(preferred: String?, light: Boolean, stage: String = "", mode: Mode? = null): List<CatalogJob> =
        get(v1("catalog", "warmup").addQueryParameter("preferred", preferred.orEmpty())
            .addQueryParameter("light", if (light) "1" else "0").addQueryParameter("stage", stage).addQueryParameter("mode", mode?.id.orEmpty()))

    suspend fun feed(mode: Mode, channel: String, cursor: String = "", filter: Map<String, String> = emptyMap(), batch: String? = null, refresh: Boolean = false, resume: Boolean = false, prefetch: Boolean = false): FeedPage =
        get(
            v1("modes", mode.id, "feed")
                .addQueryParameter("channel", channel)
                .addQueryParameter("cursor", cursor)
                .addQueryParameter("filter", encodeFilter(filter))
                .apply {
                    addQueryParameter("cache", if (refresh) "refresh" else if (resume) "resume" else "prefer")
                    if (prefetch) addQueryParameter("prefetch", "1")
                    if (cursor.isEmpty()) addQueryParameter("preview", "save")
                    if (batch != null) addQueryParameter("batch", batch)
                },
        )

    /** Display snapshots can repair missing posters. Warmup readers are strictly local. */
    suspend fun feedPreview(mode: Mode, channel: String, filter: Map<String, String> = emptyMap(), prefetch: Boolean = false): FeedPage =
        get(v1("modes", mode.id, "feed").addQueryParameter("channel", channel)
            .addQueryParameter("filter", encodeFilter(filter)).addQueryParameter("preview", "read")
            .apply {
                if (prefetch) addQueryParameter("prefetch", "1") else addQueryParameter("cache", "display")
            })

    suspend fun detail(card: MediaCard): Detail =
        get(
            v1("modes", card.source.id, "detail")
                .addQueryParameter("cache", "prefer")
                .addQueryParameter("id", card.id)
                .addQueryParameter("siteKey", card.extra["siteKey"]?.let { (it as? kotlinx.serialization.json.JsonPrimitive)?.content } ?: "")
                .addQueryParameter("extra", if (card.extra.isEmpty()) "" else card.extra.toString()),
        )

    suspend fun comments(mode: Mode, id: String, cursor: String = ""): CommentPage =
        get(v1("modes", mode.id, "comments").addQueryParameter("id", id).addQueryParameter("cursor", cursor))

    /** One page of second-level replies under [replyId]; items carry replyTo when they answer a sub-reply. */
    suspend fun commentReplies(mode: Mode, id: String, replyId: String, cursor: String = ""): CommentPage =
        get(
            v1("modes", mode.id, "comments").addQueryParameter("id", id)
                .addQueryParameter("replyId", replyId).addQueryParameter("cursor", cursor),
        )

    // --- search ---

    suspend fun search(query: String, mode: Mode?, cursor: String = "", prefetch: Boolean = false): SearchResponse =
        get(
            v1("search").addQueryParameter("q", query)
                .addQueryParameter("mode", mode?.id ?: "all")
                .addQueryParameter("cursor", cursor)
                .apply { if (prefetch) addQueryParameter("prefetch", "1") },
        )

    suspend fun globalSearchPart(query: String, mode: Mode, first: Boolean): SearchResponse =
        get(v1("search").addQueryParameter("q", query)
            .addQueryParameter("mode", mode.id)
            .addQueryParameter("aggregate", if (first) "first" else "part"))

    /** Each update is a complete snapshot. Conflation may skip frames, never sites. */
    fun tvBoxSearch(query: String, first: Boolean? = null): Flow<SearchResponse> = callbackFlow<SearchResponse> {
        val url = v1("search").addQueryParameter("q", query).addQueryParameter("mode", Mode.TVBOX.id)
            .addQueryParameter("stream", "1")
        if (first != null) url.addQueryParameter("aggregate", if (first) "first" else "part")
        val call = http.newCall(Request.Builder().url(url.build()).build())
        call.enqueue(object : Callback {
            override fun onFailure(call: Call, e: IOException) { close(e) }

            override fun onResponse(call: Call, response: Response) {
                try {
                    response.use {
                        if (!it.isSuccessful) throw IOException("HTTP ${it.code}")
                        val body = it.body ?: throw IOException("未收到搜索结果")
                        if (it.header("Content-Type")?.startsWith("application/x-ndjson") != true) {
                            trySend(decode(SearchResponse.serializer(), body.string()))
                        } else {
                            val input = body.source()
                            val items = java.util.Collections.synchronizedList(ArrayList<MediaCard>())
                            var complete = false
                            while (isActive) {
                                val line = input.readUtf8Line() ?: break
                                val next = decode(SearchResponse.serializer(), line).sections.single()
                                items.addAll(next.items)
                                complete = next.items.isEmpty()
                                trySend(SearchResponse(listOf(next.copy(items = SearchSnapshot(items)))))
                            }
                            if (!complete && isActive) throw IOException("搜索连接中断")
                        }
                    }
                    close()
                } catch (e: Exception) {
                    close(e)
                }
            }
        })
        awaitClose { call.cancel() }
    }.conflate()

    suspend fun suggest(query: String, mode: Mode): SuggestResponse =
        get(v1("search", "suggest").addQueryParameter("q", query).addQueryParameter("mode", mode.id))

    /** Deletes one recent query, or all of them when [query] is empty. */
    suspend fun deleteRecent(query: String = "") {
        send<Unit>("DELETE", v1("search", "recent").addQueryParameter("q", query))
    }

    // --- playback ---

    suspend fun play(request: PlayRequest): PlaySession = post(v1("play"), request)
    suspend fun closePlay(sessionId: String) {
        if (sessionId.isBlank()) return
        send<Unit>("DELETE", v1("play", sessionId))
    }
    suspend fun reportProgress(report: ProgressReport) { post<ProgressReport, Unit>(v1("play", "progress"), report) }
    suspend fun interact(request: InteractRequest): PlayActions = post(v1("play", "interact"), request)

    /** Fetches one danmaku segment; [endpoint] is the session's relative or absolute endpoint. */
    suspend fun danmaku(endpoint: String, segment: Int): List<DanmakuItem> {
        val url = resolve(endpoint).newBuilder().setQueryParameter("seg", segment.toString())
        return get<DanmakuPage>(url).items
    }

    suspend fun subtitleText(url: String): String = suspendCancellableCoroutine { continuation ->
        val target = resolve(url)
        val transport = if (isCoreUrl(target)) http else localHttp
        val call = transport.newCall(Request.Builder().url(target).build())
        // Keep cancellation attached until the body finishes, including chunked and gzip replies.
        continuation.invokeOnCancellation { call.cancel() }
        call.enqueue(object : Callback {
            override fun onFailure(call: Call, e: IOException) = continuation.resumeWithException(e)
            override fun onResponse(call: Call, response: Response) {
                continuation.resumeWith(runCatching {
                    response.use {
                        if (!it.isSuccessful) throw IOException("HTTP ${it.code}")
                        val body = checkNotNull(it.body)
                        if (body.contentLength() > MAX_SUBTITLE_BYTES || body.source().request(MAX_SUBTITLE_BYTES + 1)) {
                            throw IOException("字幕文件过大")
                        }
                        body.string()
                    }
                })
            }
        })
    }

    /** Opens a live danmaku stream; the caller closes the returned socket. */
    fun danmakuSocket(wsEndpoint: String, listener: WebSocketListener): WebSocket =
        http.newWebSocket(Request.Builder().url(resolve(wsEndpoint)).build(), listener)

    // --- hub history ---

    suspend fun history(limit: Int = 60): List<MediaCard> =
        get<HistoryResponse>(v1("hub", "history").addQueryParameter("limit", limit.toString())).items

    suspend fun deleteHistory(source: Mode, id: String) {
        send<Unit>("DELETE", v1("hub", "history").addQueryParameter("source", source.id).addQueryParameter("id", id))
    }

    // --- MyTV sources, disks, live ---

    suspend fun tvboxSources(): TvboxSources = get(v1("tvbox", "sources"))
    suspend fun addSource(request: AddSourceRequest): AddSourceResult = post(v1("tvbox", "sources"), request)
    suspend fun deleteSource(id: String, kind: String) {
        send<Unit>("DELETE", v1("tvbox", "sources", id).addQueryParameter("kind", kind))
    }
    suspend fun activateSource(id: String) { post<Map<String, String>, Unit>(v1("tvbox", "sources", id, "activate"), emptyMap()) }
    suspend fun diskList(sourceId: String, path: String): List<DiskEntry> =
        get<DiskListing>(v1("tvbox", "disk", "list").addQueryParameter("sourceId", sourceId).addQueryParameter("path", path)).entries
    suspend fun liveGroups(): List<LiveGroup> = get<LiveGroups>(v1("tvbox", "live", "groups")).groups

    // --- Hongguo ---

    suspend fun deleteHongguoReservation(itemId: String, seriesId: String, online: Boolean) {
        send<Unit>(
            "DELETE",
            v1("hongguo", "reservations")
                .addQueryParameter("itemId", itemId)
                .addQueryParameter("seriesId", seriesId)
                .addQueryParameter("online", online.toString()),
        )
    }

    suspend fun syncHongguo() { post<Map<String, String>, Unit>(v1("hongguo", "sync"), emptyMap()) }

    // --- accounts ---

    suspend fun authStatus(): AuthStatus = get(v1("auth", "status"))
    suspend fun qrStart(mode: Mode): QrStart = post(v1("auth", mode.id, "qr", "start"), emptyMap<String, String>())
    suspend fun qrPoll(mode: Mode, sessionId: String): QrPoll =
        get(v1("auth", mode.id, "qr", "poll").addQueryParameter("sessionId", sessionId))

    suspend fun smsSend(mode: Mode, mobile: String): SmsSendResponse =
        post(v1("auth", mode.id, "sms", "send"), SmsSendRequest(mobile))

    suspend fun smsVerify(mode: Mode, code: String): SmsVerifyResponse =
        post(v1("auth", mode.id, "sms", "verify"), SmsVerifyRequest(code))

    suspend fun logout(mode: Mode) { post<Map<String, String>, Unit>(v1("auth", mode.id, "logout"), emptyMap()) }

    suspend fun accounts(mode: Mode): List<SavedAccount> = get<AccountsResponse>(v1("auth", mode.id, "accounts")).accounts
    suspend fun switchAccount(mode: Mode, id: String): List<SavedAccount> =
        post<Map<String, String>, AccountsResponse>(v1("auth", mode.id, "accounts", id, "switch"), emptyMap()).accounts
    suspend fun removeAccount(mode: Mode, id: String): List<SavedAccount> =
        send<AccountsResponse>("DELETE", v1("auth", mode.id, "accounts", id)).accounts

    // --- settings & native ---

    @Serializable
    private data class CacheUsage(val usedBytes: Long)

    suspend fun cacheUsageBytes(): Long = get<CacheUsage>(v1("cache", "usage")).usedBytes
    suspend fun clearCache(scope: String = "all"): Long =
        send<CacheUsage>("DELETE", v1("cache").addQueryParameter("scope", scope)).usedBytes
    suspend fun settings(): TvSettings = get(v1("settings"))
    suspend fun saveSettings(settings: TvSettings): TvSettings = sendWithBody("PUT", v1("settings"), settings)
    suspend fun reportProxy(proxyUrl: String) { post<ProxyUpdate, Unit>(v1("native", "proxy"), ProxyUpdate(proxyUrl)) }

    // --- companion ---

    suspend fun discoverCompanions(): List<CompanionPeer> =
        executeAndDecode("GET", v1("companion", "discover").build(), serializer<CompanionPeers>(), discoverHttp) { null }.peers
    suspend fun pair(request: PairRequest): PairResult = post(v1("companion", "pair"), request)
    suspend fun companionStatus(): CompanionStatus = get(v1("companion", "status"))
    suspend fun companionSync() { post<Map<String, String>, Unit>(v1("companion", "sync"), emptyMap()) }
    suspend fun unpair() { send<Unit>("DELETE", v1("companion", "pair")) }
    suspend fun activateCompanion(peerId: String): ActivateCompanionResult =
        post(v1("companion", "activate"), ActivateCompanionRequest(peerId))
    suspend fun removeSavedCompanion(peerId: String) {
        send<Unit>("DELETE", v1("companion", "saved", peerId))
    }

    // --- WebDAV logins (#779) ---

    suspend fun webdav(): WebDavView = get(v1("webdav"))
    suspend fun saveWebDav(patch: WebDavPatch): WebDavView = sendWithBody("PUT", v1("webdav"), patch)
    suspend fun webdavTest() { post<Map<String, String>, Unit>(v1("webdav", "test"), emptyMap()) }
    suspend fun webdavUpload(): WebDavResult = post(v1("webdav", "upload"), emptyMap<String, String>())
    suspend fun webdavRestore(): WebDavResult = post(v1("webdav", "restore"), emptyMap<String, String>())

    // --- events ---

    /**
     * `WS /api/v1/events` as a cold flow that reconnects with backoff until collection stops.
     * [onConnected] fires on every (re)connect so callers can refetch state they may have missed.
     */
    fun events(onConnected: () -> Unit = {}): Flow<CoreEvent> = channelFlow {
        var attempt = 0
        while (isActive) {
            val closed = CompletableDeferred<Unit>()
            val socket = http.newWebSocket(
                Request.Builder().url(v1("events").build()).build(),
                object : WebSocketListener() {
                    override fun onOpen(webSocket: WebSocket, response: Response) {
                        attempt = 0
                        onConnected()
                    }
                    override fun onMessage(webSocket: WebSocket, text: String) {
                        trySend(CoreEvent.parse(text))
                    }
                    override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                        webSocket.close(1000, null)
                        closed.complete(Unit)
                    }
                    override fun onClosed(webSocket: WebSocket, code: Int, reason: String) { closed.complete(Unit) }
                    override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) { closed.complete(Unit) }
                },
            )
            try {
                closed.await()
            } finally {
                socket.cancel()
            }
            delay(reconnectDelayMs(attempt++))
        }
    }

    /** Opens `WS /api/v1/native/bridge`. */
    fun bridgeSocket(listener: WebSocketListener): WebSocket =
        http.newWebSocket(Request.Builder().url(v1("native", "bridge").build()).build(), listener)

    // --- plumbing ---

    private fun v1(vararg segments: String): HttpUrl.Builder =
        api.newBuilder().addPathSegments("api/v1").apply { segments.forEach { addPathSegment(it) } }

    private fun resolve(pathOrUrl: String): HttpUrl =
        api.resolve(pathOrUrl) ?: throw IOException("bad core url")

    private suspend inline fun <reified T> get(url: HttpUrl.Builder): T = send("GET", url)

    private suspend inline fun <reified B, reified T> post(url: HttpUrl.Builder, body: B): T =
        sendWithBody("POST", url, body)

    private suspend inline fun <reified B, reified T> sendWithBody(method: String, url: HttpUrl.Builder, body: B): T =
        executeAndDecode(method, url.build(), serializer(), http) { json(body) }

    private suspend inline fun <reified T> send(method: String, url: HttpUrl.Builder, body: RequestBody? = null): T =
        executeAndDecode(method, url.build(), serializer(), http) { body }

    private inline fun <reified B> json(body: B): RequestBody =
        CoreJson.encodeToString(serializer<B>(), body).toRequestBody(JSON)

    private fun <T> decode(serializer: KSerializer<T>, body: String): T {
        @Suppress("UNCHECKED_CAST")
        if (serializer.descriptor.serialName == "kotlin.Unit") return Unit as T
        return CoreJson.decodeFromString(serializer, body.ifBlank { "{}" })
    }

    private suspend fun <T> executeAndDecode(
        method: String,
        url: HttpUrl,
        responseSerializer: KSerializer<T>,
        transport: OkHttpClient = http,
        buildBody: () -> RequestBody? = { null },
    ): T {
        if (coroutineContext[ContinuationInterceptor] == Dispatchers.IO) {
            return executeAndDecodeOnIO(method, url, responseSerializer, transport, buildBody)
        }
        return withContext(Dispatchers.IO) {
            executeAndDecodeOnIO(method, url, responseSerializer, transport, buildBody)
        }
    }

    @OptIn(ExperimentalSerializationApi::class)
    private suspend fun <T> executeAndDecodeOnIO(
        method: String,
        url: HttpUrl,
        responseSerializer: KSerializer<T>,
        transport: OkHttpClient,
        buildBody: () -> RequestBody?,
    ): T {
        val body = buildBody()
        val request = Request.Builder().url(url).method(method, body ?: if (method == "GET") null else EMPTY).build()
        return transport.newCall(request).await().use { response ->
            if (!response.isSuccessful) {
                val text = runCatching { response.peekBody(4096).string() }.getOrDefault("")
                val detail = runCatching { CoreJson.decodeFromString(ErrorBody.serializer(), text).error }
                    .getOrDefault(ErrorDetail())
                throw CoreException(response.code, detail.takeIf { it.message.isNotEmpty() } ?: detail.copy(message = "HTTP ${response.code}"))
            }
            @Suppress("UNCHECKED_CAST")
            if (responseSerializer.descriptor.serialName == "kotlin.Unit") return@use Unit as T
            val respBody = response.body
            if (respBody == null || respBody.contentLength() == 0L) {
                return@use CoreJson.decodeFromString(responseSerializer, "{}")
            }
            // Stream-decode directly from UTF-8 bytes to avoid 2x-3x UTF-16 String heap spikes on 32-bit TVs.
            val stream = PushbackInputStream(respBody.byteStream(), 1)
            val first = stream.read()
            if (first == -1) {
                CoreJson.decodeFromString(responseSerializer, "{}")
            } else {
                stream.unread(first)
                CoreJson.decodeFromStream(responseSerializer, stream)
            }
        }
    }

    private suspend fun execute(method: String, url: HttpUrl, body: RequestBody?, transport: OkHttpClient = http): String {
        val request = Request.Builder().url(url).method(method, body ?: if (method == "GET") null else EMPTY).build()
        return withContext(Dispatchers.IO) {
            transport.newCall(request).await().use { response ->
                val text = response.body?.string().orEmpty()
                if (!response.isSuccessful) {
                    val detail = runCatching { CoreJson.decodeFromString(ErrorBody.serializer(), text).error }
                        .getOrDefault(ErrorDetail())
                    throw CoreException(response.code, detail.takeIf { it.message.isNotEmpty() } ?: detail.copy(message = "HTTP ${response.code}"))
                }
                text
            }
        }
    }

    companion object {
        private val JSON = "application/json; charset=utf-8".toMediaType()
        private val EMPTY = ByteArray(0).toRequestBody(null)

        fun defaultHttp(is64Bit: Boolean = is64BitRuntime()): OkHttpClient {
            val (maxReq, maxPerHost) = defaultHttpDispatcherLimits(is64Bit)
            return OkHttpClient.Builder()
                .dispatcher(Dispatcher().apply {
                    maxRequests = maxReq
                    maxRequestsPerHost = maxPerHost
                })
                .connectionPool(ConnectionPool(if (is64Bit) 16 else 8, 60, TimeUnit.SECONDS))
                .connectTimeout(5, TimeUnit.SECONDS)
                .readTimeout(90, TimeUnit.SECONDS)
                .pingInterval(0, TimeUnit.MILLISECONDS)
                .build()
        }

        internal fun defaultHttpDispatcherLimits(is64Bit: Boolean): Pair<Int, Int> =
            if (is64Bit) 64 to 32 else 24 to 12

        internal fun mediaHttpDispatcherLimits(is64Bit: Boolean): Pair<Int, Int> =
            if (is64Bit) 32 to 16 else 16 to 8

        private fun is64BitRuntime(): Boolean =
            runCatching { android.os.Process.is64Bit() }.getOrDefault(true)

        /** `filter` is one URL-encoded `k=v&...` string (contract §6). */
        fun encodeFilter(filter: Map<String, String>): String =
            filter.filterValues { it.isNotEmpty() }.entries.joinToString("&") { (k, v) ->
                "${java.net.URLEncoder.encode(k, "UTF-8")}=${java.net.URLEncoder.encode(v, "UTF-8")}"
            }
    }
}

internal fun coreAddress(raw: String): HttpUrl? = raw.trimEnd('/').toHttpUrlOrNullSafe()?.takeIf {
    it.host in setOf("localhost", "127.0.0.1", "::1") && it.username.isEmpty() && it.password.isEmpty() &&
        it.query == null && it.fragment == null
}

private fun String.toHttpUrlOrNullSafe(): HttpUrl? = runCatching { toHttpUrl() }.getOrNull()

private suspend fun Call.await(): Response = suspendCancellableCoroutine { cont ->
    enqueue(object : Callback {
        override fun onResponse(call: Call, response: Response) { cont.resume(response) { _, _, _ -> response.close() } }
        override fun onFailure(call: Call, e: IOException) { cont.resumeWithException(e) }
    })
    cont.invokeOnCancellation { runCatching { cancel() } }
}
