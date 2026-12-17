package dev.margbug.mydouyin.tv.remote

/**
 * Drops the second of two key presses the remote delivers for one button press. The MiTV 4 remote
 * makes the system dispatch KEYCODE_MENU twice, a couple of milliseconds apart (#112); the second
 * pair reached the state machine and undid the first, so 菜单键 opened the action dock and closed it
 * again in the same press.
 *
 * A DOWN of the same key within [windowMs] of that key's last UP is one repeat of the same press, and
 * so is the UP that follows it. A held key keeps its DOWN (the UP arrives after the window) and its
 * auto-repeats, so seeking and 2× still work. A deliberate second press comes after the window.
 */
class KeyRepeatFilter(private val windowMs: Long) {
    private val lastUp = mutableMapOf<Int, Long>()
    private val dropping = mutableSetOf<Int>()

    fun dropDown(code: Int, at: Long): Boolean {
        dropping.remove(code)
        val released = lastUp.remove(code) ?: return false
        if (at - released !in 0 until windowMs) return false
        dropping.add(code)
        return true
    }

    fun isDropping(code: Int) = code in dropping

    fun dropUp(code: Int, at: Long): Boolean {
        lastUp[code] = at
        return dropping.remove(code)
    }
}
