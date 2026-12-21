package dev.margbug.mydouyin.tv.ui

import android.app.Application
import android.content.Context
import android.content.ComponentCallbacks2
import android.content.SharedPreferences
import android.content.pm.ActivityInfo
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.net.wifi.WifiManager
import android.os.Build
import android.os.SystemClock
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import androidx.media3.common.PlaybackException
import coil3.ImageLoader
import dev.margbug.mydouyin.tv.isPlayerRemoteState
import dev.margbug.mydouyin.tv.core.AddSourceRequest
import dev.margbug.mydouyin.tv.core.AuthModeStatus
import dev.margbug.mydouyin.tv.core.AuthStatus
import dev.margbug.mydouyin.tv.core.CatalogJob
import dev.margbug.mydouyin.tv.core.ChannelKind
import dev.margbug.mydouyin.tv.core.ChannelTab
import dev.margbug.mydouyin.tv.core.Comment
import dev.margbug.mydouyin.tv.core.CommentPage
import dev.margbug.mydouyin.tv.core.CompanionPeer
import dev.margbug.mydouyin.tv.core.CompanionStatus
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.PosterWarmResult
import dev.margbug.mydouyin.tv.core.CoreEvent
import dev.margbug.mydouyin.tv.core.CoreException
import dev.margbug.mydouyin.tv.core.CoreRuntime
import dev.margbug.mydouyin.tv.core.CoreStart
import dev.margbug.mydouyin.tv.core.Detail
import dev.margbug.mydouyin.tv.core.DmConversation
import dev.margbug.mydouyin.tv.core.DmThread
import dev.margbug.mydouyin.tv.core.DiagnosticsSnapshot
import dev.margbug.mydouyin.tv.core.DiskEntry
import dev.margbug.mydouyin.tv.core.Episode
import dev.margbug.mydouyin.tv.core.ErrorAction
import dev.margbug.mydouyin.tv.core.ErrorDetail
import dev.margbug.mydouyin.tv.core.FeedPage
import dev.margbug.mydouyin.tv.core.FilterGroup
import dev.margbug.mydouyin.tv.core.InteractAction
import dev.margbug.mydouyin.tv.core.InteractRequest
import dev.margbug.mydouyin.tv.core.LiveGroup
import dev.margbug.mydouyin.tv.core.MediaCard
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.core.ModeInfo
import dev.margbug.mydouyin.tv.core.NativeCrash
import dev.margbug.mydouyin.tv.core.NativeReverseBridge
import dev.margbug.mydouyin.tv.core.PairRequest
import dev.margbug.mydouyin.tv.core.PlayRequest
import dev.margbug.mydouyin.tv.core.PlaySession
import dev.margbug.mydouyin.tv.core.PostBody
import dev.margbug.mydouyin.tv.core.QrStart
import dev.margbug.mydouyin.tv.core.QualityOption
import dev.margbug.mydouyin.tv.core.ReadChapter
import dev.margbug.mydouyin.tv.core.ReadProgress
import dev.margbug.mydouyin.tv.core.SavedAccount
import dev.margbug.mydouyin.tv.core.SearchResponse
import dev.margbug.mydouyin.tv.core.SearchSection
import dev.margbug.mydouyin.tv.core.SuggestResponse
import dev.margbug.mydouyin.tv.core.ToastLevel
import dev.margbug.mydouyin.tv.core.TvSettings
import dev.margbug.mydouyin.tv.core.SourceEntry
import dev.margbug.mydouyin.tv.core.TvboxSources
import dev.margbug.mydouyin.tv.core.WebDavPatch
import dev.margbug.mydouyin.tv.core.WebDavView
import dev.margbug.mydouyin.tv.player.TvCinemaPrefs
import dev.margbug.mydouyin.tv.player.WatchNextLaunch
import dev.margbug.mydouyin.tv.core.authorAvatarUrl
import dev.margbug.mydouyin.tv.core.creatorAuthorId
import dev.margbug.mydouyin.tv.core.episodeIndex
import dev.margbug.mydouyin.tv.core.hongguoReservationOnline
import dev.margbug.mydouyin.tv.core.hongguoSubscribeItemId
import dev.margbug.mydouyin.tv.core.isDouyinShortVideo
import dev.margbug.mydouyin.tv.core.isDynamicPostCard
import dev.margbug.mydouyin.tv.core.isHongguoReservation
import dev.margbug.mydouyin.tv.core.isUserCard
import dev.margbug.mydouyin.tv.image.CoverImages
import dev.margbug.mydouyin.tv.player.MediaDiskCache
import dev.margbug.mydouyin.tv.player.PlaybackController
import dev.margbug.mydouyin.tv.player.playbackSessionKey
import dev.margbug.mydouyin.tv.player.saveVideo
import dev.margbug.mydouyin.tv.player.sessionShareUrl
import dev.margbug.mydouyin.tv.player.shareIntent
import dev.margbug.mydouyin.tv.player.videoDownloadRefusal
import dev.margbug.mydouyin.tv.player.videoFileName
import dev.margbug.mydouyin.tv.player.watchedEpisodeIds
import dev.margbug.mydouyin.tv.player.withWatched
import dev.margbug.mydouyin.tv.remote.Effect
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.KeyPhase
import dev.margbug.mydouyin.tv.remote.LongPhase
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.remote.ModalKind
import dev.margbug.mydouyin.tv.remote.OpenAction
import dev.margbug.mydouyin.tv.remote.RemoteMachine
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.remote.ShortPhase
import dev.margbug.mydouyin.tv.remote.Transition
import dev.margbug.mydouyin.tv.remote.UiIntent
import dev.margbug.mydouyin.tv.remote.openActionFor
import dev.margbug.mydouyin.tv.ui.theme.AppThemeMode
import java.io.File
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put

/** A value fetched from the core. */
sealed interface Load<out T> {
    data object Loading : Load<Nothing>
    data class Ready<T>(val value: T) : Load<T>
    data class Failed(val error: ErrorDetail) : Load<Nothing>
}

val <T> Load<T>.valueOrNull: T? get() = (this as? Load.Ready)?.value

sealed interface CoreUi {
    data object Starting : CoreUi
    data object Ready : CoreUi
    data class Missing(val reason: String) : CoreUi
    data class Failed(val message: String) : CoreUi
    /** The last start killed the process (#224); [report] is CoreRuntime.previousCrash's. */
    data class Crashed(val report: String) : CoreUi
}

/** Content panes reachable from the rail; a channel's own kind decides how [FEED] renders. */
enum class Page { HUB, FEED, SEARCH, HISTORY, SETTINGS, COMPANION }

internal fun catalogFeedKey(mode: Mode, channel: String): String =
    if (mode == Mode.HONGGUO && channel == "recommend") "hongguo/discover" else "${mode.id}/$channel"

internal fun reusableCatalog(mode: Mode, channel: String) =
    mode != Mode.TVBOX && channel != "live" && supportsFeedPreview(mode, channel)

internal fun supportsFeedPreview(mode: Mode, channel: String): Boolean = when (mode) {
    Mode.BILI -> channel in listOf("home", "hot", "pgc")
    Mode.YOUTUBE -> channel in listOf("home", "music", "news", "courses", "sports", "live")
    Mode.HONGGUO -> channel in listOf("recommend", "discover", "live_action", "comic", "rank")
    Mode.FANQIE -> channel in listOf("discover", "hot", "publication", "category", "charts", "rank")
    Mode.TVBOX -> channel == "discover"
    Mode.RENREN -> channel in listOf("home", "filter", "rank") || channel.startsWith("cat:")
    Mode.DONGPIAN -> channel in listOf("home", "movie", "series", "anime", "variety", "calendar")
    else -> false
}

data class FeedState(
    val load: Load<FeedPage> = Load.Loading,
    val filter: Map<String, String> = emptyMap(),
    val loadingMore: Boolean = false,
    val loadMoreError: String? = null,
    /** A first page is being re-fetched behind the one on screen. */
    val refreshing: Boolean = false,
    val pendingFilters: List<FilterGroup> = emptyList(),
    val batchId: String? = null,
    val loadedAt: Long = 0,
    val lastPageSize: Int = 0,
    val pausedForDuplicates: Boolean = false,
    val loadingShelves: Set<String> = emptySet(),
    val failedShelves: Set<String> = emptySet(),
    // Bounded by the feed LRU. The active window can trim its first page independently.
    val head: FeedPage? = null,
    val defaultHead: FeedPage? = null,
    val visit: Long = 0,
    val interacted: Boolean = false,
) {
    fun reusable(mode: Mode, channel: String, filters: Map<String, String>, now: Long): Boolean {
        val page = load.valueOrNull ?: return false
        if (filter != filters || head == null || refreshing || loadedAt <= 0 || page.warmFresh) return false
        if (interacted && page !== head) return false
        if (!supportsFeedPreview(mode, channel) && !(mode == Mode.YOUTUBE &&
                (channel == "subs" || channel == "library" || channel.startsWith("author:")))) return false
        return now - loadedAt in 0L until catalogLifetimeMs(mode, channel, filters) &&
            (reusableCatalog(mode, channel) || page.items.firstOrNull()?.pageId() == head.items.firstOrNull()?.pageId())
    }

    fun entering(filters: Map<String, String>, nextVisit: Long): FeedState {
        val cached = when {
            filters == filter -> head
            filters.isEmpty() -> defaultHead
            else -> null
        }
        return FeedState(
            load = cached?.let { Load.Ready(it) } ?: Load.Loading,
            filter = filters, refreshing = cached != null,
            pendingFilters = load.valueOrNull?.filters ?: pendingFilters,
            head = cached, defaultHead = defaultHead, visit = nextVisit,
        )
    }

    /** Keep the visible page and both entry snapshots consistent after a confirmed mutation.
     * A refresh started before the mutation must not publish its stale response afterwards. */
    fun editPages(edit: (FeedPage) -> FeedPage): FeedState = copy(
        load = load.valueOrNull?.let { Load.Ready(edit(it)) } ?: load,
        head = head?.let(edit),
        defaultHead = defaultHead?.let(edit),
        refreshing = false,
    )

    fun refreshed(page: FeedPage): FeedState {
        val keepOld = interacted && load is Load.Ready &&
            !(load.value.nextCursor.isEmpty() && page.hasMore && page.positionKey.isNotEmpty() && load.value.positionKey == page.positionKey)
        return copy(
            load = if (keepOld) load else Load.Ready(page),
            interacted = if (keepOld) interacted else false,
            pausedForDuplicates = false,
            head = page, defaultHead = if (filter.isEmpty()) page else defaultHead,
            refreshing = false, pendingFilters = emptyList(),
        )
    }
}

data class CommentsState(
    val sessionKey: String = "",
    val load: Load<CommentPage> = Load.Loading,
    val loadingMore: Boolean = false,
    val loadMoreError: String? = null,
)

/** 抖音私信 (#703): the inbox, and the conversation open over it. */
data class DmUi(
    val inbox: Load<List<DmConversation>> = Load.Loading,
    val refreshing: Boolean = false,
    val thread: DmThreadUi? = null,
)

data class DmThreadUi(
    val conversation: DmConversation,
    val load: Load<DmThread> = Load.Loading,
    val refreshing: Boolean = false,
)

/** The one video download running (#742): the session it came from, and how far, 0..1 or -1 while the size is unknown. */
data class VideoDownload(val sessionId: String, val title: String, val progress: Float = -1f)

/** Second-level replies under one loaded comment; [page] is what the core paged in, null until first fetched. */
data class ReplyThread(
    val expanded: Boolean = false,
    val page: CommentPage? = null,
    val loading: Boolean = false,
    val error: String? = null,
)

/** Reply threads of one comment list, keyed by [replyThreadKey]; a new [sessionKey] starts empty. */
data class ReplyThreads(val sessionKey: String = "", val threads: Map<String, ReplyThread> = emptyMap())

/** Matches the comment list's item key, so a thread stays with its row as later pages append. */
internal fun replyThreadKey(index: Int, comment: Comment) = "${comment.id}:$index"

internal fun ReplyThreads.retaining(items: List<Comment>): ReplyThreads {
    val keys = items.indices.mapTo(HashSet()) { replyThreadKey(items.stableSlot(it), items[it]) }
    return copy(threads = threads.filterKeys { it in keys })
}

/** Inline previews are the whole thread only when the core sent every reply along with the comment. */
internal fun needsReplyFetch(comment: Comment) = comment.id.isNotBlank() && comment.replyCount > comment.replies.size

/** Collection history uses the series ID, but comments and actions target the playing video. */
internal fun commentTargetId(session: PlaySession): String {
    val epId = session.episodes.firstOrNull { it.index == session.currentEpisodeIndex }?.id?.trim().orEmpty()
    if (epId.isEmpty()) return session.id
    return when (session.source) {
        Mode.HONGGUO -> if (session.id.isEmpty()) session.id else "${session.id}:$epId"
        Mode.DOUYIN -> epId
        Mode.BILI -> if (epId.startsWith("ep") || epId.startsWith("BV", ignoreCase = true)) epId else session.id
        else -> session.id
    }
}

internal fun commentSessionKey(session: PlaySession): String =
    "${session.sessionId}|${session.source.id}|${commentTargetId(session)}"

internal fun mergeCommentPage(base: CommentPage, next: CommentPage, limit: Int = COMMENT_LIMIT): CommentPage {
    val window = base.items.commentWindow()
    val items = window.appendFresh(window.fresh(next.items), limit)
    val nextCursor = next.nextCursor
    val hasMore = next.hasMore && nextCursor.isNotEmpty() && nextCursor != base.nextCursor
    return CommentPage(items = items, nextCursor = nextCursor, hasMore = hasMore)
}

enum class ShortDrawerTab(val label: String) { EPISODES("选集"), RELATED("相关作品"), COMMENTS("评论") }

data class DetailUi(val card: MediaCard, val load: Load<Detail> = Load.Loading, val routeId: String = "", val group: Int = 0)

data class DynamicPostUi(
    val card: MediaCard,
    val selectedImageIndex: Int = 0,
    val fullscreenImage: Boolean = false,
    val body: PostBody? = null,
)

/** Computes the initial episode/chapter group so DetailScreen opens on the resumed chapter's range. */
internal fun initialDetailGroup(det: Detail, routeId: String = det.resumeRouteId): Int {
    val resolvedRouteId = routeId.ifEmpty { det.routes.firstOrNull()?.id.orEmpty() }
    val episodes = (det.routes.firstOrNull { it.id == resolvedRouteId } ?: det.routes.firstOrNull())?.episodes.orEmpty()
    if (episodes.isEmpty()) return 0
    val pos = episodes.indexOfFirst { it.index == det.resumeEpisodeIndex }
    val targetIndex = if (pos >= 0) pos else det.resumeEpisodeIndex.coerceAtLeast(0)
    val maxGroup = ((episodes.size - 1) / EPISODES_PER_GROUP).coerceAtLeast(0)
    return (targetIndex / EPISODES_PER_GROUP).coerceIn(0, maxGroup)
}

data class CreatorUi(
    val source: Mode,
    val authorId: String,
    val initialName: String = "",
    val initialAvatar: String = "",
    val initialSubtitle: String = "",
    val followedOverride: Boolean? = null,
    val followBusy: Boolean = false,
) {
    // The YouTube subscription preview uses the same endpoint. Its live window must
    // survive opening the full creator sheet and returning from it.
    val channel: String get() = if (source == Mode.YOUTUBE) "creator:author:$authorId" else "author:$authorId"
}

/** Reading position anchor within a chapter: paragraph index + character offset in normalized paragraph text. */
data class ReaderAnchor(val paragraphIndex: Int = 0, val charOffset: Int = 0)

/** The book open in the reader; [top] is the paragraph to resume at once [chapter] shows ([READER_AT_END]: its last page). */
data class ReaderUi(
    val book: MediaCard,
    val chapter: Load<ReadChapter>,
    val top: Int = 0,
    val topCharOffset: Int = 0,
    val gen: Int = 0,
)

/** In-reader chapter TOC state, preserving manual scroll offset and sort order within the same book session. */
data class ReaderTocUi(
    val bookId: String,
    val load: Load<List<Episode>> = Load.Loading,
    val reversed: Boolean = false,
    val firstVisibleIndex: Int = 0,
    val firstVisibleOffset: Int = 0,
    val hasManualScroll: Boolean = false,
)

const val READER_AT_END = -1
const val READER_FONT_MIN = 20
const val READER_FONT_MAX = 44
const val READER_FONT_DEFAULT = 28
const val READER_TOUCH_FONT_MIN = 14
const val READER_TOUCH_FONT_MAX = 36
const val READER_TOUCH_FONT_DEFAULT = 18

private const val PREF_HONGGUO_LIST = "hongguoList"
private const val PREF_YOUTUBE_LIST = "youtubeList"

/** The id of 媒体库's 稍后观看 shelf (yt.BrowseWatchLater). */
internal const val YOUTUBE_WATCH_LATER = "VLWL"
internal const val PREF_THEME_MODE = "themeMode"
internal const val PREF_TOUCH_ORIENTATION = "touchOrientation"
internal const val PREF_TV_PLAYER_CLOCK = "tvPlayerClock"

enum class TouchScreenOrientation(val id: String, val label: String) {
    AUTO("auto", "自动"),
    PORTRAIT("portrait", "默认竖屏"),
    LANDSCAPE("landscape", "默认横屏");

    fun baseActivityOrientation(): Int = when (this) {
        AUTO -> ActivityInfo.SCREEN_ORIENTATION_UNSPECIFIED
        PORTRAIT -> ActivityInfo.SCREEN_ORIENTATION_SENSOR_PORTRAIT
        LANDSCAPE -> ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE
    }

    companion object {
        fun fromId(id: String?): TouchScreenOrientation = entries.firstOrNull { it.id == id } ?: AUTO
        fun next(cur: TouchScreenOrientation): TouchScreenOrientation = entries[(cur.ordinal + 1) % entries.size]
    }
}

enum class TvPlayerClockMode(val id: String, val label: String) {
    OFF("off", "不显示"),
    WITH_CONTROLS("controls", "按确认键显示"),
    ALWAYS("always", "始终显示");

    companion object {
        fun fromId(id: String?): TvPlayerClockMode = entries.firstOrNull { it.id == id } ?: WITH_CONTROLS
        fun next(cur: TvPlayerClockMode): TvPlayerClockMode = entries[(cur.ordinal + 1) % entries.size]
    }
}

internal fun loadTouchOrientation(prefs: SharedPreferences): TouchScreenOrientation =
    TouchScreenOrientation.fromId(prefs.getString(PREF_TOUCH_ORIENTATION, null))

internal fun loadTvPlayerClockMode(prefs: SharedPreferences): TvPlayerClockMode =
    TvPlayerClockMode.fromId(prefs.getString(PREF_TV_PLAYER_CLOCK, null))

internal fun loadThemeMode(prefs: SharedPreferences): AppThemeMode =
    AppThemeMode.fromId(prefs.getString(PREF_THEME_MODE, null))

/** Phones default to SYSTEM (跟随系统) while TV boxes keep DARK default for dark-room viewing. */
internal fun loadThemeMode(prefs: SharedPreferences, isTv: Boolean): AppThemeMode {
    val saved = prefs.getString(PREF_THEME_MODE, null)
    return if (saved != null) AppThemeMode.fromId(saved)
    else if (isTv) AppThemeMode.DARK else AppThemeMode.SYSTEM
}

internal fun saveThemeMode(prefs: SharedPreferences, mode: AppThemeMode): AppThemeMode {
    prefs.edit().putString(PREF_THEME_MODE, mode.id).apply()
    return mode
}

internal const val READER_PREF_PAPER_THEME = "paperTheme"

internal fun loadReaderPaperTheme(prefs: SharedPreferences): dev.margbug.mydouyin.tv.ui.designsystem.ReaderPaperTheme? =
    dev.margbug.mydouyin.tv.ui.designsystem.ReaderPaperTheme.fromId(prefs.getString(READER_PREF_PAPER_THEME, null))

internal fun saveReaderPaperTheme(
    prefs: SharedPreferences,
    theme: dev.margbug.mydouyin.tv.ui.designsystem.ReaderPaperTheme,
): dev.margbug.mydouyin.tv.ui.designsystem.ReaderPaperTheme {
    prefs.edit().putString(READER_PREF_PAPER_THEME, theme.id).apply()
    return theme
}

internal const val READER_PREF_FONT_SP = "fontSp"
internal const val READER_PREF_WIDTH_PRESET = "widthPreset"
internal const val READER_PREF_MODE = "readerMode"
internal const val READER_PREF_LINE_HEIGHT = "lineHeight"
internal const val READER_PREF_PAGE_TRANSITION = "pageTransition"
internal const val READER_PREF_ANTI_MISTOUCH = "antiMistouch"
internal const val READER_PREF_AUTO_SCROLL = "autoScrollSpeed"
internal const val READER_PREF_ANCHOR_PREFIX = "anchor_"

enum class ReaderMode(val id: String, val label: String) {
    PAGED("paged", "分页"),
    SCROLL("scroll", "滚动");

    companion object {
        val DEFAULT = PAGED
        fun fromId(id: String?): ReaderMode = entries.firstOrNull { it.id == id } ?: DEFAULT
    }
}

enum class ReaderPageTransition(val id: String, val label: String) {
    NONE("none", "无"),
    SLIDE("slide", "平移");

    companion object {
        val DEFAULT = SLIDE
        fun fromId(id: String?): ReaderPageTransition = entries.firstOrNull { it.id == id } ?: DEFAULT
    }
}

enum class ReaderLineHeight(val id: String, val label: String, val multiplier: Float) {
    COMPACT("1.4", "1.4×", 1.4f),
    COMFY("1.6", "1.6×", 1.6f),
    STANDARD("1.8", "1.8×", 1.8f),
    LOOSE("2.0", "2.0×", 2.0f);

    companion object {
        val DEFAULT = STANDARD
        fun fromId(id: String?): ReaderLineHeight = entries.firstOrNull { it.id == id } ?: DEFAULT
    }
}

enum class ReaderAutoScrollSpeed(val id: String, val label: String, val dpPerSec: Float) {
    OFF("off", "关闭", 0f),
    SLOW("slow", "慢", 32f),
    MEDIUM("medium", "中", 58f),
    FAST("fast", "快", 96f);

    companion object {
        val DEFAULT = OFF
        fun fromId(id: String?): ReaderAutoScrollSpeed = entries.firstOrNull { it.id == id } ?: DEFAULT
    }
}

data class ReaderFontBounds(val minSp: Int, val maxSp: Int, val defaultSp: Int) {
    fun load(savedSp: Int?): Int = (savedSp ?: defaultSp).coerceIn(minSp, maxSp)
    fun step(currentSp: Int, delta: Int): Int = (currentSp + delta).coerceIn(minSp, maxSp)
}

fun readerFontBounds(isTv: Boolean): ReaderFontBounds =
    if (isTv) ReaderFontBounds(READER_FONT_MIN, READER_FONT_MAX, READER_FONT_DEFAULT)
    else ReaderFontBounds(READER_TOUCH_FONT_MIN, READER_TOUCH_FONT_MAX, READER_TOUCH_FONT_DEFAULT)

/** Single-side horizontal margin presets for the reader on phones/tablets and 10-foot TVs. */
enum class ReaderWidth(
    val id: String,
    val label: String,
    private val touchListPaddingDp: Int,
    private val tvListPaddingDp: Int,
) {
    WIDE("wide", "宽", touchListPaddingDp = 0, tvListPaddingDp = 8),
    MEDIUM("medium", "适中", touchListPaddingDp = 8, tvListPaddingDp = 72),
    NARROW("narrow", "窄", touchListPaddingDp = 28, tvListPaddingDp = 144);

    fun outerHorizontalPaddingDp(isTv: Boolean): Int = if (isTv) 48 else 16

    fun listHorizontalPaddingDp(isTv: Boolean): Int = if (isTv) tvListPaddingDp else touchListPaddingDp

    fun totalHorizontalPaddingDp(isTv: Boolean): Int = outerHorizontalPaddingDp(isTv) + listHorizontalPaddingDp(isTv)

    companion object {
        val DEFAULT = MEDIUM

        fun fromId(id: String?): ReaderWidth = entries.firstOrNull { it.id == id } ?: DEFAULT
    }
}

internal fun isTvDevice(context: Context): Boolean = detectIsTvDevice(context)

internal fun loadReaderFontSp(prefs: SharedPreferences, isTv: Boolean): Int {
    val bounds = readerFontBounds(isTv)
    val saved = if (prefs.contains(READER_PREF_FONT_SP)) prefs.getInt(READER_PREF_FONT_SP, bounds.defaultSp) else null
    return bounds.load(saved)
}

internal fun saveReaderFontSp(prefs: SharedPreferences, currentSp: Int, delta: Int, isTv: Boolean): Int {
    val next = readerFontBounds(isTv).step(currentSp, delta)
    prefs.edit().putInt(READER_PREF_FONT_SP, next).apply()
    return next
}

internal fun loadReaderWidth(prefs: SharedPreferences): ReaderWidth =
    ReaderWidth.fromId(prefs.getString(READER_PREF_WIDTH_PRESET, null))

internal fun saveReaderWidth(prefs: SharedPreferences, width: ReaderWidth): ReaderWidth {
    prefs.edit().putString(READER_PREF_WIDTH_PRESET, width.id).apply()
    return width
}

internal fun loadReaderMode(prefs: SharedPreferences): ReaderMode =
    ReaderMode.fromId(prefs.getString(READER_PREF_MODE, null))

internal fun saveReaderMode(prefs: SharedPreferences, mode: ReaderMode): ReaderMode {
    prefs.edit().putString(READER_PREF_MODE, mode.id).apply()
    return mode
}

internal fun loadReaderLineHeight(prefs: SharedPreferences): ReaderLineHeight =
    ReaderLineHeight.fromId(prefs.getString(READER_PREF_LINE_HEIGHT, null))

internal fun saveReaderLineHeight(prefs: SharedPreferences, lineHeight: ReaderLineHeight): ReaderLineHeight {
    prefs.edit().putString(READER_PREF_LINE_HEIGHT, lineHeight.id).apply()
    return lineHeight
}

internal fun loadReaderPageTransition(prefs: SharedPreferences): ReaderPageTransition =
    ReaderPageTransition.fromId(prefs.getString(READER_PREF_PAGE_TRANSITION, null))

internal fun saveReaderPageTransition(prefs: SharedPreferences, transition: ReaderPageTransition): ReaderPageTransition {
    prefs.edit().putString(READER_PREF_PAGE_TRANSITION, transition.id).apply()
    return transition
}

internal fun loadReaderAntiMistouch(prefs: SharedPreferences): Boolean =
    prefs.getBoolean(READER_PREF_ANTI_MISTOUCH, true)

internal fun saveReaderAntiMistouch(prefs: SharedPreferences, enabled: Boolean): Boolean {
    prefs.edit().putBoolean(READER_PREF_ANTI_MISTOUCH, enabled).apply()
    return enabled
}

internal fun loadReaderAutoScrollSpeed(prefs: SharedPreferences): ReaderAutoScrollSpeed =
    ReaderAutoScrollSpeed.fromId(prefs.getString(READER_PREF_AUTO_SCROLL, null))

internal fun saveReaderAutoScrollSpeed(prefs: SharedPreferences, speed: ReaderAutoScrollSpeed): ReaderAutoScrollSpeed {
    prefs.edit().putString(READER_PREF_AUTO_SCROLL, speed.id).apply()
    return speed
}

internal fun saveReaderAnchor(prefs: SharedPreferences, bookId: String, itemId: String, anchor: ReaderAnchor) {
    if (bookId.isEmpty() || itemId.isEmpty()) return
    prefs.edit()
        .putString("$READER_PREF_ANCHOR_PREFIX$bookId", "$itemId|${anchor.paragraphIndex.coerceAtLeast(0)}|${anchor.charOffset.coerceAtLeast(0)}")
        .apply()
}

internal fun loadReaderCharOffset(prefs: SharedPreferences, bookId: String, itemId: String, paragraphIndex: Int): Int {
    if (bookId.isEmpty() || itemId.isEmpty()) return 0
    val raw = prefs.getString("$READER_PREF_ANCHOR_PREFIX$bookId", null) ?: return 0
    val parts = raw.split('|')
    if (parts.size != 3) return 0
    val savedItemId = parts[0]
    val savedParagraph = parts[1].toIntOrNull() ?: return 0
    val savedChar = parts[2].toIntOrNull() ?: return 0
    return if (savedItemId == itemId && savedParagraph == paragraphIndex) savedChar.coerceAtLeast(0) else 0
}

internal fun MediaCard.reservationOnly() = extra["reservationOnly"] == JsonPrimitive(true)

internal sealed interface EndOfPlaybackAction {
    data object None : EndOfPlaybackAction
    data class Episode(val index: Int) : EndOfPlaybackAction
    data class NextCard(val card: MediaCard, val seasonTransition: Boolean) : EndOfPlaybackAction
    data object ShortQueueNext : EndOfPlaybackAction
    data object ShowLastEpisodeToast : EndOfPlaybackAction
}

private fun PlaySession.nextEpisode(): Episode? {
    val pos = episodes.indexOfFirst { it.index == currentEpisodeIndex }
    return if (pos >= 0) {
        episodes.getOrNull(pos + 1)
    } else {
        episodes.firstOrNull { it.index > currentEpisodeIndex }
    }
}

private fun PlaySession.playableNextCard(): MediaCard? = nextCard?.takeIf { next ->
    !next.reservationOnly() &&
        !(next.source == source && next.id == id && next.episodeIndex == currentEpisodeIndex)
}

/** A response can already own a Core session when cancellation wins the dispatch back to Main. */
internal suspend fun receivePrefetch(
    close: (String) -> Unit,
    fetch: suspend () -> PlaySession,
): PlaySession {
    var received: PlaySession? = null
    try {
        withContext(Dispatchers.IO) {
            ensureActive()
            // Once POST /play has started the only handle for DELETE is in its response.
            // Drain just that response, even if the owner swipes away. Never warm its media.
            withContext(NonCancellable) { received = fetch() }
        }
        currentCoroutineContext().ensureActive()
        return checkNotNull(received)
    } catch (e: CancellationException) {
        received?.let { close(it.sessionId) }
        throw e
    }
}

internal fun prefetchKey(r: PlayRequest): String =
    "${r.source.id}|${r.id}|${r.routeId}|${r.episodeIndex}|${r.episodeId}|${r.quality}|${r.audioQuality}|${r.audioTrack}"

internal fun nextPrefetchRequest(
    session: PlaySession?,
    request: PlayRequest?,
    queue: PlaybackQueue?,
    queuedRequest: (MediaCard) -> PlayRequest,
): PlayRequest? {
    if (session != null) {
        if (session.episodes.size > 1) {
            val nextEp = session.nextEpisode()
            if (nextEp != null && request != null) {
                return request.copy(episodeIndex = nextEp.index, episodeId = nextEp.id)
            }
        }
        session.playableNextCard()?.let { return queuedRequest(it) }
    }
    val next = queue?.cards?.getOrNull(queue.index + 1) ?: return null
    return queuedRequest(next)
}

internal fun nextPlaybackAfterEnd(
    session: PlaySession,
    isShortFeed: Boolean,
    autoplayNext: Boolean,
): EndOfPlaybackAction {
    val nextEp = session.nextEpisode()
    val playableNextCard = session.playableNextCard()
    if (isShortFeed) {
        if (nextEp != null) return EndOfPlaybackAction.Episode(nextEp.index)
        if (autoplayNext && playableNextCard != null) {
            return EndOfPlaybackAction.NextCard(
                card = playableNextCard,
                seasonTransition = playableNextCard.source == session.source && playableNextCard.id != session.id,
            )
        }
        return if (session.episodes.size > 1) EndOfPlaybackAction.ShowLastEpisodeToast else EndOfPlaybackAction.ShortQueueNext
    }
    if (!autoplayNext && session.routes.none { it.id == "collection" && it.active }) return EndOfPlaybackAction.None
    if (nextEp != null) return EndOfPlaybackAction.Episode(nextEp.index)
    if (playableNextCard != null) {
        return EndOfPlaybackAction.NextCard(
            card = playableNextCard,
            seasonTransition = playableNextCard.source == session.source && playableNextCard.id != session.id,
        )
    }
    return EndOfPlaybackAction.None
}

private const val QUEUE_LOOKBACK = 20

/** Bounded queue of references to playable cards. The selected card survives page eviction. */
data class PlaybackQueue(val cards: List<MediaCard>, val index: Int, val feedKey: String?) {
    val current: MediaCard get() = cards[index]

    fun step(delta: Int): PlaybackQueue? = (index + delta).takeIf { it in cards.indices }?.let { copy(index = it) }

    fun append(items: List<MediaCard>): PlaybackQueue {
        val action = openActionFor(current)
        val window = cards.cardWindow()
        val playable = window.fresh(items.filter {
            !it.reservationOnly() && !it.isUserCard && !it.isDynamicPostCard &&
                (action != OpenAction.LONG_PLAYER || openActionFor(it) == action)
        })
        if (playable.isEmpty()) return this
        val overflow = (cards.size + playable.size - CARD_LIMIT).coerceAtLeast(0)
        // A page requested at the tail can arrive after the user has stepped back.
        val protect = if (overflow > 0 && index < overflow + QUEUE_LOOKBACK) {
            (index - QUEUE_LOOKBACK).coerceAtLeast(0)..minOf(index + QUEUE_LOOKBACK, cards.lastIndex)
        } else IntRange.EMPTY
        val merged = window.appendFresh(playable, CARD_LIMIT, protectedIndices = protect)
        val newIndex = index - if (protect.isEmpty()) overflow else minOf(overflow, protect.first)
        return copy(cards = merged, index = newIndex)
    }
}

/** Live channels the player can step through with ↑↓, CH± or the channel list. */
data class LiveList(val groups: List<Pair<String, List<MediaCard>>>, val index: Int) {
    val flat: List<MediaCard> get() = groups.flatMap { it.second }

    /** The channel [delta] away, round past either end as a TV's channels go; null with no other channel. */
    fun step(delta: Int): Int? {
        val n = flat.size
        return if (n < 2) null else ((index + delta) % n + n) % n
    }
}

enum class KeyboardLayout { T9, LETTERS }

/**
 * The search box and its remote keyboard. Both layouts type real characters into [text]; on T9 a
 * lettered key first opens [picking], its letters and digit to choose from (#305).
 */
data class SearchUi(
    val text: String = "",
    val layout: KeyboardLayout = KeyboardLayout.T9,
    val picking: String? = null,
    val suggest: SuggestResponse = SuggestResponse(),
    val submission: SearchSubmission? = null,
    /** When non-null, search is locked strictly to this single platform (#469). */
    val lockedMode: Mode? = null,
    val editingResults: Boolean = false,
) {
    // A hardware digit can open the picker directly over collapsed results.
    val keyboardOpen: Boolean get() = submission == null || editingResults || picking != null

    fun press(key: String): SearchUi =
        if (layout == KeyboardLayout.T9 && T9.options(key).isNotEmpty()) copy(picking = key) else copy(text = text + key, picking = null)

    fun pick(char: String): SearchUi =
        if (picking != null && char in T9.options(picking)) copy(text = text + char, picking = null) else this
    fun leavePane() = if (lockedMode == null && picking == null && !editingResults) this
        else copy(lockedMode = null, picking = null, editingResults = false)
    fun cancelPick() = copy(picking = null)
    fun backspace() = copy(text = text.dropLast(1), picking = null)
    fun withText(value: String) = copy(text = value, picking = null)

    /** Switching layouts keeps what was typed: both type the same characters. */
    fun toggleLayout() = copy(layout = if (layout == KeyboardLayout.T9) KeyboardLayout.LETTERS else KeyboardLayout.T9, picking = null)

    /** The core answers a typed query without hot words; keep the last ones for [candidates]. */
    fun withSuggest(r: SuggestResponse) = copy(suggest = if (r.hot.isEmpty()) r.copy(hot = suggest.hot) else r)

    /** Words offered next to the keyboard: the source's suggestions, then recent and hot words matching [text]. */
    fun candidates(): List<String> =
        (suggest.suggestions + (suggest.recent + suggest.hot).filter { T9.matches(text, it) }).distinct()
}

data class SearchSubmission(
    val query: String,
    val mode: Mode?,
    val load: Load<SearchResponse> = Load.Loading,
    val loadingMoreKeys: Set<String> = emptySet(),
)

internal fun dedupCards(base: List<MediaCard>, extra: List<MediaCard>, anchors: Set<String> = emptySet()): List<MediaCard> {
    val window = base.cardWindow()
    return window.appendFresh(window.fresh(extra), CARD_LIMIT, anchors)
}

internal fun SearchSection.mergePage(next: SearchSection, anchors: Set<String> = emptySet()): SearchSection =
    copy(
        items = dedupCards(items, next.items, anchors),
        nextCursor = if (next.error.isNotEmpty() && next.nextCursor.isEmpty()) nextCursor else next.nextCursor,
        error = next.error,
        errorCode = next.errorCode,
    )

internal fun SearchResponse.mergeSectionPage(sectionKey: String, next: SearchSection, anchors: Set<String> = emptySet()): SearchResponse =
    copy(
        sections = sections.map { sec ->
            if (sec.sectionKey == sectionKey) sec.mergePage(next, anchors) else sec
        },
    )

internal fun searchQueueFeedKey(query: String, sectionKey: String): String = "search:$sectionKey|$query"

data class LoginUi(val mode: Mode, val start: Load<QrStart> = Load.Loading, val message: String = "", val retry: Boolean = false)

data class SmsLoginUi(
    val mode: Mode,
    val mobile: String = "",
    val code: String = "",
    val sending: Boolean = false,
    val verifying: Boolean = false,
    val codeSent: Boolean = false,
    val cooldownSec: Int = 0,
    val notice: String = "",
    val error: String = "",
    val captchaRequired: Boolean = false,
)

data class PairUi(val peer: CompanionPeer, val code: String = "", val busy: Boolean = false, val error: String = "")

data class ToastUi(val message: String, val level: ToastLevel, val id: Long)

data class DiskUi(val sourceId: String, val sourceName: String, val path: List<String> = listOf("/"), val entries: Load<List<DiskEntry>> = Load.Loading)

/** A phone can open the remote's QR code only when it names the TV's LAN address, not loopback (#306). */
internal fun phoneCanReach(remoteWebUrl: String): Boolean {
    val host = remoteWebUrl.substringAfter("://", "").substringBefore('/').substringBeforeLast(':')
    return host.isNotEmpty() && host != "127.0.0.1" && host != "localhost"
}

/** Error code of MyTV calls made before any subscription is added (HTTP 409). */
const val NEED_SOURCE = "need_source"

/** need_companion for type-3 JAR sites this device could run once 本机解析 T3 is on (#747). */
const val NEED_LOCAL_T3 = "need_local_t3"

/** What turning 本机解析 T3 on costs, said wherever the app offers it. */
const val LOCAL_T3_OFFER = "本机解析会运行第三方代码，仅支持安装包已登记的 HTTPS 地址和 SHA-256 校验通过的 DEX 插件。请只使用可信订阅。"

/** [AppViewModel.restoreFocusKey] value asking the page's first card to take focus once it exists. */
const val FOCUS_FIRST = "\u0000first"

private const val PREF_START_ON_HUB = "startOnHub"
private const val STARTUP_ROUTE_BUDGET_MS = 750L

internal fun startupPlatforms(modes: List<ModeInfo>, hidden: Set<Mode>): List<Mode> =
    Mode.TV_PROFILE_MODES.filter { mode -> mode !in hidden && modes.any { it.id == mode } }

internal fun startupMode(
    lastModeId: String?,
    defaultMode: Mode,
    modes: List<ModeInfo>,
    hiddenModes: Set<Mode> = emptySet(),
): Mode? {
    val available = startupPlatforms(modes, hiddenModes)
    return defaultMode.takeIf { it in available }
        ?: available.firstOrNull { it.id == lastModeId }
        ?: available.firstOrNull()
}

internal data class ModeVisibilityUpdate(
    val settings: TvSettings,
    val fallbackActiveMode: Mode? = null,
    val blockedLastVisible: Boolean = false,
)

/**
 * Toggles [target] in [settings.hiddenModes], keeping at least one platform visible and moving
 * `defaultMode` / [activeMode] to the first remaining visible platform when hidden.
 */
internal fun toggleModeVisibility(
    settings: TvSettings,
    activeMode: Mode,
    target: Mode,
    modeInfos: List<ModeInfo> = emptyList(),
): ModeVisibilityUpdate {
    val hidden = settings.hiddenModes.toMutableList()
    if (target in hidden) {
        hidden.removeAll { it == target }
        return ModeVisibilityUpdate(settings = settings.copy(hiddenModes = hidden))
    }
    val nextHidden = (hidden + target).distinct()
    val visible = ModeGroup.visibleModes(nextHidden.toSet(), modeInfos)
    if (visible.isEmpty()) {
        return ModeVisibilityUpdate(settings = settings, blockedLastVisible = true)
    }
    val nextDefault = if (settings.defaultMode in nextHidden) visible.first() else settings.defaultMode
    val nextActive = if (activeMode in nextHidden) visible.first() else null
    return ModeVisibilityUpdate(
        settings = settings.copy(hiddenModes = nextHidden, defaultMode = nextDefault),
        fallbackActiveMode = nextActive,
    )
}

/**
 * [hidden] with tab [id] shown again, or hidden; null when [id] is the last of [all] still shown,
 * which stays (#753).
 */
internal fun toggleHiddenChannel(hidden: List<String>, all: List<String>, id: String): List<String>? = when {
    id in hidden -> hidden - id
    all.count { it !in hidden && it != id } == 0 -> null
    else -> hidden + id
}

/** Builds a D-pad channel switcher list, grouping Mode.LIVE rooms by their subscription group when >1 group exists. */
internal fun liveListFor(card: MediaCard, list: List<MediaCard>): LiveList {
    val lives = list.filter { it.isLive || it.source == Mode.LIVE }
        .let { if (it.any { c -> c.source == card.source && c.id == card.id }) it else listOf(card) + it }
        .distinctBy { "${it.source.id}:${it.id}" }
    val groupNames = lives.map { it.extra["group"]?.jsonPrimitive?.contentOrNull.orEmpty() }
    val distinctNonEmpty = groupNames.filter { it.isNotEmpty() }.distinct()
    val groups = if (distinctNonEmpty.size > 1) {
        val grouped = LinkedHashMap<String, MutableList<MediaCard>>()
        lives.forEachIndexed { i, c ->
            val g = groupNames[i].ifEmpty { "其他" }
            grouped.getOrPut(g) { mutableListOf() }.add(c)
        }
        grouped.entries.map { it.key to it.value.toList() }
    } else {
        listOf("" to lives)
    }
    val flatIndex = groups.flatMap { it.second }.indexOfFirst { it.source == card.source && it.id == card.id }.coerceAtLeast(0)
    return LiveList(groups, flatIndex)
}

internal const val MAX_LIVE_AUTO_DOWNGRADES = 4

/** Picks the next lower quality tier from a finest-first live quality list, or null at the lowest tier. */
internal fun nextLowerLiveQuality(qualities: List<QualityOption>): QualityOption? {
    if (qualities.size < 2) return null
    val activeIdx = qualities.indexOfFirst { it.active }
    return if (activeIdx >= 0) qualities.getOrNull(activeIdx + 1) else qualities.getOrNull(1)
}

private val qualityLines = Regex("""(?<!\d)(\d{3,4})(?!\d)""")

/** The lines a quality label names ("高清 1080P", "720p60", "normal_540_0", "4K 超清"), or null. */
private fun qualityLinesOf(label: String): Int? {
    qualityLines.find(label)?.let { return it.groupValues[1].toInt() }
    val upper = label.uppercase()
    return when {
        "8K" in upper -> 4320
        "4K" in upper -> 2160
        else -> null
    }
}

/**
 * The finest of an on-demand title's [qualities] with fewer lines than the active one, or null when
 * none is known to be lower. VOD lists come in each source's own order (Douyin puts 智能 first).
 * An active label naming no lines (Douyin's 智能 pick) takes [playingLines], the decoded stream's (#930).
 */
internal fun lowerResolutionQuality(qualities: List<QualityOption>, playingLines: Int? = null): QualityOption? {
    val current = qualities.firstOrNull { it.active } ?: return null
    val active = qualityLinesOf(current.label) ?: playingLines ?: return null
    if ("HDR" in current.label.uppercase()) {
        qualities.firstOrNull {
            !it.active && "HDR" !in it.label.uppercase() && qualityLinesOf(it.label) == active
        }?.let { return it }
    }
    return qualities
        .mapNotNull { q -> qualityLinesOf(q.label)?.takeIf { it < active }?.let { q to it } }
        .maxByOrNull { it.second }?.first
}

class AppViewModel internal constructor(
    app: Application,
    sleepScope: CoroutineScope? = null,
    sleepClockMs: () -> Long = SystemClock::elapsedRealtime,
) : AndroidViewModel(app) {
    constructor(app: Application) : this(app, null, SystemClock::elapsedRealtime)

    var core by mutableStateOf<CoreUi>(CoreUi.Starting)
        private set
    var client: CoreClient? = null
        private set
    var imageLoader by mutableStateOf<ImageLoader?>(null)
        private set
    var remoteWebUrl by mutableStateOf("")
        private set
    private var bridge: NativeReverseBridge? = null
    private var eventsJob: Job? = null

    // --- remote control ---
    var remote by mutableStateOf<RemoteState>(RemoteState.BrowseRail)
        private set
    private val _focus = MutableSharedFlow<Effect>(extraBufferCapacity = 8)
    /** [Effect.FocusRail] / [Effect.FocusContent] for the composition to act on. */
    val focusEffects: SharedFlow<Effect> = _focus
    private val _injectKeys = MutableSharedFlow<String>(extraBufferCapacity = 8)
    /** Phone-remote keys (`remote.key`) the activity replays as real key events. */
    val injectKeys: SharedFlow<String> = _injectKeys
    private val _exit = MutableSharedFlow<Unit>(extraBufferCapacity = 1)
    val exitRequests: SharedFlow<Unit> = _exit
    private var lastBackAt = 0L

    // --- browsing ---
    private val isTv: Boolean = isTvDevice(app)
    private val modePreferences = app.getSharedPreferences("browsing", Context.MODE_PRIVATE)
    // Legacy settings used TVBOX for both fresh installs and explicit TVBOX selections.
    private var startOnHub by mutableStateOf(modePreferences.all[PREF_START_ON_HUB] as? Boolean)
    internal val startupPlatform: Mode?
        get() = if (startOnHub ?: (settings.defaultMode == Mode.TVBOX)) null else
            startupMode(modePreferences.all["lastMode"] as? String, settings.defaultMode, modes, hiddenModes)

    internal fun cycleStartupPlatform() {
        val choices = startupPlatforms(modes, hiddenModes)
        if (choices.isEmpty()) return
        val next = choices.getOrNull(choices.indexOf(startupPlatform) + 1)
        saveSettings({ it.copy(defaultMode = next ?: it.defaultMode) }, hub = next == null) {}
    }

    private var channelsJob: Job? = null

    var hongguoList by mutableStateOf(modePreferences.getBoolean(PREF_HONGGUO_LIST, false))
        private set

    fun toggleHongguoLayout() {
        hongguoList = !hongguoList
        modePreferences.edit().putBoolean(PREF_HONGGUO_LIST, hongguoList).apply()
    }

    /** YouTube's browse grid as one column of full-width rows (#758), switched in its header or in settings. */
    var youtubeList by mutableStateOf(modePreferences.getBoolean(PREF_YOUTUBE_LIST, false))
        private set

    fun toggleYouTubeLayout() {
        youtubeList = !youtubeList
        modePreferences.edit().putBoolean(PREF_YOUTUBE_LIST, youtubeList).apply()
    }

    var themeMode by mutableStateOf(loadThemeMode(modePreferences, isTv))
        private set

    fun chooseThemeMode(mode: AppThemeMode) {
        themeMode = saveThemeMode(modePreferences, mode)
    }

    fun cycleThemeMode() {
        chooseThemeMode(AppThemeMode.next(themeMode))
    }

    var touchOrientation by mutableStateOf(loadTouchOrientation(modePreferences))
        private set

    fun chooseTouchOrientation(orientation: TouchScreenOrientation) {
        modePreferences.edit().putString(PREF_TOUCH_ORIENTATION, orientation.id).apply()
        touchOrientation = orientation
    }

    fun cycleTouchOrientation() = chooseTouchOrientation(TouchScreenOrientation.next(touchOrientation))

    var tvPlayerClockMode by mutableStateOf(loadTvPlayerClockMode(modePreferences))
        private set

    fun chooseTvPlayerClockMode(mode: TvPlayerClockMode) {
        modePreferences.edit().putString(PREF_TV_PLAYER_CLOCK, mode.id).apply()
        tvPlayerClockMode = mode
    }

    fun cycleTvPlayerClockMode() = chooseTvPlayerClockMode(TvPlayerClockMode.next(tvPlayerClockMode))

    var modes by mutableStateOf(Mode.entries.map { ModeInfo(it) })
        private set
    var mode by mutableStateOf(Mode.TVBOX)
        private set
    private var groupMemory by mutableStateOf(
        ModeGroupMemory.decode(modePreferences.all["groupModes"] as? String),
    )
    var channels by mutableStateOf<Load<List<ChannelTab>>>(Load.Loading)
        private set
    var channelId by mutableStateOf<String?>(null)
        private set
    var page by mutableStateOf(Page.HUB)
        private set
    val feeds = mutableStateMapOf<String, FeedState>()
    var hero by mutableStateOf<MediaCard?>(null)
        private set
    private var heroJob: Job? = null
    /**
     * Key of the card to refocus when it is composed again ([FOCUS_FIRST]: the first card of the
     * page, for a page that is still loading). Cleared by the card that takes focus or by any key.
     */
    private var pendingFocusKey by mutableStateOf<String?>(null)
    var restoreFocusKey: String?
        get() = pendingFocusKey
        set(value) {
            pendingFocusKey = value
            returningToFeed = false
        }

    // Restore focus within the saved viewport. An old off-screen card must not move it.
    internal var returningToFeed by mutableStateOf(false)
        private set

    var detail by mutableStateOf<DetailUi?>(null)
        private set
    private var postJob: Job? = null
    var dynamicPost by mutableStateOf<DynamicPostUi?>(null)
        private set
    var creator by mutableStateOf<CreatorUi?>(null)
        private set

    // --- playback ---
    private val settingsWrites = Mutex()
    private var settingsRevision = 0L
    internal var confirmedSettings by mutableStateOf(TvSettings())
        private set
    private var currentSettings by mutableStateOf(confirmedSettings)
    var settings: TvSettings
        get() = currentSettings
        private set(value) {
            val toggle = currentSettings.danmakuEnabled != value.danmakuEnabled
            currentSettings = value
            if (toggle) playback.syncLiveDanmaku()
        }
    var cinemaPrefs by mutableStateOf(TvCinemaPrefs.load(app))
        private set
    private var pendingWatchNext: WatchNextLaunch? = null

    fun updateCinemaPrefs(transform: (TvCinemaPrefs) -> TvCinemaPrefs) {
        val prev = cinemaPrefs
        val next = transform(prev)
        cinemaPrefs = next
        TvCinemaPrefs.save(getApplication(), next)
        if (prev.earcPassthrough != next.earcPassthrough || prev.frameRateMatch != next.frameRateMatch) {
            playback.applyCinemaPrefsChanged(reconfigureAudio = prev.earcPassthrough != next.earcPassthrough)
        }
    }

    val spiderActive: Boolean
        get() = bridge?.isSpiderProcessActive == true

    fun releaseSpiderNow() {
        bridge?.releaseSpiderNow()
        showToast("已回收 TVBox SpiderJar 进程")
    }

    fun openWatchNext(launch: WatchNextLaunch) {
        if (core != CoreUi.Ready) {
            pendingWatchNext = launch
            return
        }
        pendingWatchNext = null
        val card = MediaCard(
            source = launch.source,
            id = launch.id,
            episode = launch.episodeIndex + 1,
            progressSec = launch.positionSec,
        )
        val req = PlayRequest(
            source = launch.source,
            id = launch.id,
            episodeIndex = launch.episodeIndex,
        )
        val startAt = launch.positionSec.takeIf { it > 0 }
        playOrigin = card
        playbackQueue = PlaybackQueue(listOf(card), 0, null)
        if (launch.source == Mode.HONGGUO || launch.source == Mode.DOUYIN || launch.source == Mode.TIKTOK) {
            intent(UiIntent.PlayShort)
            resolve(req, startAtSec = startAt)
        } else {
            play(req, live = false, startAtSec = startAt)
        }
    }

    fun onAppBackgrounded() {
        onStop()
        silentWebDavPush()
    }

    private fun silentWebDavPull() {
        val c = client ?: return
        viewModelScope.launch {
            val view = runCatching { c.webdav() }.getOrNull() ?: return@launch
            webdav = view
            if (view.url.isBlank() || !view.passwordSet || !view.passphraseSet) return@launch
            runCatching { c.webdavRestore() }.onSuccess {
                refreshHistory()
                refreshAuth()
                loadModes()
                invalidateAllModes()
                webDavDirty = false
            }
        }
    }

    private fun silentWebDavPush() {
        if (!webDavDirty) return
        val c = client ?: return
        val view = webdav
        if (view.url.isBlank() || !view.passwordSet || !view.passphraseSet) return
        viewModelScope.launch {
            runCatching { c.webdavUpload() }.onSuccess { webDavDirty = false }
        }
    }

    val playback = PlaybackController(
        app,
        viewModelScope,
        { client },
        { settings },
        ::onPlaybackEnded,
        ::onLivePlayerError,
        ::onLivePlayerStall,
        onSkip = ::skipFromNotification,
        onVodDecodeFailure = ::onVodDecodeFailure,
        onVodStreamError = ::onVodStreamError,
        onFirstFrame = ::onPlayerFirstFrame,
        onPrefetchReady = ::onPrefetchReady,
        onPlayingStarted = ::onPlayerPlayingStarted,
        cinemaPrefs = { cinemaPrefs },
    )
    private var youtubeRecoveryAttempted = false
    private var vodRecoveredSessionId: String? = null
    private var deferredPostFrameJob: Job? = null
    val sleepTimer = SleepTimerController(sleepScope ?: viewModelScope, sleepClockMs, ::onSleepTimerExpired)
    var playbackQueue by mutableStateOf<PlaybackQueue?>(null)
        private set
    var liveList by mutableStateOf<LiveList?>(null)
        private set
    private val livePreferredQualityBySource = HashMap<Mode, String>()
    /** The on-demand quality a source plays at, this run, after a finer one failed to decode (#763). */
    private val decodableQualityBySource = HashMap<Mode, String>()
    private var liveRecoveryRoomKey = ""
    private var liveAutoDowngradeCount = 0
    private var liveFreshReconnectAttempted = false
    private var resolveJob: Job? = null
    private var activityStopped = false
    private var playbackStopped = false
    // Preserve the intended target across Home, even before the first session or mid-switch.
    private class PendingPlay(
        val request: PlayRequest, val startAtSec: Int?, val playWhenReady: Boolean,
        val beforeOpen: (() -> Unit)?, val autoAdvance: Boolean = false,
    )
    private var pendingPlay by mutableStateOf<PendingPlay?>(null)

    /** True while an automatic end-of-playback transition is loading or buffering the next item. */
    var isAutoAdvancing by mutableStateOf(false)
        private set

    /** Session key opened by an automatic end-of-playback transition so player chrome stays hidden. */
    var lastAutoAdvancedSessionKey by mutableStateOf<String?>(null)
        private set

    private fun clearAutoAdvance(clearSessionMarker: Boolean = true) {
        isAutoAdvancing = false
        if (clearSessionMarker) lastAutoAdvancedSessionKey = null
    }

    private fun onPlayerPlayingStarted() {
        if (isAutoAdvancing) isAutoAdvancing = false
    }

    private fun cancelResolve() {
        pendingPlay = null
        resolveJob?.cancel()
    }

    private val douyinRecommendations = listOf("recommend", "picks").associateBy { feedKey(Mode.DOUYIN, it) }
    private val pendingDislikes = mutableSetOf<String>()
    private val prefetched = LinkedHashMap<String, PlaySession>()
    private class Prefetch(val key: String, val task: Deferred<PlaySession>)
    private var prefetchInFlight: Prefetch? = null
    private var attemptedPrefetch: String? = null
    private var prefetchRequestRunning = false
    private val feedAccessOrder = ArrayDeque<String>()
    private val reusedFeeds = ArrayDeque<String>()
    private var webDavDirty = false
    private var authInitialized = false
    var comments by mutableStateOf<CommentsState?>(null)
        private set
    private var commentsJob: Job? = null
    var replyThreads by mutableStateOf(ReplyThreads())
        private set
    var videoDownload by mutableStateOf<VideoDownload?>(null)
        private set
    private var videoDownloadJob: Job? = null
    var shortDrawerTab by mutableStateOf(ShortDrawerTab.EPISODES)
        private set
    var requestedDrawerTab by mutableStateOf<String?>(null)
        private set
    var relatedWorks by mutableStateOf<Load<List<MediaCard>>?>(null)
        private set
    private var relatedWorksForId: String? = null
    private var relatedWorksJob: Job? = null

    // --- other panes ---
    var search by mutableStateOf(SearchUi())
        private set
    private var searchReturnPage: Page? = null
    private var searchReturnFocusKey: String? = null
    internal var diagnosticsOpen by mutableStateOf(false)
        private set

    fun openDiagnostics() {
        diagnosticsOpen = true
        refreshRemoteUrl()
    }
    fun closeDiagnostics() { diagnosticsOpen = false }

    fun publishDiagnosticsSnapshot(snapshot: DiagnosticsSnapshot) {
        val c = client ?: return
        viewModelScope.launch { runCatching { c.uploadDiagnosticsSnapshot(snapshot) } }
    }

    internal var settingsCategory by mutableStateOf(SettingsCategory.GENERAL)
    internal var pendingSettingsCategoryFocus by mutableStateOf<SettingsCategory?>(null)
    internal var focusedTarget by mutableStateOf<FocusedTarget>(FocusedTarget.Rail())
        private set
    var history by mutableStateOf<Load<List<MediaCard>>>(Load.Loading)
        private set
    var auth by mutableStateOf(AuthStatus())
        private set
    var login by mutableStateOf<LoginUi?>(null)
        private set
    var smsLogin by mutableStateOf<SmsLoginUi?>(null)
        private set
    private var loginJob: Job? = null
    private var smsCooldownJob: Job? = null
    var companion by mutableStateOf(CompanionStatus())
        private set
    var peers by mutableStateOf<Load<List<CompanionPeer>>?>(null)
        private set
    var pairing by mutableStateOf<PairUi?>(null)
        private set
    var companionManualOpen by mutableStateOf(false)
        private set
    var sources by mutableStateOf<Load<TvboxSources>>(Load.Loading)
        private set
    var disk by mutableStateOf<DiskUi?>(null)
        private set
    var liveGroups by mutableStateOf<Load<List<LiveGroup>>>(Load.Loading)
        private set
    private var toastSequence = 0L
    var toast by mutableStateOf<ToastUi?>(null)
        private set
    internal var cloudSyncClockMs: () -> Long = { SystemClock.elapsedRealtime() }
    private var lastHongguoCloudSyncMs: Long = Long.MIN_VALUE
    private var hongguoCloudSyncJob: Job? = null

    init {
        viewModelScope.launch { ApkInstall.events.collect(::onInstallEvent) }
        val app = getApplication<Application>()
        // Starting again would only crash again: show why, and start on 重试.
        val dataDir = CoreRuntime.dataDir(app)
        val device = CoreRuntime.deviceLine(app)
        val crash = CoreRuntime.previousCrash(dataDir, device, nativeLines = null)
        if (crash == null) {
            startCore()
        } else {
            core = CoreUi.Crashed(crash)
            viewModelScope.launch {
                val native = NativeCrash.readCrashBuffer()
                if (core is CoreUi.Crashed) CoreRuntime.previousCrash(dataDir, device, native)?.let { core = CoreUi.Crashed(it) }
            }
        }
    }

    fun startCore() {
        core = CoreUi.Starting
        viewModelScope.launch {
            val app = getApplication<Application>()
            when (val r = CoreRuntime.start(app, NativeReverseBridge.currentProxy(app))) {
                is CoreStart.LibraryMissing -> core = CoreUi.Missing(r.reason)
                is CoreStart.Failed -> core = CoreUi.Failed(r.message)
                is CoreStart.Ready -> {
                    launch { MediaDiskCache.initialize(app) }
                    val c = CoreClient(r.endpoint)
                    client = c
                    imageLoader?.shutdown()
                    imageLoader = CoverImages.loader(app, c)
                    remoteWebUrl = r.endpoint.remoteWebUrl
                    bridge?.stop()
                    bridge = NativeReverseBridge(app, c, viewModelScope).also { it.start() }
                    eventsJob?.cancel()
                    eventsJob = launch { c.events(onConnected = { viewModelScope.launch { refreshCompanion() } }).collect(::onEvent) }
                    refreshHistory()
                    initializeBrowsing(c)
                    restartCatalogs()
                    silentWebDavPull()
                    if (r.endpoint.remoteWebUrl.isBlank() || r.endpoint.remoteWebUrl.contains("127.0.0.1") || r.endpoint.remoteWebUrl.contains("localhost")) {
                        refreshRemoteUrl()
                    }
                }
            }
        }
    }

    /** Commit one landing page. Slow local reads must not take over an interactive Hub. */
    internal suspend fun initializeBrowsing(c: CoreClient) = coroutineScope {
        val revision = settingsRevision
        page = Page.HUB
        fun reveal() {
            core = CoreUi.Ready
            pendingWatchNext?.let(::openWatchNext)
        }
        if (pendingWatchNext != null) reveal()
        val fallback = launch {
            delay(STARTUP_ROUTE_BUDGET_MS)
            if (core != CoreUi.Ready) reveal()
        }
        val catalogJob = async { runCatching { c.modes() }.getOrNull() }
        val saved = runCatching { c.settings() }.getOrNull()
        ensureActive()
        if (revision == settingsRevision && saved != null) {
            confirmedSettings = saved
            settings = saved
            bridge?.setLocalT3(saved.tvboxLocalT3)
        }
        val catalog = catalogJob.await()
        ensureActive()
        fallback.cancel()
        if (!catalog.isNullOrEmpty()) modes = catalog
        if (core != CoreUi.Ready) {
            if (pendingWatchNext == null && saved != null && !catalog.isNullOrEmpty()) {
                startupPlatform?.let(::selectMode)
            }
            reveal()
        }
    }

    fun coverUrl(card: MediaCard): String {
        val c = client ?: return card.cover
        return if (card.cover.isBlank()) "" else c.imageUrl(card.cover, card.source)
    }

    fun imageUrl(raw: String, source: Mode = mode): String {
        val c = client ?: return raw
        return if (raw.isBlank()) "" else c.imageUrl(raw, source)
    }

    fun sessionCoverUrl(session: PlaySession?): String {
        val raw = session?.cover?.takeIf { it.isNotBlank() }
            ?: playOrigin?.takeIf { session == null || (it.source == session.source && it.id == session.id) }?.cover.orEmpty()
                .ifBlank {
                    val detCard = detail?.load?.valueOrNull?.card ?: detail?.card
                    detCard?.takeIf { session == null || (it.source == session.source && it.id == session.id) }?.cover.orEmpty()
                }
        if (raw.isBlank()) return ""
        val src = session?.source ?: playOrigin?.source ?: mode
        return client?.imageUrl(raw, src) ?: raw
    }

    // ---------------------------------------------------------------- remote control

    var playerInputTick by mutableIntStateOf(0)
        private set

    fun showPlayerChrome() {
        isAutoAdvancing = false
        playerInputTick++
    }

    /** Feeds one key into the state machine; false hands it to Compose focus. */
    fun cancelHeldKeys() {
        val transition = RemoteMachine.cancelHeldKeys(remote)
        if (transition.state != remote) apply(transition)
    }

    fun onKey(input: KeyInput): Boolean {
        if (input.phase == KeyPhase.DOWN) {
            val target = focusedTarget as? FocusedTarget.Card
            if (target != null) markBrowsing(target.feedKey)
            if (remote == RemoteState.BrowseContent && input.key == RemoteKey.DOWN && (page == Page.HUB || page == Page.HISTORY)) {
                markBrowsing(null)
            }
            if (remote == RemoteState.BrowseContent && input.key == RemoteKey.DOWN && page == Page.FEED) {
                channelId?.let { markBrowsing(feedKey(mode, it)) }
            }
        }
        if (restoreFocusKey == FOCUS_FIRST) restoreFocusKey = null
        if (sleepTimer.state.isExpired) {
            if (input.key == RemoteKey.BACK && input.phase == KeyPhase.DOWN) {
                dismissSleepExpired()
                return true
            }
            return false
        }
        if (diagnosticsOpen) {
            if (input.key == RemoteKey.BACK && input.phase == KeyPhase.DOWN) {
                closeDiagnostics()
                return true
            }
            return false
        }
        val activeDynamic = dynamicPost
        if ((remote as? RemoteState.Modal)?.kind == ModalKind.DYNAMIC_POST && activeDynamic != null && activeDynamic.fullscreenImage) {
            if (input.phase == KeyPhase.DOWN) {
                val total = activeDynamic.body?.images?.size ?: parseDynamicPost(activeDynamic.card).allImages.size
                when (input.key) {
                    RemoteKey.BACK, RemoteKey.OK -> {
                        setDynamicPostFullscreen(false)
                        return true
                    }
                    RemoteKey.LEFT, RemoteKey.PREVIOUS -> {
                        if (total > 1) stepDynamicPostImage(-1, total)
                        return true
                    }
                    RemoteKey.RIGHT, RemoteKey.NEXT -> {
                        if (total > 1) stepDynamicPostImage(+1, total)
                        return true
                    }
                    else -> Unit
                }
            }
            return false
        }
        if (input.key == RemoteKey.BACK && input.phase == KeyPhase.DOWN && remote == RemoteState.BrowseContent && backInsidePage()) return true
        val longLive = remote as? RemoteState.LongPlayer
        if (longLive != null && longLive.live && longLive.phase == LongPhase.Playing && playback.error != null && input.key == RemoteKey.OK) {
            if (input.phase == KeyPhase.DOWN && input.repeat == 0) reconnectLive()
            return true
        }
        if (remote is RemoteState.LongPlayer || remote is RemoteState.ShortFeed) showPlayerChrome()
        return apply(RemoteMachine.onKey(remote, input))
    }

    /** Back inside a pane with its own depth (disk folders, the pairing pad, the T9 letter picker, single-mode search) steps back there first. */
    private fun backInsidePage(): Boolean = when {
        page == Page.COMPANION && pairing != null -> { cancelPairing(); true }
        page == Page.COMPANION && companionManualOpen -> { closeCompanionManual(); true }
        page == Page.SEARCH && search.picking != null -> { cancelPick(); true }
        page == Page.SEARCH && search.editingResults -> { setKeyboardOpen(false); true }
        page == Page.SEARCH && search.lockedMode != null -> exitModeSearch()
        page == Page.FEED && currentChannel()?.kind == ChannelKind.DISK && disk != null -> diskUp()
        else -> false
    }

    /** Number keys on remotes that have them: the pairing code, else the T9 keyboard. */
    fun onDigit(digit: String): Boolean = when {
        digit !in T9.KEYS || sleepTimer.state.isExpired || diagnosticsOpen || remote !is RemoteState.Browse -> false
        page == Page.COMPANION && pairing != null -> { pairDigit(digit); true }
        page == Page.SEARCH && remote == RemoteState.BrowseContent -> { pressKey(digit); true }
        else -> false
    }

    fun intent(intent: UiIntent) {
        if (intent == UiIntent.FocusedRail && focusedTarget !is FocusedTarget.Rail) {
            focusedTarget = FocusedTarget.Rail()
        }
        apply(RemoteMachine.onIntent(remote, intent))
    }

    private fun apply(t: Transition): Boolean {
        val prev = remote
        remote = t.state
        if (prev is RemoteState.Modal && prev.kind == ModalKind.DYNAMIC_POST &&
            (t.state as? RemoteState.Modal)?.kind != ModalKind.DYNAMIC_POST
        ) {
            postJob?.cancel()
            dynamicPost = null
        }
        if (prev == RemoteState.DetailSheet && t.state is RemoteState.Browse) {
            detail = null
            relatedWorks = null
            relatedWorksForId = null
        }
        if (prev == RemoteState.CreatorSheet && t.state is RemoteState.Browse) {
            creator = null
        }
        if (prev is RemoteState.Modal &&
            (prev.kind == ModalKind.CONTEXT_MENU || prev.kind == ModalKind.DYNAMIC_POST) &&
            t.state == RemoteState.BrowseContent && restoreFocusKey == null
        ) {
            val card = focusedTarget as? FocusedTarget.Card
            if (card != null && card.fromPage == page) {
                restoreFocusKey = card.focusKey
            }
        }
        t.effects.forEach(::run)
        return t.consumed
    }

    private fun run(effect: Effect) {
        when (effect) {
            Effect.FocusRail -> _focus.tryEmit(effect)
            Effect.FocusContent -> {
                if (restoreFocusKey == null) restoreFocusKey = FOCUS_FIRST
                _focus.tryEmit(effect)
            }
            Effect.RequestExit -> {
                val now = SystemClock.uptimeMillis()
                if (now - lastBackAt < 2_000) _exit.tryEmit(Unit) else showToast("再按一次返回键退出")
                lastBackAt = now
            }
            Effect.ClosePlayer -> {
                audioPlayerMinimized = false
                clearAutoAdvance()
                cancelResolve()
                relatedWorksJob?.cancel()
                val closing = playback.session
                closing?.let(::syncDetailWatched)
                playback.close()
                // 继续观看 shows what was just watched once its last report has landed (#979).
                if (closing != null && !closing.isLive) viewModelScope.launch {
                    playback.lastProgressReport?.join()
                    if (closing.source == Mode.HONGGUO) {
                        refreshHongguoHistory()
                        detail?.card?.takeIf { it.source == Mode.HONGGUO && it.id == closing.id }?.let(::fetchDetail)
                    } else {
                        requestHistory(newVisit = false)
                    }
                }
                playbackQueue = null
                returnCard = null
                liveList = null
                livePreferredQualityBySource.clear()
                resetLiveRecoveryState()
                resetComments()
                relatedWorks = null
                relatedWorksForId = null
                shortDrawerTab = ShortDrawerTab.EPISODES
                requestedDrawerTab = null
                playOrigin = null
                clearPrefetched()
            }
            Effect.TogglePlayPause -> playback.togglePlayPause()
            is Effect.SetPlaying -> playback.playWhenReady(effect.playing)
            is Effect.SeekBy -> playback.seekBy(effect.seconds)
            is Effect.Boost -> playback.boost(effect.on)
            is Effect.FeedStep -> shortStep(effect.delta)
            is Effect.VideoStep -> videoStep(effect.delta)
            is Effect.ChannelStep -> liveStep(effect.delta)
            is Effect.PageStep -> turnPage(effect.delta)
            Effect.CloseReader -> closeReader()
        }
    }

    // ---------------------------------------------------------------- events

    private fun onEvent(event: CoreEvent) {
        when (event) {
            is CoreEvent.TVBoxPreview -> {
                val key = feedKey(Mode.TVBOX, "discover")
                val pending = feeds[key] ?: return
                if (pending.batchId == event.requestId && pending.load == Load.Loading &&
                    event.shelf.id.startsWith("disc-") && event.shelf.items.isNotEmpty()
                ) {
                    feeds[key] = pending.copy(load = Load.Ready(FeedPage(shelves = listOf(event.shelf))), refreshing = true)
                }
            }
            is CoreEvent.HongguoPreview -> {
                warmingDrama?.accept(event.requestId, event.items)
                val key = feeds.entries.firstOrNull {
                    it.key.startsWith("hongguo/") && it.value.batchId == event.requestId
                }?.key ?: return
                val pending = feeds[key] ?: return
                if (pending.batchId == event.requestId && pending.load == Load.Loading && event.items.isNotEmpty()) {
                    feeds[key] = pending.copy(load = Load.Ready(FeedPage(items = event.items)), refreshing = true)
                }
            }
            is CoreEvent.RemoteSearch -> {
                leaveOverlays()
                val targetMode = Mode.fromId(event.mode)?.takeIf { it !in hiddenModes }
                if (targetMode != null && targetMode != mode) chooseMode(targetMode)
                searchReturnPage = null
                searchReturnFocusKey = null
                search = search.copy(lockedMode = null)
                setSearchText(event.query.trim())
                showPage(Page.SEARCH)
                submitSearch(event.query, allSources = event.mode == "all")
                _focus.tryEmit(Effect.FocusContent)
            }
            is CoreEvent.RemoteOpen -> {
                leaveOverlays()
                openCard(MediaCard(source = event.source, id = event.id, isLive = event.source == Mode.LIVE, extra = buildJsonObject { if (event.url.isNotEmpty()) put("url", event.url) }))
            }
            is CoreEvent.SourceAdded -> {
                showToast("手机已添加片源：${event.name.ifEmpty { event.kind }}")
                refreshSources()
                feeds.keys.filter { it.startsWith("${Mode.TVBOX.id}/") }.forEach(feeds::remove)
                if (mode == Mode.TVBOX) loadChannels(Mode.TVBOX)
            }
            is CoreEvent.ProxyUpdated -> showToast(if (event.proxyUrl.isEmpty()) "已关闭代理" else "代理已更新：${event.proxyUrl}")
            is CoreEvent.RemoteKeyPressed -> _injectKeys.tryEmit(event.key)
            is CoreEvent.Handoff -> {
                leaveOverlays()
                val label = if (event.card.source == Mode.LIVE) "正在播放直播：${event.card.title}" else "已从电脑接力：${event.card.title}"
                showToast(label)
                if (event.card.isLive || event.card.source == Mode.LIVE) {
                    val candidates = feeds.values.flatMap { it.load.valueOrNull?.items.orEmpty() }.filter { it.source == event.card.source }
                    liveList = liveListFor(event.card, candidates)
                }
                // `episode` here is the 0-based index (internal/companion Handoff); the card's is 1-based.
                val req = PlayRequest(event.card.source, event.card.id, episodeIndex = event.episode, extra = event.card.extra)
                playOrigin = event.card
                play(req, live = event.card.isLive || event.card.source == Mode.LIVE, startAtSec = event.positionSec)
            }
            is CoreEvent.CompanionChanged -> {
                companion = companion.copy(paired = event.paired, online = event.online, peerName = event.peerName)
                if (settings.tvboxLocalT3) {
                    invalidateMode(Mode.TVBOX)
                    if (mode == Mode.TVBOX && channelId == "sources") refreshSources()
                }
                if (page == Page.COMPANION) viewModelScope.launch { refreshCompanion() }
            }
            is CoreEvent.AuthUpdated -> {
                webDavDirty = true
                modes = modes.map { if (it.id == event.mode) it.copy(signedIn = event.signedIn, needsLogin = !event.signedIn && it.needsLogin) else it }
                if (event.signedIn) showToast("${event.mode.fallbackLabel} 已登录 ${event.account}")
                if (login?.mode == event.mode && event.signedIn) closeLogin()
                if (phoneRemoteLoginMode == event.mode && event.signedIn) closeModal()
                viewModelScope.launch { refreshAuth() }
                invalidateMode(event.mode)
            }
            is CoreEvent.Toast -> showToast(event.message, event.level)
            is CoreEvent.DownloadUpdated -> Unit // Only phones have an offline download queue.
            is CoreEvent.Unknown -> Unit
        }
    }

    /** A phone action takes over the screen: drop players, details and modals first. */
    /** MyTV has no subscription yet (`need_source`): go to its source manager, or the phone remote. */
    fun openSources() {
        leaveOverlays()
        val tab = channels.valueOrNull?.firstOrNull { it.kind == ChannelKind.SOURCES }
        if (mode == Mode.TVBOX && tab != null) {
            selectChannel(tab)
            run(Effect.FocusContent)
        } else {
            openPhoneRemote()
        }
    }

    private fun leaveOverlays() {
        sleepTimer.dismissExpired()
        when (remote) {
            is RemoteState.LongPlayer, is RemoteState.ShortFeed -> intent(UiIntent.ClosePlayer)
            is RemoteState.Reader -> intent(UiIntent.CloseReader)
            else -> Unit
        }
        if (remote is RemoteState.Modal) intent(UiIntent.CloseModal)
        closeCompanionManual()
        if (remote == RemoteState.DetailSheet) {
            detail = null
            relatedWorks = null
            relatedWorksForId = null
        }
        if (remote == RemoteState.CreatorSheet) {
            creator = null
        }
        if (remote == RemoteState.DetailSheet || remote == RemoteState.CreatorSheet || remote is RemoteState.ModePicker || remote is RemoteState.Browse) remote = RemoteState.BrowseContent
    }

    fun showToast(message: String, level: ToastLevel = ToastLevel.INFO) {
        toast = ToastUi(message, level, ++toastSequence)
    }

    internal fun dismissToast(shown: ToastUi) {
        if (toast?.id == shown.id) toast = null
    }

    private fun showError(e: Throwable) {
        val detail = (e as? CoreException)?.detail
        val hint = when (detail?.action) {
            ErrorAction.LOGIN -> "（到 设置 → 平台与账号 扫码登录）"
            ErrorAction.PROXY -> if (detail.code == "youtube_verification") "" else "（需要代理：手机扫码助手里填写）"
            ErrorAction.COMPANION -> if (detail.code == NEED_LOCAL_T3) "（需要桌面伴侣，或在设置开启本机解析 T3）" else "（需要桌面伴侣在线）"
            else -> if (detail?.code == NEED_SOURCE) "（MyTV → 片源，或用手机扫码助手粘贴订阅）" else ""
        }
        showToast((detail?.message ?: e.message ?: "出错了") + hint, ToastLevel.ERROR)
    }

    private fun errorOf(e: Throwable): ErrorDetail =
        (e as? CoreException)?.detail ?: ErrorDetail(code = "io", message = e.message ?: "网络错误", action = ErrorAction.RETRY)

    // ---------------------------------------------------------------- modes & feeds

    private suspend fun loadModes() {
        val c = client ?: return
        runCatching { c.modes() }.onSuccess { list -> if (list.isNotEmpty()) modes = list }
    }

    val hiddenModes: Set<Mode> get() = settings.hiddenModes.toSet()

    fun modeInfo(m: Mode = mode): ModeInfo = modes.firstOrNull { it.id == m } ?: ModeInfo(m)

    fun primaryMode(group: ModeGroup): Mode = groupMemory.primaryMode(group, mode, hiddenModes, modes)

    fun chooseMode(m: Mode) {
        if (modes.none { it.id == m } || m in hiddenModes) return
        groupMemory = groupMemory.remember(m, modes)
        modePreferences.edit()
            .putString("lastMode", m.id)
            .putString("groupModes", groupMemory.encode())
            .apply()
        selectMode(m)
        catalogQuietUntil = SystemClock.elapsedRealtime() + 800
    }

    var launchCatalogs by mutableStateOf(modePreferences.all["launchCatalogs"] as? Boolean ?: true)
        private set
    private var catalogJob: Job? = null
    private var warmingDrama: DramaWarmup? = null
    private var coverJob: Job? = null
    private var posterJob: Job? = null
    private val pendingPosters = ArrayDeque<MediaCard>()

    internal fun fillDramaPosters(cards: List<MediaCard>, background: Boolean = false) {
        val c = client ?: return
        if (cards.firstOrNull()?.source != Mode.HONGGUO || !canPrepareCatalog(Mode.HONGGUO)) return
        val work = (if (background) pendingPosters + cards else cards + pendingPosters).asSequence()
            .filter { it.source == Mode.HONGGUO && !it.isLive && it.cover.contains("cache=thumb-v1") }
            .distinctBy { it.id }.take(300).toList()
        pendingPosters.clear()
        pendingPosters.addAll(work)
        if (posterJob?.isActive == true) return
        posterJob = viewModelScope.launch {
            var failures = 0
            while (pendingPosters.isNotEmpty() && client === c && canPrepareCatalog(Mode.HONGGUO)) {
                ensureActive()
                val card = pendingPosters.removeFirst()
                val result = try {
                    c.warmDramaPoster(card)
                } catch (e: java.io.IOException) {
                    PosterWarmResult.FAILED
                }
                ensureActive()
                if (client !== c) return@launch
                when (result) {
                    PosterWarmResult.STORED -> failures = 0
                    PosterWarmResult.REFRESHING -> continue
                    PosterWarmResult.FAILED -> if (++failures >= 3) break
                    PosterWarmResult.QUOTA -> {
                        pendingPosters.clear()
                        break
                    }
                }
            }
        }
    }
    private var catalogQuietUntil by mutableStateOf(0L)

    var cacheUsageVersion by mutableStateOf(0)
    var clearingCache by mutableStateOf(false)

    fun toggleLaunchCatalogs() {
        launchCatalogs = !launchCatalogs
        modePreferences.edit().putBoolean("launchCatalogs", launchCatalogs).apply()
        restartCatalogs()
    }

    fun clearGeneralCache() {
        val c = client ?: return
        if (clearingCache) return
        clearingCache = true
        cancelCatalogWarmup()
        channelsJob?.cancel()
        // Drop active feed entries upfront so in-flight loadFeed/refreshFeed jobs
        // fail their ownership checks and cannot repopulate memory after clear.
        feeds.clear()
        feedAccessOrder.clear()
        reusedFeeds.clear()
        knownChannels.clear()
        clearPrefetched()
        viewModelScope.launch {
            val coreResult = runCatching { c.clearCache("all") }
            val coilResult = runCatching {
                withContext(Dispatchers.IO) {
                    imageLoader?.memoryCache?.clear()
                    imageLoader?.diskCache?.clear()
                }
            }
            invalidateAllModes(restartWarmup = page != Page.SETTINGS)
            clearingCache = false
            cacheUsageVersion++
            val failure = coreResult.exceptionOrNull() ?: coilResult.exceptionOrNull()
            if (failure == null) {
                showToast("已清理全部通用缓存")
            } else {
                showToast("清理缓存失败：${errorOf(failure).message}", ToastLevel.ERROR)
            }
        }
    }

    fun clearVideoCache() {
        if (clearingCache) return
        clearingCache = true
        val prefetchJob = playback.cancelMediaPrefetch()
        clearPrefetched()
        viewModelScope.launch {
            prefetchJob?.join()
            MediaDiskCache.clear(getApplication())
            clearingCache = false
            cacheUsageVersion++
            showToast("已清理点播视频缓存")
        }
    }

    private fun cancelCatalogWarmup() {
        catalogJob?.cancel()
        warmingDrama = null
        posterJob?.cancel()
        pendingPosters.clear()
        coverJob?.cancel()
    }

    private fun restartCatalogs() {
        cancelCatalogWarmup()
        val c = client ?: return
        val app = getApplication<Application>()
        val loader = imageLoader ?: return
        if (!launchCatalogs || activityStopped || core != CoreUi.Ready) return
        catalogJob = viewModelScope.launch {
            delay(350)
            val network = app.warmNetwork()
            if (network == WarmNetwork.OFF) return@launch
            val light = network == WarmNetwork.LIGHT
            val preferred = modePreferences.all["lastMode"] as? String ?: history.valueOrNull?.firstOrNull()?.source?.id
            val jobs = runCatching { c.warmPlan(preferred, light) }.getOrNull() ?: return@launch
            suspend fun idle(): Boolean {
                awaitCatalogIdle(SystemClock::elapsedRealtime) {
                    if (playback.session != null || pendingPlay != null ||
                        feeds.values.any { it.load == Load.Loading || it.loadingMore || it.refreshing }
                    ) null else catalogQuietUntil
                }
                ensureActive()
                return !activityStopped && launchCatalogs && client === c && app.warmNetwork() == network
            }
            suspend fun prepare(job: CatalogJob) {
                if (!idle()) return
                if (job.mode in hiddenModes || modes.none { it.id == job.mode }) return
                val key = feedKey(job.mode, job.channel)
                fun claimed() = feeds[key]?.filter == job.filter
                if (claimed()) return
                val page = runCatching {
                    val local = c.feedPreview(job.mode, job.channel, filter = job.filter, prefetch = true)
                    if (local.warmFresh) local else {
                        if (job.filter.isNotEmpty() && job.mode == Mode.BILI) delay(400)
                        if (!idle() || job.mode in hiddenModes || claimed()) return
                        if (job.mode == Mode.HONGGUO && job.channel == "recommend" && local.items.isEmpty()) {
                            val warm = DramaWarmup()
                            warmingDrama = warm
                            try {
                                c.feed(job.mode, job.channel, batch = warm.id, prefetch = true)
                            } finally {
                                if (warmingDrama === warm) warmingDrama = null
                            }
                        } else {
                            c.feed(job.mode, job.channel, filter = job.filter, prefetch = true)
                        }
                    }
                }.getOrNull() ?: return
                if (light) return
                if (job.filter.isNotEmpty()) {
                    if (job.mode == Mode.HONGGUO) fillDramaPosters(page.items, background = true)
                    return
                }
                val config = app.resources.configuration
                val columns = when {
                    job.mode == Mode.YOUTUBE && youtubeList -> 1
                    job.mode == Mode.HONGGUO && hongguoList -> 1
                    job.mode == Mode.HONGGUO -> 5
                    else -> 4
                }
                val rows = (config.screenHeightDp / 180 + 1).coerceIn(1, 5)
                val anchor = FeedPosition(app.getSharedPreferences("catalog-positions-v1", 0), page.positionKey, page.items.map { it.pageId() })
                val firstIndex = if (page.shelves.isNotEmpty()) 0 else anchor.index
                val isPrimary = job.mode.id == preferred || job.mode == mode
                val coverLimit = if (isPrimary) minOf(columns * rows * 2, 16) else minOf(columns * rows, 12)
                val cards = page.warmCards(coverLimit, firstIndex)
                if (job.mode == Mode.HONGGUO) {
                    // Include hero and shelf posters in the same ID-deduplicated queue.
                    fillDramaPosters(if (isPrimary) page.items else cards + page.items, background = true)
                }
                warmLaunchCovers(
                    cards, primary = isPrimary,
                    ready = { idle() && job.mode !in hiddenModes && !claimed() },
                    store = c::warmVideoThumbnail,
                    decode = { card -> runCatching { prepareCover(app, loader, c, card, memoryWrite = isPrimary) } },
                )
            }
            val lanes = jobs.groupBy { it.mode }.values.toList()
            val maxLanes = when {
                light -> 1
                runCatching { android.os.Process.is64Bit() }.getOrDefault(true) -> minOf(lanes.size, 2)
                else -> 1
            }
            lanes.warmParallel(maxLanes) lane@{ group ->
                val source = group.first().mode
                for (job in group) prepare(job)
                if (light) return@lane
                suspend fun stage(name: String) {
                    if (!idle() || source in hiddenModes) return
                    val next = runCatching { c.warmPlan(preferred, false, name, source) }.getOrDefault(emptyList())
                    for (job in next) if (job.mode == source && (name == "channels" || job.filter.isNotEmpty())) prepare(job)
                }
                if (source == Mode.RENREN) stage("channels")
                if (source in listOf(Mode.BILI, Mode.HONGGUO, Mode.RENREN)) stage("filters")
                if (source == Mode.HONGGUO) stage("boards")
            }
        }
    }

    internal fun canPrepareCatalog(source: Mode) = launchCatalogs && !activityStopped && pendingPlay == null &&
        playback.session == null && source !in hiddenModes && getApplication<Application>().warmNetwork() == WarmNetwork.FULL

    internal suspend fun prepareCatalogTail(cards: List<MediaCard>, localOnly: Boolean) {
        val c = client ?: return
        val loader = imageLoader ?: return
        catalogQuietUntil = SystemClock.elapsedRealtime() + 800
        delay(100)
        for (card in cards.distinctBy { it.cover }) {
            currentCoroutineContext().ensureActive()
            if (client !== c || !canPrepareCatalog(card.source)) return
            runCatching { prepareCover(getApplication<Application>(), loader, c, card, localOnly = localOnly, interactive = true) }
        }
    }

    internal fun loadYouTubeShelf(id: String, token: String, prefetch: Boolean) {
        val c = client ?: return
        val key = feedKey(Mode.YOUTUBE, "library")
        val st = feeds[key] ?: return
        val shelf = st.load.valueOrNull?.shelves?.firstOrNull { it.id == id } ?: return
        if (st.refreshing || !shelf.hasMore || token.isEmpty() || token != shelf.cursor || id in st.loadingShelves) return
        if (prefetch && (id == "FEhistory" || id in st.failedShelves || !canPrepareCatalog(Mode.YOUTUBE))) return
        feeds[key] = st.copy(loadingShelves = st.loadingShelves + id, failedShelves = st.failedShelves - id)
        viewModelScope.launch {
            val page = runCatching { c.feed(Mode.YOUTUBE, "library", token, prefetch = prefetch) }.getOrNull()
            val current = feeds[key] ?: return@launch
            val base = current.load.valueOrNull ?: return@launch
            if (client !== c || base.shelves.none { it === shelf } || id !in current.loadingShelves) return@launch
            val done = current.copy(loadingShelves = current.loadingShelves - id)
            if (page == null) {
                feeds[key] = done.copy(failedShelves = done.failedShelves + id)
                return@launch
            }
            val window = shelf.items.cardWindow()
            val fresh = window.fresh(page.items)
            val more = fresh.isNotEmpty() && page.hasMore && page.nextCursor != token && page.nextCursor.startsWith("$id|")
            val updated = shelf.copy(items = window.appendFresh(fresh, CARD_LIMIT, pageAnchors(key)),
                cursor = if (more) page.nextCursor else "", hasMore = more)
            feeds[key] = done.copy(load = Load.Ready(base.copy(shelves = base.shelves.map { if (it === shelf) updated else it })))
        }
    }

    fun prepareCardWindow(cards: List<MediaCard>, first: Int, visible: Int) {
        if (!launchCatalogs || first !in cards.indices || visible <= 0) return
        val c = client ?: return
        val loader = imageLoader ?: return
        val app = getApplication<Application>()
        catalogQuietUntil = SystemClock.elapsedRealtime() + 800
        coverJob?.cancel()
        coverJob = viewModelScope.launch {
            delay(180)
            val window = cards.asSequence().drop(first).take(visible.coerceAtMost(30) * 2).distinctBy { it.cover }
            window.toList().warmParallel(1) { card ->
                ensureActive()
                if (activityStopped || pendingPlay != null || playback.session != null || client !== c ||
                    app.warmNetwork() != WarmNetwork.FULL || card.source in hiddenModes
                ) return@warmParallel
                runCatching { prepareCover(app, loader, c, card) }
            }
        }
    }


    /** Switches active mode without leaving the current pane (e.g. when hiding the active mode in Settings). */
    private fun switchActiveModeInBackground(m: Mode) {
        if (modes.none { it.id == m }) return
        groupMemory = groupMemory.remember(m, modes)
        modePreferences.edit()
            .putString("lastMode", m.id)
            .putString("groupModes", groupMemory.encode())
            .apply()
        if (m != mode) {
            searchJob?.cancel()
            suggestJob?.cancel()
            searchReturnPage = null
            searchReturnFocusKey = null
            search = SearchUi(text = search.text, layout = search.layout)
            mode = m
            hero = null
            channelId = null
            loadChannels(m)
        }
    }

    private val knownChannels = mutableMapOf<Mode, List<ChannelTab>>()
    private var nextVisit = 0L
    var detailVisit by mutableStateOf(0L)
        private set
    var rootVisit by mutableStateOf(0L)
        private set
    var channelVisit by mutableStateOf(0L)
        private set
    var subscriptionId by mutableStateOf("")
        private set

    private fun resetBrowseTarget() {
        heroJob?.cancel()
        hero = null
        restoreFocusKey = null
        lastFocusKey = null
        returnCard = null
        if (focusedTarget is FocusedTarget.Card) focusedTarget = FocusedTarget.ContentOther
    }

    fun selectMode(m: Mode) {
        val repeated = m == mode && page == Page.FEED
        resetBrowseTarget()
        if (!repeated) rootVisit = ++nextVisit
        groupMemory = groupMemory.remember(m)
        if (m != mode) {
            searchJob?.cancel()
            suggestJob?.cancel()
            searchReturnPage = null
            searchReturnFocusKey = null
            search = SearchUi(text = search.text, layout = search.layout)
        }
        if (page == Page.SEARCH) search = search.leavePane()
        if (m != mode || channels !is Load.Ready) {
            mode = m
            channelId = null
            channelsJob?.cancel()
            val cached = knownChannels[m]
            if (cached == null) loadChannels(m) else channels = Load.Ready(cached)
        }
        val target = if (repeated) currentChannel() else channels.valueOrNull?.firstOrNull()
        if (target != null) selectChannel(target, resetFilters = !repeated)
        page = Page.FEED
        bridge?.notifyActiveMode(m)
    }

    private fun loadChannels(m: Mode) {
        val c = client ?: return
        channelsJob?.cancel()
        knownChannels.remove(m)
        channels = Load.Loading
        channelsJob = viewModelScope.launch {
            val result = runCatching { c.channels(m) }
            ensureActive()
            channels = result.fold({ Load.Ready(it) }, { Load.Failed(errorOf(it)) })
            val list = channels.valueOrNull.orEmpty()
            if (list.isNotEmpty()) knownChannels[m] = list
            if (channelId == null || list.none { it.id == channelId }) list.firstOrNull()?.let { selectChannel(it, showFeed = false) }
        }
    }

    fun currentChannel(): ChannelTab? = channels.valueOrNull?.firstOrNull { it.id == channelId }

    fun selectChannel(tab: ChannelTab, showFeed: Boolean = true, resetFilters: Boolean = false) {
        val repeated = !resetFilters && showFeed && page == Page.FEED && channelId == tab.id
        if (showFeed || page == Page.FEED) resetBrowseTarget()
        // Keep the subscription rail mounted on reselect. Only the right pane gets a new visit.
        if (!repeated || mode != Mode.YOUTUBE || tab.id != "subs") channelVisit = ++nextVisit
        if (!repeated) {
            subscriptionId = ""
            disk = null
        }
        channelId = tab.id
        if (showFeed) {
            searchReturnPage = null
            searchReturnFocusKey = null
            search = search.leavePane()
            page = Page.FEED
        }
        val previous = feeds[feedKey(mode, tab.id)]
        val keepSelection = reusableCatalog(mode, tab.id) && !previous?.load?.valueOrNull?.positionKey.isNullOrEmpty()
        val filter = if (repeated || keepSelection) previous?.filter.orEmpty() else emptyMap()
        when (tab.kind) {
            ChannelKind.SOURCES -> refreshSources()
            ChannelKind.DISK -> refreshSources()
            ChannelKind.LIVE -> if (mode == Mode.TVBOX) refreshLiveGroups() else loadFeed(mode, tab.id, filter)
            else -> if (mode == Mode.YOUTUBE && tab.id == "subs" && subscriptionId.isNotEmpty()) {
                selectSubscription(subscriptionId)
            } else loadFeed(mode, tab.id, filter)
        }
    }

    fun selectSubscription(id: String) {
        resetBrowseTarget()
        if (id.isNotEmpty()) markBrowsing(feedKey(Mode.YOUTUBE, "subs"))
        subscriptionId = id
        loadFeed(Mode.YOUTUBE, if (id.isEmpty()) "subs" else "author:$id", emptyMap())
    }

    fun showPage(p: Page) {
        resetBrowseTarget()
        rootVisit = ++nextVisit
        if (p != Page.SEARCH) {
            searchReturnPage = null
            searchReturnFocusKey = null
            search = search.leavePane()
        }
        if (focusedTarget is FocusedTarget.Card && (focusedTarget as FocusedTarget.Card).fromPage != p) {
            focusedTarget = FocusedTarget.ContentOther
        }
        page = p
        bridge?.notifyActiveMode(if (p == Page.FEED) mode else null)
        when (p) {
            Page.HUB, Page.HISTORY -> refreshHistory()
            Page.SETTINGS -> {
                viewModelScope.launch {
                    refreshAuth()
                    loadWebDav()
                }
            }
            Page.COMPANION -> viewModelScope.launch { refreshCompanion() }
            Page.SEARCH -> if (search.suggest.hot.isEmpty()) loadSuggest()
            Page.FEED -> Unit
        }
    }

    internal fun openSettingsCategory(category: SettingsCategory) {
        settingsCategory = category
        pendingSettingsCategoryFocus = category
        restoreFocusKey = null
        showPage(Page.SETTINGS)
        if (remote !is RemoteState.Browse) {
            leaveOverlays()
        }
        remote = RemoteState.BrowseContent
    }

    fun feedKey(m: Mode, channel: String) = catalogFeedKey(m, channel)

    private fun effectiveLoadedAt(page: FeedPage, now: Long = System.currentTimeMillis()): Long {
        val cachedMs = page.cachedAt * 1000L
        return if (page.cachedAt > 0L && cachedMs <= now) cachedMs else now
    }

    fun ensureFeed(m: Mode, channel: String, prefetch: Boolean = false) {
        val key = feedKey(m, channel)
        val st = feeds[key]
        if (st == null || st.load is Load.Failed || (m == Mode.HONGGUO && channel == "track") || (m == Mode.FANQIE && channel == "shelf")) {
            loadFeed(m, channel, st?.filter ?: emptyMap(), prefetch, explicit = false)
        } else if (st.load is Load.Ready && !st.refreshing && supportsFeedPreview(m, channel) &&
            (st.loadedAt > 0 || m == Mode.HONGGUO || m == Mode.FANQIE) &&
            (System.currentTimeMillis() - st.loadedAt) !in 0L until catalogLifetimeMs(m, channel, st.filter)
        ) {
            refreshFeed(m, channel)
        }
    }

    fun reloadFeed() {
        val ch = channelId ?: return
        resetBrowseTarget()
        if (mode == Mode.YOUTUBE && ch == "subs" && subscriptionId.isNotEmpty()) {
            loadFeed(mode, "author:$subscriptionId", emptyMap(), explicit = true)
        } else loadFeed(mode, ch, feeds[feedKey(mode, ch)]?.filter.orEmpty(), explicit = true)
    }

    /** Re-fetches the first page while the current one stays up, so a refresh never blanks the list. */
    private fun refreshFeed(m: Mode, channel: String) {
        val c = client ?: return
        val key = feedKey(m, channel)
        val st = feeds[key] ?: return
        if (st.refreshing) return
        // Dropping loadingMore makes an append still in flight stand down instead of landing on the new page.
        val now = st.copy(refreshing = true, loadingMore = false)
        feeds[key] = now
        viewModelScope.launch {
            val r = runCatching {
                c.feed(m, channel, "", st.filter, refresh = true).also {
                    check(!it.missingCatalog(m, channel, st.filter)) { "暂时没有返回内容，保留上次的列表" }
                }
            }
            ensureActive()
            val current = feeds[key]?.takeIf { it.visit == now.visit && it.refreshing } ?: return@launch
            feeds[key] = r.fold(
                { page ->
                    val updated = if (reusableCatalog(m, channel)) page.withCatalogTail(current.load.valueOrNull) else page
                    current.refreshed(updated).copy(loadedAt = effectiveLoadedAt(page), lastPageSize = 0)
                },
                {
                    showError(it)
                    current.copy(refreshing = false)
                },
            )
        }
    }

    /** Whether the current top tab is re-fetching behind the page on screen. */
    val browseRefreshing: Boolean
        get() = currentChannel()?.let { feeds[feedKey(mode, it.id)] }?.refreshing == true

    /** Steps to the neighbouring top tab, [step] -1 for the previous and +1 for the next; false at either end. */
    fun stepChannel(step: Int): Boolean {
        val tabs = channels.valueOrNull.orEmpty()
        val at = tabs.indexOfFirst { it.id == channelId }
        val next = tabs.getOrNull(at + step)?.takeIf { at >= 0 } ?: return false
        selectChannel(next)
        return true
    }

    fun setFilter(key: String, value: String) {
        val ch = channelId ?: return
        val old = feeds[feedKey(mode, ch)]?.filter ?: emptyMap()
        val base = if (mode == Mode.BILI && ch == "pgc" && key == "type" && value != (old[key] ?: "1")) {
            // Each category advertises different years, regions, styles and sort IDs.
            emptyMap()
        } else if (mode == Mode.HONGGUO && ch == "rank" && key == "content" && value != (old[key] ?: "all")) {
            old - "board"
        } else old
        resetBrowseTarget()
        loadFeed(mode, ch, base + (key to value))
    }

    private fun loadFeed(m: Mode, channel: String, filter: Map<String, String>, prefetch: Boolean = false,
                         explicit: Boolean = false, acquireCursor: Boolean = false) {
        val c = client ?: return
        val key = feedKey(m, channel)
        val prior = feeds[key]
        val catalog = reusableCatalog(m, channel)
        if (!explicit && !acquireCursor && prior != null && prior.filter == filter) {
            if (prior.refreshing || prior.load is Load.Loading || (catalog && prior.loadingMore)) return
            if (prior.reusable(m, channel, filter, System.currentTimeMillis())) {
                touchFeedLru(key, reused = true)
                return
            }
        }
        val pending = if (catalog && prior != null && prior.filter == filter && prior.load is Load.Ready) {
            prior.copy(refreshing = true, loadingMore = false, loadMoreError = null, lastPageSize = 0, interacted = false)
        } else (prior ?: FeedState()).entering(filter, ++nextVisit)
        feeds[key] = pending
        touchFeedLru(key)
        viewModelScope.launch {
            var owner = pending
            if (!explicit && !acquireCursor && (pending.head == null || pending.head.warmFresh || (catalog && pending.head.positionKey.isNotEmpty())) && (supportsFeedPreview(m, channel) || (!prefetch && m == Mode.YOUTUBE &&
                    (channel == "library" || channel == "subs" || channel.startsWith("author:"))))) {
                val preview = runCatching { c.feedPreview(m, channel, filter, prefetch) }.getOrNull()
                ensureActive()
                if (feeds[key] !== owner) return@launch
                if (preview != null && (preview.items.isNotEmpty() || preview.shelves.isNotEmpty() ||
                        (m == Mode.FANQIE && preview.filters.isNotEmpty()))) {
                    if (!prefetch && preview.warmFresh && preview.positionKey.isNotEmpty()) {
                        feeds[key] = pending.refreshed(if (catalog) preview.withCatalogTail(pending.load.valueOrNull) else preview).copy(loadedAt = effectiveLoadedAt(preview))
                        return@launch
                    }
                    owner = pending.copy(load = Load.Ready(if (catalog) preview.withCatalogTail(pending.load.valueOrNull) else preview), refreshing = true)
                    feeds[key] = owner
                }
            }
            val canStream = (m == Mode.HONGGUO && channel in listOf("recommend", "discover", "live_action", "comic")) ||
                (m == Mode.TVBOX && channel == "discover")
            val warm = warmingDrama?.takeIf { it.matches(m, channel, filter) }
            val batch = if (canStream && filter.isEmpty() && owner === pending && pending.head == null) {
                warm?.id ?: java.util.UUID.randomUUID().toString()
            } else null
            if (batch != null) {
                owner = warm?.preview?.let { pending.copy(load = Load.Ready(it), refreshing = true, batchId = batch) }
                    ?: pending.copy(batchId = batch)
                feeds[key] = owner
            }
            val resume = !explicit && m == Mode.HONGGUO && getApplication<Application>()
                .hasScrolledFeed(owner.load.valueOrNull?.positionKey.orEmpty())
            val result = runCatching {
                var page = c.feed(m, channel.removePrefix("creator:"), "", filter, batch, refresh = explicit, resume = resume, prefetch = prefetch)
                if (page.missingCatalog(m, channel, filter) && !prefetch && feeds[key] === owner && !owner.refreshing) {
                    ensureActive()
                    page = c.feed(m, channel, "", filter)
                }
                check(!page.missingCatalog(m, channel, filter)) { "暂时没有返回内容，请稍后重试" }
                page
            }
            ensureActive()
            val current = feeds[key] ?: return@launch
            if (current.visit != pending.visit || (current.load is Load.Ready && !current.refreshing)) return@launch
            owner = current
            feeds[key] = result.fold(
                { page ->
                    val updated = when {
                        catalog && explicit -> page.withCatalogTail(owner.load.valueOrNull)
                        explicit -> page
                        else -> page.preservingOrder(owner.load.valueOrNull, catalog || acquireCursor)
                    }
                    (if (acquireCursor) owner.copy(interacted = false) else owner).refreshed(updated).copy(batchId = null, loadedAt = effectiveLoadedAt(page))
                },
                { error ->
                    if (!owner.refreshing) pending.copy(load = Load.Failed(errorOf(error)))
                    else {
                        if (mode == m && channelId?.let { feedKey(m, it) } == key) showError(error)
                        owner.copy(refreshing = false, batchId = null,
                            loadMoreError = if (acquireCursor) errorOf(error).message else owner.loadMoreError)
                    }
                },
            )
        }
    }

    internal fun markBrowsing(key: String?) {
        if (key == null) {
            if (page == Page.HUB || page == Page.HISTORY) historyInteracted = true
            return
        }
        val state = feeds[key] ?: return
        if (state.refreshing && !state.interacted) feeds[key] = state.copy(interacted = true)
    }

    private val subscriptionFeedKey: String?
        get() = if (mode == Mode.YOUTUBE && channelId == "subs" && subscriptionId.isNotEmpty())
            feedKey(mode, "author:$subscriptionId") else null

    private fun touchFeedLru(key: String, reused: Boolean = false) {
        val limit = maxCachedFeeds()
        if (reused) {
            reusedFeeds.remove(key)
            reusedFeeds.addLast(key)
            if (reusedFeeds.size > limit / 2) reusedFeeds.removeFirst()
        }
        feedAccessOrder.remove(key)
        feedAccessOrder.addLast(key)
        if (feeds.size <= limit) return
        val activeKey = channelId?.let { feedKey(mode, it) }
        val playingKey = playbackQueue?.feedKey
        while (feeds.size > limit) {
            val candidates = feedAccessOrder.filter { it != key && it != activeKey && it != playingKey && it != subscriptionFeedKey }
            val victim = candidates.firstOrNull { it !in reusedFeeds } ?: candidates.firstOrNull() ?: break
            feeds.remove(victim)
            feedAccessOrder.remove(victim)
            reusedFeeds.remove(victim)
        }
    }

    private var returnCard: Pair<String, String>? = null

    private fun pageAnchors(key: String): Set<String> = buildSet {
        returnCard?.takeIf { it.first == key }?.let { add(it.second) }
        (focusedTarget as? FocusedTarget.Card)?.takeIf { it.feedKey == key }?.let { add(it.card.pageId()) }
        playbackQueue?.takeIf { it.feedKey == key }?.let { add(it.current.pageId()) }
    }

    private fun updateFocusedList(key: String, items: List<MediaCard>) {
        val target = focusedTarget as? FocusedTarget.Card ?: return
        if (target.feedKey == key) focusedTarget = target.copy(list = items)
    }

    /** Appends the next page for a grid or short feed, if its current request still owns the feed. */
    fun loadMore(m: Mode, channel: String, retry: Boolean = false, prefetch: Boolean = false, automatic: Boolean = prefetch) {
        val c = client ?: return
        val key = feedKey(m, channel)
        val st = feeds[key] ?: return
        val pageNow = st.load.valueOrNull ?: return
        if (pageNow.needsCursor && retry && !st.refreshing) {
            loadFeed(m, channel, st.filter, acquireCursor = true)
            return
        }
        if (!pageNow.hasMore || st.loadingMore || st.refreshing) return
        if (!retry && (st.loadMoreError != null || (automatic && st.pausedForDuplicates))) return
        val pending = st.copy(loadingMore = true, loadMoreError = null, pausedForDuplicates = false)
        feeds[key] = pending
        viewModelScope.launch {
            var cursor = pageNow.nextCursor
            var fetched: FeedPage? = null
            var fetchErr: Throwable? = null
            var additions = emptyList<MediaCard>()
            val known = pageNow.items.cardWindow()
            if (reusableCatalog(m, channel) && st.lastPageSize == 0 &&
                pageNow.positionKey.isNotEmpty() && pageNow.items.size < CARD_LIMIT) {
                val disk = runCatching { c.feedPreview(m, channel, st.filter) }.getOrNull()
                ensureActive()
                if (feeds[key]?.visit != pending.visit || feeds[key]?.loadingMore != true) return@launch
                val local = pageNow.withCatalogTail(disk.takeIf { feeds[key] === pending })
                if (local.items.size > pageNow.items.size) {
                    val extra = local.items.drop(pageNow.items.size)
                    feeds[key] = pending.copy(load = Load.Ready(local), loadingMore = false, lastPageSize = extra.size)
                    updateFocusedList(key, local.items)
                    playbackQueue?.let { if (it.feedKey == key) playbackQueue = it.append(extra) }
                    return@launch
                }
            }
            val visited = mutableSetOf<String>()
            // Personalized drama feeds can return many pages of known IDs.
            // Bound work until the next gesture without losing a usable cursor.
            val limit = if (m == Mode.HONGGUO) 10 else 3
            for (attempt in 0 until limit) {
                visited.add(cursor)
                val res = runCatching { c.feed(m, channel.removePrefix("creator:"), cursor, st.filter, prefetch = prefetch) }
                val next = res.getOrNull()
                if (next == null) {
                    fetchErr = res.exceptionOrNull()
                    break
                }
                fetched = next
                additions = known.fresh(next.items)
                if (additions.isNotEmpty() || !next.hasMore || next.nextCursor.isEmpty() || next.nextCursor in visited) {
                    break
                }
                cursor = next.nextCursor
            }
            val current = feeds[key] ?: return@launch
            val base = current.load.valueOrNull ?: return@launch
            // A local edit can remove cards while this one-use cursor is in flight.
            if (current.visit != pending.visit) return@launch
            if (current !== pending) {
                if (!current.loadingMore || base.nextCursor != pageNow.nextCursor) return@launch
                // Keep the removals and exclude any newly present rows.
                additions = base.items.cardWindow().fresh(additions)
            }
            if (fetched == null) {
                feeds[key] = current.copy(
                    loadingMore = false,
                    loadMoreError = fetchErr?.let { errorOf(it).message } ?: "加载更多失败",
                )
                return@launch
            }
            val window = if (base === pageNow) known else base.items.cardWindow()
            val rankOffset = if (base.items.isEmpty()) 0 else base.items.stableSlot(base.items.lastIndex) + 1
            if (m == Mode.HONGGUO && channel == "rank") additions = additions.rankedAfter(rankOffset)
            val merged = base.copy(
                items = window.appendFresh(additions, CARD_LIMIT, pageAnchors(key)),
                nextCursor = fetched.nextCursor,
                hasMore = fetched.hasMore && fetched.nextCursor.isNotEmpty() && (fetchErr != null || fetched.nextCursor !in visited),
            )
            feeds[key] = current.copy(
                load = Load.Ready(merged), lastPageSize = additions.size, loadingMore = false, loadMoreError = fetchErr?.let { errorOf(it).message },
                pausedForDuplicates = additions.isEmpty() && merged.hasMore && fetchErr == null,
            )
            updateFocusedList(key, merged.items)
            playbackQueue?.let { q -> if (q.feedKey == key && additions.isNotEmpty()) playbackQueue = q.append(additions) }
        }
    }

    private fun invalidateMode(m: Mode) {
        knownChannels.remove(m)
        if (m == mode) channelsJob?.cancel()
        if (m == Mode.YOUTUBE) subscriptionId = ""
        clearPrefetched()
        restartCatalogs()
        val prefix = "${m.id}/"
        feeds.keys.filter { it.startsWith(prefix) }.forEach(feeds::remove)
        feedAccessOrder.removeAll { it.startsWith(prefix) }
        reusedFeeds.removeAll { it.startsWith(prefix) }
        if (detail?.card?.source == m) {
            detail?.card?.let { fetchDetail(it) }
            relatedWorks = null
            relatedWorksForId = null
        }
        if (creator?.source == m) {
            creator?.let { ensureFeed(it.source, it.channel) }
        }
        if (search.submission != null && page != Page.SEARCH) {
            search = search.copy(submission = null)
        }
        if (m == Mode.FANQIE) {
            val trackKey = feedKey(Mode.HONGGUO, "track")
            feeds.remove(trackKey)
            feedAccessOrder.remove(trackKey)
            reusedFeeds.remove(trackKey)
            if (mode == Mode.HONGGUO && page == Page.FEED && channelId == "track") {
                ensureFeed(Mode.HONGGUO, "track")
            }
        }
        if (m == mode && page == Page.FEED) channelId?.let { ensureFeed(m, it) }
    }

    private fun invalidateAllModes(restartWarmup: Boolean = true) {
        knownChannels.clear()
        channelsJob?.cancel()
        subscriptionId = ""
        clearPrefetched()
        imageLoader?.memoryCache?.clear()
        if (restartWarmup) restartCatalogs()
        feeds.clear()
        feedAccessOrder.clear()
        reusedFeeds.clear()
        detail?.card?.let { fetchDetail(it) }
        creator?.let { ensureFeed(it.source, it.channel) }
        relatedWorks = null
        relatedWorksForId = null
        if (page == Page.FEED) channelId?.let { ensureFeed(mode, it) }
    }

    /** Card focus drives the hero header after 400 ms and tracks the active card for MENU actions (#466). */
    fun onCardFocused(
        card: MediaCard,
        focusKey: String,
        list: List<MediaCard> = listOf(card),
        feedKey: String? = null,
    ) {
        if (lastFocusKey != null && lastFocusKey != focusKey) markBrowsing(feedKey)
        restoreFocusKey = null
        lastFocusKey = focusKey
        // Grids report their actual viewport. Only horizontal shelves need
        // the focus-based fallback.
        if (card.source != Mode.YOUTUBE && list.size > 1 && !focusKey.startsWith("$feedKey/grid/")) prepareCardWindow(list, list.indexOf(card), 6)
        focusedTarget = FocusedTarget.Card(
            card = card,
            list = list,
            feedKey = feedKey,
            focusKey = focusKey,
            fromPage = page,
        )
        heroJob?.cancel()
        heroJob = viewModelScope.launch {
            delay(dev.margbug.mydouyin.tv.ui.theme.TvDims.HERO_DEBOUNCE_MS)
            hero = card
        }
    }

    internal fun onRailItemFocused(item: RailFocusItem) {
        if ((remote as? RemoteState.Modal)?.kind == ModalKind.CONTEXT_MENU) return
        focusedTarget = FocusedTarget.Rail(item)
    }

    internal fun onNonCardContentFocused() {
        if ((remote as? RemoteState.Modal)?.kind == ModalKind.CONTEXT_MENU) return
        focusedTarget = FocusedTarget.ContentOther
    }

    /** Focuses [card] and opens its context menu (used by touch long-press on reservation/history cards). */
    fun openCardMenu(card: MediaCard, focusKey: String, list: List<MediaCard>, feedKey: String?) {
        intent(UiIntent.FocusedContent)
        onCardFocused(card, focusKey, list, feedKey)
        onKey(KeyInput(RemoteKey.MENU, KeyPhase.DOWN))
    }

    private var lastFocusKey: String? = null

    // ---------------------------------------------------------------- opening things

    /** OK on a card. [list] is its row or grid, used for adjacent videos or live channels. */
    fun openCard(card: MediaCard, list: List<MediaCard> = listOf(card), feedKey: String? = null, startAtSec: Int? = null) {
        if (card.reservationOnly()) {
            showToast("这部短剧还未上线")
            return
        }
        markBrowsing(feedKey)
        restoreFocusKey = lastFocusKey
        returnCard = feedKey?.let { it to card.pageId() }
        when (openActionFor(card)) {
            OpenAction.DYNAMIC_POST -> openDynamicPost(card)
            OpenAction.CREATOR -> openCreator(card)
            OpenAction.DETAIL -> openDetail(card)
            OpenAction.LONG_PLAYER -> {
                val cards = list.filter { openActionFor(it) == OpenAction.LONG_PLAYER }.ifEmpty { listOf(card) }
                playbackQueue = PlaybackQueue(cards, cards.indexOf(card).coerceAtLeast(0), feedKey)
                playOrigin = card
                play(requestFor(card), live = false, startAtSec = startAtSec)
            }
            OpenAction.LIVE_PLAYER -> {
                liveList = liveListFor(card, list)
                playOrigin = card
                play(requestFor(card), live = true)
            }
            OpenAction.SHORT_FEED -> {
                val cards = list.filterNot { it.reservationOnly() || it.isUserCard || it.isDynamicPostCard }.ifEmpty { listOf(card) }
                playbackQueue = PlaybackQueue(cards, cards.indexOf(card).coerceAtLeast(0), feedKey)
                intent(UiIntent.PlayShort)
                playQueuedCard()
            }
        }
    }

    /** Launches a card directly in vertical short-feed swipe mode (used by Hongguo 刷剧). */
    fun openShortFeedCard(card: MediaCard, list: List<MediaCard>, feedKey: String?) {
        if (card.reservationOnly()) {
            showToast("这部短剧还未上线")
            return
        }
        markBrowsing(feedKey)
        restoreFocusKey = lastFocusKey
        returnCard = feedKey?.let { it to card.pageId() }
        val cards = list.filterNot { it.reservationOnly() || it.isUserCard || it.isDynamicPostCard }.ifEmpty { listOf(card) }
        playbackQueue = PlaybackQueue(cards, cards.indexOf(card).coerceAtLeast(0), feedKey)
        playOrigin = card
        intent(UiIntent.PlayShort)
        playQueuedCard()
    }

    private fun requestFor(card: MediaCard) = PlayRequest(card.source, card.id, episodeIndex = card.episodeIndex, extra = card.extra)

    internal var playOrigin by mutableStateOf<MediaCard?>(null)
        private set

    fun openDetail(card: MediaCard) {
        detailVisit = ++nextVisit
        detail = DetailUi(card)
        intent(UiIntent.OpenDetail)
        fetchDetail(card)
    }

    fun openDynamicPost(card: MediaCard) {
        postJob?.cancel()
        dynamicPost = DynamicPostUi(card)
        intent(UiIntent.OpenModal(ModalKind.DYNAMIC_POST))
        val c = client ?: return
        val opusId = card.extra["opusId"] ?: return
        val ref = buildJsonObject {
            put("opusId", opusId)
            card.extra["cvid"]?.let { put("cvid", it) }
        }
        postJob = viewModelScope.launch {
            val body = runCatching {
                withContext(Dispatchers.Default) { c.detail(card.copy(extra = ref)).postBody }
            }.getOrNull() ?: return@launch
            val current = dynamicPost ?: return@launch
            if (body.blocks.isEmpty()) return@launch
            dynamicPost = current.copy(
                body = body,
                selectedImageIndex = current.selectedImageIndex.coerceIn(0, body.images.lastIndex.coerceAtLeast(0)),
                fullscreenImage = current.fullscreenImage && body.images.isNotEmpty(),
            )
        }
    }

    fun selectDynamicPostImage(index: Int, total: Int) {
        val cur = dynamicPost ?: return
        if (total <= 0) return
        dynamicPost = cur.copy(selectedImageIndex = index.coerceIn(0, total - 1))
    }

    fun stepDynamicPostImage(delta: Int, total: Int) {
        val cur = dynamicPost ?: return
        if (total <= 1) return
        val next = (cur.selectedImageIndex + delta).coerceIn(0, total - 1)
        if (next != cur.selectedImageIndex) {
            dynamicPost = cur.copy(selectedImageIndex = next)
        }
    }

    fun setDynamicPostFullscreen(fullscreen: Boolean) {
        val cur = dynamicPost ?: return
        if (cur.fullscreenImage != fullscreen) {
            dynamicPost = cur.copy(fullscreenImage = fullscreen)
        }
    }

    fun closeDynamicPost() {
        dynamicPost = null
        if ((remote as? RemoteState.Modal)?.kind == ModalKind.DYNAMIC_POST) {
            intent(UiIntent.CloseModal)
        }
    }

    fun openDynamicLinkedVideo(bvid: String, title: String = "", cover: String = "") {
        val id = bvid.trim()
        if (id.isEmpty()) return
        closeDynamicPost()
        openCard(MediaCard(source = Mode.BILI, id = id, title = title, cover = cover))
    }

    fun openCreator(
        source: Mode,
        authorId: String,
        name: String = "",
        avatar: String = "",
        subtitle: String = "",
        followed: Boolean? = null,
    ) {
        val id = authorId.trim()
        if (id.isEmpty()) {
            showToast("暂无法打开该作者主页")
            return
        }
        val ui = CreatorUi(
            source = source,
            authorId = id,
            initialName = name,
            initialAvatar = avatar,
            initialSubtitle = subtitle,
            followedOverride = followed,
        )
        creator = ui
        intent(UiIntent.OpenCreator)
        loadFeed(source, ui.channel, emptyMap())
    }

    /** Plays [card] immediately from a context menu action, bypassing the detail sheet when possible. */
    fun playCardImmediately(card: MediaCard, list: List<MediaCard> = listOf(card), feedKey: String? = null) {
        if (card.reservationOnly()) {
            showToast("这部短剧还未上线")
            return
        }
        restoreFocusKey = lastFocusKey
        when {
            card.isUserCard -> openCreator(card)
            card.source == Mode.FANQIE -> openReader(card)
            openActionFor(card) == OpenAction.DETAIL -> {
                playOrigin = card
                play(requestFor(card), live = card.isLive)
            }
            else -> openCard(card, list, feedKey)
        }
    }

    /** Opens the detail sheet for the item currently playing in ShortFeed or LongPlayer (#466). */
    fun openCurrentPlayerDetail() {
        val card = currentPlayerCard() ?: return
        openDetail(card)
    }

    internal fun currentPlayerCard(): MediaCard? {
        val origin = playbackQueue?.current ?: playOrigin
        val s = playback.session
        return when {
            origin != null && (s == null || (origin.source == s.source && origin.id == s.id)) -> origin
            s != null -> MediaCard(
                source = s.source,
                id = s.id,
                title = s.title,
                subtitle = s.subtitle,
                author = s.author,
                authorId = s.authorId,
                cover = s.cover,
                isLive = s.isLive,
                isVertical = s.isVertical,
                totalEpisodes = s.episodes.size,
            )
            else -> origin
        }
    }

    /** Closes any active context menu/player and opens ModePickerOverlay (#466). */
    fun openModePickerFromContextMenu() {
        intent(UiIntent.OpenModePicker)
    }

    /** Dismisses ContextMenuModal without emitting a conflicting focus restore before navigating away. */
    internal fun dismissContextMenuForAction() {
        val m = remote as? RemoteState.Modal ?: return
        if (m.kind == ModalKind.CONTEXT_MENU) {
            remote = m.returnTo
        }
    }

    /** Refreshes the active browse/history/search/creator list (#466). */
    fun refreshCurrentBrowseList() {
        when {
            remote == RemoteState.DetailSheet -> detail?.card?.let(::fetchDetail)
            remote == RemoteState.CreatorSheet -> reloadCreator()
            page == Page.HISTORY || page == Page.HUB -> refreshHistory()
            page == Page.SEARCH -> if (search.submission != null) retrySearch() else loadSuggest(immediate = true)
            page == Page.COMPANION -> viewModelScope.launch { refreshCompanion() }
            page == Page.FEED -> when (val tab = currentChannel()) {
                null -> loadChannels(mode)
                else -> when (tab.kind) {
                    ChannelKind.SOURCES -> refreshSources()
                    ChannelKind.DISK -> if (disk != null) listDisk() else refreshSources()
                    ChannelKind.LIVE -> if (mode == Mode.TVBOX) refreshLiveGroups() else reloadFeed()
                    else -> reloadFeed()
                }
            }
            else -> Unit
        }
    }

    fun openCreator(card: MediaCard) {
        openCreator(
            source = card.source,
            authorId = card.creatorAuthorId,
            name = if (card.isUserCard) card.title.ifEmpty { card.author } else card.author.ifEmpty { card.title },
            avatar = card.authorAvatarUrl,
            subtitle = if (card.isUserCard) card.subtitle else "",
            followed = card.extra["followed"]?.jsonPrimitive?.booleanOrNull,
        )
    }

    fun openCurrentPlayerCreator() {
        val s = playback.session
        val card = playbackQueue?.current ?: playOrigin
        val source = s?.source ?: card?.source ?: return
        val authorId = s?.let(::authorIdOf).orEmpty().ifEmpty { card?.creatorAuthorId.orEmpty() }
        val name = s?.author?.ifEmpty { null } ?: card?.author.orEmpty()
        val avatar = s?.authorAvatar?.ifEmpty { null } ?: card?.authorAvatarUrl.orEmpty()
        openCreator(source, authorId, name, avatar, followed = s?.actions?.followed)
    }

    fun reloadCreator() {
        val ui = creator ?: return
        loadFeed(ui.source, ui.channel, emptyMap())
    }

    fun toggleCreatorFollow() {
        val ui = creator ?: return
        if (ui.followBusy) return
        val c = client ?: return
        val key = feedKey(ui.source, ui.channel)
        val heroFollowed = feeds[key]?.load?.valueOrNull?.hero?.extra?.get("followed")?.jsonPrimitive?.booleanOrNull
        val currentlyFollowed = ui.followedOverride ?: heroFollowed ?: false
        val target = !currentlyFollowed
        creator = ui.copy(followBusy = true)
        viewModelScope.launch {
            runCatching { c.interact(InteractRequest(ui.source, "user:${ui.authorId}", InteractAction.FOLLOW, target, ui.authorId)) }
                .onSuccess { a ->
                    if (creator?.authorId == ui.authorId && creator?.source == ui.source) {
                        creator = creator?.copy(followedOverride = a.followed, followBusy = false)
                    }
                    feeds[key]?.let { st ->
                        val page = st.load.valueOrNull
                        val hero = page?.hero
                        if (hero != null) {
                            val nextExtra = buildJsonObject {
                                hero.extra.forEach { (k, v) -> put(k, v) }
                                put("followed", a.followed)
                            }
                            feeds[key] = st.copy(load = Load.Ready(page.copy(hero = hero.copy(extra = nextExtra))))
                        }
                    }
                    if (ui.source == Mode.DOUYIN) {
                        feeds.remove(feedKey(Mode.DOUYIN, "mine"))
                    }
                    showToast(actionToast(ui.source, InteractAction.FOLLOW, a))
                }
                .onFailure { e ->
                    if (creator?.authorId == ui.authorId && creator?.source == ui.source) {
                        creator = creator?.copy(followBusy = false)
                    }
                    showError(e)
                }
        }
    }

    private fun fetchDetail(card: MediaCard) {
        val c = client ?: return
        viewModelScope.launch {
            val r = runCatching { c.detail(card) }
            val d = detail ?: return@launch
            if (d.card != card) return@launch
            detail = r.fold(
                { det ->
                    val routeId = det.resumeRouteId.ifEmpty { det.routes.firstOrNull()?.id.orEmpty() }
                    d.copy(load = Load.Ready(det), routeId = routeId, group = initialDetailGroup(det, routeId))
                },
                { d.copy(load = Load.Failed(errorOf(it))) },
            )
        }
    }

    /** Marks in the detail page's 选集 the episodes [s] saw played through (#773). */
    private fun syncDetailWatched(s: PlaySession) {
        val d = detail ?: return
        val det = d.load.valueOrNull ?: return
        val card = det.card ?: d.card
        if (card.source != s.source || card.id != s.id) return
        val ids = s.watchedEpisodeIds
        if (ids.isEmpty()) return
        detail = d.copy(load = Load.Ready(det.copy(routes = det.routes.map { it.copy(episodes = it.episodes.withWatched(ids)) })))
    }

    fun selectRoute(routeId: String) { detail = detail?.copy(routeId = routeId, group = 0) }
    fun selectEpisodeGroup(group: Int) { detail = detail?.copy(group = group) }

    /** [routeId] picks a list shown outside the 线路 chips, as Bili's 合集 section (#699). */
    fun playFromDetail(episodeIndex: Int, resume: Boolean, routeId: String = detail?.routeId.orEmpty()) {
        val d = detail ?: return
        val det = d.load.valueOrNull ?: return
        val route = det.routes.firstOrNull { it.id == routeId } ?: det.routes.firstOrNull()
        val ep = route?.episodes?.firstOrNull { it.index == episodeIndex }
        val card = det.card ?: d.card
        if (card.source == Mode.FANQIE) return openReader(card, if (resume) "" else ep?.id.orEmpty())
        playOrigin = card
        val req = PlayRequest(card.source, card.id, routeId = route?.id.orEmpty(), episodeIndex = episodeIndex, episodeId = ep?.id.orEmpty(), extra = card.extra)
        val start = when {
            !resume -> 0
            card.source == Mode.HONGGUO -> null
            else -> det.resumePositionSec
        }
        play(req, live = card.isLive, startAtSec = start)
    }

    fun toggleDetailAction(action: InteractAction) {
        val d = detail ?: return
        val det = d.load.valueOrNull ?: return
        val card = det.card ?: d.card
        val target = when (action) {
            InteractAction.COLLECT -> !det.collected
            InteractAction.FOLLOW -> !det.followed
            else -> true
        }
        val c = client ?: return
        viewModelScope.launch {
            runCatching { c.interact(InteractRequest(card.source, card.id, action, target, card.authorId)) }
                .onSuccess { a ->
                    detail = detail?.copy(load = Load.Ready(det.copy(collected = a.collected, followed = a.followed)))
                    if (card.source == Mode.FANQIE || card.source == Mode.XIMALAYA) invalidateMode(card.source)
                    if (card.source == Mode.YOUTUBE && action == InteractAction.COLLECT) {
                        feeds.remove(feedKey(Mode.YOUTUBE, "library"))
                        showToast(actionToast(card.source, action, a))
                    }
                }
                .onFailure(::showError)
        }
    }

    /** Phone audio player minimize: returns to browse while keeping background audio alive. */
    var audioPlayerMinimized by mutableStateOf(false)
        private set

    val hasMinimizedAudio: Boolean
        get() = audioPlayerMinimized && playback.session?.source == Mode.XIMALAYA

    fun minimizeAudioPlayer() {
        if (playback.session?.source != Mode.XIMALAYA) {
            onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN))
            return
        }
        audioPlayerMinimized = true
        remote = RemoteState.BrowseContent
    }

    fun reopenAudioPlayer() {
        val s = playback.session ?: return
        if (s.source != Mode.XIMALAYA) return
        audioPlayerMinimized = false
        if (remote !is RemoteState.LongPlayer) intent(UiIntent.PlayLong(live = false))
    }

    fun stopBackgroundAudio() {
        audioPlayerMinimized = false
        cancelResolve()
        playback.close()
    }

    /** Resolves [request] and opens it; the player layer shows right away with a spinner. */
    fun play(request: PlayRequest, live: Boolean, startAtSec: Int? = null, autoAdvance: Boolean = false) {
        youtubeRecoveryAttempted = false
        audioPlayerMinimized = false
        if (!autoAdvance) clearAutoAdvance()
        if (remote !is RemoteState.LongPlayer) intent(UiIntent.PlayLong(live))
        resolve(if (live) request else request.withDecodableQuality(), startAtSec, autoAdvance = autoAdvance)
    }

    private fun PlayRequest.withDecodableQuality(): PlayRequest =
        if (quality.isNotEmpty()) this else copy(quality = decodableQualityBySource[source].orEmpty())

    /**
     * Plays the title on at a lower resolution after its stream failed to decode twice (#763), or
     * once when it is beyond every decoder (#930). Later titles from the source start at that quality.
     */
    internal fun onVodDecodeFailure(failedLines: Int? = null): Boolean {
        val s = playback.session ?: return false
        val r = playback.request ?: return false
        val next = lowerResolutionQuality(s.qualities, failedLines) ?: return false
        decodableQualityBySource[s.source] = next.id
        val resumeSec = (playback.positionMs() / 1000).toInt()
        showToast("当前画质无法解码，已切换至${next.label}")
        playback.prepareSwitch(playOrigin)
        resolve(r.copy(quality = next.id), resumeSec)
        return true
    }

    private fun resolve(
        request: PlayRequest, startAtSec: Int? = null, playWhenReady: Boolean = true,
        autoAdvance: Boolean = false, beforeOpen: (() -> Unit)? = null,
    ) {
        val c = client ?: return
        cancelResolve()
        if (!autoAdvance) clearAutoAdvance()
        if (sleepTimer.state.isExpired) return
        val key = prefetchKey(request)
        discardPrefetch(except = key)
        val target = PendingPlay(request, startAtSec, playWhenReady, beforeOpen, autoAdvance)
        pendingPlay = target
        if (playbackStopped) return
        resolveJob = viewModelScope.launch {
            if (request.source == Mode.HONGGUO) playback.lastProgressReport?.join()
            var pending = prefetched.remove(key)
            try {
                if (pending == null) {
                    // Removing a flight transfers its sole close/open responsibility to this job.
                    val flight = prefetchInFlight?.takeIf { it.key == key }?.task
                    if (flight != null) {
                        prefetchInFlight = null
                        try {
                            pending = flight.await()
                        } catch (e: CancellationException) {
                            // Stop a pending handoff and recover a result that won the race
                            // so the outer cleanup closes it.
                            flight.cancel()
                            pending = withContext(NonCancellable) { runCatching { flight.await() }.getOrNull() }
                            throw e
                        }
                    } else {
                        // Capture the result before dispatching back to a possibly cancelled UI job.
                        withContext(Dispatchers.IO) { pending = c.play(request) }
                    }
                }
                ensureActive()
            } catch (e: CancellationException) {
                pending?.let { closeCorePlayAsync(it.sessionId) }
                throw e
            } catch (e: Exception) {
                ensureActive()
                pendingPlay = null
                clearAutoAdvance()
                val code = if (e is CoreException) "HTTP_${e.status}" else e.javaClass.simpleName
                playback.diagnostics.record("play_resolve $code")
                showError(e)
                playback.failSwitch(errorOf(e).message)
                if (playback.session == null) intent(UiIntent.ClosePlayer)
                return@launch
            }
            val session = checkNotNull(pending)
            if (pendingPlay !== target || playbackStopped || sleepTimer.state.isExpired) {
                closeCorePlayAsync(session.sessionId)
                return@launch
            }
            pendingPlay = null
            if (remote is RemoteState.ShortFeed) beforeOpen?.invoke()
            onSessionResolved(session, request, startAtSec, playWhenReady, autoAdvance = target.autoAdvance)
        }
    }

    /**
     * Auto-recovers once per VOD session on IO/parsing failures:
     * - If alternate routes or Dongpian lines exist, switches to the next healthy candidate.
     * - If the stream already rendered frames (e.g. mid-playback expired signed URL or CDN drop),
     *   re-resolves the same request to obtain a fresh URL.
     */
    internal fun onVodStreamError(e: PlaybackException, manualRetry: Boolean = false): Boolean {
        val s = playback.session ?: return false
        val r = playback.request ?: return false
        if (s.isLive) return false
        val sessionKey = s.sessionId.ifBlank { "${s.source.id}:${s.id}:${s.currentEpisodeIndex}:${s.streamUrl}" }
        if (!manualRetry && vodRecoveredSessionId == sessionKey) return false
        val resumeSec = (playback.positionMs() / 1000).toInt().coerceAtLeast(0)
        val activeRouteIdx = s.routes.indexOfFirst { it.active }
        val nextRoute = if (s.routes.size > 1) {
            s.routes.getOrNull(if (activeRouteIdx >= 0) (activeRouteIdx + 1) % s.routes.size else 1)
                ?.takeIf { it.id != r.routeId }
        } else null
        // A fresh session ID must not restart recovery indefinitely. A rejected
        // resume range can fail before ExoPlayer renders its first frame.
        val youtube = s.source == Mode.YOUTUBE
        if (youtube && youtubeRecoveryAttempted && !manualRetry) return false
        val nextQuality = if (youtube && !manualRetry && r.quality.isEmpty()) {
            lowerResolutionQuality(s.qualities)
        } else if (s.source == Mode.DONGPIAN && s.qualities.size > 1) {
            val activeQ = s.qualities.indexOfFirst { it.active }
            s.qualities.getOrNull(if (activeQ >= 0) (activeQ + 1) % s.qualities.size else 1)
                ?.takeIf { it.id != r.quality }
        } else null
        val retryReq = when {
            nextQuality != null -> {
                showToast("播放线路异常，已自动切换至 ${nextQuality.label}")
                r.copy(quality = nextQuality.id)
            }
            nextRoute != null -> {
                showToast("当前线路异常，已自动切换至 ${nextRoute.name}")
                r.copy(routeId = nextRoute.id, quality = "")
            }
            manualRetry || youtube || playback.renderedFirstFrame -> {
                showToast("视频流中断，正在重新获取地址…")
                r
            }
            else -> return false
        }
        if (youtube) youtubeRecoveryAttempted = true
        vodRecoveredSessionId = sessionKey
        playback.prepareSwitch(playOrigin)
        resolve(retryReq, startAtSec = resumeSec)
        return true
    }

    /** Loads non-critical Hongguo related works only after the first video frame renders so startup bandwidth is uncontested. */
    private fun onPlayerFirstFrame() {
        val s = playback.session ?: return
        if (s.source == Mode.HONGGUO && relatedWorksForId != s.id) {
            deferredPostFrameJob?.cancel()
            deferredPostFrameJob = viewModelScope.launch(Dispatchers.Default) {
                delay(1_200)
                withContext(Dispatchers.Main) {
                    if (playback.session?.sessionId == s.sessionId && relatedWorksForId != s.id) {
                        loadRelatedWorks()
                    }
                }
            }
        }
    }

    private fun onSessionResolved(
        s: PlaySession,
        request: PlayRequest,
        startAtSec: Int?,
        playWhenReady: Boolean = true,
        autoAdvance: Boolean = false,
    ) {
        if (!playbackStopped && !sleepTimer.state.isExpired && isPlayerRemoteState(remote)) {
            if (autoAdvance) {
                isAutoAdvancing = true
                lastAutoAdvancedSessionKey = playbackSessionKey(s)
            } else {
                clearAutoAdvance()
            }
            deferredPostFrameJob?.cancel()
            val effectiveReq = if (s.source == Mode.TVBOX && request.id.startsWith("search:") && s.id.isNotBlank()) {
                val activeRouteId = s.routes.firstOrNull { it.active }?.id
                request.copy(
                    id = s.id,
                    routeId = activeRouteId?.takeIf { it.isNotBlank() } ?: request.routeId,
                )
            } else {
                request
            }
            discardPrefetch()
            attemptedPrefetch = null
            playback.open(s, effectiveReq, startAtSec, playOrigin, playWhenReady)
            resetComments()
            if (relatedWorksForId != s.id) {
                relatedWorksJob?.cancel()
                relatedWorks = null
                relatedWorksForId = null
                shortDrawerTab = if (s.episodes.size > 1) ShortDrawerTab.EPISODES else ShortDrawerTab.COMMENTS
            }
            if (!s.isLive && relatedWorksForId != s.id) {
                val cachedDetail = detail?.load?.valueOrNull
                val cachedCard = cachedDetail?.card ?: detail?.card
                if (cachedDetail != null && cachedCard?.source == s.source && cachedCard.id == s.id && cachedDetail.related.isNotEmpty()) {
                    relatedWorksForId = s.id
                    relatedWorks = Load.Ready(cachedDetail.related)
                }
            }
            if (s.source == Mode.HONGGUO && relatedWorksForId != s.id && playback.renderedFirstFrame) {
                onPlayerFirstFrame()
            }
        } else {
            closeCorePlayAsync(s.sessionId)
        }
    }

    fun switchQuality(id: String) {
        youtubeRecoveryAttempted = false
        val r = playback.request ?: return
        val isLive = playback.session?.isLive == true
        if (isLive) {
            livePreferredQualityBySource[r.source] = id
            resetLiveRecoveryState()
        }
        val resumeSec = if (isLive) null else (playback.positionMs() / 1000).toInt()
        resolve(r.copy(quality = id), resumeSec)
    }

    fun switchAudioQuality(id: String) {
        val r = playback.request ?: return
        val resumeSec = if (playback.session?.isLive == true) null else (playback.positionMs() / 1000).toInt()
        resolve(r.copy(audioQuality = id), resumeSec)
    }

    /** Plays a dubbed video's other language from where it is (#758). */
    fun switchAudioTrack(id: String) {
        val r = playback.request ?: return
        resolve(r.copy(audioTrack = id), (playback.positionMs() / 1000).toInt())
    }

    fun switchRoute(id: String) {
        val r = playback.request ?: return
        val s = playback.session ?: return
        val resumeSec = if (s.isLive) null else (playback.positionMs() / 1000).toInt()
        val current = s.episodes.firstOrNull { it.index == s.currentEpisodeIndex }
        val request = when {
            s.source == Mode.BILI && current != null && id == "season" && r.routeId != id ->
                r.copy(routeId = id, episodeId = current.id)
            s.source == Mode.BILI && current != null && r.routeId == "season" && id != r.routeId ->
                r.copy(id = current.id, routeId = id, episodeIndex = 0, episodeId = current.ref.toString())
            else -> r.copy(routeId = id, quality = "")
        }
        resolve(request, resumeSec)
    }

    /**
     * Plays [ep] from the route that is not playing, as the 合集 or 分P list beside the other (#699). Leaving
     * 合集 for 分P stays on the video now playing, whose BVID the 合集 list holds.
     */
    fun playRouteEpisode(routeId: String, ep: Episode) {
        val r = playback.request ?: return
        val s = playback.session ?: return
        val current = s.episodes.firstOrNull { it.index == s.currentEpisodeIndex }
        val id = if (r.routeId == "season" && current != null) current.id else r.id
        resolve(r.copy(id = id, routeId = routeId, episodeIndex = ep.index, episodeId = ep.id), startAtSec = 0)
    }

    fun playEpisode(index: Int, autoAdvance: Boolean = false) {
        if (playbackStopped || sleepTimer.state.isExpired) return
        val s = playback.session ?: return
        val r = playback.request ?: return
        val ep = s.episodes.firstOrNull { it.index == index } ?: run {
            if (autoAdvance) clearAutoAdvance()
            return
        }
        if (autoAdvance) isAutoAdvancing = true else clearAutoAdvance()
        val req = r.copy(episodeIndex = ep.index, episodeId = ep.id)
        val start = if (s.source == Mode.HONGGUO) null else 0
        val cached = prefetched.remove(prefetchKey(req))
        if (cached != null) {
            cancelResolve()
            onSessionResolved(cached, req, startAtSec = start, autoAdvance = autoAdvance)
            return
        }
        if (playback.canSeamlessEpisodeSwitch()) {
            playback.prepareEpisodeSwitch()
        } else {
            playback.prepareSwitch()
        }
        resolve(req, start, autoAdvance = autoAdvance)
    }

    private fun episodeStep(delta: Int) {
        val s = playback.session ?: return
        val pos = s.episodes.indexOfFirst { it.index == s.currentEpisodeIndex }
        val next = s.episodes.getOrNull(pos + delta)
        if (next == null) {
            showToast(if (delta > 0) "已经是最后一集" else "已经是第一集")
            return
        }
        playEpisode(next.index)
    }

    fun selectSleepTimer(preset: SleepTimerPreset) {
        val wasActive = sleepTimer.state.isActive
        sleepTimer.select(preset)
        if (preset != SleepTimerPreset.OFF || wasActive) {
            showToast(sleepTimerSelectedToast(preset))
        }
    }

    fun openSleepTimerModal() {
        val st = remote
        if (st is RemoteState.ShortFeed && st.phase != ShortPhase.FEED_PLAYING) {
            intent(UiIntent.PickedFromList)
        }
        if ((remote as? RemoteState.Modal)?.kind != ModalKind.SLEEP_TIMER) {
            intent(UiIntent.OpenModal(ModalKind.SLEEP_TIMER))
        }
    }

    fun dismissSleepExpired() {
        if (!sleepTimer.state.isExpired) return
        sleepTimer.dismissExpired()
        when {
            isPlayerRemoteState(remote) -> {
                val target = pendingPlay
                val reopen = playback.reopenRequestAfterSuspend()
                when {
                    target != null -> resolve(target.request, target.startAtSec, beforeOpen = target.beforeOpen, autoAdvance = target.autoAdvance)
                    reopen != null -> resolve(reopen.first, reopen.second)
                    else -> playback.resumeFromSleep()
                }
            }
            remote == RemoteState.BrowseRail -> run(Effect.FocusRail)
            remote == RemoteState.BrowseContent -> run(Effect.FocusContent)
            else -> Unit
        }
    }

    fun exitForSleep() {
        sleepTimer.clear()
        cancelResolve()
        clearPrefetched()
        playback.close()
        _exit.tryEmit(Unit)
    }

    private fun onSleepTimerExpired() {
        // A first play interrupted before open has no session to resume on Continue.
        clearAutoAdvance()
        resolveJob?.cancel()
        clearPrefetched()
        playback.pauseForSleep()
        if ((remote as? RemoteState.Modal)?.kind == ModalKind.SLEEP_TIMER) {
            intent(UiIntent.CloseModal)
        }
    }

    internal fun onPlaybackEnded() {
        if (sleepTimer.state.isExpired) {
            clearAutoAdvance()
            playback.pauseForSleep()
            return
        }
        if (sleepTimer.onMediaEnded()) {
            clearAutoAdvance()
            return
        }
        val s = playback.session ?: return
        val inShortFeed = remote is RemoteState.ShortFeed
        when (val action = nextPlaybackAfterEnd(s, isShortFeed = inShortFeed, autoplayNext = settings.autoplayNext)) {
            EndOfPlaybackAction.None -> clearAutoAdvance()
            is EndOfPlaybackAction.Episode -> playEpisode(action.index, autoAdvance = true)
            is EndOfPlaybackAction.NextCard -> advanceToNextCard(s, action.card, inShortFeed, action.seasonTransition, autoAdvance = true)
            EndOfPlaybackAction.ShortQueueNext -> stepQueue(+1, autoAdvance = true)
            EndOfPlaybackAction.ShowLastEpisodeToast -> {
                clearAutoAdvance()
                showToast("已经是最后一集")
            }
        }
    }

    private fun advanceToNextCard(
        previous: PlaySession,
        next: MediaCard,
        inShortFeed: Boolean,
        seasonTransition: Boolean,
        autoAdvance: Boolean = false,
    ) {
        if (autoAdvance) isAutoAdvancing = true else clearAutoAdvance()
        syncDetailForSeriesSwitch(previous, next)
        if (seasonTransition && next.source == Mode.HONGGUO) {
            val label = next.badge.ifBlank { next.title }.ifBlank { "下一季" }
            showToast("已自动连播下一季：$label")
        }
        if (inShortFeed) {
            val existing = playbackQueue?.cards.orEmpty()
            val idx = existing.indexOfFirst { it.source == next.source && it.id == next.id }
            playbackQueue = if (idx >= 0) playbackQueue?.copy(index = idx) else PlaybackQueue(listOf(next), 0, null)
            playOrigin = next
            if (next.id != previous.id) {
                shortDrawerTab = ShortDrawerTab.EPISODES
                relatedWorksJob?.cancel()
                relatedWorks = null
                relatedWorksForId = null
                resetComments()
            }
            playback.prepareSwitch(next)
            resolve(queuedRequestFor(next), startAtSec = 0, autoAdvance = autoAdvance)
            return
        }
        playOrigin = next
        playback.prepareSwitch(next)
        play(queuedRequestFor(next), live = next.isLive, startAtSec = 0, autoAdvance = autoAdvance)
    }

    private fun syncDetailForSeriesSwitch(previous: PlaySession?, next: MediaCard) {
        val currentDetail = detail ?: return
        val detailCard = currentDetail.load.valueOrNull?.card ?: currentDetail.card
        val matchesPrevious = previous != null && detailCard.source == previous.source && detailCard.id == previous.id
        if (matchesPrevious && (detailCard.source != next.source || detailCard.id != next.id)) {
            detail = DetailUi(next)
            fetchDetail(next)
        }
    }

    // --- vertical feed ---

    private fun playQueuedCard(autoAdvance: Boolean = false) {
        val q = playbackQueue ?: return
        playOrigin = q.current
        playback.prepareSwitch(q.current)
        resolve(queuedRequestFor(q.current), autoAdvance = autoAdvance)
    }

    /** A quality picked while playing a queue carries to the next card from the same source. */
    private fun queuedRequestFor(card: MediaCard): PlayRequest {
        val now = playback.request
        val carried = now?.quality?.takeIf { now.source == card.source }.orEmpty()
        val request = requestFor(card).copy(quality = carried)
        return if (card.isLive) request else request.withDecodableQuality()
    }

    /** ↑/↓ in the vertical stage: Hongguo 刷剧 steps dramas in the queue; multi-episode plays elsewhere step episodes. */
    private fun shortStep(delta: Int) {
        val s = playback.session
        val isHongguoSwipe = remote is RemoteState.ShortFeed && s?.source == Mode.HONGGUO && (playbackQueue?.cards?.size ?: 0) > 1
        if (!isHongguoSwipe && s != null && s.episodes.size > 1) {
            episodeStep(delta)
            return
        }
        stepQueue(delta)
    }

    private fun videoStep(delta: Int) {
        val session = playback.session ?: return
        if (session.episodes.size > 1) episodeStep(delta) else stepQueue(delta)
    }

    private fun stepQueue(delta: Int, autoAdvance: Boolean = false) {
        val now = playbackQueue ?: run {
            if (autoAdvance) clearAutoAdvance()
            return
        }
        val q = now.step(delta)
        if (q != null) {
            if (autoAdvance) isAutoAdvancing = true else clearAutoAdvance()
            playbackQueue = q
            playQueuedCard(autoAdvance = autoAdvance)
        } else if (autoAdvance) {
            clearAutoAdvance()
        }
        // Near the end, and at it too: a page that brought nothing playable (图文 are left out) or had not come
        // yet left ↓ only saying 没有更多了, with the list stuck at a card or two (#267).
        if (q != null || delta > 0) loadMoreNearEnd(q ?: now)
        if (q == null) {
            val key = now.feedKey
            val more = delta > 0 && key != null && if (key.startsWith("search:")) {
                hasMoreSearchForFeedKey(key)
            } else {
                feeds[key]?.load?.valueOrNull?.hasMore == true
            }
            showToast(if (delta < 0) "已经是第一个" else if (more) "正在加载更多…" else "没有更多了")
        }
    }

    private fun loadMoreNearEnd(queue: PlaybackQueue) {
        val key = queue.feedKey ?: return
        if (queue.index < queue.cards.size - 3) return
        if (key.startsWith("search:")) {
            loadMoreSearchByFeedKey(key)
        } else {
            val (m, ch) = key.split('/', limit = 2)
            Mode.fromId(m)?.let { loadMore(it, ch, prefetch = it == Mode.HONGGUO && queue.index < queue.cards.lastIndex) }
        }
    }

    private fun nextPrefetchRequest(): PlayRequest? =
        nextPrefetchRequest(playback.session, playback.request, playbackQueue, ::queuedRequestFor)

    /** Called by the existing progress loop, after a frame and a healthy playback sample. */
    private fun onPrefetchReady(ready: Boolean) {
        if (pendingPlay != null || playback.switching || playbackStopped || sleepTimer.state.isExpired) return
        if (!ready) {
            // Keep an already resolved session for handoff, but stop all speculative IO.
            if (prefetchInFlight != null) {
                discardPrefetch()
                attemptedPrefetch = null
            }
            return
        }
        if (remote !is RemoteState.ShortFeed && !(remote is RemoteState.LongPlayer && playback.session?.source == Mode.HONGGUO)) return
        val req = nextPrefetchRequest() ?: return
        val key = prefetchKey(req)
        if (key == attemptedPrefetch || key in prefetched || prefetchInFlight?.key == key) return
        val c = client ?: return
        discardPrefetch()
        // Never queue speculative calls behind a superseded POST. A later sample can retry.
        if (prefetchRequestRunning) return
        attemptedPrefetch = key
        val flight = viewModelScope.async(start = CoroutineStart.LAZY) {
            val owner = coroutineContext[Job]
            try {
                if (req.source == Mode.HONGGUO) playback.lastProgressReport?.join()
                prefetchRequestRunning = true
                val session = try {
                    receivePrefetch(::closeCorePlayAsync) { c.play(req) }
                } finally {
                    prefetchRequestRunning = false
                }
                if (prefetchInFlight?.task === owner) {
                    val wanted = pendingPlay?.request ?: nextPrefetchRequest()
                    if (wanted?.let(::prefetchKey) == key && isPlayerRemoteState(remote)) {
                        prefetched[key] = session
                        if (pendingPlay == null) playback.prefetchMedia(session)
                    } else {
                        closeCorePlayAsync(session.sessionId)
                    }
                }
                // When detached by resolve(), only the foreground job owns the result.
                session
            } finally {
                if (prefetchInFlight?.task === owner) prefetchInFlight = null
            }
        }
        prefetchInFlight = Prefetch(key, flight)
        flight.start()
    }

    private fun discardPrefetch(except: String? = null) {
        playback.cancelMediaPrefetch()
        val stale = prefetchInFlight
        if (stale != null && stale.key != except) {
            prefetchInFlight = null
            stale.task.cancel()
        }
        val iterator = prefetched.entries.iterator()
        while (iterator.hasNext()) {
            val entry = iterator.next()
            if (entry.key == except) continue
            val id = entry.value.sessionId
            iterator.remove()
            closeCorePlayAsync(id)
        }
    }

    private fun closeCorePlayAsync(sessionId: String) {
        if (sessionId.isBlank()) return
        val c = client ?: return
        viewModelScope.launch { runCatching { c.closePlay(sessionId) } }
    }

    private fun clearPrefetched() {
        deferredPostFrameJob?.cancel()
        deferredPostFrameJob = null
        discardPrefetch()
    }

    private fun resetComments() {
        commentsJob?.cancel()
        commentsJob = null
        comments = null
        replyThreads = ReplyThreads()
    }

    fun loadComments(force: Boolean = false) {
        val s = playback.session ?: return
        val c = client ?: return
        val targetId = commentTargetId(s)
        val key = commentSessionKey(s)
        val cur = comments
        if (!force && cur != null && cur.sessionKey == key && (cur.load is Load.Ready || cur.load == Load.Loading)) {
            return
        }
        commentsJob?.cancel()
        val pending = CommentsState(sessionKey = key, load = Load.Loading)
        comments = pending
        replyThreads = ReplyThreads(sessionKey = key)
        commentsJob = viewModelScope.launch {
            val result = runCatching { c.comments(s.source, targetId, "") }
            ensureActive()
            if (comments !== pending) return@launch
            comments = pending.copy(load = result.fold({ Load.Ready(mergeCommentPage(CommentPage(), it)) }, { Load.Failed(errorOf(it)) }))
        }
    }

    fun loadMoreComments() {
        val s = playback.session ?: return
        val c = client ?: return
        val cur = comments ?: return
        val targetId = commentTargetId(s)
        val key = commentSessionKey(s)
        if (cur.sessionKey != key) return
        val pageNow = cur.load.valueOrNull ?: return
        if (!pageNow.hasMore || pageNow.nextCursor.isEmpty() || cur.loadingMore) return
        val pending = cur.copy(loadingMore = true, loadMoreError = null)
        comments = pending
        commentsJob = viewModelScope.launch {
            val result = runCatching { c.comments(s.source, targetId, pageNow.nextCursor) }
            ensureActive()
            if (comments !== pending) return@launch
            comments = result.fold(
                onSuccess = { next ->
                    val merged = mergeCommentPage(pageNow, next)
                    if (replyThreads.threads.isNotEmpty() && replyThreads.sessionKey == key) {
                        replyThreads = replyThreads.retaining(merged.items)
                    }
                    pending.copy(load = Load.Ready(merged), loadingMore = false, loadMoreError = null)
                },
                onFailure = { err ->
                    pending.copy(loadingMore = false, loadMoreError = errorOf(err).message)
                },
            )
        }
    }

    fun shareCurrentVideo() {
        val s = playback.session ?: return
        val url = sessionShareUrl(s) ?: return showToast("这个视频没有可分享的网页链接", ToastLevel.WARN)
        runCatching { getApplication<Application>().startActivity(shareIntent(s.title, url)) }
            .onFailure { showToast("没有可以分享的应用", ToastLevel.ERROR) }
    }

    /**
     * Starts saving the playing video, or cancels the download already running. It plays the same request in a
     * core session of its own, so swiping on or closing the player does not cut it off.
     */
    fun toggleVideoDownload() {
        videoDownloadJob?.let {
            it.cancel()
            return
        }
        val s = playback.session ?: return
        val r = playback.request ?: return
        val c = client ?: return
        videoDownloadRefusal(s)?.let { return showToast(it, ToastLevel.WARN) }
        val title = s.title.ifBlank { s.author }
        videoDownload = VideoDownload(s.sessionId, title)
        showToast("开始下载：${title.ifBlank { "视频" }}")
        videoDownloadJob = viewModelScope.launch {
            var own: PlaySession? = null
            try {
                val fresh = c.play(r).also { own = it }
                val name = videoFileName(title, "MyDouyin_${System.currentTimeMillis()}")
                val path = withContext(Dispatchers.IO) {
                    saveVideo(getApplication(), c, fresh, name) { p ->
                        withContext(Dispatchers.Main) { videoDownload = videoDownload?.copy(progress = p) }
                    }
                }
                showToast("已保存视频：$path")
            } catch (e: CancellationException) {
                showToast("已取消下载")
                throw e
            } catch (e: Exception) {
                showToast("下载视频失败：${errorOf(e).message}", ToastLevel.ERROR)
            } finally {
                own?.let { closeCorePlayAsync(it.sessionId) }
                videoDownload = null
                videoDownloadJob = null
            }
        }
    }

    fun toggleCommentReplies(index: Int, comment: Comment) {
        val s = playback.session ?: return
        val key = replyThreadKey(index, comment)
        val sessionKey = commentSessionKey(s)
        val cur = replyThreads.takeIf { it.sessionKey == sessionKey } ?: ReplyThreads(sessionKey)
        val thread = cur.threads[key] ?: ReplyThread()
        replyThreads = cur.copy(threads = cur.threads + (key to thread.copy(expanded = !thread.expanded)))
        if (!thread.expanded && thread.page == null && needsReplyFetch(comment)) loadCommentReplies(index, comment)
    }

    /** Fetches the first page of a thread, or the next one once a page is in; a no-op while one is in flight. */
    fun loadCommentReplies(index: Int, comment: Comment) {
        val s = playback.session ?: return
        val c = client ?: return
        val key = replyThreadKey(index, comment)
        val sessionKey = commentSessionKey(s)
        val cur = replyThreads.takeIf { it.sessionKey == sessionKey } ?: return
        val thread = cur.threads[key] ?: return
        val base = thread.page
        if (thread.loading || (base != null && (!base.hasMore || base.nextCursor.isEmpty()))) return
        replyThreads = cur.copy(threads = cur.threads + (key to thread.copy(loading = true, error = null)))
        viewModelScope.launch {
            val result = runCatching { c.commentReplies(s.source, commentTargetId(s), comment.id, base?.nextCursor.orEmpty()) }
            val now = replyThreads.takeIf { it.sessionKey == sessionKey } ?: return@launch
            val t = now.threads[key] ?: return@launch
            val next = result.fold(
                { page -> t.copy(page = mergeCommentPage(base ?: CommentPage(), page, REPLY_LIMIT), loading = false) },
                { err -> t.copy(loading = false, error = errorOf(err).message) },
            )
            replyThreads = now.copy(threads = now.threads + (key to next))
        }
    }

    fun selectShortDrawerTab(tab: ShortDrawerTab) {
        shortDrawerTab = tab
        when (tab) {
            ShortDrawerTab.RELATED -> loadRelatedWorks()
            ShortDrawerTab.COMMENTS -> if (comments == null || comments?.load is Load.Failed) loadComments()
            ShortDrawerTab.EPISODES -> Unit
        }
    }

    fun openShortDrawer(tab: ShortDrawerTab) {
        val st = remote as? RemoteState.ShortFeed ?: return
        selectShortDrawerTab(tab)
        if (st.phase == ShortPhase.SIDE_DRAWER) return
        if (st.phase != ShortPhase.FEED_PLAYING) intent(UiIntent.PickedFromList)
        onKey(KeyInput(RemoteKey.RIGHT, KeyPhase.UP))
    }

    fun openRelatedWorksDrawer() = openShortDrawer(ShortDrawerTab.RELATED)

    fun openLongDrawerTab(tabName: String? = null) {
        requestedDrawerTab = tabName
        intent(UiIntent.OpenBottomDrawer)
    }

    fun consumeRequestedDrawerTab(): String? {
        val t = requestedDrawerTab
        requestedDrawerTab = null
        return t
    }

    fun stepVideoBy(delta: Int) = videoStep(delta)

    fun loadRelatedWorks(force: Boolean = false) {
        val s = playback.session ?: return
        if (!force && relatedWorksForId == s.id && (relatedWorks is Load.Ready || relatedWorks == Load.Loading)) return
        val cachedDetail = detail?.load?.valueOrNull
        val cachedCard = cachedDetail?.card ?: detail?.card
        if (!force && cachedDetail != null && cachedCard?.source == s.source && cachedCard.id == s.id) {
            relatedWorksForId = s.id
            relatedWorks = Load.Ready(cachedDetail.related)
            return
        }
        val c = client ?: return
        relatedWorksJob?.cancel()
        relatedWorksForId = s.id
        relatedWorks = Load.Loading
        relatedWorksJob = viewModelScope.launch {
            val res = runCatching { c.detail(MediaCard(source = s.source, id = s.id)) }
            ensureActive()
            if (relatedWorksForId != s.id) return@launch
            relatedWorks = res.fold({ Load.Ready(it.related) }, { Load.Failed(errorOf(it)) })
        }
    }

    /** Switches the active vertical drama player straight to a related version/season card (#399). */
    fun playRelatedCard(card: MediaCard) {
        if (card.reservationOnly()) {
            showToast("这部短剧还未上线")
            return
        }
        syncDetailForSeriesSwitch(playback.session, card)
        val existing = playbackQueue?.cards.orEmpty()
        val idx = existing.indexOfFirst { it.source == card.source && it.id == card.id }
        playbackQueue = if (idx >= 0) playbackQueue?.copy(index = idx) else PlaybackQueue(listOf(card), 0, null)
        playOrigin = card
        shortDrawerTab = ShortDrawerTab.EPISODES
        relatedWorksJob?.cancel()
        relatedWorks = null
        relatedWorksForId = null
        resetComments()
        intent(UiIntent.PickedFromList)
        playback.prepareSwitch(card)
        resolve(queuedRequestFor(card))
    }

    fun refreshDouyinRecommend(showConfirmation: Boolean = true) {
        val c = client ?: return
        if (remote !is RemoteState.ShortFeed || playback.switching) return
        val channel = douyinRecommendations[playbackQueue?.feedKey]
            ?: if (playback.session?.source == Mode.DOUYIN) "recommend" else return
        val key = feedKey(Mode.DOUYIN, channel)
        val filter = feeds[key]?.filter.orEmpty()
        clearPrefetched()
        cancelResolve()
        resolveJob = viewModelScope.launch {
            val page = runCatching { c.feed(Mode.DOUYIN, channel, filter = filter) }.getOrElse {
                ensureActive()
                showError(it)
                return@launch
            }
            ensureActive()
            if (remote !is RemoteState.ShortFeed) return@launch
            val visible = if (pendingDislikes.isEmpty()) page else page.copy(items = page.items.filterNot { it.id in pendingDislikes })
            val cards = visible.items.filter { openActionFor(it) == OpenAction.SHORT_FEED }
            val first = cards.firstOrNull() ?: return@launch showToast("暂无新推荐")
            // Keep the current player and queue until both the page and its first stream are ready.
            resolve(queuedRequestFor(first)) {
                feeds[key] = FeedState(Load.Ready(visible), filter)
                playbackQueue = PlaybackQueue(cards, 0, key)
                playOrigin = first
                playback.prepareSwitch(first)
                if (showConfirmation) showToast("已刷新推荐")
            }
        }
    }

    fun dislikeDouyinVideo(target: MediaCard? = null) {
        val c = client ?: return
        val session = playback.session
        val card = target ?: run {
            if (remote !is RemoteState.ShortFeed || session?.isDouyinShortVideo != true || playback.switching) return
            playbackQueue?.current?.takeIf { it.id == session.id }
                ?: MediaCard(session.source, session.id, authorId = authorIdOf(session))
        }
        if (card.source != Mode.DOUYIN || openActionFor(card) != OpenAction.SHORT_FEED || !pendingDislikes.add(card.id)) return
        if (remote is RemoteState.ShortFeed && session?.id == card.id && !playback.switching) cancelResolve()
        val removed = mutableMapOf<String, Pair<FeedState, FeedState>>()
        for (key in douyinRecommendations.keys) {
            val state = feeds[key] ?: continue
            val page = state.load.valueOrNull ?: continue
            val items = page.items.filterNot { it.id == card.id }
            if (items.size == page.items.size) continue
            val updated = state.editPages { snapshot ->
                snapshot.copy(items = snapshot.items.filterNot { it.id == card.id })
            }
            removed[key] = state to updated
            feeds[key] = updated
        }
        viewModelScope.launch {
            val request = InteractRequest(Mode.DOUYIN, card.id, InteractAction.DISLIKE, true, card.authorId)
            val result = runCatching { c.interact(request) }
            pendingDislikes.remove(card.id)
            val actions = result.getOrElse { error ->
                removed.forEach { (key, states) ->
                    val (original, updated) = states
                    if (feeds[key] === updated) feeds[key] = original.copy(refreshing = false)
                }
                showError(error)
                return@launch
            }
            showToast(actionToast(card.source, request.action, actions))
            if (remote !is RemoteState.ShortFeed || playback.session?.source != Mode.DOUYIN) return@launch
            val queue = playbackQueue
            val remaining = queue?.cards.orEmpty().filterNot { it.id == card.id }
            if (queue != null && queue.current.id != card.id) {
                // The viewer swiped to another video while the local write was pending.
                if (queue.feedKey in douyinRecommendations && remaining.size != queue.cards.size) {
                    playbackQueue = queue.copy(cards = remaining, index = remaining.indexOf(queue.current))
                }
                return@launch
            }
            if (playback.session?.id != card.id || playback.switching) return@launch
            if (queue == null || remaining.isEmpty()) {
                refreshDouyinRecommend(showConfirmation = false)
                playbackQueue = null
                return@launch
            }
            val next = queue.copy(cards = remaining, index = queue.index.coerceAtMost(remaining.lastIndex))
            playbackQueue = next
            playQueuedCard()
            loadMoreNearEnd(next)
        }
    }

    fun interact(action: InteractAction) {
        val s = playback.session ?: return
        val c = client ?: return
        val current = s.actions
        val target = when (action) {
            InteractAction.LIKE -> !current.liked
            InteractAction.COLLECT -> !current.collected
            InteractAction.FOLLOW -> !current.followed
            else -> true
        }
        viewModelScope.launch {
            val videoId = if (s.routes.any { it.id == "collection" && it.active }) commentTargetId(s) else s.id
            runCatching { c.interact(InteractRequest(s.source, videoId, action, target, authorIdOf(s))) }
                .onSuccess { a ->
                    if (playback.session?.sessionId == s.sessionId) playback.updateActions(a)
                    detail?.load?.valueOrNull?.let { det ->
                        val detCard = det.card ?: detail?.card
                        if (detCard?.source == s.source && detCard.id == s.id) {
                            detail = detail?.copy(load = Load.Ready(det.copy(collected = a.collected, followed = a.followed)))
                        }
                    }
                    if (s.source == Mode.LIVE && action == InteractAction.FOLLOW) {
                        invalidateMode(Mode.LIVE)
                        if (mode == Mode.LIVE) loadChannels(Mode.LIVE)
                    }
                    if (s.source == Mode.XIMALAYA && action == InteractAction.COLLECT) {
                        invalidateMode(Mode.XIMALAYA)
                    }
                    if (s.source == Mode.DOUYIN && (action == InteractAction.FOLLOW || action == InteractAction.LIKE || action == InteractAction.COLLECT)) {
                        feeds.remove(feedKey(Mode.DOUYIN, "mine"))
                    }
                    if (s.source == Mode.YOUTUBE && action == InteractAction.COLLECT) {
                        feeds.remove(feedKey(Mode.YOUTUBE, "library"))
                    }
                    showToast(actionToast(s.source, action, a))
                }
                .onFailure(::showError)
        }
    }

    internal fun authorIdOf(s: PlaySession): String =
        s.authorId.ifEmpty {
            playbackQueue?.current?.takeIf { it.id == s.id }?.creatorAuthorId
                ?: playOrigin?.takeIf { it.source == s.source && it.id == s.id }?.creatorAuthorId
                ?: ""
        }

    private fun actionToast(source: Mode, action: InteractAction, a: dev.margbug.mydouyin.tv.core.PlayActions) = when (action) {
        InteractAction.LIKE -> if (a.liked) "已点赞" else "已取消点赞"
        InteractAction.COLLECT -> if (source == Mode.XIMALAYA) {
            if (a.collected) "已订阅" else "已取消订阅"
        } else if (source == Mode.YOUTUBE) {
            if (a.collected) "已加入稍后观看" else "已从稍后观看移除"
        } else {
            if (a.collected) "已收藏" else "已取消收藏"
        }
        InteractAction.FOLLOW -> if (a.followed) "已关注" else "已取消关注"
        InteractAction.COIN -> "已投币"
        InteractAction.TRIPLE -> "三连成功"
        InteractAction.DISLIKE -> "已标记不感兴趣"
    }

    // --- live ---

    internal fun liveRequestFor(card: MediaCard): PlayRequest {
        val preferred = livePreferredQualityBySource[card.source]
            ?: playback.request?.takeIf { playback.session?.isLive == true && it.source == card.source }?.quality
        return requestFor(card).copy(quality = preferred.orEmpty())
    }

    private fun resetLiveRecoveryState() {
        liveRecoveryRoomKey = ""
        liveAutoDowngradeCount = 0
        liveFreshReconnectAttempted = false
    }

    private fun ensureLiveRecoveryRoom(session: PlaySession) {
        val key = "${session.source.id}|${session.id}"
        if (liveRecoveryRoomKey != key) {
            liveRecoveryRoomKey = key
            liveAutoDowngradeCount = 0
            liveFreshReconnectAttempted = false
        }
    }

    internal fun onLivePlayerError(e: PlaybackException): Boolean {
        val s = playback.session ?: return false
        val r = playback.request ?: return false
        if (!s.isLive) return false
        ensureLiveRecoveryRoom(s)
        val next = nextLowerLiveQuality(s.qualities)
        if (next != null && liveAutoDowngradeCount < MAX_LIVE_AUTO_DOWNGRADES) {
            liveAutoDowngradeCount++
            showToast("直播流中断，已自动切换至${next.label}")
            playback.prepareSwitch(playOrigin)
            resolve(r.copy(quality = next.id), startAtSec = null)
            return true
        }
        if (s.routes.size > 1 && liveAutoDowngradeCount < MAX_LIVE_AUTO_DOWNGRADES) {
            val activeIdx = s.routes.indexOfFirst { it.active }
            val nextIdx = if (activeIdx >= 0) (activeIdx + 1) % s.routes.size else 1
            val nextRoute = s.routes.getOrNull(nextIdx)
            if (nextRoute != null && nextRoute.id != r.routeId) {
                liveAutoDowngradeCount++
                showToast("直播线路中断，已自动切换至${nextRoute.name}")
                playback.prepareSwitch(playOrigin)
                resolve(r.copy(routeId = nextRoute.id, quality = ""), startAtSec = null)
                return true
            }
        }
        if (!liveFreshReconnectAttempted) {
            liveFreshReconnectAttempted = true
            showToast("直播连接中断，正在自动重连…")
            playback.prepareSwitch(playOrigin)
            resolve(r, startAtSec = null)
            return true
        }
        return false
    }

    internal fun onLivePlayerStall(): Boolean {
        val s = playback.session ?: return false
        val r = playback.request ?: return false
        if (!s.isLive) return false
        ensureLiveRecoveryRoom(s)
        val next = nextLowerLiveQuality(s.qualities) ?: return false
        if (liveAutoDowngradeCount >= MAX_LIVE_AUTO_DOWNGRADES) return false
        liveAutoDowngradeCount++
        showToast("网络卡顿，已自动降低画质至${next.label}")
        resolve(r.copy(quality = next.id), startAtSec = null)
        return true
    }

    fun reconnectLive() {
        val r = playback.request ?: return
        resetLiveRecoveryState()
        playback.prepareSwitch(playOrigin)
        showToast("正在刷新重连直播…")
        resolve(r, startAtSec = null)
    }

    fun playLiveChannel(index: Int) {
        val l = liveList ?: return
        val card = l.flat.getOrNull(index) ?: return
        liveList = l.copy(index = index)
        playOrigin = card
        resetLiveRecoveryState()
        playback.resetLiveRecovery()
        resolve(liveRequestFor(card))
    }

    /** ↑↓, CH± or a swipe on live (#352): the channel's name shows at once, before its stream resolves. */
    private fun liveStep(delta: Int) {
        val l = liveList ?: return
        val i = l.step(delta) ?: return showToast("没有别的直播可以切换")
        val card = l.flat[i]
        showToast("${i + 1}/${l.flat.size}  " + listOf(card.author, card.title).filter { it.isNotEmpty() }.joinToString(" · "))
        playLiveChannel(i)
    }

    /** MyTV live channels become cards so every live source shares one player path. */
    fun playTvboxLive(groups: List<LiveGroup>, groupIndex: Int, channelIndex: Int) {
        val asCards = groups.map { g ->
            g.name to g.channels.map { ch ->
                // The channel id is a full MyTV id (`live:` prefix); the core resolves its URLs.
                MediaCard(source = Mode.TVBOX, id = ch.id, title = ch.name, cover = ch.logo, isLive = true)
            }
        }
        val flatIndex = asCards.take(groupIndex).sumOf { it.second.size } + channelIndex
        liveList = LiveList(asCards, flatIndex)
        restoreFocusKey = lastFocusKey
        playOrigin = asCards[groupIndex].second[channelIndex]
        play(requestFor(asCards[groupIndex].second[channelIndex]), live = true)
    }

    // ---------------------------------------------------------------- search

    /** Opens the top-left global search pane (unlocked, supports all-sources aggregation). */
    fun openGlobalSearch() {
        searchReturnPage = null
        searchReturnFocusKey = null
        searchJob?.cancel()
        suggestJob?.cancel()
        search = SearchUi(layout = search.layout, suggest = SuggestResponse(recent = search.suggest.recent))
        showPage(Page.SEARCH)
    }

    /**
     * Opens search strictly locked to [targetMode] from the right-pane header or context menu (#469).
     * Pressing Back returns cleanly to [returnPage] instead of jumping to the left rail.
     */
    fun openModeSearch(
        targetMode: Mode = mode,
        returnPage: Page = if (page == Page.SEARCH) (searchReturnPage ?: Page.FEED) else page,
    ) {
        if (!modeSupportsSearch(targetMode, modeInfo(targetMode))) return
        if (remote !is RemoteState.Browse) {
            leaveOverlays()
        }
        searchJob?.cancel()
        suggestJob?.cancel()
        val restoreKey = if (returnPage == Page.FEED || returnPage == Page.HISTORY) {
            (focusedTarget as? FocusedTarget.Card)?.takeIf { it.fromPage == returnPage }?.focusKey
        } else {
            null
        }
        searchReturnPage = returnPage
        searchReturnFocusKey = restoreKey
        search = SearchUi(layout = search.layout, lockedMode = targetMode)
        focusedTarget = FocusedTarget.ContentOther
        restoreFocusKey = null
        page = Page.SEARCH
        if (remote != RemoteState.BrowseContent) {
            remote = RemoteState.BrowseContent
        }
        loadSuggest(immediate = true)
    }

    /** Exits locked single-mode search and returns focus to the browse pane it came from (#469). */
    fun exitModeSearch(): Boolean {
        if (page != Page.SEARCH || search.lockedMode == null) return false
        searchJob?.cancel()
        suggestJob?.cancel()
        val dest = searchReturnPage ?: Page.FEED
        val restore = searchReturnFocusKey
        searchReturnPage = null
        searchReturnFocusKey = null
        search = search.leavePane()
        page = dest
        val tab = currentChannel()
        // Account changes may invalidate the origin while scoped search covers it.
        val missingFeed = dest == Page.FEED && tab != null &&
            tab.kind != ChannelKind.DISK && tab.kind != ChannelKind.SOURCES &&
            !(mode == Mode.TVBOX && tab.kind == ChannelKind.LIVE) && feeds[feedKey(mode, tab.id)] == null
        if (missingFeed && tab != null) ensureFeed(mode, tab.id)
        restoreFocusKey = if (missingFeed) FOCUS_FIRST else restore
        returningToFeed = dest == Page.FEED && !missingFeed
        if (!returningToFeed) _focus.tryEmit(Effect.FocusContent)
        return true
    }

    /** An on-screen key or a remote's number key: types it, or opens its T9 letter picker. */
    fun pressKey(key: String) = edit(search.press(key))
    fun pickLetter(char: String) = edit(search.pick(char))
    fun setKeyboardOpen(open: Boolean) {
        search = search.copy(editingResults = open && search.submission != null, picking = null)
    }
    fun cancelPick() = edit(search.cancelPick())
    fun backspace() = edit(search.backspace())
    fun setSearchText(text: String) = edit(search.withText(text))
    fun clearInput() = setSearchText("")
    fun toggleKeyboard() = edit(search.toggleLayout())

    private fun edit(next: SearchUi) {
        val typed = next.text != search.text
        if (!typed) {
            search = next
            return
        }
        searchJob?.cancel()
        search = next.copy(submission = null, editingResults = false)
        loadSuggest()
    }

    private var suggestJob: Job? = null
    private var searchJob: Job? = null

    private fun loadSuggest(immediate: Boolean = false) {
        val c = client ?: return
        val q = search.text
        val targetMode = search.lockedMode ?: mode
        suggestJob?.cancel()
        suggestJob = viewModelScope.launch {
            if (!immediate) delay(250)
            runCatching { c.suggest(q, targetMode) }.onSuccess {
                ensureActive()
                if ((search.lockedMode ?: mode) == targetMode) {
                    search = search.withSuggest(it)
                }
            }
        }
    }

    fun submitSearch(query: String, allSources: Boolean = false) {
        val q = query.trim()
        if (q.isEmpty()) return
        val targetMode = search.lockedMode ?: if (allSources) null else mode
        runSearch(SearchSubmission(q, targetMode))
    }

    fun retrySearch() {
        search.submission?.let { runSearch(SearchSubmission(it.query, it.mode)) }
    }

    private fun runSearch(submission: SearchSubmission) {
        val c = client ?: return
        val current = search.submission
        if (current?.load == Load.Loading && current.query == submission.query && current.mode == submission.mode) {
            setKeyboardOpen(false)
            return
        }
        suggestJob?.cancel()
        searchJob?.cancel()
        restoreFocusKey = null
        lastFocusKey = null
        search = search.copy(text = submission.query, submission = submission, picking = null, editingResults = false)
        searchJob = viewModelScope.launch {
            // Until the Core supplies its enabled modes the local list also
            // contains unsupported platforms. Let the server resolve "all" then.
            if (submission.mode == null && modes.all { it.id in Mode.TV_PROFILE_MODES }) {
                // A slow site must not delay the other result rows. Append so
                // keyboard focus and already paginated sections remain stable.
                val targets = modes.map { it.id }.distinct()
                if (targets.isNotEmpty()) {
                    val waiting = mutableListOf<SearchSection>()
                    var remaining = targets.size
                    targets.forEachIndexed { index, source ->
                        launch part@{
                            fun publish(part: SearchResponse, finished: Boolean) {
                                val currentSub = search.submission ?: return
                                if (currentSub.mode != null || currentSub.query != submission.query) return
                                if (finished) remaining--
                                val previous = currentSub.load.valueOrNull?.sections.orEmpty()
                                val merged = (previous + waiting).toMutableList()
                                for (section in part.sections) {
                                    val position = merged.indexOfFirst { it.sectionKey == section.sectionKey }
                                    if (position < 0) merged.add(section) else merged[position] = section
                                }
                                waiting.clear()
                                if (remaining > 0 && previous.isEmpty() && merged.none { it.items.isNotEmpty() }) {
                                    waiting.addAll(merged)
                                    return
                                }
                                val updated = currentSub.copy(load = Load.Ready(SearchResponse(merged)))
                                val recent = (listOf(submission.query) + search.suggest.recent).distinct().take(20)
                                search = search.copy(submission = updated, suggest = search.suggest.copy(recent = recent))
                            }
                            var latest: SearchResponse? = null
                            val part = runCatching {
                                if (source == Mode.TVBOX) {
                                    c.tvBoxSearch(submission.query, index == 0).collect {
                                        ensureActive()
                                        latest = it
                                        publish(it, false)
                                    }
                                    requireNotNull(latest)
                                } else c.globalSearchPart(submission.query, source, index == 0)
                            }.getOrElse { error ->
                                val shown = latest?.sections?.firstOrNull() ?: SearchSection(source)
                                SearchResponse(listOf(shown.copy(error = errorOf(error).message)))
                            }
                            ensureActive()
                            publish(part, true)
                        }
                    }
                    return@launch
                }
            }
            if (submission.mode == Mode.TVBOX) {
                val result = runCatching {
                    c.tvBoxSearch(submission.query).collect { response ->
                        ensureActive()
                        val currentSub = search.submission ?: return@collect
                        val recent = (listOf(submission.query) + search.suggest.recent).distinct().take(20)
                        search = search.copy(submission = currentSub.copy(load = Load.Ready(response)),
                            suggest = search.suggest.copy(recent = recent))
                    }
                }
                ensureActive()
                result.exceptionOrNull()?.let { error ->
                    val currentSub = search.submission ?: return@launch
                    if (currentSub.load.valueOrNull == null) {
                        search = search.copy(submission = currentSub.copy(load = Load.Failed(errorOf(error))))
                    } else showError(error)
                }
                return@launch
            }
            val result = runCatching { c.search(submission.query, submission.mode) }
            ensureActive()
            val load = result.fold({ Load.Ready(it) }, { Load.Failed(errorOf(it)) })
            val recent = (listOf(submission.query) + search.suggest.recent).distinct().take(20)
            search = search.copy(submission = submission.copy(load = load), suggest = search.suggest.copy(recent = recent))
        }
    }

    /** Appends the next page for a search section using its [SearchSection.nextCursor]. */
    fun loadMoreSearch(section: SearchSection, retry: Boolean = false, prefetch: Boolean = false) {
        val c = client ?: return
        val sub = search.submission ?: return
        val ready = sub.load.valueOrNull ?: return
        val key = section.sectionKey
        val latest = ready.sections.firstOrNull { it.sectionKey == key } ?: return
        if (latest.nextCursor.isEmpty() || latest.nextCursor != section.nextCursor || key in sub.loadingMoreKeys) return
        if (latest.error.isNotEmpty() && !retry) return
        val owner = searchJob
        search = search.copy(submission = sub.copy(loadingMoreKeys = sub.loadingMoreKeys + key))
        val query = sub.query
        val mode = sub.mode
        val cursor = latest.nextCursor
        viewModelScope.launch {
            val result = runCatching { c.search(query, latest.source, cursor, prefetch = prefetch) }
            val curSub = search.submission ?: return@launch
            if (owner !== searchJob || curSub.query != query || curSub.mode != mode) return@launch
            val curReady = curSub.load.valueOrNull
            val nextKeys = curSub.loadingMoreKeys - key
            if (curReady == null) {
                search = search.copy(submission = curSub.copy(loadingMoreKeys = nextKeys))
                return@launch
            }
            val sections = result.getOrNull()?.sections.orEmpty()
            val nextSection = sections.firstOrNull { it.sectionKey == key }
                ?: sections.singleOrNull()?.takeIf { it.source == latest.source && (it.error.isNotEmpty() || latest.kind.isEmpty()) }
                ?: latest.copy(items = emptyList(), error = result.exceptionOrNull()?.let { errorOf(it).message } ?: "未收到下一页，请重试", errorCode = "")
            val qKey = searchQueueFeedKey(query, key)
            val merged = curReady.mergeSectionPage(key, nextSection, pageAnchors(qKey))
            merged.sections.firstOrNull { it.sectionKey == key }?.let { updateFocusedList(qKey, it.items) }
            search = search.copy(submission = curSub.copy(load = Load.Ready(merged), loadingMoreKeys = nextKeys))
            playbackQueue?.let { q -> if (q.feedKey == qKey) playbackQueue = q.append(nextSection.items) }
        }
    }

    private fun loadMoreSearchByFeedKey(feedKey: String) {
        val sub = search.submission ?: return
        val ready = sub.load.valueOrNull ?: return
        val section = ready.sections.firstOrNull { searchQueueFeedKey(sub.query, it.sectionKey) == feedKey } ?: return
        loadMoreSearch(section)
    }

    private fun hasMoreSearchForFeedKey(feedKey: String): Boolean {
        val sub = search.submission ?: return false
        val ready = sub.load.valueOrNull ?: return false
        return ready.sections.firstOrNull { searchQueueFeedKey(sub.query, it.sectionKey) == feedKey }?.nextCursor?.isNotEmpty() == true
    }

    fun deleteRecent(query: String) {
        val c = client ?: return
        viewModelScope.launch {
            runCatching { c.deleteRecent(query) }.onSuccess { loadSuggest() }.onFailure(::showError)
        }
    }

    // ---------------------------------------------------------------- history

    private var historyJob: Job? = null
    private var historyInteracted = false
    private var stagedHistory: List<MediaCard>? = null

    // Keep a usable snapshot visible while refreshing. A failed first read has no snapshot.
    var historyRefresh by mutableStateOf<Load<Unit>>(Load.Ready(Unit))
        private set

    fun refreshHistory() = requestHistory(newVisit = true)

    private fun requestHistory(newVisit: Boolean) {
        val c = client ?: return
        historyJob?.cancel()
        if (newVisit || (page != Page.HUB && page != Page.HISTORY)) {
            historyInteracted = false
            stagedHistory?.let { history = Load.Ready(it) }
            stagedHistory = null
        }
        if (history.valueOrNull.isNullOrEmpty()) history = Load.Loading
        historyRefresh = Load.Loading
        historyJob = viewModelScope.launch {
            val result = runCatching { c.history() }
            ensureActive()
            result.onSuccess {
                val visible = history.valueOrNull
                if (historyInteracted && !visible.isNullOrEmpty() && (page == Page.HUB || page == Page.HISTORY)) {
                    stagedHistory = it
                    val latest = it.associateBy { card -> card.pageId() }
                    history = Load.Ready(visible.map { card -> latest[card.pageId()] ?: card })
                } else {
                    stagedHistory = null
                    history = Load.Ready(it)
                }
                historyRefresh = Load.Ready(Unit)
            }.onFailure {
                val failure = Load.Failed(errorOf(it))
                if (history.valueOrNull.isNullOrEmpty()) history = failure
                historyRefresh = failure
            }
        }
    }

    private fun refreshHongguoHistory() {
        requestHistory(newVisit = false)
        if (page == Page.FEED && mode == Mode.HONGGUO && channelId == "track") {
            val key = feedKey(Mode.HONGGUO, "track")
            // Refresh the next visit's head without destroying the current return position.
            val existing = feeds[key]
            if (existing?.load is Load.Ready) {
                val c = client ?: return
                viewModelScope.launch {
                    val page = runCatching { c.feed(Mode.HONGGUO, "track", "", existing.filter) }.getOrNull() ?: return@launch
                    val current = feeds[key]?.takeIf { it.visit == existing.visit && !it.loadingMore && !it.refreshing } ?: return@launch
                    feeds[key] = current.copy(head = page, defaultHead = if (existing.filter.isEmpty()) page else current.defaultHead)
                }
            } else ensureFeed(Mode.HONGGUO, "track")
        }
    }

    /**
     * Pulls Hongguo cloud history into the local core store when signed in,
     * then refreshes unified history and the active 追剧 tab (#505 D-3 / D-4).
     */
    internal fun syncHongguoCloud(force: Boolean = false) {
        val c = client ?: return
        if (hongguoCloudSyncJob?.isActive == true) return
        val now = cloudSyncClockMs()
        if (!force && lastHongguoCloudSyncMs != Long.MIN_VALUE && now - lastHongguoCloudSyncMs < HONGGUO_CLOUD_SYNC_DEBOUNCE_MS) return
        lastHongguoCloudSyncMs = now
        hongguoCloudSyncJob = viewModelScope.launch {
            val status = runCatching { c.authStatus() }.getOrNull() ?: return@launch
            if (status.modes[Mode.HONGGUO.id]?.signedIn != true) return@launch
            val synced = runCatching { c.syncHongguo() }.isSuccess
            if (!synced) return@launch
            refreshHongguoHistory()
        }
    }

    fun deleteHongguoReservation(card: MediaCard) {
        if (!card.isHongguoReservation) return
        val c = client ?: return
        val online = card.hongguoReservationOnline
        val itemId = card.hongguoSubscribeItemId
        viewModelScope.launch {
            runCatching { c.deleteHongguoReservation(itemId = itemId, seriesId = card.id, online = online) }
                .onSuccess {
                    val key = feedKey(Mode.HONGGUO, "track")
                    feeds[key]?.let { st ->
                        feeds[key] = st.editPages { snapshot ->
                            snapshot.copy(items = snapshot.items.filterNot {
                                it.isHongguoReservation && (it.id == card.id ||
                                    (itemId.isNotEmpty() && it.hongguoSubscribeItemId == itemId))
                            })
                        }
                    }
                    showToast(if (online) "已从「已上线」移除「${card.title}」" else "已取消预约「${card.title}」")
                }
                .onFailure(::showError)
        }
    }

    /** Whether [list] is the 稍后观看 shelf of YouTube's 媒体库. */
    internal fun isYouTubeWatchLater(list: List<MediaCard>): Boolean =
        feeds[feedKey(Mode.YOUTUBE, "library")]?.load?.valueOrNull?.shelves
            ?.any { it.id == YOUTUBE_WATCH_LATER && it.items === list } == true

    fun removeFromWatchLater(card: MediaCard) {
        val c = client ?: return
        viewModelScope.launch {
            runCatching { c.interact(InteractRequest(Mode.YOUTUBE, card.id, InteractAction.COLLECT, false, card.authorId)) }
                .onSuccess {
                    val key = feedKey(Mode.YOUTUBE, "library")
                    feeds[key]?.let { st ->
                        feeds[key] = st.editPages { snapshot ->
                            snapshot.copy(shelves = snapshot.shelves.map { shelf ->
                                if (shelf.id == YOUTUBE_WATCH_LATER) {
                                    shelf.copy(items = shelf.items.filterNot { it.id == card.id })
                                } else shelf
                            })
                        }
                    }
                    showToast("已从稍后观看移除「${card.title}」")
                }
                .onFailure(::showError)
        }
    }

    fun deleteHistory(card: MediaCard) {
        val c = client ?: return
        viewModelScope.launch {
            runCatching { c.deleteHistory(card.source, card.id) }
                .onSuccess {
                    stagedHistory = null
                    history = history.valueOrNull?.let { list -> Load.Ready(list.filterNot { it.source == card.source && it.id == card.id }) } ?: history
                    // The menu restores its card while DELETE is pending. Only replace that
                    // target if the user is still there and the TV lane has disappeared.
                    val target = focusedTarget as? FocusedTarget.Card
                    if (page == Page.HUB && remote == RemoteState.BrowseContent &&
                        target?.fromPage == Page.HUB && target.card.source == card.source &&
                        target.card.id == card.id && history.valueOrNull?.none { it.source in Mode.TV_PROFILE_MODES } == true
                    ) {
                        focusedTarget = FocusedTarget.ContentOther
                        lastFocusKey = null
                        restoreFocusKey = FOCUS_FIRST
                    }
                    // An in-flight GET may still contain the deleted card. Replace it with a
                    // post-delete snapshot so concurrent updates to other cards survive too.
                    if (historyRefresh is Load.Loading) refreshHistory()
                    if (card.source == Mode.HONGGUO) {
                        val key = feedKey(Mode.HONGGUO, "track")
                        feeds[key]?.let { st ->
                            if (st.filter["track"] == "recent") {
                                feeds[key] = st.editPages { it.copy(items = it.items.filterNot { row -> row.id == card.id }) }
                                    .copy(defaultHead = st.defaultHead)
                            }
                        }
                    }
                    showToast("已删除「${card.title}」的观看记录")
                }
                .onFailure(::showError)
        }
    }

    // ---------------------------------------------------------------- app update (#304)

    var update by mutableStateOf<UpdateUi>(UpdateUi.Idle)
        private set
    private var updateJob: Job? = null
    private var updateCheckedAtMs: Long = 0L

    fun checkUpdate() {
        update = UpdateUi.Idle
        showToast("当前为独立原生构建，不跟随上游自动更新")
    }

    /** Upstream GitHub auto-updates are disabled so native TV builds cannot be overwritten. */
    fun downloadUpdate() {
        update = UpdateUi.Idle
        showToast("当前为独立原生构建，已关闭上游更新下载")
    }

    fun cancelUpdate() {
        val c = client ?: return
        val u = update.release ?: return
        updateJob?.cancel()
        update = UpdateUi.Found(u)
        viewModelScope.launch { runCatching { c.cancelUpdateDownload() } }
    }

    /** Opens the system installer on the checked APK, or asks for the permission Android 8 wants first. */
    fun installUpdate(force: Boolean = false) {
        val r = update as? UpdateUi.Ready ?: return
        if (r.installing) return
        val app = getApplication<Application>()
        val allowed = ApkInstall.allowed(app)
        if (!force && !allowed && !r.permissionAttempted) {
            update = r.copy(needsPermission = true, installing = false)
            return
        }
        update = r.copy(needsPermission = !allowed, installing = true)
        updateJob?.cancel()
        updateJob = viewModelScope.launch {
            val result = runCatching { withContext(Dispatchers.IO) { ApkInstall.start(app, File(r.path)) } }
                .getOrElse { t ->
                    if (t is CancellationException) throw t
                    ApkInstallResult.Failed(t.message ?: "启动安装失败")
                }
            val cur = update as? UpdateUi.Ready ?: return@launch
            update = when (result) {
                ApkInstallResult.SessionCommitted -> cur
                ApkInstallResult.StartedFallback -> cur.copy(installing = false)
                is ApkInstallResult.Failed -> UpdateUi.Failed(result.message, cur.update)
            }
        }
    }

    private fun onInstallEvent(event: ApkInstallEvent) {
        val (next, notice) = applyInstallEvent(update, event)
        update = next
        if (notice != null) showToast(notice)
    }

    fun allowInstalls() {
        val ready = update as? UpdateUi.Ready
        if (ApkInstall.openPermissionSettings(getApplication())) {
            if (ready != null) update = ready.copy(permissionAttempted = true)
            return
        }
        if (ready != null) {
            update = ready.copy(permissionAttempted = true)
            showToast("打不开系统权限页，正在尝试直接调用安装器…")
            installUpdate(force = true)
        } else {
            showToast("请在系统设置 → 安全里允许 MyMedia 安装未知应用")
        }
    }

    /** Back from background or system install-permission page (#505 D-3). */
    fun onResumed() {
        (update as? UpdateUi.Ready)?.let { r ->
            when {
                r.needsPermission && ApkInstall.allowed(getApplication()) -> installUpdate()
                r.installing && updateJob?.isActive != true -> update = r.copy(installing = false)
            }
        }
        syncHongguoCloud(force = false)
    }

    // ---------------------------------------------------------------- settings & accounts

    fun saveProxyUrl(raw: String) {
        val trimmed = raw.trim()
        val c = client ?: return
        updateSettings { it.copy(proxyUrl = trimmed) }
        viewModelScope.launch {
            runCatching { c.reportProxy(trimmed) }
                .onSuccess {
                    showToast(if (trimmed.isEmpty()) "已清除代理，恢复跟随系统" else "代理已保存：$trimmed")
                }
                .onFailure(::showError)
        }
    }

    fun updateSettings(transform: (TvSettings) -> TvSettings) = saveSettings(transform) {}

    /** [then] runs once the core has the new settings. */
    private fun saveSettings(
        transform: (TvSettings) -> TvSettings,
        hub: Boolean? = startOnHub,
        then: () -> Unit,
    ) {
        val c = client ?: return
        // Full settings snapshots must reach the core in order. An older reply
        // must never undo a newer optimistic toggle (including off/on/off).
        val revision = ++settingsRevision
        val next = transform(settings)
        settings = next
        startOnHub = hub
        viewModelScope.launch {
            settingsWrites.withLock {
                runCatching { c.saveSettings(next) }
                    .onSuccess {
                        if (hub != null && modePreferences.all[PREF_START_ON_HUB] != hub) {
                            modePreferences.edit().putBoolean(PREF_START_ON_HUB, hub).apply()
                        }
                        applySavedSettings(confirmedSettings, it, publish = revision == settingsRevision)
                        then()
                    }
                    .onFailure {
                        ensureActive()
                        if (revision == settingsRevision) {
                            settings = confirmedSettings
                            startOnHub = modePreferences.all[PREF_START_ON_HUB] as? Boolean
                        }
                        showError(it)
                    }
            }
        }
    }

    /** One tap from a type-3 error to the device's own DEX engine, then [retry] what failed (#747). */
    fun enableLocalT3(retry: () -> Unit) = saveSettings({ it.copy(tvboxLocalT3 = true) }, then = retry)

    private fun applySavedSettings(prev: TvSettings, saved: TvSettings, publish: Boolean = true) {
        confirmedSettings = saved
        if (publish) settings = saved
        if (prev.tvboxLocalT3 != saved.tvboxLocalT3) {
            bridge?.setLocalT3(saved.tvboxLocalT3)
            invalidateMode(Mode.TVBOX)
            refreshSources()
        }
        if (prev.hiddenDouyinChannels != saved.hiddenDouyinChannels) {
            knownChannels.remove(Mode.DOUYIN)
            saved.hiddenDouyinChannels.forEach { feeds.remove(feedKey(Mode.DOUYIN, it)) }
            // Reloading moves off a tab just hidden, to the first one shown.
            if (mode == Mode.DOUYIN) loadChannels(Mode.DOUYIN)
        }
    }

    /** 抖音私信, null while closed (#703). */
    var dm by mutableStateOf<DmUi?>(null)
        private set
    private var dmInboxJob: Job? = null
    private var dmThreadJob: Job? = null

    fun openDms() {
        dm = DmUi()
        loadDmInbox(refresh = false)
    }

    fun refreshDms() = loadDmInbox(refresh = true)

    fun closeDms() {
        dmInboxJob?.cancel()
        dmThreadJob?.cancel()
        dm = null
    }

    /** Reads the inbox; a failed refresh keeps the list on screen and says why. */
    private fun loadDmInbox(refresh: Boolean) {
        val c = client ?: return
        dm = dm?.copy(refreshing = refresh) ?: return
        dmInboxJob?.cancel()
        dmInboxJob = viewModelScope.launch {
            val r = runCatching { c.dmInbox(refresh) }
            val cur = dm ?: return@launch
            val shown = cur.inbox as? Load.Ready
            dm = cur.copy(
                inbox = r.fold({ Load.Ready(it.conversations) }, { shown ?: Load.Failed(errorOf(it)) }),
                refreshing = false,
            )
            if (shown != null) r.exceptionOrNull()?.let(::showError)
        }
    }

    fun openDmThread(conversation: DmConversation) {
        val cur = dm ?: return
        val inbox = (cur.inbox as? Load.Ready)?.let { ready ->
            Load.Ready(ready.value.map { if (it.id == conversation.id) it.copy(unread = 0) else it })
        } ?: cur.inbox
        dm = cur.copy(inbox = inbox, thread = DmThreadUi(conversation))
        loadDmThread(refresh = false)
    }

    fun refreshDmThread() = loadDmThread(refresh = true)

    /** Back to the inbox, which reads what the conversation left (core keeps the last read for a while). */
    fun closeDmThread() {
        dmThreadJob?.cancel()
        dm = dm?.copy(thread = null) ?: return
        loadDmInbox(refresh = false)
    }

    private fun loadDmThread(refresh: Boolean) {
        val c = client ?: return
        val t = dm?.thread ?: return
        dm = dm?.copy(thread = t.copy(refreshing = refresh))
        dmThreadJob?.cancel()
        dmThreadJob = viewModelScope.launch {
            val r = runCatching { c.dmThread(t.conversation.id, refresh) }
            val cur = dm ?: return@launch
            val th = cur.thread?.takeIf { it.conversation.id == t.conversation.id } ?: return@launch
            val shown = th.load as? Load.Ready
            dm = cur.copy(
                thread = th.copy(
                    load = r.fold({ Load.Ready(it) }, { shown ?: Load.Failed(errorOf(it)) }),
                    refreshing = false,
                ),
            )
            if (shown != null) r.exceptionOrNull()?.let(::showError)
        }
    }

    /** 抖音's tabs, hidden ones too, for 设置 to show or hide (#753). */
    var douyinChannelCatalog by mutableStateOf<List<ChannelTab>>(emptyList())
        private set

    fun loadDouyinChannelCatalog() {
        val c = client ?: return
        if (douyinChannelCatalog.isNotEmpty()) return
        viewModelScope.launch {
            runCatching { c.allChannels(Mode.DOUYIN) }.onSuccess { douyinChannelCatalog = it }
        }
    }

    fun toggleDouyinChannel(id: String) {
        val next = toggleHiddenChannel(settings.hiddenDouyinChannels, douyinChannelCatalog.map { it.id }, id)
        if (next == null) {
            showToast("至少保留一个抖音栏目", ToastLevel.WARN)
            return
        }
        updateSettings { it.copy(hiddenDouyinChannels = next) }
    }

    fun toggleModeVisibility(target: Mode) {
        val update = toggleModeVisibility(settings, mode, target, modes)
        if (update.blockedLastVisible) {
            showToast("至少保留一个启用的平台", ToastLevel.WARN)
            return
        }
        // Hiding the core default must not implicitly opt a Hub user into platform launch.
        saveSettings({ update.settings }, hub = startOnHub ?: (settings.defaultMode == Mode.TVBOX)) {}
        update.fallbackActiveMode?.let(::switchActiveModeInBackground)
    }

    private suspend fun refreshAuth() {
        val c = client ?: return
        runCatching { c.authStatus() }.onSuccess {
            if (authInitialized && it != auth) webDavDirty = true
            authInitialized = true
            auth = it
        }
    }

    fun isSignedIn(m: Mode = mode): Boolean = auth.modes[m.id]?.signedIn ?: modeInfo(m).signedIn

    fun accountName(m: Mode = mode): String = auth.modes[m.id]?.account.orEmpty()

    fun startLogin(m: Mode = mode, preferWeb: Boolean = false, searchQuery: String? = null) {
        val c = client ?: return
        if (!modeSupportsQrLogin(m, modeInfo(m))) {
            if (modeSupportsSmsLogin(m, auth.modes[m.id])) {
                startSmsLogin(m)
                return
            }
            closeLogin()
            openPhoneRemote(m)
            return
        }

        closeLogin()
        login = LoginUi(m)
        intent(UiIntent.OpenModal(ModalKind.LOGIN))
        loginJob = viewModelScope.launch {
            val start = runCatching { c.qrStart(m) }.getOrElse {
                if (it is CancellationException) throw it
                login = login?.copy(start = Load.Failed(errorOf(it)))
                return@launch
            }
            var code = start
            val hasCode = code.qrUrl.isNotEmpty() || code.verificationUrl.isNotEmpty()
            login = login?.copy(
                start = Load.Ready(code),
                message = if (hasCode) "等待扫码…" else "正在获取二维码…",
            )
            val deadline = SystemClock.uptimeMillis() + start.expiresInSec * 1000L
            var interval = start.pollIntervalSec.coerceAtLeast(2) * 1_000L
            var consecutiveErrors = 0
            while (SystemClock.uptimeMillis() < deadline) {
                delay(interval)
                if (SystemClock.uptimeMillis() >= deadline) break
                val poll = runCatching { c.qrPoll(m, start.sessionId) }.getOrElse {
                    if (it is CancellationException) throw it
                    consecutiveErrors++
                    val errMsg = errorOf(it).message
                    if (consecutiveErrors >= 3) {
                        login = login?.copy(message = "二维码获取失败：$errMsg", retry = true)
                        return@launch
                    }
                    login = login?.copy(message = "获取二维码重试中（$consecutiveErrors/3）：$errMsg")
                    continue
                }
                consecutiveErrors = 0
                if (poll.slowDown) interval += 5_000
                if (poll.qrUrl.isNotEmpty()) code = code.copy(qrUrl = poll.qrUrl)
                val readyCode = code.qrUrl.isNotEmpty() || code.verificationUrl.isNotEmpty()
                val label = poll.message.ifEmpty {
                    if (!readyCode && poll.status == "waiting") "正在获取二维码…" else pollLabel(poll.status)
                }
                login = login?.copy(start = Load.Ready(code), message = label, retry = poll.dead)
                if (poll.done) {
                    showToast("${modeInfo(m).label} 登录成功 ${poll.account}")
                    refreshAuth()
                    loadModes()
                    invalidateMode(m)
                    closeLogin()
                    return@launch
                }
                if (poll.dead) return@launch
            }
            login = login?.copy(message = "二维码已过期", retry = true)
        }
    }

    private fun pollLabel(status: String) = when (status) {
        "scanned" -> "已扫码，请在手机上确认"
        "waiting" -> "等待扫码…"
        else -> status
    }

    fun startSmsLogin(m: Mode = mode) {
        closeLogin()
        smsLogin = SmsLoginUi(
            mode = m,
            notice = "输入手机号获取官方短信验证码登录，或点下方用手机助手登录",
        )
        intent(UiIntent.OpenModal(ModalKind.LOGIN))
    }

    fun updateSmsMobile(value: String) {
        val cur = smsLogin ?: return
        smsLogin = cur.copy(mobile = value.take(32), error = "", captchaRequired = false)
    }

    fun updateSmsCode(value: String) {
        val cur = smsLogin ?: return
        smsLogin = cur.copy(code = value.filter { it.isDigit() }.take(8), error = "", captchaRequired = false)
    }

    fun sendSmsCode() {
        val c = client ?: return
        val cur = smsLogin ?: return
        if (cur.sending || cur.verifying || cur.cooldownSec > 0) return
        val mobile = cur.mobile.trim()
        if (mobile.isEmpty()) {
            smsLogin = cur.copy(error = "请输入手机号码")
            return
        }
        val m = cur.mode
        smsLogin = cur.copy(sending = true, error = "", captchaRequired = false)
        loginJob?.cancel()
        loginJob = viewModelScope.launch {
            val res = runCatching { c.smsSend(m, mobile) }.getOrElse {
                if (it is CancellationException) throw it
                val latest = smsLogin ?: return@launch
                smsLogin = latest.copy(sending = false, error = errorOf(it).message)
                return@launch
            }
            val latest = smsLogin ?: return@launch
            if (res.retrySeconds > 0) startSmsCooldown(res.retrySeconds)
            if (res.success) {
                val msg = if (res.maskedMobile.isNotEmpty()) {
                    "验证码已发送至 ${res.maskedMobile}，请查收短信"
                } else {
                    res.notice.ifEmpty { "验证码已发送，请查收短信" }
                }
                smsLogin = latest.copy(
                    sending = false,
                    codeSent = true,
                    notice = msg,
                    error = "",
                    captchaRequired = false,
                    cooldownSec = maxOf(latest.cooldownSec, res.retrySeconds),
                )
            } else {
                smsLogin = latest.copy(
                    sending = false,
                    error = res.notice.ifEmpty { "验证码发送失败，请稍后重试" },
                    captchaRequired = res.captchaRequired,
                    cooldownSec = maxOf(latest.cooldownSec, res.retrySeconds),
                )
            }
        }
    }

    fun verifySmsCode() {
        val c = client ?: return
        val cur = smsLogin ?: return
        if (cur.sending || cur.verifying) return
        val code = cur.code.trim()
        if (code.length < 4) {
            smsLogin = cur.copy(error = "请输入 4~8 位数字验证码")
            return
        }
        val m = cur.mode
        smsLogin = cur.copy(verifying = true, error = "", captchaRequired = false)
        loginJob?.cancel()
        loginJob = viewModelScope.launch {
            val res = runCatching { c.smsVerify(m, code) }.getOrElse {
                if (it is CancellationException) throw it
                val latest = smsLogin ?: return@launch
                smsLogin = latest.copy(verifying = false, error = errorOf(it).message)
                return@launch
            }
            val latest = smsLogin ?: return@launch
            if (res.retrySeconds > 0) startSmsCooldown(res.retrySeconds)
            if (res.success) {
                val acct = res.auth?.account.orEmpty()
                showToast("${modeInfo(m).label} 登录成功${if (acct.isNotEmpty()) " $acct" else ""}")
                refreshAuth()
                loadModes()
                invalidateMode(m)
                closeLogin()
            } else {
                smsLogin = latest.copy(
                    verifying = false,
                    code = if (res.errorCode == 1203L) "" else latest.code,
                    error = res.notice.ifEmpty { "验证码校验失败，请重试" },
                    captchaRequired = res.captchaRequired,
                    cooldownSec = maxOf(latest.cooldownSec, res.retrySeconds),
                )
            }
        }
    }

    private fun startSmsCooldown(seconds: Int) {
        if (seconds <= 0) return
        smsCooldownJob?.cancel()
        smsCooldownJob = viewModelScope.launch {
            var remaining = seconds
            while (remaining > 0) {
                val cur = smsLogin ?: break
                smsLogin = cur.copy(cooldownSec = remaining)
                delay(1_000L)
                remaining--
            }
            smsLogin = smsLogin?.copy(cooldownSec = 0)
        }
    }

    fun closeLogin() {
        loginJob?.cancel()
        smsCooldownJob?.cancel()
        login = null
        smsLogin = null
        if ((remote as? RemoteState.Modal)?.kind == ModalKind.LOGIN) intent(UiIntent.CloseModal)
    }

    var accountMode by mutableStateOf(Mode.YOUTUBE)
        private set

    /** The logins [accountMode] keeps, when it keeps several (`AuthModeStatus.multiAccount`). */
    var savedAccounts by mutableStateOf<List<SavedAccount>>(emptyList())
        private set

    fun openAccount(m: Mode) {
        accountMode = m
        savedAccounts = emptyList()
        intent(UiIntent.OpenModal(ModalKind.LOGOUT))
        val c = client ?: return
        if (auth.modes[m.id]?.multiAccount != true) return
        viewModelScope.launch {
            runCatching { c.accounts(m) }.onSuccess { if (accountMode == m) savedAccounts = it }.onFailure(::showError)
        }
    }

    /** Makes a saved login the mode's session; the AuthUpdated event that follows reloads its feeds. */
    fun switchAccount(m: Mode, account: SavedAccount) {
        changeAccount(m, "已切换到 ${account.name}") { it.switchAccount(m, account.id) }
    }

    fun removeAccount(m: Mode, account: SavedAccount) {
        changeAccount(m, "已移除 ${account.name}") { it.removeAccount(m, account.id) }
    }

    private fun changeAccount(m: Mode, done: String, change: suspend (CoreClient) -> List<SavedAccount>) {
        val c = client ?: return
        viewModelScope.launch {
            runCatching { change(c) }.onSuccess { left ->
                savedAccounts = left
                if (left.isEmpty() && (remote as? RemoteState.Modal)?.kind == ModalKind.LOGOUT) closeModal()
                showToast(done)
                refreshAuth()
                loadModes()
                invalidateMode(m)
            }.onFailure(::showError)
        }
    }

    fun logout(m: Mode) {
        val c = client ?: return
        viewModelScope.launch {
            runCatching { c.logout(m) }.onSuccess {
                if ((remote as? RemoteState.Modal)?.kind == ModalKind.LOGOUT) closeModal()
                showToast("已退出 ${m.fallbackLabel}")
                refreshAuth()
                loadModes()
                invalidateMode(m)
            }.onFailure(::showError)
        }
    }

    var phoneRemoteLoginMode by mutableStateOf<Mode?>(null)
        private set

    fun openPhoneRemote(loginMode: Mode? = null) {
        phoneRemoteLoginMode = loginMode
        intent(UiIntent.OpenModal(ModalKind.PHONE_REMOTE))
        refreshRemoteUrl()
    }

    /** The core finds the TV's LAN address again: Wi-Fi may have come up or changed since it started (#306). */
    fun refreshRemoteUrl() {
        val c = client ?: return
        viewModelScope.launch { runCatching { c.health() }.onSuccess { if (it.remoteWebUrl.isNotEmpty()) remoteWebUrl = it.remoteWebUrl } }
    }
    fun closeModal() {
        phoneRemoteLoginMode = null
        dynamicPost = null
        intent(UiIntent.CloseModal)
    }

    // ---------------------------------------------------------------- companion

    internal suspend fun refreshCompanion() {
        val c = client ?: return
        runCatching { c.companionStatus() }.onSuccess { companion = it }
    }

    /** mDNS needs a multicast lock on Android, held only while the core searches. */
    fun discoverCompanions() {
        val c = client ?: return
        peers = Load.Loading
        viewModelScope.launch {
            val appContext = getApplication<Application>().applicationContext
            val wifi = appContext.getSystemService(Context.WIFI_SERVICE) as? WifiManager
            val lock = runCatching { wifi?.createMulticastLock("mydouyin-companion")?.apply { setReferenceCounted(false); acquire() } }.getOrNull()
            try {
                peers = runCatching { c.discoverCompanions() }.fold({ Load.Ready(it) }, { Load.Failed(errorOf(it)) })
            } finally {
                runCatching { lock?.release() }
            }
        }
    }

    fun beginPairing(peer: CompanionPeer) {
        companionManualOpen = false
        pairing = PairUi(peer)
    }
    fun cancelPairing() { pairing = null }
    fun toggleCompanionManual() { companionManualOpen = !companionManualOpen }
    fun closeCompanionManual() { companionManualOpen = false }

    fun pairDigit(d: String) {
        val p = pairing ?: return
        if (p.busy) return
        val code = when (d) {
            "⌫" -> p.code.dropLast(1)
            else -> (p.code + d).take(6)
        }
        pairing = p.copy(code = code, error = "")
        if (code.length == 6) submitPairing()
    }

    private fun submitPairing() {
        val p = pairing ?: return
        val c = client ?: return
        pairing = p.copy(busy = true)
        viewModelScope.launch {
            runCatching { c.pair(PairRequest(p.peer.host, p.peer.port, p.code)) }
                .onSuccess { r ->
                    if (r.paired) {
                        pairing = null
                        showToast("已与「${r.peerName}」配对，正在同步…")
                        runCatching { c.companionSync() }
                        refreshCompanion()
                        refreshAuth()
                        loadModes()
                        invalidateAllModes()
                        refreshSources()
                        val prevSettings = settings
                        runCatching { c.settings() }.onSuccess { applySavedSettings(prevSettings, it) }
                    } else {
                        pairing = p.copy(code = "", busy = false, error = "配对码不对，请看电脑上的 6 位数字")
                    }
                }
                .onFailure { pairing = p.copy(code = "", busy = false, error = errorOf(it).message) }
        }
    }

    fun syncCompanion() {
        val c = client ?: return
        viewModelScope.launch {
            runCatching { c.companionSync() }.onSuccess {
                showToast("已同步桌面配置、登录与观看记录")
                refreshCompanion()
                refreshAuth()
                loadModes()
                invalidateAllModes()
                refreshSources()
                val prevSettings = settings
                runCatching { c.settings() }.onSuccess { applySavedSettings(prevSettings, it) }
            }.onFailure(::showError)
        }
    }

    var webdav by mutableStateOf(WebDavView())
        private set

    /** The WebDAV action running: "test", "upload" or "restore"; "" for none. */
    var webdavBusy by mutableStateOf("")
        private set

    fun loadWebDav() {
        val c = client ?: return
        viewModelScope.launch { runCatching { c.webdav() }.onSuccess { webdav = it } }
    }

    /** Saves [patch], then runs [action] on the WebDAV folder (#779). */
    fun runWebDav(action: String, patch: WebDavPatch) {
        val c = client ?: return
        if (webdavBusy.isNotEmpty()) return
        webdavBusy = action
        viewModelScope.launch {
            runCatching {
                webdav = c.saveWebDav(patch)
                when (action) {
                    "test" -> c.webdavTest().let { "WebDAV 连接正常" }
                    "upload" -> "已加密上传登录账号到 WebDAV（云端共 ${c.webdavUpload().logins} 个登录文件）".also { webDavDirty = false }
                    else -> {
                        val n = c.webdavRestore().logins
                        refreshAuth()
                        loadModes()
                        invalidateAllModes()
                        webDavDirty = false
                        "已从 WebDAV 恢复 $n 个登录文件"
                    }
                }
            }.onSuccess { showToast(it) }.onFailure(::showError)
            webdavBusy = ""
        }
    }

    fun activateCompanion(peerId: String, fallbackName: String = "") {
        val c = client ?: return
        viewModelScope.launch {
            runCatching { c.activateCompanion(peerId) }.onSuccess { res ->
                val name = res.peerName.ifEmpty { fallbackName.ifEmpty { res.peerId } }
                val msg = if (res.appliedSnapshot && !res.online) {
                    "已切换至 ${name}（离线配置已生效）"
                } else {
                    "已切换至 $name"
                }
                showToast(msg)
                refreshCompanion()
                refreshAuth()
                loadModes()
                invalidateAllModes()
                refreshSources()
                val prevSettings = settings
                runCatching { c.settings() }.onSuccess { applySavedSettings(prevSettings, it) }
            }.onFailure(::showError)
        }
    }

    fun removeSavedCompanion(peerId: String) {
        val c = client ?: return
        viewModelScope.launch {
            runCatching { c.removeSavedCompanion(peerId) }.onSuccess {
                showToast("已移除该客厅伴侣记录")
                refreshCompanion()
            }.onFailure(::showError)
        }
    }

    fun unpairCompanion() {
        val c = client ?: return
        viewModelScope.launch {
            runCatching { c.unpair() }.onSuccess { showToast("已断开当前客厅伴侣连接"); refreshCompanion() }.onFailure(::showError)
        }
    }

    // ---------------------------------------------------------------- MyFanqie reader

    var reader by mutableStateOf<ReaderUi?>(null)
        private set
    var readerToc by mutableStateOf<ReaderTocUi?>(null)
        private set
    private val readerPrefs = app.getSharedPreferences("reader", Context.MODE_PRIVATE)
    var readerPaperTheme by mutableStateOf(loadReaderPaperTheme(readerPrefs))
        private set

    fun selectReaderPaperTheme(theme: dev.margbug.mydouyin.tv.ui.designsystem.ReaderPaperTheme) {
        readerPaperTheme = saveReaderPaperTheme(readerPrefs, theme)
    }
    var readerFontSp by mutableIntStateOf(loadReaderFontSp(readerPrefs, isTv))
        private set
    var readerWidth by mutableStateOf(loadReaderWidth(readerPrefs))
        private set
    var readerMode by mutableStateOf(loadReaderMode(readerPrefs))
        private set
    var readerLineHeight by mutableStateOf(loadReaderLineHeight(readerPrefs))
        private set
    var readerPageTransition by mutableStateOf(loadReaderPageTransition(readerPrefs))
        private set
    var readerAntiMistouch by mutableStateOf(loadReaderAntiMistouch(readerPrefs))
        private set
    var readerAutoScrollSpeed by mutableStateOf(loadReaderAutoScrollSpeed(readerPrefs))
        private set
    private val _readerPages = MutableSharedFlow<Int>(extraBufferCapacity = 8)
    /** Page turns for the reader to step; at a chapter's end it calls [turnChapter]. */
    val readerPages: SharedFlow<Int> = _readerPages
    /** Live reading anchor `(paragraphIndex, charOffset)` preserved across typography/mode changes. */
    var readerAnchor by mutableStateOf(ReaderAnchor())
        private set
    private var readerSaveJob: Job? = null
    private var readerNext: ReadChapter? = null

    /** Opens [book] at [itemId], or where it was left when empty. */
    fun openReader(book: MediaCard, itemId: String = "") {
        if (readerToc?.bookId != book.id) readerToc = null
        intent(UiIntent.OpenReader)
        loadChapter(book, itemId, atEnd = false)
    }

    private fun loadChapter(book: MediaCard, itemId: String, atEnd: Boolean) {
        val c = client ?: return
        val gen = (reader?.gen ?: 0) + 1
        val ready = readerNext?.takeIf { itemId.isNotEmpty() && it.itemId == itemId }
        readerNext = null
        if (ready != null) return showChapter(book, ready, atEnd, gen)
        reader = ReaderUi(book, Load.Loading, gen = gen)
        viewModelScope.launch {
            val r = runCatching { c.readChapter(book.id, itemId) }
            if (reader?.gen != gen) return@launch
            r.fold({ showChapter(book, it, atEnd, gen) }, { reader = ReaderUi(book, Load.Failed(errorOf(it)), gen = gen) })
        }
    }

    private fun showChapter(book: MediaCard, ch: ReadChapter, atEnd: Boolean, gen: Int) {
        val startParagraph = if (atEnd) ch.paragraphs.lastIndex.coerceAtLeast(0) else ch.paragraph
        val startChar = if (atEnd) 0 else loadReaderCharOffset(readerPrefs, book.id, ch.itemId, startParagraph)
        readerAnchor = ReaderAnchor(startParagraph, startChar)
        reader = ReaderUi(
            book = book,
            chapter = Load.Ready(ch),
            top = if (atEnd) READER_AT_END else startParagraph,
            topCharOffset = startChar,
            gen = gen,
        )
        saveReading()
        if (ch.nextId.isEmpty()) return
        val c = client ?: return
        viewModelScope.launch {
            val next = runCatching { c.readChapter(book.id, ch.nextId) }.getOrNull()
            if (reader?.gen == gen) readerNext = next
        }
    }

    /** A page turn from the remote or a tap; a chapter that failed to load loads again. */
    fun turnPage(delta: Int) {
        val r = reader ?: return
        when (r.chapter) {
            is Load.Ready -> _readerPages.tryEmit(delta)
            is Load.Failed -> loadChapter(r.book, "", atEnd = false)
            Load.Loading -> Unit
        }
    }

    /** Past either end of a chapter: the next one from its top, the previous from its last page. */
    fun turnChapter(delta: Int, atEnd: Boolean = delta < 0) {
        val r = reader ?: return
        val ch = r.chapter.valueOrNull ?: return
        val id = if (delta > 0) ch.nextId else ch.prevId
        if (id.isEmpty()) return showToast(if (delta > 0) "已经是最后一章了" else "已经是第一章了")
        loadChapter(r.book, id, atEnd)
    }

    /** Opens the in-reader vertical TOC drawer without closing the reader (#481). */
    fun openReaderToc() {
        val book = reader?.book ?: return
        intent(UiIntent.OpenReaderToc)
        val existing = readerToc
        if (existing != null && existing.bookId == book.id && existing.load is Load.Ready) return
        val cachedEpisodes = detail?.takeIf { it.card.id == book.id }
            ?.load?.valueOrNull
            ?.routes?.firstOrNull()?.episodes
        if (!cachedEpisodes.isNullOrEmpty()) {
            readerToc = ReaderTocUi(bookId = book.id, load = Load.Ready(cachedEpisodes))
            return
        }
        fetchReaderToc(book)
    }

    fun reloadReaderToc() {
        val book = reader?.book ?: return
        fetchReaderToc(book)
    }

    private fun fetchReaderToc(book: MediaCard) {
        val c = client ?: return
        val prev = readerToc?.takeIf { it.bookId == book.id }
        readerToc = (prev ?: ReaderTocUi(bookId = book.id)).copy(load = Load.Loading)
        viewModelScope.launch {
            val r = runCatching { c.detail(book.copy(source = Mode.FANQIE)) }
            if (reader?.book?.id != book.id) return@launch
            val cur = readerToc?.takeIf { it.bookId == book.id } ?: ReaderTocUi(bookId = book.id)
            readerToc = r.fold(
                { det -> cur.copy(load = Load.Ready(det.routes.firstOrNull()?.episodes.orEmpty())) },
                { cur.copy(load = Load.Failed(errorOf(it))) },
            )
        }
    }

    fun toggleReaderTocOrder() {
        val cur = readerToc ?: return
        readerToc = cur.copy(reversed = !cur.reversed, hasManualScroll = false, firstVisibleIndex = 0, firstVisibleOffset = 0)
    }

    fun onReaderTocScrolled(firstVisibleIndex: Int, firstVisibleOffset: Int) {
        val cur = readerToc ?: return
        if (cur.hasManualScroll && cur.firstVisibleIndex == firstVisibleIndex && cur.firstVisibleOffset == firstVisibleOffset) return
        readerToc = cur.copy(
            firstVisibleIndex = firstVisibleIndex.coerceAtLeast(0),
            firstVisibleOffset = firstVisibleOffset.coerceAtLeast(0),
            hasManualScroll = true,
        )
    }

    fun resetReaderTocScroll() {
        val cur = readerToc ?: return
        readerToc = cur.copy(hasManualScroll = false)
    }

    fun openReaderChapter(itemId: String) {
        val r = reader ?: return
        intent(UiIntent.CloseReaderToc)
        if (itemId.isEmpty() || itemId == r.chapter.valueOrNull?.itemId) return
        loadChapter(r.book, itemId, atEnd = false)
    }

    /** 目录 in the reader's panel: opens the in-reader vertical TOC drawer. */
    fun readerContents() = openReaderToc()

    /** The reader settled on [paragraph] + [charOffset]; saved once it rests 1.5 s. */
    fun onReaderAt(paragraph: Int, charOffset: Int = 0) {
        val next = ReaderAnchor(paragraph.coerceAtLeast(0), charOffset.coerceAtLeast(0))
        if (next == readerAnchor) return
        readerAnchor = next
        readerSaveJob?.cancel()
        readerSaveJob = viewModelScope.launch {
            delay(1_500)
            saveReading()
        }
    }

    private fun saveReading(): Job? {
        readerSaveJob?.cancel()
        val ch = reader?.chapter?.valueOrNull ?: return null
        val anchor = readerAnchor
        saveReaderAnchor(readerPrefs, ch.bookId, ch.itemId, anchor)
        val c = client ?: return null
        val p = ReadProgress(ch.bookId, ch.itemId, anchor.paragraphIndex)
        return viewModelScope.launch { runCatching { c.saveReadProgress(p) } }
    }

    fun setReaderFont(delta: Int) {
        readerFontSp = saveReaderFontSp(readerPrefs, readerFontSp, delta, isTv)
    }

    fun selectReaderWidth(width: ReaderWidth) {
        readerWidth = saveReaderWidth(readerPrefs, width)
    }

    fun selectReaderMode(mode: ReaderMode) {
        readerMode = saveReaderMode(readerPrefs, mode)
    }

    fun selectReaderLineHeight(lineHeight: ReaderLineHeight) {
        readerLineHeight = saveReaderLineHeight(readerPrefs, lineHeight)
    }

    fun selectReaderPageTransition(transition: ReaderPageTransition) {
        readerPageTransition = saveReaderPageTransition(readerPrefs, transition)
    }

    fun selectReaderAntiMistouch(enabled: Boolean) {
        readerAntiMistouch = saveReaderAntiMistouch(readerPrefs, enabled)
    }

    fun selectReaderAutoScrollSpeed(speed: ReaderAutoScrollSpeed) {
        readerAutoScrollSpeed = saveReaderAutoScrollSpeed(readerPrefs, speed)
    }

    /** Leaving the reader: once the place is saved, the detail page and the shelves show it. */
    private fun closeReader() {
        val book = reader?.book
        val saved = saveReading()
        reader = null
        readerToc = null
        readerNext = null
        viewModelScope.launch {
            saved?.join()
            invalidateMode(Mode.FANQIE)
            refreshHistory()
            val d = detail
            if (book != null && d != null && d.card.id == book.id) fetchDetail(d.card)
        }
    }

    // ---------------------------------------------------------------- MyTV sources, disks, live

    private var sourcesJob: Job? = null

    fun refreshSources() = fetchSources(keepOnError = false)

    private fun fetchSources(keepOnError: Boolean) {
        val c = client ?: return
        sourcesJob?.cancel()
        sourcesJob = viewModelScope.launch {
            val result = runCatching { c.tvboxSources() }
            ensureActive()
            result.onSuccess { sources = Load.Ready(it) }.onFailure {
                if (keepOnError) showError(it) else sources = Load.Failed(errorOf(it))
            }
        }
    }

    fun addSource(
        kind: String,
        name: String,
        url: String,
        userAgent: String = "",
        onError: (String) -> Unit = ::showErrorMessage,
        onDone: () -> Unit = {},
    ) {
        val c = client ?: return
        val cleanUrl = url.trim()
        if (cleanUrl.isEmpty()) {
            onError("请填写片源地址")
            return
        }
        viewModelScope.launch {
            runCatching {
                c.addSource(
                    AddSourceRequest(
                        kind = kind,
                        name = name.trim(),
                        url = cleanUrl,
                        userAgent = userAgent.trim(),
                    ),
                )
            }.onSuccess { res ->
                showToast("已添加 ${res.name.ifEmpty { cleanUrl }}")
                refreshSources()
                invalidateMode(Mode.TVBOX)
                if (kind == "sub") loadChannels(Mode.TVBOX)
                if (kind == "live") refreshLiveGroups()
                onDone()
            }.onFailure { err ->
                val detail = errorOf(err)
                onError(detail.message)
                showToast(detail.message, ToastLevel.ERROR)
            }
        }
    }

    private fun showErrorMessage(message: String) {
        if (message.isNotEmpty()) showToast(message, ToastLevel.ERROR)
    }

    fun activateSource(id: String) {
        val c = client ?: return
        viewModelScope.launch {
            runCatching { c.activateSource(id) }.onSuccess {
                showToast("已切换片源")
                refreshSources()
                invalidateMode(Mode.TVBOX)
                loadChannels(Mode.TVBOX)
            }.onFailure(::showError)
        }
    }

    var deletingSource by mutableStateOf(false)
        private set

    fun deleteSource(
        group: SourceGroup,
        entry: SourceEntry,
        onError: (String) -> Unit = ::showErrorMessage,
        onDone: () -> Unit,
    ) {
        if (deletingSource) return
        val c = client ?: return onError("服务未连接")
        val current = sources.valueOrNull ?: return onError("请重新选择片源")
        // Disk entries carry a protocol (e.g. webdav), not the DELETE collection.
        if (entry.id.isBlank() || entry.fromSub ||
            group.entries(current).singleOrNull { it.id == entry.id && !it.fromSub } != entry
        ) return onError("片源已变化，请重新选择")
        deletingSource = true
        viewModelScope.launch {
            try {
                val result = runCatching { c.deleteSource(entry.id, group.kind) }
                ensureActive()
                result.onFailure { onError(errorOf(it).message) }.onSuccess {
                    // A slow or failed follow-up GET must not bring back the deleted card.
                    val latest = sources.valueOrNull ?: current
                    sources = Load.Ready(group.without(latest, entry))
                    onDone()
                    showToast("已删除")
                    fetchSources(keepOnError = true)
                    if (group == SourceGroup.SUB && mode == Mode.TVBOX) loadChannels(Mode.TVBOX)
                    if (group != SourceGroup.DISK) refreshLiveGroups()
                }
            } finally {
                deletingSource = false
            }
        }
    }

    fun openDisk(sourceId: String, name: String) {
        disk = DiskUi(sourceId, name)
        listDisk()
    }

    fun diskEnter(entry: DiskEntry) {
        val d = disk ?: return
        if (entry.isDir) {
            disk = d.copy(path = d.path + entry.path, entries = Load.Loading)
            listDisk()
        } else if (entry.isVideo && entry.id.isNotEmpty()) {
            restoreFocusKey = lastFocusKey
            playOrigin = MediaCard(source = Mode.TVBOX, id = entry.id, title = entry.name, cover = entry.cover)
            play(PlayRequest(Mode.TVBOX, entry.id), live = false)
        }
    }

    /** Back inside the disk browser goes up one folder; false at the root. */
    fun diskUp(): Boolean {
        val d = disk ?: return false
        if (d.path.size <= 1) {
            disk = null
            return true
        }
        disk = d.copy(path = d.path.dropLast(1), entries = Load.Loading)
        listDisk()
        return true
    }

    internal fun listDisk() {
        val d = disk ?: return
        val c = client ?: return
        viewModelScope.launch {
            val r = runCatching { c.diskList(d.sourceId, d.path.last()) }
            if (disk === d) disk = disk?.copy(entries = r.fold({ Load.Ready(it) }, { Load.Failed(errorOf(it)) }))
        }
    }

    fun refreshLiveGroups() {
        val c = client ?: return
        viewModelScope.launch { liveGroups = runCatching { c.liveGroups() }.fold({ Load.Ready(it) }, { Load.Failed(errorOf(it)) }) }
    }

    // ---------------------------------------------------------------- lifecycle

    fun onStart() {
        activityStopped = false
        restartCatalogs()
        val wasStopped = playbackStopped
        playbackStopped = false
        if (sleepTimer.state.isExpired) return
        val target = pendingPlay
        if (target != null) {
            if (wasStopped) resolve(target.request, target.startAtSec, target.playWhenReady, target.autoAdvance, target.beforeOpen)
            return
        }
        val reopen = playback.reopenRequestAfterSuspend()
        if (reopen != null) {
            resolve(reopen.first, reopen.second, playWhenReady = playback.resumePlaying)
        } else {
            playback.resume()
        }
    }

    fun onPictureInPictureChanged(active: Boolean) {
        playback.inPictureInPicture = active
        // Some devices deliver the PiP exit callback after onStop.
        if (!active && activityStopped && !playbackStopped) onStop()
    }

    fun onStop() {
        activityStopped = true
        cancelCatalogWarmup()
        playbackStopped = !playback.shouldKeepAliveOnSuspend()
        if (playbackStopped) {
            // Cancel the worker only. A fresh resolve owns the target after onStart.
            resolveJob?.cancel()
            clearPrefetched()
        }
        playback.suspend()
        if (playbackStopped) bridge?.releaseSpiderNow()
    }

    /** 上一个 / 下一个 in the background-playback notification act as the media keys would in the player. */
    private fun skipFromNotification(step: Int) {
        val key = if (step > 0) RemoteKey.NEXT else RemoteKey.PREVIOUS
        onKey(KeyInput(key, KeyPhase.DOWN))
        onKey(KeyInput(key, KeyPhase.UP))
    }

    fun trimMemory(level: Int) {
        viewModelScope.launch(Dispatchers.IO) {
            CoreRuntime.trimMemory(level)
            client?.evictIdleConnections()
            CoverImages.evictIdleConnections()
        }
        if (level >= ComponentCallbacks2.TRIM_MEMORY_RUNNING_LOW) {
            bridge?.releaseSpiderNow()
            cancelCatalogWarmup()
            stagedHistory = null
            if (page != Page.SETTINGS) disk = null
            if (channelId != "live") liveGroups = Load.Loading
            if (page != Page.SEARCH && search.submission != null) {
                search = search.copy(submission = null, editingResults = false)
            }
            if (!isPlayerRemoteState(remote)) {
                commentsJob?.cancel()
                comments = null
                relatedWorksJob?.cancel()
                relatedWorks = null
                relatedWorksForId = null
            }
        }
        val plan = planMemoryTrim(level)
        if (plan.clearPrefetched) clearPrefetched()
        when (plan.imageCache) {
            ImageTrimAction.NONE -> Unit
            ImageTrimAction.HALF -> imageLoader?.memoryCache?.let { mc -> mc.trimToSize(mc.size / 2) }
            ImageTrimAction.CLEAR -> imageLoader?.memoryCache?.clear()
        }
        if (plan.evictInactiveModes || plan.evictInactiveChannels) {
            val activeKey = channelId?.let { feedKey(mode, it) }
            val creatorKey = creator?.let { feedKey(it.source, it.channel) }
            val evict = feedKeysToEvict(
                keys = feeds.keys,
                activeMode = mode,
                activeFeedKey = activeKey,
                playingFeedKey = playbackQueue?.feedKey,
                evictInactiveChannels = plan.evictInactiveChannels,
            ).filterNot { it == subscriptionFeedKey || it == creatorKey }
            val evictedSet = evict.toHashSet()
            evict.forEach { k ->
                feeds.remove(k)
                feedAccessOrder.remove(k)
                reusedFeeds.remove(k)
            }
            val focused = focusedTarget as? FocusedTarget.Card
            if (focused != null && focused.feedKey in evictedSet) {
                focusedTarget = FocusedTarget.ContentOther
            }
        }
    }

    override fun onCleared() {
        cancelCatalogWarmup()
        hongguoCloudSyncJob?.cancel()
        sleepTimer.clear()
        playback.close()
        MediaDiskCache.release()
        imageLoader?.shutdown()
        imageLoader = null
        eventsJob?.cancel()
        eventsJob = null
        bridge?.stop()
        CoreRuntime.stop()
    }

    companion object {
        internal const val HONGGUO_CLOUD_SYNC_DEBOUNCE_MS = 45_000L
        private const val MAX_CACHED_FEEDS = 16
        private const val MAX_CACHED_FEEDS_32BIT = 8

        private fun maxCachedFeeds(): Int =
            if (runCatching { android.os.Process.is64Bit() }.getOrDefault(true)) MAX_CACHED_FEEDS else MAX_CACHED_FEEDS_32BIT
    }
}

/** Modes that support platform search (built-ins plus plugins declaring search / ai_search or open capabilities). */
internal fun modeSupportsSearch(mode: Mode, info: ModeInfo? = null): Boolean {
    if (info?.isPlugin == true || mode !in Mode.entries) {
        val caps = info?.capabilities.orEmpty()
        return caps.isEmpty() || caps.any { it.equals("search", ignoreCase = true) || it.equals("ai_search", ignoreCase = true) }
    }
    return true
}

internal fun modeSearchButtonLabel(info: ModeInfo): String = "搜索${info.label}"

/** Modes with a direct QR / device-code login flow on TV; others use phone cookie import or companion sync. */
internal fun modeSupportsQrLogin(mode: Mode, info: ModeInfo? = null): Boolean {
    if (mode == Mode.TVBOX || mode == Mode.LIVE || mode == Mode.TIKTOK || mode == Mode.FANQIE || mode == Mode.DONGPIAN) {
        return false
    }
    if (info?.isPlugin == true || mode !in Mode.entries) {
        return info?.capabilities?.any { it.equals("qr_auth", ignoreCase = true) } == true
    }
    return true
}

/** Modes supporting native mobile SMS verification login (/auth/{mode}/sms/send + verify). */
internal fun modeSupportsSmsLogin(mode: Mode, auth: AuthModeStatus? = null): Boolean =
    auth?.canSms == true || mode == Mode.FANQIE || mode == Mode.HONGGUO

private const val UPDATE_STALE_MS = 2 * 60 * 1000L

internal enum class ImageTrimAction { NONE, HALF, CLEAR }

internal data class MemoryTrimPlan(
    val imageCache: ImageTrimAction,
    val clearPrefetched: Boolean,
    val evictInactiveModes: Boolean,
    val evictInactiveChannels: Boolean,
)

/**
 * Maps Android `ComponentCallbacks2` levels to concrete cache drops. Note that foreground pressure
 * constants (`TRIM_MEMORY_RUNNING_LOW = 10`, `TRIM_MEMORY_RUNNING_CRITICAL = 15`) sit numerically
 * below `TRIM_MEMORY_UI_HIDDEN = 20`, so a plain `>= UI_HIDDEN` check misses foreground OOM pressure.
 */
@Suppress("DEPRECATION")
internal fun planMemoryTrim(level: Int): MemoryTrimPlan = when {
    level >= ComponentCallbacks2.TRIM_MEMORY_RUNNING_CRITICAL -> MemoryTrimPlan(
        imageCache = ImageTrimAction.CLEAR,
        clearPrefetched = true,
        evictInactiveModes = true,
        evictInactiveChannels = true,
    )
    level >= ComponentCallbacks2.TRIM_MEMORY_RUNNING_LOW -> MemoryTrimPlan(
        imageCache = ImageTrimAction.HALF,
        clearPrefetched = true,
        evictInactiveModes = true,
        evictInactiveChannels = false,
    )
    else -> MemoryTrimPlan(
        imageCache = ImageTrimAction.NONE,
        clearPrefetched = false,
        evictInactiveModes = false,
        evictInactiveChannels = false,
    )
}

internal fun feedKeysToEvict(
    keys: Set<String>,
    activeMode: Mode,
    activeFeedKey: String?,
    playingFeedKey: String?,
    evictInactiveChannels: Boolean,
): List<String> {
    val activePrefix = "${activeMode.id}/"
    return keys.filter { key ->
        if (key == activeFeedKey || key == playingFeedKey) {
            false
        } else if (evictInactiveChannels) {
            true
        } else {
            !key.startsWith(activePrefix)
        }
    }
}

private fun List<MediaCard>.rankedAfter(offset: Int) = mapIndexed { i, card ->
    val badge = "TOP ${offset + i + 1}"
    if (card.badge.startsWith("TOP ") && card.badge != badge) card.copy(badge = badge) else card
}

/** Keep current ranks and cursor. Fill missing IDs from the same account and filter only. */
internal fun FeedPage.withCatalogTail(cached: FeedPage?): FeedPage {
    if (cached == null || items.isEmpty() || positionKey.isEmpty() || positionKey != cached.positionKey || items.size >= CARD_LIMIT) return this
    val ranks = if (items.first().badge == "TOP 1") items.mapTo(mutableSetOf()) { it.badge } else emptySet()
    val extra = items.cardWindow().fresh(cached.items.filter { it.badge !in ranks && !it.isLive && it.source == items.first().source }).take(CARD_LIMIT - items.size)
    if (extra.isEmpty()) return this
    val tail = if (ranks.isNotEmpty() && items.first().source == Mode.HONGGUO) extra.rankedAfter(items.size) else extra
    return copy(items = items + tail)
}

/** Only live cursors may paginate. */
internal fun FeedPage.preservingOrder(preview: FeedPage?, keepRows: Boolean = false): FeedPage {
    if (preview == null) return this
    if (items.firstOrNull()?.badge == "TOP 1") return if (keepRows) withCatalogTail(preview) else this
    fun ordered(rows: List<MediaCard>, old: List<MediaCard>): List<MediaCard> {
        if (old.isEmpty()) return rows
        val ranks = old.withIndex().associate { it.value.pageId() to it.index }
        return rows.sortedBy { ranks[it.pageId()] ?: Int.MAX_VALUE }
    }
    val previous = preview.shelves.associateBy { it.id }
    return copy(
        items = if (keepRows && positionKey.isNotEmpty() && positionKey == preview.positionKey) {
            val updated = items.associateBy { it.pageId() }
            (preview.items.map { updated[it.pageId()] ?: it } + items).distinctBy { it.pageId() }.take(CARD_LIMIT)
        } else ordered(items, preview.items),
        shelves = shelves.map { shelf ->
            shelf.copy(items = ordered(shelf.items, previous[shelf.id]?.items.orEmpty()))
        },
    )
}
