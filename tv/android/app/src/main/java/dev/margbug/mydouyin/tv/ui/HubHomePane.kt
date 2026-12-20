package dev.margbug.mydouyin.tv.ui

import androidx.compose.animation.Crossfade
import androidx.compose.animation.core.tween
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.focusGroup
import androidx.compose.foundation.gestures.LocalBringIntoViewSpec
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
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
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.withFrameNanos
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.focusRestorer
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ModeInfo
import dev.margbug.mydouyin.tv.remote.UiIntent
import dev.margbug.mydouyin.tv.ui.designsystem.LocalMyDouyinColors
import dev.margbug.mydouyin.tv.ui.theme.TvColors
import dev.margbug.mydouyin.tv.ui.theme.TvDims
import dev.margbug.mydouyin.tv.ui.theme.accentOf
import kotlinx.coroutines.delay

/**
 * Unified "继续观看" Cinema Hub landing page (0 upstream network requests on cold start).
 * - Top half: Apple TV / Infuse-style fading Hero Banner of the most recent unfinished item.
 * - Middle: "继续观看" horizontal lane (local history + WebDAV synced state).
 * - Bottom: Platform shortcuts stay available during loading and recovery.
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun HubHomePane(vm: AppViewModel) {
    val history = vm.history
    val refresh = vm.historyRefresh
    val historyItems = remember(history) {
        history.valueOrNull.orEmpty().filter { it.source in Mode.TV_PROFILE_MODES }
    }
    val failure = (history as? Load.Failed) ?: (refresh as? Load.Failed)
    val loading = history is Load.Loading || refresh is Load.Loading
    var retrying by remember { mutableStateOf(false) }
    var retryFocused by remember { mutableStateOf(false) }
    val heroFallback = historyItems.firstOrNull()
    var focusedHero by remember { mutableStateOf<MediaCard?>(null) }
    var shownHero by remember(heroFallback?.id, heroFallback?.source) { mutableStateOf(heroFallback) }
    val resumeFocus = remember { FocusRequester() }
    // Restore only when the user stayed on Retry. Never pull focus back from the platform row.
    val restorePrimary = retrying && retryFocused && !loading && failure == null
    LaunchedEffect(loading, failure, retrying) {
        if (!loading) {
            retrying = false
            if (restorePrimary) {
                withFrameNanos { }
                resumeFocus.requestFocusSafely()
            }
        }
    }
    val ground = TvColors.ground
    val isDark = TvColors.isDark

    LaunchedEffect(historyItems) {
        val current = focusedHero ?: return@LaunchedEffect
        focusedHero = historyItems.firstOrNull { it.id == current.id && it.source == current.source }
    }

    LaunchedEffect(focusedHero, heroFallback) {
        val target = focusedHero ?: heroFallback
        if (target?.id != shownHero?.id || target?.source != shownHero?.source) delay(TvDims.HERO_DEBOUNCE_MS)
        shownHero = target
    }

    Box(Modifier.fillMaxSize().background(ground)) {
        // Right-aligned natural 16:9 cinema artwork with 4-edge fully opaque feathered fade into ground
        // (prevents ultra-wide crop distortion and eliminates top/right rectangular seams).
        Crossfade(
            targetState = shownHero?.let { LocalCoverUrl.current(it) }.orEmpty(),
            animationSpec = tween(280),
            label = "hubHero",
        ) { cover ->
            if (cover.isNotEmpty()) {
                Box(Modifier.fillMaxWidth().height(340.dp)) {
                    Box(
                        Modifier
                            .align(Alignment.TopEnd)
                            .fillMaxHeight()
                            .aspectRatio(16f / 9f),
                    ) {
                        Cover(
                            url = cover,
                            modifier = Modifier.fillMaxSize(),
                            contentScale = ContentScale.Crop,
                            alpha = if (isDark) 0.78f else 0.32f,
                            alignment = Alignment.TopCenter,
                            maxDecodeWidthPx = 1280,
                            maxDecodeHeightPx = 720,
                        )
                        // Left + right feather sealed to 100% opaque ground
                        Box(
                            Modifier.fillMaxSize().background(
                                Brush.horizontalGradient(
                                    0f to ground,
                                    0.34f to ground.copy(alpha = 0.85f),
                                    0.66f to ground.copy(alpha = 0.22f),
                                    0.90f to Color.Transparent,
                                    1f to ground,
                                ),
                            ),
                        )
                        // Top + bottom vertical feather sealed to 100% opaque ground
                        Box(
                            Modifier.fillMaxSize().background(
                                Brush.verticalGradient(
                                    0f to ground,
                                    0.18f to Color.Transparent,
                                    0.58f to ground.copy(alpha = 0.28f),
                                    0.86f to ground.copy(alpha = 0.90f),
                                    1f to ground,
                                ),
                            ),
                        )
                    }
                }
            }
        }

        val apiBaseUrl = vm.client?.endpoint?.apiBaseUrl
        CompositionLocalProvider(LocalBringIntoViewSpec provides PivotSpec(0.50f)) {
            LazyColumn(
                modifier = Modifier.fillMaxSize().trackBrowseInput(vm, null).focusRestorer().focusGroup(),
                contentPadding = PaddingValues(top = 12.dp, bottom = 48.dp),
                verticalArrangement = Arrangement.spacedBy(26.dp),
            ) {
                item(key = "hero") {
                    val hero = shownHero
                    if (loading || failure != null) {
                        HubHistoryStatus(
                            cached = hero != null,
                            failure = failure,
                            retrying = retrying && loading,
                            onFocus = { retryFocused = it },
                            onRetry = {
                                if (vm.historyRefresh !is Load.Loading) {
                                    retrying = true
                                    vm.refreshHistory()
                                }
                            },
                        )
                    }
                    if (hero != null) {
                        HubHeroSection(
                            card = hero,
                            vm = vm,
                            primaryFocus = resumeFocus,
                            onPlay = { vm.openCard(hero, listOf(hero), startAtSec = hero.historyStartSec()) },
                            onDetail = { vm.openDetail(hero) },
                        )
                    } else if (history is Load.Ready && !loading && failure == null) {
                        HubEmptyOnboarding(vm, resumeFocus)
                    }
                }

                if (historyItems.isNotEmpty()) {
                    item(key = "continue_lane") {
                        Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                            Text(
                                "继续观看",
                                style = MaterialTheme.typography.titleLarge.copy(fontWeight = FontWeight.SemiBold),
                                color = TvColors.text,
                                modifier = Modifier.padding(horizontal = 4.dp),
                            )
                            LazyRow(
                                modifier = Modifier.fillMaxWidth().focusRestorer(),
                                horizontalArrangement = Arrangement.spacedBy(20.dp),
                                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 8.dp),
                            ) {
                                items(historyItems.take(20), key = { "${it.source.id}:${it.id}" }) { card ->
                                    val focusKey = "hub:${card.source.id}:${card.id}"
                                    MediaCardView(
                                        card = card,
                                        aspect = Aspect.LANDSCAPE,
                                        width = 224.dp,
                                        onClick = { vm.openCard(card, historyItems, startAtSec = card.historyStartSec()) },
                                        onLongClick = { vm.openCardMenu(card, focusKey, historyItems, null) },
                                        onFocused = {
                                            focusedHero = card
                                            vm.onCardFocused(card, focusKey, historyItems, null)
                                        },
                                        restoreFocus = vm.restoreFocusKey == focusKey,
                                        onRestored = { vm.restoreFocusKey = null },
                                    )
                                }
                            }
                        }
                    }
                }

                item(key = "platforms_lane") {
                    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                        Text(
                            "进入平台",
                            style = MaterialTheme.typography.titleLarge.copy(fontWeight = FontWeight.SemiBold),
                            color = TvColors.text,
                            modifier = Modifier.padding(horizontal = 4.dp),
                        )
                        LazyRow(
                            modifier = Modifier.fillMaxWidth().focusRestorer(),
                            horizontalArrangement = Arrangement.spacedBy(16.dp),
                            contentPadding = PaddingValues(horizontal = 10.dp, vertical = 8.dp),
                        ) {
                            items(Mode.TV_PROFILE_MODES.filter { it !in vm.hiddenModes }, key = { it.id }) { m ->
                                val info = vm.modeInfo(m)
                                PlatformEntryCard(
                                    onFocused = vm::onNonCardContentFocused,
                                    mode = m,
                                    info = info,
                                    apiBaseUrl = apiBaseUrl,
                                    label = info.label,
                                    subtitle = when (m) {
                                        Mode.BILI, Mode.YOUTUBE -> "长视频"
                                        Mode.HONGGUO -> "竖屏短剧"
                                        Mode.FANQIE -> "沉浸阅读"
                                        Mode.XIMALAYA -> "有声听书"
                                        Mode.TVBOX -> "多源点播 · 字幕"
                                        Mode.DONGPIAN -> "影视 · 综艺"
                                        Mode.RENREN -> "海外剧集"
                                        else -> "进入浏览"
                                    },
                                    onClick = {
                                        vm.chooseMode(m)
                                        vm.intent(UiIntent.EnterContent)
                                    },
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun HubHistoryStatus(
    cached: Boolean,
    failure: Load.Failed?,
    retrying: Boolean,
    onFocus: (Boolean) -> Unit,
    onRetry: () -> Unit,
) {
    Column(
        Modifier.fillMaxWidth().then(if (cached) Modifier else Modifier.heightIn(min = 190.dp)).padding(start = 4.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp, Alignment.CenterVertically),
    ) {
        val label = when {
            failure != null && cached -> "刷新失败，仍显示上次的观看记录"
            failure != null -> "观看记录加载失败"
            cached -> "正在刷新观看记录…"
            else -> "正在加载观看记录…"
        }
        Text(label, style = MaterialTheme.typography.titleMedium, color = TvColors.text)
        if (failure != null && failure.error.message.isNotBlank()) {
            Text(failure.error.message, style = MaterialTheme.typography.bodyMedium, color = TvColors.textDim,
                maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
        if (failure != null || retrying) {
            PillButton(if (retrying) "正在重试…" else "重试", onRetry, onFocus = onFocus)
        } else if (!cached) {
            // Static placeholders keep the platform row usable without a continuous shimmer.
            for (width in listOf(300.dp, 180.dp)) {
                Spacer(Modifier.width(width).height(16.dp).background(TvColors.surfaceHigh, RoundedCornerShape(8.dp)))
            }
        }
    }
}

@Composable
private fun HubHeroSection(
    card: MediaCard,
    vm: AppViewModel,
    primaryFocus: FocusRequester,
    onPlay: () -> Unit,
    onDetail: () -> Unit,
) {
    val info = vm.modeInfo(card.source)
    val isDark = TvColors.isDark
    val accent = accentOf(card.source, info, darkTheme = isDark)
    val progressRatio = if (card.durationSec > 0) {
        (card.progressSec.toFloat() / card.durationSec.toFloat()).coerceIn(0f, 1f)
    } else 0f
    Column(
        modifier = Modifier.fillMaxWidth(0.68f).padding(start = 4.dp, top = 18.dp, bottom = 6.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(
                buildString {
                    append(info.label)
                    if (card.totalEpisodes > 1 && card.episode > 0) append(" · 第 ${card.episode} 集")
                },
                style = MaterialTheme.typography.labelMedium.copy(fontWeight = FontWeight.SemiBold),
                color = accent,
                maxLines = 1,
                softWrap = false,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier
                    .background(accent.copy(alpha = 0.16f), RoundedCornerShape(999.dp))
                    .padding(horizontal = 10.dp, vertical = 4.dp),
            )
            val audioBadge = vm.playback.audioCapabilities.takeIf { it.hasBitstreamSupport }?.let { "eARC 就绪" }
            if (audioBadge != null) {
                val gold = LocalMyDouyinColors.current.scoreGold
                Text(
                    audioBadge,
                    style = MaterialTheme.typography.labelSmall.copy(fontWeight = FontWeight.SemiBold),
                    color = gold,
                    maxLines = 1,
                    softWrap = false,
                    modifier = Modifier
                        .background(gold.copy(alpha = 0.16f), RoundedCornerShape(999.dp))
                        .padding(horizontal = 10.dp, vertical = 4.dp),
                )
            }
        }
        Text(
            card.title.ifBlank { card.id },
            style = MaterialTheme.typography.headlineLarge.copy(fontWeight = FontWeight.Bold),
            color = TvColors.text,
            maxLines = 2,
            overflow = TextOverflow.Ellipsis,
        )
        val meta = buildList {
            if (card.author.isNotBlank()) add(card.author)
            if (card.progressSec > 0 && card.durationSec > 0) {
                val verb = if (card.source == Mode.XIMALAYA) "已听" else "已看"
                add("$verb ${formatTime(card.progressSec.toLong())} / ${formatTime(card.durationSec.toLong())}")
            } else if (card.subtitle.isNotBlank()) {
                add(card.subtitle)
            }
        }.joinToString(" · ")
        if (meta.isNotBlank()) {
            Text(
                meta,
                style = MaterialTheme.typography.bodyMedium,
                color = TvColors.textDim,
                maxLines = 1,
                softWrap = false,
                overflow = TextOverflow.Ellipsis,
            )
        }
        if (progressRatio > 0f) {
            Box(Modifier.width(260.dp).height(4.dp).clip(RoundedCornerShape(2.dp)).background(TvColors.border)) {
                Box(Modifier.fillMaxWidth(progressRatio).height(4.dp).background(accent))
            }
        }
        Spacer(Modifier.height(4.dp))
        Row(
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            modifier = Modifier.padding(horizontal = 4.dp, vertical = 4.dp).focusRestorer(primaryFocus),
        ) {
            PillButton("继续播放", onPlay, Modifier.focusRequester(primaryFocus), leading = "▶", selected = true)
            PillButton("详情 / 选集", onDetail)
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun HubEmptyOnboarding(vm: AppViewModel, primaryFocus: FocusRequester) {
    Column(
        modifier = Modifier.fillMaxWidth(0.75f).padding(start = 4.dp, top = 24.dp, bottom = 12.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Text(
            "MyMedia TV 影院",
            style = MaterialTheme.typography.headlineLarge.copy(fontWeight = FontWeight.Bold),
            color = TvColors.text,
        )
        Text(
            "还没有可在电视上继续观看的记录 · " + vm.playback.audioCapabilities.summaryLabel(),
            style = MaterialTheme.typography.bodyMedium,
            color = TvColors.textDim,
        )
        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
            modifier = Modifier.padding(vertical = 4.dp).focusRestorer(primaryFocus),
        ) {
            PillButton("同步 WebDAV 登录账号", {
                vm.settingsCategory = SettingsCategory.PLATFORM_ACCOUNTS
                vm.showPage(Page.SETTINGS)
                vm.intent(UiIntent.EnterContent)
            }, Modifier.focusRequester(primaryFocus), selected = true)
            PillButton("添加 TVBox 影视源", {
                vm.chooseMode(Mode.TVBOX)
                vm.openSources()
                vm.intent(UiIntent.EnterContent)
            })
            PillButton("手机扫码助手", vm::openPhoneRemote)
        }
    }
}

@Composable
private fun PlatformEntryCard(
    mode: Mode,
    info: ModeInfo,
    apiBaseUrl: String?,
    label: String,
    subtitle: String,
    onFocused: () -> Unit,
    onClick: () -> Unit,
) {
    var focused by remember { mutableStateOf(false) }
    val shape = RoundedCornerShape(14.dp)
    TvSurface(
        onClick = onClick,
        shape = shape,
        container = TvColors.surface,
        focusedContainer = TvColors.focusFill,
        onFocus = {
            focused = it
            if (it) onFocused()
        },
        modifier = Modifier
            .width(176.dp)
            .height(84.dp)
            .then(if (!focused) Modifier.border(1.dp, TvColors.border, shape) else Modifier),
    ) {
        Row(
            modifier = Modifier.fillMaxSize().padding(horizontal = 14.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            ModeIcon(
                mode = mode,
                info = info,
                apiBaseUrl = apiBaseUrl,
                modifier = Modifier.size(38.dp),
            )
            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(
                    label,
                    style = MaterialTheme.typography.titleSmall.copy(fontWeight = FontWeight.SemiBold),
                    color = if (focused) TvColors.focusText else TvColors.text,
                    maxLines = 1,
                    softWrap = false,
                    overflow = TextOverflow.Ellipsis,
                )
                Row(
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        subtitle,
                        style = MaterialTheme.typography.labelSmall,
                        color = if (focused) TvColors.focusText.copy(alpha = 0.8f) else TvColors.textDim,
                        modifier = Modifier.weight(1f, fill = false),
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    if (info.signedIn) {
                        Text("已登录", style = MaterialTheme.typography.labelSmall, color = TvColors.ok, maxLines = 1)
                    }
                }
            }
        }
    }
}

// YouTube sessions have no server resume point. Episode-based sources resolve their own.
internal fun MediaCard.historyStartSec(): Int? = progressSec.takeIf {
    source == Mode.YOUTUBE && !isLive && it > 0 && (durationSec <= 0 || it < durationSec)
}
