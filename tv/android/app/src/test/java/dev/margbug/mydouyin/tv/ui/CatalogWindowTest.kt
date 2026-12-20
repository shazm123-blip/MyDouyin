package dev.margbug.mydouyin.tv.ui

import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.FilterGroup
import dev.margbug.mydouyin.tv.core.FilterOption
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.MediaCard
import org.junit.Assert.*
import org.junit.Test

class CatalogWindowTest {
    @Test fun scrollWhileRestoringKeepsRowsAndAdoptsLiveCursor() {
        val cards = (1..45).map { MediaCard(Mode.HONGGUO, it.toString()) }
        val old = FeedPage(positionKey = "comic", items = cards, needsCursor = true)
        val live = FeedPage(positionKey = "comic", items = cards.take(8).reversed(), nextCursor = "fresh", hasMore = true)
        val state = FeedState(load = Load.Ready(old), interacted = true, refreshing = true)
        val updated = state.refreshed(live.preservingOrder(old, keepRows = true)).load.valueOrNull
        assertEquals(cards, updated?.items)
        assertEquals("fresh", updated?.nextCursor)
        assertEquals(old, state.refreshed(live.copy(positionKey = "other")).load.valueOrNull)
    }

    @Test fun rerankedResultsReplaceOldSlotsWithoutLosingTheTail() {
        val rows = (1..20).map { MediaCard(Mode.HONGGUO, it.toString(), badge = "TOP $it") }
        val old = FeedPage(items = rows, positionKey = "chart")
        val fresh = old.copy(items = rows.take(10).toMutableList().apply {
            this[2] = this[2].copy(id = "21")
            this[9] = this[9].copy(id = "3")
        })
        val merged = fresh.preservingOrder(old, keepRows = true)
        assertEquals(rows.map { it.badge }, merged.items.map { it.badge })
        assertEquals("3", merged.items[9].id)
        assertEquals("21", merged.items[2].id)
        val moved = fresh.copy(items = fresh.items.dropLast(1) + fresh.items.last().copy(id = "13"))
        val overlap = moved.preservingOrder(old, keepRows = true)
        assertEquals((1..19).map { "TOP $it" }, overlap.items.map { it.badge })
        assertEquals("13", overlap.items[9].id)
    }

    @Test fun dramaRefreshAndLoadMoreKeepRanksAndLiveCursor() {
        val all = (1..45).map { MediaCard(Mode.HONGGUO, it.toString()) }
        val old = FeedPage(items = all, positionKey = "A", nextCursor = "old")
        val short = FeedPage(items = all.take(10) - all[2], positionKey = "A", nextCursor = "live", hasMore = true)
        val full = short.withCatalogTail(old)
        assertEquals(45, full.items.size)
        assertEquals("3", full.items[9].id)
        assertEquals("live", full.nextCursor)
        assertSame(short, short.withCatalogTail(old.copy(positionKey = "B")))
        val state = FeedState(load = Load.Ready(full), head = short, loadedAt = 10)
        assertTrue(state.reusable(Mode.HONGGUO, "discover", emptyMap(), 11))
        assertFalse(state.reusable(Mode.HONGGUO, "discover", emptyMap(), 900010))
    }

    @Test fun publicCatalogPolicyCoversAllTvProvidersExceptPrivateShelves() {
        for (mode in listOf(Mode.BILI, Mode.YOUTUBE, Mode.RENREN, Mode.DONGPIAN, Mode.HONGGUO, Mode.FANQIE)) {
            val ch = if (mode == Mode.HONGGUO || mode == Mode.FANQIE) "discover" else "home"
            assertTrue(reusableCatalog(mode, ch))
            val full = FeedPage(positionKey = "A", items = (1..45).map { MediaCard(mode, it.toString()) })
            val head = full.copy(items = full.items.take(9), nextCursor = "cursor")
            assertEquals(full.items, head.withCatalogTail(full).items)
            assertFalse(reusableCatalog(mode, "live"))
        }
        assertFalse(reusableCatalog(Mode.TVBOX, "discover"))
        assertFalse(reusableCatalog(Mode.YOUTUBE, "library"))
    }

    @Test fun navigationReusesFreshWindowsButNeverWrongFiltersOrLiveSources() {
        val page = FeedPage(nextCursor = "next", hasMore = true)
        val st = FeedState(load = Load.Ready(page), head = page, loadedAt = 10)
        for (mode in listOf(Mode.BILI, Mode.YOUTUBE, Mode.RENREN, Mode.DONGPIAN)) {
            assertTrue(st.reusable(mode, "home", emptyMap(), 11))
            assertFalse(st.reusable(mode, "home", mapOf("sort" to "1"), 11))
            assertFalse(st.reusable(mode, "home", emptyMap(), 900010))
        }
        assertFalse(st.reusable(Mode.TVBOX, "discover", emptyMap(), 11))
        assertFalse(st.reusable(Mode.YOUTUBE, "live", emptyMap(), 11))
        assertFalse(st.copy(load = Load.Ready(page.copy(warmFresh = true))).reusable(Mode.BILI, "home", emptyMap(), 11))
    }

    @Test fun discoveryPagesUseVisibleScreensAndShortRefreshIntervals() {
        for (mode in listOf(Mode.HONGGUO, Mode.FANQIE)) {
            assertTrue(usesCatalogWindow(mode, "discover"))
            assertTrue(FeedPage().missingCatalog(mode, "discover", emptyMap()))
            assertEquals(900_000L, catalogLifetimeMs(mode, "discover", emptyMap()))
            val w = CatalogWindow()
            assertEquals(CatalogWindow.Plan(55, 20, false), w.update(45, 10, 100, 0))
            assertEquals(CatalogWindow.Plan(90, 20, true), w.update(80, 10, 100, 900))
            assertEquals(CatalogWindow.Plan(100, 30, true), w.update(90, 10, 120, 1000))
        }
        assertTrue(usesCatalogWindow(Mode.HONGGUO, "recommend"))
        assertFalse(usesCatalogWindow(Mode.HONGGUO, "track"))
        assertFalse(usesCatalogWindow(Mode.FANQIE, "recent"))
        assertFalse(FeedPage().missingCatalog(Mode.FANQIE, "shelf", emptyMap()))
    }

    @Test fun categoryDirectoriesNeedNoCards() {
        val page = FeedPage(filters = listOf(FilterGroup("category", "分类", listOf(FilterOption("1", "科幻")))))
        val filter = mapOf("category" to "1")
        assertFalse(page.missingCatalog(Mode.FANQIE, "category", emptyMap()))
        assertTrue(page.missingCatalog(Mode.FANQIE, "category", filter))
        assertEquals(86_400_000L, catalogLifetimeMs(Mode.FANQIE, "category", emptyMap()))
        assertEquals(1_800_000L, catalogLifetimeMs(Mode.FANQIE, "category", filter))
    }

    @Test fun shortPageAndSlowCursor() {
        val window = CatalogWindow()
        assertFalse(window.update(0, 6, 25, 0)!!.fill)
        assertTrue(window.update(0, 10, 25, 100)!!.fill)
        assertFalse(window.update(0, 10, 30, 150)!!.fill)
        assertTrue(window.update(10, 10, 30, 200)!!.fill)
        assertTrue(window.update(10, 10, 40, 2200)!!.fill)
        assertFalse(window.update(10, 10, 50, 4200)!!.fill)
        assertEquals(20, window.update(10, 10, 50, 4300)!!.ahead)
    }

    @Test fun windows() {
        for (visible in listOf(3, 5, 9, 12, 30, 40)) {
            val window = CatalogWindow()
            assertNull(window.update(0, 0, 40, 0))
            assertTrue(window.update(0, visible, visible * 2, 1)!!.fill)
            assertFalse(window.update(0, visible, visible * 4, 5)!!.fill)
            assertFalse(window.update(visible, visible, visible * 4, 600)!!.fill)
            assertTrue(window.update(visible * 2, visible, visible * 4, 1200)!!.fill)
            assertEquals(visible * 3, window.update(visible * 3, visible, 200, 1300)!!.ahead)
            val outstanding = visible * 7 > 200
            val slow = window.update(visible * 3, visible, 200, 2100)!!
            assertEquals(outstanding, slow.fill)
            assertEquals(visible * (if (outstanding) 3 else 2), slow.ahead)
            assertFalse(window.update(visible * 3, visible, visible * 7, 2200)!!.fill)
            assertEquals(visible * 2, window.update(visible * 3, visible, visible * 7, 2300)!!.ahead)
            assertEquals(80, window.update(0, 40, 200, 3000)!!.ahead)
        }
    }

    @Test fun deferredRefreshAfterInteractionIsNotReusedAsStale() {
        val stale = FeedPage(positionKey = "home", items = listOf(MediaCard(Mode.BILI, "old")), hasMore = true, nextCursor = "c1")
        val fresh = FeedPage(positionKey = "home", items = listOf(MediaCard(Mode.BILI, "new")), hasMore = true, nextCursor = "c2")
        val now = 1_000_000L
        val state = FeedState(load = Load.Ready(stale), head = stale, interacted = true, refreshing = true, loadedAt = now)
        val afterDeferred = state.refreshed(fresh).copy(loadedAt = now)
        // Because user interacted, visible load stayed on stale while head updated to fresh.
        assertEquals("old", afterDeferred.load.valueOrNull?.items?.first()?.id)
        assertEquals("new", afterDeferred.head?.items?.first()?.id)
        assertFalse(afterDeferred.reusable(Mode.BILI, "home", emptyMap(), now + 1000L))
    }

    @Test fun pageWindowStableSlotPreventsDuplicateRankBadgesPastCardLimit() {
        var window = (1..CARD_LIMIT).map { MediaCard(Mode.HONGGUO, it.toString(), badge = "TOP $it") }.cardWindow()
        val page1Offset = window.stableSlot(window.lastIndex) + 1
        assertEquals(CARD_LIMIT, page1Offset)
        val extra1 = (1..10).map { MediaCard(Mode.HONGGUO, "${CARD_LIMIT + it}", badge = "TOP ${page1Offset + it}") }
        window = window.appendFresh(extra1, CARD_LIMIT)
        assertEquals(CARD_LIMIT, window.size)
        val page2Offset = window.stableSlot(window.lastIndex) + 1
        assertEquals(CARD_LIMIT + 10, page2Offset)
    }

    @Test fun feedPageParsesCachedAtFromCoreJson() {
        val decoded = dev.margbug.mydouyin.tv.core.CoreJson.decodeFromString(
            FeedPage.serializer(),
            """{"positionKey":"home","cachedAt":1700000123,"items":[]}""",
        )
        assertEquals(1700000123L, decoded.cachedAt)
    }
}
