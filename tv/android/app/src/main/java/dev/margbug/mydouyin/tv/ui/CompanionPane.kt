package dev.margbug.mydouyin.tv.ui

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.focusRestorer
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import dev.margbug.mydouyin.tv.core.CompanionPeer
import dev.margbug.mydouyin.tv.core.SavedCompanion
import dev.margbug.mydouyin.tv.ui.theme.LocalAccent
import dev.margbug.mydouyin.tv.ui.theme.TvColors

@Composable
fun CompanionPane(vm: AppViewModel) {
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
            if (!runCatching { discoverFocus.requestFocus() }.getOrDefault(false)) {
                withFrameNanos { }
                runCatching { discoverFocus.requestFocus() }
            }
        }
        if (manualOpen) {
            wasManualOpen = true
        } else if (wasManualOpen) {
            wasManualOpen = false
            if (pairing == null && !runCatching { manualFocus.requestFocus() }.getOrDefault(false)) {
                withFrameNanos { }
                runCatching { manualFocus.requestFocus() }
            }
        }
    }
    Column(
        Modifier
            .fillMaxSize()
            .verticalScroll(rememberScrollState())
            .padding(start = 8.dp, end = 8.dp, top = 8.dp, bottom = 80.dp)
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
            Box(Modifier.size(12.dp).background(if (c.online) TvColors.ok else if (c.paired) TvColors.warning else TvColors.textFaint, RoundedCornerShape(6.dp)))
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
                var confirmUnpair by remember { mutableStateOf(false) }
                PillButton("立即同步", vm::syncCompanion, selected = true)
                Spacer(Modifier.width(10.dp))
                PillButton(
                    if (confirmUnpair) "确认断开" else "断开",
                    {
                        if (confirmUnpair) {
                            confirmUnpair = false
                            vm.unpairCompanion()
                        } else {
                            confirmUnpair = true
                        }
                    },
                    selected = confirmUnpair,
                    onFocus = { if (!it) confirmUnpair = false },
                )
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
                modifier = Modifier.focusRequester(discoverFocus),
                leading = "⌕",
            )
            PillButton(
                "手动输入地址",
                {
                    manualError = ""
                    vm.toggleCompanionManual()
                },
                modifier = Modifier.focusRequester(manualFocus),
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
                            modifier = Modifier.width(236.dp).heightIn(min = 96.dp),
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
        item.active -> TvColors.warning
        item.hasSnapshot -> accent
        else -> TvColors.textFaint
    }
    val (badgeText, badgeColor) = when {
        item.active && item.online -> "当前使用 · 在线" to TvColors.ok
        item.active && item.hasSnapshot -> "当前使用 · 离线缓存生效中" to TvColors.warning
        item.active -> "当前使用 · 离线" to TvColors.warning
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
        var confirmUnpair by remember(item.peerId) { mutableStateOf(false) }
        var confirmRemove by remember(item.peerId) { mutableStateOf(false) }
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            if (item.active) {
                PillButton("立即同步", vm::syncCompanion, selected = true)
                PillButton(
                    if (confirmUnpair) "确认断开" else "断开",
                    {
                        if (confirmUnpair) {
                            confirmUnpair = false
                            vm.unpairCompanion()
                        } else {
                            confirmUnpair = true
                        }
                    },
                    selected = confirmUnpair,
                    onFocus = { if (!it) confirmUnpair = false },
                )
                PillButton(
                    if (confirmRemove) "确认移除" else "移除",
                    {
                        if (confirmRemove) {
                            confirmRemove = false
                            vm.removeSavedCompanion(item.peerId)
                        } else {
                            confirmRemove = true
                        }
                    },
                    selected = confirmRemove,
                    onFocus = { if (!it) confirmRemove = false },
                )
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
                PillButton(
                    if (confirmRemove) "确认移除" else "移除",
                    {
                        if (confirmRemove) {
                            confirmRemove = false
                            vm.removeSavedCompanion(item.peerId)
                        } else {
                            confirmRemove = true
                        }
                    },
                    selected = confirmRemove,
                    onFocus = { if (!it) confirmRemove = false },
                )
            }
        }
    }
}

/** 6-digit pairing code typed with the D-pad (and the number keys on remotes that have them). */
@Composable
private fun PairingPad(vm: AppViewModel, p: PairUi) {
    val firstDigit = remember { FocusRequester() }
    LaunchedEffect(Unit) {
        withFrameNanos { }
        runCatching { firstDigit.requestFocus() }
    }
    BackHandler { vm.cancelPairing() }
    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Text("输入「${p.peer.name.ifEmpty { p.peer.host }}」上显示的 6 位配对码", style = MaterialTheme.typography.titleMedium, color = TvColors.text)
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            (0 until 6).forEach { i ->
                Box(
                    modifier = Modifier.width(52.dp).heightIn(min = 64.dp).background(TvColors.surface, RoundedCornerShape(10.dp)),
                    contentAlignment = Alignment.Center,
                ) {
                    Text(
                        p.code.getOrNull(i)?.toString() ?: "",
                        style = MaterialTheme.typography.headlineMedium,
                        color = TvColors.text,
                        textAlign = TextAlign.Center,
                    )
                }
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
                        modifier = Modifier
                            .then(if (d == "1") Modifier.focusRequester(firstDigit) else Modifier)
                            .then(if (d == "⌫") Modifier.semantics { contentDescription = "退格删除" } else Modifier),
                    )
                }
            }
        }
        PillButton("取消", vm::cancelPairing)
    }
}
