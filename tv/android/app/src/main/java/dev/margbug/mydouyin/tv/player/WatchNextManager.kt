package dev.margbug.mydouyin.tv.player

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.util.Log
import androidx.tvprovider.media.tv.TvContractCompat
import androidx.tvprovider.media.tv.WatchNextProgram
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ProgressReport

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
    private const val MIN_REMAINING_SEC = 120
    private const val FINISHED_RATIO = 0.92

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

    fun shouldPublish(positionSec: Int, durationSec: Int, finished: Boolean): Boolean {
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
            val existingId = findProgramId(context, contentId)
            if (!shouldPublish(report.positionSec, report.durationSec, report.finished)) {
                if (existingId != null) {
                    resolver.delete(TvContractCompat.buildWatchNextProgramUri(existingId), null, null)
                }
                return
            }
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
                    if ((report.card?.totalEpisodes ?: 0) > 1) TvContractCompat.WatchNextPrograms.TYPE_TV_EPISODE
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
            if (!posterUri.isNullOrBlank()) {
                builder.setPosterArtUri(Uri.parse(posterUri))
            }
            val values = builder.build().toContentValues()
            if (existingId != null) {
                resolver.update(TvContractCompat.buildWatchNextProgramUri(existingId), values, null, null)
            } else {
                resolver.insert(TvContractCompat.WatchNextPrograms.CONTENT_URI, values)
            }
        }.onFailure {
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
