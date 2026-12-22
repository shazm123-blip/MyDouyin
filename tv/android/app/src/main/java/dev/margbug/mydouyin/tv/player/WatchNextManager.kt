package dev.margbug.mydouyin.tv.player

import android.content.ContentUris
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.util.Log
import android.content.ContentValues
import android.media.tv.TvContract
import android.media.tv.TvContract.WatchNextPrograms
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ProgressReport
import java.net.URI
import java.net.URLDecoder
import java.nio.charset.StandardCharsets

/** Parsed Google TV Watch Next deep link (`mydouyin://play?source=...&id=...&ep=...`). */
data class WatchNextLaunch(
    val source: Mode,
    val id: String,
    val episodeIndex: Int = 0,
    val positionSec: Int = 0,
)

/**
 * Syncs unfinished TV sessions into Google TV / Android TV's home screen "Continue Watching"
 * (Watch Next) row via the platform TV provider.
 */
object WatchNextManager {
    private const val TAG = "WatchNext"
    private const val MIN_WATCHED_SEC = 30
    private const val MIN_SERIES_WATCHED_SEC = 10
    private const val MIN_REMAINING_SEC = 120
    private const val FINISHED_RATIO = 0.92
    internal const val MAX_PROGRAM_ID_CACHE = 256
    internal const val PROGRAM_ID_ABSENT = -1L
    private val programIdCacheLock = Any()
    private val programIdCache = object : LinkedHashMap<String, Long>(64, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, Long>?): Boolean =
            size > MAX_PROGRAM_ID_CACHE
    }

    internal fun getCachedProgramId(contentId: String): Long? = synchronized(programIdCacheLock) {
        programIdCache[contentId]?.takeIf { it > 0L }
    }

    private fun getRawCachedProgramId(contentId: String): Long? = synchronized(programIdCacheLock) {
        programIdCache[contentId]
    }

    internal fun putCachedProgramId(contentId: String, id: Long) = synchronized(programIdCacheLock) {
        programIdCache[contentId] = id
    }

    internal fun putAbsentProgramId(contentId: String) = synchronized(programIdCacheLock) {
        programIdCache[contentId] = PROGRAM_ID_ABSENT
    }

    internal fun isCachedAbsent(contentId: String): Boolean = synchronized(programIdCacheLock) {
        programIdCache[contentId] == PROGRAM_ID_ABSENT
    }

    internal fun removeCachedProgramId(contentId: String) = synchronized(programIdCacheLock) {
        programIdCache.remove(contentId)
    }

    internal fun cachedProgramIdCount(): Int = synchronized(programIdCacheLock) {
        programIdCache.size
    }

    internal fun clearProgramIdCache() = synchronized(programIdCacheLock) {
        programIdCache.clear()
    }

    /**
     * Unwraps Go core's ephemeral `http://127.0.0.1:<port>/api/v1/image?url=...&token=...`
     * proxy URLs back to their upstream HTTPS poster URL so system `TvProvider` neither
     * persists dead loopback URLs nor leaks the core Bearer token.
     */
    fun sanitizePosterUri(raw: String?): String? {
        val trimmed = raw?.trim().orEmpty()
        if (trimmed.isEmpty()) return null
        val uri = runCatching { URI(trimmed) }.getOrNull() ?: return null
        val scheme = uri.scheme?.lowercase().orEmpty()
        if (scheme != "http" && scheme != "https") return null
        val host = uri.host?.lowercase().orEmpty()
        val isLoopback = host == "127.0.0.1" || host == "localhost" || host == "::1" || host == "[::1]"
        if (isLoopback) {
            if (uri.path != "/api/v1/image") return null
            val rawQuery = uri.rawQuery.orEmpty()
            val upstream = rawQuery.split('&').firstNotNullOfOrNull { pair ->
                val idx = pair.indexOf('=')
                if (idx <= 0) return@firstNotNullOfOrNull null
                val k = pair.substring(0, idx)
                if (k != "url") return@firstNotNullOfOrNull null
                runCatching { URLDecoder.decode(pair.substring(idx + 1), StandardCharsets.UTF_8.name()) }.getOrNull()
            }?.trim().orEmpty()
            if (upstream.isEmpty()) return null
            return sanitizePosterUri(upstream)
        }
        val query = uri.rawQuery.orEmpty()
        if (query.split('&').any { it.startsWith("token=") }) return null
        return trimmed
    }

    fun parseDeepLink(intent: Intent?): WatchNextLaunch? {
        val data = intent?.data ?: return null
        if (data.scheme != "mydouyin" || data.host != "play") return null
        val sourceRaw = data.getQueryParameter("source")?.trim().orEmpty()
        val id = data.getQueryParameter("id")?.trim().orEmpty()
        if (sourceRaw.isEmpty() || id.isEmpty()) return null
        val mode = Mode.fromId(sourceRaw) ?: return null
        if (mode !in Mode.TV_PROFILE_MODES) return null
        val ep = data.getQueryParameter("ep")?.toIntOrNull()?.coerceAtLeast(0) ?: 0
        val pos = data.getQueryParameter("pos")?.toIntOrNull()?.coerceAtLeast(0) ?: 0
        return WatchNextLaunch(source = mode, id = id, episodeIndex = ep, positionSec = pos)
    }

    fun buildDeepLink(source: Mode, id: String, episodeIndex: Int, positionSec: Int): Uri =
        Uri.Builder()
            .scheme("mydouyin")
            .authority("play")
            .appendQueryParameter("source", source.id)
            .appendQueryParameter("id", id)
            .appendQueryParameter("ep", episodeIndex.coerceAtLeast(0).toString())
            .appendQueryParameter("pos", positionSec.coerceAtLeast(0).toString())
            .build()

    fun shouldPublish(
        positionSec: Int,
        durationSec: Int,
        finished: Boolean,
        episodeIndex: Int = 0,
        totalEpisodes: Int = 0,
    ): Boolean {
        if (totalEpisodes > 1 && episodeIndex < totalEpisodes - 1) {
            if (finished) return true
            if (episodeIndex > 0) return true
            return positionSec >= MIN_SERIES_WATCHED_SEC
        }
        if (finished || durationSec <= 0) return false
        if (positionSec < MIN_WATCHED_SEC) return false
        val remaining = durationSec - positionSec
        val ratio = positionSec.toDouble() / durationSec.toDouble()
        return remaining >= MIN_REMAINING_SEC && ratio < FINISHED_RATIO
    }

    fun sync(context: Context, report: ProgressReport, posterUri: String?) {
        if (report.source !in Mode.TV_PROFILE_MODES) return
        val contentId = "${report.source.id}:${report.id}"
        runCatching {
            val resolver = context.contentResolver
            val cached = getRawCachedProgramId(contentId)
            val totalEps = report.card.totalEpisodes
            val publish = shouldPublish(report.positionSec, report.durationSec, report.finished, report.episodeIndex, totalEps)
            if (!publish && cached == PROGRAM_ID_ABSENT) {
                return
            }
            val existingId: Long? = when {
                cached == PROGRAM_ID_ABSENT -> null
                cached != null && cached > 0L -> cached
                else -> findProgramId(context, contentId)?.also { putCachedProgramId(contentId, it) }
                    ?: run {
                        putAbsentProgramId(contentId)
                        null
                    }
            }
            if (!publish) {
                if (existingId != null) {
                    resolver.delete(TvContract.buildWatchNextProgramUri(existingId), null, null)
                    putAbsentProgramId(contentId)
                }
                return
            }
            val safePoster = sanitizePosterUri(posterUri)
            val title = report.card.title.ifBlank { report.id }
            val advanceToNext = report.finished && totalEps > 1 && report.episodeIndex < totalEps - 1
            val targetEpisodeIndex = if (advanceToNext) report.episodeIndex + 1 else report.episodeIndex
            val targetPositionSec = if (advanceToNext) 0 else report.positionSec
            val targetEpisodeNumber = if (advanceToNext) report.episodeIndex + 2 else report.card.episode
            val watchNextType = if (advanceToNext) WatchNextPrograms.WATCH_NEXT_TYPE_NEXT else WatchNextPrograms.WATCH_NEXT_TYPE_CONTINUE
            val desc = buildString {
                append(report.source.fallbackLabel)
                if (targetEpisodeNumber > 0) append(" · 第 $targetEpisodeNumber 集")
                val author = report.card.author
                if (author.isNotBlank()) append(" · $author")
            }
            val values = ContentValues().apply {
                put(WatchNextPrograms.COLUMN_TYPE, if (totalEps > 1) WatchNextPrograms.TYPE_TV_EPISODE else WatchNextPrograms.TYPE_MOVIE)
                put(WatchNextPrograms.COLUMN_WATCH_NEXT_TYPE, watchNextType)
                put(WatchNextPrograms.COLUMN_LAST_ENGAGEMENT_TIME_UTC_MILLIS, System.currentTimeMillis())
                put(WatchNextPrograms.COLUMN_TITLE, title)
                put(WatchNextPrograms.COLUMN_SHORT_DESCRIPTION, desc)
                put(WatchNextPrograms.COLUMN_INTERNAL_PROVIDER_ID, contentId)
                put(WatchNextPrograms.COLUMN_DURATION_MILLIS, if (advanceToNext) 0L else report.durationSec * 1000L)
                put(WatchNextPrograms.COLUMN_LAST_PLAYBACK_POSITION_MILLIS, targetPositionSec * 1000L)
                put(WatchNextPrograms.COLUMN_POSTER_ART_ASPECT_RATIO, WatchNextPrograms.ASPECT_RATIO_16_9)
                put(WatchNextPrograms.COLUMN_INTENT_URI, buildDeepLink(report.source, report.id, targetEpisodeIndex, targetPositionSec).toString())
                if (!safePoster.isNullOrBlank()) put(WatchNextPrograms.COLUMN_POSTER_ART_URI, safePoster)
            }
            if (existingId != null) {
                if (resolver.update(TvContract.buildWatchNextProgramUri(existingId), values, null, null) > 0) return
                removeCachedProgramId(contentId)
            }
            resolver.insert(WatchNextPrograms.CONTENT_URI, values)?.let { uri ->
                runCatching { ContentUris.parseId(uri) }.getOrNull()?.takeIf { it > 0L }?.let { putCachedProgramId(contentId, it) }
            }
        }.onFailure {
            removeCachedProgramId(contentId)
            Log.d(TAG, "Watch Next sync skipped: ${it.javaClass.simpleName}")
        }
    }

    private fun findProgramId(context: Context, internalProviderId: String): Long? {
        val projection = arrayOf(
            WatchNextPrograms._ID,
            WatchNextPrograms.COLUMN_INTERNAL_PROVIDER_ID,
        )
        context.contentResolver.query(
            WatchNextPrograms.CONTENT_URI,
            projection,
            null,
            null,
            null,
        )?.use { cursor ->
            val idIdx = cursor.getColumnIndex(WatchNextPrograms._ID)
            val providerIdx = cursor.getColumnIndex(WatchNextPrograms.COLUMN_INTERNAL_PROVIDER_ID)
            while (cursor.moveToNext()) {
                if (idIdx >= 0 && providerIdx >= 0 && cursor.getString(providerIdx) == internalProviderId) {
                    return cursor.getLong(idIdx)
                }
            }
        }
        return null
    }
}
