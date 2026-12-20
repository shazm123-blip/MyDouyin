package dev.margbug.mydouyin.tv

import dev.margbug.mydouyin.tv.remote.Effect
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.KeyPhase
import dev.margbug.mydouyin.tv.remote.LongPhase
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.remote.RemoteMachine
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.remote.ShortPhase
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class AuditR4Batch3Test {
    @Test
    fun mediaPlayPauseKeysWorkInsidePlayerOverlays() {
        val overlays = listOf<RemoteState>(
            RemoteState.LongPlayer(live = false, returnTo = RemoteState.BrowseContent, phase = LongPhase.QuickBar),
            RemoteState.LongPlayer(live = false, returnTo = RemoteState.BrowseContent, phase = LongPhase.BottomDrawer),
            RemoteState.LongPlayer(live = true, returnTo = RemoteState.BrowseContent, phase = LongPhase.ChannelList),
            RemoteState.ShortFeed(returnTo = RemoteState.BrowseContent, phase = ShortPhase.SIDE_DRAWER),
            RemoteState.ShortFeed(returnTo = RemoteState.BrowseContent, phase = ShortPhase.OPTIONS),
            RemoteState.ShortFeed(returnTo = RemoteState.BrowseContent, phase = ShortPhase.ACTION_DOCK),
        )
        for (state in overlays) {
            val toggle = RemoteMachine.onKey(state, KeyInput(RemoteKey.PLAY_PAUSE, KeyPhase.DOWN))
            assertTrue("PLAY_PAUSE should be consumed in $state", toggle.consumed)
            assertEquals(listOf(Effect.TogglePlayPause), toggle.effects)

            val play = RemoteMachine.onKey(state, KeyInput(RemoteKey.PLAY, KeyPhase.DOWN))
            assertEquals(listOf(Effect.SetPlaying(true)), play.effects)

            val pause = RemoteMachine.onKey(state, KeyInput(RemoteKey.PAUSE, KeyPhase.DOWN))
            assertEquals(listOf(Effect.SetPlaying(false)), pause.effects)
        }
    }
}
