package dev.margbug.mydouyin.tv.ui

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.focusGroup
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.gestures.LocalBringIntoViewSpec
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.focusRestorer
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.Detail
import dev.margbug.mydouyin.tv.core.Episode
import dev.margbug.mydouyin.tv.core.InteractAction
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.image.downloadCover
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.KeyPhase
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.ui.designsystem.MyDouyinColors
import dev.margbug.mydouyin.tv.ui.theme.LocalAccent
import dev.margbug.mydouyin.tv.ui.theme.TvColors
import dev.margbug.mydouyin.tv.ui.theme.TvDims

const val EPISODES_PER_GROUP = 30

internal data class DetailEpisodeGroup(
    val label: String,
    val episodes: List<Episode>,
)

/**
 * Splits [episodes] into range buckets of [perGroup]. When [reversed] is true, both the bucket
 * order and the episodes inside each bucket are reversed while preserving every [Episode.index]
 * and [Episode.id] untouched.
 */
internal fun buildDetailEpisodeGroups(
    episodes: List<Episode>,
    reversed: Boolean,
    perGroup: Int = EPISODES_PER_GROUP,
): List<DetailEpisodeGroup> {
    if (episodes.isEmpty() || perGroup <= 0) return emptyList()
    val count = (episodes.size + perGroup - 1) / perGroup
    return List(count) { g ->
        val origGroup = if (reversed) count - 1 - g else g
        val start = origGroup * perGroup
        val end = minOf(episodes.size - 1, start + perGroup - 1)
        val slice = episodes.subList(start, end + 1)
        if (reversed) {
            DetailEpisodeGroup(label = "${end + 1}-${start + 1}", episodes = slice.asReversed())
        } else {
            DetailEpisodeGroup(label = "${start + 1}-${end + 1}", episodes = slice)
        }
    }
}

/** Rich detail: resume CTA, routes, grouped episodes and related titles. */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun DetailScreen(vm: AppViewModel, blocked: Boolean) {
    val ui = vm.detail ?: return
    var episodesReversed by rememberSaveable(ui.card.source.id, ui.card.id, ui.routeId) { mutableStateOf(false) }
    WideDetailScreen(vm, ui, blocked, isTv = true, episodesReversed) {
        episodesReversed = !episodesReversed
        vm.selectEpisodeGroup(0)
    }
}

@OptIn(ExperimentalFoundationApi::class, ExperimentalLayoutApi::class)
@Composable
private fun WideDetailScreen(
    vm: AppViewModel,
    ui: DetailUi,
    blocked: Boolean,
    isTv: Boolean,
    episodesReversed: Boolean,
    onToggleEpisodeOrder: () -> Unit,
) {
    val det = ui.load.valueOrNull
    val card = det?.card ?: ui.card
    val play = remember { FocusRequester() }
    val ground = TvColors.ground
    val scoreGold = MyDouyinColors.current.scoreGold
    val listState = remember(ui.card.source.id, ui.card.id) { androidx.compose.foundation.lazy.LazyListState() }
    Box(
        Modifier
            .fillMaxSize()
            .background(ground)
            .focusProperties { onEnter = { if (blocked) cancelFocusChange() } }
            .focusGroup(),
    ) {
        Cover(
            LocalCoverUrl.current(card),
            Modifier.fillMaxWidth(0.62f).fillMaxHeight(0.75f).align(Alignment.TopEnd),
            alpha = if (TvColors.isDark) 0.5f else 0.26f,
            alignment = Alignment.TopCenter,
            maxDecodeWidthPx = 1280,
            maxDecodeHeightPx = 720,
        )
        // Keep horizontal scrim 100% opaque past the backdrop's left edge (x = 0.38f) so no hard vertical seam ever appears.
        Box(
            Modifier.fillMaxSize().background(
                Brush.horizontalGradient(
                    0.0f to ground,
                    0.42f to ground,
                    0.78f to ground.copy(alpha = 0.45f),
                    1.0f to Color.Transparent,
                ),
            ),
        )
        Box(Modifier.fillMaxSize().background(Brush.verticalGradient(0.45f to Color.Transparent, 0.80f to ground)))
        CompositionLocalProvider(LocalBringIntoViewSpec provides PivotSpec(0.4f)) {
            Box(
                modifier = if (isTv) Modifier.fillMaxSize().padding(top = TvDims.overscanV, bottom = TvDims.overscanV)
                else Modifier.fillMaxSize().safeDrawingPadding(),
            ) {
                LazyColumn(
                    state = listState,
                    modifier = if (isTv) Modifier.fillMaxSize().padding(horizontal = (TvDims.overscanH - 12.dp).coerceAtLeast(0.dp))
                    else Modifier.fillMaxSize().padding(horizontal = 4.dp),
                    contentPadding = PaddingValues(
                        start = 12.dp,
                        end = 12.dp,
                        top = if (isTv) 16.dp else 8.dp,
                        bottom = if (isTv) 96.dp else 20.dp,
                    ),
                    verticalArrangement = Arrangement.spacedBy(18.dp),
                ) {
                    if (!isTv) item("back") {
                        PillButton("返回", { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }, leading = "‹")
                    }
                    item("head") {
                        Column(Modifier.widthIn(max = 560.dp).fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                            Text(card.title, style = MaterialTheme.typography.displaySmall, color = TvColors.text, maxLines = 2, overflow = TextOverflow.Ellipsis)
                            val metaPills = buildList {
                                card.score.takeIf { it.isNotEmpty() }?.let { add("★ $it" to scoreGold) }
                                det?.year?.takeIf { it.isNotEmpty() }?.let { add(it to TvColors.text) }
                                det?.area?.takeIf { it.isNotEmpty() }?.let { add(it to TvColors.textDim) }
                                card.badge.takeIf { it.isNotEmpty() }?.let { add(it to TvColors.textDim) }
                                det?.tags.orEmpty().distinct().take(4).forEach { add(it to TvColors.textDim) }
                            }.distinctBy { it.first }
                            if (metaPills.isNotEmpty()) {
                                FlowRow(
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    verticalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    metaPills.forEach { (label, ink) ->
                                        Text(
                                            text = label,
                                            style = MaterialTheme.typography.labelMedium,
                                            color = ink,
                                            maxLines = 1,
                                            softWrap = false,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier
                                                .background(TvColors.surface.copy(alpha = 0.85f), RoundedCornerShape(6.dp))
                                                .padding(horizontal = 10.dp, vertical = 4.dp),
                                        )
                                    }
                                }
                            }
                            if (det != null && det.description.isNotEmpty()) {
                                Text(det.description, style = MaterialTheme.typography.bodyMedium, color = TvColors.text, maxLines = 3, overflow = TextOverflow.Ellipsis)
                            }
                            if (det != null && det.actors.isNotEmpty()) {
                                val roleLabel = if (card.source == Mode.XIMALAYA) "主播：" else "主演："
                                Text(
                                    roleLabel + det.actors.take(6).joinToString(" / "),
                                    style = MaterialTheme.typography.bodySmall,
                                    color = TvColors.textDim,
                                    maxLines = 1,
                                    softWrap = false,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                    }
                    when (val load = ui.load) {
                        Load.Loading -> item("loading") { StatusMessage("加载详情…") }
                        is Load.Failed -> item("error") { ErrorPane(vm, load.error, autoFocus = true) { vm.openDetail(ui.card) } }
                        is Load.Ready -> detailBody(
                            vm = vm,
                            ui = ui,
                            det = load.value,
                            play = play,
                            isTv = isTv,
                            episodesReversed = episodesReversed,
                            onToggleEpisodeOrder = onToggleEpisodeOrder,
                        )
                    }
                }
                // Soft top fade prevents scrolled lines from looking hard-sliced at the top overscan boundary.
                if (isTv) {
                    Box(
                        Modifier
                            .align(Alignment.TopCenter)
                            .fillMaxWidth()
                            .height(20.dp)
                            .background(Brush.verticalGradient(listOf(ground.copy(alpha = 0.92f), Color.Transparent))),
                    )
                }
            }
        }
    }
    if (isTv) LaunchedEffect(det != null, blocked, ui.card.source.id, ui.card.id) {
        if (det != null && !blocked && vm.restoreFocusKey == null) {
            withFrameNanos { }
            runCatching { play.requestFocus() }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
private fun androidx.compose.foundation.lazy.LazyListScope.detailBody(
    vm: AppViewModel,
    ui: DetailUi,
    det: Detail,
    play: FocusRequester,
    isTv: Boolean,
    episodesReversed: Boolean,
    onToggleEpisodeOrder: () -> Unit,
) {
    val route = det.routes.firstOrNull { it.id == ui.routeId } ?: det.routes.firstOrNull()
    val episodes = route?.episodes.orEmpty()
    val resumeEp = episodes.firstOrNull { it.index == det.resumeEpisodeIndex }
    val card = det.card ?: ui.card
    val source = card.source
    val collection = card.isCollection && episodes.size > 1
    // A book (MyFanqie) reads its chapters; it has been read when the core names a resume route.
    val book = source == Mode.FANQIE
    val audio = source == Mode.XIMALAYA
    val canResume = resumeEp != null && if (book) det.resumeRouteId.isNotEmpty() else det.resumePositionSec > 0
    item("actions") {
        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
            modifier = if (LocalIsTv.current) Modifier.fillMaxWidth().focusRestorer() else Modifier.fillMaxWidth(),
        ) {
            PillButton(
                when {
                    book && canResume -> "继续阅读 ${resumeEp.title}"
                    book -> "开始阅读"
                    collection && canResume -> "继续播放 第${resumeEp.index + 1}集 ${formatTime(det.resumePositionSec.toLong())}"
                    collection && det.resumeEpisodeIndex > 0 -> "从第${det.resumeEpisodeIndex + 1}集连播"
                    collection -> "全部播放"
                    canResume -> "继续播放 ${resumeEp.title.ifEmpty { "第${resumeEp.index + 1}集" }} ${formatTime(det.resumePositionSec.toLong())}"
                    audio && resumeEp != null && det.resumeEpisodeIndex > 0 -> "播放 ${resumeEp.title.ifEmpty { "第${resumeEp.index + 1}集" }}"
                    else -> "播放"
                },
                { vm.playFromDetail(resumeEp?.index ?: episodes.firstOrNull()?.index ?: 0, resume = canResume) },
                Modifier.focusRequester(play).widthIn(max = 380.dp),
                selected = true,
                leading = "▶",
                marqueeOnFocus = true,
            )
            if (collection && (canResume || det.resumeEpisodeIndex > 0)) {
                PillButton("从头全部播放", { vm.playFromDetail(episodes.first().index, resume = false) })
            } else if (canResume) {
                PillButton(if (book) "从第一章读" else "从头播放", { vm.playFromDetail(episodes.firstOrNull()?.index ?: 0, resume = false) })
            }
            if (det.canCollect) {
                val label = when {
                    book -> if (det.collected) "已在书架" else "加入书架"
                    audio -> if (det.collected) "已订阅" else "订阅"
                    else -> if (det.collected) "已收藏" else "收藏"
                }
                PillButton(label, { vm.toggleDetailAction(InteractAction.COLLECT) }, selected = det.collected, leading = if (det.collected) "★" else "☆")
            }
            if (!isTv && card.cover.isNotBlank()) {
                PillButton("下载封面", { vm.downloadCover(vm.coverUrl(card)) }, leading = "↓")
            }
            if (det.canFollow) {
                val followText = if (source == Mode.LIVE) {
                    if (det.followed) "已关注" else "关注主播"
                } else {
                    if (det.followed) "已追" else "追剧"
                }
                PillButton(followText, { vm.toggleDetailAction(InteractAction.FOLLOW) }, selected = det.followed)
            }
        }
    }
    if (det.routes.size > 1) {
        item("routes") {
            Column {
                SectionTitle(if (audio) "选集区间" else "线路")
                LazyRow(horizontalArrangement = Arrangement.spacedBy(10.dp), contentPadding = PaddingValues(horizontal = 6.dp, vertical = 6.dp), modifier = Modifier.focusRestorer()) {
                    itemsIndexed(det.routes, key = { i, r -> "${r.id}:$i" }) { _, r ->
                        PillButton("${r.name.ifEmpty { r.id }} (${r.episodes.size})", { vm.selectRoute(r.id) }, selected = r.id == route?.id)
                    }
                }
            }
        }
    }
    if (episodes.size > 1) {
        val episodeGroups = buildDetailEpisodeGroups(episodes, reversed = episodesReversed)
        val safeGroup = ui.group.coerceIn(0, (episodeGroups.size - 1).coerceAtLeast(0))
        val shown = episodeGroups.getOrNull(safeGroup)?.episodes.orEmpty()
        item("episodes_head") {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Row(
                    modifier = Modifier.fillMaxWidth().padding(bottom = 2.dp),
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        if (book) "目录 · 共 ${episodes.size} 章" else "选集 · 共 ${episodes.size} 集",
                        style = MaterialTheme.typography.titleLarge,
                        color = TvColors.text,
                    )
                    PillButton(
                        text = if (episodesReversed) "倒序" else "正序",
                        onClick = onToggleEpisodeOrder,
                        selected = episodesReversed,
                    )
                }
                if (episodeGroups.size > 1) {
                    val groupRowState = rememberLazyListState()
                    LaunchedEffect(safeGroup, episodeGroups.size, episodesReversed) {
                        if (safeGroup in episodeGroups.indices) groupRowState.scrollToItem(safeGroup)
                    }
                    LazyRow(
                        state = groupRowState,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                        contentPadding = PaddingValues(horizontal = 6.dp, vertical = 6.dp),
                        modifier = Modifier.focusRestorer(),
                    ) {
                        itemsIndexed(episodeGroups, key = { i, g -> "${g.label}:$i" }) { g, group ->
                            PillButton(group.label, { vm.selectEpisodeGroup(g) }, selected = g == safeGroup)
                        }
                    }
                }
                if (!book) {
                    // Adapt column count to episode label length so variety dates ("第20100711期")
                    // and multi-part titles never truncate down to a single character.
                    val epCols = detailEpisodeColumns(shown, isTv = isTv, isAudio = audio)
                    val rows = shown.chunked(epCols)
                    Column(
                        modifier = Modifier.fillMaxWidth().padding(top = 4.dp).focusRestorer(),
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        rows.forEach { rowEps ->
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                rowEps.forEach { ep ->
                                    val here = canResume && ep.index == det.resumeEpisodeIndex
                                    PillButton(
                                        text = ep.title.ifEmpty { "第${ep.index + 1}集" },
                                        onClick = { vm.playFromDetail(ep.index, resume = source == Mode.HONGGUO || here) },
                                        modifier = Modifier.weight(1f),
                                        selected = here,
                                        watched = ep.watched,
                                        horizontalPadding = 10.dp,
                                        marqueeOnFocus = true,
                                    )
                                }
                                repeat(epCols - rowEps.size) {
                                    Spacer(Modifier.weight(1f))
                                }
                            }
                        }
                    }
                }
            }
        }
        if (book) {
            itemsIndexed(shown, key = { i, e -> "book_ch:${e.index}:$i" }) { _, ep ->
                val here = canResume && ep.index == det.resumeEpisodeIndex
                val accent = LocalAccent.current
                var rowFocused by remember { mutableStateOf(false) }
                TvSurface(
                    onClick = { vm.playFromDetail(ep.index, resume = here) },
                    modifier = Modifier.fillMaxWidth(),
                    shape = RoundedCornerShape(10.dp),
                    container = if (here) accent.copy(alpha = 0.24f) else TvColors.surface.copy(alpha = 0.85f),
                    focusedContainer = TvColors.focusFill,
                    onFocus = { rowFocused = it },
                    focusScale = 1.015f,
                ) {
                    Row(
                        Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 12.dp),
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            "${ep.index + 1}",
                            style = MaterialTheme.typography.labelMedium,
                            color = when {
                                rowFocused -> TvColors.focusText
                                here -> accent
                                else -> TvColors.textDim
                            },
                            maxLines = 1,
                            softWrap = false,
                        )
                        Text(
                            ep.title.ifEmpty { "第${ep.index + 1}章" },
                            style = MaterialTheme.typography.bodyMedium,
                            fontWeight = if (here) FontWeight.SemiBold else FontWeight.Normal,
                            color = if (rowFocused) TvColors.focusText else TvColors.text,
                            maxLines = 1,
                            softWrap = false,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        if (here) {
                            Text(
                                "正在读",
                                style = MaterialTheme.typography.labelSmall,
                                color = if (rowFocused) TvColors.focusText else accent,
                                maxLines = 1,
                                softWrap = false,
                            )
                        }
                    }
                }
            }
        }
    }
    if (det.related.isNotEmpty()) {
        val (sameWork, recommends) = if (source == Mode.HONGGUO) {
            det.related.partition { it.isHongguoSameWork }
        } else {
            det.related to emptyList()
        }
        if (sameWork.isNotEmpty()) {
            item("related") {
                Column {
                    SectionTitle(if (source == Mode.HONGGUO) "同系列与同原著版本" else "相关推荐")
                    LazyRow(
                        horizontalArrangement = Arrangement.spacedBy(16.dp),
                        contentPadding = PaddingValues(vertical = 10.dp, horizontal = 6.dp),
                        modifier = Modifier.onFocusChanged {
                            if (!it.hasFocus && (vm.focusedTarget as? FocusedTarget.Card)?.list === sameWork) {
                                vm.onNonCardContentFocused()
                            }
                        }.focusRestorer(),
                    ) {
                        itemsIndexed(sameWork, key = { i, c -> "same:${c.source.id}:${c.id}:$i" }) { i, c ->
                            val key = "related/${c.id}/$i"
                            MediaCardView(
                                c, if (c.aspect == Aspect.LANDSCAPE) Aspect.LANDSCAPE else Aspect.POSTER,
                                onClick = { vm.openDetail(c) },
                                onLongClick = { vm.openCardMenu(c, key, sameWork, null) },
                                onFocused = { vm.onCardFocused(c, key, sameWork) },
                                restoreFocus = vm.restoreFocusKey == key,
                                onRestored = { vm.restoreFocusKey = null },
                            )
                        }
                    }
                }
            }
        }
        if (recommends.isNotEmpty()) {
            item("related_recommends") {
                Column {
                    SectionTitle("同类猜你喜欢")
                    LazyRow(
                        horizontalArrangement = Arrangement.spacedBy(16.dp),
                        contentPadding = PaddingValues(vertical = 10.dp, horizontal = 6.dp),
                        modifier = Modifier.onFocusChanged {
                            if (!it.hasFocus && (vm.focusedTarget as? FocusedTarget.Card)?.list === recommends) {
                                vm.onNonCardContentFocused()
                            }
                        }.focusRestorer(),
                    ) {
                        itemsIndexed(recommends.take(20), key = { i, c -> "rec:${c.source.id}:${c.id}:$i" }) { i, c ->
                            val key = "related-rec/${c.id}/$i"
                            MediaCardView(
                                c, if (c.aspect == Aspect.LANDSCAPE) Aspect.LANDSCAPE else Aspect.POSTER,
                                onClick = { vm.openDetail(c) },
                                onLongClick = { vm.openCardMenu(c, key, recommends, null) },
                                onFocused = { vm.onCardFocused(c, key, recommends) },
                                restoreFocus = vm.restoreFocusKey == key,
                                onRestored = { vm.restoreFocusKey = null },
                            )
                        }
                    }
                }
            }
        }
    }
}

/**
 * Picks TV episode grid columns based on the longest episode title in the current group
 * so variety dates ("第20100711期") and long titles never collapse to a single character.
 */
internal fun detailEpisodeColumns(episodes: List<Episode>, isTv: Boolean, isAudio: Boolean): Int {
    if (!isTv) return if (isAudio) 2 else 4
    if (isAudio) return 3
    val maxLen = episodes.maxOfOrNull { ep ->
        ep.title.ifEmpty { "第${ep.index + 1}集" }.length
    } ?: 0
    return when {
        maxLen <= 5 -> 6
        maxLen <= 10 -> 4
        else -> 3
    }
}
