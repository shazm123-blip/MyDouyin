package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assert
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsNotSelected
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.hasContentDescription
import androidx.compose.ui.test.hasStateDescription
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.unit.Density
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.assertIsFocused
import androidx.compose.ui.test.assertIsNotFocused
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isFocused
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onLast
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performKeyInput
import androidx.compose.ui.test.pressKey
import androidx.compose.ui.unit.dp
import dev.margbug.mydouyin.tv.core.AuthModeStatus
import dev.margbug.mydouyin.tv.core.AuthStatus
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import java.util.concurrent.CopyOnWriteArrayList
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.KeyPhase
import dev.margbug.mydouyin.tv.remote.ModalKind
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.remote.UiIntent
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowLooper

/** Behavioral TV navigation and modal containment tests for #470. */
@OptIn(ExperimentalTestApi::class, ExperimentalCoroutinesApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28, 35], qualifiers = "w960dp-h540dp-land-television-xhdpi")
class TvNavigationAndModalTest {

    @get:Rule
    val composeRule = createAndroidComposeRule<ComponentActivity>()

    private lateinit var server: MockWebServer
    private val deletedPlayPaths = CopyOnWriteArrayList<String>()

    @Before
    fun setUp() {
        deletedPlayPaths.clear()
        server = MockWebServer()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val path = request.requestUrl?.encodedPath.orEmpty()
                if (request.method == "DELETE" && path.startsWith("/api/v1/play/")) {
                    deletedPlayPaths += path
                    return MockResponse().setResponseCode(204)
                }
                return when (path) {
                    "/api/v1/auth/status" -> MockResponse().setResponseCode(200).setBody("""{"modes":{}}""")
                    "/api/v1/update" -> MockResponse().setResponseCode(200).setBody("""{"current":"0.3.0","latest":"0.3.0","newer":false}""")
                    "/api/v1/companion/status" -> MockResponse().setResponseCode(200).setBody("""{"paired":false,"online":false}""")
                    "/api/v1/suggest" -> MockResponse().setResponseCode(200).setBody("""{"hot":[],"recent":[],"suggestions":[]}""")
                    else -> MockResponse().setResponseCode(200).setBody("{}")
                }
            }
        }
        server.start()
    }

    @After
    fun tearDown() {
        server.shutdown()
    }

    private fun createReadyVm(): AppViewModel {
        val app = RuntimeEnvironment.getApplication()
        if (app.applicationInfo.nativeLibraryDir == null) {
            app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        }
        val sleepScope = TestScope(StandardTestDispatcher())
        val vm = AppViewModel(app, sleepScope = sleepScope, sleepClockMs = { sleepScope.testScheduler.currentTime })
        val deadline = System.currentTimeMillis() + 5_000
        while (vm.core == CoreUi.Starting && System.currentTimeMillis() < deadline) {
            Thread.sleep(10)
            ShadowLooper.idleMainLooper()
        }
        val endpoint = CoreEndpoint(
            apiBaseUrl = server.url("/").toString(),
            token = "test-token",
            remoteWebUrl = "http://192.168.1.50:43218/",
        )
        AppViewModel::class.java.getDeclaredField("client").apply {
            isAccessible = true
            set(vm, CoreClient(endpoint))
        }
        AppViewModel::class.java.declaredMethods.first { it.name == "setRemoteWebUrl" }.apply {
            isAccessible = true
            invoke(vm, endpoint.remoteWebUrl)
        }
        AppViewModel::class.java.declaredMethods.first { it.name == "setCore" }.apply {
            isAccessible = true
            invoke(vm, CoreUi.Ready)
        }
        return vm
    }

    private fun pumpFrames() {
        repeat(4) {
            composeRule.waitForIdle()
            ShadowLooper.idleMainLooper()
        }
    }

    @Test
    fun shortRailScrollsThroughAllTargetsWithLargeTextAndRestoresFocus() {
        val vm = createReadyVm()
        AppViewModel::class.java.getDeclaredMethod("setAuth", AuthStatus::class.java).apply {
            isAccessible = true
            invoke(vm, AuthStatus(mapOf(Mode.BILI.id to AuthModeStatus(signedIn = true))))
        }
        val rail = FocusRequester()
        val content = FocusRequester()
        composeRule.setContent {
            val density = LocalDensity.current
            CompositionLocalProvider(LocalIsTv provides true, LocalDensity provides Density(density.density, 2f)) {
                Row(Modifier.size(760.dp, 300.dp)) {
                    Rail(vm, rail, content)
                    TvSurface({}, Modifier.size(100.dp).focusRequester(content)) {}
                }
            }
        }
        pumpFrames()
        val history = "继续观看"
        val bili = vm.modeInfo(Mode.BILI).label
        val youtube = vm.modeInfo(Mode.YOUTUBE).label
        composeRule.onNodeWithContentDescription(history).assertIsSelected()
        composeRule.onNodeWithContentDescription(bili).assert(hasStateDescription("已登录"))
        composeRule.onNodeWithContentDescription(youtube).assert(hasStateDescription("未登录"))
        composeRule.onNodeWithContentDescription(vm.modeInfo(Mode.TVBOX).label)
            .assert(SemanticsMatcher.keyNotDefined(SemanticsProperties.StateDescription))
        composeRule.runOnIdle { rail.requestFocus() }
        pumpFrames()
        val names = listOf(history) + Mode.TV_PROFILE_MODES.map { vm.modeInfo(it).label } +
            listOf("全局搜索", "手机扫码助手", "设置")
        fun press(key: Key) {
            composeRule.onRoot().performKeyInput { pressKey(key) }
            pumpFrames()
        }
        fun checkRow(label: String) {
            val node = composeRule.onNodeWithText(label).assertIsDisplayed().assertIsFocused()
            val row = node.fetchSemanticsNode()
            val dp = composeRule.density.density
            assertTrue("clipped: $label at ${row.positionInRoot.y}, height ${row.size.height}",
                row.positionInRoot.y >= 28 * dp - 1 && row.positionInRoot.y + row.size.height <= 272 * dp + 1)
        }
        checkRow(history)
        for (label in names.drop(1)) {
            press(Key.DirectionDown)
            checkRow(label)
            composeRule.onNodeWithText(label).assertIsNotSelected()
            if (label == bili) composeRule.onNodeWithText(bili).assert(hasStateDescription("已登录"))
        }
        press(Key.DirectionRight)
        composeRule.onNodeWithContentDescription(history).assertIsSelected()
        composeRule.runOnIdle { rail.requestFocus() }
        pumpFrames()
        checkRow("设置")
        for (label in names.asReversed().drop(1)) {
            press(Key.DirectionUp)
            checkRow(label)
        }
    }

    @Test
    fun hiddenPlatformDoesNotTakeFocusOrAppearInTouchDrawer() {
        val vm = createReadyVm()
        AppViewModel::class.java.getDeclaredMethod("setSettings", vm.settings.javaClass).apply {
            isAccessible = true
            invoke(vm, vm.settings.copy(hiddenModes = listOf(Mode.BILI)))
        }
        val rail = FocusRequester()
        val content = FocusRequester()
        val tv = androidx.compose.runtime.mutableStateOf(true)
        var dismissed = false
        composeRule.setContent {
            CompositionLocalProvider(
                LocalIsTv provides tv.value,
                LocalRailDrawerDismiss provides if (tv.value) null else ({ dismissed = true }),
            ) {
                Rail(vm, rail, content)
            }
        }
        composeRule.runOnIdle { rail.requestFocus() }
        pumpFrames()
        composeRule.onRoot().performKeyInput { pressKey(Key.DirectionDown) }
        pumpFrames()
        composeRule.onNodeWithText(vm.modeInfo(Mode.YOUTUBE).label).assertIsFocused()
        composeRule.runOnIdle { tv.value = false }
        pumpFrames()
        composeRule.onNode(hasContentDescription(vm.modeInfo(Mode.BILI).label)).assertDoesNotExist()
        composeRule.onNodeWithContentDescription("设置").assertIsDisplayed().performClick()
        pumpFrames()
        assertTrue(dismissed)
        assertEquals(Page.SETTINGS, vm.page)
        composeRule.onNodeWithContentDescription("设置").assertIsSelected()
    }

    @Test
    fun clickingRailSettingsMovesFocusToRightPaneAndBackReturnsToRailWithoutExiting() {
        val vm = createReadyVm()
        var exitCount = 0
        val collectScope = TestScope(StandardTestDispatcher())
        val exitJob = collectScope.launch { vm.exitRequests.collect { exitCount++ } }
        try {
            composeRule.setContent {
                CompositionLocalProvider(LocalIsTv provides true) {
                    Box(Modifier.size(960.dp, 540.dp)) {
                        AppRoot(vm, onExit = { exitCount++ })
                    }
                }
            }
            pumpFrames()
            // Cold start on Cinema Hub lands directly in content (collapsed rail); Back opens the left rail.
            assertEquals(RemoteState.BrowseContent, vm.remote)
            composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
            pumpFrames()
            assertEquals(RemoteState.BrowseRail, vm.remote)

            // Confirming "设置" on the left rail immediately transfers focus into SettingsPane.
            composeRule.onNodeWithText("设置").performClick()
            pumpFrames()

            assertEquals(Page.SETTINGS, vm.page)
            assertEquals(RemoteState.BrowseContent, vm.remote)
            composeRule.onNodeWithText("通用与播放").assertIsFocused()

            // D-pad Right moves from the left category rail directly into the right settings detail pane.
            composeRule.onRoot().performKeyInput { pressKey(Key.DirectionRight) }
            pumpFrames()
            composeRule.onNodeWithText("默认启动平台").assertIsFocused()

            // Pressing Back from the right pane returns focus cleanly to the left rail, never exiting.
            composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
            pumpFrames()
            assertEquals(RemoteState.BrowseRail, vm.remote)
            composeRule.onNodeWithText("默认启动平台").assertIsNotFocused()
            composeRule.onNodeWithText("通用与播放").assertIsNotFocused()
            // The rail expands when focused so its clickable "设置" label appears alongside the SettingsPane header.
            composeRule.onNode(hasText("设置") and hasClickAction()).assertExists()
            assertEquals("Back from settings pane must not exit app", 0, exitCount)
        } finally {
            exitJob.cancel()
        }
    }

    @Test
    fun modalTrapsDpadFocusAndSystemBackDismissesModalWithoutExitingActivity() {
        val vm = createReadyVm()
        var exitCount = 0
        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(960.dp, 540.dp)) {
                    AppRoot(vm, onExit = { exitCount++ })
                }
            }
        }
        pumpFrames()

        // Open the left rail via Back, enter Settings, and open the Sleep Timer modal.
        composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
        pumpFrames()
        composeRule.onNodeWithText("设置").performClick()
        pumpFrames()
        composeRule.onNodeWithText("定时关闭").performClick()
        pumpFrames()
        assertEquals(ModalKind.SLEEP_TIMER, (vm.remote as? RemoteState.Modal)?.kind)

        // Focus must land inside the modal ("关闭" preset is active by default).
        composeRule.onNode(hasText("关闭") and hasClickAction()).assertIsFocused()

        // Aggressive D-pad presses in every direction must NEVER escape into Settings or the Rail beneath.
        for (dir in listOf(Key.DirectionLeft, Key.DirectionUp, Key.DirectionRight, Key.DirectionDown)) {
            repeat(6) {
                composeRule.onRoot().performKeyInput { pressKey(dir) }
                composeRule.waitForIdle()
            }
            assertEquals("modal must remain open after $dir", ModalKind.SLEEP_TIMER, (vm.remote as? RemoteState.Modal)?.kind)
            composeRule.onNodeWithText("通用与播放").assertIsNotFocused()
            composeRule.onNodeWithText("默认启动平台").assertIsNotFocused()
        }

        // System Back (OnBackPressedDispatcher, including Android 13-15 predictive back) dismisses the modal
        // instead of finishing the activity.
        composeRule.runOnUiThread {
            composeRule.activity.onBackPressedDispatcher.onBackPressed()
        }
        pumpFrames()

        assertFalse("Activity must not be finishing after Back on modal", composeRule.activity.isFinishing)
        assertEquals(0, exitCount)
        assertEquals(RemoteState.BrowseContent, vm.remote)
        composeRule.onNodeWithText("定时关闭").assertExists()
        composeRule.onNode(hasText("15 分钟") and hasClickAction()).assertDoesNotExist()
    }

    @Test
    fun phoneRemoteModalAndModePickerTrapFocusAndCloseOnBackKey() {
        val vm = createReadyVm()
        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(960.dp, 540.dp)) {
                    AppRoot(vm)
                }
            }
        }
        pumpFrames()

        // 1. Open the left rail via Back, then open PhoneRemoteModal from the rail.
        composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
        pumpFrames()
        composeRule.onAllNodes(hasText("手机扫码助手") and hasClickAction()).onLast().performClick()
        pumpFrames()
        assertEquals(ModalKind.PHONE_REMOTE, (vm.remote as? RemoteState.Modal)?.kind)
        composeRule.onNode(hasText("关闭") and hasClickAction()).assertIsFocused()

        // D-pad Left/Up/Down/Right must not escape to the rail behind the scrim.
        for (dir in listOf(Key.DirectionLeft, Key.DirectionUp, Key.DirectionRight, Key.DirectionDown)) {
            repeat(4) {
                composeRule.onRoot().performKeyInput { pressKey(dir) }
                composeRule.waitForIdle()
            }
            assertEquals(ModalKind.PHONE_REMOTE, (vm.remote as? RemoteState.Modal)?.kind)
        }
        // Focused node is still inside the modal (either "关闭" or "重新获取地址").
        val modalButtonFocused = runCatching {
            composeRule.onNode((hasText("关闭") or hasText("重新获取地址")) and isFocused()).assertExists()
            true
        }.getOrDefault(false)
        assertTrue("focus must stay inside PhoneRemoteModal", modalButtonFocused)

        // Direct Key.Back closes PhoneRemoteModal and returns to rail without finishing activity.
        composeRule.onRoot().performKeyInput { pressKey(Key.Back) }
        pumpFrames()
        assertEquals(RemoteState.BrowseRail, vm.remote)
        assertFalse(composeRule.activity.isFinishing)
        composeRule.onNode(hasText("关闭") and hasClickAction()).assertDoesNotExist()

        // 2. Open ModePickerOverlay and verify focus containment + Back dismissal.
        composeRule.runOnIdle { vm.intent(UiIntent.OpenModePicker) }
        pumpFrames()
        assertTrue(vm.remote is RemoteState.ModePicker)
        for (dir in listOf(Key.DirectionLeft, Key.DirectionUp, Key.DirectionRight, Key.DirectionDown)) {
            repeat(5) {
                composeRule.onRoot().performKeyInput { pressKey(dir) }
                composeRule.waitForIdle()
            }
            assertTrue("ModePicker must stay open after $dir", vm.remote is RemoteState.ModePicker)
        }
        composeRule.runOnUiThread {
            composeRule.activity.onBackPressedDispatcher.onBackPressed()
        }
        pumpFrames()
        assertEquals(RemoteState.BrowseRail, vm.remote)
        assertFalse(composeRule.activity.isFinishing)
        composeRule.onNodeWithText("切换模式").assertDoesNotExist()
    }

    @Test
    fun companionManualPadClosesOnBackBeforeReturningToRail() {
        val vm = createReadyVm()
        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(960.dp, 540.dp)) {
                    AppRoot(vm)
                }
            }
        }
        pumpFrames()

        composeRule.runOnIdle {
            vm.showPage(Page.COMPANION)
            vm.intent(UiIntent.EnterContent)
        }
        pumpFrames()
        assertEquals(Page.COMPANION, vm.page)
        assertEquals(RemoteState.BrowseContent, vm.remote)

        composeRule.onNodeWithText("手动输入地址").performClick()
        pumpFrames()
        assertTrue(vm.companionManualOpen)
        composeRule.onNodeWithText("手动输入电脑地址").assertExists()

        // First Back closes the manual input pad while staying inside CompanionPane.
        composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
        pumpFrames()
        assertFalse(vm.companionManualOpen)
        assertEquals(RemoteState.BrowseContent, vm.remote)
        composeRule.onNodeWithText("手动输入电脑地址").assertDoesNotExist()

        // Second Back returns focus to the left rail.
        composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
        pumpFrames()
        assertEquals(RemoteState.BrowseRail, vm.remote)
    }

    @Test
    fun sleepExpiredOverlayDismissesOnSystemBackWithoutExitingApp() {
        val vm = createReadyVm()
        var exitCount = 0
        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(960.dp, 540.dp)) {
                    AppRoot(vm, onExit = { exitCount++ })
                }
            }
        }
        pumpFrames()

        composeRule.runOnIdle {
            vm.selectSleepTimer(SleepTimerPreset.END_OF_EPISODE)
            vm.sleepTimer.onMediaEnded()
        }
        pumpFrames()
        assertTrue(vm.sleepTimer.state.isExpired)
        composeRule.onNodeWithText("继续观看").assertIsFocused()

        composeRule.runOnUiThread {
            composeRule.activity.onBackPressedDispatcher.onBackPressed()
        }
        pumpFrames()
        assertFalse(vm.sleepTimer.state.isExpired)
        assertFalse(composeRule.activity.isFinishing)
        assertEquals(0, exitCount)
    }

    @Test
    fun exitingLivePlayerWithBackAndStoppingActivitySendDeletePlaySession() {
        val vm = createReadyVm()
        val liveReq = PlayRequest(Mode.LIVE, "douyu:9999")
        val liveSession = PlaySession(
            sessionId = "live-room-468",
            source = Mode.LIVE,
            id = "douyu:9999",
            title = "测试直播间",
            streamUrl = server.url("/stream/live.flv").toString(),
            isLive = true,
        )

        // Simulate entering LongPlayer(live = true) with an active core session, then pressing Back to exit.
        composeRule.runOnIdle {
            vm.intent(UiIntent.PlayLong(live = true))
            vm.playback.applyOpenedState(liveSession, liveReq)
        }
        assertTrue(vm.remote is RemoteState.LongPlayer)

        composeRule.runOnIdle {
            vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN))
        }
        composeRule.waitUntil(timeoutMillis = 3_000) {
            ShadowLooper.idleMainLooper()
            "/api/v1/play/live-room-468" in deletedPlayPaths
        }
        assertEquals(RemoteState.BrowseContent, vm.remote)
        assertEquals(null, vm.playback.session)

        // Re-enter live playback and background the activity (onStop): DELETE must fire immediately.
        val liveSession2 = liveSession.copy(sessionId = "live-room-468-stop")
        composeRule.runOnIdle {
            vm.intent(UiIntent.PlayLong(live = true))
            vm.playback.applyOpenedState(liveSession2, liveReq)
            vm.onStop()
        }
        composeRule.waitUntil(timeoutMillis = 3_000) {
            ShadowLooper.idleMainLooper()
            "/api/v1/play/live-room-468-stop" in deletedPlayPaths
        }
    }
}
