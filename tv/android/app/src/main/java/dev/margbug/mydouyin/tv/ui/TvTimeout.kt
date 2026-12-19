package dev.margbug.mydouyin.tv.ui

import androidx.compose.ui.platform.AccessibilityManager
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.delay

internal enum class TvTimeout(
    private val defaultMillis: Long,
    private val containsIcons: Boolean,
    private val containsControls: Boolean,
) {
    PlaybackControls(4_000L, containsIcons = true, containsControls = true),
    Message(3_000L, containsIcons = false, containsControls = false);

    suspend fun awaitDismissal(manager: AccessibilityManager?) {
        val timeout = manager?.calculateRecommendedTimeoutMillis(
            originalTimeoutMillis = defaultMillis,
            containsIcons = containsIcons,
            containsText = true,
            containsControls = containsControls,
        ) ?: defaultMillis
        if (timeout == Long.MAX_VALUE) awaitCancellation()
        delay(timeout.coerceAtLeast(defaultMillis))
    }
}
