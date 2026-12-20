package dev.margbug.mydouyin.tv.player

import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Test

class WatchNextManagerTest {
    @After
    fun cleanUp() {
        WatchNextManager.clearProgramIdCache()
    }

    @Test
    fun programIdCacheIsBoundedLRU() {
        WatchNextManager.clearProgramIdCache()
        val limit = WatchNextManager.MAX_PROGRAM_ID_CACHE
        for (i in 1..(limit + 40)) {
            WatchNextManager.putCachedProgramId("bili:BV$i", i.toLong())
        }
        assertEquals(limit, WatchNextManager.cachedProgramIdCount())
        assertNull("oldest entry should be evicted", WatchNextManager.getCachedProgramId("bili:BV1"))
        assertNotNull("newest entry should remain", WatchNextManager.getCachedProgramId("bili:BV${limit + 40}"))
    }
}
