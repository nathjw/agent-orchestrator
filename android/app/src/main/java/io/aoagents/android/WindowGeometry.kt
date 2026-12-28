package io.aoagents.android

import android.app.Activity
import android.text.format.DateFormat
import android.view.View
import android.view.ViewGroup
import android.webkit.WebView
import androidx.core.util.Consumer
import androidx.core.view.ViewCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.window.java.layout.WindowInfoTrackerCallbackAdapter
import androidx.window.layout.FoldingFeature
import androidx.window.layout.WindowInfoTracker
import androidx.window.layout.WindowLayoutInfo

// The WebView viewport is already inset. A fold is in window pixels, not
// viewport CSS pixels. Send only display settings, never a platform object or URL.
internal class WindowGeometry(private val activity: Activity, private val root: View) {
    private val tracker = WindowInfoTrackerCallbackAdapter(WindowInfoTracker.getOrCreate(activity))
    private var fold: FoldingFeature? = null
    private var browser: WebView? = null
    private var ime = false
    private val listener = Consumer<WindowLayoutInfo> { info ->
        fold = info.displayFeatures.filterIsInstance<FoldingFeature>().firstOrNull { it.isSeparating }
        publish()
    }

    init {
        WindowCompat.setDecorFitsSystemWindows(activity.window, false)
        ViewCompat.setOnApplyWindowInsetsListener(root) { view, insets ->
            val safe = insets.getInsets(
                WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout() or WindowInsetsCompat.Type.ime(),
            )
            view.setPadding(safe.left, safe.top, safe.right, safe.bottom)
            ime = insets.isVisible(WindowInsetsCompat.Type.ime())
            view.post { publish() }
            WindowInsetsCompat.CONSUMED
        }
    }

    fun start() = tracker.addWindowLayoutInfoListener(activity, activity.mainExecutor, listener)
    fun stop() = tracker.removeWindowLayoutInfoListener(listener)

    fun attach(view: WebView) {
        browser = view
        view.addOnLayoutChangeListener { _, _, _, _, _, _, _, _, _ -> publish() }
    }

    fun detach() { browser = null }

    private var report: ViewGroup? = null

    fun report(layer: ViewGroup?) {
        report = layer
        if (layer != null) publish()
    }

    fun publish() {
        val view = browser ?: return
        val origin = IntArray(2)
        view.getLocationInWindow(origin)
        val scale = activity.resources.configuration.fontScale
        val hour24 = DateFormat.is24HourFormat(activity)
        val margins = android.graphics.Rect()
        val hinge = fold?.let {
            val bounds = it.bounds
            val vertical = it.orientation == FoldingFeature.Orientation.VERTICAL
            val start = if (vertical) bounds.left - origin[0] else bounds.top - origin[1]
            val end = if (vertical) bounds.right - origin[0] else bounds.bottom - origin[1]
            val length = if (vertical) view.width else view.height
            if (start < length && end > 0) {
                val leading = start >= length - end
                if (vertical) {
                    if (leading) margins.right = length - start else margins.left = end
                } else {
                    if (leading) margins.bottom = length - start else margins.top = end
                }
            }
            "{vertical:$vertical,start:$start,end:$end}"
        }
        report?.let { layer ->
            layer.setPadding(margins.left, margins.top, margins.right, margins.bottom)
            val header = layer.getChildAt(0)
            val height = (52 * maxOf(scale, 1f) * activity.resources.displayMetrics.density + .5f).toInt()
            if (header.layoutParams.height != height) header.layoutParams = header.layoutParams.apply { this.height = height }
        }
        view.evaluateJavascript(
            "window.aoWindow={scale:$scale,ime:$ime,hour24:$hour24,hinge:$hinge};window.dispatchEvent(new Event('ao-window'))",
            null,
        )
    }
}
