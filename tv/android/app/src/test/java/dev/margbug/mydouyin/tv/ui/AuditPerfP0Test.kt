package dev.margbug.mydouyin.tv.ui

import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.lifecycle.viewModelScope
import dev.margbug.mydouyin.tv.core.CoreStart
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.cancel
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowLooper

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28])
class AuditPerfP0Test {
    @get:Rule
    val compose = createComposeRule()

    @Test
    fun onStopSuspendsCoreAfterDebounceAndOnStartResumesIt() {
        val app = RuntimeEnvironment.getApplication()
        if (app.applicationInfo.nativeLibraryDir == null) app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath

        val suspended = CountDownLatch(1)
        val resumed = CountDownLatch(1)
        val suspendCount = AtomicInteger(0)
        val resumeCount = AtomicInteger(0)

        val vm = AppViewModel(
            app = app,
            runtimeLifecycle = TvRuntimeLifecycle({}, {}),
            checkpoint = {},
            suspendCore = {
                suspendCount.incrementAndGet()
                suspended.countDown()
            },
            resumeCore = {
                resumeCount.incrementAndGet()
                resumed.countDown()
                null
            },
        )
        try {
            // Transient background (< 1.5s) must not suspend or resume.
            vm.onStop()
            ShadowLooper.idleMainLooper(800, TimeUnit.MILLISECONDS)
            vm.onStart()
            ShadowLooper.idleMainLooper(2, TimeUnit.SECONDS)
            assertEquals(0, suspendCount.get())
            assertEquals(0, resumeCount.get())

            // Quiet background (>= 1.5s) suspends the Go core off main thread.
            vm.onStop()
            ShadowLooper.idleMainLooper(2, TimeUnit.SECONDS)
            assertTrue("expected suspendCore to run after debounce", suspended.await(3, TimeUnit.SECONDS))
            assertEquals(1, suspendCount.get())

            // Returning to foreground resumes the suspended Go core.
            vm.onStart()
            ShadowLooper.idleMainLooper(1, TimeUnit.SECONDS)
            assertTrue("expected resumeCore to run on foreground return", resumed.await(3, TimeUnit.SECONDS))
            assertEquals(1, resumeCount.get())
        } finally {
            vm.viewModelScope.cancel()
            AppViewModel::class.java.getDeclaredMethod("onCleared").apply {
                isAccessible = true
                invoke(vm)
            }
        }
    }

    @Test
    fun rememberReducedMotionReadsCompositionLocalWithoutSettingLookup() {
        var observedTrue = false
        var observedFalse = true
        compose.setContent {
            CompositionLocalProvider(LocalReducedMotion provides true) {
                observedTrue = rememberReducedMotion()
            }
            CompositionLocalProvider(LocalReducedMotion provides false) {
                observedFalse = rememberReducedMotion()
            }
        }
        compose.waitForIdle()
        assertTrue(observedTrue)
        assertEquals(false, observedFalse)
    }

    @Test
    fun catalogTailMemoryWriteBudgetIsTightenedFor32BitTv() {
        val bit32 = catalogTailMemoryWriteBudget(is64Bit = false)
        val bit64 = catalogTailMemoryWriteBudget(is64Bit = true)
        assertTrue("32-bit memory-write warmup budget must stay small (<= 4), got $bit32", bit32 in 1..4)
        assertTrue("64-bit budget ($bit64) should exceed 32-bit budget ($bit32)", bit64 > bit32)
    }
}
