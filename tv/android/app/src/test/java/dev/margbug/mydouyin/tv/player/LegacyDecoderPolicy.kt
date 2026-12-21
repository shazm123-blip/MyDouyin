package dev.margbug.mydouyin.tv.player

import android.os.Build
import androidx.annotation.OptIn
import androidx.media3.common.MimeTypes
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.mediacodec.MediaCodecSelector

// Keep the original pre-N policies exercised by TvVideoScaleAndApi23SurfaceTest off the API 28+ runtime.
internal fun shouldUseTextureViewForTv(sdkInt: Int): Boolean = sdkInt <= Build.VERSION_CODES.M

// This decoder can start successfully and still output corrupt frames (#734).
// Keep it as a last resort for firmware without a second HEVC decoder.
@OptIn(UnstableApi::class)
internal fun amlogicCodecSelector(delegate: MediaCodecSelector) = MediaCodecSelector { mime, secure, tunneling ->
    val codecs = delegate.getDecoderInfos(mime, secure, tunneling)
    if (mime != MimeTypes.VIDEO_H265 || secure || tunneling) codecs
    else codecs.sortedBy { it.name.equals("OMX.amlogic.hevc.decoder.awesome", ignoreCase = true) }
}
