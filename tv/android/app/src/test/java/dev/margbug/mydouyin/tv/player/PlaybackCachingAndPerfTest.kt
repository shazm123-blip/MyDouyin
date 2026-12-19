package dev.margbug.mydouyin.tv.player

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.graphics.luminance
import androidx.media3.datasource.DataSource
import androidx.media3.datasource.DefaultDataSource
import dev.margbug.mydouyin.tv.ui.designsystem.PorcelainLightTokens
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
    fun lowRamBudgetUsesTotalMemWhenFlagIsUnset() {
        val mib = 1024L * 1024L
        assertTrue(PlaybackController.isLowRamBudget(isLowRamDevice = false, totalMemBytes = 2_000L * mib))
        assertFalse(PlaybackController.isLowRamBudget(isLowRamDevice = false, totalMemBytes = 4_000L * mib))
        assertTrue(PlaybackController.isLowRamBudget(isLowRamDevice = true, totalMemBytes = 4_000L * mib))
        assertFalse(PlaybackController.isLowRamBudget(isLowRamDevice = false, totalMemBytes = 0L))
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
    fun mediaDiskCacheWrapForVodReturnsUsableFactory() {
        val ctx = RuntimeEnvironment.getApplication()
        val upstream: DataSource.Factory = DefaultDataSource.Factory(ctx)
        val wrapped = MediaDiskCache.wrapForVod(ctx, upstream)
        assertNotNull(wrapped)
        assertNotNull(wrapped.createDataSource())
    }

    private fun contrastRatio(a: Color, b: Color): Double {
        val l1 = maxOf(a.luminance(), b.luminance())
        val l2 = minOf(a.luminance(), b.luminance())
        return (l1 + 0.05) / (l2 + 0.05)
    }
}
