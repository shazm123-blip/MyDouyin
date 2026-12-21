package dev.margbug.mydouyin.tv.player

import android.os.Looper
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusManager
import androidx.compose.ui.platform.AccessibilityManager
import androidx.compose.ui.platform.LocalAccessibilityManager
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assert
import androidx.compose.ui.test.assertIsFocused
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performSemanticsAction
import androidx.compose.ui.unit.dp
import androidx.media3.common.AudioAttributes
import androidx.media3.common.DeviceInfo
import androidx.media3.common.MediaMetadata
import androidx.media3.common.PlaybackParameters
import androidx.media3.common.Player
import androidx.media3.common.Timeline
import androidx.media3.common.TrackSelectionParameters
import androidx.media3.common.Tracks
import androidx.media3.common.VideoSize
import androidx.media3.common.text.CueGroup
import androidx.media3.common.util.Size
import androidx.media3.exoplayer.ExoPlayer
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.Episode
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.KeyPhase
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.remote.UiIntent
import dev.margbug.mydouyin.tv.ui.AppRoot
import dev.margbug.mydouyin.tv.ui.AppViewModel
import dev.margbug.mydouyin.tv.ui.CoreUi
import dev.margbug.mydouyin.tv.ui.LocalIsTv
import dev.margbug.mydouyin.tv.ui.prefetchKey
import java.lang.reflect.Proxy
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
class HongguoAutoAdvanceChromeTest {

    @get:Rule
    val composeRule = createComposeRule()

    private lateinit var server: MockWebServer
    private val createdVms = mutableListOf<AppViewModel>()
    private var playResponder: (PlayRequest) -> PlaySession = { req -> hongguoSession(req.id, req.episodeIndex) }

    @Before
    fun setUp() {
        createdVms.clear()
        server = MockWebServer()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val path = request.requestUrl?.encodedPath.orEmpty()
                return when {
                    path == "/api/v1/auth/status" -> MockResponse().setResponseCode(200).setBody("""{"modes":{}}""")
                    path == "/api/v1/play" && request.method == "POST" -> {
                        val req = CoreJson.decodeFromString(PlayRequest.serializer(), request.body.readUtf8())
                        val session = playResponder(req)
                        MockResponse().setResponseCode(200).setBody(CoreJson.encodeToString(PlaySession.serializer(), session))
                    }
                    path == "/api/v1/detail" -> MockResponse().setResponseCode(200).setBody("""{"card":{"source":"hongguo","id":"hg-1"},"routes":[]}""")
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

    private class FakePlayerState(
        var positionMs: Long = 10_000L,
        var durationMs: Long = 120_000L,
        var playing: Boolean = true,
        var playWhenReady: Boolean = true,
        var playbackState: Int = Player.STATE_READY,
    ) {
        fun asExoPlayer(): ExoPlayer = Proxy.newProxyInstance(
            ExoPlayer::class.java.classLoader,
            arrayOf(ExoPlayer::class.java),
        ) { _, method, args ->
            when (method.name) {
                "getCurrentPosition", "getContentPosition", "getBufferedPosition" -> positionMs
                "getDuration", "getContentDuration" -> durationMs
                "isPlaying" -> playing
                "getPlayWhenReady" -> playWhenReady
                "setPlayWhenReady" -> {
                    playWhenReady = args?.firstOrNull() as? Boolean ?: playWhenReady
                    if (!playWhenReady) playing = false
                    Unit
                }
                "getPlaybackState" -> playbackState
                "getApplicationLooper" -> Looper.getMainLooper()
                "getAvailableCommands" -> Player.Commands.EMPTY
                "isCommandAvailable" -> false
                "getVideoSize" -> VideoSize.UNKNOWN
                "getCurrentTracks" -> Tracks.EMPTY
                "getCurrentCues" -> CueGroup.EMPTY_TIME_ZERO
                "getCurrentTimeline" -> Timeline.EMPTY
                "getPlaybackParameters" -> PlaybackParameters.DEFAULT
                "getTrackSelectionParameters" -> TrackSelectionParameters.DEFAULT
                "getMediaMetadata", "getPlaylistMetadata" -> MediaMetadata.EMPTY
                "getDeviceInfo" -> DeviceInfo.UNKNOWN
                "getAudioAttributes" -> AudioAttributes.DEFAULT
                "getSurfaceSize" -> Size.UNKNOWN
                "getVolume" -> 1f
                "equals" -> false
                "hashCode" -> System.identityHashCode(this)
                "toString" -> "FakeExoPlayer(pos=$positionMs, dur=$durationMs, playing=$playing)"
                else -> defaultReturn(method.returnType)
            }
        } as ExoPlayer

        private fun defaultReturn(type: Class<*>): Any? = when (type) {
            Boolean::class.javaPrimitiveType -> false
            Int::class.javaPrimitiveType -> 0
            Long::class.javaPrimitiveType -> 0L
            Float::class.javaPrimitiveType -> 0f
            Double::class.javaPrimitiveType -> 0.0
            Byte::class.javaPrimitiveType -> 0.toByte()
            Short::class.javaPrimitiveType -> 0.toShort()
            Char::class.javaPrimitiveType -> '\u0000'
            else -> null
        }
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

    private fun attachPlayer(pb: PlaybackController, player: ExoPlayer) {
        val setter = PlaybackController::class.java.declaredMethods.first { it.name == "setPlayer" }
        setter.isAccessible = true
        setter.invoke(pb, player)
    }

    private fun playerListener(pb: PlaybackController): Player.Listener {
        val field = PlaybackController::class.java.getDeclaredField("listener")
        field.isAccessible = true
        return field.get(pb) as Player.Listener
    }

    @Suppress("UNCHECKED_CAST")
    private fun prefetchedMap(vm: AppViewModel): MutableMap<String, PlaySession> {
        val field = AppViewModel::class.java.getDeclaredField("prefetched")
        field.isAccessible = true
        return field.get(vm) as MutableMap<String, PlaySession>
    }

    private val episodes = listOf(
        Episode(index = 0, id = "ep-1", title = "第1集"),
        Episode(index = 1, id = "ep-2", title = "第2集"),
        Episode(index = 2, id = "ep-3", title = "第3集"),
    )

    private fun hongguoSession(id: String = "hg-1", episodeIndex: Int = 0, nextCard: MediaCard? = null) = PlaySession(
        sessionId = "s-$id-ep-$episodeIndex",
        source = Mode.HONGGUO,
        id = id,
        title = "红果自动连播测试剧",
        subtitle = "第${episodeIndex + 1}集",
        author = "红果剧场",
        streamUrl = "http://127.0.0.1/$id-$episodeIndex.m3u8",
        isVertical = true,
        durationSec = 120,
        episodes = episodes,
        currentEpisodeIndex = episodeIndex,
        nextCard = nextCard,
    )

    private fun waitUntil(timeoutMs: Long = 5_000, predicate: () -> Boolean) {
        val deadline = System.currentTimeMillis() + timeoutMs
        while (!predicate() && System.currentTimeMillis() < deadline) {
            Thread.sleep(10)
            ShadowLooper.idleMainLooper()
            composeRule.waitForIdle()
        }
        assertTrue("timed out waiting for condition", predicate())
    }

    private data class TimeoutRequest(val millis: Long, val icons: Boolean, val text: Boolean, val controls: Boolean)

    private class Timeouts(val controls: Long = 12_000, val text: Long = 8_000) : AccessibilityManager {
        val requests = mutableSetOf<TimeoutRequest>()

        override fun calculateRecommendedTimeoutMillis(
            originalTimeoutMillis: Long,
            containsIcons: Boolean,
            containsText: Boolean,
            containsControls: Boolean,
        ): Long {
            requests += TimeoutRequest(originalTimeoutMillis, containsIcons, containsText, containsControls)
            return if (containsControls) controls else text
        }
    }

    private lateinit var focus: FocusManager

    private fun showPlayer(
        vm: AppViewModel,
        timeouts: AccessibilityManager?,
        session: PlaySession = hongguoSession(),
        fake: FakePlayerState = FakePlayerState(),
        short: Boolean = false,
    ) {
        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides true, LocalAccessibilityManager provides timeouts) {
                focus = LocalFocusManager.current
                Box(Modifier.size(960.dp, 540.dp)) { AppRoot(vm) }
            }
        }
        composeRule.runOnIdle {
            attachPlayer(vm.playback, fake.asExoPlayer())
            vm.intent(if (short) UiIntent.PlayShort else UiIntent.PlayLong(live = false))
            vm.playback.applyOpenedState(session, PlayRequest(session.source, session.id), startAtSec = 0)
            playerListener(vm.playback).onIsPlayingChanged(true)
            vm.playback.onFirstFrameRendered()
        }
        composeRule.waitForIdle()
    }

    private fun advance(ms: Long) {
        composeRule.mainClock.advanceTimeBy(ms)
        composeRule.waitForIdle()
    }

    @Test
    fun extendedTimeoutRestartsOnAccessibleSeekAndStillHidesWhenIdle() {
        val vm = createReadyVm()
        val timeouts = Timeouts()
        showPlayer(vm, timeouts)
        advance(5_000)
        composeRule.onNodeWithText("红果自动连播测试剧").assertExists()
        assertTrue(TimeoutRequest(4_000, icons = true, text = true, controls = true) in timeouts.requests)
        composeRule.onNodeWithContentDescription("播放进度")
            .performSemanticsAction(SemanticsActions.SetProgress) { it(0.5f) }
        advance(8_000)
        composeRule.onNodeWithText("红果自动连播测试剧").assertExists()
        advance(4_500)
        composeRule.onNodeWithText("红果自动连播测试剧").assertDoesNotExist()
    }

    @Test
    fun upKeepsQuickBarFocusedAndBackRestartsTheRecommendedTimeout() {
        val vm = createReadyVm()
        showPlayer(vm, Timeouts(controls = 6_000))
        fun press(key: RemoteKey) = composeRule.runOnIdle {
            vm.onKey(KeyInput(key, KeyPhase.DOWN))
            vm.onKey(KeyInput(key, KeyPhase.UP))
        }
        press(RemoteKey.UP)
        advance(8_000)
        composeRule.onNodeWithText("▶ 下一集").assertIsFocused()
        press(RemoteKey.BACK)
        advance(4_500)
        composeRule.onNodeWithText("▶ 下一集").assertDoesNotExist()
        composeRule.onNodeWithText("红果自动连播测试剧").assertExists()
        advance(2_000)
        composeRule.onNodeWithText("红果自动连播测试剧").assertDoesNotExist()
    }

    @Test
    fun missingAccessibilityManagerPreservesDefaultDurations() {
        val vm = createReadyVm()
        showPlayer(vm, timeouts = null)
        composeRule.runOnIdle { vm.showToast("默认提示") }
        advance(2_500)
        composeRule.onNodeWithText("默认提示").assertExists()
        advance(1_000)
        composeRule.onNodeWithText("默认提示").assertDoesNotExist()
        composeRule.onNodeWithText("红果自动连播测试剧").assertExists()
        advance(1_000)
        composeRule.onNodeWithText("红果自动连播测试剧").assertDoesNotExist()
    }

    @Test
    fun focusedShortVideoActionPausesTimeoutUntilFocusLeaves() {
        val vm = createReadyVm()
        val session = hongguoSession().copy(source = Mode.BILI, authorId = "author", author = "作者甲")
        showPlayer(vm, Timeouts(controls = 6_000), session, short = true)
        val author = composeRule.onNodeWithText("@作者甲")
        author.performSemanticsAction(SemanticsActions.RequestFocus)
        author.assertIsFocused()
        advance(8_000)
        author.assertIsFocused()
        composeRule.runOnIdle { focus.clearFocus(force = true) }
        advance(4_500)
        author.assertExists()
        advance(2_000)
        author.assertDoesNotExist()
        composeRule.onNodeWithContentDescription("播放进度")
            .performSemanticsAction(SemanticsActions.SetProgress) { it(0.5f) }
        composeRule.onNodeWithText("@作者甲").assertExists()
    }

    @Test
    fun textOnlyNoticesUseTheirOwnTimeoutAndReplacementGetsFullTime() {
        val vm = createReadyVm()
        val timeouts = Timeouts()
        showPlayer(vm, timeouts)
        composeRule.runOnIdle { vm.showToast("第一条提示") }
        advance(5_000)
        composeRule.onNodeWithText("第一条提示")
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.LiveRegion, LiveRegionMode.Polite))
        assertTrue(TimeoutRequest(3_000, icons = false, text = true, controls = false) in timeouts.requests)
        composeRule.runOnIdle { vm.showToast("第二条提示") }
        advance(4_500)
        composeRule.onNodeWithText("第二条提示").assertExists()
        advance(4_000)
        composeRule.onNodeWithText("第二条提示").assertDoesNotExist()
    }

    @Test
    fun indefiniteRecommendationDoesNotCarryChromeIntoAutoAdvance() {
        val vm = createReadyVm()
        val fake = FakePlayerState()
        val first = hongguoSession()
        val next = hongguoSession(episodeIndex = 1)
        showPlayer(vm, Timeouts(controls = Long.MAX_VALUE), first, fake)
        advance(15_000)
        composeRule.onNodeWithText(first.title).assertExists()
        composeRule.runOnIdle {
            val req = PlayRequest(Mode.HONGGUO, first.id, episodeIndex = 1, episodeId = "ep-2")
            prefetchedMap(vm)[prefetchKey(req)] = next
            fake.playing = false
            fake.playbackState = Player.STATE_ENDED
            playerListener(vm.playback).onPlaybackStateChanged(Player.STATE_ENDED)
        }
        advance(500)
        assertEquals(next.sessionId, vm.playback.session?.sessionId)
        composeRule.onNodeWithText(first.title).assertDoesNotExist()
        composeRule.runOnIdle { vm.showPlayerChrome() }
        composeRule.onNodeWithText(next.title).assertExists()
    }

    @Test
    fun chromePolicySuppressesAutoAdvanceBufferingAndSwitchingButPinsOnExplicitPause() {
        assertFalse(shouldRevealChromeForSession("s-hg-ep-1", "s-hg-ep-1"))
        assertTrue(shouldRevealChromeForSession("s-hg-ep-2", "s-hg-ep-1"))
        assertFalse(shouldRevealChromeForSession(null, null))

        // Auto-advancing / switching / buffering must never pin chrome or expand progress bar.
        assertFalse(
            shouldPinPlayerChrome(
                overlayPinned = false,
                isPlaying = false,
                buffering = false,
                switching = false,
                isAutoAdvancing = true,
                playWhenReady = true,
                ended = true,
            ),
        )
        assertFalse(
            shouldPinPlayerChrome(
                overlayPinned = false,
                isPlaying = false,
                buffering = true,
                switching = false,
                isAutoAdvancing = false,
                playWhenReady = true,
                ended = false,
            ),
        )
        assertFalse(
            shouldPinPlayerChrome(
                overlayPinned = false,
                isPlaying = false,
                buffering = false,
                switching = true,
                isAutoAdvancing = false,
                playWhenReady = true,
                ended = false,
            ),
        )

        // Explicit user pause and final-episode end pin chrome as expected.
        assertTrue(
            shouldPinPlayerChrome(
                overlayPinned = false,
                isPlaying = false,
                buffering = false,
                switching = false,
                isAutoAdvancing = false,
                playWhenReady = false,
                ended = false,
            ),
        )
        assertTrue(
            shouldPinPlayerChrome(
                overlayPinned = false,
                isPlaying = false,
                buffering = false,
                switching = false,
                isAutoAdvancing = false,
                playWhenReady = true,
                ended = true,
            ),
        )
    }

    @Test
    fun longPlayerHongguoAutoNextEpisodeDoesNotWakeProgressBarOrPauseBadge() {
        val vm = createReadyVm()
        val fakePlayer = FakePlayerState(positionMs = 10_000L, durationMs = 120_000L, playing = true, playWhenReady = true)
        val ep1 = hongguoSession(id = "hg-auto", episodeIndex = 0)
        val ep2 = hongguoSession(id = "hg-auto", episodeIndex = 1)
        val ep3 = hongguoSession(id = "hg-auto", episodeIndex = 2)
        playResponder = { req ->
            when (req.episodeIndex) {
                1 -> ep2
                2 -> ep3
                else -> ep1
            }
        }

        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(960.dp, 540.dp)) {
                    AppRoot(vm)
                }
            }
        }

        // Open Episode 1 in LongPlayer (Hongguo default from 推荐 / 追剧 / 详情页 / 首页).
        composeRule.runOnIdle {
            attachPlayer(vm.playback, fakePlayer.asExoPlayer())
            vm.intent(UiIntent.PlayLong(live = false))
            vm.playback.applyOpenedState(ep1, PlayRequest(Mode.HONGGUO, ep1.id, episodeIndex = 0, episodeId = "ep-1"), startAtSec = 0)
            playerListener(vm.playback).onIsPlayingChanged(true)
            vm.playback.onFirstFrameRendered()
        }
        composeRule.waitForIdle()

        // Initial open reveals chrome, then hides after 4 seconds of playback.
        composeRule.onNodeWithText("红果自动连播测试剧").assertExists()
        composeRule.mainClock.advanceTimeBy(4_500L)
        composeRule.waitForIdle()
        composeRule.onNodeWithText("红果自动连播测试剧").assertDoesNotExist()
        composeRule.onNodeWithText("00:10 / 02:00").assertDoesNotExist()

        // 1) Prefetched auto-next to Episode 2: STATE_ENDED -> auto-advance -> buffering -> playing.
        composeRule.runOnIdle {
            val ep2Req = PlayRequest(Mode.HONGGUO, ep1.id, episodeIndex = 1, episodeId = "ep-2")
            prefetchedMap(vm)[prefetchKey(ep2Req)] = ep2
            fakePlayer.playing = false
            fakePlayer.playbackState = Player.STATE_ENDED
            val listener = playerListener(vm.playback)
            listener.onPlaybackStateChanged(Player.STATE_ENDED)
            listener.onIsPlayingChanged(false)
            listener.onPlaybackStateChanged(Player.STATE_BUFFERING)
        }
        composeRule.waitForIdle()
        assertEquals(1, vm.playback.session?.currentEpisodeIndex)
        assertTrue("auto-advance should remain active while Ep 2 buffers", vm.isAutoAdvancing)
        composeRule.onNodeWithText("红果自动连播测试剧").assertDoesNotExist()
        composeRule.onNodeWithText("已暂停", substring = true).assertDoesNotExist()

        // Ep 2 finishes buffering and starts playing: chrome must still stay hidden.
        composeRule.runOnIdle {
            fakePlayer.playing = true
            fakePlayer.playbackState = Player.STATE_READY
            val listener = playerListener(vm.playback)
            listener.onPlaybackStateChanged(Player.STATE_READY)
            listener.onIsPlayingChanged(true)
            vm.playback.onFirstFrameRendered()
        }
        composeRule.waitForIdle()
        assertFalse("auto-advance flag clears once Ep 2 is playing", vm.isAutoAdvancing)
        composeRule.onNodeWithText("红果自动连播测试剧").assertDoesNotExist()
        composeRule.onNodeWithText("00:10 / 02:00").assertDoesNotExist()

        // 2) Un-prefetched auto-next to Episode 3 (resolves over HTTP): stays hidden throughout.
        composeRule.runOnIdle {
            prefetchedMap(vm).clear()
            fakePlayer.playing = false
            fakePlayer.playbackState = Player.STATE_ENDED
            val listener = playerListener(vm.playback)
            listener.onPlaybackStateChanged(Player.STATE_ENDED)
            listener.onIsPlayingChanged(false)
        }
        waitUntil { vm.playback.session?.currentEpisodeIndex == 2 }
        composeRule.onNodeWithText("红果自动连播测试剧").assertDoesNotExist()
        composeRule.onNodeWithText("已暂停", substring = true).assertDoesNotExist()

        composeRule.runOnIdle {
            fakePlayer.playing = true
            fakePlayer.playbackState = Player.STATE_READY
            val listener = playerListener(vm.playback)
            listener.onPlaybackStateChanged(Player.STATE_READY)
            listener.onIsPlayingChanged(true)
        }
        composeRule.waitForIdle()
        composeRule.onNodeWithText("红果自动连播测试剧").assertDoesNotExist()

        // 3) User remote input immediately wakes chrome, and explicit pause pins it with 已暂停.
        composeRule.runOnIdle {
            vm.onKey(KeyInput(RemoteKey.OK, KeyPhase.DOWN))
            vm.onKey(KeyInput(RemoteKey.OK, KeyPhase.UP))
            vm.playback.playWhenReady(false)
        }
        composeRule.waitForIdle()
        assertTrue(vm.remote is RemoteState.LongPlayer)
        composeRule.onNodeWithText("红果自动连播测试剧").assertExists()
        composeRule.onNodeWithText("已暂停", substring = true).assertExists()

        // 4) Resuming hides chrome again after 4s, while a manual episode switch still reveals chrome.
        composeRule.runOnIdle {
            fakePlayer.playing = true
            fakePlayer.playWhenReady = true
            vm.playback.playWhenReady(true)
            playerListener(vm.playback).onIsPlayingChanged(true)
        }
        composeRule.waitForIdle()
        composeRule.mainClock.advanceTimeBy(4_500L)
        composeRule.waitForIdle()
        composeRule.onNodeWithText("红果自动连播测试剧").assertDoesNotExist()

        composeRule.runOnIdle {
            val ep1Req = PlayRequest(Mode.HONGGUO, ep1.id, episodeIndex = 0, episodeId = "ep-1")
            prefetchedMap(vm)[prefetchKey(ep1Req)] = ep1
            vm.playEpisode(0, autoAdvance = false)
        }
        composeRule.waitForIdle()
        composeRule.onNodeWithText("红果自动连播测试剧").assertExists()
    }

    @Test
    fun longPlayerHongguoAutoNextSeasonKeepsProgressBarHidden() {
        val vm = createReadyVm()
        val fakePlayer = FakePlayerState(positionMs = 115_000L, durationMs = 120_000L, playing = true, playWhenReady = true)
        val season2Card = MediaCard(
            source = Mode.HONGGUO,
            id = "hg-season-2",
            title = "红果自动连播测试剧 第二季",
            badge = "第2季",
            isVertical = true,
            totalEpisodes = 3,
        )
        val season1End = hongguoSession(id = "hg-season-1", episodeIndex = 2, nextCard = season2Card)
        val season2Ep1 = hongguoSession(id = "hg-season-2", episodeIndex = 0).copy(title = "红果自动连播测试剧 第二季")
        playResponder = { req ->
            if (req.id == "hg-season-2") season2Ep1 else season1End
        }

        composeRule.setContent {
            CompositionLocalProvider(LocalIsTv provides true) {
                Box(Modifier.size(960.dp, 540.dp)) {
                    AppRoot(vm)
                }
            }
        }

        composeRule.runOnIdle {
            attachPlayer(vm.playback, fakePlayer.asExoPlayer())
            vm.intent(UiIntent.PlayLong(live = false))
            vm.playback.applyOpenedState(season1End, PlayRequest(Mode.HONGGUO, season1End.id, episodeIndex = 2, episodeId = "ep-3"), startAtSec = 115)
            playerListener(vm.playback).onIsPlayingChanged(true)
            vm.playback.onFirstFrameRendered()
        }
        composeRule.waitForIdle()
        composeRule.onNodeWithText("红果自动连播测试剧").assertExists()
        composeRule.mainClock.advanceTimeBy(4_500L)
        composeRule.waitForIdle()
        composeRule.onNodeWithText("红果自动连播测试剧").assertDoesNotExist()

        composeRule.runOnIdle {
            fakePlayer.playing = false
            fakePlayer.playbackState = Player.STATE_ENDED
            val listener = playerListener(vm.playback)
            listener.onPlaybackStateChanged(Player.STATE_ENDED)
            listener.onIsPlayingChanged(false)
        }
        waitUntil { vm.playback.session?.id == "hg-season-2" }
        composeRule.onNodeWithText("红果自动连播测试剧 第二季").assertDoesNotExist()
        composeRule.onNodeWithText("已暂停", substring = true).assertDoesNotExist()

        composeRule.runOnIdle {
            fakePlayer.playing = true
            fakePlayer.playbackState = Player.STATE_READY
            val listener = playerListener(vm.playback)
            listener.onPlaybackStateChanged(Player.STATE_READY)
            listener.onIsPlayingChanged(true)
        }
        composeRule.waitForIdle()
        assertFalse(vm.isAutoAdvancing)
        composeRule.onNodeWithText("红果自动连播测试剧 第二季").assertDoesNotExist()
    }
}
