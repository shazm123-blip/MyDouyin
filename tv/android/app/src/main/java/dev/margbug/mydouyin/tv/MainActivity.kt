package dev.margbug.mydouyin.tv

import android.app.PictureInPictureParams
import android.content.Intent
import android.content.pm.ActivityInfo
import android.content.res.Configuration
import android.graphics.Color
import android.os.Bundle
import android.os.SystemClock
import android.util.Rational
import android.view.KeyEvent
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.compose.BackHandler
import androidx.activity.compose.setContent
import androidx.activity.viewModels
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.lifecycle.lifecycleScope
import dev.margbug.mydouyin.tv.player.WatchNextManager
import dev.margbug.mydouyin.tv.remote.KeyInput
import dev.margbug.mydouyin.tv.remote.KeyPhase
import dev.margbug.mydouyin.tv.remote.KeyRepeatFilter
import dev.margbug.mydouyin.tv.remote.RemoteKey
import dev.margbug.mydouyin.tv.remote.RemoteState
import dev.margbug.mydouyin.tv.ui.AppRoot
import dev.margbug.mydouyin.tv.ui.AppViewModel
import dev.margbug.mydouyin.tv.ui.LocalEnterPip
import dev.margbug.mydouyin.tv.ui.shouldKeepScreenOn
import kotlinx.coroutines.launch

class MainActivity : ComponentActivity() {
    private val vm: AppViewModel by viewModels()

    /** Key codes whose DOWN the state machine took; their UP must not reach Compose or onBackPressed. */
    private val swallowed = HashSet<Pair<Int, Int>>()

    /** Some TV remotes send duplicate presses within 50ms: see [KeyRepeatFilter]. */
    private val filters = mutableMapOf<Int, KeyRepeatFilter>()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        requestedOrientation = ActivityInfo.SCREEN_ORIENTATION_LANDSCAPE
        window.decorView.setBackgroundColor(Color.BLACK)
        WatchNextManager.parseDeepLink(intent)?.let(vm::openWatchNext)
        setContent {
            val keepScreenOn = shouldKeepScreenOnForPlayer(
                sleepExpired = vm.sleepTimer.isExpired,
                remote = vm.remote,
                isPlaying = vm.playback.isPlaying,
                buffering = vm.playback.buffering,
            )
            LaunchedEffect(keepScreenOn) {
                if (keepScreenOn) {
                    window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
                } else {
                    window.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
                }
            }
            CompositionLocalProvider(LocalEnterPip provides ::enterTvPictureInPicture) {
                BackHandler {
                    vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.DOWN))
                    vm.onKey(KeyInput(RemoteKey.BACK, KeyPhase.UP))
                }
                AppRoot(vm)
            }
        }
        lifecycleScope.launch { vm.exitRequests.collect { finish() } }
        lifecycleScope.launch {
            vm.injectKeys.collect { name ->
                val code = PHONE_KEYS[name] ?: return@collect
                val t = SystemClock.uptimeMillis()
                dispatchKeyEvent(KeyEvent(t, t, KeyEvent.ACTION_DOWN, code, 0))
                dispatchKeyEvent(KeyEvent(t, t, KeyEvent.ACTION_UP, code, 0))
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        WatchNextManager.parseDeepLink(intent)?.let(vm::openWatchNext)
    }

    private fun enterTvPictureInPicture() {
        val aspect = vm.playback.videoAspect.takeIf { it.isFinite() && it > 0f } ?: (16f / 9f)
        val ratio = if (aspect < 1f) Rational(9, 16) else Rational(16, 9)
        runCatching {
            val params = PictureInPictureParams.Builder()
                .apply {
                    if (android.os.Build.VERSION.SDK_INT >= 31) {
                        setAutoEnterEnabled(false)
                        setSeamlessResizeEnabled(true)
                    }
                }
                .setAspectRatio(ratio)
                .build()
            vm.playback.inPictureInPicture = true
            if (!enterPictureInPictureMode(params)) {
                vm.playback.inPictureInPicture = false
            }
        }.onFailure {
            vm.playback.inPictureInPicture = false
        }
    }

    override fun onPictureInPictureModeChanged(isInPictureInPictureMode: Boolean, newConfig: Configuration) {
        super.onPictureInPictureModeChanged(isInPictureInPictureMode, newConfig)
        vm.onPictureInPictureChanged(isInPictureInPictureMode)
    }

    /** Every remote key passes the state machine first; what it does not consume goes to Compose focus. */
    // AndroidX marks the platform Activity override restricted. Unhandled events
    // must still reach ComponentActivity for Compose focus and keyboard shortcuts.
    @android.annotation.SuppressLint("RestrictedApi")
    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        val code = event.keyCode
        val press = event.deviceId to code
        val repeats = filters.getOrPut(event.deviceId) { KeyRepeatFilter(DUP_WINDOW_MS) }
        val digit = when (code) {
            in KeyEvent.KEYCODE_0..KeyEvent.KEYCODE_9 -> code - KeyEvent.KEYCODE_0
            in KeyEvent.KEYCODE_NUMPAD_0..KeyEvent.KEYCODE_NUMPAD_9 -> code - KeyEvent.KEYCODE_NUMPAD_0
            else -> null
        }
        if (digit != null) {
            when (event.action) {
                KeyEvent.ACTION_DOWN -> {
                    if (event.repeatCount > 0 || press in swallowed) {
                        return press in swallowed || super.dispatchKeyEvent(event)
                    }
                    if (repeats.dropDown(code, event.eventTime) || vm.onDigit(digit.toString())) {
                        swallowed += press
                        return true
                    }
                }
                KeyEvent.ACTION_UP -> if (swallowed.remove(press)) {
                    repeats.dropUp(code, event.eventTime)
                    return true
                }
            }
            return super.dispatchKeyEvent(event)
        }
        val key = remoteKeyOf(code) ?: return super.dispatchKeyEvent(event)
        if (event.action == KeyEvent.ACTION_DOWN && event.repeatCount == 0 && repeats.dropDown(code, event.eventTime)) return true
        if (event.action == KeyEvent.ACTION_DOWN && event.repeatCount > 0 && repeats.isDropping(code)) return true
        if (event.action == KeyEvent.ACTION_UP && repeats.dropUp(code, event.eventTime)) return true
        when (event.action) {
            KeyEvent.ACTION_DOWN -> {
                // Holding Back or Menu must never cascade-exit the app or flicker menus on key repeat.
                if (event.repeatCount > 0 && (key == RemoteKey.BACK || key == RemoteKey.MENU)) {
                    return true
                }
                val heldByStateMachine = event.repeatCount > 0 && press in swallowed
                if (vm.onKey(KeyInput(key, KeyPhase.DOWN, event.repeatCount)) || heldByStateMachine) {
                    swallowed += press
                    return true
                }
                swallowed -= press
            }
            KeyEvent.ACTION_UP -> if (swallowed.remove(press)) {
                vm.onKey(KeyInput(key, KeyPhase.UP))
                return true
            }
        }
        return super.dispatchKeyEvent(event)
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (!hasFocus) {
            filters.clear()
            swallowed.clear()
            vm.cancelHeldKeys()
        }
    }

    override fun onStart() {
        super.onStart()
        vm.playback.startAudioCapabilitiesMonitor()
        vm.onStart()
    }

    override fun onResume() {
        super.onResume()
        vm.onResumed()
    }

    override fun onStop() {
        vm.playback.stopAudioCapabilitiesMonitor()
        vm.onAppBackgrounded()
        super.onStop()
    }

    @Deprecated("Deprecated in Java")
    override fun onTrimMemory(level: Int) {
        super.onTrimMemory(level)
        vm.trimMemory(level)
    }

    companion object {
        /** `remote.key` names from the phone remote page (contract §6). */
        val PHONE_KEYS = mapOf(
            "up" to KeyEvent.KEYCODE_DPAD_UP,
            "down" to KeyEvent.KEYCODE_DPAD_DOWN,
            "left" to KeyEvent.KEYCODE_DPAD_LEFT,
            "right" to KeyEvent.KEYCODE_DPAD_RIGHT,
            "ok" to KeyEvent.KEYCODE_DPAD_CENTER,
            "back" to KeyEvent.KEYCODE_BACK,
            "menu" to KeyEvent.KEYCODE_MENU,
            "play_pause" to KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE,
        )

        private const val DUP_WINDOW_MS = 50L

        fun remoteKeyOf(code: Int): RemoteKey? = when (code) {
            KeyEvent.KEYCODE_DPAD_UP -> RemoteKey.UP
            KeyEvent.KEYCODE_DPAD_DOWN -> RemoteKey.DOWN
            KeyEvent.KEYCODE_DPAD_LEFT -> RemoteKey.LEFT
            KeyEvent.KEYCODE_DPAD_RIGHT -> RemoteKey.RIGHT
            KeyEvent.KEYCODE_DPAD_CENTER, KeyEvent.KEYCODE_ENTER, KeyEvent.KEYCODE_NUMPAD_ENTER, KeyEvent.KEYCODE_BUTTON_A -> RemoteKey.OK
            KeyEvent.KEYCODE_BACK, KeyEvent.KEYCODE_ESCAPE, KeyEvent.KEYCODE_BUTTON_B -> RemoteKey.BACK
            KeyEvent.KEYCODE_MENU, KeyEvent.KEYCODE_SETTINGS, KeyEvent.KEYCODE_INFO -> RemoteKey.MENU
            KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE, KeyEvent.KEYCODE_SPACE, KeyEvent.KEYCODE_HEADSETHOOK -> RemoteKey.PLAY_PAUSE
            KeyEvent.KEYCODE_MEDIA_PLAY -> RemoteKey.PLAY
            KeyEvent.KEYCODE_MEDIA_PAUSE -> RemoteKey.PAUSE
            KeyEvent.KEYCODE_CHANNEL_UP, KeyEvent.KEYCODE_PAGE_UP -> RemoteKey.CHANNEL_UP
            KeyEvent.KEYCODE_CHANNEL_DOWN, KeyEvent.KEYCODE_PAGE_DOWN -> RemoteKey.CHANNEL_DOWN
            KeyEvent.KEYCODE_MEDIA_FAST_FORWARD -> RemoteKey.FAST_FORWARD
            KeyEvent.KEYCODE_MEDIA_REWIND -> RemoteKey.REWIND
            KeyEvent.KEYCODE_MEDIA_NEXT -> RemoteKey.NEXT
            KeyEvent.KEYCODE_MEDIA_PREVIOUS -> RemoteKey.PREVIOUS
            else -> null
        }
    }
}

private tailrec fun baseRemoteOf(state: RemoteState): RemoteState =
    if (state is RemoteState.Modal) baseRemoteOf(state.returnTo) else state

internal fun isPlayerRemoteState(state: RemoteState): Boolean =
    when (baseRemoteOf(state)) {
        is RemoteState.LongPlayer, is RemoteState.ShortFeed -> true
        else -> false
    }

/** Keeps display awake for active video playback. */
internal fun shouldKeepScreenOnForPlayer(
    sleepExpired: Boolean,
    remote: RemoteState,
    isPlaying: Boolean,
    buffering: Boolean,
): Boolean = !sleepExpired &&
    isPlayerRemoteState(remote) &&
    (isPlaying || buffering)
