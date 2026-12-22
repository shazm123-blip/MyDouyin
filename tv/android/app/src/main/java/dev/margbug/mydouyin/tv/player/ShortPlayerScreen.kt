package dev.margbug.mydouyin.tv.player

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.focusGroup
import androidx.compose.foundation.focusable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.detectVerticalDragGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.requiredSize
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.State
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.focusRestorer
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.PointerEventType
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.ProgressBarRangeInfo
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.progressBarRangeInfo
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.setProgress
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.DpSize
import androidx.compose.ui.unit.dp
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import dev.margbug.mydouyin.tv.core.InteractAction
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.VideoScaleMode
import dev.margbug.mydouyin.tv.core.authorAvatarUrl
import dev.margbug.mydouyin.tv.image.downloadCover
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.KeyPhase
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.remote.ShortPhase
import dev.margbug.mydouyin.tv.remote.UiIntent
import dev.margbug.mydouyin.tv.ui.AppViewModel
import dev.margbug.mydouyin.tv.ui.Cover
import dev.margbug.mydouyin.tv.ui.KeyHint
import dev.margbug.mydouyin.tv.ui.rememberCoverUrl
import dev.margbug.mydouyin.tv.ui.retryFocus
import dev.margbug.mydouyin.tv.ui.PillButton
import dev.margbug.mydouyin.tv.ui.SleepTimerState
import dev.margbug.mydouyin.tv.ui.VideoDownload
import dev.margbug.mydouyin.tv.ui.designsystem.LocalOnAccent
import dev.margbug.mydouyin.tv.ui.sleepTimerButtonLabel
import dev.margbug.mydouyin.tv.ui.valueOrNull
import dev.margbug.mydouyin.tv.ui.theme.LocalAccent
import dev.margbug.mydouyin.tv.ui.theme.TvColors
import dev.margbug.mydouyin.tv.ui.theme.TvDims
import kotlinx.coroutines.delay

private val SIDE_PANEL = 320.dp
private val DOCK_PREFERRED_MAX = 280.dp
private val DOCK_MIN_WIDTH = 160.dp
private val RIGHT_PANEL_MIN_CONTENT = 240.dp
private val SIDE_GAP = 24.dp
private val OVERLAY_SCRIM_FADE = 48.dp

internal fun shortOverscanH(maxWidth: Dp): Dp = minOf(TvDims.overscanH, maxWidth * 0.05f)
internal fun shortOverscanV(maxHeight: Dp): Dp = minOf(TvDims.overscanV, maxHeight * 0.05f)

internal data class ShortStageLayout(
    val stageSize: DpSize,
    val surfaceSize: DpSize,
    val alignment: Alignment,
    val edgeH: Dp,
    val edgeV: Dp,
    val dockMaxWidth: Dp,
    val rightPanelWidth: Dp,
    val rightPanelStartPadding: Dp,
    val rightPanelOverlapsStage: Boolean,
)

/**
 * Unified stage & side-panel geometry for [ShortFeedScreen] across all TV/projector resolutions
 * (including 640x360dp, 853x480dp, 960x540dp) and video aspects (9:16, 3:4, 1:1, 16:9) (#267, #265).
 * The panels use the visible stage bounds, even when the video extends beyond them for center crop.
 */
internal fun shortStageLayout(
    maxWidth: Dp,
    maxHeight: Dp,
    videoAspect: Float,
    mode: VideoScaleMode = VideoScaleMode.FIT_CENTER,
): ShortStageLayout {
    val safeW = maxWidth.coerceAtLeast(1.dp)
    val safeH = maxHeight.coerceAtLeast(1.dp)
    val aspect = videoAspect.takeIf { it.isFinite() && it > 0f } ?: (16f / 9f)
    val surfaceSize = tvVideoSurfaceSize(safeW, safeH, aspect, mode)
    val stageSize = DpSize(minOf(safeW, surfaceSize.width), minOf(safeH, surfaceSize.height))
    val edgeH = shortOverscanH(safeW)
    val edgeV = shortOverscanV(safeH)
    val sideWidth = ((safeW - stageSize.width) / 2f).coerceAtLeast(0.dp)

    val dockMaxWidth = minOf(DOCK_PREFERRED_MAX, (safeW - edgeH * 2).coerceAtLeast(DOCK_MIN_WIDTH))

    val nonOverlapContent = sideWidth - edgeH - SIDE_GAP
    val rightPanelOverlapsStage = nonOverlapContent < RIGHT_PANEL_MIN_CONTENT
    val rightPanelStartPadding = if (rightPanelOverlapsStage) OVERLAY_SCRIM_FADE else SIDE_GAP
    val rightPanelWidth = if (rightPanelOverlapsStage) {
        val contentW = minOf(SIDE_PANEL, (safeW * 0.45f).coerceAtLeast(RIGHT_PANEL_MIN_CONTENT))
        minOf(safeW, contentW + edgeH + rightPanelStartPadding)
    } else {
        sideWidth
    }

    return ShortStageLayout(
        stageSize = stageSize,
        surfaceSize = surfaceSize,
        alignment = if (mode == VideoScaleMode.FIT_TOP) Alignment.TopCenter else Alignment.Center,
        edgeH = edgeH,
        edgeV = edgeV,
        dockMaxWidth = dockMaxWidth,
        rightPanelWidth = rightPanelWidth,
        rightPanelStartPadding = rightPanelStartPadding,
        rightPanelOverlapsStage = rightPanelOverlapsStage,
    )
}

internal val HONGGUO_SPLIT_MIN_SCREEN_WIDTH = 760.dp
internal val HONGGUO_SPLIT_MIN_PANEL_WIDTH = 260.dp
internal val HONGGUO_SPLIT_MAX_PANEL_WIDTH = 400.dp
internal val HONGGUO_SPLIT_STAGE_GAP = 16.dp

internal data class HongguoSplitLayout(
    val enabled: Boolean,
    val panelWidth: Dp,
    val stageStartPadding: Dp,
)

/**
 * Determines whether Hongguo's split layout fits alongside [stageLayout] without overlapping the
 * video stage, dynamically sizing the right panel between [HONGGUO_SPLIT_MIN_PANEL_WIDTH] and
 * [HONGGUO_SPLIT_MAX_PANEL_WIDTH] and disabling split mode on narrow viewports (< 760dp).
 */
internal fun hongguoSplitLayout(
    requested: Boolean,
    maxWidth: Dp,
    stageLayout: ShortStageLayout,
): HongguoSplitLayout {
    if (!requested || maxWidth < HONGGUO_SPLIT_MIN_SCREEN_WIDTH) {
        return HongguoSplitLayout(enabled = false, panelWidth = 0.dp, stageStartPadding = 0.dp)
    }
    val available = maxWidth - stageLayout.stageSize.width - stageLayout.edgeH - HONGGUO_SPLIT_STAGE_GAP
    if (available < HONGGUO_SPLIT_MIN_PANEL_WIDTH) {
        return HongguoSplitLayout(enabled = false, panelWidth = 0.dp, stageStartPadding = 0.dp)
    }
    val panelWidth = minOf(HONGGUO_SPLIT_MAX_PANEL_WIDTH, available)
    val stageStartPadding = ((maxWidth - panelWidth - stageLayout.stageSize.width) / 2f)
        .coerceAtLeast(stageLayout.edgeH)
    return HongguoSplitLayout(
        enabled = true,
        panelWidth = panelWidth,
        stageStartPadding = stageStartPadding,
    )
}

internal const val SHORT_STAGE_COVER_TAG = "short_stage_cover"
internal const val SEAMLESS_LOADING_PILL_DELAY_MS = 350L

internal enum class ShortStageOverlay {
    /** Active video has rendered its first frame: expose the live surface. */
    NONE,
    /** In-series episode handoff holding the previous frame: never flash the series poster cover (#492). */
    SEAMLESS_LOADING,
    /** In-series episode handoff failed before first frame: dim held frame for error text without poster cover (#492). */
    SEAMLESS_ERROR,
    /** Switching to a different video or cold start before first frame: show opaque cover + loading hint. */
    LOADING,
    /** Switch/playback failed before first frame: show opaque cover + error message. */
    ERROR,
}

internal fun shortStageOverlay(
    session: PlaySession?,
    currentCardId: String?,
    switching: Boolean,
    renderedFirstFrame: Boolean,
    hasError: Boolean,
    preserveSeriesFrame: Boolean = false,
): ShortStageOverlay {
    val cardMismatch = session != null && currentCardId != null &&
        session.id != currentCardId && session.episodes.size <= 1
    val waitingForVideo = switching || session == null || cardMismatch || !renderedFirstFrame
    if (!waitingForVideo) return ShortStageOverlay.NONE
    val seamless = preserveSeriesFrame && session != null && session.episodes.size > 1 && !cardMismatch
    return when {
        hasError && seamless -> ShortStageOverlay.SEAMLESS_ERROR
        hasError -> ShortStageOverlay.ERROR
        seamless -> ShortStageOverlay.SEAMLESS_LOADING
        else -> ShortStageOverlay.LOADING
    }
}

/**
 * Pure Android TV stage for vertical 9:16 dramas (红果短剧):
 * - Always pure `#000000` canvas (zero 4K blur, optimal Sony BRAVIA 7 Mini LED local dimming).
 * - Split mode (default for 红果): left-aligned 9:16 video + right 380dp translucent panel
 *   (选集 / 相关原著 / 评论), with one-click / Menu toggle to Pure Black Centered mode.
 */
@Composable
fun ShortFeedScreen(vm: AppViewModel, state: RemoteState.ShortFeed) {
    val pb = vm.playback
    val session = pb.session
    val card = vm.playbackQueue?.current
    val root = remember { FocusRequester() }
    var cleanScreen by remember { mutableStateOf(false) }
    val pointerSeekState = remember(session?.sessionId) { mutableStateOf<Long?>(null) }
    val isPointerSeeking by remember(pointerSeekState) { derivedStateOf { pointerSeekState.value != null } }
    val coverUrl = card?.let { rememberCoverUrl(it) } ?: session?.cover.orEmpty()
    val focusManager = LocalFocusManager.current
    val docked = state.phase == ShortPhase.ACTION_DOCK
    val drawer = state.phase == ShortPhase.SIDE_DRAWER && session != null
    val options = state.phase == ShortPhase.OPTIONS && session != null
    val overlayBlocking = vm.remote is RemoteState.Modal || vm.sleepTimer.isExpired
    val isTv = dev.margbug.mydouyin.tv.ui.LocalIsTv.current
    val touchSwipeMod = if (!isTv && !docked && !drawer && !options && !overlayBlocking) {
        Modifier.pointerInput(vm, isPointerSeeking) {
            if (isPointerSeeking) return@pointerInput
            var dragDelta = 0f
            detectVerticalDragGestures(
                onDragStart = { dragDelta = 0f },
                onVerticalDrag = { _, dragAmount: Float -> dragDelta += dragAmount },
                onDragEnd = {
                    if (dragDelta <= -96f) vm.onKey(KeyInput(RemoteKey.CHANNEL_DOWN, KeyPhase.DOWN))
                    else if (dragDelta >= 96f) vm.onKey(KeyInput(RemoteKey.CHANNEL_UP, KeyPhase.DOWN))
                    dragDelta = 0f
                },
            )
        }
    } else {
        Modifier
    }
    Box(
        Modifier.fillMaxSize().background(Color.Black)
            .focusRequester(root)
            .focusProperties {
                canFocus = !docked && !drawer && !options && !overlayBlocking
                onEnter = { if (overlayBlocking) cancelFocusChange() }
            }
            .focusable()
            .playerPointerInput(vm)
            .then(touchSwipeMod)
            .playerWheel(vm) { isPointerSeeking },
    ) {
        BoxWithConstraints(Modifier.fillMaxSize()) {
            val scale = vm.settings.shortVideoScale
            val layout = shortStageLayout(maxWidth, maxHeight, pb.videoAspect, scale)
            val splitRequested = session?.source == Mode.HONGGUO && vm.cinemaPrefs.hongguoSplitLayout && !cleanScreen
            val splitLayout = hongguoSplitLayout(splitRequested, maxWidth, layout)
            val splitHongguo = splitLayout.enabled
            val rawRelated = vm.relatedWorks?.valueOrNull.orEmpty()
            val relatedCount = if (session?.source == Mode.HONGGUO) rawRelated.count { it.isHongguoSameWork } else rawRelated.size
            val sleepState = if (vm.sleepTimer.isActive) SleepTimerState.EndOfEpisode else SleepTimerState.Off
            val canOpenCreator = canOpenCreatorPage(session, card)
            val canOpenDetail = canOpenPlayerDetail(session, card)
            val danmakuEnabled = vm.settings.danmakuEnabled
            val buttons = remember(
                session, cleanScreen, pb.speed, relatedCount, sleepState, canOpenCreator, canOpenDetail, danmakuEnabled, scale,
            ) {
                shortFeedButtons(
                    session = session,
                    clean = cleanScreen,
                    speed = pb.speed,
                    relatedCount = relatedCount,
                    sleepState = sleepState,
                    canOpenCreator = canOpenCreator,
                    canOpenDetail = canOpenDetail,
                    danmakuEnabled = danmakuEnabled,
                    includeSwitchMode = true,
                    videoScale = scale,
                )
            }
            val canShowProgress = !cleanScreen && session != null && !session.isLive
            var seekRevision by remember(session?.sessionId) { mutableIntStateOf(0) }
            val shortUserPaused = vm.pinsPlayerChrome()
            val controlsFocused = remember { mutableStateOf(false) }
            val autoChrome = rememberChromeVisible(
                vm,
                pinned = docked || drawer || options || isPointerSeeking || shortUserPaused,
                controlsFocused = controlsFocused.value,
            )
            // Centered Hongguo waits for ← / Menu to avoid covering the video's own captions (#886).
            val chrome = if (session?.source == Mode.HONGGUO) docked else autoChrome
            val infoShown = !drawer && !options && !splitHongguo && chrome && !cleanScreen
            val progressInteractive = infoShown || docked || shortUserPaused || isPointerSeeking
            val progressIntervalMs = shortProgressPollIntervalMs(interactive = progressInteractive)
            val progressState = if (canShowProgress) {
                rememberPlaybackProgressState(pb, session.sessionId, seekRevision, intervalMs = progressIntervalMs)
            } else {
                null
            }
            val hasProgress by remember(canShowProgress, progressState) {
                derivedStateOf { canShowProgress && (progressState?.value?.durationMs ?: 0L) > 0L }
            }
            fun seekToPosition(targetMs: Long) {
                vm.showPlayerChrome()
                pb.seekTo(targetMs)
                seekRevision++
            }
            val stageModifier = if (splitHongguo) {
                Modifier.align(Alignment.CenterStart)
                    .padding(start = splitLayout.stageStartPadding)
                    .size(layout.stageSize)
                    .clipToBounds()
            } else {
                Modifier.align(layout.alignment).size(layout.stageSize).clipToBounds()
            }

            ShortVideoStage(
                vm = vm,
                coverUrl = coverUrl,
                modifier = stageModifier,
                raisedSubtitles = hasProgress && !cleanScreen,
                tvSurfaceModifier = Modifier.requiredSize(layout.surfaceSize),
                tvProgress = if (hasProgress && !cleanScreen && progressState != null) {
                    TvStageProgress(
                        sessionId = session?.sessionId.orEmpty(),
                        progressState = progressState,
                        pointerSeekState = pointerSeekState,
                        expanded = infoShown || docked || shortUserPaused || isPointerSeeking,
                        dragging = isPointerSeeking,
                        onPointerSeek = { pointerSeekState.value = it },
                        onSeek = ::seekToPosition,
                    )
                } else null,
            )
            // Over the whole screen, not the narrow stage of a 9:16 video (#1017).
            DanmakuLayer(
                pb,
                vm.settings,
                session?.isLive == true,
                Modifier.align(Alignment.TopCenter).padding(top = TvDims.overscanV),
            )

            // Discoverable remote shortcut hint for centered Hongguo without covering bottom captions.
            FadingPanel(
                shown = autoChrome && !docked && !drawer && !options && !splitHongguo && !cleanScreen && session?.source == Mode.HONGGUO,
                modifier = Modifier.align(Alignment.TopStart).padding(top = TvDims.overscanV, start = TvDims.overscanH),
            ) {
                Text(
                    "↑↓ 切集 · ← 播控 · → 选集 · 菜单更多",
                    style = MaterialTheme.typography.labelMedium,
                    color = TvColors.textDim,
                    modifier = Modifier
                        .background(Color(0xB30B0D12), RoundedCornerShape(10.dp))
                        .padding(horizontal = 12.dp, vertical = 6.dp),
                )
            }

            // Hongguo Split Mode: single persistent right panel across FEED_PLAYING and SIDE_DRAWER.
            // During FEED_PLAYING focus is disabled so D-Pad stays with RemoteMachine; pressing RIGHT
            // activates SIDE_DRAWER focus while keeping the "纯黑居中" layout toggle reachable via remote.
            if (splitHongguo && !options && session != null) {
                val activeSession = session
                Column(
                    modifier = Modifier
                        .align(Alignment.CenterEnd)
                        .fillMaxHeight()
                        .width(splitLayout.panelWidth)
                        .background(Color(0xEB0B0D12))
                        .padding(start = 20.dp, end = layout.edgeH, top = layout.edgeV, bottom = layout.edgeV)
                        .then(
                            if (!drawer) Modifier.focusProperties { canFocus = false }
                            else Modifier.leftEdgeClosesDrawer(focusManager, vm),
                        ),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(Modifier.weight(1f)) {
                            Text(
                                activeSession.title.ifBlank { "红果短剧" },
                                style = MaterialTheme.typography.titleMedium,
                                color = TvColors.text,
                                maxLines = 1,
                                softWrap = false,
                                overflow = TextOverflow.Ellipsis,
                            )
                            Row(
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                if (activeSession.episodes.isNotEmpty()) {
                                    Text(
                                        "第 ${activeSession.currentEpisodeIndex + 1} / ${activeSession.episodes.size} 集",
                                        style = MaterialTheme.typography.labelLarge.copy(fontFeatureSettings = "tnum"),
                                        color = LocalAccent.current,
                                        maxLines = 1,
                                        softWrap = false,
                                    )
                                }
                                if (hasProgress) {
                                    PlaybackTimeLabel(
                                        progressState = progressState,
                                        pointerSeekState = pointerSeekState,
                                        style = MaterialTheme.typography.labelMedium.copy(fontFeatureSettings = "tnum"),
                                        color = TvColors.textDim,
                                    )
                                }
                            }
                        }
                        PillButton(
                            text = "纯黑居中",
                            onClick = {
                                vm.updateCinemaPrefs { it.copy(hongguoSplitLayout = false) }
                                if (drawer) vm.intent(UiIntent.LeftDrawerEdge)
                            },
                            modifier = if (!drawer) {
                                Modifier.focusProperties { canFocus = false }
                            } else {
                                Modifier.focusProperties { left = FocusRequester.Cancel }
                            },
                        )
                    }
                    Box(Modifier.weight(1f).fillMaxWidth()) {
                        SideDrawer(vm, activeSession, interactive = drawer, handleLeftEdge = false)
                    }
                    Text(
                        "↑↓ 切集 · ← 播控 · → 选集 · 菜单更多",
                        style = MaterialTheme.typography.labelSmall,
                        color = TvColors.textDim,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }

            FadingPanel(infoShown, Modifier.align(Alignment.CenterEnd).fillMaxHeight()) {
                ShortRightPanelBox(
                    layout,
                    scrim = layout.rightPanelOverlapsStage,
                    modifier = Modifier.trackControlsFocus(controlsFocused),
                ) {
                    InfoPanel(vm, session, buttons, progressState = if (hasProgress) progressState else null, pointerSeekState = pointerSeekState)
                }
            }

            if (docked) {
                Box(
                    Modifier.align(Alignment.CenterStart).fillMaxHeight()
                        .background(Brush.horizontalGradient(listOf(Color(0xE6000000), Color(0xA6000000), Color.Transparent)))
                        .padding(start = layout.edgeH, end = OVERLAY_SCRIM_FADE, top = layout.edgeV, bottom = layout.edgeV),
                    contentAlignment = Alignment.CenterStart,
                ) {
                    ActionDock(
                        vm = vm,
                        buttons = buttons,
                        maxWidth = layout.dockMaxWidth,
                        progressState = if (hasProgress) progressState else null,
                        pointerSeekState = pointerSeekState,
                        onSeek = if (hasProgress) ::seekToPosition else null,
                    ) {
                        cleanScreen = !cleanScreen
                    }
                }
            }

            val showClock = shouldShowTvPlayerClock(
                vm.tvPlayerClockMode, chromeVisible = chrome || docked,
                cleanScreen = cleanScreen, rightDrawerOpen = drawer || options || splitHongguo,
                activityStopped = vm.activityStopped,
            )
            TvPlayerClockBadge(showClock, Modifier.align(Alignment.TopEnd).padding(top = TvDims.overscanV, end = TvDims.overscanH))
            when {
                drawer && !splitHongguo -> ShortRightPanelBox(layout, scrim = true, modifier = Modifier.align(Alignment.CenterEnd)) {
                    SideDrawer(vm, session)
                }
                options -> ShortRightPanelBox(layout, scrim = true, modifier = Modifier.align(Alignment.CenterEnd)) {
                    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.CenterStart) {
                        PlaybackOptionsPanel(vm, session, Modifier.fillMaxWidth())
                    }
                }
            }
        }
    }
    val onStage = state.phase == ShortPhase.FEED_PLAYING || state.phase == ShortPhase.SPEED_2X
    PlayerRootFocus(root, active = onStage && !overlayBlocking)
}

@Composable
private fun ShortRightPanelBox(
    layout: ShortStageLayout,
    scrim: Boolean,
    modifier: Modifier = Modifier,
    content: @Composable () -> Unit,
) {
    val bg = if (scrim) {
        Modifier.background(Brush.horizontalGradient(listOf(Color.Transparent, Color(0xCC000000), Color(0xE6000000))))
    } else {
        Modifier
    }
    Box(
        modifier.fillMaxHeight().width(layout.rightPanelWidth).then(bg)
            .padding(start = layout.rightPanelStartPadding, end = layout.edgeH, top = layout.edgeV, bottom = layout.edgeV),
    ) {
        content()
    }
}

/** A gesture belongs to the session where it began. Disposing the bar discards any preview. */
@Composable
internal fun Modifier.playbackSeek(
    sessionId: String,
    progress: State<PlaybackProgress>,
    preview: (Long?) -> Unit,
    seek: (Long) -> Unit,
): Modifier {
    val latestSeek by rememberUpdatedState(seek)
    return pointerInput(sessionId, progress) {
        awaitEachGesture {
            val down = awaitFirstDown()
            val duration = progress.value.durationMs
            if (duration <= 0L) return@awaitEachGesture
            fun position(x: Float) = ((x / size.width.coerceAtLeast(1)).coerceIn(0f, 1f) * duration).toLong()
            down.consume()
            try {
                preview(position(down.position.x))
                while (true) {
                    val change = awaitPointerEvent().changes.firstOrNull { it.id == down.id } ?: break
                    if (change.isConsumed) break
                    val target = position(change.position.x)
                    change.consume()
                    if (!change.pressed) {
                        latestSeek(target)
                        break
                    }
                    preview(target)
                }
            } finally {
                preview(null)
            }
        }
    }
}

private data class TvStageProgress(
    val sessionId: String,
    val progressState: State<PlaybackProgress>,
    val pointerSeekState: State<Long?>,
    val expanded: Boolean,
    val dragging: Boolean,
    val onPointerSeek: (Long?) -> Unit,
    val onSeek: (Long) -> Unit,
)

@Composable
private fun TvShortProgressBar(progress: TvStageProgress, modifier: Modifier = Modifier) {
    var hovered by remember { mutableStateOf(false) }
    val accent = LocalAccent.current
    val lit = hovered || progress.dragging
    val active = progress.expanded || lit
    Canvas(
        modifier.fillMaxWidth().height(28.dp)
            .pointerInput(Unit) {
                awaitPointerEventScope {
                    while (true) {
                        when (awaitPointerEvent(PointerEventPass.Initial).type) {
                            PointerEventType.Enter -> hovered = true
                            PointerEventType.Exit -> hovered = false
                        }
                    }
                }
            }
            .playbackSeek(progress.sessionId, progress.progressState, progress.onPointerSeek, progress.onSeek)
            .semantics {
                contentDescription = "播放进度"
                val snap = progress.progressState.value
                val durationMs = snap.durationMs
                val positionMs = progress.pointerSeekState.value ?: snap.positionMs
                val fraction = (positionMs.toFloat() / durationMs.coerceAtLeast(1L)).coerceIn(0f, 1f)
                progressBarRangeInfo = ProgressBarRangeInfo(fraction, 0f..1f)
                setProgress {
                    val dur = progress.progressState.value.durationMs
                    progress.onSeek((it.coerceIn(0f, 1f) * dur).toLong())
                    true
                }
            },
    ) {
        val snap = progress.progressState.value
        val durationMs = snap.durationMs
        val positionMs = progress.pointerSeekState.value ?: snap.positionMs
        val fraction = (positionMs.toFloat() / durationMs.coerceAtLeast(1L)).coerceIn(0f, 1f)
        val thick = when {
            lit -> 6.dp.toPx()
            progress.expanded -> 4.dp.toPx()
            else -> 2.5.dp.toPx()
        }
        val centerY = size.height - 6.dp.toPx()
        val top = centerY - thick / 2f
        val corner = CornerRadius(thick / 2f)
        val track = if (active) Color(0x44FFFFFF) else Color(0x33FFFFFF)
        drawRoundRect(track, Offset(0f, top), Size(size.width, thick), corner)
        drawRoundRect(accent, Offset(0f, top), Size(size.width * fraction, thick), corner)
        if (active) {
            val thumbR = (if (lit) 7.dp else 5.dp).toPx()
            val cx = (size.width * fraction).coerceIn(thumbR, (size.width - thumbR).coerceAtLeast(thumbR))
            drawCircle(accent, thumbR, Offset(cx, centerY))
        }
    }
}

@Composable
private fun ShortVideoStage(
    vm: AppViewModel,
    coverUrl: String,
    modifier: Modifier,
    raisedSubtitles: Boolean = false,
    tvSurfaceModifier: Modifier = Modifier.fillMaxSize(),
    tvProgress: TvStageProgress? = null,
) {
    val pb = vm.playback
    val session = pb.session
    val card = vm.playbackQueue?.current
    val overlay = shortStageOverlay(
        session = session,
        currentCardId = card?.id,
        switching = pb.switching,
        renderedFirstFrame = pb.renderedFirstFrame,
        hasError = pb.error != null,
        preserveSeriesFrame = pb.preserveSeriesFrame,
    )
    Box(modifier) {
        PlayerSurface(pb, tvSurfaceModifier)
        SubtitleLayer(
            pb, vm.settings,
            Modifier.align(Alignment.BottomCenter).padding(bottom = if (raisedSubtitles) 84.dp else 56.dp, start = 16.dp, end = 16.dp),
        )
        when (overlay) {
            ShortStageOverlay.NONE -> Unit
            ShortStageOverlay.SEAMLESS_LOADING -> {
                // Keep the previous episode's frame visible on the surface without flashing the series poster cover (#492).
                var showPill by remember { mutableStateOf(false) }
                LaunchedEffect(Unit) {
                    delay(SEAMLESS_LOADING_PILL_DELAY_MS)
                    showPill = true
                }
                if (showPill) {
                    Text(
                        "加载中…",
                        color = Color.White,
                        modifier = Modifier.align(Alignment.Center)
                            .background(Color(0x88000000), RoundedCornerShape(16.dp))
                            .padding(horizontal = 16.dp, vertical = 6.dp),
                    )
                }
            }
            ShortStageOverlay.SEAMLESS_ERROR -> {
                Box(Modifier.fillMaxSize().background(Color(0x88000000)))
            }
            ShortStageOverlay.LOADING, ShortStageOverlay.ERROR -> {
                // Solid black + full-opacity cover blocks stale frames from the previous video until the new
                // video renders its first frame; removing it forces a redraw even in clean-screen mode (#265).
                Box(Modifier.fillMaxSize().testTag(SHORT_STAGE_COVER_TAG).background(Color.Black)) {
                    val coverScale = if (vm.settings.shortVideoScale == VideoScaleMode.FIT_CENTER) {
                        ContentScale.Fit
                    } else {
                        ContentScale.Crop
                    }
                    if (coverUrl.isNotEmpty()) {
                        Cover(
                            coverUrl,
                            Modifier.fillMaxSize(),
                            contentScale = coverScale,
                            alpha = 1f,
                            maxDecodeWidthPx = 480,
                            maxDecodeHeightPx = 640,
                        )
                    }
                    if (overlay == ShortStageOverlay.ERROR) {
                        Box(Modifier.fillMaxSize().background(Color(0x88000000)))
                    } else {
                        Text(
                            "加载中…",
                            color = Color.White,
                            modifier = Modifier.align(Alignment.Center)
                                .background(Color(0x88000000), RoundedCornerShape(16.dp))
                                .padding(horizontal = 16.dp, vertical = 6.dp),
                        )
                    }
                }
            }
        }
        if (pb.boosted) {
            Text(
                "▶▶ 2× 倍速中",
                style = MaterialTheme.typography.labelLarge,
                color = Color.White,
                modifier = Modifier.align(Alignment.TopCenter)
                    .padding(top = 40.dp).background(Color(0x99000000), RoundedCornerShape(20.dp)).padding(horizontal = 16.dp, vertical = 6.dp),
            )
        }
        pb.error?.let {
            PlaybackErrorOverlay(
                message = it,
                onRetry = vm::retryPlayback,
                modifier = Modifier.align(Alignment.Center).padding(horizontal = 24.dp),
            )
        }
        if (tvProgress != null) {
            TvShortProgressBar(
                tvProgress,
                Modifier.align(Alignment.BottomCenter).padding(bottom = TvDims.overscanV, start = 12.dp, end = 12.dp),
            )
        }
    }
}

@Composable
private fun InfoPanel(
    vm: AppViewModel,
    s: PlaySession?,
    buttons: List<DockButton>,
    progressState: State<PlaybackProgress>? = null,
    pointerSeekState: State<Long?> = remember { mutableStateOf(null) },
) {
    val card = vm.playbackQueue?.current
    val canOpenCreator = canOpenCreatorPage(s, card)
    val avatarUrl = authorAvatarForPlayer(vm, s, card)
    val hasProgress by remember(s, progressState) {
        derivedStateOf { s != null && !s.isLive && (progressState?.value?.durationMs ?: 0L) > 0L }
    }
    Column(Modifier.fillMaxHeight(), verticalArrangement = Arrangement.Bottom) {
        ShortInfo(
            s,
            card?.author.orEmpty(),
            card?.title.orEmpty(),
            avatarUrl = avatarUrl,
            onOpenCreator = if (canOpenCreator) vm::openCurrentPlayerCreator else null,
        )
        if (hasProgress) {
            Row(
                Modifier.padding(top = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                PlaybackTimeLabel(
                    progressState = progressState,
                    pointerSeekState = pointerSeekState,
                    style = MaterialTheme.typography.labelLarge.copy(fontFeatureSettings = "tnum"),
                    color = Color.White,
                )
                if (vm.playback.speed != 1f) {
                    Text(speedText(vm.playback.speed), style = MaterialTheme.typography.labelLarge, color = LocalAccent.current)
                }
                if (!vm.playback.isPlaying && !vm.playback.buffering && !vm.playback.switching && !vm.isAutoAdvancing) {
                    Text("❚❚ 已暂停", style = MaterialTheme.typography.labelLarge, color = TvColors.textDim)
                }
            }
        }
        if (vm.sleepTimer.isActive) {
            SleepTimerCountdownLabel(vm.sleepTimer, modifier = Modifier.padding(top = 8.dp))
        }
        Spacer(Modifier.height(28.dp))
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            KeyHint("↑ ↓", if (s?.source == Mode.HONGGUO || (s != null && s.episodes.size > 1)) "上下集" else "上下条")
            KeyHint("按住 →", "2 倍速")
            KeyHint("→", when {
                s?.source == Mode.HONGGUO && s.episodes.size > 1 -> "选集 / 相关作品"
                s?.source == Mode.HONGGUO -> "相关作品 / 评论"
                s != null && s.episodes.size > 1 -> "选集"
                else -> "评论"
            }) { vm.onKey(KeyInput(RemoteKey.RIGHT, KeyPhase.UP)) }
            val dockLabels = buildList {
                if (hasProgress) add("进度")
                addAll(buttons.map { it.label })
            }.joinToString(" ")
            KeyHint("← / 菜单", dockLabels) { vm.onKey(KeyInput(RemoteKey.MENU)) }
        }
    }
}

private fun authorAvatarForPlayer(vm: AppViewModel, session: PlaySession?, card: MediaCard?): String {
    val raw = session?.authorAvatar?.ifEmpty { null } ?: card?.authorAvatarUrl.orEmpty()
    if (raw.isBlank()) return ""
    val src = session?.source ?: card?.source ?: return raw
    return vm.client?.imageUrl(raw, src) ?: raw
}

@Composable
private fun ShortInfo(
    s: PlaySession?,
    fallbackAuthor: String,
    fallbackTitle: String,
    avatarUrl: String = "",
    onOpenCreator: (() -> Unit)? = null,
    onFollowToggle: (() -> Unit)? = null,
) {
    val author = s?.author?.ifEmpty { null } ?: fallbackAuthor
    if (author.isNotEmpty()) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            val authorModifier = Modifier.weight(1f, fill = false)
            if (onOpenCreator != null) {
                Row(
                    modifier = authorModifier.clip(CircleShape).background(Color(0x44000000))
                        .clickable(onClick = onOpenCreator).padding(horizontal = 10.dp, vertical = 6.dp),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    if (avatarUrl.isNotEmpty()) Cover(
                        avatarUrl,
                        Modifier.size(24.dp).clip(CircleShape),
                        maxDecodeWidthPx = 96,
                        maxDecodeHeightPx = 96,
                    )
                    Text(
                        "@$author",
                        modifier = Modifier.weight(1f, fill = false),
                        style = MaterialTheme.typography.titleMedium,
                        color = Color.White,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Text("›", style = MaterialTheme.typography.titleMedium, color = Color.White)
                }
            } else {
                Text(
                    "@$author",
                    modifier = authorModifier,
                    style = MaterialTheme.typography.titleMedium,
                    color = Color.White,
                    maxLines = if (onFollowToggle == null) Int.MAX_VALUE else 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            if (onFollowToggle != null && s?.actions?.canFollow == true) {
                val followed = s.actions.followed
                Text(
                    if (followed) "已关注" else "+ 关注",
                    style = MaterialTheme.typography.labelLarge,
                    fontWeight = FontWeight.Bold,
                    color = if (followed) Color(0xE6FFFFFF) else LocalOnAccent.current,
                    maxLines = 1,
                    modifier = Modifier.clip(CircleShape)
                        .background(if (followed) Color(0x99000000) else LocalAccent.current)
                        .then(if (followed) Modifier.border(1.dp, Color(0x55FFFFFF), CircleShape) else Modifier)
                        .clickable(onClick = onFollowToggle).padding(horizontal = 14.dp, vertical = 9.dp),
                )
            }
        }
    }
    Text(
        s?.title ?: fallbackTitle,
        style = MaterialTheme.typography.bodyLarge,
        color = TvColors.text,
        maxLines = 5,
        overflow = TextOverflow.Ellipsis,
        modifier = Modifier.padding(top = 8.dp),
    )
    if (s != null && s.episodes.size > 1) {
        Text("第 ${s.currentEpisodeIndex + 1} / ${s.episodes.size} 集", style = MaterialTheme.typography.titleSmall, color = LocalAccent.current, modifier = Modifier.padding(top = 8.dp))
    }
    if (s != null && (s.actions.likeCount > 0 || s.actions.commentCount > 0)) {
        Text("♥ ${s.actions.likeCount}   💬 ${s.actions.commentCount}", style = MaterialTheme.typography.bodySmall, color = TvColors.textDim, modifier = Modifier.padding(top = 8.dp))
    }
}

internal sealed interface DockAction {
    data class Interact(val action: InteractAction) : DockAction
    data object DownloadCover : DockAction
    data object ShareVideo : DockAction
    data object DownloadVideo : DockAction
    data object OpenCreator : DockAction
    data object OpenDetail : DockAction
    data object RelatedWorks : DockAction
    data object ToggleDanmaku : DockAction
    data object PlaybackOptions : DockAction
    data object SleepTimer : DockAction
    data object ToggleClean : DockAction
    data object SwitchMode : DockAction
}

internal data class DockButton(
    val label: String,
    val action: DockAction,
    val icon: String? = null,
    val selected: Boolean = false,
    val text: String = label,
)

/** The picker button's text: active quality, picked speed, and video scale, or null when nothing to pick. */
internal fun playbackOptionsText(s: PlaySession, speed: Float, videoScale: VideoScaleMode? = null): String? {
    val base = listOfNotNull(
        if (s.qualities.isEmpty()) null else s.qualities.firstOrNull { it.active }?.let { "画质 ${it.label}" } ?: "画质",
        if (s.audioQualities.isEmpty()) null else s.audioQualities.firstOrNull { it.active }?.let { "音质 ${it.label}" } ?: "音质",
        if (s.isLive) null else "倍速 ${speedText(speed)}",
    )
    val scalePart = videoScale?.let { if (base.isEmpty()) "画面 ${it.label}" else it.label }
    return (base + listOfNotNull(scalePart)).joinToString(" · ").ifEmpty { null }
}

internal fun shortFeedButtons(
    session: PlaySession?,
    clean: Boolean,
    speed: Float = 1f,
    relatedCount: Int = 0,
    sleepState: SleepTimerState = SleepTimerState.Off,
    canOpenCreator: Boolean = canOpenCreatorPage(session, null),
    canOpenDetail: Boolean = false,
    danmakuEnabled: Boolean? = null,
    includeSwitchMode: Boolean = false,
    videoScale: VideoScaleMode? = null,
    /** Touch screens also share and download the video (#742). */
    touch: Boolean = false,
    download: VideoDownload? = null,
) = buildList {
    val actions = session?.actions
    if (actions?.canFollow == true) {
        val isDrama = session.source == Mode.HONGGUO
        val text = when {
            isDrama && actions.followed -> "已追剧"
            isDrama -> "追剧"
            actions.followed -> "已关注"
            else -> "关注"
        }
        add(DockButton("关注", DockAction.Interact(InteractAction.FOLLOW), if (actions.followed) null else "+", actions.followed, text))
    }
    if (actions?.canLike == true) {
        val text = when {
            includeSwitchMode && actions.liked -> "取消点赞"
            actions.likeCount > 0 -> "点赞 ${actions.likeCount}"
            else -> "点赞"
        }
        add(DockButton("点赞", DockAction.Interact(InteractAction.LIKE), "♥", actions.liked, text))
    }
    if (actions?.canCollect == true) {
        val text = if (actions.collected) "取消收藏" else "收藏"
        add(DockButton("收藏", DockAction.Interact(InteractAction.COLLECT), "★", actions.collected, text))
    }
    if (!session?.cover.isNullOrBlank()) add(DockButton("下载封面", DockAction.DownloadCover, "↓"))
    if (touch && session != null) {
        if (sessionShareUrl(session) != null) add(DockButton("分享", DockAction.ShareVideo, "↗"))
        if (!session.isLive) {
            add(DockButton("下载视频", DockAction.DownloadVideo, "⇩", selected = download != null, text = videoDownloadLabel(download)))
        }
    }
    if (canOpenCreator) add(DockButton("主页", DockAction.OpenCreator, "👤", text = "作者主页"))
    if (canOpenDetail) add(DockButton("剧集详情", DockAction.OpenDetail, text = "查看剧集详情"))
    if (session?.source == Mode.HONGGUO || relatedCount > 0) {
        val text = if (relatedCount > 0) "相关作品 ($relatedCount)" else "相关作品"
        add(DockButton("相关作品", DockAction.RelatedWorks, text = text))
    }
    if (danmakuEnabled != null && session?.danmaku?.supported == true) {
        add(DockButton("弹幕", DockAction.ToggleDanmaku, selected = danmakuEnabled, text = if (danmakuEnabled) "弹幕：开" else "弹幕：关"))
    }
    session?.let { playbackOptionsText(it, speed, videoScale) }?.let { add(DockButton("画质倍速", DockAction.PlaybackOptions, text = it)) }
    add(
        DockButton(
            label = "定时",
            action = DockAction.SleepTimer,
            selected = sleepState.isActive,
            text = sleepTimerButtonLabel(sleepState),
        ),
    )
    add(DockButton(if (clean) "显示信息" else "清屏", DockAction.ToggleClean))
    if (includeSwitchMode) add(DockButton("切换平台", DockAction.SwitchMode, text = "切换平台"))
}

private fun AppViewModel.pressDock(action: DockAction, toggleClean: () -> Unit) = when (action) {
    is DockAction.Interact -> interact(action.action)
    DockAction.DownloadCover -> downloadCover(sessionCoverUrl(playback.session))
    DockAction.ShareVideo -> shareCurrentVideo()
    DockAction.DownloadVideo -> toggleVideoDownload()
    DockAction.OpenCreator -> openCurrentPlayerCreator()
    DockAction.OpenDetail -> openCurrentPlayerDetail()
    DockAction.RelatedWorks -> openRelatedWorksDrawer()
    DockAction.ToggleDanmaku -> updateSettings { it.copy(danmakuEnabled = !it.danmakuEnabled) }
    DockAction.PlaybackOptions -> intent(UiIntent.OpenPlaybackOptions)
    DockAction.SleepTimer -> openSleepTimerModal()
    DockAction.ToggleClean -> toggleClean()
    DockAction.SwitchMode -> openModePickerFromContextMenu()
}

@Composable
private fun ActionDock(
    vm: AppViewModel,
    buttons: List<DockButton>,
    maxWidth: Dp,
    progressState: State<PlaybackProgress>? = null,
    pointerSeekState: State<Long?> = remember { mutableStateOf(null) },
    onSeek: ((Long) -> Unit)? = null,
    toggleClean: () -> Unit,
) {
    val first = remember { FocusRequester() }
    var hasFocus by remember { mutableStateOf(false) }
    val canSeek by remember(progressState, onSeek) {
        derivedStateOf { (progressState?.value?.durationMs ?: 0L) > 0L && onSeek != null }
    }
    BackHandler { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
    // As wide as its widest button, capped to the available width so 「画质 1080P · 倍速 1.25×」 is never cut.
    Column(
        Modifier
            .width(IntrinsicSize.Max)
            .widthIn(min = DOCK_MIN_WIDTH, max = maxWidth)
            .verticalScroll(rememberScrollState())
            .padding(horizontal = 8.dp, vertical = 8.dp)
            .onFocusChanged { hasFocus = it.hasFocus }
            .focusProperties { onExit = { cancelFocusChange() } }
            .focusRestorer(first)
            .focusGroup(),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        if (canSeek && progressState != null && onSeek != null) {
            ActionDockSeekReadout(progressState = progressState, pointerSeekState = pointerSeekState)
            PillButton(
                "快退 ${SHORT_SEEK_STEP_SEC}s",
                {
                    val snap = progressState.value
                    val pos = pointerSeekState.value ?: snap.positionMs
                    onSeek(shortSeekTarget(pos, snap.durationMs, -SHORT_SEEK_STEP_SEC))
                },
                Modifier.fillMaxWidth().focusRequester(first),
                leading = "«",
            )
            PillButton(
                "快进 ${SHORT_SEEK_STEP_SEC}s",
                {
                    val snap = progressState.value
                    val pos = pointerSeekState.value ?: snap.positionMs
                    onSeek(shortSeekTarget(pos, snap.durationMs, SHORT_SEEK_STEP_SEC))
                },
                Modifier.fillMaxWidth(),
                leading = "»",
            )
        }
        buttons.forEachIndexed { index, button ->
            val btnModifier = if (!canSeek && index == 0) Modifier.fillMaxWidth().focusRequester(first) else Modifier.fillMaxWidth()
            if (button.action == DockAction.SleepTimer) {
                ActionDockSleepButton(
                    vm = vm,
                    leading = button.icon,
                    modifier = btnModifier,
                    onClick = { vm.pressDock(button.action, toggleClean) },
                )
            } else {
                PillButton(
                    button.text,
                    { vm.pressDock(button.action, toggleClean) },
                    btnModifier,
                    leading = button.icon,
                    selected = button.selected,
                )
            }
        }
    }
    LaunchedEffect(buttons.size, canSeek) {
        if ((buttons.isEmpty() && !canSeek) || hasFocus) return@LaunchedEffect
        first.retryFocus(afterLayout = true)
    }
}

/** Leaf scope for seek progress readout: 1 Hz text + draw-only bar so ActionDock buttons never recompose. */
@Composable
private fun ActionDockSeekReadout(
    progressState: State<PlaybackProgress>,
    pointerSeekState: State<Long?>,
) {
    val accent = LocalAccent.current
    Column(
        Modifier.fillMaxWidth().padding(horizontal = 4.dp, vertical = 2.dp),
        verticalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        PlaybackTimeLabel(
            progressState = progressState,
            pointerSeekState = pointerSeekState,
            style = MaterialTheme.typography.labelMedium.copy(fontFeatureSettings = "tnum"),
            color = TvColors.textDim,
            prefix = "进度 ",
        )
        Canvas(Modifier.fillMaxWidth().height(4.dp)) {
            val snap = progressState.value
            val durationMs = snap.durationMs
            val positionMs = pointerSeekState.value ?: snap.positionMs
            val fraction = (positionMs.toFloat() / durationMs.coerceAtLeast(1L)).coerceIn(0f, 1f)
            val corner = CornerRadius(size.height / 2f)
            drawRoundRect(Color(0x44FFFFFF), Offset.Zero, size, corner)
            drawRoundRect(accent, Offset.Zero, Size(size.width * fraction, size.height), corner)
        }
    }
}

internal fun shortProgressPollIntervalMs(interactive: Boolean): Long =
    if (interactive) 250L else 1_000L

/** Leaf scope for 1 Hz sleep timer countdown inside ShortFeed's ActionDock. */
@Composable
private fun ActionDockSleepButton(
    vm: AppViewModel,
    leading: String?,
    modifier: Modifier = Modifier,
    onClick: () -> Unit,
) {
    val sleepState = vm.sleepTimer.state
    PillButton(
        text = sleepTimerButtonLabel(sleepState),
        onClick = onClick,
        modifier = modifier,
        leading = leading,
        selected = sleepState.isActive,
    )
}
