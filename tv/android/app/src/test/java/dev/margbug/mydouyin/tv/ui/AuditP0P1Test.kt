package dev.margbug.mydouyin.tv.ui

import coil3.request.ImageRequest
import dev.margbug.mydouyin.tv.player.Cue
import dev.margbug.mydouyin.tv.player.CueTrack
import dev.margbug.mydouyin.tv.player.PlaybackController
import okhttp3.HttpUrl.Companion.toHttpUrl
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28])
class AuditP0P1Test {
    @Test fun thirtyTwoBitTvUsesLowRamPlaybackBudgetEvenWith4GbRam() {
        val mib = 1024L * 1024L
        assertTrue(
            PlaybackController.isLowRamBudget(
                isLowRamDevice = false,
                totalMemBytes = 4_000L * mib,
                is64Bit = false,
            ),
        )
        assertEquals(
            PlaybackController.LOW_RAM_TARGET_BUFFER_BYTES,
            PlaybackController.targetBufferBytes(true),
        )
    }

    @Test fun cueTrackComputesExactNextBoundaryDelay() {
        val track = CueTrack(
            cues = listOf(
                Cue(startMs = 1_000L, endMs = 3_200L, lines = listOf("first")),
                Cue(startMs = 5_000L, endMs = 7_000L, lines = listOf("second")),
            ),
            bilingual = false,
        )
        assertEquals(1_000L, track.nextChangeDelayMs(0L))
        assertEquals(1_200L, track.nextChangeDelayMs(2_000L))
        assertEquals(1_500L, track.nextChangeDelayMs(3_200L)) // capped at maxDelayMs (1500ms)
        assertEquals(500L, track.nextChangeDelayMs(4_500L))
    }

    @Test fun coverRequestDoesNotDuplicatePrefetchQueryParam() {
        val ctx = RuntimeEnvironment.getApplication()
        val digest = "f".repeat(64)
        val url = "http://127.0.0.1:8111/api/v1/image?cache=thumb-v1&source=bili&cover=BV1xx&ck=$digest&prefetch=1&token=t"
        val req = coverRequest(ctx, url, 0, 0, speculative = true) as ImageRequest
        val dataUrl = (req.data as String).toHttpUrl()
        assertEquals(listOf("1"), dataUrl.queryParameterValues("prefetch"))
    }
}
