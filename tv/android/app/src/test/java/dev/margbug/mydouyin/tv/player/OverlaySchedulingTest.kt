package dev.margbug.mydouyin.tv.player

import dev.margbug.mydouyin.tv.core.DanmakuItem
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.async
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertSame
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class OverlaySchedulingTest {
    private fun dm(t: Double, text: String = "弹幕", mode: String = "") = DanmakuItem(timeSec = t, text = text, mode = mode)

    @Test
    fun forwardSeekReleasesExpiredCapacityBeforePlacingDestination() {
        val s = DanmakuScheduler(laneCount = 1)
        s.density = 0.25f
        s.add(listOf(dm(0.0, "old"), dm(30.0, "destination")))
        assertEquals("old", s.tick(0).single().text)
        assertEquals("destination", s.tick(30_000).single().text)
    }

    @Test
    fun unchangedDenseFramesReuseSnapshotAndNeverMutateHistory() {
        val s = DanmakuScheduler(laneCount = 8)
        s.add(List(1000) { dm(0.0, "bullet-$it") })
        val first = s.tick(0)
        assertEquals(8, first.size)
        repeat(480) { assertSame(first, s.tick(it * 16L)) }
        assertEquals(0L, s.nextDelayMs(7_664, 1f))
        s.laneCount = 2
        assertEquals(2, s.tick(7_700).size)
        assertTrue(s.tick(8_001).isEmpty())
        assertEquals(8, first.size)
        assertEquals(2, s.tick(0).size)
        s.clear()
        assertTrue(s.tick(0).isEmpty())
    }

    @Test
    fun idleScheduleAccountsForSpeedSeekAndFixedExpiry() {
        val s = DanmakuScheduler()
        assertEquals(null, s.nextDelayMs(0, 1f))
        s.add(listOf(dm(10.0, "fixed", "5"), dm(30.0, "scroll")))
        s.tick(0)
        assertEquals(5_000L, s.nextDelayMs(0, 2f))
        assertEquals(20_000L, s.nextDelayMs(0, 0.5f))
        assertEquals("fixed", s.tick(10_000).single().text)
        assertEquals(4_001L, s.nextDelayMs(10_000, 1f))
        assertTrue(s.tick(14_001).isEmpty())
        assertEquals(15_999L, s.nextDelayMs(14_001, 1f))
        assertEquals("scroll", s.tick(30_000).single().text)
        assertEquals(0L, s.nextDelayMs(30_000, 1f))
        s.tick(1_000)
        assertEquals(9_000L, s.nextDelayMs(1_000, 1f))
    }

    @Test
    @OptIn(kotlinx.coroutines.ExperimentalCoroutinesApi::class)
    fun idleWaitWakesOnSegmentsAndLiveMessagesWithoutPolling() = runTest {
        val s = DanmakuScheduler()
        val segment = async(start = CoroutineStart.UNDISPATCHED) { s.awaitChange(null) }
        assertTrue(!segment.isCompleted)
        s.add(listOf(dm(5.0)))
        segment.await()
        val earlier = async(start = CoroutineStart.UNDISPATCHED) { s.awaitChange(5_000L) }
        s.add(listOf(dm(1.0)))
        earlier.await()
        assertEquals(0L, testScheduler.currentTime)
        s.awaitChange(1_000L)
        assertEquals(1_000L, testScheduler.currentTime)
        val live = s.beginLive()
        s.awaitChange(null) // clear signal
        val waiting = async(start = CoroutineStart.UNDISPATCHED) { s.awaitChange(null) }
        assertTrue(!waiting.isCompleted)
        live.offer(listOf(dm(0.0)), 100)
        waiting.await()
        assertEquals(1, s.tick(100).size)
    }

    @Test
    fun danmakuAppearAtTheirTimeAndLeaveAfterScrolling() {
        val s = DanmakuScheduler(laneCount = 4)
        s.add(listOf(dm(1.0, "a"), dm(2.0, "b")))
        assertTrue(s.tick(500).isEmpty())
        assertEquals(listOf("a"), s.tick(1_000).map { it.text })
        assertEquals(listOf("a", "b"), s.tick(2_100).map { it.text })
        assertEquals(listOf("b"), s.tick(9_500).map { it.text })
        assertTrue(s.tick(10_500).isEmpty())
    }

    @Test
    fun simultaneousDanmakuTakeDifferentLanesAndOverflowIsDropped() {
        val s = DanmakuScheduler(laneCount = 3)
        s.density = 1f
        s.add((0 until 5).map { dm(1.0, "第${it}条") })
        val on = s.tick(1_000)
        assertEquals("only 3 lanes free", 3, on.size)
        assertEquals(setOf(0, 1, 2), on.map { it.lane }.toSet())
        // Once the first lane's line has cleared the edge a new line may use it.
        s.add(listOf(dm(1.0 + s.laneHoldMs(3) / 1000.0 + 0.05, "后来")))
        val later = s.tick(1_000 + s.laneHoldMs(3) + 100)
        assertEquals(0, later.first { it.text == "后来" }.lane)
    }

    /** A long line is faster than a short one; it must not enter a lane where it would catch up. */
    @Test
    fun aLongLineDoesNotCatchUpAShortOneInTheSameLane() {
        val s = DanmakuScheduler(laneCount = 2)
        s.density = 1f
        val short = "短"
        val long = "这是一条非常非常非常长的弹幕会跑得更快"
        // The short line's own hold has passed, but the long one's has not.
        val gap = s.laneHoldMs(short.length) + 50
        assertTrue(gap < s.laneHoldMs(long.length))
        s.add(listOf(dm(1.0, short), dm(1.0 + gap / 1000.0, long)))
        s.tick(1_000)
        val on = s.tick(1_000 + gap).associateBy { it.text }
        assertEquals(0, on.getValue(short).lane)
        assertEquals("goes to the next lane instead", 1, on.getValue(long).lane)
    }

    @Test
    fun densityCapsTheOnScreenCount() {
        val s = DanmakuScheduler(laneCount = 10)
        s.density = 0.1f // 10 lanes * 4 * 0.1 = 4
        s.add((0 until 40).map { dm(1.0 + it * 0.01, "x$it") })
        assertEquals(4, s.tick(1_500).size)
    }

    @Test
    fun seekingReschedulesInsteadOfFlooding() {
        val s = DanmakuScheduler(laneCount = 8)
        s.add((0 until 100).map { dm(it.toDouble(), "t$it") })
        s.tick(0)
        // A jump to 60 s shows what is due at 60 s, not the 59 skipped seconds.
        assertEquals(listOf("t60"), s.tick(60_000).map { it.text })
        // Seeking backwards resets too.
        assertEquals(listOf("t10"), s.tick(10_000).map { it.text })
    }

    @Test
    fun segmentsMergeWithoutDuplicates() {
        val s = DanmakuScheduler(laneCount = 8)
        s.add(listOf(dm(1.0, "a")))
        s.add(listOf(dm(1.0, "a"), dm(1.5, "b")))
        assertEquals(listOf("a", "b"), s.tick(1_600).map { it.text })
    }

    @Test
    fun fixedDanmakuAndColors() {
        assertEquals(BulletKind.TOP, DanmakuScheduler.kindOf("5"))
        assertEquals(BulletKind.BOTTOM, DanmakuScheduler.kindOf("bottom"))
        assertEquals(BulletKind.SCROLL, DanmakuScheduler.kindOf("1"))
        assertEquals(0xFFFF0000, DanmakuScheduler.colorOf("16711680"))
        assertEquals(0xFF00FF00, DanmakuScheduler.colorOf("#00ff00"))
        assertEquals(0xFFFFFFFF, DanmakuScheduler.colorOf(""))

        val s = DanmakuScheduler(laneCount = 4, fixedMs = 4_000)
        s.add(listOf(dm(1.0, "顶", "5"), dm(1.0, "底", "4")))
        val on = s.tick(1_000).associateBy { it.text }
        assertEquals(0, on.getValue("顶").lane)
        assertEquals(3, on.getValue("底").lane)
        assertTrue(s.tick(5_500).isEmpty())
    }

    @Test
    fun liveInboxDropsOldestEvenWithoutRendering() {
        val inbox = DanmakuScheduler().beginLive()
        val cap = DanmakuScheduler.MAX_LIVE_PENDING
        inbox.offer(List(cap + 5) { dm(0.0, it.toString()) }, 100)
        repeat(10) { inbox.offer(listOf(dm(0.0, "tail")), 101) }
        assertEquals("15", inbox.poll(101)?.item?.text)
        assertEquals(cap - 1, generateSequence { inbox.poll(101) }.count())
    }

    @Test
    fun liveInboxExpiresStaleMessagesAndDoesNotReplayOnClockRewind() {
        val scheduler = DanmakuScheduler()
        val inbox = scheduler.beginLive()
        inbox.offer(listOf(dm(0.0, "stale")), 0)
        assertTrue(scheduler.tick(DanmakuScheduler.CATCH_UP_MS).isEmpty())
        inbox.offer(listOf(dm(0.0, "fresh")), 2_000)
        assertEquals("fresh", scheduler.tick(2_000).single().text)
        scheduler.tick(1_900)
        assertTrue(scheduler.tick(2_000).isEmpty())
    }

    @Test
    fun retiredLiveSubscriptionDiscardsActiveQueuedAndLateMessages() {
        val scheduler = DanmakuScheduler()
        val old = scheduler.beginLive()
        old.offer(listOf(dm(0.0, "active")), 100)
        assertEquals("active", scheduler.tick(100).single().text)
        old.offer(listOf(dm(0.0, "queued")), 110)
        val current = scheduler.beginLive()
        old.offer(listOf(dm(0.0, "late")), 120)
        assertEquals(null, old.poll(120))
        current.offer(listOf(dm(0.0, "current")), 120)
        assertEquals(listOf("current"), scheduler.tick(120).map { it.text })
    }

    @Test
    fun liveDanmakuUseTheWallClock() {
        val s = DanmakuScheduler(laneCount = 4)
        s.tick(100_000)
        s.beginLive().offer(listOf(dm(0.0, "直播")), 100_200)
        assertEquals(listOf("直播"), s.tick(100_250).map { it.text })
    }

    @Test
    fun vttWithTagsShortTimestampsAndBilingualLines() {
        val vtt = """
            WEBVTT

            1
            00:01.000 --> 00:03.500 align:start
            <c.zh>你好</c>
            <i>Hello</i>

            00:00:04.000 --> 00:00:05.000
            第二句
        """.trimIndent()
        val cues = SubtitleParser.parse(vtt)
        assertEquals(listOf(Cue(1_000, 3_500, listOf("你好", "Hello")), Cue(4_000, 5_000, listOf("第二句"))), cues)
        val track = CueTrack(cues, bilingual = true)
        assertEquals(listOf("你好", "Hello"), track.linesAt(2_000, showBoth = true))
        assertEquals(listOf("你好"), track.linesAt(2_000, showBoth = false))
        assertTrue(track.linesAt(3_700, showBoth = true).isEmpty())
        assertEquals(listOf("第二句"), track.linesAt(4_000, showBoth = true))
        assertTrue(track.linesAt(500, showBoth = true).isEmpty())
    }

    @Test
    fun srtWithCommasAndOverlappingCues() {
        val srt = "\uFEFF1\r\n00:00:01,000 --> 00:00:04,000\r\n{\\an8}上方\r\n\r\n2\r\n00:00:02,000 --> 00:00:03,000\r\n下方\r\n"
        val track = CueTrack(SubtitleParser.parse(srt), bilingual = false)
        assertEquals(listOf("上方", "下方"), track.linesAt(2_500, showBoth = false))
        assertEquals(3_723_045L, SubtitleParser.timestamp("01:02:03,045"))
    }
}
