package dev.margbug.mydouyin.tv.ui

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.focusRestorer
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.SearchResponse
import dev.margbug.mydouyin.tv.core.SearchSection
import dev.margbug.mydouyin.tv.core.isUserCard
import dev.margbug.mydouyin.tv.ui.theme.LocalAccent
import dev.margbug.mydouyin.tv.ui.theme.TvColors
import dev.margbug.mydouyin.tv.ui.theme.TvIcons

private val LETTER_KEYS = ("ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789").map { it.toString() }
private val LETTER_KEY_ROWS = LETTER_KEYS.chunked(6)
private val T9_DIGIT_ROWS = listOf(listOf("1", "2", "3"), listOf("4", "5", "6"), listOf("7", "8", "9"))

/**
 * Apple TV two-stage full-width search:
 * Stage 1 (input): compact T9 / A–Z keypad + spacious multi-column trending/recent candidates.
 * Stage 2 (results): keyboard auto-collapses so results expand to 100% full width; 1-click re-open keyboard.
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun SearchPane(vm: AppViewModel) {
    val s = vm.search
    val locked = s.lockedMode
    val lockedInfo = locked?.let { vm.modeInfo(it) }
    val firstKeyFocus = remember { FocusRequester() }
    val queryBoxFocus = remember { FocusRequester() }
    val resultsFocus = remember { FocusRequester() }
    val keyboardOpen = s.keyboardOpen

    // Result loading and pagination must not dismiss an active picker or steal its focus.
    val resultsReady = s.submission?.load is Load.Ready
    LaunchedEffect(locked, s.layout, keyboardOpen) {
        if (!keyboardOpen) {
            withFrameNanos { }
            if (resultsReady) {
                if (!resultsFocus.requestFocusSafely()) queryBoxFocus.requestFocusSafely()
            } else {
                queryBoxFocus.requestFocusSafely()
            }
        } else if (s.picking == null) {
            repeat(3) {
                withFrameNanos { }
                if (vm.search.picking != null) return@LaunchedEffect
                if (firstKeyFocus.requestFocusSafely()) return@LaunchedEffect
            }
        }
    }
    LaunchedEffect(resultsReady) {
        if (!keyboardOpen && resultsReady) {
            withFrameNanos { }
            resultsFocus.requestFocusSafely()
        }
    }
    val submission = s.submission
    val query = submission?.query ?: s.text.trim()

    Column(Modifier.fillMaxSize().padding(top = 6.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        // Unified top search bar
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(10.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            if (lockedInfo != null) {
                Text(modeSearchButtonLabel(lockedInfo), style = MaterialTheme.typography.titleLarge, color = TvColors.text)
                Text(
                    "仅当前平台",
                    style = MaterialTheme.typography.labelSmall,
                    color = LocalAccent.current,
                    modifier = Modifier
                        .background(LocalAccent.current.copy(alpha = 0.2f), RoundedCornerShape(50))
                        .padding(horizontal = 10.dp, vertical = 4.dp),
                )
            } else {
                Text("全局搜索", style = MaterialTheme.typography.titleLarge, color = TvColors.text)
            }
            // Query display box (clickable to re-open keyboard in Stage 2)
            var queryFocused by remember { mutableStateOf(false) }
            TvSurface(
                onClick = {
                    if (keyboardOpen && s.picking == null) firstKeyFocus.requestFocusSafely()
                    else vm.setKeyboardOpen(true)
                },
                modifier = Modifier.weight(1f).focusRequester(queryBoxFocus),
                shape = RoundedCornerShape(10.dp),
                container = TvColors.surface,
                focusedContainer = TvColors.focusFill,
                focusScale = 1.0f,
                onFocus = {
                    queryFocused = it
                    if (it) vm.onNonCardContentFocused()
                },
            ) {
                Text(
                    text = s.text.ifEmpty {
                        submission?.query?.takeIf { it.isNotBlank() }
                            ?: if (lockedInfo != null) "搜索 ${lockedInfo.label}（${if (s.layout == KeyboardLayout.T9) "按数字键选首字母" else "输入首字母或英文"}）"
                            else if (s.layout == KeyboardLayout.T9) "按数字键选首字母，或用手机扫码输入"
                            else "输入拼音首字母或英文，或用手机扫码输入"
                    },
                    style = MaterialTheme.typography.titleMedium,
                    color = when {
                        queryFocused -> TvColors.focusText
                        s.text.isEmpty() && submission == null -> TvColors.textFaint
                        else -> TvColors.text
                    },
                    maxLines = 1,
                    softWrap = false,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp),
                )
            }
            if (submission != null) {
                PillButton(
                    text = if (keyboardOpen) "收起键盘" else "修改关键词",
                    onClick = { vm.setKeyboardOpen(!keyboardOpen) },
                    selected = !keyboardOpen,
                    onFocus = { if (it) vm.onNonCardContentFocused() },
                )
            }
            if (locked == null) {
                SearchScopeButton(query, submission, vm::submitSearch)
            }
            PillButton("手机输入", vm::openPhoneRemote, leadingIcon = TvIcons.QrCode2, onFocus = { if (it) vm.onNonCardContentFocused() })
            if (lockedInfo != null) {
                PillButton(
                    "返回${lockedInfo.label}",
                    { vm.exitModeSearch() },
                    leading = "‹",
                    onFocus = { if (it) vm.onNonCardContentFocused() },
                )
            }
        }

        if (keyboardOpen || submission == null) {
            // Stage 1: Compact keypad + spacious multi-column trending/recent candidate pills
            Row(Modifier.weight(1f).fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(24.dp)) {
                Column(Modifier.width(268.dp).focusRestorer(firstKeyFocus), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    if (s.layout == KeyboardLayout.T9) {
                        T9Keypad(vm, s.picking, firstKeyFocus)
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            PillButton("A–Z", vm::toggleKeyboard, onFocus = { if (it) vm.onNonCardContentFocused() })
                            PillButton("搜索", { vm.submitSearch(s.text) }, selected = true, leadingIcon = TvIcons.Search, onFocus = { if (it) vm.onNonCardContentFocused() })
                            if (submission != null) {
                                PillButton("查看结果", { vm.setKeyboardOpen(false) }, onFocus = { if (it) vm.onNonCardContentFocused() })
                            }
                        }
                    } else {
                        LetterKeypad(vm, firstKeyFocus)
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            PillButton(
                                "⌫",
                                vm::backspace,
                                modifier = Modifier.semantics { contentDescription = "退格删除" },
                                onFocus = { if (it) vm.onNonCardContentFocused() },
                            )
                            PillButton("清空", vm::clearInput, onFocus = { if (it) vm.onNonCardContentFocused() })
                            PillButton("T9", vm::toggleKeyboard, onFocus = { if (it) vm.onNonCardContentFocused() })
                        }
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            PillButton("搜索", { vm.submitSearch(s.text) }, selected = true, leadingIcon = TvIcons.Search, onFocus = { if (it) vm.onNonCardContentFocused() })
                            if (submission != null) {
                                PillButton("查看结果", { vm.setKeyboardOpen(false) }, onFocus = { if (it) vm.onNonCardContentFocused() })
                            }
                        }
                    }
                }
                val candidates = remember(s.text, s.suggest) { s.candidates() }
                val candidateRows = remember(candidates) { candidates.chunked(3) }
                LazyColumn(
                    Modifier.weight(1f).fillMaxHeight().focusRestorer(),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                    contentPadding = PaddingValues(start = 8.dp, end = 8.dp, top = 4.dp, bottom = 48.dp),
                ) {
                    item(key = "cand-header") {
                        Row(
                            Modifier.fillMaxWidth().padding(bottom = 4.dp),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(
                                if (s.text.isNotEmpty()) "猜你想搜" else if (s.suggest.hot.isEmpty()) "最近搜索" else "热搜与最近",
                                style = MaterialTheme.typography.titleMedium,
                                color = TvColors.textDim,
                            )
                            if (s.suggest.recent.isNotEmpty()) {
                                var confirmClearRecent by remember { mutableStateOf(false) }
                                PillButton(
                                    if (confirmClearRecent) "确认清空搜索历史" else "清空最近搜索",
                                    {
                                        if (confirmClearRecent) {
                                            confirmClearRecent = false
                                            vm.deleteRecent("")
                                        } else {
                                            confirmClearRecent = true
                                        }
                                    },
                                    selected = confirmClearRecent,
                                    onFocus = {
                                        if (it) vm.onNonCardContentFocused()
                                        else confirmClearRecent = false
                                    },
                                )
                            }
                        }
                    }
                    if (candidateRows.isEmpty()) {
                        item(key = "cand-empty") {
                            StatusMessage(
                                if (lockedInfo != null) "输入关键词搜索 ${lockedInfo.label}，或用手机扫码输入"
                                else "输入关键词跨平台聚搜，或用手机扫码输入",
                            )
                        }
                    } else {
                        itemsIndexed(candidateRows, key = { rowIdx, row -> "cand-row:$rowIdx:${row.first()}" }) { _, rowWords ->
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                rowWords.forEach { word ->
                                    val recent = word in s.suggest.recent
                                    PillButton(
                                        text = word,
                                        onClick = { vm.submitSearch(word) },
                                        modifier = Modifier.weight(1f),
                                        leading = if (recent) "↺" else if (word in s.suggest.hot) "🔥" else null,
                                        onFocus = { if (it) vm.onNonCardContentFocused() },
                                    )
                                }
                                repeat(3 - rowWords.size) {
                                    Spacer(Modifier.weight(1f))
                                }
                            }
                        }
                    }
                }
            }
        } else {
            // Stage 2: 100% full-width results showcase
            Box(Modifier.weight(1f).fillMaxWidth()) {
                when (val r = submission.load) {
                    Load.Loading -> StatusMessage("正在搜索「${submission.query}」…")
                    is Load.Failed -> ErrorPane(vm, r.error, retry = vm::retrySearch)
                    is Load.Ready -> BoxWithConstraints(Modifier.fillMaxSize()) {
                        val listWidth = maxWidth
                        val resultList = rememberLazyListState()
                        if (submission.mode == Mode.YOUTUBE) {
                            r.value.sections.firstOrNull { it.source == Mode.YOUTUBE }?.let {
                                YouTubeSearchGrid(vm, resultList, it, submission.query, listWidth)
                            }
                        }
                        TvPivotColumn(
                            modifier = Modifier.fillMaxSize().focusRequester(resultsFocus).focusRestorer(),
                            state = resultList,
                            verticalArrangement = Arrangement.spacedBy(18.dp),
                            contentPadding = PaddingValues(top = 4.dp, bottom = 120.dp),
                        ) {
                            searchResultItems(vm, submission, r.value, listWidth, gridInset = 10.dp)
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun SearchScopeButton(query: String, submission: SearchSubmission?, submit: (String, Boolean) -> Unit) {
    if (query.isEmpty()) return
    val all = submission != null && submission.query == query && submission.mode == null
    PillButton(if (all) "仅搜索当前模式" else "在所有来源中搜索", { submit(query, !all) })
}

internal fun sectionGridAspect(section: SearchSection): Aspect {
    val counts = section.items.groupingBy {
        if (it.source.vertical || it.isVertical) Aspect.VERTICAL else it.aspect
    }.eachCount()
    val landscape = counts[Aspect.LANDSCAPE] ?: 0
    if (landscape * 2 >= section.items.size) return Aspect.LANDSCAPE
    return counts.filterKeys { it != Aspect.LANDSCAPE }.maxBy { it.value }.key
}

internal fun searchGridColumns(availableWidth: Dp, aspect: Aspect): Int {
    val spacing = 12.dp
    val targetWidth = if (aspect == Aspect.LANDSCAPE) 160.dp else 104.dp
    val cols = tabletColumns((availableWidth - 12.dp).coerceAtLeast(targetWidth), targetWidth, spacing)
    return cols.coerceIn(2, if (aspect == Aspect.LANDSCAPE) 4 else 5)
}

internal fun nearRowEnd(lastVisible: Int?, total: Int): Boolean =
    lastVisible != null && total > 0 && lastVisible >= total - 3

private fun SearchSection.renderAsGrid(singleMode: Boolean): Boolean =
    singleMode && kind != "user" && kind != "live"

private fun LazyListScope.searchResultItems(
    vm: AppViewModel,
    submission: SearchSubmission,
    result: SearchResponse,
    availableWidth: Dp,
    gridInset: Dp = 4.dp,
) {
    val scope = submission.mode?.let { vm.modeInfo(it).label } ?: "所有来源"
    val singleMode = submission.mode != null
    val hongguo = submission.mode == Mode.HONGGUO
    val list = hongguo && vm.hongguoList
    item(key = "search-header") {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(
                "「${submission.query}」的结果 · $scope",
                style = MaterialTheme.typography.titleLarge,
                color = TvColors.text,
                modifier = Modifier.weight(1f),
            )
            if (hongguo) HongguoLayoutButton(vm)
        }
    }
    result.sections.forEach { section ->
        val secKey = section.sectionKey
        val loadingMore = secKey in submission.loadingMoreKeys
        val countSuffix = if (section.nextCursor.isNotEmpty()) "+" else ""
        item(key = "sec-title:$secKey") {
            SectionTitle("${section.label} · ${section.items.size}$countSuffix", Modifier.padding(top = 4.dp, bottom = 2.dp))
            if (section.source == Mode.TVBOX && vm.settings.tvboxLocalT3) {
                T3Diagnostics(section.localType3, section.skippedType3)
            }
        }
        if (section.items.isEmpty()) {
            if (singleMode && section.error.isEmpty()) {
                item(key = "sec-empty:$secKey") {
                    Text("没有找到相关结果", style = MaterialTheme.typography.bodyMedium, color = TvColors.textDim)
                }
            }
        } else if (section.kind == "user") {
            item(key = "sec-users:$secKey") {
                LazyRow(
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                    contentPadding = PaddingValues(vertical = 8.dp, horizontal = 10.dp),
                    modifier = Modifier.focusRestorer(),
                ) {
                    itemsIndexed(section.items, key = { idx, it -> "${it.source.id}:${it.id}:${section.items.stableSlot(idx)}" }) { idx, card ->
                        val focusKey = "search/$secKey/user/${card.id}/${section.items.stableSlot(idx)}"
                        UserCardView(
                            card = card,
                            onClick = { vm.openCard(card, section.items) },
                            onFocused = { vm.onCardFocused(card, focusKey, section.items, null) },
                        )
                    }
                }
            }
        } else if (section.renderAsGrid(singleMode)) {
            val sectionAspect = if (hongguo) Aspect.PORTRAIT else sectionGridAspect(section)
            val columns = if (hongguo) {
                hongguoColumns(availableWidth - gridInset * 2, list)
            } else searchGridColumns(availableWidth, sectionAspect)
            val rowCount = (section.items.size + columns - 1) / columns
            val qKey = searchQueueFeedKey(submission.query, secKey)
            items(count = rowCount, key = { rowIndex -> "sec-grid:$secKey:$rowIndex:${section.items[rowIndex * columns].id}" }) { rowIndex ->
                val start = rowIndex * columns
                val end = (start + columns).coerceAtMost(section.items.size)
                Row(
                    Modifier.fillMaxWidth().padding(horizontal = gridInset),
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    for (flatIndex in start until end) {
                        val card = section.items[flatIndex]
                        val focusKey = "search/$secKey/grid/${card.id}/${section.items.stableSlot(flatIndex)}"
                        MediaCardView(
                            card = card,
                            aspect = sectionAspect,
                            width = null,
                            compactRow = list,
                            modifier = Modifier.weight(1f),
                            onClick = { vm.openCard(card, section.items, qKey) },
                            onLongClick = { vm.openCardMenu(card, focusKey, section.items, qKey) },
                            onFocused = {
                                vm.onCardFocused(card, focusKey, section.items, qKey)
                                if (section.source != Mode.YOUTUBE && section.nextCursor.isNotEmpty() && nearGridEnd(flatIndex, section.items.size, columns)) {
                                    vm.loadMoreSearch(section)
                                }
                            },
                            restoreFocus = vm.restoreFocusKey == focusKey,
                            onRestored = { vm.restoreFocusKey = null },
                        )
                    }
                    repeat(columns - (end - start)) {
                        Spacer(Modifier.weight(1f))
                    }
                }
            }
            if (section.error.isEmpty() && (section.nextCursor.isNotEmpty() || loadingMore)) {
                item(key = "sec-more:$secKey") {
                    Box(Modifier.fillMaxWidth().padding(vertical = 8.dp), contentAlignment = Alignment.Center) {
                        if (loadingMore) {
                            Text("正在加载更多…", style = MaterialTheme.typography.bodyMedium, color = TvColors.textDim)
                        } else {
                            PageBoundary(section.nextCursor) { vm.loadMoreSearch(section) }
                        }
                    }
                }
            }
        } else {
            item(key = "sec-row:$secKey") {
                SearchHorizontalRow(vm, submission.query, section, loadingMore)
            }
        }
        if (section.error.isNotEmpty()) {
            item(key = "sec-err:$secKey") {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        section.error,
                        style = MaterialTheme.typography.bodyMedium,
                        color = TvColors.textDim,
                    )
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        if (section.errorCode == "need_login") {
                            PillButton("登录", { vm.startLogin(section.source) })
                        } else if (section.errorCode == NEED_LOCAL_T3) {
                            PillButton("本机解析 T3", { vm.enableLocalT3(vm::retrySearch) })
                        }
                        if (loadingMore) {
                            Text("正在加载更多…", color = TvColors.textDim)
                        } else {
                            PillButton("重试加载", {
                                if (section.nextCursor.isEmpty() || section.errorCode == "cursor_expired") vm.retrySearch()
                                else vm.loadMoreSearch(section, retry = true)
                            })
                        }
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun SearchHorizontalRow(
    vm: AppViewModel,
    query: String,
    section: SearchSection,
    loadingMore: Boolean,
) {
    val rowState = rememberLazyListState()
    val qKey = searchQueueFeedKey(query, section.sectionKey)
    LaunchedEffect(vm.restoreFocusKey, section.items) {
        section.items.restoredIndex("search/${section.sectionKey}/row", vm.restoreFocusKey)?.let { index ->
            if (rowState.layoutInfo.visibleItemsInfo.none { it.index == index }) rowState.scrollToItem(index)
        }
    }
    if (section.source == Mode.YOUTUBE) {
        CatalogWindowEffect(
            vm,
            qKey,
            section.items,
            section.nextCursor,
            { rowState.layoutInfo.visibleItemsInfo.map { it.index } },
        ) {
            vm.loadMoreSearch(section, prefetch = it)
        }
    } else if (section.nextCursor.isNotEmpty() && section.error.isEmpty()) {
        LaunchedEffect(rowState, section.sectionKey, section.nextCursor, section.items.size) {
            snapshotFlow {
                nearRowEnd(rowState.layoutInfo.visibleItemsInfo.lastOrNull()?.index, section.items.size)
            }.collect { nearEnd ->
                if (nearEnd) vm.loadMoreSearch(section)
            }
        }
    }
    LazyRow(
        state = rowState,
        horizontalArrangement = Arrangement.spacedBy(14.dp),
        contentPadding = PaddingValues(vertical = 8.dp, horizontal = 10.dp),
        verticalAlignment = Alignment.Top,
        modifier = Modifier.focusRestorer(),
    ) {
        itemsIndexed(section.items, key = { index, c -> "${c.source.id}:${c.id}:${section.items.stableSlot(index)}" }) { index, card ->
            val focusKey = "search/${section.sectionKey}/row/${card.id}/${section.items.stableSlot(index)}"
            if (card.isUserCard) {
                UserCardView(
                    card = card,
                    onClick = { vm.openCard(card, section.items) },
                    onFocused = { vm.onCardFocused(card, focusKey, section.items, qKey) },
                )
            } else {
                val aspect = if (card.source.vertical || card.isVertical) Aspect.VERTICAL else card.aspect
                MediaCardView(
                    card = card,
                    aspect = aspect,
                    onClick = { vm.openCard(card, section.items, qKey) },
                    onLongClick = { vm.openCardMenu(card, focusKey, section.items, qKey) },
                    width = if (aspect == Aspect.LANDSCAPE) 160.dp else 104.dp,
                    onFocused = {
                        vm.onCardFocused(card, focusKey, section.items, qKey)
                        if (section.source != Mode.YOUTUBE && section.nextCursor.isNotEmpty() && nearRowEnd(index, section.items.size)) {
                            vm.loadMoreSearch(section)
                        }
                    },
                    restoreFocus = vm.restoreFocusKey == focusKey,
                    onRestored = { vm.restoreFocusKey = null },
                )
            }
        }
        if (section.error.isEmpty() && (section.nextCursor.isNotEmpty() || loadingMore)) {
            item(key = "row-more:${section.sectionKey}") {
                Box(Modifier.padding(top = 48.dp, end = 8.dp), contentAlignment = Alignment.Center) {
                    if (loadingMore) {
                        Text("加载中…", style = MaterialTheme.typography.bodySmall, color = TvColors.textDim)
                    } else {
                        PageBoundary(section.nextCursor) { vm.loadMoreSearch(section) }
                    }
                }
            }
        }
    }
}

@Composable
private fun UserCardView(card: MediaCard, onClick: () -> Unit, onFocused: (() -> Unit)? = null) {
    val coverUrl = rememberCoverUrl(card)
    var focused by remember { mutableStateOf(false) }
    TvSurface(
        onClick = onClick,
        onFocus = {
            focused = it
            if (it) onFocused?.invoke()
        },
        modifier = Modifier.width(176.dp),
        shape = RoundedCornerShape(14.dp),
    ) {
        Row(
            Modifier.fillMaxWidth().padding(horizontal = 10.dp, vertical = 10.dp),
            horizontalArrangement = Arrangement.spacedBy(10.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Box(Modifier.size(48.dp)) {
                Cover(coverUrl, Modifier.fillMaxSize().clip(CircleShape), maxDecodeWidthPx = 128, maxDecodeHeightPx = 128)
                if (card.badge.isNotEmpty()) {
                    Text(
                        card.badge,
                        style = MaterialTheme.typography.labelSmall,
                        color = Color.White,
                        maxLines = 1,
                        softWrap = false,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.align(Alignment.BottomCenter)
                            .background(TvColors.danger, RoundedCornerShape(4.dp))
                            .padding(horizontal = 4.dp, vertical = 1.dp),
                    )
                }
            }
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(
                    card.title,
                    style = MaterialTheme.typography.titleSmall,
                    color = if (focused) TvColors.focusText else TvColors.text,
                    maxLines = 1,
                    softWrap = false,
                    overflow = TextOverflow.Ellipsis,
                )
                if (card.subtitle.isNotEmpty()) {
                    Text(
                        card.subtitle,
                        style = MaterialTheme.typography.bodySmall,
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

@Composable
private fun LetterKeypad(vm: AppViewModel, firstKeyFocus: FocusRequester) {
    val minKey = if (LocalIsTv.current) 37.dp else 44.dp
    LETTER_KEY_ROWS.forEach { row ->
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            row.forEach { k ->
                var keyFocused by remember { mutableStateOf(false) }
                TvSurface(
                    onClick = { vm.pressKey(k) },
                    onFocus = {
                        keyFocused = it
                        if (it) vm.onNonCardContentFocused()
                    },
                    modifier = Modifier
                        .defaultMinSize(minWidth = minKey, minHeight = minKey)
                        .then(if (k == "A") Modifier.focusRequester(firstKeyFocus) else Modifier),
                    shape = RoundedCornerShape(8.dp),
                ) {
                    Text(k, style = MaterialTheme.typography.titleSmall, color = if (keyFocused) TvColors.focusText else TvColors.text, modifier = Modifier.align(Alignment.Center).padding(horizontal = 6.dp, vertical = 4.dp))
                }
            }
        }
    }
}

/**
 * Nine-key pad. A lettered key opens a picker over the pad with its letters and digit; OK types the
 * focused one, Back cancels ([AppViewModel.backInsidePage]), and focus goes back to the key either way.
 */
@Composable
private fun T9Keypad(vm: AppViewModel, picking: String?, firstKeyFocus: FocusRequester) {
    val keyFocus = remember(firstKeyFocus) {
        T9.KEYS.keys.associateWith { k -> if (k == "1") firstKeyFocus else FocusRequester() }
    }
    val firstOption = remember { FocusRequester() }
    var returnTo by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(picking) {
        if (picking != null) {
            returnTo = picking
            repeat(3) {
                if (runCatching { firstOption.requestFocus() }.getOrDefault(false)) return@LaunchedEffect
                withFrameNanos { }
            }
        } else {
            returnTo?.let { runCatching { keyFocus.getValue(it).requestFocus() } }
            returnTo = null
        }
    }
    BackHandler(enabled = picking != null) { vm.cancelPick() }
    Box {
        Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
            T9_DIGIT_ROWS.forEach { row ->
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    row.forEach { k ->
                        var keyFocused by remember { mutableStateOf(false) }
                        TvSurface(
                            onClick = { vm.pressKey(k) },
                            onFocus = {
                                keyFocused = it
                                if (it) vm.onNonCardContentFocused()
                            },
                            modifier = Modifier.width(82.dp).heightIn(min = 54.dp).focusRequester(keyFocus.getValue(k))
                                .focusProperties { canFocus = picking == null },
                            shape = RoundedCornerShape(8.dp),
                        ) {
                            Column(Modifier.fillMaxWidth().padding(vertical = 6.dp), verticalArrangement = Arrangement.Center, horizontalAlignment = Alignment.CenterHorizontally) {
                                Text(k, style = MaterialTheme.typography.titleSmall, color = if (keyFocused) TvColors.focusText else TvColors.text)
                                Text(T9.KEYS[k].orEmpty(), style = MaterialTheme.typography.labelSmall, color = if (keyFocused) TvColors.focusText.copy(alpha = 0.78f) else TvColors.textDim)
                            }
                        }
                    }
                }
            }
            // Bottom row: standard phone/remote keypad geometry with 0 centered under 8.
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                var bsFocused by remember { mutableStateOf(false) }
                TvSurface(
                    onClick = vm::backspace,
                    onFocus = {
                        bsFocused = it
                        if (it) vm.onNonCardContentFocused()
                    },
                    modifier = Modifier
                        .width(82.dp)
                        .heightIn(min = 54.dp)
                        .semantics { contentDescription = "退格删除" }
                        .focusProperties { canFocus = picking == null },
                    shape = RoundedCornerShape(8.dp),
                ) {
                    Text("⌫", style = MaterialTheme.typography.titleMedium, color = if (bsFocused) TvColors.focusText else TvColors.text, modifier = Modifier.align(Alignment.Center))
                }
                var zeroFocused by remember { mutableStateOf(false) }
                TvSurface(
                    onClick = { vm.pressKey("0") },
                    onFocus = {
                        zeroFocused = it
                        if (it) vm.onNonCardContentFocused()
                    },
                    modifier = Modifier.width(82.dp).heightIn(min = 54.dp).focusRequester(keyFocus.getValue("0"))
                        .focusProperties { canFocus = picking == null },
                    shape = RoundedCornerShape(8.dp),
                ) {
                    Text("0", style = MaterialTheme.typography.titleSmall, color = if (zeroFocused) TvColors.focusText else TvColors.text, modifier = Modifier.align(Alignment.Center))
                }
                var clrFocused by remember { mutableStateOf(false) }
                TvSurface(
                    onClick = vm::clearInput,
                    onFocus = {
                        clrFocused = it
                        if (it) vm.onNonCardContentFocused()
                    },
                    modifier = Modifier.width(82.dp).heightIn(min = 54.dp).focusProperties { canFocus = picking == null },
                    shape = RoundedCornerShape(8.dp),
                ) {
                    Text("清空", style = MaterialTheme.typography.labelLarge, color = if (clrFocused) TvColors.focusText else TvColors.textDim, modifier = Modifier.align(Alignment.Center))
                }
            }
        }
        if (picking != null) {
            Column(
                Modifier.matchParentSize().background(TvColors.ground.copy(alpha = 0.92f), RoundedCornerShape(12.dp)),
                verticalArrangement = Arrangement.Center,
                horizontalAlignment = Alignment.CenterHorizontally,
            ) {
                Text("按键 $picking · 选一个字符", style = MaterialTheme.typography.labelMedium, color = TvColors.textDim)
                Spacer(Modifier.height(10.dp))
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    val options = T9.options(picking)
                    options.forEachIndexed { i, option ->
                        var optFocused by remember { mutableStateOf(false) }
                        TvSurface(
                            onClick = { vm.pickLetter(option) },
                            onFocus = {
                                optFocused = it
                                if (it) vm.onNonCardContentFocused()
                            },
                            // The D-pad stays in the picker until a pick or Back.
                            modifier = Modifier.size(width = 46.dp, height = 60.dp)
                                .focusProperties {
                                    up = FocusRequester.Cancel
                                    down = FocusRequester.Cancel
                                    if (i == 0) left = FocusRequester.Cancel
                                    if (i == options.lastIndex) right = FocusRequester.Cancel
                                }
                                .then(if (i == 0) Modifier.focusRequester(firstOption) else Modifier),
                            shape = RoundedCornerShape(10.dp),
                        ) {
                            Text(option, style = MaterialTheme.typography.headlineSmall, color = if (optFocused) TvColors.focusText else TvColors.text, modifier = Modifier.align(Alignment.Center))
                        }
                    }
                }
                Spacer(Modifier.height(10.dp))
                KeyHint("返回", "取消")
            }
        }
    }
}

@Composable
private fun YouTubeSearchGrid(
    vm: AppViewModel,
    list: LazyListState,
    section: SearchSection,
    query: String,
    width: Dp,
) {
    val columns = searchGridColumns(width, sectionGridAspect(section))
    val prefix = "sec-grid:${section.sectionKey}:"
    CatalogWindowEffect(vm, searchQueueFeedKey(query, section.sectionKey), section.items, section.nextCursor, {
        list.layoutInfo.visibleItemsInfo.flatMap { item ->
            val key = item.key.toString()
            val row = if (key.startsWith(prefix)) key.removePrefix(prefix).substringBefore(':').toIntOrNull() else null
            if (row == null) emptyList() else (row * columns until (row + 1) * columns).toList()
        }
    }) { vm.loadMoreSearch(section, prefetch = it) }
}
