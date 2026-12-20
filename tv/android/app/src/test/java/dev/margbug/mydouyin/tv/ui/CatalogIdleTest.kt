package dev.margbug.mydouyin.tv.ui

import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.snapshots.Snapshot
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

@OptIn(ExperimentalCoroutinesApi::class)
class CatalogIdleTest {
    @Test fun waitsForStateWithoutPollingAndHonorsExtendedDeadline() = runTest {
        val deadline = mutableStateOf<Long?>(null)
        var checks = 0
        val job = launch {
            awaitCatalogIdle({ testScheduler.currentTime }) {
                checks++
                deadline.value
            }
        }
        runCurrent()
        val initial = checks
        advanceTimeBy(10_000)
        assertEquals(initial, checks)
        Snapshot.withMutableSnapshot { deadline.value = 10_800 }
        runCurrent()
        advanceTimeBy(400)
        deadline.value = 11_200
        advanceTimeBy(799)
        assertFalse(job.isCompleted)
        advanceTimeBy(1)
        runCurrent()
        assertTrue(job.isCompleted)
    }

    @Test fun cancellationDoesNotResumeAPausedLane() = runTest {
        val busy = mutableStateOf(true)
        var resumed = false
        val job = launch {
            awaitCatalogIdle({ 0L }) { if (busy.value) null else 0L }
            resumed = true
        }
        runCurrent()
        job.cancel()
        Snapshot.withMutableSnapshot { busy.value = false }
        job.join()
        assertFalse(resumed)
    }
}
