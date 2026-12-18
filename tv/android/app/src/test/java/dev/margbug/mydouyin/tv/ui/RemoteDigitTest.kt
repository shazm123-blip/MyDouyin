package dev.margbug.mydouyin.tv.ui

import android.view.KeyEvent
import androidx.lifecycle.ViewModelProvider
import dev.margbug.mydouyin.tv.MainActivity
import dev.margbug.mydouyin.tv.remote.UiIntent
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28], qualifiers = "w960dp-h540dp-land-television-xhdpi")
class RemoteDigitTest {
    @Test
    fun activityConsumesHeldAndDuplicateDigitsAndAcceptsNumpad() {
        val app = RuntimeEnvironment.getApplication()
        if (app.applicationInfo.nativeLibraryDir == null) app.applicationInfo.nativeLibraryDir = app.cacheDir.absolutePath
        val controller = Robolectric.buildActivity(MainActivity::class.java).create()
        try {
            val activity = controller.get()
            val vm = ViewModelProvider(activity)[AppViewModel::class.java]
            vm.openGlobalSearch()
            vm.intent(UiIntent.EnterContent)
            fun send(code: Int, action: Int, time: Long, repeat: Int = 0) {
                assertTrue(activity.dispatchKeyEvent(KeyEvent(time, time, action, code, repeat)))
            }
            send(KeyEvent.KEYCODE_1, KeyEvent.ACTION_DOWN, 100)
            send(KeyEvent.KEYCODE_1, KeyEvent.ACTION_DOWN, 200, 1)
            send(KeyEvent.KEYCODE_1, KeyEvent.ACTION_UP, 210)
            send(KeyEvent.KEYCODE_1, KeyEvent.ACTION_DOWN, 215)
            send(KeyEvent.KEYCODE_1, KeyEvent.ACTION_UP, 220)
            send(KeyEvent.KEYCODE_1, KeyEvent.ACTION_DOWN, 330)
            send(KeyEvent.KEYCODE_1, KeyEvent.ACTION_UP, 340)
            send(KeyEvent.KEYCODE_NUMPAD_7, KeyEvent.ACTION_DOWN, 450)
            send(KeyEvent.KEYCODE_NUMPAD_7, KeyEvent.ACTION_UP, 460)
            assertEquals("11", vm.search.text)
            assertEquals("7", vm.search.picking)
        } finally {
            controller.destroy()
        }
    }
}
