package dev.margbug.mydouyin.tv.ui

import androidx.media3.common.PlaybackException
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.RouteOption
import dev.margbug.mydouyin.tv.core.TvSettings
import dev.margbug.mydouyin.tv.remote.RemoteState
import kotlinx.serialization.encodeToString
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowLooper
import java.util.concurrent.CopyOnWriteArrayList

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28], qualifiers = "w960dp-h540dp-land-xhdpi")
class AuditR8Test {

    private lateinit var server: MockWebServer
    private val playRequests = CopyOnWriteArrayList<PlayRequest>()
    private var seq = 0

    @Before
    fun setUp() {
        playRequests.clear()
        seq = 0
        server = MockWebServer()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val path = request.requestUrl?.encodedPath.orEmpty()
                if (path == "/api/v1/play" && request.method == "POST") {
                    val req = CoreJson.decodeFromString<PlayRequest>(request.body.readUtf8())
                    playRequests.add(req)
                    val s = ++seq
                    val activeRoute = req.routeId.ifBlank { "r1" }
                    val sess = PlaySession(
                        sessionId = "vod-sess-$s",
                        source = req.source,
                        id = req.id,
                        title = "Test VOD",
                        isLive = false,
                        streamUrl = server.url("/video/$activeRoute/$s.mp4").toString(),
                        streamType = "progressive",
                        routes = listOf(
                            RouteOption(id = "r1", name = "线路1", active = activeRoute == "r1"),
                            RouteOption(id = "r2", name = "线路2", active = activeRoute == "r2"),
                        ),
                    )
                    return MockResponse().setResponseCode(200).setBody(CoreJson.encodeToString(sess))
                }
                return MockResponse().setResponseCode(200).setBody("{}")
            }
        }
        server.start()
    }

    @After
    fun tearDown() {
        server.shutdown()
    }

    @Test
    fun squareAspectDecodesWithOneToOneRatio() {
        val square = CoreJson.decodeFromString<MediaCard>(
            """{"source":"ximalaya","id":"1","aspect":"1:1"}"""
        )
        assertEquals(Aspect.SQUARE, square.aspect)
        assertEquals(1f, square.aspect.ratio, 0.001f)
    }

    @Test
    fun onVodStreamErrorStopsAfterTryingAllRoutesInsteadOfLoopingForever() {
        val app = RuntimeEnvironment.getApplication()
        if (app.applicationInfo.nativeLibraryDir == null) {
            app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        }
        val vm = AppViewModel(app)
        val endpoint = CoreEndpoint(server.url("/").toString().trimEnd('/'), "tok")
        val client = CoreClient(endpoint)
        val clientField = AppViewModel::class.java.getDeclaredField("client").apply { isAccessible = true }
        clientField.set(vm, client)
        // Set playback request & session directly to exercise onVodStreamError state machine.
        val err = PlaybackException("io", null, PlaybackException.ERROR_CODE_IO_NETWORK_CONNECTION_FAILED)
        val s1 = PlaySession(
            sessionId = "vod-1",
            source = Mode.TVBOX,
            id = "v1",
            title = "Multi-route VOD",
            isLive = false,
            streamUrl = server.url("/v1.mp4").toString(),
            routes = listOf(
                RouteOption(id = "r1", name = "线路1", active = true),
                RouteOption(id = "r2", name = "线路2", active = false),
            ),
        )
        val r1 = PlayRequest(source = Mode.TVBOX, id = "v1", routeId = "r1")
        val setSession = vm.playback::class.java.getDeclaredMethod("setSession", PlaySession::class.java).apply { isAccessible = true }
        val setRequest = vm.playback::class.java.getDeclaredMethod("setRequest", PlayRequest::class.java).apply { isAccessible = true }
        setSession.invoke(vm.playback, s1)
        setRequest.invoke(vm.playback, r1)
        assertTrue("first error should fail over from r1 to r2", vm.onVodStreamError(err))

        // Simulate fresh sessionId returned for r2, then failing again.
        setSession.invoke(
            vm.playback,
            s1.copy(
                sessionId = "vod-2",
                routes = listOf(
                    RouteOption(id = "r1", name = "线路1", active = false),
                    RouteOption(id = "r2", name = "线路2", active = true),
                ),
            ),
        )
        setRequest.invoke(vm.playback, r1.copy(routeId = "r2"))
        assertFalse("second error after exhausting all routes must stop instead of cycling back to r1", vm.onVodStreamError(err))
        ShadowLooper.idleMainLooper()
        // Allow background resolve coroutine on r2 to hit MockWebServer.
        val deadline = System.currentTimeMillis() + 3000
        while (playRequests.isEmpty() && System.currentTimeMillis() < deadline) {
            ShadowLooper.idleMainLooper()
            Thread.sleep(20)
        }
        assertEquals(1, playRequests.size)
        assertEquals("r2", playRequests.first().routeId)
    }

    @Test
    fun playUpdatesLongPlayerLiveFlagWhenSwitchingFromLiveToVod() {
        val app = RuntimeEnvironment.getApplication()
        if (app.applicationInfo.nativeLibraryDir == null) {
            app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        }
        val vm = AppViewModel(app)
        vm.play(PlayRequest(source = Mode.BILI, id = "live:1"), live = true)
        assertTrue((vm.remote as? RemoteState.LongPlayer)?.live == true)

        vm.play(PlayRequest(source = Mode.BILI, id = "BV123"), live = false)
        assertTrue((vm.remote as? RemoteState.LongPlayer)?.live == false)
    }

    @Test
    fun tvAudioOutputProviderTreatsNonBitstreamFormatsAsDecoded() {
        val app = RuntimeEnvironment.getApplication()
        val provider = dev.margbug.mydouyin.tv.player.PassthroughPolicy.outputProvider(app, allowPassthrough = true)
        assertTrue(provider.updateForDecodedTrack(androidx.media3.common.MimeTypes.AUDIO_MPEG, false))
        assertFalse(provider.passthroughAllowed)
        assertTrue(provider.updateForDecodedTrack(androidx.media3.common.MimeTypes.AUDIO_FLAC, true))
        assertTrue(provider.passthroughAllowed)
        // Unknown mime (before track selection) and Dolby E-AC-3 must not be flipped in place.
        assertFalse(provider.updateForDecodedTrack(null, false))
        assertTrue(provider.passthroughAllowed)
        assertFalse(provider.updateForDecodedTrack(androidx.media3.common.MimeTypes.AUDIO_E_AC3, false))
        assertTrue(provider.passthroughAllowed)
    }
}
