package dev.margbug.mydouyin.tv.ui

import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PosterWarmResult
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Test

class CatalogCoverWarmTest {
    @Test fun onlySuccessfulPostersDeduplicateUntilExpiryOrCacheClear() = runBlocking {
        var time = 0L
        val receipts = PosterReceipts { time }
        val card = MediaCard(Mode.HONGGUO, "drama")
        receipts.request(card) {
            assertEquals(false, receipts.wanted(card))
            PosterWarmResult.FAILED
        }
        assertEquals(true, receipts.wanted(card))
        receipts.request(card) { PosterWarmResult.STORED }
        assertEquals(false, receipts.wanted(card.copy(cover = "new URL")))
        time += 60_000
        assertEquals(true, receipts.wanted(card))
        receipts.request(card) { PosterWarmResult.STORED }
        receipts.clear()
        assertEquals(true, receipts.wanted(card))
    }

    @Test fun usageSnapshotInvalidatesOnClearBudgetAndExpiry() = runBlocking {
        var time = 0L
        var scans = 0
        val snapshots = CacheUsageSnapshots { time }
        val initial = CacheUsageKey(0, null, null, 512, false)
        suspend fun read(key: CacheUsageKey) = snapshots.read(key) {
            CacheUsage("cached", (++scans).toString())
        }
        assertEquals("1", read(initial).video)
        assertEquals("1", read(initial).video)
        val cleared = initial.copy(version = 1)
        assertEquals("2", read(cleared).video)
        time += 5_001
        assertEquals("3", read(cleared).video)
        assertEquals("4", read(cleared.copy(cacheMiB = 768)).video)
    }

    private val video = MediaCard(Mode.BILI, "42", cover =
        "http://127.0.0.1:1234/api/v1/image?cache=thumb-v1&source=bili&cover=42&ck=" + "a".repeat(64))

    @Test fun secondaryUsesReceiptsAndPrimaryStillDecodes() = runBlocking {
        for (primary in listOf(true, false)) {
            var decoded = 0
            var stored = 0
            warmLaunchCovers(List(12) { video }, primary, { true },
                { stored++; PosterWarmResult.STORED }, { decoded++ })
            assertEquals(if (primary) 12 else 0, decoded)
            assertEquals(if (primary) 0 else 12, stored)
        }
    }

    @Test fun localPreviewsAndLiveArtworkDoNotFetch() = runBlocking {
        val other = video.copy(cover = "https://example.org/other")
        val decoded = mutableListOf<MediaCard>()
        warmLaunchCovers(listOf(video.copy(cover = video.cover + "&preview=1"),
            video.copy(isLive = true), video.copy(source = Mode.HONGGUO), other),
            false, { true }, { error("unexpected fetch") }, { decoded += it })
        assertEquals(listOf(other), decoded)
    }

    @Test fun quotaFailureAndForegroundTakeoverStopDispatch() = runBlocking {
        for ((outcome, expected) in listOf(PosterWarmResult.QUOTA to 1, PosterWarmResult.FAILED to 3,
            PosterWarmResult.REFRESHING to 5)) {
            var calls = 0
            warmLaunchCovers(List(12) { video }, false, { calls < 5 },
                { calls++; outcome }, { error("unexpected decode") })
            assertEquals(expected, calls)
        }
    }
}
