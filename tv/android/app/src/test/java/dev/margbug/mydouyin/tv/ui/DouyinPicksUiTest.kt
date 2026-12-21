package dev.margbug.mydouyin.tv.ui

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.ChannelKind
import dev.margbug.mydouyin.tv.core.ChannelTab
import dev.margbug.mydouyin.tv.core.ChannelsResponse
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.FilterGroup
import dev.margbug.mydouyin.tv.core.FilterOption
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.TvSettings
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicReference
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
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowLooper

@OptIn(ExperimentalCoroutinesApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28], qualifiers = "w960dp-h540dp-land-xhdpi")
class DouyinPicksUiTest {

    @get:Rule
    val composeRule = createComposeRule()

    private lateinit var server: MockWebServer
    private val serverSettings = AtomicReference(TvSettings())
    private val feedRequests = CopyOnWriteArrayList<String>()
    private val createdVms = mutableListOf<AppViewModel>()

    @Before
    fun setUp() {
        serverSettings.set(TvSettings())
        feedRequests.clear()
        createdVms.clear()
        server = MockWebServer()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val url = request.requestUrl ?: return MockResponse().setResponseCode(404)
                return when (url.encodedPath) {
                    "/api/v1/settings" -> {
                        if (request.method == "PUT") {
                            val decoded = CoreJson.decodeFromString(TvSettings.serializer(), request.body.readUtf8())
                            serverSettings.set(decoded)
                        }
                        val body = CoreJson.encodeToString(TvSettings.serializer(), serverSettings.get())
                        MockResponse().setResponseCode(200).setBody(body)
                    }
                    "/api/v1/auth/status" -> MockResponse().setResponseCode(200).setBody("""{"modes":{}}""")
                    else -> MockResponse().setResponseCode(200).setBody("{}")
                }
            }
        }
        server.start()
    }

    @After
    fun tearDown() {
        createdVms.forEach { vm -> runCatching { vm.playback.close() } }
        createdVms.clear()
        server.shutdown()
    }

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
        AppViewModel::class.java.declaredMethods.first { it.name == "setCore" }.apply {
            isAccessible = true
            invoke(vm, CoreUi.Ready)
        }
        createdVms += vm
        return vm
    }

    @Test
    fun evictionPreservesFocusAndAdvancesPastThreeDuplicatePages() {
        val vm = createReadyVm()
        val key = vm.feedKey(Mode.BILI, "home")
        val items = List(CARD_LIMIT) { MediaCard(Mode.BILI, "v$it") }
        vm.feeds[key] = FeedState(Load.Ready(FeedPage(items = items, nextCursor = "1", hasMore = true)))
        vm.onCardFocused(items[3], "$key/grid/v3/3", items, key)
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val cursor = request.requestUrl?.queryParameter("cursor") ?: return MockResponse().setResponseCode(404)
                feedRequests += cursor
                val page = if (cursor.toInt() <= 3) {
                    FeedPage(items = items.take(3), nextCursor = (cursor.toInt() + 1).toString(), hasMore = true)
                } else {
                    FeedPage(items = List(20) { MediaCard(Mode.BILI, "extra$it") },
                        nextCursor = cursor, hasMore = true)
                }
                return MockResponse().setBody(CoreJson.encodeToString(FeedPage.serializer(), page))
            }
        }
        repeat(2) {
            vm.loadMore(Mode.BILI, "home")
            composeRule.waitUntil(timeoutMillis = 5_000) {
                ShadowLooper.idleMainLooper()
                vm.feeds[key]?.loadingMore == false
            }
        }
        assertEquals(listOf("1", "2", "3", "4"), feedRequests.toList())
        val page = checkNotNull(vm.feeds[key]?.load?.valueOrNull)
        assertFalse(page.hasMore)
        assertEquals(CARD_LIMIT, page.items.size)
        assertEquals("extra19", page.items.last().id)
        assertEquals(0, page.items.restoredIndex("$key/grid", "$key/grid/v3/3"))
        assertTrue((vm.focusedTarget as FocusedTarget.Card).list === page.items)
    }
}
