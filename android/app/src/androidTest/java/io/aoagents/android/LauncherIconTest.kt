package io.aoagents.android

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.drawable.AdaptiveIconDrawable
import android.graphics.drawable.Drawable
import android.os.Build
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Test

class LauncherIconTest {
    private fun Drawable.render(size: Int): Bitmap {
        val bitmap = Bitmap.createBitmap(size, size, Bitmap.Config.ARGB_8888)
        setBounds(0, 0, size, size)
        draw(Canvas(bitmap))
        return bitmap
    }

    @Test fun keyCrew() {
        val context = InstrumentationRegistry.getInstrumentation().targetContext
        val pm = context.packageManager
        val launch = checkNotNull(pm.getLaunchIntentForPackage(context.packageName))
        val icon = pm.getActivityIcon(launch)
        check(icon is AdaptiveIconDrawable)

        // Sample the actual launcher composite just inside its 72 dp mask.
        val tile = icon.render(288)
        val navy = Color.rgb(33, 32, 57)
        for (edge in listOf(2, 285)) {
            check(tile.getPixel(edge, 144) == navy && tile.getPixel(144, edge) == navy)
        }

        // The whole 108 dp foreground must fit within the 66 dp safe circle,
        // even at the diagonal corners. Allow one pixel for antialiasing.
        val keys = icon.foreground.render(432)
        for (y in 0 until 432) for (x in 0 until 432) {
            val dx = x - 215.5
            val dy = y - 215.5
            if (dx * dx + dy * dy > 133 * 133) check(Color.alpha(keys.getPixel(x, y)) < 128)
        }
        check(keys.getPixel(216, 216) == Color.TRANSPARENT)
        val themed = if (Build.VERSION.SDK_INT >= 33) checkNotNull(icon.monochrome).render(432) else null
        fun sample(x: Int, y: Int, rgb: Int, ink: Boolean) {
            check(keys.getPixel(x, y) == (Color.BLACK or rgb))
            if (themed != null) check(Color.alpha(themed.getPixel(x, y)) == if (ink) 255 else 0)
        }
        // Near the four outer edges so a second inset fails too.
        sample(120, 162, 0xff6d95, true)
        sample(270, 120, 0xffca39, true)
        sample(162, 312, 0x4ce5ce, true)
        sample(312, 270, 0xfff7e6, true)
        for (x in listOf(147, 178, 254, 285)) sample(x, 162, 0x151128, false)
        for (x in listOf(147, 178)) sample(x, 270, 0x151128, false)
        sample(261, 269, 0x19192e, false)
        sample(283, 287, 0x19192e, false)
    }
}
