package io.aoagents.android

import android.content.ContentValues
import android.content.Intent
import android.provider.MediaStore
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import android.graphics.Bitmap
import android.graphics.pdf.PdfDocument
import java.io.ByteArrayOutputStream
import android.view.KeyEvent
import android.view.WindowInsets
import android.os.Build
import android.view.accessibility.AccessibilityNodeInfo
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

    private fun focusedEditor(node: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
        if (node == null) return null
        if (node.isFocused && node.isEditable) return node
        for (i in 0 until node.childCount) {
            focusedEditor(node.getChild(i))?.let { return it }
        }
        return null
    }

    // WebView can expose the focused draft before its selection is ready.
    // Even after idle, findFocus may return the selection cached before a key.
    private fun awaitReply(text: String, position: Int, phase: String) {
        val ready = Condition<UiDevice, Boolean> {
            val field = focusedEditor(test.uiAutomation.rootInActiveWindow)
            field != null && field.refresh() && field.isFocused &&
                field.text?.toString() == text &&
                field.textSelectionStart == position && field.textSelectionEnd == position
        }
        check(device.wait(ready, 10_000)) { "Missing reply cursor $phase" }
    }

    private fun resize(size: String) {
        device.executeShellCommand("wm size $size")
        device.waitForIdle()
    }

    @Test fun isolatedFilePreviews() {
        val context = test.targetContext
        val files = Documents(context.cacheDir)
        val picker = DocumentPicker(context, Documents(context.cacheDir), { "fixture" }) { intent ->
            check(intent.action == Intent.ACTION_OPEN_DOCUMENT && intent.hasCategory(Intent.CATEGORY_OPENABLE))
            check(intent.flags == Intent.FLAG_GRANT_READ_URI_PERMISSION)
            check(intent.getBooleanExtra(Intent.EXTRA_ALLOW_MULTIPLE, false))
        }
        val request = """{"v":1,"id":"1","op":"pick","handle":"fixture","scope":{"project":"test","owner":"owner","instance":"instance","draft":"draft","version":"1","kind":"chat"}}"""
        var reply = ""
        picker.receive(request) { reply = it }
        check(reply.isEmpty())
        picker.result(false, null)
        check(reply.contains("CANCELLED"))
        // A single synthetic, app-owned content URI on the disposable API 35 AVD.
        if (android.os.Build.VERSION.SDK_INT >= 29) {
            val resolver = context.contentResolver
            val uri = requireNotNull(resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, ContentValues().apply {
                put(MediaStore.MediaColumns.DISPLAY_NAME, "fixture.txt")
                put(MediaStore.MediaColumns.MIME_TYPE, "text/plain")
                put(MediaStore.MediaColumns.IS_PENDING, 1)
            }))
            try {
                requireNotNull(resolver.openOutputStream(uri)).use { it.write("survey".toByteArray()) }
                val replies = LinkedBlockingQueue<String>()
                test.runOnMainSync {
                    picker.receive(request) { replies.add(it) }
                    picker.result(true, Intent().setData(uri))
                }
                val result = json.fromJson(requireNotNull(replies.poll(5, TimeUnit.SECONDS))) as Map<*, *>
                val doc = (result["result"] as List<*>).single() as Map<*, *>
                check(doc.keys == setOf("name", "mimeType", "id", "bytes") && doc["bytes"] == 6.0)
            } finally { resolver.delete(uri, null, null) }
        }
        picker.close()
        val previews = Previews(files, IsolatedRenderer(context)::raster)
        val scope = FileScope("fixture", "test", "owner", "instance", "draft", "1", "chat")
        fun render(name: String, bytes: ByteArray): Map<String, Any> {
            val doc = files.import(scope, name, null, bytes.inputStream(), Work())
            return previews.render(doc.file, name, 0, Work())
        }
        val pdf = ByteArrayOutputStream()
        val writer = PdfDocument()
        try {
            val page = writer.startPage(PdfDocument.PageInfo.Builder(200, 300, 1).create())
            writer.finishPage(page)
            writer.writeTo(pdf)
        } finally { writer.close() }
        val png = ByteArrayOutputStream()
        Bitmap.createBitmap(8, 8, Bitmap.Config.ARGB_8888).apply {
            compress(Bitmap.CompressFormat.PNG, 100, png)
            recycle()
        }
        try {
            for ((name, bytes) in listOf("page.pdf" to pdf.toByteArray(), "image.png" to png.toByteArray())) {
                val result = render(name, bytes)
                check(result["pages"] == 1)
                val src = result["src"] as String
                check(previews.take(src + "?wrong") == null)
                requireNotNull(previews.take(src)).data.use { check(it.read() == 137) }
                check(previews.take(src) == null)
            }
            check(runCatching { render("bad.pdf", "%PDF-invalid".toByteArray()) }.exceptionOrNull() is Failure)
        } finally {
            previews.clear()
            files.close()
        }
    }

    @Test fun editAcrossFolds() {
        val context = test.targetContext
        check(context.packageName == "io.aoagents.android.fixture")
        val activity = test.startActivitySync(Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        text("Compare tile providers").click()
        text("Results").click()
        text("Offline map coverage")
        resize(expanded)
        button("Beside chat").click()
        text("Reply to lead")
        device.executeShellCommand("settings put secure show_ime_with_hard_keyboard 1")
        node(By.clazz("android.widget.EditText"), "reply").click()
        if (Build.VERSION.SDK_INT >= 30) {
            val ime = Condition<UiDevice, Boolean> {
                var visible = false
                test.runOnMainSync {
                    visible = activity.window.decorView.rootWindowInsets?.isVisible(WindowInsets.Type.ime()) == true
                }
                visible
            }
            check(device.wait(ime, 10_000)) { "IME did not open" }
        }
        node(By.clazz("android.widget.EditText").focused(true), "focused reply")
        device.executeShellCommand("input text CheckRoute")
        awaitReply("CheckRoute", 10, "after typing")
        check(device.pressDPadLeft())
        awaitReply("CheckRoute", 9, "before resize")
        device.setOrientationLeft()
        awaitReply("CheckRoute", 9, "in landscape")
        device.setOrientationNatural()
        device.executeShellCommand("settings put secure show_ime_with_hard_keyboard 0")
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
        awaitReply("CheckRoute", 9, "before recreation")
        val monitor = test.addMonitor(MainActivity::class.java.name, null, false)
        test.runOnMainSync { activity.recreate() }
        val replacement = checkNotNull(test.waitForMonitorWithTimeout(monitor, 10_000))
        check(replacement !== activity && activity.isDestroyed)
        // Activity creation and an idle event queue can both precede WebView
        // startup. Require both panes in the focused replacement window and
        // discard any cached virtual nodes from the destroyed WebView.
        val restored = Condition<UiDevice, Boolean> { screen ->
            var focused = false
            test.runOnMainSync { focused = replacement.hasWindowFocus() }
            if (focused && Build.VERSION.SDK_INT >= 34) test.uiAutomation.clearCache()
            focused && screen.hasObject(By.textContains("Offline map coverage")) &&
                screen.hasObject(reply().focused(true))
        }
        check(device.wait(restored, 15_000)) { "Recreated evidence and focused draft did not appear together" }
        awaitReply("CheckRoute", 9, "after recreation")
        device.unfreezeRotation()
    }

    @Test fun restoreAndNavigate() {
        launch()
        awaitReply("CheckRoute", 9, "after restart")
        device.executeShellCommand("input text X")
        val edited = By.clazz("android.widget.EditText").text("CheckRoutXe")
        awaitReply("CheckRoutXe", 10, "after insertion")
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
