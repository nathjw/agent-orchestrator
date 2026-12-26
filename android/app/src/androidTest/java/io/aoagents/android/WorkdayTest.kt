package io.aoagents.android

import android.annotation.SuppressLint
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Canvas
import android.os.SystemClock
import android.view.ViewGroup
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.test.platform.app.InstrumentationRegistry
import androidx.test.uiautomator.UiDevice
import java.io.File
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import org.junit.Test

// Render the production bundle with in-memory ports in an isolated second
// WebView. The installed app's own WebView and bridges are never instrumented.
class WorkdayTest {
    private val test = InstrumentationRegistry.getInstrumentation()
    private val device = UiDevice.getInstance(test)

    @Test fun cover() = exercise(false)
    @Test fun expanded() = exercise(true)

    @SuppressLint("SetJavaScriptEnabled")
    private fun exercise(expanded: Boolean) {
        val context = test.targetContext
        check(context.packageName == "io.aoagents.android.fixture")
        val size = if (expanded) "2260x2400" else "reset"
        device.executeShellCommand("wm size $size")
        device.waitForIdle()
        val activity = test.startActivitySync(Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        lateinit var browser: WebView
        test.runOnMainSync {
            browser = WebView(activity)
            browser.settings.apply {
                blockNetworkLoads = true
                allowContentAccess = false
                allowFileAccess = false
                javaScriptEnabled = true
                domStorageEnabled = true // Synthetic sessionStorage in the test ports.
            }
            browser.webViewClient = object : WebViewClient() {
                override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest) = true

                override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse {
                    val path = if (request.url.toString() == "$ORIGIN/workday.js" && !request.isForMainFrame) "workday.js"
                        else assetPath(request.url.toString(), request.isForMainFrame, request.method)
                            ?: return WebResourceResponse("text/plain", "UTF-8", null)
                    val mime = when (path.substringAfterLast('.')) {
                        "html" -> "text/html"
                        "js" -> "text/javascript"
                        "css" -> "text/css"
                        "svg" -> "image/svg+xml"
                        else -> return WebResourceResponse("text/plain", "UTF-8", null)
                    }
                    val headers = mapOf("Content-Security-Policy" to
                        "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'none'")
                    return WebResourceResponse(mime, "UTF-8", 200, "OK", headers, test.context.assets.open(path))
                }
            }
            activity.addContentView(browser, ViewGroup.LayoutParams(-1, -1))
            browser.loadUrl("$ORIGIN/index.html")
        }
        val screenshot = File(context.cacheDir, "workday.png")
        screenshot.delete()
        try {
            val replies = LinkedBlockingQueue<String>()
            val deadline = SystemClock.elapsedRealtime() + 60_000
            val status = """
                window.failed ? 'failed' : window.phase !== 'passed' ? 'running'
                    : (innerWidth >= 660) === $expanded ? 'passed' : 'wrong size'
            """.trimIndent()
            while (true) {
                test.runOnMainSync { browser.evaluateJavascript(status) { replies.add(it) } }
                when (replies.poll(5, TimeUnit.SECONDS)) {
                    "\"passed\"" -> return
                    "\"running\"" -> check(SystemClock.elapsedRealtime() < deadline)
                    else -> error("Workday failed")
                }
                SystemClock.sleep(200)
            }
        } catch (failure: Throwable) {
            // Capture this synthetic view alone. Never screenshot the display,
            // the installed client, system overlays, or a pairing dialog.
            test.runOnMainSync {
                if (browser.width > 0 && browser.height > 0) {
                    val bitmap = Bitmap.createBitmap(browser.width, browser.height, Bitmap.Config.ARGB_8888)
                    browser.draw(Canvas(bitmap))
                    screenshot.outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
                    bitmap.recycle()
                }
            }
            throw failure
        } finally {
            test.runOnMainSync {
                (browser.parent as ViewGroup).removeView(browser)
                browser.destroy()
                activity.finish()
            }
            device.executeShellCommand("wm size reset")
        }
    }
}
