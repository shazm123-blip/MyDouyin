package dev.margbug.mydouyin.tv.ui

import androidx.compose.animation.Crossfade
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.gestures.LocalBringIntoViewSpec
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.GridItemSpan
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.itemsIndexed
import androidx.compose.foundation.lazy.grid.rememberLazyGridState
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.key
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.runtime.snapshotFlow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.first
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.key
import androidx.compose.ui.input.key.type
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.PointerEventType
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.focusRestorer
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import dev.margbug.mydouyin.tv.ui.theme.LocalAccent
import dev.margbug.mydouyin.tv.ui.theme.TvIcons
import androidx.compose.ui.graphics.BlendMode
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.CompositingStrategy
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.ChannelKind
import dev.margbug.mydouyin.tv.core.ChannelTab
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.FilterGroup
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ModeInfo
import dev.margbug.mydouyin.tv.core.Shelf
import dev.margbug.mydouyin.tv.core.isHongguoReservation
import dev.margbug.mydouyin.tv.ui.theme.TvColors
import kotlinx.coroutines.delay
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.jsonPrimitive

@OptIn(ExperimentalFoundationApi::class)
private val ColumnPivot = PivotSpec(0.42f)

@OptIn(ExperimentalFoundationApi::class)
private val ShelvesPivot = PivotSpec(0.08f)

@OptIn(ExperimentalFoundationApi::class)
private val RowPivot = PivotSpec(0.2f)

/** What a channel shows depends on its kind (contract §5 ChannelTab). */
@Composable
fun ChannelPane(vm: AppViewModel, tab: ChannelTab) {
    val info = vm.modeInfo()
    val searchable = modeSupportsSearch(vm.mode, info)
    Column(Modifier.fillMaxSize()) {
        ModeSearchBar(vm, info, tab, searchable = searchable)
        if (vm.mode == Mode.BILI && tab.id == "mine") {
            val collections = vm.feeds[vm.feedKey(vm.mode, tab.id)]?.filter?.get("tab") == "collections"
            Row(Modifier.padding(bottom = 8.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                PillButton("概览", { vm.setFilter("tab", "") }, selected = !collections,
                    onFocus = { if (it) vm.onNonCardContentFocused() })
                PillButton("合集与订阅", { vm.setFilter("tab", "collections") }, selected = collections,
                    onFocus = { if (it) vm.onNonCardContentFocused() })
            }
        }
        Box(Modifier.weight(1f).fillMaxSize().clipToBounds()) {
            // Switching channels must not dispose the focused tab along with its feed.
            key(vm.mode, tab.id, vm.channelVisit) {
                when {
                    tab.kind == ChannelKind.SOURCES -> SourcesPane(vm)
                    tab.kind == ChannelKind.DISK -> DiskPane(vm)
                    tab.kind == ChannelKind.LIVE && vm.mode == Mode.TVBOX -> LivePane(vm)
                    else -> FeedPane(vm, tab)
                }
            }
        }
    }
}

/**
 * Cinema top horizontal channel capsule bar (56dp):
 * Left: platform title + full-text horizontal channel tabs.
 * Right: optional layout toggle + direct single-platform search pill (#469).
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
internal fun ModeSearchBar(
    vm: AppViewModel,
    info: ModeInfo,
    tab: ChannelTab,
    searchable: Boolean = modeSupportsSearch(vm.mode, info),
) {
    val isTv = LocalIsTv.current
    val allChannels = vm.channels.valueOrNull.orEmpty()
        .filterNot { vm.mode == Mode.TVBOX && it.kind == ChannelKind.LIVE }
    val channelRowState = rememberLazyListState()
    val selectedIndex = allChannels.indexOfFirst { it.id == tab.id }
    val activeChannelFocus = remember(vm.mode, tab.id) { FocusRequester() }
    LaunchedEffect(vm.mode, selectedIndex) {
        if (selectedIndex >= 0) {
            runCatching { channelRowState.animateScrollToItem(selectedIndex) }
        }
    }
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(top = 2.dp, end = 4.dp, bottom = if (isTv) 10.dp else 8.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = info.label,
            style = if (isTv) MaterialTheme.typography.titleLarge else MaterialTheme.typography.titleMedium,
            fontWeight = FontWeight.SemiBold,
            color = TvColors.text,
            maxLines = 1,
            softWrap = false,
            overflow = TextOverflow.Ellipsis,
        )
        if (allChannels.isNotEmpty()) {
            Box(Modifier.width(1.dp).height(20.dp).background(TvColors.border))
            LazyRow(
                state = channelRowState,
                modifier = Modifier.weight(1f).focusRestorer(activeChannelFocus),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                contentPadding = PaddingValues(vertical = 6.dp, horizontal = 8.dp),
            ) {
                itemsIndexed(allChannels, key = { i, t -> "${t.id}:$i" }) { _, ch ->
                    val isCurrent = ch.id == tab.id
                    PillButton(
                        text = ch.title,
                        onClick = { vm.selectChannel(ch) },
                        modifier = if (isCurrent) Modifier.focusRequester(activeChannelFocus) else Modifier,
                        selected = isCurrent,
                        onFocus = { if (it) vm.onNonCardContentFocused() },
                    )
                }
            }
        } else {
            Spacer(Modifier.weight(1f))
        }
        if (vm.mode == Mode.HONGGUO) HongguoLayoutButton(vm)
        if (vm.mode == Mode.YOUTUBE) YouTubeLayoutButton(vm)
        if (searchable) {
            val searchFocus = remember { FocusRequester() }
            LaunchedEffect(vm.returningToFeed) {
                if (vm.returningToFeed) {
                    // A visible card gets first chance to reclaim focus from its context menu.
                    withFrameNanos { }
                    if (vm.returningToFeed) {
                        if (isTv) searchFocus.requestFocusSafely()
                        vm.restoreFocusKey = null
                    }
                }
            }
            PillButton(
                modifier = Modifier.focusRequester(searchFocus),
                text = modeSearchButtonLabel(info),
                onClick = { vm.openModeSearch() },
                leadingIcon = TvIcons.Search,
                onFocus = { if (it) vm.onNonCardContentFocused() },
            )
        }
    }
}

@Composable
internal fun HongguoLayoutButton(vm: AppViewModel, modifier: Modifier = Modifier) {
    PillButton(
        text = if (vm.hongguoList) "网格" else "列表",
        onClick = vm::toggleHongguoLayout,
        modifier = modifier,
        onFocus = { if (it) vm.onNonCardContentFocused() },
    )
}

@Composable
internal fun YouTubeLayoutButton(vm: AppViewModel, modifier: Modifier = Modifier) {
    PillButton(
        text = if (vm.youtubeList) "网格" else "列表",
        onClick = vm::toggleYouTubeLayout,
        modifier = modifier,
        onFocus = { if (it) vm.onNonCardContentFocused() },
    )
}

internal fun Modifier.trackBrowseInput(vm: AppViewModel, feed: String?) = pointerInput(vm, feed) {
    awaitPointerEventScope {
        while (true) {
            val event = awaitPointerEvent(PointerEventPass.Initial)
            if (event.type == PointerEventType.Press || event.type == PointerEventType.Scroll) {
                vm.markBrowsing(feed)
            }
        }
    }
}

/** Cold visits have no cached cards. Reserve the content area without mounting focus targets. */
@Composable
private fun FeedPlaceholder() {
    Column(Modifier.fillMaxSize().padding(horizontal = 10.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Text("加载中…", color = TvColors.textDim, style = MaterialTheme.typography.labelMedium)
        repeat(2) {
            Row(horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                repeat(4) {
                    Spacer(Modifier.weight(1f).aspectRatio(16f / 9f).background(TvColors.surfaceHigh, RoundedCornerShape(10.dp)))
                }
            }
        }
    }
}

@Composable
private fun FeedPane(vm: AppViewModel, tab: ChannelTab) {
    val key = vm.feedKey(vm.mode, tab.id)
    var filtersExpanded by rememberSaveable(key) { mutableStateOf(false) }
    val state = vm.feeds[key] ?: return StatusMessage("加载中…")
    val page = state.load.valueOrNull
    val subscriptions = vm.mode == Mode.YOUTUBE && tab.id == "subs"
    val swipe = vm.mode == Mode.HONGGUO && tab.id == "recommend"
    val grid = !subscriptions && !swipe && (tab.kind == ChannelKind.GRID ||
        tab.kind == ChannelKind.SHORT_FEED || tab.kind == ChannelKind.LIVE || page?.shelves.isNullOrEmpty())
    Column(Modifier.fillMaxSize().trackBrowseInput(vm, key)) {
        if (grid) {
            GridFilters(page?.filters ?: state.pendingFilters, state.filter, filtersExpanded,
                toggleFilters = { filtersExpanded = !filtersExpanded },
                onNonCardFocused = vm::onNonCardContentFocused,
                onSelect = vm::setFilter)
        }
        when (val load = state.load) {
            Load.Loading -> FeedPlaceholder()
            is Load.Failed -> ErrorPane(vm, load.error) { vm.reloadFeed() }
            is Load.Ready -> if (subscriptions) {
                YouTubeSubscriptionsPane(vm, key, tab, load.value, state)
            } else key(state.visit) {
                when {
                    swipe -> HongguoSwipeStagePane(vm, key, tab, load.value, state)
                    grid -> GridFeed(vm, key, tab, load.value, state)
                    else -> ShelvesFeed(vm, key, load.value)
                }
            }
        }
    }
}

/** Faded poster behind the hero header; it follows the debounced focused card. */
@Composable
fun HeroBackdrop(vm: AppViewModel) {
    val hero = vm.hero ?: return
    Crossfade(hero, label = "backdrop") { card ->
        val ground = TvColors.ground
        Box(Modifier.fillMaxSize()) {
            Cover(
                LocalCoverUrl.current(card),
                Modifier.fillMaxWidth(0.68f).fillMaxHeight(0.62f).align(Alignment.TopEnd),
                alpha = if (TvColors.isDark) 0.55f else 0.28f,
                alignment = Alignment.TopCenter,
                maxDecodeWidthPx = 1280,
                maxDecodeHeightPx = 720,
            )
            // Keep horizontal scrim 100% opaque past the backdrop's left edge (x = 0.32) to prevent a visible seam.
            Box(Modifier.fillMaxSize().background(Brush.horizontalGradient(0.0f to ground, 0.36f to ground, 0.72f to ground.copy(alpha = 0.45f), 1.0f to Color.Transparent)))
            Box(Modifier.fillMaxSize().background(Brush.verticalGradient(0.0f to ground.copy(alpha = 0.14f), 0.30f to Color.Transparent, 0.62f to ground)))
        }
    }
}

@Composable
private fun HeroHeader(card: MediaCard?, compact: Boolean = false) {
    Column(
        Modifier
            .fillMaxWidth()
            .heightIn(min = if (compact) 96.dp else 120.dp)
            .padding(top = 4.dp, bottom = 8.dp, end = 240.dp),
        verticalArrangement = Arrangement.Bottom,
    ) {
        if (card == null) return@Column
        Text(card.title, style = MaterialTheme.typography.headlineMedium, color = TvColors.text, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
        val meta = listOf(card.score.takeIf { it.isNotEmpty() }?.let { "★ $it" }, card.badge, card.author, card.subtitle)
            .filter { !it.isNullOrEmpty() }.joinToString("  ·  ")
        if (meta.isNotEmpty()) {
            Text(
                meta,
                style = MaterialTheme.typography.bodyMedium,
                color = TvColors.textDim,
                maxLines = 1,
                softWrap = false,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.padding(top = 4.dp),
            )
        }
        if (card.progressSec > 0) {
            val verb = if (card.source == Mode.XIMALAYA) "听到" else "看到"
            Text(
                "$verb ${formatTime(card.progressSec.toLong())}" + if (card.totalEpisodes > 0) " · 第 ${card.episode.coerceAtLeast(1)}/${card.totalEpisodes} 集" else "",
                style = MaterialTheme.typography.labelMedium,
                color = TvColors.text,
                maxLines = 1,
                softWrap = false,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.padding(top = 4.dp),
            )
        }
    }
}

/** Horizontal modes: non-overlapping hero preview header plus clipped cinema shelves. */
@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun ShelvesFeed(vm: AppViewModel, key: String, page: FeedPage) {
    val isTv = LocalIsTv.current
    val horizontal = !vm.modeInfo().isVertical
    val shelves = remember(vm.history, vm.mode, horizontal, page) {
        val continueRow = vm.history.valueOrNull?.filter { it.source == vm.mode && it.progressSec > 0 }.orEmpty()
        val showContinue = horizontal && continueRow.isNotEmpty()
        buildList {
            if (showContinue) add(Shelf("continue", "继续观看", Aspect.LANDSCAPE, continueRow.take(20)))
            addAll(page.shelves.filter { it.items.isNotEmpty() && !(showContinue && it.id == "history" && it.title == "继续观看") })
            if (page.items.isNotEmpty()) add(Shelf("all", "全部", page.items.first().aspect, page.items))
        }
    }
    if (shelves.isEmpty()) {
        StatusMessage("这里还没有内容")
        return
    }
    Column(Modifier.fillMaxSize()) {
        if (isTv && horizontal) {
            HeroHeader(
                card = vm.hero ?: page.hero ?: shelves.firstOrNull()?.items?.firstOrNull(),
                compact = true,
            )
            Spacer(Modifier.height(6.dp))
        }
        CompositionLocalProvider(LocalBringIntoViewSpec provides ShelvesPivot) {
            Box(Modifier.weight(1f).fillMaxWidth()) {
                val vertical = rememberFeedPosition(page.positionKey, shelves.map { it.id })
                val rows = rememberLazyListState()
                SaveFeedPosition(vertical) {
                    if (rows.isScrollInProgress) null else rows.firstVisibleItemIndex to rows.firstVisibleItemScrollOffset
                }
                LazyColumn(
                    Modifier
                        .fillMaxSize()
                        .clipToBounds()
                        .focusRestorer(),
                    state = rows,
                    contentPadding = PaddingValues(
                        top = 16.dp,
                        bottom = 120.dp,
                    ),
                    verticalArrangement = Arrangement.spacedBy(22.dp),
                ) {
                    itemsIndexed(shelves, key = { i, s -> "${s.id}:$i" }) { row, shelf -> ShelfRow(vm, key, shelf, first = row == 0, scope = page.positionKey) }
                }
                // Soft top fade overlay avoids a full-screen Offscreen FBO pass on TV GPUs.
                Box(
                    Modifier
                        .align(Alignment.TopCenter)
                        .fillMaxWidth()
                        .height(12.dp)
                        .background(Brush.verticalGradient(listOf(TvColors.ground, Color.Transparent))),
                )
            }
        }
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun ShelfRow(vm: AppViewModel, key: String, shelf: Shelf, first: Boolean, scope: String) {
    val rowKey = remember(scope, shelf.id) {
        if (scope.isBlank() || shelf.id in listOf("history", "continue", "home")) "" else positionDigest(scope + "/" + shelf.id)
    }
    val anchor = rememberFeedPosition(rowKey, remember(shelf.items) { shelf.items.map { it.pageId() } })
    val rowState = rememberLazyListState()
    SaveFeedPosition(anchor) {
        if (rowState.isScrollInProgress) null else rowState.firstVisibleItemIndex to rowState.firstVisibleItemScrollOffset
    }
    val library = key == vm.feedKey(Mode.YOUTUBE, "library")
    if (library && shelf.id in setOf("FEhistory", "VLWL", "VLLL")) {
        CatalogWindowEffect(vm, key + shelf.id, shelf.items, shelf.cursor,
            { rowState.layoutInfo.visibleItemsInfo.map { it.index } }, localOnly = shelf.id == "FEhistory") {
            vm.loadYouTubeShelf(shelf.id, shelf.cursor, it)
        }
    }
    val aspect = if (vm.modeInfo().isVertical && shelf.aspect == Aspect.LANDSCAPE) Aspect.VERTICAL else shelf.aspect
    Column {
        SectionTitle(shelf.title)
        CompositionLocalProvider(LocalBringIntoViewSpec provides RowPivot) {
            LazyRow(
                Modifier.focusRestorer(),
                state = rowState,
                horizontalArrangement = Arrangement.spacedBy(16.dp),
                contentPadding = PaddingValues(vertical = 10.dp, horizontal = 10.dp),
            ) {
                itemsIndexed(shelf.items, key = { i, c -> "${c.source.id}:${c.id}:$i" }) { i, card ->
                    val focusKey = "$key/${shelf.id}/${card.id}/$i"
                    MediaCardView(
                        card = card,
                        aspect = aspect,
                        onClick = { vm.openCard(card, shelf.items, if (shelf.id == "all") key else null) },
                        onLongClick = { vm.openCardMenu(card, focusKey, shelf.items, if (shelf.id == "all") key else null) },
                        onFocused = { vm.onCardFocused(card, focusKey, shelf.items, if (shelf.id == "all") key else null) },
                        restoreFocus = vm.restoreFocusKey == focusKey || (first && i == 0 && vm.restoreFocusKey == FOCUS_FIRST),
                        onRestored = { vm.restoreFocusKey = null },
                    )
                }
                if (library && shelf.hasMore) {
                    item {
                        if (vm.feeds[key]?.failedShelves?.contains(shelf.id) == true) {
                            PillButton("重试", { vm.loadYouTubeShelf(shelf.id, shelf.cursor, false) })
                        } else if (vm.feeds[key]?.refreshing == false) {
                            PageBoundary(shelf.cursor) { vm.loadYouTubeShelf(shelf.id, shelf.cursor, false) }
                        }
                    }
                }
            }
        }
    }
}

internal fun gridFeedAspect(
    mode: Mode,
    isVerticalMode: Boolean,
    tab: ChannelTab,
    items: List<MediaCard>,
): Aspect = when {
    // Hongguo's 3:4 posters differ from the 9:16 episodes they open.
    mode == Mode.HONGGUO -> Aspect.PORTRAIT
    mode == Mode.DOUYIN && tab.id == "picks" -> Aspect.LANDSCAPE
    items.isNotEmpty() && items.all { it.aspect == Aspect.LANDSCAPE } -> Aspect.LANDSCAPE
    isVerticalMode -> Aspect.VERTICAL
    items.isNotEmpty() -> items.first().aspect
    else -> Aspect.LANDSCAPE
}

internal fun hongguoColumns(width: Dp, isTv: Boolean, list: Boolean): Int {
    if (isTv && !list) {
        // Cinema large-poster 5-column ceiling on TV (never cramped 8-column mini cards).
        return tabletColumns(width, 168.dp, 18.dp).coerceIn(2, 5)
    }
    val minWidth = when {
        list -> if (isTv) 340.dp else 272.dp
        else -> 90.dp
    }
    return tabletColumns(width, minWidth, if (isTv) 18.dp else 12.dp)
}

/** How many columns a channel's grid has: 4 landscape / 5 portrait on TV, one in YouTube's list view (#758). */
internal fun feedGridColumns(mode: Mode, width: Dp, inset: Dp, aspect: Aspect, isTv: Boolean, hongguoList: Boolean, youtubeList: Boolean, spacing: Dp): Int = when {
    mode == Mode.HONGGUO -> hongguoColumns(width - inset * 2, isTv, hongguoList)
    mode == Mode.YOUTUBE && youtubeList -> 1
    isTv -> if (aspect == Aspect.LANDSCAPE) 4 else 5
    else -> touchGridColumns(width, aspect, spacing)
}

internal fun touchGridColumns(availableWidth: Dp, aspect: Aspect, spacing: Dp): Int = when {
    availableWidth < 240.dp -> 1
    else -> tabletColumns(availableWidth - 12.dp, cardWidth(aspect), spacing)
}

internal fun activeExtraFilterCount(groups: List<FilterGroup>, filter: Map<String, String>) =
    groups.drop(2).count { group ->
        val value = filter[group.key]
        !value.isNullOrEmpty() && value != "-1" && value != group.options.firstOrNull()?.value
    }

@OptIn(ExperimentalFoundationApi::class)
@Composable
internal fun GridFilters(
    groups: List<FilterGroup>,
    filter: Map<String, String>,
    filtersExpanded: Boolean,
    toggleFilters: () -> Unit,
    sideBySide: Boolean = false,
    onNonCardFocused: () -> Unit = {},
    onSelect: (String, String) -> Unit,
) {
    if (groups.isEmpty()) return
    Column(Modifier.padding(top = 4.dp, bottom = 8.dp).focusRestorer(), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        @Composable
        fun FilterRow(group: FilterGroup, showToggle: Boolean = false) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(
                    group.label,
                    style = MaterialTheme.typography.labelMedium,
                    color = TvColors.textDim,
                    maxLines = 1,
                    softWrap = false,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.width(56.dp),
                )
                if (showToggle) {
                    val count = activeExtraFilterCount(groups, filter)
                    val label = when {
                        filtersExpanded -> "收起筛选"
                        count > 0 -> "筛选 · $count"
                        else -> "筛选"
                    }
                    PillButton(
                        label,
                        toggleFilters,
                        selected = filtersExpanded || count > 0,
                        onFocus = { if (it) onNonCardFocused() },
                    )
                }
                LazyRow(
                    modifier = Modifier.weight(1f).focusRestorer(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    contentPadding = PaddingValues(vertical = 6.dp, horizontal = 8.dp),
                ) {
                    itemsIndexed(group.options, key = { i, opt -> "${opt.value}:$i" }) { _, opt ->
                        val selected = (filter[group.key] ?: group.options.first().value) == opt.value
                        PillButton(
                            opt.label,
                            { onSelect(group.key, opt.value) },
                            selected = selected,
                            onFocus = { if (it) onNonCardFocused() },
                        )
                    }
                }
            }
        }
        if (sideBySide && groups.size == 2) {
            Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                groups.forEach { group -> Box(Modifier.weight(1f)) { FilterRow(group) } }
            }
        } else {
            groups.take(2).forEachIndexed { i, group -> FilterRow(group, i == 1 && groups.size > 2) }
        }
        if (filtersExpanded && groups.size > 2) {
            Column(Modifier.heightIn(max = 210.dp).verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                groups.drop(2).forEach { FilterRow(it) }
            }
        }
    }
}

// A completed batch of duplicate-only pages must wait for a fresh
// gesture. The marker itself may still be visible after recomposition.
internal fun Modifier.resumeFeedAtTail(state: FeedState, atTail: () -> Boolean, resume: () -> Unit): Modifier {
    if (!state.pausedForDuplicates) return this
    return onPreviewKeyEvent {
        if (it.type == KeyEventType.KeyDown && (it.key == Key.DirectionDown || it.key == Key.DirectionRight) && atTail()) resume()
        false
    }.pointerInput(state.visit, state.load.valueOrNull?.nextCursor) {
        awaitPointerEventScope {
            while (true) {
                val event = awaitPointerEvent(PointerEventPass.Initial)
                if ((event.type == PointerEventType.Press || event.type == PointerEventType.Scroll) && atTail()) resume()
            }
        }
    }
}

/** Filterable, paging grid. */
@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun GridFeed(
    vm: AppViewModel, key: String, tab: ChannelTab, page: FeedPage, state: FeedState,
) {
    val items = page.items.ifEmpty { page.shelves.flatMap { it.items } }
    val isTv = LocalIsTv.current
    val mode = vm.mode
    val aspect = gridFeedAspect(mode, vm.modeInfo().isVertical, tab, items)
    val hongguo = mode == Mode.HONGGUO
    val useWindow = usesCatalogWindow(mode, tab.id)
    val youtubeList = mode == Mode.YOUTUBE && vm.youtubeList
    Column(Modifier.fillMaxSize()) {
        if (mode == Mode.HONGGUO && tab.id == "track" && state.filter["track"] == "reservations" && items.isNotEmpty()) {
            Text(
                text = if (isTv) "按菜单键或长按确定键可移除「已上线」或取消预约" else "长按卡片可移除「已上线」或取消预约",
                style = MaterialTheme.typography.labelMedium,
                color = TvColors.textDim,
                modifier = Modifier.padding(start = 6.dp, bottom = 4.dp),
            )
        }
        if (items.isEmpty()) {
            if (!state.refreshing && page.hasMore && state.loadMoreError == null) {
                LaunchedEffect(key, page.nextCursor) { vm.loadMore(mode, tab.id, automatic = true) }
            }
            val empty = gridEmptyState(mode, tab.id, state.filter, false)
            StatusMessage(empty.message)
            return@Column
        }
        BoxWithConstraints(Modifier.fillMaxSize()) {
            val inset = if (youtubeList) 14.dp else 10.dp
            val list = hongguo && vm.hongguoList
            val spacing = if (isTv) 20.dp else 12.dp
            val columns = feedGridColumns(mode, maxWidth, inset, aspect, isTv, vm.hongguoList, vm.youtubeList, spacing)
            val anchor = rememberFeedPosition(page.positionKey, remember(items) { items.map { it.pageId() } })
            val grid = rememberLazyGridState()
            SaveFeedPosition(anchor) {
                if (grid.isScrollInProgress) null else grid.firstVisibleItemIndex to grid.firstVisibleItemScrollOffset
            }
            LaunchedEffect(vm.restoreFocusKey, items) {
                items.restoredIndex("$key/grid", vm.restoreFocusKey)?.let { index ->
                    if (!vm.returningToFeed && grid.layoutInfo.visibleItemsInfo.none { it.index == index }) grid.scrollToItem(index)
                }
            }
            if (page.needsCursor && !state.refreshing && state.loadMoreError == null) {
                LaunchedEffect(grid, key, page.positionKey, items.size) {
                    snapshotFlow { grid.layoutInfo.visibleItemsInfo.any { it.index >= items.size - columns } }.first { it }
                    vm.loadMore(mode, tab.id, retry = true)
                }
            }
            if (useWindow) {
                CatalogWindowEffect(vm, key, items, if (page.hasMore) page.nextCursor else "", { grid.layoutInfo.visibleItemsInfo.map { it.index } }) {
                    vm.loadMore(mode, tab.id, prefetch = it, automatic = true)
                }
            } else {
                LaunchedEffect(grid, key, items) {
                    snapshotFlow { grid.firstVisibleItemIndex to grid.layoutInfo.visibleItemsInfo.size }
                        .collect { (first, visible) -> vm.prepareCardWindow(items, first, visible) }
                }
                // Top up sparse first pages so wide TV grids don't look prematurely empty (#377).
                if (!state.refreshing && page.hasMore && state.loadMoreError == null && items.size < columns * 3) {
                    LaunchedEffect(key, page.nextCursor, columns) { vm.loadMore(mode, tab.id, automatic = true) }
                }
                // Always watch scroll position (works for D-Pad, touch, mouse wheel, and air mouse alike).
                if (!state.refreshing && page.hasMore && state.loadMoreError == null) {
                    LaunchedEffect(grid, key, page.nextCursor, columns, items.size) {
                        snapshotFlow {
                            val layout = grid.layoutInfo
                            val lastVisible = layout.visibleItemsInfo.lastOrNull()?.index
                            val cardIndex = lastVisible?.coerceAtMost(items.lastIndex)
                            layout.totalItemsCount >= items.size && nearGridEnd(cardIndex, items.size, columns)
                        }.distinctUntilChanged().collect { nearEnd ->
                            if (nearEnd) vm.loadMore(mode, tab.id, automatic = true)
                        }
                    }
                }
            }
            CompositionLocalProvider(LocalBringIntoViewSpec provides ColumnPivot) {
                LazyVerticalGrid(
                    columns = GridCells.Fixed(columns),
                    modifier = Modifier.fillMaxSize().resumeFeedAtTail(state, {
                        grid.layoutInfo.visibleItemsInfo.any { it.index >= items.size - columns }
                    }) { vm.loadMore(mode, tab.id) }.focusRestorer(),
                    state = grid,
                    contentPadding = PaddingValues(
                        top = 10.dp,
                        bottom = 120.dp,
                        start = inset,
                        end = inset,
                    ),
                    horizontalArrangement = Arrangement.spacedBy(spacing),
                    verticalArrangement = Arrangement.spacedBy(if (isTv) 20.dp else 14.dp),
                ) {
                    itemsIndexed(items, key = { i, c -> "${c.source.id}:${c.id}:${items.stableSlot(i)}" }) { i, card ->
                        val focusKey = "$key/grid/${card.id}/${items.stableSlot(i)}"
                        val cardLongClick: (() -> Unit)? = when {
                            card.cover.isNotBlank() || card.isHongguoReservation -> ({ vm.openCardMenu(card, focusKey, items, key) })
                            mode == Mode.HONGGUO && tab.id == "track" && state.filter["track"] == "recent" -> ({
                                vm.openCardMenu(card, focusKey, items, key)
                            })
                            mode == Mode.DOUYIN && (tab.id == "recommend" || tab.id == "picks") &&
                                !card.isLive && !card.isCollection -> ({
                                vm.openCardMenu(card, focusKey, items, key)
                            })
                            else -> null
                        }
                        MediaCardView(
                            card = card,
                            aspect = if (youtubeList) Aspect.LANDSCAPE else aspect,
                            width = null,
                            compactRow = list,
                            listRow = youtubeList,
                            onClick = { vm.openCard(card, items, key) },
                            onLongClick = cardLongClick,
                            onFocused = {
                                vm.onCardFocused(card, focusKey, items, key)
                                if (!useWindow && isTv && (nearGridEnd(i, items.size, columns) || i >= halfwayPoint(items.size, state.lastPageSize))) vm.loadMore(mode, tab.id)
                            },
                            restoreFocus = vm.restoreFocusKey == focusKey || (i == 0 && vm.restoreFocusKey == FOCUS_FIRST),
                            onRestored = { vm.restoreFocusKey = null },
                        )
                    }
                    if (state.loadingMore || state.loadMoreError != null) {
                        item(key = "grid-more:$key", span = { GridItemSpan(maxLineSpan) }) {
                            GridLoadMoreFooter(
                                loading = state.loadingMore,
                                error = state.loadMoreError,
                                onLoadMore = { vm.loadMore(mode, tab.id, retry = true) },
                                onFocus = { if (it) vm.onNonCardContentFocused() },
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun GridLoadMoreFooter(
    loading: Boolean,
    error: String?,
    onLoadMore: () -> Unit,
    onFocus: ((Boolean) -> Unit)? = null,
) {
    Box(
        modifier = Modifier.fillMaxWidth().padding(vertical = 14.dp),
        contentAlignment = Alignment.Center,
    ) {
        when {
            loading -> Text("正在加载更多…", style = MaterialTheme.typography.bodyMedium, color = TvColors.textDim)
            error != null -> Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Text(error, style = MaterialTheme.typography.bodySmall, color = TvColors.textDim)
                PillButton("重试加载", onLoadMore, onFocus = onFocus)
            }
            else -> Unit
        }
    }
}

/**
 * YouTube Subscriptions (Scheme B):
 * Left vertical channel list (All Subscriptions + subscribed channels with circular avatars & unread blue dots)
 * and right 3-column video grid with full D-Pad focus restoration between the two panes.
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun YouTubeSubscriptionsPane(
    vm: AppViewModel,
    key: String,
    tab: ChannelTab,
    subsPage: FeedPage,
    subsState: FeedState,
) {
    val channels = remember(subsPage.shelves) {
        subsPage.shelves.firstOrNull { it.id == "yt_channels" }?.items.orEmpty()
    }
    val selectedChannelId = vm.subscriptionId
    var enterGrid by remember(key) { mutableStateOf(false) }
    var focusedChannelId by remember(key) { mutableStateOf<String?>(null) }
    val activeChannelFocus = remember(key) { FocusRequester() }
    val rightGridFocus = remember(key) { FocusRequester() }
    val channelListState = rememberLazyListState()
    CatalogWindowEffect(vm, key + "/channels", channels, "",
        { channelListState.layoutInfo.visibleItemsInfo.map { it.index - 1 } }) {}

    // Debounce focus-follow so pressing ↑/↓ down the channel rail previews channels smoothly.
    LaunchedEffect(focusedChannelId, selectedChannelId) {
        val target = focusedChannelId ?: return@LaunchedEffect
        if (target == selectedChannelId) return@LaunchedEffect
        delay(260)
        vm.selectSubscription(target)
    }

    val selectedChannel = remember(channels, selectedChannelId) {
        channels.firstOrNull { it.authorId == selectedChannelId }
    }
    val activeFeedChannel = if (selectedChannelId.isEmpty()) tab.id else "author:$selectedChannelId"
    val activeFeedKey = vm.feedKey(Mode.YOUTUBE, activeFeedChannel)
    val activeState = if (selectedChannelId.isEmpty()) subsState else vm.feeds[activeFeedKey]
    val accent = LocalAccent.current

    Row(
        modifier = Modifier.fillMaxSize(),
        horizontalArrangement = Arrangement.spacedBy(16.dp),
    ) {
        // Left subscribed channels rail
        LazyColumn(
            state = channelListState,
            modifier = Modifier
                .width(236.dp)
                .fillMaxHeight()
                .focusRestorer(activeChannelFocus),
            contentPadding = PaddingValues(top = 6.dp, bottom = 96.dp, start = 4.dp, end = 4.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            item(key = "yt-sub-all") {
                val isSelected = selectedChannelId.isEmpty()
                YouTubeChannelRailItem(
                    title = "全部订阅",
                    avatarUrl = "",
                    hasNew = false,
                    isLive = false,
                    isAll = true,
                    selected = isSelected,
                    accent = accent,
                    modifier = if (isSelected) Modifier.focusRequester(activeChannelFocus) else Modifier,
                    onFocus = { focused ->
                        if (focused) {
                            vm.onNonCardContentFocused()
                            if (!isSelected) enterGrid = false
                            focusedChannelId = ""
                        } else if (focusedChannelId == "") {
                            focusedChannelId = null
                        }
                    },
                    onClick = {
                        if (!isSelected) vm.selectSubscription("")
                        enterGrid = true
                    },
                )
            }
            itemsIndexed(channels, key = { i, ch -> "yt-ch:${ch.authorId}:$i" }) { _, ch ->
                val chId = ch.authorId
                val isSelected = selectedChannelId == chId
                val hasNew = ch.extra["hasNew"]?.jsonPrimitive?.booleanOrNull == true
                val isLive = ch.isLive || ch.extra["isLive"]?.jsonPrimitive?.booleanOrNull == true
                YouTubeChannelRailItem(
                    title = ch.title,
                    avatarUrl = vm.coverUrl(ch),
                    hasNew = hasNew,
                    isLive = isLive,
                    isAll = false,
                    selected = isSelected,
                    accent = accent,
                    modifier = if (isSelected) Modifier.focusRequester(activeChannelFocus) else Modifier,
                    onFocus = { focused ->
                        if (focused) {
                            vm.onNonCardContentFocused()
                            if (!isSelected) enterGrid = false
                            focusedChannelId = chId
                        } else if (focusedChannelId == chId) {
                            focusedChannelId = null
                        }
                    },
                    onClick = {
                        if (!isSelected) vm.selectSubscription(chId)
                        enterGrid = true
                    },
                )
            }
        }

        // Thin vertical divider matching desktop & settings visual language
        Box(
            Modifier
                .width(1.dp)
                .fillMaxHeight()
                .padding(vertical = 8.dp)
                .background(TvColors.border),
        )

        // Right video area
        Column(Modifier.weight(1f).fillMaxHeight()) {
            if (selectedChannel != null) {
                val hero = (activeState?.load as? Load.Ready)?.value?.hero
                val subLine = hero?.subtitle?.ifEmpty { selectedChannel.subtitle }.orEmpty()
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(start = 10.dp, end = 10.dp, top = 4.dp, bottom = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    if (selectedChannel.cover.isNotBlank()) {
                        Cover(
                            vm.coverUrl(selectedChannel),
                            Modifier.size(34.dp).clip(CircleShape),
                            maxDecodeWidthPx = 96,
                            maxDecodeHeightPx = 96,
                        )
                    }
                    Column(Modifier.weight(1f)) {
                        Text(
                            text = selectedChannel.title,
                            style = MaterialTheme.typography.titleMedium,
                            fontWeight = FontWeight.SemiBold,
                            color = TvColors.text,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        if (subLine.isNotEmpty()) {
                            Text(
                                text = subLine,
                                style = MaterialTheme.typography.bodySmall,
                                color = TvColors.textDim,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                    PillButton(
                        text = "进入频道主页",
                        onClick = { vm.markBrowsing(activeFeedKey); vm.openCreator(selectedChannel) },
                        onFocus = { if (it) vm.onNonCardContentFocused() },
                    )
                }
            }

            when (val load = activeState?.load ?: Load.Loading) {
                Load.Loading -> FeedPlaceholder()
                is Load.Failed -> ErrorPane(vm, load.error) {
                    vm.reloadFeed()
                }
                is Load.Ready -> {
                    val activePage = load.value
                    val items = activePage.items
                    val st = activeState ?: subsState
                    if (items.isEmpty()) {
                        StatusMessage(if (selectedChannel == null) "暂无订阅视频" else "该频道暂无可播放视频")
                    } else {
                        val isTv = LocalIsTv.current
                        val youtubeList = vm.youtubeList
                        val columns = if (youtubeList) 1 else 3
                        val spacing = if (isTv) 18.dp else 12.dp
                        val inset = if (youtubeList) 12.dp else 8.dp
                        val grid = key(activeFeedKey, st.visit) { rememberLazyGridState() }
                        LaunchedEffect(enterGrid, activeFeedKey) {
                            if (enterGrid && focusedChannelId == selectedChannelId) {
                                vm.markBrowsing(activeFeedKey)
                                runCatching { rightGridFocus.requestFocus() }
                                enterGrid = false
                            }
                        }
                        LaunchedEffect(vm.restoreFocusKey, items) {
                            items.restoredIndex("$activeFeedKey/subs", vm.restoreFocusKey)?.let { index ->
                                if (!vm.returningToFeed && grid.layoutInfo.visibleItemsInfo.none { it.index == index }) grid.scrollToItem(index)
                            }
                        }
                        CatalogWindowEffect(vm, activeFeedKey, items, activePage.nextCursor,
                            { grid.layoutInfo.visibleItemsInfo.map { it.index } }) {
                            vm.loadMore(Mode.YOUTUBE, activeFeedChannel, prefetch = it, automatic = true)
                        }
                        CompositionLocalProvider(LocalBringIntoViewSpec provides ColumnPivot) {
                            LazyVerticalGrid(
                                columns = GridCells.Fixed(columns),
                                state = grid,
                                modifier = Modifier.fillMaxSize().trackBrowseInput(vm, activeFeedKey)
                                    .resumeFeedAtTail(st, { grid.layoutInfo.visibleItemsInfo.any { it.index >= items.size - columns } }) {
                                        vm.loadMore(Mode.YOUTUBE, activeFeedChannel)
                                    }.focusRestorer(rightGridFocus),
                                contentPadding = PaddingValues(top = 6.dp, bottom = 120.dp, start = inset, end = inset),
                                horizontalArrangement = Arrangement.spacedBy(spacing),
                                verticalArrangement = Arrangement.spacedBy(if (isTv) 18.dp else 14.dp),
                            ) {
                                itemsIndexed(items, key = { i, c -> "${c.source.id}:${c.id}:${items.stableSlot(i)}" }) { i, card ->
                                    val focusKey = "$activeFeedKey/subs/${card.id}/${items.stableSlot(i)}"
                                    MediaCardView(
                                        card = card,
                                        aspect = Aspect.LANDSCAPE,
                                        width = null,
                                        listRow = youtubeList,
                                        modifier = if (i == 0) Modifier.focusRequester(rightGridFocus) else Modifier,
                                        onClick = { vm.openCard(card, items, activeFeedKey) },
                                        onLongClick = { vm.openCardMenu(card, focusKey, items, activeFeedKey) },
                                        onFocused = {
                                            vm.onCardFocused(card, focusKey, items, activeFeedKey)
                                        },
                                        restoreFocus = vm.restoreFocusKey == focusKey,
                                        onRestored = { vm.restoreFocusKey = null },
                                    )
                                }
                                if (activePage.hasMore || st.loadingMore || st.loadMoreError != null) {
                                    item(key = "yt-subs-more:$activeFeedKey", span = { GridItemSpan(maxLineSpan) }) {
                                        GridLoadMoreFooter(
                                            loading = st.loadingMore,
                                            error = st.loadMoreError,
                                            onLoadMore = { vm.loadMore(Mode.YOUTUBE, activeFeedChannel, retry = true) },
                                            onFocus = { if (it) vm.onNonCardContentFocused() },
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun YouTubeChannelRailItem(
    title: String,
    avatarUrl: String,
    hasNew: Boolean,
    isLive: Boolean,
    isAll: Boolean,
    selected: Boolean,
    accent: Color,
    modifier: Modifier = Modifier,
    onFocus: (Boolean) -> Unit,
    onClick: () -> Unit,
) {
    var focused by remember { mutableStateOf(false) }
    val ink = when {
        focused -> TvColors.focusPillText
        selected -> TvColors.text
        else -> TvColors.text
    }
    TvSurface(
        onClick = onClick,
        modifier = modifier.fillMaxWidth(),
        shape = RoundedCornerShape(14.dp),
        container = when {
            selected -> accent.copy(alpha = 0.22f)
            else -> Color.Transparent
        },
        focusedContainer = TvColors.focusPillFill,
        onFocus = {
            focused = it
            onFocus(it)
        },
    ) {
        Row(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 9.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            if (isAll) {
                Box(
                    modifier = Modifier
                        .size(30.dp)
                        .clip(CircleShape)
                        .background(if (focused) TvColors.focusPillText.copy(alpha = 0.16f) else accent.copy(alpha = 0.2f)),
                    contentAlignment = Alignment.Center,
                ) {
                    Text("全", style = MaterialTheme.typography.labelLarge, color = if (focused) TvColors.focusPillText else accent, fontWeight = FontWeight.Bold)
                }
            } else if (avatarUrl.isNotBlank()) {
                Cover(
                    avatarUrl,
                    Modifier.size(30.dp).clip(CircleShape),
                    maxDecodeWidthPx = 96,
                    maxDecodeHeightPx = 96,
                )
            } else {
                Box(
                    modifier = Modifier
                        .size(30.dp)
                        .clip(CircleShape)
                        .background(TvColors.surfaceHigh),
                    contentAlignment = Alignment.Center,
                ) {
                    Text(
                        text = title.take(1),
                        style = MaterialTheme.typography.labelMedium,
                        color = TvColors.textDim,
                    )
                }
            }
            Text(
                text = title,
                style = MaterialTheme.typography.bodyMedium,
                fontWeight = if (selected || focused) FontWeight.SemiBold else FontWeight.Normal,
                color = ink,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            if (isLive || hasNew) {
                Box(
                    Modifier
                        .size(7.dp)
                        .clip(CircleShape)
                        .background(if (isLive) Color(0xFFFF4D4F) else Color(0xFF1D74F5)),
                )
            }
        }
    }
}

/**
 * Hongguo 刷剧 (Scheme 2): dedicated immersive swipe-drama launcher stage distinct from 推荐 poster grid.
 * Entering playback uses RemoteState.ShortFeed so ↑/↓ steps dramas directly and → opens episode drawer.
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun HongguoSwipeStagePane(
    vm: AppViewModel,
    key: String,
    tab: ChannelTab,
    page: FeedPage,
    state: FeedState,
) {
    val items = page.items.ifEmpty { page.shelves.flatMap { it.items } }
    if (items.isEmpty()) {
        StatusMessage("暂无推荐短剧")
        return
    }
    val anchor = rememberFeedPosition(page.positionKey, remember(items) { items.map { it.pageId() } })
    var spotlightId by rememberSaveable(key) { mutableStateOf(items.first().id) }
    val spotlight = remember(items, spotlightId) {
        items.firstOrNull { it.id == spotlightId } ?: items.first()
    }
    val rowState = rememberLazyListState()
    SaveFeedPosition(anchor) {
        if (rowState.isScrollInProgress) null else rowState.firstVisibleItemIndex to rowState.firstVisibleItemScrollOffset
    }
    LaunchedEffect(vm.restoreFocusKey, items) {
        items.restoredIndex("$key/swipe", vm.restoreFocusKey)?.let { index ->
            if (!vm.returningToFeed && rowState.layoutInfo.visibleItemsInfo.none { it.index == index }) rowState.scrollToItem(index)
        }
    }
    if (page.needsCursor && !state.refreshing && state.loadMoreError == null) {
        LaunchedEffect(rowState, key, page.positionKey, items.size) {
            snapshotFlow { rowState.layoutInfo.visibleItemsInfo.any { it.index == items.lastIndex } }.first { it }
            vm.loadMore(Mode.HONGGUO, tab.id, retry = true)
        }
    }
    CatalogWindowEffect(vm, key, items, if (page.hasMore) page.nextCursor else "",
        { rowState.layoutInfo.visibleItemsInfo.map { it.index } }) {
        vm.loadMore(Mode.HONGGUO, tab.id, prefetch = it, automatic = true)
    }
    Column(
        modifier = Modifier.fillMaxSize().padding(horizontal = 10.dp),
        verticalArrangement = Arrangement.spacedBy(18.dp),
    ) {
        // Spotlight swipe hero card
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .background(TvColors.surface.copy(alpha = 0.85f), RoundedCornerShape(20.dp))
                .border(1.dp, TvColors.border, RoundedCornerShape(20.dp))
                .padding(20.dp),
            horizontalArrangement = Arrangement.spacedBy(24.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Cover(
                vm.coverUrl(spotlight),
                Modifier
                    .height(216.dp)
                    .aspectRatio(3f / 4f)
                    .clip(RoundedCornerShape(14.dp)),
                maxDecodeWidthPx = 420,
                maxDecodeHeightPx = 560,
            )
            Column(
                modifier = Modifier.weight(1f),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Text(
                    text = "沉浸连刷 · 共 ${items.size}${if (page.hasMore) "+" else ""} 部待刷短剧",
                    style = MaterialTheme.typography.labelLarge,
                    color = LocalAccent.current,
                    fontWeight = FontWeight.SemiBold,
                )
                Text(
                    text = spotlight.title,
                    style = MaterialTheme.typography.headlineMedium,
                    fontWeight = FontWeight.Bold,
                    color = TvColors.text,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                val meta = listOfNotNull(
                    spotlight.score.takeIf { it.isNotBlank() }?.let { "★ $it" },
                    spotlight.totalEpisodes.takeIf { it > 0 }?.let { "全${it}集" },
                    spotlight.badge.takeIf { it.isNotBlank() },
                    spotlight.author.takeIf { it.isNotBlank() },
                ).joinToString("  ·  ")
                if (meta.isNotEmpty()) {
                    Text(meta, style = MaterialTheme.typography.bodyMedium, color = TvColors.textDim, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
                val subText = spotlight.subtitle.trim()
                if (subText.isNotEmpty() && !meta.contains(subText)) {
                    Text(
                        subText,
                        style = MaterialTheme.typography.bodyMedium,
                        color = TvColors.textDim,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                Text(
                    text = "遥控器：播放中按 ↑ / ↓ 切换下一部剧 · 按 → 选集与追剧 · 长按 → 2×倍速",
                    style = MaterialTheme.typography.labelMedium,
                    color = TvColors.textDim,
                )
                Row(
                    modifier = Modifier.padding(top = 4.dp),
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    PillButton(
                        text = "开始沉浸刷剧",
                        leading = "▶",
                        selected = true,
                        onClick = { vm.openShortFeedCard(spotlight, items, key) },
                        onFocus = { if (it) vm.onNonCardContentFocused() },
                    )
                    PillButton(
                        text = "查看剧集详情",
                        onClick = { vm.openDetail(spotlight) },
                        onFocus = { if (it) vm.onNonCardContentFocused() },
                    )
                }
            }
        }

        // Queue preview row
        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            SectionTitle("连刷剧单（按确定键直接从该剧开刷）")
            CompositionLocalProvider(LocalBringIntoViewSpec provides RowPivot) {
                LazyRow(
                    state = rowState,
                    modifier = Modifier.resumeFeedAtTail(state, {
                        rowState.layoutInfo.visibleItemsInfo.any { it.index == items.lastIndex }
                    }) { vm.loadMore(Mode.HONGGUO, tab.id) }.focusRestorer(),
                    horizontalArrangement = Arrangement.spacedBy(16.dp),
                    contentPadding = PaddingValues(vertical = 8.dp, horizontal = 4.dp),
                ) {
                    itemsIndexed(items, key = { i, c -> "hg-swipe:${c.id}:${items.stableSlot(i)}" }) { i, card ->
                        val focusKey = "$key/swipe/${card.id}/${items.stableSlot(i)}"
                        MediaCardView(
                            card = card,
                            aspect = Aspect.PORTRAIT,
                            width = 148.dp,
                            onClick = { vm.openShortFeedCard(card, items, key) },
                            onLongClick = { vm.openCardMenu(card, focusKey, items, key) },
                            onFocused = {
                                spotlightId = card.id
                                vm.onCardFocused(card, focusKey, items, key)
                            },
                            restoreFocus = vm.restoreFocusKey == focusKey || (i == 0 && vm.restoreFocusKey == FOCUS_FIRST),
                            onRestored = { vm.restoreFocusKey = null },
                        )
                    }
                    if (state.loadingMore || state.loadMoreError != null) {
                        item(key = "hg-swipe-more") {
                            Box(
                                modifier = Modifier.height(200.dp).padding(horizontal = 12.dp),
                                contentAlignment = Alignment.Center,
                            ) {
                                if (state.loadingMore) {
                                    Text("加载中…", style = MaterialTheme.typography.bodySmall, color = TvColors.textDim)
                                } else {
                                    PillButton(
                                        text = "重试",
                                        onClick = { vm.loadMore(Mode.HONGGUO, tab.id, retry = true) },
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

internal data class GridEmptyState(
    val message: String,
    val showFanqieLoginActions: Boolean = false,
)

internal fun gridEmptyState(
    mode: Mode,
    tabId: String,
    filter: Map<String, String>,
    fanqieSignedIn: Boolean,
): GridEmptyState {
    if (mode == Mode.FANQIE && tabId == "shelf") {
        val comic = filter["kind"] == "comic"
        return when {
            comic && !fanqieSignedIn -> GridEmptyState(
                message = "还没有同步番茄漫剧收藏。登录番茄小说账号可同步云端漫剧收藏。",
                showFanqieLoginActions = true,
            )
            comic -> GridEmptyState(message = "暂无番茄漫剧收藏")
            !fanqieSignedIn -> GridEmptyState(
                message = "书架还是空的。登录番茄小说账号可同步云端书架与阅读进度。",
                showFanqieLoginActions = true,
            )
            else -> GridEmptyState(message = "这里还没有内容")
        }
    }
    if (mode == Mode.BILI && tabId == "mine" && filter["tab"] == "collections") {
        return GridEmptyState("还没有收藏的合集或订阅夹")
    }
    if (mode == Mode.BILI && tabId == "dynamic") {
        return GridEmptyState(
            message = if (filter["type"] == "video") "暂无关注 UP 主的新视频" else "暂无关注 UP 主的新动态",
        )
    }
    if (mode == Mode.DOUYIN && tabId == "mine") {
        return GridEmptyState(
            message = when (filter["tab"].orEmpty()) {
                "", "following" -> "还没有关注的创作者"
                "likes" -> "还没有喜欢的视频"
                "collect" -> "还没有收藏的视频"
                "mix" -> "还没有收藏的合集"
                "watch_later" -> "稍后再看还是空的"
                "public_posts" -> "没有标记为公开的作品"
                "posts" -> "还没有发布作品"
                else -> "这里还没有内容"
            },
        )
    }
    return GridEmptyState(message = "这里还没有内容")
}

internal fun tabletColumns(width: Dp, cardWidth: Dp, spacing: Dp): Int =
    ((width + spacing) / (cardWidth + spacing)).toInt().coerceAtLeast(1)

internal fun nearGridEnd(lastVisible: Int?, total: Int, columns: Int): Boolean =
    lastVisible != null && total > 0 && lastVisible >= total - columns * 2
