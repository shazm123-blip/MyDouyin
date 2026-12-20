package dev.margbug.mydouyin.tv.ui

import org.junit.Assert.*
import org.junit.Test

class SharedThumbnailTest {
    @Test fun onlyLocalVideoThumbnailsUseCoreStorage() {
        val key = "d".repeat(64)
        val live = "http://127.0.0.1:8111/api/v1/image?cache=thumb-v1&ck=$key&token=new"
        val preview = "$live&preview=1"
        assertEquals("live", coreThumbnailMode(live))
        assertEquals("preview", coreThumbnailMode(preview))
        assertNull(coreThumbnailMode(live.replace("127.0.0.1", "cdn.test")))
        assertNull(coreThumbnailMode(live.replace(key, "bad")))
        assertNull(coreThumbnailMode(live.replace("thumb-v1", "legacy")))
        assertNull(jpegFallbackCoverUrl(preview))
        assertNotNull(jpegFallbackCoverUrl(live))
    }

    @Test fun previewAndPreloadedMemoryKeysAlignWithLiveCard() {
        assertEquals("m", coverMemoryBucket(0, 0, speculative = true))
        assertEquals("m", coverMemoryBucket(320, 180, speculative = false))
        assertEquals("m", coverMemoryBucket(640, 360, speculative = false))
        assertEquals("l", coverMemoryBucket(1280, 720, speculative = false))
        assertEquals("orig", coverMemoryBucket(0, 0, speculative = false))
    }
}
