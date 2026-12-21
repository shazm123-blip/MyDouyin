package dev.margbug.mydouyin.tv.ui

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.net.Network
import android.os.Build
import androidx.core.content.ContextCompat
import coil3.decode.BlackholeDecoder
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.os.PowerManager
import androidx.compose.runtime.snapshotFlow
import coil3.ImageLoader
import coil3.request.ImageRequest
import coil3.request.SuccessResult
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PosterWarmResult
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.filterNotNull
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import java.util.concurrent.atomic.AtomicInteger
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull

// A blocked lane observes Compose state without a timer. When only the
// interaction grace period remains, sleep to its deadline and recheck it.
internal suspend fun awaitCatalogIdle(now: () -> Long, deadline: () -> Long?) {
    while (true) {
        val until = deadline() ?: snapshotFlow(deadline).filterNotNull().first()
        val remaining = until - now()
        if (remaining <= 0) return
        delay(remaining)
    }
}

internal enum class WarmNetwork { OFF, LIGHT, FULL }

internal fun Context.warmNetwork(): WarmNetwork {
    val cm = getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager ?: return WarmNetwork.OFF
    val power = getSystemService(Context.POWER_SERVICE) as? PowerManager ?: return WarmNetwork.OFF
    val net = cm.getNetworkCapabilities(cm.activeNetwork) ?: return WarmNetwork.OFF
    if (power.isPowerSaveMode || !net.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)) return WarmNetwork.OFF
    if (net.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED) &&
        (net.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) || net.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET))
    ) return WarmNetwork.FULL
    if (android.os.Build.VERSION.SDK_INT >= 24 && cm.restrictBackgroundStatus == ConnectivityManager.RESTRICT_BACKGROUND_STATUS_ENABLED) {
        return WarmNetwork.OFF
    }
    return WarmNetwork.LIGHT
}

/** One snapshot per connectivity or power change, shared by all cover lanes. */
internal class WarmNetworkMonitor(private val app: Context) {
    private val cm by lazy { app.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager }
    @Volatile var state = WarmNetwork.OFF
        private set
    private var active = false
    private val changes = object : ConnectivityManager.NetworkCallback() {
        override fun onCapabilitiesChanged(network: Network, caps: NetworkCapabilities) = refresh()
        override fun onLost(network: Network) = refresh()
    }
    private val power = object : BroadcastReceiver() {
        override fun onReceive(context: Context, intent: Intent) = refresh()
    }

    @Synchronized private fun refresh() {
        if (active) state = runCatching { app.warmNetwork() }.getOrDefault(WarmNetwork.OFF)
    }

    @Synchronized fun start() {
        if (active) return
        active = true
        runCatching {
            if (Build.VERSION.SDK_INT >= 24) cm?.registerDefaultNetworkCallback(changes)
            else cm?.registerNetworkCallback(android.net.NetworkRequest.Builder().build(), changes)
        }
        runCatching {
            val filter = IntentFilter(PowerManager.ACTION_POWER_SAVE_MODE_CHANGED)
            if (Build.VERSION.SDK_INT >= 24) filter.addAction(ConnectivityManager.ACTION_RESTRICT_BACKGROUND_CHANGED)
            ContextCompat.registerReceiver(app, power, filter, ContextCompat.RECEIVER_NOT_EXPORTED)
        }
        refresh()
    }

    @Synchronized fun stop() {
        if (!active) return
        active = false
        state = WarmNetwork.OFF
        runCatching { cm?.unregisterNetworkCallback(changes) }
        runCatching { app.unregisterReceiver(power) }
    }
}

internal class PosterReceipts(private val now: () -> Long = android.os.SystemClock::elapsedRealtime) {
    private val saved = LinkedHashMap<String, Long>()
    private var active: MediaCard? = null

    fun wanted(card: MediaCard): Boolean {
        if (active?.id == card.id) return false
        val expires = saved[card.id] ?: return true
        if (now() < expires) return false
        saved.remove(card.id)
        return true
    }

    suspend fun request(card: MediaCard, fetch: suspend (MediaCard) -> PosterWarmResult): PosterWarmResult {
        active = card
        try {
            val result = fetch(card)
            kotlinx.coroutines.currentCoroutineContext().ensureActive()
            if (result == PosterWarmResult.STORED) {
                saved[card.id] = now() + 60_000L
                if (saved.size > 600) saved.remove(saved.keys.first())
            }
            return result
        } finally {
            if (active === card) active = null
        }
    }

    fun clear() { saved.clear() }
}

internal fun FeedPage.warmCards(limit: Int, first: Int): List<MediaCard> {
    val seen = hashSetOf<String>()
    return sequence {
        hero?.let { yield(it) }
        val visible = shelves.take(6).filter { it.id != "history" }
        val depth = visible.maxOfOrNull { it.items.size } ?: 0
        for (i in 0 until minOf(depth, limit)) {
            for (shelf in visible) shelf.items.getOrNull(i)?.let { yield(it) }
        }
        yieldAll(items.asSequence().drop(first.coerceAtLeast(0)))
    }.filter { !it.isLive && it.cover.isNotBlank() && seen.add(it.cover) }.take(limit).toList()
}

// Secondary warmups have no memory consumer. Use the core receipt for
// eligible public images and keep the normal Coil path for other disk keys.
internal suspend fun warmLaunchCovers(
    cards: List<MediaCard>,
    primary: Boolean,
    ready: suspend () -> Boolean,
    store: suspend (MediaCard) -> PosterWarmResult,
    decode: suspend (MediaCard) -> Unit,
) {
    var failures = 0
    for (card in cards) {
        if (!ready()) return
        if (card.isLive) continue
        if (!primary) {
            when (coreThumbnailMode(card.cover)) {
                "preview" -> continue
                "live" -> {
                    // Hongguo's background poster queue already owns its items.
                    if (card.source == Mode.HONGGUO) continue
                    val result = try {
                        store(card)
                    } catch (_: java.io.IOException) {
                        PosterWarmResult.FAILED
                    }
                    when (result) {
                        PosterWarmResult.STORED -> failures = 0
                        PosterWarmResult.REFRESHING -> Unit
                        PosterWarmResult.QUOTA -> return
                        PosterWarmResult.FAILED -> if (++failures >= 3) return
                    }
                    continue
                }
            }
        }
        decode(card)
    }
}

@OptIn(coil3.annotation.ExperimentalCoilApi::class)
internal suspend fun prepareCover(context: Context, loader: ImageLoader, client: CoreClient, card: MediaCard,
                                  localOnly: Boolean = false, interactive: Boolean = false,
                                  memoryWrite: Boolean = true): Boolean {
    if (card.cover.isBlank() || (card.isLive && !interactive)) return false
    var raw = client.imageUrl(card.cover, card.source)
    if (!raw.startsWith("cached-cover:")) {
        val url = raw.toHttpUrlOrNull() ?: return false
        if (!client.isCoreUrl(url) || url.encodedPath != "/api/v1/image") return false
        if (localOnly) {
            if (url.queryParameter("cache") != "thumb-v1" || url.queryParameter("ck").isNullOrEmpty()) return false
            // Keep `source` and `cover` so Go's publicPoster can validate its ID-scoped
            // key for Hongguo/Fanqie/Ximalaya, while stripping `url` and `repair` so
            // localOnly warmup never triggers an upstream network fetch.
            raw = url.newBuilder()
                .removeAllQueryParameters("url")
                .removeAllQueryParameters("repair")
                .setQueryParameter("preview", "1")
                .build().toString()
        } else if (interactive && url.queryParameter("cache") != "thumb-v1") {
            raw = url.newBuilder().setQueryParameter("prefetch", "1").build().toString()
        }
    }
    val model = coverRequest(context, raw, 0, 0, speculative = true, memoryWrite = memoryWrite) as? ImageRequest ?: return false
    if (!memoryWrite) {
        // Only a reusable Coil disk key can retain this response. Core thumbnails use receipts above.
        if (!model.diskCachePolicy.writeEnabled || model.diskCacheKey == null ||
            !model.networkCachePolicy.readEnabled || loader.diskCache == null) return false
        return loader.execute(model.newBuilder().decoderFactory(BlackholeDecoder.Factory()).build()) is SuccessResult
    }
    return loader.execute(model) is SuccessResult
}

// Workers pull the next job as soon as a slot opens. A slow provider only
// occupies its own slot. Cancellation stops dispatching pending work.
internal suspend fun <T> List<T>.warmParallel(limit: Int, action: suspend (T) -> Unit) = coroutineScope {
    val next = AtomicInteger()
    repeat(minOf(limit, size)) {
        launch {
            while (true) {
                ensureActive()
                val index = next.getAndIncrement()
                if (index >= size) break
                action(get(index))
            }
        }
    }
}

internal fun halfwayPoint(total: Int, added: Int): Int =
    if (added in 1..total) total - (added + 1) / 2 else total / 2

// Keep only a transient preview while the core owns the live request.
// Both views share the recommendation feed, never its category filters.
internal class DramaWarmup(val id: String = java.util.UUID.randomUUID().toString()) {
    var preview: FeedPage? = null
        private set

    fun accept(requestId: String, items: List<MediaCard>) {
        if (requestId != id || items.isEmpty() || items.any { it.source != Mode.HONGGUO }) return
        val previous = preview?.items.orEmpty()
        if (items.size <= previous.size || previous.indices.any { items[it].id != previous[it].id }) return
        preview = FeedPage(items = items)
    }

    fun matches(mode: Mode, channel: String, filter: Map<String, String>): Boolean =
        mode == Mode.HONGGUO && (channel == "recommend" || channel == "discover") && filter.isEmpty()
}

internal fun usesCatalogWindow(mode: Mode, channel: String): Boolean =
    mode == Mode.YOUTUBE || (mode == Mode.HONGGUO && supportsFeedPreview(mode, channel))

internal fun catalogLifetimeMs(mode: Mode, channel: String, filter: Map<String, String>): Long {
    if (mode == Mode.TVBOX || channel == "live") return 0L
    return when (channel) {
        "category" -> if (filter["category"].isNullOrEmpty()) 86_400_000L else 1_800_000L
        "home", "recommend", "discover", "rank", "hot", "charts" -> 900_000L
        else -> 300_000L
    }
}

internal fun FeedPage.missingCatalog(mode: Mode, channel: String, filter: Map<String, String>): Boolean {
    if (mode != Mode.HONGGUO || !supportsFeedPreview(mode, channel)) return false
    return items.isEmpty() && shelves.none { it.items.isNotEmpty() }
}
