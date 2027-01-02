package io.aoagents.android

import android.annotation.SuppressLint
import android.app.Activity
import android.app.AlertDialog
import android.content.Context
import android.content.Intent
import android.content.SharedPreferences
import android.content.res.Configuration
import android.graphics.Color
import android.graphics.drawable.ColorDrawable
import android.net.ConnectivityManager
import android.net.Network
import android.os.Build
import android.os.Bundle
import android.view.Gravity
import android.view.KeyEvent
import android.view.View
import android.view.ViewTreeObserver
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
import android.widget.Toast
import androidx.core.view.WindowCompat
import androidx.webkit.WebMessageCompat
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import java.io.IOException

private const val STORAGE_ERROR = """{"error":"STORAGE"}"""
private const val PORT = "aoBootstrap"
private val headers = mapOf(
    "Content-Security-Policy" to "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; " +
        "connect-src 'none'; frame-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'",
    "X-Content-Type-Options" to "nosniff",
    "Cache-Control" to "no-store",
)

internal class LaunchSurface(context: Context) : FrameLayout(context) {
    val surfaceColor get() = context.getColor(if (appearance.light) R.color.surface_light else R.color.surface_dark)
    private val messageColor get() = if (appearance.light) Color.BLACK else Color.WHITE
    var appearance = Appearance()
        set(value) {
            field = value
            setBackgroundColor(surfaceColor)
            // A late registry read can arrive after WebView startup failed.
            findViewById<TextView>(android.R.id.message)?.setTextColor(messageColor)
        }

    fun showError(retry: () -> Unit) {
        addView(LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            setPadding(48, 48, 48, 48)
            addView(TextView(context).apply {
                id = android.R.id.message
                setText(R.string.boot_error)
                setTextColor(messageColor)
                accessibilityLiveRegion = View.ACCESSIBILITY_LIVE_REGION_ASSERTIVE
            })
            addView(Button(context).apply {
                setText(R.string.retry)
                setOnClickListener { retry() }
            })
        })
    }
}

class MainActivity : Activity() {
    private var dialog: AlertDialog? = null
    private lateinit var root: LaunchSurface
    private lateinit var geometry: WindowGeometry
    private var viewer: IsolatedHtmlViewer? = null
    private var browser: WebView? = null
    private var bridge: Bootstrap? = null
    private var save: DocumentSave? = null
    private var picker: DocumentPicker? = null
    private var files: Documents? = null
    private var data: DataChannel? = null
    private val timeout = Runnable { showError() }
    private var foreground = false
    private var started = false
    private var network: Network? = null
    private var lostNetwork = false
    private val connectivity = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(value: Network) = runOnUiThread {
            val changed = lostNetwork || network != null && network != value
            lostNetwork = false
            network = value
            if (changed && foreground) notifyFrame("ao-network")
        }

        override fun onLost(value: Network) = runOnUiThread {
            if (network == value) {
                lostNetwork = true
                if (foreground) notifyFrame("ao-network")
            }
        }
    }

    private fun notifyFrame(name: String) {
        data?.bind(null)
        browser?.evaluateJavascript("window.dispatchEvent(new Event('$name'))", null)
    }

    private var firstFrame = false
    private var dismissSplash: (() -> Unit)? = null
    private var ready = false
    private var coldLaunch = false
    private val display by lazy { getSharedPreferences(DISPLAY, MODE_PRIVATE) }
    private val displayChanged = SharedPreferences.OnSharedPreferenceChangeListener { prefs, key ->
        if (key == "light" && prefs.contains(key)) applyAppearance()
    }
    private val appearance get() = root.appearance

    private fun reveal() {
        firstFrame = true
        dismissSplash?.invoke()
        dismissSplash = null
    }

    @Suppress("DEPRECATION") // API 28–34 still draw opaque system bar backgrounds.
    private fun applyAppearance() {
        val hint = Appearance(display.getBoolean("light", false), display.getBoolean("compact", true))
        if (browser != null && hint == appearance) return
        root.appearance = hint
        window.setBackgroundDrawable(ColorDrawable(root.surfaceColor))
        browser?.setBackgroundColor(root.surfaceColor)
        if (Build.VERSION.SDK_INT < 35) {
            window.statusBarColor = Color.TRANSPARENT
            window.navigationBarColor = Color.TRANSPARENT
        }
        if (Build.VERSION.SDK_INT >= 29) window.isNavigationBarContrastEnforced = false
        WindowCompat.getInsetsController(window, root).apply {
            isAppearanceLightStatusBars = appearance.light
            isAppearanceLightNavigationBars = appearance.light
        }
        if (Build.VERSION.SDK_INT >= 31) {
            splashScreen.setSplashScreenTheme(if (appearance.light) R.style.LightLaunch else R.style.AppTheme)
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        coldLaunch = savedInstanceState == null && lastNonConfigurationInstance == null
        root = LaunchSurface(this)
        geometry = WindowGeometry(this, root)
        setContentView(root)
        // Let WebView draw under the system splash. Blocking traversal until
        // page finish can leave its accessibility tree stale after a fold.
        if (Build.VERSION.SDK_INT >= 31) {
            splashScreen.setOnExitAnimationListener { splash ->
                if (firstFrame) splash.remove() else dismissSplash = { splash.remove() }
            }
        }
        if (Build.VERSION.SDK_INT >= 33) {
            onBackInvokedDispatcher.registerOnBackInvokedCallback(0) { back() }
        }
        getSystemService(ConnectivityManager::class.java).registerDefaultNetworkCallback(connectivity)
        display.registerOnSharedPreferenceChangeListener(displayChanged)
        if (display.contains("light")) {
            applyAppearance()
            launch()
        } else {
            // Upgrade from a build with only encrypted checkpoints. Let the
            // normal local registry read seed the hint before the first draw.
            val hold = ViewTreeObserver.OnPreDrawListener { false }
            root.viewTreeObserver.addOnPreDrawListener(hold)
            val context = applicationContext
            worker.loadAppearance(context.mainExecutor, root::postDelayed, read = { registry(context) }) {
                if (!isDestroyed && !isFinishing) {
                    root.viewTreeObserver.removeOnPreDrawListener(hold)
                    applyAppearance()
                    launch()
                }
            }
        }
    }

    @SuppressLint("GestureBackNavigation") // API 28–32 only. API 33+ uses the dispatcher above.
    @Deprecated("Legacy Android Back")
    override fun onBackPressed() = back()

    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        if (event.keyCode == KeyEvent.KEYCODE_ESCAPE) {
            // Both the shell and the report handle Escape on the first down.
            // Focus can move to a different owner before repeat or key-up.
            if (event.action != KeyEvent.ACTION_DOWN || event.repeatCount != 0) return true
            if (browser?.hasFocus() != true && viewer?.back() == true) return true
        }
        return super.dispatchKeyEvent(event)
    }

    override fun onUserInteraction() {
        super.onUserInteraction()
        viewer?.stopRestoring()
    }

    private fun back() {
        if (viewer?.back() == true) return
        val view = browser ?: return finish()
        view.evaluateJavascript("window.aoBack?.()") {
            if (browser === view && it != "true") moveTaskToBack(true)
        }
    }

    @Deprecated("Activity result callback for the system document picker")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode == PICK_DOCUMENTS) picker?.result(resultCode == RESULT_OK, data)
        else save?.result(requestCode, resultCode == RESULT_OK, data)
    }

    override fun onStart() {
        super.onStart()
        foreground = true
        if (started) notifyFrame("ao-network")
        started = true
        geometry.start()
    }

    override fun onResume() {
        super.onResume()
        // A clock preference change need not resize the window.
        geometry.publish()
    }

    override fun onStop() {
        foreground = false
        if (save?.choosing == true || isChangingConfigurations) viewer?.park() else viewer?.discard()
        notifyFrame("ao-background")
        geometry.stop()
        super.onStop()
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        geometry.publish()
    }

    private data class Retained(val view: String, var documents: Documents?,
        val position: IsolatedHtmlViewer.Position?, var chooser: DocumentSave.Chooser?)

    override fun onRetainNonConfigurationInstance(): Any {
        picker?.detach()
        picker = null
        val retained = Retained(bridge?.view.orEmpty(), files, viewer?.position(), save?.detachChooser())
        files = null
        return retained
    }

    private var lastLocalOp = ""
    private var lastCheckpoint: Work? = null

    private fun dispatch(command: Command, work: Work, reply: (String) -> Unit) {
        val channel = data
        val local = command.local
        if (!local) channel?.bind(null)
        if (command.op in setOf("select", "forget", "save", "pair")) {
            viewer?.discard()
            save?.cancel()
            picker?.cancel()
            files?.retain(null)
        }
        // A launch waits for this exact write. Never coalesce it with later view changes.
        if (local && command.op != "commitCheckpoint") {
            if (command.op == lastLocalOp) lastCheckpoint?.cancel()
            lastLocalOp = command.op
            lastCheckpoint = work
        } else {
            lastCheckpoint = null
        }
        fun submit(code: String) {
            val context = applicationContext
            worker.execute(command) {
                if (local && work.cancelled) return@execute
                val result = try {
                    registry(context).run(command, work, code)
                } catch (_: Exception) {
                    // Never serialize an exception, body or request into a diagnostic.
                    STORAGE_ERROR
                }
                runOnUiThread {
                    if (local) {
                        if (command.op == "commitCheckpoint") reply(result)
                        if (!work.cancelled && result == STORAGE_ERROR) {
                            browser?.evaluateJavascript("window.dispatchEvent(new Event('ao-storage-error'))", null)
                        }
                    } else if (!work.cancelled && channel === data) {
                        if (result != STORAGE_ERROR && registry(context).selected()?.status == Status.REVOKED) {
                            save?.cancel()
                            files?.retain(null)
                        }
                        if (foreground && result != STORAGE_ERROR) channel?.bind(registry(context).selected())
                        if (command.op == "hosts" && result != STORAGE_ERROR) coldLaunch = false
                        reply(result)
                    }
                }
            }
        }
        if (command.op != "pair") return submit("")
        val url = try {
            destination(command.address, command.trusted)
        } catch (failure: Failure) {
            return reply("""{"error":"${failure.status.name}"}""")
        }
        dialog = promptCode(url.toString().trimEnd('/')) { code ->
            dialog = null
            if (code == null) reply("""{"error":"CANCELLED"}""") else submit(code)
        }
    }

    private companion object {
        val worker = RegistryWorker()
        var hosts: HostRegistry? = null
        const val DISPLAY = "launch-display"

        // Persist on the registry worker. apply() can leave an old colour
        // on disk when Android stops the process just after a settings tap.
        @SuppressLint("ApplySharedPref")
        @Synchronized fun registry(context: Context) =
            hosts ?: HostRegistry(SecureStore(context)) { hint ->
                // A missing hint must never invalidate a committed registry write.
                runCatching {
                    val display = context.getSharedPreferences(DISPLAY, MODE_PRIVATE)
                    if (hint == null) display.edit().clear().commit()
                    else display.edit().putBoolean("light", hint.light).putBoolean("compact", hint.compact).commit()
                }
            }.also { hosts = it }
    }

    private fun copyDeviceCode(code: String) {
        val clip = android.content.ClipData.newPlainText("Codex sign-in code", code)
        // Hides the code from the system clipboard preview. Older versions ignore it.
        clip.description.extras = android.os.PersistableBundle().apply {
            putBoolean("android.content.extra.IS_SENSITIVE", true)
        }
        getSystemService(android.content.ClipboardManager::class.java).setPrimaryClip(clip)
    }

    private fun downloadResult(status: String, name: String) {
        val message = when (status) {
            "SAVED" -> "Saved $name"
            "STALE" -> "This version is no longer available"
            "DENIED" -> "Access denied. Check the pairing."
            "BUSY" -> "Another download is in progress"
            "CANCELLED" -> null
            else -> "Couldn’t save file. Try Download again."
        }
        if (message != null) Toast.makeText(this, message, Toast.LENGTH_SHORT).show()
    }

    @SuppressLint("SetJavaScriptEnabled") // Only packaged scripts on the app origin.
    private fun launch() {
        root.removeAllViews()
        try {
            val version = WebView.getCurrentWebViewPackage()?.versionName?.substringBefore('.')?.toIntOrNull()
            if (version == null || version < 115 ||
                !WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER)
            ) return showError()

            WebView.setWebContentsDebuggingEnabled(false)
            val view = WebView(this)
            browser = view
            view.isSaveEnabled = false
            view.importantForAutofill = View.IMPORTANT_FOR_AUTOFILL_NO_EXCLUDE_DESCENDANTS
            // React applies Android font scale to rem units and pane thresholds together.
            view.settings.textZoom = 100
            geometry.attach(view)
            view.setBackgroundColor(root.surfaceColor)
            view.settings.apply {
                setSupportZoom(false)
                builtInZoomControls = false
                displayZoomControls = false
                allowFileAccess = false
                allowContentAccess = false
                blockNetworkLoads = true
                mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
                javaScriptCanOpenWindowsAutomatically = false
                // With no WebChromeClient, new-window requests are rejected.
                setSupportMultipleWindows(true)
                javaScriptEnabled = true
            }
            val retained = lastNonConfigurationInstance as? Retained
            val docs = retained?.documents ?: Documents(cacheDir)
            retained?.documents = null
            files = docs
            val previews = Previews(docs, IsolatedRenderer(applicationContext)::raster)
            val documents = DocumentPicker(applicationContext, docs, current = {
                registry(applicationContext).selected()?.takeUnless { it.status == Status.REVOKED }?.handle
            }) { intent ->
                check(save?.choosing != true)
                startActivityForResult(intent, PICK_DOCUMENTS)
            }
            picker = documents
            view.webViewClient = LocalClient(previews, appearance)
            WebViewCompat.addWebMessageListener(view, "aoDocuments", setOf(ORIGIN)) { sender, message, origin, main, proxy ->
                if (sender === browser && foreground && main && origin.toString() == ORIGIN &&
                    message.type == WebMessageCompat.TYPE_STRING) {
                    documents.receive(message.data.orEmpty()) { proxy.postMessage(it) }
                }
            }
            val html = IsolatedHtmlViewer(root, view, geometry, retained?.position) { document ->
                if (foreground) save?.report(document, ::downloadResult)
            }
            viewer = html
            val operations = DataChannel({ runOnUiThread(it) }, {
                docs.retain(null)
                registry(applicationContext).revoke(it)
                runOnUiThread { viewer?.discard(); save?.cancel() }
            }, docs, previews, html, ::copyDeviceCode) { url ->
                try {
                    startActivity(Intent(Intent.ACTION_VIEW, android.net.Uri.parse(url)).addCategory(Intent.CATEGORY_BROWSABLE))
                    true
                } catch (_: android.content.ActivityNotFoundException) {
                    false
                } catch (_: SecurityException) {
                    false
                }
            }
            data = operations
            val downloads = DocumentSave(applicationContext, previews, { registry(applicationContext).selected() }, { host ->
                val event = registry(applicationContext).revokeDownload(host)
                runOnUiThread {
                    if (data === operations && registry(applicationContext).selected()?.handle == host.handle) {
                        docs.retain(null)
                        html.discard()
                        notifyFrame(event)
                    }
                }
            }) { intent, code ->
                check(foreground && !documents.launched)
                startActivityForResult(intent, code)
            }
            retained?.chooser?.let { downloads.attachChooser(it, ::downloadResult) }
            retained?.chooser = null
            save = downloads
            WebViewCompat.addWebMessageListener(view, "aoDownloads", setOf(ORIGIN)) { sender, message, origin, main, proxy ->
                if (sender === browser && foreground && main && origin.toString() == ORIGIN &&
                    message.type == WebMessageCompat.TYPE_STRING) {
                    downloads.receive(message.data.orEmpty(), operations.generation) { proxy.postMessage(it) }
                }
            }
            WebViewCompat.addWebMessageListener(view, "aoData", setOf(ORIGIN)) { sender, message, origin, main, proxy ->
                if (sender === browser && foreground && message.type == WebMessageCompat.TYPE_STRING) {
                    operations.receive(origin.toString(), main, message.data.orEmpty()) { proxy.postMessage(it) }
                }
            }
            // Separate from cancellable probes. Drain accepted edits before a
            // replacement Activity reads the pairing, even while backgrounded.
            var queued = 0
            WebViewCompat.addWebMessageListener(view, "aoDrafts", setOf(ORIGIN)) { sender, message, origin, main, proxy ->
                if (sender !== browser || !main || origin.toString() != ORIGIN ||
                    message.type != WebMessageCompat.TYPE_STRING) return@addWebMessageListener
                val raw = message.data.orEmpty()
                if (raw.length > MAX_PATCH || queued + raw.length > MAX_PATCH * 2) {
                    proxy.postMessage(draftError(raw))
                    return@addWebMessageListener
                }
                queued += raw.length
                val context = applicationContext
                worker.draft {
                    val result = try {
                        registry(context).draft(raw)
                    } catch (_: Exception) {
                        draftError(raw)
                    }
                    runOnUiThread {
                        queued -= raw.length
                        if (sender === browser) proxy.postMessage(result)
                    }
                }
            }
            ready = false
            val channel = Bootstrap({ root.post(it) }, {
                ready = true
                if (firstFrame) root.removeCallbacks(timeout)
            }, ::dispatch,
                retained?.view.orEmpty(), coldLaunch) { operations.generation }
            bridge = channel
            WebViewCompat.addWebMessageListener(view, PORT, setOf(ORIGIN)) { sender, message, origin, main, proxy ->
                if (sender === browser && message.type == WebMessageCompat.TYPE_STRING) {
                    channel.receive(origin.toString(), main, message.data.orEmpty()) { proxy.postMessage(it) }
                }
            }
            root.addView(view)
            view.requestFocus()
            root.postDelayed(timeout, 15000)
            view.loadUrl(ENTRY)
        } catch (_: RuntimeException) {
            // Broken or unavailable system provider. Keep recovery independent of React.
            showError()
        }
    }

    private inner class LocalClient(private val previews: Previews, private val initial: Appearance) : WebViewClient() {
        override fun onPageFinished(view: WebView, url: String) {
            geometry.publish()
            view.postVisualStateCallback(0, object : WebView.VisualStateCallback() {
                override fun onComplete(requestId: Long) {
                    if (view === browser) {
                        reveal()
                        if (ready) root.removeCallbacks(timeout)
                    }
                }
            })
        }

        // Only launch() initiates navigation. Reject even same-origin links and redirects.
        override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest) = true

        override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse {
            if (!request.isForMainFrame && request.method == "GET") {
                previews.take(request.url.toString())?.let { return it }
            }
            val path = assetPath(request.url.toString(), request.isForMainFrame, request.method)
            val mime = when (path?.substringAfterLast('.')) {
                "html" -> "text/html"
                "js" -> "text/javascript"
                "css" -> "text/css"
                "svg" -> "image/svg+xml"
                else -> return blocked()
            }
            return try {
                val stream = assets.open(path)
                val content = if (path == "index.html") {
                    stream.bufferedReader().use { initial.entry(it.readText()) }.byteInputStream()
                } else stream
                // Startup remounts between local stages. Reuse only the hashed,
                // bundled logo across those mounts. Previews never reach here.
                val policy = if (mime == "image/svg+xml") headers + ("Cache-Control" to "private, max-age=86400") else headers
                WebResourceResponse(mime, "UTF-8", 200, "OK", policy, content)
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
        dialog?.dismiss()
        dialog = null
        data?.close()
        data = null
        viewer?.discard()
        viewer = null
        save?.close()
        save = null
        picker?.detach()
        picker = null
        files?.close()
        files = null
        (lastNonConfigurationInstance as? Retained)?.let {
            it.documents?.close()
            it.documents = null
            (it.chooser?.source as? ArchiveDownload)?.close()
            it.chooser = null
        }
        bridge?.close()
        bridge = null
        val view = browser ?: return
        geometry.detach()
        browser = null
        root.removeView(view)
        view.destroy()
    }

    private fun showError() {
        reveal()
        dispose()
        root.showError(::launch)
    }

    override fun onDestroy() {
        display.unregisterOnSharedPreferenceChangeListener(displayChanged)
        getSystemService(ConnectivityManager::class.java).unregisterNetworkCallback(connectivity)
        dispose()
        super.onDestroy()
    }
}
