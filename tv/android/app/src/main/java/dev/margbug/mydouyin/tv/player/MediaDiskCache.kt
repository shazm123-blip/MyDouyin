package dev.margbug.mydouyin.tv.player

import android.content.Context
import android.net.Uri
import androidx.annotation.OptIn
import androidx.media3.common.util.UnstableApi
import androidx.media3.database.StandaloneDatabaseProvider
import androidx.media3.datasource.DataSource
import androidx.media3.datasource.DataSpec
import androidx.media3.datasource.cache.CacheDataSink
import androidx.media3.datasource.cache.CacheDataSource
import androidx.media3.datasource.cache.CacheWriter
import androidx.media3.datasource.cache.LeastRecentlyUsedCacheEvictor
import androidx.media3.datasource.cache.SimpleCache
import java.io.IOException
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlin.coroutines.resume

/**
 * Process-wide bounded LRU disk cache for Media3 VOD playback and next-item head prefetch.
 * Keeping one [SimpleCache] instance per cache directory prevents Media3 multi-instance lock errors.
 */
@OptIn(UnstableApi::class)
internal object MediaDiskCache {
    const val MAX_CACHE_BYTES = 128L * 1024L * 1024L
    const val PREFETCH_BYTES = 1L * 1024L * 1024L

    private var cache: SimpleCache? = null
    private var cacheDirPath: String? = null

    @Synchronized
    fun get(context: Context): SimpleCache? {
        val appContext = context.applicationContext ?: context
        val dir = appContext.cacheDir?.resolve("media-cache") ?: return null
        val path = runCatching { dir.canonicalPath }.getOrElse { dir.absolutePath }
        val existing = cache
        if (existing != null && cacheDirPath == path) return existing
        if (existing != null) {
            return existing
        }
        return runCatching {
            if (!dir.exists()) dir.mkdirs()
            val db = StandaloneDatabaseProvider(appContext)
            SimpleCache(dir, LeastRecentlyUsedCacheEvictor(MAX_CACHE_BYTES), db).also {
                cache = it
                cacheDirPath = path
            }
        }.getOrNull()
    }

    fun wrapForVod(context: Context, upstream: DataSource.Factory): DataSource.Factory {
        val disk = get(context) ?: return upstream
        return CacheDataSource.Factory()
            .setCache(disk)
            .setUpstreamDataSourceFactory(upstream)
            .setCacheWriteDataSinkFactory(CacheDataSink.Factory().setCache(disk))
            .setFlags(CacheDataSource.FLAG_IGNORE_CACHE_ON_ERROR)
    }

    suspend fun prefetchProgressiveHead(
        context: Context,
        upstream: DataSource.Factory,
        url: String,
        lengthBytes: Long = PREFETCH_BYTES,
    ) {
        if (!url.startsWith("http://") && !url.startsWith("https://")) return
        val disk = get(context) ?: return
        val dataSource = CacheDataSource.Factory()
            .setCache(disk)
            .setUpstreamDataSourceFactory(upstream)
            .setCacheWriteDataSinkFactory(CacheDataSink.Factory().setCache(disk))
            .setFlags(CacheDataSource.FLAG_IGNORE_CACHE_ON_ERROR)
            .createDataSource()
        val dataSpec = DataSpec.Builder()
            .setUri(Uri.parse(url))
            .setPosition(0)
            .setLength(lengthBytes)
            .build()
        val writer = CacheWriter(dataSource, dataSpec, null, null)
        withContext(Dispatchers.IO) {
            suspendCancellableCoroutine<Unit> { cont ->
                cont.invokeOnCancellation { writer.cancel() }
                try {
                    writer.cache()
                } catch (e: CancellationException) {
                    throw e
                } catch (_: IOException) {
                    // Best-effort prefetch; foreground playback will stream directly if needed.
                } catch (_: InterruptedException) {
                    // Cancelled while waiting on IO.
                } catch (_: Throwable) {
                    // Never crash background prefetch on restricted environments.
                } finally {
                    if (cont.isActive) cont.resume(Unit)
                }
            }
        }
    }
}
