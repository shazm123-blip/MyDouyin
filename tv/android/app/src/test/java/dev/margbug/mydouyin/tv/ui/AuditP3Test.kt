package dev.margbug.mydouyin.tv.ui

import dev.margbug.mydouyin.tv.core.ChannelTab
import dev.margbug.mydouyin.tv.core.Comment
import dev.margbug.mydouyin.tv.core.CommentReply
import dev.margbug.mydouyin.tv.core.Detail
import dev.margbug.mydouyin.tv.core.FilterGroup
import dev.margbug.mydouyin.tv.core.FilterOption
import dev.margbug.mydouyin.tv.core.LiveChannel
import dev.margbug.mydouyin.tv.core.LiveGroup
import dev.margbug.mydouyin.tv.core.Route
import dev.margbug.mydouyin.tv.core.SearchSection
import org.junit.Assert.assertEquals
import org.junit.Test

class AuditP3Test {
    @Test
    fun coreUiModelsCompileAsComposeStableZero() {
        val models = listOf(
            ChannelTab::class.java,
            FilterOption::class.java,
            FilterGroup::class.java,
            Route::class.java,
            Detail::class.java,
            Comment::class.java,
            CommentReply::class.java,
            SearchSection::class.java,
            LiveChannel::class.java,
            LiveGroup::class.java,
        )
        for (cls in models) {
            val stableField = cls.getDeclaredField("\$stable")
            stableField.isAccessible = true
            assertEquals(
                "${cls.simpleName} must compile with Compose \$stable == 0",
                0,
                stableField.getInt(null),
            )
        }
    }

    @Test
    fun formatTimeHandlesShortAndLongDurations() {
        assertEquals("00:00", formatTime(-5))
        assertEquals("01:05", formatTime(65))
        assertEquals("1:01:05", formatTime(3665))
    }
}
