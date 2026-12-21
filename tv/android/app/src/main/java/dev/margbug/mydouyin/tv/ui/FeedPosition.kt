package dev.margbug.mydouyin.tv.ui

import android.content.SharedPreferences
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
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
    MessageDigest.getInstance("SHA-256").digest(id.toByteArray()).toFastHex()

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

internal object FeedPositionStore {
    internal const val PREFS_NAME = "catalog-positions-v1"

    @Volatile private var cachedAppContext: android.content.Context? = null
    @Volatile private var cachedPrefs: SharedPreferences? = null
    @Volatile private var loaded: SharedPreferences? = null

    fun preloaded(context: android.content.Context): SharedPreferences? =
        loaded?.takeIf { cachedAppContext === (context.applicationContext ?: context) && cachedPrefs === it }

    /**
     * Preloads the position SharedPreferences off the main thread during cold start so
     * subsequent reads in composition or [hasScrolledFeed] do not stall on XML disk I/O.
     */
    fun preload(context: android.content.Context) {
        loaded = prefs(context).also { it.contains("__preload__") }
    }

    fun prefs(context: android.content.Context): SharedPreferences {
        val app = context.applicationContext ?: context
        cachedPrefs?.takeIf { cachedAppContext === app }?.let { return it }
        val sp = app.getSharedPreferences(PREFS_NAME, android.content.Context.MODE_PRIVATE)
        cachedAppContext = app
        cachedPrefs = sp
        return sp
    }
}

internal fun android.content.Context.hasScrolledFeed(scope: String): Boolean {
    if (scope.isBlank()) return false
    val anchor = FeedAnchor.decode(FeedPositionStore.prefs(this).getString(scope, null)) ?: return false
    return System.currentTimeMillis() - anchor.saved in 0L until 86_400_000L &&
        (anchor.index > 0 || anchor.offset > 0)
}

internal class FeedPosition(
    private val prefs: SharedPreferences?,
    private val scope: String,
    private val ids: List<String>,
    private val clockMs: () -> Long = System::currentTimeMillis,
) {
    private fun read(): FeedAnchor? {
        val sp = prefs ?: return null
        if (scope.isBlank()) return null
        return FeedAnchor.decode(sp.getString(scope, null))
    }
    private val target: Pair<Int, Int>? by lazy(LazyThreadSafetyMode.NONE) {
        read()?.target(ids, clockMs())
    }
    val index: Int get() = target?.first ?: 0
    val offset: Int get() = target?.second ?: 0

    fun save(first: Int, pixels: Int) {
        val sp = prefs ?: return
        if (scope.isBlank() || first !in ids.indices) return
        val anchor = FeedAnchor(clockMs(), positionDigest(ids[first]), first, pixels)
        val edit = sp.edit()
        if (!sp.contains(scope)) {
            val all = sp.all
            if (all.size >= 64) all.minByOrNull { FeedAnchor.decode(it.value as? String)?.saved ?: 0L }
                ?.let { edit.remove(it.key) }
        }
        edit.putString(scope, anchor.encode()).apply()
    }
}

@Composable
internal fun rememberFeedPosition(scope: String, ids: List<String>): Pair<FeedPosition, Pair<Int, Int>>? {
    val context = LocalContext.current
    // Resolve the initial anchor once per feed. Pagination changes the save IDs only.
    var initial by remember(scope) {
        // A fresh feed has no digest to locate. Mount its grid in the same frame.
        val sp = FeedPositionStore.preloaded(context)
        mutableStateOf<Pair<SharedPreferences?, Pair<Int, Int>>?>(
            when {
                scope.isBlank() -> null to (0 to 0)
                sp != null && !sp.contains(scope) -> sp to (0 to 0)
                else -> null
            },
        )
    }
    LaunchedEffect(scope) {
        if (initial == null) {
            initial = withContext(Dispatchers.IO) {
                val sp = FeedPositionStore.prefs(context)
                val position = FeedPosition(sp, scope, ids)
                sp to (position.index to position.offset)
            }
        }
    }
    val resolved = initial ?: return null
    return remember(scope, ids, resolved) { FeedPosition(resolved.first, scope, ids) to resolved.second }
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
