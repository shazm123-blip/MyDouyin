package dev.margbug.mydouyin.tv.ui

import androidx.compose.animation.Crossfade
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.focusGroup
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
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
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.remote.UiIntent
import dev.margbug.mydouyin.tv.ui.theme.TvColors
import dev.margbug.mydouyin.tv.ui.theme.TvDims
import dev.margbug.mydouyin.tv.ui.theme.accentOf
import kotlinx.coroutines.delay

/**
 * Unified "继续观看" Cinema Hub landing page (0 upstream network requests on cold start).
 * - Top half: Apple TV / Infuse-style fading Hero Banner of the most recent unfinished item.
 * - Middle: "继续观看" horizontal lane (local history + WebDAV synced state).
 * - Bottom: Flat 5-platform entry cards (Bili / YouTube / TVBox / Renren / Hongguo).
 */
@Composable
fun HubHomePane(vm: AppViewModel) {
    val historyItems = (vm.history as? Load.Ready)?.value.orEmpty()
        .filter { it.source in Mode.TV_PROFILE_MODES }
    val heroFallback = historyItems.firstOrNull()
    var focusedHero by remember { mutableStateOf<MediaCard?>(null) }
    var shownHero by remember(heroFallback?.id, heroFallback?.source) { mutableStateOf(heroFallback) }
    val resumeFocus = remember { FocusRequester() }

    LaunchedEffect(focusedHero, heroFallback) {
        val target = focusedHero ?: heroFallback
        if (target?.id == shownHero?.id && target?.source == shownHero?.source) return@LaunchedEffect
        delay(TvDims.HERO_DEBOUNCE_MS)
        shownHero = target
    }

    Box(Modifier.fillMaxSize().background(Color.Black)) {
        // Right-aligned natural 16:9 cinema artwork with 4-edge feathered fade into pure OLED black
        // (prevents ultra-wide 3.3:1 crop distortion and never chops off faces).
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
                            alpha = 0.78f,
                            alignment = Alignment.TopCenter,
                        )
                        // Left feather into pure black
                        Box(
                            Modifier.fillMaxSize().background(
                                Brush.horizontalGradient(
                                    0f to Color.Black,
                                    0.32f to Color(0xCC000000),
                                    0.65f to Color(0x33000000),
                                    0.92f to Color.Transparent,
                                    1f to Color(0xCC000000),
                                ),
                            ),
                        )
                        // Top + bottom vertical feather into pure black
                        Box(
                            Modifier.fillMaxSize().background(
                                Brush.verticalGradient(
                                    0f to Color(0x88000000),
                                    0.14f to Color.Transparent,
                                    0.58f to Color(0x44000000),
                                    0.86f to Color(0xE0000000),
                                    1f to Color.Black,
                                ),
                            ),
                        )
                    }
                }
            }
        }

        LazyColumn(
            modifier = Modifier.fillMaxSize().focusRestorer(resumeFocus).focusGroup(),
            contentPadding = PaddingValues(top = 12.dp, bottom = 36.dp),
            verticalArrangement = Arrangement.spacedBy(26.dp),
        ) {
            item(key = "hero") {
                val hero = shownHero
                if (hero != null) {
                    HubHeroSection(
                        card = hero,
                        vm = vm,
                        primaryFocus = resumeFocus,
                        onPlay = { vm.openCard(hero, listOf(hero)) },
                        onDetail = { vm.openDetail(hero) },
                    )
                } else {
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
                        )
                        LazyRow(
                            modifier = Modifier.fillMaxWidth().focusRestorer(),
                            horizontalArrangement = Arrangement.spacedBy(20.dp),
                            contentPadding = PaddingValues(horizontal = 4.dp, vertical = 6.dp),
                        ) {
                            items(historyItems.take(20), key = { "${it.source.id}:${it.id}" }) { card ->
                                val focusKey = "hub:${card.source.id}:${card.id}"
                                MediaCardView(
                                    card = card,
                                    aspect = Aspect.LANDSCAPE,
                                    width = 224.dp,
                                    onClick = { vm.openCard(card, historyItems) },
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
                    )
                    LazyRow(
                        modifier = Modifier.fillMaxWidth().focusRestorer(),
                        horizontalArrangement = Arrangement.spacedBy(16.dp),
                        contentPadding = PaddingValues(horizontal = 4.dp, vertical = 6.dp),
                    ) {
                        items(Mode.TV_PROFILE_MODES.filter { it !in vm.hiddenModes }, key = { it.id }) { m ->
                            val info = vm.modeInfo(m)
                            PlatformEntryCard(
                                mode = m,
                                label = info.label,
                                subtitle = when {
                                    m == Mode.TVBOX -> "多源点播 · 字幕"
                                    m == Mode.DONGPIAN -> "影视 · 综艺"
                                    info.signedIn -> "已登录"
                                    m == Mode.HONGGUO -> "免登录追短剧"
                                    else -> "进入浏览"
                                },
                                accent = accentOf(m, info, darkTheme = true),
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

@Composable
private fun HubHeroSection(
    card: MediaCard,
    vm: AppViewModel,
    primaryFocus: FocusRequester,
    onPlay: () -> Unit,
    onDetail: () -> Unit,
) {
    val info = vm.modeInfo(card.source)
    val accent = accentOf(card.source, info, darkTheme = true)
    val progressRatio = if (card.durationSec > 0) {
        (card.progressSec.toFloat() / card.durationSec.toFloat()).coerceIn(0f, 1f)
    } else 0f
    Column(
        modifier = Modifier.fillMaxWidth(0.68f).padding(top = 18.dp, bottom = 6.dp),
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
                modifier = Modifier
                    .background(accent.copy(alpha = 0.16f), RoundedCornerShape(999.dp))
                    .padding(horizontal = 10.dp, vertical = 4.dp),
            )
            val audioBadge = vm.playback.audioCapabilities.takeIf { it.hasBitstreamSupport }?.let { "eARC 就绪" }
            if (audioBadge != null) {
                Text(
                    audioBadge,
                    style = MaterialTheme.typography.labelSmall.copy(fontWeight = FontWeight.SemiBold),
                    color = Color(0xFFF5B742),
                    modifier = Modifier
                        .background(Color(0x29F5B742), RoundedCornerShape(999.dp))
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
                add("已看 ${formatTime(card.progressSec.toLong())} / ${formatTime(card.durationSec.toLong())}")
            } else if (card.subtitle.isNotBlank()) {
                add(card.subtitle)
            }
        }.joinToString(" · ")
        if (meta.isNotBlank()) {
            Text(meta, style = MaterialTheme.typography.bodyMedium, color = TvColors.textDim, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        if (progressRatio > 0f) {
            Box(Modifier.width(260.dp).height(4.dp).clip(RoundedCornerShape(2.dp)).background(Color(0x33FFFFFF))) {
                Box(Modifier.fillMaxWidth(progressRatio).height(4.dp).background(Color(0xF2FFFFFF)))
            }
        }
        Spacer(Modifier.height(4.dp))
        Row(horizontalArrangement = Arrangement.spacedBy(12.dp), modifier = Modifier.focusRestorer(primaryFocus)) {
            PillButton("继续播放", onPlay, Modifier.focusRequester(primaryFocus), leading = "▶", selected = true)
            PillButton("详情 / 选集", onDetail)
        }
    }
}

@Composable
private fun HubEmptyOnboarding(vm: AppViewModel, primaryFocus: FocusRequester) {
    Column(
        modifier = Modifier.fillMaxWidth(0.75f).padding(top = 24.dp, bottom = 12.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Text(
            "MyDouyin TV 影院",
            style = MaterialTheme.typography.headlineLarge.copy(fontWeight = FontWeight.Bold),
            color = TvColors.text,
        )
        Text(
            vm.playback.audioCapabilities.summaryLabel(),
            style = MaterialTheme.typography.bodyMedium,
            color = TvColors.textDim,
        )
        Row(horizontalArrangement = Arrangement.spacedBy(12.dp), modifier = Modifier.focusRestorer(primaryFocus)) {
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
    label: String,
    subtitle: String,
    accent: Color,
    onClick: () -> Unit,
) {
    var focused by remember { mutableStateOf(false) }
    val shape = RoundedCornerShape(14.dp)
    TvSurface(
        onClick = onClick,
        shape = shape,
        container = Color(0xFF12151E),
        focusedContainer = Color(0xFF1B1F2A),
        onFocus = { focused = it },
        modifier = Modifier
            .width(156.dp)
            .height(84.dp)
            .then(
                if (focused) Modifier
                    .border(TvDims.focusBorder, Color(0xF2FFFFFF), shape)
                    .padding(TvDims.focusBorder)
                    .border(TvDims.focusGap, Color.Black, RoundedCornerShape(12.dp))
                else Modifier.border(1.dp, Color(0x1AFFFFFF), shape),
            ),
    ) {
        Row(
            modifier = Modifier.fillMaxSize().padding(horizontal = 14.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (mode.icon != 0) {
                Image(
                    painter = painterResource(mode.icon),
                    contentDescription = label,
                    modifier = Modifier.size(34.dp).clip(RoundedCornerShape(8.dp)),
                )
            }
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(
                    label,
                    style = MaterialTheme.typography.titleSmall.copy(fontWeight = FontWeight.SemiBold),
                    color = if (focused) Color(0xF5FFFFFF) else TvColors.text,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    subtitle,
                    style = MaterialTheme.typography.labelSmall,
                    color = if (focused) accent else TvColors.textDim,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}
