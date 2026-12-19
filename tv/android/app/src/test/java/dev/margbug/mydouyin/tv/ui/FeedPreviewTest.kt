package dev.margbug.mydouyin.tv.ui

import dev.margbug.mydouyin.tv.core.Mode
import org.junit.Assert.*
import org.junit.Test

class FeedPreviewTest {
    @Test fun sharedCatalogKeepsIndependentNavigation() {
        assertEquals(catalogFeedKey(Mode.HONGGUO, "recommend"), catalogFeedKey(Mode.HONGGUO, "discover"))
        assertNotEquals(catalogFeedKey(Mode.HONGGUO, "comic"), catalogFeedKey(Mode.HONGGUO, "discover"))
        assertTrue(supportsFeedPreview(Mode.HONGGUO, "comic"))
        assertFalse(supportsFeedPreview(Mode.HONGGUO, "track"))
        assertFalse(supportsFeedPreview(Mode.BILI, "mine"))
        assertFalse(supportsFeedPreview(Mode.YOUTUBE, "subs"))
        assertFalse(supportsFeedPreview(Mode.TVBOX, "disk"))
        assertFalse(supportsFeedPreview(Mode.DONGPIAN, "short"))
    }

    @Test fun localCoverMatchesOnlyPublicDigest() {
        val key = "c".repeat(64)
        assertEquals(stableCoverKey("http://127.0.0.1/api/v1/image?ck=$key", 123), stableCoverKey("cached-cover:$key", 123))
        assertNull(stableCoverKey("cached-cover:bad", 123))
    }
}
