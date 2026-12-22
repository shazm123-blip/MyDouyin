package dev.margbug.mydouyin.tv.ui

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.focusGroup
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.GridItemSpan
import androidx.compose.foundation.lazy.grid.itemsIndexed
import androidx.compose.foundation.lazy.grid.rememberLazyGridState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.runtime.snapshotFlow
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.focusRestorer
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.KeyPhase
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.ui.theme.TvColors
import dev.margbug.mydouyin.tv.ui.theme.TvDims
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull

/** Creator profile header and paginated works grid. */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun CreatorScreen(vm: AppViewModel, blocked: Boolean) {
    val ui = vm.creator ?: return
    val key = vm.feedKey(ui.source, ui.channel)
    val present = vm.feeds[key]
    LaunchedEffect(key, present == null) {
        if (present == null) vm.ensureFeed(ui.source, ui.channel)
    }
    val state = present ?: FeedState(Load.Loading)
    val page = state.load.valueOrNull
    val hero = page?.hero
    val liveCard = page?.shelves?.firstOrNull { it.id == "live" }?.items?.firstOrNull()
    val items = page?.items.orEmpty()
    val firstFocus = remember(key) { FocusRequester() }

    val name = hero?.title?.ifEmpty { null } ?: ui.initialName.ifEmpty { "创作者" }
    val avatarUrl = hero?.let { LocalCoverUrl.current(it) }?.ifEmpty { null }
        ?: ui.initialAvatar.takeIf { it.isNotEmpty() }?.let { vm.client?.imageUrl(it, ui.source) ?: it }.orEmpty()
    val handle = hero?.extra?.get("handle")?.jsonPrimitive?.contentOrNull.orEmpty()
    val place = hero?.extra?.get("place")?.jsonPrimitive?.contentOrNull.orEmpty()
    val signature = hero?.extra?.get("signature")?.jsonPrimitive?.contentOrNull.orEmpty()
    val followers = hero?.extra?.get("followers")?.jsonPrimitive?.longOrNull ?: 0L
    val liked = hero?.extra?.get("liked")?.jsonPrimitive?.longOrNull ?: 0L
    val works = hero?.extra?.get("works")?.jsonPrimitive?.intOrNull ?: 0
    val canFollow = hero?.extra?.get("canFollow")?.jsonPrimitive?.booleanOrNull == true
    val followed = ui.followedOverride ?: hero?.extra?.get("followed")?.jsonPrimitive?.booleanOrNull ?: false

    val statLine = formatCreatorStats(followers, liked, works).ifEmpty { ui.initialSubtitle }
    val identityLine = listOfNotNull(
        handle.takeIf { it.isNotEmpty() },
        place.takeIf { it.isNotEmpty() }?.let { "IP属地：$it" },
    ).joinToString("  ·  ")

    val aspect = if (ui.source.vertical) Aspect.VERTICAL else Aspect.LANDSCAPE

    Box(
        Modifier.fillMaxSize().background(TvColors.ground)
            .focusProperties { onEnter = { if (blocked) cancelFocusChange() } }
            .focusGroup(),
    ) {
        Box(Modifier.fillMaxSize().padding(horizontal = TvDims.overscanH, vertical = TvDims.overscanV)) {
            val columns = if (aspect == Aspect.LANDSCAPE) 4 else 6
            val grid = androidx.compose.runtime.key(state.visit) { rememberLazyGridState() }
            LaunchedEffect(vm.restoreFocusKey, items) {
                items.restoredIndex("$key/creator", vm.restoreFocusKey)?.let { index ->
                    val target = index + 1 // creator header
                    if (grid.layoutInfo.visibleItemsInfo.none { it.index == target }) grid.scrollToItem(target)
                }
            }
            if (ui.source == Mode.YOUTUBE && page != null) {
                CatalogWindowRangeEffect(vm, key, items, page.nextCursor, { visibleGridRange(grid.layoutInfo.visibleItemsInfo, items.size, indexOffset = 1) }) {
                    vm.loadMore(ui.source, ui.channel, prefetch = it, automatic = true)
                }
            } else {
                if (page != null && !state.refreshing && page.hasMore && state.loadMoreError == null && items.size < columns * 3) {
                    LaunchedEffect(key, page.nextCursor) { vm.loadMore(ui.source, ui.channel, automatic = true) }
                }
                if (page != null && !state.refreshing && page.hasMore && state.loadMoreError == null) {
                    LaunchedEffect(grid, key, page.nextCursor, columns, items.size) {
                        snapshotFlow {
                            val layout = grid.layoutInfo
                            val lastItemIndex = layout.visibleItemsInfo.lastOrNull()?.index
                            val offset = 1 // header span item
                            val cardIndex = lastItemIndex?.let { it - offset }
                            nearGridEnd(cardIndex, items.size, columns)
                        }.collect { nearEnd ->
                            if (nearEnd) vm.loadMore(ui.source, ui.channel, automatic = true)
                        }
                    }
                }
            }
            TvPivotGrid(
                columns = GridCells.Fixed(columns),
                state = grid,
                modifier = Modifier.fillMaxSize().trackBrowseInput(vm, key).resumeFeedAtTail(state, {
                    grid.layoutInfo.visibleItemsInfo.any { it.index >= items.size + 1 - columns }
                }) { vm.loadMore(ui.source, ui.channel) }.focusRestorer(),
                contentPadding = PaddingValues(start = 10.dp, end = 10.dp, top = 12.dp, bottom = 120.dp),
                horizontalArrangement = Arrangement.spacedBy(16.dp),
                verticalArrangement = Arrangement.spacedBy(16.dp),
                pivot = 0.38f,
            ) {
                    item(key = "creator-header", span = { GridItemSpan(maxLineSpan) }) {
                        CreatorHeader(
                            name = name,
                            avatarUrl = avatarUrl,
                            identityLine = identityLine,
                            statLine = statLine,
                            signature = signature,
                            canFollow = canFollow,
                            followed = followed,
                            followBusy = ui.followBusy,
                            liveCard = liveCard,
                            worksCount = items.size,
                            hasMore = page?.hasMore == true,
                            firstFocus = if (items.isEmpty()) firstFocus else null,
                            onToggleFollow = vm::toggleCreatorFollow,
                            onOpenLive = { card -> vm.openCard(card, listOf(card)) },
                        )
                    }
                    when (val load = state.load) {
                        Load.Loading -> item(key = "creator-loading", span = { GridItemSpan(maxLineSpan) }) {
                            StatusMessage("正在加载创作者作品…")
                        }
                        is Load.Failed -> item(key = "creator-error", span = { GridItemSpan(maxLineSpan) }) {
                            ErrorPane(vm, load.error, autoFocus = true, retry = vm::reloadCreator)
                        }
                        is Load.Ready -> {
                            if (items.isEmpty()) {
                                item(key = "creator-empty", span = { GridItemSpan(maxLineSpan) }) {
                                    StatusMessage("该用户暂无可播放的视频作品")
                                }
                            } else {
                                itemsIndexed(items, key = { i, c -> "${c.source.id}:${c.id}:${items.stableSlot(i)}" }) { i, card ->
                                    val focusKey = "$key/creator/${card.id}/${items.stableSlot(i)}"
                                    MediaCardView(
                                        card = card,
                                        aspect = aspect,
                                        width = null,
                                        modifier = if (i == 0) Modifier.focusRequester(firstFocus) else Modifier,
                                        onClick = { vm.openCard(card, items, key) },
                                        onLongClick = { vm.openCardMenu(card, focusKey, items, key) },
                                        onFocused = {
                                            vm.onCardFocused(card, focusKey, items, key)
                                            if (ui.source != Mode.YOUTUBE && nearGridEnd(i, items.size, columns)) vm.loadMore(ui.source, ui.channel)
                                        },
                                        restoreFocus = vm.restoreFocusKey == focusKey,
                                        onRestored = { vm.restoreFocusKey = null },
                                    )
                                }
                                if (load.value.hasMore || load.value.needsCursor || state.loadingMore || state.loadMoreError != null) {
                                    item(key = "creator-more", span = { GridItemSpan(maxLineSpan) }) {
                                        Box(Modifier.fillMaxWidth().padding(vertical = 12.dp), contentAlignment = Alignment.Center) {
                                            when {
                                                state.loadingMore ->
                                                    Text("正在加载更多作品…", style = MaterialTheme.typography.bodyMedium, color = TvColors.textDim)
                                                state.loadMoreError != null ->
                                                    PillButton("重试加载作品", { vm.loadMore(ui.source, ui.channel, retry = true) })
                                                else ->
                                                    if (!state.refreshing) PageBoundary(load.value.nextCursor) {
                                                        vm.loadMore(ui.source, ui.channel, retry = load.value.needsCursor)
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
    }

    LaunchedEffect(key, items.isNotEmpty(), blocked) {
        if (!blocked && vm.restoreFocusKey == null) {
            withFrameNanos { }
            runCatching { firstFocus.requestFocus() }
        }
    }
}

@Composable
private fun CreatorHeader(
    name: String,
    avatarUrl: String,
    identityLine: String,
    statLine: String,
    signature: String,
    canFollow: Boolean,
    followed: Boolean,
    followBusy: Boolean,
    liveCard: MediaCard?,
    worksCount: Int,
    hasMore: Boolean,
    firstFocus: FocusRequester?,
    onToggleFollow: () -> Unit,
    onOpenLive: (MediaCard) -> Unit,
) {
    Column(Modifier.fillMaxWidth().padding(bottom = 8.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Row(
            Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(16.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Cover(
                avatarUrl,
                Modifier.size(76.dp).clip(CircleShape),
                maxDecodeWidthPx = 192,
                maxDecodeHeightPx = 192,
            )
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(name, style = MaterialTheme.typography.headlineSmall, color = TvColors.text, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                if (identityLine.isNotEmpty()) {
                    Text(identityLine, style = MaterialTheme.typography.bodySmall, color = TvColors.textFaint, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                }
                if (statLine.isNotEmpty()) {
                    Text(statLine, style = MaterialTheme.typography.bodyMedium, color = TvColors.textDim, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                }
                if (signature.isNotEmpty()) {
                    Text(signature, style = MaterialTheme.typography.bodySmall, color = TvColors.textDim, maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
            }
        }
        val hasActions = canFollow || liveCard != null
        if (hasActions) {
            Row(horizontalArrangement = Arrangement.spacedBy(10.dp), modifier = Modifier.focusRestorer()) {
                if (liveCard != null) {
                    val liveMod = if (firstFocus != null) Modifier.focusRequester(firstFocus) else Modifier
                    PillButton("● 正在直播 · 进入直播间", { onOpenLive(liveCard) }, liveMod, selected = true)
                }
                if (canFollow) {
                    val followMod = if (firstFocus != null && liveCard == null) Modifier.focusRequester(firstFocus) else Modifier
                    val label = when {
                        followBusy -> "处理中…"
                        followed -> "已关注"
                        else -> "+ 关注"
                    }
                    PillButton(label, onToggleFollow, followMod, selected = followed)
                }
            }
        }
        if (worksCount > 0) {
            val suffix = if (hasMore) "+" else ""
            SectionTitle("作品 · $worksCount$suffix", Modifier.padding(top = 4.dp))
        }
    }
}

internal fun formatCreatorStats(followers: Int, liked: Int, works: Int): String =
    formatCreatorStats(followers.toLong(), liked.toLong(), works)

internal fun formatCreatorStats(followers: Long, liked: Long, works: Int): String = listOfNotNull(
    followers.takeIf { it > 0L }?.let { "${formatCountCN(it)} 粉丝" },
    liked.takeIf { it > 0L }?.let { "${formatCountCN(it)} 获赞" },
    works.takeIf { it > 0 }?.let { "$it 作品" },
).joinToString("  ·  ")
