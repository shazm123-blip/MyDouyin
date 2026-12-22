package dev.margbug.mydouyin.tv.ui

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.focusGroup
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.window.DialogProperties
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.focusRestorer
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ModeInfo
import dev.margbug.mydouyin.tv.core.TvSettings
import dev.margbug.mydouyin.tv.core.VideoScaleMode
import dev.margbug.mydouyin.tv.core.runningAbi
import dev.margbug.mydouyin.tv.player.DANMAKU_LINES
import dev.margbug.mydouyin.tv.player.FrameRateMatchMode
import dev.margbug.mydouyin.tv.player.PlaybackController
import dev.margbug.mydouyin.tv.player.danmakuLinesLabel
import dev.margbug.mydouyin.tv.ui.theme.LocalAccent
import dev.margbug.mydouyin.tv.ui.theme.TvColors
import dev.margbug.mydouyin.tv.ui.theme.TvDims

private fun <T> cycle(options: List<T>, current: T): T = options[(options.indexOf(current) + 1).mod(options.size)]

private fun pct(v: Float) = "${(v * 100).toInt()}%"

private fun onOff(v: Boolean) = if (v) "开" else "关"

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
    val accountModes: List<Mode>,
)

internal fun platformSettingsVisibility(
    hiddenModes: Set<Mode>,
    modeInfos: List<ModeInfo> = emptyList(),
): PlatformSettingsVisibility = PlatformSettingsVisibility(
    accountModes = accountSettingsModes(hiddenModes, modeInfos),
)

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
    val category = vm.settingsCategory
    val tabRequesters = remember { SettingsCategory.entries.associateWith { FocusRequester() } }
    val selectedTabFocus = tabRequesters.getValue(category)
    fun set(t: (TvSettings) -> TvSettings) = vm.updateSettings(t)

    LaunchedEffect(vm.pendingSettingsCategoryFocus) {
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
                text = appVersionLine(LocalContext.current),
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
                            .width(232.dp)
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
                                modifier = Modifier.focusRequester(tabRequesters.getValue(tab)),
                                onFocus = { focused ->
                                    if (focused) {
                                        vm.onNonCardContentFocused()
                                        vm.settingsCategory = tab
                                    }
                                },
                                onClick = { vm.settingsCategory = tab },
                            )
                        }
                    }
                    Box(Modifier.width(1.dp).fillMaxHeight().background(TvColors.border))
                    key(category) {
                        TvPivotColumn(
                            modifier = Modifier.weight(1f).fillMaxHeight().focusRestorer(),
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                            contentPadding = PaddingValues(start = 10.dp, end = 10.dp, top = 6.dp, bottom = 120.dp),
                        ) {
                            when (category) {
                                SettingsCategory.GENERAL -> generalSettingsItems(vm, s, ::set)
                                SettingsCategory.DANMAKU_SUBTITLE -> danmakuSubtitleSettingsItems(s, ::set)
                                SettingsCategory.PLATFORMS -> platformManagementItems(vm, s, hidden, ::set)
                                SettingsCategory.PLATFORM_ACCOUNTS -> platformAccountSettingsItems(vm, s, hidden, ::set)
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
                                SettingsCategory.GENERAL -> generalSettingsItems(vm, s, ::set)
                                SettingsCategory.DANMAKU_SUBTITLE -> danmakuSubtitleSettingsItems(s, ::set)
                                SettingsCategory.PLATFORMS -> platformManagementItems(vm, s, hidden, ::set)
                                SettingsCategory.PLATFORM_ACCOUNTS -> platformAccountSettingsItems(vm, s, hidden, ::set)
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
            accent = if (cinema.earcPassthrough && caps.hasBitstreamSupport) earcStatusColor() else TvColors.text,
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

@Composable
internal fun earcStatusColor() = if (TvColors.isDark) TvColors.scoreGold else TvColors.warning

@Composable
private fun CacheUsageRow(vm: AppViewModel) {
    val loader = vm.imageLoader
    val client = vm.client
    val saved = vm.confirmedSettings
    val version = vm.cacheUsageVersion
    var usage by remember { mutableStateOf("计算中…") }
    var videoUsage by remember { mutableStateOf("0 B") }
    // The limit shown by the picker is optimistic. Read after the core finishes eviction.
    LaunchedEffect(loader, client, saved.cacheMiB, saved.adaptiveCache, version) {
        val snapshot = vm.cacheUsage()
        usage = snapshot.general ?: "暂不可用"
        videoUsage = snapshot.video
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
            val rates = PlaybackController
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
        var confirmClearGeneral by remember { mutableStateOf(false) }
        SettingRow(
            label = if (confirmClearGeneral) "确认清理通用缓存？" else "清理通用缓存",
            value = when {
                vm.clearingCache -> "清理中…"
                confirmClearGeneral -> "再次点击确认清空页面与封面"
                else -> "清空页面与封面（保留账号与历史）"
            },
            valueColor = if (confirmClearGeneral) TvColors.danger else TvColors.textDim,
            modifier = Modifier.onFocusChanged { if (!it.hasFocus) confirmClearGeneral = false },
            onClick = {
                if (vm.clearingCache) return@SettingRow
                if (confirmClearGeneral) {
                    confirmClearGeneral = false
                    vm.clearGeneralCache()
                } else {
                    confirmClearGeneral = true
                }
            },
        )
    }
    item {
        val videoCapLabel = when (vm.videoCacheMiB) {
            0 -> "已关闭"
            128 -> "128 MiB（默认）"
            else -> "${vm.videoCacheMiB} MiB"
        }
        SettingRow(
            label = "点播视频缓存上限",
            value = videoCapLabel,
            onClick = vm::cycleVideoCacheMiB,
        )
    }
    item {
        var confirmClearVideo by remember { mutableStateOf(false) }
        SettingRow(
            label = if (confirmClearVideo) "确认清理点播视频缓存？" else "清理点播视频缓存",
            value = when {
                vm.clearingCache -> "清理中…"
                confirmClearVideo -> "再次点击确认清空本地视频分片"
                else -> "清空本地视频分片缓存"
            },
            valueColor = if (confirmClearVideo) TvColors.danger else TvColors.textDim,
            modifier = Modifier.onFocusChanged { if (!it.hasFocus) confirmClearVideo = false },
            onClick = {
                if (vm.clearingCache) return@SettingRow
                if (confirmClearVideo) {
                    confirmClearVideo = false
                    vm.clearVideoCache()
                } else {
                    confirmClearVideo = true
                }
            },
        )
    }
    item { SettingsHeader("索尼影院与音画（HDMI eARC）") }
    item {
        val cinema = vm.cinemaPrefs
        SettingRow(
            label = "HDMI eARC 音频源码透传",
            value = if (cinema.earcPassthrough) "开 · Atmos / DTS 直通" else "关 · PCM 软解",
            valueColor = if (cinema.earcPassthrough) earcStatusColor() else TvColors.textDim,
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
        SettingRow("播放时间显示", vm.tvPlayerClockMode.label) { vm.cycleTvPlayerClockMode() }
    }
    item {
        SettingRow("短视频画面缩放", s.shortVideoScale.label) {
            set { it.copy(shortVideoScale = cycle(VideoScaleMode.entries, it.shortVideoScale)) }
        }
    }
    item { SettingsHeader("关于与诊断") }
    item {
        val context = LocalContext.current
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
        modifier = Modifier
            .padding(top = 14.dp, bottom = 2.dp)
            .semantics { heading() },
    )
}

@Composable
private fun CacheBudgetDialog(current: Int, dismiss: () -> Unit, save: (Int) -> Unit) {
    var value by remember { mutableStateOf(current.toString()) }
    val first = remember { FocusRequester() }
    val size = value.toIntOrNull() ?: 0
    Dialog(
        onDismissRequest = dismiss,
        properties = DialogProperties(usePlatformDefaultWidth = false),
    ) {
        Column(
            Modifier
                .padding(horizontal = TvDims.overscanH, vertical = TvDims.overscanV)
                .widthIn(max = 520.dp)
                .fillMaxWidth()
                .background(TvColors.surface, RoundedCornerShape(20.dp))
                .padding(22.dp)
                .focusProperties { onExit = { cancelFocusChange() } }
                .focusGroup(),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Text("通用缓存上限", style = MaterialTheme.typography.titleLarge, color = TvColors.text)
            Text("图片、页面与目录共用。调低会回收旧缓存，保留视频缓存和下载。", color = TvColors.textDim)
            SettingRow(
                label = "常用大小",
                value = "$size MiB",
                modifier = Modifier.focusRequester(first),
            ) { value = cycle(generalCacheOptions, size).toString() }
            TvTextField(
                label = "自定义 256–8192 MiB",
                value = value,
                placeholder = "例如 512",
                onValueChange = { if (it.length <= 4 && it.all(Char::isDigit)) value = it },
                keyboardType = KeyboardType.Number,
                imeAction = ImeAction.Done,
                onDone = { if (size in 256..8192) save(size) },
            )
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                PillButton("取消", dismiss)
                PillButton("默认", { value = "512" })
                if (size in 256..8192) PillButton("保存", { save(size) }, selected = true)
            }
        }
        LaunchedEffect(Unit) {
            withFrameNanos { }
            first.requestFocusSafely()
        }
    }
}
