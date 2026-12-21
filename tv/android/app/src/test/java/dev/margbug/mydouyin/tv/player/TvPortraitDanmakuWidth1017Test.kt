package dev.margbug.mydouyin.tv.player

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.width
import androidx.media3.common.VideoSize
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.DanmakuInfo
import dev.margbug.mydouyin.tv.core.DanmakuMode
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.remote.UiIntent
import dev.margbug.mydouyin.tv.ui.AppViewModel
import dev.margbug.mydouyin.tv.ui.CoreUi
import dev.margbug.mydouyin.tv.ui.LocalIsTv
import dev.margbug.mydouyin.tv.ui.theme.TvDims
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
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

/**
 * #1017: a 9:16 video plays centred on a 1920×1080 TV with the sides left over, and its danmaku fly
 * across the whole screen, not just the narrow video.
 */
@OptIn(ExperimentalCoroutinesApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28], qualifiers = "w1920dp-h1080dp-land-mdpi")
class TvPortraitDanmakuWidth1017Test {

    @get:Rule
    val compose = createComposeRule()

    private lateinit var server: MockWebServer
    private var vm: AppViewModel? = null

    @Before
    fun setUp() {
        server = MockWebServer()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse = when (request.requestUrl?.encodedPath) {
                "/api/v1/settings" -> MockResponse().setResponseCode(200).setBody("""{"danmaku":true}""")
                else -> MockResponse().setResponseCode(200).setBody("{}")
            }
        }
        server.start()
    }

    @After
    fun tearDown() {
        vm?.let { runCatching { it.playback.close() } }
        vm = null
        server.shutdown()
    }

    private fun createReadyViewModel(): AppViewModel {
        val sleepScope = TestScope(StandardTestDispatcher())
        val app = RuntimeEnvironment.getApplication()
        if (app.applicationInfo.nativeLibraryDir == null) {
            app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        }
        val instance = AppViewModel(
            app = app,
            sleepScope = sleepScope,
            sleepClockMs = { sleepScope.testScheduler.currentTime },
        )
        val deadline = System.currentTimeMillis() + 5_000
        while (instance.core == CoreUi.Starting && System.currentTimeMillis() < deadline) {
            Thread.sleep(10)
            ShadowLooper.idleMainLooper()
        }
        val endpoint = CoreEndpoint(apiBaseUrl = server.url("/").toString(), token = "test-token")
        AppViewModel::class.java.getDeclaredField("client").apply {
            isAccessible = true
            set(instance, CoreClient(endpoint))
        }
        AppViewModel::class.java.declaredMethods.first { it.name == "setCore" }.apply {
            isAccessible = true
            invoke(instance, CoreUi.Ready)
        }
        vm = instance
        return instance
    }

    @Test
    fun portraitVideoDanmakuSpanTheWholeTvScreen() {
        val model = createReadyViewModel()
        val portrait = PlaySession(
            sessionId = "portrait-1017",
            source = Mode.BILI,
            id = "video-1017",
            streamUrl = "",
            isVertical = true,
            aspectRatio = 9f / 16f,
            danmaku = DanmakuInfo(supported = true, mode = DanmakuMode.VOD),
        )
        compose.runOnIdle {
            model.updateSettings { it.copy(danmakuEnabled = true) }
            model.intent(UiIntent.PlayShort)
            model.playback.applyOpenedState(portrait, PlayRequest(portrait.source, portrait.id))
            model.playback.onVideoSize(VideoSize(1080, 1920))
            model.playback.onFirstFrameRendered()
        }
        compose.mainClock.autoAdvance = false
        compose.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(1920.dp, 1080.dp)) {
                    (model.remote as? RemoteState.ShortFeed)?.let { ShortFeedScreen(model, it) }
                }
            }
        }
        compose.waitUntil(5_000) {
            compose.mainClock.advanceTimeByFrame()
            ShadowLooper.idleMainLooper()
            compose.onAllNodes(hasTestTag(DANMAKU_LAYER_TAG)).fetchSemanticsNodes().isNotEmpty()
        }
        assertEquals(
            1080f * 9f / 16f,
            shortStageLayout(1920.dp, 1080.dp, model.playback.videoAspect).stageSize.width.value,
            0.5f,
        )
        val bounds = compose.onNodeWithTag(DANMAKU_LAYER_TAG).getUnclippedBoundsInRoot()
        assertEquals(1920f, bounds.width.value, 0.5f)
        assertEquals(0f, bounds.left.value, 0.5f)
        assertEquals(TvDims.overscanV.value, bounds.top.value, 0.5f)
    }
}
