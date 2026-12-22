package dev.margbug.mydouyin.tv.player

import android.content.Context
import android.os.Build
import android.view.Surface
import androidx.annotation.OptIn
import androidx.compose.runtime.Immutable
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.Format
import androidx.media3.common.MimeTypes
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.audio.AudioCapabilities
import androidx.media3.exoplayer.audio.AudioCapabilitiesReceiver
import androidx.media3.exoplayer.audio.AudioOutputProvider
import androidx.media3.exoplayer.audio.AudioTrackAudioOutputProvider
import kotlin.math.abs
import kotlin.math.roundToInt

/** Android 12+ display refresh-rate matching strategy for Sony BRAVIA 7 cinema playback. */
enum class FrameRateMatchMode(val id: String, val label: String) {
    SEAMLESS("seamless", "无缝匹配（推荐）"),
    ALWAYS("always", "始终匹配"),
    OFF("off", "关闭");

    @OptIn(UnstableApi::class)
    fun toMedia3Strategy(sdkInt: Int = Build.VERSION.SDK_INT): Int = when (this) {
        SEAMLESS -> C.VIDEO_CHANGE_FRAME_RATE_STRATEGY_ONLY_IF_SEAMLESS
        ALWAYS -> if (sdkInt >= Build.VERSION_CODES.S) {
            // API 31+ applies CHANGE_FRAME_RATE_ALWAYS directly on the Surface (#applySurfaceFrameRate).
            C.VIDEO_CHANGE_FRAME_RATE_STRATEGY_OFF
        } else {
            C.VIDEO_CHANGE_FRAME_RATE_STRATEGY_ONLY_IF_SEAMLESS
        }
        OFF -> C.VIDEO_CHANGE_FRAME_RATE_STRATEGY_OFF
    }

    companion object {
        fun fromId(id: String?): FrameRateMatchMode =
            entries.firstOrNull { it.id.equals(id, ignoreCase = true) } ?: SEAMLESS

        fun next(current: FrameRateMatchMode): FrameRateMatchMode =
            entries[(entries.indexOf(current) + 1) % entries.size]
    }
}

/** Applies or clears Android 12+ Surface frame-rate matching for [FrameRateMatchMode.ALWAYS]. */
internal fun applySurfaceFrameRate(surface: Surface?, frameRate: Float, mode: FrameRateMatchMode): Boolean {
    if (Build.VERSION.SDK_INT < Build.VERSION_CODES.S || surface == null || !surface.isValid) return false
    return when {
        mode == FrameRateMatchMode.ALWAYS && frameRate.isFinite() && frameRate > 0f -> {
            runCatching {
                surface.setFrameRate(
                    frameRate,
                    Surface.FRAME_RATE_COMPATIBILITY_FIXED_SOURCE,
                    Surface.CHANGE_FRAME_RATE_ALWAYS,
                )
            }.isSuccess
        }
        mode == FrameRateMatchMode.OFF -> {
            runCatching {
                surface.setFrameRate(
                    0f,
                    Surface.FRAME_RATE_COMPATIBILITY_DEFAULT,
                    Surface.CHANGE_FRAME_RATE_ONLY_IF_SEAMLESS,
                )
            }.isSuccess
        }
        else -> false
    }
}

/** Device-local cinema & Sony BRAVIA 7 / Soundbar preferences (kept per-device, not overwritten by WebDAV). */
@Immutable
data class TvCinemaPrefs(
    val earcPassthrough: Boolean = true,
    val frameRateMatch: FrameRateMatchMode = FrameRateMatchMode.SEAMLESS,
    val hongguoSplitLayout: Boolean = true,
) {
    companion object {
        private const val PREFS_NAME = "tv_cinema_prefs"

        fun load(context: Context): TvCinemaPrefs {
            val sp = context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            return TvCinemaPrefs(
                earcPassthrough = sp.getBoolean("earc_passthrough", true),
                frameRateMatch = FrameRateMatchMode.fromId(sp.getString("frame_rate_match", null)),
                hongguoSplitLayout = sp.getBoolean("hongguo_split_layout", true),
            )
        }

        fun save(context: Context, prefs: TvCinemaPrefs) {
            context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE).edit()
                .putBoolean("earc_passthrough", prefs.earcPassthrough)
                .putString("frame_rate_match", prefs.frameRateMatch.id)
                .putBoolean("hongguo_split_layout", prefs.hongguoSplitLayout)
                .apply()
        }
    }
}

/** Snapshot of HDMI eARC / Sony Soundbar bitstream encodings detected via Media3 AudioCapabilities. */
@Immutable
data class AudioCapabilitiesSnapshot(
    val supportedEncodings: Set<Int> = emptySet(),
    val maxChannelCount: Int = 2,
) {
    val supportsAc3: Boolean get() = C.ENCODING_AC3 in supportedEncodings
    val supportsEac3: Boolean get() = C.ENCODING_E_AC3 in supportedEncodings
    val supportsAtmosJoc: Boolean get() = C.ENCODING_E_AC3_JOC in supportedEncodings
    val supportsTrueHd: Boolean get() = C.ENCODING_DOLBY_TRUEHD in supportedEncodings
    val supportsDts: Boolean get() = C.ENCODING_DTS in supportedEncodings
    val supportsDtsHd: Boolean get() = C.ENCODING_DTS_HD in supportedEncodings
    val supportsDtsX: Boolean get() = C.ENCODING_DTS_UHD_P2 in supportedEncodings

    val hasBitstreamSupport: Boolean
        get() = supportsAc3 || supportsEac3 || supportsAtmosJoc || supportsTrueHd ||
            supportsDts || supportsDtsHd || supportsDtsX

    fun supportsEncoding(encoding: Int): Boolean = encoding in supportedEncodings

    /** Compact one-line status for the Settings cinema dashboard card (never truncates). */
    fun compactLabel(): String {
        val top = when {
            supportsAtmosJoc -> "Dolby Atmos 直通"
            supportsTrueHd -> "TrueHD 直通"
            supportsDtsX -> "DTS:X 直通"
            supportsDtsHd -> "DTS-HD 直通"
            supportsEac3 -> "DD+ 直通"
            supportsDts -> "DTS 直通"
            supportsAc3 -> "Dolby Digital 直通"
            else -> "PCM ${maxChannelCount}ch 软解"
        }
        return top
    }

    /** Human-readable capability summary for Settings & audio track sheet. */
    fun summaryLabel(): String {
        val names = buildList {
            if (supportsAtmosJoc) add("Dolby Atmos")
            if (supportsTrueHd) add("TrueHD")
            if (supportsEac3) add("DD+")
            if (supportsAc3) add("DD")
            if (supportsDtsX) add("DTS:X")
            if (supportsDtsHd) add("DTS-HD")
            if (supportsDts) add("DTS")
        }
        return if (names.isEmpty()) "PCM ${maxChannelCount}ch（未检测到 HDMI eARC 源码透传设备）"
        else "HDMI eARC 就绪：${names.joinToString(" · ")}（最高 ${maxChannelCount}ch）"
    }

    companion object {
        private val BITSTREAM_ENCODINGS = intArrayOf(
            C.ENCODING_AC3,
            C.ENCODING_E_AC3,
            C.ENCODING_E_AC3_JOC,
            C.ENCODING_DOLBY_TRUEHD,
            C.ENCODING_DTS,
            C.ENCODING_DTS_HD,
            C.ENCODING_DTS_UHD_P2,
        )

        @OptIn(UnstableApi::class)
        fun from(capabilities: AudioCapabilities): AudioCapabilitiesSnapshot {
            val supported = LinkedHashSet<Int>()
            for (enc in BITSTREAM_ENCODINGS) {
                if (capabilities.supportsEncoding(enc)) supported.add(enc)
            }
            return AudioCapabilitiesSnapshot(
                supportedEncodings = supported,
                maxChannelCount = capabilities.maxChannelCount.coerceAtLeast(2),
            )
        }
    }
}

enum class AudioBadgeTone {
    PASSTHROUGH,
    SPEED_FALLBACK,
    PCM,
}

/** Live audio pipeline status displayed in the top HUD and audio track drawer. */
data class AudioOutputBadge(
    val label: String,
    val tone: AudioBadgeTone,
    val bypassLoudnessProcessor: Boolean,
    val detail: String = "",
)

/** Live video technical badges (resolution, Dolby Vision/HDR10/HLG, matched frame rate). */
data class VideoTechBadges(
    val resolution: String? = null,
    val hdr: String? = null,
    val isDolbyVision: Boolean = false,
    val frameRate: String? = null,
) {
    val isEmpty: Boolean get() = resolution == null && hdr == null && frameRate == null
}

/** Media3 1.11 ignores fixed AudioCapabilities on a context-backed sink. Restrict both
 * format negotiation and the final AudioTrack configuration, including offload. */
@OptIn(UnstableApi::class)
internal class TvAudioOutputProvider(
    private val delegate: AudioOutputProvider,
    passthrough: Boolean,
) : AudioOutputProvider by delegate {
    @Volatile var passthroughAllowed = passthrough
        private set

    // Any known non-bitstream track (PCM, AAC, Opus, MP3, Vorbis, FLAC, ALAC)
    // already outputs PCM, so a speed change / 2x boost never needs to tear
    // down ExoPlayer. Unknown mime (null, before track selection) stays false.
    private fun decoded(mime: String?) = mime != null && PassthroughPolicy.encodingForMime(mime) == null

    fun updateForDecodedTrack(mime: String?, passthrough: Boolean): Boolean {
        if (!decoded(mime)) return false
        passthroughAllowed = passthrough
        return true
    }

    override fun getFormatSupport(config: AudioOutputProvider.FormatConfig): AudioOutputProvider.FormatSupport {
        if (passthroughAllowed && !decoded(config.format.sampleMimeType)) return delegate.getFormatSupport(config)
        if (config.format.sampleMimeType != MimeTypes.AUDIO_RAW) return AudioOutputProvider.FormatSupport.UNSUPPORTED
        val support = delegate.getFormatSupport(config.withoutOffload())
        return AudioOutputProvider.FormatSupport.Builder().setFormatSupportLevel(support.supportLevel).build()
    }

    override fun getOutputConfig(config: AudioOutputProvider.FormatConfig): AudioOutputProvider.OutputConfig {
        if (passthroughAllowed && !decoded(config.format.sampleMimeType)) return delegate.getOutputConfig(config)
        if (config.format.sampleMimeType != MimeTypes.AUDIO_RAW) {
            throw AudioOutputProvider.ConfigurationException("PCM output requires decoded audio")
        }
        return delegate.getOutputConfig(config.withoutOffload())
    }

    private fun AudioOutputProvider.FormatConfig.withoutOffload() =
        if (enableOffload) buildUpon().setEnableOffload(false).build() else this
}

/** Pure decision logic for HDMI eARC passthrough, loudness bypass, and HUD badges. */
@OptIn(UnstableApi::class)
object PassthroughPolicy {
    internal fun allowPassthrough(enabled: Boolean, speed: Float, forcePcmFallback: Boolean): Boolean =
        enabled && !forcePcmFallback && abs(speed - 1f) < 0.01f

    internal fun outputProvider(context: Context, allowPassthrough: Boolean) =
        TvAudioOutputProvider(AudioTrackAudioOutputProvider.Builder(context).build(), allowPassthrough)

    fun encodingForMime(mimeType: String?): Int? = when (mimeType?.lowercase()) {
        MimeTypes.AUDIO_AC3 -> C.ENCODING_AC3
        MimeTypes.AUDIO_E_AC3 -> C.ENCODING_E_AC3
        MimeTypes.AUDIO_E_AC3_JOC -> C.ENCODING_E_AC3_JOC
        MimeTypes.AUDIO_TRUEHD -> C.ENCODING_DOLBY_TRUEHD
        MimeTypes.AUDIO_DTS -> C.ENCODING_DTS
        MimeTypes.AUDIO_DTS_HD -> C.ENCODING_DTS_HD
        MimeTypes.AUDIO_DTS_UHD_P2 -> C.ENCODING_DTS_UHD_P2
        else -> null
    }

    fun shortCodecName(encoding: Int): String = when (encoding) {
        C.ENCODING_E_AC3_JOC -> "Atmos"
        C.ENCODING_DOLBY_TRUEHD -> "TrueHD"
        C.ENCODING_E_AC3 -> "DD+"
        C.ENCODING_AC3 -> "DD"
        C.ENCODING_DTS_UHD_P2 -> "DTS:X"
        C.ENCODING_DTS_HD -> "DTS-HD"
        C.ENCODING_DTS -> "DTS"
        else -> "PCM"
    }

    fun evaluateAudio(
        passthroughEnabled: Boolean,
        playbackSpeed: Float,
        audioMimeType: String?,
        channelCount: Int,
        capabilities: AudioCapabilitiesSnapshot,
        loudnessNormEnabled: Boolean,
        forcePcmFallback: Boolean = false,
    ): AudioOutputBadge {
        val encoding = encodingForMime(audioMimeType)
        val channels = channelLayout(channelCount)
        if (forcePcmFallback) {
            return AudioOutputBadge(
                label = if (loudnessNormEnabled) "PCM · 均衡" else "PCM $channels",
                tone = AudioBadgeTone.PCM,
                bypassLoudnessProcessor = !loudnessNormEnabled,
                detail = "音频输出异常，本集已切换至 PCM 软解",
            )
        }

        if (encoding != null) {
            val codec = shortCodecName(encoding)
            val sinkSupports = capabilities.supportsEncoding(encoding)
            if (passthroughEnabled && sinkSupports) {
                if (allowPassthrough(passthroughEnabled, playbackSpeed, forcePcmFallback)) {
                    return AudioOutputBadge(
                        label = "$codec · eARC 直通",
                        tone = AudioBadgeTone.PASSTHROUGH,
                        bypassLoudnessProcessor = true,
                        detail = "$codec ($channels) 源码直通至音响，已旁路软件响度均衡",
                    )
                }
                return AudioOutputBadge(
                    label = "PCM · 倍速回落",
                    tone = AudioBadgeTone.SPEED_FALLBACK,
                    bypassLoudnessProcessor = !loudnessNormEnabled,
                    detail = "当前 ${playbackSpeed}x 倍速暂无法源码透传 $codec，切回 1.0x 自动恢复直通",
                )
            }
            val pcmLabel = if (loudnessNormEnabled) "PCM · 均衡" else "PCM $channels"
            return AudioOutputBadge(
                label = pcmLabel,
                tone = AudioBadgeTone.PCM,
                bypassLoudnessProcessor = !loudnessNormEnabled,
                detail = if (!passthroughEnabled) "$codec 已软解（透传开关已关闭）" else "$codec 已软解（输出设备未声明支持该编码）",
            )
        }

        val pcmLabel = if (loudnessNormEnabled) "PCM · 均衡" else "PCM $channels"
        return AudioOutputBadge(
            label = pcmLabel,
            tone = AudioBadgeTone.PCM,
            bypassLoudnessProcessor = !loudnessNormEnabled,
            detail = "立体声/PCM 输出（$channels）",
        )
    }

    @OptIn(UnstableApi::class)
    fun evaluateVideo(format: Format?): VideoTechBadges {
        if (format == null) return VideoTechBadges()
        val height = format.height
        val width = format.width
        val maxDim = maxOf(width, height)
        val res = when {
            maxDim >= 3800 || height >= 2100 -> "4K"
            maxDim >= 2500 || height >= 1400 -> "2K"
            height >= 1000 -> "1080p"
            height >= 700 -> "720p"
            else -> null
        }
        val codecs = format.codecs.orEmpty().lowercase()
        val mime = format.sampleMimeType.orEmpty().lowercase()
        val isDv = mime == MimeTypes.VIDEO_DOLBY_VISION ||
            codecs.startsWith("dvhe") || codecs.startsWith("dvh1") || codecs.startsWith("dav1")
        val hdr = when {
            isDv -> "DV"
            format.colorInfo?.colorTransfer == C.COLOR_TRANSFER_ST2084 -> "HDR10"
            format.colorInfo?.colorTransfer == C.COLOR_TRANSFER_HLG -> "HLG"
            else -> null
        }
        val fps = format.frameRate.takeIf { it > 1f && it <= 240f }?.let { rate ->
            when {
                abs(rate - 23.976f) < 0.08f -> "23.98Hz"
                abs(rate - 24f) < 0.08f -> "24Hz"
                abs(rate - 25f) < 0.08f -> "25Hz"
                abs(rate - 29.97f) < 0.08f -> "30Hz"
                abs(rate - 50f) < 0.1f -> "50Hz"
                abs(rate - 59.94f) < 0.1f || abs(rate - 60f) < 0.1f -> "60Hz"
                abs(rate - 120f) < 0.2f -> "120Hz"
                else -> "${rate.roundToInt()}Hz"
            }
        }
        return VideoTechBadges(resolution = res, hdr = hdr, isDolbyVision = isDv, frameRate = fps)
    }

    private fun channelLayout(channels: Int): String = when {
        channels >= 8 -> "7.1"
        channels >= 6 -> "5.1"
        channels == 1 -> "1.0"
        else -> "2.0"
    }
}

/** Listens for HDMI eARC / Sony Soundbar hot-plug audio capability changes. */
@OptIn(UnstableApi::class)
internal class HdmiAudioCapabilitiesMonitor(
    private val context: Context,
    private val onChange: (AudioCapabilitiesSnapshot) -> Unit,
) {
    private val audioAttrs by lazy {
        AudioAttributes.Builder()
            .setUsage(C.USAGE_MEDIA)
            .setContentType(C.AUDIO_CONTENT_TYPE_MOVIE)
            .build()
    }

    private var receiver: AudioCapabilitiesReceiver? = null
    private var registered = false

    private fun appContextOrNull(): Context? =
        runCatching { context.applicationContext }.getOrNull()

    fun start(): AudioCapabilitiesSnapshot {
        val appCtx = appContextOrNull() ?: return AudioCapabilitiesSnapshot()
        if (registered) {
            return runCatching {
                AudioCapabilitiesSnapshot.from(AudioCapabilities.getCapabilities(appCtx, audioAttrs, null, emptyList()))
            }.getOrDefault(AudioCapabilitiesSnapshot())
        }
        val initial = runCatching {
            val r = receiver ?: AudioCapabilitiesReceiver(
                appCtx,
                AudioCapabilitiesReceiver.Listener { caps ->
                    onChange(AudioCapabilitiesSnapshot.from(caps))
                },
                audioAttrs,
                null,
            ).also { receiver = it }
            registered = true
            AudioCapabilitiesSnapshot.from(r.register())
        }.getOrElse {
            registered = false
            AudioCapabilitiesSnapshot()
        }
        onChange(initial)
        return initial
    }

    fun stop() {
        if (!registered) return
        registered = false
        runCatching { receiver?.unregister() }
    }
}
