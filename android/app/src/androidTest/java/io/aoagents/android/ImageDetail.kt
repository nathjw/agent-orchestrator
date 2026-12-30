package io.aoagents.android

import android.graphics.Point
import android.webkit.WebView
import androidx.test.platform.app.InstrumentationRegistry
import androidx.test.uiautomator.Condition
import androidx.test.uiautomator.UiDevice
import androidx.test.uiautomator.UiSelector
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit

// Use the real paired artifact reader. The fixture server checks that no
// additional download was needed for the region after the two-finger gesture.
internal fun checkImageDetail(web: WebView) {
    val test = InstrumentationRegistry.getInstrumentation()
    val device = UiDevice.getInstance(test)
    fun await(script: String) {
        check(device.wait(Condition<UiDevice, Boolean> {
            val result = LinkedBlockingQueue<String>()
            test.runOnMainSync { web.evaluateJavascript("Boolean($script)") { result.offer(it) } }
            result.poll(2, TimeUnit.SECONDS) == "true"
        }, 10_000)) { "Missing image state: $script" }
    }
    val overview = "document.querySelector('.page-image')"
    for ((width, sample) in listOf(2248 to 2, 3600 to 4)) {
        val link = "Array.from(document.querySelectorAll('button')).find(b => b.innerText.includes('chart-$width.png'))"
        await(link)
        test.runOnMainSync { web.evaluateJavascript("$link.click()", null) }
        await("$overview?.naturalWidth === ${width / sample}")
        test.runOnMainSync { web.evaluateJavascript("document.querySelector('[aria-label=\"Expand image\"]').click()", null) }
        await("document.querySelector('.image-stage img')?.naturalWidth > 0")
        val x = web.width / 2
        val location = IntArray(2)
        test.runOnMainSync { web.getLocationOnScreen(location) }
        val y = location[1] + web.height / 2
        val target = device.findObject(UiSelector().className("android.webkit.WebView"))
        check(target.performTwoPointerGesture(Point(x - x / 8, y), Point(x + x / 8, y),
            Point(x - x * 3 / 4, y), Point(x + x * 3 / 4, y), 24))
        await("new DOMMatrix(getComputedStyle($overview).transform).a > 3")
        await("document.querySelector('.image-detail img')?.naturalWidth > 0")
        // The middle 120 source pixels alternate red-channel values 24 and
        // 246. Allow small colour conversion differences in WebView.
        val readings = LinkedBlockingQueue<String>()
        test.runOnMainSync { web.evaluateJavascript("""(() => {
            const tile = document.querySelector('.image-detail img');
            const base = $overview.getBoundingClientRect(), box = tile.getBoundingClientRect();
            const scale = base.width / $width;
            const x = Math.round((base.x + base.width / 2 - box.x) / scale);
            const y = Math.round((base.y + base.height / 2 - box.y) / scale) + 170;
            const ctx = document.createElement('canvas').getContext('2d');
            ctx.imageSmoothingEnabled = false;
            function matches(img, left, top, width) {
                ctx.drawImage(img, left, top, width, 1, 0, 0, 120, 1);
                const pixels = ctx.getImageData(0, 0, 120, 1).data;
                let resolved = 0;
                for (let i = 0; i < 120; i++) {
                    if (Math.abs(pixels[4 * i] - (i % 2 ? 246 : 24)) <= 3) resolved++;
                }
                return resolved;
            }
            const before = matches($overview, $overview.naturalWidth / 2 - 60 / $sample,
                $overview.naturalHeight / 2 + Math.floor(170 / $sample), 120 / $sample);
            return [tile.naturalWidth, tile.naturalHeight, before, matches(tile, x - 60, y, 120),
                Math.abs(box.width / scale - tile.naturalWidth), visualViewport.scale];
        })()""") { readings.offer(it) } }
        val stats = requireNotNull(readings.poll(2, TimeUnit.SECONDS))
        android.util.Log.i("ChartPixels", stats)
        val result = json.fromJson(stats) as List<*>
        check((result[2] as Double) <= 60 && result[3] == 120.0)
        check((result[4] as Double) < 1 && kotlin.math.abs(result[5] as Double - 1) < .01)
        device.pressBack()
        await("!document.querySelector('.image-stage') && $overview?.naturalWidth > 0")
        device.pressBack()
        await("!$overview")
    }

    // Exercise the paired version route and native Back on the same verified
    // ZIP. The fixture counts exactly one download across all these selections.
    fun open(label: String) {
        val button = "Array.from(document.querySelectorAll('button')).find(b => b.innerText.includes('$label'))"
        await(button)
        test.runOnMainSync { web.evaluateJavascript("$button.click()", null) }
    }
    val list = "document.querySelector('[aria-label=\"Archive contents\"]')"
    open("Survey.zip")
    await(list)
    open("Screens")
    open("overview.png")
    await("$overview?.naturalWidth === 1124")
    device.pressBack()
    await("$list && document.activeElement.innerText.includes('overview.png')")
    device.pressBack()
    await("$list && document.activeElement.innerText.includes('Screens')")
    open("Report.html")
    await("$list?.innerText.includes('separately registered') && !document.body.innerText.includes('throw 1')")
    open("Review.md")
    await("document.querySelector('.markdown-body h1')?.innerText === 'Archive review'")
    device.pressBack()
    await(list)
    device.pressBack()
    await("!$list && !document.querySelector('.archive-reader')")
}
