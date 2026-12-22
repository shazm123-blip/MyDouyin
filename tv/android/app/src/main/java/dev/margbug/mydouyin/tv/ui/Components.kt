package dev.margbug.mydouyin.tv.ui

import android.app.UiModeManager
import android.content.Context
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.graphics.Bitmap
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.basicMarquee
import androidx.compose.foundation.border
import androidx.compose.foundation.gestures.BringIntoViewSpec
import androidx.compose.foundation.gestures.LocalBringIntoViewSpec
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.waitForUpOrCancellation
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.LazyGridScope
import androidx.compose.foundation.lazy.grid.LazyGridState
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.rememberLazyGridState
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.zIndex
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ColorFilter
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.FilterQuality
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.PointerEventTimeoutCancellationException
import androidx.compose.ui.input.pointer.PointerEventType
import androidx.compose.ui.input.pointer.PointerType
import androidx.compose.ui.input.pointer.isPrimaryPressed
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.hideFromAccessibility
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.TextMeasurer
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.coerceAtMost
import androidx.compose.ui.unit.dp
import androidx.tv.material3.Border
import androidx.tv.material3.ClickableSurfaceDefaults
import androidx.tv.material3.Glow
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Surface
import androidx.tv.material3.Text
import coil3.ImageLoader
import coil3.compose.AsyncImage
import coil3.request.CachePolicy
import coil3.request.ImageRequest
import coil3.request.crossfade
import coil3.size.Precision
import java.security.MessageDigest
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import com.google.zxing.BarcodeFormat
import com.google.zxing.EncodeHintType
import com.google.zxing.qrcode.QRCodeWriter
import com.google.zxing.qrcode.decoder.ErrorCorrectionLevel
import dev.margbug.mydouyin.tv.core.Aspect
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ModeInfo
import dev.margbug.mydouyin.tv.core.isDynamicPostCard
import dev.margbug.mydouyin.tv.ui.theme.LocalAccent
import dev.margbug.mydouyin.tv.ui.theme.TvColors
import dev.margbug.mydouyin.tv.ui.theme.TvDims
import dev.margbug.mydouyin.tv.ui.theme.accentOf

/** The TV app defaults to remote navigation. Touch layouts can opt out in a subtree. */
val LocalIsTv = staticCompositionLocalOf { true }

/**
 * Cached `Settings.Global.ANIMATOR_DURATION_SCALE == 0f` provided once by [AppRoot]
 * off the main thread so list cards and buttons never run synchronous Binder IPC
 * during composition. `null` falls back to reading once per subtree in isolated tests.
 */
val LocalReducedMotion = staticCompositionLocalOf<Boolean?> { null }

internal fun readReducedMotionSetting(context: Context): Boolean =
    runCatching {
        android.provider.Settings.Global.getFloat(
            context.contentResolver,
            android.provider.Settings.Global.ANIMATOR_DURATION_SCALE,
            1f,
        ) == 0f
    }.getOrDefault(false)

/** Shared TextMeasurer provided at [AppRoot] so focused cards/pills reuse one measurer. */
val LocalTextMeasurer = staticCompositionLocalOf<TextMeasurer?> { null }

/** Finite marquee repeat count so idle focused cards stop animating and let the TV panel rest. */
internal const val TV_MARQUEE_ITERATIONS = 3

/**
 * Maximum number of ahead-of-viewport cards allowed to decode bitmaps into Coil's
 * memory cache. Tightened on 32-bit TVs so speculative warmup never evicts visible
 * covers from the 8–16 MiB memory cache.
 */
internal fun catalogTailMemoryWriteBudget(is64Bit: Boolean): Int = if (is64Bit) 12 else 4

internal fun is64BitProcess(): Boolean =
    runCatching { android.os.Process.is64Bit() }.getOrDefault(true)

internal fun Context.hasTouchscreen(): Boolean = packageManager.hasSystemFeature(PackageManager.FEATURE_TOUCHSCREEN)

/** Device capabilities determine theme and reader defaults independently of the UI layout. */
internal fun detectIsTvDevice(
    uiModeType: Int?,
    hasTouchscreen: Boolean,
    hasLeanback: Boolean,
    hasTelevisionFeature: Boolean,
): Boolean =
    uiModeType == Configuration.UI_MODE_TYPE_TELEVISION ||
        hasLeanback ||
        hasTelevisionFeature ||
        !hasTouchscreen

@Suppress("DEPRECATION")
internal fun detectIsTvDevice(context: Context): Boolean {
    val pm = context.packageManager
    val mode = (context.getSystemService(Context.UI_MODE_SERVICE) as? UiModeManager)?.currentModeType
    return detectIsTvDevice(
        uiModeType = mode,
        hasTouchscreen = context.hasTouchscreen(),
        hasLeanback = pm.hasSystemFeature(PackageManager.FEATURE_LEANBACK),
        hasTelevisionFeature = pm.hasSystemFeature(PackageManager.FEATURE_TELEVISION),
    )
}

/** Coil loader bound to the running core; null until the core is up. */
val LocalImageLoader = staticCompositionLocalOf<ImageLoader?> { null }

/** Turns a card's cover into the URL to load (through the core's image proxy). */
val LocalCoverUrl = staticCompositionLocalOf<(MediaCard) -> String> { { it.cover } }

/**
 * TV pivot scrolling: the focused child is anchored [fraction] into the viewport
 * instead of hugging the edge, so the next items stay visible.
 */
@OptIn(ExperimentalFoundationApi::class)
class PivotSpec(private val fraction: Float) : BringIntoViewSpec {
    override fun calculateScrollDistance(offset: Float, size: Float, containerSize: Float): Float {
        val target = containerSize * fraction - size / 2f
        val wanted = offset - target.coerceAtLeast(0f)
        // Small items near the start stay put rather than jittering.
        return if (offset >= 0 && offset + size <= containerSize && kotlin.math.abs(wanted) < size / 4) 0f else wanted
    }
}

internal const val DEFAULT_TV_PIVOT = 0.4f

/** Provides a remembered [PivotSpec] via [LocalBringIntoViewSpec] for TV focus scrolling. */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun TvPivotScope(
    pivot: Float = DEFAULT_TV_PIVOT,
    content: @Composable () -> Unit,
) {
    val spec = remember(pivot) { PivotSpec(pivot) }
    CompositionLocalProvider(LocalBringIntoViewSpec provides spec, content = content)
}

/** TV-focused [LazyColumn] wrapped in [TvPivotScope]. */
@Composable
fun TvPivotColumn(
    modifier: Modifier = Modifier,
    state: LazyListState = rememberLazyListState(),
    contentPadding: PaddingValues = PaddingValues(0.dp),
    verticalArrangement: Arrangement.Vertical = Arrangement.Top,
    horizontalAlignment: Alignment.Horizontal = Alignment.Start,
    pivot: Float = DEFAULT_TV_PIVOT,
    content: LazyListScope.() -> Unit,
) {
    TvPivotScope(pivot) {
        LazyColumn(
            modifier = modifier,
            state = state,
            contentPadding = contentPadding,
            verticalArrangement = verticalArrangement,
            horizontalAlignment = horizontalAlignment,
            content = content,
        )
    }
}

/** TV-focused [LazyRow] wrapped in [TvPivotScope]. */
@Composable
fun TvPivotRow(
    modifier: Modifier = Modifier,
    state: LazyListState = rememberLazyListState(),
    contentPadding: PaddingValues = PaddingValues(0.dp),
    horizontalArrangement: Arrangement.Horizontal = Arrangement.Start,
    verticalAlignment: Alignment.Vertical = Alignment.Top,
    pivot: Float = 0.2f,
    content: LazyListScope.() -> Unit,
) {
    TvPivotScope(pivot) {
        LazyRow(
            modifier = modifier,
            state = state,
            contentPadding = contentPadding,
            horizontalArrangement = horizontalArrangement,
            verticalAlignment = verticalAlignment,
            content = content,
        )
    }
}

/** TV-focused [LazyVerticalGrid] wrapped in [TvPivotScope]. */
@Composable
fun TvPivotGrid(
    columns: GridCells,
    modifier: Modifier = Modifier,
    state: LazyGridState = rememberLazyGridState(),
    contentPadding: PaddingValues = PaddingValues(0.dp),
    verticalArrangement: Arrangement.Vertical = Arrangement.Top,
    horizontalArrangement: Arrangement.Horizontal = Arrangement.Start,
    pivot: Float = DEFAULT_TV_PIVOT,
    content: LazyGridScope.() -> Unit,
) {
    TvPivotScope(pivot) {
        LazyVerticalGrid(
            columns = columns,
            modifier = modifier,
            state = state,
            contentPadding = contentPadding,
            verticalArrangement = verticalArrangement,
            horizontalArrangement = horizontalArrangement,
            content = content,
        )
    }
}

/** The standard focusable TV surface: focused, it scales, lightens and wears an unclipped white focus ring. */
@Composable
fun TvSurface(
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    onLongClick: (() -> Unit)? = null,
    shape: RoundedCornerShape = RoundedCornerShape(10.dp),
    container: Color = TvColors.surface,
    focusedContainer: Color = TvColors.focusFill,
    onFocus: ((Boolean) -> Unit)? = null,
    onPointerClick: (() -> Unit)? = null,
    focusScale: Float = TvDims.FOCUS_SCALE,
    content: @Composable BoxScope.() -> Unit,
) {
    var focused by remember { mutableStateOf(false) }
    val focusObserver = Modifier.onFocusChanged {
        focused = it.hasFocus
        onFocus?.invoke(it.hasFocus)
    }
    val accent = LocalAccent.current
    var hovered by remember { mutableStateOf(false) }
    val focus = remember { FocusRequester() }
    val isDark = TvColors.isDark
    val hoverContainer = if ((isDark && focusedContainer.luminance() > 0.5f) || (!isDark && focusedContainer.luminance() < 0.35f)) {
        TvColors.focusFill
    } else {
        focusedContainer
    }
    fun activate(action: () -> Unit) {
        runCatching { focus.requestFocus() }
        action()
    }
    Surface(
        onClick = onClick,
        onLongClick = onLongClick,
        modifier = modifier
            .zIndex(if (focused) 1f else 0f)
            .focusRequester(focus)
            .then(focusObserver)
            .pointerInput(Unit) {
                // Lazy pointer hover tracking: zero idle coroutines launched on D-pad-only TV screens.
                awaitPointerEventScope {
                    while (true) {
                        when (awaitPointerEvent(PointerEventPass.Initial).type) {
                            PointerEventType.Enter -> hovered = true
                            PointerEventType.Exit -> hovered = false
                        }
                    }
                }
            }
            .tvPointerClick(
                onClick = onPointerClick ?: { activate(onClick) },
                onLongClick = onLongClick?.let { action -> { activate(action) } },
            ),
        shape = ClickableSurfaceDefaults.shape(shape),
        colors = ClickableSurfaceDefaults.colors(
            containerColor = if (hovered) hoverContainer else container,
            contentColor = TvColors.text,
            focusedContainerColor = focusedContainer,
            focusedContentColor = if (focusedContainer == TvColors.focusPillFill) TvColors.focusPillText else TvColors.focusText,
            pressedContainerColor = if (focused) focusedContainer else hoverContainer,
            pressedContentColor = if (focused && focusedContainer == TvColors.focusPillFill) TvColors.focusPillText else TvColors.focusText,
        ),
        scale = ClickableSurfaceDefaults.scale(focusedScale = focusScale),
        border = ClickableSurfaceDefaults.border(
            border = if (hovered) Border(BorderStroke(2.dp, accent.copy(alpha = 0.75f)), shape = shape) else Border.None,
            focusedBorder = Border(BorderStroke(TvDims.focusBorder, TvColors.focusRing), inset = 0.dp, shape = shape),
        ),
        glow = ClickableSurfaceDefaults.glow(focusedGlow = Glow.None),
        content = content,
    )
}

// Safely request Compose focus without crashing on composition/layout races.
internal fun FocusRequester.requestFocusSafely(): Boolean =
    runCatching { requestFocus() }.getOrDefault(false)

/** Drawers opened or scrolled this frame need layout before the first attempt. */
internal suspend fun FocusRequester.retryFocus(afterLayout: Boolean = false): Boolean {
    repeat(3) { attempt ->
        if (afterLayout || attempt > 0) withFrameNanos { }
        if (requestFocusSafely()) return true
    }
    return false
}

@Composable
internal fun rememberCoverUrl(card: MediaCard): String {
    val resolve = LocalCoverUrl.current
    return remember(resolve, card) { resolve(card) }
}

// TV Material handles D-pad activation itself. This adds only pointer gestures.
@Composable
internal fun Modifier.tvPointerClick(onClick: () -> Unit, onLongClick: (() -> Unit)? = null): Modifier {
    val click by rememberUpdatedState(onClick)
    val longClick by rememberUpdatedState(onLongClick)
    return pointerInput(onLongClick != null) {
        awaitEachGesture {
            val down = awaitFirstDown()
            if (down.type == PointerType.Mouse && !currentEvent.buttons.isPrimaryPressed) return@awaitEachGesture
            down.consume()
            val up = try {
                if (longClick == null) waitForUpOrCancellation()
                else withTimeout(viewConfiguration.longPressTimeoutMillis) { waitForUpOrCancellation() }
            } catch (_: PointerEventTimeoutCancellationException) {
                longClick?.invoke()
                do {
                    val event = awaitPointerEvent()
                    event.changes.forEach { it.consume() }
                } while (event.changes.any { it.pressed })
                null
            }
            if (up != null) {
                up.consume()
                click()
            }
        }
    }
}

// Only reuse the Core's opaque public thumbnail identity. Keep the JPEG retry
// separate from the original bytes even after a process/port change.
internal data class CoverIdentity(val digest: String, val format: String, val mode: String?) {
    fun stableKey() = "cover:$format:$digest"

    // Core thumbnails have one disk owner. Only share their decoded pixels.
    fun requestKey() = if (mode == null) stableKey() else "thumb:" + stableKey()
}

private fun String.isCoverDigest() = length == 64 && all { it in '0'..'9' || it in 'a'..'f' }

internal fun coverIdentity(url: String): CoverIdentity? =
    coverIdentity(url, if ("ck=" in url && !url.startsWith("cached-cover:")) url.toHttpUrlOrNull() else null)

private fun coverIdentity(url: String, parsed: okhttp3.HttpUrl?): CoverIdentity? {
    if (url.startsWith("cached-cover:")) {
        val digest = url.removePrefix("cached-cover:")
        return if (digest.isCoverDigest()) CoverIdentity(digest, "auto", null) else null
    }
    if ("ck=" !in url) return null
    val proxy = parsed ?: return null
    if (proxy.host != "127.0.0.1" && proxy.host != "localhost" && proxy.host != "::1") return null
    if (proxy.encodedPath != "/api/v1/image" || proxy.username.isNotEmpty() || proxy.password.isNotEmpty()) return null
    val key = proxy.queryParameter("ck") ?: return null
    if (!key.isCoverDigest()) return null
    val format = when (proxy.queryParameter("format")?.lowercase()) {
        "jpeg", "jpg" -> "jpeg"
        else -> "auto"
    }
    val mode = when {
        proxy.queryParameter("cache") != "thumb-v1" -> null
        proxy.queryParameter("preview") == "1" -> "preview"
        else -> "live"
    }
    return CoverIdentity(key, format, mode)
}

internal fun stableCoverKey(url: String): String? = coverIdentity(url)?.stableKey()

internal fun coreThumbnailMode(url: String): String? = coverIdentity(url)?.mode

internal data class NonCkProxyCacheIdentity(
    val memoryKey: String,
    val diskKey: String?,
)

private val SIGNED_UPSTREAM_QUERY_KEYS = setOf(
    "x-expires", "expires", "expire", "exp",
    "x-signature", "signature", "sig", "sign",
    "auth_key", "token", "wssecret",
    "x-amz-signature", "x-oss-signature", "policy",
)

private fun isPublicUpstreamHost(host: String): Boolean {
    val h = host.trim().lowercase().trimEnd('.')
    if (h.isEmpty() || h == "localhost" || h.endsWith(".localhost")) return false
    if (h == "::1" || h == "[::1]" || h == "0.0.0.0") return false
    if (':' in h) {
        val v6 = h.removePrefix("[").removeSuffix("]")
        if (v6 == "::1" || v6 == "::" || v6.startsWith("fe80:") || v6.startsWith("fc") || v6.startsWith("fd")) return false
        return true
    }
    val parts = h.split('.')
    if (parts.size == 4 && parts.all { p -> p.toIntOrNull()?.let { it in 0..255 } == true }) {
        val a = parts[0].toInt()
        val b = parts[1].toInt()
        if (a == 0 || a == 10 || a == 127) return false
        if (a == 169 && b == 254) return false
        if (a == 172 && b in 16..31) return false
        if (a == 192 && b == 168) return false
        if (a == 100 && b in 64..127) return false
        return true
    }
    return '.' in h
}

private val HEX_CHARS = charArrayOf('0', '1', '2', '3', '4', '5', '6', '7', '8', '9', 'a', 'b', 'c', 'd', 'e', 'f')

internal fun ByteArray.toFastHex(): String {
    val out = CharArray(size * 2)
    for (i in indices) {
        val v = this[i].toInt() and 0xFF
        out[i * 2] = HEX_CHARS[v ushr 4]
        out[i * 2 + 1] = HEX_CHARS[v and 0x0F]
    }
    return String(out)
}

private val sha256ThreadLocal = object : ThreadLocal<MessageDigest>() {
    override fun initialValue(): MessageDigest = MessageDigest.getInstance("SHA-256")
}

private fun sha256Hex(input: String): String {
    val md = sha256ThreadLocal.get() ?: MessageDigest.getInstance("SHA-256")
    md.reset()
    return md.digest(input.toByteArray(Charsets.UTF_8)).toFastHex()
}

internal fun nonCkProxyCacheIdentity(url: String): NonCkProxyCacheIdentity? =
    nonCkProxyCacheIdentity(url.toHttpUrlOrNull())

private fun nonCkProxyCacheIdentity(proxy: okhttp3.HttpUrl?): NonCkProxyCacheIdentity? {
    if (proxy == null) return null
    if (proxy.host != "127.0.0.1" && proxy.host != "localhost" && proxy.host != "::1") return null
    if (proxy.username.isNotEmpty() || proxy.password.isNotEmpty()) return null
    if (proxy.encodedPath.startsWith("/api/v1/plugins/")) {
        val key = "plugin-asset:${sha256Hex(proxy.encodedPath)}"
        return NonCkProxyCacheIdentity(memoryKey = key, diskKey = key)
    }
    if (proxy.encodedPath != "/api/v1/image") return null
    if (!proxy.queryParameter("ck").isNullOrEmpty()) return null
    val source = proxy.queryParameter("source").orEmpty()
    val format = when (proxy.queryParameter("format")?.lowercase()) {
        "jpeg", "jpg" -> "jpeg"
        else -> "auto"
    }
    val upstream = proxy.queryParameter("url").orEmpty()
    val canonical = if (upstream.isNotEmpty()) {
        "proxy-v1|$source|$format|$upstream"
    } else {
        val stableParams = proxy.queryParameterNames
            .filterNot { it == "token" || it == "prefetch" }
            .sorted()
            .joinToString("&") { name ->
                proxy.queryParameterValues(name).joinToString(",") { "$name=${it.orEmpty()}" }
            }
        "proxy-v1|$source|$format|$stableParams"
    }
    val digest = sha256Hex(canonical)
    val upstreamUrl = upstream.takeIf {
        it.startsWith("https://", ignoreCase = true) || it.startsWith("http://", ignoreCase = true)
    }?.toHttpUrlOrNull()
    val cacheableUpstream = upstreamUrl != null &&
        upstreamUrl.username.isEmpty() && upstreamUrl.password.isEmpty() &&
        isPublicUpstreamHost(upstreamUrl.host) &&
        upstreamUrl.queryParameterNames.none { it.lowercase() in SIGNED_UPSTREAM_QUERY_KEYS }
    return NonCkProxyCacheIdentity(
        memoryKey = "proxy:$format:$digest",
        diskKey = if (cacheableUpstream) "proxy-cdn:$format:$digest" else null,
    )
}

internal fun jpegFallbackCoverUrl(url: String): String? {
    if (coreThumbnailMode(url) == "preview") return null
    val base = url.substringBefore('#')
    if (!base.substringBefore('?').endsWith("/api/v1/image") || '?' !in base) return null
    val query = base.substringAfter('?')
    if (query.split('&').any { it.equals("format=jpeg", true) || it.equals("format=jpg", true) }) return null
    return base + "&format=jpeg" + url.substring(base.length)
}

internal fun coverMemoryBucket(maxDecodeWidthPx: Int, maxDecodeHeightPx: Int, speculative: Boolean): String {
    val edge = when {
        maxDecodeWidthPx > 0 || maxDecodeHeightPx > 0 -> maxOf(maxDecodeWidthPx, maxDecodeHeightPx)
        speculative -> 640
        else -> 0
    }
    return when {
        edge == 0 -> "orig"
        edge <= 256 -> "s"
        edge <= 640 -> "m"
        else -> "l"
    }
}

internal fun heroBackdropDecodeBounds(
    is64Bit: Boolean = runCatching { android.os.Process.is64Bit() }.getOrDefault(true),
    displayWidthPx: Int = 1920,
): Pair<Int, Int> = if (!is64Bit || displayWidthPx <= 1920) 960 to 540 else 1280 to 720

internal fun galleryPhotoDecodeBounds(
    is64Bit: Boolean = runCatching { android.os.Process.is64Bit() }.getOrDefault(true),
): Pair<Int, Int> = if (is64Bit) 1280 to 1280 else 960 to 960

internal fun coverRequest(
    context: Context, activeUrl: String, maxDecodeWidthPx: Int, maxDecodeHeightPx: Int,
    speculative: Boolean = false,
    memoryWrite: Boolean = true,
    crossfade: Boolean = true,
): Any {
    val preview = activeUrl.startsWith("cached-cover:")
    val parsed = if (preview) null else activeUrl.toHttpUrlOrNull()
    val identity = coverIdentity(activeUrl, parsed)
    val proxyIdentity = if (identity == null) nonCkProxyCacheIdentity(parsed) else null
    val mode = identity?.mode
    val key = identity?.requestKey()
    val sized = maxDecodeWidthPx > 0 && maxDecodeHeightPx > 0
    val sourceParam = parsed?.queryParameter("source")
    val portraitPoster = mode != null && sourceParam == Mode.HONGGUO.id
    val requestData: Any = when {
        preview -> "http://127.0.0.1/preview/$key"
        speculative && mode != null ->
            parsed?.newBuilder()?.setQueryParameter("prefetch", "1")?.build()?.toString()
                ?: "$activeUrl&prefetch=1"
        else -> activeUrl
    }
    return if (!speculative && key == null && proxyIdentity == null && !sized && crossfade) activeUrl else ImageRequest.Builder(context)
        // Use Coil's HTTP disk reader, with network disabled on a preview miss.
        .data(requestData)
        .apply {
            if (!crossfade) crossfade(false)
            if (speculative) {
                size(640, 480).precision(Precision.INEXACT)
                // Persist a validated public digest on the first miss.
                // Transient or unkeyed requests stay read-only.
                if (!preview && key == null && proxyIdentity?.diskKey == null) diskCachePolicy(CachePolicy.READ_ONLY)
            }
            if (!memoryWrite) memoryCachePolicy(CachePolicy.DISABLED)
            if (preview) networkCachePolicy(CachePolicy.DISABLED)
            if (key != null) {
                if (mode != null) diskCachePolicy(CachePolicy.DISABLED) else diskCacheKey(key)
                val bucket = coverMemoryBucket(maxDecodeWidthPx, maxDecodeHeightPx, speculative || portraitPoster)
                memoryCacheKey("$key:$bucket")
            } else if (proxyIdentity != null) {
                if (proxyIdentity.diskKey != null) diskCacheKey(proxyIdentity.diskKey)
                else diskCachePolicy(CachePolicy.DISABLED)
                val bucket = coverMemoryBucket(maxDecodeWidthPx, maxDecodeHeightPx, speculative)
                memoryCacheKey("${proxyIdentity.memoryKey}:$bucket")
            }
            if (sized) size(maxDecodeWidthPx, maxDecodeHeightPx).precision(Precision.INEXACT)
            else if (portraitPoster) size(480, 640).precision(Precision.INEXACT)
        }
        .build()
}

@Composable
fun Cover(
    url: String,
    modifier: Modifier = Modifier,
    contentScale: ContentScale = ContentScale.Crop,
    alpha: Float = 1f,
    alignment: Alignment = Alignment.Center,
    maxDecodeWidthPx: Int = 0,
    maxDecodeHeightPx: Int = 0,
    crossfade: Boolean = true,
) {
    val loader = LocalImageLoader.current
    val placeholderBg = TvColors.surfaceHigh.copy(alpha = alpha.coerceIn(0f, 1f))
    if (url.isBlank() || loader == null) {
        Box(modifier.background(placeholderBg))
        return
    }
    var activeUrl by remember(url) { mutableStateOf(url) }
    var loaded by remember(url) { mutableStateOf(false) }
    val context = LocalContext.current
    val model: Any = remember(context, activeUrl, maxDecodeWidthPx, maxDecodeHeightPx, crossfade) {
        coverRequest(context, activeUrl, maxDecodeWidthPx, maxDecodeHeightPx, crossfade = crossfade)
    }
    AsyncImage(
        model = model,
        imageLoader = loader,
        onSuccess = { loaded = true },
        onError = {
            loaded = false
            jpegFallbackCoverUrl(activeUrl)?.let { activeUrl = it }
        },
        contentDescription = null,
        alignment = alignment,
        contentScale = contentScale,
        alpha = alpha,
        filterQuality = FilterQuality.Medium,
        modifier = if (loaded) modifier else modifier.background(placeholderBg),
    )
}

/**
 * Renders a built-in drawable icon when `mode.icon != 0`, or a monogram badge overlaid with
 * Coil [AsyncImage] from `info.iconUrl` for runtime-installed plugins (`mode.icon == 0`).
 */
@Composable
fun ModeIcon(
    mode: Mode,
    info: ModeInfo,
    apiBaseUrl: String? = null,
    modifier: Modifier = Modifier,
) {
    val accent = accentOf(mode, info, TvColors.isDark)
    if (mode.icon != 0) {
        Box(
            modifier = modifier.background(accent.copy(alpha = 0.14f), RoundedCornerShape(26)),
            contentAlignment = Alignment.Center,
        ) {
            Image(
                painter = painterResource(mode.icon),
                contentDescription = null,
                colorFilter = ColorFilter.tint(accent),
                modifier = Modifier.fillMaxSize(0.68f),
            )
        }
        return
    }
    val monogram = info.label.trim().take(1).ifEmpty { mode.id.take(1).uppercase() }
    val resolvedUrl = remember(info.iconUrl, apiBaseUrl) {
        val raw = info.iconUrl.trim()
        when {
            raw.isEmpty() -> ""
            raw.startsWith("http://") || raw.startsWith("https://") -> raw
            !apiBaseUrl.isNullOrBlank() -> "${apiBaseUrl.trimEnd('/')}/${raw.trimStart('/')}"
            else -> ""
        }
    }
    val loader = LocalImageLoader.current
    var iconLoaded by remember(resolvedUrl) { mutableStateOf(false) }
    Box(
        modifier = modifier
            .clip(RoundedCornerShape(8.dp))
            .background(if (iconLoaded) Color.Transparent else accent.copy(alpha = 0.28f)),
        contentAlignment = Alignment.Center,
    ) {
        if (!iconLoaded) {
            Text(
                text = monogram,
                style = MaterialTheme.typography.labelMedium,
                fontWeight = FontWeight.Bold,
                color = TvColors.text,
                maxLines = 1,
                softWrap = false,
            )
        }
        if (resolvedUrl.isNotEmpty() && loader != null) {
            val context = LocalContext.current
            val iconModel = remember(resolvedUrl) { coverRequest(context, resolvedUrl, 128, 128) }
            AsyncImage(
                model = iconModel,
                imageLoader = loader,
                onSuccess = { iconLoaded = true },
                onError = { iconLoaded = false },
                contentDescription = null,
                contentScale = ContentScale.Fit,
                filterQuality = FilterQuality.Medium,
                modifier = Modifier.fillMaxSize(),
            )
        }
    }
}

/**
 * A card's byline: its author (a YouTube channel, a UP主) and its subtitle (views · time), naming the author
 * once (#758). A subtitle that already names the author, or an author that is the card's title, stays as it was.
 */
internal fun cardMeta(card: MediaCard): String {
    val author = card.author.trim()
    val subtitle = card.subtitle.trim()
    return when {
        author.isEmpty() || author == card.title.trim() || subtitle.contains(author) -> subtitle.ifEmpty { author }
        subtitle.isEmpty() -> author
        else -> "$author · $subtitle"
    }
}

/** Width from which a list row puts its cover beside the text rather than above it. */
internal val ListRowSideBySideWidth = 560.dp

/** Card widths that give 4 landscape or 6 portrait cards per row inside the safe area. */
fun cardWidth(aspect: Aspect): Dp = when (aspect) {
    Aspect.LANDSCAPE -> 180.dp
    else -> 116.dp
}

internal fun cardCoverDecodeBounds(aspect: Aspect): Pair<Int, Int> = when (aspect) {
    Aspect.LANDSCAPE -> 640 to 360
    else -> 480 to 640
}

internal fun mediaCardContentDescription(card: MediaCard): String = buildList {
    add(card.title.ifBlank { card.id })
    val meta = cardMeta(card)
    if (meta.isNotEmpty()) add(meta)
    if (card.isLive) {
        add("直播中")
    } else if (card.badge.isNotBlank()) {
        add(card.badge)
    }
    if (card.progressSec > 0 && card.durationSec > 0) {
        val pct = ((card.progressSec.toFloat() / card.durationSec.toFloat()).coerceIn(0f, 1f) * 100f).toInt().coerceIn(1, 100)
        add("已观看 $pct%")
    }
}.joinToString("，")

/**
 * A poster/thumbnail card. [restoreFocus] asks it to take focus once it is composed again,
 * which is how focus survives the browse layer leaving composition under a player.
 */
@Composable
fun MediaCardView(
    card: MediaCard,
    aspect: Aspect,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    /** Null fills the parent (grid cells). */
    width: Dp? = cardWidth(aspect),
    compactRow: Boolean = false,
    /** YouTube's list view (#758): a full-width row with a large cover and the whole title. */
    listRow: Boolean = false,
    onLongClick: (() -> Unit)? = null,
    onFocused: (() -> Unit)? = null,
    restoreFocus: Boolean = false,
    onRestored: () -> Unit = {},
) {
    var focused by remember { mutableStateOf(false) }
    val requester = remember { FocusRequester() }
    val coverUrl = rememberCoverUrl(card)
    val cardDescription = remember(card) { mediaCardContentDescription(card) }
    LaunchedEffect(restoreFocus) {
        if (restoreFocus && requester.retryFocus()) onRestored()
    }
    val onFocus: (Boolean) -> Unit = {
        focused = it
        if (it) onFocused?.invoke()
    }
    if (compactRow) {
        TvSurface(
            onClick = onClick,
            onLongClick = onLongClick,
            modifier = modifier
                .fillMaxWidth()
                .focusRequester(requester)
                .semantics(mergeDescendants = true) { contentDescription = cardDescription },
            onFocus = onFocus,
            focusScale = 1.02f,
        ) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Cover(
                    coverUrl,
                    Modifier.width(78.dp).aspectRatio(aspect.ratio),
                    maxDecodeWidthPx = 320,
                    maxDecodeHeightPx = 320,
                )
                Column(Modifier.weight(1f).padding(horizontal = 12.dp, vertical = 6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    val color = if (focused) TvColors.focusText else TvColors.text
                    Text(card.title, style = MaterialTheme.typography.titleSmall, color = color,
                        maxLines = 2, overflow = TextOverflow.Ellipsis)
                    val details = listOf(card.badge, cardMeta(card), card.score)
                        .filter { it.isNotBlank() }.joinToString(" · ")
                    if (details.isNotEmpty()) {
                        Text(details, style = MaterialTheme.typography.bodySmall, color = if (focused) color else TvColors.textDim,
                            maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                    }
                }
            }
        }
        return
    }
    if (listRow) {
        TvSurface(
            onClick = onClick,
            onLongClick = onLongClick,
            modifier = modifier
                .fillMaxWidth()
                .focusRequester(requester)
                .semantics(mergeDescendants = true) { contentDescription = cardDescription },
            onFocus = onFocus,
            focusScale = 1.02f,
        ) {
            BoxWithConstraints {
                val sideBySide = maxWidth >= ListRowSideBySideWidth
                val sideCoverWidth = (maxWidth * 0.4f).coerceAtMost(360.dp)
                val (decodeW, decodeH) = cardCoverDecodeBounds(aspect)
                val cover: @Composable (Modifier) -> Unit = { m ->
                    Box(m.aspectRatio(aspect.ratio).clip(RoundedCornerShape(10.dp))) {
                        Cover(
                            coverUrl,
                            Modifier.fillMaxSize(),
                            maxDecodeWidthPx = decodeW,
                            maxDecodeHeightPx = decodeH,
                        )
                        CardCoverOverlays(card)
                    }
                }
                val text: @Composable (Modifier) -> Unit = { m ->
                    Column(m, verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text(card.title, style = MaterialTheme.typography.titleMedium, color = if (focused) TvColors.focusText else TvColors.text,
                            maxLines = 3, overflow = TextOverflow.Ellipsis)
                        val meta = cardMeta(card)
                        if (meta.isNotEmpty()) {
                            Text(
                                meta,
                                style = MaterialTheme.typography.bodyMedium,
                                color = if (focused) TvColors.focusText.copy(alpha = 0.88f) else TvColors.textDim,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
                if (sideBySide) {
                    Row {
                        cover(Modifier.width(sideCoverWidth))
                        text(Modifier.weight(1f).padding(horizontal = 16.dp, vertical = 8.dp))
                    }
                } else {
                    Column {
                        cover(Modifier.fillMaxWidth())
                        text(Modifier.padding(horizontal = 4.dp, vertical = 10.dp))
                    }
                }
            }
        }
        return
    }
    val cardModifier = if (width != null) modifier.width(width) else modifier.fillMaxWidth()
    Column(
        cardModifier.zIndex(if (focused) 1f else 0f),
    ) {
        TvSurface(
            onClick = onClick,
            onLongClick = onLongClick,
            modifier = Modifier.fillMaxWidth().aspectRatio(aspect.ratio).focusRequester(requester)
                .semantics(mergeDescendants = true) { contentDescription = cardDescription },
            onFocus = onFocus,
        ) {
            val (decodeW, decodeH) = cardCoverDecodeBounds(aspect)
            if (card.isDynamicPostCard && coverUrl.isBlank()) {
                DynamicTextCardSurface(card, Modifier.fillMaxSize())
            } else {
                Cover(
                    coverUrl,
                    Modifier.fillMaxSize(),
                    maxDecodeWidthPx = decodeW,
                    maxDecodeHeightPx = decodeH,
                )
            }
            CardCoverOverlays(card)
            if (focused) {
                Box(
                    Modifier
                        .fillMaxSize()
                        .padding(TvDims.focusBorder)
                        .border(1.5.dp, TvColors.focusInnerScrim, RoundedCornerShape(7.dp)),
                )
            }
        }
        val reducedMotion = rememberReducedMotion()
        val titleStyle = MaterialTheme.typography.titleSmall.let { if (focused) it.copy(fontWeight = FontWeight.Bold) else it }
        val title = if (focused && !reducedMotion) {
            val measurer = LocalTextMeasurer.current ?: rememberTextMeasurer(cacheSize = 8)
            remember(card.title, titleStyle, measurer) { marqueeText(card.title, titleStyle, measurer) }
        } else {
            card.title
        }
        Text(
            title,
            modifier = Modifier.padding(top = 8.dp, start = 2.dp, end = 2.dp)
                .semantics { hideFromAccessibility() }
                .then(if (focused && !reducedMotion) Modifier.basicMarquee(iterations = TV_MARQUEE_ITERATIONS, initialDelayMillis = TvDims.MARQUEE_DELAY_MS) else Modifier),
            style = titleStyle,
            color = if (focused) TvColors.focusText else TvColors.text,
            minLines = 1,
            maxLines = 1,
            softWrap = false,
            overflow = if (focused && !reducedMotion) TextOverflow.Clip else TextOverflow.Ellipsis,
        )
        val meta = cardMeta(card)
        Text(
            meta.ifEmpty { " " },
            style = MaterialTheme.typography.bodySmall,
            color = if (meta.isNotEmpty()) TvColors.textDim else Color.Transparent,
            minLines = 1,
            maxLines = 1,
            softWrap = false,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.padding(horizontal = 2.dp).semantics { hideFromAccessibility() }
                .then(if (meta.isEmpty()) Modifier.clearAndSetSemantics {} else Modifier),
        )
    }
}

/**
 * Widest line [Modifier.basicMarquee] may scroll. It draws the whole line into one offscreen layer,
 * and old TV GPUs refuse a layer past their texture limit (4096 px, 2048 px on some boxes): a long
 * Douyin caption crashed with "Layer exceeds max. dimensions (4136x38)" (#770).
 */
internal const val MAX_MARQUEE_WIDTH_PX = 2048

/** [text] cut to fit [MAX_MARQUEE_WIDTH_PX] on one line in [style], ending in "…" when cut. */
internal fun marqueeText(text: String, style: TextStyle, measurer: TextMeasurer): String {
    if (measurer.measure(text, style, softWrap = false, maxLines = 1).size.width <= MAX_MARQUEE_WIDTH_PX) return text
    val room = MAX_MARQUEE_WIDTH_PX - measurer.measure("…", style).size.width
    val fit = measurer.measure(text, style, maxLines = 1, overflow = TextOverflow.Clip, constraints = Constraints(maxWidth = room))
    return text.take(fit.getLineEnd(0, visibleEnd = true)).trimEnd() + "…"
}

@Composable
internal fun liveBadgeColor() = if (TvColors.isDark) Color(0xFFC62828) else TvColors.danger

/** The badge (duration, 直播), score and watch progress drawn over a card's cover. */
@Composable
private fun BoxScope.CardCoverOverlays(card: MediaCard) {
    if (card.badge.isNotEmpty() || card.isLive) {
        Text(
            if (card.isLive) "● 直播" else card.badge,
            style = MaterialTheme.typography.labelSmall,
            color = Color.White,
            maxLines = 1,
            softWrap = false,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.align(Alignment.TopEnd).padding(6.dp)
                .background(if (card.isLive) liveBadgeColor() else Color(0xB3000000), RoundedCornerShape(4.dp))
                .padding(horizontal = 6.dp, vertical = 2.dp),
        )
    }
    if (card.score.isNotEmpty()) {
        Text(
            card.score,
            style = MaterialTheme.typography.labelMedium,
            color = Color(0xFFFFC53D),
            maxLines = 1,
            softWrap = false,
            modifier = Modifier.align(Alignment.BottomEnd).padding(6.dp)
                .background(Color(0xB3000000), RoundedCornerShape(4.dp))
                .padding(horizontal = 5.dp, vertical = 1.dp),
        )
    }
    val progress = card.progressSec.toFloat() / card.durationSec.coerceAtLeast(1)
    if (card.progressSec > 0 && card.durationSec > 0) {
        val barColor = accentOf(card.source, null, darkTheme = true)
        Box(Modifier.align(Alignment.BottomStart).fillMaxWidth().height(3.dp).background(Color(0x88000000))) {
            Box(Modifier.fillMaxWidth().height(3.dp).background(Color(0x33FFFFFF)))
            Box(Modifier.fillMaxWidth(progress.coerceIn(0f, 1f)).height(3.dp).background(barColor))
        }
    }
}

/** What an episode played through reads as, beside its title (#773). */
internal const val WATCHED_LABEL = "已看"

/** Pill-shaped text button; [selected] keeps the accent fill when not focused (tabs, toggles). */
@Composable
fun PillButton(
    text: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    selected: Boolean = false,
    leading: String? = null,
    leadingIcon: ImageVector? = null,
    onFocus: ((Boolean) -> Unit)? = null,
    /** An episode played through: tinted and lettered in the accent, as desktop's 选集 (#773). */
    watched: Boolean = false,
    horizontalPadding: Dp = 14.dp,
    marqueeOnFocus: Boolean = false,
) {
    val accent = LocalAccent.current
    var focused by remember { mutableStateOf(false) }
    val labelStyle = MaterialTheme.typography.labelLarge
    val ink = when {
        focused -> TvColors.focusPillText
        watched && !selected -> if (TvColors.isDark) accent else TvColors.text
        else -> TvColors.text
    }
    val label = listOfNotNull(if (leadingIcon == null) leading else null, text).joinToString(" ")
    val reducedMotion = rememberReducedMotion()
    val runMarquee = marqueeOnFocus && focused && !reducedMotion
    val isTv = LocalIsTv.current
    TvSurface(
        onClick = onClick,
        modifier = modifier
            .then(if (!isTv) Modifier.heightIn(min = 48.dp) else Modifier)
            .semantics {
                this.selected = selected
                if (watched) stateDescription = WATCHED_LABEL
            },
        shape = RoundedCornerShape(50),
        container = when {
            selected -> accent.copy(alpha = 0.28f)
            watched -> accent.copy(alpha = 0.12f)
            else -> TvColors.surface
        },
        focusedContainer = TvColors.focusPillFill,
        onFocus = {
            focused = it
            onFocus?.invoke(it)
        },
    ) {
        Row(
            modifier = Modifier.align(Alignment.Center).padding(horizontal = horizontalPadding, vertical = 9.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally),
        ) {
            if (leadingIcon != null) {
                Image(
                    imageVector = leadingIcon,
                    contentDescription = null,
                    colorFilter = ColorFilter.tint(ink),
                    modifier = Modifier.size(16.dp),
                )
            }
            val displayLabel = if (runMarquee) {
                val measurer = LocalTextMeasurer.current ?: rememberTextMeasurer(cacheSize = 8)
                remember(label, labelStyle, measurer) { marqueeText(label, labelStyle, measurer) }
            } else {
                label
            }
            Text(
                displayLabel,
                style = labelStyle,
                color = ink,
                maxLines = 1,
                softWrap = false,
                overflow = if (runMarquee) TextOverflow.Clip else TextOverflow.Ellipsis,
                modifier = if (runMarquee) {
                    Modifier.basicMarquee(iterations = TV_MARQUEE_ITERATIONS, initialDelayMillis = TvDims.MARQUEE_DELAY_MS)
                } else {
                    Modifier
                },
            )
        }
    }
}

@Composable
fun rememberReducedMotion(): Boolean {
    LocalReducedMotion.current?.let { return it }
    val context = LocalContext.current
    return remember(context) {
        readReducedMotionSetting(context)
    }
}

@Composable
fun SectionTitle(text: String, modifier: Modifier = Modifier) {
    Text(
        text,
        style = MaterialTheme.typography.titleLarge,
        color = TvColors.text,
        maxLines = 1,
        softWrap = false,
        overflow = TextOverflow.Ellipsis,
        modifier = modifier.padding(bottom = 10.dp).semantics { heading() },
    )
}

/** Loading / empty / error placeholder; errors may offer one action. */
@Composable
fun StatusMessage(
    text: String,
    modifier: Modifier = Modifier,
    actionLabel: String? = null,
    onAction: () -> Unit = {},
    focusAction: Boolean = false,
    secondLabel: String? = null,
    onSecond: () -> Unit = {},
) {
    val requester = remember { FocusRequester() }
    Column(modifier.fillMaxWidth().padding(32.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(16.dp)) {
        Text(text, style = MaterialTheme.typography.bodyLarge, color = TvColors.textDim, textAlign = TextAlign.Center)
        if (actionLabel != null || secondLabel != null) {
            Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                if (actionLabel != null) PillButton(actionLabel, onAction, Modifier.focusRequester(requester))
                if (secondLabel != null) PillButton(secondLabel, onSecond)
            }
        }
    }
    if (actionLabel != null && focusAction) {
        LaunchedEffect(actionLabel, focusAction) {
            requester.retryFocus(afterLayout = true)
        }
    }
}

@Composable
fun KeyHint(keys: String, label: String, onClick: (() -> Unit)? = null) {
    if (onClick == null) {
        KeyHintLabel(keys, label)
    } else {
        TvSurface(
            onClick = onClick,
            modifier = Modifier.focusProperties { canFocus = false },
            shape = RoundedCornerShape(4.dp),
            container = Color.Transparent,
        ) { KeyHintLabel(keys, label) }
    }
}

@Composable
private fun KeyHintLabel(keys: String, label: String) {
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        Text(
            keys,
            style = MaterialTheme.typography.labelMedium.copy(fontWeight = FontWeight.SemiBold),
            color = TvColors.text,
            maxLines = 1,
            softWrap = false,
            modifier = Modifier.background(TvColors.keycapBg, RoundedCornerShape(5.dp)).padding(horizontal = 7.dp, vertical = 3.dp),
        )
        Text(label, style = MaterialTheme.typography.bodySmall, color = TvColors.textDim, maxLines = 1, softWrap = false)
    }
}

/**
 * A QR code drawn with ZXing; dark modules on white so phones scan it from across the room.
 */
@Composable
fun QrCode(content: String, size: Dp, modifier: Modifier = Modifier, contentDescription: String = "登录二维码") {
    val bitmap by produceState<ImageBitmap?>(initialValue = null, key1 = content) {
        value = withContext(Dispatchers.Default) {
            if (content.startsWith("data:image/")) dataImage(content) else qrBitmap(content, 0)
        }
    }
    Box(modifier.size(size).clip(RoundedCornerShape(12.dp)).background(Color.White).padding(10.dp)) {
        bitmap?.let { Image(it, contentDescription, Modifier.fillMaxSize(), filterQuality = FilterQuality.None) }
    }
}

internal fun decodeDataImageBase64(content: String): String? {
    if (!content.startsWith("data:image/")) return null
    val comma = content.indexOf(',')
    if (comma < 0) return null
    return content.substring(comma + 1).trim().replace('-', '+').replace('_', '/').takeIf { it.isNotEmpty() }
}

private const val MAX_DATA_IMAGE_BYTES = 1 * 1024 * 1024
private const val MAX_DATA_IMAGE_EDGE = 512

private fun dataImage(content: String): ImageBitmap? {
    val b64 = decodeDataImageBase64(content) ?: return null
    if (b64.length > (MAX_DATA_IMAGE_BYTES * 4) / 3 + 16) return null
    val bytes = runCatching { android.util.Base64.decode(b64, android.util.Base64.DEFAULT) }.getOrNull() ?: return null
    if (bytes.isEmpty() || bytes.size > MAX_DATA_IMAGE_BYTES) return null
    val bounds = android.graphics.BitmapFactory.Options().apply { inJustDecodeBounds = true }
    android.graphics.BitmapFactory.decodeByteArray(bytes, 0, bytes.size, bounds)
    if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return null
    var sample = 1
    while (bounds.outWidth / sample > MAX_DATA_IMAGE_EDGE || bounds.outHeight / sample > MAX_DATA_IMAGE_EDGE) {
        sample *= 2
    }
    val opts = android.graphics.BitmapFactory.Options().apply { inSampleSize = sample }
    return android.graphics.BitmapFactory.decodeByteArray(bytes, 0, bytes.size, opts)?.asImageBitmap()
}

fun qrBitmap(content: String, sizePx: Int): ImageBitmap? {
    if (content.isBlank()) return null
    val matrix = runCatching {
        QRCodeWriter().encode(
            content, BarcodeFormat.QR_CODE, sizePx.coerceAtLeast(0), sizePx.coerceAtLeast(0),
            mapOf(EncodeHintType.MARGIN to 0, EncodeHintType.CHARACTER_SET to "UTF-8", EncodeHintType.ERROR_CORRECTION to ErrorCorrectionLevel.M),
        )
    }.getOrNull() ?: return null
    val pixels = IntArray(matrix.width * matrix.height) { i ->
        if (matrix.get(i % matrix.width, i / matrix.width)) 0xFF000000.toInt() else 0xFFFFFFFF.toInt()
    }
    return Bitmap.createBitmap(pixels, matrix.width, matrix.height, Bitmap.Config.RGB_565).asImageBitmap()
}

/** Bottom scrim used behind hero text and player chrome. */
val BottomScrim = Brush.verticalGradient(listOf(Color.Transparent, Color(0xE6000000)))

/** Shared TV-friendly single-line text field with high-contrast focus ring and optional masking. */
@Composable
fun TvTextField(
    label: String,
    value: String,
    placeholder: String,
    onValueChange: (String) -> Unit,
    modifier: Modifier = Modifier,
    keyboardType: KeyboardType = KeyboardType.Text,
    imeAction: ImeAction = ImeAction.Next,
    autoCorrectEnabled: Boolean = false,
    secret: Boolean = false,
    maxLength: Int? = null,
    onDone: (() -> Unit)? = null,
    accent: Color = LocalAccent.current,
    labelColor: Color = TvColors.textDim,
    textColor: Color = TvColors.text,
    placeholderColor: Color = TvColors.textFaint,
    containerColor: Color = TvColors.ground,
    focusedContainerColor: Color = TvColors.surfaceHigh,
    unfocusedBorderColor: Color = TvColors.border,
) {
    var focused by remember { mutableStateOf(false) }
    val shape = RoundedCornerShape(10.dp)
    Column(modifier = modifier, verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(label, style = MaterialTheme.typography.bodySmall, color = labelColor)
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .background(if (focused) focusedContainerColor else containerColor, shape)
                .border(
                    width = if (focused) TvDims.focusBorder else 1.dp,
                    color = if (focused) TvColors.focusRing else unfocusedBorderColor,
                    shape = shape,
                )
                .padding(horizontal = 14.dp, vertical = 10.dp),
            contentAlignment = Alignment.CenterStart,
        ) {
            BasicTextField(
                value = value,
                onValueChange = { raw -> onValueChange(if (maxLength != null) raw.take(maxLength) else raw) },
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = 24.dp)
                    .onFocusChanged { focused = it.isFocused },
                singleLine = true,
                textStyle = MaterialTheme.typography.bodyMedium.copy(color = textColor),
                cursorBrush = SolidColor(accent),
                visualTransformation = if (secret) PasswordVisualTransformation() else VisualTransformation.None,
                keyboardOptions = KeyboardOptions(
                    keyboardType = if (secret) KeyboardType.Password else keyboardType,
                    imeAction = imeAction,
                    autoCorrectEnabled = autoCorrectEnabled,
                ),
                keyboardActions = if (onDone != null) KeyboardActions(onDone = { onDone() }) else KeyboardActions.Default,
                decorationBox = { field ->
                    Box(contentAlignment = Alignment.CenterStart) {
                        if (value.isEmpty()) {
                            Text(
                                placeholder,
                                style = MaterialTheme.typography.bodyMedium,
                                color = placeholderColor,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        field()
                    }
                },
            )
        }
    }
}
