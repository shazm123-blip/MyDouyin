package dev.margbug.mydouyin.tv.player

import android.content.ContextWrapper
import android.os.Looper
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.graphics.luminance
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.datasource.DataSource
import androidx.media3.datasource.DefaultDataSource
import androidx.media3.exoplayer.LoadControl
import androidx.media3.exoplayer.analytics.PlayerId
import androidx.media3.exoplayer.source.MediaSource
import androidx.media3.exoplayer.source.SinglePeriodTimeline
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.ui.designsystem.PorcelainLightTokens
import java.io.File
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28])
class PlaybackCachingAndPerfTest {
    @Test
    fun liveAndVodShareStartupAndRebufferThresholdsButNotBackBuffer() {
        val tiers = listOf(
            Triple(true, false, 2_000_000L),
            Triple(false, false, 4_000_000L),
            Triple(false, true, 10_000_000L),
        )
        for ((lowRam, is64Bit, backBufferUs) in tiers) for (live in listOf(true, false)) {
            val load = PlaybackController.createLoadControl(
                isLive = live, isLowRamDevice = lowRam, totalMemBytes = 4_000L * 1024 * 1024, is64Bit = is64Bit,
            )
            val item = MediaItem.fromUri("https://example.test/stream")
            val timeline = SinglePeriodTimeline(60_000_000L, true, live, live, null, item)
            val period = MediaSource.MediaPeriodId(timeline.getUidOfPeriod(0))
            val id = PlayerId("test")
            load.onPrepared(id)
            try {
                fun starts(bufferedMs: Long, rebuffering: Boolean) = load.shouldStartPlayback(
                    LoadControl.Parameters(
                        id, timeline, period,
                        0L, bufferedMs * 1_000L, 1f, true, rebuffering, C.TIME_UNSET, C.TIME_UNSET,
                    ),
                )
                assertFalse(starts(499, false))
                assertTrue(starts(500, false))
                assertFalse(starts(1_499, true))
                assertTrue(starts(1_500, true))
                assertEquals(if (live) 0L else backBufferUs, load.getBackBufferDurationUs(id))
            } finally {
                load.onReleased(id)
            }
        }
    }

    @Test
    fun lowRamBudgetUsesTotalMemWhenFlagIsUnset() {
        val mib = 1024L * 1024L
        fun targetMiB(ram: Long, is64Bit: Boolean, lowRam: Boolean = false) =
            PlaybackController.bufferBudgetFor(lowRam, ram * mib, is64Bit).first / mib
        for (is64Bit in listOf(false, true)) {
            assertEquals(16L, targetMiB(2_200, is64Bit))
            assertEquals(16L, targetMiB(4_000, is64Bit, lowRam = true))
            assertEquals(if (is64Bit) 32L else 24L, targetMiB(2_201, is64Bit))
            assertEquals(if (is64Bit) 32L else 24L, targetMiB(0, is64Bit))
        }
    }

    @Test
    fun parseLiveFrameDecodesSingleAndBatchedDanmakuFrames() {
        val single = PlaybackController.parseLiveFrame("""{"text":"hello","timeMs":1200}""")
        assertEquals(1, single.size)
        assertEquals("hello", single[0].text)

        val batch = PlaybackController.parseLiveFrame("""{"items":[{"text":"a","timeMs":100},{"text":"b","timeMs":200}]}""")
        assertEquals(2, batch.size)
        assertEquals(listOf("a", "b"), batch.map { it.text })

        assertTrue(PlaybackController.parseLiveFrame("not-json").isEmpty())
    }

    @Test
    fun porcelainLightTertiaryTextMeetsWcagAAOnSurfaceElevated() {
        val bg = PorcelainLightTokens.surfaceElevated
        val fg = PorcelainLightTokens.textTertiary.compositeOver(bg)
        val ratio = contrastRatio(fg, bg)
        assertTrue("expected contrast >= 4.5, got $ratio", ratio >= 4.5)
    }

    @Test
    fun buildingVodSourceNeverConsultsStorageOnMain() = runBlocking {
        val reads = AtomicInteger()
        val context = object : ContextWrapper(RuntimeEnvironment.getApplication()) {
            override fun getApplicationContext() = this
            override fun getCacheDir(): File {
                if (Looper.myLooper() == Looper.getMainLooper()) reads.incrementAndGet()
                return super.getCacheDir()
            }
        }
        try {
            MediaDiskCache.initialize(context)
            MediaDiskCache.wrapForVod(DefaultDataSource.Factory(context), session).createDataSource()
            assertEquals(0, reads.get())
        } finally {
            MediaDiskCache.release()
        }
    }

    private val session = PlaySession("session", Mode.BILI, "id", streamUrl = "http://127.0.0.1/video.mp4")

    @Test
    fun mediaDiskCacheWrapForVodReturnsUsableFactory() {
        val ctx = RuntimeEnvironment.getApplication()
        val upstream: DataSource.Factory = DefaultDataSource.Factory(ctx)
        val wrapped = MediaDiskCache.wrapForVod(upstream, session)
        assertNotNull(wrapped)
        assertNotNull(wrapped.createDataSource())
    }

    @Test
    fun mediaDiskCacheDisableSkipsCachingAndConfigureUpdatesLimit() = runBlocking {
        val ctx = RuntimeEnvironment.getApplication()
        val cacheableSession = PlaySession(
            "session-cacheable", Mode.BILI, "id",
            streamUrl = "http://127.0.0.1/video.mp4",
            streamType = "progressive",
            diskCacheKey = "a".repeat(64),
        )
        val upstream: DataSource.Factory = DefaultDataSource.Factory(ctx)
        try {
            MediaDiskCache.configure(enabled = false, maxBytes = 64L * 1024L * 1024L)
            assertFalse(MediaDiskCache.enabled)
            assertEquals(upstream, MediaDiskCache.wrapForVod(upstream, cacheableSession, context = ctx))
            assertEquals(null, MediaDiskCache.initialize(ctx))

            MediaDiskCache.configure(enabled = true, maxBytes = 256L * 1024L * 1024L)
            assertTrue(MediaDiskCache.enabled)
            assertEquals(256L * 1024L * 1024L, MediaDiskCache.maxCacheBytes)
            assertNotNull(MediaDiskCache.initialize(ctx))
            assertEquals(MediaDiskCache.ClearResult.Cleared, MediaDiskCache.clear(ctx))
        } finally {
            MediaDiskCache.configure(enabled = true, maxBytes = MediaDiskCache.MAX_CACHE_BYTES)
            MediaDiskCache.release()
        }
    }

    private fun contrastRatio(a: Color, b: Color): Double {
        val l1 = maxOf(a.luminance(), b.luminance())
        val l2 = minOf(a.luminance(), b.luminance())
        return (l1 + 0.05) / (l2 + 0.05)
    }
}
