package dev.margbug.mydouyin.tv.ui

import android.content.Context
import androidx.lifecycle.viewModelScope
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.player.WatchNextLaunch
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowLooper

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28])
class StartupPlatformTest {
    private val app = RuntimeEnvironment.getApplication()
    private val prefs = app.getSharedPreferences("browsing", Context.MODE_PRIVATE)
    private val server = MockWebServer()
    private val paths = CopyOnWriteArrayList<String>()
    private val instances = mutableListOf<AppViewModel>()
    @Volatile private var settings = """{"defaultMode":"tvbox"}"""
    @Volatile private var failSave = false
    @Volatile private var catalogGate: CountDownLatch? = null
    @Volatile private var catalog = """{"modes":[{"id":"tvbox"},{"id":"bili"},{"id":"douyin"}]}"""

    @Before
    fun setUp() {
        if (app.applicationInfo.nativeLibraryDir == null) app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        prefs.edit().clear().apply()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val path = request.requestUrl!!.encodedPath
                paths.add(path)
                return when (path) {
                    "/api/v1/settings" -> {
                        if (request.method == "PUT") {
                            if (failSave) return MockResponse().setResponseCode(500)
                            settings = request.body.readUtf8()
                        }
                        MockResponse().setBody(settings)
                    }
                    "/api/v1/modes" -> {
                        catalogGate?.await(5, TimeUnit.SECONDS)
                        MockResponse().setBody(catalog)
                    }
                    "/api/v1/play" -> MockResponse().setResponseCode(404)
                    else -> MockResponse().setBody("""{"channels":[]}""")
                }
            }
        }
        server.start()
    }

    @After
    fun tearDown() {
        instances.forEach { it.viewModelScope.cancel() }
        server.shutdown()
        prefs.edit().clear().apply()
    }

    private fun await(condition: () -> Boolean) {
        val deadline = System.nanoTime() + 5_000_000_000L
        while (!condition() && System.nanoTime() < deadline) {
            ShadowLooper.idleMainLooper()
            Thread.sleep(10)
        }
        assertTrue("Requests: $paths", condition())
    }

    private fun coldStart(watchNext: WatchNextLaunch? = null, delayed: Boolean = false): AppViewModel {
        val vm = AppViewModel(app)
        instances.add(vm)
        await { vm.core != CoreUi.Starting }
        val client = CoreClient(CoreEndpoint(apiBaseUrl = server.url("/").toString(), token = "test"))
        AppViewModel::class.java.getDeclaredField("client").apply {
            isAccessible = true
            set(vm, client)
        }
        watchNext?.let(vm::openWatchNext)
        val job = vm.viewModelScope.launch { vm.initializeBrowsing(client) }
        if (delayed) {
            ShadowLooper.idleMainLooper(1, TimeUnit.SECONDS)
            assertEquals(CoreUi.Ready, vm.core)
            assertEquals(Page.HUB, vm.page)
            vm.showPage(Page.HISTORY)
            catalogGate!!.countDown()
        }
        await { job.isCompleted && vm.core == CoreUi.Ready }
        if (vm.page == Page.FEED) await { vm.channels is Load.Ready }
        return vm
    }

    @Test
    fun explicitPlatformSurvivesRestartAndHubRemainsSelectable() {
        val fresh = coldStart()
        assertEquals(Page.HUB, fresh.page)
        assertNull(fresh.startupPlatform)
        assertTrue(paths.none { it.endsWith("/channels") })
        fresh.cycleStartupPlatform()
        await { prefs.all["startOnHub"] == false }
        assertEquals(Page.HUB, fresh.page)
        prefs.edit().putString("lastMode", "tvbox").apply()
        val bili = coldStart()
        assertEquals(Page.FEED, bili.page)
        assertEquals(Mode.BILI, bili.mode)
        assertEquals(listOf("/api/v1/modes/bili/channels"), paths.filter { it.endsWith("/channels") })

        bili.cycleStartupPlatform()
        await { settings.contains("\"defaultMode\":\"tvbox\"") }
        val tv = coldStart()
        assertEquals(Page.FEED, tv.page)
        assertEquals(Mode.TVBOX, tv.mode)
        tv.cycleStartupPlatform()
        await { prefs.all["startOnHub"] == true }
        assertEquals(Page.HUB, coldStart().page)
        assertEquals(2, paths.count { it.endsWith("/channels") })
    }

    @Test
    fun legacyDefaultSkipsHiddenAndMissingModes() {
        settings = """{"defaultMode":"bili","hiddenModes":["bili"]}"""
        prefs.edit().putString("lastMode", "douyin").apply()
        assertEquals(Page.FEED, coldStart().page)
        assertEquals(listOf("/api/v1/modes/tvbox/channels"), paths.filter { it.endsWith("/channels") })
        catalog = """{"modes":[]}"""
        assertEquals(Page.HUB, coldStart().page)
        assertEquals(1, paths.count { it.endsWith("/channels") })
    }

    @Test
    fun failedSaveRestoresPreviousLandingPage() {
        failSave = true
        val vm = coldStart()
        vm.cycleStartupPlatform()
        await { vm.toast != null }
        assertNull(vm.startupPlatform)
        assertEquals(Page.HUB, coldStart().page)
    }

    @Test
    fun slowCatalogCannotReplaceUserNavigation() {
        settings = """{"defaultMode":"bili"}"""
        catalogGate = CountDownLatch(1)
        val vm = coldStart(delayed = true)
        assertEquals(Page.HISTORY, vm.page)
        assertEquals(Mode.BILI, vm.startupPlatform)
        assertTrue(paths.none { it.endsWith("/channels") })
    }

    @Test
    fun invalidSettingsDoNotOpenAnArbitraryFeed() {
        settings = "invalid"
        assertEquals(Page.HUB, coldStart().page)
        assertTrue(paths.none { it.endsWith("/channels") })
    }

    @Test
    fun pendingWatchNextBypassesPlatformLoad() {
        settings = """{"defaultMode":"bili"}"""
        val vm = coldStart(WatchNextLaunch(Mode.TVBOX, "episode"))
        await { "/api/v1/play" in paths }
        assertEquals(Page.HUB, vm.page)
        assertTrue(paths.none { it.endsWith("/channels") })
    }
}
