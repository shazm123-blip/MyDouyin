package dev.margbug.mydouyin.tv.ui

import android.content.Context
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.os.PowerManager
import coil3.ImageLoader
import coil3.request.ImageRequest
import coil3.request.SuccessResult
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import java.util.concurrent.atomic.AtomicInteger
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull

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

internal fun FeedPage.warmCards(limit: Int, first: Int): List<MediaCard> {
    val seen = hashSetOf<String>()
    return sequence {
        hero?.let { yield(it) }
        for (i in 0 until limit) {
            for (shelf in shelves.take(6)) {
                if (shelf.id != "history") shelf.items.getOrNull(i)?.let { yield(it) }
            }
        }
        yieldAll(items.asSequence().drop(first.coerceAtLeast(0)))
    }.filter { !it.isLive && it.cover.isNotBlank() && seen.add(it.cover) }.take(limit).toList()
}

internal suspend fun prepareCover(context: Context, loader: ImageLoader, client: CoreClient, card: MediaCard): Boolean {
    if (card.cover.isBlank() || card.isLive) return false
    val raw = client.imageUrl(card.cover, card.source)
    if (!raw.startsWith("cached-cover:")) {
        val url = raw.toHttpUrlOrNull() ?: return false
        if (!client.isCoreUrl(url) || url.encodedPath != "/api/v1/image") return false
    }
    val model = coverRequest(context, raw, 0, 0, speculative = true) as? ImageRequest ?: return false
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
