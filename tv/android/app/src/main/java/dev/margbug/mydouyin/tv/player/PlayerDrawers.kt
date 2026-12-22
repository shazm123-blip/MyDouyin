package dev.margbug.mydouyin.tv.player

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.focusGroup
import androidx.compose.foundation.focusable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.itemsIndexed
import androidx.compose.foundation.lazy.grid.rememberLazyGridState
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusDirection
import androidx.compose.ui.focus.FocusManager
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.focusRestorer
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.key
import androidx.compose.ui.input.key.onKeyEvent
import androidx.compose.ui.input.key.type
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import dev.margbug.mydouyin.tv.core.Comment
import dev.margbug.mydouyin.tv.core.CommentReply
import dev.margbug.mydouyin.tv.core.Episode
import dev.margbug.mydouyin.tv.core.InteractAction
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.VideoScaleMode
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.KeyPhase
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.remote.UiIntent
import dev.margbug.mydouyin.tv.ui.AppViewModel
import dev.margbug.mydouyin.tv.ui.Cover
import dev.margbug.mydouyin.tv.ui.FullscreenImageOverlay
import dev.margbug.mydouyin.tv.ui.Load
import dev.margbug.mydouyin.tv.ui.LocalCoverUrl
import dev.margbug.mydouyin.tv.ui.LocalEnterPip
import dev.margbug.mydouyin.tv.ui.PillButton
import dev.margbug.mydouyin.tv.ui.ReplyThread
import dev.margbug.mydouyin.tv.ui.ShortDrawerTab
import dev.margbug.mydouyin.tv.ui.SleepTimerPreset
import dev.margbug.mydouyin.tv.ui.TvSurface
import dev.margbug.mydouyin.tv.ui.WATCHED_LABEL
import dev.margbug.mydouyin.tv.ui.cardMeta
import dev.margbug.mydouyin.tv.ui.commentSessionKey
import dev.margbug.mydouyin.tv.ui.formatTime
import dev.margbug.mydouyin.tv.ui.replyThreadKey
import dev.margbug.mydouyin.tv.ui.requestFocusSafely
import dev.margbug.mydouyin.tv.ui.retryFocus
import dev.margbug.mydouyin.tv.ui.sleepTimerButtonLabel
import dev.margbug.mydouyin.tv.ui.stableSlot
import dev.margbug.mydouyin.tv.ui.valueOrNull
import dev.margbug.mydouyin.tv.ui.theme.LocalAccent
import dev.margbug.mydouyin.tv.ui.theme.TvColors
import dev.margbug.mydouyin.tv.ui.theme.TvDims
import java.util.Locale
import kotlinx.coroutines.flow.distinctUntilChanged

internal enum class DrawerTab(val label: String) {
    EPISODES("选集"), SEASONS("选季"), COLLECTION("合集"), ROUTES("线路"), CHAPTERS("章节"), QUALITY("画质"), AUDIO_QUALITY("音质"), AUDIO_TRACK("音轨"), SPEED("倍速"), SUBTITLES("字幕"), DANMAKU("弹幕"), SKIP("片头片尾"), COMMENTS("评论"), INTERACT("互动"), SLEEP("定时");

    fun labelFor(source: Mode): String = when {
        source != Mode.HONGGUO && this == SEASONS -> "系列 / 推荐"
        else -> label
    }
}

internal const val DRAWER_EPISODE_GROUP_SIZE = 30

internal fun canShowLongComments(session: PlaySession): Boolean =
    (session.source == Mode.BILI || session.source == Mode.HONGGUO) && !session.isLive

internal fun hasSeasonsTab(session: PlaySession, related: Load<List<MediaCard>>?): Boolean {
    if (session.isLive) return false
    if (session.source == Mode.HONGGUO) return true
    return (related as? Load.Ready)?.value?.isNotEmpty() == true
}

internal fun seasonCountForBadge(session: PlaySession, related: Load<List<MediaCard>>?): Int {
    val items = (related as? Load.Ready)?.value.orEmpty()
    return if (session.source == Mode.HONGGUO) items.count { it.isHongguoSameWork } else items.size
}

internal fun commentTabLabel(commentCount: Long): String =
    if (commentCount > 0) "评论 $commentCount" else "评论"

internal fun shouldLoadMoreComments(
    lastVisibleIndex: Int,
    itemCount: Int,
    hasMore: Boolean,
    loadingMore: Boolean,
): Boolean = hasMore && !loadingMore && itemCount > 0 && lastVisibleIndex >= itemCount - 3

private const val BILI_SEASON_ROUTE = "season"

/** A Bili video in a 合集 the core listed: 合集 gets a tab of its own rather than a place behind 线路 (#699). */
internal fun hasBiliCollectionTab(s: PlaySession): Boolean =
    s.source == Mode.BILI && s.routes.size == 2 &&
        s.routes.any { it.id == BILI_SEASON_ROUTE && (it.active || it.episodes.isNotEmpty()) }

/** The list behind 选集 or 合集: [current] is the playing position (-1 for none), [routeId] set when it is not the playing route. */
internal data class DrawerEpisodes(val episodes: List<Episode>, val current: Int, val routeId: String? = null)

/** With a Bili 合集, 选集 always lists the 分P and 合集 the collection, whichever of the two plays. */
internal fun drawerEpisodes(s: PlaySession, tab: DrawerTab): DrawerEpisodes {
    val playing = DrawerEpisodes(s.episodes, currentEpisodeListIndex(s.episodes, s.currentEpisodeIndex))
    if (!hasBiliCollectionTab(s)) return playing
    val collection = tab == DrawerTab.COLLECTION
    val route = s.routes.first { (it.id == BILI_SEASON_ROUTE) == collection }
    if (route.active) return playing
    val now = s.episodes.firstOrNull { it.index == s.currentEpisodeIndex }
    // The 合集 knows the playing video by BVID, the 分P list the playing part by CID.
    val current = route.episodes.indexOfFirst { if (collection) it.id == s.id else it.ref != 0L && it.ref == now?.ref }
    return DrawerEpisodes(route.episodes, current, route.id)
}

internal fun drawerTabs(s: PlaySession, hasSeasons: Boolean = s.source == Mode.HONGGUO) = buildList {
    if (hasBiliCollectionTab(s)) {
        if (drawerEpisodes(s, DrawerTab.EPISODES).episodes.size > 1) add(DrawerTab.EPISODES)
        add(DrawerTab.COLLECTION)
    } else {
        if (s.episodes.size > 1) add(DrawerTab.EPISODES)
        if (hasSeasons) add(DrawerTab.SEASONS)
        if (s.routes.size > 1) add(DrawerTab.ROUTES)
    }
    if (!s.isLive && s.chapters.isNotEmpty()) add(DrawerTab.CHAPTERS)
    if (s.qualities.isNotEmpty()) add(DrawerTab.QUALITY)
    if (s.audioQualities.isNotEmpty()) add(DrawerTab.AUDIO_QUALITY)
    if (s.audioTracks.size > 1) add(DrawerTab.AUDIO_TRACK)
    if (!s.isLive) add(DrawerTab.SPEED)
    if (s.subtitles.isNotEmpty()) add(DrawerTab.SUBTITLES)
    if (s.danmaku.supported) add(DrawerTab.DANMAKU)
    if (s.skipIntroSec > 0 || s.skipOutroSec > 0) add(DrawerTab.SKIP)
    if (canShowLongComments(s)) add(DrawerTab.COMMENTS)
    if (s.cover.isNotBlank() || s.actions.canLike || s.actions.canCollect || s.actions.canFollow ||
        canOpenPlayerDetail(s, null)
    ) add(DrawerTab.INTERACT)
    add(DrawerTab.SLEEP)
}

@Composable
internal fun BottomDrawer(vm: AppViewModel, s: PlaySession, modifier: Modifier, initialTab: DrawerTab? = null) {
    val pb = vm.playback
    val hasSeasons = hasSeasonsTab(s, vm.relatedWorks)
    val seasonCount = seasonCountForBadge(s, vm.relatedWorks)
    val tabs = drawerTabs(s, hasSeasons = hasSeasons)
    val requested = remember(s.sessionId) {
        vm.consumeRequestedDrawerTab()?.let { name -> DrawerTab.entries.firstOrNull { it.name == name } }
    }
    var tab by rememberSaveable(s.sessionId) { mutableStateOf(initialTab ?: requested ?: tabs.firstOrNull() ?: DrawerTab.SPEED) }
    val activeTab = tab.takeIf { it in tabs } ?: tabs.firstOrNull() ?: DrawerTab.SPEED
    val first = remember { FocusRequester() }
    val currentEpisodeFocus = remember { FocusRequester() }
    val firstSeasonFocus = remember { FocusRequester() }
    val commentsFocus = remember { FocusRequester() }
    var episodeFocusTick by remember { mutableIntStateOf(0) }
    var seasonFocusTick by remember { mutableIntStateOf(0) }
    var focusChapter by remember { mutableStateOf(false) }
    var commentsFocusTick by remember { mutableIntStateOf(0) }
    var showSeasonRecommends by remember(s.id) { mutableStateOf(false) }
    fun picked() = vm.intent(UiIntent.PickedFromList)
    BackHandler { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
    val padding = Modifier.padding(start = TvDims.overscanH, end = TvDims.overscanH, bottom = TvDims.overscanV, top = 36.dp)
    val focusTrap = Modifier.focusProperties { onExit = { cancelFocusChange() } }.focusGroup()
    Column(
        modifier
            .fillMaxWidth()
            .background(Brush.verticalGradient(listOf(Color.Transparent, Color(0xF2000000), Color.Black)))
            .then(padding)
            .then(focusTrap),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        LazyRow(horizontalArrangement = Arrangement.spacedBy(10.dp), contentPadding = PaddingValues(horizontal = 8.dp, vertical = 6.dp), modifier = Modifier.focusRestorer(first)) {
            items(tabs) { t ->
                val tabModifier = if (t == tabs.first()) Modifier.focusRequester(first) else Modifier
                val onSelect: () -> Unit = {
                    tab = t
                    if (t == DrawerTab.EPISODES || t == DrawerTab.COLLECTION) episodeFocusTick++
                    if (t == DrawerTab.SEASONS) seasonFocusTick++
                    focusChapter = t == DrawerTab.CHAPTERS
                    if (t == DrawerTab.COMMENTS) commentsFocusTick++
                }
                if (t == DrawerTab.SLEEP) {
                    BottomDrawerSleepTabButton(
                        vm = vm,
                        selected = t == activeTab,
                        modifier = tabModifier,
                        onClick = onSelect,
                        onFocus = { if (it) tab = t },
                    )
                } else {
                    val text = when (t) {
                        DrawerTab.SEASONS -> if (seasonCount > 0) "${t.labelFor(s.source)} ($seasonCount)" else t.labelFor(s.source)
                        DrawerTab.COMMENTS -> commentTabLabel(s.actions.commentCount)
                        else -> t.labelFor(s.source)
                    }
                    PillButton(
                        text,
                        onSelect,
                        tabModifier,
                        selected = t == activeTab,
                        onFocus = { if (it) tab = t },
                    )
                }
            }
            if (s.isLive) {
                item(key = "reconnect-live") {
                    PillButton("刷新重连", { vm.reconnectLive(); picked() })
                }
            }
            item(key = "switch-mode") {
                PillButton("切换平台", vm::openModePickerFromContextMenu)
            }
        }
        if (activeTab == DrawerTab.EPISODES || activeTab == DrawerTab.COLLECTION) {
            val list = drawerEpisodes(s, activeTab)
            val currentEpPos = list.current.coerceAtLeast(0)
            val grouped = list.episodes.size > DRAWER_EPISODE_GROUP_SIZE
            if (!grouped) {
                val episodeListState = rememberLazyListState(initialFirstVisibleItemIndex = currentEpPos)
                LaunchedEffect(s.sessionId, activeTab, currentEpPos, episodeFocusTick) {
                    if (list.episodes.isEmpty()) return@LaunchedEffect
                    episodeListState.scrollToItem(currentEpPos)
                    currentEpisodeFocus.retryFocus(afterLayout = true)
                }
                LazyRow(
                    state = episodeListState,
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                    contentPadding = PaddingValues(horizontal = 8.dp, vertical = 6.dp),
                    modifier = Modifier.focusRestorer(currentEpisodeFocus),
                ) {
                    itemsIndexed(list.episodes, key = { i, ep -> "${activeTab.name}:${ep.index}:$i" }) { pos, ep ->
                        PillButton(
                            ep.title.ifEmpty { "第${ep.index + 1}集" },
                            {
                                val route = list.routeId
                                if (route == null) vm.playEpisode(ep.index) else vm.playRouteEpisode(route, ep)
                                picked()
                            },
                            modifier = if (pos == currentEpPos) Modifier.focusRequester(currentEpisodeFocus) else Modifier,
                            selected = pos == list.current,
                            watched = ep.watched,
                        )
                    }
                }
            } else {
                val groupCount = (list.episodes.size + DRAWER_EPISODE_GROUP_SIZE - 1) / DRAWER_EPISODE_GROUP_SIZE
                val initialGroup = (currentEpPos / DRAWER_EPISODE_GROUP_SIZE).coerceIn(0, groupCount - 1)
                var selectedGroup by remember(s.sessionId, activeTab) { mutableIntStateOf(initialGroup) }
                val safeGroup = selectedGroup.coerceIn(0, groupCount - 1)
                val sliceStart = safeGroup * DRAWER_EPISODE_GROUP_SIZE
                val sliceEnd = (sliceStart + DRAWER_EPISODE_GROUP_SIZE).coerceAtMost(list.episodes.size)
                val slice = list.episodes.subList(sliceStart, sliceEnd)
                val targetInSlice = (currentEpPos - sliceStart).takeIf { it in slice.indices } ?: 0
                val groupRowState = rememberLazyListState(initialFirstVisibleItemIndex = safeGroup)
                val gridState = rememberLazyGridState(initialFirstVisibleItemIndex = targetInSlice)
                val activeGroupFocus = remember { FocusRequester() }
                LaunchedEffect(s.sessionId, activeTab, currentEpPos, episodeFocusTick) {
                    selectedGroup = initialGroup
                    groupRowState.scrollToItem(initialGroup)
                    gridState.scrollToItem((currentEpPos - initialGroup * DRAWER_EPISODE_GROUP_SIZE).coerceAtLeast(0))
                    currentEpisodeFocus.retryFocus(afterLayout = true)
                }
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    LazyRow(
                        state = groupRowState,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        contentPadding = PaddingValues(horizontal = 8.dp, vertical = 6.dp),
                        modifier = Modifier.focusRestorer(activeGroupFocus),
                    ) {
                        items(groupCount, key = { g -> "grp:$g" }) { g ->
                            val from = g * DRAWER_EPISODE_GROUP_SIZE + 1
                            val to = ((g + 1) * DRAWER_EPISODE_GROUP_SIZE).coerceAtMost(list.episodes.size)
                            PillButton(
                                "$from-$to",
                                { selectedGroup = g },
                                modifier = if (g == safeGroup) Modifier.focusRequester(activeGroupFocus) else Modifier,
                                selected = g == safeGroup,
                                onFocus = { if (it && selectedGroup != g) selectedGroup = g },
                            )
                        }
                    }
                    LazyVerticalGrid(
                        columns = GridCells.Adaptive(116.dp),
                        state = gridState,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                        contentPadding = PaddingValues(8.dp),
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(max = 176.dp)
                            .focusRestorer(currentEpisodeFocus),
                    ) {
                        itemsIndexed(slice, key = { i, ep -> "${activeTab.name}:$safeGroup:${ep.index}:$i" }) { offset, ep ->
                            val absPos = sliceStart + offset
                            val focusMod = if (offset == targetInSlice) Modifier.focusRequester(currentEpisodeFocus) else Modifier
                            PillButton(
                                ep.title.ifEmpty { "第${ep.index + 1}集" },
                                {
                                    val route = list.routeId
                                    if (route == null) vm.playEpisode(ep.index) else vm.playRouteEpisode(route, ep)
                                    picked()
                                },
                                modifier = focusMod,
                                selected = absPos == list.current,
                                watched = ep.watched,
                                horizontalPadding = 10.dp,
                                marqueeOnFocus = true,
                            )
                        }
                    }
                }
            }
        } else if (activeTab == DrawerTab.SEASONS) {
            LaunchedEffect(s.id) { vm.loadRelatedWorks() }
            LaunchedEffect(s.sessionId, activeTab, vm.relatedWorks is Load.Ready, seasonFocusTick) {
                if (requested == DrawerTab.SEASONS || seasonFocusTick > 0) {
                    firstSeasonFocus.retryFocus(afterLayout = true)
                }
            }
            when (val rel = vm.relatedWorks) {
                null, Load.Loading -> Text("正在加载同系列与分季…", color = TvColors.textDim, modifier = Modifier.padding(4.dp))
                is Load.Failed -> Row(horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text(rel.error.message, color = TvColors.textDim)
                    PillButton("重试", { vm.loadRelatedWorks(force = true) }, Modifier.focusRequester(firstSeasonFocus))
                }
                is Load.Ready -> {
                    val (sameWork, recommends) = if (s.source == Mode.HONGGUO) {
                        rel.value.partition { it.isHongguoSameWork }
                    } else {
                        rel.value to emptyList()
                    }
                    if (sameWork.isEmpty() && recommends.isEmpty()) {
                        Text("当前剧集暂无其他季或关联版本", color = TvColors.textDim, modifier = Modifier.padding(4.dp))
                    } else {
                        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            if (s.source == Mode.HONGGUO && sameWork.isEmpty()) {
                                Text("当前剧暂无其他季或同原著版本", style = MaterialTheme.typography.bodySmall, color = TvColors.textDim)
                            }
                            LazyRow(
                                horizontalArrangement = Arrangement.spacedBy(12.dp),
                                contentPadding = PaddingValues(8.dp),
                                modifier = Modifier.focusRestorer(firstSeasonFocus),
                            ) {
                                itemsIndexed(sameWork, key = { i, it -> "season:${it.source.id}:${it.id}:$i" }) { i, card ->
                                    SeasonWorkCard(
                                        card = card,
                                        modifier = if (i == 0) Modifier.focusRequester(firstSeasonFocus) else Modifier,
                                    ) { vm.playRelatedCard(card) }
                                }
                                if (recommends.isNotEmpty()) {
                                    item(key = "season-rec-toggle") {
                                        PillButton(
                                            text = if (showSeasonRecommends) "收起同类推荐" else "同类猜你喜欢 (${recommends.size})",
                                            onClick = { showSeasonRecommends = !showSeasonRecommends },
                                            modifier = if (sameWork.isEmpty()) Modifier.focusRequester(firstSeasonFocus) else Modifier,
                                            selected = showSeasonRecommends,
                                        )
                                    }
                                    if (showSeasonRecommends) {
                                        itemsIndexed(recommends.take(12), key = { i, it -> "srec:${it.source.id}:${it.id}:$i" }) { _, card ->
                                            SeasonWorkCard(card = card, modifier = Modifier) { vm.playRelatedCard(card) }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        } else if (activeTab == DrawerTab.CHAPTERS) {
            DrawerChaptersList(
                s = s,
                pb = pb,
                focusChapter = focusChapter,
                onFocused = { focusChapter = false },
                picked = ::picked,
            )
        } else if (activeTab == DrawerTab.COMMENTS) {
            CommentsListContent(
                vm = vm,
                session = s,
                modifier = Modifier
                    .fillMaxWidth()
                    .fillMaxHeight(0.46f),
                firstFocus = commentsFocus,
                focusFirstTick = commentsFocusTick,
            )
        } else {
            val enterPip = LocalEnterPip.current
            LazyRow(horizontalArrangement = Arrangement.spacedBy(10.dp), contentPadding = PaddingValues(horizontal = 8.dp, vertical = 6.dp), modifier = Modifier.focusRestorer()) {
                when (activeTab) {
                    DrawerTab.EPISODES, DrawerTab.SEASONS, DrawerTab.COLLECTION, DrawerTab.CHAPTERS, DrawerTab.COMMENTS -> Unit
                    DrawerTab.ROUTES -> itemsIndexed(s.routes, key = { i, r -> "${r.id}:$i" }) { _, r -> PillButton(r.name, { vm.switchRoute(r.id); picked() }, selected = r.active) }
                    DrawerTab.QUALITY -> itemsIndexed(s.qualities, key = { i, q -> "${q.id}:$i" }) { _, q -> PillButton(q.label, { vm.switchQuality(q.id); picked() }, selected = q.active) }
                    DrawerTab.AUDIO_QUALITY -> itemsIndexed(s.audioQualities, key = { i, q -> "${q.id}:$i" }) { _, q -> PillButton(q.label, { if (!q.active) vm.switchAudioQuality(q.id); picked() }, selected = q.active) }
                    DrawerTab.AUDIO_TRACK -> {
                        item {
                            val on = vm.cinemaPrefs.earcPassthrough
                            PillButton(
                                text = if (on) "eARC 源码透传：开" else "eARC 源码透传：关",
                                onClick = { vm.updateCinemaPrefs { it.copy(earcPassthrough = !it.earcPassthrough) } },
                                selected = on,
                            )
                        }
                        itemsIndexed(s.audioTracks, key = { i, t -> "${t.id}:$i" }) { _, t ->
                            PillButton(t.label, { if (!t.active) vm.switchAudioTrack(t.id); picked() }, selected = t.active)
                        }
                    }
                    DrawerTab.SPEED -> items(PlaybackController.SPEEDS) { sp ->
                        PillButton(speedText(sp), { pb.setPlaybackSpeed(sp); picked() }, selected = pb.speed == sp)
                    }
                    DrawerTab.SUBTITLES -> {
                        item {
                            PillButton(
                                "关闭",
                                {
                                    vm.updateSettings {
                                        if (s.source == Mode.BILI) it.copy(biliSubtitlesEnabled = false)
                                        else it.copy(subtitlesEnabled = false)
                                    }
                                    pb.selectSubtitle(null)
                                },
                                selected = pb.subtitleId == null,
                            )
                        }
                        itemsIndexed(s.subtitles, key = { i, t -> "${t.id}:$i" }) { _, t ->
                            PillButton(
                                t.label,
                                {
                                    vm.updateSettings {
                                        if (s.source == Mode.BILI) it.copy(biliSubtitlesEnabled = true)
                                        else it.copy(subtitlesEnabled = true)
                                    }
                                    pb.selectSubtitle(t)
                                },
                                selected = pb.subtitleId == t.id,
                            )
                        }
                        item { PillButton(if (vm.settings.subtitlesBilingual) "双语：开" else "双语：关", { vm.updateSettings { it.copy(subtitlesBilingual = !it.subtitlesBilingual) } }) }
                        item { PillButton("字幕 -0.5s", { pb.adjustSubtitleOffset(-500L) }) }
                        item {
                            val sec = pb.subtitleOffsetMs / 1000.0
                            PillButton(
                                if (pb.subtitleOffsetMs == 0L) "时间轴 0.0s" else String.format(Locale.US, "偏移 %+.1fs（重置）", sec),
                                pb::resetSubtitleOffset,
                                selected = pb.subtitleOffsetMs != 0L,
                            )
                        }
                        item { PillButton("字幕 +0.5s", { pb.adjustSubtitleOffset(500L) }) }
                    }
                    DrawerTab.DANMAKU -> {
                        item { PillButton(if (vm.settings.danmakuEnabled) "弹幕：开" else "弹幕：关", { vm.updateSettings { it.copy(danmakuEnabled = !it.danmakuEnabled) } }, selected = vm.settings.danmakuEnabled) }
                        items(listOf(0.3f to "稀疏", 0.6f to "适中", 1f to "密集")) { (d, label) ->
                            PillButton(label, { vm.updateSettings { it.copy(danmakuDensity = d) }; pb.danmaku.density = d }, selected = vm.settings.danmakuDensity == d)
                        }
                        items(listOf(0.25f, 0.35f, 0.5f, 1f)) { a ->
                            PillButton("区域 ${(a * 100).toInt()}%", { vm.updateSettings { it.copy(danmakuArea = a) } }, selected = vm.settings.danmakuArea == a)
                        }
                        items(DANMAKU_LINES) { n ->
                            PillButton("行数 ${danmakuLinesLabel(n)}", { vm.updateSettings { it.copy(danmakuLines = n) } }, selected = vm.settings.danmakuLines == n)
                        }
                    }
                    DrawerTab.SKIP -> item {
                        PillButton(
                            "跳过片头 ${s.skipIntroSec}s / 片尾 ${s.skipOutroSec}s：" + if (vm.settings.skipIntroOutro) "开" else "关",
                            { vm.updateSettings { it.copy(skipIntroOutro = !it.skipIntroOutro) } },
                            selected = vm.settings.skipIntroOutro,
                        )
                    }
                    DrawerTab.INTERACT -> {
                        if (s.actions.canLike) {
                            val likeText = when {
                                s.actions.liked -> "取消点赞"
                                s.actions.likeCount > 0 -> "点赞 ${s.actions.likeCount}"
                                else -> "点赞"
                            }
                            item { PillButton(likeText, { vm.interact(InteractAction.LIKE) }, selected = s.actions.liked, leading = "♥") }
                        }
                        if (s.source == Mode.BILI) {
                            item { PillButton("投币", { vm.interact(InteractAction.COIN) }) }
                            item { PillButton("一键三连", { vm.interact(InteractAction.TRIPLE) }) }
                        }
                        if (s.actions.canCollect) {
                            val collectLabel = if (s.actions.collected) "已收藏" else "收藏"
                            item { PillButton(collectLabel, { vm.interact(InteractAction.COLLECT) }, selected = s.actions.collected, leading = "★") }
                        }
                        if (s.actions.canFollow) {
                            val followLabel = listOf(if (s.actions.followed) "已关注" else "关注", s.author).filter { it.isNotEmpty() }.joinToString(" ")
                            item { PillButton(followLabel, { vm.interact(InteractAction.FOLLOW) }, selected = s.actions.followed) }
                        }
                        if (enterPip != null) {
                            item {
                                PillButton("画中画小窗", {
                                    picked()
                                    enterPip()
                                })
                            }
                        }
                        item {
                            val on = vm.cinemaPrefs.earcPassthrough
                            PillButton(
                                if (on) "eARC 直通：开（${pb.audioBadge.label}）" else "eARC 直通：关",
                                { vm.updateCinemaPrefs { it.copy(earcPassthrough = !it.earcPassthrough) } },
                                selected = on,
                            )
                        }
                        if (canOpenPlayerDetail(s, vm.playbackQueue?.current ?: vm.playOrigin)) {
                            item { PillButton("查看剧集详情", { vm.openCurrentPlayerDetail() }) }
                        }
                    }
                    DrawerTab.SLEEP -> items(SleepTimerPreset.entries) { preset ->
                        val activeSleepPreset by remember(vm) {
                            derivedStateOf { vm.sleepTimer.state.activePreset }
                        }
                        PillButton(
                            preset.label,
                            { vm.selectSleepTimer(preset); picked() },
                            selected = activeSleepPreset == preset,
                        )
                    }
                }
            }
        }
    }
    LaunchedEffect(Unit) {
        val autoFocusedInside = ((activeTab == DrawerTab.EPISODES || activeTab == DrawerTab.COLLECTION) && drawerEpisodes(s, activeTab).episodes.isNotEmpty()) ||
            (activeTab == DrawerTab.SEASONS && requested == DrawerTab.SEASONS)
        if (!autoFocusedInside) {
            withFrameNanos { }
            first.requestFocusSafely()
        }
    }
}

/** Leaf scope for 1 Hz sleep timer countdown inside BottomDrawer's tab strip. */
@Composable
private fun BottomDrawerSleepTabButton(
    vm: AppViewModel,
    selected: Boolean,
    modifier: Modifier = Modifier,
    onClick: () -> Unit,
    onFocus: (Boolean) -> Unit,
) {
    PillButton(
        text = sleepTimerButtonLabel(vm.sleepTimer.state),
        onClick = onClick,
        modifier = modifier,
        selected = selected,
        onFocus = onFocus,
    )
}

@Composable
private fun DrawerChaptersList(
    s: PlaySession,
    pb: PlaybackController,
    focusChapter: Boolean,
    onFocused: () -> Unit,
    picked: () -> Unit,
) {
    val progressState = rememberPlaybackProgressState(pb, s.sessionId)
    val active by remember(s.chapters, progressState) {
        derivedStateOf { s.chapters.activeChapterIndex(progressState.value.positionMs) }
    }
    val target = active.coerceAtLeast(0)
    val list = rememberLazyListState(initialFirstVisibleItemIndex = target)
    val focus = remember { FocusRequester() }
    if (focusChapter) LaunchedEffect(target) {
        list.scrollToItem(target)
        withFrameNanos { }
        focus.requestFocusSafely()
        onFocused()
    }
    LazyColumn(
        state = list,
        modifier = Modifier.fillMaxWidth().fillMaxHeight(0.42f),
        verticalArrangement = Arrangement.spacedBy(8.dp),
        contentPadding = PaddingValues(8.dp),
    ) {
        itemsIndexed(s.chapters) { i, chapter ->
            val focusTarget = if (i == target) Modifier.focusRequester(focus) else Modifier
            PillButton(
                "${formatTime(chapter.startSec.toLong())}  ${chapter.title}",
                { pb.seekTo(chapter.startSec * 1000L); picked() },
                modifier = focusTarget.fillMaxWidth().semantics { selected = i == active },
                selected = i == active,
            )
        }
    }
}

@Composable
private fun SeasonWorkCard(card: MediaCard, modifier: Modifier, onClick: () -> Unit) {
    PosterWorkRowCard(
        card = card,
        modifier = modifier.width(236.dp),
        shape = RoundedCornerShape(12.dp),
        titleText = card.title.ifBlank { card.id },
        titleStyle = MaterialTheme.typography.bodyMedium,
        subText = when {
            card.totalEpisodes > 0 -> "共 ${card.totalEpisodes} 集"
            card.subtitle.isNotEmpty() -> card.subtitle
            else -> ""
        },
        subStyle = MaterialTheme.typography.labelSmall,
        scoreColor = TvColors.textDim,
        badgeAlpha = 0.32f,
        onClick = onClick,
    )
}

@Composable
private fun PosterWorkRowCard(
    card: MediaCard,
    modifier: Modifier,
    shape: RoundedCornerShape,
    titleText: String,
    titleStyle: TextStyle,
    subText: String,
    subStyle: TextStyle,
    scoreColor: Color,
    badgeAlpha: Float,
    onClick: () -> Unit,
) {
    val accent = LocalAccent.current
    var focused by remember { mutableStateOf(false) }
    TvSurface(
        onClick = onClick,
        onFocus = { focused = it },
        modifier = modifier,
        shape = shape,
    ) {
        Row(
            Modifier.fillMaxWidth().padding(8.dp),
            horizontalArrangement = Arrangement.spacedBy(10.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Cover(
                LocalCoverUrl.current(card),
                Modifier.size(width = 48.dp, height = 64.dp).clip(RoundedCornerShape(6.dp)),
                maxDecodeWidthPx = 160,
                maxDecodeHeightPx = 214,
            )
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                if (card.badge.isNotEmpty() || card.score.isNotEmpty()) {
                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                        if (card.badge.isNotEmpty()) {
                            Text(
                                card.badge,
                                style = MaterialTheme.typography.labelSmall,
                                color = if (focused) TvColors.focusText else Color.White,
                                maxLines = 1,
                                softWrap = false,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier
                                    .weight(1f, fill = false)
                                    .background(
                                        if (focused) TvColors.focusText.copy(alpha = 0.14f) else accent.copy(alpha = badgeAlpha),
                                        RoundedCornerShape(4.dp),
                                    )
                                    .padding(horizontal = 6.dp, vertical = 2.dp),
                            )
                        }
                        if (card.score.isNotEmpty()) {
                            Text(
                                card.score,
                                style = MaterialTheme.typography.labelSmall,
                                color = if (focused) TvColors.focusText.copy(alpha = 0.78f) else scoreColor,
                                maxLines = 1,
                                softWrap = false,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
                Text(
                    titleText,
                    style = titleStyle,
                    color = if (focused) TvColors.focusText else TvColors.text,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                if (subText.isNotEmpty()) {
                    Text(
                        subText,
                        style = subStyle,
                        color = if (focused) TvColors.focusText.copy(alpha = 0.78f) else TvColors.textDim,
                        maxLines = 1,
                        softWrap = false,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
    }
}

internal fun shortDrawerTabs(session: PlaySession, hasCues: Boolean, hasRelated: Boolean): List<ShortDrawerTab> = when {
    session.source == Mode.HONGGUO -> buildList {
        if (session.episodes.size > 1) add(ShortDrawerTab.EPISODES)
        add(ShortDrawerTab.RELATED)
        add(ShortDrawerTab.COMMENTS)
    }
    hasRelated -> buildList {
        if (session.episodes.size > 1) add(ShortDrawerTab.EPISODES) else add(ShortDrawerTab.COMMENTS)
        add(ShortDrawerTab.RELATED)
    }
    else -> emptyList()
}

internal fun Modifier.leftEdgeClosesDrawer(
    focusManager: FocusManager,
    vm: AppViewModel,
): Modifier = onKeyEvent { e ->
    if (e.key != Key.DirectionLeft || e.type != KeyEventType.KeyDown) return@onKeyEvent false
    if (!focusManager.moveFocus(FocusDirection.Left) && e.nativeKeyEvent.repeatCount == 0) {
        vm.intent(UiIntent.LeftDrawerEdge)
    }
    true
}

@Composable
internal fun SideDrawer(
    vm: AppViewModel,
    s: PlaySession,
    interactive: Boolean = true,
    handleLeftEdge: Boolean = true,
) {
    val first = remember { FocusRequester() }
    val panel = remember { FocusRequester() }
    val listModifier = Modifier.focusRestorer(first)
    val focusManager = LocalFocusManager.current
    var drawerHasFocus by remember { mutableStateOf(false) }
    var panelFocused by remember { mutableStateOf(false) }
    val rawRelated = vm.relatedWorks?.valueOrNull.orEmpty()
    val relatedCount = if (s.source == Mode.HONGGUO) rawRelated.count { it.isHongguoSameWork } else rawRelated.size
    var showRecommends by remember(s.id) { mutableStateOf(false) }
    val tabs = remember(s.source, s.episodes.size, vm.playback.cues != null, relatedCount > 0) {
        shortDrawerTabs(s, vm.playback.cues != null, s.source == Mode.HONGGUO || relatedCount > 0)
    }
    val activeTab = if (tabs.isNotEmpty()) {
        vm.shortDrawerTab.takeIf { it in tabs } ?: tabs.first()
    } else {
        null
    }
    // ← walks left through the episode grid or tab row; only with nothing left of the focus does it close the drawer (#222).
    // A held ← stops at the edge instead of closing.
    // While comments or related works load, fail or are empty there is nothing to focus: the panel takes focus itself, else every
    // key but Back went nowhere (#267).
    val leftEdgeCloses = if (interactive) {
        (if (handleLeftEdge) Modifier.leftEdgeClosesDrawer(focusManager, vm) else Modifier)
            .onFocusChanged {
                drawerHasFocus = it.hasFocus
                panelFocused = it.isFocused
            }.focusRequester(panel).focusable()
    } else {
        Modifier.focusProperties { canFocus = false }
    }
    Column(Modifier.fillMaxSize().background(Color(0xE6101014), RoundedCornerShape(16.dp)).padding(16.dp).then(leftEdgeCloses)) {
        if (tabs.size > 1) {
            LazyRow(
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                contentPadding = PaddingValues(start = 6.dp, end = 6.dp, top = 6.dp, bottom = 12.dp),
                modifier = Modifier.focusRestorer(),
            ) {
                items(tabs) { tab ->
                    val label = when {
                        tab == ShortDrawerTab.RELATED && relatedCount > 0 -> "${tab.label} ($relatedCount)"
                        else -> tab.label
                    }
                    PillButton(
                        label,
                        { vm.selectShortDrawerTab(tab) },
                        selected = tab == activeTab,
                        onFocus = { if (it && tab != activeTab) vm.selectShortDrawerTab(tab) },
                    )
                }
            }
        }
        when {
            activeTab == ShortDrawerTab.RELATED -> {
                LaunchedEffect(s.id) { vm.loadRelatedWorks() }
                if (tabs.size <= 1) {
                    Text("相关作品", style = MaterialTheme.typography.titleMedium, color = TvColors.text, modifier = Modifier.padding(bottom = 10.dp))
                }
                when (val rel = vm.relatedWorks) {
                    null, Load.Loading -> Text("加载相关作品…", color = TvColors.textDim)
                    is Load.Failed -> Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        Text(rel.error.message, color = TvColors.textDim)
                        PillButton("重试", { vm.loadRelatedWorks(force = true) }, Modifier.focusRequester(first))
                    }
                    is Load.Ready -> {
                        val (sameWork, recommends) = if (s.source == Mode.HONGGUO) {
                            rel.value.partition { it.isHongguoSameWork }
                        } else {
                            rel.value to emptyList()
                        }
                        if (sameWork.isEmpty() && recommends.isEmpty()) {
                            Text("暂无相关作品", color = TvColors.textDim)
                        } else {
                            LazyColumn(
                                listModifier,
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                                contentPadding = PaddingValues(6.dp),
                            ) {
                                if (s.source == Mode.HONGGUO) {
                                    if (sameWork.isEmpty()) {
                                        item(key = "hg-same-empty") {
                                            Text(
                                                "当前剧暂无其他季或同原著版本",
                                                style = MaterialTheme.typography.bodySmall,
                                                color = TvColors.textDim,
                                                modifier = Modifier.padding(bottom = 4.dp),
                                            )
                                        }
                                    } else {
                                        item(key = "hg-same-hdr") {
                                            Text(
                                                "同系列与同原著版本 · ${sameWork.size}",
                                                style = MaterialTheme.typography.labelMedium,
                                                color = TvColors.textDim,
                                            )
                                        }
                                    }
                                }
                                itemsIndexed(sameWork, key = { i, it -> "same:${it.source.id}:${it.id}:$i" }) { i, card ->
                                    RelatedWorkRow(
                                        card,
                                        if (i == 0) Modifier.focusRequester(first) else Modifier,
                                    ) { vm.playRelatedCard(card) }
                                }
                                if (recommends.isNotEmpty()) {
                                    item(key = "hg-rec-toggle") {
                                        PillButton(
                                            text = if (showRecommends) "收起同类猜你喜欢" else "查看同类猜你喜欢 (${recommends.size})",
                                            onClick = { showRecommends = !showRecommends },
                                            modifier = if (sameWork.isEmpty()) Modifier.focusRequester(first) else Modifier,
                                            selected = showRecommends,
                                        )
                                    }
                                    if (showRecommends) {
                                        itemsIndexed(recommends.take(15), key = { i, it -> "rec:${it.source.id}:${it.id}:$i" }) { _, card ->
                                            RelatedWorkRow(card, Modifier) { vm.playRelatedCard(card) }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
            activeTab == ShortDrawerTab.EPISODES || (activeTab == null && s.episodes.size > 1) -> {
                Text("选集 · 共 ${s.episodes.size} 集", style = MaterialTheme.typography.titleMedium, color = TvColors.text, modifier = Modifier.padding(bottom = 10.dp))
                // The grid opens at the episode playing and focuses it: a cell scrolled out of view has no
                // node to focus, which left the remote nowhere to go (#222).
                val focused = s.episodes.firstOrNull { it.index == s.currentEpisodeIndex } ?: s.episodes.first()
                val grid = rememberLazyGridState(initialFirstVisibleItemIndex = s.episodes.indexOf(focused))
                // The panel is 250–330dp wide depending on the video's shape: let the cell count follow.
                LazyVerticalGrid(
                    GridCells.Adaptive(52.dp),
                    state = grid,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                    contentPadding = PaddingValues(8.dp),
                    modifier = listModifier,
                ) {
                    itemsIndexed(s.episodes, key = { i, ep -> "${ep.index}:$i" }) { _, ep ->
                        EpisodeCell(
                            ep.index + 1,
                            ep.index == s.currentEpisodeIndex,
                            ep.watched,
                            if (ep == focused) Modifier.focusRequester(first) else Modifier,
                        ) { vm.playEpisode(ep.index); vm.intent(UiIntent.PickedFromList) }
                    }
                }
            }
            else -> {
                Text(commentTabLabel(s.actions.commentCount), style = MaterialTheme.typography.titleMedium, color = TvColors.text, modifier = Modifier.padding(bottom = 10.dp))
                CommentsListContent(
                    vm = vm,
                    session = s,
                    modifier = Modifier.weight(1f).fillMaxWidth(),
                    firstFocus = first,
                )
            }
        }
    }
    if (interactive) LaunchedEffect(s.sessionId, interactive, vm.comments?.load is Load.Ready, vm.relatedWorks is Load.Ready) {
        if (!drawerHasFocus || panelFocused) {
            withFrameNanos { }
            if (!runCatching { first.requestFocus(FocusDirection.Enter) }.getOrDefault(false)) {
                panel.requestFocusSafely()
            }
        }
    }
}

@Composable
private fun RelatedWorkRow(card: MediaCard, modifier: Modifier, onClick: () -> Unit) {
    PosterWorkRowCard(
        card = card,
        modifier = modifier.fillMaxWidth(),
        shape = RoundedCornerShape(10.dp),
        titleText = card.title,
        titleStyle = MaterialTheme.typography.labelLarge,
        subText = cardMeta(card),
        subStyle = MaterialTheme.typography.bodySmall,
        scoreColor = Color(0xFFFFC53D),
        badgeAlpha = 0.28f,
        onClick = onClick,
    )
}

@Composable
private fun EpisodeCell(number: Int, current: Boolean, watched: Boolean, modifier: Modifier, onClick: () -> Unit) {
    val accent = LocalAccent.current
    var focused by remember { mutableStateOf(false) }
    TvSurface(
        onClick = onClick,
        onFocus = { focused = it },
        modifier = (if (watched) modifier.semantics { stateDescription = WATCHED_LABEL } else modifier).height(44.dp),
        shape = RoundedCornerShape(10.dp),
        container = when {
            current -> accent.copy(alpha = 0.3f)
            watched -> accent.copy(alpha = 0.12f)
            else -> TvColors.surfaceHigh
        },
    ) {
        Text(
            "$number",
            style = MaterialTheme.typography.labelLarge,
            color = when {
                focused -> TvColors.focusText
                watched && !current -> accent
                else -> TvColors.text
            },
            maxLines = 1,
            softWrap = false,
            modifier = Modifier.align(Alignment.Center),
        )
    }
}

@Composable
private fun CommentsListContent(
    vm: AppViewModel,
    session: PlaySession,
    modifier: Modifier = Modifier,
    firstFocus: FocusRequester? = null,
    focusFirstTick: Int = 0,
) {
    val sessionKey = commentSessionKey(session)
    LaunchedEffect(sessionKey) { vm.loadComments() }
    val state = vm.comments?.takeIf { it.sessionKey == sessionKey }
    val hasFocusableChild = when (val load = state?.load) {
        is Load.Ready -> load.value.items.isNotEmpty()
        is Load.Failed -> true
        else -> false
    }
    if (firstFocus != null && focusFirstTick > 0 && hasFocusableChild) {
        LaunchedEffect(focusFirstTick, hasFocusableChild) {
            firstFocus.retryFocus(afterLayout = true)
        }
    }
    Column(modifier) {
        when (val load = state?.load) {
            null, Load.Loading -> Text("加载评论…", color = TvColors.textDim)
            is Load.Failed -> Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Text(load.error.message, color = TvColors.textDim)
                PillButton(
                    "重试",
                    { vm.loadComments(force = true) },
                    if (firstFocus != null) Modifier.focusRequester(firstFocus) else Modifier,
                )
            }
            is Load.Ready -> {
                val page = load.value
                if (page.items.isEmpty()) {
                    Text("还没有评论", color = TvColors.textDim)
                } else {
                    val listState = rememberLazyListState()
                    val threads = vm.replyThreads.takeIf { it.sessionKey == sessionKey }?.threads.orEmpty()
                    LaunchedEffect(listState, sessionKey, page.items.size, page.hasMore, page.nextCursor, state.loadingMore) {
                        if (!page.hasMore || state.loadingMore) return@LaunchedEffect
                        snapshotFlow {
                            val lastVisible = listState.layoutInfo.visibleItemsInfo.lastOrNull()?.index ?: -1
                            shouldLoadMoreComments(lastVisible, page.items.size, page.hasMore, state.loadingMore)
                        }.distinctUntilChanged().collect { shouldLoad ->
                            if (shouldLoad) vm.loadMoreComments()
                        }
                    }
                    val listMod = if (firstFocus != null) {
                        Modifier.fillMaxSize().focusRestorer(firstFocus)
                    } else {
                        Modifier.fillMaxSize()
                    }
                    LazyColumn(
                        state = listState,
                        modifier = listMod,
                        contentPadding = PaddingValues(horizontal = 6.dp, vertical = 6.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        itemsIndexed(page.items, key = { i, it -> replyThreadKey(page.items.stableSlot(i), it) }) { i, comment ->
                            val slot = page.items.stableSlot(i)
                            CommentRow(
                                c = comment,
                                modifier = if (i == 0 && firstFocus != null) Modifier.focusRequester(firstFocus) else Modifier,
                                thread = threads[replyThreadKey(slot, comment)],
                                onToggleReplies = { vm.toggleCommentReplies(slot, comment) },
                                onFocus = { focused ->
                                    if (focused && shouldLoadMoreComments(i, page.items.size, page.hasMore, state.loadingMore)) {
                                        vm.loadMoreComments()
                                    }
                                },
                            )
                        }
                        when {
                            state.loadingMore -> item(key = "comments-loading-more") {
                                Text(
                                    "正在加载更多评论…",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = TvColors.textDim,
                                    modifier = Modifier.padding(vertical = 6.dp),
                                )
                            }
                            state.loadMoreError != null -> item(key = "comments-load-more-error") {
                                Row(
                                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    modifier = Modifier.padding(vertical = 4.dp),
                                ) {
                                    Text(state.loadMoreError, style = MaterialTheme.typography.bodySmall, color = TvColors.textDim)
                                    PillButton("重试", { vm.loadMoreComments() })
                                }
                            }
                            !page.hasMore -> item(key = "comments-end") {
                                Text(
                                    "没有更多评论了",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = TvColors.textFaint,
                                    modifier = Modifier.padding(vertical = 6.dp),
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}

/** Fetched replies replace the inline previews once a page is in; previews stay up while it loads or fails. */
private fun shownReplies(comment: Comment, thread: ReplyThread?): List<CommentReply> =
    thread?.page?.items?.takeIf { it.isNotEmpty() }?.map {
        CommentReply(it.author, it.text, it.images, it.id, it.avatar, it.replyTo, it.timeText)
    } ?: comment.replies

@Composable
private fun CommentImages(images: List<String>, onSave: ((List<String>) -> Unit)?) {
    if (images.isEmpty()) return
    var selected by remember(images) { mutableIntStateOf(-1) }
    LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp), contentPadding = PaddingValues(6.dp)) {
        itemsIndexed(images) { index, url ->
            TvSurface(
                onClick = { selected = index },
                modifier = Modifier.size(84.dp).semantics { contentDescription = "评论图片 ${index + 1} / ${images.size}" },
            ) {
                Cover(url, Modifier.fillMaxSize(), maxDecodeWidthPx = 256, maxDecodeHeightPx = 256)
            }
        }
    }
    if (selected in images.indices) {
        val close = { selected = -1 }
        Dialog(onDismissRequest = close, properties = DialogProperties(usePlatformDefaultWidth = false)) {
            FullscreenImageOverlay(
                images = images, selectedIndex = selected, closeLabel = "返回评论",
                onSelect = { selected = it },
                onStep = { selected = (selected + it).coerceIn(images.indices) },
                onClose = close,
                onSave = onSave,
            )
        }
    }
}

internal const val TV_COMMENT_INLINE_REPLY_PREVIEW = 2

@Composable
internal fun CommentRow(
    c: Comment,
    modifier: Modifier = Modifier,
    thread: ReplyThread? = null,
    onToggleReplies: (() -> Unit)? = null,
    onFocus: ((Boolean) -> Unit)? = null,
) {
    var focused by remember { mutableStateOf(false) }
    var localExpanded by remember(c.id) { mutableStateOf(false) }
    val expanded = thread?.expanded ?: localExpanded
    val replies = shownReplies(c, thread)
    val replyTotal = maxOf(c.replyCount, replies.size.toLong())
    val visibleReplies = if (expanded) replies else replies.take(TV_COMMENT_INLINE_REPLY_PREVIEW)
    val canToggleReplies = replies.isNotEmpty() || replyTotal > 0
    Column(Modifier.fillMaxWidth().background(TvColors.surface, RoundedCornerShape(10.dp))) {
        TvSurface(
            onClick = {
                if (canToggleReplies) {
                    if (onToggleReplies != null) onToggleReplies() else localExpanded = !localExpanded
                }
            },
            modifier = modifier.fillMaxWidth(),
            onFocus = {
                focused = it
                onFocus?.invoke(it)
            },
        ) {
            Column(Modifier.padding(12.dp)) {
                Text(
                    "${c.author}  ·  ${c.timeText}",
                    style = MaterialTheme.typography.labelMedium,
                    color = if (focused) TvColors.focusText.copy(alpha = 0.80f) else TvColors.textDim,
                    maxLines = 1,
                    softWrap = false,
                    overflow = TextOverflow.Ellipsis,
                )
                if (c.text.isNotBlank()) {
                    Text(
                        c.text,
                        style = MaterialTheme.typography.bodyMedium,
                        color = if (focused) TvColors.focusText else TvColors.text,
                        modifier = Modifier.padding(top = 4.dp),
                    )
                }
                if (c.likeCount > 0 || replyTotal > 0) {
                    val replyHint = when {
                        !canToggleReplies -> ""
                        expanded -> "   · 按确定键收起回复"
                        replyTotal > visibleReplies.size -> "   · 按确定键展开全部 $replyTotal 条回复"
                        else -> ""
                    }
                    Text(
                        "♥ ${c.likeCount}   回复 $replyTotal$replyHint",
                        style = MaterialTheme.typography.labelSmall,
                        color = if (focused) TvColors.focusText.copy(alpha = 0.80f) else TvColors.textFaint,
                        modifier = Modifier.padding(top = 4.dp),
                    )
                }
            }
        }
        CommentImages(c.images, onSave = null)
        if (visibleReplies.isNotEmpty() || (expanded && (thread?.loading == true || thread?.error != null))) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(start = 12.dp, end = 12.dp, bottom = 10.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                for (reply in visibleReplies) {
                    val who = if (reply.replyTo.isBlank()) reply.author else "${reply.author} ▸ ${reply.replyTo}"
                    val line = if (who.isBlank()) reply.text else "$who：${reply.text}"
                    if (line.isNotBlank()) {
                        Text(
                            line,
                            style = MaterialTheme.typography.bodySmall,
                            color = TvColors.textDim,
                        )
                    }
                    CommentImages(reply.images, onSave = null)
                }
                if (expanded && thread?.loading == true) {
                    Text("正在加载回复…", style = MaterialTheme.typography.labelSmall, color = TvColors.textFaint)
                } else if (expanded && thread?.error != null) {
                    Text(thread.error, style = MaterialTheme.typography.labelSmall, color = TvColors.textFaint)
                }
            }
        }
    }
}

/** The vertical feed's quality, speed, and video scale picker: a pick applies at once and closes it. */
@Composable
internal fun PlaybackOptionsPanel(vm: AppViewModel, s: PlaySession, modifier: Modifier) {
    val pb = vm.playback
    val first = remember { FocusRequester() }
    fun picked() = vm.intent(UiIntent.PickedFromList)
    val qualityFocused = s.qualities.indexOfFirst { it.active }.coerceAtLeast(0)
    val speedFocused = PlaybackController.SPEEDS.indexOfFirst { it == pb.speed }.coerceAtLeast(0)
    fun focusFirst(on: Boolean) = if (on) Modifier.focusRequester(first) else Modifier
    val focusTrap = Modifier.focusProperties { onExit = { cancelFocusChange() } }.focusGroup()
    Column(
        modifier
            .background(Color(0xE60F1522), RoundedCornerShape(16.dp))
            .verticalScroll(rememberScrollState())
            .padding(16.dp)
            .then(focusTrap),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        if (s.qualities.isNotEmpty()) {
            Text("画质", style = MaterialTheme.typography.titleMedium, color = TvColors.text)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                s.qualities.forEachIndexed { i, q ->
                    PillButton(q.label, { if (!q.active) vm.switchQuality(q.id); picked() }, focusFirst(i == qualityFocused), selected = q.active)
                }
            }
        }
        if (s.audioQualities.isNotEmpty()) {
            val audioFocused = s.audioQualities.indexOfFirst { it.active }.coerceAtLeast(0)
            Text("音质", style = MaterialTheme.typography.titleMedium, color = TvColors.text)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                s.audioQualities.forEachIndexed { i, q ->
                    PillButton(q.label, { if (!q.active) vm.switchAudioQuality(q.id); picked() }, focusFirst(s.qualities.isEmpty() && i == audioFocused), selected = q.active)
                }
            }
        }
        if (s.audioTracks.size > 1) {
            Text("音轨", style = MaterialTheme.typography.titleMedium, color = TvColors.text)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                s.audioTracks.forEach { t ->
                    PillButton(t.label, { if (!t.active) vm.switchAudioTrack(t.id); picked() }, selected = t.active)
                }
            }
        }
        if (!s.isLive) {
            Text("倍速", style = MaterialTheme.typography.titleMedium, color = TvColors.text)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                PlaybackController.SPEEDS.forEachIndexed { i, sp ->
                    PillButton(speedText(sp), { pb.setPlaybackSpeed(sp); picked() }, focusFirst(s.qualities.isEmpty() && s.audioQualities.isEmpty() && i == speedFocused), selected = sp == pb.speed)
                }
            }
        }
        Text("画面缩放", style = MaterialTheme.typography.titleMedium, color = TvColors.text)
        FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            VideoScaleMode.entries.forEach { mode ->
                val selected = vm.settings.shortVideoScale == mode
                PillButton(
                    mode.label,
                    {
                        vm.updateSettings { it.copy(shortVideoScale = mode) }
                        picked()
                    },
                    focusFirst(s.qualities.isEmpty() && s.audioQualities.isEmpty() && s.isLive && selected),
                    selected = selected,
                )
            }
        }
        if (s.source == Mode.HONGGUO) {
            Text("短剧布局", style = MaterialTheme.typography.titleMedium, color = TvColors.text)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                val splitOn = vm.cinemaPrefs.hongguoSplitLayout
                PillButton(
                    "分屏选集",
                    {
                        vm.updateCinemaPrefs { it.copy(hongguoSplitLayout = true) }
                        picked()
                    },
                    selected = splitOn,
                )
                PillButton(
                    "纯黑居中",
                    {
                        vm.updateCinemaPrefs { it.copy(hongguoSplitLayout = false) }
                        picked()
                    },
                    selected = !splitOn,
                )
            }
        }
    }
    LaunchedEffect(s.sessionId) {
        first.retryFocus(afterLayout = true)
    }
}
