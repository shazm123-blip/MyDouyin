package dev.margbug.mydouyin.tv.core

import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.cancel
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@OptIn(ExperimentalCoroutinesApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28])
class NativeReverseBridgeTest {
    @Test fun websocketBoundsCallsKeepsControlSlotAndCancelsAllFramesOnPause() {
        val entered = CountDownLatch(6)
        val cancelled = CountDownLatch(6)
        val busy = CountDownLatch(1)
        val control = CountDownLatch(1)
        val count = AtomicInteger()
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
        MockWebServer().use { server ->
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    if (request.path != "/api/v1/native/bridge") return MockResponse().setBody("{}")
                    return MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                        override fun onOpen(webSocket: WebSocket, response: Response) {
                            repeat(7) { webSocket.send("""{"id":"$it","method":"/spider/call"}""") }
                            webSocket.send("""{"id":"cancel","method":"/spider/cancel"}""")
                        }

                        override fun onMessage(webSocket: WebSocket, text: String) {
                            val reply = CoreJson.decodeFromString(BridgeResponse.serializer(), text)
                            if (reply.id == "6" && reply.error.contains("busy")) busy.countDown()
                            if (reply.id == "cancel" && reply.error.isEmpty()) control.countDown()
                        }
                    })
                }
            }
            server.start()
            val client = CoreClient(CoreEndpoint(server.url("/").toString(), token = "tok"))
            val bridge = NativeReverseBridge(RuntimeEnvironment.getApplication(), client, scope) {
                object : NativeReverseBridge.SpiderHandle {
                    override suspend fun handle(request: BridgeRequest): JsonElement {
                        if (request.method == "/spider/cancel") return JsonPrimitive("ok")
                        count.incrementAndGet()
                        entered.countDown()
                        try {
                            awaitCancellation()
                        } finally {
                            cancelled.countDown()
                        }
                    }
                    override fun close() = Unit
                }
            }
            try {
                bridge.setLocalT3(true)
                bridge.start()
                assertTrue(entered.await(5, TimeUnit.SECONDS))
                assertTrue(busy.await(5, TimeUnit.SECONDS))
                assertTrue(control.await(5, TimeUnit.SECONDS))
                bridge.pause()
                assertTrue(cancelled.await(5, TimeUnit.SECONDS))
                assertEquals(6, count.get())
                assertFalse(bridge.isSpiderProcessActive)
            } finally {
                bridge.stop()
                scope.cancel()
            }
        }
    }

    @Test fun staleFrameCannotRecreateDexWhilePausedOrAfterResume() = runTest {
        val client = CoreClient(CoreEndpoint("http://127.0.0.1:1", token = "tok"))
        var created = 0
        val bridge = NativeReverseBridge(RuntimeEnvironment.getApplication(), client, backgroundScope) {
            created++
            FakeSpider()
        }
        bridge.setLocalT3(true)
        val frame = CoreJson.encodeToString(BridgeRequest.serializer(), BridgeRequest(id = "1", method = "/spider/call"))
        val stale = bridge.generation
        bridge.handle(frame, stale)
        assertEquals(1, created)
        bridge.pause()
        bridge.handle(frame)
        assertFalse(bridge.isSpiderProcessActive)
        bridge.resume()
        bridge.handle(frame, stale)
        assertFalse(bridge.isSpiderProcessActive)
        assertEquals(1, created)
        bridge.handle(frame, bridge.generation)
        assertEquals(2, created)
        bridge.stop()
    }

    private class FakeSpider : NativeReverseBridge.SpiderHandle {
        var calls = 0
        var closed = false
        override suspend fun handle(request: BridgeRequest): JsonElement {
            calls++
            return JsonObject(mapOf("ok" to JsonPrimitive(true)))
        }
        override fun close() {
            closed = true
        }
    }

    @Test
    fun rejectsWebViewEvalImmediately() = runTest {
        val ctx = RuntimeEnvironment.getApplication()
        val client = CoreClient(CoreEndpoint("http://127.0.0.1:1", "http://127.0.0.1:2", token = "tok"))
        val bridge = NativeReverseBridge(ctx, client, backgroundScope)

        val frame = CoreJson.encodeToString(
            BridgeRequest.serializer(),
            BridgeRequest(id = "w1", method = "webview.eval"),
        )
        val raw = bridge.handle(frame)
        val resp = CoreJson.decodeFromString(BridgeResponse.serializer(), raw)
        assertEquals("w1", resp.id)
        assertTrue(resp.error.contains("0 WebView"))
    }

    @Test
    fun spiderStartsLazilyAndReclaimsWhenLeavingTvbox() = runTest {
        val ctx = RuntimeEnvironment.getApplication()
        val client = CoreClient(CoreEndpoint("http://127.0.0.1:1", "http://127.0.0.1:2", token = "tok"))
        val created = mutableListOf<FakeSpider>()
        val bridge = NativeReverseBridge(
            context = ctx,
            client = client,
            scope = backgroundScope,
            idleReclaimMs = 60_000L,
            spiderFactory = { FakeSpider().also(created::add) },
        )

        bridge.setLocalT3(true)
        assertFalse("Spider must not start until actually invoked", bridge.isSpiderProcessActive)
        assertEquals(0, created.size)

        bridge.notifyActiveMode(Mode.TVBOX)
        val callFrame = CoreJson.encodeToString(
            BridgeRequest.serializer(),
            BridgeRequest(id = "s1", method = "/spider/call"),
        )
        val resp = CoreJson.decodeFromString(BridgeResponse.serializer(), bridge.handle(callFrame))
        assertEquals("", resp.error)
        assertTrue(bridge.isSpiderProcessActive)
        assertEquals(1, created.size)
        assertEquals(1, created[0].calls)

        // Switching away from TVBox schedules reclaim after 60s.
        bridge.notifyActiveMode(Mode.BILI)
        advanceTimeBy(30_000L)
        runCurrent()
        assertTrue(bridge.isSpiderProcessActive)
        assertFalse(created[0].closed)

        advanceTimeBy(30_001L)
        runCurrent()
        assertFalse("Spider must be reclaimed after idle timeout", bridge.isSpiderProcessActive)
        assertTrue(created[0].closed)
    }
}
