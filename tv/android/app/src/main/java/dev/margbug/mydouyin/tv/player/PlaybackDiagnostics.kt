package dev.margbug.mydouyin.tv.player

import android.app.ActivityManager
import android.content.Context
import android.os.Build
import android.util.Log
import androidx.annotation.OptIn
import androidx.media3.common.C
import androidx.media3.common.Format
import androidx.media3.common.MediaItem
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.VideoSize
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.DecoderReuseEvaluation
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.analytics.AnalyticsListener
import androidx.media3.exoplayer.audio.AudioSink
import dev.margbug.mydouyin.tv.BuildConfig
import dev.margbug.mydouyin.tv.core.CoreRuntime
import dev.margbug.mydouyin.tv.core.NativeCrash
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.redactDiagnostics
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/** Main-thread snapshot. Keep the last item after closing playback, without retaining its URLs or headers. */
@OptIn(UnstableApi::class)
internal class PlaybackDiagnostics(private val currentSession: () -> PlaySession?) : AnalyticsListener {
    private var sessionId: String? = null
    private var summary = "暂无播放记录"
    private var videoDecoder = "—"
    private var audioDecoder = "—"
    private var audioInput = "—"
    private var audioOutput = "—"
    private var resolution = "—"
    private var dropped = 0L
    private var buffer = "—"
    private val events = ArrayDeque<String>()

    override fun onMediaItemTransition(eventTime: AnalyticsListener.EventTime, mediaItem: MediaItem?, reason: Int) {
        if (mediaItem == null) return
        val s = currentSession() ?: return
        if (sessionId == s.sessionId) return
        sessionId = s.sessionId
        val quality = s.qualities.firstOrNull { it.active }?.label ?: "自动"
        summary = "mode=${s.source.id}\n" +
            "streamType=${s.streamType.ifBlank { s.streamKind.name }}  quality=${safeText(quality)}  isLive=${s.isLive}"
        if (s.videoCodec.isNotBlank()) summary += "\nvideoCodec=${safeText(s.videoCodec)}"
        // Keep the decoder names: Media3 reuses a codec for the next item without reporting it again.
        // A new player starts them over in [attach].
        resolution = "—"
        dropped = 0L
        buffer = "—"
    }

    fun attach(player: ExoPlayer) {
        videoDecoder = "—"
        audioDecoder = "—"
        audioInput = "—"
        audioOutput = "—"
        player.addAnalyticsListener(this)
    }

    override fun onVideoDecoderInitialized(eventTime: AnalyticsListener.EventTime, decoderName: String, initializedTimestampMs: Long, initializationDurationMs: Long) {
        videoDecoder = decoderName
    }

    override fun onAudioDecoderInitialized(eventTime: AnalyticsListener.EventTime, decoderName: String, initializedTimestampMs: Long, initializationDurationMs: Long) {
        audioDecoder = decoderName
    }

    override fun onAudioInputFormatChanged(
        eventTime: AnalyticsListener.EventTime,
        format: Format,
        decoderReuseEvaluation: DecoderReuseEvaluation?,
    ) {
        audioInput = "${format.sampleMimeType}  ${format.channelCount} ch  ${format.sampleRate} Hz"
        Log.i("MyMediaAudio", "input $audioInput")
    }

    // AudioTrack describes Android's output, not the downstream HDMI receiver.
    override fun onAudioTrackInitialized(eventTime: AnalyticsListener.EventTime, audioTrackConfig: AudioSink.AudioTrackConfig) {
        with(audioTrackConfig) {
            val codec = when (encoding) {
                C.ENCODING_PCM_16BIT -> "PCM16"
                C.ENCODING_PCM_FLOAT -> "PCM float"
                else -> PassthroughPolicy.shortCodecName(encoding)
            }
            audioOutput = "$codec  encoding=$encoding  mask=0x${channelConfig.toString(16)}  $sampleRate Hz"
        }
        Log.i("MyMediaAudio", "AudioTrack $audioOutput")
    }

    override fun onVideoSizeChanged(eventTime: AnalyticsListener.EventTime, videoSize: VideoSize) {
        if (videoSize.width > 0 && videoSize.height > 0) {
            resolution = "${videoSize.width}×${videoSize.height}  pixelWidthHeightRatio=${videoSize.pixelWidthHeightRatio}"
        }
    }

    override fun onDroppedVideoFrames(eventTime: AnalyticsListener.EventTime, droppedFrames: Int, elapsedMs: Long) {
        dropped += droppedFrames
    }

    fun sample(player: Player) {
        val state = when (player.playbackState) {
            Player.STATE_BUFFERING -> "缓冲中"
            Player.STATE_ENDED -> "已结束"
            Player.STATE_READY -> if (player.isPlaying) "播放中" else "暂停"
            else -> "空闲"
        }
        buffer = "$state  ${(player.bufferedPosition - player.currentPosition).coerceAtLeast(0)} ms"
    }

    fun record(error: PlaybackException) = record(formatPlaybackErrorRecord(error))

    private fun formatPlaybackErrorRecord(error: PlaybackException): String = buildString {
        append("${error.errorCodeName} (${error.errorCode})")
        var cause = error.cause ?: return@buildString
        val seen = mutableListOf<Throwable>(error)
        val whitespace = Regex("""[\s\p{Z}\u0085]+""")
        repeat(3) { depth ->
            if (seen.any { it === cause }) return@buildString
            seen += cause
            append(if (depth == 0) ": " else " <- ")
            append(cause.javaClass.simpleName.ifEmpty { cause.javaClass.name })
            val message = cause.message.orEmpty().replace(whitespace, " ").trim()
            if (message.isNotEmpty()) append(": ${safeText(message).take(100)}")
            cause = cause.cause ?: return@buildString
        }
    }

    fun record(code: String) {
        if (events.size == 10) events.removeFirst()
        val time = SimpleDateFormat("MM-dd HH:mm:ss", Locale.ROOT).format(Date())
        events.addLast("$time  ${redactDiagnostics(code)}")
    }

    fun report(context: Context): String = buildString {
        val am = context.getSystemService(Context.ACTIVITY_SERVICE) as? ActivityManager
        appendLine("MyMedia ${BuildConfig.VERSION_NAME} (${BuildConfig.VERSION_CODE})")
        appendLine("设备  ${Build.MANUFACTURER} ${Build.MODEL}")
        appendLine("BOARD=${Build.BOARD}  HARDWARE=${Build.HARDWARE}")
        appendLine("ABI  ${Build.SUPPORTED_ABIS.joinToString()}")
        appendLine("Android ${Build.VERSION.RELEASE}  SDK=${Build.VERSION.SDK_INT}  lowRamDevice=${am?.isLowRamDevice}")
        appendLine("\n最近播放")
        appendLine(summary)
        appendLine("视频解码器  $videoDecoder")
        appendLine("音频解码器  $audioDecoder")
        appendLine("音频输入  $audioInput")
        appendLine("Android 音频输出  $audioOutput")
        appendLine("分辨率  $resolution")
        appendLine("累计掉帧  $dropped")
        appendLine("缓冲  $buffer")
        val disk = MediaDiskCache.stats()
        val hit = disk.hitPercent?.let { String.format(Locale.ROOT, "%.1f%%", it) } ?: "暂无播放读取"
        appendLine("Media3 可缓存点播（本次运行，字节）  命中率 $hit")
        appendLine("播放读取 ${disk.playbackBytes}  同会话命中 ${disk.sameSession}  跨会话命中 ${disk.otherSession}  上游 ${disk.playbackUpstream}")
        appendLine("上游中冷启动旁路 coldBypassBytes ${disk.coldBypassBytes}")
        appendLine("预取上游 ${disk.prefetchUpstream}  总写入 ${disk.written}")
        appendLine("\n最近错误与恢复")
        append(events.joinToString("\n").ifEmpty { "暂无" })
    }.let(::redactDiagnostics)

    suspend fun nativeSummary(context: Context): String = withContext(Dispatchers.IO) {
        val dir = CoreRuntime.dataDir(context)
        val stderr = NativeCrash.tail(dir.resolve(NativeCrash.STDERR_LOG), 6).ifEmpty {
            NativeCrash.tail(dir.resolve(NativeCrash.STDERR_PREV), 6)
        }
        val lines = stderr + NativeCrash.readCrashBuffer().take(10)
        if (lines.isEmpty()) "" else lines.joinToString("\n", prefix = "\n\n内核 stderr / 崩溃摘要\n") { safeText(it) }
    }

    private fun safeText(value: String): String = redactDiagnostics(value).take(240)
}

/** Require sustained playback with an audio track and no video output. A seek or pause starts a new window. */
internal class VodFreezeTracker {
    private var lastPosition = -1L
    private var lastFrames = -1
    private var sinceMs = 0L

    fun observe(nowMs: Long, positionMs: Long, frames: Int?): Boolean {
        if (frames == null || frames != lastFrames || positionMs - lastPosition !in 1..4_000L) sinceMs = nowMs
        lastFrames = frames ?: -1
        lastPosition = positionMs
        return frames != null && nowMs - sinceMs >= 8_000L
    }
}

/**
 * Require [STALL_MS] of buffering while playing with [MIN_BUFFERED_MS] already loaded ahead. The
 * network is keeping up, so the renderers are what never become ready (#735).
 */
internal class VodStallTracker {
    private var sinceMs = -1L

    fun observe(nowMs: Long, bufferingWhilePlaying: Boolean, bufferedAheadMs: Long): Boolean {
        if (!bufferingWhilePlaying || bufferedAheadMs < MIN_BUFFERED_MS) {
            sinceMs = -1L
            return false
        }
        if (sinceMs < 0) sinceMs = nowMs
        return nowMs - sinceMs >= STALL_MS
    }

    companion object {
        const val MIN_BUFFERED_MS = 5_000L
        const val STALL_MS = 8_000L
    }
}
