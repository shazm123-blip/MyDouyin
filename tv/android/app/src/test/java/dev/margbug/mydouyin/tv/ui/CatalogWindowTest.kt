package dev.margbug.mydouyin.tv.ui

import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.FilterGroup
import dev.margbug.mydouyin.tv.core.FilterOption
import dev.margbug.mydouyin.tv.core.Mode
import org.junit.Assert.*
import org.junit.Test

class CatalogWindowTest {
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
}
