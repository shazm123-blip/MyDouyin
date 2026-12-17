package dev.margbug.mydouyin.tv.ui

import android.content.res.Configuration
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.graphics.luminance
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.ui.designsystem.MyMediaBrandAccent
import dev.margbug.mydouyin.tv.ui.theme.DarkTvPalette
import dev.margbug.mydouyin.tv.ui.theme.LightTvPalette
import dev.margbug.mydouyin.tv.ui.theme.TvPalette
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/** The focused item reads from 2–3 m in both dark and light themes in every mode (#311, #489, #561). */
class FocusStyleTest {
    private val palettes: List<Pair<String, TvPalette>> = listOf(
        "dark" to DarkTvPalette,
        "light" to LightTvPalette,
    )

    private fun contrast(a: Color, b: Color): Float {
        val (hi, lo) = listOf(a.luminance(), b.luminance()).sortedDescending()
        return (hi + 0.05f) / (lo + 0.05f)
    }

    /** The ring sits on the resting UI: a mode's accent (MyTV violet 4.8:1, 红果 red 6.4:1) fails this. */
    @Test
    fun focusRingStandsOutFromRestingUiInAllPalettes() {
        for ((name, p) in palettes) {
            for (bg in listOf(p.ground, p.surface, p.surfaceHigh)) {
                val c = contrast(p.focusRing, bg)
                assertTrue("$name focus ring on $bg: $c:1", c >= 7f)
            }
        }
    }

    /** Around a focused tab or episode that is also selected, the ring still reads in every mode. */
    @Test
    fun focusRingStandsOutFromEverySelectedTint() {
        for ((name, p) in palettes) {
            for (mode in Mode.entries) {
                val tint = Color(mode.fallbackAccent).copy(alpha = 0.5f).compositeOver(p.ground)
                val c = contrast(p.focusRing, tint)
                assertTrue("$name focus ring on ${mode.name}'s selected tint: $c:1", c >= 4.5f)
            }
        }
    }

    @Test
    fun focusedFillSeparatesFromEveryRestingSurface() {
        for ((name, p) in palettes) {
            for (bg in listOf(p.ground, p.surface, p.surfaceHigh)) {
                val c = contrast(p.focusFill, bg)
                assertTrue("$name focus fill on $bg: $c:1", c >= 2.0f)
            }
        }
    }

    @Test
    fun focusTextReadsClearlyOnFocusFill() {
        for ((name, p) in palettes) {
            val c = contrast(p.focusText, p.focusFill)
            assertTrue("$name focusText on focusFill: $c:1", c >= 7.0f)
            val bodyVsSurface = contrast(p.text, p.surface)
            assertTrue("$name text on surface: $bodyVsSurface:1", bodyVsSurface >= 10.0f)
            val readerContrast = contrast(p.readerInk, p.readerPaper)
            assertTrue("$name readerInk on readerPaper: $readerContrast:1", readerContrast >= 10.0f)
        }
    }

    @Test
    fun focusedPillInvertsWithHighContrast() {
        for ((name, p) in palettes) {
            for (bg in listOf(p.ground, p.surface, p.surfaceHigh)) {
                val pillVsBg = contrast(p.focusPillFill, bg)
                assertTrue("$name focused pill fill on $bg: $pillVsBg:1", pillVsBg >= 10f)
            }
            val textOnPill = contrast(p.focusPillText, p.focusPillFill)
            assertTrue("$name focused pill text on pill fill: $textOnPill:1", textOnPill >= 14f)
        }
    }

    @Test
    fun detectIsTvDeviceRecognizesTvFeaturesAndDistinguishesPhones() {
        assertTrue(
            detectIsTvDevice(
                uiModeType = Configuration.UI_MODE_TYPE_TELEVISION,
                hasTouchscreen = true,
                hasLeanback = false,
                hasTelevisionFeature = false,
            ),
        )
        assertTrue(
            detectIsTvDevice(
                uiModeType = Configuration.UI_MODE_TYPE_NORMAL,
                hasTouchscreen = true,
                hasLeanback = true,
                hasTelevisionFeature = false,
            ),
        )
        assertTrue(
            detectIsTvDevice(
                uiModeType = Configuration.UI_MODE_TYPE_NORMAL,
                hasTouchscreen = true,
                hasLeanback = false,
                hasTelevisionFeature = true,
            ),
        )
        assertTrue(
            detectIsTvDevice(
                uiModeType = Configuration.UI_MODE_TYPE_NORMAL,
                hasTouchscreen = false,
                hasLeanback = false,
                hasTelevisionFeature = false,
            ),
        )
        assertFalse(
            detectIsTvDevice(
                uiModeType = Configuration.UI_MODE_TYPE_NORMAL,
                hasTouchscreen = true,
                hasLeanback = false,
                hasTelevisionFeature = false,
            ),
        )
    }

    @Test
    fun brandAccentMeetsContrastOnGroundSurfaceAndFillInBothThemes() {
        for ((name, p) in palettes) {
            val accent = MyMediaBrandAccent.accent(p.isDark)
            val onFill = MyMediaBrandAccent.onFill(p.isDark)
            for (bg in listOf(p.ground, p.surface)) {
                val c = contrast(accent, bg)
                assertTrue("$name brand accent on $bg: $c:1", c >= 4.5f)
            }
            val fillContrast = contrast(onFill, accent)
            assertTrue("$name onFill on brand accent: $fillContrast:1", fillContrast >= 4.5f)
        }
    }
}
