package dev.margbug.mydouyin.tv.player

import androidx.annotation.OptIn
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.DataSource
import androidx.media3.datasource.DataSpec
import androidx.media3.datasource.cache.Cache
import androidx.media3.datasource.cache.CacheEvictor
import androidx.media3.datasource.cache.CacheSpan
import java.io.File
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicLong

internal data class DiskCacheStats(val sameSession: Long, val otherSession: Long, val written: Long)

/** Attribute actual file reads by span, including mixed hits after a partial prefetch. */
@OptIn(UnstableApi::class)
internal class DiskCacheMeter(private val lru: CacheEvictor) : CacheEvictor by lru {
    private val same = AtomicLong()
    private val other = AtomicLong()
    private val written = AtomicLong()
    private val owners = ConcurrentHashMap<Pair<String, Long>, String>()
    private val committing = ThreadLocal<String>()

    fun snapshot() = DiskCacheStats(same.get(), other.get(), written.get())

    // SimpleCache notifies its evictor synchronously inside commitFile. Spans loaded
    // during initialization have no writer in this process and count as older hits.
    fun writer(disk: Cache, session: String): Cache = object : Cache by disk {
        override fun commitFile(file: File, length: Long) {
            committing.set(session)
            try {
                disk.commitFile(file, length)
            } finally {
                committing.remove()
            }
        }
    }

    override fun onSpanAdded(cache: Cache, span: CacheSpan) {
        committing.get()?.let {
            owners[span.key to span.position] = it
            written.addAndGet(span.length)
        }
        lru.onSpanAdded(cache, span)
    }

    override fun onSpanRemoved(cache: Cache, span: CacheSpan) {
        owners.remove(span.key to span.position)
        lru.onSpanRemoved(cache, span)
    }

    fun reader(file: DataSource, session: String): DataSource = object : DataSource by file {
        private var counter = other

        override fun open(dataSpec: DataSpec): Long {
            val key = dataSpec.key
            counter = if (key != null && owners[key to dataSpec.uriPositionOffset] == session) same else other
            return file.open(dataSpec)
        }

        override fun read(buffer: ByteArray, offset: Int, length: Int): Int {
            val read = file.read(buffer, offset, length)
            if (read > 0) counter.addAndGet(read.toLong())
            return read
        }
    }
}
