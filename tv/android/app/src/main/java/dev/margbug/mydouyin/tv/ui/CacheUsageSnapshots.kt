package dev.margbug.mydouyin.tv.ui

import android.os.SystemClock
import coil3.ImageLoader
import dev.margbug.mydouyin.tv.core.CoreClient
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

internal data class CacheUsageKey(
    val version: Int,
    val client: CoreClient?,
    val loader: ImageLoader?,
    val cacheMiB: Int,
    val adaptive: Boolean,
)

internal data class CacheUsage(val general: String?, val video: String)

/** Merge simultaneous settings reads. A clear or policy change invalidates the snapshot immediately. */
internal class CacheUsageSnapshots(private val now: () -> Long = SystemClock::elapsedRealtime) {
    private val mutex = Mutex()
    private var key: CacheUsageKey? = null
    private var expires = 0L
    private var latest: CacheUsage? = null

    suspend fun read(request: CacheUsageKey, load: suspend () -> CacheUsage): CacheUsage = mutex.withLock {
        if (key == request && now() < expires) latest?.let { return@withLock it }
        load().also {
            latest = it.takeIf { value -> value.general != null }
            key = request
            expires = now() + 5_000L
        }
    }
}
