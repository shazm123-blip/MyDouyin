package dev.margbug.mydouyin.tv.ui

import coil3.request.CachePolicy
import coil3.request.ImageRequest
import dev.margbug.mydouyin.tv.core.CoreClient
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [33])
class AuditR3Batch2Test {
    @Test
    fun okHttpDispatcherLimitsBoundConcurrencyOn32BitDevices() {
        val (req64, perHost64) = CoreClient.defaultHttpDispatcherLimits(is64Bit = true)
        val (req32, perHost32) = CoreClient.defaultHttpDispatcherLimits(is64Bit = false)
        assertEquals(64 to 32, req64 to perHost64)
        assertEquals(24 to 12, req32 to perHost32)
        assertTrue(req32 < req64 && perHost32 < perHost64)

        val (media64, mediaHost64) = CoreClient.mediaHttpDispatcherLimits(is64Bit = true)
        val (media32, mediaHost32) = CoreClient.mediaHttpDispatcherLimits(is64Bit = false)
        assertEquals(32 to 16, media64 to mediaHost64)
        assertEquals(16 to 8, media32 to mediaHost32)
        assertTrue(media32 < media64 && mediaHost32 < mediaHost64)
    }

    @Test
    fun coverRequestDisablesMemoryCacheWriteForSecondaryBackgroundWarmup() {
        val ctx = RuntimeEnvironment.getApplication()
        val url = "http://127.0.0.1:41234/api/v1/image?source=bili&cover=BV1xx411c7mD&cache=thumb-v1&ck=abcdef"
        val diskOnly = coverRequest(ctx, url, 0, 0, speculative = true, memoryWrite = false) as ImageRequest
        val withRam = coverRequest(ctx, url, 0, 0, speculative = true, memoryWrite = true) as ImageRequest

        assertEquals(CachePolicy.DISABLED, diskOnly.memoryCachePolicy)
        assertEquals(CachePolicy.ENABLED, withRam.memoryCachePolicy)
    }
}
