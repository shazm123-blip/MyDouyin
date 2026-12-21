package dev.margbug.mydouyin.tv.ui

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.platform.ViewRootForTest
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.SemanticsNodeInteraction
import androidx.compose.ui.test.junit4.v2.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.unit.dp
import androidx.core.view.drawToBitmap
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.image.CoverImages
import dev.margbug.mydouyin.tv.ui.theme.TvColors
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okio.Buffer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import org.robolectric.shadows.ShadowLooper

// Legacy Compose's captureToImage waits for a window redraw on Robolectric's paused main looper.
internal fun SemanticsNodeInteraction.renderedPixel(x: Int, y: Int): Color {
    val node = fetchSemanticsNode()
    val bitmap = (node.root as ViewRootForTest).view.drawToBitmap()
    val bounds = node.boundsInRoot
    return Color(bitmap.getPixel(bounds.left.toInt() + x, bounds.top.toInt() + y))
}

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28])
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class CoverFallbackTest {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()

    @Test fun coverKeysIgnoreCoreRestartAndClockRolloverButSeparateFormat() {
        val key = "b".repeat(64)
        val url = "http://127.0.0.1:8888/api/v1/image?ck=$key&cover=123&token=secret"
        val previous = requireNotNull(stableCoverKey(url))
        assertEquals(previous, stableCoverKey(url.replace(":8888", ":7777").replace("secret", "new")))
        org.junit.Assert.assertNotEquals(previous, stableCoverKey("$url&format=jpeg"))
        assertNull(stableCoverKey(url.replace("127.0.0.1", "example.com")))
        assertNull(stableCoverKey(url.replace(key, "untrusted")))
    }

    @Test fun onlyCoreImagesGetOneJpegRetry() {
        val url = "/api/v1/image?source=hongguo&url=https%3A%2F%2Fcdn.test%2Fa%3Fformat%3Djpeg"
        val retry = requireNotNull(jpegFallbackCoverUrl(url))
        assertEquals("$url&format=jpeg", retry)
        assertNull(jpegFallbackCoverUrl(retry))
        assertNull(jpegFallbackCoverUrl("$url&format=JPG&size=2"))
        assertNull(jpegFallbackCoverUrl("https://cdn.test/cover.heic"))
    }

    @Test fun loaderRetiresLegacyCoverCache() {
        val context = compose.activity
        val old = context.cacheDir.resolve("covers")
        old.mkdirs()
        old.resolve("poster.heic").writeText("stale")
        val client = CoreClient(CoreEndpoint(apiBaseUrl = "http://127.0.0.1/"))
        val loader = CoverImages.loader(context, client)
        try {
            assertEquals("covers-v2", loader.diskCache?.directory?.name)
            compose.waitUntil(5_000) { !old.exists() }
        } finally {
            loader.shutdown()
        }
    }

    @Test fun sharedPreviewDisplaysFromCoreWithoutCoilDiskCopy() {
        // Decode and render this JPEG on API 28 without the optional AndroidX EXIF reader.
        assertThrows(ClassNotFoundException::class.java) {
            Class.forName("androidx.exifinterface.media.ExifInterface")
        }
        MockWebServer().use { server ->
            server.start()
            val client = CoreClient(CoreEndpoint(apiBaseUrl = server.url("/").toString()))
            val loader = CoverImages.loader(compose.activity, client)
            try {
                val path = "/api/v1/image?cache=thumb-v1&ck=" + "b".repeat(64) + "&preview=1"
                val jpeg = Buffer()
                Bitmap.createBitmap(64, 64, Bitmap.Config.ARGB_8888).apply {
                    eraseColor(Color.Green.toArgb())
                    compress(Bitmap.CompressFormat.JPEG, 95, jpeg.outputStream())
                }
                server.enqueue(MockResponse().setHeader("Content-Type", "image/jpeg").setBody(jpeg))
                val disk = requireNotNull(loader.diskCache)
                val initialBytes = disk.size
                compose.setContent {
                    CompositionLocalProvider(LocalImageLoader provides loader) {
                        Cover(server.url(path).toString(), Modifier.size(48.dp).testTag("shared"))
                    }
                }
                val node = compose.onNodeWithTag("shared")
                compose.waitUntil(5_000) {
                    ShadowLooper.idleMainLooper()
                    val pixel = node.renderedPixel(10, 10)
                    pixel.green > 0.95f && pixel.red < 0.05f && pixel.blue < 0.05f
                }
                assertEquals(1, server.requestCount)
                assertEquals(path, server.takeRequest().path)
                assertEquals(initialBytes, disk.size)
            } finally {
                loader.shutdown()
            }
        }
    }

    @Test fun failedCoverRetriesOnceAndDisplaysJpeg() {
        MockWebServer().use { server ->
            server.start()
            val client = CoreClient(CoreEndpoint(apiBaseUrl = server.url("/").toString()))
            val loader = CoverImages.loader(compose.activity, client)
            val path = "/api/v1/image?source=hongguo&url=https%3A%2F%2Fcdn.test%2Fcover.heic"
            val url = server.url(path).toString()
            val jpeg = Buffer()
            Bitmap.createBitmap(16, 16, Bitmap.Config.ARGB_8888).apply {
                eraseColor(Color.Green.toArgb())
                compress(Bitmap.CompressFormat.JPEG, 95, jpeg.outputStream())
            }
            var placeholder = Color.Unspecified
            val supported = CoverImages.heifSupported.getAndSet(true)
            try {
                val truncated = Buffer().writeInt(24).writeUtf8("ftypheic")
                server.enqueue(MockResponse().setHeader("Content-Type", "image/heic").setBody(truncated))
                compose.setContent {
                    placeholder = TvColors.surfaceHigh
                    CompositionLocalProvider(LocalImageLoader provides loader) {
                        Cover(url, Modifier.size(48.dp).testTag("cover"))
                    }
                }
                compose.waitUntil(5_000) {
                    ShadowLooper.idleMainLooper()
                    server.requestCount >= 2
                }
                val first = server.takeRequest()
                val retry = server.takeRequest()
                assertEquals(path, first.path)
                assertEquals("image/heic,image/heif,image/webp,image/jpeg,image/png;q=0.9", first.getHeader("Accept"))
                assertEquals("$path&format=jpeg", retry.path)
                assertEquals("image/webp,image/jpeg,image/png;q=0.9", retry.getHeader("Accept"))
                val node = compose.onNodeWithTag("cover")
                assertEquals(placeholder, node.renderedPixel(10, 10))
                server.enqueue(MockResponse().setHeader("Content-Type", "image/jpeg").setBody(jpeg))
                compose.waitUntil(5_000) {
                    ShadowLooper.idleMainLooper()
                    val pixel = node.renderedPixel(10, 10)
                    pixel.green > 0.95f && pixel.red < 0.05f && pixel.blue < 0.05f
                }
                assertEquals(2, server.requestCount)
            } finally {
                loader.shutdown()
                CoverImages.heifSupported.set(supported)
                CoverImages.consecutiveHeifFailures.set(0)
            }
        }
    }

    @Test fun transientHeifFailureDoesNotDisableHeifUntilThreshold() {
        val prevSupported = CoverImages.heifSupported.getAndSet(true)
        val prevFailures = CoverImages.consecutiveHeifFailures.getAndSet(0)
        try {
            CoverImages.recordHeifFailure(IllegalStateException("corrupt-1"))
            org.junit.Assert.assertTrue("single corrupt image must not disable HEIF", CoverImages.heifSupported.get())
            CoverImages.recordHeifFailure(IllegalStateException("corrupt-2"))
            org.junit.Assert.assertTrue("two failures below threshold must keep HEIF enabled", CoverImages.heifSupported.get())
            // A successful HEIF decode resets consecutive failure counter.
            CoverImages.recordHeifSuccess()
            assertEquals(0, CoverImages.consecutiveHeifFailures.get())
            // Reaching threshold disables HEIF process-wide.
            repeat(CoverImages.HEIF_DISABLE_THRESHOLD) {
                CoverImages.recordHeifFailure(IllegalStateException("broken-$it"))
            }
            org.junit.Assert.assertFalse("consecutive failures at threshold should disable HEIF", CoverImages.heifSupported.get())
        } finally {
            CoverImages.heifSupported.set(prevSupported)
            CoverImages.consecutiveHeifFailures.set(prevFailures)
        }
    }
}
