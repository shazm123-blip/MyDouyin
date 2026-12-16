package dev.margbug.mydouyin.tv.player

import androidx.media3.common.C
import androidx.media3.common.MimeTypes
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class AudioPassthroughTest {
    private val sonyBraviaSoundbar = AudioCapabilitiesSnapshot(
        supportedEncodings = setOf(
            C.ENCODING_AC3,
            C.ENCODING_E_AC3,
            C.ENCODING_E_AC3_JOC,
            C.ENCODING_DOLBY_TRUEHD,
            C.ENCODING_DTS,
            C.ENCODING_DTS_HD,
            C.ENCODING_DTS_UHD_P2,
        ),
        maxChannelCount = 8,
    )

    @Test
    fun atmosBypassesLoudnessAtUnitySpeedOnSonySoundbar() {
        val badge = PassthroughPolicy.evaluateAudio(
            passthroughEnabled = true,
            playbackSpeed = 1.0f,
            audioMimeType = MimeTypes.AUDIO_E_AC3_JOC,
            channelCount = 6,
            capabilities = sonyBraviaSoundbar,
            loudnessNormEnabled = true,
        )
        assertEquals("Atmos · eARC 直通", badge.label)
        assertEquals(AudioBadgeTone.PASSTHROUGH, badge.tone)
        assertTrue(badge.bypassLoudnessProcessor)
    }

    @Test
    fun dtsXBypassesLoudnessAtUnitySpeed() {
        val badge = PassthroughPolicy.evaluateAudio(
            passthroughEnabled = true,
            playbackSpeed = 1.0f,
            audioMimeType = MimeTypes.AUDIO_DTS_X,
            channelCount = 8,
            capabilities = sonyBraviaSoundbar,
            loudnessNormEnabled = true,
        )
        assertEquals("DTS:X · eARC 直通", badge.label)
        assertEquals(AudioBadgeTone.PASSTHROUGH, badge.tone)
        assertTrue(badge.bypassLoudnessProcessor)
    }

    @Test
    fun nonUnitySpeedFallsBackToPcmCleanly() {
        val badge = PassthroughPolicy.evaluateAudio(
            passthroughEnabled = true,
            playbackSpeed = 1.5f,
            audioMimeType = MimeTypes.AUDIO_E_AC3_JOC,
            channelCount = 6,
            capabilities = sonyBraviaSoundbar,
            loudnessNormEnabled = true,
        )
        assertEquals("PCM · 倍速回落", badge.label)
        assertEquals(AudioBadgeTone.SPEED_FALLBACK, badge.tone)
        assertFalse(badge.bypassLoudnessProcessor)
    }

    @Test
    fun stereoAacUsesLoudnessWhenEnabled() {
        val badge = PassthroughPolicy.evaluateAudio(
            passthroughEnabled = true,
            playbackSpeed = 1.0f,
            audioMimeType = MimeTypes.AUDIO_AAC,
            channelCount = 2,
            capabilities = sonyBraviaSoundbar,
            loudnessNormEnabled = true,
        )
        assertEquals("PCM · 均衡", badge.label)
        assertEquals(AudioBadgeTone.PCM, badge.tone)
        assertFalse(badge.bypassLoudnessProcessor)
    }

    @Test
    fun watchNextPolicyPublishesOnlyUnfinishedMiddleProgress() {
        assertFalse(WatchNextManager.shouldPublish(15, 3600, finished = false))
        assertTrue(WatchNextManager.shouldPublish(600, 3600, finished = false))
        assertFalse(WatchNextManager.shouldPublish(3500, 3600, finished = false))
        assertFalse(WatchNextManager.shouldPublish(600, 3600, finished = true))
    }
}
