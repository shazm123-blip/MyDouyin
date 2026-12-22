package dev.margbug.mydouyin.tv.ui

import android.os.SystemClock
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyListItemInfo
import androidx.compose.foundation.lazy.grid.LazyGridItemInfo
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.layout.onVisibilityChanged
import androidx.compose.ui.unit.dp
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.runtime.snapshotFlow
import dev.margbug.mydouyin.tv.core.MediaCard
import kotlinx.coroutines.flow.collectLatest

internal const val EMPTY_VISIBLE_RANGE = -1L

internal fun packVisibleRange(first: Int, count: Int): Long =
    if (first < 0 || count <= 0) EMPTY_VISIBLE_RANGE
    else (first.toLong() shl 32) or (count.toLong() and 0xffffffffL)

internal fun unpackRangeFirst(packed: Long): Int = (packed ushr 32).toInt()
internal fun unpackRangeCount(packed: Long): Int = packed.toInt()

internal fun visibleListRange(
    items: List<LazyListItemInfo>,
    total: Int,
    indexOffset: Int = 0,
): Long {
    var min = Int.MAX_VALUE
    var max = -1
    for (i in items.indices) {
        val idx = items[i].index - indexOffset
        if (idx in 0 until total) {
            if (idx < min) min = idx
            if (idx > max) max = idx
        }
    }
    return if (max < min) EMPTY_VISIBLE_RANGE else packVisibleRange(min, max - min + 1)
}

internal fun visibleGridRange(
    items: List<LazyGridItemInfo>,
    total: Int,
    indexOffset: Int = 0,
): Long {
    var min = Int.MAX_VALUE
    var max = -1
    for (i in items.indices) {
        val idx = items[i].index - indexOffset
        if (idx in 0 until total) {
            if (idx < min) min = idx
            if (idx > max) max = idx
        }
    }
    return if (max < min) EMPTY_VISIBLE_RANGE else packVisibleRange(min, max - min + 1)
}

internal fun visibleSectionGridRange(
    items: List<LazyListItemInfo>,
    prefix: String,
    columns: Int,
    total: Int,
): Long {
    if (columns <= 0 || total <= 0) return EMPTY_VISIBLE_RANGE
    var min = Int.MAX_VALUE
    var max = -1
    for (i in items.indices) {
        val key = items[i].key.toString()
        if (!key.startsWith(prefix)) continue
        val row = key.removePrefix(prefix).substringBefore(':').toIntOrNull() ?: continue
        val start = row * columns
        val end = minOf(total - 1, start + columns - 1)
        if (start <= end) {
            if (start < min) min = start
            if (end > max) max = end
        }
    }
    return if (max < min) EMPTY_VISIBLE_RANGE else packVisibleRange(min, max - min + 1)
}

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
internal fun CatalogWindowRangeEffect(
    vm: AppViewModel,
    key: String,
    cards: List<MediaCard>,
    cursor: String,
    visibleRange: () -> Long,
    localOnly: Boolean = false,
    refill: (Boolean) -> Unit,
) {
    val window = remember(key) { CatalogWindow() }
    LaunchedEffect(key, cards, localOnly) {
        if (!localOnly) vm.fillDramaPosters(cards)
    }
    LaunchedEffect(key, cards, cursor, localOnly) {
        snapshotFlow { visibleRange() }.collectLatest { packed ->
            if (packed == EMPTY_VISIBLE_RANGE) return@collectLatest
            val first = unpackRangeFirst(packed)
            val count = unpackRangeCount(packed)
            val plan = window.update(first, count, cards.size, SystemClock.elapsedRealtime())
                ?: return@collectLatest
            val automatic = vm.canPrepareCatalog(cards[first].source)
            if (!localOnly && cursor.isNotEmpty() && (if (automatic) plan.fill else plan.end == cards.size)) refill(automatic)
            if (automatic) vm.prepareCatalogTail(cards.subList(plan.end, minOf(plan.end + plan.ahead, cards.size)), localOnly)
        }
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
    CatalogWindowRangeEffect(
        vm = vm,
        key = key,
        cards = cards,
        cursor = cursor,
        visibleRange = {
            val indices = visible()
            var min = Int.MAX_VALUE
            var max = -1
            for (i in indices.indices) {
                val idx = indices[i]
                if (idx in cards.indices) {
                    if (idx < min) min = idx
                    if (idx > max) max = idx
                }
            }
            if (max < min) EMPTY_VISIBLE_RANGE else packVisibleRange(min, max - min + 1)
        },
        localOnly = localOnly,
        refill = refill,
    )
}

// Lazy layouts can compose beyond the viewport. A non-focusable marker
// requests one continuation only when the actual boundary is visible.
@Composable
internal fun PageBoundary(token: String, load: () -> Unit) {
    val visible = remember { mutableStateOf(false) }
    Spacer(Modifier.size(4.dp).onVisibilityChanged { visible.value = it })
    LaunchedEffect(token, visible.value) {
        if (visible.value) load()
    }
}
