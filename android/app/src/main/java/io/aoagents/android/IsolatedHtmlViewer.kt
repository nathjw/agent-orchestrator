package io.aoagents.android

import android.annotation.SuppressLint
import android.graphics.Color
import android.text.TextUtils
import android.view.Gravity
import android.view.View
import android.webkit.RenderProcessGoneDetail
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Button
import android.widget.FrameLayout
import android.widget.ImageButton
import android.widget.LinearLayout
import android.widget.TextView
import androidx.webkit.ProfileStore
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import java.util.UUID
import java.util.concurrent.atomic.AtomicBoolean
import kotlin.math.roundToInt

internal interface HtmlViewer : AutoCloseable {
    fun release(reader: String) {}
    fun retained(reader: String?): HtmlDocument? = null
    fun show(document: HtmlDocument, done: (String?) -> Unit)
}

private const val POLICY = "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'; " +
    "style-src 'unsafe-inline'; img-src data: blob:; font-src data:; connect-src 'none'; frame-src 'none'; " +
    "worker-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// Never attach a message listener, WebChromeClient or asset loader to this view.
// Even its main document is opaque. Only the first native GET can consume it.
private class DocumentClient(
    private val page: HtmlDocument,
    private val url: String,
    private val loaded: () -> Unit,
    private val failed: () -> Unit,
) : WebViewClient() {
    private val served = AtomicBoolean()

    override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse {
        if (!request.isForMainFrame || request.method != "GET" || request.url.toString() != url ||
            !served.compareAndSet(false, true)) {
            return WebResourceResponse("text/plain", "UTF-8", 403, "Forbidden", emptyMap(), null)
        }
        return WebResourceResponse("text/html", "UTF-8", 200, "OK", mapOf(
            "Content-Security-Policy" to POLICY, "X-Content-Type-Options" to "nosniff",
            "Cache-Control" to "no-store", "Referrer-Policy" to "no-referrer", "X-DNS-Prefetch-Control" to "off",
        ), page.stream)
    }

    override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest) = true

    override fun onPageCommitVisible(view: WebView, url: String) {
        if (served.get() && url == this.url) loaded() else failed()
    }

    override fun onReceivedError(view: WebView, request: WebResourceRequest, error: WebResourceError) {
        if (request.isForMainFrame) failed()
    }

    override fun onReceivedHttpError(view: WebView, request: WebResourceRequest, errorResponse: WebResourceResponse) {
        if (request.isForMainFrame) failed()
    }

    override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
        failed()
        return true
    }
}

internal class IsolatedHtmlViewer(
    private val root: FrameLayout, private val shell: WebView, private val geometry: WindowGeometry,
    private var restore: Position?, private val download: (HtmlDocument) -> Unit,
) : HtmlViewer {
    private companion object {
        // Chromium keeps a loaded profile until process exit. Reclaim profiles
        // from earlier processes before loading one dedicated to reports in
        // this process. This also collects the old per-document UUID names.
        val processProfile: String? by lazy {
            if (!WebViewFeature.isFeatureSupported(WebViewFeature.MULTI_PROFILE)) return@lazy null
            try {
                val store = ProfileStore.getInstance()
                val report = Regex("report-[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}")
                for (name in store.allProfileNames.filter(report::matches)) {
                    if (!store.deleteProfile(name)) return@lazy null
                }
                "report-" + UUID.randomUUID()
            } catch (_: RuntimeException) {
                // An unavailable profile must never fall back to the shell.
                null
            }
        }
    }

    // Initialize on cold launch, including launches that never open a report.
    private val profile = processProfile
    private var active: Page? = null

    // A picker may temporarily own the screen and retire the foreground
    // connection. A parked page has no input, focus or bridge callback.
    private var parked: Page? = null
    data class Position(val handle: String, val pin: HtmlArtifact, val x: Int, val y: Int)

    fun position(): Position? {
        val page = active ?: parked ?: return restore
        page.target?.let { return it }
        val view = page.browser ?: return null
        return Position(page.document.host.handle, page.document.artifact, view.scrollX, view.scrollY)
    }

    fun stopRestoring() { active?.stopRestoring() }
    fun park() { active?.park() }
    override fun release(reader: String) { parked?.takeIf { it.document.reader == reader }?.dispose() }
    fun discard() { parked?.dispose() }
    override fun retained(reader: String?) = parked?.document?.takeIf { it.reader == reader }

    override fun show(document: HtmlDocument, done: (String?) -> Unit) {
        close()
        val previous = parked
        if (previous != null && previous.document === document) {
            parked = null
            active = previous
            previous.done = done
            previous.resume()
            return
        }
        discard()
        val page = Page(document, done)
        active = page
        try {
            page.open()
        } catch (_: RuntimeException) {
            page.finish("VIEWER")
        }
    }

    fun back(): Boolean {
        val page = active ?: return false
        page.finish(null)
        return true
    }

    override fun close() { active?.dispose() }

    private class ReportView(context: android.content.Context) : WebView(context) {
        fun fits(position: Position) = width > 0 && height > 0 &&
            computeHorizontalScrollRange() - width >= position.x &&
            computeVerticalScrollRange() - height >= position.y
    }

    private inner class Page(val document: HtmlDocument, var done: (String?) -> Unit) {
        // Never reuse a document origin, even within the report-only profile.
        val url = "https://report-${UUID.randomUUID()}.invalid/index.html"
        val layer = LinearLayout(root.context)
        var browser: ReportView? = null
        private lateinit var versions: Button
        val accessibility = shell.importantForAccessibility
        val focusable = shell.focusable
        val touchFocusable = shell.isFocusableInTouchMode
        val timeout = Runnable { finish("VIEWER") }
        val expiry = Runnable { finish("EXPIRED") }

        // A committed document can still be waiting for a chart or table.
        // Wait up to five seconds for the range, then settle for the
        // nearest possible offset. Never move the page after user input.
        var target: Position? = null
        private var attempts = 0
        private val restoreScroll = object : Runnable {
            override fun run() {
                val view = browser ?: return
                val position = target ?: return
                if (view.fits(position) || attempts++ >= 50) {
                    view.scrollTo(position.x, position.y)
                    stopRestoring()
                } else root.postDelayed(this, 100)
            }
        }

        fun stopRestoring() {
            target = null
            root.removeCallbacks(restoreScroll)
        }

        @SuppressLint("SetJavaScriptEnabled") // Isolated profile, opaque sandbox and inline code only.
        fun open() {
            if (!WebViewFeature.isFeatureSupported(WebViewFeature.MULTI_PROFILE)) return finish("UNSUPPORTED")
            if (!WebViewFeature.isFeatureSupported(WebViewFeature.DOCUMENT_START_SCRIPT)) return finish("UNSUPPORTED")
            val name = profile ?: return finish("UNSUPPORTED")
            val view = ReportView(root.context)
            browser = view
            WebViewCompat.setProfile(view, name)
            // WebRTC can use non-HTTP transports outside connect-src.
            WebViewCompat.addDocumentStartJavaScript(view, """
                for (const key of ['RTCPeerConnection', 'webkitRTCPeerConnection', 'WebTransport']) {
                    Object.defineProperty(window, key, {value:undefined, writable:false, configurable:false});
                }
            """.trimIndent(), setOf("*"))
            view.isSaveEnabled = false
            view.importantForAutofill = View.IMPORTANT_FOR_AUTOFILL_NO_EXCLUDE_DESCENDANTS
            view.settings.apply {
                setSupportZoom(false)
                builtInZoomControls = false
                displayZoomControls = false
                allowFileAccess = false
                allowContentAccess = false
                blockNetworkLoads = true
                mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
                cacheMode = WebSettings.LOAD_NO_CACHE
                domStorageEnabled = false
                setGeolocationEnabled(false)
                javaScriptCanOpenWindowsAutomatically = false
                setSupportMultipleWindows(true)
                javaScriptEnabled = true
            }
            view.setDownloadListener { _, _, _, _, _ -> }
            view.setOnLongClickListener { true }
            target = restore?.takeIf { it.handle == document.host.handle && it.pin.sameVersion(document.artifact) }
            restore = null
            view.webViewClient = DocumentClient(document, url, {
                root.removeCallbacks(timeout)
                if (target != null) root.post(restoreScroll)
            }, { finish("VIEWER") })
            val artifact = document.artifact
            val ink = if (artifact.light) Color.rgb(21, 22, 24) else Color.WHITE
            val muted = if (artifact.light) Color.rgb(76, 84, 96) else Color.rgb(193, 199, 210)
            fun View.control(action: () -> Unit) {
                background = android.graphics.drawable.RippleDrawable(
                    android.content.res.ColorStateList.valueOf(0x4499c1ff), null, android.graphics.drawable.ColorDrawable(ink))
                isFocusable = true
                setOnClickListener { action() }
            }
            fun icon(drawable: Int, label: String, action: () -> Unit) = ImageButton(root.context).apply {
                contentDescription = label
                setImageResource(drawable)
                setColorFilter(ink)
                control(action)
                setPadding(0, 0, 0, 0)
            }
            val split = Button(root.context).apply {
                control { layout(!beside) }
                setPadding(0, 0, 0, 0)
                setTextColor(ink)
                textSize = 24f
            }
            versions = Button(root.context).apply {
                control {
                    val complete = done
                    park()
                    complete("VERSIONS")
                }
                setSingleLine()
                isAllCaps = false
                textSize = 14f
                typeface = android.graphics.Typeface.DEFAULT
                setTextColor(muted)
                minWidth = dp(48)
                minimumWidth = dp(48)
                setPadding(dp(8), 0, dp(8), 0)
                compoundDrawablePadding = dp(4)
                setCompoundDrawablesWithIntrinsicBounds(null, null,
                    context.getDrawable(R.drawable.report_chevron)?.mutate()?.apply { setTint(muted) }, null)
            }
            val header = LinearLayout(root.context).apply {
                setPadding(0, 0, dp(1), 0)
                gravity = Gravity.CENTER_VERTICAL
                addView(icon(R.drawable.report_back, context.getString(R.string.report_back)) { back() }, dp(48), dp(48))
                addView(TextView(context).apply {
                    text = artifact.path.substringAfterLast('/')
                    textSize = 16f
                    setTextColor(ink)
                    setSingleLine()
                    ellipsize = TextUtils.TruncateAt.MIDDLE
                    isAccessibilityHeading = true
                    setPadding(dp(4), 0, 0, 0)
                }, LinearLayout.LayoutParams(0, -2, 1f))
                addView(versions, -2, dp(48))
                addView(icon(R.drawable.report_download, context.getString(R.string.report_download,
                    artifact.path, artifact.version)) { download(document) }, dp(48), dp(48))
                addView(split, dp(52), dp(48))
            }
            fun updateLabel() {
                val label = root.context.getString(if (document.current) R.string.report_current else R.string.report_saved, artifact.version)
                versions.contentDescription = root.context.getString(R.string.report_versions, label)
                val compact = header.width < dp(480) * root.resources.configuration.fontScale
                val next = if (compact) root.context.getString(R.string.report_short, artifact.version) else label
                if (versions.text != next) versions.text = next
            }
            header.addOnLayoutChangeListener { _, _, _, _, _, _, _, _, _ -> updateLabel() }
            changeLayout = { fits, shared ->
                updateLabel()
                split.visibility = if (fits) View.VISIBLE else View.GONE
                split.text = if (shared) "⤢" else "◫"
                split.contentDescription = root.context.getString(if (shared) R.string.report_expand else R.string.report_split)
                shell.importantForAccessibility = if (shared) accessibility else View.IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS
                shell.focusable = if (shared) focusable else View.NOT_FOCUSABLE
                shell.isFocusableInTouchMode = shared && touchFocusable
            }
            layer.orientation = LinearLayout.VERTICAL
            layer.setBackgroundColor(if (artifact.light) Color.WHITE else Color.rgb(21, 22, 24))
            layer.addView(header, -1, dp(52))
            layer.addView(view, LinearLayout.LayoutParams(-1, 0, 1f))
            // Keep the trusted frame foregrounded for disconnect and revocation.
            layer.isClickable = true
            layer.importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO
            shell.importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS
            shell.isFocusable = false
            root.addView(layer)
            layout(false)
            header.getChildAt(0).requestFocus()
            root.postDelayed(timeout, 20000)
            root.postDelayed(expiry, 15 * 60_000L)
            view.loadUrl(url)
            done("DISPLAYED")
        }

        private var beside = false
        private lateinit var changeLayout: (Boolean, Boolean) -> Unit
        private fun layout(shared: Boolean) {
            beside = shared
            geometry.report(layer, shared, changeLayout)
        }

        fun dp(value: Int) = (value * root.resources.displayMetrics.density).roundToInt()

        fun park() {
            if (active !== this) return
            active = null
            parked = this
            done = {}
            browser?.onPause()
            layer.visibility = View.GONE
            releaseShell()
        }

        fun resume() {
            layer.visibility = View.VISIBLE
            layout(beside)
            browser?.onResume()
            versions.requestFocus()
            done("DISPLAYED")
        }

        fun finish(reason: String?) {
            if (parked === this) return dispose()
            if (active !== this) return
            dispose()
            done(reason)
        }

        private fun releaseShell() {
            geometry.report(null)
            shell.importantForAccessibility = accessibility
            shell.focusable = focusable
            shell.isFocusableInTouchMode = touchFocusable
            shell.requestFocus()
        }

        fun dispose() {
            if (active === this) {
                active = null
                releaseShell()
            }
            if (parked === this) parked = null
            root.removeCallbacks(timeout)
            stopRestoring()
            root.removeCallbacks(expiry)
            root.removeView(layer)
            document.close()
            browser?.let {
                layer.removeView(it)
                it.destroy()
            }
            browser = null
        }
    }
}
