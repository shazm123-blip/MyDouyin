package dev.margbug.mydouyin.tv.ui

import coil3.request.ImageRequest
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.image.CoverImages
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28])
class SharedThumbnailTest {
    @Test fun secondaryWarmSkipsPrivateCoversAndCachesPublicBytesWithoutDecoding() = runBlocking {
        val ctx = RuntimeEnvironment.getApplication()
        MockWebServer().use { server ->
            server.start()
            val client = CoreClient(CoreEndpoint(apiBaseUrl = server.url("/").toString(), token = "tok"))
            val loader = CoverImages.loader(ctx, client)
            try {
                val card = MediaCard(Mode.BILI, "42", cover = "https://i.example.org/a.jpg")
                val private = card.copy(cover = card.cover + "?token=credential")
                server.enqueue(MockResponse().setHeader("Content-Type", "image/jpeg").setBody("not decodable"))
                assertFalse(prepareCover(ctx, loader, client, private, memoryWrite = false))
                assertEquals(0, server.requestCount)
                assertTrue(prepareCover(ctx, loader, client, card, memoryWrite = false))
                assertEquals(1, server.requestCount)
                assertTrue(checkNotNull(loader.diskCache).size > 0)
                assertEquals(0L, checkNotNull(loader.memoryCache).size)
            } finally {
                loader.shutdown()
            }
        }
    }

    @Test fun onlyLocalVideoThumbnailsUseCoreStorage() {
        val key = "d".repeat(64)
        val live = "http://127.0.0.1:8111/api/v1/image?cache=thumb-v1&ck=$key&token=new"
        val preview = "$live&preview=1"
        val identity = requireNotNull(coverIdentity(live))
        assertEquals("thumb:cover:auto:$key", identity.requestKey())
        assertEquals(identity.requestKey(), coverIdentity(preview)?.requestKey())
        assertNotEquals(identity.requestKey(), coverIdentity("$live&format=jpeg")?.requestKey())
        assertNotEquals(identity.requestKey(), coverIdentity("cached-cover:$key")?.requestKey())
        assertEquals("live", coreThumbnailMode(live))
        assertEquals("preview", coreThumbnailMode(preview))
        assertNull(coreThumbnailMode(live.replace("127.0.0.1", "cdn.test")))
        assertNull(coreThumbnailMode(live.replace(key, "bad")))
        assertNull(coreThumbnailMode(live.replace("thumb-v1", "legacy")))
        assertNull(jpegFallbackCoverUrl(preview))
        assertNotNull(jpegFallbackCoverUrl(live))
    }

    @Test fun previewAndPreloadedMemoryKeysAlignWithLiveCard() {
        assertEquals("m", coverMemoryBucket(0, 0, speculative = true))
        assertEquals("m", coverMemoryBucket(320, 180, speculative = false))
        assertEquals("m", coverMemoryBucket(640, 360, speculative = false))
        assertEquals("l", coverMemoryBucket(1280, 720, speculative = false))
        assertEquals("orig", coverMemoryBucket(0, 0, speculative = false))
    }

    @Test fun mediaCardDecodeBoundsMatchWarmupMemoryKeyAcrossAllModes() {
        val ctx = RuntimeEnvironment.getApplication()
        val digest = "a".repeat(64)
        for (aspect in Aspect.entries) {
            val (w, h) = cardCoverDecodeBounds(aspect)
            assertEquals("m", coverMemoryBucket(w, h, speculative = false))
            for (source in listOf(Mode.BILI, Mode.YOUTUBE, Mode.HONGGUO, Mode.RENREN, Mode.DONGPIAN)) {
                val url = "http://127.0.0.1:8111/api/v1/image?cache=thumb-v1&source=${source.id}&cover=123&ck=$digest&token=t"
                val warm = coverRequest(ctx, url, 0, 0, speculative = true) as ImageRequest
                val live = coverRequest(ctx, url, w, h, speculative = false) as ImageRequest
                assertEquals("warmup and live card memoryCacheKey must match for ${source.id}/$aspect", warm.memoryCacheKey, live.memoryCacheKey)
            }
        }
    }

    @Test fun prepareCoverLocalOnlyKeepsPublicPosterCoverParamAndDropsRepair() = runBlocking {
        val ctx = RuntimeEnvironment.getApplication()
        MockWebServer().use { server ->
            server.start()
            val base = server.url("/").toString().trimEnd('/')
            val client = CoreClient(CoreEndpoint(apiBaseUrl = base, token = "tok"))
            val loader = CoverImages.loader(ctx, client)
            try {
                val digest = "c".repeat(64)
                val coverUrl = "$base/api/v1/image?cache=thumb-v1&source=hongguo&cover=98765&ck=$digest&url=https%3A%2F%2Fcdn.test%2Fa.jpg&repair=1&token=tok"
                val card = MediaCard(id = "98765", source = Mode.HONGGUO, title = "Drama", cover = coverUrl)
                server.enqueue(MockResponse().setResponseCode(404))
                prepareCover(ctx, loader, client, card, localOnly = true)
                val req = server.takeRequest()
                val reqUrl = requireNotNull(req.requestUrl)
                assertEquals("1", reqUrl.queryParameter("preview"))
                assertEquals("hongguo", reqUrl.queryParameter("source"))
                assertEquals("98765", reqUrl.queryParameter("cover"))
                assertEquals(digest, reqUrl.queryParameter("ck"))
                assertNull(reqUrl.queryParameter("url"))
                assertNull(reqUrl.queryParameter("repair"))
            } finally {
                loader.shutdown()
            }
        }
    }

    @Test fun visibleCoverCanRepairAfterLocalMissWithTheSameCacheKey() = runBlocking {
        val ctx = RuntimeEnvironment.getApplication()
        MockWebServer().use { server ->
            server.start()
            val base = server.url("/").toString().trimEnd('/')
            val client = CoreClient(CoreEndpoint(apiBaseUrl = base, token = "tok"))
            val loader = CoverImages.loader(ctx, client)
            try {
                val digest = "d".repeat(64)
                val raw = "$base/api/v1/image?cache=thumb-v1&preview=1&ck=$digest&token=tok"
                val card = MediaCard(Mode.BILI, "BV1xx411c7mD", cover = raw)
                server.enqueue(MockResponse().setResponseCode(404))
                assertFalse(prepareCover(ctx, loader, client, card, localOnly = true))
                val local = requireNotNull(server.takeRequest().requestUrl)
                assertNull(local.queryParameter("repair"))
                assertEquals("1", local.queryParameter("prefetch"))

                val display = client.displayCoverUrl(card)
                assertEquals(coverIdentity(raw)?.requestKey(), coverIdentity(display)?.requestKey())
                server.enqueue(MockResponse().setResponseCode(404))
                loader.execute(coverRequest(ctx, display, 640, 360) as ImageRequest)
                val request = server.takeRequest()
                assertEquals("Bearer tok", request.getHeader("Authorization"))
                val url = requireNotNull(request.requestUrl)
                assertEquals(card.id, url.queryParameter("cover"))
                assertEquals("1", url.queryParameter("repair"))
                assertNull(url.queryParameter("prefetch"))
                assertEquals(2, server.requestCount)
            } finally {
                loader.shutdown()
            }
        }
    }

    @Test fun nonCkLoopbackUrlsNeverPersistTokensAndAlignPrefetchMemoryKey() {
        val ctx = RuntimeEnvironment.getApplication()
        val unsignedLive = "http://127.0.0.1:8111/api/v1/image?source=youtube&url=https%3A%2F%2Fyt3.ggpht.com%2Favatar.jpg&token=tok1"
        val unsignedPrefetch = "http://127.0.0.1:9222/api/v1/image?source=youtube&url=https%3A%2F%2Fyt3.ggpht.com%2Favatar.jpg&token=tok2&prefetch=1"
        val liveReq = coverRequest(ctx, unsignedLive, 320, 180, speculative = false) as ImageRequest
        val warmReq = coverRequest(ctx, unsignedPrefetch, 0, 0, speculative = true) as ImageRequest
        assertEquals(liveReq.memoryCacheKey, warmReq.memoryCacheKey)
        assertNotNull(liveReq.diskCacheKey)
        assertEquals(liveReq.diskCacheKey, warmReq.diskCacheKey)
        assertFalse(liveReq.diskCacheKey!!.contains("tok1"))
        assertFalse(liveReq.diskCacheKey!!.contains("8111"))

        val signed = "http://127.0.0.1:8111/api/v1/image?source=hongguo&url=https%3A%2F%2Fcdn.test%2Fa.jpg%3Fx-expires%3D12345&token=tok1"
        val signedReq = coverRequest(ctx, signed, 320, 180, speculative = false) as ImageRequest
        assertEquals(coil3.request.CachePolicy.DISABLED, signedReq.diskCachePolicy)
        assertNull(signedReq.diskCacheKey)
    }

    @Test fun hongguoWarmupUsesPortraitPosterBounds() = runBlocking {
        val ctx = RuntimeEnvironment.getApplication()
        val digest = "e".repeat(64)
        val url = "http://127.0.0.1:8111/api/v1/image?cache=thumb-v1&source=hongguo&cover=42&ck=$digest&token=t"
        val warm = coverRequest(ctx, url, 0, 0, speculative = true) as ImageRequest
        assertEquals(coil3.size.Size(480, 640), warm.sizeResolver.size())
    }
}
