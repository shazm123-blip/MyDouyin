package dev.margbug.mydouyin.tv.ui

import android.os.Looper
import android.view.KeyEvent
import androidx.lifecycle.ViewModelProvider
import dev.margbug.mydouyin.tv.MainActivity
import dev.margbug.mydouyin.tv.core.CoreClient
import dev.margbug.mydouyin.tv.core.CoreEndpoint
import dev.margbug.mydouyin.tv.core.CoreEvent
import dev.margbug.mydouyin.tv.core.Mode
import dev.margbug.mydouyin.tv.remote.ModalKind
import dev.margbug.mydouyin.tv.remote.RemoteState
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.Job
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.android.controller.ActivityController
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28], qualifiers = "w960dp-h540dp-land-television-xhdpi")
class LoginLifecycleTest {
    private val server = MockWebServer()
    private val qrStarts = AtomicInteger()
    private val polls = AtomicInteger()
    private val statusRequested = CountDownLatch(1)
    private val statusAllowed = CountDownLatch(1)
    private lateinit var activity: ActivityController<MainActivity>
    private lateinit var vm: AppViewModel
    private val main get() = shadowOf(Looper.getMainLooper())

    @Before fun setUp() {
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse = when (request.requestUrl?.encodedPath) {
                "/api/v1/auth/bili/qr/start" -> MockResponse().setBody(
                    """{"sessionId":"qr-${qrStarts.incrementAndGet()}","qrUrl":"https://example.org/qr","expiresInSec":20}""",
                )
                "/api/v1/auth/bili/qr/poll" -> {
                    polls.incrementAndGet()
                    MockResponse().setBody("""{"status":"waiting","message":"still waiting"}""")
                }
                "/api/v1/auth/hongguo/sms/send" -> MockResponse().setBody("""{"success":true,"retrySeconds":10}""")
                "/api/v1/auth/status" -> {
                    statusRequested.countDown()
                    statusAllowed.await(5, TimeUnit.SECONDS)
                    MockResponse().setBody("""{"modes":{"tvbox":{"signedIn":true,"account":"late"}}}""")
                }
                else -> MockResponse().setResponseCode(404)
            }
        }
        server.start()
        val app = RuntimeEnvironment.getApplication()
        if (app.applicationInfo.nativeLibraryDir == null) app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        activity = Robolectric.buildActivity(MainActivity::class.java).create()
        vm = ViewModelProvider(activity.get())[AppViewModel::class.java]
        waitFor { vm.core != CoreUi.Starting }
        AppViewModel::class.java.getDeclaredField("client").apply {
            isAccessible = true
            set(vm, CoreClient(CoreEndpoint(apiBaseUrl = server.url("/").toString())))
        }
    }

    @After fun tearDown() {
        statusAllowed.countDown()
        if (::activity.isInitialized) activity.destroy()
        server.shutdown()
    }

    private fun waitFor(condition: () -> Boolean) {
        val deadline = System.nanoTime() + TimeUnit.SECONDS.toNanos(5)
        while (!condition() && System.nanoTime() < deadline) {
            main.idle()
            Thread.sleep(5)
        }
        assertTrue(condition())
    }

    private fun pressBack() {
        for (action in listOf(KeyEvent.ACTION_DOWN, KeyEvent.ACTION_UP)) {
            assertTrue(activity.get().dispatchKeyEvent(KeyEvent(100, 100, action, KeyEvent.KEYCODE_BACK, 0)))
        }
    }

    private fun job(name: String): Job = AppViewModel::class.java.getDeclaredField(name).run {
        isAccessible = true
        get(vm) as Job
    }

    private fun authUpdated(mode: Mode) {
        AppViewModel::class.java.getDeclaredMethod("onEvent", CoreEvent::class.java).apply {
            isAccessible = true
            invoke(vm, CoreEvent.AuthUpdated(mode, true, "late"))
        }
    }

    @Test fun physicalBackCancelsQrAndOldAuthDoesNotDismissANewLoginForTheSameMode() {
        vm.startLogin(Mode.BILI)
        waitFor { vm.login?.start?.valueOrNull?.sessionId == "qr-1" }
        val first = job("loginJob")
        pressBack()
        assertNull(vm.login)
        assertTrue(first.isCancelled)
        main.idleFor(5, TimeUnit.SECONDS)
        assertEquals(0, polls.get())
        vm.startLogin(Mode.BILI)
        waitFor { vm.login?.start?.valueOrNull?.sessionId == "qr-2" }
        val second = vm.remote
        authUpdated(Mode.BILI)
        assertSame(second, vm.remote)
        assertEquals("qr-2", vm.login?.start?.valueOrNull?.sessionId)
        vm.closeLogin()
        assertNull(vm.login)
    }

    @Test fun qrPausesAcrossHomeAndReusesSessionUntilRealDeadline() {
        vm.startLogin(Mode.BILI)
        waitFor { vm.login?.start?.valueOrNull != null }
        vm.onStop()
        main.idleFor(5, TimeUnit.SECONDS)
        assertEquals(0, polls.get())
        vm.onStart()
        waitFor { vm.login?.message == "still waiting" }
        assertEquals(1, polls.get())
        vm.onStop()
        main.idleFor(20, TimeUnit.SECONDS)
        vm.onStart()
        assertTrue(vm.login?.retry == true)
        assertEquals(1, qrStarts.get())
        assertEquals(1, polls.get())
    }

    @Test fun smsStopsTickingInBackgroundRecalculatesOnResumeAndCancelsOnPhysicalBack() {
        vm.startSmsLogin(Mode.HONGGUO)
        vm.updateSmsMobile("13900139000")
        vm.sendSmsCode()
        waitFor { vm.smsLogin?.cooldownSec == 10 }
        val first = job("smsCooldownJob")
        vm.onStop()
        assertTrue(first.isCancelled)
        main.idleFor(4, TimeUnit.SECONDS)
        assertEquals(10, vm.smsLogin?.cooldownSec)
        vm.onStart()
        assertEquals(6, vm.smsLogin?.cooldownSec)
        val second = job("smsCooldownJob")
        pressBack()
        assertTrue(second.isCancelled)
        assertNull(vm.smsLogin)
        vm.startSmsLogin(Mode.HONGGUO)
        main.idleFor(7, TimeUnit.SECONDS)
        assertEquals(0, vm.smsLogin?.cooldownSec)
    }

    @Test fun physicalBackClearsPhoneLoginAndDelayedEventLeavesNextModalAlone() {
        vm.openPhoneRemote(Mode.TVBOX)
        pressBack()
        assertNull(vm.phoneRemoteLoginMode)
        vm.openSleepTimerModal()
        authUpdated(Mode.TVBOX)
        assertEquals(ModalKind.SLEEP_TIMER, (vm.remote as? RemoteState.Modal)?.kind)
    }

    @Test fun phoneAuthConfirmationCannotCloseANewPhoneDialogForTheSameMode() {
        vm.openPhoneRemote(Mode.TVBOX)
        authUpdated(Mode.TVBOX)
        assertTrue(statusRequested.await(5, TimeUnit.SECONDS))
        pressBack()
        vm.openPhoneRemote(Mode.TVBOX)
        val replacement = vm.remote
        statusAllowed.countDown()
        waitFor { vm.auth.modes[Mode.TVBOX.id]?.signedIn == true }
        assertSame(replacement, vm.remote)
        assertEquals(Mode.TVBOX, vm.phoneRemoteLoginMode)
        authUpdated(Mode.TVBOX)
        waitFor { vm.phoneRemoteLoginMode == null }
        assertTrue(vm.remote is RemoteState.Browse)
    }
}
