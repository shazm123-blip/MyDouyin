package dev.margbug.mydouyin.tv.player

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.focusGroup
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.State
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.focusRestorer
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.PointerEventType
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.semantics.ProgressBarRangeInfo
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.progressBarRangeInfo
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.setProgress
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.KeyPhase
import dev.margbug.mydouyin.tv.remote.LongPhase
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.remote.UiIntent
import dev.margbug.mydouyin.tv.ui.AppViewModel
import dev.margbug.mydouyin.tv.ui.BottomScrim
import dev.margbug.mydouyin.tv.ui.KeyHint
import dev.margbug.mydouyin.tv.ui.PillButton
import dev.margbug.mydouyin.tv.ui.SleepTimerController
import dev.margbug.mydouyin.tv.ui.TvPlayerClockMode
import dev.margbug.mydouyin.tv.ui.formatTime
import dev.margbug.mydouyin.tv.ui.requestFocusSafely
import dev.margbug.mydouyin.tv.ui.sleepTimerButtonLabel
import dev.margbug.mydouyin.tv.ui.theme.LocalAccent
import dev.margbug.mydouyin.tv.ui.theme.TvCinemaBadgeColors
import dev.margbug.mydouyin.tv.ui.theme.TvColors
import dev.margbug.mydouyin.tv.ui.theme.TvDims

@Composable
private fun CinemaTechBadge(text: String, ink: Color, bg: Color) {
    Text(
        text = text,
        style = MaterialTheme.typography.labelSmall.copy(fontWeight = FontWeight.SemiBold),
        color = ink,
        maxLines = 1,
        softWrap = false,
        modifier = Modifier
            .background(Color(0xB8080A0F), RoundedCornerShape(999.dp))
            .background(bg, RoundedCornerShape(999.dp))
            .padding(horizontal = 10.dp, vertical = 3.dp),
    )
}

@Composable
internal fun CinemaTechBadgeRow(video: VideoTechBadges, audio: AudioOutputBadge) {
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
        video.resolution?.let {
            CinemaTechBadge(it, TvCinemaBadgeColors.hdrInk, TvCinemaBadgeColors.hdrBg)
        }
        video.hdr?.let {
            val ink = if (video.isDolbyVision) TvCinemaBadgeColors.dolbyVisionInk else TvCinemaBadgeColors.hdrInk
            val bg = if (video.isDolbyVision) TvCinemaBadgeColors.dolbyVisionBg else TvCinemaBadgeColors.hdrBg
            CinemaTechBadge(it, ink, bg)
        }
        video.frameRate?.let {
            CinemaTechBadge(it, TvCinemaBadgeColors.hdrInk, TvCinemaBadgeColors.hdrBg)
        }
        val (aInk, aBg) = when (audio.tone) {
            AudioBadgeTone.PASSTHROUGH -> TvCinemaBadgeColors.passthroughInk to TvCinemaBadgeColors.passthroughBg
            AudioBadgeTone.SPEED_FALLBACK -> TvCinemaBadgeColors.fallbackInk to TvCinemaBadgeColors.fallbackBg
            AudioBadgeTone.PCM -> TvCinemaBadgeColors.pcmInk to TvCinemaBadgeColors.pcmBg
        }
        CinemaTechBadge(audio.label, aInk, aBg)
    }
}

@Composable
internal fun PlayerChrome(
    vm: AppViewModel,
    s: PlaySession,
    state: RemoteState.LongPlayer,
    pointerSeekMs: Long?,
    controlsModifier: Modifier,
    onPointerSeek: (Long?) -> Unit = {},
) {
    val pb = vm.playback
    val preview = (state.phase as? LongPhase.SeekPreview)?.offsetSec
    androidx.compose.foundation.layout.Box(Modifier.fillMaxSize()) {
        Row(
            Modifier.fillMaxWidth().background(Brush.verticalGradient(0f to Color(0xE0000000), 0.72f to Color(0x88000000), 1f to Color.Transparent))
                .padding(horizontal = TvDims.overscanH, vertical = TvDims.overscanV)
                .padding(end = if (vm.tvPlayerClockMode == TvPlayerClockMode.OFF) 0.dp else 96.dp),
            verticalAlignment = Alignment.Top,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Column(Modifier.weight(1f).padding(end = 16.dp)) {
                Text(s.title, style = MaterialTheme.typography.headlineSmall, color = Color.White, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                val epLabel = if (s.episodes.size > 1 && "第" !in s.subtitle) {
                    "第 ${currentEpisodeListIndex(s.episodes, s.currentEpisodeIndex) + 1} / ${s.episodes.size} 集"
                } else ""
                val sub = listOf(epLabel, s.subtitle, s.author).filter { it.isNotEmpty() }.joinToString(" · ")
                if (sub.isNotEmpty()) Text(sub, style = MaterialTheme.typography.bodyMedium, color = TvColors.textDim, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
            }
            CinemaTechBadgeRow(pb.videoBadges, pb.audioBadge)
        }
        Column(
            controlsModifier.align(Alignment.BottomCenter).fillMaxWidth().background(BottomScrim)
                .padding(start = TvDims.overscanH, end = TvDims.overscanH, bottom = TvDims.overscanV, top = 40.dp),
        ) {
            if (s.isLive) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text("● 直播中", color = TvColors.danger, style = MaterialTheme.typography.titleSmall)
                    if (vm.sleepTimer.isActive) {
                        PlayerChromeSleepLabel(vm.sleepTimer)
                    }
                }
            } else {
                PlayerChromeProgressSection(
                    vm = vm,
                    s = s,
                    preview = preview,
                    pointerSeekMs = pointerSeekMs,
                    onPointerSeek = onPointerSeek,
                )
            }
            FlowRow(
                Modifier.padding(top = 10.dp),
                horizontalArrangement = Arrangement.spacedBy(18.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                if (s.isLive) {
                    if ((vm.liveList?.flat?.size ?: 0) > 1) KeyHint("↑ ↓", "换台")
                    KeyHint("OK / ← →", "频道列表") { vm.onKey(KeyInput(RemoteKey.LEFT)) }
                    KeyHint("长按 OK / 菜单", "播放设置") { vm.onKey(KeyInput(RemoteKey.MENU)) }
                } else {
                    val hasSeasons = hasSeasonsTab(s, vm.relatedWorks)
                    val drawerHint = when {
                        s.episodes.size > 1 && hasSeasons -> "选集 · 选季 · 设置"
                        s.episodes.size > 1 -> "选集 · 设置"
                        hasSeasons -> "选季 · 设置"
                        else -> "播放设置"
                    }
                    val quickHint = if (s.episodes.size > 1 || (vm.playbackQueue?.cards?.size ?: 0) > 1 || hasSeasons) {
                        "快捷切集与信息"
                    } else {
                        "影片信息"
                    }
                    KeyHint("← →", "快退快进 · 按住加速")
                    KeyHint("OK", if (pb.isPlaying) "暂停 · 长按 2×" else "继续播放") { vm.onKey(KeyInput(RemoteKey.PLAY_PAUSE)) }
                    KeyHint("↓ / 菜单", drawerHint) { vm.onKey(KeyInput(RemoteKey.DOWN)) }
                    KeyHint("↑", quickHint) { vm.onKey(KeyInput(RemoteKey.UP)) }
                }
            }
        }
    }
}

/** Leaf scope for 1 Hz sleep timer countdown inside PlayerChrome so countdown ticks never recompose chrome/progress. */
@Composable
private fun PlayerChromeSleepLabel(timer: SleepTimerController) {
    Text(
        "  ${sleepTimerButtonLabel(timer.state)}",
        style = MaterialTheme.typography.labelLarge.copy(fontFeatureSettings = "tnum"),
        color = LocalAccent.current,
        maxLines = 1,
        softWrap = false,
    )
}

/**
 * Draw-only progress bar + 1 Hz whole-second time label so PlayerChrome's title bar,
 * key hints, and progress Canvas cause zero recompositions per second during playback.
 */
@Composable
private fun PlayerChromeProgressSection(
    vm: AppViewModel,
    s: PlaySession,
    preview: Int?,
    pointerSeekMs: Long?,
    onPointerSeek: (Long?) -> Unit,
) {
    val pb = vm.playback
    val progressState = rememberPlaybackProgressState(pb, s.sessionId)
    val pointerSeekState = rememberUpdatedState(pointerSeekMs)
    val previewState = rememberUpdatedState(preview)
    if (preview != null) {
        PlayerChromeSeekPreviewText(progressState, pointerSeekState, preview)
    }
    var hovered by remember { mutableStateOf(false) }
    val lit = hovered || pointerSeekMs != null
    val accent = LocalAccent.current
    Canvas(
        Modifier.fillMaxWidth().height(32.dp)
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
            .playbackSeek(s.sessionId, progressState, onPointerSeek) { target ->
                if (!pb.switching && pb.session?.sessionId == s.sessionId) {
                    vm.showPlayerChrome()
                    pb.seekTo(target)
                }
            }
            .semantics {
                contentDescription = "播放进度"
                val snap = progressState.value
                val dur = snap.durationMs
                val pv = previewState.value
                val shown = pointerSeekState.value ?: if (pv != null) (snap.positionMs + pv * 1000L).coerceIn(0L, dur.coerceAtLeast(0L)) else snap.positionMs
                val fraction = (shown.toFloat() / dur.coerceAtLeast(1L)).coerceIn(0f, 1f)
                progressBarRangeInfo = ProgressBarRangeInfo(fraction, 0f..1f)
                setProgress {
                    vm.showPlayerChrome()
                    pb.seekTo((it.coerceIn(0f, 1f) * progressState.value.durationMs).toLong())
                    true
                }
            },
    ) {
        val snap = progressState.value
        val dur = snap.durationMs
        val pv = previewState.value
        val shown = pointerSeekState.value ?: if (pv != null) (snap.positionMs + pv * 1000L).coerceIn(0L, dur.coerceAtLeast(0L)) else snap.positionMs
        val fraction = (shown.toFloat() / dur.coerceAtLeast(1L)).coerceIn(0f, 1f)
        val thick = (if (lit) 6.dp else 4.dp).toPx()
        val top = center.y - thick / 2
        val corner = CornerRadius(thick / 2)
        drawRoundRect(Color(0x44FFFFFF), Offset(0f, top), Size(size.width, thick), corner)
        drawRoundRect(accent, Offset(0f, top), Size(size.width * fraction, thick), corner)
        drawChapterMarks(s.chapters, dur)
        if (lit) {
            val thumbR = 8.dp.toPx()
            val cx = (size.width * fraction).coerceIn(thumbR, (size.width - thumbR).coerceAtLeast(thumbR))
            drawCircle(accent, thumbR, Offset(cx, center.y))
        }
    }
    PlayerChromeMetaRow(
        vm = vm,
        s = s,
        progressState = progressState,
        pointerSeekState = pointerSeekState,
        preview = preview,
    )
}

@Composable
private fun PlayerChromeSeekPreviewText(
    progressState: State<PlaybackProgress>,
    pointerSeekState: State<Long?>,
    preview: Int,
) {
    val shownSec by remember(progressState, pointerSeekState, preview) {
        derivedStateOf {
            val snap = progressState.value
            val pos = pointerSeekState.value ?: (snap.positionMs + preview * 1000L).coerceIn(0L, snap.durationMs.coerceAtLeast(0L))
            pos / 1000L
        }
    }
    Text(
        "${if (preview >= 0) "+" else ""}${preview}s → ${formatTime(shownSec)}",
        style = MaterialTheme.typography.headlineSmall,
        color = LocalAccent.current,
    )
}

/** 1 Hz whole-second time & chapter display for PlayerChrome. */
@Composable
private fun PlayerChromeMetaRow(
    vm: AppViewModel,
    s: PlaySession,
    progressState: State<PlaybackProgress>,
    pointerSeekState: State<Long?>,
    preview: Int?,
) {
    val pb = vm.playback
    val shownSec by remember(progressState, pointerSeekState, preview) {
        derivedStateOf {
            val snap = progressState.value
            val pos = pointerSeekState.value ?: if (preview != null) {
                (snap.positionMs + preview * 1000L).coerceIn(0L, snap.durationMs.coerceAtLeast(0L))
            } else {
                snap.positionMs
            }
            pos / 1000L
        }
    }
    val durationSec by remember(progressState) {
        derivedStateOf { progressState.value.durationMs.coerceAtLeast(0L) / 1000L }
    }
    Row(verticalAlignment = Alignment.CenterVertically) {
        Text(
            "${formatTime(shownSec)} / ${formatTime(durationSec)}",
            style = MaterialTheme.typography.labelLarge.copy(fontFeatureSettings = "tnum"),
            color = Color.White,
            maxLines = 1,
            softWrap = false,
        )
        s.chapters.getOrNull(s.chapters.activeChapterIndex(shownSec * 1000L))?.let {
            Text(" · ${it.title}", Modifier.weight(1f, fill = false), style = MaterialTheme.typography.labelLarge, color = Color.White, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
        }
        if (pb.speed != 1f) Text("  ${pb.speed}×", style = MaterialTheme.typography.labelLarge.copy(fontFeatureSettings = "tnum"), color = LocalAccent.current, maxLines = 1, softWrap = false)
        if (!pb.isPlaying && !pb.buffering && !pb.switching && !vm.isAutoAdvancing) Text("  ❚❚ 已暂停", style = MaterialTheme.typography.labelLarge, color = TvColors.textDim, maxLines = 1, softWrap = false)
        if (vm.sleepTimer.isActive) {
            PlayerChromeSleepLabel(vm.sleepTimer)
        }
    }
}

@Composable
internal fun TopQuickBar(vm: AppViewModel, s: PlaySession, modifier: Modifier) {
    val pb = vm.playback
    val currentEpPos = currentEpisodeListIndex(s.episodes, s.currentEpisodeIndex)
    val hasPrevEp = s.episodes.size > 1 && currentEpPos > 0
    val hasNextEp = s.episodes.size > 1 && currentEpPos < s.episodes.lastIndex
    val queue = vm.playbackQueue
    val hasPrevQueue = s.episodes.size <= 1 && queue != null && queue.index > 0
    val hasNextQueue = s.episodes.size <= 1 && queue != null && queue.index < queue.cards.lastIndex
    val hasSeasons = hasSeasonsTab(s, vm.relatedWorks)
    val seasonCount = seasonCountForBadge(s, vm.relatedWorks)
    val canDetail = canOpenPlayerDetail(s, queue?.current ?: vm.playOrigin)
    val primaryFocus = remember { FocusRequester() }
    val primaryKey = when {
        hasNextEp -> "next_ep"
        hasNextQueue -> "next_queue"
        s.episodes.size > 1 -> "episodes"
        hasSeasons -> "seasons"
        hasPrevEp -> "prev_ep"
        hasPrevQueue -> "prev_queue"
        canDetail -> "detail"
        else -> "settings"
    }
    BackHandler { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
    val focusTrap = Modifier.focusProperties { onExit = { cancelFocusChange() } }.focusGroup()
    Column(
        modifier
            .fillMaxWidth()
            .background(Brush.verticalGradient(0f to Color(0xF5000000), 0.78f to Color(0xD9000000), 1f to Color.Transparent))
            .padding(
                start = TvDims.overscanH,
                end = TvDims.overscanH,
                top = TvDims.overscanV,
                bottom = 36.dp,
            )
            .then(focusTrap),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(end = if (vm.tvPlayerClockMode != TvPlayerClockMode.OFF) 96.dp else 0.dp),
            verticalAlignment = Alignment.Top,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Column(Modifier.weight(1f).padding(end = 16.dp), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                Text(s.title, style = MaterialTheme.typography.headlineSmall, color = Color.White, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                TopQuickBarMetaText(pb = pb, s = s, currentEpPos = currentEpPos)
            }
            CinemaTechBadgeRow(pb.videoBadges, pb.audioBadge)
        }
        LazyRow(
            horizontalArrangement = Arrangement.spacedBy(10.dp),
            contentPadding = PaddingValues(horizontal = 8.dp, vertical = 6.dp),
            modifier = Modifier.focusRestorer(primaryFocus),
        ) {
            if (hasPrevEp) {
                item(key = "prev_ep") {
                    PillButton(
                        "上一集",
                        { vm.stepVideoBy(-1); vm.intent(UiIntent.PickedFromList) },
                        modifier = if (primaryKey == "prev_ep") Modifier.focusRequester(primaryFocus) else Modifier,
                        leading = "◀",
                    )
                }
            }
            if (hasNextEp) {
                item(key = "next_ep") {
                    PillButton(
                        "下一集",
                        { vm.stepVideoBy(+1); vm.intent(UiIntent.PickedFromList) },
                        modifier = if (primaryKey == "next_ep") Modifier.focusRequester(primaryFocus) else Modifier,
                        selected = true,
                        leading = "▶",
                    )
                }
            }
            if (hasPrevQueue) {
                item(key = "prev_queue") {
                    PillButton(
                        "上一个",
                        { vm.stepVideoBy(-1); vm.intent(UiIntent.PickedFromList) },
                        modifier = if (primaryKey == "prev_queue") Modifier.focusRequester(primaryFocus) else Modifier,
                        leading = "◀",
                    )
                }
            }
            if (hasNextQueue) {
                item(key = "next_queue") {
                    PillButton(
                        "下一个",
                        { vm.stepVideoBy(+1); vm.intent(UiIntent.PickedFromList) },
                        modifier = if (primaryKey == "next_queue") Modifier.focusRequester(primaryFocus) else Modifier,
                        selected = true,
                        leading = "▶",
                    )
                }
            }
            if (s.episodes.size > 1) {
                item(key = "episodes") {
                    PillButton(
                        "选集 (${s.episodes.size})",
                        { vm.openLongDrawerTab(DrawerTab.EPISODES.name) },
                        modifier = if (primaryKey == "episodes") Modifier.focusRequester(primaryFocus) else Modifier,
                    )
                }
            }
            if (hasSeasons) {
                item(key = "seasons") {
                    val label = if (seasonCount > 0) "${DrawerTab.SEASONS.labelFor(s.source)} ($seasonCount)" else DrawerTab.SEASONS.labelFor(s.source)
                    PillButton(
                        label,
                        { vm.openLongDrawerTab(DrawerTab.SEASONS.name) },
                        modifier = if (primaryKey == "seasons") Modifier.focusRequester(primaryFocus) else Modifier,
                    )
                }
            }
            if (canDetail) {
                item(key = "detail") {
                    PillButton(
                        "剧集详情",
                        { vm.openCurrentPlayerDetail() },
                        modifier = if (primaryKey == "detail") Modifier.focusRequester(primaryFocus) else Modifier,
                    )
                }
            }
            item(key = "settings") {
                PillButton(
                    "播放设置",
                    { vm.openLongDrawerTab(null) },
                    modifier = if (primaryKey == "settings") Modifier.focusRequester(primaryFocus) else Modifier,
                )
            }
        }
        FlowRow(horizontalArrangement = Arrangement.spacedBy(18.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            KeyHint("← →", "选择快捷操作")
            KeyHint("OK", "确认")
            KeyHint("↓ / 返回", "回到画面")
        }
    }
    LaunchedEffect(s.sessionId, primaryKey) {
        withFrameNanos { }
        runCatching { primaryFocus.requestFocus() }
    }
}

@Composable
private fun TopQuickBarMetaText(pb: PlaybackController, s: PlaySession, currentEpPos: Int) {
    val progressState = if (!s.isLive) rememberPlaybackProgressState(pb, s.sessionId) else null
    val posSec by remember(progressState) {
        derivedStateOf { (progressState?.value?.positionMs ?: 0L) / 1000L }
    }
    val durSec by remember(progressState) {
        derivedStateOf {
            val dur = progressState?.value?.durationMs ?: 0L
            if (dur <= 0L) -1L else dur / 1000L
        }
    }
    val epText = if (s.episodes.size > 1) "第 ${currentEpPos + 1} / ${s.episodes.size} 集" else ""
    val timeText = if (!s.isLive && durSec >= 0L) "${formatTime(posSec)} / ${formatTime(durSec)}" else ""
    val meta = listOf(epText, timeText, s.subtitle, s.author).filter { it.isNotEmpty() }.joinToString(" · ")
    if (meta.isNotEmpty()) {
        Text(
            meta,
            style = MaterialTheme.typography.bodyMedium.copy(fontFeatureSettings = "tnum"),
            color = TvColors.textDim,
            maxLines = 1,
            softWrap = false,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

@Composable
internal fun SleepTimerCountdownLabel(timer: SleepTimerController, modifier: Modifier = Modifier) {
    Text(
        sleepTimerButtonLabel(timer.state),
        style = MaterialTheme.typography.labelLarge,
        color = LocalAccent.current,
        modifier = modifier,
    )
}

@Composable
internal fun ChannelList(vm: AppViewModel, modifier: Modifier) {
    val live = vm.liveList ?: return
    val first = remember { FocusRequester() }
    var group by rememberSaveable { mutableStateOf(live.groups.indexOfFirst { g -> g.second.any { it == live.flat.getOrNull(live.index) } }.coerceAtLeast(0)) }
    val padding = Modifier.padding(start = TvDims.overscanH, top = TvDims.overscanV, bottom = TvDims.overscanV, end = 64.dp)
    val focusTrap = Modifier.focusProperties { onExit = { cancelFocusChange() } }.focusGroup()
    Row(
        modifier
            .fillMaxHeight()
            .background(Brush.horizontalGradient(listOf(Color(0xF5000000), Color(0xE0000000), Color.Transparent)))
            .then(padding)
            .then(focusTrap),
        horizontalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        if (live.groups.size > 1) {
            LazyColumn(
                Modifier.width(152.dp).focusRestorer(),
                verticalArrangement = Arrangement.spacedBy(6.dp),
                contentPadding = PaddingValues(horizontal = 8.dp, vertical = 8.dp),
            ) {
                itemsIndexed(live.groups, key = { i, g -> "${g.first}:$i" }) { i, g ->
                    PillButton(g.first.ifEmpty { "全部" }, { group = i }, Modifier.fillMaxWidth(), selected = i == group, onFocus = { if (it) group = i })
                }
            }
        }
        val offset = remember(live.groups, group) { live.groups.take(group).sumOf { it.second.size } }
        val channels = live.groups.getOrNull(group)?.second.orEmpty()
        // Opens at the channel playing, which takes focus: one scrolled out of view could not (#222).
        val list = rememberLazyListState(initialFirstVisibleItemIndex = (live.index - offset).coerceIn(0, (channels.size - 1).coerceAtLeast(0)))
        LazyColumn(
            Modifier.width(256.dp).focusRestorer(),
            state = list,
            verticalArrangement = Arrangement.spacedBy(6.dp),
            contentPadding = PaddingValues(horizontal = 8.dp, vertical = 8.dp),
        ) {
            itemsIndexed(channels, key = { i, ch -> "${offset + i}:${ch.id.ifEmpty { ch.title }}" }) { i, ch ->
                val flat = offset + i
                PillButton(
                    "${flat + 1}  ${ch.title}",
                    { vm.playLiveChannel(flat); vm.intent(UiIntent.PickedFromList) },
                    Modifier.fillMaxWidth().let { if (flat == live.index) it.focusRequester(first) else it },
                    selected = flat == live.index,
                )
            }
        }
    }
    LaunchedEffect(Unit) {
        withFrameNanos { }
        first.requestFocusSafely()
    }
}
