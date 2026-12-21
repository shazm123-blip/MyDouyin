package dev.margbug.mydouyin.tv.ui

import androidx.lifecycle.viewModelScope
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeout
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotSame
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowLooper

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28])
class TvRuntimeLifecycleTest {
    @Test fun browsingAndCinemaSettingsColdReadOnWorkerBeforeCoreIsRevealed() {
        val base = RuntimeEnvironment.getApplication()
        val reads = CopyOnWriteArrayList<Pair<String, Thread>>()
        val app = object : android.app.Application() {
            init { attachBaseContext(base) }
            override fun getSharedPreferences(name: String, mode: Int): android.content.SharedPreferences {
                if (name == "browsing" || name == "tv_cinema_prefs") reads.add(name to Thread.currentThread())
                return super.getSharedPreferences(name, mode)
            }
        }
        if (app.applicationInfo.nativeLibraryDir == null) app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        base.getSharedPreferences("browsing", 0).edit().putBoolean("launchCatalogs", false).apply()
        base.getSharedPreferences("tv_cinema_prefs", 0).edit().putBoolean("earc_passthrough", false).apply()
        val vm = AppViewModel(app, runtimeLifecycle = TvRuntimeLifecycle({}, {}))
        try {
            val deadline = System.nanoTime() + TimeUnit.SECONDS.toNanos(5)
            while (vm.core == CoreUi.Starting && System.nanoTime() < deadline) {
                ShadowLooper.idleMainLooper()
                Thread.sleep(5)
            }
            assertTrue(vm.core != CoreUi.Starting)
            assertFalse(vm.launchCatalogs)
            assertFalse(vm.cinemaPrefs.earcPassthrough)
            assertEquals(setOf("browsing", "tv_cinema_prefs"), reads.map { it.first }.toSet())
            reads.forEach { assertNotSame(Thread.currentThread(), it.second) }
        } finally {
            vm.viewModelScope.cancel()
            base.getSharedPreferences("browsing", 0).edit().remove("launchCatalogs").apply()
            base.getSharedPreferences("tv_cinema_prefs", 0).edit().remove("earc_passthrough").apply()
        }
    }

    @Test fun checkpointDebouncesAndRunsOnRuntimeQueueOnlyAfterQuietBackground() {
        val app = RuntimeEnvironment.getApplication()
        if (app.applicationInfo.nativeLibraryDir == null) app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        val threads = CopyOnWriteArrayList<Thread>()
        val done = CountDownLatch(1)
        val lifecycle = TvRuntimeLifecycle({}, {})
        val vm = AppViewModel(app, runtimeLifecycle = lifecycle, checkpoint = {
            threads += Thread.currentThread()
            done.countDown()
        })
        try {
            vm.onStop()
            ShadowLooper.idleMainLooper(1, TimeUnit.SECONDS)
            vm.onStart()
            ShadowLooper.idleMainLooper(2, TimeUnit.SECONDS)
            assertTrue(threads.isEmpty())
            vm.onStop()
            ShadowLooper.idleMainLooper(1, TimeUnit.SECONDS)
            vm.onStop()
            ShadowLooper.idleMainLooper(1, TimeUnit.SECONDS)
            assertTrue(threads.isEmpty())
            ShadowLooper.idleMainLooper(1, TimeUnit.SECONDS)
            assertTrue(done.await(3, TimeUnit.SECONDS))
            assertNotSame(Thread.currentThread(), threads.single())
        } finally {
            vm.viewModelScope.cancel()
            AppViewModel::class.java.getDeclaredMethod("onCleared").apply {
                isAccessible = true
                invoke(vm)
            }
        }
    }

    @Test fun onClearedReturnsWhileCacheCloseIsBlockedAndNextStartWaitsForStop() = runBlocking {
        val entered = CountDownLatch(1)
        val unblock = CountDownLatch(1)
        val events = CopyOnWriteArrayList<String>()
        val threads = CopyOnWriteArrayList<Thread>()
        val caller = Thread.currentThread()
        val lifecycle = TvRuntimeLifecycle(
            releaseCache = {
                threads.add(Thread.currentThread())
                entered.countDown()
                if (!unblock.await(5, TimeUnit.SECONDS)) events.add("timeout")
                events.add("release")
            },
            stopCore = {
                threads.add(Thread.currentThread())
                events.add("stop")
            },
        )
        val app = RuntimeEnvironment.getApplication()
        if (app.applicationInfo.nativeLibraryDir == null) app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        val vm = AppViewModel(app, runtimeLifecycle = lifecycle)
        vm.viewModelScope.cancel() // Android clears ViewModel resources before calling onCleared.
        AppViewModel::class.java.getDeclaredMethod("onCleared").apply {
            isAccessible = true
            invoke(vm)
        }
        val next = lifecycle.acquire()
        val start = async(start = CoroutineStart.UNDISPATCHED) { next.start { events.add("restart") } }
        try {
            assertTrue(entered.await(5, TimeUnit.SECONDS))
            assertTrue(events.isEmpty())
            assertFalse(start.isCompleted)
        } finally {
            unblock.countDown()
        }
        withTimeout(5_000) { start.await() }
        assertEquals(listOf("release", "stop", "restart"), events.toList())
        threads.forEach { assertNotSame(caller, it) }
    }

    @Test fun lateOwnerCannotStopReplacementAndCancelledWriterDrainsFirst() = runBlocking {
        val events = CopyOnWriteArrayList<String>()
        val lifecycle = TvRuntimeLifecycle({ events.add("cache") }, { events.add("stop") })
        val old = lifecycle.acquire()
        val current = lifecycle.acquire()
        old.close(null) { events.add("old-images") }
        current.start { events.add("current") }
        assertEquals(listOf("old-images", "current"), events.toList())
        val cancelled = CompletableDeferred<Unit>()
        val finish = CompletableDeferred<Unit>()
        val writer = launch(Dispatchers.IO, start = CoroutineStart.UNDISPATCHED) {
            try {
                awaitCancellation()
            } finally {
                withContext(NonCancellable) {
                    cancelled.complete(Unit)
                    finish.await()
                    events.add("writer")
                }
            }
        }
        current.close(writer) { events.add("current-images") }
        val next = lifecycle.acquire()
        try {
            withTimeout(5_000) { cancelled.await() }
            assertEquals(listOf("old-images", "current"), events.toList())
        } finally {
            finish.complete(Unit)
        }
        withTimeout(5_000) { next.start { events.add("next") } }
        assertEquals(listOf("old-images", "current", "writer", "current-images", "cache", "stop", "next"), events.toList())
    }
}
