package io.aoagents.android

import android.app.Instrumentation
import android.content.ContentValues
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Canvas
import android.provider.MediaStore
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

    private fun icon(label: String) = checkNotNull(device.wait(Until.findObject(By.desc(label)), 10000)).also {
        val minimum = (48 * test.targetContext.resources.displayMetrics.density).toInt()
        check(it.visibleBounds.width() >= minimum && it.visibleBounds.height() >= minimum && it.isFocusable)
    }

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

    private fun survey(): android.app.Activity {
        val context = test.targetContext
        check(context.packageName == "io.aoagents.android.fixture")
        device.executeShellCommand("wm size reset")
        val activity = test.startActivitySync(Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        enterWorkspace(activity)
        text("Choose view · Tasks")
        text("Review Planning result")
        text("Survey creek crossings").click()
        return activity
    }

    private fun enterWorkspace(activity: android.app.Activity) {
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
    }

    // Only substitute the DocumentsUI choice. The paired WebView imports the
    // JPEG, stages it, saves the binding through DraftChannel and sends it.
    @Test fun attachedReply() {
        val activity = survey()
        val editor = checkNotNull(device.wait(Until.findObject(By.clazz("android.widget.EditText")), 10000))
        editor.text = "Review this screenshot"
        val target = checkNotNull(device.wait(Until.findObject(By.text("Send message").enabled(true)), 10000)).visibleBounds
        val name = "Screenshot_2026-12-30-22-21-32-65_fc7dae0525afffca7c529b7395a95e62.jpg"
        val resolver = activity.contentResolver
        val uri = requireNotNull(resolver.insert(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, ContentValues().apply {
            put(MediaStore.MediaColumns.DISPLAY_NAME, name)
            put(MediaStore.MediaColumns.MIME_TYPE, "image/jpeg")
            put(MediaStore.MediaColumns.IS_PENDING, 1)
        }))
        val picker = object : Instrumentation.ActivityMonitor() {
            override fun onStartActivity(intent: Intent) = if (intent.action == Intent.ACTION_OPEN_DOCUMENT)
                Instrumentation.ActivityResult(android.app.Activity.RESULT_OK, Intent().setData(uri)) else null
        }
        test.addMonitor(picker)
        try {
            test.runOnMainSync {
                val view = requireNotNull(visibleBrowser(activity.window.decorView))
                val bitmap = Bitmap.createBitmap(view.width, view.height, Bitmap.Config.ARGB_8888)
                view.draw(Canvas(bitmap))
                requireNotNull(resolver.openOutputStream(uri)).use {
                    check(bitmap.compress(Bitmap.CompressFormat.JPEG, 90, it))
                }
                bitmap.recycle()
            }
            checkNotNull(device.wait(Until.findObject(By.text("Attach files").enabled(true)), 10000)).click()
            // WebView 124 can keep the pre-picker accessibility tree. Check the
            // rendered controls, then tap the original Android Send target.
            val result = LinkedBlockingQueue<String>()
            check(device.wait(Condition<UiDevice, Boolean> {
                test.runOnMainSync {
                    requireNotNull(visibleBrowser(activity.window.decorView)).evaluateJavascript("""(() => {
                        const file = document.querySelector('.reply button[aria-label="1 file · $name"]')
                        const send = document.querySelector('.reply button[aria-label="Send message"]:enabled')
                        return file?.textContent.includes("$name") && !!send && [file, send].every(button => {
                            const r = button.getBoundingClientRect()
                            return r.width >= 48 && r.height >= 48 &&
                                button.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2))
                        })
                    })()""") { result.offer(it) }
                }
                result.poll(2, TimeUnit.SECONDS) == "true"
            }, 10000))
            check(device.click(target.centerX(), target.centerY()))
            text("Message accepted")
            check(editor.text.isNullOrEmpty())
        } finally {
            test.removeMonitor(picker)
            resolver.delete(uri, null, null)
        }
    }

    // Use real DocumentsUI on a fresh offline AVD. pairing-smoke reads the
    // Downloads files back independently and checks the original host bytes.
    @Test fun archiveDownloads() = saveOriginals(prompt = false, archive = true)
    @Test fun saveOriginals() = saveOriginals(prompt = false)
    @Test fun promptDownloads() = saveOriginals(prompt = true)

    private fun saveOriginals(prompt: Boolean, archive: Boolean = false) {
        val activity = survey()
        val draft = By.clazz("android.widget.EditText")
        checkNotNull(device.wait(Until.findObject(draft), 10000)).text = "Draft"
        val intents = LinkedBlockingQueue<Intent>()
        val monitor = object : Instrumentation.ActivityMonitor() {
            override fun onStartActivity(intent: Intent): Instrumentation.ActivityResult? {
                if (intent.action == Intent.ACTION_CREATE_DOCUMENT) intents.offer(intent)
                return null
            }
        }
        test.addMonitor(monitor)
        fun choose(name: String, label: String = "Download $name") {
            val control = checkNotNull(device.wait(Until.findObject(By.text(label).enabled(true)), 15000))
            val minimum = 48 * activity.resources.displayMetrics.density
            check(control.visibleBounds.width() >= minimum && control.visibleBounds.height() >= minimum)
            control.click()
            val intent = checkNotNull(intents.poll(10, TimeUnit.SECONDS))
            check(intent.hasCategory(Intent.CATEGORY_OPENABLE))
            check(intent.getStringExtra(Intent.EXTRA_TITLE) == name)
            check(intent.type == when (name.substringAfterLast('.')) {
                "zip" -> "application/zip"
                "txt" -> "text/plain"
                "md" -> "text/markdown"
                "pdf" -> "application/pdf"
                "gif" -> "image/gif"
                "png" -> "image/png"
                "webp" -> "image/webp"
                else -> "application/octet-stream"
            })
            checkNotNull(device.wait(Until.findObject(By.clazz("android.widget.EditText").text(name)), 10000))
        }
        fun confirm() {
            checkNotNull(device.wait(Until.findObject(By.text(java.util.regex.Pattern.compile("(?i)save"))), 10000)).click()
        }
        fun save(name: String) {
            confirm()
            text("Saved $name")
            text("Task files")
        }
        if (prompt) {
            savePromptFiles(activity, { choose(it) }, ::confirm)
            check(intents.isEmpty())
            test.removeMonitor(monitor)
            return
        }
        text("Choose view · Survey creek crossings").click()
        checkNotNull(device.wait(Until.findObject(By.text("Results")), 10000)).click()
        if (archive) {
            text("Bundle.zip ·").click()
            val web = requireNotNull(visibleBrowser(activity.window.decorView))
            fun open(name: String) {
                val row = """Array.from(document.querySelectorAll('.archive-reader .action-row'))
                    .find(row => row.querySelector('bdi')?.textContent === '$name')"""
                waitForWeb(web, "($row)?.offsetHeight >= 48")
                test.runOnMainSync { web.evaluateJavascript("($row).click()", null) }
            }
            fun expectContent(marker: String) = waitForWeb(web,
                """document.querySelector('.archive-reader .source')?.innerText.includes('$marker')""")
            text("North folder")
            text("File actions").click()
            choose("Bundle.zip", "Download ZIP · Bundle.zip")
            confirm()
            text("Saved Bundle.zip")
            for ((index, folder) in listOf("North", "South").withIndex()) {
                open(folder)
                open("Site.txt")
                val marker = if (index == 0) "Upper crossing" else "Lower crossing"
                expectContent(marker)
                text("File actions").click()
                choose("Site.txt", "Download file · Site.txt")
                device.findObject(By.clazz("android.widget.EditText").text("Site.txt")).text = "$folder-Site.txt"
                confirm()
                text("Saved $folder-Site.txt")
                expectContent(marker)
                text("Back to $folder").click()
                text("Back to Bundle.zip").click()
            }
            open("Atlas.pdf")
            text("Page 1 of 38")
            text("Next").click()
            for (cancel in listOf(true, false)) {
                text("Page 2 of 38")
                text("File actions").click()
                choose("Atlas.pdf", "Download file · Atlas.pdf")
                if (cancel) {
                    device.setOrientationLeft()
                    device.waitForIdle()
                    device.pressBack()
                } else {
                    confirm()
                    text("Saved Atlas.pdf")
                }
            }
            text("Page 2 of 38")
            device.setOrientationNatural()
            device.waitForIdle()
            text("Back to Bundle.zip").click()
            // This PDF passes CRC but exceeds the renderer's 2,000-page limit.
            open("Index.pdf")
            text("This device couldn’t render the preview.")
            text("File actions").click()
            choose("Index.pdf", "Download file · Index.pdf")
            confirm()
            text("Saved Index.pdf")
            text("Back to Bundle.zip").click()
            for (name in listOf("Export.bin", "Empty.bin")) {
                open(name)
                choose(name, "Download file · $name")
                confirm()
                text("Saved $name")
                text("No preview for this file type.")
            }
            check(intents.isEmpty())
            test.removeMonitor(monitor)
            return
        }
        choose("Design.bin")
        device.waitForIdle()
        // DocumentsUI publishes its accessibility tree before the window
        // transition finishes. Capture the system surface after it settles.
        android.os.SystemClock.sleep(750)
        check(device.takeScreenshot(File(activity.cacheDir, "picker.png")))
        device.pressBack()
        text("Task files")
        device.waitForIdle()
        check(device.wait(Until.hasObject(By.text("Download Design.bin").enabled(true)), 15000))
        openAfterPicker(activity, "Design.bin ·")
        text("Preview unavailable")
        choose("Design.bin", "Download")
        device.setOrientationLeft()
        device.waitForIdle()
        confirm()
        text("Saved Design.bin")
        text("Preview unavailable")
        text("Close Design.bin").click()
        device.setOrientationNatural()
        device.waitForIdle()
        choose("Survey.txt")
        save("Survey.txt")
        device.waitForIdle()
        // The fixture writes unrelated bytes after AO inspects the empty
        // destination, once with a successful read and once with early EOF.
        for (name in listOf("Outside.txt", "Edited.txt")) {
            choose("Notes.txt")
            device.findObject(By.clazz("android.widget.EditText").text("Notes.txt")).text = name
            confirm()
            check(device.wait(Until.hasObject(By.text("Retry")), 15000))
            check(device.executeShellCommand("cat /sdcard/Download/$name") == "external")
            text("Dismiss download error").click()
            device.waitForIdle()
        }
        // An interrupted response must not leave an empty file. Retry the
        // original pin into the same folder and accept a user-edited name.
        choose("Notes.txt")
        confirm()
        checkNotNull(device.wait(Until.findObject(By.text("Retry").enabled(true)), 15000)).click()
        checkNotNull(intents.poll(10, TimeUnit.SECONDS))
        checkNotNull(device.wait(Until.findObject(By.clazz("android.widget.EditText").text("Notes.txt")), 10000))
            .text = "Field.txt"
        save("Field.txt")
        // The status floats above the file list and can intercept the next tap.
        check(device.wait(Until.gone(By.textContains("Saved Field.txt")), 10000))
        // Save from each reader, with page two and a still frame on screen.
        // After the chooser the reconnected reader must show the same file.
        for ((name, marker) in listOf("Checks.pdf" to "Page 2 of 38", "River.gif" to "Still preview", "Review.md" to "Current v2")) {
            device.waitForIdle()
            checkNotNull(device.wait(Until.findObject(By.textContains("$name ·").enabled(true)), 15000)).click()
            if (name.endsWith(".pdf")) {
                text("Page 1 of 38")
                device.waitForIdle()
                text("Next").click()
            }
            text(marker)
            text("File actions").click()
            if (name == "Review.md") {
                text("Saved versions").click()
                choose("Review (v1).md", "Download version 1")
                device.findObject(By.clazz("android.widget.EditText").text("Review (v1).md")).text = name
            } else choose(name, "Download")
            confirm()
            text("Saved $name")
            text(marker)
            text("Close $name").click()
            text("Task files")
        }
        text("Choose view · Survey creek crossings").click()
        checkNotNull(device.wait(Until.findObject(By.text("Chat")), 10000)).click()
        checkNotNull(device.wait(Until.findObject(By.clazz("android.widget.EditText").text("Draft")), 10000))
        check(intents.isEmpty())
        test.removeMonitor(monitor)
    }

    private fun waitForWeb(web: WebView, condition: String) {
        check(device.wait(Condition<UiDevice, Boolean> {
            val result = LinkedBlockingQueue<String>()
            test.runOnMainSync { web.evaluateJavascript(condition) { result.offer(it) } }
            result.poll(2, TimeUnit.SECONDS) == "true"
        }, 30000))
    }

    // DocumentsUI can leave stale accessibility bounds on the WebView. Check
    // the visible target and open it in the same document as the archive rows.
    private fun openAfterPicker(activity: android.app.Activity, label: String) {
        val web = requireNotNull(visibleBrowser(activity.window.decorView))
        val button = """document.querySelector('button[aria-label^="$label"]:enabled')"""
        waitForWeb(web, """(() => {
            const row = $button
            if (!row || document.querySelector('.download-notice')) return false
            const r = row.getBoundingClientRect()
            return r.height >= 48 && r.width >= 48 &&
                row.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2))
        })()""")
        test.runOnMainSync { web.evaluateJavascript("$button.click()", null) }
    }

    private fun savePromptFiles(activity: android.app.Activity, choose: (String) -> Unit, confirm: () -> Unit) {
        text("Brief.bin").click()
        choose("Brief.bin")
        confirm()
        text("Saved Brief.bin")
        openAfterPicker(activity, "Open Map.webp")
        text("render the preview")
        choose("Map.webp")
        confirm()
        text("Saved Map.webp")
        device.pressBack()
        text("Open Map.png").click()
        text("Expand image").click()
        val web = requireNotNull(visibleBrowser(activity.window.decorView))
        // Expand can be tapped before the overview has finished decoding.
        waitForWeb(web, "document.querySelector('.image-stage img')?.naturalWidth > 0")
        test.runOnMainSync { web.evaluateJavascript("document.querySelector('.media-zoom').click()", null) }
        val zoomed = """document.querySelector('.image-stage img')?.style.transform.includes('scale(2)') &&
            document.querySelector('.image-detail img')?.naturalWidth > 0"""
        waitForWeb(web, zoomed)
        text("File actions").click()
        choose("Map.png")
        device.waitForIdle()
        check(device.takeScreenshot(File(activity.cacheDir, "map-picker.png")))
        confirm()
        text("Saved Map.png")
        // The new foreground client must supply real detail at the same zoom.
        waitForWeb(web, zoomed)
        text("Exit full screen").click()
        text("Expand image")
        device.pressBack()
        checkNotNull(device.wait(Until.findObject(By.clazz("android.widget.EditText").text("Draft")), 10000))
    }

    @Test fun changeDownloads() {
        val activity = survey()
        val web = requireNotNull(visibleBrowser(activity.window.decorView))
        text("Choose view · Survey creek crossings").click()
        text("Changes").click()
        waitForWeb(web, "document.querySelector('.changed-row')?.offsetHeight >= 48")
        test.runOnMainSync { web.evaluateJavascript("document.querySelector('.changed-row').click()", null) }
        for ((version, name) in listOf("working file" to "Trail.txt", "base version" to "Base.png")) {
            // Check the rendered controls in the same WebView across picker returns.
            val download = """document.querySelector('button[aria-label="Download · Trail.txt"]:enabled')"""
            val choice = """Array.from(document.querySelectorAll('.change-version:enabled'))
                .find(button => button.innerText.startsWith('Download $version'))"""
            for (target in listOf(download, choice)) {
                waitForWeb(web, "($target)?.offsetHeight >= 48")
                test.runOnMainSync { web.evaluateJavascript("($target).click()", null) }
            }
            checkNotNull(device.wait(Until.findObject(By.clazz("android.widget.EditText").text(name)), 15000))
            device.waitForIdle()
            checkNotNull(device.wait(Until.findObject(By.text(java.util.regex.Pattern.compile("(?i)save"))), 10000)).click()
            waitForWeb(web, """document.querySelector('.download-notice.saved .download-label')?.textContent === 'Saved $name'""")
            waitForWeb(web, """document.querySelector('.diff-reader')?.innerText.includes('Quote diff in Chat')""")
            device.waitForIdle()
        }
    }

    @Test fun reportDownloads() {
        val activity = survey()
        text("Saved survey").click()
        text("Isolated chart ready")
        text("Change chart").click()
        text("Crossings 400000 count 1")
        val original = checkNotNull(visibleBrowser(activity.window.decorView))
        test.runOnMainSync { original.scrollTo(0, 180) }
        fun unchanged() {
            text("Crossings 400000 count 1")
            test.runOnMainSync {
                check(original === visibleBrowser(activity.window.decorView))
                check(original.scrollY == 180)
            }
        }
        fun picker(title: String) = checkNotNull(device.wait(
            Until.findObject(By.clazz("android.widget.EditText").text(title)), 15000))
        fun save() {
            checkNotNull(device.wait(Until.findObject(By.text(java.util.regex.Pattern.compile("(?i)save"))), 10000)).click()
        }
        val current = "Download Crossings.html · v2"
        icon(current).click()
        picker("Crossings.html")
        device.pressBack()
        unchanged()
        icon(current).click()
        picker("Crossings.html")
        save()
        unchanged()
        // The host publishes v3 during the transfer of v2.
        check(device.wait(Condition<UiDevice, Boolean> {
            device.executeShellCommand("stat -c %s /sdcard/Download/Crossings.html").trim() == "16777217"
        }, 30000))
        checkNotNull(device.findObject(By.descContains("Version history"))).click()
        text("Version 3 · Current")
        text("Version 2 · Saved")
        text("Download Crossings.html · v1").click()
        picker("Crossings (v1).html").text = "Earlier.html"
        save()
        text("Saved Earlier.html")
        text("Version 2 · Saved")
        device.pressBack()
        unchanged()
        icon("Version history · Saved · v2")
        device.pressKeyCode(android.view.KeyEvent.KEYCODE_ESCAPE)
        text("Saved survey")
    }

    @Test fun interactiveReport() {
        val context = test.targetContext
        val activity = survey()
        fun browser() = requireNotNull(visibleBrowser(activity.window.decorView))
        checkImageDetail(browser())
        val draft = By.clazz("android.widget.EditText")
        checkNotNull(device.wait(Until.findObject(draft), 10000)).click()
        device.executeShellCommand("input text Draft")
        device.pressDPadLeft()
        text("Saved survey").click()
        text("North bridge open")
        icon("Version history · Current · v2").click()
        text("Version 1 · Saved").click()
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
        val back = icon("Back")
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
        icon("Back").click()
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
        text("Open Results view").click()
        open()
        val backIcon = icon("Back")
        device.pressKeyCode(android.view.KeyEvent.KEYCODE_TAB)
        test.runOnMainSync {
            val header = (browser().parent as ViewGroup).getChildAt(0) as ViewGroup
            check(header.getChildAt(0).requestFocus())
        }
        check(backIcon.isFocusable)
        check(device.wait(Until.hasObject(By.desc("Back").focused(true)), 5000))
        device.pressEnter()
        text("Preview HTML")
        open()
        test.runOnMainSync { check(WebViewCompat.getWebViewRenderProcess(browser())?.terminate() == true) }
        text("The viewer stopped")
        device.pressBack()
        open()
        device.pressHome()
        check(device.wait(Until.gone(By.text("Change chart")), 10000))
        device.executeShellCommand("wm size reset")
    }

    private inner class Display {
        init {
            device.setOrientationNatural()
            device.executeShellCommand("wm density 320")
        }
        val activity = survey()
        val shell = requireNotNull(visibleBrowser(activity.window.decorView))
        fun resize(width: Int, height: Int) {
            // The taskbar inset changes between phone and tablet mode.
            // Measure the current window again after that transition settles.
            fun matches(): Boolean {
                var ready = false
                test.runOnMainSync { ready = shell.width == 2 * width && shell.height == 2 * height }
                return ready
            }
            repeat(6) {
                if (matches()) return
                val insets = device.displayHeight - shell.height
                device.executeShellCommand("wm size ${2 * width}x${2 * height + insets}")
                if (device.wait(Condition<UiDevice, Boolean> { matches() }, 1700)) {
                    device.waitForIdle()
                    if (matches()) return
                }
            }
            check(matches())
        }
        fun capture(name: String) {
            if (name.endsWith("wide")) resize(692, 716) else resize(351, 758)
            // Accessibility can see the marker a frame before WebView paints it.
            val painted = java.util.concurrent.CountDownLatch(1)
            test.runOnMainSync {
                val view = requireNotNull(visibleBrowser(activity.window.decorView))
                view.postVisualStateCallback(1, object : WebView.VisualStateCallback() {
                    override fun onComplete(requestId: Long) {
                        view.postOnAnimation { view.postOnAnimation { painted.countDown() } }
                    }
                })
            }
            check(painted.await(5, TimeUnit.SECONDS))
            device.waitForIdle()
            File(activity.cacheDir, "viewer-memory.txt").appendText("$name ${android.os.Debug.getPss()} KiB PSS\n")
            val location = IntArray(2)
            test.runOnMainSync { shell.getLocationOnScreen(location) }
            val screen = test.uiAutomation.takeScreenshot()
            val content = Bitmap.createBitmap(screen, location[0], location[1], shell.width, shell.height)
            File(activity.cacheDir, "$name.png").outputStream().use {
                check(content.compress(Bitmap.CompressFormat.PNG, 100, it))
            }
            content.recycle()
            screen.recycle()
        }
    }

    @Test fun cancelVersionSwitch() {
        val activity = survey()
        text("Saved survey").click()
        text("Isolated chart ready")
        val original = requireNotNull(visibleBrowser(activity.window.decorView))
        icon("Version history · Current · v2").click()
        text("Version 1 · Saved").click()
        text("Cancel").click()
        text("Saved survey")
        test.runOnMainSync { check(original.parent == null) }
    }

    @Test fun splitEscape() {
        val activity = survey()
        val shell = requireNotNull(visibleBrowser(activity.window.decorView))
        try {
            text("Saved survey").click()
            text("Isolated chart ready")
            device.executeShellCommand("wm size 2260x2400")
            device.waitForIdle()
            icon("Show beside task").click()
            text("Choose view · Survey creek crossings").click()
            val results = By.text("Results")
            check(device.wait(Until.hasObject(results), 10000))
            test.runOnMainSync { check(shell.hasFocus()) }
            device.pressKeyCode(android.view.KeyEvent.KEYCODE_ESCAPE)
            check(device.wait(Until.gone(results), 5000))
            text("Saved survey")
            icon("Expand report")
            text("Isolated chart ready")
            icon("Back").click()
            text("Saved survey")
        } finally {
            device.executeShellCommand("wm size reset")
        }
    }

    @Test fun dismissOfflineReport() {
        val activity = survey()
        text("Saved survey").click()
        text("Isolated chart ready")
        val original = requireNotNull(visibleBrowser(activity.window.decorView))
        icon("Download Crossings.html · v2").click()
        check(device.wait(Until.hasObject(By.clazz("android.widget.EditText").text("Crossings.html")), 15000))
        device.pressBack()
        text("Reconnect to the original host")
        test.runOnMainSync { check(original.parent != null && !original.isShown) }
        device.pressBack()
        check(device.wait(Until.gone(By.textContains("Reconnect to the original host")), 5000))
        test.runOnMainSync { check(original.parent == null) }
    }

    @Test fun recreateDuringSave() = recreateSave("Recreated.html", fromRow = false)

    @Test fun restoredChooserOwnership() = recreateSave("Row.html", fromRow = true)

    private fun recreateSave(name: String, fromRow: Boolean) {
        val activity = survey()
        text("Saved survey").click()
        icon("Version history · Current · v2").click()
        if (fromRow) text("Download Crossings.html · v1").click()
        else {
            text("Version 1 · Saved").click()
            text("Bridge checks underway")
            icon("Download Crossings.html · v1").click()
        }
        val picker = By.clazz("android.widget.EditText").text("Crossings (v1).html")
        check(device.wait(Until.hasObject(picker), 15000))
        val monitor = test.addMonitor(MainActivity::class.java.name, null, false)
        test.runOnMainSync { activity.recreate() }
        check(device.wait(Condition<UiDevice, Boolean> { activity.isDestroyed }, 10000))
        checkNotNull(device.findObject(picker)).text = name
        checkNotNull(device.findObject(By.text(java.util.regex.Pattern.compile("(?i)save")))).click()
        val replacement = checkNotNull(test.waitForMonitorWithTimeout(monitor, 10000))
        // The replacement can be created behind DocumentsUI before resume.
        check(device.wait(Condition<UiDevice, Boolean> { replacement.hasWindowFocus() }, 10000))
        enterWorkspace(replacement)
        if (fromRow) {
            icon("Version history · Current · v2").click()
            text("Download Crossings.html · v2")
            val shell = requireNotNull(visibleBrowser(replacement.window.decorView))
            // The new shell numbers its first download 1 again. Observe its
            // native reply and replay a late Cancel while v1 is transferring.
            test.runOnMainSync {
                shell.evaluateJavascript("""
                    document.querySelector('[aria-label="Download Crossings.html · v2"]').click();
                    const respond = aoDownloads.onmessage;
                    aoDownloads.onmessage = event => {
                        const {id, handle, status} = JSON.parse(event.data);
                        window.busy = id === '1' && status === 'BUSY';
                        aoDownloads.postMessage(JSON.stringify({v:1, id, handle, op:'cancel'}));
                        respond(event);
                    };
                """.trimIndent(), null)
            }
            val result = LinkedBlockingQueue<String>()
            check(device.wait(Condition<UiDevice, Boolean> {
                test.runOnMainSync { shell.evaluateJavascript("window.busy") { result.offer(it) } }
                result.poll(2, TimeUnit.SECONDS) == "true"
            }, 5000))
            device.pressBack()
        }
        icon("Back").click()
        text("Saved survey")
        check(device.wait(Condition<UiDevice, Boolean> {
            device.executeShellCommand("stat -c %s /sdcard/Download/$name").trim() == "4194304"
        }, 30000))
    }

    @Test fun reportAppearance() = with(Display()) {
        try {
            for (mode in listOf("dark", "light", "large")) {
                val scale = if (mode == "large") 1.3f else 1f
                device.executeShellCommand("settings put system font_scale $scale")
                check(device.wait(Condition<UiDevice, Boolean> {
                    activity.resources.configuration.fontScale == scale
                }, 10000))
                val theme = if (mode == "light") "light" else "dark"
                test.runOnMainSync {
                    shell.evaluateJavascript("""
                        document.documentElement.dataset.theme = '$theme';
                        document.documentElement.dataset.density = 'compact';
                    """.trimIndent(), null)
                }
                resize(351, 758)
                text("Saved survey").click()
                text("Isolated chart ready")
                capture("$mode-view-cover")
                icon("Back")
                icon("Download Crossings.html · v2")
                icon("Version history · Current · v2")
                test.runOnMainSync {
                    val header = (visibleBrowser(activity.window.decorView)!!.parent as ViewGroup).getChildAt(0) as ViewGroup
                    check(header.height == 104 && header.getChildAt(1).width >= 240)
                    check((header.getChildAt(2) as android.widget.Button).text == "v2")
                    check(header.getChildAt(0) is android.widget.ImageButton)
                }
                capture("$mode-view-wide")
                checkNotNull(device.findObject(By.descContains("Version history"))).click()
                text("Version 1 · Saved")
                capture("$mode-menu-wide")
                capture("$mode-menu-cover")
                text("Version 2 · Current")
                text("Download Crossings.html · v1")
                device.pressBack()
                text("Isolated chart ready")
                device.pressBack()
                text("Saved survey")
            }
        } finally {
            device.executeShellCommand("settings put system font_scale 1")
            device.executeShellCommand("wm size reset")
            device.executeShellCommand("wm density reset")
        }
    }

    @Test fun restoreDelayedReport() {
        val activity = survey()
        try {
            device.executeShellCommand("wm size 920x1580")
            device.waitForIdle()
            // Recreate with a historical revision open. Only that exact
            // version may be fetched again, with native scroll restored.
            text("Saved survey").click()
            icon("Version history · Current · v2").click()
            text("Version 1 · Saved").click()
            text("Isolated chart ready")
            val original = requireNotNull(visibleBrowser(activity.window.decorView))
            test.runOnMainSync { original.evaluateJavascript("populateTable()", null) }
            text("Table ready")
            test.runOnMainSync { original.scrollTo(0, 2400) }
            device.waitForIdle()
            test.runOnMainSync { check(original.scrollY == 2400 && original.height < 2400) }
            val monitor = test.addMonitor(MainActivity::class.java.name, null, false)
            test.runOnMainSync { activity.recreate() }
            val replacement = checkNotNull(test.waitForMonitorWithTimeout(monitor, 10000))
            enterWorkspace(replacement)
            icon("Version history · Saved · v1")
            val restored = requireNotNull(visibleBrowser(replacement.window.decorView))
            fun rendered(condition: String): Boolean {
                val result = LinkedBlockingQueue<String>()
                return device.wait(Condition<UiDevice, Boolean> {
                    test.runOnMainSync { restored.evaluateJavascript(condition) { result.offer(it) } }
                    result.poll(2, TimeUnit.SECONDS) == "true"
                }, 8000)
            }
            check(rendered("typeof populateTable === 'function'"))
            // Some WebView versions remember an out-of-range native offset.
            // Simulate those that clamp it when the short first layout paints.
            test.runOnMainSync {
                restored.scrollTo(0, 0)
                restored.evaluateJavascript("populateTable()", null)
            }
            val belowFold = rendered("document.querySelector('#result').textContent === 'Table ready' && scrollY > innerHeight")
            var y = 0
            test.runOnMainSync { y = restored.scrollY }
            device.pressBack()
            text("Saved survey")
            check(belowFold && y == 2400)
        } finally {
            device.executeShellCommand("wm size reset")
        }
    }

    @Test fun largeReports() = with(Display()) {
        val baseline = InstrumentationRegistry.getArguments().getString("baseline") == "true"
        fun compare(theme: String) {
            resize(351, 758)
            text("Saved survey").click()
            val marker = if (baseline) "Preview limit" else "End of survey v6 / 21810381 bytes"
            text(marker)
            capture("$theme-cover")
            resize(692, 716)
            text(marker)
            capture("$theme-wide")
            if (!baseline && theme == "dark") {
                val split = checkNotNull(device.findObject(By.desc("Show beside task")))
                check(split.visibleBounds.width() >= 96 && split.visibleBounds.height() >= 96)
                for ((index, size) in listOf(52428799, 16777217, 16777215, 4194305, 4194303).withIndex()) {
                    val version = 5 - index
                    checkNotNull(device.findObject(By.descContains("Version history"))).click()
                    text("Version $version · Saved").click()
                    val end = "End of survey v$version / $size bytes"
                    text(end)
                    icon("Version history · Saved · v$version")
                    if (version == 5) {
                        resize(351, 758)
                        text(end)
                        capture("pinned")
                        resize(692, 716)
                    }
                }
            }
            device.pressBack()
            text("Saved survey")
        }
        try {
            compare("dark")
            device.executeShellCommand("settings put system font_scale 1.3")
            check(device.wait(Condition<UiDevice, Boolean> {
                activity.resources.configuration.fontScale == 1.3f
            }, 10000))
            test.runOnMainSync { shell.evaluateJavascript("document.documentElement.dataset.theme = 'light'", null) }
            compare("light")
        } finally {
            device.executeShellCommand("settings put system font_scale 1")
            device.executeShellCommand("wm size reset")
            device.executeShellCommand("wm density reset")
        }
    }

    @Test fun largeText() = with(Display()) {
        val baseline = InstrumentationRegistry.getArguments().getString("baseline") == "true"
        fun js(expression: String): Boolean {
            val result = LinkedBlockingQueue<String>()
            test.runOnMainSync { shell.evaluateJavascript("Boolean($expression)") { result.offer(it) } }
            return result.poll(3, TimeUnit.SECONDS) == "true"
        }
        fun await(expression: String) {
            check(device.wait(Condition<UiDevice, Boolean> { js(expression) }, 15000)) { expression }
        }
        fun click(label: String) {
            val button = "Array.from(document.querySelectorAll('button')).find(b => b.offsetWidth && b.innerText.includes('$label'))"
            await(button)
            js("$button.click()")
        }
        val pane = "document.querySelector('.reader .reading')"
        fun compare(theme: String) {
            resize(351, 758)
            js("Object.assign(document.documentElement.dataset,{theme:'$theme',density:'compact'})")
            click("field-notes.md")
            await("$pane?.innerText.includes('Cover display')")
            if (baseline) await("document.querySelector('.partial')")
            else {
                check(!js("$pane.innerText.includes('End of file')"))
                js("""(function scroll() {
                    const el = $pane;
                    if (!el || el.querySelector('.text-end')) return;
                    el.scrollTop = el.scrollHeight;
                    requestAnimationFrame(scroll);
                })()""")
                await("$pane.innerText.includes('End of file')")
                await("$pane.innerText.split('Ready for review.').length === 2")
            }
            fun position() {
                if (baseline) return
                js("$pane.scrollTop = $pane.scrollHeight")
                await("$pane.scrollTop + $pane.clientHeight >= $pane.scrollHeight - 2")
            }
            position()
            capture("$theme-text-cover")
            resize(692, 716)
            await("$pane.clientWidth > 0 && window.innerWidth === 692")
            if (!baseline) await("$pane.innerText.includes('Ready for review.')")
            position()
            capture("$theme-text-wide")
            device.pressBack()
            await("!$pane")
        }
        try {
            compare("dark")
            device.executeShellCommand("settings put system font_scale 1.3")
            await("window.aoWindow.scale > 1.2")
            compare("light")
        } finally {
            device.executeShellCommand("settings put system font_scale 1")
            device.executeShellCommand("wm size reset")
            device.executeShellCommand("wm density reset")
        }
    }

    @Test fun largeMedia() = with(Display()) {
        val baseline = InstrumentationRegistry.getArguments().getString("baseline") == "true"
        fun js(expression: String): Boolean {
            val result = LinkedBlockingQueue<String>()
            test.runOnMainSync { shell.evaluateJavascript("Boolean($expression)") { result.offer(it) } }
            return result.poll(3, TimeUnit.SECONDS) == "true"
        }
        fun await(expression: String) {
            check(device.wait(Condition<UiDevice, Boolean> { js(expression) }, 15000)) { expression }
        }
        fun click(label: String) {
            val button = "Array.from(document.querySelectorAll('button')).find(b => b.offsetWidth && b.innerText.includes('$label'))"
            await(button)
            js("$button.click()")
        }
        val image = "document.querySelector('.page-image')"
        val list = "document.querySelector('[aria-label=\"Archive contents\"]')"
        fun ready(name: String) {
            when {
                baseline && name != "below.pdf" -> text("Too large to preview")
                name.endsWith("zip") -> await(list)
                name.endsWith("pdf") -> await("$image?.naturalHeight === 1600")
                else -> await("$image?.naturalWidth === 500 && $image.complete && $image.clientHeight > 400")
            }
        }
        fun compare(theme: String) {
            js("Object.assign(document.documentElement.dataset,{theme:'$theme',density:'compact'})")
            for (name in listOf("display.png", "Checks.pdf", "screenshots.zip")) {
                resize(351, 758)
                click(name)
                ready(name)
                if (!baseline && name.endsWith("pdf")) {
                    repeat(3) { i ->
                        if (js("document.body.innerText.includes('Page ${i+1} of 38')")) {
                            click("Next")
                            await("$image?.naturalHeight === 1600 && document.body.innerText.includes('Page ${i+2} of 38')")
                        }
                    }
                    text("Page 4 of 38")
                }
                val label = theme + "-" + name.substringAfterLast('.')
                capture("$label-cover")
                resize(692, 716)
                if (!baseline && theme == "dark") {
                    // The Android window can settle before React moves the
                    // WebView reader out of its cover sheet and into the pane.
                    await("document.querySelector('.beside-reader .reader')?.clientWidth < 351")
                    ready(name)
                }
                capture("$label-wide")
                ready(name)
                if (!baseline && theme == "dark") {
                    if (name.endsWith("pdf")) {
                        resize(351, 758)
                        ready(name)
                        resize(692, 716)
                        ready(name)
                        text("Page 4 of 38")
                        click("Previous")
                        await("$image?.naturalHeight === 1600 && document.body.innerText.includes('Page 3 of 38')")
                        click("Next")
                        await("$image?.naturalHeight === 1600 && document.body.innerText.includes('Page 4 of 38')")
                    }
                    if (name.endsWith("png")) {
                        js("document.querySelector('[aria-label=\"Expand image\"]').click()")
                        await("document.querySelector('.image-stage img')?.naturalWidth")
                        val target = device.findObject(androidx.test.uiautomator.UiSelector().className("android.webkit.WebView"))
                        val x = shell.width / 2
                        val y = shell.height / 2
                        check(target.performTwoPointerGesture(android.graphics.Point(x - 35, y), android.graphics.Point(x + 35, y),
                            android.graphics.Point(x - 500, y), android.graphics.Point(x + 500, y), 24))
                        await("document.querySelector('.image-detail img')?.naturalWidth > 0")
                        capture("detail-wide")
                        device.pressBack()
                        await("!document.querySelector('.image-stage')")
                    }
                    if (name.endsWith("zip")) {
                        click("Maps")
                        click("unsafe.html")
                        await("$list?.innerText.includes('separately registered')")
                        click("display.png")
                        ready("display.png")
                        device.pressBack()
                        await("$list && document.activeElement.innerText.includes('display.png')")
                        capture("folder-wide")
                        device.pressBack()
                        await("$list && document.activeElement.innerText.includes('Maps')")
                    }
                }
                device.pressBack()
                await("!document.querySelector('.reader')")
            }
        }
        try {
            compare("dark")
            click("below.pdf")
            ready("below.pdf")
            device.pressBack()
            await("!document.querySelector('.reader')")
            device.executeShellCommand("settings put system font_scale 1.3")
            await("window.aoWindow.scale > 1.2")
            compare("light")
        } finally {
            device.executeShellCommand("settings put system font_scale 1")
            device.executeShellCommand("wm size reset")
            device.executeShellCommand("wm density reset")
        }
    }
}
