package dev.margbug.mydouyin.tv.player

import dev.margbug.mydouyin.tv.core.DanmakuItem
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.withTimeoutOrNull
import kotlin.math.ceil

enum class BulletKind { SCROLL, TOP, BOTTOM }

/** A danmaku on screen: [lane] is its row inside the danmaku area, [startMs] when it entered. */
data class Bullet(val text: String, val color: Long, val kind: BulletKind, val lane: Int, val startMs: Long, val size: Int)

/**
 * Decides which danmaku are on screen at a playback position. It is pure (no Android types) so the
 * overlay only draws what [tick] returns. Lanes never overlap: a scrolling line keeps its lane until
 * its tail has cleared the right edge, and [density] caps how many are on screen at once.
 */
class DanmakuScheduler(
    laneCount: Int = 8,
    val scrollMs: Long = 8_000,
    val fixedMs: Long = 4_000,
    /** Width of one character as a fraction of the screen width, for lane spacing. */
    private val charFraction: Float = 0.022f,
) {
    internal data class Entry(val timeMs: Long, val item: DanmakuItem)

    private val entries = ArrayList<Entry>()
    private val seen = HashSet<Pair<Long, String>>()
    private var cursor = 0
    private var lastPosMs = Long.MIN_VALUE
    private val active = ArrayList<Bullet>()
    private var snapshot: List<Bullet>? = emptyList()
    // One wake-up is enough even if a segment or socket delivers a burst.
    private val changed = Channel<Unit>(Channel.CONFLATED)
    /** Per scrolling lane: when its last line entered and how many characters it has. */
    private var laneStart = LongArray(laneCount) { Long.MIN_VALUE }
    private var laneChars = IntArray(laneCount)
    private var fixedFreeAt = LongArray(laneCount) { Long.MIN_VALUE }

    var density: Float = 0.6f

    var laneCount: Int = laneCount
        set(value) {
            val v = value.coerceAtLeast(1)
            if (v == field) return
            field = v
            laneStart = LongArray(v) { Long.MIN_VALUE }
            laneChars = IntArray(v)
            fixedFreeAt = LongArray(v) { Long.MIN_VALUE }
            if (active.removeAll { it.lane >= v }) {
                snapshot = null
                changed.trySend(Unit)
            }
        }

    private val maxOnScreen: Int get() = (laneCount * 4 * density).toInt().coerceAtLeast(1)

    /** Adds a segment of VOD danmaku; repeats of the same (time, text) are dropped. */
    fun add(items: List<DanmakuItem>) {
        val fresh = items.map { Entry((it.timeSec * 1000).toLong(), it) }.filter { seen.add(it.timeMs to it.item.text) }
        if (fresh.isEmpty()) return
        entries.addAll(fresh)
        entries.sortBy { it.timeMs }
        if (lastPosMs != Long.MIN_VALUE) cursor = firstAtOrAfter(lastPosMs + 1)
        changed.trySend(Unit)
    }

    // OkHttp writes directly to a bounded per-subscription inbox. No unbounded
    // queue of main-thread callbacks can form when rendering is suspended.
    internal class LiveInbox(private val changed: Channel<Unit>) {
        private val pending = ArrayDeque<Entry>()

        private var closed = false

        @Synchronized
        fun close() {
            closed = true
            pending.clear()
        }

        @Synchronized
        fun offer(items: List<DanmakuItem>, nowMs: Long) {
            if (closed || items.isEmpty()) return
            while (pending.isNotEmpty() && nowMs - pending.first().timeMs >= CATCH_UP_MS) {
                pending.removeFirst()
            }
            for (i in (items.size - MAX_LIVE_PENDING).coerceAtLeast(0) until items.size) {
                if (pending.size == MAX_LIVE_PENDING) pending.removeFirst()
                pending.addLast(Entry(nowMs, items[i]))
            }
            changed.trySend(Unit)
        }

        @Synchronized
        fun poll(nowMs: Long): Entry? {
            while (pending.isNotEmpty() && pending.first().timeMs <= nowMs) {
                val e = pending.removeFirst()
                if (nowMs - e.timeMs < CATCH_UP_MS) return e
            }
            return null
        }
    }

    private var live: LiveInbox? = null

    internal fun beginLive(): LiveInbox {
        clear()
        return LiveInbox(changed).also { live = it }
    }

    fun clear() {
        live?.close()
        live = null
        entries.clear()
        seen.clear()
        reset(Long.MIN_VALUE)
        changed.trySend(Unit)
    }

    // Only scrolling bullets need a frame clock. Fixed bullets expire after
    // fixedMs (strict > in tick). An empty schedule waits for new input.
    internal fun nextDelayMs(posMs: Long, rate: Float): Long? {
        var next = Long.MAX_VALUE
        for (i in active.indices) {
            val b = active[i]
            if (b.kind == BulletKind.SCROLL) return 0L
            next = minOf(next, b.startMs + fixedMs + 1)
        }
        if (cursor < entries.size) next = minOf(next, entries[cursor].timeMs)
        if (next == Long.MAX_VALUE) return null
        return ceil((next - posMs) / rate.coerceAtLeast(0.1f).toDouble()).toLong().coerceAtLeast(1L)
    }

    internal suspend fun awaitChange(delayMs: Long?) {
        if (delayMs == null) changed.receive()
        else withTimeoutOrNull(delayMs) { changed.receive() }
    }

    /**
     * Bullets on screen at [posMs]. Going backwards reschedules from there; jumping forwards skips
     * whatever is more than [CATCH_UP_MS] old, so a seek never floods the screen.
     */
    fun tick(posMs: Long): List<Bullet> {
        if (lastPosMs == Long.MIN_VALUE || posMs < lastPosMs) reset(posMs)
        if (active.removeAll { posMs - it.startMs > if (it.kind == BulletKind.SCROLL) scrollMs else fixedMs }) {
            snapshot = null
        }
        while (cursor < entries.size && entries[cursor].timeMs <= posMs) {
            val e = entries[cursor++]
            if (posMs - e.timeMs >= CATCH_UP_MS) continue
            place(e)
        }
        live?.let { inbox ->
            for (i in 0 until MAX_LIVE_PENDING) place(inbox.poll(posMs) ?: break)
        }
        lastPosMs = posMs
        return snapshot ?: active.toList().also { snapshot = it }
    }

    private fun place(e: Entry) {
        if (active.size >= maxOnScreen) return
        val kind = kindOf(e.item.mode)
        val chars = e.item.text.length
        val lane = if (kind == BulletKind.SCROLL) {
            laneStart.indices.firstOrNull { scrollLaneFree(it, e.timeMs, chars) }?.also {
                laneStart[it] = e.timeMs
                laneChars[it] = chars
            }
        } else {
            val order = if (kind == BulletKind.BOTTOM) fixedFreeAt.indices.reversed() else fixedFreeAt.indices
            order.firstOrNull { fixedFreeAt[it] <= e.timeMs }?.also { fixedFreeAt[it] = e.timeMs + fixedMs }
        } ?: return
        snapshot = null
        active += Bullet(e.item.text, colorOf(e.item.color), kind, lane, e.timeMs, e.item.size)
    }

    /**
     * Lines cross the screen in [scrollMs], so a longer line moves faster. A new line may enter a
     * lane once the last one's tail is on screen and, being faster, it cannot reach that tail
     * before the last one leaves: both reduce to waiting the longer of the two lines' hold times.
     */
    private fun scrollLaneFree(lane: Int, atMs: Long, chars: Int): Boolean {
        val start = laneStart[lane]
        if (start == Long.MIN_VALUE) return true
        return atMs - start >= maxOf(laneHoldMs(laneChars[lane]), laneHoldMs(chars))
    }

    /** Time for a line of [chars] characters to fully enter, plus a small gap. */
    fun laneHoldMs(chars: Int): Long {
        val w = chars * charFraction
        return (scrollMs * w / (1f + w)).toLong() + 300
    }

    private fun reset(posMs: Long) {
        active.clear()
        snapshot = emptyList()
        laneStart.fill(Long.MIN_VALUE)
        fixedFreeAt.fill(Long.MIN_VALUE)
        cursor = if (posMs == Long.MIN_VALUE) 0 else firstAtOrAfter(posMs - CATCH_UP_MS + 1)
        lastPosMs = posMs
    }

    private fun firstAtOrAfter(ms: Long): Int {
        var lo = 0
        var hi = entries.size
        while (lo < hi) {
            val mid = (lo + hi) ushr 1
            if (entries[mid].timeMs < ms) lo = mid + 1 else hi = mid
        }
        return lo
    }

    companion object {
        const val CATCH_UP_MS = 1_000L
        internal const val MAX_LIVE_PENDING = 256

        /** Bilibili modes 4/5 are bottom/top fixed; words are accepted too. */
        fun kindOf(mode: String): BulletKind = when (mode.lowercase()) {
            "4", "bottom" -> BulletKind.BOTTOM
            "5", "top" -> BulletKind.TOP
            else -> BulletKind.SCROLL
        }

        /** `16777215`, `#ffffff` or `ffffff` → opaque ARGB; anything else is white. */
        fun colorOf(color: String): Long {
            val c = color.trim()
            val rgb = when {
                c.isEmpty() -> 0xFFFFFF
                c.startsWith("#") -> c.drop(1).toLongOrNull(16)
                c.all { it.isDigit() } -> c.toLongOrNull()
                else -> c.toLongOrNull(16)
            } ?: 0xFFFFFF
            return 0xFF000000 or (rgb and 0xFFFFFF)
        }
    }
}
