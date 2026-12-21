package dev.margbug.mydouyin.tv.player

import android.content.Context
import android.content.pm.ActivityInfo
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasScrollToIndexAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.v2.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.media3.common.VideoSize
import dev.margbug.mydouyin.tv.core.Episode
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.remote.UiIntent
import dev.margbug.mydouyin.tv.ui.AppViewModel
import dev.margbug.mydouyin.tv.ui.LocalIsTv
import dev.margbug.mydouyin.tv.ui.SettingsPane
import dev.margbug.mydouyin.tv.ui.TvPlayerClockMode
import dev.margbug.mydouyin.tv.ui.loadTvPlayerClockMode
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28], qualifiers = "w960dp-h540dp-land-xhdpi")
class PlayerClockAndOrientationTest {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private lateinit var vm: AppViewModel

    @Before fun setup() {
        val app = compose.activity.application
        if (app.applicationInfo.nativeLibraryDir == null) app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        vm = AppViewModel(app)
    }

    @After fun close() = vm.playback.close()

    @Test fun tvClockSettingCyclesAndPersists() {
        val prefs = compose.activity.getSharedPreferences("browsing", Context.MODE_PRIVATE)
        assertEquals(TvPlayerClockMode.WITH_CONTROLS, vm.tvPlayerClockMode)
        compose.setContent { CompositionLocalProvider(LocalIsTv provides true) { SettingsPane(vm) } }
        val list = compose.onNode(hasScrollToIndexAction() and SemanticsMatcher.keyIsDefined(SemanticsProperties.VerticalScrollAxisRange))
        list.performScrollToNode(hasText("播放时间显示"))
        compose.onNodeWithText("屏幕方向").assertDoesNotExist()
        for (mode in listOf(TvPlayerClockMode.ALWAYS, TvPlayerClockMode.OFF, TvPlayerClockMode.WITH_CONTROLS)) {
            compose.onNodeWithText("播放时间显示").assertIsDisplayed().performClick()
            compose.onNodeWithText(mode.label).assertIsDisplayed()
            assertEquals(mode, loadTvPlayerClockMode(prefs))
        }
    }

    private fun play(source: Mode, id: String, shortFeed: Boolean = false) {
        if (shortFeed) vm.intent(UiIntent.PlayShort) else vm.intent(UiIntent.PlayLong(live = false))
        val session = PlaySession(id, source, id, streamUrl = "", title = "长标题".repeat(50))
        vm.playback.applyOpenedState(session, PlayRequest(source, id))
        vm.playback.onVideoSize(if (shortFeed) VideoSize(720, 1280) else VideoSize(1280, 720))
    }

    private fun renderPlayer(tv: Boolean) {
        compose.setContent {
            CompositionLocalProvider(LocalIsTv provides tv) {
                when (val state = vm.remote) {
                    is RemoteState.LongPlayer -> LongPlayerScreen(vm, state)
                    is RemoteState.ShortFeed -> ShortFeedScreen(vm, state)
                    else -> Unit
                }
            }
        }
    }

    @Test @Config(sdk = [28])
    fun tvPlayersShowClockInTopRightWithRoomForTheTitle() {
        play(Mode.BILI, "1")
        renderPlayer(tv = true)
        val time = Regex("([01]\\d|2[0-3]):[0-5]\\d")
        val clock = compose.onNode(SemanticsMatcher("HH:mm") { node ->
            node.config.getOrElse(SemanticsProperties.Text) { emptyList() }.any { it.text.matches(time) }
        })
        val bounds = clock.assertIsDisplayed().fetchSemanticsNode().boundsInRoot
        val title = compose.onNodeWithText("长标题", substring = true).fetchSemanticsNode().boundsInRoot
        assertTrue(title.right < bounds.left)
        assertTrue(bounds.top <= title.bottom)
        compose.runOnIdle { play(Mode.BILI, "2", shortFeed = true) }
        assertEquals(bounds.topRight, clock.assertIsDisplayed().fetchSemanticsNode().boundsInRoot.topRight)
        compose.runOnIdle { vm.chooseTvPlayerClockMode(TvPlayerClockMode.OFF) }
        clock.assertDoesNotExist()
    }
}
