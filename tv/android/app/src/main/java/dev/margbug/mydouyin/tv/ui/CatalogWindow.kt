package dev.margbug.mydouyin.tv.ui

import android.os.SystemClock
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.runtime.snapshotFlow
import dev.margbug.mydouyin.tv.core.MediaCard
import kotlinx.coroutines.flow.collectLatest

internal class CatalogWindow {
    private var filling = true
    private var sampleFirst = -1
    private var sampleTime = 0L
    private var fastUntil = 0L
    private var fastTarget: Int? = null
    private var previousFirst = -1
    private var previousScreen = 0

    data class Plan(val end: Int, val ahead: Int, val fill: Boolean)

    fun update(first: Int, visible: Int, total: Int, now: Long): Plan? {
        if (first !in 0 until total || visible <= 0) return null
        val end = minOf(total, first + visible)
        val screen = end - first
        if (first == previousFirst && screen > previousScreen) filling = true
        previousFirst = first
        previousScreen = screen
        if (sampleFirst < 0 || first < sampleFirst || now - sampleTime > 450) {
            sampleFirst = first
            sampleTime = now
        } else if (first - sampleFirst >= screen) {
            fastUntil = now + 600
            sampleFirst = first
            sampleTime = now
        }
        val fast = now < fastUntil
        if (fast) fastTarget = first else if (first != fastTarget) fastTarget = null
        val ahead = screen * if (fastTarget != null) 3 else 2
        if (total - end <= screen || fast) filling = true
        if (total - end >= ahead) {
            filling = false
            fastTarget = null
        }
        return Plan(end, ahead, filling)
    }
}

@Composable
internal fun CatalogWindowEffect(
    vm: AppViewModel,
    key: String,
    cards: List<MediaCard>,
    cursor: String,
    visible: () -> List<Int>,
    localOnly: Boolean = false,
    refill: (Boolean) -> Unit,
) {
    val window = remember(key) { CatalogWindow() }
    LaunchedEffect(key, cards, cursor) {
        snapshotFlow { visible().filter { it in cards.indices } }.collectLatest { indices ->
            val first = indices.minOrNull() ?: return@collectLatest
            val plan = window.update(first, indices.max() - first + 1, cards.size, SystemClock.elapsedRealtime())
                ?: return@collectLatest
            val automatic = vm.canPrepareCatalog(cards[first].source)
            if (!localOnly && cursor.isNotEmpty() && (if (automatic) plan.fill else plan.end == cards.size)) refill(automatic)
            if (automatic) vm.prepareCatalogTail(cards.subList(plan.end, minOf(plan.end + plan.ahead, cards.size)), localOnly)
        }
    }
}
