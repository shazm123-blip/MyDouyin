package dev.margbug.mydouyin.tv.ui

import dev.margbug.mydouyin.tv.core.CoreEvent
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.Shelf
import org.junit.Assert.*
import org.junit.Test

class CatalogOrderTest {
    @Test fun tvPreviewFrameHasRequestAndPublicShelf() {
        val event = CoreEvent.parse("""{"type":"tvbox.preview","payload":{"requestId":"test","shelf":{"id":"disc-hot","title":"热门","items":[]}}}""")
        assertTrue(event is CoreEvent.TVBoxPreview)
        assertEquals("test", (event as CoreEvent.TVBoxPreview).requestId)
        assertEquals("disc-hot", event.shelf.id)
    }

    @Test fun keepFocusOrderAndUseLiveRowsAndCursor() {
        fun card(id: String) = MediaCard(source = Mode.HONGGUO, id = id, title = id)
        val old = listOf(card("two"), card("one"), card("removed"))
        val fresh = listOf(card("new"), card("one"), card("two").copy(title = "updated"))
        val preview = FeedPage(items = old, shelves = listOf(Shelf("rank", "old", items = old)))
        val page = FeedPage(items = fresh, nextCursor = "next", hasMore = true,
            shelves = listOf(Shelf("rank", "live", items = fresh)))
        val result = page.preservingOrder(preview)
        assertEquals(listOf("updated", "one", "new"), result.items.map { it.title })
        assertEquals(result.items, result.shelves.single().items)
        assertEquals("live", result.shelves.single().title)
        assertTrue(result.hasMore)
        assertEquals("next", result.nextCursor)
        assertEquals(page, page.preservingOrder(null))
        val live = page.copy(positionKey = "A")
        val pinned = live.preservingOrder(preview.copy(positionKey = "A"), true)
        assertEquals(listOf("updated", "one", "removed", "new"), pinned.items.map { it.title })
        assertEquals("next", pinned.nextCursor)
        assertEquals(result.items, live.preservingOrder(preview.copy(positionKey = "B"), true).items)
    }
}
