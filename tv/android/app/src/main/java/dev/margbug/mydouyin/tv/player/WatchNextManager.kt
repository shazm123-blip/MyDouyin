package dev.margbug.mydouyin.tv.player

import android.content.ContentUris
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.util.Log
import androidx.tvprovider.media.tv.TvContractCompat
import androidx.tvprovider.media.tv.WatchNextProgram
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ProgressReport
import java.net.URI
import java.net.URLDecoder
import java.nio.charset.StandardCharsets
import java.util.concurrent.ConcurrentHashMap

/** Parsed Google TV Watch Next deep link (`mydouyin://play?source=...&id=...&ep=...`). */
data class WatchNextLaunch(
    val source: Mode,
    val id: String,
    val episodeIndex: Int = 0,
    val positionSec: Int = 0,
)

/**
 * Syncs unfinished TV sessions into Google TV / Android TV's home screen "Continue Watching"
 * (Watch Next) row via `androidx.tvprovider:tvprovider`.
 */
object WatchNextManager {
    private const val TAG = "WatchNext"
    private const val MIN_WATCHED_SEC = 30
    private const val MIN_SERIES_WATCHED_SEC = 10
    private const val MIN_REMAINING_SEC = 120
    private const val FINISHED_RATIO = 0.92
    private val programIdCache = ConcurrentHashMap<String, Long>()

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
            val existingId = programIdCache[contentId]
                ?: findProgramId(context, contentId)?.also { programIdCache[contentId] = it }
            val totalEps = report.card?.totalEpisodes ?: 0
            if (!shouldPublish(report.positionSec, report.durationSec, report.finished, report.episodeIndex, totalEps)) {
                if (existingId != null) {
                    resolver.delete(TvContractCompat.buildWatchNextProgramUri(existingId), null, null)
                    programIdCache.remove(contentId)
                }
                return
            }
            val safePoster = sanitizePosterUri(posterUri)
            val title = report.card?.title?.takeIf { it.isNotBlank() } ?: report.id
            val desc = buildString {
                append(report.source.fallbackLabel)
                val ep = report.card?.episode ?: 0
                if (ep > 0) append(" · 第 $ep 集")
                val author = report.card?.author.orEmpty()
                if (author.isNotBlank()) append(" · $author")
            }
            val builder = WatchNextProgram.Builder()
                .setType(
                    if (totalEps > 1) TvContractCompat.WatchNextPrograms.TYPE_TV_EPISODE
                    else TvContractCompat.WatchNextPrograms.TYPE_MOVIE,
                )
                .setWatchNextType(TvContractCompat.WatchNextPrograms.WATCH_NEXT_TYPE_CONTINUE)
                .setLastEngagementTimeUtcMillis(System.currentTimeMillis())
                .setTitle(title)
                .setDescription(desc)
                .setInternalProviderId(contentId)
                .setDurationMillis(report.durationSec * 1000)
                .setLastPlaybackPositionMillis(report.positionSec * 1000)
                .setPosterArtAspectRatio(TvContractCompat.PreviewPrograms.ASPECT_RATIO_16_9)
                .setIntentUri(buildDeepLink(report.source, report.id, report.episodeIndex, report.positionSec))
            if (!safePoster.isNullOrBlank()) {
                builder.setPosterArtUri(Uri.parse(safePoster))
            }
            val values = builder.build().toContentValues()
            if (existingId != null) {
                val updated = resolver.update(TvContractCompat.buildWatchNextProgramUri(existingId), values, null, null)
                if (updated <= 0) {
                    programIdCache.remove(contentId)
                    resolver.insert(TvContractCompat.WatchNextPrograms.CONTENT_URI, values)?.let { uri ->
                        runCatching { ContentUris.parseId(uri) }.getOrNull()?.takeIf { it > 0L }?.let { programIdCache[contentId] = it }
                    }
                }
            } else {
                resolver.insert(TvContractCompat.WatchNextPrograms.CONTENT_URI, values)?.let { uri ->
                    runCatching { ContentUris.parseId(uri) }.getOrNull()?.takeIf { it > 0L }?.let { programIdCache[contentId] = it }
                }
            }
        }.onFailure {
            programIdCache.remove(contentId)
            Log.d(TAG, "Watch Next sync skipped: ${it.message}")
        }
    }

    private fun findProgramId(context: Context, internalProviderId: String): Long? {
        val projection = arrayOf(
            TvContractCompat.WatchNextPrograms._ID,
            TvContractCompat.WatchNextPrograms.COLUMN_INTERNAL_PROVIDER_ID,
        )
        context.contentResolver.query(
            TvContractCompat.WatchNextPrograms.CONTENT_URI,
            projection,
            null,
            null,
            null,
        )?.use { cursor ->
            val idIdx = cursor.getColumnIndex(TvContractCompat.WatchNextPrograms._ID)
            val providerIdx = cursor.getColumnIndex(TvContractCompat.WatchNextPrograms.COLUMN_INTERNAL_PROVIDER_ID)
            while (cursor.moveToNext()) {
                if (idIdx >= 0 && providerIdx >= 0 && cursor.getString(providerIdx) == internalProviderId) {
                    return cursor.getLong(idIdx)
                }
            }
        }
        return null
    }
}
