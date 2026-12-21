package dev.margbug.mydouyin.tv.ui

import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.hasScrollToIndexAction
import androidx.compose.ui.test.performScrollToIndex
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsFocused
import androidx.compose.ui.test.click
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasContentDescription
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.v2.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performKeyInput
import androidx.compose.ui.test.performSemanticsAction
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.test.pressKey
import androidx.compose.ui.unit.dp
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.DanmakuInfo
import dev.margbug.mydouyin.tv.core.DanmakuMode
import dev.margbug.mydouyin.tv.core.Episode
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ModeInfo
import dev.margbug.mydouyin.tv.core.PlayActions
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.KeyPhase
import dev.margbug.mydouyin.tv.remote.LongPhase
import dev.margbug.mydouyin.tv.remote.ModalKind
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.remote.ShortPhase
import dev.margbug.mydouyin.tv.remote.UiIntent
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowLooper

/** Behavioral TV tests for #469 (single-mode right-pane search) and #466 (context-sensitive MENU key). */
@OptIn(ExperimentalTestApi::class, ExperimentalCoroutinesApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28, 35], qualifiers = "w960dp-h540dp-land-television-xhdpi")
class TvSingleModeSearchAndContextMenuTest {

    @get:Rule
    val composeRule = createAndroidComposeRule<ComponentActivity>()

    private lateinit var server: MockWebServer
    private val searchRequests = CopyOnWriteArrayList<String>()
    @Volatile private var searchGate: CountDownLatch? = null
    private val suggestRequests = CopyOnWriteArrayList<String>()
    @Volatile private var deleteGate: CountDownLatch? = null
    private val deletedHistoryQueries = CopyOnWriteArrayList<String>()

    @Before
    fun setUp() {
        searchRequests.clear()
        suggestRequests.clear()
        deletedHistoryQueries.clear()
        server = MockWebServer()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val url = request.requestUrl ?: return MockResponse().setResponseCode(404)
                val path = url.encodedPath
                return when {
                    path == "/api/v1/search" -> {
                        val mode = url.queryParameter("mode").orEmpty()
                        val q = url.queryParameter("q").orEmpty()
                        searchRequests += "$mode:$q"
                        searchGate?.await(5, TimeUnit.SECONDS)
                        if (mode == "tvbox" && q == "分批") {
                            if (url.queryParameter("stream") != "1") return MockResponse().setResponseCode(400)
                            val batches = listOf("fast", "slow").map { id ->
                                """{"sections":[{"source":"tvbox","items":[{"source":"tvbox","id":"$id","title":"$id"}]}]}"""
                            } + """{"sections":[{"source":"tvbox","items":[],"localType3":["test"]}]}"""
                            return MockResponse().setHeader("Content-Type", "application/x-ndjson")
                                .setBody(batches.joinToString("\n", postfix = "\n"))
                        }
                        if (q == "分页") {
                            val page = searchRequests.count { it == "$mode:$q" }
                            val section = when (page) {
                                1 -> """{"source":"douyin","kind":"video","items":[{"source":"douyin","id":"one","title":"第一条"}],"nextCursor":"page2"}"""
                                2 -> """{"source":"douyin","errorCode":"need_companion","error":"抖音要求先完成验证"}"""
                                else -> """{"source":"douyin","kind":"video","items":[{"source":"douyin","id":"two","title":"第二条"}]}"""
                            }
                            if (page > 1 && url.queryParameter("cursor") != "page2") return MockResponse().setResponseCode(400)
                            return MockResponse().setBody("""{"sections":[$section]}""")
                        }
                        MockResponse().setResponseCode(200).setBody(
                            """{"sections":[{"source":"${if (mode == "all") "bili" else mode}","kind":"video","label":"视频","items":[{"source":"${if (mode == "all") "bili" else mode}","id":"sr-1","title":"搜索结果-$q","author":"作者甲","authorId":"sec-author-1"}]}]}""",
                        )
                    }
                    path == "/api/v1/search/suggest" -> {
                        val mode = url.queryParameter("mode").orEmpty()
                        val q = url.queryParameter("q").orEmpty()
                        suggestRequests += "$mode:$q"
                        MockResponse().setResponseCode(200).setBody("""{"hot":["猫咪","科技"],"recent":[],"suggestions":[]}""")
                    }
                    path == "/api/v1/modes/bili/channels" -> MockResponse().setResponseCode(200).setBody(
                        """{"channels":[{"id":"popular","title":"热门","kind":"grid"},{"id":"anime","title":"番剧","kind":"grid"}]}""",
                    )
                    path == "/api/v1/modes/bili/feed" -> MockResponse().setResponseCode(200).setBody(
                        """{"filters":[{"key":"sort","label":"排序","options":[{"value":"new","label":"最新发布"},{"value":"hot","label":"最多播放"}]}],"items":[{"source":"bili","id":"BV1xx","title":"B站视频一","author":"UP主","authorId":"10086","aspect":"16:9"},{"source":"bili","id":"BV2xx","title":"B站视频二","author":"小李","authorId":"10087","aspect":"16:9"}]}""",
                    )
                    path == "/api/v1/hub/history" && request.method == "GET" -> MockResponse().setResponseCode(200).setBody(
                        """{"items":[{"source":"douyin","id":"hist-1","title":"历史抖音视频","author":"姜姜","authorId":"sec-hist-1","progressSec":25,"durationSec":100},{"source":"bili","id":"BVhist","title":"电视观看记录","progressSec":15,"durationSec":120}]}""",
                    )
                    path == "/api/v1/hub/history" && request.method == "DELETE" -> {
                        deletedHistoryQueries += "${url.queryParameter("source")}:${url.queryParameter("id")}"
                        deleteGate?.await(10, TimeUnit.SECONDS)
                        MockResponse().setResponseCode(204)
                    }
                    path == "/api/v1/settings" -> MockResponse().setResponseCode(200).setBody(request.body.readUtf8().ifBlank { "{}" })
                    path == "/api/v1/auth/status" -> MockResponse().setResponseCode(200).setBody("""{"modes":{}}""")
                    path == "/api/v1/update" -> MockResponse().setResponseCode(200).setBody("""{"current":"0.3.0","latest":"0.3.0","newer":false}""")
                    path == "/api/v1/companion/status" -> MockResponse().setResponseCode(200).setBody("""{"paired":false,"online":false}""")
                    else -> MockResponse().setResponseCode(200).setBody("{}")
                }
            }
        }
        server.start()
    }

    @After
    fun tearDown() {
        searchGate?.countDown()
        deleteGate?.countDown()
        server.shutdown()
    }

    private fun createReadyVm(initialMode: Mode = Mode.BILI): AppViewModel {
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
        vm.selectMode(initialMode)
        return vm
    }

    private fun pumpFrames() {
        repeat(5) {
            composeRule.waitForIdle()
            ShadowLooper.idleMainLooper()
        }
    }

    @Test fun emptyGridOffersFocusedRetryAndLoadsTheMissingPage() {
        val vm = createReadyVm()
        composeRule.waitUntil(5_000) {
            ShadowLooper.idleMainLooper()
            vm.feeds["bili/popular"]?.load is Load.Ready
        }
        val tab = checkNotNull(vm.currentChannel())
        vm.feeds["bili/popular"] = FeedState(
            load = Load.Ready(FeedPage(items = emptyList(), hasMore = true, nextCursor = "next")),
            loadMoreError = "offline",
        )
        vm.intent(UiIntent.EnterContent)
        composeRule.setContent { CompositionLocalProvider(LocalIsTv provides true) { ChannelPane(vm, tab) } }
        pumpFrames()
        composeRule.onNodeWithText("重试").assertIsFocused().performClick()
        composeRule.waitUntil(5_000) {
            ShadowLooper.idleMainLooper()
            vm.feeds["bili/popular"]?.load?.valueOrNull?.items?.isNotEmpty() == true
        }
        composeRule.onNodeWithText("重试").assertDoesNotExist()
        composeRule.onNodeWithText("B站视频一").assertExists()
    }

    @Test fun diskTrimRestoresNestedFolderAndFocusedEntryAfterLazyReload() {
        val paths = CopyOnWriteArrayList<String>()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val url = checkNotNull(request.requestUrl)
                return when (url.encodedPath) {
                    "/api/v1/modes/tvbox/channels" -> MockResponse().setBody(
                        """{"channels":[{"id":"drive","title":"文件","kind":"disk"}]}""",
                    )
                    "/api/v1/tvbox/disk/list" -> {
                        val path = url.queryParameter("path").orEmpty()
                        paths += "${url.queryParameter("sourceId")}:$path"
                        MockResponse().setBody(if (path == "/") {
                            """{"entries":[{"name":"电影","path":"/films","isDir":true}]}"""
                        } else {
                            """{"entries":[{"name":"第一集","path":"/films/1","isVideo":true},{"name":"第二集","path":"/films/2","isVideo":true}]}"""
                        })
                    }
                    else -> MockResponse().setBody("{}")
                }
            }
        }
        val vm = createReadyVm(Mode.TVBOX)
        composeRule.waitUntil(5_000) { ShadowLooper.idleMainLooper(); vm.channelId == "drive" }
        vm.intent(UiIntent.EnterContent)
        vm.openDisk("nas", "网盘")
        composeRule.waitUntil(5_000) { ShadowLooper.idleMainLooper(); vm.disk?.entries is Load.Ready }
        vm.diskEnter(checkNotNull(vm.disk?.entries?.valueOrNull).single())
        composeRule.waitUntil(5_000) { ShadowLooper.idleMainLooper(); vm.disk?.entries is Load.Ready }
        composeRule.setContent { CompositionLocalProvider(LocalIsTv provides true) { DiskPane(vm) } }
        composeRule.onNodeWithText("第二集").performSemanticsAction(SemanticsActions.RequestFocus)
        composeRule.runOnIdle {
            assertEquals("/films/2", vm.disk?.restorePath)
            vm.onStop()
            @Suppress("DEPRECATION") // API 28 TV firmware still sends foreground memory pressure.
            vm.trimMemory(android.content.ComponentCallbacks2.TRIM_MEMORY_RUNNING_LOW)
            assertEquals("nas", vm.disk?.sourceId)
            assertEquals(listOf("/", "/films"), vm.disk?.path)
            assertTrue(vm.disk?.needsReload == true)
        }
        pumpFrames()
        assertEquals(listOf("nas:/", "nas:/films"), paths.toList())
        composeRule.runOnIdle { vm.onStart() }
        composeRule.waitUntil(5_000) { ShadowLooper.idleMainLooper(); vm.disk?.entries is Load.Ready }
        pumpFrames()
        assertEquals(listOf("nas:/", "nas:/films", "nas:/films"), paths.toList())
        composeRule.onNodeWithText("第二集").assertIsFocused()
        composeRule.runOnIdle { vm.onStop() }
    }

    @Test fun gridCardDescriptionBelongsToOneClickableNodeAndCoverSurvivesRecomposition() {
        val card = MediaCard(Mode.BILI, "42", title = "今日直播", isLive = true)
        var clicks = 0
        var resolutions = 0
        val resolver: (MediaCard) -> String = { resolutions++; "" }
        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides true, LocalCoverUrl provides resolver) {
                MediaCardView(card, dev.margbug.mydouyin.tv.core.Aspect.LANDSCAPE, { clicks++ })
            }
        }
        val match = hasContentDescription(mediaCardContentDescription(card))
        composeRule.onAllNodes(match).assertCountEquals(1)
        composeRule.onNode(match and hasClickAction()).performSemanticsAction(SemanticsActions.RequestFocus)
        composeRule.onNode(match).assertIsFocused().performClick()
        composeRule.runOnIdle {
            assertEquals(1, clicks)
            assertEquals(1, resolutions)
        }
    }

    private fun searchPane(locked: Boolean): AppViewModel {
        val vm = createReadyVm(Mode.BILI)
        if (locked) vm.openModeSearch() else {
            vm.openGlobalSearch()
            vm.intent(UiIntent.EnterContent)
        }
        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(960.dp, 540.dp)) { SearchPane(vm) }
            }
        }
        pumpFrames()
        return vm
    }

    @Test
    fun dpadOnlyCanSelectLetterAndContinueFromOriginalDigit() {
        val vm = searchPane(locked = true)
        fun press(label: String, key: Key) {
            composeRule.onNodeWithText(label).assertIsFocused().performKeyInput { pressKey(key) }
        }
        press("1", Key.DirectionRight)
        press("2", Key.DirectionCenter)
        press("A", Key.DirectionRight)
        press("B", Key.DirectionCenter)
        assertEquals("B", vm.search.text)
        press("2", Key.DirectionDown)
        press("5", Key.DirectionCenter)
        press("J", Key.DirectionCenter)
        assertEquals("BJ", vm.search.text)
        composeRule.onNodeWithText("5").assertIsFocused()
        assertTrue(searchRequests.isEmpty())
    }

    @Test
    fun remoteDigitOverCollapsedResultsCanCancelOrCommitOnce() {
        val vm = searchPane(locked = true)
        composeRule.runOnIdle { vm.submitSearch("三体") }
        composeRule.waitUntil(5_000) {
            ShadowLooper.idleMainLooper()
            vm.search.submission?.load is Load.Ready
        }
        composeRule.onNodeWithText("修改关键词").assertExists()
        composeRule.runOnIdle { assertTrue(vm.onDigit("7")) }
        composeRule.onNodeWithText("P").assertIsFocused()
        composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
        composeRule.onNodeWithText("修改关键词").assertExists()
        assertEquals("三体", vm.search.text)
        assertEquals("三体", vm.search.submission?.query)
        assertEquals(Page.SEARCH, vm.page)

        composeRule.runOnIdle { vm.onDigit("2") }
        composeRule.onNodeWithText("A").assertIsFocused().performKeyInput { pressKey(Key.DirectionRight) }
        composeRule.onNodeWithText("B").assertIsFocused().performKeyInput { pressKey(Key.DirectionCenter) }
        pumpFrames()
        assertEquals("三体B", vm.search.text)
        assertNull(vm.search.submission)
        assertNull(vm.search.picking)
        composeRule.onNodeWithText("2").assertIsFocused()
        assertEquals(listOf("bili:三体"), searchRequests.toList())
    }

    @Test
    fun tvBoxBatchesKeepEarlierItemsAndFinalDiagnostics() {
        val vm = createReadyVm(Mode.TVBOX)
        vm.openModeSearch()
        vm.submitSearch("分批")
        composeRule.waitUntil(5_000) {
            ShadowLooper.idleMainLooper()
            vm.search.submission?.load?.valueOrNull?.sections?.singleOrNull()?.localType3 == listOf("test")
        }
        val section = requireNotNull(vm.search.submission?.load?.valueOrNull).sections.single()
        assertEquals(listOf("fast", "slow"), section.items.map { it.id })
        assertEquals(listOf("tvbox:分批"), searchRequests.toList())
    }

    @Test
    fun tvProfileGlobalSearchIncludesEveryEnabledPlatform() {
        val vm = searchPane(locked = false)
        composeRule.runOnIdle {
            AppViewModel::class.java.declaredMethods.first { it.name == "setModes" }.apply {
                isAccessible = true
                invoke(vm, Mode.TV_PROFILE_MODES.map { dev.margbug.mydouyin.tv.core.ModeInfo(it) })
            }
            vm.submitSearch("电影", allSources = true)
        }
        composeRule.waitUntil(5_000) {
            ShadowLooper.idleMainLooper()
            vm.search.submission?.load?.valueOrNull?.sections?.size == Mode.TV_PROFILE_MODES.size
        }
        assertEquals(Mode.TV_PROFILE_MODES.map { "${it.id}:电影" }.sorted(), searchRequests.sorted())
    }

    @Test
    fun lateSearchResponseDoesNotCollapseGlobalPickerOrStealItsFocus() {
        val vm = searchPane(locked = false)
        searchGate = CountDownLatch(1)
        composeRule.runOnIdle { vm.submitSearch("电影", allSources = true) }
        composeRule.onNodeWithText("修改关键词").performClick()
        composeRule.runOnIdle { vm.onDigit("9") }
        composeRule.onNodeWithText("W").assertIsFocused().performKeyInput { pressKey(Key.DirectionRight) }
        searchGate!!.countDown()
        composeRule.waitUntil(5_000) {
            ShadowLooper.idleMainLooper()
            vm.search.submission?.load is Load.Ready
        }
        composeRule.onNodeWithText("X").assertIsFocused()
        composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
        composeRule.onNodeWithText("9").assertIsFocused()
        composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
        composeRule.onNodeWithText("修改关键词").assertExists()
        assertEquals(RemoteState.BrowseContent, vm.remote)
        assertEquals(Mode.TV_PROFILE_MODES.map { "${it.id}:电影" }.sorted(), searchRequests.sorted())
    }

    @Test
    fun directDigitAndSwitchingPickerRespectFocusAndOverlay() {
        val vm = searchPane(locked = true)
        composeRule.runOnIdle {
            vm.onDigit("0")
            vm.onDigit("1")
            vm.onDigit("7")
        }
        composeRule.onNodeWithText("P").assertIsFocused().performKeyInput { pressKey(Key.DirectionLeft) }
        composeRule.onNodeWithText("P").assertIsFocused()
        composeRule.runOnIdle { vm.onDigit("8") }
        composeRule.onNodeWithText("T").assertIsFocused().performKeyInput { pressKey(Key.DirectionCenter) }
        assertEquals("01T", vm.search.text)
        composeRule.runOnIdle {
            vm.onKey(KeyInput(RemoteKey.MENU, KeyPhase.DOWN))
            assertFalse(vm.onDigit("2"))
            assertFalse(vm.onDigit("foo"))
        }
        assertNull(vm.search.picking)
        assertEquals("01T", vm.search.text)
    }

    @Test
    fun modeSupportsSearchHonorsBuiltinAndPluginCapabilities() {
        assertTrue(modeSupportsSearch(Mode.YOUTUBE))
        assertTrue(modeSupportsSearch(Mode.HONGGUO))
        assertTrue(modeSupportsSearch(Mode.BILI))
        val searchablePlugin = Mode.of("custom_vod")
        assertTrue(
            modeSupportsSearch(
                searchablePlugin,
                ModeInfo(searchablePlugin, label = "自定义片源", capabilities = listOf("home", "search"), isPlugin = true),
            ),
        )
        val nonSearchPlugin = Mode.of("home_only")
        assertFalse(
            modeSupportsSearch(
                nonSearchPlugin,
                ModeInfo(nonSearchPlugin, label = "仅推荐", capabilities = listOf("home"), isPlugin = true),
            ),
        )
    }

    @Test
    fun rightPaneSingleModeSearchLocksToCurrentModeNeverCallsAllAndBackReturnsToBrowse() {
        val vm = createReadyVm(Mode.BILI)
        var exitCount = 0
        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(960.dp, 540.dp)) {
                    AppRoot(vm, onExit = { exitCount++ })
                }
            }
        }
        composeRule.waitUntil(timeoutMillis = 3_000) {
            ShadowLooper.idleMainLooper()
            vm.feeds[vm.feedKey(Mode.BILI, "popular")]?.load is Load.Ready
        }
        pumpFrames()

        // Right-side content header exposes dedicated single-mode search pill "搜索哔哩哔哩".
        composeRule.onNode(hasText("搜索哔哩哔哩", substring = true) and hasClickAction()).assertExists().performClick()
        pumpFrames()

        assertEquals(Page.SEARCH, vm.page)
        assertEquals(Mode.BILI, vm.search.lockedMode)
        assertEquals(RemoteState.BrowseContent, vm.remote)
        // Keypad receives focus immediately and "在所有来源中搜索" toggle is hidden in single-mode search.
        composeRule.onNode(hasText("1") and hasClickAction()).assertIsFocused()
        composeRule.onNodeWithText("仅当前平台").assertExists()
        composeRule.onNodeWithText("在所有来源中搜索").assertDoesNotExist()

        // Wait for immediate single-mode suggest call.
        composeRule.waitUntil(timeoutMillis = 3_000) {
            ShadowLooper.idleMainLooper()
            suggestRequests.any { it.startsWith("bili:") }
        }
        assertTrue("suggest must only query bili", suggestRequests.all { it.startsWith("bili:") })

        // Even if submitSearch(..., allSources = true) is invoked, locked single-mode search MUST stay on bili (never all).
        composeRule.runOnIdle { vm.submitSearch("猫咪", allSources = true) }
        composeRule.waitUntil(timeoutMillis = 3_000) {
            ShadowLooper.idleMainLooper()
            searchRequests.contains("bili:猫咪")
        }
        assertFalse("single-mode search must NEVER call mode=all", searchRequests.any { it.startsWith("all:") })
        assertEquals(Mode.BILI, vm.search.submission?.mode)

        // Pressing Back from single-mode search returns cleanly to the browse pane (not Rail, not exiting).
        composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
        pumpFrames()

        assertEquals(Page.FEED, vm.page)
        assertNull(vm.search.lockedMode)
        assertEquals(RemoteState.BrowseContent, vm.remote)
        assertEquals(0, exitCount)
        composeRule.onNodeWithText("B站视频一").assertExists()

        // Top-left Rail global search icon still opens unlocked search for cross-platform aggregation.
        composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
        pumpFrames()
        assertEquals(RemoteState.BrowseRail, vm.remote)
        composeRule.onNode(hasText("全局搜索") and hasClickAction()).performClick()
        pumpFrames()
        assertEquals(Page.SEARCH, vm.page)
        assertNull(vm.search.lockedMode)
        composeRule.runOnIdle { vm.submitSearch("测试", allSources = true) }
        composeRule.waitUntil(timeoutMillis = 3_000) {
            ShadowLooper.idleMainLooper()
            searchRequests.contains("bili:测试") && searchRequests.contains("youtube:测试")
        }
    }

    @Test
    fun menuOnLeftRailOpensContextualMenuTrapsFocusClosesOnBackAndReachesSettingsAndModePicker() {
        val vm = createReadyVm(Mode.BILI)
        var exitCount = 0
        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(960.dp, 540.dp)) {
                    AppRoot(vm, onExit = { exitCount++ })
                }
            }
        }
        composeRule.waitUntil(timeoutMillis = 3_000) {
            ShadowLooper.idleMainLooper()
            vm.feeds[vm.feedKey(Mode.BILI, "popular")]?.load is Load.Ready
        }
        pumpFrames()
        assertEquals(RemoteState.BrowseRail, vm.remote)

        // Pressing MENU on left rail opens ContextMenuModal wrapped in OverlayFrame.
        composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.MENU, KeyPhase.DOWN)) }
        pumpFrames()
        assertEquals(ModalKind.CONTEXT_MENU, (vm.remote as? RemoteState.Modal)?.kind)
        composeRule.onNode(hasText("刷新当前内容", substring = true) and hasClickAction()).assertIsFocused()
        // Both the right-pane search bar beneath and the context menu modal expose "搜索哔哩哔哩".
        composeRule.onAllNodes(hasText("搜索哔哩哔哩", substring = true) and hasClickAction()).assertCountEquals(2)
        composeRule.onNode(hasText("平台显隐管理") and hasClickAction()).assertExists()
        composeRule.onNode(hasText("切换平台（全部模式）") and hasClickAction()).assertExists()

        // D-pad presses must stay trapped inside OverlayFrame.
        for (dir in listOf(Key.DirectionLeft, Key.DirectionUp, Key.DirectionRight, Key.DirectionDown)) {
            repeat(5) {
                composeRule.onRoot().performKeyInput { pressKey(dir) }
                composeRule.waitForIdle()
            }
            assertEquals(ModalKind.CONTEXT_MENU, (vm.remote as? RemoteState.Modal)?.kind)
        }

        // System Back dismisses ContextMenuModal cleanly without exiting and restores BrowseRail.
        composeRule.runOnUiThread {
            composeRule.activity.onBackPressedDispatcher.onBackPressed()
        }
        pumpFrames()
        assertEquals(RemoteState.BrowseRail, vm.remote)
        assertFalse(composeRule.activity.isFinishing)
        assertEquals(0, exitCount)

        // Pressing MENU again and picking "平台显隐管理" opens Settings on the PLATFORMS tab.
        composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.MENU, KeyPhase.DOWN)) }
        pumpFrames()
        composeRule.onNode(hasText("平台显隐管理") and hasClickAction()).performClick()
        pumpFrames()
        assertEquals(Page.SETTINGS, vm.page)
        assertEquals(SettingsCategory.PLATFORMS, vm.settingsCategory)
        assertEquals(RemoteState.BrowseContent, vm.remote)

        // Return to Rail, open MENU, and reach ModePickerOverlay via "切换平台（全部模式）".
        composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
        pumpFrames()
        composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.MENU, KeyPhase.DOWN)) }
        pumpFrames()
        composeRule.onNode(hasText("切换平台（全部模式）") and hasClickAction()).performClick()
        pumpFrames()
        assertTrue("切换平台 must open ModePickerOverlay", vm.remote is RemoteState.ModePicker)
        composeRule.onNodeWithText("切换模式").assertExists()
    }

    @Test
    fun menuOnFocusedCardShowsCardActionsAndHistoryRemoveAndRestoresFocusOnBack() {
        val vm = createReadyVm(Mode.BILI)
        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(960.dp, 540.dp)) {
                    AppRoot(vm)
                }
            }
        }
        composeRule.waitUntil(timeoutMillis = 3_000) {
            ShadowLooper.idleMainLooper()
            vm.feeds[vm.feedKey(Mode.BILI, "popular")]?.load is Load.Ready
        }
        pumpFrames()

        // Focus a Bili card in the right-pane browse grid.
        val cards = vm.feeds[vm.feedKey(Mode.BILI, "popular")]!!.load.valueOrNull!!.items
        composeRule.runOnIdle {
            vm.intent(UiIntent.FocusedContent)
            vm.onCardFocused(cards[1], "${vm.feedKey(Mode.BILI, "popular")}/grid/${cards[1].id}/1", cards, vm.feedKey(Mode.BILI, "popular"))
        }
        pumpFrames()

        // Press MENU while focused on card -> opens card-specific ContextMenuModal.
        composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.MENU, KeyPhase.DOWN)) }
        pumpFrames()
        assertEquals(ModalKind.CONTEXT_MENU, (vm.remote as? RemoteState.Modal)?.kind)
        // Card title appears on both the card beneath and the ContextMenuModal header above.
        composeRule.onAllNodes(hasText("B站视频二")).assertCountEquals(2)
        composeRule.onNode(hasText("立即播放", substring = true) and hasClickAction()).assertIsFocused()
        composeRule.onNode(hasText("进入作者主页", substring = true) and hasClickAction()).assertExists()
        composeRule.onAllNodes(hasText("搜索哔哩哔哩", substring = true) and hasClickAction()).assertCountEquals(2)
        composeRule.onNode(hasText("刷新当前列表", substring = true) and hasClickAction()).assertExists()
        composeRule.onNode(hasText("切换平台") and hasClickAction()).assertExists()

        // Pressing MENU again dismisses ContextMenuModal cleanly back to BrowseContent.
        composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.MENU, KeyPhase.DOWN)) }
        pumpFrames()
        assertEquals(RemoteState.BrowseContent, vm.remote)
        assertFalse(composeRule.activity.isFinishing)

        // On History page, focused card context menu offers "从历史记录移除".
        composeRule.runOnIdle {
            vm.showPage(Page.HISTORY)
            vm.intent(UiIntent.EnterContent)
        }
        composeRule.waitUntil(timeoutMillis = 3_000) {
            ShadowLooper.idleMainLooper()
            vm.history is Load.Ready
        }
        pumpFrames()
        val histCard = vm.history.valueOrNull!!.first()
        composeRule.runOnIdle {
            vm.intent(UiIntent.FocusedContent)
            vm.onCardFocused(histCard, "history/${histCard.source.id}/${histCard.id}/0", vm.history.valueOrNull!!, null)
            vm.onKey(KeyInput(RemoteKey.MENU, KeyPhase.DOWN))
        }
        pumpFrames()
        composeRule.onNode(hasText("从历史记录移除") and hasClickAction()).assertExists().performClick()
        composeRule.waitUntil(timeoutMillis = 3_000) {
            ShadowLooper.idleMainLooper()
            "douyin:hist-1" in deletedHistoryQueries
        }
        assertEquals(RemoteState.BrowseContent, vm.remote)
    }

    @Test
    fun cachedHeadAndPendingUpdateKeepTheirOwnCursors() {
        val first = FeedPage(items = listOf(MediaCard(Mode.BILI, "first")), nextCursor = "old", hasMore = true)
        val fresh = first.copy(items = listOf(MediaCard(Mode.BILI, "fresh")), nextCursor = "new")
        val trimmed = FeedState().refreshed(first).copy(load = Load.Ready(first.copy(items = emptyList())))
        val entry = trimmed.entering(emptyMap(), 1)
        assertEquals(first, entry.load.valueOrNull)
        assertTrue(entry.refreshing)
        assertEquals(fresh, entry.refreshed(fresh).load.valueOrNull)
        val held = entry.copy(interacted = true).refreshed(fresh)
        assertEquals(first, held.load.valueOrNull)
        assertEquals(fresh, held.entering(emptyMap(), 2).load.valueOrNull)
        val filtered = held.entering(mapOf("sort" to "hot"), 3)
        assertEquals(Load.Loading, filtered.load)
        assertEquals(fresh, filtered.refreshed(first).entering(emptyMap(), 4).load.valueOrNull)
    }

    @Test
    fun activeChannelTapKeepsFilterButSwitchAndGlobalSearchResetTheirState() {
        val vm = createReadyVm(Mode.BILI)
        composeRule.waitUntil(5_000) {
            ShadowLooper.idleMainLooper()
            vm.feeds["bili/popular"]?.load is Load.Ready
        }
        composeRule.runOnIdle {
            val popular = vm.currentChannel()!!
            vm.setFilter("sort", "hot")
            val visit = vm.channelVisit
            vm.selectChannel(popular)
            assertTrue(vm.channelVisit != visit)
            assertEquals("hot", vm.feeds["bili/popular"]?.filter?.get("sort"))
            vm.stepChannel(1)
            vm.selectChannel(popular)
            assertTrue(vm.feeds["bili/popular"]!!.filter.isEmpty())
            vm.stepChannel(1)
            vm.openGlobalSearch()
            vm.setSearchText("星球")
            vm.selectMode(Mode.BILI)
            assertEquals("popular", vm.channelId)
            vm.openGlobalSearch()
            assertEquals("", vm.search.text)
            assertNull(vm.search.submission)
        }
    }

    @Test
    fun scopedSearchRestoresGridButGlobalNavigationDoesNotReuseItsOffset() {
        val vm = createReadyVm(Mode.BILI)
        composeRule.waitUntil(5_000) {
            ShadowLooper.idleMainLooper()
            vm.feeds["bili/popular"]?.load is Load.Ready
        }
        val rows = List(60) { MediaCard(Mode.BILI, "item-$it", title = "作品 $it") }
        vm.feeds["bili/popular"] = FeedState().refreshed(FeedPage(items = rows))
        vm.intent(UiIntent.EnterContent)
        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(960.dp, 540.dp)) { AppRoot(vm) }
            }
        }
        pumpFrames()
        val vertical = SemanticsProperties.VerticalScrollAxisRange
        val grid = composeRule.onNode(hasScrollToIndexAction() and SemanticsMatcher.keyIsDefined(vertical))
        fun offset() = grid.fetchSemanticsNode().config[vertical].value()
        grid.performScrollToIndex(30)
        pumpFrames()
        val before = offset()
        assertTrue(before > 0f)
        composeRule.runOnIdle { vm.openModeSearch() }
        pumpFrames()
        composeRule.runOnIdle { assertTrue(vm.exitModeSearch()) }
        pumpFrames()
        assertEquals(before, offset(), 0.01f)
        assertNull(vm.restoreFocusKey)
        assertFalse(vm.returningToFeed)
        composeRule.onNodeWithText(modeSearchButtonLabel(vm.modeInfo())).assertIsFocused()

        // From a card's context menu, return to that card when it is still visible.
        val cards = composeRule.onAllNodes(hasClickAction() and hasAnyAncestor(SemanticsMatcher.keyIsDefined(vertical)))
        cards[4].performSemanticsAction(SemanticsActions.RequestFocus)
        pumpFrames()
        val focusedOffset = offset()
        val focusKey = (vm.focusedTarget as FocusedTarget.Card).focusKey
        composeRule.runOnIdle { vm.openModeSearch() }
        pumpFrames()
        composeRule.runOnIdle { assertTrue(vm.exitModeSearch()) }
        pumpFrames()
        assertEquals(focusKey, (vm.focusedTarget as FocusedTarget.Card).focusKey)
        assertEquals(focusedOffset, offset(), 0.01f)

        composeRule.runOnIdle { vm.openGlobalSearch() }
        pumpFrames()
        composeRule.runOnIdle { vm.selectMode(Mode.BILI) }
        pumpFrames()
        assertEquals(0f, offset(), 0f)
    }

    @Test
    fun cachedGridStartsAtTopOnSwitchAndReselection() {
        val vm = createReadyVm(Mode.BILI)
        composeRule.waitUntil(5_000) {
            ShadowLooper.idleMainLooper()
            vm.feeds["bili/popular"]?.load is Load.Ready
        }
        val rows = List(60) { MediaCard(Mode.BILI, "row-$it", title = "视频 $it") }
        val head = FeedPage(items = rows, positionKey = "cached-grid")
        // Keep all requests pending so this measures the cached layout, before the server can fix it.
        val release = CountDownLatch(1)
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                release.await(10, TimeUnit.SECONDS)
                return MockResponse().setBody("{}")
            }
        }
        try {
            vm.feeds["bili/popular"] = FeedState().refreshed(head)
            vm.feeds["bili/anime"] = FeedState().refreshed(head)
            vm.intent(UiIntent.EnterContent)
            composeRule.setContent {
                CompositionLocalProvider(LocalIsTv provides true) {
                    Box(Modifier.size(960.dp, 540.dp)) { AppRoot(vm) }
                }
            }
            pumpFrames()
            val vertical = SemanticsProperties.VerticalScrollAxisRange
            val grid = composeRule.onNode(hasScrollToIndexAction() and SemanticsMatcher.keyIsDefined(vertical))
            fun offset() = grid.fetchSemanticsNode().config[vertical].value()
            for (channel in listOf("番剧", "热门", "热门")) {
                grid.performScrollToIndex(30)
                assertTrue(offset() > 0f)
                composeRule.onNodeWithText(channel).performSemanticsAction(SemanticsActions.OnClick)
                assertEquals(if (channel == "番剧") "anime" else "popular", vm.channelId)
                assertEquals(0f, offset(), 0f)
            }
        } finally {
            release.countDown()
        }
    }

    @Test
    fun switchingTopChannelsPreservesFocusForRemoteAndPointer() {
        val vm = createReadyVm(Mode.BILI)
        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(960.dp, 540.dp)) { AppRoot(vm) }
            }
        }
        composeRule.waitUntil(5_000) {
            ShadowLooper.idleMainLooper()
            vm.channelId == "popular"
        }
        pumpFrames()
        val popular = composeRule.onNodeWithText("热门")
        val anime = composeRule.onNodeWithText("番剧")
        popular.performSemanticsAction(SemanticsActions.RequestFocus).assertIsFocused()
            .performKeyInput { pressKey(Key.DirectionRight) }
        anime.assertIsFocused().performKeyInput { pressKey(Key.DirectionCenter) }
        composeRule.waitUntil(5_000) {
            ShadowLooper.idleMainLooper()
            vm.feeds[vm.feedKey(Mode.BILI, "anime")]?.load is Load.Ready
        }
        pumpFrames()
        assertEquals("anime", vm.channelId)
        anime.assertIsFocused()
        assertEquals(RemoteState.BrowseContent, vm.remote)
        popular.performTouchInput { click() }
        pumpFrames()
        assertEquals("popular", vm.channelId)
        popular.assertIsFocused()
        assertEquals(RemoteState.BrowseContent, vm.remote)
    }

    @Test
    fun applyingGridFilterKeepsFocusOnOptionThroughReload() {
        val vm = createReadyVm(Mode.BILI)
        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(960.dp, 540.dp)) { AppRoot(vm) }
            }
        }
        val key = vm.feedKey(Mode.BILI, "popular")
        composeRule.waitUntil(5_000) {
            ShadowLooper.idleMainLooper()
            vm.feeds[key]?.load is Load.Ready
        }
        pumpFrames()
        val option = composeRule.onNodeWithText("最多播放")
        option.performSemanticsAction(SemanticsActions.RequestFocus).assertIsFocused()
            .performKeyInput { pressKey(Key.DirectionCenter) }
        composeRule.waitUntil(5_000) {
            ShadowLooper.idleMainLooper()
            vm.feeds[key]?.filter?.get("sort") == "hot" && vm.feeds[key]?.load is Load.Ready
        }
        pumpFrames()
        option.assertIsFocused()
        assertEquals(RemoteState.BrowseContent, vm.remote)
    }

    private fun startHubDeletion(useRemote: Boolean = false): AppViewModel {
        deleteGate = CountDownLatch(1)
        val vm = createReadyVm(Mode.BILI)
        vm.showPage(Page.HUB)
        vm.intent(UiIntent.EnterContent)
        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(960.dp, 540.dp)) { AppRoot(vm) }
            }
        }
        composeRule.waitUntil(5_000) {
            ShadowLooper.idleMainLooper()
            vm.history is Load.Ready
        }
        pumpFrames()
        composeRule.onNodeWithText("继续播放", substring = true).assertIsFocused()
            .performKeyInput { pressKey(Key.DirectionDown) }
        pumpFrames()
        composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.MENU, KeyPhase.DOWN)) }
        val remove = composeRule.onNodeWithText("从历史记录移除")
        if (useRemote) {
            remove.performSemanticsAction(SemanticsActions.RequestFocus).assertIsFocused()
                .performKeyInput { pressKey(Key.DirectionCenter) }
        } else {
            remove.performTouchInput { click() }
        }
        pumpFrames()
        composeRule.waitUntil(5_000) { deletedHistoryQueries.isNotEmpty() }
        assertEquals(RemoteState.BrowseContent, vm.remote)
        assertEquals("BVhist", (vm.focusedTarget as? FocusedTarget.Card)?.card?.id)
        return vm
    }

    private fun finishHubDeletion(vm: AppViewModel) {
        deleteGate!!.countDown()
        composeRule.waitUntil(5_000) {
            ShadowLooper.idleMainLooper()
            vm.history.valueOrNull?.singleOrNull()?.source == Mode.of("douyin")
        }
        pumpFrames()
        assertEquals(listOf("bili:BVhist"), deletedHistoryQueries.toList())
        composeRule.onNodeWithText("同步 WebDAV 登录账号").assertExists()
        assertNull(vm.restoreFocusKey)
    }

    @Test
    fun removingLastTvHistoryAfterMovingToPlatformKeepsPlatformFocus() {
        val vm = startHubDeletion()
        val platform = composeRule.onNode(hasText(vm.modeInfo(Mode.BILI).label) and hasClickAction())
        platform.performSemanticsAction(SemanticsActions.RequestFocus).assertIsFocused()
        finishHubDeletion(vm)
        platform.assertIsFocused()
    }

    @Test
    fun removingLastTvHistoryFromHubFocusesFirstActionAndRightMovesOnce() {
        val vm = startHubDeletion(useRemote = true)
        finishHubDeletion(vm)
        composeRule.onNodeWithText("同步 WebDAV 登录账号").assertIsFocused()
            .performKeyInput { pressKey(Key.DirectionRight) }
        composeRule.onNodeWithText("添加 TVBox 影视源").assertIsFocused()
    }

    @Test
    fun menuInShortFeedAndLongPlayerShowsContextActionsDismissesOnBackAndReachesModePicker() {
        val vm = createReadyVm(Mode.BILI)
        // Start with danmaku disabled so DanmakuLayer's per-frame Canvas loop does not spin Robolectric waitForIdle().
        vm.updateSettings { it.copy(danmakuEnabled = false) }
        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(960.dp, 540.dp)) {
                    AppRoot(vm)
                }
            }
        }
        pumpFrames()

        // 1. ShortFeed player MENU opens ActionDock with like/collect/creator/danmaku/sleep/switch-mode.
        val shortSession = PlaySession(
            sessionId = "s-short-466",
            source = Mode.BILI,
            id = "BV1play1",
            title = "测试短视频",
            author = "姜姜",
            authorId = "10086",
            streamUrl = server.url("/video.mp4").toString(),
            isVertical = true,
            danmaku = DanmakuInfo(supported = true, mode = DanmakuMode.VOD),
            actions = PlayActions(canLike = true, liked = true, canCollect = true, canFollow = true),
        )
        composeRule.runOnIdle {
            vm.intent(UiIntent.PlayShort)
            vm.playback.applyOpenedState(shortSession, PlayRequest(Mode.BILI, "BV1play1"), startAtSec = 0)
            vm.onKey(KeyInput(RemoteKey.MENU, KeyPhase.DOWN))
        }
        pumpFrames()
        assertEquals(ShortPhase.ACTION_DOCK, (vm.remote as? RemoteState.ShortFeed)?.phase)
        composeRule.onNode(hasText("♥ 取消点赞") and hasClickAction()).assertExists()
        composeRule.onNode(hasText("★ 收藏") and hasClickAction()).assertExists()
        composeRule.onNode(hasText("👤 作者主页") and hasClickAction()).assertExists()
        composeRule.onNode(hasText("弹幕：关") and hasClickAction()).assertExists()
        composeRule.onNode(hasText("定时") and hasClickAction()).assertExists()
        composeRule.onNode(hasText("切换平台") and hasClickAction()).assertExists()

        // Pressing Back dismisses ActionDock without exiting player.
        composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
        pumpFrames()
        assertEquals(ShortPhase.FEED_PLAYING, (vm.remote as? RemoteState.ShortFeed)?.phase)

        // Pressing MENU and clicking "切换平台" opens ModePickerOverlay cleanly.
        composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.MENU, KeyPhase.DOWN)) }
        pumpFrames()
        composeRule.onNode(hasText("切换平台") and hasClickAction()).performClick()
        pumpFrames()
        assertTrue(vm.remote is RemoteState.ModePicker)
        composeRule.onNodeWithText("切换模式").assertExists()

        // 2. LongPlayer MENU opens BottomDrawer with danmaku/interact/sleep/switch-mode.
        val longSession = PlaySession(
            sessionId = "s-long-466",
            source = Mode.BILI,
            id = "BV1long",
            title = "测试长视频",
            author = "UP主",
            streamUrl = server.url("/long.mp4").toString(),
            episodes = listOf(Episode(0, "ep1", "第1集"), Episode(1, "ep2", "第2集")),
            danmaku = DanmakuInfo(supported = true, mode = DanmakuMode.VOD),
            actions = PlayActions(canLike = true, canCollect = true),
        )
        composeRule.runOnIdle {
            vm.intent(UiIntent.ModeChosen)
            vm.intent(UiIntent.PlayLong(live = false))
            vm.playback.applyOpenedState(longSession, PlayRequest(Mode.BILI, "BV1long"), startAtSec = 0)
            vm.onKey(KeyInput(RemoteKey.MENU, KeyPhase.DOWN))
        }
        pumpFrames()
        assertEquals(LongPhase.BottomDrawer, (vm.remote as? RemoteState.LongPlayer)?.phase)
        composeRule.onNode(hasText("弹幕") and hasClickAction()).assertExists()
        composeRule.onNode(hasText("互动") and hasClickAction()).assertExists()
        composeRule.onNode(hasText("定时") and hasClickAction()).assertExists()
        composeRule.onNode(hasText("切换平台") and hasClickAction()).assertExists()

        // Back dismisses BottomDrawer without leaving player.
        composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN)) }
        pumpFrames()
        assertEquals(LongPhase.Playing, (vm.remote as? RemoteState.LongPlayer)?.phase)

        // MENU -> 切换平台 reaches ModePickerOverlay from LongPlayer as well.
        composeRule.runOnIdle { vm.onKey(KeyInput(RemoteKey.MENU, KeyPhase.DOWN)) }
        pumpFrames()
        composeRule.onNode(hasText("切换平台") and hasClickAction()).performClick()
        pumpFrames()
        assertTrue(vm.remote is RemoteState.ModePicker)
    }
}
