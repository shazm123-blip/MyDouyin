package dev.margbug.mydouyin.tv.ui

import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.CatalogJob
import dev.margbug.mydouyin.tv.core.CoreJson
import kotlinx.serialization.decodeFromString
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Shelf
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class FeedPreviewTest {
    @Test fun stagedJobsKeepTheForegroundFilter() {
        val jobs = CoreJson.decodeFromString<List<CatalogJob>>(
            """[{"mode":"renren","channel":"cat:CHANNEL_KR","secondary":true},
                {"mode":"bili","channel":"hot","filter":{"rid":"0"},"secondary":true}]""",
        )
        assertTrue(jobs.all { it.secondary && supportsFeedPreview(it.mode, it.channel) })
        assertTrue(jobs.first().filter.isEmpty())
        assertEquals(mapOf("rid" to "0"), jobs.last().filter)
    }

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

    @Test fun windowSkipsHistoryLiveAndRepeatedCovers() {
        fun card(id: String) = MediaCard(Mode.BILI, id, cover = id)
        val page = FeedPage(
            hero = card("hero"),
            shelves = listOf(Shelf("history", "", items = listOf(card("private")))),
            items = listOf(card("skip"), card("live").copy(isLive = true), card(""), card("hero"), card("b"), card("c")),
        )
        assertEquals(listOf("hero", "b"), page.warmCards(2, 1).map { it.id })
        assertEquals(10, halfwayPoint(21, 0))
        assertEquals(30, halfwayPoint(40, 20))
    }

    @Test fun parallelWarmupIsBoundedAndComplete() = runBlocking {
        var running = 0
        var peak = 0
        val visited = mutableListOf<Int>()
        (0..9).toList().warmParallel(3) {
            running++
            peak = maxOf(peak, running)
            delay(1)
            visited.add(it)
            running--
        }
        assertEquals(3, peak)
        assertEquals((0..9).toList(), visited.sorted())
    }

    @Test fun warmRecommendationOnlySharesItsOwnStablePreview() {
        val warm = DramaWarmup("active")
        val a = MediaCard(Mode.HONGGUO, "a")
        val b = MediaCard(Mode.HONGGUO, "b")
        assertTrue(warm.matches(Mode.HONGGUO, "discover", emptyMap()))
        assertTrue(warm.matches(Mode.HONGGUO, "recommend", emptyMap()))
        assertFalse(warm.matches(Mode.HONGGUO, "comic", emptyMap()))
        assertFalse(warm.matches(Mode.HONGGUO, "recommend", mapOf("sort" to "new")))
        warm.accept("old", listOf(a))
        assertNull(warm.preview)
        warm.accept("active", listOf(a))
        warm.accept("active", listOf(b, a))
        assertEquals(listOf(a), warm.preview?.items)
        warm.accept("active", listOf(a, b))
        assertEquals(listOf(a, b), warm.preview?.items)
        assertEquals(false, warm.preview?.hasMore)
    }
}
