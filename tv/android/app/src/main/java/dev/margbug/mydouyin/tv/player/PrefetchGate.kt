package dev.margbug.mydouyin.tv.player

/** Samples use the player's monotonic clock. Times are in milliseconds. */
internal class PrefetchGate {
    private var lastOpen: Long? = null
    private var frameSeen = false
    private var resumeAfter = 0L

    fun opened(now: Long) {
        frameSeen = false
        resumeAfter = if (lastOpen?.let { now - it < 2_000 } == true) now + 2_000 else now
        lastOpen = now
    }

    fun firstFrame(now: Long) {
        if (!frameSeen) resumeAfter = maxOf(resumeAfter, now + 750)
        frameSeen = true
    }

    fun interrupted(now: Long) {
        if (frameSeen) resumeAfter = maxOf(resumeAfter, now + 2_000)
    }

    fun allows(now: Long, playing: Boolean, bufferedMs: Long, remainingMs: Long, speed: Float): Boolean {
        if (!frameSeen || !playing || now < resumeAfter || bufferedMs <= 0) return false
        return bufferedMs >= 3_000 * speed.coerceAtLeast(0.1f) || (remainingMs > 0 && bufferedMs >= remainingMs)
    }
}
