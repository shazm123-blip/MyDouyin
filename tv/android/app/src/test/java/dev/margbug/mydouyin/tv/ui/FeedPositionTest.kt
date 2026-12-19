package dev.margbug.mydouyin.tv.ui

import dev.margbug.mydouyin.tv.core.TvSettings
import org.junit.Assert.*
import org.junit.Test

class FeedPositionTest {
    @Test fun positionFollowsIdAndExpires() {
        val anchor = FeedAnchor(123, positionDigest("book-private"), 1, 23)
        assertFalse(anchor.encode().contains("book-private"))
        assertEquals(anchor, FeedAnchor.decode(anchor.encode()))
        assertNull(FeedAnchor.decode("corrupt"))
        assertEquals(1 to 23, anchor.target(listOf("a", "book-private"), 124))
        assertEquals(0 to 0, anchor.target(listOf("book-private", "a"), 124))
        assertEquals(0 to 0, anchor.target(listOf("a"), 124))
        assertNull(anchor.target(emptyList(), 124))
        assertNull(anchor.target(listOf("a"), 122))
        assertNull(anchor.target(listOf("a"), 123 + 86_400_000L))
    }

    @Test fun balancedBudgetAndChoices() {
        assertEquals(512, TvSettings().cacheMiB)
        assertTrue(TvSettings().adaptiveCache)
        assertFalse(TvSettings().copy(adaptiveCache = false).adaptiveCache)
        assertTrue(512 in generalCacheOptions)
        assertEquals(256, generalCacheOptions.first())
        assertEquals(8192, generalCacheOptions.last())
    }
}
