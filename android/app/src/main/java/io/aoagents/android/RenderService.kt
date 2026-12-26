package io.aoagents.android

import android.app.Service
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Color
import android.graphics.pdf.PdfRenderer
import android.os.Binder
import android.os.IBinder
import android.os.Parcel
import android.os.ParcelFileDescriptor

internal fun dimensions(width: Int, height: Int): Pair<Int, Int> {
    require(width in 1..16384 && height in 1..16384 && width.toLong() * height <= 32000000)
    val scale = 1600.0 / maxOf(width, height)
    return (width * scale).toInt().coerceAtLeast(1) to (height * scale).toInt().coerceAtLeast(1)
}

// Untrusted decoders run in a permissionless isolated UID. Only two
// anonymous descriptors and a page index cross this private binder.
class RenderService : Service() {
    override fun onBind(intent: Intent): IBinder = object : Binder() {
        override fun onTransact(code: Int, data: Parcel, reply: Parcel?, flags: Int): Boolean {
            if (code != FIRST_CALL_TRANSACTION) return super.onTransact(code, data, reply, flags)
            val callback = data.readStrongBinder() ?: return false
            val pages = runCatching {
                data.readFileDescriptor().use { input ->
                    data.readFileDescriptor().use { output ->
                        val page = data.readInt()
                        val pdf = data.readInt() == 1
                        ParcelFileDescriptor.AutoCloseOutputStream(output).use { stream ->
                            fun save(bitmap: Bitmap) {
                                try { check(bitmap.compress(Bitmap.CompressFormat.PNG, 100, stream)) }
                                finally { bitmap.recycle() }
                            }
                            if (pdf) {
                                PdfRenderer(input).use { reader ->
                                    require(page in 0 until reader.pageCount && reader.pageCount <= 2000)
                                    reader.openPage(page).use { sheet ->
                                        val (w, h) = dimensions(sheet.width, sheet.height)
                                        val bitmap = Bitmap.createBitmap(w, h, Bitmap.Config.ARGB_8888)
                                        bitmap.eraseColor(Color.WHITE)
                                        sheet.render(bitmap, null, null, PdfRenderer.Page.RENDER_MODE_FOR_DISPLAY)
                                        save(bitmap)
                                    }
                                    reader.pageCount
                                }
                            } else {
                                require(page == 0)
                                val options = BitmapFactory.Options().apply { inJustDecodeBounds = true }
                                BitmapFactory.decodeFileDescriptor(input.fileDescriptor, null, options)
                                dimensions(options.outWidth, options.outHeight)
                                options.inJustDecodeBounds = false
                                options.inSampleSize = 1
                                while (maxOf(options.outWidth, options.outHeight) / options.inSampleSize > 1600) {
                                    options.inSampleSize *= 2
                                }
                                save(requireNotNull(BitmapFactory.decodeFileDescriptor(input.fileDescriptor, null, options)))
                                1
                            }
                        }
                    }
                }
            }.getOrDefault(0)
            val result = Parcel.obtain()
            try {
                result.writeInt(pages)
                callback.transact(FIRST_CALL_TRANSACTION, result, null, IBinder.FLAG_ONEWAY)
            } finally { result.recycle() }
            return true
        }
    }
}
