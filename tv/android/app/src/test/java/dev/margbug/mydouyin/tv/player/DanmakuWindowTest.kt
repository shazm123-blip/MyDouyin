package dev.margbug.mydouyin.tv.player

import dev.margbug.mydouyin.tv.core.DanmakuItem
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class DanmakuWindowTest {
    @OptIn(kotlinx.coroutines.ExperimentalCoroutinesApi::class)
    @Test fun persistentFailureBacksOffAndChangingSessionResetsIt() = runTest {
        val scheduler = DanmakuScheduler(
            preparationDispatcher = StandardTestDispatcher(testScheduler),
            nowMs = { testScheduler.currentTime },
        )
        val attempts = mutableListOf<Long>()
        fun poll(session: String) {
            scheduler.loadWindow(this, session, 0, 60_000) {
                attempts += testScheduler.currentTime
                error("offline")
            }
            testScheduler.runCurrent()
        }
        repeat(120) {
            poll("one")
            testScheduler.advanceTimeBy(1_000)
        }
        assertEquals(listOf(0L, 1_000L, 3_000L, 7_000L, 15_000L, 31_000L, 61_000L, 91_000L), attempts)
        poll("two")
        assertEquals(120_000L, attempts.last())
    }

    private fun item(t: Double, text: String) = DanmakuItem(timeSec = t, text = text)

    @Test fun twoHoursDropOldRowsAndAllowReload() {
        val scheduler = DanmakuScheduler()
        repeat(20) { segment ->
            val start = segment * 360.0
            scheduler.add(List(1000) { item(start + it / 10.0, "row-$it") }.asReversed())
            assertTrue(scheduler.retainedItemCount <= 3000)
            assertEquals("row-0", scheduler.tick(segment * 360_000L).first().text)
        }
        assertTrue(scheduler.tick(0).isEmpty())
        scheduler.add(listOf(item(0.0, "reloaded")))
        assertEquals("reloaded", scheduler.tick(0).single().text)
    }

    @Test fun adjacentSegmentsKeepVisibleTailAndIgnoreDuplicates() {
        val scheduler = DanmakuScheduler()
        scheduler.add(listOf(item(359.0, "tail")))
        scheduler.tick(359_000L)
        scheduler.add(listOf(item(361.0, "second"), item(360.0, "first"), item(360.0, "first")))
        scheduler.tick(360_000L)
        assertEquals(listOf("tail", "first", "second"), scheduler.tick(361_000L).map { it.text })
        assertEquals(listOf("first", "second"), scheduler.tick(368_000L).map { it.text })
    }

    @Test fun loadedWindowFollowsSeekAndHonorsDuration() = runTest {
        val scheduler = DanmakuScheduler(preparationDispatcher = StandardTestDispatcher(testScheduler))
        val requests = mutableListOf<Int>()
        fun load(index: Int) {
            scheduler.loadWindow(this, "video", index * 360_000L, 20 * 360_000L) { i ->
                requests += i
                List(1000) { item(i * 360.0 + it / 10.0, "row-$it") }.asReversed()
            }
            testScheduler.runCurrent()
            assertTrue(scheduler.retainedItemCount <= 3000)
            assertEquals("row-0", scheduler.tick(index * 360_000L).single().text)
        }
        repeat(20) { load(it) }
        assertEquals((0 until 20).toList(), requests)
        load(18)
        assertEquals(20, requests.size)
        load(0)
        load(19)
        load(0)
        assertEquals(listOf(0, 1, 19, 0, 1), requests.drop(20))
        scheduler.clear()
        assertEquals(0, scheduler.retainedItemCount)
        assertTrue(scheduler.tick(0).isEmpty())
    }

    @Test fun previousFailureCannotRemoveNewRequestAndEmptyPagesStayLoaded() = runTest {
        val scheduler = DanmakuScheduler(preparationDispatcher = StandardTestDispatcher(testScheduler))
        val reply = CompletableDeferred<List<DanmakuItem>>()
        var requests = 0
        scheduler.loadWindow(this, "old", 0, 60_000) {
            try {
                awaitCancellation()
            } finally {
                error("late failure")
            }
        }
        testScheduler.runCurrent()
        fun load() {
            scheduler.loadWindow(this, "new", 0, 60_000) {
                requests++
                reply.await()
            }
            testScheduler.runCurrent()
        }
        load()
        load()
        reply.complete(emptyList())
        testScheduler.runCurrent()
        load()
        assertEquals(1, requests)
    }

    @Test fun failedPageRetriesWithoutRefetchingNeighbor() = runTest {
        val scheduler = DanmakuScheduler(preparationDispatcher = StandardTestDispatcher(testScheduler))
        val requests = mutableListOf<Int>()
        repeat(3) {
            scheduler.loadWindow(this, "video", 0, 0) { index ->
                requests += index
                if (requests.size == 1) error("transient failure")
                listOf(item(index * 360.0, "ready"))
            }
            testScheduler.runCurrent()
        }
        assertEquals(listOf(0, 1, 0), requests)
        assertEquals("ready", scheduler.tick(0).single().text)
    }
}
