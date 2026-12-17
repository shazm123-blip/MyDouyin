package dev.margbug.mydouyin.tv.ui

import androidx.annotation.DrawableRes
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.focusGroup
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusDirection
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.focusRestorer
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ColorFilter
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.key
import androidx.compose.ui.input.key.onKeyEvent
import androidx.compose.ui.input.key.type
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ModeInfo
import dev.margbug.mydouyin.tv.remote.UiIntent
import dev.margbug.mydouyin.tv.ui.theme.LocalAccent
import dev.margbug.mydouyin.tv.ui.theme.TvColors
import dev.margbug.mydouyin.tv.ui.theme.TvDims
import dev.margbug.mydouyin.tv.ui.theme.TvIcons

internal val LocalRailDrawerDismiss = staticCompositionLocalOf<(() -> Unit)?> { null }

/**
 * The ultra-clean collapsible left rail: 64dp of icons that widens to 210dp with labels while it holds focus.
 * Top: Continue Watching (Hub). Middle: 6 TV platforms. Bottom: global search, phone helper, settings.
 * Secondary channels live in the top horizontal capsule bar inside the content area.
 */
@Composable
fun Rail(vm: AppViewModel, requester: FocusRequester, content: FocusRequester, modifier: Modifier = Modifier) {
    val isTv = LocalIsTv.current
    val focusManager = LocalFocusManager.current
    val inDrawer = LocalRailDrawerDismiss.current != null
    var expanded by remember(inDrawer) { mutableStateOf(inDrawer) }
    val width by animateDpAsState(if (expanded) TvDims.railExpanded else TvDims.railCollapsed, tween(TvDims.FOCUS_ANIM_MS), label = "rail")
    val interaction = if (isTv) Modifier
        .focusRequester(requester)
        .focusRestorer()
        .onFocusChanged {
            expanded = it.hasFocus
            if (it.hasFocus) vm.intent(UiIntent.FocusedRail)
        }
        .focusProperties {
            onEnter = {
                if (requestedFocusDirection == FocusDirection.Up || requestedFocusDirection == FocusDirection.Down) cancelFocusChange()
            }
        }
        .onKeyEvent {
            // The expanded rail overlaps the Hero primary CTA & first grid column, so always restore
            // focus into `content` first instead of letting geometric DirectionRight skip over them.
            if (it.type != KeyEventType.KeyDown || it.key != Key.DirectionRight) return@onKeyEvent false
            if (!runCatching { content.requestFocus() }.getOrDefault(false)) {
                focusManager.moveFocus(FocusDirection.Right)
            }
            true
        }
        .focusGroup()
    else Modifier
    val overscanH = if (isTv) TvDims.overscanH else 0.dp
    val overscanV = if (isTv) TvDims.overscanV else 4.dp
    fun contentSelected() {
        expanded = false
        vm.intent(UiIntent.FocusedContent)
    }
    fun leaveRailAfterPointerClick() {
        focusManager.clearFocus()
        contentSelected()
    }
    fun enterContent() {
        if (isTv) vm.intent(UiIntent.EnterContent) else contentSelected()
    }
    fun openPage(page: Page) {
        vm.showPage(page)
        enterContent()
    }
    val featherTail by animateDpAsState(if (expanded) 96.dp else 0.dp, tween(TvDims.FOCUS_ANIM_MS), label = "railFeather")
    val expandedStops = TvColors.railGradientExpanded
    Box(
        modifier
            .fillMaxHeight()
            .width(overscanH + width + featherTail)
            .background(
                if (expanded && expandedStops.size >= 4) Brush.horizontalGradient(
                    0.0f to expandedStops[0],
                    0.74f to expandedStops[1],
                    0.88f to expandedStops[2],
                    1.0f to expandedStops[3],
                ) else if (expanded) {
                    Brush.horizontalGradient(expandedStops)
                } else {
                    Brush.horizontalGradient(TvColors.railGradientCollapsed)
                },
            )
            .padding(start = overscanH, top = overscanV, bottom = overscanV)
            .then(interaction),
    ) {
        val scrollWholeRail = !isTv && !inDrawer
        val scroll = if (scrollWholeRail) Modifier.verticalScroll(rememberScrollState()) else Modifier
        Column(Modifier.width(width).fillMaxHeight().then(scroll), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            RailItem(TvIcons.History, "继续观看", expanded, selected = vm.page == Page.HUB,
                onFocus = { if (it) vm.onRailItemFocused(RailFocusItem.HISTORY) },
                afterPointerClick = ::leaveRailAfterPointerClick) { openPage(Page.HUB) }
            Box(Modifier.padding(vertical = 4.dp, horizontal = 12.dp).fillMaxWidth().height(1.dp).background(TvColors.border))
            // Flat 6-platform pure Android TV navigation (secondary channels live in the top horizontal bar).
            val apiBaseUrl = vm.client?.endpoint?.apiBaseUrl
            Mode.TV_PROFILE_MODES.filter { it !in vm.hiddenModes }.forEach { m ->
                val info = vm.modeInfo(m)
                RailItem(
                    icon = null,
                    modeForIcon = m,
                    modeInfoForIcon = info,
                    apiBaseUrl = apiBaseUrl,
                    label = info.label,
                    expanded = expanded,
                    selected = vm.page == Page.FEED && vm.mode == m,
                    dot = if (vm.isSignedIn(m)) TvColors.ok else null,
                    onFocus = { if (it) vm.onRailItemFocused(RailFocusItem.MODE) },
                    afterPointerClick = ::leaveRailAfterPointerClick,
                ) {
                    vm.chooseMode(m)
                    enterContent()
                }
            }
            Spacer(Modifier.weight(1f))
            Box(Modifier.padding(vertical = 4.dp, horizontal = 12.dp).fillMaxWidth().height(1.dp).background(TvColors.border))
            RailItem(TvIcons.Search, "全局搜索", expanded, selected = vm.page == Page.SEARCH,
                onFocus = { if (it) vm.onRailItemFocused(RailFocusItem.SEARCH) },
                afterPointerClick = ::leaveRailAfterPointerClick) { vm.openGlobalSearch(); enterContent() }
            RailItem(TvIcons.QrCode2, "手机扫码助手", expanded,
                onFocus = { if (it) vm.onRailItemFocused(RailFocusItem.PHONE_REMOTE) }) { vm.openPhoneRemote() }
            RailItem(TvIcons.Settings, "设置", expanded, selected = vm.page == Page.SETTINGS,
                onFocus = { if (it) vm.onRailItemFocused(RailFocusItem.SETTINGS) },
                afterPointerClick = ::leaveRailAfterPointerClick) { openPage(Page.SETTINGS) }
        }
    }
}

@Composable
private fun ModeCapsule(
    vm: AppViewModel,
    expanded: Boolean,
    afterPointerClick: () -> Unit,
    onModeSwitched: () -> Unit,
) {
    val info = vm.modeInfo()
    RailItem(
        icon = TvIcons.ViewModule,
        label = "${info.name} · 切换模式",
        expanded = expanded,
        dot = LocalAccent.current,
        onFocus = { if (it) vm.onRailItemFocused(RailFocusItem.MODE) },
    ) { vm.intent(UiIntent.OpenModePicker) }
    val apiBaseUrl = vm.client?.endpoint?.apiBaseUrl
    ModeGroup.of(vm.mode, vm.modes).siblingsOf(vm.mode, vm.hiddenModes, vm.modes).forEach { sibling ->
        val siblingInfo = vm.modeInfo(sibling)
        RailItem(
            icon = null,
            modeForIcon = sibling,
            modeInfoForIcon = siblingInfo,
            apiBaseUrl = apiBaseUrl,
            label = "切换到 ${siblingInfo.label}",
            expanded = expanded,
            onFocus = { if (it) vm.onRailItemFocused(RailFocusItem.MODE) },
            afterPointerClick = afterPointerClick,
        ) {
            vm.chooseMode(sibling)
            onModeSwitched()
        }
    }
}

@Composable
private fun RailItem(
    icon: ImageVector?,
    label: String,
    expanded: Boolean,
    selected: Boolean = false,
    dot: Color? = null,
    glyph: String? = null,
    @DrawableRes iconRes: Int? = null,
    modeForIcon: Mode? = null,
    modeInfoForIcon: ModeInfo? = null,
    apiBaseUrl: String? = null,
    onFocus: ((Boolean) -> Unit)? = null,
    afterPointerClick: (() -> Unit)? = null,
    onClick: () -> Unit,
) {
    val accent = LocalAccent.current
    val isTv = LocalIsTv.current
    var focused by remember { mutableStateOf(false) }
    val dismissDrawer = LocalRailDrawerDismiss.current
    val touchLabel = if (isTv) Modifier else Modifier.semantics { contentDescription = label }
    val itemInk = when {
        focused -> TvColors.focusPillText
        selected -> accent
        else -> TvColors.text
    }
    TvSurface(
        onClick = {
            onClick()
            dismissDrawer?.invoke()
        },
        onFocus = {
            focused = it
            onFocus?.invoke(it)
        },
        onPointerClick = afterPointerClick?.let { afterClick ->
            {
                onClick()
                afterClick()
            }
        },
        modifier = Modifier.fillMaxWidth().height(if (isTv) 40.dp else 46.dp).then(touchLabel),
        shape = RoundedCornerShape(12.dp),
        container = if (selected) accent.copy(alpha = 0.22f) else Color.Transparent,
        focusedContainer = TvColors.focusPillFill,
        focusScale = 1.0f,
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .fillMaxHeight()
                .padding(horizontal = if (!isTv) 20.dp else if (expanded) 12.dp else 0.dp),
            horizontalArrangement = if (expanded || !isTv) Arrangement.Start else Arrangement.Center,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Box(Modifier.size(24.dp), contentAlignment = Alignment.Center) {
                when {
                    modeForIcon != null && modeInfoForIcon != null -> ModeIcon(
                        mode = modeForIcon,
                        info = modeInfoForIcon,
                        apiBaseUrl = apiBaseUrl,
                        modifier = Modifier.size(20.dp).clip(RoundedCornerShape(5.dp)),
                    )
                    iconRes != null && iconRes != 0 -> Image(
                        painterResource(iconRes),
                        contentDescription = null,
                        modifier = Modifier.size(20.dp).clip(RoundedCornerShape(5.dp)),
                    )
                    glyph != null -> Text(glyph, style = MaterialTheme.typography.labelLarge, color = itemInk, maxLines = 1, softWrap = false)
                    icon != null -> Image(icon, null, colorFilter = ColorFilter.tint(itemInk), modifier = Modifier.size(22.dp))
                }
                if (dot != null) Box(Modifier.align(Alignment.TopEnd).size(7.dp).background(dot, CircleShape))
            }
            if (expanded) {
                Spacer(Modifier.width(12.dp))
                Text(
                    label,
                    style = MaterialTheme.typography.labelLarge,
                    color = if (focused) TvColors.focusPillText else TvColors.text,
                    maxLines = 1,
                    softWrap = false,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
            }
        }
    }
}
