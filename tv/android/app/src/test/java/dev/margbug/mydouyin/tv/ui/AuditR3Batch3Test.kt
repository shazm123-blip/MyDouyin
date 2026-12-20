package dev.margbug.mydouyin.tv.ui

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [33])
class AuditR3Batch3Test {
    @Test
    fun fastHexMatchesStandardLowercaseHex() {
        val bytes = byteArrayOf(0x00, 0x0a, 0x7f, 0x80.toByte(), 0xff.toByte())
        assertEquals("000a7f80ff", bytes.toFastHex())
    }

    @Test
    fun qrBitmapUsesCompactMinimalBitMatrixWhenZeroSize() {
        val bmp = qrBitmap("https://example.com/pair?token=abc", 0)
        assertNotNull(bmp)
        assertTrue("minimal QR matrix should stay compact (< 100px), got ${bmp!!.width}", bmp.width in 21..99)
        assertEquals(bmp.width, bmp.height)
    }
}
