package dev.margbug.mydouyin.tv.ui.theme

import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.ReadOnlyComposable
import androidx.compose.runtime.remember
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Typography
import androidx.tv.material3.darkColorScheme
import androidx.tv.material3.lightColorScheme
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ModeInfo
import dev.margbug.mydouyin.tv.ui.designsystem.BlackHoleDarkTokens
import dev.margbug.mydouyin.tv.ui.designsystem.LocalMyDouyinColors
import dev.margbug.mydouyin.tv.ui.designsystem.LocalOnAccent
import dev.margbug.mydouyin.tv.ui.designsystem.MyMediaBrandAccent
import dev.margbug.mydouyin.tv.ui.designsystem.PorcelainLightTokens
import dev.margbug.mydouyin.tv.ui.designsystem.brandAccentFor
import dev.margbug.mydouyin.tv.ui.designsystem.modeAccentFor
import dev.margbug.mydouyin.tv.ui.designsystem.onBrandAccentInkFor
import dev.margbug.mydouyin.tv.ui.designsystem.onModeAccentInkFor

/** User-selectable app appearance mode (#561); dark stays default for TV dark-room viewing. */
enum class AppThemeMode(val id: String, val label: String) {
    DARK("dark", "深色"),
    LIGHT("light", "浅色"),
    SYSTEM("system", "跟随系统");

    fun isDark(systemDark: Boolean): Boolean = when (this) {
        DARK -> true
        LIGHT -> false
        SYSTEM -> systemDark
    }

    companion object {
        val DEFAULT = DARK

        fun fromId(id: String?): AppThemeMode =
            entries.firstOrNull { it.id.equals(id, ignoreCase = true) } ?: DEFAULT

        fun next(current: AppThemeMode): AppThemeMode =
            entries[(entries.indexOf(current) + 1) % entries.size]
    }
}

/** 10-foot layout constants: 960x540dp logical canvas with Sony BRAVIA 7 overscan safe area. */
object TvDims {
    val overscanH = 48.dp
    val overscanV = 28.dp
    val railCollapsed = 68.dp
    val railExpanded = 220.dp
    val focusBorder = 2.5.dp
    val focusGap = 1.5.dp
    const val FOCUS_SCALE = 1.05f
    const val FOCUS_ANIM_MS = 160
    const val MARQUEE_DELAY_MS = 600
    const val HERO_DEBOUNCE_MS = 250L
    val gap = 16.dp
}

/** Semantic tech badge colors for Sony BRAVIA 7 HDR / Dolby Vision & HDMI eARC passthrough HUD. */
object TvCinemaBadgeColors {
    val passthroughInk = Color(0xFFF5B742)
    val passthroughBg = Color(0x29F5B742)
    val dolbyVisionInk = Color(0xFFE5C158)
    val dolbyVisionBg = Color(0x26E5C158)
    val hdrInk = Color(0xFF38D4F5)
    val hdrBg = Color(0x2438D4F5)
    val fallbackInk = Color(0xFFFF9F0A)
    val fallbackBg = Color(0x29FF9F0A)
    val pcmInk = Color(0xB8FFFFFF)
    val pcmBg = Color(0x1FFFFFFF)
}

@Immutable
data class TvPalette(
    val isDark: Boolean,
    val ground: Color,
    val surface: Color,
    val surfaceHigh: Color,
    val text: Color,
    val textDim: Color,
    val textFaint: Color,
    val danger: Color,
    val ok: Color,
    val border: Color,
    /**
     * The focused item, told apart from across the room (#311, #561): a high-contrast ring, as a mode's
     * accent can lose contrast on resting surfaces, and a fill distinct from every resting surface.
     * Selected (a tab, the current episode) keeps the accent tint and never gets the ring.
     */
    val focusRing: Color,
    val focusFill: Color,
    val focusText: Color,
    val focusPillFill: Color,
    val focusPillText: Color,
    val focusInnerScrim: Color,
    val scrim: Color,
    val keycapBg: Color,
    val railGradientExpanded: List<Color>,
    val railGradientCollapsed: List<Color>,
    val readerPaper: Color,
    val readerInk: Color,
    val readerInkDim: Color,
    val readerNotice: Color,
)

val DarkTvPalette = TvPalette(
    isDark = true,
    ground = BlackHoleDarkTokens.canvas,
    surface = BlackHoleDarkTokens.surface,
    surfaceHigh = BlackHoleDarkTokens.surfaceElevated,
    text = BlackHoleDarkTokens.textPrimary,
    textDim = BlackHoleDarkTokens.textSecondary,
    textFaint = BlackHoleDarkTokens.textTertiary,
    danger = BlackHoleDarkTokens.danger,
    ok = BlackHoleDarkTokens.positive,
    border = BlackHoleDarkTokens.hairline,
    focusRing = Color(0xFFF2F2F7),
    focusFill = Color(0xFF3E547A),
    focusText = Color(0xFFF5F5F7),
    focusPillFill = Color(0xFFEAEFF7),
    focusPillText = Color(0xFF070C16),
    focusInnerScrim = Color(0xCC000000),
    scrim = Color(0xEB000000),
    keycapBg = Color(0x33FFFFFF),
    railGradientExpanded = listOf(Color(0xFC090D16), Color(0xF7090D16), Color(0xB8090D16), Color.Transparent),
    railGradientCollapsed = listOf(Color(0xD9000000), Color.Transparent),
    readerPaper = Color(0xFF12110E),
    readerInk = Color(0xFFD9D3C3),
    readerInkDim = Color(0xFF8A8577),
    readerNotice = Color(0xFFE0A050),
)

val LightTvPalette = TvPalette(
    isDark = false,
    ground = PorcelainLightTokens.canvas,
    surface = PorcelainLightTokens.surface,
    surfaceHigh = PorcelainLightTokens.surfaceElevated,
    text = PorcelainLightTokens.textPrimary,
    textDim = PorcelainLightTokens.textSecondary,
    textFaint = PorcelainLightTokens.textTertiary,
    danger = PorcelainLightTokens.danger,
    ok = PorcelainLightTokens.positive,
    border = PorcelainLightTokens.hairlineStrong,
    focusRing = Color(0xFF0E1525),
    focusFill = Color(0xFF92A6C4),
    focusText = Color(0xFF0E1525),
    focusPillFill = Color(0xFF0E1525),
    focusPillText = Color(0xFFF4F7FC),
    focusInnerScrim = Color(0xCCFFFFFF),
    scrim = PorcelainLightTokens.scrim,
    keycapBg = Color(0x1A0E1525),
    railGradientExpanded = listOf(Color(0xFCFFFFFF), Color(0xF5F4F7FC), Color(0xA6F4F7FC), Color.Transparent),
    railGradientCollapsed = listOf(Color(0xE6F4F7FC), Color.Transparent),
    readerPaper = Color(0xFFF7F4EC),
    readerInk = Color(0xFF22201B),
    readerInkDim = Color(0xFF6B6559),
    readerNotice = Color(0xFFB45309),
)

val LocalTvPalette = staticCompositionLocalOf { DarkTvPalette }

object TvColors {
    val current: TvPalette @Composable @ReadOnlyComposable get() = LocalTvPalette.current
    val isDark: Boolean @Composable @ReadOnlyComposable get() = LocalTvPalette.current.isDark
    val ground: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.ground
    val surface: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.surface
    val surfaceHigh: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.surfaceHigh
    val text: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.text
    val textDim: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.textDim
    val textFaint: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.textFaint
    val danger: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.danger
    val ok: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.ok
    val warning: Color @Composable @ReadOnlyComposable get() = LocalMyDouyinColors.current.warning
    val scoreGold: Color @Composable @ReadOnlyComposable get() = LocalMyDouyinColors.current.scoreGold
    val border: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.border
    val focusRing: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.focusRing
    val focusFill: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.focusFill
    val focusText: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.focusText
    val focusPillFill: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.focusPillFill
    val focusPillText: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.focusPillText
    val focusInnerScrim: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.focusInnerScrim
    val scrim: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.scrim
    val keycapBg: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.keycapBg
    val railGradientExpanded: List<Color> @Composable @ReadOnlyComposable get() = LocalTvPalette.current.railGradientExpanded
    val railGradientCollapsed: List<Color> @Composable @ReadOnlyComposable get() = LocalTvPalette.current.railGradientCollapsed
    val readerPaper: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.readerPaper
    val readerInk: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.readerInk
    val readerInkDim: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.readerInkDim
    val readerNotice: Color @Composable @ReadOnlyComposable get() = LocalTvPalette.current.readerNotice
}

val LocalAccent = staticCompositionLocalOf { MyMediaBrandAccent.dark }

fun brandAccent(darkTheme: Boolean = true): Color = brandAccentFor(darkTheme)

fun onBrandAccentInk(darkTheme: Boolean = true): Color = onBrandAccentInkFor(darkTheme)

fun accentOf(mode: Mode, info: ModeInfo?): Color =
    accentOf(mode, info, darkTheme = true)

fun accentOf(mode: Mode, info: ModeInfo?, darkTheme: Boolean): Color =
    modeAccentFor(mode, info, darkTheme)

fun onAccentInkOf(mode: Mode, darkTheme: Boolean): Color =
    onModeAccentInkFor(mode, darkTheme)

fun parseHex(hex: String): Color? {
    val h = hex.trim().removePrefix("#")
    val v = h.toLongOrNull(16) ?: return null
    return when (h.length) {
        6 -> Color(0xFF000000 or v)
        8 -> Color(v)
        else -> null
    }
}

/** Large-screen type scale: explicit CJK-safe line heights across all roles, meta never under 14sp. */
internal val TvType = Typography(
    displaySmall = TextStyle(fontSize = 34.sp, lineHeight = 42.sp, fontWeight = FontWeight.Bold),
    headlineLarge = TextStyle(fontSize = 30.sp, lineHeight = 38.sp, fontWeight = FontWeight.Bold),
    headlineMedium = TextStyle(fontSize = 28.sp, lineHeight = 36.sp, fontWeight = FontWeight.Bold),
    headlineSmall = TextStyle(fontSize = 24.sp, lineHeight = 31.sp, fontWeight = FontWeight.SemiBold),
    titleLarge = TextStyle(fontSize = 20.sp, lineHeight = 27.sp, fontWeight = FontWeight.SemiBold),
    titleMedium = TextStyle(fontSize = 18.sp, lineHeight = 24.sp, fontWeight = FontWeight.SemiBold),
    titleSmall = TextStyle(fontSize = 16.sp, lineHeight = 22.sp, fontWeight = FontWeight.Medium),
    bodyLarge = TextStyle(fontSize = 16.sp, lineHeight = 23.sp),
    bodyMedium = TextStyle(fontSize = 15.sp, lineHeight = 21.sp),
    bodySmall = TextStyle(fontSize = 14.sp, lineHeight = 20.sp),
    labelLarge = TextStyle(fontSize = 15.sp, lineHeight = 20.sp, fontWeight = FontWeight.Medium),
    labelMedium = TextStyle(fontSize = 14.sp, lineHeight = 19.sp, fontWeight = FontWeight.Medium),
    labelSmall = TextStyle(fontSize = 14.sp, lineHeight = 19.sp, fontWeight = FontWeight.Medium),
)

@Composable
fun MyDouyinTvTheme(
    accent: Color,
    darkTheme: Boolean = true,
    onAccent: Color = Color.White,
    content: @Composable () -> Unit,
) {
    val palette = if (darkTheme) DarkTvPalette else LightTvPalette
    val tokens = if (darkTheme) BlackHoleDarkTokens else PorcelainLightTokens
    val colorScheme = remember(accent, darkTheme, onAccent) {
        if (darkTheme) {
            darkColorScheme(
                primary = accent,
                onPrimary = onAccent,
                secondary = Color(0xFF2BD9EC),
                onSecondary = Color(0xFF061322),
                tertiary = Color(0xFF5B9BFF),
                onTertiary = Color(0xFF061322),
                background = palette.ground,
                onBackground = palette.text,
                surface = palette.surface,
                onSurface = palette.text,
                surfaceVariant = palette.surfaceHigh,
                onSurfaceVariant = palette.textDim,
                inverseSurface = palette.focusPillFill,
                inverseOnSurface = palette.focusPillText,
                border = Color(0x36FFFFFF),
            )
        } else {
            lightColorScheme(
                primary = accent,
                onPrimary = onAccent,
                secondary = Color(0xFF007EA7),
                onSecondary = Color.White,
                tertiary = Color(0xFF0131CA),
                onTertiary = Color.White,
                background = palette.ground,
                onBackground = palette.text,
                surface = palette.surface,
                onSurface = palette.text,
                surfaceVariant = palette.surfaceHigh,
                onSurfaceVariant = palette.textDim,
                inverseSurface = palette.focusPillFill,
                inverseOnSurface = palette.focusPillText,
                border = palette.border,
            )
        }
    }
    MaterialTheme(
        colorScheme = colorScheme,
        typography = TvType,
    ) {
        CompositionLocalProvider(
            LocalAccent provides accent,
            LocalOnAccent provides onAccent,
            LocalMyDouyinColors provides tokens,
            LocalTvPalette provides palette,
            content = content,
        )
    }
}
