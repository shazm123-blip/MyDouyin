package dev.margbug.mydouyin.tv.ui

import androidx.compose.ui.unit.dp
import dev.margbug.mydouyin.tv.core.Mode
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** Pure 5-mode Android TV grouping aligned with Mode.TV_PROFILE_MODES. */
class ModePickerTest {
    @Test
    fun tvProfileHasExactFiveFlatGroupsWithoutDuplicatesOrOmissions() {
        val groups = ModeGroup.entries
        assertEquals(6, groups.size)
        assertEquals(
            listOf(
                ModeGroup.BILI,
                ModeGroup.YOUTUBE,
                ModeGroup.TVBOX,
                ModeGroup.RENREN,
                ModeGroup.DONGPIAN,
                ModeGroup.HONGGUO,
            ),
            groups,
        )

        val flattened = groups.flatMap { it.modes }
        assertEquals(Mode.TV_PROFILE_MODES, flattened)
        assertEquals(Mode.TV_PROFILE_MODES, ModeGroup.allModes())

        for (group in groups) {
            assertFalse(group.isMulti)
            val mode = group.modes.single()
            assertEquals(group, ModeGroup.of(mode))
            assertNull(group.siblingOf(mode))
            assertTrue(group.siblingsOf(mode).isEmpty())
        }
    }

    @Test
    fun tvViewportsFitAllFiveGroupsWithinViewportWidth() {
        val groups = ModeGroup.entries
        for (viewportWidth in listOf(640.dp, 853.dp, 960.dp)) {
            val available = viewportWidth - 16.dp
            val rows = modePickerGroupRows(groups, available)
            assertEquals("viewport=$viewportWidth flatten", groups, rows.flatten())
            assertEquals("viewport=$viewportWidth last group present", groups.last(), rows.last().last())
            val maxRowWidth = rows.maxOf { row ->
                MODE_PICKER_CARD_WIDTH.value * row.size + MODE_PICKER_H_SPACING.value * (row.size - 1)
            }
            assertTrue("viewport=$viewportWidth rowWidth=$maxRowWidth > $available", maxRowWidth <= available.value)
        }
        assertTrue(modePickerGroupRows(emptyList(), 640.dp).isEmpty())
    }

    @Test
    fun initialFocusGroupTargetsContainingGroupForEveryTvMode() {
        val groups = ModeGroup.entries
        for (m in Mode.TV_PROFILE_MODES) {
            assertEquals("mode=$m", ModeGroup.of(m), modePickerInitialFocusGroup(groups, m))
        }
        assertEquals(
            ModeGroup.HONGGUO,
            modePickerInitialFocusGroup(listOf(ModeGroup.HONGGUO, ModeGroup.RENREN), Mode.BILI),
        )
        assertNull(modePickerInitialFocusGroup(emptyList(), Mode.BILI))
    }

    @Test
    fun hidingModesFiltersVisibleGroupsAndModes() {
        val hidden = setOf(Mode.YOUTUBE, Mode.HONGGUO)
        val visibleGroups = ModeGroup.visibleGroups(hidden)
        assertEquals(
            listOf(ModeGroup.BILI, ModeGroup.TVBOX, ModeGroup.RENREN, ModeGroup.DONGPIAN),
            visibleGroups,
        )
        assertEquals(listOf(Mode.BILI, Mode.TVBOX, Mode.RENREN, Mode.DONGPIAN), ModeGroup.visibleModes(hidden))
        assertTrue(ModeGroup.YOUTUBE.visibleModes(hidden).isEmpty())
    }

    @Test
    fun modeGroupMemoryRoundTripsValidTvModes() {
        val mem = ModeGroupMemory()
            .remember(Mode.BILI)
            .remember(Mode.TVBOX)
            .remember(Mode.HONGGUO)
        val restored = ModeGroupMemory.decode(mem.encode())
        assertEquals(mem, restored)
        assertEquals(Mode.TVBOX, restored.primaryMode(ModeGroup.TVBOX, current = Mode.BILI))
        assertEquals(Mode.HONGGUO, restored.primaryMode(ModeGroup.HONGGUO, current = Mode.BILI))
    }
}
