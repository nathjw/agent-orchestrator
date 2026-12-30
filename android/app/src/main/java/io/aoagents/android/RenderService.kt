package io.aoagents.android

import android.app.Service
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.BitmapRegionDecoder
import android.graphics.Color
import android.graphics.ColorSpace
import android.graphics.Matrix
import android.graphics.Rect
import android.graphics.RectF
import android.graphics.pdf.PdfRenderer
import android.os.Binder
import android.os.IBinder
import android.os.Parcel
import android.os.ParcelFileDescriptor
import android.system.Os
import android.system.OsConstants
import androidx.exifinterface.media.ExifInterface
import java.io.FileDescriptor
import java.io.OutputStream

internal fun dimensions(width: Int, height: Int): Pair<Int, Int> {
    require(width in 1..IMAGE_SIDE && height in 1..IMAGE_SIDE && width.toLong() * height <= 100_000_000L)
    val scale = 1600.0 / maxOf(width, height)
    return (width * scale).toInt().coerceAtLeast(1) to (height * scale).toInt().coerceAtLeast(1)
}

// Both decodes use oriented source coordinates. Invert the EXIF transform
// before decoding so even a mirrored panorama only allocates the requested crop.
@Suppress("DEPRECATION")
private fun image(fd: FileDescriptor, region: ImageRegion?, thumbnail: Boolean, save: (Bitmap) -> Unit): RasterResult {
    val options = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    BitmapFactory.decodeFileDescriptor(fd, null, options)
    val w = options.outWidth
    val h = options.outHeight
    dimensions(w, h)
    // Only permit larger sources on codecs with native subsampling.
    if (options.outMimeType !in setOf("image/png", "image/jpeg")) {
        require(maxOf(w, h) <= 16384 && w.toLong() * h <= 32_000_000)
    }
    val orientation = runCatching { ExifInterface(fd).getAttributeInt(ExifInterface.TAG_ORIENTATION, 1) }.getOrDefault(1)
    // Metadata readers can advance the shared file offset.
    Os.lseek(fd, 0L, OsConstants.SEEK_SET)
    val transform = Matrix().apply {
        when (orientation) {
            2 -> setScale(-1f, 1f)
            3 -> setRotate(180f)
            4 -> setScale(1f, -1f)
            5 -> { setRotate(90f); postScale(-1f, 1f) }
            6 -> setRotate(90f)
            7 -> { setRotate(90f); postScale(1f, -1f) }
            8 -> setRotate(-90f)
        }
    }
    val bounds = RectF(0f, 0f, w.toFloat(), h.toFloat())
    transform.mapRect(bounds)
    transform.postTranslate(-bounds.left, -bounds.top)
    val result = RasterResult(1, bounds.width().toInt(), bounds.height().toInt())
    options.inJustDecodeBounds = false
    options.inPreferredColorSpace = ColorSpace.get(ColorSpace.Named.SRGB)
    options.inSampleSize = region?.sample ?: overviewSample(w, h, thumbnail)
    val bitmap = if (region == null) {
        requireNotNull(BitmapFactory.decodeFileDescriptor(fd, null, options))
    } else {
        region.check(result.width, result.height)
        val crop = RectF(region.left.toFloat(), region.top.toFloat(), region.right.toFloat(), region.bottom.toFloat())
        val inverse = Matrix()
        check(transform.invert(inverse))
        inverse.mapRect(crop)
        val rect = Rect().also { crop.round(it) }
        val decoder = requireNotNull(BitmapRegionDecoder.newInstance(fd, false))
        try {
            require(decoder.width == w && decoder.height == h)
            requireNotNull(decoder.decodeRegion(rect, options))
        } finally { decoder.recycle() }
    }
    try {
        require(bitmap.allocationByteCount <= RASTER_BYTES)
        save(Bitmap.createBitmap(bitmap, 0, 0, bitmap.width, bitmap.height, transform, false))
    } finally { bitmap.recycle() }
    return result
}

// Bound encoded bytes during compression as well as checking the final descriptor.
private class PngOutput(private val stream: OutputStream) : OutputStream() {
    private var remaining = RASTER_BYTES
    override fun write(value: Int) {
        check(remaining-- > 0)
        stream.write(value)
    }
    override fun write(bytes: ByteArray, offset: Int, length: Int) {
        check(length <= remaining)
        remaining -= length
        stream.write(bytes, offset, length)
    }
}

// Untrusted decoders run in a permissionless isolated UID. Binder serializes
// one-way calls on this object, including any finishing after cancellation.
class RenderService : Service() {
    override fun onBind(intent: Intent): IBinder = object : Binder() {
        override fun onTransact(code: Int, data: Parcel, reply: Parcel?, flags: Int): Boolean {
            if (code != FIRST_CALL_TRANSACTION) return super.onTransact(code, data, reply, flags)
            val callback = data.readStrongBinder() ?: return false
            val rendered = runCatching {
                data.readFileDescriptor().use { input ->
                    data.readFileDescriptor().use { output ->
                        val page = data.readInt()
                        val pdf = data.readInt() == 1
                        val region = if (data.readInt() == 0) null else
                            ImageRegion(data.readInt(), data.readInt(), data.readInt(), data.readInt(), data.readInt())
                        ParcelFileDescriptor.AutoCloseOutputStream(output).use { stream ->
                            fun save(bitmap: Bitmap) {
                                try { check(bitmap.compress(Bitmap.CompressFormat.PNG, 100, PngOutput(stream))) }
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
                                    RasterResult(reader.pageCount)
                                }
                            } else {
                                require(page == 0 || page == THUMBNAIL_PAGE && region == null)
                                image(input.fileDescriptor, region, page == THUMBNAIL_PAGE, ::save)
                            }
                        }
                    }
                }
            }.getOrElse { RasterResult(if (it is OutOfMemoryError) -1 else 0) }
            val result = Parcel.obtain()
            try {
                result.writeInt(rendered.pages)
                result.writeInt(rendered.width)
                result.writeInt(rendered.height)
                callback.transact(FIRST_CALL_TRANSACTION, result, null, IBinder.FLAG_ONEWAY)
            } finally { result.recycle() }
            return true
        }
    }
}
