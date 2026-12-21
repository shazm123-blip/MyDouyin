package dev.margbug.mydouyin.tv.ui

import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsFocused
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performKeyInput
import androidx.compose.ui.test.performSemanticsAction
import androidx.compose.ui.test.pressKey
import androidx.lifecycle.viewModelScope
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.ui.theme.MyDouyinTvTheme
import dev.margbug.mydouyin.tv.ui.theme.brandAccent
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.cancel
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowLooper

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28], qualifiers = "w960dp-h540dp-land-xhdpi")
class HubHomePaneTest {
    @get:Rule val compose = createComposeRule()
    private val server = MockWebServer()
    private lateinit var vm: AppViewModel
    private val snapshotTaken = CountDownLatch(1)
    @Volatile private var gate: CountDownLatch? = null
    @Volatile private var body = """{"items":[]}"""
    @Volatile private var fail = false

    @Before
    fun setUp() {
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                if (request.requestUrl?.encodedPath != "/api/v1/hub/history") return MockResponse().setResponseCode(404)
                if (request.method == "DELETE") return MockResponse().setBody("{}")
                val snapshot = body
                gate?.let {
                    snapshotTaken.countDown()
                    it.await(5, TimeUnit.SECONDS)
                }
                return if (fail) MockResponse().setResponseCode(503)
                    .setBody("""{"error":{"message":"暂时无法读取历史"}}""")
                else MockResponse().setBody(snapshot)
            }
        }
        server.start()
        val app = RuntimeEnvironment.getApplication()
        if (app.applicationInfo.nativeLibraryDir == null) app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        vm = AppViewModel(app)
        await { vm.core != CoreUi.Starting }
        val endpoint = CoreEndpoint(apiBaseUrl = server.url("/").toString(), token = "test")
        AppViewModel::class.java.getDeclaredField("client").apply {
            isAccessible = true
            set(vm, CoreClient(endpoint))
        }
        compose.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                MyDouyinTvTheme(brandAccent()) { HubHomePane(vm) }
            }
        }
    }

    @After
    fun tearDown() {
        gate?.countDown()
        vm.viewModelScope.cancel()
        server.shutdown()
    }

    private fun await(condition: () -> Boolean) {
        compose.waitUntil(5_000) {
            ShadowLooper.idleMainLooper()
            condition()
        }
    }

    private fun refresh() {
        compose.runOnIdle { vm.refreshHistory() }
        await { vm.historyRefresh !is Load.Loading }
    }

    private fun retry() {
        compose.onNodeWithText("重试").performSemanticsAction(SemanticsActions.RequestFocus)
            .assertIsFocused().performKeyInput { pressKey(Key.DirectionCenter) }
    }

    @Test
    fun loadingKeepsPlatformShortcutsAndOnlySuccessShowsOnboarding() {
        compose.onNodeWithText("正在加载观看记录…").assertIsDisplayed()
        compose.onNodeWithText("同步 WebDAV 登录账号").assertDoesNotExist()
        val platform = compose.onNodeWithText(vm.modeInfo(Mode.BILI).label)
        platform.performSemanticsAction(SemanticsActions.RequestFocus).assertIsFocused()
        refresh()
        compose.onNodeWithText("正在加载观看记录…").assertDoesNotExist()
        compose.onNodeWithText("同步 WebDAV 登录账号").assertIsDisplayed()
        platform.assertIsFocused()
        assertEquals(1, server.requestCount)
    }

    @Test
    fun failedFirstLoadCanRetryWithRemoteAndFocusResume() {
        fail = true
        refresh()
        compose.onNodeWithText("观看记录加载失败").assertIsDisplayed()
        compose.onNodeWithText("暂时无法读取历史").assertIsDisplayed()
        compose.onNodeWithText("同步 WebDAV 登录账号").assertDoesNotExist()
        compose.onNodeWithText("进入平台").assertIsDisplayed()
        gate = CountDownLatch(1)
        fail = false
        body = RECORDS
        retry()
        compose.onNodeWithText("正在重试…").assertIsFocused().performKeyInput { pressKey(Key.DirectionCenter) }
        compose.onNodeWithText("同步 WebDAV 登录账号").assertDoesNotExist()
        gate!!.countDown()
        await { vm.history is Load.Ready }
        compose.onNodeWithText("继续播放", substring = true).assertIsFocused()
        compose.onNodeWithText("重试").assertDoesNotExist()
        assertEquals(2, server.requestCount)
    }

    @Test
    fun failedRefreshKeepsPlayableCardsUntilConfirmedEmpty() {
        body = RECORDS
        refresh()
        val play = compose.onNodeWithText("继续播放", substring = true)
        play.performSemanticsAction(SemanticsActions.RequestFocus)
        fail = true
        refresh()
        compose.onNodeWithText("刷新失败，仍显示上次的观看记录").assertIsDisplayed()
        play.assertIsFocused()
        assertEquals("BV1", vm.history.valueOrNull!!.single().id)
        fail = false
        body = """{"items":[]}"""
        retry()
        await { vm.history.valueOrNull?.isEmpty() == true }
        compose.onNodeWithText("同步 WebDAV 登录账号").assertIsDisplayed()
        play.assertDoesNotExist()
    }

    @Test
    fun deleteDuringRefreshCannotRestoreTheRemovedCard() {
        body = RECORDS
        refresh()
        val card = vm.history.valueOrNull!!.single()
        gate = CountDownLatch(1)
        compose.runOnIdle { vm.refreshHistory() }
        await { snapshotTaken.count == 0L }
        body = """{"items":[]}"""
        compose.runOnIdle { vm.deleteHistory(card) }
        await { vm.toast?.message?.contains("已删除") == true }
        gate!!.countDown()
        await { vm.historyRefresh !is Load.Loading }
        compose.onNodeWithText("继续播放", substring = true).assertDoesNotExist()
        compose.onNodeWithText("同步 WebDAV 登录账号").assertIsDisplayed()
    }

    @Test
    fun slowRefreshKeepsResumeAvailableAndClearsStatusWhenDone() {
        body = RECORDS
        refresh()
        gate = CountDownLatch(1)
        compose.runOnIdle { vm.refreshHistory() }
        compose.onNodeWithText("正在刷新观看记录…").assertIsDisplayed()
        compose.onNodeWithText("继续播放", substring = true).assertIsDisplayed()
        compose.onNodeWithText("同步 WebDAV 登录账号").assertDoesNotExist()
        gate!!.countDown()
        await { vm.historyRefresh is Load.Ready }
        compose.onNodeWithText("正在刷新观看记录…").assertDoesNotExist()
        compose.onNodeWithText("继续播放", substring = true).assertIsDisplayed()
    }

    @Test
    fun repeatedFailureStaysRetryableUntilSuccessfulEmptyResponse() {
        fail = true
        refresh()
        retry()
        await { server.requestCount == 2 && vm.history is Load.Failed }
        compose.onNodeWithText("重试").assertIsFocused()
        compose.onNodeWithText("同步 WebDAV 登录账号").assertDoesNotExist()
        fail = false
        retry()
        await { vm.history is Load.Ready }
        compose.onNodeWithText("同步 WebDAV 登录账号").assertIsFocused()
        compose.onNodeWithText("观看记录加载失败").assertDoesNotExist()
    }

    @Test
    fun emptyCacheDoesNotMaskFailureOrStealFocusAfterRetry() {
        refresh()
        fail = true
        refresh()
        compose.onNodeWithText("观看记录加载失败").assertIsDisplayed()
        compose.onNodeWithText("同步 WebDAV 登录账号").assertDoesNotExist()
        gate = CountDownLatch(1)
        fail = false
        retry()
        val platform = compose.onNodeWithText(vm.modeInfo(Mode.BILI).label)
        platform.performSemanticsAction(SemanticsActions.RequestFocus)
        gate!!.countDown()
        await { vm.historyRefresh is Load.Ready }
        platform.assertIsFocused()
    }

    private companion object {
        const val RECORDS = """{"items":[{"source":"bili","id":"BV1","title":"测试影片","progressSec":15,"durationSec":120}]}"""
    }
}
