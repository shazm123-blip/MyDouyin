package dev.margbug.mydouyin.tv.ui

import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class HubResumeTest {
    private val video = MediaCard(Mode.YOUTUBE, "video", progressSec = 17, durationSec = 147)

    @Test fun usesYouTubeHistoryForUnfinishedVideo() {
        assertEquals(17, video.historyStartSec())
        assertEquals(17, video.copy(durationSec = 0).historyStartSec())
    }

    @Test fun ignoresLiveFinishedAndInvalidPositions() {
        assertNull(video.copy(isLive = true).historyStartSec())
        for (position in listOf(-1, 0, 147, 150)) {
            assertNull(video.copy(progressSec = position).historyStartSec())
        }
    }

    @Test fun preservesEpisodeResumeFromCore() {
        assertNull(video.copy(source = Mode.HONGGUO).historyStartSec())
        assertNull(video.copy(source = Mode.XIMALAYA).historyStartSec())
    }
}
