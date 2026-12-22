package dev.margbug.mydouyin.tv.ui

import android.app.Application
import android.content.ComponentCallbacks2
import androidx.media3.common.util.UnstableApi
import androidx.test.core.app.ApplicationProvider
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.image.HeifDecoder
import dev.margbug.mydouyin.tv.player.MediaDiskCache
import dev.margbug.mydouyin.tv.player.shouldShowTvPlayerClock
import kotlinx.coroutines.runBlocking
import okio.Buffer
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@OptIn(UnstableApi::class)
@Suppress("DEPRECATION")
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28])
class AuditPerfP2P3Test {
    @Test fun galleryPhotoDecodeBoundsCaps32BitDevices() {
        assertEquals(960 to 960, galleryPhotoDecodeBounds(is64Bit = false))
        assertEquals(1280 to 1280, galleryPhotoDecodeBounds(is64Bit = true))
        assertEquals(960 to 540, heroBackdropDecodeBounds(is64Bit = false, displayWidthPx = 3840))
        assertEquals(1280 to 720, heroBackdropDecodeBounds(is64Bit = true, displayWidthPx = 3840))
    }

    @Test fun packVisibleRangeRoundTripsWithoutAllocatingLists() {
        assertEquals(EMPTY_VISIBLE_RANGE, packVisibleRange(-1, 5))
        assertEquals(EMPTY_VISIBLE_RANGE, packVisibleRange(0, 0))
        val packed = packVisibleRange(42, 18)
        assertEquals(42, unpackRangeFirst(packed))
        assertEquals(18, unpackRangeCount(packed))
    }

    @Test fun tvPlayerClockStopsWhenActivityStopped() {
        assertTrue(shouldShowTvPlayerClock(TvPlayerClockMode.ALWAYS, chromeVisible = false, activityStopped = false))
        assertFalse(shouldShowTvPlayerClock(TvPlayerClockMode.ALWAYS, chromeVisible = false, activityStopped = true))
        assertFalse(shouldShowTvPlayerClock(TvPlayerClockMode.WITH_CONTROLS, chromeVisible = true, activityStopped = true))
    }

    @Test fun heifDecoderReadsSmallPayloadInMemoryAndLeavesOversizedUntouched() {
        val smallPayload = ByteArray(1024) { (it % 127).toByte() }
        val smallBuf = Buffer().write(smallPayload)
        val read = HeifDecoder.readSmallInMemoryBytes(smallBuf, maxBytes = 4096)
        assertNotNull(read)
        assertArrayEquals(smallPayload, read)

        val largePayload = ByteArray(5000) { (it % 97).toByte() }
        val largeBuf = Buffer().write(largePayload)
        val skipped = HeifDecoder.readSmallInMemoryBytes(largeBuf, maxBytes = 4096)
        assertNull(skipped)
        // Oversized payload must remain completely unconsumed for file() fallback.
        assertEquals(5000L, largeBuf.size)
        assertArrayEquals(largePayload, largeBuf.readByteArray())
    }

    @Test fun trimMemoryClearsReplyThreadsAndInactiveLiveList() {
        val app = ApplicationProvider.getApplicationContext<Application>()
        if (app.applicationInfo.nativeLibraryDir == null) {
            app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        }
        val vm = AppViewModel(app)
        try {
            vm.replyThreads = ReplyThreads(
                sessionKey = "s1",
                threads = mapOf(
                    "root-1:0" to ReplyThread(expanded = true),
                ),
            )
            vm.liveList = LiveList(
                groups = listOf("CCTV" to listOf(MediaCard(id = "ch1", source = Mode.TVBOX, title = "CCTV-1"))),
                index = 0,
            )

            vm.trimMemory(ComponentCallbacks2.TRIM_MEMORY_RUNNING_LOW)

            assertTrue(vm.replyThreads.threads.isEmpty())
            assertNull(vm.liveList)
        } finally {
            vm.playback.close()
        }
    }

    @Test fun mediaDiskCacheConfigureSerializesReopenBehindRetiringStore() = runBlocking {
        val app = ApplicationProvider.getApplicationContext<Application>()
        MediaDiskCache.release()
        try {
            MediaDiskCache.configure(enabled = true, maxBytes = 64L * 1024L * 1024L)
            val first = MediaDiskCache.initialize(app)
            assertNotNull(first)

            // Rapidly reconfiguring cache size must wait for the previous SimpleCache lock to release
            // instead of failing open() with a SimpleCache directory-lock collision.
            MediaDiskCache.configure(enabled = true, maxBytes = 32L * 1024L * 1024L)
            val second = MediaDiskCache.initialize(app)
            assertNotNull(second)

            MediaDiskCache.configure(enabled = true, maxBytes = 48L * 1024L * 1024L)
            val third = MediaDiskCache.initialize(app)
            assertNotNull(third)
        } finally {
            MediaDiskCache.configure(enabled = true, maxBytes = MediaDiskCache.MAX_CACHE_BYTES)
            MediaDiskCache.release()
        }
    }
}
