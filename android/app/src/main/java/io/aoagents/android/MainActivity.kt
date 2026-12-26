package io.aoagents.android

import android.annotation.SuppressLint
import android.app.Activity
import android.graphics.Color
import android.os.Bundle
import android.view.Gravity
import android.view.View
import android.webkit.RenderProcessGoneDetail
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Button
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.TextView
import androidx.webkit.WebMessageCompat
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import java.io.IOException

private const val PORT = "aoBootstrap"
private val headers = mapOf(
    "Content-Security-Policy" to "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; " +
        "connect-src 'none'; frame-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'",
    "X-Content-Type-Options" to "nosniff",
    "Cache-Control" to "no-store",
)

class MainActivity : Activity() {
    private lateinit var root: FrameLayout
    private var browser: WebView? = null
    private var bridge: Bootstrap? = null
    private val timeout = Runnable { showError() }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        root = FrameLayout(this).apply { fitsSystemWindows = true }
        setContentView(root)
        launch()
    }

    @SuppressLint("SetJavaScriptEnabled") // Only packaged scripts on the app origin.
    private fun launch() {
        root.removeAllViews()
        try {
            val version = WebView.getCurrentWebViewPackage()?.versionName?.substringBefore('.')?.toIntOrNull()
            if (version == null || version < 115 ||
                !WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER)
            ) return showError()

            WebView.setWebContentsDebuggingEnabled(BuildConfig.DEBUG)
            val view = WebView(this)
            browser = view
            view.setBackgroundColor(Color.rgb(21, 22, 24))
            view.settings.apply {
                allowFileAccess = false
                allowContentAccess = false
                blockNetworkLoads = true
                mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
                javaScriptCanOpenWindowsAutomatically = false
                // With no WebChromeClient, new-window requests are rejected.
                setSupportMultipleWindows(true)
                javaScriptEnabled = true
            }
            view.webViewClient = LocalClient()
            val channel = Bootstrap({ root.post(it) }, { root.removeCallbacks(timeout) })
            bridge = channel
            WebViewCompat.addWebMessageListener(view, PORT, setOf(ORIGIN)) { sender, message, origin, main, proxy ->
                if (sender === browser && message.type == WebMessageCompat.TYPE_STRING) {
                    channel.receive(origin.toString(), main, message.data.orEmpty()) { proxy.postMessage(it) }
                }
            }
            root.addView(view)
            root.postDelayed(timeout, 15000)
            view.loadUrl(ENTRY)
        } catch (_: RuntimeException) {
            // Broken or unavailable system provider. Keep recovery independent of React.
            showError()
        }
    }

    private inner class LocalClient : WebViewClient() {
        // Only launch() initiates navigation. Reject even same-origin links and redirects.
        override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest) = true

        override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse {
            val path = assetPath(request.url.toString(), request.isForMainFrame, request.method)
            val mime = when (path?.substringAfterLast('.')) {
                "html" -> "text/html"
                "js" -> "text/javascript"
                "css" -> "text/css"
                "svg" -> "image/svg+xml"
                else -> return blocked()
            }
            return try {
                WebResourceResponse(mime, "UTF-8", 200, "OK", headers, assets.open(path))
            } catch (_: IOException) {
                blocked()
            }
        }

        private fun blocked() = WebResourceResponse("text/plain", "UTF-8", 404, "Not Found", headers, null)

        override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
            if (browser === view) showError()
            return true
        }
    }

    private fun dispose() {
        root.removeCallbacks(timeout)
        bridge?.close()
        bridge = null
        val view = browser ?: return
        browser = null
        root.removeView(view)
        view.destroy()
    }

    private fun showError() {
        dispose()
        root.addView(LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            setPadding(48, 48, 48, 48)
            addView(TextView(context).apply {
                setText(R.string.boot_error)
                accessibilityLiveRegion = View.ACCESSIBILITY_LIVE_REGION_ASSERTIVE
            })
            addView(Button(context).apply {
                setText(R.string.retry)
                setOnClickListener { launch() }
            })
        })
    }

    override fun onDestroy() {
        dispose()
        super.onDestroy()
    }
}
