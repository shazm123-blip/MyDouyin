package dev.margbug.mydouyin.tv.player

import android.content.Context
import android.net.Uri
import android.os.Looper
import androidx.annotation.OptIn
import androidx.media3.common.util.UnstableApi
import androidx.media3.database.StandaloneDatabaseProvider
import androidx.media3.datasource.DataSource
import androidx.media3.datasource.DataSpec
import androidx.media3.datasource.FileDataSource
import androidx.media3.datasource.TransferListener
import androidx.media3.datasource.cache.CacheDataSink
import androidx.media3.datasource.cache.CacheDataSource
import androidx.media3.datasource.cache.CacheKeyFactory
import androidx.media3.datasource.cache.CacheWriter
import androidx.media3.datasource.cache.LeastRecentlyUsedCacheEvictor
import androidx.media3.datasource.cache.SimpleCache
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.StreamType
import java.security.MessageDigest
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.locks.ReentrantLock
import kotlin.concurrent.withLock
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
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
    private const val COLD_WAIT_MS = 120L
    private val cacheScope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

    @Volatile var enabled: Boolean = true
        private set
    @Volatile var maxCacheBytes: Long = MAX_CACHE_BYTES
        private set

    private class Store(
        val disk: SimpleCache,
        val db: StandaloneDatabaseProvider,
        val meter: DiskCacheMeter,
    ) {
        private val lock = ReentrantLock()
        private val drained = lock.newCondition()
        private var closing = false
        private var users = 0

        fun acquire(): Boolean = lock.withLock {
            if (closing) return false
            users++
            true
        }

        fun hasActiveUsers(): Boolean = lock.withLock { users > 0 }

        fun drop() = lock.withLock {
            if (--users == 0) drained.signalAll()
        }

        fun close() {
            lock.withLock {
                closing = true
                while (users > 0) drained.awaitUninterruptibly()
            }
            try {
                disk.release()
            } finally {
                db.close()
            }
        }
    }

    private class Generation(
        val limitBytes: Long = maxCacheBytes,
        private val closingBarrier: Deferred<Unit>? = null,
    ) {
        val meter = DiskCacheMeter(LeastRecentlyUsedCacheEvictor(limitBytes))
        @Volatile var ready: Store? = null
        @Volatile private var scanned = CountDownLatch(0)
        private var opening: Deferred<Store?>? = null

        // Separate from the disk lock. Calling this from /play cannot wait for an index scan.
        @Synchronized
        fun start(context: Context): Deferred<Store?> {
            opening?.let { if (!it.isCompleted || ready != null) return it }
            val latch = CountDownLatch(1)
            scanned = latch
            return cacheScope.async {
                try {
                    runCatching { closingBarrier?.await() }
                    synchronized(MediaDiskCache) {
                        if (current !== this@Generation || !enabled) null
                        else open(context, meter).also { ready = it }
                    }
                } finally {
                    latch.countDown()
                }
            }.also { opening = it }
        }

        fun awaitStore(): Store? {
            ready?.let { return it }
            if (Looper.myLooper() != Looper.getMainLooper()) {
                try {
                    scanned.await(COLD_WAIT_MS, TimeUnit.MILLISECONDS)
                } catch (_: InterruptedException) {
                    Thread.currentThread().interrupt()
                }
            }
            return ready
        }
    }

    @Volatile private var current = Generation()
    @Volatile private var pendingClose: Deferred<Unit>? = null
    private val ready: Store? get() = current.ready

    val isInitialized: Boolean get() = ready != null

    /**
     * Updates the independent VOD video disk cache switch and byte limit.
     * Changing the limit or disabling retires the current store asynchronously
     * once active data sources release their borrows, and serializes any
     * subsequent reopen behind the outgoing store's release so SimpleCache
     * never contends on the directory lock.
     */
    fun configure(enabled: Boolean, maxBytes: Long = MAX_CACHE_BYTES) {
        val clamped = maxBytes.coerceIn(16L * 1024L * 1024L, 1024L * 1024L * 1024L)
        synchronized(this) {
            val changed = this.enabled != enabled || this.maxCacheBytes != clamped
            this.enabled = enabled
            this.maxCacheBytes = clamped
            if (!changed) return
            val prev = current
            val prevClose = pendingClose
            val retired = prev.ready
            val closeJob = if (retired != null) {
                cacheScope.async {
                    runCatching { prevClose?.await() }
                    retired.close()
                }
            } else {
                prevClose
            }
            pendingClose = closeJob
            current = Generation(clamped, closeJob)
        }
    }

    fun stats() = current.meter.snapshot()

    /**
     * Returns cached bytes from [SimpleCache] if initialized, or computes the `media-cache`
     * directory size via [java.io.File.walkTopDown] without instantiating [SimpleCache].
     */
    fun cachedBytes(context: Context? = null): Long {
        val store = ready
        if (store != null && store.acquire()) {
            try {
                return store.disk.cacheSpace
            } finally {
                store.drop()
            }
        }
        val app = context?.applicationContext ?: context ?: return 0L
        val dir = app.cacheDir?.resolve("media-cache") ?: return 0L
        if (!dir.isDirectory) return 0L
        return runCatching {
            dir.walkTopDown().filter { it.isFile }.sumOf { it.length() }
        }.getOrDefault(0L)
    }

    sealed interface ClearResult {
        data object Cleared : ClearResult
        data object Busy : ClearResult
        data class Failed(val remainingBytes: Long?, val cause: Exception? = null) : ClearResult
    }

    /** Verify the live index or cold directory before reporting success. */
    suspend fun clear(context: Context? = null): ClearResult {
        val generation = current
        val closing = pendingClose
        return withContext(Dispatchers.IO) {
            if (generation.ready == null) {
                runCatching { closing?.await() }
            }
            synchronized(this@MediaDiskCache) {
                if (generation !== current) return@synchronized ClearResult.Failed(null)
                val store = generation.ready
                val disk = store?.disk
                try {
                    if (store != null && disk != null) {
                        if (store.hasActiveUsers()) return@synchronized ClearResult.Busy
                        disk.keys.toList().forEach(disk::removeResource)
                        val remaining = disk.cacheSpace
                        if (remaining == 0L) ClearResult.Cleared else ClearResult.Failed(remaining)
                    } else {
                        val app = context?.applicationContext ?: context
                        val dir = app?.cacheDir?.resolve("media-cache")
                            ?: return@synchronized ClearResult.Failed(null)
                        val removed = !dir.exists() || dir.deleteRecursively()
                        // Remove orphaned ExoPlayer SimpleCache metadata rows so cold
                        // clear leaves no stale SQLite index entries behind.
                        runCatching { app.deleteDatabase(StandaloneDatabaseProvider.DATABASE_NAME) }
                        if (removed && !dir.exists()) ClearResult.Cleared
                        else ClearResult.Failed(dir.walkTopDown().filter { it.isFile }.sumOf { it.length() })
                    }
                } catch (e: Exception) {
                    ClearResult.Failed(runCatching { disk?.cacheSpace }.getOrNull(), e)
                }
            }
        }
    }

    // The first successful open owns the directory until release(). Switching it
    // while a player or prefetch still holds a data source would invalidate that source.
    fun prepare(context: Context) {
        if (!enabled) return
        current.start(context)
    }

    suspend fun initialize(context: Context): SimpleCache? =
        if (!enabled) null else current.start(context).await()?.disk

    private fun open(context: Context, meter: DiskCacheMeter): Store? {
        var db: StandaloneDatabaseProvider? = null
        var disk: SimpleCache? = null
        return try {
            val app = context.applicationContext ?: context
            val dir = app.cacheDir?.resolve("media-cache") ?: return null
            if (!dir.isDirectory && !dir.mkdirs() && !dir.isDirectory) return null
            db = StandaloneDatabaseProvider(app)
            disk = SimpleCache(dir, meter, db)
            disk.checkInitialization()
            Store(disk, db, meter)
        } catch (_: Exception) {
            runCatching { disk?.release() }
            runCatching { db?.close() }
            null
        }
    }

    /** On the process I/O queue. No new source can borrow the retired store. */
    @Synchronized
    fun release() {
        val retired = current
        current = Generation(maxCacheBytes, pendingClose)
        retired.ready?.close()
    }

    /** A pair of eligible audio/video tracks makes one initial routing decision. On
     * subsequent opens (seek, retry) either track can pick up a now-ready index. */
    internal class VodRoute {
        private var initial: Boolean? = null
        @Synchronized
        fun useDisk(available: Boolean, first: Boolean): Boolean {
            if (!first) return available
            return initial ?: available.also { initial = it }
        }
    }

    fun wrapForVod(
        upstream: DataSource.Factory, session: PlaySession, audio: Boolean = false, route: VodRoute = VodRoute(),
        context: Context? = null,
    ): DataSource.Factory {
        // Only cache Core-certified reusable progressive VOD streams so single-use
        // HLS/DASH or unverified sessions cannot evict reusable vod-v1 entries.
        if (!enabled || session.isLive || session.sessionId.isBlank() || !session.hasReusableDiskCacheKey(audio)) return upstream
        val generation = current
        if (context != null && generation.ready == null) generation.start(context)
        val first = AtomicBoolean(true)
        return DataSource.Factory {
            // ProgressiveMediaSource creates its source on the playback thread. Only
            // DataSource.open on the loader thread is allowed to wait for the index.
            object : DataSource {
                private val listeners = mutableListOf<TransferListener>()
                private var delegate: DataSource? = null
                private var borrowed: Store? = null

                override fun addTransferListener(transferListener: TransferListener) {
                    listeners.add(transferListener)
                    delegate?.addTransferListener(transferListener)
                }

                override fun open(dataSpec: DataSpec): Long {
                    check(delegate == null)
                    val available = generation.awaitStore() != null
                    val useDisk = route.useDisk(available, first.getAndSet(false))
                    // The other loader may have won the shared decision immediately
                    // after our wait expired. In that case its ready store is visible now.
                    val store = if (useDisk) generation.ready else null
                    try {
                        val factory = if (store != null && store.acquire()) {
                            borrowed = store
                            store.factory(upstream, session, audio, prefetch = false)
                        } else {
                            generation.meter.upstream(upstream, prefetch = false, cold = true)
                        }
                        val source = factory.createDataSource()
                        delegate = source
                        listeners.forEach(source::addTransferListener)
                        return source.open(dataSpec)
                    } catch (e: Throwable) {
                        runCatching { close() }
                        throw e
                    }
                }

                override fun getUri(): Uri? = delegate?.uri
                override fun getResponseHeaders(): Map<String, List<String>> = delegate?.responseHeaders.orEmpty()
                override fun read(buffer: ByteArray, offset: Int, length: Int) =
                    checkNotNull(delegate).read(buffer, offset, length)

                override fun close() {
                    try {
                        delegate?.close()
                    } finally {
                        delegate = null
                        borrowed?.drop()
                        borrowed = null
                    }
                }
            }
        }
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
        if (!enabled || session.isLive || session.sessionId.isBlank() || !session.hasReusableDiskCacheKey(audio)) return
        if (!url.startsWith("http://") && !url.startsWith("https://")) return
        val store = current.start(context).await() ?: return
        if (!store.acquire()) return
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
            store.drop()
        }
    }
}
