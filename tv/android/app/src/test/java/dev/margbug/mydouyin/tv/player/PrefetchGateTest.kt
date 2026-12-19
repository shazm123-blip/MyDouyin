package dev.margbug.mydouyin.tv.player

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class PrefetchGateTest {
    @Test fun requiresFrameStablePlaybackAndEnoughTimeAtCurrentSpeed() {
        val gate = PrefetchGate()
        gate.opened(0)
        assertFalse(gate.allows(5_000, true, 10_000, 20_000, 1f))
        gate.firstFrame(5_000)
        assertFalse(gate.allows(5_100, true, 10_000, 20_000, 1f))
        assertFalse(gate.allows(6_000, false, 10_000, 20_000, 1f))
        assertFalse(gate.allows(6_000, true, 2_999, 20_000, 1f))
        assertFalse(gate.allows(6_000, true, 4_000, 20_000, 2f))
        assertTrue(gate.allows(6_000, true, 6_000, 20_000, 2f))
        assertTrue(gate.allows(6_000, true, 950, 950, 1f))
        assertFalse(gate.allows(6_000, true, 0, 0, 1f))
        gate.interrupted(6_000)
        assertFalse(gate.allows(7_000, true, 6_000, 20_000, 1f))
        assertTrue(gate.allows(8_000, true, 6_000, 20_000, 1f))
    }

    @Test fun rapidSwitchRequiresItsOwnFrameAndLongerRecovery() {
        val gate = PrefetchGate()
        gate.opened(0)
        gate.firstFrame(20)
        gate.opened(500)
        assertFalse(gate.allows(3_000, true, 10_000, 20_000, 1f))
        gate.firstFrame(600)
        assertFalse(gate.allows(1_600, true, 10_000, 20_000, 1f))
        assertTrue(gate.allows(2_600, true, 10_000, 20_000, 1f))
    }
}
