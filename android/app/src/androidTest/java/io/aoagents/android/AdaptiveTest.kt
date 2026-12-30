package io.aoagents.android

import android.app.Activity
import android.content.ContentValues
import android.content.Intent
import android.provider.MediaStore
import java.util.concurrent.CountDownLatch
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Color
import android.graphics.pdf.PdfDocument
import java.io.ByteArrayOutputStream
import android.os.SystemClock
import android.view.InputDevice
import android.view.MotionEvent
import android.view.KeyEvent
import android.view.WindowInsets
import android.os.Build
import android.view.accessibility.AccessibilityNodeInfo
import android.webkit.WebView
import androidx.test.platform.app.InstrumentationRegistry
import androidx.test.uiautomator.By
import androidx.test.uiautomator.BySelector
import androidx.test.uiautomator.Condition
import androidx.test.uiautomator.UiDevice
import androidx.test.uiautomator.UiObject2
import androidx.test.uiautomator.Until
import okhttp3.Headers
import okio.Buffer
import okio.ByteString.Companion.decodeHex
import okio.ByteString.Companion.encodeUtf8
import okio.ByteString.Companion.toByteString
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

    private fun fontScale(activity: Activity, scale: Float) {
        device.executeShellCommand("settings put system font_scale $scale")
        // The settings write returns before the activity receives its configuration.
        check(device.wait(Condition<UiDevice, Boolean> {
            activity.resources.configuration.fontScale == scale
        }, 10_000))
    }

    // Across recreation UiAutomator can keep the destroyed WebView's virtual
    // tree. Inspect the focused replacement directly, only in the fixture APK.
    // Return fixed stages so no page or input content crosses into diagnostics.
    private fun awaitComparison(activity: Activity, cursor: Int) {
        val probe = """
            (() => {
                const title = document.querySelector(".primary .reading h2");
                const field = document.querySelector(".companion textarea");
                function visible(node) {
                    if (!node) return false;
                    const box = node.getBoundingClientRect();
                    return box.width > 0 && box.height > 0 &&
                        node.contains(document.elementFromPoint(box.x + box.width/2, box.y + box.height/2));
                }
                if (!visible(title) || title.textContent !== "Offline map coverage") return 1;
                if (!visible(field) || field.value !== "CheckRoute") return 2;
                if (document.activeElement !== field) return 3;
                if (field.selectionStart !== $cursor || field.selectionEnd !== $cursor) return 4;
                return 5;
            })()
        """.trimIndent()
        var stage = 0
        device.wait(Condition<UiDevice, Boolean> {
            val result = LinkedBlockingQueue<String>()
            test.runOnMainSync {
                val view = activity.currentFocus as? WebView
                if (view != null && view.hasWindowFocus()) view.evaluateJavascript(probe) { result.offer(it) }
                else result.offer("0")
            }
            stage = result.poll(2, TimeUnit.SECONDS)?.toIntOrNull() ?: 0
            stage == 5
        }, 15_000)
        // The smoke runner reports only source locations on failure.
        check(stage > 0) { "Missing focused WebView" }
        check(stage > 1) { "Missing evidence" }
        check(stage > 2) { "Missing draft" }
        check(stage > 3) { "Missing focus" }
        check(stage == 5) { "Missing cursor" }
    }

    @Test fun imageGestures() {
        resize("reset")
        val context = test.targetContext
        val activity = test.startActivitySync(Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        // A prior fixture phase can restore an open task instead of the list.
        button("Menu").click()
        button("Tasks").click()
        text("Compare tile providers")
        lateinit var web: WebView
        test.runOnMainSync { web = activity.currentFocus as WebView }

        fun await(script: String) {
            check(device.wait(Condition<UiDevice, Boolean> {
                val result = LinkedBlockingQueue<String>()
                test.runOnMainSync { web.evaluateJavascript("Boolean($script)") { result.offer(it) } }
                result.poll(2, TimeUnit.SECONDS) == "true"
            }, 5_000))
        }
        // Exercise Chromium's native gesture recognizer, including the second
        // pointer transition. Coordinates are local to the packaged WebView.
        fun drag(pinch: Boolean) {
            val start = SystemClock.uptimeMillis()
            fun send(action: Int, x: Float, second: Float? = null) {
                val count = if (second == null) 1 else 2
                val ids = Array(count) { MotionEvent.PointerProperties().apply {
                    id = it
                    toolType = MotionEvent.TOOL_TYPE_FINGER
                } }
                val points = Array(count) { index -> MotionEvent.PointerCoords().also {
                    it.x = web.width * (if (index == 0) x else requireNotNull(second))
                    it.y = web.height * .46f
                    it.pressure = 1f
                    it.size = 1f
                } }
                test.runOnMainSync {
                    val event = MotionEvent.obtain(start, SystemClock.uptimeMillis(), action, count, ids, points,
                        0, 0, 1f, 1f, 0, 0, InputDevice.SOURCE_TOUCHSCREEN, 0)
                    web.dispatchTouchEvent(event)
                    event.recycle()
                }
                SystemClock.sleep(20)
            }
            val index = 1 shl MotionEvent.ACTION_POINTER_INDEX_SHIFT
            send(MotionEvent.ACTION_DOWN, .44f)
            if (pinch) send(MotionEvent.ACTION_POINTER_DOWN or index, .44f, .56f)
            for (i in 1..12) {
                val step = i * .02f
                if (pinch) send(MotionEvent.ACTION_MOVE, .44f - step, .56f + step)
                else send(MotionEvent.ACTION_MOVE, .44f + step)
            }
            if (pinch) send(MotionEvent.ACTION_POINTER_UP or index, .2f, .8f)
            send(MotionEvent.ACTION_UP, if (pinch) .2f else .68f)
            device.waitForIdle()
        }
        fun activate(label: String) {
            // WebView exposes virtual descendants. Walk them directly as for
            // the editor above and activate the action without coordinates.
            fun find(node: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
                if (node == null) return null
                if (node.isClickable && (node.text?.toString() == label || node.contentDescription?.toString() == label))
                    return node
                for (i in 0 until node.childCount) find(node.getChild(i))?.let { return it }
                return null
            }
            val action = device.wait(Condition<UiDevice, AccessibilityNodeInfo?> {
                find(test.uiAutomation.rootInActiveWindow)
            }, 5_000)
            checkNotNull(action)
            check(action.performAction(AccessibilityNodeInfo.ACTION_CLICK))
        }
        val stable = "Math.abs(visualViewport.scale - 1) < .01 && document.querySelector('[data-refreshes]').dataset.refreshes === '0'"
        val matrix = "new DOMMatrix(getComputedStyle(document.querySelector('.image-stage img')).transform)"
        fun tasks() = await("$stable && !document.querySelector('.image-stage') && document.querySelector('.fixture-row').offsetWidth")
        drag(true)
        tasks()
        button("Open fixture image").click()
        await("document.querySelector('.image-stage img')?.naturalWidth > 0")
        // Decoded dimensions can precede the first frame with the viewer's
        // touch target. Synchronize with WebView before injecting both fingers.
        val ready = CountDownLatch(1)
        test.runOnMainSync {
            web.postVisualStateCallback(0, object : WebView.VisualStateCallback() {
                override fun onComplete(requestId: Long) = ready.countDown()
            })
        }
        check(ready.await(5, TimeUnit.SECONDS))
        drag(true)
        await("$stable && $matrix.a > 2 && Math.abs($matrix.e) < 5")
        drag(false)
        await("$stable && $matrix.a > 2 && $matrix.e > 20")
        button("Fit image").click()
        await("$stable && $matrix.isIdentity")
        activate("Zoom image")
        await("$stable && $matrix.a == 2")
        device.pressBack()
        tasks()
        drag(true)
        tasks()
        activate("Refresh Task list")
        await("document.querySelector('[data-refreshes]').dataset.refreshes === '1'")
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
        val jpg = ByteArrayOutputStream()
        Bitmap.createBitmap(8, 8, Bitmap.Config.ARGB_8888).apply {
            compress(Bitmap.CompressFormat.PNG, 100, png)
            compress(Bitmap.CompressFormat.JPEG, 100, jpg)
            recycle()
        }
        try {
            for ((name, mime, bytes) in listOf(
                Triple("page.pdf", "application/pdf", pdf.toByteArray()),
                Triple("image.png", "image/png", png.toByteArray()),
                Triple("photo.jpg", "image/jpg", jpg.toByteArray()),
            )) {
                val result = render(name, bytes)
                check(result["pages"] == 1 && result["frameOnly"] == false && "detail" !in result)
                val src = result["src"] as String
                check(previews.take(src + "?wrong") == null)
                requireNotNull(previews.take(src)).data.use { check(it.read() == 137) }
                check(previews.take(src) == null)

                val digest = bytes.toByteString().sha256().hex()
                val key = "$digest:$name:$mime".encodeUtf8().sha256().hex()
                val queue = QueueFile("attachment-$key.${name.substringAfterLast('.')}", mime)
                val headers = Headers.headersOf("Content-Length", bytes.size.toString(), "ETag", "\"$digest\"",
                    "Content-Type", "application/octet-stream")
                val saved = previews.download(Preview(name, 0, null, bytes.size, queue),
                    Buffer().write(bytes), Work("current"), headers)
                check(saved["kind"] == result["kind"])
                previews.clear("previous")
                requireNotNull(previews.take(saved["src"] as String)).data.use { check(it.read() == 137) }
            }
            // A portrait JPEG stored sideways and a transparent panorama.
            val target = Bitmap.createBitmap(1800, 300, Bitmap.Config.ARGB_8888)
            val wide = ByteArrayOutputStream()
            target.eraseColor(Color.TRANSPARENT)
            target.setPixel(82, 70, Color.RED)
            check(target.compress(Bitmap.CompressFormat.PNG, 100, wide))
            val sideways = ByteArrayOutputStream()
            target.eraseColor(Color.BLUE)
            android.graphics.Canvas(target).drawRect(0f, 0f, 900f, 300f,
                android.graphics.Paint().apply { color = Color.RED })
            check(target.compress(Bitmap.CompressFormat.JPEG, 100, sideways))
            target.recycle()
            val exif = "ffe1002245786966000049492a0008000000010012010300010000000600000000000000".decodeHex()
            val rotated = sideways.toByteArray().let { it.copyOfRange(0, 2) + exif.toByteArray() + it.copyOfRange(2, it.size) }
            for ((name, data) in listOf("wide.png" to wide.toByteArray(), "rotated.jpg" to rotated)) {
                val result = render(name, data)
                val detail = result["detail"] as Map<*, *>
                check(detail["width"] == if (name == "wide.png") 1800 else 300)
                requireNotNull(previews.take(result["src"] as String)).data.close()
                val args = mapOf("source" to detail["source"], "left" to 80.0, "top" to 60.0,
                    "right" to 120.0, "bottom" to 90.0, "sample" to 1.0)
                val url = previews.region(args, Work("region"))["src"] as String
                val bitmap = requireNotNull(previews.take(url)).data.use { BitmapFactory.decodeStream(it) }
                check(previews.take(url) == null)
                check(bitmap.width == 40 && bitmap.height == 30)
                check(Color.red(bitmap.getPixel(2, 10)) > 245)
                if (name == "wide.png") check(bitmap.getPixel(3, 10) == Color.TRANSPARENT)
                bitmap.recycle()
                previews.clear()
                check(runCatching { previews.region(args, Work("expired")) }.exceptionOrNull() is Failure)
            }
            // Two one-pixel frames played once, without an application loop extension.
            val gif = ("47494638396101000100800000000000ffffff" +
                "2c00000000010001000002024401002c00000000010001000002024c01003b").decodeHex()
            val still = render("once.gif", gif.toByteArray())
            check(still["frameOnly"] == true)
            requireNotNull(previews.take(still["src"] as String)).data.use { check(it.read() == 137) }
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
        text("Choose view · Compare tile providers").click()
        // WebView can expose aria-pressed choices as toggle buttons.
        node(By.text("Results"), "Results").click()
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
        fontScale(activity, 1.5f)
        button("Back to evidence")
        check(device.wait(Until.gone(By.text("Offline map coverage")), 10_000))
        node(reply(), "large type reply")
        fontScale(activity, 1.0f)
        text("Offline map coverage")
        awaitReply("CheckRoute", 9, "before recreation")
        val monitor = test.addMonitor(MainActivity::class.java.name, null, false)
        test.runOnMainSync { activity.recreate() }
        val replacement = checkNotNull(test.waitForMonitorWithTimeout(monitor, 10_000))
        check(replacement !== activity && activity.isDestroyed)
        awaitComparison(replacement, 9)
        check(device.pressDPadLeft())
        awaitComparison(replacement, 8)
        check(device.pressDPadRight())
        awaitComparison(replacement, 9)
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
        button("Menu").click()
        button("Queue").click()
        text("Maps · 1 draft")
        button("Retry interrupted downloads").click()
        text("Maps · Draft")
        // Accessibility rounds adjacent CSS bounds outwards to device pixels.
        val menuBounds = button("Menu").visibleBounds
        val backBounds = button("Back to lanes").visibleBounds
        check(menuBounds.centerX() < backBounds.left && menuBounds.right < backBounds.centerX())
        button("Menu").click()
        button("Tasks")
        device.pressBack()
        text("Maps · Draft")
        resize(expanded)
        check(device.wait(Until.gone(By.text("Maps · 1 draft")), 5000))
        button("More").click()
        button("Show list").click()
        text("Maps · 1 draft")
        button("More").click()
        button("Hide list").click()
        check(device.wait(Until.gone(By.text("Maps · 1 draft")), 5000))
        button("More").click()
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
        resize(expanded)
        check(button("More").visibleBounds.right > 1400)
        button("Menu").click()
        button("Test separating fold").click()
        // The header and the drawer must stay entirely on one safe side.
        val folded = Condition<UiDevice, Boolean> { screen ->
            val menu = screen.findObject(By.clazz("android.widget.Button").text("Back to lanes"))?.visibleBounds
            val more = screen.findObject(By.clazz("android.widget.Button").text("More"))?.visibleBounds
            menu != null && more != null && (more.right in 1..1090 || menu.left >= 1170)
        }
        check(device.wait(folded, 10_000)) { "Header did not move into the folded pane" }
        button("Menu").click()
        val tasks = button("Tasks")
        check(tasks.visibleBounds.right <= 1090)
        tasks.click()
        text("Compare tile providers").click()
        text("Reply to lead")
        check(text("Tune map contrast").visibleBounds.right <= 1090)
        check(text("Reply to lead").visibleBounds.left >= 1170)
    }
}
