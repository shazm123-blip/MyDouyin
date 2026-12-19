package dev.margbug.mydouyin.tv.ui

import dev.margbug.mydouyin.tv.core.Comment
import dev.margbug.mydouyin.tv.core.CommentPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class ListWindowTest {
    private fun card(id: Int) = MediaCard(Mode.YOUTUBE, id.toString())

    @Test fun twoHundredPagesKeepQueueBoundedAndCrossEveryPageInOrder() {
        var queue = PlaybackQueue(listOf(card(0)), 0, "youtube/home")
        repeat(200) { page ->
            val start = page * 20
            queue = queue.append((start..start + 20).map(::card))
            assertEquals(card(start), queue.current)
            assertTrue("retained ${queue.cards.size} cards", queue.cards.size <= 240)
            if (page > 0) assertEquals(card(start - 1), queue.step(-1)?.current)
            repeat(20) { offset ->
                queue = checkNotNull(queue.step(1))
                assertEquals(card(start + offset + 1), queue.current)
            }
        }
    }

    @Test fun latePageAfterRewindKeepsNeighborsOfCurrentCard() {
        val initial = (0 until CARD_LIMIT).map(::card)
        val queue = PlaybackQueue(initial, 7, "youtube/home").append((240..259).map(::card))
        assertEquals(CARD_LIMIT, queue.cards.size)
        assertEquals(card(7), queue.current)
        assertEquals(card(6), queue.step(-1)?.current)
        assertEquals(card(8), queue.step(1)?.current)
        assertEquals(card(259), queue.cards.last())
    }

    @Test fun twoHundredCommentPagesKeepNewestRowsAndStopAtRepeatedCursor() {
        var page = CommentPage()
        repeat(200) { n ->
            val rows = (n * 20..n * 20 + 20).map { Comment(it.toString()) }
            page = mergeCommentPage(page, CommentPage(rows, "cursor-$n", true))
            assertTrue("retained ${page.items.size} comments", page.items.size <= 200)
            assertEquals((n * 20 + 20).toString(), page.items.last().id)
        }
        assertEquals(200, page.items.distinctBy { it.id }.size)
        assertTrue(!mergeCommentPage(page, page).hasMore)
    }

    @Test fun feedRetainsOriginalFocusAndCurrentAcrossTwoHundredPages() {
        val original = (0 until 20).map(::card)
        val focus = "youtube/home/grid/12/12"
        var items = original
        repeat(200) { n ->
            val last = 19 + n * 20
            val next = (last..last + 20).map(::card)
            val previous = items
            items = dedupCards(items, next + next.last(), setOf(original[12].pageId(), card(last).pageId()))
            assertTrue(items.size <= CARD_LIMIT)
            assertEquals(card(last + 20), items.last())
            assertEquals(card(last), previous.last())
            assertEquals(items.size, items.distinctBy { it.pageId() }.size)
            val index = checkNotNull(items.restoredIndex("youtube/home/grid", focus))
            assertTrue(items[index] === original[12])
        }
        assertEquals(0, items.restoredIndex("youtube/home/grid", focus))
        assertEquals(null, items.restoredIndex("youtube/other/grid", focus))
        assertEquals(4019, items.stableSlot(items.lastIndex))
        val bili = MediaCard(Mode.BILI, "4019")
        assertEquals(bili, dedupCards(items, listOf(bili)).last())
    }

    @Test fun commentEvictionReleasesThreadButKeepsOtherExpandedReplies() {
        val first = CommentPage((0 until 200).map { Comment(it.toString()) })
        val threads = ReplyThreads("s", mapOf(
            replyThreadKey(0, first.items.first()) to ReplyThread(expanded = true),
            replyThreadKey(199, first.items.last()) to ReplyThread(expanded = true),
        ))
        val page = mergeCommentPage(first, CommentPage(listOf(Comment(""), Comment(""))))
        val retained = threads.retaining(page.items)
        assertEquals(setOf("199:199"), retained.threads.keys)
        assertEquals(199, page.items.stableSlot(197))
        assertEquals(2, page.items.count { it.id.isEmpty() })
        val replies = mergeCommentPage(CommentPage(), first, REPLY_LIMIT)
        assertEquals(REPLY_LIMIT, replies.items.size)
    }
}
