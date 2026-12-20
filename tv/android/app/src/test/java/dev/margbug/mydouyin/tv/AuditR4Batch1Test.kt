package dev.margbug.mydouyin.tv

import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.player.PlaybackController
import okhttp3.HttpUrl.Companion.toHttpUrl
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AuditR4Batch1Test {
    @Test
    fun imageUrlRebindsStaleLoopbackPortWithoutDoubleWrapping() {
        val client = CoreClient(CoreEndpoint(apiBaseUrl = "http://127.0.0.1:52002", mediaBaseUrl = "http://127.0.0.1:52003", token = "fresh-tok"))
        val ck = "a".repeat(64)
        val stale = "http://127.0.0.1:41001/api/v1/image?cache=thumb-v1&ck=$ck&cover=7276384138653862966&source=hongguo&token=old-tok"
        val rebound = client.imageUrl(stale, Mode.HONGGUO).toHttpUrl()

        assertEquals(52002, rebound.port)
        assertEquals("/api/v1/image", rebound.encodedPath)
        assertNull(rebound.queryParameter("url"))
        assertNull(rebound.queryParameter("token"))
        assertEquals("thumb-v1", rebound.queryParameter("cache"))
        assertEquals(ck, rebound.queryParameter("ck"))
        assertEquals("7276384138653862966", rebound.queryParameter("cover"))
        assertEquals("hongguo", rebound.queryParameter("source"))
    }

    @Test
    fun bufferBudgetSeparates32BitHighRamTvFrom2GbLowRamBox() {
        val mib = 1024L * 1024L
        val (lowTarget, lowBack) = PlaybackController.bufferBudgetFor(
            isLowRamDevice = false,
            totalMemBytes = 2_000L * mib,
            is64Bit = false,
        )
        assertEquals(PlaybackController.LOW_RAM_TARGET_BUFFER_BYTES, lowTarget)
        assertEquals(PlaybackController.LOW_RAM_VOD_BACK_BUFFER_MS, lowBack)

        val (braviaTarget, braviaBack) = PlaybackController.bufferBudgetFor(
            isLowRamDevice = false,
            totalMemBytes = 3_500L * mib,
            is64Bit = false,
        )
        assertEquals(PlaybackController.BIT32_HIGH_RAM_TARGET_BUFFER_BYTES, braviaTarget)
        assertEquals(PlaybackController.BIT32_HIGH_RAM_VOD_BACK_BUFFER_MS, braviaBack)

        val (defTarget, defBack) = PlaybackController.bufferBudgetFor(
            isLowRamDevice = false,
            totalMemBytes = 4_000L * mib,
            is64Bit = true,
        )
        assertEquals(PlaybackController.DEFAULT_TARGET_BUFFER_BYTES, defTarget)
        assertEquals(PlaybackController.VOD_BACK_BUFFER_MS, defBack)
        assertTrue(braviaTarget > lowTarget)
        assertFalse(lowBack >= PlaybackController.VOD_BACK_BUFFER_MS)
    }
}
