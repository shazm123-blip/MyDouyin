package dev.margbug.mydouyin.tv.player

import android.os.SystemClock
import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.focusGroup
import androidx.compose.foundation.focusable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.MutableState
import androidx.compose.runtime.State
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameMillis
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Shadow
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.input.pointer.PointerEventType
import androidx.compose.ui.input.pointer.PointerType
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalAccessibilityManager
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.drawText
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.DpSize
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import dev.margbug.mydouyin.tv.core.Chapter
import dev.margbug.mydouyin.tv.core.Episode
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.TvSettings
import dev.margbug.mydouyin.tv.core.creatorAuthorId
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.KeyPhase
import dev.margbug.mydouyin.tv.remote.LongPhase
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.remote.ShortPhase
import dev.margbug.mydouyin.tv.remote.UiIntent
import dev.margbug.mydouyin.tv.ui.AppViewModel
import dev.margbug.mydouyin.tv.ui.PillButton
import dev.margbug.mydouyin.tv.ui.StatusMessage
import dev.margbug.mydouyin.tv.ui.TvPlayerClockMode
import dev.margbug.mydouyin.tv.ui.TvTimeout
import dev.margbug.mydouyin.tv.ui.formatTime
import dev.margbug.mydouyin.tv.ui.requestFocusSafely
import dev.margbug.mydouyin.tv.ui.sleepTimerButtonLabel
import dev.margbug.mydouyin.tv.ui.tvPointerClick
import dev.margbug.mydouyin.tv.ui.theme.LocalAccent
import dev.margbug.mydouyin.tv.ui.theme.TvColors
import dev.margbug.mydouyin.tv.ui.theme.TvDims
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.IdentityHashMap
import java.util.Locale
import kotlin.math.abs
import kotlinx.coroutines.delay

internal const val SHORT_SEEK_STEP_SEC = 10

internal fun shortSeekTarget(positionMs: Long, durationMs: Long, deltaSec: Int): Long =
    (positionMs + deltaSec * 1000L).coerceIn(0L, durationMs.coerceAtLeast(0L))

internal fun List<Chapter>.activeChapterIndex(positionMs: Long): Int {
    if (isEmpty()) return -1
    val sec = (positionMs / 1000L).toInt()
    return indexOfLast { it.startSec <= sec }
}

internal fun DrawScope.drawChapterMarks(
    chapters: List<Chapter>,
    durationMs: Long,
) {
    if (chapters.size <= 1 || durationMs <= 0L) return
    val tickW = 2.dp.toPx()
    val thick = 6.dp.toPx()
    val top = center.y - thick / 2f
    for (ch in chapters) {
        if (ch.startSec <= 0) continue
        val frac = (ch.startSec * 1000f / durationMs).coerceIn(0f, 1f)
        if (frac <= 0.01f || frac >= 0.99f) continue
        drawRect(Color(0xCC000000), Offset(size.width * frac - tickW / 2f, top), Size(tickW, thick))
    }
}

internal fun fittedVideoSize(maxWidth: Dp, maxHeight: Dp, videoAspect: Float): DpSize {
    val aspect = videoAspect.takeIf { it.isFinite() && it > 0f } ?: (16f / 9f)
    val width = minOf(maxWidth, maxHeight * aspect)
    return DpSize(width, minOf(maxHeight, width / aspect))
}

/** Resolves the list position in [episodes] matching [currentEpisodeIndex], defaulting to 0. */
internal fun currentEpisodeListIndex(episodes: List<Episode>, currentEpisodeIndex: Int): Int {
    if (episodes.isEmpty()) return 0
    return episodes.indexOfFirst { it.index == currentEpisodeIndex }.coerceAtLeast(0)
}

internal fun speedText(speed: Float) = "${speed}×"

internal fun canOpenCreatorPage(session: PlaySession?, card: MediaCard?): Boolean {
    val source = session?.source ?: card?.source ?: return false
    if (source != Mode.BILI && source != Mode.YOUTUBE) return false
    val authorId = session?.authorId?.ifEmpty { null } ?: card?.creatorAuthorId.orEmpty()
    return authorId.isNotEmpty()
}

internal fun canOpenPlayerDetail(session: PlaySession?, card: MediaCard?): Boolean {
    val source = session?.source ?: card?.source ?: return false
    if (session?.isLive == true || card?.isLive == true) return false
    return (session?.episodes?.size ?: 0) > 1 ||
        (card?.totalEpisodes ?: 0) > 1 ||
        source == Mode.HONGGUO ||
        source == Mode.TVBOX ||
        source == Mode.RENREN ||
        source == Mode.DONGPIAN
}

/** The choices for [TvSettings.danmakuLines]: 0 fills the area, the rest hold a big screen to a few rows (#748). */
internal val DANMAKU_LINES = listOf(0, 2, 3, 4, 5, 6)

internal fun danmakuLinesLabel(lines: Int) = if (lines == 0) "自动" else "$lines 行"

/** The rows that fit in [heightPx], at most [maxLines] when it is set. */
internal fun danmakuLanes(heightPx: Float, lineHeightPx: Float, maxLines: Int): Int {
    val fit = (heightPx / lineHeightPx).toInt().coerceAtLeast(1)
    return if (maxLines > 0) minOf(fit, maxLines) else fit
}

internal const val DANMAKU_LAYER_TAG = "danmaku_layer"

private class BulletLayouts {
    private var frame: List<Bullet>? = null
    private val layouts = IdentityHashMap<Bullet, TextLayoutResult>()
    private val liveSet = IdentityHashMap<Bullet, Boolean>()

    fun forFrame(next: List<Bullet>): MutableMap<Bullet, TextLayoutResult> {
        if (next !== frame) {
            liveSet.clear()
            for (i in next.indices) liveSet[next[i]] = true
            val it = layouts.keys.iterator()
            while (it.hasNext()) {
                if (!liveSet.containsKey(it.next())) it.remove()
            }
            liveSet.clear()
            frame = next
        }
        return layouts
    }
}

internal const val DANMAKU_SHADOW_BLUR_RADIUS = 0f
internal const val DANMAKU_TEXT_MEASURER_CACHE_SIZE = 64
internal const val DANMAKU_MIN_FRAME_INTERVAL_MS = 15L // Cap scroll danmaku to <= 60fps on 120Hz panels.

/** Canvas danmaku in the top [TvSettings.danmakuArea] of the video; only draw invalidates per frame. */
@Composable
fun DanmakuLayer(pb: PlaybackController, settings: TvSettings, live: Boolean, modifier: Modifier = Modifier) {
    if (!settings.danmakuEnabled) return
    val session = pb.session ?: return
    if (!session.danmaku.supported) return
    var bullets by remember(session.sessionId) { mutableStateOf(emptyList<Bullet>()) }
    var now by remember { mutableLongStateOf(0L) }
    val measurer = rememberTextMeasurer(cacheSize = DANMAKU_TEXT_MEASURER_CACHE_SIZE)
    val bulletShadow = remember { Shadow(Color.Black.copy(alpha = 0.85f), Offset(1.5f, 1.5f), DANMAKU_SHADOW_BLUR_RADIUS) }
    val playing = pb.isPlaying && pb.samplingAllowed
    val rate = if (live) 1f else pb.rate
    LaunchedEffect(session.sessionId, live, playing, rate, pb.positionRevision) {
        var lastFrameMs = 0L
        while (true) {
            val frameMs = withFrameMillis { it }
            if (lastFrameMs != 0L && frameMs - lastFrameMs < DANMAKU_MIN_FRAME_INTERVAL_MS && playing) {
                continue
            }
            lastFrameMs = frameMs
            val pos = if (live) SystemClock.uptimeMillis() else pb.positionMs()
            bullets = pb.danmaku.tick(pos)
            now = pos
            // A seek, speed change or resume restarts this effect immediately.
            if (!playing) break
            val wait = pb.danmaku.nextDelayMs(pos, rate)
            if (wait != 0L) pb.danmaku.awaitChange(wait)
        }
    }
    val baseSp = 22f * settings.danmakuFontScale
    val cache = remember(measurer, baseSp, settings.danmakuOpacity, session.sessionId) {
        BulletLayouts()
    }
    Canvas(modifier.fillMaxSize().clipToBounds().testTag(DANMAKU_LAYER_TAG)) {
        val lineH = baseSp.sp.toPx() * 1.45f
        val areaHeight = (size.height * settings.danmakuArea).coerceAtLeast(lineH)
        pb.danmaku.laneCount = danmakuLanes(areaHeight, lineH, settings.danmakuLines)
        val bottomInset = 64.dp.toPx()
        val frame = bullets
        val layouts = cache.forFrame(frame)
        for (i in frame.indices) {
            val b = frame[i]
            val layout = layouts.getOrPut(b) {
                measurer.measure(
                    b.text,
                    TextStyle(
                        color = Color(b.color).copy(alpha = settings.danmakuOpacity),
                        fontSize = (baseSp * (b.size / 25f).coerceIn(0.7f, 1.6f)).sp,
                        fontWeight = FontWeight.Medium,
                        shadow = bulletShadow,
                    ),
                    maxLines = 1,
                    softWrap = false,
                )
            }
            val w = layout.size.width.toFloat()
            val x = when (b.kind) {
                BulletKind.SCROLL -> size.width - (now - b.startMs).toFloat() / pb.danmaku.scrollMs * (size.width + w)
                else -> ((size.width - w) / 2f).coerceIn(0f, (size.width - w).coerceAtLeast(0f))
            }
            val y = when (b.kind) {
                BulletKind.BOTTOM -> {
                    val rowFromBottom = (pb.danmaku.laneCount - 1 - b.lane).coerceAtLeast(0)
                    (size.height - bottomInset - (rowFromBottom + 1) * lineH).coerceAtLeast(0f)
                }
                else -> b.lane * lineH
            }
            drawText(layout, topLeft = Offset(x, y))
        }
    }
}

/** Current subtitle lines, bilingual when the setting allows. */
@Composable
fun SubtitleLayer(pb: PlaybackController, settings: TvSettings, modifier: Modifier = Modifier) {
    val cues = pb.cues ?: return
    val subtitlesOn = if (pb.session?.source == Mode.BILI) settings.biliSubtitlesEnabled else settings.subtitlesEnabled
    if (!subtitlesOn) return
    var lines by remember { mutableStateOf(emptyList<String>()) }
    val subtitleShadow = remember { Shadow(Color.Black, Offset(2f, 2f), 4f) }
    LaunchedEffect(cues, settings.subtitlesBilingual, pb.isPlaying && pb.samplingAllowed, pb.positionRevision, pb.subtitleOffsetMs, pb.rate) {
        while (true) {
            val pos = (pb.positionMs() + pb.subtitleOffsetMs).coerceAtLeast(0L)
            lines = cues.linesAt(pos, settings.subtitlesBilingual)
            if (!pb.isPlaying || !pb.samplingAllowed) break
            val rate = pb.rate.coerceAtLeast(0.1f)
            delay((cues.nextChangeDelayMs(pos) / rate).toLong().coerceAtLeast(50L))
        }
    }
    if (lines.isEmpty()) return
    Column(
        modifier
            .background(Color(0x99000000), RoundedCornerShape(8.dp))
            .padding(horizontal = 14.dp, vertical = 6.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(2.dp),
    ) {
        lines.forEachIndexed { i, line ->
            Text(
                line,
                textAlign = TextAlign.Center,
                style = TextStyle(
                    fontSize = (if (i == 0) 24f else 18f).times(settings.subtitleFontScale).sp,
                    color = if (i == 0) Color.White else Color(0xFFE5E5EA),
                    fontWeight = FontWeight.Medium,
                    shadow = subtitleShadow,
                ),
            )
        }
    }
}

internal fun shouldShowTvPlayerClock(
    mode: TvPlayerClockMode,
    chromeVisible: Boolean,
    cleanScreen: Boolean = false,
    rightDrawerOpen: Boolean = false,
    activityStopped: Boolean = false,
): Boolean = !activityStopped && !cleanScreen && !rightDrawerOpen && when (mode) {
    TvPlayerClockMode.OFF -> false
    TvPlayerClockMode.WITH_CONTROLS -> chromeVisible
    TvPlayerClockMode.ALWAYS -> true
}

internal fun formatWallClockHm(epochMillis: Long, zoneId: ZoneId = ZoneId.systemDefault()): String =
    Instant.ofEpochMilli(epochMillis).atZone(zoneId).format(DateTimeFormatter.ofPattern("HH:mm", Locale.ROOT))

@Composable
internal fun TvPlayerClockBadge(visible: Boolean, modifier: Modifier = Modifier) {
    AnimatedVisibility(visible, modifier, enter = fadeIn(), exit = fadeOut()) {
        var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
        LaunchedEffect(visible) {
            while (visible) {
                now = System.currentTimeMillis()
                delay(60_000L - now % 60_000L + 50L)
            }
        }
        Text(
            remember(now) { formatWallClockHm(now) },
            modifier = Modifier.background(Color(0x99000000), RoundedCornerShape(10.dp))
                .padding(horizontal = 12.dp, vertical = 5.dp),
            style = MaterialTheme.typography.titleMedium.copy(fontFeatureSettings = "tnum"),
            color = Color.White,
            maxLines = 1,
        )
    }
}

internal fun playbackSessionKey(session: PlaySession?): String? =
    session?.let { it.sessionId.ifBlank { "${it.source.id}:${it.id}:${it.currentEpisodeIndex}" } }

internal fun shouldRevealChromeForSession(
    sessionKey: String?,
    lastAutoAdvancedSessionKey: String?,
): Boolean = sessionKey != null && sessionKey != lastAutoAdvancedSessionKey

internal fun shouldPinPlayerChrome(
    overlayPinned: Boolean,
    isPlaying: Boolean,
    buffering: Boolean,
    switching: Boolean,
    isAutoAdvancing: Boolean,
    playWhenReady: Boolean,
    ended: Boolean,
    hasError: Boolean = false,
): Boolean {
    if (overlayPinned) return true
    if (hasError) return true
    if (isAutoAdvancing || switching || buffering) return false
    return !isPlaying && (!playWhenReady || ended)
}

internal fun AppViewModel.pinsPlayerChrome(overlayPinned: Boolean = false): Boolean =
    shouldPinPlayerChrome(
        overlayPinned = overlayPinned,
        isPlaying = playback.isPlaying,
        buffering = playback.buffering,
        switching = playback.switching,
        isAutoAdvancing = isAutoAdvancing,
        playWhenReady = playback.playWhenReady,
        ended = playback.ended,
        hasError = playback.error != null,
    )

// The player root receives remote keys even when the controls are hidden.
@Composable
internal fun PlayerRootFocus(root: FocusRequester, active: Boolean) {
    LaunchedEffect(root, active) {
        if (active) {
            withFrameNanos { }
            root.requestFocusSafely()
        }
    }
}

@Composable
internal fun PlayerErrorMessage(message: String, modifier: Modifier) {
    Text(
        message,
        color = TvColors.danger,
        modifier = modifier.background(Color(0xD91A1210), RoundedCornerShape(12.dp))
            .padding(horizontal = 18.dp, vertical = 8.dp),
    )
}

@Composable
internal fun Modifier.trackControlsFocus(focused: MutableState<Boolean>): Modifier {
    DisposableEffect(focused) { onDispose { focused.value = false } }
    return onFocusChanged { focused.value = it.hasFocus }.focusGroup()
}

@Composable
internal fun rememberChromeVisible(vm: AppViewModel, pinned: Boolean, controlsFocused: Boolean): Boolean {
    val sessionKey = playbackSessionKey(vm.playback.session)
    var visible by remember(sessionKey) {
        mutableStateOf(shouldRevealChromeForSession(sessionKey, vm.lastAutoAdvancedSessionKey))
    }
    val inputTick = vm.playerInputTick
    var lastInputTick by remember { mutableIntStateOf(inputTick) }
    val playing = vm.playback.isPlaying
    val manager = LocalAccessibilityManager.current
    LaunchedEffect(sessionKey, inputTick, playing, pinned, controlsFocused, manager) {
        if (inputTick != lastInputTick || pinned) visible = true
        lastInputTick = inputTick
        if (visible && playing && !pinned && !controlsFocused) {
            TvTimeout.PlaybackControls.awaitDismissal(manager)
            visible = false
        }
    }
    return visible || pinned
}

@Composable
internal fun Modifier.playerWheel(vm: AppViewModel, blocked: () -> Boolean): Modifier {
    val isBlocked by rememberUpdatedState(blocked)
    // Keep the cooldown across session changes caused by the wheel itself.
    return pointerInput(vm) {
        var lastKey: RemoteKey? = null
        var lastTime = 0L
        awaitPointerEventScope {
            while (true) {
                val event = awaitPointerEvent()
                if (event.type != PointerEventType.Scroll || isBlocked() || vm.sleepTimer.isExpired) continue
                val playing = when (val state = vm.remote) {
                    is RemoteState.ShortFeed -> state.phase == ShortPhase.FEED_PLAYING
                    is RemoteState.LongPlayer -> state.phase == LongPhase.Playing
                    else -> false
                }
                if (!playing) continue
                val change = event.changes.firstOrNull { it.type == PointerType.Mouse && !it.isConsumed } ?: continue
                val (x, y) = change.scrollDelta
                if (abs(y) < 0.05f || abs(x) > abs(y)) continue
                // Compose negates Android's AXIS_VSCROLL, so positive Y means next.
                val key = if (y > 0f) RemoteKey.CHANNEL_DOWN else RemoteKey.CHANNEL_UP
                if (key == lastKey && change.uptimeMillis - lastTime < 200L) continue
                if (vm.onKey(KeyInput(key))) {
                    change.consume()
                    lastKey = key
                    lastTime = change.uptimeMillis
                }
            }
        }
    }
}

@Composable
internal fun Modifier.playerPointerInput(vm: AppViewModel): Modifier = pointerInput(vm) {
    awaitPointerEventScope {
        while (true) {
            val event = awaitPointerEvent()
            if ((event.type == PointerEventType.Enter || event.type == PointerEventType.Move) &&
                event.changes.any { it.type == PointerType.Mouse }
            ) vm.showPlayerChrome()
        }
    }
}.tvPointerClick(
    onClick = {
        vm.showPlayerChrome()
        vm.intent(UiIntent.PlayerSurfaceClick)
    },
    onLongClick = {
        vm.onKey(KeyInput(RemoteKey.MENU))
    },
)

/** Outside any Row or Column, so it takes the plain AnimatedVisibility, not a scoped one. */
@Composable
internal fun FadingPanel(shown: Boolean, modifier: Modifier, content: @Composable () -> Unit) {
    AnimatedVisibility(shown, modifier, enter = fadeIn(), exit = fadeOut()) { content() }
}

internal data class PlaybackProgress(val positionMs: Long, val durationMs: Long)

@Composable
internal fun rememberPlaybackProgressState(
    pb: PlaybackController,
    sessionId: String,
    seekRevision: Int = 0,
    intervalMs: Long = 250L,
): State<PlaybackProgress> {
    val progress = remember(sessionId) { mutableStateOf(PlaybackProgress(pb.positionMs(), pb.durationMs())) }
    LaunchedEffect(sessionId, seekRevision, intervalMs, pb.isPlaying && pb.samplingAllowed, pb.positionRevision) {
        while (true) {
            progress.value = PlaybackProgress(pb.positionMs(), pb.durationMs())
            if (!pb.isPlaying || !pb.samplingAllowed) break
            delay(intervalMs)
        }
    }
    return progress
}

@Composable
internal fun PlaybackTimeLabel(
    progressState: State<PlaybackProgress>?,
    pointerSeekState: State<Long?>,
    style: TextStyle,
    color: Color,
    prefix: String = "",
) {
    if (progressState == null) return
    val durationSec by remember(progressState) {
        derivedStateOf {
            val dur = progressState.value.durationMs
            if (dur <= 0L) -1L else dur / 1000L
        }
    }
    if (durationSec < 0L) return
    val positionSec by remember(progressState, pointerSeekState) {
        derivedStateOf { (pointerSeekState.value ?: progressState.value.positionMs) / 1000L }
    }
    Text(
        "$prefix${formatTime(positionSec)} / ${formatTime(durationSec)}",
        style = style,
        color = color,
        maxLines = 1,
        softWrap = false,
    )
}

// ------------------------------------------------------------------ long video

@Composable
fun LongPlayerScreen(vm: AppViewModel, state: RemoteState.LongPlayer) {
    val pb = vm.playback
    val session = pb.session
    val root = remember { FocusRequester() }
    val phase = state.phase
    val overlayBlocking = vm.remote is RemoteState.Modal || vm.sleepTimer.isExpired
    // Where a pointer holds the seek bar, which keeps the chrome up until it lets go (#365).
    var pointerSeekMs by remember(session?.sessionId) { mutableStateOf<Long?>(null) }
    var controlsHeight by remember { mutableIntStateOf(0) }
    var drawerHeight by remember { mutableIntStateOf(0) }
    val controlsInset = with(LocalDensity.current) { controlsHeight.toDp() }
    val drawerInset = with(LocalDensity.current) { drawerHeight.toDp() }
    BoxWithConstraints(
        Modifier.fillMaxSize().background(Color.Black)
            .focusRequester(root)
            .focusProperties {
                canFocus = !overlayBlocking
                onEnter = { if (overlayBlocking) cancelFocusChange() }
            }
            .focusable()
            .playerPointerInput(vm)
            .playerWheel(vm) { pointerSeekMs != null },
    ) {
        PlayerSurface(pb, Modifier.align(Alignment.Center).size(fittedVideoSize(maxWidth, maxHeight, pb.videoAspect)))
        DanmakuLayer(
            pb,
            vm.settings,
            state.live,
            Modifier.align(Alignment.TopCenter).padding(top = TvDims.overscanV),
        )
        val subtitleInset = when (phase) {
            LongPhase.BottomDrawer -> maxOf(268.dp, drawerInset + 12.dp)
            else -> maxOf(64.dp, controlsInset)
        }
        SubtitleLayer(pb, vm.settings, Modifier.align(Alignment.BottomCenter).padding(bottom = subtitleInset, start = 96.dp, end = 96.dp))
        if (session == null) {
            StatusMessage("正在解析播放地址…", Modifier.align(Alignment.Center))
            if (phase == LongPhase.BottomDrawer) {
                LoadingPlayerDrawer(vm, Modifier.align(Alignment.BottomCenter))
            }
        } else {
            if (pb.buffering) {
                Text(
                    "缓冲中…",
                    color = Color.White,
                    style = MaterialTheme.typography.labelLarge,
                    modifier = Modifier
                        .align(Alignment.Center)
                        .background(Color(0x99000000), RoundedCornerShape(16.dp))
                        .padding(horizontal = 16.dp, vertical = 6.dp),
                )
            }
            pb.error?.let {
                PlaybackErrorOverlay(
                    message = it,
                    hint = if (state.live) "按确认键重新连接" else "按确认键重试播放",
                    onRetry = vm::retryPlayback,
                    modifier = Modifier.align(Alignment.Center),
                )
            }
            val controlsFocused = remember { mutableStateOf(false) }
            val chrome = rememberChromeVisible(
                vm,
                controlsFocused = controlsFocused.value,
                pinned = vm.pinsPlayerChrome(
                    overlayPinned = (phase != LongPhase.Playing && phase != LongPhase.Boost2x) || pointerSeekMs != null,
                ),
            )
            val panelOpen = phase == LongPhase.ChannelList || phase == LongPhase.BottomDrawer || phase == LongPhase.QuickBar
            val showClock = shouldShowTvPlayerClock(
                vm.tvPlayerClockMode,
                chromeVisible = chrome || panelOpen,
                activityStopped = vm.activityStopped,
            )
            AnimatedVisibility(chrome && !panelOpen && phase != LongPhase.Boost2x, enter = fadeIn(), exit = fadeOut(), modifier = Modifier.fillMaxSize()) {
                // Keep subtitles above the controls until their fade-out finishes.
                DisposableEffect(Unit) { onDispose { controlsHeight = 0 } }
                PlayerChrome(
                    vm, session, state, pointerSeekMs,
                    Modifier.trackControlsFocus(controlsFocused).onSizeChanged { controlsHeight = it.height },
                    onPointerSeek = { pointerSeekMs = it },
                )
            }
            AnimatedVisibility(
                visible = phase == LongPhase.Boost2x,
                enter = fadeIn(),
                exit = fadeOut(),
                modifier = Modifier.align(Alignment.TopCenter).padding(top = TvDims.overscanV),
            ) {
                Row(
                    modifier = Modifier
                        .background(Color(0xD90E1420), RoundedCornerShape(999.dp))
                        .border(1.dp, LocalAccent.current.copy(alpha = 0.6f), RoundedCornerShape(999.dp))
                        .padding(horizontal = 18.dp, vertical = 8.dp),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text("» 2.0× 倍速播放中", style = MaterialTheme.typography.titleSmall, color = LocalAccent.current)
                    Text("松开恢复", style = MaterialTheme.typography.labelMedium, color = TvColors.textDim)
                }
            }
            TvPlayerClockBadge(showClock, Modifier.align(Alignment.TopEnd).padding(top = TvDims.overscanV, end = TvDims.overscanH))
            when (phase) {
                LongPhase.QuickBar -> TopQuickBar(vm, session, Modifier.align(Alignment.TopCenter))
                LongPhase.BottomDrawer -> {
                    DisposableEffect(Unit) { onDispose { drawerHeight = 0 } }
                    BottomDrawer(vm, session, Modifier.align(Alignment.BottomCenter).onSizeChanged { drawerHeight = it.height })
                }
                LongPhase.ChannelList -> ChannelList(vm, Modifier.align(Alignment.CenterStart))
                else -> Unit
            }
        }
    }
    val onStage = phase == LongPhase.Playing || phase is LongPhase.SeekPreview || phase == LongPhase.Boost2x
    PlayerRootFocus(root, active = onStage && !overlayBlocking)
}

@Composable
private fun LoadingPlayerDrawer(vm: AppViewModel, modifier: Modifier) {
    val first = remember { FocusRequester() }
    BackHandler { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
    val focusTrap = Modifier.focusProperties { onExit = { cancelFocusChange() } }.focusGroup()
    Row(
        modifier
            .fillMaxWidth()
            .background(Brush.verticalGradient(listOf(Color.Transparent, Color(0xF2000000), Color.Black)))
            .padding(
                start = TvDims.overscanH,
                end = TvDims.overscanH,
                bottom = TvDims.overscanV,
                top = 36.dp,
            )
            .then(focusTrap),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        PillButton(
            sleepTimerButtonLabel(vm.sleepTimer.state),
            vm::openSleepTimerModal,
            Modifier.focusRequester(first),
            selected = vm.sleepTimer.state.isActive,
        )
        PillButton("切换平台", vm::openModePickerFromContextMenu)
    }
    LaunchedEffect(Unit) {
        withFrameNanos { }
        first.requestFocusSafely()
    }
}

@Composable
internal fun PlaybackErrorOverlay(
    message: String,
    hint: String = "按确认键重试播放",
    onRetry: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val retryFocus = remember { FocusRequester() }
    Column(
        modifier
            .background(Color(0xE6141414), RoundedCornerShape(16.dp))
            .border(1.dp, TvColors.border, RoundedCornerShape(16.dp))
            .padding(horizontal = 24.dp, vertical = 18.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Text(message, color = TvColors.danger, style = MaterialTheme.typography.titleSmall)
        Text(hint, color = TvColors.textDim, style = MaterialTheme.typography.bodySmall)
        PillButton("重试", onRetry, Modifier.focusRequester(retryFocus), selected = true)
    }
    LaunchedEffect(message) {
        withFrameNanos { }
        retryFocus.requestFocusSafely()
    }
}
