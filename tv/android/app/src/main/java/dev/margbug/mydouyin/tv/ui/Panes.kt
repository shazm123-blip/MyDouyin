package dev.margbug.mydouyin.tv.ui

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.focusGroup
import androidx.compose.foundation.gestures.LocalBringIntoViewSpec
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.itemsIndexed
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.border
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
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
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.input.key.key
import androidx.compose.ui.input.key.type
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import dev.margbug.mydouyin.tv.core.runningAbi
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.CompanionPeer
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ModeInfo
import dev.margbug.mydouyin.tv.core.SavedCompanion
import dev.margbug.mydouyin.tv.core.SearchResponse
import dev.margbug.mydouyin.tv.core.SearchSection
import dev.margbug.mydouyin.tv.core.TvSettings
import dev.margbug.mydouyin.tv.core.VideoScaleMode
import dev.margbug.mydouyin.tv.core.isUserCard
import dev.margbug.mydouyin.tv.player.DANMAKU_LINES
import dev.margbug.mydouyin.tv.player.FrameRateMatchMode
import dev.margbug.mydouyin.tv.player.danmakuLinesLabel
import dev.margbug.mydouyin.tv.ui.designsystem.LocalMyDouyinColors
import dev.margbug.mydouyin.tv.ui.theme.LocalAccent
import dev.margbug.mydouyin.tv.ui.theme.TvColors
import dev.margbug.mydouyin.tv.ui.theme.TvDims
import dev.margbug.mydouyin.tv.ui.theme.TvIcons
import java.util.Locale
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

// ------------------------------------------------------------------ search

private val LETTER_KEYS = ("ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789").map { it.toString() }

/**
 * Apple TV two-stage full-width search:
 * Stage 1 (input): compact T9 / A–Z keypad + spacious multi-column trending/recent candidates.
 * Stage 2 (results): keyboard auto-collapses so results expand to 100% full width; 1-click re-open keyboard.
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun SearchPane(vm: AppViewModel) {
    if (!LocalIsTv.current) {
        TouchSearchPane(vm)
        return
    }
    val s = vm.search
    val locked = s.lockedMode
    val lockedInfo = locked?.let { vm.modeInfo(it) }
    val firstKeyFocus = remember { FocusRequester() }
    val queryBoxFocus = remember { FocusRequester() }
    val resultsFocus = remember { FocusRequester() }
    val keyboardOpen = s.keyboardOpen

    // Result loading and pagination must not dismiss an active picker or steal its focus.
    LaunchedEffect(locked, s.layout, keyboardOpen) {
        if (!keyboardOpen) {
            withFrameNanos { }
            queryBoxFocus.requestFocusSafely()
        } else if (s.picking == null && (locked != null || s.submission != null)) {
            repeat(3) {
                withFrameNanos { }
                if (vm.search.picking != null) return@LaunchedEffect
                if (firstKeyFocus.requestFocusSafely()) return@LaunchedEffect
            }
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
                            PillButton("⌫", vm::backspace, onFocus = { if (it) vm.onNonCardContentFocused() })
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
                val candidates = s.candidates()
                val candidateRows = candidates.chunked(3)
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
                                PillButton("清空最近搜索", { vm.deleteRecent("") }, onFocus = { if (it) vm.onNonCardContentFocused() })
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
                                YouTubeSearchGrid(vm, resultList, it, submission.query, listWidth, true)
                            }
                        }
                        CompositionLocalProvider(LocalBringIntoViewSpec provides PivotSpec(0.4f)) {
                            LazyColumn(
                                Modifier.fillMaxSize().focusRequester(resultsFocus).focusRestorer(),
                                state = resultList,
                                verticalArrangement = Arrangement.spacedBy(18.dp),
                                contentPadding = PaddingValues(top = 4.dp, bottom = 120.dp),
                            ) {
                                searchResultItems(vm, submission, r.value, listWidth, isTv = true, gridInset = 10.dp)
                            }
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

internal fun searchGridColumns(availableWidth: Dp, isTv: Boolean, aspect: Aspect): Int {
    val spacing = 12.dp
    if (!isTv) return touchGridColumns(availableWidth, aspect, spacing)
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
    isTv: Boolean,
    gridInset: Dp = 4.dp,
) {
    val scope = submission.mode?.let { vm.modeInfo(it).label } ?: "所有来源"
    val singleMode = submission.mode != null
    val hongguo = submission.mode == Mode.HONGGUO
    val list = hongguo && vm.hongguoList
    item(key = "search-header") {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("「${submission.query}」的结果 · $scope", style = MaterialTheme.typography.titleLarge,
                color = TvColors.text, modifier = Modifier.weight(1f))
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
                hongguoColumns(availableWidth - gridInset * 2, isTv, list)
            } else searchGridColumns(availableWidth, isTv, sectionAspect)
            val rows = section.items.chunked(columns)
            val qKey = searchQueueFeedKey(submission.query, secKey)
            itemsIndexed(rows, key = { rowIndex, row -> "sec-grid:$secKey:$rowIndex:${row.first().id}" }) { rowIndex, row ->
                Row(
                    Modifier.fillMaxWidth().padding(horizontal = gridInset),
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    row.forEachIndexed { colIndex, card ->
                        val flatIndex = rowIndex * columns + colIndex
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
                                if (section.source != Mode.YOUTUBE && isTv && section.nextCursor.isNotEmpty() && nearGridEnd(flatIndex, section.items.size, columns)) {
                                    vm.loadMoreSearch(section)
                                }
                            },
                            restoreFocus = vm.restoreFocusKey == focusKey,
                            onRestored = { vm.restoreFocusKey = null },
                        )
                    }
                    repeat(columns - row.size) {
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
                SearchHorizontalRow(vm, submission.query, section, loadingMore, isTv)
            }
        }
        if (section.error.isNotEmpty()) {
            item(key = "sec-err:$secKey") {
                val verify = section.source == Mode.DOUYIN && section.errorCode == "need_companion"
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        if (verify && !isTv) "请在抖音网页完成验证，点「完成登录」后重试。" else section.error,
                        style = MaterialTheme.typography.bodyMedium, color = TvColors.textDim,
                    )
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        if (verify && !isTv) {
                            PillButton("去抖音验证", { vm.startLogin(Mode.DOUYIN, preferWeb = true, searchQuery = submission.query) })
                        } else if (verify) {
                            PillButton("连接桌面伴侣", { vm.showPage(Page.COMPANION) })
                        } else if (section.errorCode == "need_login") {
                            PillButton("登录", { vm.startLogin(section.source, preferWeb = !isTv) })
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
    isTv: Boolean,
) {
    val rowState = rememberLazyListState()
    val qKey = searchQueueFeedKey(query, section.sectionKey)
    LaunchedEffect(vm.restoreFocusKey, section.items) {
        section.items.restoredIndex("search/${section.sectionKey}/row", vm.restoreFocusKey)?.let { index ->
            if (rowState.layoutInfo.visibleItemsInfo.none { it.index == index }) rowState.scrollToItem(index)
        }
    }
    if (section.source == Mode.YOUTUBE) {
        CatalogWindowEffect(vm, qKey, section.items, section.nextCursor,
            { rowState.layoutInfo.visibleItemsInfo.map { it.index } }) {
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
                        if (section.source != Mode.YOUTUBE && isTv && section.nextCursor.isNotEmpty() && nearRowEnd(index, section.items.size)) {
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
    val coverUrl = LocalCoverUrl.current(card)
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
    LETTER_KEYS.chunked(6).forEach { row ->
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
                        .size(37.dp)
                        .then(if (k == "A") Modifier.focusRequester(firstKeyFocus) else Modifier),
                    shape = RoundedCornerShape(8.dp),
                ) {
                    Text(k, style = MaterialTheme.typography.titleSmall, color = if (keyFocused) TvColors.focusText else TvColors.text, modifier = Modifier.align(Alignment.Center))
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
        val digitRows = listOf(listOf("1", "2", "3"), listOf("4", "5", "6"), listOf("7", "8", "9"))
        Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
            digitRows.forEach { row ->
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    row.forEach { k ->
                        var keyFocused by remember { mutableStateOf(false) }
                        TvSurface(
                            onClick = { vm.pressKey(k) },
                            onFocus = {
                                keyFocused = it
                                if (it) vm.onNonCardContentFocused()
                            },
                            modifier = Modifier.size(width = 82.dp, height = 54.dp).focusRequester(keyFocus.getValue(k))
                                .focusProperties { canFocus = picking == null },
                            shape = RoundedCornerShape(8.dp),
                        ) {
                            Column(Modifier.fillMaxSize(), verticalArrangement = Arrangement.Center, horizontalAlignment = Alignment.CenterHorizontally) {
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
                    modifier = Modifier.size(width = 82.dp, height = 54.dp).focusProperties { canFocus = picking == null },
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
                    modifier = Modifier.size(width = 82.dp, height = 54.dp).focusRequester(keyFocus.getValue("0"))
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
                    modifier = Modifier.size(width = 82.dp, height = 54.dp).focusProperties { canFocus = picking == null },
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
private fun TouchSearchPane(vm: AppViewModel) {
    val state = vm.search
    val locked = state.lockedMode
    val lockedInfo = locked?.let { vm.modeInfo(it) }
    val keyboard = LocalSoftwareKeyboardController.current
    val focus = LocalFocusManager.current
    val fieldFocus = remember { FocusRequester() }
    var fieldFocused by remember { mutableStateOf(false) }
    val accent = LocalAccent.current
    BackHandler(enabled = locked != null) { vm.exitModeSearch() }
    LaunchedEffect(locked) {
        if (locked != null) {
            withFrameNanos { }
            runCatching { fieldFocus.requestFocus() }
        }
    }
    fun submit(word: String, allSources: Boolean = false) {
        if (word.isBlank()) return
        if (word != state.text) vm.setSearchText(word)
        vm.submitSearch(word, allSources)
        keyboard?.hide()
        focus.clearFocus()
    }
    Column(Modifier.fillMaxSize().imePadding(), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Row(
            Modifier
                .fillMaxWidth()
                .background(if (fieldFocused) TvColors.surfaceHigh else TvColors.surface, RoundedCornerShape(12.dp))
                .border(TvDims.focusBorder, if (fieldFocused) TvColors.focusRing else Color.Transparent, RoundedCornerShape(12.dp))
                .padding(horizontal = 12.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            if (lockedInfo != null) {
                PillButton("返回", { vm.exitModeSearch() }, leading = "‹")
            }
            BasicTextField(
                value = state.text,
                onValueChange = vm::setSearchText,
                modifier = Modifier
                    .weight(1f)
                    .heightIn(min = 48.dp)
                    .focusRequester(fieldFocus)
                    .onFocusChanged { fieldFocused = it.isFocused },
                singleLine = true,
                textStyle = MaterialTheme.typography.bodyLarge.copy(color = TvColors.text),
                cursorBrush = SolidColor(accent),
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
                keyboardActions = KeyboardActions(onSearch = { submit(state.text) }),
                decorationBox = { field ->
                    Box(contentAlignment = Alignment.CenterStart) {
                        if (state.text.isEmpty()) {
                            Text(
                                if (lockedInfo != null) "搜索 ${lockedInfo.label}…" else "搜索视频、剧集或作者",
                                color = TvColors.textDim,
                                style = MaterialTheme.typography.bodyLarge,
                            )
                        }
                        field()
                    }
                },
            )
            if (state.text.isNotEmpty()) PillButton("清空", vm::clearInput)
            PillButton("搜索", { submit(state.text) }, selected = true)
        }
        BoxWithConstraints(Modifier.weight(1f).fillMaxWidth()) {
            val listWidth = maxWidth
            val gridInset = 4.dp
            val listState = rememberLazyListState()
            val submission = state.submission
            val ready = submission?.load?.valueOrNull
            val primaryGridSection = remember(submission?.mode, ready) {
                if (submission?.mode == null) null
                else ready?.sections?.lastOrNull { it.renderAsGrid(singleMode = true) && it.nextCursor.isNotEmpty() }
            }
            if (submission?.mode == Mode.YOUTUBE) {
                ready?.sections?.firstOrNull { it.source == Mode.YOUTUBE }?.let {
                    YouTubeSearchGrid(vm, listState, it, submission.query, listWidth, false)
                }
            } else if (primaryGridSection != null) {
                LaunchedEffect(listState, primaryGridSection.sectionKey, primaryGridSection.nextCursor, primaryGridSection.items.size) {
                    snapshotFlow {
                        val layout = listState.layoutInfo
                        val total = layout.totalItemsCount
                        val last = layout.visibleItemsInfo.lastOrNull()?.index
                        last != null && total > 0 && last >= total - 3
                    }.collect { nearEnd ->
                        if (nearEnd) vm.loadMoreSearch(primaryGridSection)
                    }
                }
            }
            LazyColumn(
                state = listState,
                modifier = Modifier.fillMaxSize(),
                verticalArrangement = Arrangement.spacedBy(12.dp),
                contentPadding = PaddingValues(bottom = 24.dp),
            ) {
                if (state.text.isBlank()) {
                    if (state.suggest.recent.isNotEmpty()) item {
                        SearchWords("最近搜索", state.suggest.recent, ::submit)
                        PillButton("清空最近搜索", { vm.deleteRecent("") })
                    }
                    if (state.suggest.hot.isNotEmpty()) item { SearchWords("热搜", state.suggest.hot, ::submit) }
                } else if (state.suggest.suggestions.isNotEmpty()) {
                    item { SearchWords("猜你想搜", state.suggest.suggestions, ::submit) }
                }
                val query = state.text.trim().ifEmpty { submission?.query.orEmpty() }
                if (locked == null && query.isNotEmpty()) item { SearchScopeButton(query, submission, ::submit) }
                if (submission != null) when (val result = submission.load) {
                    Load.Loading -> item { StatusMessage("正在搜索「${submission.query}」…") }
                    is Load.Failed -> item { ErrorPane(vm, result.error, retry = vm::retrySearch) }
                    is Load.Ready -> searchResultItems(vm, submission, result.value, listWidth, isTv = false, gridInset = gridInset)
                }
            }
        }
    }
}

@Composable
private fun SearchWords(title: String, words: List<String>, search: (String) -> Unit) {
    Text(title, style = MaterialTheme.typography.titleSmall, color = TvColors.textDim)
    LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp), contentPadding = PaddingValues(vertical = 8.dp)) {
        items(words.distinct(), key = { it }) { word -> PillButton(word, { search(word) }) }
    }
}

// ------------------------------------------------------------------ history

@OptIn(ExperimentalFoundationApi::class)
@Composable
fun HistoryPane(vm: AppViewModel) {
    val isTv = LocalIsTv.current
    Column(Modifier.fillMaxSize().padding(top = 8.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("继续观看 · 七端同步", style = MaterialTheme.typography.headlineSmall, color = TvColors.text)
            Spacer(Modifier.width(16.dp))
            if (isTv) KeyHint("长按 OK", "删除记录")
            else Text("长按删除", style = MaterialTheme.typography.labelSmall, color = TvColors.textDim)
        }
        val refresh = vm.historyRefresh
        if (vm.history is Load.Ready && refresh is Load.Failed) {
            PillButton("观看记录刷新失败，重试", vm::refreshHistory)
        }
        when (val h = vm.history) {
            Load.Loading -> StatusMessage("加载中…")
            is Load.Failed -> ErrorPane(vm, h.error, retry = vm::refreshHistory)
            is Load.Ready -> if (h.value.isEmpty()) {
                StatusMessage("还没有观看记录")
            } else {
                BoxWithConstraints(Modifier.fillMaxSize()) {
                    val columns = if (isTv) 4 else tabletColumns(maxWidth - 12.dp, cardWidth(Aspect.LANDSCAPE), 16.dp)
                    CompositionLocalProvider(LocalBringIntoViewSpec provides PivotSpec(0.4f)) {
                        LazyVerticalGrid(
                            GridCells.Fixed(columns),
                            Modifier.fillMaxSize().focusRestorer(),
                            contentPadding = PaddingValues(top = 16.dp, bottom = if (isTv) 120.dp else 20.dp, start = 10.dp, end = 10.dp),
                            horizontalArrangement = Arrangement.spacedBy(16.dp),
                            verticalArrangement = Arrangement.spacedBy(18.dp),
                        ) {
                            itemsIndexed(h.value, key = { i, c -> "${c.source.id}:${c.id}:$i" }) { i, card ->
                                val focusKey = "history/${card.source.id}/${card.id}/$i"
                                MediaCardView(
                                    card.copy(badge = card.badge.ifEmpty { vm.modeInfo(card.source).label }),
                                    Aspect.LANDSCAPE,
                                    width = null,
                                    onClick = { vm.openCard(card) },
                                    onLongClick = { vm.openCardMenu(card, focusKey, h.value, null) },
                                    onFocused = { vm.onCardFocused(card, focusKey, h.value, null) },
                                    restoreFocus = vm.restoreFocusKey == focusKey || (i == 0 && vm.restoreFocusKey == FOCUS_FIRST),
                                    onRestored = { vm.restoreFocusKey = null },
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}

// ------------------------------------------------------------------ settings

private fun <T> cycle(options: List<T>, current: T): T = options[(options.indexOf(current) + 1).mod(options.size)]

private fun pct(v: Float) = "${(v * 100).toInt()}%"

private val biliAudioTiers = linkedMapOf(
    "" to "最高（含杜比）",
    "flac" to "无损（跳过杜比）",
    "192k" to "高音质 192K",
    "132k" to "标准 132K",
    "64k" to "流畅 64K",
)

internal fun biliAudioTierLabel(tier: String) = biliAudioTiers[tier] ?: biliAudioTiers.getValue("")
internal fun nextBiliAudioTier(tier: String) = cycle(biliAudioTiers.keys.toList(), tier)

/** Settings.PreferredQuality's values (internal/core qualityRank), "" for 自动 (Douyin's 智能). */
private val PREFERRED_QUALITIES = listOf("", "4K", "2K", "1080P", "720P", "540P")
private val HONGGUO_RESOLUTIONS = listOf(0, 1080, 720, 540, 480, 360)

/** Settings.YouTubeQuality's heights (internal/core youtubeQualities, the desktop's 固定画质), 0 for 自动. */
internal val YOUTUBE_QUALITIES = listOf(0, 2160, 1440, 1080, 720, 480, 360, 240, 144)

internal fun youtubeQualityLabel(height: Int): String = when (height) {
    0 -> "自动"
    2160 -> "4K（2160p）"
    1440 -> "2K（1440p）"
    else -> "${height}p"
}

internal fun nextYouTubeQuality(height: Int): Int = cycle(YOUTUBE_QUALITIES, height)

internal enum class SettingsCategory(val title: String) {
    GENERAL("通用与播放"),
    DANMAKU_SUBTITLE("弹幕与字幕"),
    PLATFORMS("平台显隐"),
    PLATFORM_ACCOUNTS("账号与同步"),
}

internal data class PlatformSettingsVisibility(
    val showShortVideoQuality: Boolean,
    val showShortVideoSkipLive: Boolean,
    val showDouyinOptions: Boolean,
    val showTikTokRegion: Boolean,
    val accountModes: List<Mode>,
)

internal fun platformSettingsVisibility(
    hiddenModes: Set<Mode>,
    modeInfos: List<ModeInfo> = emptyList(),
): PlatformSettingsVisibility {
    val hasModeCatalog = modeInfos.isNotEmpty()
    val douyinVisible = Mode.DOUYIN !in hiddenModes && (!hasModeCatalog || modeInfos.any { it.id == Mode.DOUYIN })
    val tiktokVisible = Mode.TIKTOK !in hiddenModes && (!hasModeCatalog || modeInfos.any { it.id == Mode.TIKTOK })
    val shortVideoVisible = douyinVisible || tiktokVisible
    return PlatformSettingsVisibility(
        showShortVideoQuality = shortVideoVisible,
        showShortVideoSkipLive = shortVideoVisible,
        showDouyinOptions = douyinVisible,
        showTikTokRegion = tiktokVisible,
        accountModes = accountSettingsModes(hiddenModes, modeInfos),
    )
}

internal fun shortVideoSettingsHeader(hiddenModes: Set<Mode>): String = when {
    Mode.DOUYIN !in hiddenModes && Mode.TIKTOK !in hiddenModes -> "抖音 / TikTok"
    Mode.DOUYIN !in hiddenModes -> "抖音"
    else -> "TikTok"
}

internal fun tvboxProxySummary(s: TvSettings): String = when {
    !s.tvboxUseProxy -> "关（默认直连）"
    s.proxyUrl.isNotEmpty() -> "开 · ${s.proxyUrl}"
    else -> "开 · 跟随系统代理"
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
fun SettingsPane(vm: AppViewModel) {
    val s = vm.settings
    val hidden = vm.hiddenModes
    val isTv = LocalIsTv.current
    val category = vm.settingsCategory
    val tabRequesters = remember { SettingsCategory.entries.associateWith { FocusRequester() } }
    val selectedTabFocus = tabRequesters.getValue(category)
    fun set(t: (TvSettings) -> TvSettings) = vm.updateSettings(t)

    if (isTv) LaunchedEffect(vm.pendingSettingsCategoryFocus) {
        val target = vm.pendingSettingsCategoryFocus ?: return@LaunchedEffect
        repeat(3) {
            withFrameNanos { }
            if (runCatching { tabRequesters.getValue(target).requestFocus() }.getOrDefault(false)) {
                vm.pendingSettingsCategoryFocus = null
                return@LaunchedEffect
            }
        }
        vm.pendingSettingsCategoryFocus = null
    }

    Column(
        Modifier.fillMaxSize().padding(top = 6.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text("设置", style = MaterialTheme.typography.headlineSmall, color = TvColors.text)
            Text(
                text = appVersionLine(androidx.compose.ui.platform.LocalContext.current),
                style = MaterialTheme.typography.labelMedium,
                color = TvColors.textFaint,
            )
        }
        // Apple TV classic dual-column Settings layout on TV / wide screens; compact stacked fallback on narrow viewports.
        BoxWithConstraints(Modifier.weight(1f).fillMaxWidth()) {
            val useDualColumn = maxWidth >= 520.dp
            if (useDualColumn) {
                Row(
                    modifier = Modifier.fillMaxSize(),
                    horizontalArrangement = Arrangement.spacedBy(20.dp),
                ) {
                    Column(
                        modifier = Modifier
                            .width(if (isTv) 232.dp else 184.dp)
                            .fillMaxHeight()
                            .verticalScroll(rememberScrollState())
                            .focusRestorer(selectedTabFocus)
                            .padding(vertical = 6.dp, horizontal = 8.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        SettingsCategory.entries.forEach { tab ->
                            SettingsCategoryItem(
                                title = tab.title,
                                selected = category == tab,
                                modifier = if (isTv) Modifier.focusRequester(tabRequesters.getValue(tab)) else Modifier,
                                onFocus = if (isTv) {
                                    { focused ->
                                        if (focused) {
                                            vm.onNonCardContentFocused()
                                            vm.settingsCategory = tab
                                        }
                                    }
                                } else null,
                                onClick = { vm.settingsCategory = tab },
                            )
                        }
                    }
                    Box(Modifier.width(1.dp).fillMaxHeight().background(TvColors.border))
                    key(category) {
                        CompositionLocalProvider(LocalBringIntoViewSpec provides PivotSpec(0.4f)) {
                            LazyColumn(
                                Modifier.weight(1f).fillMaxHeight().focusRestorer(),
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                                contentPadding = PaddingValues(start = 10.dp, end = 10.dp, top = 6.dp, bottom = if (isTv) 120.dp else 20.dp),
                            ) {
                                when (category) {
                                    SettingsCategory.GENERAL -> generalSettingsItems(vm, s, isTv, ::set)
                                    SettingsCategory.DANMAKU_SUBTITLE -> danmakuSubtitleSettingsItems(s, ::set)
                                    SettingsCategory.PLATFORMS -> platformManagementItems(vm, s, hidden, ::set)
                                    SettingsCategory.PLATFORM_ACCOUNTS -> platformAccountSettingsItems(vm, s, hidden, isTv, ::set)
                                }
                            }
                        }
                    }
                }
            } else {
                Column(Modifier.fillMaxSize(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Row(
                        modifier = Modifier.fillMaxWidth().focusRestorer(selectedTabFocus),
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        SettingsCategory.entries.forEach { tab ->
                            PillButton(
                                text = tab.title,
                                onClick = { vm.settingsCategory = tab },
                                selected = category == tab,
                            )
                        }
                    }
                    key(category) {
                        LazyColumn(
                            Modifier.weight(1f).fillMaxWidth().focusRestorer(),
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                            contentPadding = PaddingValues(top = 4.dp, bottom = 20.dp),
                        ) {
                            when (category) {
                                SettingsCategory.GENERAL -> generalSettingsItems(vm, s, isTv, ::set)
                                SettingsCategory.DANMAKU_SUBTITLE -> danmakuSubtitleSettingsItems(s, ::set)
                                SettingsCategory.PLATFORMS -> platformManagementItems(vm, s, hidden, ::set)
                                SettingsCategory.PLATFORM_ACCOUNTS -> platformAccountSettingsItems(vm, s, hidden, isTv, ::set)
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun SettingsCategoryItem(
    title: String,
    selected: Boolean,
    modifier: Modifier = Modifier,
    onFocus: ((Boolean) -> Unit)? = null,
    onClick: () -> Unit,
) {
    val accent = LocalAccent.current
    var focused by remember { mutableStateOf(false) }
    TvSurface(
        onClick = onClick,
        modifier = modifier.fillMaxWidth(),
        shape = RoundedCornerShape(12.dp),
        container = if (selected) accent.copy(alpha = 0.22f) else TvColors.surface.copy(alpha = 0.55f),
        focusedContainer = TvColors.focusPillFill,
        onFocus = {
            focused = it
            onFocus?.invoke(it)
        },
        focusScale = 1.02f,
    ) {
        Row(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 14.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(
                text = title,
                style = MaterialTheme.typography.titleMedium,
                fontWeight = if (selected || focused) FontWeight.SemiBold else FontWeight.Normal,
                color = when {
                    focused -> TvColors.focusPillText
                    selected -> TvColors.text
                    else -> TvColors.textDim
                },
                maxLines = 1,
                softWrap = false,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            if (selected) {
                Box(
                    Modifier
                        .size(7.dp)
                        .background(if (focused) TvColors.focusPillText else accent, CircleShape),
                )
            }
        }
    }
}

@Composable
private fun CinemaStatusDashboardCard(vm: AppViewModel) {
    val cinema = vm.cinemaPrefs
    val caps = vm.playback.audioCapabilities
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .background(TvColors.surface.copy(alpha = 0.85f), RoundedCornerShape(14.dp))
            .border(1.dp, TvColors.border, RoundedCornerShape(14.dp))
            .padding(horizontal = 16.dp, vertical = 12.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        StatusDashboardChip(
            title = "HDMI eARC 源码透传",
            value = if (cinema.earcPassthrough) caps.compactLabel() else "PCM 软解",
            accent = if (cinema.earcPassthrough && caps.hasBitstreamSupport) LocalMyDouyinColors.current.scoreGold else TvColors.text,
            modifier = Modifier.weight(1f),
        )
        Box(Modifier.width(1.dp).height(32.dp).background(TvColors.border))
        StatusDashboardChip(
            title = "24p 无缝帧率匹配",
            value = cinema.frameRateMatch.label,
            accent = if (cinema.frameRateMatch != FrameRateMatchMode.OFF) LocalAccent.current else TvColors.textDim,
            modifier = Modifier.weight(1f),
        )
        Box(Modifier.width(1.dp).height(32.dp).background(TvColors.border))
        StatusDashboardChip(
            title = "本地源引擎",
            value = if (vm.spiderActive) "运行中（空闲 60s 回收）" else "已休眠（0 MB）",
            accent = if (vm.spiderActive) LocalAccent.current else TvColors.ok,
            modifier = Modifier.weight(1f),
        )
    }
}

@Composable
private fun StatusDashboardChip(
    title: String,
    value: String,
    accent: Color,
    modifier: Modifier = Modifier,
) {
    Column(modifier, verticalArrangement = Arrangement.spacedBy(2.dp)) {
        Text(title, style = MaterialTheme.typography.labelSmall, color = TvColors.textFaint, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
        Text(value, style = MaterialTheme.typography.labelLarge, fontWeight = FontWeight.SemiBold, color = accent, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
    }
}

internal fun cacheUsageText(coreBytes: Long, coverBytes: Long): String {
    val bytes = coreBytes + coverBytes
    return when {
        bytes < 1024 -> "$bytes B"
        bytes < 1024 * 1024 -> String.format(Locale.ROOT, "%.1f KiB", bytes / 1024.0)
        else -> String.format(Locale.ROOT, "%.1f MiB", bytes / (1024.0 * 1024))
    }
}

@Composable
private fun CacheUsageRow(vm: AppViewModel) {
    val context = androidx.compose.ui.platform.LocalContext.current
    val loader = vm.imageLoader
    val client = vm.client
    val saved = vm.confirmedSettings
    val version = vm.cacheUsageVersion
    var usage by remember { mutableStateOf("计算中…") }
    var videoUsage by remember { mutableStateOf("0 B") }
    // The limit shown by the picker is optimistic. Read after the core finishes eviction.
    LaunchedEffect(loader, client, saved.cacheMiB, saved.adaptiveCache, version) {
        usage = try {
            if (client == null || loader == null) {
                "暂不可用"
            } else {
                val coreBytes = client.cacheUsageBytes()
                val coverBytes = withContext(Dispatchers.IO) {
                    loader.diskCache?.size ?: 0L
                }
                cacheUsageText(coreBytes, coverBytes)
            }
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            "暂不可用"
        }
        videoUsage = cacheUsageText(
            withContext(Dispatchers.IO) {
                dev.margbug.mydouyin.tv.player.MediaDiskCache.initialize(context)
                dev.margbug.mydouyin.tv.player.MediaDiskCache.cachedBytes()
            },
            0L,
        )
    }
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Row(
            Modifier.fillMaxWidth().padding(horizontal = 18.dp, vertical = 4.dp),
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Text("通用缓存占用", style = MaterialTheme.typography.bodyMedium, color = TvColors.textDim)
            Text(usage, style = MaterialTheme.typography.bodyMedium, color = TvColors.textDim)
        }
        Row(
            Modifier.fillMaxWidth().padding(horizontal = 18.dp, vertical = 4.dp),
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Text("点播视频缓存占用", style = MaterialTheme.typography.bodyMedium, color = TvColors.textDim)
            Text(videoUsage, style = MaterialTheme.typography.bodyMedium, color = TvColors.textDim)
        }
    }
}

private fun LazyListScope.generalSettingsItems(
    vm: AppViewModel,
    s: TvSettings,
    isTv: Boolean,
    set: ((TvSettings) -> TvSettings) -> Unit,
) {
    val startupLabel = vm.startupPlatform?.let { vm.modeInfo(it).label } ?: "继续观看"
    item("cinema-dashboard") { CinemaStatusDashboardCard(vm) }
    item { SettingsHeader("启动与播放") }
    item {
        // Keep the playback controls composed together as TV focus scrolls to the timer.
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            SettingRow("默认启动平台", startupLabel, onClick = vm::cycleStartupPlatform)
            SettingRow("自动连播下一集", onOff(s.autoplayNext)) { set { it.copy(autoplayNext = !it.autoplayNext) } }
            SettingRow("跳过片头片尾", onOff(s.skipIntroOutro)) { set { it.copy(skipIntroOutro = !it.skipIntroOutro) } }
            SettingRow("音量均衡", onOff(s.loudnessNorm)) { set { it.copy(loudnessNorm = !it.loudnessNorm) } }
            val rates = dev.margbug.mydouyin.tv.player.PlaybackController
            SettingRow("默认播放倍速", "${rates.normalizeDefaultSpeed(s.defaultSpeed)}x") {
                set { it.copy(defaultSpeed = cycle(rates.SPEEDS, rates.normalizeDefaultSpeed(it.defaultSpeed))) }
            }
        }
    }
    item {
        SettingRow(
            label = "定时关闭",
            value = sleepTimerSettingsSummary(vm.sleepTimer.state),
            valueColor = if (vm.sleepTimer.state.isActive) LocalAccent.current else TvColors.textDim,
        ) {
            vm.openSleepTimerModal()
        }
    }
    item { SettingsHeader("存储与缓存") }
    item { SettingRow("启动时分批预加载", onOff(vm.launchCatalogs)) { vm.toggleLaunchCatalogs() } }
    item {
        var editing by remember { mutableStateOf(false) }
        SettingRow("通用缓存上限", "${s.cacheMiB} MiB" + if (s.cacheMiB == 512) "（默认）" else "") {
            editing = true
        }
        if (editing) CacheBudgetDialog(s.cacheMiB, { editing = false }) { size ->
            editing = false
            set { it.copy(cacheMiB = size) }
        }
    }
    item { CacheUsageRow(vm) }
    item {
        SettingRow(
            label = "自动分配封面与页面缓存（关闭重置）",
            value = onOff(s.adaptiveCache),
        ) {
            set { it.copy(adaptiveCache = !it.adaptiveCache) }
        }
    }
    item {
        SettingRow(
            label = "清理通用缓存",
            value = if (vm.clearingCache) "清理中…" else "清空页面与封面（保留账号与历史）",
            onClick = vm::clearGeneralCache,
        )
    }
    item {
        SettingRow(
            label = "清理点播视频缓存",
            value = if (vm.clearingCache) "清理中…" else "清空本地视频分片缓存",
            onClick = vm::clearVideoCache,
        )
    }
    item { SettingsHeader("索尼影院与音画（HDMI eARC）") }
    item {
        val cinema = vm.cinemaPrefs
        SettingRow(
            label = "HDMI eARC 音频源码透传",
            value = if (cinema.earcPassthrough) "开 · Atmos / DTS 直通" else "关 · PCM 软解",
            valueColor = if (cinema.earcPassthrough) LocalMyDouyinColors.current.scoreGold else TvColors.textDim,
        ) {
            vm.updateCinemaPrefs { it.copy(earcPassthrough = !it.earcPassthrough) }
        }
    }
    item {
        val caps = vm.playback.audioCapabilities
        SettingRow(
            label = "音响透传能力检测",
            value = caps.summaryLabel(),
            valueColor = if (caps.hasBitstreamSupport) TvColors.ok else TvColors.textDim,
        ) {
            val latest = vm.playback.refreshAudioCapabilities()
            vm.showToast(latest.summaryLabel())
        }
    }
    item {
        val cinema = vm.cinemaPrefs
        SettingRow(
            label = "帧率匹配（防 24p 抖动）",
            value = cinema.frameRateMatch.label,
            valueColor = if (cinema.frameRateMatch != FrameRateMatchMode.OFF) LocalAccent.current else TvColors.textDim,
        ) {
            vm.updateCinemaPrefs { it.copy(frameRateMatch = FrameRateMatchMode.next(it.frameRateMatch)) }
        }
    }
    item {
        SettingRow(
            label = "本地源引擎",
            value = if (vm.spiderActive) "按需运行中 · 离开影视 60s 自动回收" else "已休眠（0 内存）",
            valueColor = if (vm.spiderActive) LocalAccent.current else TvColors.textDim,
        ) {
            vm.releaseSpiderNow()
        }
    }
    item { SettingsHeader("外观") }
    item {
        SettingRow("外观主题", vm.themeMode.label) {
            vm.cycleThemeMode()
        }
    }
    item {
        if (isTv) {
            SettingRow("播放时间显示", vm.tvPlayerClockMode.label) { vm.cycleTvPlayerClockMode() }
        } else {
            SettingRow("屏幕方向", vm.touchOrientation.label) { vm.cycleTouchOrientation() }
        }
    }
    item {
        SettingRow("短视频画面缩放", s.shortVideoScale.label) {
            set { it.copy(shortVideoScale = cycle(VideoScaleMode.entries, it.shortVideoScale)) }
        }
    }
    item { SettingsHeader("关于与诊断") }
    item {
        val context = androidx.compose.ui.platform.LocalContext.current
        SettingRow("当前版本", appVersionLine(context)) {
            val variant = recommendedTvVariant(runningAbi(context))
            vm.showToast("本机建议下载 $variant.apk · 仅支持 ARM 电视")
        }
    }
    item { SettingRow("更新策略", "已关闭上游自动更新") { vm.showToast("仅通过本地构建更新，避免被上游包覆盖") } }
    item { SettingRow("诊断信息", "查看与复制") { vm.openDiagnostics() } }
}

private fun LazyListScope.danmakuSubtitleSettingsItems(
    s: TvSettings,
    set: ((TvSettings) -> TvSettings) -> Unit,
) {
    item { SettingsHeader("弹幕") }
    item { SettingRow("弹幕", onOff(s.danmakuEnabled)) { set { it.copy(danmakuEnabled = !it.danmakuEnabled) } } }
    item { SettingRow("密度", pct(s.danmakuDensity)) { set { it.copy(danmakuDensity = cycle(listOf(0.3f, 0.6f, 1f), it.danmakuDensity)) } } }
    item { SettingRow("字号", pct(s.danmakuFontScale)) { set { it.copy(danmakuFontScale = cycle(listOf(0.8f, 1f, 1.2f, 1.4f), it.danmakuFontScale)) } } }
    item { SettingRow("不透明度", pct(s.danmakuOpacity)) { set { it.copy(danmakuOpacity = cycle(listOf(0.5f, 0.7f, 0.85f, 1f), it.danmakuOpacity)) } } }
    item { SettingRow("显示区域", "顶部 ${pct(s.danmakuArea)}") { set { it.copy(danmakuArea = cycle(listOf(0.25f, 0.35f, 0.5f, 1f), it.danmakuArea)) } } }
    item { SettingRow("最多行数", danmakuLinesLabel(s.danmakuLines)) { set { it.copy(danmakuLines = cycle(DANMAKU_LINES, it.danmakuLines)) } } }
    item { SettingsHeader("字幕") }
    item { SettingRow("字幕", onOff(s.subtitlesEnabled)) { set { it.copy(subtitlesEnabled = !it.subtitlesEnabled) } } }
    item { SettingRow("中英双语", onOff(s.subtitlesBilingual)) { set { it.copy(subtitlesBilingual = !it.subtitlesBilingual) } } }
    item { SettingRow("字号", pct(s.subtitleFontScale)) { set { it.copy(subtitleFontScale = cycle(listOf(0.8f, 1f, 1.2f, 1.5f), it.subtitleFontScale)) } } }
}

private fun LazyListScope.platformManagementItems(
    vm: AppViewModel,
    s: TvSettings,
    hidden: Set<Mode>,
    set: ((TvSettings) -> TvSettings) -> Unit,
) {
    item { SettingsHeader("新增平台策略") }
    item {
        SettingRow(
            label = "后续新增平台默认状态",
            value = if (s.newModesDisabled) "默认隐藏" else "默认启用",
            valueColor = if (s.newModesDisabled) TvColors.textDim else TvColors.ok,
        ) {
            set { it.copy(newModesDisabled = !it.newModesDisabled) }
        }
    }
    ModeGroup.entries.forEach { group ->
        val groupModes = group.modes(vm.modes)
        if (groupModes.isEmpty()) return@forEach
        item(key = "grp-${group.name}") { SettingsHeader(group.title) }
        items(groupModes, key = { "vis-${it.id}" }) { m ->
            val enabled = m !in hidden
            val info = vm.modeInfo(m)
            SettingRow(
                label = "${info.label} · ${info.name}",
                value = if (enabled) "已启用" else "已隐藏",
                valueColor = if (enabled) TvColors.ok else TvColors.textFaint,
            ) {
                vm.toggleModeVisibility(m)
            }
        }
    }
}

private fun LazyListScope.platformAccountSettingsItems(
    vm: AppViewModel,
    s: TvSettings,
    hidden: Set<Mode>,
    isTv: Boolean,
    set: ((TvSettings) -> TvSettings) -> Unit,
) {
    val vis = platformSettingsVisibility(hidden, vm.modes)
    item("network-sync-dashboard") {
        val signedInCount = vis.accountModes.count { m -> vm.auth.modes[m.id]?.signedIn ?: vm.modeInfo(m).signedIn }
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .background(TvColors.surface.copy(alpha = 0.85f), RoundedCornerShape(14.dp))
                .border(1.dp, TvColors.border, RoundedCornerShape(14.dp))
                .padding(horizontal = 16.dp, vertical = 12.dp),
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            StatusDashboardChip(
                title = "已登录平台",
                value = "$signedInCount / ${vis.accountModes.size} 个账号",
                accent = if (signedInCount > 0) TvColors.ok else TvColors.textDim,
                modifier = Modifier.weight(1f),
            )
            Box(Modifier.width(1.dp).height(32.dp).background(TvColors.border))
            StatusDashboardChip(
                title = "海外与插件代理",
                value = s.proxyUrl.ifEmpty { "跟随系统代理" },
                accent = if (s.proxyUrl.isNotEmpty()) LocalAccent.current else TvColors.textDim,
                modifier = Modifier.weight(1f),
            )
            Box(Modifier.width(1.dp).height(32.dp).background(TvColors.border))
            StatusDashboardChip(
                title = "WebDAV 跨端同步",
                value = if (vm.webdav.url.isNotBlank()) "已配置" else "手机扫码配置",
                accent = if (vm.webdav.url.isNotBlank()) TvColors.ok else TvColors.textDim,
                modifier = Modifier.weight(1f),
            )
        }
    }
    if (vis.showShortVideoQuality || vis.showShortVideoSkipLive || vis.showDouyinOptions || vis.showTikTokRegion) {
        item { SettingsHeader(shortVideoSettingsHeader(hidden)) }
        if (vis.showShortVideoQuality) {
            item {
                SettingRow("短视频偏好分辨率", s.preferredQuality.ifEmpty { "自动" }) {
                    set { it.copy(preferredQuality = cycle(PREFERRED_QUALITIES, it.preferredQuality)) }
                }
            }
        }
        if (vis.showShortVideoSkipLive) {
            item { SettingRow("刷视频时跳过直播", onOff(s.skipLive)) { set { it.copy(skipLive = !it.skipLive) } } }
        }
        if (vis.showDouyinOptions) {
            item {
                LaunchedEffect(Unit) { vm.loadDouyinChannelCatalog() }
                SettingRow("抖音热搜榜", onOff(!s.hideDouyinHot)) {
                    set { it.copy(hideDouyinHot = !it.hideDouyinHot) }
                }
            }
            items(vm.douyinChannelCatalog, key = { "douyin-tab:${it.id}" }) { tab ->
                SettingRow("抖音「${tab.title}」栏目", onOff(tab.id !in s.hiddenDouyinChannels)) {
                    vm.toggleDouyinChannel(tab.id)
                }
            }
        }
        if (vis.showTikTokRegion) {
            item {
                SettingRow("TikTok 地区", s.tiktokRegion) {
                    set { it.copy(tiktokRegion = cycle(listOf("US", "JP", "GB", "SG", "TW", "KR", "DE"), it.tiktokRegion)) }
                }
            }
        }
    }
    if (Mode.HONGGUO !in hidden) {
        item { SettingsHeader("红果短剧") }
        item {
            val label = if (s.hongguoResolution == 0) "自动" else "${s.hongguoResolution}p"
            SettingRow("红果偏好分辨率", label) {
                set { it.copy(hongguoResolution = cycle(HONGGUO_RESOLUTIONS, it.hongguoResolution)) }
            }
        }
    }
    if (Mode.BILI !in hidden) {
        item { SettingsHeader("哔哩哔哩") }
        item {
            SettingRow("B 站默认最高音质", biliAudioTierLabel(s.biliAudioQuality)) {
                set { it.copy(biliAudioQuality = nextBiliAudioTier(it.biliAudioQuality)) }
            }
        }
        item {
            SettingRow("B 站默认显示字幕", onOff(s.biliSubtitlesEnabled)) {
                set { it.copy(biliSubtitlesEnabled = !it.biliSubtitlesEnabled) }
            }
        }
    }
    if (Mode.YOUTUBE !in hidden) {
        item { SettingsHeader("YouTube") }
        item {
            SettingRow("YouTube 默认画质", youtubeQualityLabel(s.youtubeQuality)) {
                set { it.copy(youtubeQuality = nextYouTubeQuality(it.youtubeQuality)) }
            }
        }
        item { SettingRow("YouTube 浏览布局", if (vm.youtubeList) "单列列表" else "网格") { vm.toggleYouTubeLayout() } }
    }
    item { SettingsHeader("网络与代理") }
    item { SettingRow("海外与插件代理（YouTube / 懂片帝）", s.proxyUrl.ifEmpty { "跟随系统" } + " · 用手机修改") { vm.openPhoneRemote() } }
    item {
        SettingRow(
            label = "MyTV（影视）使用代理",
            value = tvboxProxySummary(s),
            valueColor = if (s.tvboxUseProxy) LocalAccent.current else TvColors.textDim,
        ) {
            set { it.copy(tvboxUseProxy = !it.tvboxUseProxy) }
        }
    }
    if (Mode.TVBOX !in hidden) item { LocalT3Setting(vm) }
    item("webdav-sync-header") { SettingsHeader("跨端同步与桌面伴侣") }
    item("webdav-sync-section") {
        val accent = LocalAccent.current
        WebDavSyncSection(
            vm,
            WebDavColors(text = TvColors.text, dim = TvColors.textDim, faint = TvColors.textFaint, field = TvColors.surface, accent = accent),
        ) { label, onClick -> PillButton(label, onClick) }
    }
    item("companion-entry") {
        val companionSummary = when {
            vm.companion.online -> "已连接 · ${vm.companion.peerName.ifEmpty { vm.companion.host }}"
            vm.companion.paired -> "已配对（离线） · 点击管理"
            else -> "配对桌面伴侣同步影视源与登录态"
        }
        SettingRow("桌面伴侣与局域网同步", companionSummary) {
            vm.showPage(Page.COMPANION)
        }
    }
    if (vis.accountModes.isNotEmpty()) {
        item { SettingsHeader("平台账号") }
        items(vis.accountModes, key = { "acct-${it.id}" }) { m -> // MyTV has no account
            val st = vm.auth.modes[m.id]
            val info = vm.modeInfo(m)
            val signedIn = st?.signedIn ?: info.signedIn
            val supportsQr = modeSupportsQrLogin(m, info)
            val supportsSms = modeSupportsSmsLogin(m, st)
            val action = when {
                signedIn -> listOfNotNull("已登录", st?.account?.takeIf { it.isNotBlank() }, "管理").joinToString(" · ")
                supportsQr && supportsSms -> "未登录 · OK 扫码 / 短信"
                supportsSms -> "未登录 · OK 短信登录"
                !supportsQr -> "未登录 · 手机扫码导入"
                else -> "未登录 · OK 扫码"
            }
            SettingRow(info.label, action) {
                when {
                    signedIn -> vm.openAccount(m)
                    supportsQr || supportsSms -> vm.startLogin(m)
                    else -> vm.openPhoneRemote(m)
                }
            }
        }
    }
}

private fun onOff(v: Boolean) = if (v) "开" else "关"

internal fun modeSupportsAccount(mode: Mode, info: ModeInfo? = null): Boolean {
    if (mode == Mode.TVBOX) return false
    if (info?.isPlugin == true || mode !in Mode.entries) {
        val caps = info?.capabilities.orEmpty()
        return caps.isEmpty() || caps.any { it.equals("cookie_auth", ignoreCase = true) || it.equals("qr_auth", ignoreCase = true) }
    }
    return true
}

internal fun accountSettingsModes(
    hiddenModes: Set<Mode> = emptySet(),
    modeInfos: List<ModeInfo> = emptyList(),
): List<Mode> =
    ModeGroup.allModes(modeInfos).filter { m ->
        m !in hiddenModes && modeSupportsAccount(m, modeInfos.firstOrNull { it.id == m })
    }

@Composable
private fun SettingsHeader(text: String) {
    Text(
        text,
        style = MaterialTheme.typography.titleMedium.copy(fontWeight = FontWeight.SemiBold),
        color = TvColors.textDim,
        modifier = Modifier.padding(top = 14.dp, bottom = 2.dp),
    )
}

@Composable
internal fun SettingRow(
    label: String,
    value: String,
    valueColor: Color = TvColors.textDim,
    modifier: Modifier = Modifier,
    onClick: () -> Unit,
) {
    var focused by remember { mutableStateOf(false) }
    val labelStyle = MaterialTheme.typography.bodyLarge
    TvSurface(
        onClick = onClick,
        modifier = modifier.fillMaxWidth().heightIn(min = 52.dp),
        shape = RoundedCornerShape(12.dp),
        onFocus = { focused = it },
        focusScale = 1.0f,
    ) {
        Row(
            Modifier.fillMaxWidth().padding(horizontal = 18.dp, vertical = 12.dp),
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                label,
                style = if (focused) labelStyle.copy(fontWeight = FontWeight.SemiBold) else labelStyle,
                color = if (focused) TvColors.focusText else TvColors.text,
                maxLines = 1,
                softWrap = false,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            Text(
                value,
                style = MaterialTheme.typography.bodyMedium,
                color = if (focused) TvColors.focusText else valueColor,
                maxLines = 1,
                softWrap = false,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.widthIn(max = 280.dp),
            )
        }
    }
}

// ------------------------------------------------------------------ companion

@Composable
fun CompanionPane(vm: AppViewModel) {
    val isTv = LocalIsTv.current
    val accent = LocalAccent.current
    val c = vm.companion
    val pairing = vm.pairing
    val manualOpen = vm.companionManualOpen
    var manualInput by remember { mutableStateOf("") }
    var manualError by remember { mutableStateOf("") }
    val discoverFocus = remember { FocusRequester() }
    val manualFocus = remember { FocusRequester() }
    var wasManualOpen by remember { mutableStateOf(false) }
    var wasPairing by remember { mutableStateOf(false) }
    val savedById = remember(c.saved) { c.saved.associateBy { it.peerId } }
    LaunchedEffect(manualOpen, pairing != null) {
        if (pairing != null) {
            wasPairing = true
        } else if (wasPairing) {
            wasPairing = false
            if (isTv && !runCatching { discoverFocus.requestFocus() }.getOrDefault(false)) {
                withFrameNanos { }
                runCatching { discoverFocus.requestFocus() }
            }
        }
        if (manualOpen) {
            wasManualOpen = true
        } else if (wasManualOpen) {
            wasManualOpen = false
            if (pairing == null && isTv && !runCatching { manualFocus.requestFocus() }.getOrDefault(false)) {
                withFrameNanos { }
                runCatching { manualFocus.requestFocus() }
            }
        }
    }
    Column(
        Modifier
            .fillMaxSize()
            .verticalScroll(rememberScrollState())
            .padding(start = 8.dp, end = 8.dp, top = 8.dp, bottom = if (isTv) 80.dp else 24.dp)
            .focusRestorer(),
        verticalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        Text("桌面 / NAS 伴侣", style = MaterialTheme.typography.headlineSmall, color = TvColors.text)
        Text(
            "电脑上的 MyMedia 打开「客厅伴侣服务」后，电视可以一键同步订阅、登录与观看记录，并把 YouTube 签名、抖音/TikTok 签名和 MyTV 引擎交给电脑来跑。配对过的伴侣会自动保存离线配置，方便在多台电脑 / NAS 之间随时切换。",
            style = MaterialTheme.typography.bodyMedium,
            color = TvColors.textDim,
        )
        Row(
            Modifier.background(TvColors.surface, RoundedCornerShape(14.dp)).padding(18.dp).fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Box(Modifier.size(12.dp).background(if (c.online) TvColors.ok else if (c.paired) Color(0xFFFFB020) else TvColors.textFaint, RoundedCornerShape(6.dp)))
            Spacer(Modifier.width(12.dp))
            Column(Modifier.weight(1f)) {
                Text(
                    when {
                        c.online -> "已连接 ${c.peerName}"
                        c.paired -> "已配对 ${c.peerName}，当前离线"
                        else -> "未配对"
                    },
                    style = MaterialTheme.typography.titleMedium,
                    color = TvColors.text,
                )
                if (c.capabilities.isNotEmpty()) Text("能力：" + c.capabilities.joinToString(" · "), style = MaterialTheme.typography.bodySmall, color = TvColors.textDim)
                if (c.lastSyncAt.isNotEmpty()) Text("上次同步：${c.lastSyncAt}", style = MaterialTheme.typography.bodySmall, color = TvColors.textDim)
            }
            if (c.paired && c.saved.isEmpty()) {
                PillButton("立即同步", vm::syncCompanion, selected = true)
                Spacer(Modifier.width(10.dp))
                PillButton("断开", vm::unpairCompanion)
            }
        }
        if (pairing != null) {
            PairingPad(vm, pairing)
            return@Column
        }
        if (c.saved.isNotEmpty()) {
            SectionTitle("历史配对记录 · ${c.saved.size}")
            Column(verticalArrangement = Arrangement.spacedBy(10.dp), modifier = Modifier.fillMaxWidth()) {
                c.saved.forEach { item ->
                    SavedCompanionRow(item = item, vm = vm)
                }
            }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            PillButton(
                if (vm.peers == Load.Loading) "正在搜索局域网…" else "搜索局域网里的电脑",
                {
                    vm.closeCompanionManual()
                    vm.discoverCompanions()
                },
                modifier = if (isTv) Modifier.focusRequester(discoverFocus) else Modifier,
                leading = "⌕",
            )
            PillButton(
                "手动输入地址",
                {
                    manualError = ""
                    vm.toggleCompanionManual()
                },
                modifier = if (isTv) Modifier.focusRequester(manualFocus) else Modifier,
                selected = manualOpen,
            )
        }
        if (manualOpen) {
            ManualCompanionPad(
                value = manualInput,
                onValueChange = { manualInput = it },
                error = manualError,
                onError = { manualError = it },
                onConfirm = { peer ->
                    vm.beginPairing(peer)
                },
                onCancel = {
                    manualError = ""
                    vm.closeCompanionManual()
                },
            )
        }
        when (val p = vm.peers) {
            null, Load.Loading -> Unit
            is Load.Failed -> Text(p.error.message, color = TvColors.danger)
            is Load.Ready -> if (p.value.isEmpty()) {
                Text(
                    "没找到。确认电脑和电视在同一个 Wi-Fi 且已开启「客厅伴侣服务」；若 5G Wi-Fi 下搜不到，点「手动输入地址」填写电脑显示的 IP:端口。",
                    style = MaterialTheme.typography.bodyMedium,
                    color = TvColors.textDim,
                )
            } else {
                LazyRow(horizontalArrangement = Arrangement.spacedBy(12.dp), contentPadding = PaddingValues(8.dp)) {
                    itemsIndexed(p.value, key = { i, peer -> "${peer.host}:${peer.port}:$i" }) { _, peer ->
                        val saved = peer.id.takeIf { it.isNotEmpty() }?.let { savedById[it] }
                        var peerFocused by remember { mutableStateOf(false) }
                        TvSurface(
                            onClick = {
                                if (saved != null) {
                                    vm.activateCompanion(peer.id, peer.name)
                                } else {
                                    vm.beginPairing(peer)
                                }
                            },
                            onFocus = { peerFocused = it },
                            modifier = Modifier.size(width = 236.dp, height = 96.dp),
                            shape = RoundedCornerShape(14.dp),
                        ) {
                            Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                Text(
                                    peer.name.ifEmpty { peer.host },
                                    style = MaterialTheme.typography.titleSmall,
                                    color = if (peerFocused) TvColors.focusText else TvColors.text,
                                    maxLines = 1,
                                    softWrap = false,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                Text(
                                    "${peer.host}:${peer.port} · ${peer.version}",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = if (peerFocused) TvColors.focusText.copy(alpha = 0.78f) else TvColors.textDim,
                                    maxLines = 1,
                                    softWrap = false,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                if (saved != null) {
                                    Text(
                                        if (saved.active) "已保存 · 当前使用" else "已保存 · 点击切换",
                                        style = MaterialTheme.typography.labelSmall,
                                        color = if (peerFocused) TvColors.focusText else accent,
                                        maxLines = 1,
                                        softWrap = false,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }
        SectionTitle("WebDAV 登录同步")
        WebDavSyncSection(
            vm,
            WebDavColors(text = TvColors.text, dim = TvColors.textDim, faint = TvColors.textFaint, field = TvColors.surface, accent = accent),
        ) { label, onClick -> PillButton(label, onClick) }
    }
}

@Composable
private fun SavedCompanionRow(item: SavedCompanion, vm: AppViewModel) {
    val accent = LocalAccent.current
    val title = item.peerName.ifEmpty { "${item.host}:${item.port}" }
    val dotColor = when {
        item.active && item.online -> TvColors.ok
        item.active -> Color(0xFFFFB020)
        item.hasSnapshot -> accent
        else -> TvColors.textFaint
    }
    val (badgeText, badgeColor) = when {
        item.active && item.online -> "当前使用 · 在线" to TvColors.ok
        item.active && item.hasSnapshot -> "当前使用 · 离线缓存生效中" to Color(0xFFFFB020)
        item.active -> "当前使用 · 离线" to Color(0xFFFFB020)
        item.hasSnapshot -> "离线可用缓存" to accent
        else -> "已配对" to TvColors.textDim
    }
    val subtitle = buildString {
        append("${item.host}:${item.port}")
        if (item.lastSyncAt.isNotEmpty()) {
            append(" · 上次同步：${item.lastSyncAt}")
        }
        if (item.hasSnapshot) {
            append("（已缓存 ${item.snapshotFiles} 项配置）")
        }
    }
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .background(TvColors.surface, RoundedCornerShape(14.dp))
            .padding(16.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Box(Modifier.size(10.dp).background(dotColor, CircleShape))
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    title,
                    style = MaterialTheme.typography.titleMedium,
                    color = TvColors.text,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
                Text(
                    badgeText,
                    style = MaterialTheme.typography.labelSmall,
                    color = badgeColor,
                    maxLines = 1,
                    modifier = Modifier
                        .background(badgeColor.copy(alpha = 0.16f), RoundedCornerShape(6.dp))
                        .padding(horizontal = 8.dp, vertical = 2.dp),
                )
            }
            Text(
                subtitle,
                style = MaterialTheme.typography.bodySmall,
                color = TvColors.textDim,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
        }
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            if (item.active) {
                PillButton("立即同步", vm::syncCompanion, selected = true)
                PillButton("断开", vm::unpairCompanion)
                PillButton("移除", { vm.removeSavedCompanion(item.peerId) })
            } else {
                PillButton("切换", { vm.activateCompanion(item.peerId, item.peerName) }, selected = true)
                PillButton(
                    "重配对",
                    {
                        vm.beginPairing(
                            CompanionPeer(
                                id = item.peerId,
                                name = item.peerName,
                                host = item.host,
                                port = item.port,
                                version = item.version,
                            ),
                        )
                    },
                )
                PillButton("移除", { vm.removeSavedCompanion(item.peerId) })
            }
        }
    }
}

/** 6-digit pairing code typed with the D-pad (and the number keys on remotes that have them). */
@Composable
private fun PairingPad(vm: AppViewModel, p: PairUi) {
    val isTv = LocalIsTv.current
    val firstDigit = remember { FocusRequester() }
    if (isTv) {
        LaunchedEffect(Unit) {
            withFrameNanos { }
            runCatching { firstDigit.requestFocus() }
        }
    }
    BackHandler { vm.cancelPairing() }
    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Text("输入「${p.peer.name.ifEmpty { p.peer.host }}」上显示的 6 位配对码", style = MaterialTheme.typography.titleMedium, color = TvColors.text)
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            (0 until 6).forEach { i ->
                Text(
                    p.code.getOrNull(i)?.toString() ?: "",
                    style = MaterialTheme.typography.headlineMedium,
                    color = TvColors.text,
                    textAlign = TextAlign.Center,
                    modifier = Modifier.size(width = 52.dp, height = 64.dp).background(TvColors.surface, RoundedCornerShape(10.dp)).padding(top = 10.dp),
                )
            }
        }
        if (p.error.isNotEmpty()) Text(p.error, color = TvColors.danger, style = MaterialTheme.typography.bodySmall)
        if (p.busy) Text("正在配对…", color = TvColors.textDim, style = MaterialTheme.typography.bodySmall)
        listOf(listOf("1", "2", "3", "4", "5"), listOf("6", "7", "8", "9", "0", "⌫")).forEach { row ->
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                row.forEach { d ->
                    PillButton(
                        d,
                        { vm.pairDigit(d) },
                        modifier = if (isTv && d == "1") Modifier.focusRequester(firstDigit) else Modifier,
                    )
                }
            }
        }
        PillButton("取消", vm::cancelPairing)
    }
}

@Composable
private fun CacheBudgetDialog(current: Int, dismiss: () -> Unit, save: (Int) -> Unit) {
    var value by remember { mutableStateOf(current.toString()) }
    val first = remember { FocusRequester() }
    val isTv = LocalIsTv.current
    val size = value.toIntOrNull() ?: 0
    androidx.compose.ui.window.Dialog(onDismissRequest = dismiss) {
        Column(
            Modifier
                .padding(horizontal = if (isTv) TvDims.overscanH else 16.dp, vertical = if (isTv) TvDims.overscanV else 16.dp)
                .background(TvColors.surface, RoundedCornerShape(20.dp))
                .padding(22.dp)
                .then(
                    if (isTv) {
                        Modifier.focusProperties { onExit = { cancelFocusChange() } }.focusGroup()
                    } else Modifier,
                ),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Text("通用缓存上限", style = MaterialTheme.typography.titleLarge, color = TvColors.text)
            Text("图片、页面与目录共用。调低会回收旧缓存，保留视频缓存和下载。", color = TvColors.textDim)
            SettingRow(
                label = "常用大小",
                value = "$size MiB",
                modifier = if (isTv) Modifier.focusRequester(first) else Modifier,
            ) { value = cycle(generalCacheOptions, size).toString() }
            TvTextField(
                label = "自定义 256–8192 MiB",
                value = value,
                placeholder = "例如 512",
                onValueChange = { if (it.length <= 4 && it.all(Char::isDigit)) value = it },
                keyboardType = androidx.compose.ui.text.input.KeyboardType.Number,
                imeAction = androidx.compose.ui.text.input.ImeAction.Done,
                onDone = { if (size in 256..8192) save(size) },
            )
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                PillButton("取消", dismiss)
                PillButton("默认", { value = "512" })
                if (size in 256..8192) PillButton("保存", { save(size) }, selected = true)
            }
        }
        if (isTv) LaunchedEffect(Unit) {
            withFrameNanos { }
            first.requestFocusSafely()
        }
    }
}

@Composable
private fun YouTubeSearchGrid(
    vm: AppViewModel, list: androidx.compose.foundation.lazy.LazyListState,
    section: SearchSection, query: String, width: Dp, television: Boolean,
) {
    val columns = searchGridColumns(width, television, sectionGridAspect(section))
    val prefix = "sec-grid:${section.sectionKey}:"
    CatalogWindowEffect(vm, searchQueueFeedKey(query, section.sectionKey), section.items, section.nextCursor, {
        list.layoutInfo.visibleItemsInfo.flatMap { item ->
            val key = item.key.toString()
            val row = if (key.startsWith(prefix)) key.removePrefix(prefix).substringBefore(':').toIntOrNull() else null
            if (row == null) emptyList() else (row * columns until (row + 1) * columns).toList()
        }
    }) { vm.loadMoreSearch(section, prefetch = it) }
}
