package dev.margbug.mydouyin.tv.ui

import android.util.Log
import dev.margbug.mydouyin.tv.core.CoreRuntime
import dev.margbug.mydouyin.tv.player.MediaDiskCache
import java.util.concurrent.atomic.AtomicBoolean
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async

/** Application lifetime, independent of the already cancelled viewModelScope in onCleared.
 * Chaining jobs also serializes suspensions (including joining a cancelled cache writer).
 * Only the enqueue operation takes the lock. No I/O runs under the caller's lock. */
internal class TvRuntimeLifecycle(
    private val releaseCache: () -> Unit = MediaDiskCache::release,
    private val stopCore: () -> Unit = CoreRuntime::stop,
) {
    companion object {
        val process = TvRuntimeLifecycle()
    }

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private var tail: Job? = null
    private var owner: Lease? = null // accessed exclusively within the queue

    @Synchronized
    private fun <T> enqueue(block: suspend () -> T): Deferred<T> {
        val previous = tail
        return scope.async {
            previous?.join()
            block()
        }.also { tail = it }
    }

    fun acquire(): Lease = Lease().also { lease -> enqueue { owner = lease } }

    inner class Lease {
        private val closed = AtomicBoolean()

        suspend fun <T> start(block: suspend () -> T): T = enqueue {
            if (closed.get() || owner !== this) throw CancellationException("Stale TV runtime owner")
            block()
        }.await()

        fun close(writer: Job?, closeImages: () -> Unit) {
            if (!closed.compareAndSet(false, true)) return
            writer?.cancel()
            enqueue {
                writer?.join()
                runCatching(closeImages).onFailure { Log.w("TvRuntime", "Image shutdown failed", it) }
                // A replacement Activity can acquire the live core before its predecessor clears.
                if (owner !== this) return@enqueue
                owner = null
                try {
                    releaseCache()
                } finally {
                    stopCore()
                }
            }.invokeOnCompletion { failure ->
                if (failure != null) Log.w("TvRuntime", "Shutdown failed", failure)
            }
        }
    }
}
