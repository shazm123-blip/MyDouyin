package dev.margbug.mydouyin.tv.ui

import android.content.SharedPreferences
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.platform.LocalContext
import java.security.MessageDigest
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.withContext

internal val generalCacheOptions = listOf(256, 384, 512, 768, 1024, 1536, 2048, 3072, 4096, 6144, 8192)

internal fun positionDigest(id: String): String =
    MessageDigest.getInstance("SHA-256").digest(id.toByteArray()).joinToString("") {
        (it.toInt() and 255).toString(16).padStart(2, '0')
    }

internal data class FeedAnchor(val saved: Long, val digest: String, val index: Int, val offset: Int) {
    fun target(ids: List<String>, now: Long): Pair<Int, Int>? {
        if (now - saved !in 0L until 86_400_000L || ids.isEmpty()) return null
        if (index in ids.indices && positionDigest(ids[index]) == digest) return index to offset.coerceIn(0, 4096)
        val found = ids.indexOfFirst { positionDigest(it) == digest }
        return (if (found >= 0) found else index.coerceIn(ids.indices)) to 0
    }

    fun encode() = "$saved:$digest:$index:$offset"

    companion object {
        fun decode(text: String?) = runCatching {
            val p = text!!.split(':')
            FeedAnchor(p[0].toLong(), p[1], p[2].toInt(), p[3].toInt())
        }.getOrNull()
    }
}

internal fun android.content.Context.hasScrolledFeed(scope: String): Boolean {
    if (scope.isBlank()) return false
    val anchor = FeedAnchor.decode(getSharedPreferences("catalog-positions-v1", 0).getString(scope, null)) ?: return false
    return System.currentTimeMillis() - anchor.saved in 0L until 86_400_000L &&
        (anchor.index > 0 || anchor.offset > 0)
}

internal class FeedPosition(
    private val prefs: SharedPreferences,
    private val scope: String,
    private val ids: List<String>,
) {
    private fun read() = if (scope.isBlank()) null else FeedAnchor.decode(prefs.getString(scope, null))
    private val target: Pair<Int, Int>? by lazy(LazyThreadSafetyMode.NONE) {
        read()?.target(ids, System.currentTimeMillis())
    }
    val index: Int get() = target?.first ?: 0
    val offset: Int get() = target?.second ?: 0

    fun save(first: Int, pixels: Int) {
        if (scope.isBlank() || first !in ids.indices) return
        val anchor = FeedAnchor(System.currentTimeMillis(), positionDigest(ids[first]), first, pixels)
        val edit = prefs.edit()
        if (!prefs.contains(scope)) {
            val all = prefs.all
            if (all.size >= 64) all.minByOrNull { FeedAnchor.decode(it.value as? String)?.saved ?: 0L }
                ?.let { edit.remove(it.key) }
        }
        edit.putString(scope, anchor.encode()).apply()
    }
}

@Composable
internal fun rememberFeedPosition(scope: String, ids: List<String>): FeedPosition {
    val context = LocalContext.current
    return remember(scope, ids) {
        FeedPosition(context.getSharedPreferences("catalog-positions-v1", 0), scope, ids)
    }
}

@Composable
internal fun SaveFeedPosition(position: FeedPosition, whenIdle: () -> Pair<Int, Int>?) {
    LaunchedEffect(position) {
        var lastSaved: Pair<Int, Int>? = null
        snapshotFlow(whenIdle).distinctUntilChanged().collectLatest { pos ->
            if (pos == null || pos == lastSaved) return@collectLatest
            delay(800L)
            withContext(Dispatchers.IO) { position.save(pos.first, pos.second) }
            lastSaved = pos
        }
    }
}
