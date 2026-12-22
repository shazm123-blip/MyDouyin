package dev.margbug.mydouyin.tv.ui

import androidx.lifecycle.viewModelScope
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.player.DANMAKU_MIN_FRAME_INTERVAL_MS
import dev.margbug.mydouyin.tv.player.DANMAKU_SHADOW_BLUR_RADIUS
import dev.margbug.mydouyin.tv.player.DANMAKU_TEXT_MEASURER_CACHE_SIZE
import dev.margbug.mydouyin.tv.player.shortProgressPollIntervalMs
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.cancel
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowLooper

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28])
class AuditPerfP1Test {
    @Test
    fun coreClientStreamsJsonAndHandlesEmpty2xxBody() = runBlocking {
        val server = MockWebServer()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse = when (request.requestUrl?.encodedPath) {
                "/api/v1/companion/discover" -> MockResponse()
                    .setResponseCode(200)
                    .setBody("""{"peers":[{"id":"p1","name":"Mac","host":"192.168.1.2","port":8787}]}""")
                "/api/v1/companion/status" -> MockResponse()
                    .setResponseCode(200)
                    .setBody("")
                else -> MockResponse().setResponseCode(404).setBody("""{"error":{"code":"not_found","message":"missing"}}""")
            }
        }
        server.start()
        try {
            val client = CoreClient(CoreEndpoint(apiBaseUrl = server.url("/").toString().trimEnd('/'), token = "tok"))
            try {
                val peers = client.discoverCompanions()
                assertEquals(1, peers.size)
                assertEquals("Mac", peers[0].name)

                val status = client.companionStatus()
                assertEquals(false, status.paired)
            } finally {
                client.close()
            }
        } finally {
            server.shutdown()
        }
    }

    @Test
    fun discoverCompanionsCancelsWhenLeavingPageOrStopping() {
        val started = CountDownLatch(1)
        val releaseServer = CountDownLatch(1)
        val server = MockWebServer()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                if (request.requestUrl?.encodedPath == "/api/v1/companion/discover") {
                    started.countDown()
                    releaseServer.await(5, TimeUnit.SECONDS)
                    return MockResponse().setResponseCode(200).setBody("""{"peers":[]}""")
                }
                return MockResponse().setResponseCode(200).setBody("{}")
            }
        }
        server.start()
        val app = RuntimeEnvironment.getApplication()
        if (app.applicationInfo.nativeLibraryDir == null) app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        val vm = AppViewModel(app, runtimeLifecycle = TvRuntimeLifecycle({}, {}))
        try {
            val client = CoreClient(CoreEndpoint(apiBaseUrl = server.url("/").toString().trimEnd('/'), token = "tok"))
            val clientField = AppViewModel::class.java.getDeclaredField("client")
            clientField.isAccessible = true
            clientField.set(vm, client)

            val jobField = AppViewModel::class.java.getDeclaredField("discoverJob")
            jobField.isAccessible = true

            vm.showPage(Page.COMPANION)
            vm.discoverCompanions()
            assertTrue("discover request did not reach server", started.await(3, TimeUnit.SECONDS))
            val activeJob = jobField.get(vm) as kotlinx.coroutines.Job
            assertTrue(activeJob.isActive)

            // Leaving the Companion page must immediately cancel the discovery coroutine & release MulticastLock.
            vm.showPage(Page.HUB)
            ShadowLooper.idleMainLooper()
            assertTrue(activeJob.isCancelled)

            // Starting discovery again and backgrounding (onStop) must also cancel it.
            vm.discoverCompanions()
            val secondJob = jobField.get(vm) as kotlinx.coroutines.Job
            vm.onStop()
            ShadowLooper.idleMainLooper()
            assertTrue(secondJob.isCancelled)

            client.close()
        } finally {
            releaseServer.countDown()
            vm.viewModelScope.cancel()
            AppViewModel::class.java.getDeclaredMethod("onCleared").apply {
                isAccessible = true
                invoke(vm)
            }
            server.shutdown()
        }
    }

    @Test
    fun shortProgressAndDanmakuAndMarqueeP1BudgetsHold() {
        assertEquals(1_000L, shortProgressPollIntervalMs(interactive = false))
        assertEquals(250L, shortProgressPollIntervalMs(interactive = true))
        assertEquals(0f, DANMAKU_SHADOW_BLUR_RADIUS)
        assertTrue(DANMAKU_TEXT_MEASURER_CACHE_SIZE <= 64)
        assertTrue(DANMAKU_MIN_FRAME_INTERVAL_MS >= 15L)
        assertTrue(TV_MARQUEE_ITERATIONS in 1..5)
    }
}
