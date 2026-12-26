package io.aoagents.android

import android.content.Intent
import android.view.KeyEvent
import androidx.test.platform.app.InstrumentationRegistry
import androidx.test.uiautomator.By
import androidx.test.uiautomator.BySelector
import androidx.test.uiautomator.Condition
import androidx.test.uiautomator.UiDevice
import androidx.test.uiautomator.UiObject2
import androidx.test.uiautomator.Until
import org.junit.Test

// Keep one accessibility connection across each sequence. Attaching a new
// service for every observation can omit panes revealed by a WebView resize.
// The loopback pairing test runs these phases in separate fixture processes.
class AdaptiveTest {
    private val test = InstrumentationRegistry.getInstrumentation()
    private val device = UiDevice.getInstance(test)
    private val expanded = "2260x2400"

    private fun launch() {
        val context = test.targetContext
        check(context.packageName == "io.aoagents.android.fixture")
        context.startActivity(Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
    }

    private fun node(selector: BySelector, label: String) =
        checkNotNull(device.wait(Until.findObject(selector), 10_000)) { "Missing $label" }

    private fun text(label: String) = node(By.textContains(label), label)
    private fun button(label: String) = node(By.clazz("android.widget.Button").text(label), label)
    private fun reply() = By.clazz("android.widget.EditText").text("CheckRoute")

    private fun resize(size: String) {
        device.executeShellCommand("wm size $size")
        device.waitForIdle()
    }

    @Test fun editAcrossFolds() {
        launch()
        text("Compare tile providers").click()
        text("Results").click()
        text("Offline map coverage")
        resize(expanded)
        button("Beside chat").click()
        text("Reply to lead")
        node(By.clazz("android.widget.EditText"), "reply").click()
        node(By.clazz("android.widget.EditText").focused(true), "focused reply")
        device.executeShellCommand("input text CheckRoute")
        node(reply(), "edited reply")
        device.pressDPadLeft()
        resize("1440x2110")
        node(reply(), "split window reply")
        resize("reset")
        node(reply(), "folded reply")
        resize(expanded)
        device.executeShellCommand("settings put system font_scale 1.5")
        check(device.wait(Until.gone(By.text("Offline map coverage")), 10_000))
        node(reply(), "large type reply")
        device.executeShellCommand("settings put system font_scale 1.0")
        text("Offline map coverage")
        node(reply().focused(true), "reply before restart")
    }

    @Test fun restoreAndNavigate() {
        launch()
        node(reply().focused(true), "restored draft")
        device.executeShellCommand("input text X")
        val edited = By.clazz("android.widget.EditText").text("CheckRoutXe")
        node(edited, "restored cursor")
        // Explicitly leave the input before exercising app Back.
        device.pressKeyCode(KeyEvent.KEYCODE_TAB)
        check(device.wait(Until.gone(By.clazz("android.widget.EditText").focused(true)), 5000))
        device.pressBack()
        button("Beside chat")
        device.pressBack()
        text("Reply to lead")
        // On a compact display the list is visible only after the task closes.
        resize("reset")
        check(node(edited, "compact chat").visibleBounds.right <= 1080)
        device.pressBack()
        text("Tune map contrast")
        button("Queue").click()
        text("Maps · 1 draft")
        button("Retry interrupted downloads").click()
        text("Maps · Draft")
        resize(expanded)
        button("Hide list").click()
        button("Show list").click()
        val row = button("Retry interrupted downloads").visibleBounds
        val edit = button("Edit brief")
        check(edit.visibleBounds.left > row.right) { "Queue panes overlap" }
        edit.click()
        text("Edit work item")
        resize("960x1040")
        text("Edit work item")
        device.pressBack()
        resize("reset")
        button("Edit brief")
        button("More").click()
        resize(expanded)
        check(button("Queue").visibleBounds.right > 1400)
        val fullWidth = button("Tasks").visibleBounds.width()
        button("Test separating fold").click()
        // Tasks stays in the accessibility tree while the bar moves to one pane.
        // Its old center hits More once the fold takes effect.
        val foldedTasks = Condition<UiDevice, UiObject2?> { screen ->
            screen.findObject(By.clazz("android.widget.Button").text("Tasks"))
                ?.takeIf { it.visibleBounds.width() in 1..(fullWidth / 2) }
        }
        checkNotNull(device.wait(foldedTasks, 10_000)) { "Tasks did not move into the folded pane" }.click()
        text("Compare tile providers").click()
        text("Reply to lead")
        check(text("Tune map contrast").visibleBounds.right <= 1090)
        check(text("Reply to lead").visibleBounds.left >= 1170)
    }
}
