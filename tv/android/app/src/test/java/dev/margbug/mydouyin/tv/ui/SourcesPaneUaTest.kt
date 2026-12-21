package dev.margbug.mydouyin.tv.ui

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsFocused
import androidx.compose.ui.test.performKeyInput
import androidx.compose.ui.test.performSemanticsAction
import androidx.compose.ui.test.pressKey
import androidx.compose.ui.test.hasAnyDescendant
import androidx.compose.ui.test.hasScrollToIndexAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.unit.dp
import dev.margbug.mydouyin.tv.core.AddSourceRequest
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.ErrorAction
import dev.margbug.mydouyin.tv.core.ErrorDetail
import dev.margbug.mydouyin.tv.core.ToastLevel
import dev.margbug.mydouyin.tv.core.TvSettings
import java.util.concurrent.CopyOnWriteArrayList
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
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
@Config(sdk = [28], qualifiers = "w960dp-h540dp-land-xhdpi")
class SourcesPaneUaTest {

    @get:Rule
    val composeRule = createComposeRule()

    private lateinit var server: MockWebServer
    private val postedSources = CopyOnWriteArrayList<AddSourceRequest>()
    private val savedSettings = CopyOnWriteArrayList<TvSettings>()

    private val deletes = CopyOnWriteArrayList<String>()
    @Volatile private var deleteStatus = 200
    @Volatile private var failRefresh = false
    @Volatile private var fixture: String? = null

    @Before
    fun setUp() {
        postedSources.clear()
        savedSettings.clear()
        server = MockWebServer()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val path = request.requestUrl?.encodedPath.orEmpty()
                return when {
                    request.method == "DELETE" -> {
                        deletes.add(request.path.orEmpty())
                        return MockResponse().setResponseCode(deleteStatus).setBody("{}")
                    }
                    path == "/api/v1/tvbox/sources" && failRefresh -> MockResponse().setResponseCode(500)
                    path == "/api/v1/tvbox/sources" && fixture != null ->
                        MockResponse().setBody(fixture!!)
                    request.method == "PUT" && path == "/api/v1/settings" -> {
                        val body = request.body.readUtf8()
                        savedSettings.add(CoreJson.decodeFromString(TvSettings.serializer(), body))
                        MockResponse().setResponseCode(200).setBody(body)
                    }
                    request.method == "POST" && path == "/api/v1/tvbox/sources" -> {
                        val req = CoreJson.decodeFromString(AddSourceRequest.serializer(), request.body.readUtf8())
                        postedSources.add(req)
                        MockResponse().setResponseCode(200).setBody("""{"id":"live-new","kind":"${req.kind}","name":"${req.name}"}""")
                    }
                    path == "/api/v1/tvbox/sources" -> MockResponse().setResponseCode(200).setBody(
                        """{"subscriptions":[],"disks":[],"lives":[{"id":"live-1","name":"客厅直播","url":"https://iptv.example/existing.m3u","userAgent":"ExistingUA/1.0"}],"activeSubId":"","tmdbKey":"","localType3":${if (savedSettings.lastOrNull()?.tvboxLocalT3 != false) "[\"DEX\"]" else "[]"},"skippedType3":["JVM"]}""",
                    )
                    path == "/api/v1/tvbox/live/groups" -> MockResponse().setResponseCode(200).setBody("""{"groups":[]}""")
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

    private fun showSources(tv: Boolean = false, content: @Composable (AppViewModel) -> Unit = { SourcesPane(it) }): AppViewModel {
        val app = RuntimeEnvironment.getApplication()
        if (app.applicationInfo.nativeLibraryDir == null) {
            app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        }
        val vm = AppViewModel(app)
        val initDeadline = System.currentTimeMillis() + 5_000
        while (vm.core == CoreUi.Starting && System.currentTimeMillis() < initDeadline) {
            Thread.sleep(10)
            ShadowLooper.idleMainLooper()
        }
        val endpoint = CoreEndpoint(server.url("/").toString().trimEnd('/'), "tok")
        AppViewModel::class.java.getDeclaredField("client").apply {
            isAccessible = true
            set(vm, CoreClient(endpoint))
        }
        vm.refreshSources()
        val loadDeadline = System.currentTimeMillis() + 5_000
        while (vm.sources !is Load.Ready && System.currentTimeMillis() < loadDeadline) {
            ShadowLooper.idleMainLooper()
            Thread.sleep(20)
        }

        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides tv) {
                Box(Modifier.size(960.dp, 540.dp)) {
                    content(vm)
                }
            }
        }

        return vm
    }

    private fun manage(name: String) {
        composeRule.onNodeWithText(name).performScrollTo().performSemanticsAction(SemanticsActions.OnLongClick)
        composeRule.onNodeWithText("取消").assertIsFocused()
    }

    @Test
    fun longPressAndCancelNeverDeleteAndInheritedLiveIsReadOnly() {
        fixture = """{"subscriptions":[{"id":"s","name":"临时订阅"}],"disks":[{"id":"d","name":"临时网盘","kind":"webdav"}],
            "lives":[{"id":"l","name":"临时直播"},{"id":"x","name":"订阅频道","fromSub":true}]}"""
        showSources(tv = true)
        for (name in listOf("临时订阅", "临时网盘", "临时直播")) {
            manage(name)
            composeRule.onNodeWithText("删除").performClick()
            composeRule.onNodeWithText("取消").assertIsFocused().performKeyInput { pressKey(Key.DirectionCenter) }
            composeRule.onNodeWithText("确认删除").assertDoesNotExist()
        }
        manage("临时网盘")
        composeRule.onNodeWithText("删除").performClick()
        composeRule.onNodeWithText("取消").performKeyInput { pressKey(Key.Back) }
        composeRule.onNodeWithText("确认删除").assertDoesNotExist()
        manage("订阅频道")
        composeRule.onNodeWithText("删除").assertDoesNotExist()
        composeRule.onNodeWithText("取消").performClick()
        assertTrue(deletes.isEmpty())
    }

    @Test
    fun diskUsesCollectionKindAndRestoresFocusToNeighbor() {
        fixture = """{"disks":[{"id":"d","name":"临时网盘","kind":"webdav"},{"id":"b","name":"其他网盘"}]}"""
        val vm = showSources(tv = true)
        manage("临时网盘")
        val menuClick = composeRule.onNodeWithText("删除").fetchSemanticsNode().config[SemanticsActions.OnClick].action!!
        composeRule.runOnIdle { repeat(3) { menuClick() } }
        composeRule.onNodeWithText("取消").assertIsFocused()
        assertTrue(deletes.isEmpty())
        fixture = """{"disks":[{"id":"b","name":"其他网盘"}]}"""
        composeRule.onNodeWithText("确认删除").performClick()
        composeRule.waitUntil(5_000) { ShadowLooper.idleMainLooper(); !vm.deletingSource && deletes.isNotEmpty() }
        assertEquals(listOf("/api/v1/tvbox/sources/d?kind=disk"), deletes.toList())
        composeRule.onNodeWithText("临时网盘").assertDoesNotExist()
        composeRule.onNodeWithText("其他网盘").assertIsFocused()
    }

    @Test
    fun failedDeleteKeepsCardAndRetryFocusesAddEntry() {
        fixture = """{"lives":[{"id":"l","name":"临时直播"}]}"""
        deleteStatus = 500
        val vm = showSources(tv = true)
        manage("临时直播")
        composeRule.onNodeWithText("删除").performClick()
        composeRule.onNodeWithText("确认删除").performClick()
        composeRule.waitUntil(5_000) { ShadowLooper.idleMainLooper(); !vm.deletingSource && deletes.isNotEmpty() }
        assertEquals("l", vm.sources.valueOrNull!!.lives.single().id)
        composeRule.onNodeWithText("取消").assertIsFocused()
        composeRule.onNodeWithText("删除失败", substring = true).assertIsDisplayed()
        deleteStatus = 200
        fixture = "{}"
        composeRule.onNodeWithText("确认删除").performClick()
        composeRule.waitUntil(5_000) { ShadowLooper.idleMainLooper(); !vm.deletingSource && deletes.size == 2 }
        composeRule.onNodeWithText("用手机添加直播源").assertIsFocused()
        assertEquals(List(2) { "/api/v1/tvbox/sources/l?kind=live" }, deletes.toList())
    }

    @Test
    fun refreshFailureAfterActiveSubscriptionDeletionKeepsIndependentLiveSources() {
        fixture = """{"subscriptions":[{"id":"s","name":"临时订阅","active":true}],"activeSubId":"s",
            "lives":[{"id":"x","name":"订阅频道","fromSub":true},{"id":"l","name":"独立直播"}]}"""
        val vm = showSources(tv = true)
        manage("✓ 临时订阅")
        composeRule.onNodeWithText("删除").performClick()
        failRefresh = true
        composeRule.onNodeWithText("确认删除").performClick()
        composeRule.waitUntil(5_000) {
            ShadowLooper.idleMainLooper()
            vm.toast?.level == ToastLevel.ERROR
        }
        val sources = vm.sources.valueOrNull!!
        assertTrue(sources.subscriptions.isEmpty())
        assertEquals("", sources.activeSubId)
        assertEquals(listOf("l"), sources.lives.map { it.id })
        composeRule.onNodeWithText("用手机添加订阅").assertIsFocused()
        assertEquals(listOf("/api/v1/tvbox/sources/s?kind=sub"), deletes.toList())
    }

    @Test
    fun duplicateAndStaleSubscriptionConfirmationsAreIgnored() {
        fixture = """{"subscriptions":[{"id":"s","name":"临时订阅"}]}"""
        val vm = showSources()
        val entry = vm.sources.valueOrNull!!.subscriptions.single()
        fixture = "{}"
        var completed = 0
        composeRule.runOnIdle {
            vm.deleteSource(SourceGroup.SUB, entry.copy(name = "旧名称")) { error("stale") }
            repeat(2) { vm.deleteSource(SourceGroup.SUB, entry) { completed++ } }
        }
        composeRule.waitUntil(5_000) { ShadowLooper.idleMainLooper(); completed == 1 }
        assertEquals(listOf("/api/v1/tvbox/sources/s?kind=sub"), deletes.toList())
    }

    @Test
    fun enablingLocalT3SeparatesLocalAndCompanionSites() {
        val vm = showSources()
        val label = "允许电视本机解析 T3 源（实验）"
        // Android TV defaults tvboxLocalT3 = true so DEX spiders are ready out of the box.
        assertTrue(vm.settings.tvboxLocalT3)
        composeRule.onNodeWithText("本机可解析 · DEX").performScrollTo().assertIsDisplayed()
        composeRule.onNode(hasScrollToIndexAction() and hasAnyDescendant(hasText(label)))
            .performScrollToNode(hasText("本机已跳过 · JVM"))
        composeRule.onNodeWithText("本机已跳过 · JVM").assertIsDisplayed()

        // Clicking once disables local T3; clicking again re-enables it.
        composeRule.onNodeWithText(label).performScrollTo().performClick()
        composeRule.waitUntil(5_000) {
            ShadowLooper.idleMainLooper()
            savedSettings.size == 1 && vm.sources.valueOrNull?.localType3?.isEmpty() == true
        }
        composeRule.onNodeWithText("已跳过 1 个安卓源", substring = true).performScrollTo().assertIsDisplayed()

        composeRule.onNodeWithText(label).performScrollTo().performClick()
        composeRule.waitUntil(5_000) {
            ShadowLooper.idleMainLooper()
            savedSettings.size == 2 && vm.sources.valueOrNull?.localType3 == listOf("DEX")
        }
        assertTrue(savedSettings.last().tvboxLocalT3)
    }

    @Test
    fun typeThreeErrorTurnsOnLocalT3AndRetries() {
        var retried = 0
        val error = ErrorDetail(code = NEED_LOCAL_T3, message = "该片源需要电脑端伴侣的安卓源引擎", action = ErrorAction.COMPANION)
        val vm = showSources { ErrorPane(it, error) { retried++ } }
        composeRule.onNodeWithText(LOCAL_T3_OFFER, substring = true).assertIsDisplayed()
        composeRule.onNodeWithText("连接桌面伴侣").assertIsDisplayed()
        composeRule.onNodeWithText("本机解析 T3").performClick()
        composeRule.waitUntil(5_000) {
            ShadowLooper.idleMainLooper()
            retried == 1
        }
        assertTrue(savedSettings.single().tvboxLocalT3)
        assertTrue(vm.settings.tvboxLocalT3)
    }

    @Test
    fun sourcesPaneShowsCustomUaTagAndSubmitsCustomUserAgent() {
        showSources()
        // Existing source with custom UA displays the tag.
        composeRule.onNodeWithText("自定义 UA").assertIsDisplayed()

        // Open inline add form and submit a live source with custom User-Agent.
        composeRule.onNodeWithText("手动添加订阅").performClick()
        composeRule.onNodeWithText("User-Agent（选填）").assertIsDisplayed()
        composeRule.onNodeWithText("https://...").performTextInput("https://iptv.example/new.m3u")
        composeRule.onNodeWithText("例如：AptvPlayer/1.4.10（留空使用默认）").performTextInput("AptvPlayer/1.4.10")
        composeRule.onNodeWithText("添加直播源").performClick()

        val deadline = System.currentTimeMillis() + 5_000
        while (postedSources.isEmpty() && System.currentTimeMillis() < deadline) {
            ShadowLooper.idleMainLooper()
            Thread.sleep(20)
        }
        assertEquals(1, postedSources.size)
        assertEquals("live", postedSources[0].kind)
        assertEquals("https://iptv.example/new.m3u", postedSources[0].url)
        assertEquals("AptvPlayer/1.4.10", postedSources[0].userAgent)

        // MyTV proxy toggle defaults off (direct) and persists tvboxUseProxy=true on click.
        composeRule.onNodeWithText("MyTV 使用代理").assertIsDisplayed()
        composeRule.onNodeWithText("关（默认直连）").assertIsDisplayed()
        composeRule.onNodeWithText("MyTV 使用代理").performClick()

        val settingsDeadline = System.currentTimeMillis() + 5_000
        while (savedSettings.isEmpty() && System.currentTimeMillis() < settingsDeadline) {
            ShadowLooper.idleMainLooper()
            Thread.sleep(20)
        }
        assertEquals(1, savedSettings.size)
        assertTrue(savedSettings[0].tvboxUseProxy)
        composeRule.onNodeWithText("开 · 跟随系统代理").assertIsDisplayed()
    }
}
