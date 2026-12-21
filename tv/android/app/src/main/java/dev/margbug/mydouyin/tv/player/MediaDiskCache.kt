package dev.margbug.mydouyin.tv.player

import android.content.Context
import android.net.Uri
import androidx.annotation.OptIn
import androidx.media3.common.util.UnstableApi
import androidx.media3.database.StandaloneDatabaseProvider
import androidx.media3.datasource.DataSource
import androidx.media3.datasource.DataSpec
import androidx.media3.datasource.FileDataSource
import androidx.media3.datasource.cache.CacheDataSink
import androidx.media3.datasource.cache.CacheDataSource
import androidx.media3.datasource.cache.CacheKeyFactory
import androidx.media3.datasource.cache.CacheWriter
import androidx.media3.datasource.cache.LeastRecentlyUsedCacheEvictor
import androidx.media3.datasource.cache.SimpleCache
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.StreamType
import java.security.MessageDigest
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.locks.ReentrantLock
import kotlin.concurrent.withLock
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlin.coroutines.resume

internal fun PlaySession.hasReusableDiskCacheKey(audio: Boolean): Boolean {
    val token = if (audio) audioDiskCacheKey else diskCacheKey
    return !isLive && streamKind == StreamType.PROGRESSIVE &&
        streamType in listOf("progressive", "webm-vp9") &&
        token.length == 64 && token.all { it in '0'..'9' || it in 'a'..'f' }
}

/** Only the exact progressive resource certified by Core may ignore a rotating loopback URL. */
@OptIn(UnstableApi::class)
internal fun vodCacheKeys(session: PlaySession, audio: Boolean): CacheKeyFactory {
    val role = if (audio) "audio" else "video"
    val url = if (audio) session.audioUrl else session.streamUrl
    val token = if (audio) session.audioDiskCacheKey else session.diskCacheKey
    val stable = session.hasReusableDiskCacheKey(audio)
    val sessionId = session.sessionId
    return CacheKeyFactory { spec ->
        if (stable && spec.httpMethod == DataSpec.HTTP_METHOD_GET && spec.uri.toString() == url && spec.key == null) {
            "vod-v1:$role:$token"
        } else {
            // Segment keys must include the full URI. Keep tokens out of the cache index.
            val identity = "$sessionId\u0000$role\u0000${spec.key.orEmpty()}\u0000${spec.uri}"
            "local-v1:" + MessageDigest.getInstance("SHA-256").digest(identity.toByteArray()).toHexString()
        }
    }
}

/** Process-wide LRU. Never wait for SimpleCache's index scan on the playback thread. */
@OptIn(UnstableApi::class)
internal object MediaDiskCache {
    const val MAX_CACHE_BYTES = 128L * 1024L * 1024L
    const val PREFETCH_BYTES = 1L * 1024L * 1024L
    const val AUDIO_PREFETCH_BYTES = 256L * 1024L

    private class Store(
        val disk: SimpleCache,
        val db: StandaloneDatabaseProvider,
        val meter: DiskCacheMeter,
    )

    @Volatile private var ready: Store? = null
    private val activePrefetches = AtomicInteger(0)
    private val prefetchLock = ReentrantLock()
    private val prefetchDrained = prefetchLock.newCondition()

    val isInitialized: Boolean get() = ready != null

    fun stats() = ready?.meter?.snapshot() ?: DiskCacheStats()

    /**
     * Returns cached bytes from [SimpleCache] if initialized, or computes the `media-cache`
     * directory size via [java.io.File.walkTopDown] without instantiating [SimpleCache].
     */
    fun cachedBytes(context: Context? = null): Long {
        ready?.disk?.let { return it.cacheSpace }
        val app = context?.applicationContext ?: context ?: return 0L
        val dir = app.cacheDir?.resolve("media-cache") ?: return 0L
        if (!dir.isDirectory) return 0L
        return runCatching {
            dir.walkTopDown().filter { it.isFile }.sumOf { it.length() }
        }.getOrDefault(0L)
    }

    /** Removes all cached VOD resources while keeping the SimpleCache instance open, or deletes the cold cache directory. */
    suspend fun clear(context: Context? = null) {
        withContext(Dispatchers.IO) {
            val disk = ready?.disk
            if (disk != null) {
                runCatching {
                    for (k in disk.keys.toList()) {
                        disk.removeResource(k)
                    }
                }
                return@withContext
            }
            if (context != null) {
                synchronized(this@MediaDiskCache) {
                    val current = ready?.disk
                    if (current != null) {
                        runCatching {
                            for (k in current.keys.toList()) {
                                current.removeResource(k)
                            }
                        }
                    } else {
                        runCatching {
                            val app = context.applicationContext ?: context
                            app.cacheDir?.resolve("media-cache")?.deleteRecursively()
                        }
                    }
                }
            }
        }
    }

    // The first successful open owns the directory until release(). Switching it
    // while a player or prefetch still holds a data source would invalidate that source.
    suspend fun initialize(context: Context): SimpleCache? {
        ready?.let { return it.disk }
        return withContext(Dispatchers.IO) {
            synchronized(this@MediaDiskCache) { ready?.disk ?: open(context) }
        }
    }

    private fun open(context: Context): SimpleCache? {
        var db: StandaloneDatabaseProvider? = null
        var disk: SimpleCache? = null
        return try {
            val app = context.applicationContext ?: context
            val dir = app.cacheDir?.resolve("media-cache") ?: return null
            if (!dir.isDirectory && !dir.mkdirs() && !dir.isDirectory) return null
            db = StandaloneDatabaseProvider(app)
            val meter = DiskCacheMeter(LeastRecentlyUsedCacheEvictor(MAX_CACHE_BYTES))
            disk = SimpleCache(dir, meter, db)
            disk.checkInitialization()
            ready = Store(disk, db, meter)
            disk
        } catch (_: Exception) {
            runCatching { disk?.release() }
            runCatching { db?.close() }
            null
        }
    }

    /** Only during shutdown, after all data sources have been closed. */
    @Synchronized
    fun release() {
        val store = ready ?: return
        ready = null
        prefetchLock.withLock {
            var remainingNs = 300_000_000L
            while (activePrefetches.get() > 0 && remainingNs > 0L) {
                remainingNs = runCatching { prefetchDrained.awaitNanos(remainingNs) }.getOrDefault(0L)
            }
        }
        try {
            store.disk.release()
        } finally {
            store.db.close()
        }
    }

    fun wrapForVod(upstream: DataSource.Factory, session: PlaySession, audio: Boolean = false): DataSource.Factory {
        // Only cache Core-certified reusable progressive VOD streams so single-use
        // HLS/DASH or unverified sessions cannot evict reusable vod-v1 entries.
        if (session.isLive || session.sessionId.isBlank() || !session.hasReusableDiskCacheKey(audio)) return upstream
        return ready?.factory(upstream, session, audio, prefetch = false) ?: upstream
    }

    private fun Store.factory(
        upstream: DataSource.Factory, session: PlaySession, audio: Boolean, prefetch: Boolean,
    ): CacheDataSource.Factory {
        val id = session.sessionId
        return CacheDataSource.Factory()
            .setCache(disk)
            .setCacheKeyFactory(vodCacheKeys(session, audio))
            .setUpstreamDataSourceFactory(meter.upstream(upstream, prefetch))
            .setCacheReadDataSourceFactory {
                val file = FileDataSource()
                if (prefetch) file else meter.reader(file, id)
            }
            .setCacheWriteDataSinkFactory(CacheDataSink.Factory().setCache(meter.writer(disk, id)))
            .setFlags(CacheDataSource.FLAG_IGNORE_CACHE_ON_ERROR)
    }

    suspend fun prefetchProgressiveHead(
        context: Context, upstream: DataSource.Factory, session: PlaySession,
        lengthBytes: Long = PREFETCH_BYTES, audio: Boolean = false, onCancel: (() -> Unit)? = null,
    ) {
        val url = if (audio) session.audioUrl else session.streamUrl
        if (session.isLive || session.sessionId.isBlank() || !session.hasReusableDiskCacheKey(audio)) return
        if (!url.startsWith("http://") && !url.startsWith("https://")) return
        initialize(context) ?: return
        val store = synchronized(this@MediaDiskCache) {
            ready?.also { activePrefetches.incrementAndGet() }
        } ?: return
        try {
            withContext(Dispatchers.IO) {
                val source = store.factory(upstream, session, audio = audio, prefetch = true).createDataSource()
                val spec = DataSpec.Builder().setUri(Uri.parse(url)).setLength(lengthBytes).build()
                val writer = CacheWriter(source, spec, null, null)
                suspendCancellableCoroutine<Unit> { cont ->
                    cont.invokeOnCancellation {
                        writer.cancel()
                        onCancel?.invoke()
                    }
                    try {
                        writer.cache()
                    } catch (e: CancellationException) {
                        throw e
                    } catch (_: Exception) {
                        // Best effort. Playback can always stream from upstream.
                    } finally {
                        if (cont.isActive) cont.resume(Unit)
                    }
                }
            }
        } finally {
            if (activePrefetches.decrementAndGet() == 0) {
                prefetchLock.withLock { prefetchDrained.signalAll() }
            }
        }
    }
}
