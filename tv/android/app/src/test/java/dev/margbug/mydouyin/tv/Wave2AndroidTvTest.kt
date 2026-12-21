package dev.margbug.mydouyin.tv

import android.content.ContentUris
import android.provider.MediaStore.Video.Media
import coil3.request.ImageRequest
import coil3.request.transitionFactory
import coil3.transition.Transition
import dev.margbug.mydouyin.tv.core.BridgeRequest
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.Episode
import dev.margbug.mydouyin.tv.core.LocalSpider
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.NativeReverseBridge
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.SpiderJar
import dev.margbug.mydouyin.tv.core.SpiderPins
import dev.margbug.mydouyin.tv.core.TvSettings
import dev.margbug.mydouyin.tv.player.MediaDiskCache
import dev.margbug.mydouyin.tv.player.PlaybackController
import dev.margbug.mydouyin.tv.player.buildSaveVideoRequest
import dev.margbug.mydouyin.tv.player.saveVideo
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.ui.SleepTimerController
import dev.margbug.mydouyin.tv.ui.SleepTimerPreset
import dev.margbug.mydouyin.tv.ui.SleepTimerState
import dev.margbug.mydouyin.tv.ui.coverRequest
import dev.margbug.mydouyin.tv.ui.heroBackdropDecodeBounds
import dev.margbug.mydouyin.tv.ui.nonCkProxyCacheIdentity
import dev.margbug.mydouyin.tv.ui.shouldPrefetchNext
import java.io.ByteArrayOutputStream
import java.io.File
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicInteger
import java.util.zip.ZipEntry
import java.util.zip.ZipOutputStream
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonPrimitive
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import okhttp3.tls.HandshakeCertificates
import okhttp3.tls.HeldCertificate
import okio.Buffer
import okio.ByteString.Companion.toByteString
import org.junit.After
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class Wave2AndroidTvTest {
    private val app = RuntimeEnvironment.getApplication()

    @After
    fun tearDown() {
        MediaDiskCache.release()
        SpiderJar.clearValidatedCache()
    }

    @Test
    fun nonCkProxyCacheIdentityAllowsPublicHttpAndBenignSingleLetterParams() {
        // Public non-loopback http:// upstream URL gets port-independent disk cache key.
        val httpA = nonCkProxyCacheIdentity(
            "http://127.0.0.1:41111/api/v1/image?source=bili&url=http%3A%2F%2Fi0.hdslb.com%2Fbfs%2Farchive%2Fposter.jpg&token=t1",
        )
        val httpB = nonCkProxyCacheIdentity(
            "http://127.0.0.1:52222/api/v1/image?source=bili&url=http%3A%2F%2Fi0.hdslb.com%2Fbfs%2Farchive%2Fposter.jpg&token=t2",
        )
        assertNotNull(httpA?.diskKey)
        assertEquals(httpA?.diskKey, httpB?.diskKey)
        assertEquals(httpA?.memoryKey, httpB?.memoryKey)

        // Loopback & private http:// upstream URLs remain excluded from disk cache.
        for (privateUpstream in listOf(
            "http%3A%2F%2F127.0.0.1%3A8080%2Fa.jpg",
            "http%3A%2F%2Flocalhost%2Fa.jpg",
            "http%3A%2F%2F192.168.1.10%2Fa.jpg",
            "http%3A%2F%2F10.0.0.5%2Fa.jpg",
        )) {
            val id = nonCkProxyCacheIdentity("http://127.0.0.1:41111/api/v1/image?source=tvbox&url=$privateUpstream")
            assertNotNull(id)
            assertNull("expected null diskKey for private upstream $privateUpstream", id!!.diskKey)
        }

        // Benign single-letter params (t, e, k) alone do NOT disable disk cache.
        for (query in listOf("t%3D12345", "e%3Dwebp", "k%3D1", "t%3D1%26e%3D2%26k%3D3")) {
            val id = nonCkProxyCacheIdentity(
                "http://127.0.0.1:41111/api/v1/image?source=tvbox&url=https%3A%2F%2Fcdn.example.com%2Fcover.jpg%3F$query",
            )
            assertNotNull("benign param $query must remain disk-cacheable", id?.diskKey)
        }

        // Explicit signature/auth params disable disk cache (even when paired with t/e/k).
        for (query in listOf(
            "t%3D123%26sign%3Dabc",
            "e%3D1700000%26token%3Dxyz",
            "k%3D1%26wssecret%3Ddeadbeef",
            "sig%3Dabc",
            "auth_key%3D1-2-3-4",
            "x-amz-signature%3Dabc",
            "x-expires%3D999999",
        )) {
            val id = nonCkProxyCacheIdentity(
                "http://127.0.0.1:41111/api/v1/image?source=hongguo&url=https%3A%2F%2Fcdn.example.com%2Fcover.jpg%3F$query",
            )
            assertNull("signed param $query must disable disk cache", id?.diskKey)
        }
    }

    @Test
    fun mediaDiskCacheStaysLazyWhenMeasuringColdDirectorySize() {
        MediaDiskCache.release()
        assertFalse(MediaDiskCache.isInitialized)

        val dir = File(app.cacheDir, "media-cache").apply {
            deleteRecursively()
            mkdirs()
        }
        val sub = File(dir, "0").apply { mkdirs() }
        File(sub, "chunk1.exo").writeBytes(ByteArray(12_345) { 1 })
        File(dir, "chunk2.exo").writeBytes(ByteArray(5_655) { 2 })

        val bytes = MediaDiskCache.cachedBytes(app)
        assertEquals(18_000L, bytes)
        assertFalse("measuring cold cache directory must not instantiate SimpleCache", MediaDiskCache.isInitialized)
    }

    @Test
    fun playbackControllerPrefetchMediaWarmsBothVideoAndSplitAudioTracks() = runBlocking {
        val videoData = ByteArray(128 * 1024) { (it % 251).toByte() }
        val audioData = ByteArray(64 * 1024) { ((it + 17) % 251).toByte() }
        val requestedPaths = CopyOnWriteArrayList<String>()
        val server = MockWebServer().apply {
            dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    val path = request.requestUrl!!.encodedPath
                    requestedPaths += path
                    return when (path) {
                        "/media/video.mp4" -> MockResponse().setBody(Buffer().write(videoData))
                        "/media/audio.m4a" -> MockResponse().setBody(Buffer().write(audioData))
                        else -> MockResponse().setResponseCode(404)
                    }
                }
            }
            start()
        }
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
        try {
            val client = CoreClient(CoreEndpoint(apiBaseUrl = server.url("/").toString(), token = "tok"))
            val pb = PlaybackController(app, scope, { client }, { TvSettings() }, {}, clockMs = { 10_000L })
            val current = PlaySession(
                sessionId = "curr",
                source = Mode.BILI,
                id = "BV1curr",
                streamType = "progressive",
                streamUrl = server.url("/media/video.mp4").toString(),
            )
            pb.applyOpenedState(current, PlayRequest(Mode.BILI, "BV1curr"))
            pb.onFirstFrameRendered()
            // Advance past PrefetchGate's 750ms warmup window.
            pb.samplePrefetch(playing = true, bufferedMs = 10_000L, remainingMs = 30_000L, speed = 1f, now = 12_000L)

            val upcoming = PlaySession(
                sessionId = "next",
                source = Mode.BILI,
                id = "BV1next",
                streamType = "progressive",
                streamUrl = server.url("/media/video.mp4").toString(),
                audioUrl = server.url("/media/audio.m4a").toString(),
                diskCacheKey = "a".repeat(64),
                audioDiskCacheKey = "b".repeat(64),
            )
            pb.prefetchMedia(upcoming)

            val deadline = System.currentTimeMillis() + 5_000L
            while (
                (!requestedPaths.contains("/media/video.mp4") || !requestedPaths.contains("/media/audio.m4a") ||
                    MediaDiskCache.stats().prefetchUpstream < (videoData.size + audioData.size).toLong()) &&
                System.currentTimeMillis() < deadline
            ) {
                Thread.sleep(20)
            }

            assertTrue("video head should be prefetched", "/media/video.mp4" in requestedPaths)
            assertTrue("split audio head should be prefetched concurrently", "/media/audio.m4a" in requestedPaths)
            assertEquals(
                (videoData.size + audioData.size).toLong(),
                MediaDiskCache.stats().prefetchUpstream,
            )
        } finally {
            scope.cancel()
            server.shutdown()
        }
    }

    @Test
    fun shouldPrefetchNextEnablesMultiEpisodeLongPlayerSeriesWithinWindow() {
        val longPlayer = RemoteState.LongPlayer(live = false, returnTo = RemoteState.BrowseContent)
        val episodes = listOf(Episode(0, "e1"), Episode(1, "e2"))
        for (mode in listOf(Mode.BILI, Mode.TVBOX, Mode.RENREN, Mode.DONGPIAN)) {
            val s = PlaySession("s-$mode", mode, "id", streamUrl = "http://127.0.0.1/v.mp4", episodes = episodes, currentEpisodeIndex = 0)
            assertTrue("$mode should prefetch within 60s window", shouldPrefetchNext(longPlayer, s, remainingMs = 45_000L))
            assertTrue("$mode should prefetch at 60s boundary", shouldPrefetchNext(longPlayer, s, remainingMs = 60_000L))
            assertFalse("$mode must not prefetch too early", shouldPrefetchNext(longPlayer, s, remainingMs = 90_000L))
            assertFalse("$mode must not prefetch when autoplayNext=false", shouldPrefetchNext(longPlayer, s, remainingMs = 30_000L, autoplayNext = false))
            assertFalse("$mode must not prefetch on last episode", shouldPrefetchNext(longPlayer, s.copy(currentEpisodeIndex = 1), remainingMs = 30_000L))
            assertFalse("$mode single-episode must not prefetch", shouldPrefetchNext(longPlayer, s.copy(episodes = listOf(Episode(0, "e1"))), remainingMs = 30_000L))
        }
        // Hongguo LongPlayer and ShortFeed keep immediate prefetch behavior.
        val hg = PlaySession("s-hg", Mode.HONGGUO, "id", streamUrl = "http://127.0.0.1/v.mp4", episodes = episodes, currentEpisodeIndex = 0)
        assertTrue(shouldPrefetchNext(longPlayer, hg, remainingMs = 300_000L))
        assertTrue(shouldPrefetchNext(RemoteState.ShortFeed(RemoteState.BrowseContent), hg, remainingMs = 300_000L))
        // Live streams never prefetch.
        assertFalse(shouldPrefetchNext(longPlayer, hg.copy(isLive = true), remainingMs = 10_000L))
    }

    @Test
    fun saveVideoUsesMediaHttpWithRedirectSupportAndCoreOnlyBearerAuth() = runBlocking {
        val payload = ByteArray(16 * 1024) { (it % 233).toByte() }
        val authHeaders = CopyOnWriteArrayList<Pair<String, String?>>()
        val server = MockWebServer().apply {
            dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    val path = request.requestUrl!!.encodedPath
                    authHeaders += path to request.getHeader("Authorization")
                    return when (path) {
                        "/media/redirect.mp4" -> MockResponse()
                            .setResponseCode(302)
                            .addHeader("Location", "/media/final.mp4")
                        "/media/final.mp4" -> MockResponse()
                            .setHeader("Content-Type", "video/mp4")
                            .setBody(Buffer().write(payload))
                        else -> MockResponse().setResponseCode(404)
                    }
                }
            }
            start()
        }
        try {
            val core = CoreClient(CoreEndpoint(apiBaseUrl = server.url("/").toString(), token = "secret-tok"))
            val coreSession = PlaySession("s1", Mode.BILI, "1", streamUrl = server.url("/media/redirect.mp4").toString())
            val externalSession = PlaySession("s2", Mode.BILI, "2", streamUrl = "https://cdn.example.com/v.mp4")

            assertEquals("Bearer secret-tok", buildSaveVideoRequest(core, coreSession).header("Authorization"))
            assertNull(buildSaveVideoRequest(core, externalSession).header("Authorization"))

            val resolver = shadowOf(app.contentResolver)
            resolver.setNextDatabaseIdForInserts(0)
            val out = ByteArrayOutputStream()
            resolver.registerOutputStream(ContentUris.withAppendedId(Media.EXTERNAL_CONTENT_URI, 1), out)

            saveVideo(app, core, coreSession, "redirected") {}
            assertArrayEquals(payload, out.toByteArray())
            assertEquals(listOf("/media/redirect.mp4", "/media/final.mp4"), authHeaders.map { it.first })
            assertEquals("Bearer secret-tok", authHeaders.first().second)
        } finally {
            server.shutdown()
        }
    }

    @Test
    fun localSpiderSessionUsesTrueLruAndLower32BitCaps() {
        assertEquals(8 to 32, LocalSpider.cacheLimits(is64Bit = true))
        assertEquals(4 to 12, LocalSpider.cacheLimits(is64Bit = false))

        val session = LocalSpider.Session()
        val cache = LinkedHashMap<String, Lazy<String>>(16, 0.75f, true)
        session.entry(cache, "a", limit = 3) { "A" }
        session.entry(cache, "b", limit = 3) { "B" }
        session.entry(cache, "c", limit = 3) { "C" }
        // Touch "a" so "b" becomes least recently used.
        assertEquals("A", session.entry(cache, "a", limit = 3) { "A2" }.value)
        // Inserting "d" must evict "b", NOT "a".
        session.entry(cache, "d", limit = 3) { "D" }
        assertTrue("recently used 'a' must survive LRU eviction", "a" in cache)
        assertFalse("least recently used 'b' must be evicted", "b" in cache)
        assertTrue("c" in cache)
        assertTrue("d" in cache)
    }

    @Test
    fun spiderJarCachesValidatedReadOnlyFileAndSharesDefaultHttpClient() {
        val cert = HeldCertificate.Builder().addSubjectAlternativeName("localhost").build()
        val server = MockWebServer().apply {
            val tls = HandshakeCertificates.Builder().heldCertificate(cert).build()
            useHttps(tls.sslSocketFactory(), false)
            start()
        }
        val transport = HandshakeCertificates.Builder().addTrustedCertificate(cert.certificate).build().let {
            OkHttpClient.Builder().sslSocketFactory(it.sslSocketFactory(), it.trustManager).build()
        }
        val dir = File(app.codeCacheDir, "spider-jar-cache-test-${System.nanoTime()}").apply { mkdirs() }
        try {
            val zipBytes = ByteArrayOutputStream().also { out ->
                ZipOutputStream(out).use { z ->
                    z.putNextEntry(ZipEntry("classes.dex"))
                    z.write("dex\n035\u0000".toByteArray().copyOf(112))
                }
            }.toByteArray()
            val sha = zipBytes.toByteString().sha256().hex()
            val url = server.url("/spider.jar").toString()
            server.enqueue(MockResponse().setBody(Buffer().write(zipBytes)))

            val pins = SpiderPins(sequenceOf("$sha $url"))
            val jar = SpiderJar(dir, pins, transport)
            val first = jar.load(url)
            assertEquals(1, server.requestCount)
            assertEquals(1, jar.validationCount.get())

            // Second and third loads hit the in-process validation cache (0 extra validations, 0 extra HTTP calls).
            val second = jar.load(url)
            val third = jar.load(url)
            assertEquals(first.canonicalPath, second.canonicalPath)
            assertEquals(first.canonicalPath, third.canonicalPath)
            assertEquals(1, server.requestCount)
            assertEquals("cached read-only JAR must skip re-hashing/DEX re-decompression", 1, jar.validationCount.get())

            // Default SpiderJar instances share one OkHttpClient dispatcher & connection pool.
            val sharedA = SpiderJar(dir, pins)
            val sharedB = SpiderJar(dir, pins)
            assertSame(sharedA.client.dispatcher, sharedB.client.dispatcher)
            assertSame(sharedA.client.connectionPool, sharedB.client.connectionPool)
        } finally {
            dir.deleteRecursively()
            server.shutdown()
        }
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    @Test
    fun sleepTimerSleepsOnceToDeadlineWhileBackgroundedAndResumesTicksInForeground() = runTest {
        var expired = 0
        val timer = SleepTimerController(
            scope = backgroundScope,
            nowMs = { testScheduler.currentTime },
            onExpired = { expired++ },
        )

        timer.select(SleepTimerPreset.MIN_30)
        runCurrent()
        assertEquals(1800, timer.state.remainingSecondsOrNull)
        val wakesBeforeBg = timer.wakeCount

        // Background immediately: advancing 29m59s must produce ZERO wakeups.
        timer.setBackgrounded(true)
        runCurrent()
        advanceTimeBy(1_799_000L)
        runCurrent()
        assertEquals("backgrounded timer must not wake every second", wakesBeforeBg, timer.wakeCount)
        assertEquals(0, expired)

        // Final 1s wakes ONCE and expires cleanly.
        advanceTimeBy(1_000L)
        runCurrent()
        assertEquals(wakesBeforeBg + 1, timer.wakeCount)
        assertEquals(1, expired)
        assertEquals(SleepTimerState.Expired, timer.state)

        // Test background -> foreground mid-countdown restores exact remaining seconds and 1 Hz ticking.
        timer.setBackgrounded(false)
        timer.select(SleepTimerPreset.MIN_15)
        runCurrent()
        timer.setBackgrounded(true)
        runCurrent()
        val wakesAtStart = timer.wakeCount
        advanceTimeBy(300_000L) // 5 minutes in background
        runCurrent()
        assertEquals(wakesAtStart, timer.wakeCount)

        // Return to foreground: remaining seconds immediately updates to 600s and ticks at 1 Hz.
        timer.setBackgrounded(false)
        runCurrent()
        assertEquals(600, timer.state.remainingSecondsOrNull)
        advanceTimeBy(1_000L)
        runCurrent()
        assertEquals(599, timer.state.remainingSecondsOrNull)
    }

    @Test
    fun nativeReverseBridgePauseAndResumePreserveLocalT3AndReleaseSpider() = runBlocking {
        val closedCount = AtomicInteger(0)
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
        val client = CoreClient(CoreEndpoint(apiBaseUrl = "http://127.0.0.1:19999", token = "t"))
        val bridge = NativeReverseBridge(
            context = app,
            client = client,
            scope = scope,
            spiderFactory = {
                object : NativeReverseBridge.SpiderHandle {
                    override suspend fun handle(request: BridgeRequest) = JsonPrimitive("ok")
                    override fun close() {
                        closedCount.incrementAndGet()
                    }
                }
            },
        )
        try {
            bridge.setLocalT3(true)
            bridge.start()
            assertTrue(bridge.isBridgeRunning)
            assertTrue(bridge.handle("""{"id":"1","method":"/health","params":{}}""").contains("ok"))
            assertTrue(bridge.isSpiderProcessActive)

            bridge.pause()
            assertFalse(bridge.isBridgeRunning)
            assertFalse(bridge.isNetworkCallbackRegistered)
            assertFalse(bridge.isSpiderProcessActive)
            assertEquals(1, closedCount.get())
            assertTrue("pause must preserve localT3 preference across backgrounding", bridge.isLocalT3Enabled)

            bridge.resume()
            assertTrue(bridge.isBridgeRunning)
            assertTrue(bridge.isLocalT3Enabled)
        } finally {
            bridge.stop()
            scope.cancel()
        }
    }

    @Test
    fun mainActivityKeepScreenOnForPlayerAndHeroBoundsCap32Bit1080p() {
        val longPlayer = RemoteState.LongPlayer(live = false, returnTo = RemoteState.BrowseContent)
        assertTrue(
            shouldKeepScreenOnForPlayer(
                sleepExpired = false,
                remote = longPlayer,
                isPlaying = true,
                buffering = false,
            ),
        )
        assertFalse(
            shouldKeepScreenOnForPlayer(
                sleepExpired = false,
                remote = longPlayer,
                isPlaying = false,
                buffering = false,
            ),
        )
        assertFalse(
            shouldKeepScreenOnForPlayer(
                sleepExpired = true,
                remote = longPlayer,
                isPlaying = true,
                buffering = false,
            ),
        )

        assertEquals(960 to 540, heroBackdropDecodeBounds(is64Bit = false, displayWidthPx = 3840))
        assertEquals(960 to 540, heroBackdropDecodeBounds(is64Bit = true, displayWidthPx = 1920))
        assertEquals(1280 to 720, heroBackdropDecodeBounds(is64Bit = true, displayWidthPx = 3840))

        val req = coverRequest(
            app,
            "http://127.0.0.1:8111/api/v1/image?source=bili&url=https%3A%2F%2Fi0.hdslb.com%2Fa.jpg",
            960,
            540,
            crossfade = false,
        ) as ImageRequest
        assertEquals(Transition.Factory.NONE, req.transitionFactory)
    }
}
