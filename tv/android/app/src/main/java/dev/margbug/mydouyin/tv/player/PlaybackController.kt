package dev.margbug.mydouyin.tv.player

import android.app.ActivityManager
import android.content.Context
import android.media.MediaMetadata
import android.media.session.MediaSession
import android.media.session.PlaybackState
import android.os.Looper
import android.os.SystemClock
import android.util.Log
import androidx.annotation.OptIn
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.Format
import androidx.media3.common.MediaItem
import androidx.media3.common.MimeTypes
import androidx.media3.common.PlaybackException
import androidx.media3.common.PlaybackParameters
import androidx.media3.common.Player
import androidx.media3.common.Tracks
import androidx.media3.common.VideoSize
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.DataSource
import androidx.media3.datasource.okhttp.OkHttpDataSource
import androidx.media3.exoplayer.DefaultLoadControl
import androidx.media3.exoplayer.DefaultRenderersFactory
import androidx.media3.exoplayer.ExoPlaybackException
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.Renderer
import androidx.media3.exoplayer.audio.DefaultAudioSink
import androidx.media3.exoplayer.dash.DashMediaSource
import androidx.media3.exoplayer.dash.DefaultDashChunkSource
import androidx.media3.exoplayer.hls.HlsMediaSource
import androidx.media3.exoplayer.source.MediaSource
import androidx.media3.exoplayer.source.MergingMediaSource
import androidx.media3.exoplayer.source.ProgressiveMediaSource
import androidx.media3.exoplayer.source.chunk.BundledChunkExtractor
import androidx.media3.exoplayer.source.chunk.ChunkExtractor
import androidx.media3.exoplayer.text.TextOutput
import androidx.media3.extractor.ExtractorsFactory
import androidx.media3.extractor.flv.FlvExtractor
import androidx.media3.extractor.mkv.MatroskaExtractor
import androidx.media3.extractor.mp3.Mp3Extractor
import androidx.media3.extractor.mp4.FragmentedMp4Extractor
import androidx.media3.extractor.mp4.Mp4Extractor
import androidx.media3.extractor.text.SubtitleParser as Media3SubtitleParser
import androidx.media3.extractor.ts.AdtsExtractor
import androidx.media3.extractor.ts.TsExtractor
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.DanmakuItem
import dev.margbug.mydouyin.tv.core.DanmakuMode
import dev.margbug.mydouyin.tv.core.DanmakuPage
import dev.margbug.mydouyin.tv.core.Episode
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.ProgressReport
import dev.margbug.mydouyin.tv.core.StreamType
import dev.margbug.mydouyin.tv.core.SubtitleTrack
import dev.margbug.mydouyin.tv.core.TvSettings
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.util.Collections
import java.util.concurrent.atomic.AtomicBoolean
import okhttp3.Call
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener

/** [this] with the episodes whose ids are in [ids] marked played through (#773). */
internal fun List<Episode>.withWatched(ids: Set<String>): List<Episode> =
    if (none { !it.watched && it.id in ids }) this
    else map { if (!it.watched && it.id in ids) it.copy(watched = true) else it }

internal val PlaySession.watchedEpisodeIds: Set<String>
    get() = episodes.filter { it.watched }.mapTo(HashSet()) { it.id }

/**
 * [this], resolved after [previous] of the same series, keeping the episodes [previous] saw played
 * through: a prefetched next episode was resolved before its predecessor ended (#773).
 */
internal fun PlaySession.keepingWatchedFrom(previous: PlaySession?): PlaySession =
    if (previous == null || previous.source != source || previous.id != id) this
    else copy(episodes = episodes.withWatched(previous.watchedEpisodeIds))

// Preserve Media3's AVC and HEVC sample-dependency parsing when seeking within a GOP.
@OptIn(UnstableApi::class)
private const val FRAGMENT_FLAGS = FragmentedMp4Extractor.FLAG_READ_WITHIN_GOP_SAMPLE_DEPENDENCIES or
    FragmentedMp4Extractor.FLAG_READ_WITHIN_GOP_SAMPLE_DEPENDENCIES_H265

// Each progressive input (including separate audio) needs fresh, stateful extractors.
// Probe fragmented MP4 first. The TV uses CueTrack and SubtitleLayer for core-provided subtitles.
@OptIn(UnstableApi::class)
internal val tvExtractors = ExtractorsFactory {
    val noText = Media3SubtitleParser.Factory.UNSUPPORTED
    arrayOf(
        FragmentedMp4Extractor(noText, FRAGMENT_FLAGS),
        Mp4Extractor(
            noText, Mp4Extractor.FLAG_READ_WITHIN_GOP_SAMPLE_DEPENDENCIES or
                Mp4Extractor.FLAG_READ_WITHIN_GOP_SAMPLE_DEPENDENCIES_H265,
        ),
        TsExtractor(noText),
        MatroskaExtractor(noText), FlvExtractor(), Mp3Extractor(), AdtsExtractor(),
    )
}

// DASH's bundled factory would pull still-image and standalone subtitle extractors back in.
@OptIn(UnstableApi::class)
internal val tvDashExtractors = ChunkExtractor.Factory { type, format, emsg, captions, emsgOutput, _ ->
    val noText = Media3SubtitleParser.Factory.UNSUPPORTED
    val extractor = when {
        type == C.TRACK_TYPE_TEXT || type == C.TRACK_TYPE_IMAGE -> null
        MimeTypes.isMatroska(format.containerMimeType) ->
            MatroskaExtractor(noText, MatroskaExtractor.FLAG_DISABLE_SEEK_FOR_CUES)
        else -> FragmentedMp4Extractor(
            noText, if (emsg) FRAGMENT_FLAGS or FragmentedMp4Extractor.FLAG_ENABLE_EMSG_TRACK else FRAGMENT_FLAGS,
            null, null, captions, emsgOutput,
        )
    }
    extractor?.let { BundledChunkExtractor(it, type, format) }
}

/**
 * Owns the single ExoPlayer. TV SoCs allow one or two hardware decoders, so [suspend] (Activity
 * onStop) releases the player and its MediaCodecs outright, and [resume] (onStart) rebuilds it at
 * the saved position without the user noticing.
 */
@OptIn(UnstableApi::class)
class PlaybackController(
    private val context: Context,
    private val scope: CoroutineScope,
    private val client: () -> CoreClient?,
    private val settings: () -> TvSettings,
    /** Playback reached the end (or the outro to skip): the owner picks what plays next. */
    private val onEnded: () -> Unit,
    /** Live stream hit a playback error: return true if the owner took over recovery (downgrade/reconnect). */
    private val onLiveError: (PlaybackException) -> Boolean = { false },
    /** Live stream suffered chronic buffering stalls after rendering frames: return true if the owner downgraded. */
    private val onLiveStall: () -> Boolean = { false },
    private val clockMs: () -> Long = { SystemClock.uptimeMillis() },
    /** The notification's 上一个 (-1) / 下一个 (+1) during background video: the owner steps the feed or episodes. */
    private val onSkip: (Int) -> Unit = {},
    /**
     * An on-demand stream failed to decode again after a rebuild, or at once when it is beyond every
     * decoder (#930): return true if the owner switched to a quality the device can decode (#763).
     * The argument is the failed video's lines (its short side) when known, for a 智能 pick that
     * names none.
     */
    private val onVodDecodeFailure: (failedLines: Int?) -> Boolean = { false },
    private val onVodStreamError: (PlaybackException, Boolean) -> Boolean = { _, _ -> false },
    private val onFirstFrame: () -> Unit = {},
    private val onPlayingStarted: () -> Unit = {},
    private val cinemaPrefs: () -> TvCinemaPrefs = { TvCinemaPrefs() },
    private val onPrefetchReady: (Boolean) -> Unit = {},
    private val onContinueSleep: (() -> Unit)? = null,
) {
    var player: ExoPlayer? by mutableStateOf(null)
        private set
    var session: PlaySession? by mutableStateOf(null)
        private set
    var request: PlayRequest? by mutableStateOf(null)
        private set
    var isPlaying by mutableStateOf(false)
        private set
    var playWhenReady by mutableStateOf(true)
        private set
    var ended by mutableStateOf(false)
        private set
    var buffering by mutableStateOf(false)
        private set
    /** True between starting a video/episode switch and [open] receiving the resolved session (#265). */
    var switching by mutableStateOf(false)
        private set
    /** True once the active session has rendered its first video frame, or playback has advanced past it (#265). */
    var renderedFirstFrame by mutableStateOf(false)
        private set
    /**
     * True during an in-series episode handoff after a frame of that series has rendered (#492).
     * Holds the previous episode's frame on the surface without flashing the series poster cover.
     */
    var preserveSeriesFrame by mutableStateOf(false)
        private set
    var error: String? by mutableStateOf(null)
        private set
    /** A manual pick lasts for this title, including episode and quality changes. */
    private var speedOverride by mutableStateOf<Float?>(null)
    val speed: Float
        get() = if (session?.isLive == true) 1f else speedOverride ?: normalizeDefaultSpeed(settings().defaultSpeed)
    /** A held 2× (long press, held →) plays over [speed] and hands back to it on release. */
    var boosted by mutableStateOf(false)
        private set
    internal val rate: Float get() = if (boosted) BOOST_SPEED else speed
    private var placeholderAspect by mutableFloatStateOf(16f / 9f)
    internal var measuredAspect by mutableStateOf<Float?>(null)
        private set
    val videoAspect: Float get() = measuredAspect ?: placeholderAspect
    internal var manualLandscape by mutableStateOf<Boolean?>(null)
    var cues: CueTrack? by mutableStateOf(null)
        private set
    var subtitleId: String? by mutableStateOf(null)
        private set
    var subtitleOffsetMs by mutableLongStateOf(0L)
        private set
    var audioCapabilities by mutableStateOf(AudioCapabilitiesSnapshot())
        private set
    var audioBadge by mutableStateOf(AudioOutputBadge("PCM 2.0", AudioBadgeTone.PCM, bypassLoudnessProcessor = true))
        private set
    var videoBadges by mutableStateOf(VideoTechBadges())
        private set
    val frameRateMatchMode: FrameRateMatchMode
        get() = cinemaPrefs().frameRateMatch
    val videoFrameRate: Float
        get() = player?.videoFormat?.frameRate?.takeIf { it > 0f } ?: 0f
    var inPictureInPicture by mutableStateOf(false)

    val danmaku = DanmakuScheduler()
    private var mediaSession: MediaSession? = null
    private var mediaSessionSeq = 0
    private var builtForLive: Boolean? = null
    private var audioOutput: TvAudioOutputProvider? = null
    private val builtForPassthrough: Boolean? get() = audioOutput?.passthroughAllowed
    private val allowPassthrough: Boolean
        get() = PassthroughPolicy.allowPassthrough(cinemaPrefs().earcPassthrough, rate, forcePcmFallback)
    private var mediaPrefetchJob: Job? = null
    private val prefetchGate = PrefetchGate()
    private var prefetchReady = false
    private val audioCapsMonitor = HdmiAudioCapabilitiesMonitor(context) { snapshot ->
        audioCapabilities = snapshot
        refreshAudioAndVideoBadges()
    }
    private var resumeAtMs = 0L
    internal var resumePlaying = true
        private set
    private var firstFrameAnchorMs = 0L
    private var progressJob: Job? = null
    private var firstFrameJob: Job? = null
    private var liveSocket: WebSocket? = null
    private var endedFired = false
    /** True while paused by the sleep timer, so [suspend] tears down cleanly. */
    private var pausedForSleep by mutableStateOf(false)
    private var backgrounded by mutableStateOf(false)
    private var pauseGrace: Job? = null
    private var subtitleJob: Job? = null
    private var subtitleGeneration = 0L
    private var selectedSubtitle: SubtitleTrack? = null
    internal val samplingAllowed: Boolean
        get() = !backgrounded && playWhenReady && !pausedForSleep && !switching && !ended && error == null && session != null
    /** Core session ID that has not yet been torn down with `DELETE /api/v1/play/{id}` (#468). */
    private var activeCoreSessionId: String? = null
    private val liveStallTracker = LiveStallTracker()
    private var behindLiveWindowRecoveries = 0
    private var lastBehindLiveWindowAtMs = Long.MIN_VALUE
    private var forcePcmFallback = false

    var positionRevision by mutableLongStateOf(0L)
        private set

    private val listener = object : Player.Listener {
        override fun onPositionDiscontinuity(oldPosition: Player.PositionInfo, newPosition: Player.PositionInfo, reason: Int) {
            positionRevision++
            syncMediaSessionState()
            if (reason == Player.DISCONTINUITY_REASON_SEEK && renderedFirstFrame) {
                interruptPrefetch()
                loadSegmentFor(newPosition.positionMs)
            }
        }

        override fun onIsPlayingChanged(playing: Boolean) {
            if (!switching) {
                isPlaying = playing
                if (playing) {
                    ended = false
                    if (session?.isLive == true) syncLiveDanmaku()
                    onPlayingStarted()
                }
                syncMediaSessionState()
            }
        }
        override fun onPlayWhenReadyChanged(playWhenReady: Boolean, reason: Int) {
            if (!switching) {
                this@PlaybackController.playWhenReady = playWhenReady
                if (!playWhenReady) isPlaying = false
                updateOverlayPlayback()
                syncMediaSessionState()
            }
        }
        override fun onPlaybackStateChanged(state: Int) {
            if (switching) return
            buffering = state == Player.STATE_BUFFERING
            if (buffering) interruptPrefetch()
            if (state == Player.STATE_ENDED) fireEnded()
            checkLiveStall(state, player?.playWhenReady == true)
            refreshAudioAndVideoBadges()
            syncMediaSessionState()
        }
        override fun onTracksChanged(tracks: Tracks) {
            refreshAudioAndVideoBadges()
        }
        override fun onPlaybackParametersChanged(playbackParameters: PlaybackParameters) {
            refreshAudioAndVideoBadges()
            syncMediaSessionState()
        }
        override fun onRenderedFirstFrame() {
            onFirstFrameRendered()
            refreshAudioAndVideoBadges()
        }
        override fun onPlayerError(e: PlaybackException) {
            handlePlayerError(e)
        }
        override fun onVideoSizeChanged(size: VideoSize) {
            onVideoSize(size)
            refreshAudioAndVideoBadges()
        }
    }

    /** The card the user opened; its author id and badge go into progress reports. */
    private var origin: MediaCard? = null

    fun startAudioCapabilitiesMonitor() {
        audioCapsMonitor.start()
    }

    fun refreshAudioCapabilities(): AudioCapabilitiesSnapshot {
        val fresh = audioCapsMonitor.start()
        audioCapabilities = fresh
        refreshAudioAndVideoBadges()
        return fresh
    }

    fun stopAudioCapabilitiesMonitor() {
        audioCapsMonitor.stop()
    }

    fun adjustSubtitleOffset(deltaMs: Long) {
        subtitleOffsetMs = (subtitleOffsetMs + deltaMs).coerceIn(-15_000L, 15_000L)
    }

    fun resetSubtitleOffset() {
        subtitleOffsetMs = 0L
    }

    /** Stops the current stream at once while the next video or episode is being resolved (#265). */
    fun prepareSwitch(targetCard: MediaCard? = null) {
        cancelMediaPrefetch()
        cancelSubtitle()
        if (!switching && !endedFired) reportProgress(flush = true)
        progressJob?.cancel()
        firstFrameJob?.cancel()
        firstFrameJob = null
        closeLive()
        closeCoreSession()
        danmaku.clear()
        switching = true
        pausedForSleep = false
        renderedFirstFrame = false
        preserveSeriesFrame = false
        subtitleOffsetMs = 0L
        buffering = true
        error = null
        endedFired = false
        ended = false
        resetLiveRecovery()
        placeholderAspect = targetCard?.let { expectedAspectFor(it) } ?: videoAspect
        measuredAspect = null
        player?.let { p ->
            p.playWhenReady = false
            p.stop()
            p.clearMediaItems()
        }
        isPlaying = false
    }

    /** True when switching episodes within the currently visible multi-episode video series (#492). */
    internal fun canSeamlessEpisodeSwitch(): Boolean {
        val s = session ?: return false
        return s.episodes.size > 1 &&
            (renderedFirstFrame || preserveSeriesFrame)
    }

    /**
     * Stop loading and decoding while keeping the surface and last series frame (#492).
     */
    fun prepareEpisodeSwitch() {
        if (!canSeamlessEpisodeSwitch()) {
            prepareSwitch()
            return
        }
        cancelMediaPrefetch()
        cancelSubtitle()
        if (!switching && !endedFired) reportProgress(flush = true)
        progressJob?.cancel()
        firstFrameJob?.cancel()
        firstFrameJob = null
        closeLive()
        danmaku.clear()
        switching = true
        preserveSeriesFrame = true
        pausedForSleep = false
        renderedFirstFrame = false
        buffering = true
        error = null
        endedFired = false
        ended = false
        resetLiveRecovery()
        player?.let { p ->
            p.playWhenReady = false
            if (p.isCommandAvailable(Player.COMMAND_STOP)) p.stop()
        }
        closeCoreSession()
        isPlaying = false
    }

    /** Ends a pending switch when resolving the next stream fails, keeping the error visible on stage. */
    fun failSwitch(message: String) {
        // A foreground reopen has a retained session but no player to return to.
        if (!switching && reopenRequestAfterSuspend() == null) return
        cancelMediaPrefetch()
        firstFrameJob?.cancel()
        firstFrameJob = null
        switching = false
        buffering = false
        error = message
    }

    /** Starts [session]. [startAtSec] overrides the session's resume point (handoff, route/quality switch). */
    fun open(
        session: PlaySession, request: PlayRequest, startAtSec: Int? = null,
        origin: MediaCard? = null, playWhenReady: Boolean = true,
    ) {
        if (!switching && !endedFired) reportProgress(flush = true)
        cancelMediaPrefetch()
        // Media3 fixes the live/VOD LoadControl buffers when the player is built.
        if (builtForLive != null && builtForLive != session.isLive) {
            releasePlayerAndSession()
        }
        // Preparing the player can synchronously publish playWhenReady and start the new socket.
        // Retire only the previous room, before that callback can run.
        closeLive()
        danmaku.clear()
        applyOpenedState(session, request, startAtSec, origin, playWhenReady)
        // A different episode clears an AudioTrack fallback. A different title can also
        // reset the speed. Compare the final policy before reusing the previous sink.
        if (builtForPassthrough != null && builtForPassthrough != allowPassthrough) {
            releasePlayerAndSession()
        }
        val p = player ?: build()
        prepare(p, session)
        loadOverlays(session)
        startProgressLoop()
        if (!renderedFirstFrame) startFirstFrameFallback(session.sessionId)
        refreshAudioAndVideoBadges()
    }

    internal fun applyOpenedState(
        session: PlaySession, request: PlayRequest, startAtSec: Int? = null,
        origin: MediaCard? = null, playWhenReady: Boolean = true,
    ) {
        cancelSubtitle()
        prefetchGate.opened(clockMs())
        prefetchReady = false
        val previous = this.session
        val previousCoreId = activeCoreSessionId
        val nextCoreId = session.sessionId.takeIf { it.isNotBlank() }
        activeCoreSessionId = nextCoreId
        if (previousCoreId != null && previousCoreId != nextCoreId) {
            closeCoreSession(previousCoreId)
        }
        val sameItem = previous != null &&
            previous.source == session.source &&
            previous.id == session.id
        val sameEpisode = sameItem && previous.currentEpisodeIndex == session.currentEpisodeIndex
        val keepRendered = !switching &&
            renderedFirstFrame &&
            sameEpisode &&
            (!session.isLive || previous.streamUrl == session.streamUrl)
        val keepSeriesFrame = sameItem &&
            previous.episodes.size > 1 &&
            session.episodes.size > 1 &&
            !keepRendered &&
            (renderedFirstFrame || preserveSeriesFrame)
        if (!sameItem || session.isLive) {
            speedOverride = null
            boosted = false
        }
        val sameHongguoDrama = sameItem && session.source == Mode.HONGGUO
        if (!sameEpisode && !sameHongguoDrama) manualLandscape = null
        measuredAspect = null
        this.session = session.keepingWatchedFrom(previous)
        this.request = request
        if (origin != null && origin.source == session.source && origin.id == session.id) this.origin = origin
        else if (this.origin?.id != session.id) this.origin = null
        switching = false
        pausedForSleep = false
        renderedFirstFrame = keepRendered
        preserveSeriesFrame = keepSeriesFrame
        error = null
        endedFired = false
        ended = false
        behindLiveWindowRecoveries = 0
        lastBehindLiveWindowAtMs = Long.MIN_VALUE
        if (!sameEpisode) forcePcmFallback = false
        liveStallTracker.reset(clearCooldown = !sameItem)
        placeholderAspect = session.aspectRatio.takeIf { it > 0f }
            ?: this.origin?.let { expectedAspectFor(it) }
            ?: if (session.isVertical) Aspect.VERTICAL.ratio else Aspect.LANDSCAPE.ratio
        var start = if (session.isLive) 0 else (startAtSec ?: session.resumePositionSec)
        if (!session.isLive && settings().skipIntroOutro && session.skipIntroSec > 0 && start < session.skipIntroSec) start = session.skipIntroSec
        resumeAtMs = start * 1000L
        firstFrameAnchorMs = resumeAtMs
        resumePlaying = playWhenReady
        this.playWhenReady = playWhenReady
    }

    fun close() {
        cancelSubtitle()
        if (!switching && !endedFired) reportProgress(flush = true)
        progressJob?.cancel()
        firstFrameJob?.cancel()
        firstFrameJob = null
        closeLive()
        closeCoreSession()
        releasePlayerAndSession()
        session = null
        measuredAspect = null
        manualLandscape = null
        request = null
        origin = null
        switching = false
        pausedForSleep = false
        renderedFirstFrame = false
        preserveSeriesFrame = false
        firstFrameAnchorMs = 0L
        isPlaying = false
        playWhenReady = false
        ended = false
        buffering = false
        error = null
        cues = null
        subtitleOffsetMs = 0L
        videoBadges = VideoTechBadges()
        danmaku.clear()
        speedOverride = null
        boosted = false
        resetLiveRecovery()
    }

    private fun releasePlayerAndSession() {
        cancelMediaPrefetch()
        builtForLive = null
        audioOutput = null
        runCatching {
            mediaSession?.isActive = false
            mediaSession?.release()
        }
        mediaSession = null
        player?.let(::releaseForRebuild)
        player = null
    }

    internal fun resetLiveRecovery() {
        behindLiveWindowRecoveries = 0
        lastBehindLiveWindowAtMs = Long.MIN_VALUE
        liveStallTracker.reset(clearCooldown = true)
    }

    internal val diagnostics = PlaybackDiagnostics { session }
    private var recoveredSessionId: String? = null

    private fun onVodCodecOrFreezeError(
        s: PlaySession,
        reason: String,
        failed: Format? = player?.videoFormat,
        beyondDevice: Boolean = false,
    ): Boolean {
        if (player == null || s.isLive) return false
        // A format past every decoder's declared profile or level fails the same way on a fresh
        // player, as High@5.2 AVC on MTK tablets (#930): step down at once instead.
        if (!beyondDevice && recoveredSessionId != s.sessionId) {
            recoveredSessionId = s.sessionId
            return rebuildPlayer(s, "codec_recovery $reason")
        }
        // Media3 already tried every decoder for this format, so the rebuild failing too means the
        // stream is beyond this device, as 1080P High@5.1 AVC on old Amlogic boxes (#763).
        if (!onVodDecodeFailure(failed?.lines())) return false
        diagnostics.record("quality_fallback $reason")
        return true
    }

    /** Releases the player and its codecs and starts [s] again where it stopped. */
    private fun rebuildPlayer(s: PlaySession, event: String, play: Boolean? = null): Boolean {
        val p = player ?: return false
        buffering = true
        error = null
        // Finish dispatching Media3's error/idle callbacks before releasing the old player.
        scope.launch(Dispatchers.Main) {
            if (switching || player !== p || session?.sessionId != s.sessionId) return@launch
            resumeAtMs = p.currentPosition.coerceAtLeast(0)
            resumePlaying = play ?: p.playWhenReady
            diagnostics.record("$event @${resumeAtMs}ms")
            releasePlayerAndSession()
            resumePlayer()
        }
        return true
    }

    /**
     * The player is about to be replaced while the view still shows it: the old codec lets go of the
     * surface before the new player attaches, so the new codec's `setOutputSurface` does not find it
     * still connected (#930).
     */
    private fun releaseForRebuild(p: ExoPlayer) {
        p.removeListener(listener)
        p.clearVideoSurface()
        p.release()
    }

    internal fun handlePlayerError(e: PlaybackException) {
        if (switching) return
        player?.let(diagnostics::sample)
        diagnostics.record(e)
        val s = session
        // An output route error is local to this TV. Try PCM before asking a live
        // source to reconnect or falling back to another network quality.
        if (s != null && builtForPassthrough == true && !forcePcmFallback) {
            when (e.errorCode) {
                PlaybackException.ERROR_CODE_AUDIO_TRACK_INIT_FAILED,
                PlaybackException.ERROR_CODE_AUDIO_TRACK_WRITE_FAILED,
                PlaybackException.ERROR_CODE_AUDIO_TRACK_OFFLOAD_INIT_FAILED,
                PlaybackException.ERROR_CODE_AUDIO_TRACK_OFFLOAD_WRITE_FAILED -> {
                    forcePcmFallback = true
                    refreshAudioAndVideoBadges()
                    if (rebuildPlayer(s, "earc_pcm_fallback", play = playWhenReady)) return
                }
            }
        }
        if (s != null && !s.isLive) {
            when (e.errorCode) {
                PlaybackException.ERROR_CODE_DECODING_FAILED,
                PlaybackException.ERROR_CODE_DECODER_INIT_FAILED,
                PlaybackException.ERROR_CODE_DECODING_RESOURCES_RECLAIMED -> {
                    val video = (e as? ExoPlaybackException)
                        ?.takeIf { it.type == ExoPlaybackException.TYPE_RENDERER && MimeTypes.isVideo(it.rendererFormat?.sampleMimeType) }
                    val failed = video?.rendererFormat ?: player?.videoFormat
                    val beyondDevice = video?.rendererFormatSupport == C.FORMAT_EXCEEDS_CAPABILITIES
                    if (onVodCodecOrFreezeError(s, e.errorCodeName, failed, beyondDevice)) return
                }
                PlaybackException.ERROR_CODE_IO_UNSPECIFIED,
                PlaybackException.ERROR_CODE_IO_NETWORK_CONNECTION_FAILED,
                PlaybackException.ERROR_CODE_IO_NETWORK_CONNECTION_TIMEOUT,
                PlaybackException.ERROR_CODE_IO_BAD_HTTP_STATUS,
                PlaybackException.ERROR_CODE_IO_READ_POSITION_OUT_OF_RANGE,
                PlaybackException.ERROR_CODE_PARSING_CONTAINER_MALFORMED,
                PlaybackException.ERROR_CODE_PARSING_MANIFEST_MALFORMED,
                PlaybackException.ERROR_CODE_PARSING_CONTAINER_UNSUPPORTED,
                PlaybackException.ERROR_CODE_PARSING_MANIFEST_UNSUPPORTED -> {
                    if (onVodStreamError(e, false)) {
                        diagnostics.record("vod_stream_recovery ${e.errorCodeName}")
                        error = null
                        buffering = true
                        return
                    }
                }
            }
        }
        if (s?.isLive == true) {
            if (e.errorCode == PlaybackException.ERROR_CODE_BEHIND_LIVE_WINDOW) {
                val now = clockMs()
                if (lastBehindLiveWindowAtMs != Long.MIN_VALUE && now - lastBehindLiveWindowAtMs > BEHIND_LIVE_WINDOW_RESET_MS) {
                    behindLiveWindowRecoveries = 0
                }
                if (behindLiveWindowRecoveries < MAX_BEHIND_LIVE_WINDOW_RECOVERIES) {
                    behindLiveWindowRecoveries++
                    diagnostics.record("live_recovery ${e.errorCodeName}")
                    lastBehindLiveWindowAtMs = now
                    error = null
                    buffering = true
                    player?.let { p ->
                        p.seekToDefaultPosition()
                        p.prepare()
                        p.play()
                    }
                    return
                }
            }
            if (onLiveError(e)) {
                diagnostics.record("live_recovery ${e.errorCodeName}")
                error = null
                buffering = true
                return
            }
        }
        firstFrameJob?.cancel()
        firstFrameJob = null
        error = "播放失败：${e.errorCodeName}"
        stopDanmaku()
    }

    internal fun checkLiveStall(playbackState: Int, playWhenReady: Boolean, nowMs: Long = clockMs()): Boolean {
        val triggered = liveStallTracker.observe(
            state = playbackState,
            isLive = session?.isLive == true,
            playWhenReady = playWhenReady,
            switching = switching,
            hasRenderedFirstFrame = renderedFirstFrame,
            nowMs = nowMs,
        )
        if (!triggered) return false
        return onLiveStall()
    }

    /** Keep the player alive across onStop only while displaying inside Android TV PiP. */
    internal fun shouldKeepAliveOnSuspend(): Boolean {
        val p = player ?: return false
        if (session == null || error != null || pausedForSleep) return false
        return inPictureInPicture && p.playWhenReady
    }

    /** Activity onStop: free video decoders immediately unless in Android TV Picture-in-Picture. */
    fun suspend() {
        backgrounded = true
        cancelSubtitle(keepSelection = true)
        stopDanmaku()
        val p = player
        if (shouldKeepAliveOnSuspend()) {
            if (p != null && !switching) reportProgress(flush = true)
            return
        }
        if (p != null) {
            resumeAtMs = p.currentPosition
            resumePlaying = p.playWhenReady
            if (!switching) reportProgress(flush = true)
            releasePlayerAndSession()
            renderedFirstFrame = false
            preserveSeriesFrame = false
        }
        // resumePlaying is the user's intent. There is no active player while the
        // Activity is stopped, or when re-resolving the Core session later fails.
        isPlaying = false
        buffering = false
        playWhenReady = false
        progressJob?.cancel()
        firstFrameJob?.cancel()
        firstFrameJob = null
        closeLive()
        danmaku.clear()
        closeCoreSession()
    }

    /**
     * When [suspend] tore down the core's PlayScope on `onStop`, returning to the foreground needs
     * a fresh `POST /api/v1/play` rather than re-preparing the closed session's stream URL.
     */
    internal fun reopenRequestAfterSuspend(): Pair<PlayRequest, Int?>? {
        val s = session ?: return null
        val r = request ?: return null
        if (player != null || activeCoreSessionId != null) return null
        val startAtSec = if (s.isLive) null else (resumeAtMs / 1000).toInt()
        return r to startAtSec
    }

    internal fun enterForeground() {
        backgrounded = false
        if (player != null && selectedSubtitle != null && cues == null && subtitleJob?.isActive != true) {
            selectSubtitle(selectedSubtitle)
        }
    }

    /** Activity onStart: rebuild the player if a session was torn down. */
    fun resume() {
        enterForeground()
        resumePlayer()
    }

    private fun resumePlayer() {
        val s = session ?: return
        if (player != null) {
            syncLiveDanmaku()
            refreshAudioAndVideoBadges()
            return
        }
        prefetchGate.opened(clockMs())
        prefetchReady = false
        renderedFirstFrame = false
        preserveSeriesFrame = false
        firstFrameAnchorMs = resumeAtMs
        playWhenReady = resumePlaying
        prepare(build(), s)
        if (selectedSubtitle != null && cues == null && subtitleJob?.isActive != true) selectSubtitle(selectedSubtitle)
        syncLiveDanmaku()
        startProgressLoop()
        startFirstFrameFallback(s.sessionId)
        refreshAudioAndVideoBadges()
    }

    internal fun onVideoSize(size: VideoSize) {
        if (switching || session == null) return
        resolveMeasuredVideoAspect(size, session)?.let { measuredAspect = it }
    }

    internal fun onFirstFrameRendered() {
        if (switching || session == null) return
        // Two consecutive items can have identical dimensions and no size-change callback.
        if (measuredAspect == null) player?.videoSize?.let(::onVideoSize)
        prefetchGate.firstFrame(clockMs())
        renderedFirstFrame = true
        preserveSeriesFrame = false
        firstFrameJob?.cancel()
        firstFrameJob = null
        val s = session
        if (s != null && s.danmaku.supported && s.danmaku.mode == DanmakuMode.VOD && settings().danmakuEnabled) {
            loadSegmentFor(positionMs())
        }
        onFirstFrame()
    }

    internal fun checkFirstFrameFallback(isPlayingNow: Boolean, playbackState: Int, currentPositionMs: Long): Boolean {
        if (renderedFirstFrame || switching || session == null) return renderedFirstFrame
        if (!isPlayingNow || playbackState != Player.STATE_READY) return false
        if (currentPositionMs < firstFrameAnchorMs) firstFrameAnchorMs = currentPositionMs
        if (currentPositionMs - firstFrameAnchorMs >= FIRST_FRAME_FALLBACK_ADVANCE_MS) {
            onFirstFrameRendered()
            return true
        }
        return false
    }

    /** Reflects a like/collect/follow result in the open session. */
    fun updateActions(actions: dev.margbug.mydouyin.tv.core.PlayActions) {
        session = session?.copy(actions = actions)
    }

    fun togglePlayPause() {
        val p = player ?: return
        val s = session
        // Play on a failed or stalled on-demand stream starts it again instead of toggling a dead
        // player (#735). A switch that failed to resolve leaves the old player stopped: not that one.
        val playerFailed = p.playerError != null || p.playbackState != Player.STATE_IDLE
        if (error != null && playerFailed && s != null && !s.isLive) {
            val err = p.playerError
            if (err != null && onVodStreamError(err, true)) return
            if (rebuildPlayer(s, "manual_retry", play = true)) return
        }
        val next = !p.playWhenReady
        if (next) {
            pausedForSleep = false
            ended = false
        }
        this.playWhenReady = next
        p.playWhenReady = next
        if (!next) {
            isPlaying = false
            if (!switching && !endedFired) reportProgress(flush = true)
        }
    }

    fun playWhenReady(playing: Boolean) {
        if (playing) {
            pausedForSleep = false
            ended = false
        }
        this.playWhenReady = playing
        player?.playWhenReady = playing
        if (!playing) {
            isPlaying = false
            if (!switching && !endedFired) reportProgress(flush = true)
        }
    }

    /** Pauses playback for the sleep timer and prevents lifecycle resume from restarting playback. */
    fun pauseForSleep() {
        pausedForSleep = true
        firstFrameJob?.cancel()
        firstFrameJob = null
        stopDanmaku()
        resumePlaying = false
        playWhenReady = false
        boosted = false
        player?.let {
            it.setPlaybackSpeed(speed)
            it.playWhenReady = false
        }
        isPlaying = false
        syncMediaSessionState()
        if (!switching && !endedFired) reportProgress(flush = true)
    }

    /** Resumes playback if a stream was paused mid-play by the sleep timer (not after episode end). */
    fun resumeFromSleep() {
        if (session == null || endedFired) return
        pausedForSleep = false
        resumePlaying = true
        playWhenReady = true
        player?.playWhenReady = true
        if (!renderedFirstFrame) session?.let { startFirstFrameFallback(it.sessionId) }
        syncLiveDanmaku()
    }

    fun seekBy(seconds: Int) {
        val p = player ?: return
        val dur = p.duration.takeIf { it != C.TIME_UNSET } ?: Long.MAX_VALUE
        p.seekTo((p.currentPosition + seconds * 1000L).coerceIn(0, dur))
        if (!switching && session?.source == Mode.HONGGUO) reportProgress(flush = true)
    }

    fun seekTo(positionMs: Long) {
        if (session?.isLive != false) return
        val duration = durationMs()
        if (duration > 0) {
            player?.seekTo(positionMs.coerceIn(0, duration)) ?: return
            if (!switching && session?.source == Mode.HONGGUO) reportProgress(flush = true)
        }
    }

    fun setPlaybackSpeed(value: Float) {
        if (session?.isLive == true) return
        speedOverride = value
        applyPlaybackSpeedChange()
    }

    fun boost(on: Boolean) {
        boosted = on && session?.isLive != true
        applyPlaybackSpeedChange()
    }

    private fun applyPlaybackSpeedChange() {
        val s = session
        refreshAudioAndVideoBadges()
        val mime = player?.audioFormat?.sampleMimeType
        val enc = PassthroughPolicy.encodingForMime(mime)
        val decodedInPlace = audioOutput?.updateForDecodedTrack(mime, allowPassthrough) == true ||
            (enc != null && !audioCapabilities.supportsEncoding(enc))
        if (decodedInPlace) {
            player?.setPlaybackSpeed(rate)
            return
        }
        if (s != null && !s.isLive && builtForPassthrough != null && builtForPassthrough != allowPassthrough) {
            rebuildPlayer(s, "speed_passthrough_fallback")
        } else {
            player?.setPlaybackSpeed(rate)
        }
    }

    fun positionMs(): Long = player?.currentPosition ?: resumeAtMs
    fun durationMs(): Long = player?.duration?.takeIf { it != C.TIME_UNSET && it > 0 } ?: ((session?.durationSec ?: 0) * 1000L)

    private fun cancelSubtitle(keepSelection: Boolean = false) {
        subtitleGeneration++
        subtitleJob?.cancel()
        subtitleJob = null
        cues = null
        if (!keepSelection) {
            selectedSubtitle = null
            subtitleId = null
        }
    }

    fun selectSubtitle(track: SubtitleTrack?) {
        val current = session ?: return
        if (track != null && track !in current.subtitles) return
        cancelSubtitle()
        selectedSubtitle = track
        subtitleId = track?.id
        val owner = current.sessionId
        if (track == null || backgrounded || switching) return
        val generation = subtitleGeneration
        subtitleJob = scope.launch {
            val text = runCatching { client()?.subtitleText(track.url) }.getOrNull() ?: return@launch
            val indexed = withContext(Dispatchers.Default) {
                CueTrack(SubtitleParser.parse(text) { ensureActive() }, track.bilingual)
            }
            if (isActive && generation == subtitleGeneration && owner == session?.sessionId &&
                subtitleId == track.id && selectedSubtitle?.url == track.url
            ) cues = indexed
        }
    }

    internal fun playFromMediaSession() {
        if (pausedForSleep && onContinueSleep != null) {
            onContinueSleep.invoke()
        } else if (session != null) {
            resumePlaying = true
            playWhenReady(true)
        }
    }

    private var loudnessProcessor: LoudnessAudioProcessor? = null

    private fun buildRenderersFactory(passthrough: Boolean) = object : DefaultRenderersFactory(context) {
        // No Media3 subtitle or still-image output is attached to the TV player.
        override fun buildTextRenderers(
            context: Context, output: TextOutput, outputLooper: Looper, extensionRendererMode: Int,
            out: ArrayList<Renderer>,
        ) = Unit

        override fun buildImageRenderers(context: Context, out: ArrayList<Renderer>) = Unit

        override fun buildAudioSink(context: Context, enableFloatOutput: Boolean, enablePlaybackParams: Boolean): DefaultAudioSink {
            val processor = LoudnessAudioProcessor().apply {
                bypassed = passthrough
            }
            loudnessProcessor = processor
            val output = PassthroughPolicy.outputProvider(context, passthrough)
            audioOutput = output
            return DefaultAudioSink.Builder(context)
                .setAudioOutputProvider(output)
                .setEnableAudioOutputPlaybackParameters(enablePlaybackParams)
                .setAudioProcessors(arrayOf(processor))
                .build()
        }
    }.setEnableDecoderFallback(true)

    private fun refreshAudioAndVideoBadges() {
        val p = player
        val s = session
        val prefs = settings()
        val cinema = cinemaPrefs()
        val audioFmt = p?.audioFormat
        val badge = PassthroughPolicy.evaluateAudio(
            passthroughEnabled = cinema.earcPassthrough,
            playbackSpeed = rate,
            audioMimeType = audioFmt?.sampleMimeType,
            channelCount = audioFmt?.channelCount?.takeIf { it > 0 } ?: 2,
            capabilities = audioCapabilities,
            loudnessNormEnabled = prefs.loudnessNorm && s?.isLive != true,
            forcePcmFallback = forcePcmFallback,
        )
        audioBadge = badge
        loudnessProcessor?.bypassed = badge.bypassLoudnessProcessor
        if (s != null) {
            syncAudioGain(s, prefs)
        }
        videoBadges = PassthroughPolicy.evaluateVideo(p?.videoFormat)
    }

    /** Re-applies HDMI eARC passthrough or frame rate matching changes on an active player. */
    fun applyCinemaPrefsChanged(reconfigureAudio: Boolean = true) {
        val cinema = cinemaPrefs()
        player?.setVideoChangeFrameRateStrategy(cinema.frameRateMatch.toMedia3Strategy())
        refreshAudioAndVideoBadges()
        val s = session
        if (reconfigureAudio && s != null && player != null && builtForPassthrough != allowPassthrough) {
            rebuildPlayer(s, "cinema_audio_reconfigure")
        }
    }

    private fun syncAudioGain(s: PlaySession, prefs: TvSettings) {
        loudnessProcessor?.targetGain =
            if (!audioBadge.bypassLoudnessProcessor && prefs.loudnessNorm && !s.isLive && s.volumeGain > 0f) s.volumeGain else 1f
    }

    private fun build(): ExoPlayer {
        val passthrough = allowPassthrough
        val renderers = buildRenderersFactory(passthrough)
        val am = context.getSystemService(Context.ACTIVITY_SERVICE) as? ActivityManager
        val memInfo = ActivityManager.MemoryInfo()
        runCatching { am?.getMemoryInfo(memInfo) }
        val isLive = session?.isLive == true
        val load = createLoadControl(
            isLive = isLive,
            isLowRamDevice = am?.isLowRamDevice == true,
            totalMemBytes = memInfo.totalMem,
            is64Bit = android.os.Process.is64Bit(),
        )
        builtForLive = isLive
        val cinema = cinemaPrefs()
        // prepare() always supplies an explicit MediaSource, including both tracks of merged VOD.
        return ExoPlayer.Builder(context, renderers, MediaSource.Factory.UNSUPPORTED)
            .setLoadControl(load)
            .setAudioAttributes(AudioAttributes.Builder().setUsage(C.USAGE_MEDIA).setContentType(C.AUDIO_CONTENT_TYPE_MOVIE).build(), true)
            .setHandleAudioBecomingNoisy(true)
            .setSeekBackIncrementMs(10_000)
            .setSeekForwardIncrementMs(10_000)
            .setVideoChangeFrameRateStrategy(cinema.frameRateMatch.toMedia3Strategy())
            .build()
            .also {
                it.addListener(listener)
                diagnostics.attach(it)
                it.videoScalingMode = C.VIDEO_SCALING_MODE_SCALE_TO_FIT
                player = it
                runCatching {
                    mediaSession?.isActive = false
                    mediaSession?.release()
                    mediaSession = MediaSession(context, "mydouyin-tv-${++mediaSessionSeq}").apply {
                        setCallback(object : MediaSession.Callback() {
                            override fun onPlay() = playFromMediaSession()

                            override fun onPause() {
                                resumePlaying = false
                                playWhenReady(false)
                            }

                            override fun onSkipToNext() = onSkip(1)
                            override fun onSkipToPrevious() = onSkip(-1)
                            override fun onSeekTo(pos: Long) = seekTo(pos)
                            override fun onFastForward() = seekBy(10)
                            override fun onRewind() = seekBy(-10)
                        })
                    }
                    syncMediaSessionMetadata(session)
                    syncMediaSessionState()
                }
            }
    }

    private fun syncMediaSessionMetadata(s: PlaySession?) {
        val ms = mediaSession ?: return
        runCatching {
            if (s == null) {
                ms.setMetadata(null)
                return
            }
            val mb = MediaMetadata.Builder()
                .putString(MediaMetadata.METADATA_KEY_TITLE, s.title)
            if (s.author.isNotBlank()) {
                mb.putString(MediaMetadata.METADATA_KEY_ARTIST, s.author)
            }
            if (!s.isLive && s.durationSec > 0) {
                mb.putLong(MediaMetadata.METADATA_KEY_DURATION, s.durationSec.toLong() * 1000L)
            }
            ms.setMetadata(mb.build())
        }
    }

    private fun syncMediaSessionState() {
        val ms = mediaSession ?: return
        val p = player
        runCatching {
            val state = when {
                p == null || session == null -> PlaybackState.STATE_STOPPED
                error != null || p.playerError != null -> PlaybackState.STATE_ERROR
                p.playbackState == Player.STATE_BUFFERING -> PlaybackState.STATE_BUFFERING
                p.isPlaying -> PlaybackState.STATE_PLAYING
                p.playbackState == Player.STATE_ENDED -> PlaybackState.STATE_STOPPED
                else -> PlaybackState.STATE_PAUSED
            }
            val pos = p?.currentPosition?.coerceAtLeast(0L) ?: 0L
            val speed = if (state == PlaybackState.STATE_PLAYING) rate else 0f
            ms.setPlaybackState(
                PlaybackState.Builder()
                    .setActions(
                        PlaybackState.ACTION_PLAY or
                            PlaybackState.ACTION_PAUSE or
                            PlaybackState.ACTION_PLAY_PAUSE or
                            PlaybackState.ACTION_SKIP_TO_NEXT or
                            PlaybackState.ACTION_SKIP_TO_PREVIOUS or
                            PlaybackState.ACTION_SEEK_TO or
                            PlaybackState.ACTION_FAST_FORWARD or
                            PlaybackState.ACTION_REWIND,
                    )
                    .setState(state, pos, speed)
                    .build(),
            )
            ms.isActive = session != null && state != PlaybackState.STATE_STOPPED && state != PlaybackState.STATE_ERROR
        }
    }

    private fun prepare(p: ExoPlayer, s: PlaySession) {
        refreshAudioAndVideoBadges()
        if (s.isLive) p.setMediaSource(mediaSource(s)) else p.setMediaSource(mediaSource(s), resumeAtMs)
        p.setPlaybackSpeed(rate)
        p.playWhenReady = resumePlaying
        p.prepare()
        syncMediaSessionMetadata(s)
        syncMediaSessionState()
    }

    private fun mediaSource(s: PlaySession): MediaSource {
        // Streams come from the core's loopback media server: its client skips the system proxy.
        val core = checkNotNull(client()) { "core stopped" }
        val route = MediaDiskCache.VodRoute()
        val http = OkHttpDataSource.Factory(core.mediaHttp).setDefaultRequestProperties(s.headers)
        val dataFactory: DataSource.Factory = if (!s.isLive && (s.streamUrl.startsWith("http://") || s.streamUrl.startsWith("https://"))) {
            MediaDiskCache.wrapForVod(http, s, route = route, context = context)
        } else {
            http
        }
        val item = MediaItem.Builder().setUri(s.streamUrl).apply {
            when (s.streamKind) {
                StreamType.HLS -> setMimeType(MimeTypes.APPLICATION_M3U8)
                StreamType.DASH -> setMimeType(MimeTypes.APPLICATION_MPD)
                StreamType.PROGRESSIVE -> Unit
            }
            if (s.isLive) setLiveConfiguration(MediaItem.LiveConfiguration.Builder().setTargetOffsetMs(4_000).build())
        }.build()
        val video = when (s.streamKind) {
            StreamType.HLS -> HlsMediaSource.Factory(dataFactory)
                .setSubtitleParserFactory(Media3SubtitleParser.Factory.UNSUPPORTED)
                .setAllowChunklessPreparation(true)
                .createMediaSource(item)
            StreamType.DASH -> DashMediaSource.Factory(
                DefaultDashChunkSource.Factory(tvDashExtractors, dataFactory, 1), dataFactory,
            ).createMediaSource(item)
            StreamType.PROGRESSIVE -> ProgressiveMediaSource.Factory(dataFactory, tvExtractors)
                .createMediaSource(item)
        }
        if (s.audioUrl.isEmpty()) return video
        val audioFactory: DataSource.Factory = if (!s.isLive && (s.audioUrl.startsWith("http://") || s.audioUrl.startsWith("https://"))) {
            MediaDiskCache.wrapForVod(http, s, audio = true, route = route, context = context)
        } else {
            http
        }
        val audio = ProgressiveMediaSource.Factory(audioFactory, tvExtractors)
            .createMediaSource(MediaItem.fromUri(s.audioUrl))
        return MergingMediaSource(true, video, audio)
    }

    internal fun cancelMediaPrefetch(): Job? {
        val job = mediaPrefetchJob
        mediaPrefetchJob = null
        job?.cancel()
        return job
    }

    private fun interruptPrefetch() {
        prefetchGate.interrupted(clockMs())
        if (prefetchReady) {
            prefetchReady = false
            cancelMediaPrefetch()
            onPrefetchReady(false)
        }
    }

    internal fun samplePrefetch(playing: Boolean, bufferedMs: Long, remainingMs: Long, speed: Float, now: Long = clockMs()) {
        val ready = renderedFirstFrame && !switching && !pausedForSleep && error == null &&
            prefetchGate.allows(now, playing, bufferedMs, remainingMs, speed)
        if (!ready && prefetchReady) cancelMediaPrefetch()
        if (ready || prefetchReady) onPrefetchReady(ready)
        prefetchReady = ready
    }

    /**
     * Pre-warms the first 1 MiB of an upcoming progressive VOD stream (and first 256 KiB of its
     * split audio track when present) into [MediaDiskCache].
     */
    fun prefetchMedia(session: PlaySession) {
        cancelMediaPrefetch()
        val prefetchVideo = session.hasReusableDiskCacheKey(audio = false) &&
            (session.streamUrl.startsWith("http://") || session.streamUrl.startsWith("https://"))
        val prefetchAudio = session.audioUrl.isNotEmpty() &&
            session.hasReusableDiskCacheKey(audio = true) &&
            (session.audioUrl.startsWith("http://") || session.audioUrl.startsWith("https://"))
        if (!prefetchReady || session.isLive || (!prefetchVideo && !prefetchAudio)) return
        val core = client() ?: return
        val activeCalls = Collections.synchronizedSet(mutableSetOf<Call>())
        val cancelled = AtomicBoolean(false)
        val callFactory = Call.Factory { req ->
            core.mediaHttp.newCall(req).also { call ->
                activeCalls.add(call)
                if (cancelled.get()) call.cancel()
            }
        }
        fun cancelCalls() {
            cancelled.set(true)
            val snapshot = synchronized(activeCalls) { activeCalls.toList().also { activeCalls.clear() } }
            if (snapshot.isNotEmpty()) {
                val cancelAll = { snapshot.forEach { it.cancel() } }
                runCatching { core.mediaHttp.dispatcher.executorService.execute(cancelAll) }
                    .onFailure { cancelAll() }
            }
        }
        val upstream = OkHttpDataSource.Factory(callFactory).setDefaultRequestProperties(session.headers)
        mediaPrefetchJob = scope.launch(Dispatchers.IO) {
            coroutineScope {
                if (prefetchVideo) {
                    launch {
                        MediaDiskCache.prefetchProgressiveHead(
                            context,
                            upstream,
                            session,
                            lengthBytes = MediaDiskCache.PREFETCH_BYTES,
                            audio = false,
                            onCancel = ::cancelCalls,
                        )
                    }
                }
                if (prefetchAudio) {
                    launch {
                        MediaDiskCache.prefetchProgressiveHead(
                            context,
                            upstream,
                            session,
                            lengthBytes = MediaDiskCache.AUDIO_PREFETCH_BYTES,
                            audio = true,
                            onCancel = ::cancelCalls,
                        )
                    }
                }
            }
        }
    }

    private fun loadOverlays(s: PlaySession) {
        val prefs = settings()
        danmaku.density = prefs.danmakuDensity
        if (s.danmaku.supported && prefs.danmakuEnabled) {
            when (s.danmaku.mode) {
                DanmakuMode.VOD -> if (renderedFirstFrame) loadSegmentFor(resumeAtMs)
                DanmakuMode.LIVE -> syncLiveDanmaku()
                DanmakuMode.NONE -> Unit
            }
        }
        val subtitlesOn = if (s.source == Mode.BILI) prefs.biliSubtitlesEnabled else prefs.subtitlesEnabled
        val track = if (subtitlesOn) {
            s.subtitles.firstOrNull { it.bilingual == prefs.subtitlesBilingual } ?: s.subtitles.firstOrNull()
        } else {
            null
        }
        selectSubtitle(track)
    }

    /** VOD danmaku come in 6-minute segments (`seg` = position / 360 s). */
    private fun loadSegmentFor(positionMs: Long) {
        val s = session ?: return
        if (!samplingAllowed || !s.danmaku.supported || s.danmaku.mode != DanmakuMode.VOD || !settings().danmakuEnabled) return
        val c = client() ?: return
        danmaku.loadWindow(scope, s.sessionId, positionMs, s.durationSec.toLong() * 1000L) { index ->
            c.danmaku(s.danmaku.endpoint, index)
        }
    }

    private fun stopDanmaku() {
        closeLive()
        danmaku.cancelPending()
    }

    private fun updateOverlayPlayback() {
        pauseGrace?.cancel()
        pauseGrace = null
        when {
            samplingAllowed -> syncLiveDanmaku()
            backgrounded || ended || pausedForSleep || error != null -> stopDanmaku()
            else -> pauseGrace = scope.launch {
                delay(3_000)
                if (!samplingAllowed) stopDanmaku()
            }
        }
    }

    /** Called on the main thread after a settings change or player lifecycle transition. */
    internal fun syncLiveDanmaku() {
        if (!samplingAllowed) {
            stopDanmaku()
            return
        }
        val info = session?.danmaku
        if (info?.mode == DanmakuMode.VOD) {
            closeLive()
            if (!settings().danmakuEnabled) danmaku.clear()
            else if (renderedFirstFrame) player?.let { loadSegmentFor(it.currentPosition) }
            return
        }
        if (info == null || !info.supported || info.mode != DanmakuMode.LIVE ||
            info.wsEndpoint.isBlank() || !settings().danmakuEnabled ||
            player == null || switching || pausedForSleep
        ) {
            closeLive()
            return
        }
        if (liveSocket != null) return
        val c = client() ?: return
        // Each listener writes to its own inbox. Only terminal events need the main thread.
        val inbox = danmaku.beginLive()
        liveSocket = runCatching {
            c.danmakuSocket(info.wsEndpoint, object : WebSocketListener() {
                override fun onMessage(webSocket: WebSocket, text: String) {
                    val items = parseLiveFrame(text)
                    if (items.isNotEmpty()) inbox.offer(items, SystemClock.uptimeMillis())
                }

                override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                    webSocket.close(1000, null)
                }

                override fun onClosed(webSocket: WebSocket, code: Int, reason: String) = retire(webSocket)

                override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) = retire(webSocket)

                private fun retire(socket: WebSocket) {
                    inbox.close()
                    scope.launch(Dispatchers.Main) {
                        // A late close from the old room must not clear the new room.
                        if (liveSocket === socket) {
                            liveSocket = null
                            danmaku.clear()
                        }
                    }
                }
            })
        }.onFailure { danmaku.clear() }.getOrNull()
    }

    private fun closeLive() {
        pauseGrace?.cancel()
        pauseGrace = null
        val socket = liveSocket ?: return
        liveSocket = null
        danmaku.clear()
        socket.cancel()
    }

    private fun closeCoreSession(sessionId: String? = activeCoreSessionId) {
        val id = sessionId?.takeIf { it.isNotBlank() } ?: return
        if (id == activeCoreSessionId) activeCoreSessionId = null
        val c = client() ?: return
        scope.launch {
            runCatching { c.closePlay(id) }.onFailure { Log.w("Playback", "closePlay failed: ${it.javaClass.simpleName}") }
        }
    }

    private fun startFirstFrameFallback(sessionId: String) {
        firstFrameJob?.cancel()
        firstFrameJob = scope.launch(Dispatchers.Main.immediate) {
            while (isActive && !renderedFirstFrame && session?.sessionId == sessionId) {
                if (!samplingAllowed) {
                    snapshotFlow { samplingAllowed || renderedFirstFrame || session?.sessionId != sessionId }
                        .first { it }
                    continue
                }
                delay(FIRST_FRAME_POLL_MS)
                if (!samplingAllowed) continue
                val p = player ?: continue
                if (session?.sessionId != sessionId) break
                if (checkFirstFrameFallback(p.isPlaying, p.playbackState, p.currentPosition)) break
            }
        }
    }

    private fun startProgressLoop() {
        progressJob?.cancel()
        progressJob = scope.launch(Dispatchers.Main.immediate) {
            launch {
                snapshotFlow { settings() }.collect { prefs ->
                    val s = session ?: return@collect
                    val wasLoudnessActive = loudnessProcessor?.isActive == true
                    refreshAudioAndVideoBadges()
                    syncAudioGain(s, prefs)
                    val p = player ?: return@collect
                    audioOutput?.updateForDecodedTrack(p.audioFormat?.sampleMimeType, allowPassthrough)
                    if (!switching && builtForPassthrough != allowPassthrough) {
                        rebuildPlayer(s, "audio_policy_change")
                        return@collect
                    }
                    if (!s.isLive && !switching && (loudnessProcessor?.isActive == true) != wasLoudnessActive) {
                        rebuildPlayer(s, "loudness_reconfigure")
                        return@collect
                    }
                    if (p.playbackParameters.speed != rate) p.setPlaybackSpeed(rate)
                }
            }
            var ticks = 0
            var freeze = VodFreezeTracker()
            var stall = VodStallTracker()
            while (isActive) {
                if (!samplingAllowed) {
                    // A pause or PiP interval must not contribute to a decoder stall.
                    freeze = VodFreezeTracker()
                    stall = VodStallTracker()
                    liveStallTracker.reset(clearCooldown = false)
                    snapshotFlow { samplingAllowed || session == null }.first { it }
                    if (session == null) break
                    continue
                }
                delay(1_000)
                if (!samplingAllowed) continue
                val p = player ?: continue
                val s = session ?: continue
                if (settings().danmakuEnabled && s.danmaku.mode == DanmakuMode.VOD && s.danmaku.supported) {
                    loadSegmentFor(p.currentPosition)
                }
                diagnostics.sample(p)
                if (s.isLive) {
                    if (checkLiveStall(p.playbackState, p.playWhenReady)) diagnostics.record("live_stall_recovery")
                } else if (error == null) {
                    val frames = if (p.isPlaying && p.audioFormat != null && p.videoFormat != null) {
                        p.videoDecoderCounters?.run {
                            ensureUpdated()
                            renderedOutputBufferCount
                        }
                    } else null
                    val now = clockMs()
                    val failure = when {
                        freeze.observe(now, p.currentPosition, frames) -> "video_freeze" to "视频画面冻结"
                        stall.observe(now, p.playWhenReady && p.playbackState == Player.STATE_BUFFERING, p.bufferedPosition - p.currentPosition) ->
                            "buffering_stall" to "已缓冲但解码器没有输出"
                        else -> null
                    }
                    if (failure != null) {
                        diagnostics.record(failure.first)
                        if (!onVodCodecOrFreezeError(s, failure.first)) {
                            p.pause()
                            error = "播放失败：${failure.second}"
                            stopDanmaku()
                        }
                        continue
                    }
                }
                // Skip the outro: treat reaching it like the end.
                val dur = durationMs()
                if (!s.isLive && !ended) {
                    samplePrefetch(
                        p.isPlaying && p.playbackState == Player.STATE_READY,
                        p.bufferedPosition - p.currentPosition, dur - p.currentPosition, p.playbackParameters.speed,
                    )
                }
                if (!s.isLive && settings().skipIntroOutro && s.skipOutroSec > 0 && dur > 0 &&
                    p.currentPosition >= dur - s.skipOutroSec * 1000L
                ) fireEnded()
                if (!s.isLive && dur > 0 && p.currentPosition >= dur - EPISODE_TAIL_MS) markEpisodeWatched()
                if (++ticks % 15 == 0 && p.isPlaying) reportProgress()
            }
        }
    }

    private fun fireEnded() {
        if (endedFired) return
        endedFired = true
        ended = true
        stopDanmaku()
        markEpisodeWatched()
        reportProgress(finished = true, flush = true)
        onEnded()
    }

    /**
     * Shows the episode playing as played through in 选集 at once (#773). Only 红果 counts
     * episodes watched; core records the same from the progress reports.
     */
    internal fun markEpisodeWatched() {
        val s = session ?: return
        if (s.source != Mode.HONGGUO) return
        val ep = s.episodes.firstOrNull { it.index == s.currentEpisodeIndex } ?: return
        if (!ep.watched) session = s.copy(episodes = s.episodes.withWatched(setOf(ep.id)))
    }

    internal var lastProgressReport: Job? = null
        private set
    private var lastWatchNextJob: Job? = null
    private var lastWatchNextSyncMs = 0L
    private var lastWatchNextKey = ""

    private fun reportProgress(finished: Boolean = false, flush: Boolean = false) {
        val s = session ?: return
        val r = request ?: return
        if (s.isLive) return
        val c = client() ?: return
        val pos = (positionMs() / 1000).toInt()
        val dur = (durationMs() / 1000).toInt()
        val base = origin ?: MediaCard(source = s.source, id = s.id)
        val card = base.copy(
            title = s.title.ifEmpty { base.title },
            subtitle = s.subtitle.ifEmpty { base.subtitle },
            author = s.author.ifEmpty { base.author },
            cover = s.cover.ifEmpty { base.cover },
            isLive = s.isLive,
            isVertical = s.isVertical || base.isVertical,
            durationSec = dur,
            progressSec = pos,
            episode = if (s.episodes.isNotEmpty()) s.currentEpisodeIndex + 1 else base.episode,
            totalEpisodes = s.episodes.size.takeIf { it > 0 } ?: base.totalEpisodes,
        )
        val episode = s.episodes.firstOrNull { it.index == s.currentEpisodeIndex }
        val report = ProgressReport(
            sessionId = s.sessionId,
            source = s.source,
            id = s.id,
            episodeIndex = r.episodeIndex.takeIf { s.episodes.isEmpty() } ?: s.currentEpisodeIndex,
            episodeId = if (s.source == Mode.HONGGUO) episode?.id.orEmpty() else "",
            ref = episode?.ref ?: 0,
            positionSec = pos,
            durationSec = dur,
            finished = finished,
            flush = flush,
            card = card,
        )
        // Keep a periodic report from landing after a later seek, switch or close.
        // Run Android TV WatchNext ContentProvider IPC on a separate fire-and-forget job
        // so Hongguo episode switches waiting on lastProgressReport never stall behind WatchNext.
        val previous = lastProgressReport
        val watchNextKey = "${s.source.id}:${s.id}:${report.episodeIndex}"
        val nowMs = SystemClock.elapsedRealtime()
        val syncWatchNext = finished || flush || watchNextKey != lastWatchNextKey ||
            (nowMs - lastWatchNextSyncMs) >= WATCH_NEXT_SYNC_INTERVAL_MS
        if (syncWatchNext) {
            lastWatchNextSyncMs = nowMs
            lastWatchNextKey = watchNextKey
        }
        val saved = scope.launch(Dispatchers.IO) {
            previous?.join()
            runCatching { c.reportProgress(report) }.onFailure { Log.w("Playback", "progress report failed: ${it.javaClass.simpleName}") }
        }
        lastProgressReport = saved
        if (syncWatchNext) {
            val previousWatchNext = lastWatchNextJob
            lastWatchNextJob = scope.launch(Dispatchers.IO) {
                previousWatchNext?.join()
                val poster = WatchNextManager.sanitizePosterUri(card.cover)
                WatchNextManager.sync(context, report, poster)
            }
        }
    }

    companion object {
        const val BOOST_SPEED = 2f
        const val FIRST_FRAME_POLL_MS = 100L
        const val FIRST_FRAME_FALLBACK_ADVANCE_MS = 150L
        /** How near its end an episode counts as played through, as core's hg.EpisodeTail (#745). */
        const val EPISODE_TAIL_MS = 5_000L
        const val LOW_RAM_TARGET_BUFFER_BYTES = 16 * 1024 * 1024
        const val BIT32_HIGH_RAM_TARGET_BUFFER_BYTES = 24 * 1024 * 1024
        const val DEFAULT_TARGET_BUFFER_BYTES = 32 * 1024 * 1024
        const val LOW_RAM_TOTAL_MEM_BYTES = 2_200L * 1024L * 1024L
        const val VOD_BACK_BUFFER_MS = 10_000
        const val LOW_RAM_VOD_BACK_BUFFER_MS = 2_000
        const val BIT32_HIGH_RAM_VOD_BACK_BUFFER_MS = 4_000
        const val MAX_BEHIND_LIVE_WINDOW_RECOVERIES = 3
        const val BEHIND_LIVE_WINDOW_RESET_MS = 30_000L
        private const val WATCH_NEXT_SYNC_INTERVAL_MS = 180_000L

        internal fun bufferBudgetFor(
            isLowRamDevice: Boolean,
            totalMemBytes: Long,
            is64Bit: Boolean,
        ): Pair<Int, Int> {
            val strictLowRam = isLowRamDevice || totalMemBytes in 1L..LOW_RAM_TOTAL_MEM_BYTES
            return when {
                strictLowRam -> LOW_RAM_TARGET_BUFFER_BYTES to LOW_RAM_VOD_BACK_BUFFER_MS
                !is64Bit -> BIT32_HIGH_RAM_TARGET_BUFFER_BYTES to BIT32_HIGH_RAM_VOD_BACK_BUFFER_MS
                else -> DEFAULT_TARGET_BUFFER_BYTES to VOD_BACK_BUFFER_MS
            }
        }

        internal fun createLoadControl(
            isLive: Boolean,
            isLowRamDevice: Boolean,
            totalMemBytes: Long,
            is64Bit: Boolean,
        ): DefaultLoadControl {
            val (targetBytes, backMs) = bufferBudgetFor(isLowRamDevice, totalMemBytes, is64Bit)
            return createLoadControl(isLive = isLive, targetBytes = targetBytes, vodBackBufferMs = backMs)
        }

        private fun createLoadControl(isLive: Boolean, targetBytes: Int, vodBackBufferMs: Int): DefaultLoadControl =
            DefaultLoadControl.Builder()
                .setBufferDurationsMs(
                    if (isLive) 4_000 else 10_000,
                    if (isLive) 12_000 else 25_000,
                    500,
                    1_500,
                )
                .setBackBuffer(if (isLive) 0 else vodBackBufferMs, false)
                .setTargetBufferBytes(targetBytes)
                .setPrioritizeTimeOverSizeThresholds(false)
                .build()

        /** The rates the speed pickers offer. */
        val SPEEDS = listOf(0.5f, 0.75f, 1f, 1.25f, 1.5f, 2f, 2.5f, 3f)

        internal fun normalizeDefaultSpeed(value: Float): Float = if (value in SPEEDS) value else 1f

        /** Best-guess stage aspect while a card is resolving, before the stream reports its dimensions. */
        internal fun expectedAspectFor(card: MediaCard): Float =
            if (card.isVertical && card.aspect == Aspect.LANDSCAPE) Aspect.VERTICAL.ratio else card.aspect.ratio

        /** A live frame is one danmaku object or a `{items:[...]}` batch. */
        fun parseLiveFrame(text: String): List<DanmakuItem> {
            val isBatch = text.contains("\"items\"")
            return if (isBatch) {
                runCatching { CoreJson.decodeFromString(DanmakuPage.serializer(), text).items }.getOrNull()
                    ?: runCatching { listOf(CoreJson.decodeFromString(DanmakuItem.serializer(), text)) }.getOrDefault(emptyList())
            } else {
                runCatching { listOf(CoreJson.decodeFromString(DanmakuItem.serializer(), text)) }.getOrNull()
                    ?: runCatching { CoreJson.decodeFromString(DanmakuPage.serializer(), text).items }.getOrDefault(emptyList())
            }
        }
    }
}

/**
 * Tracks live buffering stalls after initial frames have rendered and triggers a one-step
 * quality downgrade when buffering lasts >= 12 s continuously or >= 3 separate stalls occur
 * within a 25 s rolling window, with a cooldown to prevent cascading downgrades.
 */
internal class LiveStallTracker(
    private val continuousBufferingMs: Long = CONTINUOUS_BUFFERING_MS,
    private val stallWindowMs: Long = STALL_WINDOW_MS,
    private val stallCountThreshold: Int = STALL_COUNT_THRESHOLD,
    private val cooldownMs: Long = COOLDOWN_MS,
) {
    private var bufferingStartedAtMs: Long? = null
    private val stallTimestampsMs = ArrayDeque<Long>()
    private var lastTriggerAtMs: Long = Long.MIN_VALUE

    fun reset(clearCooldown: Boolean = true) {
        bufferingStartedAtMs = null
        stallTimestampsMs.clear()
        if (clearCooldown) lastTriggerAtMs = Long.MIN_VALUE
    }

    fun observe(
        state: Int,
        isLive: Boolean,
        playWhenReady: Boolean,
        switching: Boolean,
        hasRenderedFirstFrame: Boolean,
        nowMs: Long,
    ): Boolean {
        if (!isLive || !playWhenReady || switching || !hasRenderedFirstFrame) {
            bufferingStartedAtMs = null
            return false
        }
        if (state != Player.STATE_BUFFERING) {
            bufferingStartedAtMs = null
            return false
        }
        if (bufferingStartedAtMs == null) {
            bufferingStartedAtMs = nowMs
            while (stallTimestampsMs.isNotEmpty() && nowMs - stallTimestampsMs.first() > stallWindowMs) {
                stallTimestampsMs.removeFirst()
            }
            stallTimestampsMs.addLast(nowMs)
        }
        if (lastTriggerAtMs != Long.MIN_VALUE && nowMs - lastTriggerAtMs < cooldownMs) {
            return false
        }
        val continuousElapsed = nowMs - (bufferingStartedAtMs ?: nowMs)
        if (continuousElapsed >= continuousBufferingMs || stallTimestampsMs.size >= stallCountThreshold) {
            lastTriggerAtMs = nowMs
            bufferingStartedAtMs = null
            stallTimestampsMs.clear()
            return true
        }
        return false
    }

    companion object {
        const val CONTINUOUS_BUFFERING_MS = 12_000L
        const val STALL_WINDOW_MS = 25_000L
        const val STALL_COUNT_THRESHOLD = 3
        const val COOLDOWN_MS = 20_000L
    }
}

/** A video format's lines (its short side: 1080 for 1922×1080), or null when it has no size. */
private fun Format.lines(): Int? = minOf(width, height).takeIf { it > 0 }
