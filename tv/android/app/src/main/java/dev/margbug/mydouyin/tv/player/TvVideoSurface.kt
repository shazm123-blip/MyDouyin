package dev.margbug.mydouyin.tv.player

import android.os.Build
import android.view.SurfaceHolder
import android.view.SurfaceView
import android.view.TextureView
import android.view.View
import androidx.compose.runtime.Composable
import androidx.compose.runtime.key
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.DpSize
import androidx.compose.ui.viewinterop.AndroidView
import androidx.media3.common.Player
import androidx.media3.common.VideoSize
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.VideoScaleMode

// Pre-N TV overlays can keep the decoder buffer width when the portrait view shrinks (#615).
internal fun shouldUseTextureViewForTv(sdkInt: Int = Build.VERSION.SDK_INT): Boolean =
    sdkInt <= Build.VERSION_CODES.M

internal fun resolveMeasuredVideoAspect(size: VideoSize, session: PlaySession?): Float? {
    if (size.width <= 0 || size.height <= 0) return null
    val swapped = size.unappliedRotationDegrees % 180 != 0
    val w = if (swapped) size.height else size.width
    val h = if (swapped) size.width else size.height
    val rawRatio = w.toFloat() / h
    val sar = size.pixelWidthHeightRatio
    // Some TV decoders report a wide SAR for HD portrait streams. Require both portrait signals.
    val portrait = h > w && session?.isVertical == true && session.aspectRatio < 1f
    if (!sar.isFinite() || sar <= 0f || (portrait && sar > 1.05f)) return rawRatio
    val effectiveSar = if (swapped) 1f / sar else sar
    return (rawRatio * effectiveSar).takeIf { it.isFinite() && it > 0f }
}

internal fun tvVideoSurfaceSize(width: Dp, height: Dp, aspect: Float, mode: VideoScaleMode): DpSize =
    when (mode) {
        VideoScaleMode.FIT_CENTER, VideoScaleMode.FIT_TOP -> fittedVideoSize(width, height, aspect)
        VideoScaleMode.CROP_ZOOM -> DpSize(maxOf(width, height * aspect), maxOf(height, width / aspect))
        VideoScaleMode.STRETCH_FILL -> DpSize(width, height)
    }

@Composable
fun PlayerSurface(pb: PlaybackController, modifier: Modifier = Modifier) {
    // Keep Hongguo HEVC on the direct video surface on legacy Amlogic (#734).
    val texture = shouldUseTextureViewForTv() && !pb.session.needsAmlogicHevcWorkaround
    key(texture) { VideoOutput(pb, modifier, texture) }
}

private class SurfaceFrameRateState {
    var desiredMode: FrameRateMatchMode = FrameRateMatchMode.SEAMLESS
    var desiredFps: Float = 0f
    var appliedMode: FrameRateMatchMode? = null
    var appliedFps: Float = 0f

    fun sync(view: SurfaceView, force: Boolean = false) {
        if (!force && appliedMode == desiredMode && appliedFps == desiredFps) return
        val surface = view.holder.surface
        when {
            desiredMode == FrameRateMatchMode.ALWAYS && desiredFps.isFinite() && desiredFps > 0f -> {
                if (applySurfaceFrameRate(surface, desiredFps, FrameRateMatchMode.ALWAYS)) {
                    appliedMode = FrameRateMatchMode.ALWAYS
                    appliedFps = desiredFps
                }
            }
            appliedMode == FrameRateMatchMode.ALWAYS -> {
                if (applySurfaceFrameRate(surface, 0f, FrameRateMatchMode.OFF)) {
                    appliedMode = desiredMode
                    appliedFps = 0f
                }
            }
            else -> {
                appliedMode = desiredMode
                appliedFps = 0f
            }
        }
    }

    fun release(view: SurfaceView) {
        if (appliedMode == FrameRateMatchMode.ALWAYS) {
            applySurfaceFrameRate(view.holder.surface, 0f, FrameRateMatchMode.OFF)
        }
        appliedMode = null
        appliedFps = 0f
    }
}

@Composable
private fun VideoOutput(pb: PlaybackController, modifier: Modifier, texture: Boolean) {
    val player = pb.player
    val frameReady = pb.renderedFirstFrame
    val sessionId = pb.session?.sessionId
    val frameRateMode = pb.frameRateMatchMode
    // Read videoBadges so Compose recomposes when tracks/format change after the first frame.
    val videoFrameRate = pb.videoBadges.let { pb.videoFrameRate }
    val lastHoleKey = remember { arrayOf<Any?>(null, false) }
    val frameRateState = remember { SurfaceFrameRateState() }
    AndroidView<View>(
        factory = { context ->
            if (texture) TextureView(context) else SurfaceView(context).apply {
                holder.addCallback(object : SurfaceHolder.Callback {
                    override fun surfaceCreated(holder: SurfaceHolder) {
                        refreshHole()
                        frameRateState.sync(this@apply, force = true)
                    }
                    override fun surfaceChanged(holder: SurfaceHolder, format: Int, width: Int, height: Int) = refreshHole()
                    override fun surfaceDestroyed(holder: SurfaceHolder) = Unit
                })
            }
        },
        modifier = modifier,
        onRelease = { view ->
            if (view is SurfaceView) {
                frameRateState.release(view)
            }
            view.bindPlayer(null)
        },
        update = { view ->
            view.bindPlayer(player)
            if (view is SurfaceView) {
                frameRateState.desiredMode = frameRateMode
                frameRateState.desiredFps = videoFrameRate
                frameRateState.sync(view)
            }
            // Refresh the hole only when session or first-frame readiness changes (#265),
            // not on unrelated recompositions such as progress ticks.
            if (view is SurfaceView && frameReady && sessionId != null) {
                if (lastHoleKey[0] != sessionId || lastHoleKey[1] != frameReady) {
                    lastHoleKey[0] = sessionId
                    lastHoleKey[1] = frameReady
                    view.refreshHole()
                }
            } else {
                lastHoleKey[0] = sessionId
                lastHoleKey[1] = frameReady
            }
        },
    )
}

private fun SurfaceView.refreshHole() {
    parent?.requestTransparentRegion(this)
    invalidate()
}

private fun View.bindPlayer(player: Player?) {
    val previous = tag as? Player
    if (previous === player) return
    // The controller may already own a different player when this view is released.
    when (this) {
        is TextureView -> {
            previous?.clearVideoTextureView(this)
            player?.setVideoTextureView(this)
        }
        is SurfaceView -> {
            previous?.clearVideoSurfaceView(this)
            player?.setVideoSurfaceView(this)
        }
    }
    tag = player
}
