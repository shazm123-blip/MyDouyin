package dev.margbug.mydouyin.tv.player

import android.content.ClipboardManager
import android.content.Context
import android.graphics.SurfaceTexture
import android.net.Uri
import android.os.Build
import android.os.SystemClock
import android.view.Surface
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assertIsFocused
import androidx.compose.ui.test.hasAnyDescendant
import androidx.compose.ui.test.hasScrollToNodeAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performKeyInput
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.pressKey
import androidx.media3.common.C
import androidx.media3.common.Format
import androidx.media3.common.MimeTypes
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.Timeline
import androidx.media3.common.VideoSize
import androidx.media3.common.util.Size
import androidx.media3.exoplayer.ExoPlaybackException
import androidx.media3.exoplayer.analytics.AnalyticsListener
import androidx.media3.exoplayer.analytics.PlayerId
import androidx.media3.exoplayer.audio.AudioOutputProvider
import androidx.media3.extractor.DefaultExtractorInput
import dev.margbug.mydouyin.tv.BuildConfig
import dev.margbug.mydouyin.tv.shouldKeepScreenOnForPlayer
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.CoreEvent
import dev.margbug.mydouyin.tv.core.DanmakuInfo
import dev.margbug.mydouyin.tv.core.DanmakuMode
import dev.margbug.mydouyin.tv.core.DiagnosticsSnapshot
import dev.margbug.mydouyin.tv.core.Episode
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.QualityOption
import dev.margbug.mydouyin.tv.core.SubtitleTrack
import dev.margbug.mydouyin.tv.core.TvSettings
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.ModalKind
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.remote.UiIntent
import dev.margbug.mydouyin.tv.ui.AppRoot
import dev.margbug.mydouyin.tv.ui.AppViewModel
import dev.margbug.mydouyin.tv.ui.CoreUi
import dev.margbug.mydouyin.tv.ui.LocalIsTv
import dev.margbug.mydouyin.tv.ui.Page
import dev.margbug.mydouyin.tv.ui.SleepTimerPreset
import dev.margbug.mydouyin.tv.ui.androidBugModeLabel
import dev.margbug.mydouyin.tv.ui.androidBugVersion
import dev.margbug.mydouyin.tv.ui.buildAndroidFeedbackIssueUrl
import dev.margbug.mydouyin.tv.ui.diagnosticsRemoteUrl
import dev.margbug.mydouyin.tv.ui.lowerResolutionQuality
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import okhttp3.Call
import okhttp3.EventListener
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import okhttp3.mockwebserver.SocketPolicy
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotSame
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowLooper
import org.robolectric.shadows.ShadowToast

@OptIn(ExperimentalTestApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28], qualifiers = "w960dp-h540dp-land-television-xhdpi")
class PlaybackStabilityAndDiagnosticsTest {
    @get:Rule val compose = createComposeRule()
    private val server = MockWebServer()
    private val plays = CopyOnWriteArrayList<String>()
    private val closed = CopyOnWriteArrayList<String>()
    private val requestedQualities = CopyOnWriteArrayList<String>()
    private val codecRequests = CopyOnWriteArrayList<PlayRequest>()
    private val uploadedDiagnostics = CopyOnWriteArrayList<DiagnosticsSnapshot>()
    private var mockRemoteWebUrl: String = ""
    @Volatile private var rejectPlay = false
    private val releaseB = CountDownLatch(1)
    private val receivedB = CountDownLatch(1)
    private lateinit var vm: AppViewModel

    @Before fun setUp() {
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val path = request.requestUrl!!.encodedPath
                if (request.method == "DELETE") {
                    closed += path.substringAfterLast('/')
                    return MockResponse().setBody("{}")
                }
                if (path == "/api/v1/health") {
                    return MockResponse().setBody("""{"ok":true,"remoteWebUrl":"$mockRemoteWebUrl"}""")
                }
                if (path == "/api/v1/diagnostics/snapshot" && request.method == "POST") {
                    uploadedDiagnostics += CoreJson.decodeFromString<DiagnosticsSnapshot>(request.body.readUtf8())
                    return MockResponse().setBody("""{"ok":true}""")
                }
                if (path != "/api/v1/play") return MockResponse().setResponseCode(404)
                val req = CoreJson.decodeFromString<PlayRequest>(request.body.readUtf8())
                plays += req.id
                requestedQualities += req.quality
                if (rejectPlay) return MockResponse().setResponseCode(503)
                if (req.id == "B") releaseB.await(5, TimeUnit.SECONDS)
                if (req.source == Mode.YOUTUBE && req.id.startsWith("2k-")) {
                    codecRequests += req
                    if (req.id == "2k-missing" && req.videoCodec.isNotEmpty()) return MockResponse().setResponseCode(503)
                    val active = req.quality.ifEmpty { "1440" }
                    val first = if (req.id == "2k-vp9") "vp9" else "av1"
                    val codec = if (active == "1080") "avc1" else req.videoCodec.ifEmpty { first }
                    val session = PlaySession(
                        "sid-${req.id}-$codec", req.source, req.id, streamUrl = server.url("/video").toString(),
                        videoCodec = codec,
                        alternateVideoCodec = when (codec) { "vp9" -> "av1"; "av1" -> "vp9"; else -> "" },
                        qualities = listOf("1440", "1080", "720").map { QualityOption(it, "${it}p", it == active) },
                    )
                    return MockResponse().setBody(CoreJson.encodeToString(session))
                }
                // Unnamed 智能 pick unless a definition is asked for.
                val smartLadder = req.source == Mode.HONGGUO && req.id.startsWith("dy-")
                val active = req.quality.ifEmpty { if (smartLadder) "智能" else "80" }
                val qualities = when {
                    req.source == Mode.BILI || req.source == Mode.YOUTUBE ->
                        listOf("80" to "高清 1080P", "64" to "高清 720P", "32" to "清晰 480P").map { (id, label) -> QualityOption(id, label, id == active) }
                    smartLadder -> listOf("智能", "1080P", "720P", "540P").map { QualityOption(it, it, it == active) }
                    else -> emptyList()
                }
                val sid = if (req.source == Mode.BILI || req.source == Mode.YOUTUBE || smartLadder) "sid-${req.id}-$active" else "sid-${req.id}"
                val session = PlaySession(sid, req.source, req.id, streamUrl = server.url("/video").toString(), qualities = qualities)
                return MockResponse().setBody(CoreJson.encodeToString(session))
            }
        }
        server.start()
        val http = CoreClient.defaultHttp().newBuilder().eventListener(object : EventListener() {
            override fun responseBodyEnd(call: Call, byteCount: Long) {
                if (call.request().url.encodedPath == "/api/v1/play" && plays.last() == "B") receivedB.countDown()
            }
        }).build()
        val app = RuntimeEnvironment.getApplication()
        if (app.applicationInfo.nativeLibraryDir == null) app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        vm = AppViewModel(app)
        waitFor { vm.core != CoreUi.Starting }
        AppViewModel::class.java.getDeclaredField("client").apply {
            isAccessible = true
            set(vm, CoreClient(CoreEndpoint(apiBaseUrl = server.url("/").toString()), http))
        }
        AppViewModel::class.java.getDeclaredMethod("setCore", CoreUi::class.java).apply {
            isAccessible = true
            invoke(vm, CoreUi.Ready)
        }
    }

    private fun waitFor(condition: () -> Boolean) = compose.waitUntil(5_000) {
        ShadowLooper.idleMainLooper()
        condition()
    }

    @After fun tearDown() {
        releaseB.countDown()
        if (::vm.isInitialized) vm.playback.close()
        server.shutdown()
    }

    private fun openAndStartPrefetch(cards: List<MediaCard>) {
        vm.openShortFeedCard(cards.first(), cards, null)
        waitFor { vm.playback.session?.id == "A" }
        assertEquals(listOf("A"), plays.toList())
        vm.playback.onFirstFrameRendered()
        vm.playback.samplePrefetch(true, 8_000, 20_000, 1f, SystemClock.uptimeMillis() + 3_000)
        waitFor { "B" in plays }
    }

    @Test fun downDuringPrefetchUsesOnePlayAndKeepsTheSessionOpen() {
        val cards = listOf("A", "B").map { MediaCard(Mode.HONGGUO, it) }
        openAndStartPrefetch(cards)
        vm.onKey(KeyInput(RemoteKey.DOWN))
        releaseB.countDown()
        waitFor { vm.playback.session?.id == "B" }
        assertEquals(listOf("A", "B"), plays.toList())
        assertTrue("sid-B" !in closed)
    }

    @Test fun skippingPrefetchWhileWaitingClosesOnlyTheSkippedSession() {
        val cards = listOf("A", "B", "C").map { MediaCard(Mode.HONGGUO, it) }
        openAndStartPrefetch(cards)
        repeat(2) { vm.onKey(KeyInput(RemoteKey.DOWN)) }
        waitFor { vm.playback.session?.id == "C" }
        releaseB.countDown()
        waitFor { "sid-A" in closed && "sid-B" in closed }
        assertEquals(listOf("A", "B", "C"), plays.toList())
        assertEquals(listOf("sid-A", "sid-B"), closed.sorted())
        assertEquals("C", vm.playback.session?.id)
    }

    @Test fun leavingFeedReleasesUnclaimedPrefetchWhenItArrives() {
        val cards = listOf("A", "B").map { MediaCard(Mode.HONGGUO, it) }
        openAndStartPrefetch(cards)
        vm.onKey(KeyInput(RemoteKey.BACK))
        releaseB.countDown()
        waitFor { "sid-A" in closed && "sid-B" in closed }
        assertNull(vm.playback.session)
    }

    @Test fun switchingWhenPlayResponseArrivesClosesTheSkippedSession() {
        vm.play(PlayRequest(Mode.HONGGUO, "B"), live = false)
        releaseB.countDown()
        // Hold the main thread until B's response arrives, then switch before its continuation runs.
        assertTrue(receivedB.await(5, TimeUnit.SECONDS))
        vm.play(PlayRequest(Mode.HONGGUO, "C"), live = false)
        waitFor { vm.playback.session?.id == "C" }
        waitFor { "sid-B" in closed }
        assertEquals(listOf("sid-B"), closed.toList())
    }

    @Test fun homeAfterResponseClosesLateSessionAndRestartsOnlyOnce() {
        vm.play(PlayRequest(Mode.HONGGUO, "B"), live = false, startAtSec = 31)
        releaseB.countDown()
        assertTrue(receivedB.await(5, TimeUnit.SECONDS))
        vm.onAppBackgrounded()
        waitFor { "sid-B" in closed }
        assertNull(vm.playback.player)
        assertNull(vm.playback.session)
        vm.onStart()
        vm.onStart()
        waitFor { vm.playback.player != null }
        assertEquals(listOf("B", "B"), plays.toList())
        assertEquals(31_000L, vm.playback.positionMs())
        assertTrue(checkNotNull(vm.playback.player).playWhenReady)
    }

    @Test fun homeDuringClaimedPrefetchClosesLateSessionAndRestoresTarget() {
        val cards = listOf("A", "B").map { MediaCard(Mode.HONGGUO, it) }
        openAndStartPrefetch(cards)
        vm.onKey(KeyInput(RemoteKey.DOWN))
        vm.onAppBackgrounded()
        releaseB.countDown()
        waitFor { "sid-A" in closed && "sid-B" in closed }
        assertNull(vm.playback.player)
        vm.onStart()
        waitFor { vm.playback.session?.id == "B" }
        assertEquals(listOf("A", "B", "B"), plays.toList())
    }

    @Test fun pausedVodStaysPausedAfterHomeButNewMediaStartsNormally() {
        vm.play(PlayRequest(Mode.HONGGUO, "A"), live = false, startAtSec = 31)
        waitFor { vm.playback.player != null }
        vm.playback.playWhenReady(false)
        vm.onAppBackgrounded()
        assertNull(vm.playback.player)
        vm.onStart()
        waitFor { vm.playback.player != null }
        assertFalse(checkNotNull(vm.playback.player).playWhenReady)
        assertEquals(31_000L, vm.playback.positionMs())
        vm.play(PlayRequest(Mode.HONGGUO, "C"), live = false)
        waitFor { vm.playback.session?.id == "C" }
        assertTrue(checkNotNull(vm.playback.player).playWhenReady)
    }

    @Test fun failedHomeReopenIsDarkAndOffersFocusedRetryAtSavedPosition() {
        vm.play(PlayRequest(Mode.HONGGUO, "A"), live = false, startAtSec = 31)
        val pb = vm.playback
        waitFor { pb.player != null }
        vm.onAppBackgrounded()
        fun assertSuspended() {
            assertNull(pb.player)
            assertFalse(pb.isPlaying)
            assertFalse(pb.playWhenReady)
            assertFalse(pb.buffering)
            assertFalse(shouldKeepScreenOnForPlayer(false, vm.remote, pb.isPlaying, pb.buffering))
            assertTrue(pb.resumePlaying)
            assertEquals(31_000L, pb.positionMs())
        }
        assertSuspended()
        rejectPlay = true
        vm.onStart()
        waitFor { vm.reopenError != null }
        assertSuspended()
        compose.setContent { CompositionLocalProvider(LocalIsTv provides true) { AppRoot(vm) } }
        compose.onNodeWithText("重试").assertIsFocused()
        rejectPlay = false
        compose.runOnIdle { assertTrue(vm.onKey(KeyInput(RemoteKey.OK))) }
        waitFor { pb.player != null }
        assertNull(vm.reopenError)
        assertEquals(31_000L, pb.positionMs())
        assertTrue(checkNotNull(pb.player).playWhenReady)
        assertEquals(listOf("A", "A", "A"), plays.toList())
    }

    @Test fun cacheScanStartsBeforePlayResponseAndDoesNotNeedTheFirstMediaSource() {
        MediaDiskCache.release()
        vm.play(PlayRequest(Mode.HONGGUO, "B"), live = false)
        waitFor { "B" in plays && MediaDiskCache.isInitialized }
        assertNull(vm.playback.player)
        releaseB.countDown()
        waitFor { vm.playback.player != null }
    }

    @Test fun playingPictureInPictureKeepsPlayerAndSession() {
        vm.play(PlayRequest(Mode.HONGGUO, "A"), live = false)
        waitFor { vm.playback.player != null }
        val player = checkNotNull(vm.playback.player)
        vm.onPictureInPictureChanged(true)
        vm.onAppBackgrounded()
        assertSame(player, vm.playback.player)
        vm.onStart()
        assertSame(player, vm.playback.player)
        assertEquals(listOf("A"), plays.toList())
        assertTrue(closed.isEmpty())
    }

    @Test fun leavingPictureInPictureAfterStopReleasesSession() {
        vm.play(PlayRequest(Mode.HONGGUO, "A"), live = false)
        waitFor { vm.playback.player != null }
        vm.onPictureInPictureChanged(true)
        vm.onAppBackgrounded()
        vm.onPictureInPictureChanged(false)
        assertNull(vm.playback.player)
        waitFor { "sid-A" in closed }
    }

    @Test fun sleepExpiryBlocksLifecycleRestartUntilExplicitContinue() {
        vm.play(PlayRequest(Mode.HONGGUO, "A"), live = false)
        waitFor { vm.playback.player != null }
        vm.sleepTimer.select(SleepTimerPreset.END_OF_EPISODE)
        assertTrue(vm.sleepTimer.onMediaEnded())
        vm.onAppBackgrounded()
        vm.onStart()
        assertNull(vm.playback.player)
        vm.dismissSleepExpired()
        waitFor { vm.playback.player != null }
        assertTrue(checkNotNull(vm.playback.player).playWhenReady)
        assertEquals(listOf("A", "A"), plays.toList())
    }

    @Test fun sleepExpiryWithPlayerMenuResumesOnlyOnContinue() {
        vm.play(PlayRequest(Mode.HONGGUO, "A"), live = false)
        waitFor { vm.playback.player != null }
        vm.intent(UiIntent.OpenModal(ModalKind.CONTEXT_MENU))
        vm.sleepTimer.select(SleepTimerPreset.END_OF_EPISODE)
        assertTrue(vm.sleepTimer.onMediaEnded())
        vm.onAppBackgrounded()
        vm.onStart()
        assertNull(vm.playback.player)
        vm.dismissSleepExpired()
        waitFor { vm.playback.player != null }
        assertTrue(checkNotNull(vm.playback.player).playWhenReady)
        assertEquals(listOf("A", "A"), plays.toList())
    }

    @Test fun sleepDuringDeferredFirstPlayWaitsForContinue() {
        vm.onAppBackgrounded()
        vm.play(PlayRequest(Mode.HONGGUO, "A"), live = false, startAtSec = 31)
        vm.sleepTimer.select(SleepTimerPreset.END_OF_EPISODE)
        assertTrue(vm.sleepTimer.onMediaEnded())
        vm.onStart()
        assertNull(vm.playback.player)
        vm.dismissSleepExpired()
        waitFor { vm.playback.player != null }
        assertEquals(31_000L, vm.playback.positionMs())
        assertEquals(listOf("A"), plays.toList())
    }

    @Test fun latePrefetchCannotReplaceNewTargetAfterRapidRestart() {
        val cards = listOf("A", "B").map { MediaCard(Mode.HONGGUO, it) }
        openAndStartPrefetch(cards)
        vm.onKey(KeyInput(RemoteKey.DOWN))
        vm.onAppBackgrounded()
        vm.play(PlayRequest(Mode.HONGGUO, "C"), live = false)
        vm.onStart()
        waitFor { vm.playback.session?.id == "C" }
        releaseB.countDown()
        waitFor { "sid-B" in closed }
        assertEquals("C", vm.playback.session?.id)
        assertEquals(listOf("A", "B", "C"), plays.toList())
        assertEquals(1, closed.count { it == "sid-B" })
    }

    @Test fun closingDeferredPlaybackPreventsReopen() {
        vm.onAppBackgrounded()
        vm.play(PlayRequest(Mode.HONGGUO, "A"), live = false)
        vm.onKey(KeyInput(RemoteKey.BACK))
        vm.onStart()
        vm.play(PlayRequest(Mode.HONGGUO, "C"), live = false)
        waitFor { vm.playback.session?.id == "C" }
        assertEquals(listOf("C"), plays.toList())
    }

    private val subscriptions = CopyOnWriteArrayList<String>()
    private val disconnects = CopyOnWriteArrayList<String>()

    private val settingWrites = CopyOnWriteArrayList<Boolean>()

    private fun serveLiveDanmaku(rejectSettings: Boolean = false, holdFirst: CountDownLatch? = null) {
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val path = request.requestUrl!!.encodedPath
                // Keep the live stream pending. A JSON response here triggers
                // Media3's decode-error recovery and tears down the subscription.
                if (path == "/video") return MockResponse().setSocketPolicy(SocketPolicy.NO_RESPONSE)
                if (path == "/api/v1/settings") {
                    val body = request.body.readUtf8()
                    settingWrites += CoreJson.decodeFromString<TvSettings>(body).danmakuEnabled
                    if (settingWrites.size == 1) holdFirst?.await(5, TimeUnit.SECONDS)
                    if (rejectSettings) return MockResponse().setResponseCode(500)
                    return MockResponse().setBody(body)
                }
                if (!path.startsWith("/ws/")) return MockResponse().setBody("{}")
                return MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                    override fun onOpen(webSocket: WebSocket, response: Response) {
                        subscriptions += path
                        if (path == "/ws/peer-close" && subscriptions.size == 1) {
                            webSocket.close(1000, "done")
                            return
                        }
                        webSocket.send("""{"items":[{"text":"$path"}]}""")
                    }
                    override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                        disconnects += path
                    }
                    override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                        disconnects += path
                    }
                })
            }
        }
    }

    private fun openRoom(id: String) {
        val session = PlaySession(
            "live-$id", Mode.BILI, id, isLive = true, streamUrl = server.url("/video").toString(),
            danmaku = DanmakuInfo(supported = true, mode = DanmakuMode.LIVE, wsEndpoint = "/ws/$id"),
        )
        vm.playback.open(session, PlayRequest(Mode.BILI, id))
    }

    @Test fun pauseGraceCancelsLiveTrafficAndPiPStopsSamplingWithoutPausingPlayer() {
        serveLiveDanmaku()
        vm.updateSettings { it.copy(danmakuEnabled = true) }
        openRoom("paused")
        waitFor { subscriptions.size == 1 }
        val pb = vm.playback
        pb.playWhenReady(false)
        assertFalse(pb.samplingAllowed)
        ShadowLooper.idleMainLooper(1, TimeUnit.SECONDS)
        pb.playWhenReady(true)
        ShadowLooper.idleMainLooper(3, TimeUnit.SECONDS)
        assertEquals(1, subscriptions.size)
        assertTrue(disconnects.isEmpty())
        pb.playWhenReady(false)
        ShadowLooper.idleMainLooper(4, TimeUnit.SECONDS)
        waitFor { disconnects.size == 1 }
        pb.playWhenReady(true)
        waitFor { subscriptions.size == 2 }
        val player = checkNotNull(pb.player)
        vm.onPictureInPictureChanged(true)
        vm.onStop()
        waitFor { disconnects.size == 2 }
        assertSame(player, pb.player)
        assertTrue(player.playWhenReady)
        assertFalse(pb.samplingAllowed)
        vm.onStart()
        waitFor { subscriptions.size == 3 }
        assertTrue(pb.samplingAllowed)
    }

    @Test fun sleepExpiryExternalPlayDismissesOverlayAndRestoresPlayback() {
        vm.play(PlayRequest(Mode.HONGGUO, "A"), live = false)
        waitFor { vm.playback.player != null }
        vm.sleepTimer.select(SleepTimerPreset.END_OF_EPISODE)
        assertTrue(vm.sleepTimer.onMediaEnded())
        assertTrue(vm.sleepTimer.isExpired)
        assertFalse(vm.playback.samplingAllowed)
        vm.playback.playFromMediaSession()
        assertFalse(vm.sleepTimer.isExpired)
        assertTrue(vm.playback.playWhenReady)
        assertTrue(vm.playback.samplingAllowed)
    }

    @Test fun remoteSearchUnwindsNestedPlayerModalsAndReleasesPlayback() {
        vm.openShortFeedCard(MediaCard(Mode.HONGGUO, "A"), listOf(MediaCard(Mode.HONGGUO, "A")), null)
        waitFor { vm.playback.player != null }
        vm.intent(UiIntent.OpenModal(ModalKind.SLEEP_TIMER))
        vm.intent(UiIntent.OpenModal(ModalKind.CONTEXT_MENU))
        AppViewModel::class.java.getDeclaredMethod("onEvent", CoreEvent::class.java).apply {
            isAccessible = true
            invoke(vm, CoreEvent.RemoteSearch("测试", "all"))
        }
        assertEquals(Page.SEARCH, vm.page)
        assertTrue(vm.remote is RemoteState.Browse)
        assertNull(vm.playback.player)
        assertNull(vm.playback.session)
    }

    @Test fun sameSubtitleIdAcrossEpisodesNeverPublishesLateCuesOrSurvivesSuspend() {
        val pb = vm.playback
        val pending = CountDownLatch(1)
        val release = CountDownLatch(1)
        val finished = CountDownLatch(1)
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val path = request.requestUrl!!.encodedPath
                if (path == "/old") {
                    pending.countDown()
                    release.await(5, TimeUnit.SECONDS)
                    finished.countDown()
                }
                return MockResponse().setBody("WEBVTT\n\n00:00.000 --> 00:03.000\n$path\n")
            }
        }
        fun select(id: String, url: String) {
            val track = SubtitleTrack("zh", url = url)
            val session = PlaySession(id, Mode.BILI, "same", streamUrl = "", subtitles = listOf(track))
            pb.applyOpenedState(session, PlayRequest(Mode.BILI, "same"))
            pb.selectSubtitle(track)
        }
        try {
            select("first", "/old")
            waitFor { pending.count == 0L }
            pb.prepareEpisodeSwitch()
            assertNull(pb.subtitleId)
            select("second", "/new")
            waitFor { pb.cues?.linesAt(500, true) == listOf("/new") }
            release.countDown()
            waitFor { finished.count == 0L && vm.client!!.http.dispatcher.runningCallsCount() == 0 }
            assertEquals(listOf("/new"), pb.cues?.linesAt(500, true))
            pb.suspend()
            assertNull(pb.cues)
            pb.close()
            assertNull(pb.subtitleId)
        } finally {
            release.countDown()
        }
    }

    @Test fun peerCloseCompletesHandshakeAndAllowsOneFreshSubscription() {
        serveLiveDanmaku()
        vm.updateSettings { it.copy(danmakuEnabled = true) }
        openRoom("peer-close")
        waitFor { disconnects.size == 1 }
        waitFor {
            vm.playback.syncLiveDanmaku()
            vm.playback.danmaku.tick(SystemClock.uptimeMillis()).any { it.text == "/ws/peer-close" }
        }
        assertEquals(2, subscriptions.size)
    }

    @Test fun togglingLiveDanmakuOpensOnceAndStopsReceivingImmediately() {
        serveLiveDanmaku()
        openRoom("one")
        assertTrue(subscriptions.isEmpty())
        repeat(20) { index ->
            vm.updateSettings { it.copy(danmakuEnabled = true) }
            repeat(3) { vm.playback.syncLiveDanmaku() }
            waitFor { vm.playback.danmaku.tick(SystemClock.uptimeMillis()).any { it.text == "/ws/one" } }
            assertEquals(index + 1, subscriptions.size)
            vm.updateSettings { it.copy(danmakuEnabled = false) }
            assertTrue(vm.playback.danmaku.tick(SystemClock.uptimeMillis()).isEmpty())
            waitFor { disconnects.size == index + 1 }
        }
        vm.updateSettings { it.copy(danmakuEnabled = true) }
        waitFor { subscriptions.size == 21 }
        vm.onAppBackgrounded()
        waitFor { disconnects.size == 21 }
        assertTrue(vm.playback.danmaku.tick(SystemClock.uptimeMillis()).isEmpty())
    }

    @Test fun channelSwitchAndSleepRetireLiveSubscriptions() {
        serveLiveDanmaku()
        vm.updateSettings { it.copy(danmakuEnabled = true) }
        openRoom("one")
        waitFor { subscriptions.size == 1 }
        openRoom("two")
        waitFor { disconnects.contains("/ws/one") && subscriptions.size == 2 }
        waitFor { vm.playback.danmaku.tick(SystemClock.uptimeMillis()).map { it.text } == listOf("/ws/two") }
        vm.playback.pauseForSleep()
        waitFor { disconnects.contains("/ws/two") }
        assertTrue(vm.playback.danmaku.tick(SystemClock.uptimeMillis()).isEmpty())
        vm.playback.resumeFromSleep()
        waitFor { subscriptions.size == 3 }
        assertEquals(listOf("/ws/one", "/ws/two", "/ws/two"), subscriptions.toList())
        vm.playback.close()
        waitFor { disconnects.size == 3 }
    }

    @Test fun lateEnableReplyCannotReopenDisabledDanmaku() {
        val release = CountDownLatch(1)
        serveLiveDanmaku(holdFirst = release)
        openRoom("rapid")
        try {
            vm.updateSettings { it.copy(danmakuEnabled = true) }
            waitFor { subscriptions.size == 1 && settingWrites.size == 1 }
            vm.updateSettings { it.copy(danmakuEnabled = false) }
            waitFor { disconnects.size == 1 }
        } finally {
            release.countDown()
        }
        waitFor { settingWrites.size == 2 }
        assertEquals(listOf(true, false), settingWrites.toList())
        assertFalse(vm.settings.danmakuEnabled)
        assertEquals(listOf("/ws/rapid"), subscriptions.toList())
        assertTrue(vm.playback.danmaku.tick(SystemClock.uptimeMillis()).isEmpty())
    }

    @Test fun rejectedDanmakuSettingRollsBackLiveSubscription() {
        serveLiveDanmaku(rejectSettings = true)
        openRoom("rollback")
        vm.updateSettings { it.copy(danmakuEnabled = true) }
        assertTrue(vm.settings.danmakuEnabled)
        waitFor { !vm.settings.danmakuEnabled }
        assertTrue(vm.playback.danmaku.tick(SystemClock.uptimeMillis()).isEmpty())
        assertTrue(vm.playback.player != null)
    }

    private fun openVod() {
        val session = PlaySession(
            "private-session", Mode.HONGGUO, "item-42", streamUrl = server.url("/video").toString(),
            streamType = "mp4", qualities = listOf(QualityOption("hd", "1080P", active = true)),
            episodes = listOf(Episode(0), Episode(1)),
        )
        vm.playback.open(session, PlayRequest(session.source, session.id), startAtSec = 31)
    }

    @Test fun progressiveInputsHaveIndependentSniffersAndDistinguishMp4Fragments() {
        val video = tvExtractors.createExtractors()
        val audio = tvExtractors.createExtractors(Uri.parse("https://example.test/audio"), emptyMap())
        val expected = listOf("FragmentedMp4Extractor", "Mp4Extractor", "TsExtractor",
            "MatroskaExtractor", "FlvExtractor", "Mp3Extractor", "AdtsExtractor")
        assertEquals(expected, video.map { it.javaClass.simpleName })
        assertEquals(expected, audio.map { it.javaClass.simpleName })
        video.indices.forEach { assertNotSame(video[it], audio[it]) }
        fun sniff(box: String): String {
            val bytes = okio.Buffer().writeInt(16).writeUtf8("ftypisom").writeInt(0)
                .writeInt(8).writeUtf8(box).readByteArray()
            val input = DefaultExtractorInput(bytes.inputStream()::read, 0L, bytes.size.toLong())
            return video.first {
                input.resetPeekPosition()
                it.sniff(input)
            }.javaClass.simpleName
        }
        assertEquals("Mp4Extractor", sniff("mdat"))
        assertEquals("FragmentedMp4Extractor", sniff("moof"))
    }

    @Test fun dashHandlesAudioVideoAndPlayerLeavesTextAndPicturesToCompose() {
        fun chunk(mime: String) = tvDashExtractors.createProgressiveMediaExtractor(
            MimeTypes.getTrackType(mime), Format.Builder().setContainerMimeType(mime).build(),
            true, emptyList(), null, PlayerId.UNSET,
        )
        for (mime in listOf("video/mp4", "audio/mp4", "video/webm", "audio/webm")) {
            checkNotNull(chunk(mime)).release()
        }
        assertNull(chunk("text/vtt"))
        assertNull(chunk("image/jpeg"))
        openVod()
        val player = checkNotNull(vm.playback.player)
        val tracks = (0 until player.rendererCount).map(player::getRendererType)
        assertTrue(tracks.containsAll(listOf(C.TRACK_TYPE_VIDEO, C.TRACK_TYPE_AUDIO)))
        assertFalse(C.TRACK_TYPE_TEXT in tracks || C.TRACK_TYPE_IMAGE in tracks)
    }

    @Test fun disabledEarcSpeedAndTrackFailureRejectCompressedFormatsAndOffload() {
        val soundbar = AudioCapabilitiesSnapshot(setOf(C.ENCODING_E_AC3), maxChannelCount = 8)
        val encoded = Format.Builder().setSampleMimeType(MimeTypes.AUDIO_E_AC3)
            .setChannelCount(6).setSampleRate(48_000).build()
        val raw = Format.Builder().setSampleMimeType(MimeTypes.AUDIO_RAW)
            .setChannelCount(2).setSampleRate(48_000).setPcmEncoding(C.ENCODING_PCM_16BIT).build()
        fun config(format: Format) = AudioOutputProvider.FormatConfig.Builder(format).setEnableOffload(true).build()
        for ((enabled, speed, fallback) in listOf(Triple(false, 1f, false), Triple(true, 1.5f, false), Triple(true, 1f, true))) {
            val passthrough = PassthroughPolicy.allowPassthrough(enabled, speed, fallback)
            val provider = PassthroughPolicy.outputProvider(RuntimeEnvironment.getApplication(), passthrough)
            try {
                assertFalse(passthrough)
                val support = provider.getFormatSupport(config(encoded))
                assertEquals(AudioOutputProvider.FORMAT_UNSUPPORTED, support.supportLevel)
                assertFalse(support.isFormatSupportedForOffload)
                assertFalse(provider.getFormatSupport(config(raw)).isFormatSupportedForOffload)
                assertFalse(provider.getOutputConfig(config(raw)).isOffload)
                val badge = PassthroughPolicy.evaluateAudio(enabled, speed, encoded.sampleMimeType, 6, soundbar, true, fallback)
                assertTrue(badge.label.startsWith("PCM"))
                assertFalse(badge.bypassLoudnessProcessor)
            } finally {
                provider.release()
            }
        }
    }

    @Test fun audioTrackErrorRebuildsPcmOnceAndNextEpisodeRestoresPassthroughSink() {
        vm.updateCinemaPrefs { it.copy(earcPassthrough = true) }
        openVod()
        val pb = vm.playback
        val initial = checkNotNull(pb.player)
        val first = checkNotNull(pb.session)
        pb.handlePlayerError(PlaybackException("track", null, PlaybackException.ERROR_CODE_AUDIO_TRACK_WRITE_FAILED))
        waitFor { pb.player != null && pb.player !== initial }
        val pcm = checkNotNull(pb.player)
        assertTrue(pb.audioBadge.detail.contains("本集"))
        assertEquals(AudioBadgeTone.PCM, pb.audioBadge.tone)
        assertEquals(31_000L, pb.positionMs())
        pb.open(first.copy(sessionId = "same-episode"), PlayRequest(first.source, first.id))
        assertSame(pcm, pb.player)
        pb.prepareEpisodeSwitch()
        pb.open(first.copy(sessionId = "episode-2", currentEpisodeIndex = 1), PlayRequest(first.source, first.id))
        assertNotSame(pcm, pb.player)
        assertFalse(pb.audioBadge.detail.contains("本集"))
        val normal = checkNotNull(pb.player)
        pb.setPlaybackSpeed(1.5f)
        waitFor { pb.player != null && pb.player !== normal }
        val spedUp = checkNotNull(pb.player)
        assertEquals(1.5f, spedUp.playbackParameters.speed, 0.01f)
        vm.updateCinemaPrefs { it.copy(earcPassthrough = false) }
        pb.setPlaybackSpeed(1f)
        ShadowLooper.idleMainLooper()
        assertSame(spedUp, pb.player)
    }

    @Test fun heldBoostCanUpdateAlreadyDecodedAacInPlaceButCannotReuseADolbySink() {
        val provider = PassthroughPolicy.outputProvider(RuntimeEnvironment.getApplication(), true)
        try {
            val aac = Format.Builder().setSampleMimeType(MimeTypes.AUDIO_AAC).setSampleRate(48_000).setChannelCount(2).build()
            val support = provider.getFormatSupport(AudioOutputProvider.FormatConfig.Builder(aac).build())
            assertEquals(AudioOutputProvider.FORMAT_UNSUPPORTED, support.supportLevel)
            provider.updateForDecodedTrack(MimeTypes.AUDIO_AAC, false)
            assertFalse(provider.passthroughAllowed)
            provider.updateForDecodedTrack(MimeTypes.AUDIO_AAC, true)
            assertTrue(provider.passthroughAllowed)
            provider.updateForDecodedTrack(MimeTypes.AUDIO_E_AC3, false)
            assertTrue("A direct track needs a new sink", provider.passthroughAllowed)
        } finally {
            provider.release()
        }
    }

    @Test fun liveAudioTrackFailureRebuildsLocallyBeforeNetworkRecovery() {
        vm.updateCinemaPrefs { it.copy(earcPassthrough = true) }
        val pb = vm.playback
        val live = PlaySession("live", Mode.BILI, "room", isLive = true, streamUrl = server.url("/live").toString())
        pb.open(live, PlayRequest(live.source, live.id))
        val first = checkNotNull(pb.player)
        pb.handlePlayerError(PlaybackException("track", null, PlaybackException.ERROR_CODE_AUDIO_TRACK_OFFLOAD_INIT_FAILED))
        waitFor { pb.player != null && pb.player !== first }
        assertEquals(AudioBadgeTone.PCM, pb.audioBadge.tone)
        assertTrue(pb.audioBadge.detail.contains("本集"))
        assertTrue(plays.isEmpty())
    }

    @Test fun episodeSwitchStopsTheSourceAndKeepsTheMediaItem() {
        openVod()
        val p = checkNotNull(vm.playback.player)
        val item = p.currentMediaItem
        assertEquals(Player.STATE_BUFFERING, p.playbackState)
        vm.playback.onFirstFrameRendered()
        vm.playback.prepareEpisodeSwitch()
        assertEquals(Player.STATE_IDLE, p.playbackState)
        assertEquals(item, p.currentMediaItem)
        assertTrue(vm.playback.preserveSeriesFrame)
    }

    @Test fun hundredVodSwitchesKeepOnePlayerAndRetireEverySessionOnce() {
        val pb = vm.playback
        val episodes = listOf(Episode(0), Episode(1))
        val ids = (0..100).map { "switch-$it" }
        val first = PlaySession(
            ids.first(), Mode.HONGGUO, "series-0", streamUrl = server.url("/clip/0.mp4").toString(),
            streamType = "mp4", episodes = episodes,
        )
        pb.open(first, PlayRequest(first.source, first.id))
        val player = checkNotNull(pb.player)
        for (i in 1..100) {
            pb.onFirstFrameRendered()
            val sameSeries = i % 2 == 1
            if (sameSeries) pb.prepareEpisodeSwitch() else pb.prepareSwitch()
            assertEquals(if (sameSeries) 1 else 0, player.mediaItemCount)
            assertFalse(player.playWhenReady)
            val next = first.copy(
                sessionId = ids[i], id = "series-${i / 2}", currentEpisodeIndex = i % 2,
                streamUrl = server.url("/clip/$i.mp4").toString(),
            )
            pb.open(next, PlayRequest(next.source, next.id))
            assertSame(player, pb.player)
            assertEquals(1, player.mediaItemCount)
            assertEquals(ids[i], pb.session?.sessionId)
            assertFalse(pb.renderedFirstFrame)
            assertEquals(sameSeries, pb.preserveSeriesFrame)
        }
        waitFor { closed.size >= 100 }
        assertEquals(ids.dropLast(1).sorted(), closed.sorted())
        pb.close()
        assertNull(pb.player)
        assertNull(pb.session)
        waitFor { closed.size >= ids.size }
        assertEquals(ids.sorted(), closed.sorted())
    }

    @Test fun decoderFailureRebuildsOnceAtCurrentPositionAndRecordsRecovery() {
        openVod()
        val pb = vm.playback
        val original = checkNotNull(pb.player)
        original.seekTo(31_234L)
        val failure = PlaybackException("decoder", null, PlaybackException.ERROR_CODE_DECODING_FAILED)
        pb.handlePlayerError(failure)
        ShadowLooper.idleMainLooper()
        val replacement = checkNotNull(pb.player)
        assertNotSame(original, replacement)
        assertEquals(31_234L, replacement.currentPosition)
        assertNull(pb.error)
        pb.handlePlayerError(failure)
        ShadowLooper.idleMainLooper()
        assertSame(replacement, pb.player)
        assertTrue(pb.error.orEmpty().contains("ERROR_CODE_DECODING_FAILED"))
        val report = pb.diagnostics.report(RuntimeEnvironment.getApplication())
        assertEquals(1, report.lines().count { "codec_recovery" in it })
        assertTrue(report.contains("codec_recovery ERROR_CODE_DECODING_FAILED @31234ms"))
    }

    @Test fun youtubeHttpFailureBeforeFirstFrameOnlyStepsDownOnce() {
        vm.play(PlayRequest(Mode.YOUTUBE, "yt"), live = false)
        waitFor { vm.playback.session?.sessionId == "sid-yt-80" }
        val failure = PlaybackException("HTTP", null, PlaybackException.ERROR_CODE_IO_BAD_HTTP_STATUS)
        assertTrue(vm.onVodStreamError(failure))
        waitFor { vm.playback.session?.sessionId == "sid-yt-64" }
        assertFalse(vm.onVodStreamError(failure))
        assertEquals(listOf("", "64"), requestedQualities.toList())

        vm.play(PlayRequest(Mode.YOUTUBE, "manual", quality = "80"), live = false)
        waitFor { vm.playback.session?.id == "manual" }
        assertTrue(vm.onVodStreamError(failure))
        waitFor { requestedQualities.size == 4 }
        assertEquals("80", requestedQualities.last())
    }

    @Test fun youtube1440SwitchesCodecOnceBeforeLoweringAndKeepsPositionAndAudio() {
        val request = PlayRequest(Mode.YOUTUBE, "2k-av1", audioTrack = "ja.3", audioQuality = "aac")
        val pb = vm.playback
        vm.play(request, live = false)
        waitFor { pb.session?.videoCodec == "av1" }
        pb.onFirstFrameRendered()
        pb.player!!.seekTo(61_000)
        val failure = PlaybackException("HTTP", null, PlaybackException.ERROR_CODE_IO_BAD_HTTP_STATUS)
        pb.handlePlayerError(failure)
        waitFor { pb.session?.videoCodec == "vp9" }
        assertEquals(request.copy(quality = "1440", videoCodec = "vp9"), pb.request)
        assertEquals(61_000L, pb.positionMs())
        assertNull(pb.error)
        assertTrue(pb.diagnostics.report(RuntimeEnvironment.getApplication()).contains("youtube_codec_retry 1440 -> vp9 @61s"))
        pb.handlePlayerError(failure)
        waitFor { pb.session?.videoCodec == "avc1" }
        assertEquals(request.copy(quality = "1080"), pb.request)
        assertEquals(61_000L, pb.positionMs())
        assertFalse(vm.onVodStreamError(failure))
        assertEquals(listOf("", "1440", "1080"), requestedQualities.toList())
    }

    @Test fun youtubeExplicit1440CanRecoverToAv1AndManualChoiceClearsPin() {
        val pb = vm.playback
        vm.play(PlayRequest(Mode.YOUTUBE, "2k-vp9", quality = "1440"), live = false)
        waitFor { pb.session?.videoCodec == "vp9" }
        pb.player!!.seekTo(63_000L)
        pb.playWhenReady(false)
        assertTrue(vm.onVodDecodeFailure(1440))
        waitFor { pb.session?.videoCodec == "av1" }
        assertEquals("1440", pb.request?.quality)
        assertFalse(pb.playWhenReady)
        assertEquals(63_000L, pb.positionMs())
        vm.switchQuality("1440")
        waitFor { pb.session?.videoCodec == "vp9" }
        assertEquals(listOf("", "av1", ""), codecRequests.map { it.videoCodec })
    }

    @Test fun youtubeMissingAlternateFallsBackOnceAtOriginalPosition() {
        val pb = vm.playback
        vm.play(PlayRequest(Mode.YOUTUBE, "2k-missing", quality = "1440"), live = false)
        waitFor { pb.session?.videoCodec == "av1" }
        pb.player!!.seekTo(78_000L)
        val failure = PlaybackException("EOF", null, PlaybackException.ERROR_CODE_IO_UNSPECIFIED)
        pb.handlePlayerError(failure)
        waitFor { pb.session?.videoCodec == "avc1" }
        assertEquals(listOf("1440", "1440", "1080"), requestedQualities.toList())
        assertEquals(listOf("", "vp9", ""), codecRequests.map { it.videoCodec })
        assertEquals(78_000L, pb.positionMs())
        assertNull(pb.error)
        assertFalse(vm.onVodStreamError(failure))
    }

    @Test fun decoderFailureAfterRebuildStepsDownAndKeepsTheQualityForTheSource() {
        vm.play(PlayRequest(Mode.BILI, "BV1"), live = false)
        waitFor { vm.playback.session?.sessionId == "sid-BV1-80" }
        val pb = vm.playback
        val failure = PlaybackException("decoder", null, PlaybackException.ERROR_CODE_DECODER_INIT_FAILED)
        pb.handlePlayerError(failure)
        ShadowLooper.idleMainLooper()
        pb.handlePlayerError(failure)
        waitFor { pb.session?.sessionId == "sid-BV1-64" }
        assertNull(pb.error)
        assertEquals("当前画质无法解码，已切换至高清 720P", vm.toast?.message)
        val report = pb.diagnostics.report(RuntimeEnvironment.getApplication())
        assertTrue("quality_fallback ERROR_CODE_DECODER_INIT_FAILED" in report)
        vm.play(PlayRequest(Mode.BILI, "BV2"), live = false)
        waitFor { pb.session?.id == "BV2" }
        vm.play(PlayRequest(Mode.HONGGUO, "hg"), live = false)
        waitFor { pb.session?.id == "hg" }
        assertEquals(listOf("", "64", "64", ""), requestedQualities.toList())
    }

    @Test fun stepDownPicksTheFinestLowerResolutionInAnySourceOrder() {
        fun q(vararg labels: String, active: String) = labels.map { QualityOption(it, it, it == active) }
        val bili = q("超清 4K", "高清 1080P60", "高清 1080P", "高清 720P", "清晰 480P", active = "高清 1080P")
        assertEquals("高清 720P", lowerResolutionQuality(bili)?.id)
        assertEquals("高清 1080P60", lowerResolutionQuality(q("超清 4K", "高清 1080P60", active = "超清 4K"))?.id)
        assertEquals("normal_720_0", lowerResolutionQuality(q("智能", "normal_540_0", "normal_720_0", "adapt_1080_1", active = "adapt_1080_1"))?.id)
        assertNull(lowerResolutionQuality(q("智能", "normal_540_0", active = "智能")))
        assertNull(lowerResolutionQuality(q("高清 720P", "清晰 480P", active = "清晰 480P")))
        // Douyin's 智能 pick names no lines: the stream that failed tells them (#930).
        val douyin = q("智能", "1080P", "720P", "540P", active = "智能")
        assertEquals("720P", lowerResolutionQuality(douyin, playingLines = 1080)?.id)
        assertEquals("540P", lowerResolutionQuality(douyin, playingLines = 720)?.id)
        assertEquals("720P", lowerResolutionQuality(q("智能", "1080P", "720P", active = "1080P"), playingLines = 2160)?.id)
    }

    @Test fun shortFeedBeyondEveryDecoderStepsDownAtOnceAndLaterCardsKeepTheQuality() {
        val cards = listOf("dy-1", "dy-2").map { MediaCard(Mode.HONGGUO, it) }
        vm.openShortFeedCard(cards.first(), cards, null)
        waitFor { vm.playback.session?.sessionId == "sid-dy-1-智能" }
        val pb = vm.playback
        val player = checkNotNull(pb.player)
        // M8 tablet (MTK, API 24): no AVC decoder declares High@5.2 (#930).
        val format = Format.Builder().setSampleMimeType(MimeTypes.VIDEO_H264).setCodecs("avc1.640032")
            .setWidth(1922).setHeight(1080).build()
        val failure = ExoPlaybackException.createForRenderer(
            IllegalStateException("configure 0x80001001"), "MediaCodecVideoRenderer", 0, format,
            C.FORMAT_EXCEEDS_CAPABILITIES, null, false, PlaybackException.ERROR_CODE_DECODER_INIT_FAILED,
        )
        pb.handlePlayerError(failure)
        waitFor { pb.session?.sessionId == "sid-dy-1-720P" }
        assertSame(player, pb.player)
        assertNull(pb.error)
        assertEquals("当前画质无法解码，已切换至720P", vm.toast?.message)
        val report = pb.diagnostics.report(RuntimeEnvironment.getApplication())
        assertTrue("quality_fallback ERROR_CODE_DECODER_INIT_FAILED" in report)
        assertFalse("codec_recovery" in report)
        vm.onKey(KeyInput(RemoteKey.DOWN))
        waitFor { pb.session?.id == "dy-2" }
        assertEquals("sid-dy-2-720P", pb.session?.sessionId)
    }

    @Test fun rebuildTakesTheSurfaceOffTheOldPlayerBeforeReleasingIt() {
        openVod()
        val pb = vm.playback
        val original = checkNotNull(pb.player)
        original.setVideoSurface(Surface(SurfaceTexture(0)))
        assertEquals(Size.UNKNOWN, original.surfaceSize)
        pb.handlePlayerError(PlaybackException("decoder", null, PlaybackException.ERROR_CODE_DECODING_FAILED))
        ShadowLooper.idleMainLooper()
        assertNotSame(original, pb.player)
        assertEquals(Size.ZERO, original.surfaceSize)
    }

    @Test fun playOnAFailedStreamRebuildsAndPlaysFromWhereItStopped() {
        openVod()
        val pb = vm.playback
        val failure = PlaybackException("decoder", null, PlaybackException.ERROR_CODE_DECODING_FAILED)
        pb.handlePlayerError(failure)
        ShadowLooper.idleMainLooper()
        val failed = checkNotNull(pb.player)
        failed.seekTo(45_000L)
        failed.pause()
        pb.handlePlayerError(failure)
        assertTrue(pb.error != null)
        pb.togglePlayPause()
        ShadowLooper.idleMainLooper()
        val retried = checkNotNull(pb.player)
        assertNotSame(failed, retried)
        assertNull(pb.error)
        assertTrue(retried.playWhenReady)
        assertEquals(45_000L, retried.currentPosition)
        assertTrue("manual_retry @45000ms" in pb.diagnostics.report(RuntimeEnvironment.getApplication()))
        // A next episode that failed to resolve is not replayed from the stopped player.
        pb.prepareSwitch()
        pb.failSwitch("播放失败：没有可用的视频流")
        pb.togglePlayPause()
        ShadowLooper.idleMainLooper()
        assertSame(retried, pb.player)
        assertEquals("播放失败：没有可用的视频流", pb.error)
    }

    @Test fun bufferingStallNeedsDataAheadWhilePlayingForEightSeconds() {
        val network = VodStallTracker()
        repeat(30) { assertFalse(network.observe(it * 1000L, true, 4_000L)) }
        val decoder = VodStallTracker()
        repeat(8) { assertFalse(decoder.observe(it * 1000L, true, 33_576L)) }
        assertFalse(decoder.observe(8_000L, false, 33_576L))
        repeat(8) { assertFalse(decoder.observe(9_000L + it * 1000L, true, 33_576L)) }
        assertTrue(decoder.observe(17_000L, true, 33_576L))
    }

    @Test fun decoderNamesSurviveTheNextItemAndResetWithANewPlayer() {
        openVod()
        val pb = vm.playback
        val event = AnalyticsListener.EventTime(0, Timeline.EMPTY, 0, null, 0, Timeline.EMPTY, 0, null, 0, 0)
        pb.diagnostics.onVideoDecoderInitialized(event, "OMX.hisi.video.decoder.hevc", 0, 0)
        val next = checkNotNull(pb.session).copy(sessionId = "next-episode", id = "item-43")
        pb.prepareSwitch()
        pb.open(next, PlayRequest(next.source, next.id))
        ShadowLooper.idleMainLooper()
        fun report() = pb.diagnostics.report(RuntimeEnvironment.getApplication())
        assertTrue("item-43" !in report() && "OMX.hisi.video.decoder.hevc" in report())
        pb.suspend()
        pb.resume()
        assertFalse("OMX.hisi.video.decoder.hevc" in report())
    }

    @Test fun playerErrorsKeepTheCodeAndReportNestedCausesOnOneLine() {
        val pb = vm.playback
        val code = PlaybackException.ERROR_CODE_FAILED_RUNTIME_CHECK
        val prefix = "ERROR_CODE_FAILED_RUNTIME_CHECK (1004)"
        pb.handlePlayerError(PlaybackException("runtime", null, code))
        val cause = IllegalStateException("audio\r\n  sink", IllegalArgumentException("src == this"))
        pb.handlePlayerError(PlaybackException("runtime", cause, code))
        val records = pb.diagnostics.report(RuntimeEnvironment.getApplication()).lines().takeLast(2)
        assertEquals(listOf(prefix, "$prefix: IllegalStateException: audio sink <- IllegalArgumentException: src == this"),
            records.map { it.substringAfter("  ") })
    }

    @Test fun causeSummaryStopsAtCyclesAndThreeLevelsAndRedactsLongMessages() {
        val a = IllegalStateException("https://example.org/video Cookie: hidden")
        val b = IllegalArgumentException()
        a.initCause(b)
        b.initCause(a)
        val pb = vm.playback
        val code = PlaybackException.ERROR_CODE_FAILED_RUNTIME_CHECK
        pb.handlePlayerError(PlaybackException(null, a, code))
        val deep = RuntimeException("x".repeat(500), RuntimeException("second", RuntimeException("third", RuntimeException("fourth"))))
        pb.handlePlayerError(PlaybackException(null, deep, code))
        val (cycle, chain) = pb.diagnostics.report(RuntimeEnvironment.getApplication()).lines().takeLast(2)
        assertTrue(cycle.endsWith("(1004): IllegalStateException: [链接已隐藏] [已隐藏] <- IllegalArgumentException"))
        assertTrue(chain.length < 400)
        assertTrue(chain.endsWith(" <- RuntimeException: second <- RuntimeException: third"))
    }

    @Test fun freezeNeedsContinuousPlaybackWithNoRenderedFrames() {
        val tracker = VodFreezeTracker()
        repeat(12) { assertFalse(tracker.observe(it * 1000L, it * 1000L, it)) }
        repeat(12) { assertFalse(tracker.observe(12_000L + it * 1000L, 12_000L, null)) }
        repeat(8) { assertFalse(tracker.observe(24_000L + it * 1000L, 12_000L + it * 1000L, 12)) }
        assertTrue(tracker.observe(32_000L, 20_000L, 12))
    }

    @Test fun diagnosticsRetainLastPlaybackAndOnlyTenEvents() {
        openVod()
        val diagnostics = vm.playback.diagnostics
        val event = AnalyticsListener.EventTime(0, Timeline.EMPTY, 0, null, 0, Timeline.EMPTY, 0, null, 0, 0)
        diagnostics.onVideoDecoderInitialized(event, "video-codec", 0, 0)
        diagnostics.onAudioDecoderInitialized(event, "audio-codec", 0, 0)
        diagnostics.onVideoSizeChanged(event, VideoSize(1920, 1080, 1.25f))
        diagnostics.onDroppedVideoFrames(event, 3, 100)
        diagnostics.onDroppedVideoFrames(event, 4, 200)
        diagnostics.sample(checkNotNull(vm.playback.player))
        repeat(11) { diagnostics.record("error-$it") }
        vm.playback.close()
        val text = diagnostics.report(RuntimeEnvironment.getApplication())
        listOf(BuildConfig.VERSION_NAME, Build.MODEL, "SDK=${Build.VERSION.SDK_INT}", "mode=hongguo", "1080P", "mp4",
            "video-codec", "audio-codec", "1920×1080", "pixelWidthHeightRatio=1.25", "累计掉帧  7", " ms", "error-10",
        ).forEach { assertTrue(it, it in text) }
        assertEquals(10, text.lines().count { "error-" in it })
        assertFalse("item-42" in text || "error-0" in text || "private-session" in text || "/video" in text)
    }

    private fun openDiagnosticsRow() {
        // Scrolling the lazy list removes the header used to identify it.
        val list = compose.onNode(
            hasScrollToNodeAction() and (hasAnyDescendant(hasText("启动与播放")) or hasAnyDescendant(hasText("外观与体验"))),
        )
        val id = list.fetchSemanticsNode().id
        compose.onNode(SemanticsMatcher("通用设置列表") { it.id == id }).performScrollToNode(hasText("诊断信息"))
        compose.onNodeWithText("诊断信息").performClick()
    }

    @Test fun tvDiagnosticsUploadsSnapshotAndShowsLanQrExport() {
        mockRemoteWebUrl = "http://192.168.1.42:43210/remote?k=secret-key"
        vm.playback.diagnostics.record("codec_error_test signature=private-sign id=private-watch")
        compose.setContent { CompositionLocalProvider(LocalIsTv provides true) { AppRoot(vm) } }
        compose.runOnIdle { vm.onKey(KeyInput(RemoteKey.BACK)) }
        compose.waitForIdle()
        compose.onNodeWithText("设置").performClick()
        openDiagnosticsRow()
        waitFor { uploadedDiagnostics.isNotEmpty() && vm.remoteWebUrl == mockRemoteWebUrl }
        compose.onNodeWithText("手机扫码导出").assertExists()
        compose.onNodeWithText("http://192.168.1.42:43210/remote/diagnostics?k=secret-key").assertExists()
        val snap = uploadedDiagnostics.last()
        assertEquals("Android TV", snap.platform)
        assertEquals(androidBugVersion(BuildConfig.VERSION_NAME), snap.version)
        assertTrue("codec_error_test" in snap.report && "private-" !in snap.report)
        compose.onNodeWithText("关闭").performClick()
    }

    @Test fun androidDiagnosticsQrUrlAndFeedbackIssueUrlHelpers() {
        assertEquals(
            "http://192.168.1.20:38888/remote/diagnostics?k=abc123",
            diagnosticsRemoteUrl("http://192.168.1.20:38888/remote?k=abc123"),
        )
        assertEquals("", diagnosticsRemoteUrl("http://127.0.0.1:38888/remote?k=abc123"))
        assertEquals("", diagnosticsRemoteUrl(""))
        assertEquals("0.3.12", androidBugVersion("0.3.12-tv-api22"))
        assertEquals("红果短剧（MyHongguo）", androidBugModeLabel(Mode.HONGGUO))

        val longReport = "MyDouyin 0.3.12-tv\nAndroid 9 SDK=28\n" +
            "line-padding-content\n".repeat(300) +
            "FINAL_EXO_ERROR_1004"
        val issueUrl = buildAndroidFeedbackIssueUrl(
            versionName = "0.3.12-tv",
            isTv = false,
            osDetail = "Xiaomi 14，Android 15",
            mode = Mode.BILI,
            report = longReport,
        )
        assertTrue(issueUrl.startsWith("https://github.com/margbug01/MyDouyin/issues/new?"))
        assertTrue(issueUrl.length < 5000)
        val parsed = android.net.Uri.parse(issueUrl)
        assertEquals("bug.yml", parsed.getQueryParameter("template"))
        assertEquals("0.3.12", parsed.getQueryParameter("version"))
        assertEquals("Android（手机 / 平板）", parsed.getQueryParameter("platform"))
        assertEquals("哔哩哔哩（MyBili）", parsed.getQueryParameter("mode"))
        val diagParam = parsed.getQueryParameter("diagnostics").orEmpty()
        assertTrue("MyDouyin 0.3.12-tv" in diagParam)
        assertTrue("FINAL_EXO_ERROR_1004" in diagParam)
    }

    @Test fun tvSettingsOpenScrollRefreshCopyAndCloseDiagnostics() {
        repeat(10) { vm.playback.diagnostics.record("error-$it") }
        compose.setContent { CompositionLocalProvider(LocalIsTv provides true) { AppRoot(vm) } }
        compose.runOnIdle { vm.onKey(KeyInput(RemoteKey.BACK)) }
        compose.waitForIdle()
        compose.onNodeWithText("设置").performClick()
        openDiagnosticsRow()
        val copy = compose.onNodeWithText("复制诊断信息")
        copy.performKeyInput { pressKey(Key.DirectionUp) }
        val body = compose.onNodeWithText("SDK=", substring = true)
        body.performKeyInput { pressKey(Key.DirectionDown) }
        compose.waitForIdle()
        assertTrue(body.fetchSemanticsNode().config[SemanticsProperties.VerticalScrollAxisRange].value() > 0f)
        vm.playback.diagnostics.record("fresh-error")
        compose.onNodeWithText("刷新").performClick()
        copy.performClick()
        val clipboard = RuntimeEnvironment.getApplication().getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
        val copied = clipboard.primaryClip!!.getItemAt(0).text.toString()
        assertTrue("fresh-error" in copied)
        assertEquals(body.fetchSemanticsNode().config[SemanticsProperties.Text].single().text, copied)
        assertEquals("已复制诊断信息", vm.toast?.message)
        compose.onNodeWithText("关闭").performClick()
        copy.assertDoesNotExist()
    }
}
