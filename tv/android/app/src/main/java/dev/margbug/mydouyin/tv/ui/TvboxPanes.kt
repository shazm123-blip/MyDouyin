package dev.margbug.mydouyin.tv.ui

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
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
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.itemsIndexed
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.withFrameNanos
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.focusRestorer
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.key
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.input.key.type
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import dev.margbug.mydouyin.tv.core.ChannelKind
import dev.margbug.mydouyin.tv.core.LiveGroup
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.SourceEntry
import dev.margbug.mydouyin.tv.core.TvboxSources
import dev.margbug.mydouyin.tv.ui.theme.LocalAccent
import dev.margbug.mydouyin.tv.ui.theme.TvColors
import dev.margbug.mydouyin.tv.ui.theme.TvDims

@Composable
internal fun LocalT3Setting(vm: AppViewModel) {
    val enabled = vm.settings.tvboxLocalT3
    SettingRow(
        label = "允许电视本机解析 T3 源（实验）",
        value = if (enabled) "开" else "关",
        valueColor = if (enabled) LocalAccent.current else TvColors.textDim,
    ) { vm.updateSettings { it.copy(tvboxLocalT3 = !it.tvboxLocalT3) } }
    Text(
        "本机只运行安装包已登记的 HTTPS 插件，下载和缓存均须通过 SHA-256 校验。未登记、跳转或版本不符的插件会被阻止。请仅使用可信订阅。",
        style = MaterialTheme.typography.bodySmall,
        color = TvColors.textDim,
    )
}

@Composable
internal fun T3Diagnostics(local: List<String>, skipped: List<String>) {
    if (local.isNotEmpty()) {
        Text("本机可解析 · " + local.joinToString("、", limit = 6, truncated = "等"), style = MaterialTheme.typography.bodySmall, color = LocalAccent.current)
    }
    if (skipped.isNotEmpty()) {
        Text("本机已跳过 · " + skipped.joinToString("、", limit = 6, truncated = "等"), style = MaterialTheme.typography.bodySmall, color = TvColors.textDim)
    }
}

/** Subscriptions, disks and live sources. Supports both phone push and inline adding with custom User-Agent. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun SourcesPane(vm: AppViewModel) {
    val isTv = LocalIsTv.current
    var addFormOpen by rememberSaveable { mutableStateOf(false) }
    var addKind by rememberSaveable { mutableStateOf("live") }
    var addName by rememberSaveable { mutableStateOf("") }
    var addUrl by rememberSaveable { mutableStateOf("") }
    var addUserAgent by rememberSaveable { mutableStateOf("") }
    var addError by rememberSaveable { mutableStateOf("") }
    var submitting by rememberSaveable { mutableStateOf(false) }

    Column(Modifier.fillMaxSize().padding(top = 8.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("片源管理", style = MaterialTheme.typography.headlineSmall, color = TvColors.text)
            Spacer(Modifier.width(16.dp))
            if (isTv) {
                KeyHint("OK", "启用")
                Spacer(Modifier.width(12.dp))
                KeyHint("长按 OK", "管理")
            } else Text("长按管理", style = MaterialTheme.typography.labelSmall, color = TvColors.textDim)
        }
        when (val s = vm.sources) {
            Load.Loading -> StatusMessage("加载中…")
            is Load.Failed -> ErrorPane(vm, s.error, retry = vm::refreshSources)
            is Load.Ready -> LazyColumn(
                Modifier.fillMaxSize().focusRestorer(),
                verticalArrangement = Arrangement.spacedBy(18.dp),
                contentPadding = PaddingValues(start = 8.dp, end = 8.dp, top = 16.dp, bottom = 120.dp),
            ) {
                item {
                    val hasBuiltin = s.value.subscriptions.any { it.url.equals("builtin://cineflow", ignoreCase = true) }
                    FlowRow(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        if (!hasBuiltin) {
                            PillButton(
                                text = if (submitting) "接入中…" else "一键接入内置源（CineFlow 11 站）",
                                onClick = {
                                    if (submitting) return@PillButton
                                    submitting = true
                                    vm.addSource(
                                        kind = "sub",
                                        name = "CineFlow 内置源",
                                        url = "builtin://cineflow",
                                        onError = { msg ->
                                            submitting = false
                                            vm.showToast(msg)
                                        },
                                        onDone = { submitting = false },
                                    )
                                },
                                selected = true,
                                leading = "⚡",
                            )
                        }
                        PillButton("用手机添加订阅 / 网盘", vm::openPhoneRemote, selected = hasBuiltin, leading = "📱")
                        PillButton(
                            if (addFormOpen) "收起添加表单" else "手动添加订阅",
                            {
                                addFormOpen = !addFormOpen
                                addError = ""
                            },
                            selected = addFormOpen,
                        )
                        PillButton("从电脑同步", { vm.showPage(Page.COMPANION) })
                    }
                }
                if (addFormOpen) {
                    item {
                        AddSourceForm(
                            kind = addKind,
                            name = addName,
                            url = addUrl,
                            userAgent = addUserAgent,
                            error = addError,
                            submitting = submitting,
                            onKindChange = {
                                addKind = it
                                addError = ""
                            },
                            onNameChange = {
                                addName = it
                                addError = ""
                            },
                            onUrlChange = {
                                addUrl = it
                                addError = ""
                            },
                            onUserAgentChange = {
                                addUserAgent = it
                                addError = ""
                            },
                            onSubmit = {
                                if (submitting) return@AddSourceForm
                                val cleanUrl = addUrl.trim()
                                if (cleanUrl.isEmpty()) {
                                    addError = "请填写片源地址"
                                    return@AddSourceForm
                                }
                                submitting = true
                                addError = ""
                                vm.addSource(
                                    kind = addKind,
                                    name = addName,
                                    url = cleanUrl,
                                    userAgent = addUserAgent,
                                    onError = { msg ->
                                        submitting = false
                                        addError = msg
                                    },
                                    onDone = {
                                        submitting = false
                                        addName = ""
                                        addUrl = ""
                                        addUserAgent = ""
                                        addError = ""
                                        addFormOpen = false
                                    },
                                )
                            },
                            onCancel = {
                                addFormOpen = false
                                addError = ""
                            },
                        )
                    }
                }
                item { SourceRow(SourceGroup.SUB, s.value, vm) { vm.activateSource(it.id) } }
                item { SourceRow(SourceGroup.DISK, s.value, vm) { vm.openDisk(it.id, it.name) } }
                item { SourceRow(SourceGroup.LIVE, s.value, vm) { vm.channels.valueOrNull?.firstOrNull { it.kind == ChannelKind.LIVE }?.let(vm::selectChannel) } }
                item(key = "tvbox-proxy") {
                    SettingRow(
                        label = "MyTV 使用代理",
                        value = tvboxProxySummary(vm.settings),
                        valueColor = if (vm.settings.tvboxUseProxy) LocalAccent.current else TvColors.textDim,
                    ) {
                        vm.updateSettings { it.copy(tvboxUseProxy = !it.tvboxUseProxy) }
                    }
                }
                item(key = "tvbox-local-t3") {
                    LocalT3Setting(vm)
                    if (vm.settings.tvboxLocalT3) T3Diagnostics(s.value.localType3, s.value.skippedType3)
                }
                if (!vm.settings.tvboxLocalT3 && s.value.skippedType3.isNotEmpty()) item {
                    val names = s.value.skippedType3
                    Text(
                        "已跳过 ${names.size} 个安卓源（type-3）：${names.take(6).joinToString("、")}${if (names.size > 6) " 等" else ""}。" +
                            "开启后仅可运行已登记并通过校验的 DEX 插件。Python / JS 源仍需桌面伴侣。",
                        style = MaterialTheme.typography.bodySmall,
                        color = TvColors.textDim,
                    )
                }
                item {
                    Text(
                        if (s.value.tmdbKey.isEmpty()) "TMDB Key 未设置：海报与评分来自片源本身" else "TMDB 已启用",
                        style = MaterialTheme.typography.bodySmall,
                        color = TvColors.textDim,
                    )
                }
            }
        }
    }
}

@Composable
private fun AddSourceForm(
    kind: String,
    name: String,
    url: String,
    userAgent: String,
    error: String,
    submitting: Boolean,
    onKindChange: (String) -> Unit,
    onNameChange: (String) -> Unit,
    onUrlChange: (String) -> Unit,
    onUserAgentChange: (String) -> Unit,
    onSubmit: () -> Unit,
    onCancel: () -> Unit,
) {
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .background(TvColors.surface, RoundedCornerShape(14.dp))
            .padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Text(
            if (kind == "live") "添加直播源（M3U / TXT）" else "添加 TVBox 订阅",
            style = MaterialTheme.typography.titleMedium,
            color = TvColors.text,
        )
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            PillButton("直播源（M3U / TXT）", { onKindChange("live") }, selected = kind == "live")
            PillButton("TVBox 订阅", { onKindChange("sub") }, selected = kind == "sub")
        }
        SourceInputField(
            label = "名称（选填）",
            value = name,
            placeholder = if (kind == "live") "例如：家用直播" else "例如：家用订阅",
            onValueChange = onNameChange,
        )
        SourceInputField(
            label = "地址",
            value = url,
            placeholder = "https://...",
            keyboardType = KeyboardType.Uri,
            onValueChange = onUrlChange,
        )
        SourceInputField(
            label = "User-Agent（选填）",
            value = userAgent,
            placeholder = "例如：AptvPlayer/1.4.10（留空使用默认）",
            imeAction = ImeAction.Done,
            onDone = onSubmit,
            onValueChange = onUserAgentChange,
        )
        if (error.isNotEmpty()) {
            Text(error, color = TvColors.danger, style = MaterialTheme.typography.bodySmall)
        }
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            PillButton(
                text = if (submitting) "添加中…" else if (kind == "live") "添加直播源" else "添加订阅",
                onClick = onSubmit,
                selected = true,
            )
            PillButton("取消", onCancel)
        }
    }
}

@Composable
private fun SourceInputField(
    label: String,
    value: String,
    placeholder: String,
    keyboardType: KeyboardType = KeyboardType.Text,
    imeAction: ImeAction = ImeAction.Next,
    onDone: () -> Unit = {},
    onValueChange: (String) -> Unit,
) {
    val accent = LocalAccent.current
    var focused by remember { mutableStateOf(false) }
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(label, style = MaterialTheme.typography.labelSmall, color = TvColors.textDim)
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .background(if (focused) TvColors.surfaceHigh else TvColors.ground, RoundedCornerShape(10.dp))
                .border(TvDims.focusBorder, if (focused) TvColors.focusRing else Color.Transparent, RoundedCornerShape(10.dp))
                .padding(horizontal = 12.dp, vertical = 10.dp),
            contentAlignment = Alignment.CenterStart,
        ) {
            BasicTextField(
                value = value,
                onValueChange = onValueChange,
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = 24.dp)
                    .onFocusChanged { focused = it.isFocused },
                singleLine = true,
                textStyle = MaterialTheme.typography.bodyMedium.copy(color = TvColors.text),
                cursorBrush = SolidColor(accent),
                keyboardOptions = KeyboardOptions(keyboardType = keyboardType, imeAction = imeAction),
                keyboardActions = KeyboardActions(onDone = { onDone() }),
                decorationBox = { field ->
                    Box(contentAlignment = Alignment.CenterStart) {
                        if (value.isEmpty()) {
                            Text(placeholder, color = TvColors.textFaint, style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                        field()
                    }
                },
            )
        }
    }
}

enum class SourceGroup(val kind: String, val title: String, val action: String, val impact: String) {
    SUB("sub", "订阅", "启用订阅", "将移除此订阅及其提供的站点和直播频道。"),
    DISK("disk", "网盘", "打开网盘", "仅移除网盘连接，网盘中的文件会保留。"),
    LIVE("live", "直播源", "查看直播频道", "将移除此直播源及其提供的频道。");

    fun entries(s: TvboxSources) = when (this) {
        SUB -> s.subscriptions
        DISK -> s.disks
        LIVE -> s.lives
    }

    fun without(s: TvboxSources, entry: SourceEntry): TvboxSources {
        val remaining = entries(s).filterNot { it.id == entry.id && !it.fromSub }
        return when (this) {
            DISK -> s.copy(disks = remaining)
            LIVE -> s.copy(lives = remaining)
            SUB -> if (s.activeSubId == entry.id || entry.active) {
                s.copy(subscriptions = remaining, activeSubId = "", lives = s.lives.filterNot { it.fromSub },
                    skippedType3 = emptyList(), localType3 = emptyList())
            } else s.copy(subscriptions = remaining)
        }
    }
}

@Composable
private fun SourceMenu(
    group: SourceGroup,
    entry: SourceEntry,
    busy: Boolean,
    dismiss: () -> Unit,
    open: () -> Unit,
    delete: (onError: (String) -> Unit) -> Unit,
) {
    var confirm by remember(entry) { mutableStateOf(false) }
    var error by remember(entry) { mutableStateOf("") }
    var attempt by remember(entry) { mutableIntStateOf(0) }
    Dialog(onDismissRequest = { if (!busy) dismiss() }) {
        val cancel = remember { FocusRequester() }
        Column(
            Modifier.width(420.dp).background(TvColors.surfaceHigh, RoundedCornerShape(18.dp))
                .padding(24.dp).onPreviewKeyEvent { event ->
                    when {
                        busy || event.nativeKeyEvent.repeatCount > 0 -> true
                        event.key == Key.Back -> {
                            if (event.type == KeyEventType.KeyUp) dismiss()
                            true
                        }
                        else -> false
                    }
                },
            verticalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            Text(if (confirm) "删除${group.title}？" else "管理${group.title}", color = TvColors.text,
                style = MaterialTheme.typography.titleLarge)
            Text(entry.name.ifBlank { entry.id }, color = TvColors.text, maxLines = 2, overflow = TextOverflow.Ellipsis)
            if (entry.fromSub) Text("由订阅提供，无法单独删除。", color = TvColors.textDim)
            if (confirm) Text(group.impact, color = TvColors.textDim)
            if (error.isNotEmpty()) Text("删除失败 · $error", color = TvColors.text, maxLines = 2)
            // A fast failure can start and finish before Compose draws the busy state.
            key(confirm, busy, attempt) {
                if (busy) Text("正在删除…", color = TvColors.text)
                else {
                    PillButton("取消", dismiss, Modifier.focusRequester(cancel))
                    if (!confirm) PillButton(group.action, open)
                    // Keep separate callbacks so a repeated menu click cannot confirm.
                    if (confirm) {
                        PillButton("确认删除", {
                            attempt++
                            error = ""
                            delete { error = it.ifBlank { "请稍后重试" } }
                        })
                    } else if (!entry.fromSub) {
                        PillButton("删除", { confirm = true })
                    }
                    LaunchedEffect(Unit) {
                        withFrameNanos { }
                        cancel.requestFocusSafely()
                    }
                }
            }
        }
    }
}

@Composable
private fun SourceRow(group: SourceGroup, sources: TvboxSources, vm: AppViewModel, onOpen: (SourceEntry) -> Unit) {
    val accent = LocalAccent.current
    val list = group.entries(sources)
    val title = group.title
    val state = rememberLazyListState()
    var selected by remember { mutableStateOf<SourceEntry?>(null) }
    var restore by remember { mutableIntStateOf(-1) }
    val target = restore.coerceAtMost(list.lastIndex.coerceAtLeast(0))
    val focus = remember { FocusRequester() }
    selected?.let { entry ->
        val index = list.indexOf(entry)
        if (index < 0) LaunchedEffect(entry) { selected = null }
        else SourceMenu(group, entry, vm.deletingSource,
            dismiss = { selected = null },
            open = { selected = null; onOpen(entry) },
            delete = { onError ->
                vm.deleteSource(group, entry, onError) {
                    selected = null
                    restore = index
                }
            },
        )
    }
    if (restore >= 0 && list.isNotEmpty()) LaunchedEffect(target) { state.scrollToItem(target) }
    @Composable
    fun RestoreFocus() {
        LaunchedEffect(Unit) {
            withFrameNanos { }
            focus.requestFocusSafely()
            restore = -1
        }
    }
    Column {
        SectionTitle("$title · ${list.size}")
        if (list.isEmpty()) {
            PillButton("用手机添加$title", vm::openPhoneRemote, Modifier.focusRequester(focus))
            if (restore >= 0) RestoreFocus()
            return@Column
        }
        LazyRow(
            state = state,
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            contentPadding = PaddingValues(horizontal = 10.dp, vertical = 8.dp),
            modifier = Modifier.focusRestorer(),
        ) {
            itemsIndexed(list, key = { i, src -> "${src.id}:$i" }) { index, src ->
                val active = src.active || (group == SourceGroup.SUB && src.id == sources.activeSubId)
                if (index == target) RestoreFocus()
                var cardFocused by remember { mutableStateOf(false) }
                TvSurface(
                    onClick = { onOpen(src) },
                    onLongClick = { if (selected == null) selected = src },
                    onFocus = { cardFocused = it },
                    modifier = Modifier.size(width = 236.dp, height = 84.dp)
                        .then(if (index == target) Modifier.focusRequester(focus) else Modifier),
                    shape = RoundedCornerShape(14.dp),
                ) {
                    Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Text(
                                (if (active) "✓ " else "") + src.name.ifEmpty { src.id },
                                style = MaterialTheme.typography.titleSmall,
                                color = if (cardFocused) TvColors.focusText else TvColors.text,
                                maxLines = 1,
                                softWrap = false,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f, fill = false),
                            )
                            if (src.userAgent.isNotEmpty()) {
                                Text(
                                    "自定义 UA",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = if (cardFocused) TvColors.focusText else accent,
                                    maxLines = 1,
                                    softWrap = false,
                                    modifier = Modifier
                                        .background(
                                            if (cardFocused) TvColors.focusText.copy(alpha = 0.14f) else accent.copy(alpha = 0.16f),
                                            RoundedCornerShape(6.dp),
                                        )
                                        .padding(horizontal = 6.dp, vertical = 1.dp),
                                )
                            }
                        }
                        Text(
                            src.url,
                            style = MaterialTheme.typography.labelSmall,
                            color = if (cardFocused) TvColors.focusText.copy(alpha = 0.78f) else TvColors.textDim,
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

/** OpenList / WebDAV browser. Back goes up one folder (handled in [AppViewModel.onKey]). */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun DiskPane(vm: AppViewModel) {
    val folders = rememberSaveableStateHolder()
    val depth = vm.disk?.path?.size ?: 0
    folders.SaveableStateProvider(depth) {
        DiskFolder(vm) { folders.removeState(depth + 1) }
    }
}

@Composable
@OptIn(ExperimentalFoundationApi::class)
private fun DiskFolder(vm: AppViewModel, enteringChild: () -> Unit) {
    var restore by rememberSaveable { mutableStateOf<String?>(null) }
    val d = vm.disk
    if (d == null) {
        val disks = vm.sources.valueOrNull?.disks.orEmpty()
        Column(Modifier.fillMaxSize().padding(top = 8.dp)) {
            Text("网盘", style = MaterialTheme.typography.headlineSmall, color = TvColors.text)
            when {
                vm.sources is Load.Loading -> StatusMessage("加载中…")
                disks.isEmpty() -> StatusMessage("还没有网盘。用手机扫码助手添加 OpenList / WebDAV。", actionLabel = "打开手机扫码助手", onAction = vm::openPhoneRemote)
                else -> LazyColumn(
                    Modifier.focusRestorer(),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                    contentPadding = PaddingValues(start = 8.dp, end = 8.dp, top = 16.dp, bottom = if (LocalIsTv.current) 120.dp else 24.dp),
                ) {
                    itemsIndexed(disks, key = { i, disk -> "${disk.id}:$i" }) { _, disk ->
                        ListRow("🗄", disk.name.ifEmpty { disk.id }, disk.url,
                            restore = restore == disk.id, restored = { restore = null }) {
                            enteringChild()
                            restore = disk.id
                            vm.openDisk(disk.id, disk.name)
                        }
                    }
                }
            }
        }
        return
    }
    Column(Modifier.fillMaxSize().padding(top = 8.dp)) {
        Text("${d.sourceName} ${d.path.last()}", style = MaterialTheme.typography.titleLarge, color = TvColors.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
        val upLabel = if (d.path.size > 1) "上一级" else "网盘列表"
        if (LocalIsTv.current) KeyHint("返回", upLabel) else PillButton(upLabel, { vm.diskUp() }, leading = "‹")
        when (val e = d.entries) {
            Load.Loading -> StatusMessage("加载中…")
            is Load.Failed -> ErrorPane(vm, e.error) { vm.listDisk() }
            is Load.Ready -> if (e.value.isEmpty()) {
                StatusMessage("空文件夹")
            } else {
                CompositionLocalProvider(LocalBringIntoViewSpec provides PivotSpec(0.4f)) {
                    LazyColumn(
                        Modifier.fillMaxSize().focusRestorer(),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                        contentPadding = PaddingValues(start = 8.dp, end = 8.dp, top = 12.dp, bottom = if (LocalIsTv.current) 120.dp else 24.dp),
                    ) {
                        itemsIndexed(e.value, key = { i, entry -> "${entry.path}:$i" }) { _, entry ->
                            ListRow(
                                if (entry.isDir) "📁" else if (entry.isVideo) "🎬" else "📄",
                                entry.name,
                                if (entry.isDir) "" else formatSize(entry.size),
                                enabled = entry.isDir || entry.isVideo,
                                restore = restore == entry.path, restored = { restore = null },
                            ) {
                                if (entry.isDir) enteringChild()
                                restore = entry.path
                                vm.diskEnter(entry)
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun ListRow(
    icon: String, title: String, meta: String, enabled: Boolean = true,
    restore: Boolean, restored: () -> Unit, onClick: () -> Unit,
) {
    val focus = remember { FocusRequester() }
    // Request only on mount after returning, never while leaving the folder.
    LaunchedEffect(Unit) {
        if (restore) {
            runCatching { focus.requestFocus() }
            restored()
        }
    }
    var focused by remember { mutableStateOf(false) }
    val titleStyle = MaterialTheme.typography.bodyLarge
    TvSurface(
        onClick = { if (enabled) onClick() },
        modifier = Modifier.fillMaxWidth().heightIn(min = 50.dp).focusRequester(focus),
        shape = RoundedCornerShape(10.dp),
        onFocus = { focused = it },
        focusScale = 1.0f,
    ) {
        Row(
            Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp),
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(icon, style = MaterialTheme.typography.bodyLarge)
            Text(
                title,
                style = if (focused && enabled) titleStyle.copy(fontWeight = FontWeight.SemiBold) else titleStyle,
                color = when {
                    !enabled -> TvColors.textFaint
                    focused -> TvColors.focusText
                    else -> TvColors.text
                },
                maxLines = 1,
                softWrap = false,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            if (meta.isNotEmpty()) {
                Text(
                    meta,
                    style = MaterialTheme.typography.bodySmall,
                    color = if (focused) TvColors.focusText.copy(alpha = 0.8f) else TvColors.textDim,
                    maxLines = 1,
                    softWrap = false,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.widthIn(max = 260.dp),
                )
            }
        }
    }
}

private fun formatSize(bytes: Long): String = when {
    bytes <= 0 -> ""
    bytes >= 1L shl 30 -> "%.1f GB".format(bytes / (1L shl 30).toDouble())
    bytes >= 1L shl 20 -> "%.0f MB".format(bytes / (1L shl 20).toDouble())
    else -> "${bytes / 1024} KB"
}

/** MyTV live: groups on the left, channels on the right; OK tunes in. */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun LivePane(vm: AppViewModel) {
    when (val g = vm.liveGroups) {
        Load.Loading -> StatusMessage("加载直播频道…")
        is Load.Failed -> ErrorPane(vm, g.error, retry = vm::refreshLiveGroups)
        is Load.Ready -> {
            val groups = g.value
            if (groups.isEmpty()) {
                StatusMessage("还没有直播源。用手机扫码助手粘贴 M3U 地址。", actionLabel = "打开手机扫码助手", onAction = vm::openPhoneRemote)
                return
            }
            var selected by rememberSaveable { mutableIntStateOf(0) }
            val groupIndex = if (selected in groups.indices) selected else 0
            if (!LocalIsTv.current) {
                Column(Modifier.fillMaxSize().padding(top = 8.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        itemsIndexed(groups, key = { i, it -> "${it.name}#$i" }) { i, group ->
                            PillButton("${group.name} ${group.channels.size}", { selected = i }, selected = i == groupIndex)
                        }
                    }
                    LiveChannelGrid(vm, groups, groupIndex, Modifier.fillMaxSize())
                }
                return
            }
            Row(Modifier.fillMaxSize().padding(top = 8.dp), horizontalArrangement = Arrangement.spacedBy(20.dp)) {
                LazyColumn(
                    Modifier.width(176.dp).fillMaxHeight().focusRestorer(),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                    contentPadding = PaddingValues(start = 8.dp, end = 8.dp, top = 6.dp, bottom = 96.dp),
                ) {
                    itemsIndexed(groups, key = { i, it -> "${it.name}#$i" }) { i, grp ->
                        PillButton("${grp.name} ${grp.channels.size}", { selected = i }, Modifier.fillMaxWidth(), selected = i == groupIndex, onFocus = { if (it) selected = i })
                    }
                }
                LiveChannelGrid(vm, groups, groupIndex, Modifier.weight(1f).fillMaxHeight())
            }
        }
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun LiveChannelGrid(vm: AppViewModel, groups: List<LiveGroup>, group: Int, modifier: Modifier) {
    val isTv = LocalIsTv.current
    BoxWithConstraints(modifier) {
        val columns = if (isTv) 3 else tabletColumns(maxWidth - 8.dp, 164.dp, 12.dp)
        key(group) {
            CompositionLocalProvider(LocalBringIntoViewSpec provides PivotSpec(0.4f)) {
                LazyVerticalGrid(
                    GridCells.Fixed(columns),
                    Modifier.fillMaxSize().focusRestorer(),
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                    contentPadding = PaddingValues(start = 10.dp, end = 10.dp, top = 8.dp, bottom = if (isTv) 120.dp else 20.dp),
                ) {
                    itemsIndexed(groups[group].channels, key = { i, channel -> "${channel.id}#$i" }) { i, channel ->
                        var chFocused by remember { mutableStateOf(false) }
                        TvSurface(
                            onClick = { vm.playTvboxLive(groups, group, i) },
                            onFocus = { chFocused = it },
                            modifier = Modifier.fillMaxWidth().height(64.dp),
                            shape = RoundedCornerShape(12.dp),
                        ) {
                            Row(
                                Modifier.fillMaxSize().padding(horizontal = 12.dp),
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                if (channel.logo.isNotEmpty()) {
                                    Cover(
                                        vm.client?.imageUrl(channel.logo, Mode.TVBOX) ?: channel.logo,
                                        Modifier.size(width = 56.dp, height = 36.dp),
                                        contentScale = androidx.compose.ui.layout.ContentScale.Fit,
                                        maxDecodeWidthPx = 160,
                                        maxDecodeHeightPx = 104,
                                    )
                                }
                                Text(
                                    channel.name,
                                    style = MaterialTheme.typography.titleSmall,
                                    color = if (chFocused) TvColors.focusText else TvColors.text,
                                    maxLines = 1,
                                    softWrap = false,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.weight(1f),
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}
