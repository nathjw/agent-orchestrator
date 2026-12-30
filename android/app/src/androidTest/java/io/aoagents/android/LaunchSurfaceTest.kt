package io.aoagents.android

import android.graphics.Color
import android.graphics.drawable.ColorDrawable
import android.os.Handler
import android.os.Looper
import android.widget.TextView
import androidx.test.platform.app.InstrumentationRegistry
import java.util.concurrent.CountDownLatch
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import org.junit.Test

class LaunchSurfaceTest {
    @Test fun lateLightHintRecoloursVisibleError() {
        val test = InstrumentationRegistry.getInstrumentation()
        val context = test.targetContext
        val main = Handler(Looper.getMainLooper())
        val release = CountDownLatch(1)
        val colours = LinkedBlockingQueue<Pair<Int, Int>>()
        lateinit var surface: LaunchSurface
        lateinit var message: TextView
        fun sample() {
            colours.add((surface.background as ColorDrawable).color to message.currentTextColor)
        }

        RegistryWorker().use { worker ->
            test.runOnMainSync {
                surface = LaunchSurface(context)
                worker.loadAppearance(context.mainExecutor, main::postDelayed, read = {
                    // Hold the local hint until the deadline has shown native recovery.
                    if (release.await(8, TimeUnit.SECONDS)) main.post {
                        surface.appearance = Appearance(light = true)
                        sample()
                    }
                }) {
                    surface.appearance = Appearance()
                    surface.showError {}
                    message = surface.findViewById(android.R.id.message)
                    sample()
                }
            }
            check(colours.poll(5, TimeUnit.SECONDS) == (context.getColor(R.color.surface_dark) to Color.WHITE))
            release.countDown()
            check(colours.poll(5, TimeUnit.SECONDS) == (context.getColor(R.color.surface_light) to Color.BLACK))
        }
    }
}
