package dev.margbug.mydouyin.tv.core

import android.content.Context
import android.hardware.display.DisplayManager
import android.media.MediaCodecInfo
import android.media.MediaCodecList
import android.os.Build
import android.provider.Settings
import android.view.Display
import androidx.annotation.OptIn
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.audio.AudioCapabilities
import dev.margbug.mydouyin.tv.BuildConfig
import java.io.File
import java.util.UUID
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/** Outcome of starting the in-process Go core. */
sealed interface CoreStart {
    data class Ready(val endpoint: CoreEndpoint) : CoreStart
    /** The APK was built without libmydouyin_core.so (e.g. `--skip-core`). */
    data class LibraryMissing(val reason: String) : CoreStart
    data class Failed(val message: String) : CoreStart
}

/** Starts and stops the Go core through [CoreBridge]; both calls are idempotent on the Go side. */
object CoreRuntime {
    /**
     * A native crash while starting kills the process before any catch runs (#224). [start] notes the
     * step it is in in this file and deletes it once the start returns, so a file left behind means the
     * last start crashed. cmd/tvcore writes Go's fatal error to [CRASH_LOG] beside it, and
     * [NativeCrash] keeps the core's stderr there for a crash before Go takes over.
     */
    private const val STARTING = "starting"
    private const val CRASH_LOG = "crash.log"
    private const val PHASE_LOAD = "load"
    private const val PHASE_START = "start"
    private const val CRASH_LINES = 16
    private const val STDERR_LINES = 12

    fun dataDir(context: Context): File = context.filesDir.resolve("core").apply { mkdirs() }

    suspend fun start(context: Context, systemProxy: String): CoreStart = withContext(Dispatchers.IO) {
        val dataDir = dataDir(context)
        val marker = dataDir.resolve(STARTING)
        dataDir.resolve(CRASH_LOG).delete()
        marker.writeText(PHASE_LOAD)
        try {
            CoreBridge.load(dataDir)?.let { return@withContext CoreStart.LibraryMissing(it.message ?: it.toString()) }
            marker.writeText(PHASE_START)
            val config = CoreStartConfig(
                deviceId = deviceId(context),
                deviceName = deviceName(context),
                appVersion = BuildConfig.VERSION_NAME,
                systemProxy = systemProxy,
                androidVideoLimits = videoDecodeLimits(context),
                androidAudioCodecs = supportedDolbyAudioCodecs(context),
            )
            val raw = runCatching {
                CoreBridge.startCore(
                    dataDir.absolutePath,
                    context.cacheDir.resolve("core").apply { mkdirs() }.absolutePath,
                    CoreJson.encodeToString(CoreStartConfig.serializer(), config),
                )
            }.getOrElse { return@withContext CoreStart.Failed(it.message ?: it.toString()) }
            parse(raw)
        } finally {
            marker.delete()
        }
    }

    /**
     * Reads [previousCrash] off the main thread without blocking startup UI on disk I/O.
     */
    suspend fun readPreviousCrash(
        dataDir: File,
        device: String,
        nativeLines: List<String>?,
    ): String? = withContext(Dispatchers.IO) {
        previousCrash(dataDir, device, nativeLines)
    }

    /**
     * What to show for a start the process did not survive, or null when the last start returned.
     * [nativeLines] is [NativeCrash.readCrashBuffer]'s, null while it is still being read.
     */
    fun previousCrash(dataDir: File, device: String, nativeLines: List<String>?): String? {
        val phase = dataDir.resolve(STARTING).takeIf { it.exists() }?.readText()?.trim() ?: return null
        val step = if (phase == PHASE_LOAD) "加载 libmydouyin_core.so" else "启动内核（startCore）"
        val log = dataDir.resolve(CRASH_LOG).takeIf { it.exists() }?.readLines()?.filter { it.isNotBlank() }.orEmpty()
        // Go writes its fatal error to stderr too: the tail only adds something when crash.log is empty.
        val stderr = if (log.isEmpty()) NativeCrash.tail(dataDir.resolve(NativeCrash.STDERR_LOG), STDERR_LINES) else emptyList()
        val sections = listOfNotNull(
            "上次打开时，应用在「$step」这一步被系统关闭了。\n$device",
            when {
                log.isNotEmpty() -> (log.take(CRASH_LINES) + listOfNotNull("…（共 ${log.size} 行）".takeIf { log.size > CRASH_LINES })).joinToString("\n")
                stderr.isNotEmpty() -> "内核 stderr 最后 ${stderr.size} 行：\n" + stderr.joinToString("\n")
                else -> null
            },
            when {
                nativeLines == null -> "正在读取系统崩溃记录…"
                nativeLines.isNotEmpty() -> "系统崩溃记录（logcat -b crash）：\n" + nativeLines.joinToString("\n")
                log.isEmpty() && stderr.isEmpty() -> "内核和系统都没有留下崩溃日志：可能被系统直接强杀。用 adb logcat 抓取 DEBUG 段可以看到原因。"
                else -> null
            },
            "把这一屏拍照发到 GitHub issue，可以帮助定位问题。",
        )
        return redactDiagnostics(sections.joinToString("\n\n"))
    }

    /** The device line of [previousCrash]: what an issue about a crash on start needs to name. */
    fun deviceLine(context: Context): String {
        val abi = runningAbi(context).orEmpty()
        return "Android ${Build.VERSION.RELEASE}（API ${Build.VERSION.SDK_INT}）· $abi" +
            " · ${Build.MANUFACTURER} ${Build.MODEL} · ${BuildConfig.VERSION_NAME}"
    }

    fun parse(raw: String): CoreStart {
        val endpoint = runCatching { CoreJson.decodeFromString(CoreEndpoint.serializer(), raw) }
            .getOrElse { return CoreStart.Failed("startCore 返回了无法解析的结果") }
        return when {
            endpoint.error.isNotEmpty() -> CoreStart.Failed(endpoint.error)
            endpoint.apiBaseUrl.isEmpty() || endpoint.token.isEmpty() -> CoreStart.Failed("startCore 没有返回 apiBaseUrl/token")
            coreAddress(endpoint.apiBaseUrl) == null -> CoreStart.Failed("内核地址必须是本机回环地址")
            else -> CoreStart.Ready(endpoint)
        }
    }

    fun stop() {
        if (CoreBridge.isLoaded) runCatching { CoreBridge.stopCore() }
    }

    /** Flush cache indexes only. Older local builds do not export this optional JNI method. */
    fun checkpointCaches() {
        if (!CoreBridge.isLoaded) return
        try {
            CoreBridge.checkpointCaches()
        } catch (_: UnsatisfiedLinkError) {
            // The next normal core shutdown will persist these indexes.
        }
    }

    /** Suspend companion loops, background cache refreshes, loopback media, and idle sockets. */
    fun suspend() {
        if (!CoreBridge.isLoaded) return
        try {
            CoreBridge.suspendCore()
        } catch (_: UnsatisfiedLinkError) {
            // Older local native builds fall back to checkpoint-only behavior.
            checkpointCaches()
        }
    }

    /** Resume the suspended Go core and return updated endpoint info if the native bridge supports it. */
    fun resume(): CoreStart? {
        if (!CoreBridge.isLoaded) return null
        val raw = try {
            CoreBridge.resumeCore()
        } catch (_: UnsatisfiedLinkError) {
            return null
        }
        return parse(raw)
    }

    fun trimMemory(level: Int) {
        if (CoreBridge.isLoaded) runCatching { CoreBridge.trimMemory(level) }
    }

    private fun deviceId(context: Context): String {
        val prefs = context.getSharedPreferences("core", Context.MODE_PRIVATE)
        return prefs.getString("deviceId", null) ?: "android-tv-${UUID.randomUUID()}".also {
            prefs.edit().putString("deviceId", it).apply()
        }
    }

    private fun deviceName(context: Context): String {
        val name = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.N_MR1) {
            runCatching { Settings.Global.getString(context.contentResolver, Settings.Global.DEVICE_NAME) }.getOrNull()
        } else {
            null
        }
        return name?.takeIf { it.isNotBlank() } ?: "${Build.MANUFACTURER} ${Build.MODEL}".trim()
    }
}

// Probe independently per size. A TV that handles 4K30 may still handle 1440p60.
// Keep the AVC path available if a vendor codec throws during enumeration.
internal fun videoDecodeLimits(context: Context? = null): List<VideoDecodeLimit> {
    val decoders = runCatching { MediaCodecList(MediaCodecList.REGULAR_CODECS).codecInfos }
        .getOrNull() ?: return emptyList()
    val displayHdr = context != null && displaySupportsHdr(context)
    val limits = mutableSetOf<VideoDecodeLimit>()
    for (decoder in decoders) {
        runCatching {
            if (decoder.isEncoder) return@runCatching
            val hardware = if (Build.VERSION.SDK_INT >= 29) decoder.isHardwareAccelerated else {
                val name = decoder.name.lowercase()
                name.startsWith("omx.") && !name.startsWith("omx.google.") && !name.startsWith("omx.ffmpeg.")
            }
            if (!hardware) return@runCatching
            for (mime in decoder.supportedTypes) {
                val codec = when (mime.lowercase()) {
                    "video/x-vnd.on2.vp9" -> "vp9"
                    "video/av01" -> "av1"
                    else -> continue
                }
                val caps = decoder.getCapabilitiesForType(mime)
                val video = caps.videoCapabilities ?: continue
                val profiles = caps.profileLevels?.map { it.profile }?.toIntArray() ?: IntArray(0)
                val hdr = decoderSupportsHdr(codec, profiles, displayHdr)
                limits += supportedVideoSizes(codec, video::areSizeAndRateSupported, hdr = hdr)
            }
        }
    }
    return limits.toList()
}

@Suppress("DEPRECATION")
internal fun displaySupportsHdr(context: Context): Boolean = runCatching {
    val dm = context.getSystemService(Context.DISPLAY_SERVICE) as? DisplayManager ?: return false
    val display = dm.getDisplay(Display.DEFAULT_DISPLAY) ?: return false
    val types = display.hdrCapabilities?.supportedHdrTypes ?: return false
    types.any {
        it == Display.HdrCapabilities.HDR_TYPE_HDR10 ||
            it == Display.HdrCapabilities.HDR_TYPE_HLG ||
            it == Display.HdrCapabilities.HDR_TYPE_HDR10_PLUS ||
            it == Display.HdrCapabilities.HDR_TYPE_DOLBY_VISION
    }
}.getOrDefault(false)

internal fun decoderSupportsHdr(
    codec: String,
    profiles: IntArray,
    displaySupportsHdr: Boolean,
): Boolean {
    if (!displaySupportsHdr) return false
    return when (codec) {
        "vp9" -> profiles.any {
            it == MediaCodecInfo.CodecProfileLevel.VP9Profile2 ||
                it == MediaCodecInfo.CodecProfileLevel.VP9Profile2HDR ||
                it == MediaCodecInfo.CodecProfileLevel.VP9Profile2HDR10Plus
        }
        "av1" -> profiles.any {
            it == AV1_PROFILE_MAIN_10 ||
                it == AV1_PROFILE_MAIN_10_HDR10 ||
                it == AV1_PROFILE_MAIN_10_HDR10_PLUS
        }
        else -> false
    }
}

private const val AV1_PROFILE_MAIN_10 = 0x2
private const val AV1_PROFILE_MAIN_10_HDR10 = 0x1000
private const val AV1_PROFILE_MAIN_10_HDR10_PLUS = 0x2000

internal fun supportedVideoSizes(
    codec: String,
    supports: (Int, Int, Double) -> Boolean,
    hdr: Boolean = false,
): List<VideoDecodeLimit> = listOf(3840 to 2160, 2560 to 1440, 1920 to 1080, 1280 to 720).mapNotNull { (width, height) ->
    val fps = listOf(60, 50, 30, 25, 24).firstOrNull {
        runCatching { supports(width, height, it.toDouble()) }.getOrDefault(false)
    } ?: return@mapNotNull null
    VideoDecodeLimit(codec, width, height, fps, hdr = hdr)
}

/** Probes HDMI eARC bitstream capabilities and built-in Dolby decoders for YouTube 5.1 audio selection. */
@OptIn(UnstableApi::class)
internal fun supportedDolbyAudioCodecs(context: Context): List<String> {
    var hasEac3 = false
    var hasAc3 = false
    runCatching {
        val caps = AudioCapabilities.getCapabilities(context, AudioAttributes.DEFAULT, null, emptyList())
        if (caps.supportsEncoding(C.ENCODING_E_AC3) || caps.supportsEncoding(C.ENCODING_E_AC3_JOC)) {
            hasEac3 = true
        }
        if (caps.supportsEncoding(C.ENCODING_AC3)) {
            hasAc3 = true
        }
    }
    runCatching {
        val decoders = MediaCodecList(MediaCodecList.REGULAR_CODECS).codecInfos
        for (decoder in decoders) {
            if (decoder.isEncoder) continue
            for (mime in decoder.supportedTypes) {
                when (mime.lowercase()) {
                    "audio/eac3", "audio/eac3-joc" -> hasEac3 = true
                    "audio/ac3" -> hasAc3 = true
                }
            }
        }
    }
    return buildList {
        if (hasEac3) add("ec-3")
        if (hasAc3) add("ac-3")
    }
}
