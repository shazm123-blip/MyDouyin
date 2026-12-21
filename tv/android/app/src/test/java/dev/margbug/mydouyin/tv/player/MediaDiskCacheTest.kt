package dev.margbug.mydouyin.tv.player

import android.content.ContextWrapper
import android.net.Uri
import android.os.Looper
import androidx.media3.datasource.ByteArrayDataSource
import androidx.media3.datasource.DataSource
import androidx.media3.datasource.DataSpec
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlaySession
import java.io.File
import java.io.IOException
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import org.junit.After
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28])
class MediaDiskCacheTest {
    private val app = RuntimeEnvironment.getApplication()
    private val data = ByteArray(64 * 1024) { it.toByte() }
    private val upstream = DataSource.Factory {
        ByteArrayDataSource(data)
    }

    private fun session(id: String) = PlaySession(
        sessionId = id, source = Mode.BILI, id = "BV-1", streamType = "progressive",
        streamUrl = "http://127.0.0.1:4321/s/$id/stream.mp4", diskCacheKey = "a".repeat(64),
    )

    @After fun release() = MediaDiskCache.release()

    @Test fun clearReportsMissingTargetAndVerifiesTheLiveIndex() = runBlocking {
        MediaDiskCache.release()
        assertTrue(MediaDiskCache.clear() is MediaDiskCache.ClearResult.Failed)
        val disk = checkNotNull(MediaDiskCache.initialize(app))
        read(session("to-delete"))
        assertTrue(disk.cacheSpace > 0)
        assertEquals(MediaDiskCache.ClearResult.Cleared, MediaDiskCache.clear(app))
        assertEquals(0L, disk.cacheSpace)
        assertEquals(0L, MediaDiskCache.cachedBytes(app))
    }

    private fun read(
        s: PlaySession, start: Int = 0, size: Int = data.size, audio: Boolean = false,
        upstream: DataSource.Factory = this.upstream,
    ): ByteArray {
        val source = MediaDiskCache.wrapForVod(upstream, s, audio).createDataSource()
        val spec = DataSpec.Builder().setUri(if (audio) s.audioUrl else s.streamUrl)
            .setPosition(start.toLong()).setLength(size.toLong()).build()
        val output = ByteArray(size)
        try {
            source.open(spec)
            var pos = 0
            while (pos < size) {
                val n = source.read(output, pos, size - pos)
                check(n > 0)
                pos += n
            }
        } finally {
            source.close()
        }
        return output
    }

    @Test fun concurrentInitializationIsSingleAndNeverTouchesStorageOnMain() = runBlocking {
        val accesses = AtomicInteger()
        val mainReads = AtomicInteger()
        val ctx = object : ContextWrapper(app) {
            override fun getApplicationContext() = this
            override fun getCacheDir(): File {
                if (Looper.myLooper() == Looper.getMainLooper()) mainReads.incrementAndGet()
                accesses.incrementAndGet()
                return super.getCacheDir()
            }
        }
        val caches = List(12) { async(Dispatchers.Default) { MediaDiskCache.initialize(ctx) } }.awaitAll()
        assertTrue(caches.first() != null && caches.all { it === caches.first() })
        repeat(10) { MediaDiskCache.initialize(ctx) }
        assertEquals(0, mainReads.get())
        assertEquals(1, accesses.get())
    }

    @Test fun cacheDirectoryChangesOnlyAfterRelease() = runBlocking {
        val first = checkNotNull(MediaDiskCache.initialize(app))
        val alternate = File(app.cacheDir, "alternate")
        val ctx = object : ContextWrapper(app) {
            override fun getApplicationContext() = this
            override fun getCacheDir() = alternate
        }
        assertTrue(first === MediaDiskCache.initialize(ctx))
        assertFalse(alternate.exists())
        MediaDiskCache.release()
        val reopened = checkNotNull(MediaDiskCache.initialize(ctx))
        assertTrue(first !== reopened)
        assertTrue(File(alternate, "media-cache").isDirectory)
    }

    @Test fun unavailableCacheDoesNotPreventPlaybackOrLaterRetry() = runBlocking {
        val bad = object : ContextWrapper(app) {
            override fun getApplicationContext() = this
            override fun getCacheDir(): File = throw SecurityException("storage unavailable")
        }
        assertEquals(null, MediaDiskCache.initialize(bad))
        assertArrayEquals(data, read(session("fallback")))
        assertTrue(MediaDiskCache.initialize(app) != null)
    }

    @Config(sdk = [28, 35])
    @Test fun prefetchPlaybackAndReopenReuseOnlyVerifiedRanges() = runBlocking {
        val a = session("first")
        val b = session("second")
        val before = MediaDiskCache.stats()
        MediaDiskCache.prefetchProgressiveHead(app, upstream, a, 16_384)
        val cold = MediaDiskCache.stats()
        assertEquals(16_384L, cold.written - before.written)
        assertEquals(16_384L, cold.prefetchUpstream)
        assertEquals(0L, cold.playbackBytes)
        assertEquals(null, cold.hitPercent)
        MediaDiskCache.prefetchProgressiveHead(app, upstream, a, 16_384)
        assertEquals("already cached ranges are not playback", cold, MediaDiskCache.stats())
        assertArrayEquals(data.copyOfRange(0, 16_384), read(a, size = 16_384))
        val same = MediaDiskCache.stats()
        assertEquals(16_384L, same.sameSession - cold.sameSession)
        assertEquals(100.0, same.hitPercent!!, 0.0)
        assertArrayEquals(data, read(b))
        val second = MediaDiskCache.stats()
        assertEquals(16_384L, second.otherSession - same.otherSession)
        assertEquals(49_152L, second.written - same.written)
        assertEquals(49_152L, second.playbackUpstream)
        assertEquals(81_920L, second.playbackBytes)
        assertEquals(40.0, second.hitPercent!!, 0.0)
        assertArrayEquals(data, read(b))
        val mixed = MediaDiskCache.stats()
        assertEquals(16_384L, mixed.otherSession - second.otherSession)
        assertEquals(49_152L, mixed.sameSession - second.sameSession)
        assertEquals(second.written, mixed.written)
        assertEquals(147_456L, mixed.playbackBytes)
        assertEquals(100.0 * 2 / 3, mixed.hitPercent!!, 0.0001)
        assertEquals(16_384L, mixed.prefetchUpstream)
        assertArrayEquals(data, read(b.copy(diskCacheKey = "b".repeat(64))))
        assertEquals(data.size.toLong(), MediaDiskCache.stats().written - mixed.written)
        assertFalse(MediaDiskCache.initialize(app)!!.keys.any { "127.0.0.1" in it || "first" in it })
    }

    @Config(sdk = [28, 35])
    @Test fun actualReadsExcludeFailedOpensAndBypassedStreams() = runBlocking {
        checkNotNull(MediaDiskCache.initialize(app))
        val s = session("a").copy(audioUrl = "https://cdn/audio", audioDiskCacheKey = "b".repeat(64))
        val broken = DataSource.Factory {
            object : DataSource by ByteArrayDataSource(data) {
                override fun open(dataSpec: DataSpec): Long = throw IOException("offline")
            }
        }
        assertThrows(IOException::class.java) { read(s, upstream = broken) }
        assertArrayEquals(data, read(s.copy(diskCacheKey = "")))
        assertEquals(DiskCacheStats(), MediaDiskCache.stats())
        assertArrayEquals(data, read(s, audio = true))
        val cold = MediaDiskCache.stats()
        assertEquals(0.0, cold.hitPercent!!, 0.0)
        assertEquals(data.size.toLong(), cold.playbackUpstream)
        assertArrayEquals(data.copyOfRange(10, 42), read(s, start = 10, size = 32, audio = true, upstream = broken))
        val hit = MediaDiskCache.stats()
        assertEquals(32L, hit.sameSession)
        assertEquals(65_568L, hit.playbackBytes)
        assertEquals(0L, hit.prefetchUpstream)
        assertEquals(cold.written, hit.written)
    }

    @Test fun reopeningDiskIndexCountsPersistedBytesAsOlderHits() = runBlocking {
        val first = session("first")
        MediaDiskCache.initialize(app)
        assertArrayEquals(data, read(first))
        MediaDiskCache.release()
        MediaDiskCache.initialize(app)
        val before = MediaDiskCache.stats()
        assertArrayEquals(data, read(session("later")))
        val after = MediaDiskCache.stats()
        assertEquals(data.size.toLong(), after.otherSession - before.otherSession)
        assertEquals(before.written, after.written)
        assertEquals(0L, after.playbackUpstream)
        assertEquals(0L, after.prefetchUpstream)
        assertEquals(100.0, after.hitPercent!!, 0.0)
    }

    private fun readFirstByte(source: DataSource, url: String): Byte = try {
        source.open(DataSpec.Builder().setUri(url).setLength(1).build())
        val byte = ByteArray(1)
        assertEquals(1, source.read(byte, 0, 1))
        byte.single()
    } finally {
        source.close()
    }

    @Test fun coldFirstOpenFindsPersistedSpanEvenWhenSourceWasCreatedBeforeIndexScan() = runBlocking {
        MediaDiskCache.initialize(app)
        assertArrayEquals(data, read(session("seed")))
        MediaDiskCache.release()
        val next = session("after-restart")
        val offline = DataSource.Factory {
            object : DataSource by ByteArrayDataSource(data) {
                override fun open(dataSpec: DataSpec): Long = throw IOException("must use the stored span")
            }
        }
        assertFalse(MediaDiskCache.isInitialized)
        // No pre-initialization or await before first read, even if /play was prefetched.
        val source = MediaDiskCache.wrapForVod(offline, next, context = app).createDataSource()
        withContext(Dispatchers.IO) {
            assertEquals(data.first(), readFirstByte(source, next.streamUrl))
        }
        assertEquals(1L, MediaDiskCache.stats().otherSession)
        assertEquals(0L, MediaDiskCache.stats().coldBypassBytes)
        assertEquals(0L, MediaDiskCache.stats().playbackUpstream)
    }

    @Test fun slowIndexHasBoundedWaitSharesFirstRouteAndRechecksOnTheSameSource() = runBlocking {
        MediaDiskCache.initialize(app)
        assertArrayEquals(data, read(session("seed")))
        MediaDiskCache.release()
        val gate = CountDownLatch(1)
        val accesses = AtomicInteger()
        val ctx = object : ContextWrapper(app) {
            override fun getApplicationContext() = this
            override fun getCacheDir(): File {
                accesses.incrementAndGet()
                gate.await(5, TimeUnit.SECONDS)
                return super.getCacheDir()
            }
        }
        repeat(4) { MediaDiskCache.prepare(ctx) }
        val next = session("after-restart").copy(audioUrl = "http://127.0.0.1/audio", audioDiskCacheKey = "b".repeat(64))
        val route = MediaDiskCache.VodRoute()
        val network = DataSource.Factory { ByteArrayDataSource(byteArrayOf(77)) }
        val video = MediaDiskCache.wrapForVod(network, next, route = route).createDataSource()
        val audio = MediaDiskCache.wrapForVod(network, next, audio = true, route = route).createDataSource()
        try {
            withContext(Dispatchers.IO) { assertEquals(77, readFirstByte(video, next.streamUrl).toInt()) }
            assertFalse(MediaDiskCache.isInitialized)
            assertEquals(1L, MediaDiskCache.stats().coldBypassBytes)
        } finally {
            gate.countDown()
        }
        checkNotNull(MediaDiskCache.initialize(ctx))
        assertEquals(1, accesses.get())
        assertEquals(77, readFirstByte(audio, next.audioUrl).toInt())
        assertEquals(data.first(), readFirstByte(video, next.streamUrl))
        val stats = MediaDiskCache.stats()
        assertEquals(2L, stats.coldBypassBytes)
        assertEquals(2L, stats.playbackUpstream)
        assertEquals(1L, stats.otherSession)
        assertEquals(3L, stats.playbackBytes)
    }

    @Test fun releaseWaitsForPlaybackWriterToCloseBeforeReopeningIndex() = runBlocking {
        val cache = checkNotNull(MediaDiskCache.initialize(app))
        val s = session("writer")
        val source = MediaDiskCache.wrapForVod(upstream, s).createDataSource()
        source.open(DataSpec.Builder().setUri(s.streamUrl).setLength(64).build())
        val draining = async(Dispatchers.IO) { MediaDiskCache.release() }
        try {
            kotlinx.coroutines.withTimeout(2_000) {
                while (MediaDiskCache.isInitialized) kotlinx.coroutines.yield()
            }
            assertFalse(draining.isCompleted)
            assertEquals(64, source.read(ByteArray(64), 0, 64))
        } finally {
            source.close()
        }
        draining.await()
        assertTrue(cache !== MediaDiskCache.initialize(app))
        assertArrayEquals(data.copyOf(64), read(session("after-release"), size = 64))
        assertEquals(64L, MediaDiskCache.stats().otherSession)
    }

    @Test fun offlineRewindAfterReopenDoesNotServeAnotherQuality() = runBlocking {
        // The fixture contains one distinct KiB per simulated second.
        val second = 1024
        val clip = ByteArray(60 * second) { (it / second).toByte() }
        val hd = ByteArray(clip.size) { (it / second + 64).toByte() }
        val attempts = AtomicInteger()
        val offline = DataSource.Factory {
            object : DataSource by ByteArrayDataSource(clip) {
                override fun open(dataSpec: DataSpec): Long {
                    attempts.incrementAndGet()
                    throw IOException("offline")
                }
            }
        }
        val first = session("first")
        checkNotNull(MediaDiskCache.initialize(app))
        assertArrayEquals(clip, read(first, size = clip.size, upstream = DataSource.Factory { ByteArrayDataSource(clip) }))
        MediaDiskCache.release()
        checkNotNull(MediaDiskCache.initialize(app))
        val again = session("again")
        val rewind = clip.size - 30 * second
        val expected = clip.copyOfRange(rewind, rewind + second)
        assertArrayEquals(expected, read(again, rewind, second, upstream = offline))
        assertEquals(0, attempts.get())
        assertEquals(second.toLong(), MediaDiskCache.stats().otherSession)

        val changed = session("hd").copy(diskCacheKey = "b".repeat(64))
        assertThrows(IOException::class.java) { read(changed, rewind, second, upstream = offline) }
        assertTrue(attempts.get() > 0)
        val online = DataSource.Factory { ByteArrayDataSource(hd) }
        assertArrayEquals(hd.copyOfRange(rewind, rewind + second), read(changed, rewind, second, upstream = online))
        assertArrayEquals(expected, read(again, rewind, second, upstream = offline))
    }

    @Test fun unverifiedStreamsAndManifestsCannotShareAContentKey() {
        val a = session("one")
        val b = session("two")
        fun key(s: PlaySession, url: String = s.streamUrl, audio: Boolean = false) =
            vodCacheKeys(s, audio).buildCacheKey(DataSpec(Uri.parse(url)))
        assertEquals(key(a), key(b))
        assertNotEquals(key(a.copy(diskCacheKey = "")), key(b.copy(streamUrl = a.streamUrl, diskCacheKey = "")))
        assertNotEquals(key(a.copy(diskCacheKey = "bad")), key(b.copy(diskCacheKey = "bad")))
        assertNotEquals(key(a), key(a, a.streamUrl + "?other"))
        val audio = a.copy(audioUrl = "https://cdn/audio", audioDiskCacheKey = a.diskCacheKey)
        assertNotEquals(key(audio), key(audio, audio.audioUrl, true))
        for (type in listOf("hls", "dash")) {
            val manifest = a.copy(streamType = type)
            assertNotEquals(key(a), key(manifest))
            assertNotEquals(key(manifest, "https://cdn/1"), key(manifest, "https://cdn/2"))
            assertNotEquals(key(manifest), key(manifest.copy(sessionId = "new")))
        }
        assertNotEquals(key(a), key(a.copy(isLive = true)))
    }

    @Test fun uncertifiedAndManifestSessionsBypassDiskCache() = runBlocking {
        val disk = checkNotNull(MediaDiskCache.initialize(app))
        val unverified = session("no-key").copy(diskCacheKey = "")
        val hls = session("hls-1").copy(streamType = "hls")
        val dash = session("dash-1").copy(streamType = "dash")
        for (s in listOf(unverified, hls, dash)) {
            assertTrue("expected bypass for ${s.sessionId}", MediaDiskCache.wrapForVod(upstream, s) === upstream)
        }
        assertEquals(0L, disk.cacheSpace)
        assertTrue(disk.keys.isEmpty())
    }

    @Test fun prefetchCancellationTriggersOnCancelCallback() = runBlocking {
        checkNotNull(MediaDiskCache.initialize(app))
        val started = kotlinx.coroutines.CompletableDeferred<Unit>()
        val cancelInvoked = java.util.concurrent.atomic.AtomicBoolean(false)
        val latch = java.util.concurrent.CountDownLatch(1)
        val blockingUpstream = DataSource.Factory {
            object : DataSource by ByteArrayDataSource(data) {
                override fun open(dataSpec: DataSpec): Long {
                    started.complete(Unit)
                    latch.await(5, java.util.concurrent.TimeUnit.SECONDS)
                    throw IOException("aborted")
                }
            }
        }
        val job = async(Dispatchers.IO) {
            MediaDiskCache.prefetchProgressiveHead(app, blockingUpstream, session("cancel-test"), 16_384) {
                cancelInvoked.set(true)
                latch.countDown()
            }
        }
        started.await()
        job.cancel()
        runCatching { job.await() }
        assertTrue("expected onCancel hook to fire when prefetch job is cancelled", cancelInvoked.get())
    }

    @Test fun clearWithContextRemovesColdCacheBeforeInitialize() = runBlocking {
        MediaDiskCache.release()
        val coldDir = File(app.cacheDir, "media-cache")
        coldDir.mkdirs()
        val staleFile = File(coldDir, "stale.exo")
        staleFile.writeBytes(ByteArray(1024) { 1 })
        assertTrue(staleFile.exists())

        MediaDiskCache.clear(app)
        assertFalse("expected cold media-cache directory to be removed even before initialize()", coldDir.exists())
    }
}
