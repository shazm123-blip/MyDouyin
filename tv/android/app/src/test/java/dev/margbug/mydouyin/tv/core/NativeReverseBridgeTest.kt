package dev.margbug.mydouyin.tv.core

import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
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
