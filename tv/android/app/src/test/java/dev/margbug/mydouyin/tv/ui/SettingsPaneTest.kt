package dev.margbug.mydouyin.tv.ui

import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ModeInfo
import dev.margbug.mydouyin.tv.core.TvSettings
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** Verifies categorized settings, 5-mode TV platform visibility toggling, and per-platform filtering. */
class SettingsPaneTest {
    @Test
    fun cacheUsageCountsActualCoverBytesAlongsideCoreStorage() {
        assertEquals("0 B", cacheUsageText(0, 0))
        assertEquals("4.0 KiB", cacheUsageText(4096, 0))
        assertEquals("1.0 MiB", cacheUsageText(524288, 524288))
        assertEquals("4096.5 MiB", cacheUsageText(4294967296L, 524288))
    }

    @Test
    fun settingsCategoriesCoverAllFourSections() {
        assertEquals(
            listOf("通用与播放", "弹幕与字幕", "平台显隐", "账号与同步"),
            SettingsCategory.entries.map { it.title },
        )
    }

    @Test
    fun hidingPlatformsFiltersAccountRowsAcrossFiveTvModes() {
        val allVisible = platformSettingsVisibility(emptySet())
        assertEquals(listOf(Mode.BILI, Mode.YOUTUBE, Mode.RENREN, Mode.DONGPIAN, Mode.HONGGUO), allVisible.accountModes)

        val noYoutube = platformSettingsVisibility(setOf(Mode.YOUTUBE))
        assertFalse(Mode.YOUTUBE in noYoutube.accountModes)
        assertTrue(Mode.BILI in noYoutube.accountModes)

        val onlyTvBoxHidden = Mode.TV_PROFILE_MODES.filter { it != Mode.TVBOX }.toSet()
        assertTrue(platformSettingsVisibility(onlyTvBoxHidden).accountModes.isEmpty())
    }

    @Test
    fun toggleModeVisibilityBlocksLastVisibleModeAndFallsBackActiveAndDefaultMode() {
        val base = TvSettings(defaultMode = Mode.BILI)

        // Hiding the currently active & default mode moves both to the first visible TV mode.
        val hidActive = toggleModeVisibility(base, activeMode = Mode.BILI, target = Mode.BILI)
        assertFalse(hidActive.blockedLastVisible)
        assertEquals(listOf(Mode.BILI), hidActive.settings.hiddenModes)
        assertEquals(Mode.YOUTUBE, hidActive.settings.defaultMode)
        assertEquals(Mode.YOUTUBE, hidActive.fallbackActiveMode)

        // Hiding an inactive non-default mode leaves activeMode and defaultMode untouched.
        val hidOther = toggleModeVisibility(hidActive.settings, activeMode = Mode.YOUTUBE, target = Mode.HONGGUO)
        assertFalse(hidOther.blockedLastVisible)
        assertEquals(listOf(Mode.BILI, Mode.HONGGUO), hidOther.settings.hiddenModes)
        assertEquals(Mode.YOUTUBE, hidOther.settings.defaultMode)
        assertNull(hidOther.fallbackActiveMode)

        // Re-enabling a hidden mode removes it from hiddenModes.
        val reenabled = toggleModeVisibility(hidOther.settings, activeMode = Mode.YOUTUBE, target = Mode.BILI)
        assertFalse(reenabled.blockedLastVisible)
        assertEquals(listOf(Mode.HONGGUO), reenabled.settings.hiddenModes)
        assertNull(reenabled.fallbackActiveMode)

        // Attempting to hide the last remaining enabled platform is blocked.
        val fourHidden = Mode.TV_PROFILE_MODES.filter { it != Mode.BILI }
        val almostAllHidden = TvSettings(defaultMode = Mode.BILI, hiddenModes = fourHidden)
        val blocked = toggleModeVisibility(almostAllHidden, activeMode = Mode.BILI, target = Mode.BILI)
        assertTrue(blocked.blockedLastVisible)
        assertEquals(almostAllHidden, blocked.settings)
        assertNull(blocked.fallbackActiveMode)
    }

    @Test
    fun startupChoicesAndFallbackSkipHiddenAndUnsupportedPlatforms() {
        val hidden = setOf(Mode.YOUTUBE, Mode.TVBOX, Mode.RENREN, Mode.DONGPIAN)
        // Only BILI and HONGGUO are visible.
        val tvInfos = Mode.TV_PROFILE_MODES.map { ModeInfo(it) }
        assertEquals(listOf(Mode.BILI, Mode.HONGGUO), startupPlatforms(tvInfos + ModeInfo(Mode.of("tiktok")), hidden))
        assertNull(startupMode("bili", Mode.BILI, tvInfos, Mode.TV_PROFILE_MODES.toSet()))
        assertNull(startupMode(null, Mode.TVBOX, emptyList()))
        assertEquals(Mode.BILI, startupMode(lastModeId = "tvbox", defaultMode = Mode.YOUTUBE, modes = tvInfos, hiddenModes = hidden))
        assertEquals(Mode.BILI, startupMode(lastModeId = "hongguo", defaultMode = Mode.BILI, modes = tvInfos, hiddenModes = hidden))
        assertEquals(Mode.HONGGUO, startupMode(lastModeId = "renren", defaultMode = Mode.HONGGUO, modes = tvInfos, hiddenModes = hidden))
    }

    @Test
    fun tvboxProxySummaryReflectsDirectDefaultAndOptInModes() {
        assertEquals("关（默认直连）", tvboxProxySummary(TvSettings()))
        assertEquals("关（默认直连）", tvboxProxySummary(TvSettings(proxyUrl = "http://192.168.1.2:7890", tvboxUseProxy = false)))
        assertEquals("开 · 跟随系统代理", tvboxProxySummary(TvSettings(proxyUrl = "", tvboxUseProxy = true)))
        assertEquals("开 · http://192.168.1.2:7890", tvboxProxySummary(TvSettings(proxyUrl = "http://192.168.1.2:7890", tvboxUseProxy = true)))
    }
}
