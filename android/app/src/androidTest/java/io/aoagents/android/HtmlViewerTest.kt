package io.aoagents.android

import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Canvas
import android.view.View
import android.view.ViewGroup
import android.webkit.WebView
import androidx.test.platform.app.InstrumentationRegistry
import androidx.test.uiautomator.By
import androidx.test.uiautomator.Condition
import androidx.test.uiautomator.UiDevice
import androidx.test.uiautomator.Until
import androidx.webkit.ProfileStore
import androidx.webkit.WebViewCompat
import org.junit.Test
import java.util.concurrent.LinkedBlockingQueue
import java.io.File
import java.util.concurrent.TimeUnit

class HtmlViewerTest {
    private val test = InstrumentationRegistry.getInstrumentation()
    private val device = UiDevice.getInstance(test)
    private fun text(value: String) = checkNotNull(device.wait(Until.findObject(By.textContains(value)), 10000))

    private fun visibleBrowser(view: View): WebView? {
        if (!view.isShown) return null
        if (view is WebView) return view
        if (view is ViewGroup) for (index in view.childCount - 1 downTo 0) {
            visibleBrowser(view.getChildAt(index))?.let { return it }
        }
        return null
    }

    private fun profiles() = ProfileStore.getInstance().allProfileNames.filter { it.startsWith("report-") }

    // The runner force-stops the fixture between these two tests. Enumerating
    // names does not load a profile, so the new process can still delete it.
    @Test fun reclaimAfterRestart() {
        val context = test.targetContext
        check(context.packageName == "io.aoagents.android.fixture")
        test.runOnMainSync { check(profiles().size == 1) }
        test.startActivitySync(Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        test.runOnMainSync { check(profiles().isEmpty()) }
    }

    @Test fun interactiveReport() {
        val context = test.targetContext
        check(context.packageName == "io.aoagents.android.fixture")
        device.executeShellCommand("wm size reset")
        val activity = test.startActivitySync(Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        fun browser() = requireNotNull(visibleBrowser(activity.window.decorView))
        // Trigger the fixture-only entry after its usual startup, using the
        // pairing already established by the offline AVD. No secrets in test IPC.
        val result = LinkedBlockingQueue<String>()
        check(device.wait(Condition<UiDevice, Boolean> {
            test.runOnMainSync {
                browser().evaluateJavascript("!!document.querySelector('#root > *')") { result.offer(it) }
            }
            result.poll(2, TimeUnit.SECONDS) == "true"
        }, 15000))
        test.runOnMainSync { browser().evaluateJavascript("dispatchEvent(new Event('fixture-report'))", null) }
        text("Review Planning result")
        text("Menu").click()
        text("Tasks").click()
        text("Survey creek crossings").click()
        checkImageDetail(browser())
        val draft = By.clazz("android.widget.EditText")
        checkNotNull(device.wait(Until.findObject(draft), 10000)).click()
        device.executeShellCommand("input text Draft")
        device.pressDPadLeft()
        text("Saved survey").click()
        text("North bridge open")
        text("Current · v2").click()
        text("Saved · v1").click()
        text("Bridge checks underway")
        text("Isolated chart ready")
        text("Change chart").click()
        text("Saved count 1")
        device.setOrientationNatural()
        device.executeShellCommand("wm size 2260x2400")
        fun toggle(label: String) {
            val minimum = 48 * context.resources.displayMetrics.density
            // Accessibility can announce a newly visible control before its
            // first layout after wm size. Wait for an actual tappable target.
            val bounds = android.graphics.Rect()
            check(device.wait(Condition<UiDevice, Boolean> {
                device.findObject(By.desc(label))?.let { bounds.set(it.visibleBounds) }
                bounds.width() >= minimum && bounds.height() >= minimum
            }, 10000))
            device.click(bounds.centerX(), bounds.centerY())
            device.waitForIdle()
        }
        toggle("Show beside task")
        text("Saved count 1")
        checkNotNull(device.wait(Until.findObject(By.clazz("android.widget.EditText").text("Draft")), 10000))
        toggle("Expand report")
        text("Saved count 1")
        device.executeShellCommand("wm size reset")
        device.waitForIdle()
        text("Change chart").click()
        text("Saved count 2")
        device.pressBack()
        checkNotNull(device.wait(Until.findObject(By.clazz("android.widget.EditText").text("Draft")), 10000))
        text("Choose view · Survey creek crossings").click()
        checkNotNull(device.wait(Until.findObject(By.text("Results")), 10000)).click()
        val origins = mutableSetOf<String>()
        test.runOnMainSync { check(profiles().size == 1) }
        fun open() {
            text("Preview HTML").click()
            text("v2")
            text("Isolated chart ready")
            test.runOnMainSync {
                check(profiles().size == 1)
                check(origins.add(requireNotNull(android.net.Uri.parse(requireNotNull(browser().url)).host)))
            }
        }
        open()
        val back = text("Back")
        val density = context.resources.displayMetrics.density
        check(back.visibleBounds.height() >= 48 * density && back.visibleBounds.width() >= 48 * density)
        text("Change chart").click()
        text("Crossings 400000")
        // Capture the synthetic report layer alone, never the pairing UI or display.
        test.runOnMainSync {
            val layer = browser().parent as ViewGroup
            val bitmap = Bitmap.createBitmap(layer.width, layer.height, Bitmap.Config.ARGB_8888)
            layer.draw(Canvas(bitmap))
            File(context.cacheDir, "report.png").outputStream().use {
                check(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
            }
            bitmap.recycle()
        }
        text("Leave report").click()
        device.setOrientationLeft()
        text("Crossings 400000")
        device.setOrientationNatural()
        device.executeShellCommand("wm size 2260x2400")
        text("Crossings 400000")
        repeat(2) {
            device.swipe(device.displayWidth / 2, device.displayHeight * 3 / 4,
                device.displayWidth / 2, device.displayHeight / 4, 12)
        }
        text("Last crossing")
        text("Back").click()
        text("Preview HTML")
        test.runOnMainSync { check(browser().isFocusableInTouchMode && browser().hasFocus()) }
        // Tap into the real trusted editor and send hardware keys through
        // Android. DOM focus alone does not guarantee that they reach it.
        device.pressBack()
        text("Search").click()
        val editor = By.clazz("android.widget.EditText")
        checkNotNull(device.wait(Until.findObject(editor), 10000)).click()
        check(device.wait(Until.hasObject(By.clazz("android.widget.EditText").focused(true)), 10000))
        device.executeShellCommand("input text Survey")
        check(device.wait(Until.hasObject(By.clazz("android.widget.EditText").text("Survey")), 10000))
        text("Close search").click()
        // Closing exclusive search reflows the list. The same row is
        // accessible in both layouts, so wait before tapping its new bounds.
        check(device.wait(Until.gone(editor), 10000))
        device.waitForIdle()
        text("Survey creek crossings").click()
        text("Choose view · Survey creek crossings").click()
        checkNotNull(device.wait(Until.findObject(By.text("Results")), 10000)).click()
        open()
        device.pressBack()
        open()
        test.runOnMainSync { check(WebViewCompat.getWebViewRenderProcess(browser())?.terminate() == true) }
        text("The viewer stopped")
        device.pressBack()
        open()
        device.pressHome()
        check(device.wait(Until.gone(By.text("Change chart")), 10000))
        device.executeShellCommand("wm size reset")
    }
}
