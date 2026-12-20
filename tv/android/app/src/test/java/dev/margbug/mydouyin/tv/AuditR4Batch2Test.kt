package dev.margbug.mydouyin.tv

import dev.margbug.mydouyin.tv.player.WatchNextManager
import dev.margbug.mydouyin.tv.ui.coverMemoryBucket
import dev.margbug.mydouyin.tv.ui.nonCkProxyCacheIdentity
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AuditR4Batch2Test {
    @Test
    fun coverMemoryBucketSeparatesSmallAvatarsFromMediumGridCovers() {
        assertEquals("s", coverMemoryBucket(128, 128, speculative = false))
        assertEquals("s", coverMemoryBucket(256, 144, speculative = false))
        assertEquals("m", coverMemoryBucket(320, 180, speculative = false))
        assertEquals("m", coverMemoryBucket(640, 360, speculative = false))
        assertEquals("l", coverMemoryBucket(1280, 720, speculative = false))
        assertEquals("orig", coverMemoryBucket(0, 0, speculative = false))
    }

    @Test
    fun pluginIconUrlGetsPortIndependentCacheIdentity() {
        val a = nonCkProxyCacheIdentity("http://127.0.0.1:41234/api/v1/plugins/tvbox/icon?token=aaa")
        val b = nonCkProxyCacheIdentity("http://127.0.0.1:59876/api/v1/plugins/tvbox/icon?token=bbb")
        assertNotNull(a)
        assertNotNull(b)
        assertEquals(a!!.memoryKey, b!!.memoryKey)
        assertEquals(a.diskKey, b.diskKey)
    }

    @Test
    fun watchNextNegativeCacheSentinelPreventsRepeatMisses() {
        WatchNextManager.clearProgramIdCache()
        WatchNextManager.putAbsentProgramId("douyin:short1")
        assertTrue(WatchNextManager.isCachedAbsent("douyin:short1"))
        assertNull(WatchNextManager.getCachedProgramId("douyin:short1"))
    }
}
