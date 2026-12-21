package dev.margbug.mydouyin.tv.ui

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.test.assertIsFocused
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performKeyInput
import androidx.compose.ui.test.pressKey
import androidx.compose.ui.test.requestFocus
import androidx.compose.ui.unit.dp
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.CoreRuntime
import dev.margbug.mydouyin.tv.core.Episode
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.KeyPhase
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.remote.ShortPhase
import dev.margbug.mydouyin.tv.remote.UiIntent
import java.io.File
import java.util.concurrent.CopyOnWriteArrayList
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowLooper

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28], qualifiers = "w960dp-h540dp-xhdpi")
class Wave1AndroidTvTest {
    @get:Rule val composeRule = createComposeRule()

    private lateinit var server: MockWebServer
    private val createdVms = mutableListOf<AppViewModel>()
    private val requestPaths = CopyOnWriteArrayList<String>()
    @Volatile private var webdavRestoreUnchanged = true

    @Before
    fun setUp() {
        requestPaths.clear()
        webdavRestoreUnchanged = true
        server = MockWebServer()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val path = request.path.orEmpty()
                requestPaths += "${request.method} $path"
                return when {
                    path == "/api/v1/webdav" -> MockResponse().setBody(
                        """{"url":"https://dav.example.com/mydouyin/","dir":"tv","user":"u","passwordSet":true,"passphraseSet":true}""",
                    )
                    path == "/api/v1/webdav/restore" -> MockResponse().setBody(
                        """{"logins":2,"unchanged":$webdavRestoreUnchanged}""",
                    )
                    path.startsWith("/api/v1/hub/history") -> MockResponse().setBody("""{"items":[]}""")
                    path == "/api/v1/auth/status" -> MockResponse().setBody("""{"modes":{}}""")
                    path == "/api/v1/modes" -> MockResponse().setBody("""{"modes":[{"id":"tvbox"},{"id":"hongguo"}]}""")
                    path.contains("/comments") -> MockResponse().setBody("""{"items":[],"hasMore":false}""")
                    path.contains("/related") -> MockResponse().setBody("""{"items":[]}""")
                    else -> MockResponse().setBody("{}")
                }
            }
        }
        server.start()
    }

    @After
    fun tearDown() {
        createdVms.forEach { vm ->
            runCatching {
                AppViewModel::class.java.getDeclaredMethod("onCleared").apply {
                    isAccessible = true
                    invoke(vm)
                }
            }
        }
        createdVms.clear()
        server.shutdown()
    }

    @OptIn(kotlinx.coroutines.ExperimentalCoroutinesApi::class)
    private fun createReadyVm(): AppViewModel {
        val sleepScope = TestScope(StandardTestDispatcher())
        val app = RuntimeEnvironment.getApplication()
        if (app.applicationInfo.nativeLibraryDir == null) {
            app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        }
        val vm = AppViewModel(
            app = app,
            sleepScope = sleepScope,
            sleepClockMs = { sleepScope.testScheduler.currentTime },
        )
        val deadline = System.currentTimeMillis() + 5_000
        while (vm.core == CoreUi.Starting && System.currentTimeMillis() < deadline) {
            Thread.sleep(10)
            ShadowLooper.idleMainLooper()
        }
        val endpoint = CoreEndpoint(apiBaseUrl = server.url("/").toString(), token = "test-token")
        AppViewModel::class.java.getDeclaredField("client").apply {
            isAccessible = true
            set(vm, CoreClient(endpoint))
        }
        val setCore = AppViewModel::class.java.declaredMethods.first { it.name == "setCore" }
        setCore.isAccessible = true
        setCore.invoke(vm, CoreUi.Ready)
        createdVms += vm
        return vm
    }

    private fun waitUntil(timeoutMs: Long = 3_000, condition: () -> Boolean) {
        val deadline = System.currentTimeMillis() + timeoutMs
        while (!condition() && System.currentTimeMillis() < deadline) {
            Thread.sleep(10)
            ShadowLooper.idleMainLooper()
        }
        assertTrue("condition did not become true within ${timeoutMs}ms; requests=$requestPaths", condition())
    }

    @Test
    fun silentWebDavPullSkipsInvalidationWhenUnchangedAndInvalidatesWhenChanged() {
        val vm = createReadyVm()
        val samplePage = FeedPage(items = listOf(MediaCard(Mode.HONGGUO, "hg-1", title = "测试短剧")))
        vm.feeds["hongguo/recommend"] = FeedState(load = Load.Ready(samplePage))

        // 1. unchanged=true must preserve feeds and avoid modes/auth/history refresh.
        webdavRestoreUnchanged = true
        requestPaths.clear()
        vm.silentWebDavPull()
        waitUntil { requestPaths.any { it == "POST /api/v1/webdav/restore" } }
        Thread.sleep(100)
        ShadowLooper.idleMainLooper()

        assertTrue("cached feed must stay intact when WebDAV restore is unchanged", "hongguo/recommend" in vm.feeds)
        assertFalse("must not re-fetch /modes when unchanged", requestPaths.any { it.endsWith("/api/v1/modes") })
        assertFalse("must not re-fetch /auth/status when unchanged", requestPaths.any { it.endsWith("/api/v1/auth/status") })
        assertFalse("must not re-fetch /hub/history when unchanged", requestPaths.any { it.contains("/api/v1/hub/history") })

        // 2. unchanged=false must refresh auth/modes/history and invalidate cached feeds.
        webdavRestoreUnchanged = false
        requestPaths.clear()
        vm.silentWebDavPull()
        waitUntil {
            "hongguo/recommend" !in vm.feeds &&
                requestPaths.any { it.endsWith("/api/v1/modes") } &&
                requestPaths.any { it.endsWith("/api/v1/auth/status") } &&
                requestPaths.any { it.contains("/api/v1/hub/history") }
        }
    }

    @OptIn(ExperimentalTestApi::class)
    @Test
    fun hongguoSplitModeLeftKeyFromCenterToggleClosesSideDrawerAndDisablesOn640dp() {
        val vm = createReadyVm()
        val session = PlaySession(
            sessionId = "s-hg-split",
            source = Mode.HONGGUO,
            id = "hg-split-1",
            title = "测试短剧",
            streamUrl = "http://127.0.0.1/s.m3u8",
            aspectRatio = 9f / 16f,
            episodes = listOf(
                Episode(index = 0, id = "e1", title = "第1集"),
                Episode(index = 1, id = "e2", title = "第2集"),
            ),
            currentEpisodeIndex = 0,
        )

        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(960.dp, 540.dp)) { AppRoot(vm) }
            }
        }
        composeRule.runOnIdle {
            vm.updateCinemaPrefs { it.copy(hongguoSplitLayout = true) }
            vm.intent(UiIntent.PlayShort)
            vm.playback.applyOpenedState(session, PlayRequest(Mode.HONGGUO, session.id), startAtSec = 0)
            vm.onKey(KeyInput(RemoteKey.RIGHT, KeyPhase.DOWN))
            vm.onKey(KeyInput(RemoteKey.RIGHT, KeyPhase.UP))
        }
        composeRule.waitForIdle()
        assertEquals(ShortPhase.SIDE_DRAWER, (vm.remote as? RemoteState.ShortFeed)?.phase)

        // Focus the "纯黑居中" toggle above SideDrawer and press D-Pad LEFT -> must close drawer.
        val toggle = composeRule.onNodeWithText("纯黑居中")
        toggle.assertExists()
        toggle.requestFocus()
        composeRule.waitForIdle()
        toggle.assertIsFocused()
        toggle.performKeyInput { pressKey(Key.DirectionLeft) }
        composeRule.waitForIdle()

        assertEquals(ShortPhase.FEED_PLAYING, (vm.remote as? RemoteState.ShortFeed)?.phase)
    }

    @Test
    fun hongguoSplitModeAutoDisablesOnNarrow640x360Viewport() {
        val vm = createReadyVm()
        val session = PlaySession(
            sessionId = "s-hg-narrow",
            source = Mode.HONGGUO,
            id = "hg-narrow-1",
            title = "测试短剧",
            streamUrl = "http://127.0.0.1/s.m3u8",
            aspectRatio = 9f / 16f,
            episodes = listOf(Episode(index = 0, id = "e1", title = "第1集")),
            currentEpisodeIndex = 0,
        )

        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(640.dp, 360.dp)) { AppRoot(vm) }
            }
        }
        composeRule.runOnIdle {
            vm.updateCinemaPrefs { it.copy(hongguoSplitLayout = true) }
            vm.intent(UiIntent.PlayShort)
            vm.playback.applyOpenedState(session, PlayRequest(Mode.HONGGUO, session.id), startAtSec = 0)
        }
        composeRule.waitForIdle()

        // Split mode is disabled on 640x360dp so the persistent split panel ("纯黑居中") is not rendered.
        composeRule.onNodeWithText("纯黑居中").assertDoesNotExist()
    }

    @Test
    fun coldStartHasNoDeadReaderPrefsAndReadsPreviousCrashOffMainThread() {
        val vm = createReadyVm()
        assertFalse(
            "dead Novel Reader readerPrefs must be removed from AppViewModel",
            AppViewModel::class.java.declaredFields.any { it.name.contains("readerPrefs") },
        )

        // CoreRuntime.readPreviousCrash works cleanly off Main Thread.
        val tempDir = File(RuntimeEnvironment.getApplication().cacheDir, "crash-test-${System.nanoTime()}").apply { mkdirs() }
        try {
            tempDir.resolve("starting").writeText("start")
            val report = runBlocking { CoreRuntime.readPreviousCrash(tempDir, "Android TV", emptyList()) }
            assertNotNull(report)
            assertTrue(report!!.contains("startCore"))
        } finally {
            tempDir.deleteRecursively()
        }

        // FeedPositionStore.preload caches SharedPreferences and restores saved index/offset.
        val app = RuntimeEnvironment.getApplication()
        FeedPositionStore.preload(app)
        val sp = FeedPositionStore.prefs(app)
        val ids = listOf("a", "b", "c", "d")
        FeedPosition(sp, "bili:popular", ids).save(first = 3, pixels = 64)
        val restored = FeedPosition(FeedPositionStore.prefs(app), "bili:popular", ids)
        assertEquals(3, restored.index)
        assertEquals(64, restored.offset)
        assertTrue(app.hasScrolledFeed("bili:popular"))
    }
}
