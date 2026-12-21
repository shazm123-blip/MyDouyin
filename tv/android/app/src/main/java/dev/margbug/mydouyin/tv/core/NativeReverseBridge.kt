package dev.margbug.mydouyin.tv.core

import android.content.Context
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.ProxyInfo
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener

/**
 * Pure-native Android TV reverse bridge (0 WebView):
 * - Publishes system HTTP proxy changes to `POST /api/v1/native/proxy`.
 * - Bridges local TVBox JAR spider calls (`/health`, `/spider/call`, `/spider/cancel`, `/spider/reset`)
 *   to `:tvbox_dex` [SpiderService] on demand, and automatically releases the separate process after
 *   [idleReclaimMs] away from TVBox.
 * - Rejects any `webview.*` method immediately without loading Chromium/WebView.
 */
class NativeReverseBridge(
    private val context: Context,
    private val client: CoreClient,
    private val scope: CoroutineScope,
    private val idleReclaimMs: Long = DEFAULT_SPIDER_IDLE_RECLAIM_MS,
    private val spiderFactory: () -> SpiderHandle = { RealSpiderHandle(SpiderConnection(context.applicationContext)) },
) {
    interface SpiderHandle {
        suspend fun handle(request: BridgeRequest): kotlinx.serialization.json.JsonElement
        fun close()
    }

    private class RealSpiderHandle(private val conn: SpiderConnection) : SpiderHandle {
        override suspend fun handle(request: BridgeRequest) = conn.handle(request)
        override fun close() = conn.close()
    }

    private val connectivity = context.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager
    @Volatile private var localT3Enabled = false
    @Volatile private var inTvboxMode = false
    @Volatile private var spider: SpiderHandle? = null
    private var idleReclaimJob: Job? = null

    val isLocalT3Enabled: Boolean get() = localT3Enabled
    val isSpiderProcessActive: Boolean get() = spider != null

    @Synchronized fun setLocalT3(enabled: Boolean) {
        localT3Enabled = enabled
        if (!enabled) {
            releaseSpiderLocked()
        }
    }

    /**
     * Tracks whether the user is currently in TVBox mode so `:tvbox_dex` is reclaimed
     * automatically after [idleReclaimMs] once the user switches to another platform.
     */
    @Synchronized fun notifyActiveMode(mode: Mode?) {
        val activeTvbox = mode == Mode.TVBOX
        inTvboxMode = activeTvbox
        if (activeTvbox) {
            idleReclaimJob?.cancel()
            idleReclaimJob = null
        } else if (spider != null) {
            scheduleIdleReclaimLocked()
        }
    }

    /** Immediately tears down `:tvbox_dex` (e.g. on backgrounding or memory trim). */
    @Synchronized fun releaseSpiderNow() {
        releaseSpiderLocked()
    }

    @Synchronized private fun ensureSpiderLocked(): SpiderHandle? {
        if (!localT3Enabled) return null
        val existing = spider
        if (existing != null) return existing
        return spiderFactory().also { spider = it }
    }

    @Synchronized private fun releaseSpiderLocked() {
        idleReclaimJob?.cancel()
        idleReclaimJob = null
        val old = spider
        spider = null
        old?.close()
    }

    @Synchronized private fun scheduleIdleReclaimLocked() {
        idleReclaimJob?.cancel()
        if (idleReclaimMs <= 0L) {
            releaseSpiderLocked()
            return
        }
        idleReclaimJob = scope.launch {
            delay(idleReclaimMs)
            synchronized(this@NativeReverseBridge) {
                if (isActive && !inTvboxMode) {
                    releaseSpiderLocked()
                }
            }
        }
    }

    @Volatile private var paused = false
    @Volatile internal var generation = 0L
        private set
    private val calls = Semaphore(6)
    // Leave capacity to cancel or reset even if every call is blocked.
    private val controls = Semaphore(2)
    private var lastProxy: String? = null
    private var bridgeJob: Job? = null
    @Volatile private var networkCallbackRegistered = false
    private val proxyCallback = object : ConnectivityManager.NetworkCallback() {
        override fun onLinkPropertiesChanged(network: Network, linkProperties: LinkProperties) {
            publishProxy(proxyUrl(linkProperties.httpProxy))
        }
        override fun onLost(network: Network) {
            publishProxy(currentProxy(context))
        }
    }

    internal val isBridgeRunning: Boolean get() = bridgeJob?.isActive == true
    internal val isNetworkCallbackRegistered: Boolean get() = networkCallbackRegistered

    fun start() = resume()

    @Synchronized fun resume() {
        paused = false
        publishProxy(currentProxy(context))
        val cm = connectivity
        if (!networkCallbackRegistered && cm != null) {
            if (runCatching { cm.registerDefaultNetworkCallback(proxyCallback) }.isSuccess) {
                networkCallbackRegistered = true
            }
        }
        if (bridgeJob?.isActive != true) {
            bridgeJob = scope.launch { runBridge() }
        }
    }

    /** Disconnects bridge WebSocket, unregisters NetworkCallback, and reclaims `:tvbox_dex` while keeping `localT3Enabled`. */
    @Synchronized fun pause() {
        paused = true
        generation++
        bridgeJob?.cancel()
        bridgeJob = null
        if (networkCallbackRegistered) {
            networkCallbackRegistered = false
            runCatching { connectivity?.unregisterNetworkCallback(proxyCallback) }
        }
        releaseSpiderLocked()
    }

    fun stop() {
        pause()
        setLocalT3(false)
    }

    private fun publishProxy(proxy: String) {
        if (proxy == lastProxy) return
        lastProxy = proxy
        scope.launch { runCatching { client.reportProxy(proxy) } }
    }

    private suspend fun runBridge() {
        var attempt = 0
        val parent = currentCoroutineContext()
        while (parent.isActive) {
            val token = synchronized(this) {
                if (paused || !parent.isActive) return
                ++generation
            }
            val connection = SupervisorJob(parent[Job])
            val frames = CoroutineScope(connection + Dispatchers.IO)
            val closed = CompletableDeferred<Unit>()
            fun retire() {
                synchronized(this) { if (generation == token) generation++ }
                connection.cancel()
                closed.complete(Unit)
            }
            val socket = client.bridgeSocket(object : WebSocketListener() {
                override fun onOpen(webSocket: WebSocket, response: Response) { attempt = 0 }
                override fun onMessage(webSocket: WebSocket, text: String) {
                    if (!connection.isActive || paused || token != generation) return
                    val request = decode(text)
                    val slots = if (request?.method in CONTROL_METHODS) controls else calls
                    if (!slots.tryAcquire()) {
                        webSocket.send(encode(BridgeResponse(request?.id.orEmpty(), error = "T3 busy")))
                        return
                    }
                    frames.launch {
                        val reply = answer(request, token)
                        if (isActive && token == generation) webSocket.send(reply)
                    }.invokeOnCompletion { slots.release() }
                }
                override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                    webSocket.close(1000, null)
                    retire()
                }
                override fun onClosed(webSocket: WebSocket, code: Int, reason: String) = retire()
                override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) = retire()
            })
            try {
                closed.await()
            } finally {
                retire()
                socket.cancel()
            }
            delay((1000L shl attempt++.coerceAtMost(4)).coerceAtMost(15_000L))
        }
    }

    /** Answers one bridge frame; WebView requests are always rejected in 0-WebView mode. */
    internal suspend fun handle(frame: String, token: Long? = null): String = answer(decode(frame), token)

    private fun decode(frame: String) =
        runCatching { CoreJson.decodeFromString(BridgeRequest.serializer(), frame) }.getOrNull()

    private fun encode(response: BridgeResponse) = CoreJson.encodeToString(BridgeResponse.serializer(), response)

    private suspend fun answer(frame: BridgeRequest?, token: Long?): String {
        val request = frame ?: return encode(BridgeResponse("", error = "bad request frame"))
        val response = when (request.method) {
            "/health", "/spider/call", "/spider/cancel", "/spider/reset" -> {
                val owner = currentCoroutineContext()
                val runtime = synchronized(this) {
                    if (paused || (token != null && token != generation) || !owner.isActive) null
                    else ensureSpiderLocked()?.also { if (!inTvboxMode) scheduleIdleReclaimLocked() }
                }
                if (runtime == null) {
                    BridgeResponse(request.id, error = "local T3 disabled")
                } else {
                    runCatching { BridgeResponse(request.id, runtime.handle(request)) }
                        .getOrElse {
                            if (it is CancellationException && !owner.isActive) throw it
                            BridgeResponse(request.id, error = "T3 service: ${it.javaClass.simpleName}")
                        }
                }
            }
            "webview.eval" -> BridgeResponse(request.id, error = "webview disabled (0 WebView mode)")
            else -> BridgeResponse(request.id, error = "unsupported method: ${request.method}")
        }
        return encode(response)
    }

    companion object {
        private val CONTROL_METHODS = setOf("/spider/cancel", "/spider/reset")
        const val DEFAULT_SPIDER_IDLE_RECLAIM_MS = 60_000L

        fun currentProxy(context: Context): String {
            val connectivity = context.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager
            return proxyUrl(connectivity?.defaultProxy)
        }

        fun proxyUrl(info: ProxyInfo?): String {
            val host = info?.host?.takeIf { it.isNotBlank() } ?: return ""
            return if (info.port > 0) "http://$host:${info.port}" else ""
        }
    }
}
