package dev.margbug.mydouyin.tv.ui

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.graphics.BitmapFactory
import android.net.Uri
import android.os.Build
import android.os.PersistableBundle
import android.util.Base64
import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.focusGroup
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.key
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.focusRestorer
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.key
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.input.key.type
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalAccessibilityManager
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import com.google.zxing.BinaryBitmap
import com.google.zxing.RGBLuminanceSource
import com.google.zxing.common.HybridBinarizer
import com.google.zxing.qrcode.QRCodeReader
import dev.margbug.mydouyin.tv.core.ChannelKind
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ModeInfo
import dev.margbug.mydouyin.tv.core.ToastLevel
import dev.margbug.mydouyin.tv.player.LongPlayerScreen
import dev.margbug.mydouyin.tv.player.ShortFeedScreen
import dev.margbug.mydouyin.tv.remote.Effect
import dev.margbug.mydouyin.tv.remote.ModalKind
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.remote.UiIntent
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.KeyPhase
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.ui.theme.LocalAccent
import dev.margbug.mydouyin.tv.ui.theme.MyDouyinTvTheme
import dev.margbug.mydouyin.tv.ui.theme.TvColors
import dev.margbug.mydouyin.tv.ui.theme.AppThemeMode
import dev.margbug.mydouyin.tv.ui.theme.TvDims
import dev.margbug.mydouyin.tv.ui.theme.accentOf
import dev.margbug.mydouyin.tv.ui.theme.brandAccent
import dev.margbug.mydouyin.tv.ui.theme.onAccentInkOf
import dev.margbug.mydouyin.tv.ui.theme.onBrandAccentInk
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

val LocalEnterPip = androidx.compose.runtime.staticCompositionLocalOf<(() -> Unit)?> { null }

@Composable
fun AppRoot(vm: AppViewModel, onExit: () -> Unit = vm::exitForSleep) {
    val darkTheme = when (vm.themeMode) {
        AppThemeMode.DARK -> true
        AppThemeMode.LIGHT -> false
        AppThemeMode.SYSTEM -> isSystemInDarkTheme()
    }
    val baseState = (vm.remote as? RemoteState.Modal)?.returnTo ?: vm.remote
    val useModeAccent = vm.page == Page.FEED ||
        baseState == RemoteState.DetailSheet ||
        baseState == RemoteState.CreatorSheet ||
        baseState is RemoteState.LongPlayer ||
        baseState is RemoteState.ShortFeed
    MyDouyinTvTheme(
        accent = if (useModeAccent) accentOf(vm.mode, vm.modeInfo(), darkTheme = darkTheme) else brandAccent(darkTheme),
        darkTheme = darkTheme,
        onAccent = if (useModeAccent) onAccentInkOf(vm.mode, darkTheme = darkTheme) else onBrandAccentInk(darkTheme),
    ) {
        CompositionLocalProvider(LocalImageLoader provides vm.imageLoader, LocalCoverUrl provides vm::coverUrl) {
            Box(Modifier.fillMaxSize().background(TvColors.ground)) {
                when (val core = vm.core) {
                    CoreUi.Starting -> StatusMessage("正在启动 MyMedia TV 内核…", Modifier.align(Alignment.Center))
                    is CoreUi.Missing -> CoreProblem(
                        "这个安装包没有带内核（libmydouyin_core.so）",
                        "用 scripts/build-android-tv.sh 不带 --skip-core 重新打包后再装。\n${core.reason}",
                        vm::startCore,
                    )
                    is CoreUi.Failed -> CoreProblem("内核启动失败", core.message, vm::startCore)
                    is CoreUi.Crashed -> CoreProblem("内核上次启动时崩溃了", core.report, vm::startCore, log = true)
                    CoreUi.Ready -> ReadyRoot(vm, onExit)
                }
                ToastHost(
                    vm.toast,
                    onDismiss = vm::dismissToast,
                    modifier = Modifier.align(Alignment.BottomCenter),
                )
            }
        }
    }
}

@Composable
private fun CoreProblem(title: String, detail: String, retry: () -> Unit, log: Boolean = false) {
    val focus = remember { FocusRequester() }
    val isTv = LocalIsTv.current
    Column(
        Modifier.fillMaxSize().padding(
            horizontal = if (isTv) 120.dp else 24.dp,
            vertical = if (isTv) TvDims.overscanV else 24.dp,
        ),
        verticalArrangement = Arrangement.Center,
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Text(title, style = MaterialTheme.typography.headlineMedium, color = TvColors.text)
        if (log) {
            // The report can outgrow a 540dp-tall TV screen: it scrolls, and 重试 stays on screen.
            Text(
                detail,
                style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                color = TvColors.textDim,
                modifier = Modifier.weight(1f, fill = false).fillMaxWidth().verticalScroll(rememberScrollState()).padding(vertical = 20.dp),
            )
        } else {
            Text(detail, style = MaterialTheme.typography.bodyMedium, color = TvColors.textDim, textAlign = TextAlign.Center, modifier = Modifier.padding(vertical = 20.dp))
        }
        PillButton("重试", retry, Modifier.focusRequester(focus))
    }
    LaunchedEffect(Unit) {
        withFrameNanos { }
        runCatching { focus.requestFocus() }
    }
}

/** Unwraps modals to the layer underneath them. */
private fun baseOf(state: RemoteState): RemoteState = if (state is RemoteState.Modal) baseOf(state.returnTo) else state

@Composable
private fun ReadyRoot(vm: AppViewModel, onExit: () -> Unit) {
    val isTv = LocalIsTv.current
    val remote = vm.remote
    val base = baseOf(remote)
    val sleepExpired = vm.sleepTimer.isExpired
    val holder = rememberSaveableStateHolder()
    val railFocus = remember { FocusRequester() }
    val contentFocus = remember { FocusRequester() }

    if (isTv) LaunchedEffect(Unit) {
        withFrameNanos { }
        withFrameNanos { }
        // On the Cinema Hub landing page, place initial D-pad focus directly on the Hero primary CTA
        // so the left rail stays cleanly collapsed on cold start instead of covering the Hero.
        val awaitingHero = vm.page == Page.HUB && vm.history is Load.Loading && vm.restoreFocusKey == FOCUS_FIRST
        val focusedHub = vm.page == Page.HUB && !awaitingHero && runCatching { contentFocus.requestFocus() }.getOrDefault(false)
        if (!awaitingHero && !focusedHub) {
            runCatching { railFocus.requestFocus() }
        }
        vm.focusEffects.collect { effect ->
            // The target layer may be composing in this very frame.
            withFrameNanos { }
            withFrameNanos { }
            when (effect) {
                Effect.FocusRail -> runCatching { railFocus.requestFocus() }
                Effect.FocusContent -> {
                    val keepSpecific = vm.restoreFocusKey != null && vm.restoreFocusKey != FOCUS_FIRST
                    if (!keepSpecific && runCatching { contentFocus.requestFocus() }.getOrDefault(false) && vm.restoreFocusKey == FOCUS_FIRST) {
                        vm.restoreFocusKey = null
                    }
                }
                else -> Unit
            }
        }
    }

    val browseVisible = base is RemoteState.Browse || base is RemoteState.ModePicker
    if (browseVisible) {
        holder.SaveableStateProvider("browse") {
            BrowseLayout(vm, railFocus, contentFocus, blocked = remote !is RemoteState.Browse || sleepExpired)
        }
    }
    if (remote is RemoteState.ModePicker) ModePickerOverlay(vm)
    if (base == RemoteState.DetailSheet) holder.SaveableStateProvider("detail") { DetailScreen(vm, blocked = remote is RemoteState.Modal || sleepExpired) }
    if (base == RemoteState.CreatorSheet) holder.SaveableStateProvider("creator") {
        key(vm.creator?.source, vm.creator?.authorId) {
            CreatorScreen(vm, blocked = remote is RemoteState.Modal || sleepExpired)
        }
    }
    if (base is RemoteState.LongPlayer) {
        MyDouyinTvTheme(
            accent = accentOf(vm.mode, vm.modeInfo(), darkTheme = true),
            darkTheme = true,
            onAccent = onAccentInkOf(vm.mode, darkTheme = true),
        ) { LongPlayerScreen(vm, base) }
    }
    if (base is RemoteState.ShortFeed) {
        MyDouyinTvTheme(
            accent = accentOf(vm.mode, vm.modeInfo(), darkTheme = true),
            darkTheme = true,
            onAccent = onAccentInkOf(vm.mode, darkTheme = true),
        ) { ShortFeedScreen(vm, base) }
    }
    if (remote is RemoteState.Modal) {
        when (remote.kind) {
            ModalKind.PHONE_REMOTE -> PhoneRemoteModal(vm)
            ModalKind.LOGIN -> LoginModal(vm)
            ModalKind.LOGOUT -> AccountModal(vm)
            ModalKind.SLEEP_TIMER -> SleepTimerModal(vm)
            ModalKind.CONTEXT_MENU -> ContextMenuModal(vm, remote.returnTo)
            ModalKind.DYNAMIC_POST -> DynamicPostModal(vm)
        }
    }
    DiagnosticsDialog(vm)
    if (sleepExpired) {
        SleepExpiredOverlay(
            onContinue = vm::dismissSleepExpired,
            onExit = onExit,
        )
    }
}

@Composable
private fun BrowseLayout(vm: AppViewModel, railFocus: FocusRequester, contentFocus: FocusRequester, blocked: Boolean) {
    val contentLoadKey: Any? = when (vm.page) {
        Page.HUB -> vm.history
        Page.FEED -> when (val tab = vm.currentChannel()) {
            null -> vm.channels
            else -> when (tab.kind) {
                ChannelKind.SOURCES -> vm.sources
                ChannelKind.DISK -> vm.disk?.entries ?: vm.sources
                ChannelKind.LIVE -> vm.feeds[vm.feedKey(vm.mode, tab.id)]?.load
                else -> vm.feeds[vm.feedKey(vm.mode, tab.id)]?.load
            }
        }
        Page.HISTORY -> vm.history
        else -> vm.page
    }
    LaunchedEffect(vm.page, vm.mode, vm.channelId, contentLoadKey, vm.restoreFocusKey, blocked) {
        // Keep the initial focus request until the Hub's primary action exists.
        // A D-pad press while loading clears FOCUS_FIRST and keeps the user's choice.
        if (vm.page == Page.HUB && vm.history is Load.Loading) return@LaunchedEffect
        if (!blocked && vm.restoreFocusKey == FOCUS_FIRST) {
            withFrameNanos { }
            if (runCatching { contentFocus.requestFocus() }.getOrDefault(false) && vm.restoreFocusKey == FOCUS_FIRST) {
                vm.restoreFocusKey = null
            }
        }
    }
    Box(
        Modifier
            .fillMaxSize()
            .focusProperties {
                // While a modal or the mode picker is up, D-pad focus cannot wander into the page beneath.
                onEnter = { if (blocked) cancelFocusChange() }
            }
            .focusGroup(),
    ) {
        if (vm.page == Page.FEED && !vm.modeInfo().isVertical) HeroBackdrop(vm)
        Box(
            Modifier
                .fillMaxSize()
                .padding(
                    start = TvDims.overscanH + TvDims.railCollapsed + TvDims.gap,
                    end = TvDims.overscanH,
                    top = TvDims.overscanV,
                    bottom = TvDims.overscanV,
                )
                .focusRequester(contentFocus)
                .focusRestorer()
                .onFocusChanged { if (it.hasFocus) vm.intent(UiIntent.FocusedContent) }
                .focusGroup(),
        ) {
            key(vm.rootVisit) {
                // A scoped search is pushed on top of its origin. Keep only these two levels.
                val pages = rememberSaveableStateHolder()
                pages.SaveableStateProvider(vm.page.name) { ContentPane(vm) }
            }
        }
        Rail(vm, railFocus, contentFocus)
    }
}

@Composable
private fun ContentPane(vm: AppViewModel) {
    when (vm.page) {
        Page.HUB -> HubHomePane(vm)
        Page.SEARCH -> SearchPane(vm)
        Page.HISTORY -> HistoryPane(vm)
        Page.SETTINGS -> SettingsPane(vm)
        Page.COMPANION -> CompanionPane(vm)
        Page.FEED -> when (val ch = vm.channels) {
            Load.Loading -> StatusMessage("加载中…")
            is Load.Failed -> ErrorPane(vm, ch.error) { vm.selectMode(vm.mode) }
            is Load.Ready -> {
                val tab = vm.currentChannel()
                if (tab == null) {
                    StatusMessage(if (ch.value.isEmpty()) "这个模式还没有频道" else "选择一个频道")
                } else {
                    ChannelPane(vm, tab)
                }
            }
        }
    }
}

// ------------------------------------------------------------------ overlays

internal val MODE_PICKER_CARD_WIDTH = 148.dp
internal val MODE_PICKER_CARD_HEIGHT = 124.dp
internal val MODE_PICKER_SUB_PILL_HEIGHT_TV = 32.dp
internal val MODE_PICKER_SUB_PILL_HEIGHT_TOUCH = 36.dp
internal val MODE_PICKER_SUB_PILL_GAP = 6.dp
internal val MODE_PICKER_H_SPACING = 16.dp
internal val MODE_PICKER_V_SPACING = 14.dp
internal const val MODE_PICKER_MAX_COLUMNS = 3

/** Columns per row for the mode picker: fits [availableWidth] without horizontal scrolling, capped at [maxColumns]. */
internal fun modePickerColumns(
    availableWidth: Dp,
    count: Int,
    cardWidth: Dp = MODE_PICKER_CARD_WIDTH,
    spacing: Dp = MODE_PICKER_H_SPACING,
    maxColumns: Int = MODE_PICKER_MAX_COLUMNS,
): Int {
    if (count <= 0) return 0
    val step = cardWidth.value + spacing.value
    val fitting = if (step <= 0f) 1 else ((availableWidth.value + spacing.value) / step).toInt().coerceAtLeast(1)
    return minOf(count, maxColumns.coerceAtLeast(1), fitting)
}

/** Splits [groups] into eagerly composed rows so every group card mounts on frame 1 (no off-screen LazyRow, #385). */
internal fun modePickerGroupRows(groups: List<ModeGroup>, availableWidth: Dp): List<List<ModeGroup>> {
    val columns = modePickerColumns(availableWidth, groups.size)
    return if (columns <= 0) emptyList() else groups.chunked(columns)
}

/** Initial focus target when opening the mode picker: the group containing [current], else the first group. */
internal fun modePickerInitialFocusGroup(
    groups: List<ModeGroup>,
    current: Mode,
    modeInfos: List<ModeInfo> = emptyList(),
): ModeGroup? =
    groups.firstOrNull { current in it.modes(modeInfos) } ?: groups.firstOrNull()

private fun modeStatusText(info: ModeInfo): String = when {
    !info.ready -> "未就绪"
    info.needsProxy -> "需要代理"
    info.signedIn -> "已登录"
    info.needsLogin -> "需要登录"
    else -> "免登录"
}

@Composable
private fun ModePickerOverlay(vm: AppViewModel) {
    WideModePickerOverlay(vm, isTv = true)
}

@Composable
private fun WideModePickerOverlay(vm: AppViewModel, isTv: Boolean) {
    val groups = ModeGroup.visibleGroups(vm.hiddenModes, vm.modes)
    val requesters = remember(groups) { groups.associateWith { FocusRequester() } }
    val targetGroup = modePickerInitialFocusGroup(groups, vm.mode, vm.modes)
    val targetFocus = targetGroup?.let { requesters[it] }
    val fallbackFocus = groups.firstOrNull()?.let { requesters[it] }
    val subPillHeight = if (isTv) MODE_PICKER_SUB_PILL_HEIGHT_TV else MODE_PICKER_SUB_PILL_HEIGHT_TOUCH
    fun pick(m: Mode) {
        vm.chooseMode(m)
        vm.intent(UiIntent.ModeChosen)
    }
    OverlayFrame(TvColors.ground.copy(alpha = if (TvColors.isDark) 0.90f else 0.95f), { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }) {
        BoxWithConstraints(contentAlignment = Alignment.Center) {
            val padH = if (isTv) 8.dp else 4.dp
            val rows = modePickerGroupRows(groups, maxWidth - padH * 2)
            Column(
                modifier = Modifier
                    .verticalScroll(rememberScrollState())
                    .pointerInput(Unit) { detectTapGestures {} }
                    .padding(horizontal = padH, vertical = 12.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
            ) {
                Text("切换模式", style = MaterialTheme.typography.headlineSmall, color = TvColors.text)
                Text(
                    "模式会记住各自的浏览位置 · 同组可直接切换子平台",
                    style = MaterialTheme.typography.bodySmall,
                    color = TvColors.textDim,
                    modifier = Modifier.padding(top = 6.dp, bottom = 20.dp),
                )
                Column(
                    modifier = if (targetFocus != null) Modifier.focusRestorer(targetFocus) else Modifier,
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(MODE_PICKER_V_SPACING),
                ) {
                    rows.forEach { row ->
                        val rowHasSubPills = row.any { it.visibleModes(vm.hiddenModes, vm.modes).size > 1 }
                        Row(
                            horizontalArrangement = Arrangement.spacedBy(MODE_PICKER_H_SPACING),
                            verticalAlignment = Alignment.Top,
                        ) {
                            row.forEach { group ->
                                ModeGroupTile(
                                    vm = vm,
                                    group = group,
                                    requester = requesters.getValue(group),
                                    subPillHeight = subPillHeight,
                                    rowHasSubPills = rowHasSubPills,
                                    onPick = ::pick,
                                )
                            }
                        }
                    }
                }
            }
        }
    }
    if (isTv) LaunchedEffect(targetGroup) {
        if (targetFocus != null) {
            repeat(3) {
                withFrameNanos { }
                if (runCatching { targetFocus.requestFocus() }.getOrDefault(false)) return@LaunchedEffect
            }
        }
        if (fallbackFocus != null && fallbackFocus !== targetFocus) {
            withFrameNanos { }
            runCatching { fallbackFocus.requestFocus() }
        }
    }
}

@Composable
private fun ModeGroupTile(
    vm: AppViewModel,
    group: ModeGroup,
    requester: FocusRequester,
    subPillHeight: Dp,
    rowHasSubPills: Boolean,
    onPick: (Mode) -> Unit,
) {
    val hidden = vm.hiddenModes
    val allGroupModes = group.modes(vm.modes)
    val visibleModes = group.visibleModes(hidden, vm.modes).ifEmpty { allGroupModes }
    val isMulti = visibleModes.size > 1
    val primary = vm.primaryMode(group)
    val sibling = group.siblingOf(primary, hidden, vm.modes)
    val primaryInfo = vm.modeInfo(primary)
    val apiBaseUrl = vm.client?.endpoint?.apiBaseUrl
    val isDark = TvColors.isDark
    val accent = accentOf(primary, primaryInfo, darkTheme = isDark)
    val isActiveGroup = vm.mode in visibleModes
    var tileFocused by remember { mutableStateOf(false) }
    Column(
        modifier = Modifier.width(MODE_PICKER_CARD_WIDTH),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        CompositionLocalProvider(LocalAccent provides accent) {
            TvSurface(
                onClick = { onPick(primary) },
                onFocus = { tileFocused = it },
                modifier = Modifier
                    .size(width = MODE_PICKER_CARD_WIDTH, height = MODE_PICKER_CARD_HEIGHT)
                    .focusRequester(requester),
                shape = RoundedCornerShape(16.dp),
                container = if (isActiveGroup) accent.copy(alpha = 0.18f) else TvColors.surface,
            ) {
                Column(Modifier.fillMaxSize().padding(12.dp), verticalArrangement = Arrangement.SpaceBetween) {
                    Row(
                        Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.Top,
                    ) {
                        if (sibling != null) {
                            val siblingInfo = vm.modeInfo(sibling)
                            Box(Modifier.size(44.dp)) {
                                ModeIcon(
                                    mode = primary,
                                    info = primaryInfo,
                                    apiBaseUrl = apiBaseUrl,
                                    modifier = Modifier.size(40.dp).align(Alignment.TopStart),
                                )
                                Box(
                                    Modifier
                                        .align(Alignment.BottomEnd)
                                        .size(20.dp)
                                        .background(TvColors.ground, RoundedCornerShape(6.dp))
                                        .padding(1.dp),
                                    contentAlignment = Alignment.Center,
                                ) {
                                    ModeIcon(
                                        mode = sibling,
                                        info = siblingInfo,
                                        apiBaseUrl = apiBaseUrl,
                                        modifier = Modifier.size(18.dp).clip(RoundedCornerShape(5.dp)),
                                    )
                                }
                            }
                        } else {
                            ModeIcon(
                                mode = primary,
                                info = primaryInfo,
                                apiBaseUrl = apiBaseUrl,
                                modifier = Modifier.size(40.dp),
                            )
                        }
                        if (isActiveGroup) {
                            Box(Modifier.size(8.dp).background(accent, CircleShape))
                        }
                    }
                    Column {
                        Text(
                            text = if (isMulti) group.title else primaryInfo.label,
                            style = MaterialTheme.typography.titleSmall,
                            color = if (tileFocused) TvColors.focusText else TvColors.text,
                            maxLines = 1,
                            softWrap = false,
                            overflow = TextOverflow.Ellipsis,
                        )
                        Text(
                            text = if (isMulti) "${primaryInfo.label} · ${primaryInfo.name}" else primaryInfo.name,
                            style = MaterialTheme.typography.labelSmall,
                            color = if (tileFocused) TvColors.focusText.copy(alpha = 0.78f) else TvColors.textDim,
                            maxLines = 1,
                            softWrap = false,
                            overflow = TextOverflow.Ellipsis,
                        )
                        Text(
                            text = modeStatusText(primaryInfo),
                            style = MaterialTheme.typography.labelSmall,
                            color = when {
                                tileFocused -> TvColors.focusText.copy(alpha = 0.72f)
                                primaryInfo.signedIn -> TvColors.ok
                                else -> TvColors.textFaint
                            },
                            maxLines = 1,
                            softWrap = false,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }
        }
        if (isMulti) {
            Spacer(Modifier.height(MODE_PICKER_SUB_PILL_GAP))
            Row(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(if (visibleModes.size > 2) 4.dp else MODE_PICKER_SUB_PILL_GAP),
            ) {
                visibleModes.forEach { m ->
                    val subInfo = vm.modeInfo(m)
                    val subAccent = accentOf(m, subInfo, darkTheme = isDark)
                    val selected = m == primary
                    var subFocused by remember { mutableStateOf(false) }
                    CompositionLocalProvider(LocalAccent provides subAccent) {
                        TvSurface(
                            onClick = { onPick(m) },
                            onFocus = { subFocused = it },
                            modifier = Modifier.weight(1f).height(subPillHeight),
                            shape = RoundedCornerShape(10.dp),
                            container = if (selected) subAccent.copy(alpha = 0.28f) else TvColors.surfaceHigh,
                            focusedContainer = TvColors.focusFill,
                        ) {
                            Box(
                                Modifier.fillMaxSize().padding(horizontal = if (visibleModes.size > 2) 2.dp else 4.dp),
                                contentAlignment = Alignment.Center,
                            ) {
                                Text(
                                    text = subInfo.label,
                                    style = MaterialTheme.typography.labelSmall,
                                    color = when {
                                        subFocused -> TvColors.focusText
                                        selected -> TvColors.text
                                        else -> TvColors.textDim
                                    },
                                    maxLines = 1,
                                    softWrap = false,
                                    overflow = TextOverflow.Ellipsis,
                                    textAlign = TextAlign.Center,
                                )
                            }
                        }
                    }
                }
            }
        } else if (rowHasSubPills) {
            Spacer(Modifier.height(MODE_PICKER_SUB_PILL_GAP + subPillHeight))
        }
    }
}

@Composable
internal fun OverlayFrame(
    color: Color,
    onClose: () -> Unit,
    alignment: Alignment = Alignment.Center,
    dismissOnBackdropClick: Boolean = true,
    touchPadding: Dp = 16.dp,
    content: @Composable () -> Unit,
) {
    val isTv = LocalIsTv.current
    BackHandler(onBack = onClose)
    Box(
        Modifier
            .fillMaxSize()
            .background(color)
            .onPreviewKeyEvent { e ->
                if (e.type == KeyEventType.KeyDown && (e.key == Key.Back || e.key == Key.Escape)) {
                    onClose()
                    true
                } else {
                    false
                }
            }
            .focusProperties {
                // Keep D-pad traversal trapped inside the modal so focus never leaks to nodes beneath.
                onExit = { cancelFocusChange() }
            }
            .focusGroup(),
        contentAlignment = alignment,
    ) {
        val backdrop = Modifier.matchParentSize()
        if (dismissOnBackdropClick) {
            if (isTv) Box(backdrop.tvPointerClick(onClick = onClose))
            else Box(backdrop.pointerInput(onClose) { detectTapGestures { onClose() } })
        } else {
            Box(backdrop.pointerInput(Unit) { detectTapGestures {} })
        }
        Box(
            if (isTv) Modifier.padding(horizontal = TvDims.overscanH, vertical = TvDims.overscanV)
            else Modifier.safeDrawingPadding().padding(touchPadding),
            contentAlignment = alignment,
        ) {
            content()
        }
    }
}

@Composable
private fun ModalFrame(title: String, onClose: () -> Unit, content: @Composable () -> Unit) {
    val close = remember { FocusRequester() }
    val isTv = LocalIsTv.current
    OverlayFrame(TvColors.scrim, onClose) {
        Column(
            Modifier.widthIn(max = 620.dp).fillMaxWidth().background(TvColors.surface, RoundedCornerShape(20.dp))
                .border(1.dp, TvColors.border, RoundedCornerShape(20.dp))
                .pointerInput(Unit) { detectTapGestures {} }
                .verticalScroll(rememberScrollState())
                .padding(if (isTv) 28.dp else 20.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            Text(title, style = MaterialTheme.typography.headlineSmall, color = TvColors.text)
            content()
            PillButton("关闭", onClose, Modifier.focusRequester(close))
        }
    }
    if (isTv) LaunchedEffect(Unit) {
        repeat(3) {
            withFrameNanos { }
            if (runCatching { close.requestFocus() }.getOrDefault(false)) return@LaunchedEffect
        }
    }
}

@Composable
private fun AccountModal(vm: AppViewModel) {
    val mode = vm.accountMode
    ModalFrame(vm.modeInfo(mode).label, vm::closeModal) {
        val saved = vm.savedAccounts
        if (saved.isEmpty()) {
            val account = vm.auth.modes[mode.id]?.account.orEmpty()
            Text(account.ifBlank { "已登录" }, color = TvColors.text)
            PillButton("退出登录", { vm.logout(mode) })
            return@ModalFrame
        }
        // Several logins kept (#758): one tap switches, 移除 forgets one, 添加账号 signs another in.
        Text("点账号即可切换，切换后重新加载推荐与媒体库", style = MaterialTheme.typography.bodySmall, color = TvColors.textDim)
        saved.forEach { a ->
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
                PillButton(
                    listOf(a.name, a.handle).filter { it.isNotBlank() }.distinct().joinToString(" · "),
                    { if (!a.active) vm.switchAccount(mode, a) },
                    modifier = Modifier.weight(1f),
                    selected = a.active,
                    leading = if (a.active) "✓" else null,
                    marqueeOnFocus = true,
                )
                PillButton("移除", { vm.removeAccount(mode, a) })
            }
        }
        PillButton("添加账号", { vm.startLogin(mode) }, leading = "+")
    }
}

internal fun localPhoneRemoteUrl(url: String): String? {
    val uri = Uri.parse(url)
    if (uri.scheme != "http" || uri.host.isNullOrEmpty() || uri.port !in 1..65535 || uri.path != "/remote") return null
    return uri.buildUpon().encodedAuthority("127.0.0.1:${uri.port}").build().toString()
}

@Composable
private fun PhoneRemoteTouch(url: String, loginLabel: String?, notify: (String) -> Unit) {
    val local = localPhoneRemoteUrl(url)
    if (local == null) {
        Text("助手地址无效，请重新获取地址。", color = TvColors.danger)
        return
    }
    val browser = LocalUriHandler.current
    val context = LocalContext.current
    FlowRow(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        PillButton("在本机浏览器打开", {
            runCatching { browser.openUri(local) }.onFailure { notify("无法打开浏览器，请复制链接后在本机浏览器粘贴") }
        }, selected = true)
        PillButton("复制链接", {
            val clipboard = context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
            val clip = ClipData.newPlainText("扫码助手（仅本机）", local)
            if (Build.VERSION.SDK_INT >= 33) {
                clip.description.extras = PersistableBundle().apply {
                    putBoolean(android.content.ClipDescription.EXTRA_IS_SENSITIVE, true)
                }
            }
            clipboard.setPrimaryClip(clip)
            notify("已复制链接，仅限本机使用")
        })
    }
    if (loginLabel != null) {
        Text("打开后切到「导入登录」，选择「$loginLabel」并粘贴 Cookie。", color = TvColors.textDim)
    }
    if (phoneCanReach(url)) {
        Text("也可以用另一台手机扫码", color = TvColors.text)
        QrCode(url, 180.dp)
        Text("扫码打不开时，请用系统浏览器打开，确认两台设备连接同一 Wi-Fi，关闭移动数据、VPN 或代理后重试。",
            style = MaterialTheme.typography.bodySmall, color = TvColors.textDim)
    } else {
        Text("本机可以直接打开。要让其他手机扫码，请连上 Wi-Fi 后重新获取地址。", color = TvColors.textDim)
    }
}

@Composable
internal fun PhoneRemoteContent(url: String, loginLabel: String?, notify: (String) -> Unit) {
    when {
        url.isEmpty() -> Text("内核没有开启局域网助手", color = TvColors.textDim)
        !LocalIsTv.current -> PhoneRemoteTouch(url, loginLabel, notify)
        !phoneCanReach(url) -> Text(
            "电视还没有局域网地址，手机扫码会连不上。请确认电视已连上 Wi-Fi 或网线，再点「重新获取地址」。",
            style = MaterialTheme.typography.bodyMedium,
            color = TvColors.danger,
        )
        else -> Row(horizontalArrangement = Arrangement.spacedBy(24.dp), verticalAlignment = Alignment.CenterVertically) {
            QrCode(url, 200.dp)
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                if (loginLabel != null) {
                    Text("$loginLabel 暂不支持直接扫码，可用以下两种方式登录：", style = MaterialTheme.typography.bodyMedium, color = TvColors.text)
                    listOf(
                        "手机扫码打开遥控页 → 切到「导入登录」→ 选择「$loginLabel」粘贴 Cookie",
                        "或在左侧「桌面伴侣」一键同步电脑上已登录的账号",
                    ).forEach {
                        Text("· $it", style = MaterialTheme.typography.bodySmall, color = TvColors.textDim)
                    }
                } else {
                    Text("用手机相机扫码（同一 Wi-Fi），无需装 App：", style = MaterialTheme.typography.bodyMedium, color = TvColors.text)
                    listOf("输入中文搜索词，电视直接出结果", "粘贴 BV 号、YouTube 链接、抖音分享口令直达播放", "粘贴 TVBox 订阅、网盘、直播源、代理地址", "导入各平台登录").forEach {
                        Text("· $it", style = MaterialTheme.typography.bodySmall, color = TvColors.textDim)
                    }
                }
                Text(url, style = MaterialTheme.typography.labelSmall, color = TvColors.textFaint)
                Text(
                    "扫码打不开时，请用系统浏览器打开，确认手机和电视在同一局域网，关闭移动数据、VPN 或代理后重试。",
                    style = MaterialTheme.typography.labelSmall,
                    color = TvColors.textDim,
                )
            }
        }
    }
}

@Composable
private fun PhoneRemoteModal(vm: AppViewModel) {
    val isTv = LocalIsTv.current
    val loginMode = vm.phoneRemoteLoginMode
    val loginLabel = loginMode?.let { vm.modeInfo(it).label }
    val title = if (loginLabel != null) "登录 $loginLabel" else "手机扫码助手"
    ModalFrame(title, vm::closeModal) {
        PhoneRemoteContent(vm.remoteWebUrl, loginLabel) { vm.showToast(it) }
        FlowRow(horizontalArrangement = Arrangement.spacedBy(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            if (loginMode != null) {
                PillButton("去 WebDAV 同步", {
                    vm.closeModal()
                    vm.settingsCategory = SettingsCategory.PLATFORM_ACCOUNTS
                    vm.showPage(Page.SETTINGS)
                    if (isTv) vm.intent(UiIntent.EnterContent)
                }, selected = true)
            }
            if (vm.remoteWebUrl.isNotEmpty()) PillButton("重新获取地址", vm::refreshRemoteUrl)
        }
    }
}

// The creator and SSO pages usually supply a PNG, while some poll results already contain the URL.
internal fun douyinLoginUri(code: String): Uri? {
    val target = if (code.startsWith("data:image/")) {
        val base64 = decodeDataImageBase64(code) ?: return null
        runCatching {
            val bytes = Base64.decode(base64, Base64.DEFAULT)
            val bitmap = BitmapFactory.decodeByteArray(bytes, 0, bytes.size) ?: return null
            val width = bitmap.width
            val height = bitmap.height
            val pixels = IntArray(width * height)
            bitmap.getPixels(pixels, 0, width, 0, 0, width, height)
            QRCodeReader().decode(BinaryBitmap(HybridBinarizer(RGBLuminanceSource(width, height, pixels)))).text
        }.getOrNull() ?: return null
    } else code
    val uri = Uri.parse(target)
    return when (uri.scheme?.lowercase()) {
        "https" -> Uri.parse("snssdk1128://webview?url=" + Uri.encode(target))
        "snssdk1128", "snssdk2329", "aweme" -> uri
        else -> null
    }
}

@Composable
private fun LoginModal(vm: AppViewModel) {
    val sms = vm.smsLogin
    if (sms != null) {
        SmsLoginModal(vm, sms)
        return
    }
    val login = vm.login ?: return
    val isTv = LocalIsTv.current
    val readyQr = (login.start as? Load.Ready)?.value
    val code = readyQr?.let { it.qrUrl.ifEmpty { it.verificationUrl } }.orEmpty()
    val supportsSms = modeSupportsSmsLogin(login.mode, vm.auth.modes[login.mode.id])
    val showFallbacks = !isTv || login.retry || login.start is Load.Failed || (readyQr != null && code.isEmpty())
    ModalFrame("扫码登录 ${vm.modeInfo(login.mode).label}", vm::closeLogin) {
        when (val s = login.start) {
            Load.Loading -> Text("正在获取二维码…", color = TvColors.textDim)
            is Load.Failed -> Text(s.error.message, color = TvColors.danger)
            is Load.Ready -> {
                val q = s.value
                val canOpenDouyin = !isTv && login.mode == Mode.DOUYIN && code.isNotEmpty() && !login.retry
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(24.dp, Alignment.CenterHorizontally),
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                    itemVerticalAlignment = Alignment.CenterVertically,
                ) {
                    if (code.isNotEmpty() && !login.retry) {
                        QrCode(code, 220.dp)
                    } else if (!login.retry) {
                        Box(
                            Modifier.size(220.dp).background(TvColors.surfaceHigh, RoundedCornerShape(12.dp)).padding(16.dp),
                            contentAlignment = Alignment.Center,
                        ) {
                            Text("正在加载二维码…", style = MaterialTheme.typography.bodyMedium, color = TvColors.textDim)
                        }
                    }
                    Column(
                        modifier = Modifier.width(300.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                        horizontalAlignment = if (isTv) Alignment.Start else Alignment.CenterHorizontally,
                    ) {
                        if (q.userCode.isNotEmpty()) {
                            Text("设备码", style = MaterialTheme.typography.labelMedium, color = TvColors.textDim)
                            Text(q.userCode, style = MaterialTheme.typography.displaySmall, color = LocalAccent.current)
                            if (q.verificationUrl.isNotEmpty()) Text(q.verificationUrl, style = MaterialTheme.typography.bodySmall, color = TvColors.textDim)
                        }
                        val hint = q.hint.ifEmpty { "打开对应 App 扫一扫" }
                        Text(hint, style = MaterialTheme.typography.bodyMedium, color = TvColors.text)
                        Text(
                            login.message.ifEmpty { if (code.isEmpty()) "正在获取二维码…" else "等待扫码…" },
                            style = MaterialTheme.typography.bodySmall,
                            color = if (login.retry) TvColors.danger else TvColors.textDim,
                        )
                    }
                }
            }
        }
        if (supportsSms || showFallbacks) {
            FlowRow(horizontalArrangement = Arrangement.spacedBy(12.dp, Alignment.CenterHorizontally), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                if (supportsSms) {
                    PillButton("短信验证码登录", { vm.startSmsLogin(login.mode) })
                }
                if (showFallbacks) {
                    if (login.retry || login.start is Load.Failed) {
                        PillButton("刷新二维码", { vm.startLogin(login.mode) }, selected = true)
                    }
                    PillButton("手机扫码导入", {
                        vm.closeLogin()
                        vm.openPhoneRemote(login.mode)
                    })
                    PillButton("桌面伴侣同步", {
                        vm.closeLogin()
                        vm.showPage(Page.COMPANION)
                        if (isTv) vm.intent(UiIntent.EnterContent)
                    })
                }
            }
        }
    }
}

@Composable
private fun SmsLoginModal(vm: AppViewModel, sms: SmsLoginUi) {
    val isTv = LocalIsTv.current
    val accent = LocalAccent.current
    val busy = sms.sending || sms.verifying
    ModalFrame("短信登录 ${vm.modeInfo(sms.mode).label}", vm::closeLogin) {
        Column(
            modifier = Modifier.widthIn(max = 460.dp).fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            SmsInputField(
                label = "手机号码",
                value = sms.mobile,
                placeholder = "11 位手机号（境外如 +886 0912345678）",
                keyboard = KeyboardType.Phone,
                accent = accent,
                onValueChange = vm::updateSmsMobile,
            )
            SmsInputField(
                label = "短信验证码",
                value = sms.code,
                placeholder = "输入 4~8 位数字验证码",
                keyboard = KeyboardType.Number,
                accent = accent,
                onValueChange = vm::updateSmsCode,
            )
            if (sms.error.isNotEmpty()) {
                Text(
                    sms.error,
                    style = MaterialTheme.typography.bodySmall,
                    color = if (sms.captchaRequired) Color(0xFFF59E0B) else TvColors.danger,
                )
            } else if (sms.notice.isNotEmpty()) {
                Text(sms.notice, style = MaterialTheme.typography.bodySmall, color = TvColors.textDim)
            }
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(10.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                val sendLabel = when {
                    sms.sending -> "发送中…"
                    sms.cooldownSec > 0 -> "${sms.cooldownSec}s 后重发"
                    sms.codeSent -> "重新发送"
                    else -> "获取验证码"
                }
                PillButton(
                    sendLabel,
                    { if (!busy && sms.cooldownSec == 0) vm.sendSmsCode() },
                    selected = !sms.codeSent,
                )
                PillButton(
                    if (sms.verifying) "登录中…" else "验证并登录",
                    { if (!busy) vm.verifySmsCode() },
                    selected = sms.codeSent,
                )
                if (modeSupportsQrLogin(sms.mode, vm.modeInfo(sms.mode))) {
                    PillButton("切换扫码登录", { vm.startLogin(sms.mode) })
                }
                PillButton("手机扫码助手", {
                    vm.closeLogin()
                    vm.openPhoneRemote(sms.mode)
                })
                PillButton("桌面伴侣同步", {
                    vm.closeLogin()
                    vm.showPage(Page.COMPANION)
                    if (isTv) vm.intent(UiIntent.EnterContent)
                })
            }
        }
    }
}

@Composable
private fun SmsInputField(
    label: String,
    value: String,
    placeholder: String,
    keyboard: KeyboardType,
    accent: Color,
    onValueChange: (String) -> Unit,
) {
    var focused by remember { mutableStateOf(false) }
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(label, style = MaterialTheme.typography.bodySmall, color = TvColors.textDim)
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .background(TvColors.ground, RoundedCornerShape(10.dp))
                .border(
                    if (focused) TvDims.focusBorder else 1.dp,
                    if (focused) TvColors.focusRing else TvColors.border,
                    RoundedCornerShape(10.dp),
                )
                .padding(horizontal = 14.dp, vertical = 10.dp),
            contentAlignment = Alignment.CenterStart,
        ) {
            BasicTextField(
                value = value,
                onValueChange = onValueChange,
                modifier = Modifier.fillMaxWidth().heightIn(min = 24.dp).onFocusChanged { focused = it.isFocused },
                singleLine = true,
                textStyle = MaterialTheme.typography.bodyMedium.copy(color = TvColors.text),
                cursorBrush = SolidColor(accent),
                keyboardOptions = KeyboardOptions(
                    keyboardType = keyboard,
                    imeAction = ImeAction.Next,
                    autoCorrectEnabled = false,
                ),
                decorationBox = { field ->
                    Box(contentAlignment = Alignment.CenterStart) {
                        if (value.isEmpty()) Text(placeholder, style = MaterialTheme.typography.bodyMedium, color = TvColors.textFaint, maxLines = 1)
                        field()
                    }
                },
            )
        }
    }
}

@Composable
private fun ToastHost(toast: ToastUi?, onDismiss: (ToastUi) -> Unit, modifier: Modifier, bottomExtra: Dp = 0.dp) {
    val manager = LocalAccessibilityManager.current
    LaunchedEffect(toast, manager) {
        if (toast != null) {
            TvTimeout.Message.awaitDismissal(manager)
            onDismiss(toast)
        }
    }
    val isTv = LocalIsTv.current
    AnimatedVisibility(
        toast != null,
        modifier.padding(
            start = if (isTv) TvDims.overscanH else 16.dp,
            end = if (isTv) TvDims.overscanH else 16.dp,
            bottom = (if (isTv) 48.dp else 16.dp) + bottomExtra,
        ),
        enter = fadeIn(),
        exit = fadeOut(),
    ) {
        val t = toast ?: return@AnimatedVisibility
        Text(
            t.message,
            style = MaterialTheme.typography.bodyMedium,
            color = Color.White,
            maxLines = 2,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier
                .semantics { liveRegion = LiveRegionMode.Polite }
                .widthIn(max = 680.dp)
                .background(
                    when (t.level) {
                        ToastLevel.ERROR -> Color(0xF0B3261E)
                        ToastLevel.WARN -> Color(0xF08A5A00)
                        ToastLevel.INFO -> Color(0xF0192131)
                    },
                    RoundedCornerShape(24.dp),
                )
                .padding(horizontal = 24.dp, vertical = 12.dp),
        )
    }
}

@Composable
fun ErrorPane(vm: AppViewModel, error: dev.margbug.mydouyin.tv.core.ErrorDetail, autoFocus: Boolean = false, retry: () -> Unit) {
    if (error.code == NEED_SOURCE) {
        StatusMessage(
            error.message.ifEmpty { "还没有添加片源" }, Modifier.fillMaxWidth().heightIn(min = 180.dp),
            "一键接入内置源",
            {
                vm.addSource(
                    kind = "sub",
                    name = "CineFlow 内置源",
                    url = "builtin://cineflow",
                    onError = { vm.showToast(it) },
                    onDone = { retry() },
                )
            },
            autoFocus,
            secondLabel = "去片源管理",
            onSecond = vm::openSources,
        )
        return
    }
    if (error.code == NEED_LOCAL_T3) {
        StatusMessage(
            error.message + "\n" + LOCAL_T3_OFFER, Modifier.fillMaxWidth().heightIn(min = 180.dp),
            "本机解析 T3", { vm.enableLocalT3(retry) }, autoFocus,
            secondLabel = "连接桌面伴侣", onSecond = { vm.showPage(Page.COMPANION) },
        )
        return
    }
    val msg = error.message
    if ((vm.mode == Mode.DONGPIAN || msg.contains("dongpian", ignoreCase = true)) && msg.contains("403")) {
        StatusMessage(
            "懂片帝服务器拒绝当前地区或代理节点访问（HTTP 403）\n请切换代理节点或直连网络后重试",
            Modifier.fillMaxWidth().heightIn(min = 200.dp),
            actionLabel = "重试",
            onAction = retry,
            focusAction = autoFocus,
            secondLabel = "配置网络代理",
            onSecond = { vm.openPhoneRemote() },
        )
        return
    }
    val supportsQr = modeSupportsQrLogin(vm.mode, vm.modeInfo(vm.mode))
    val supportsSms = modeSupportsSmsLogin(vm.mode, vm.auth.modes[vm.mode.id])
    val loginLabel = when {
        supportsQr && supportsSms -> "扫码 / 短信登录"
        supportsSms -> "短信登录 ${vm.modeInfo(vm.mode).label}"
        !supportsQr -> "登录 ${vm.modeInfo(vm.mode).label}"
        else -> "扫码登录"
    }
    val (label, action) = when (error.action) {
        dev.margbug.mydouyin.tv.core.ErrorAction.LOGIN -> loginLabel to { vm.startLogin(vm.mode) }
        dev.margbug.mydouyin.tv.core.ErrorAction.PROXY -> "用手机填写代理" to { vm.openPhoneRemote() }
        dev.margbug.mydouyin.tv.core.ErrorAction.COMPANION -> "去配对桌面伴侣" to { vm.showPage(Page.COMPANION) }
        else -> "重试" to retry
    }
    StatusMessage(error.message.ifEmpty { "加载失败" }, Modifier.fillMaxWidth().heightIn(min = 180.dp), label, action, autoFocus)
}
