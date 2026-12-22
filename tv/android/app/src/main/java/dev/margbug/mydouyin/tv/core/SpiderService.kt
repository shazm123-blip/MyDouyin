package dev.margbug.mydouyin.tv.core

import android.app.Service
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.ServiceConnection
import android.os.Binder
import android.os.IBinder
import android.os.Parcel
import android.os.ParcelFileDescriptor
import android.system.Os
import android.system.OsConstants
import java.io.FileInputStream
import java.io.FileOutputStream
import kotlinx.coroutines.CancellableContinuation
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put

// Native plugins can abort ART. Only this private process loads their code.
class SpiderService : Service() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val spiderLazy = lazy { LocalSpider(application) }
    private val spider: LocalSpider get() = spiderLazy.value
    private val endpoint = object : Binder() {
        override fun onTransact(code: Int, data: Parcel, reply: Parcel?, flags: Int): Boolean {
            if (code != IBinder.FIRST_CALL_TRANSACTION) return super.onTransact(code, data, reply, flags)
            val socket = data.readFileDescriptor() ?: return false
            scope.launch {
                socket.use {
                    runCatching {
                        val frame = FileInputStream(it.fileDescriptor).bufferedReader().readLine() ?: return@runCatching
                        val request = CoreJson.decodeFromString<BridgeRequest>(frame)
                        val result = spider.handle(request.method, request.params)
                        FileOutputStream(it.fileDescriptor).write(result.toString().toByteArray())
                    }
                }
            }
            return true
        }
    }

    override fun onBind(intent: Intent): IBinder = endpoint

    override fun onDestroy() {
        scope.cancel()
        if (spiderLazy.isInitialized()) spiderLazy.value.close()
        super.onDestroy()
    }
}

internal class SpiderConnection(private val context: Context) : ServiceConnection {
    private var bound = false
    private var closed = false
    private var service = CompletableDeferred<IBinder>()

    @Synchronized private fun connect(): CompletableDeferred<IBinder> {
        check(!closed)
        if (!bound) {
            bound = context.bindService(Intent(context, SpiderService::class.java), this, Context.BIND_AUTO_CREATE)
            check(bound)
        }
        return service
    }

    @Synchronized override fun onServiceConnected(name: ComponentName, binder: IBinder) {
        service.complete(binder)
    }

    @Synchronized override fun onServiceDisconnected(name: ComponentName) {
        service.cancel()
        service = CompletableDeferred()
    }

    @Synchronized override fun onBindingDied(name: ComponentName) {
        service.cancel()
        service = CompletableDeferred()
        if (bound) runCatching { context.unbindService(this) }
        bound = false
    }

    private val active = mutableSetOf<ParcelFileDescriptor>()

    @Synchronized private fun abort(client: ParcelFileDescriptor) {
        if (!active.remove(client)) return
        // close alone can leave another thread blocked in read() on the same socket.
        runCatching { Os.shutdown(client.fileDescriptor, OsConstants.SHUT_RDWR) }
        runCatching { client.close() }
    }

    @Synchronized fun close() {
        closed = true
        active.toList().forEach(::abort)
        service.cancel()
        if (bound) runCatching { context.unbindService(this) }
        bound = false
    }

    // Send only a socket descriptor through Binder. Spider responses can exceed
    // its shared 1 MiB transaction limit. Process death closes the peer on EOF.
    suspend fun handle(request: BridgeRequest): JsonObject {
        if (request.method == "/health") return buildJsonObject { put("status", "ok"); put("version", "android-dex") }
        val binder = withTimeout(5_000) { connect().await() }
        return withTimeout(32_000) {
            suspendCancellableCoroutine { continuation ->
                continuation.resumeWith(runCatching { exchange(binder, request, continuation) })
            }
        }
    }

    private fun exchange(
        binder: IBinder,
        request: BridgeRequest,
        continuation: CancellableContinuation<JsonObject>,
    ): JsonObject {
        val (client, remote) = ParcelFileDescriptor.createSocketPair()
        return client.use {
            try {
                remote.use {
                    synchronized(this) {
                        check(!closed)
                        active.add(client)
                    }
                    continuation.invokeOnCancellation { abort(client) }
                    check(continuation.isActive)
                    val data = Parcel.obtain()
                    try {
                        data.writeFileDescriptor(remote.fileDescriptor)
                        check(binder.transact(IBinder.FIRST_CALL_TRANSACTION, data, null, IBinder.FLAG_ONEWAY))
                    } finally {
                        data.recycle()
                    }
                }
                val fd = client.fileDescriptor
                FileOutputStream(fd).write((CoreJson.encodeToString(BridgeRequest.serializer(), request) + "\n").toByteArray())
                val result = FileInputStream(fd).bufferedReader().readLine()
                if (result == null) buildJsonObject { put("code", 1); put("stage", "process") }
                else CoreJson.decodeFromString<JsonObject>(result)
            } finally {
                synchronized(this) { active.remove(client) }
            }
        }
    }
}
