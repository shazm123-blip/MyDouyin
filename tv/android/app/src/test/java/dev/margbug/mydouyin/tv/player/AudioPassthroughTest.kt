package dev.margbug.mydouyin.tv.player

import androidx.media3.common.C
import androidx.media3.common.MimeTypes
import androidx.media3.common.audio.AudioProcessor.AudioFormat
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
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
            audioMimeType = MimeTypes.AUDIO_DTS_UHD_P2,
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

    @Test
    fun watchNextPolicyPublishesMultiEpisodeShortDramas() {
        // Episode 1 of 80 (90s episode): published after 10s
        assertFalse(WatchNextManager.shouldPublish(5, 90, finished = false, episodeIndex = 0, totalEpisodes = 80))
        assertTrue(WatchNextManager.shouldPublish(20, 90, finished = false, episodeIndex = 0, totalEpisodes = 80))
        // Episode 12 of 80: published even at start or end of episode
        assertTrue(WatchNextManager.shouldPublish(0, 90, finished = false, episodeIndex = 11, totalEpisodes = 80))
        assertTrue(WatchNextManager.shouldPublish(90, 90, finished = true, episodeIndex = 11, totalEpisodes = 80))
        // Final episode finished: removed from Watch Next
        assertFalse(WatchNextManager.shouldPublish(90, 90, finished = true, episodeIndex = 79, totalEpisodes = 80))
    }

    @Test
    fun watchNextSanitizePosterUriUnwrapsLoopbackProxyAndDropsTokens() {
        val proxy = "http://127.0.0.1:41234/api/v1/image?source=bili&token=secret-token&url=https%3A%2F%2Fi0.hdslb.com%2Fcover.jpg"
        assertEquals("https://i0.hdslb.com/cover.jpg", WatchNextManager.sanitizePosterUri(proxy))
        assertEquals("https://cdn.example.com/poster.png", WatchNextManager.sanitizePosterUri("https://cdn.example.com/poster.png"))
        assertNull(WatchNextManager.sanitizePosterUri("http://127.0.0.1:41234/api/v1/stream?token=secret"))
        assertNull(WatchNextManager.sanitizePosterUri("https://cdn.example.com/poster.png?token=leaked"))
        assertNull(WatchNextManager.sanitizePosterUri("file:///data/local/cover.jpg"))
    }

    @Test
    fun loudnessProcessorStaysConfiguredWhenInitiallyBypassed() {
        val processor = LoudnessAudioProcessor().apply { bypassed = true }
        val format = AudioFormat(48_000, 2, C.ENCODING_PCM_16BIT)
        // BaseAudioProcessor.configure() returns NOT_SET while inactive, but retains pending format.
        assertEquals(AudioFormat.NOT_SET, processor.configure(format))
        assertFalse(processor.isActive)
        // Un-bypassing with non-unity gain activates without needing to re-run configure().
        processor.bypassed = false
        processor.targetGain = 1.5f
        assertTrue(processor.isActive)
    }

    @Test
    fun frameRateMatchAlwaysUsesSurfaceApiOnAndroid12AndSeamlessEarlier() {
        assertEquals(C.VIDEO_CHANGE_FRAME_RATE_STRATEGY_ONLY_IF_SEAMLESS, FrameRateMatchMode.SEAMLESS.toMedia3Strategy(sdkInt = 31))
        assertEquals(C.VIDEO_CHANGE_FRAME_RATE_STRATEGY_OFF, FrameRateMatchMode.ALWAYS.toMedia3Strategy(sdkInt = 31))
        assertEquals(C.VIDEO_CHANGE_FRAME_RATE_STRATEGY_ONLY_IF_SEAMLESS, FrameRateMatchMode.ALWAYS.toMedia3Strategy(sdkInt = 30))
        assertEquals(C.VIDEO_CHANGE_FRAME_RATE_STRATEGY_OFF, FrameRateMatchMode.OFF.toMedia3Strategy(sdkInt = 31))
    }
}
