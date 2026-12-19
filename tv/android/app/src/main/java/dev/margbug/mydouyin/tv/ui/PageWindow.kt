package dev.margbug.mydouyin.tv.ui

import dev.margbug.mydouyin.tv.core.Comment
import dev.margbug.mydouyin.tv.core.MediaCard

internal const val CARD_LIMIT = 240
internal const val COMMENT_LIMIT = 200
internal const val REPLY_LIMIT = 80

/**
 * Immutable snapshots for Compose. Share unchanged pages and their ID indexes, never a
 * subList pointing at evicted rows. A slot is the original position, even after trimming.
 */
internal class PageWindow<T> private constructor(
    private val pages: List<Chunk<T>>,
    private val key: (T) -> String?,
    private val nextSlot: Int,
) : AbstractList<T>() {
    private class Chunk<T>(val rows: List<T>, val start: Int, key: (T) -> String?) {
        val ids = rows.mapNotNullTo(HashSet(), key)
    }

    constructor(rows: List<T>, key: (T) -> String?) : this(
        if (rows.isEmpty()) emptyList() else listOf(Chunk(rows, 0, key)), key, rows.size,
    )

    private val ends = IntArray(pages.size)
    override val size = pages.foldIndexed(0) { i, sum, page -> (sum + page.rows.size).also { ends[i] = it } }

    private fun chunkIndex(index: Int): Int {
        if (index !in indices) throw IndexOutOfBoundsException(index.toString())
        val i = ends.binarySearch(index + 1)
        return if (i >= 0) i else i.inv()
    }

    private fun local(i: Int, index: Int) = index - (ends[i] - pages[i].rows.size)

    override fun get(index: Int): T {
        val i = chunkIndex(index)
        return pages[i].rows[local(i, index)]
    }

    fun slot(index: Int): Int {
        val i = chunkIndex(index)
        return pages[i].start + local(i, index)
    }

    fun fresh(rows: List<T>): List<T> {
        val seen = HashSet<String>()
        return rows.filter { row ->
            val id = key(row)
            id == null || (seen.add(id) && pages.none { id in it.ids })
        }
    }

    /** Only split the boundary page and pages containing an anchor. */
    fun appendFresh(
        rows: List<T>,
        limit: Int,
        anchors: Set<String> = emptySet(),
        protectedIndices: IntRange = IntRange.EMPTY,
    ): PageWindow<T> {
        if (rows.isEmpty() && size <= limit) return this
        val next = if (rows.isEmpty()) pages else pages + Chunk(rows, nextSlot, key)
        var drop = size + rows.size - limit
        if (drop <= 0) return PageWindow(next, key, nextSlot + rows.size)
        val kept = mutableListOf<Chunk<T>>()
        var offset = 0
        for (chunk in next) {
            val start = offset
            offset += chunk.rows.size
            if (drop == 0) {
                kept.add(chunk)
                continue
            }
            val protected = !protectedIndices.isEmpty() && start <= protectedIndices.last && offset > protectedIndices.first
            if (drop >= chunk.rows.size && !protected && anchors.none { it in chunk.ids }) {
                drop -= chunk.rows.size
                continue
            }
            var retainedStart = 0
            for (i in chunk.rows.indices) {
                if (drop == 0) break
                if (start + i in protectedIndices || (anchors.isNotEmpty() && key(chunk.rows[i]) in anchors)) continue
                if (i > retainedStart) kept.add(Chunk(chunk.rows.slice(retainedStart until i), chunk.start + retainedStart, key))
                retainedStart = i + 1
                drop--
            }
            if (retainedStart == 0) kept.add(chunk)
            else if (retainedStart < chunk.rows.size) kept.add(Chunk(chunk.rows.drop(retainedStart), chunk.start + retainedStart, key))
        }
        return PageWindow(kept, key, nextSlot + rows.size)
    }
}

internal fun List<*>.stableSlot(index: Int): Int = (this as? PageWindow<*>)?.slot(index) ?: index

internal fun MediaCard.pageId() = "${source.id}:$id"

internal fun List<MediaCard>.cardWindow() = this as? PageWindow<MediaCard> ?: PageWindow(this, MediaCard::pageId)

internal fun List<Comment>.commentWindow() = this as? PageWindow<Comment> ?: PageWindow(this) { it.id.ifBlank { null } }

// The saved scroll offset belongs to the pre-playback window. Locate the exact old
// card, including its occurrence for feeds that repeat the same ID on the first page.
internal fun List<MediaCard>.restoredIndex(prefix: String, focus: String?): Int? {
    if (focus == null || !focus.startsWith("$prefix/")) return null
    val slot = focus.substringAfterLast('/').toIntOrNull() ?: return null
    return indices.firstOrNull { stableSlot(it) == slot && "$prefix/${get(it).id}/$slot" == focus }
}
