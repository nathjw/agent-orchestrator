package io.aoagents.android

import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.ServiceConnection
import android.os.Binder
import android.os.IBinder
import android.os.Parcel
import android.webkit.WebResourceResponse
import okhttp3.Headers
import okio.BufferedSource
import okio.ByteString.Companion.encodeUtf8
import java.io.RandomAccessFile
import java.nio.ByteBuffer
import java.nio.CharBuffer
import java.security.MessageDigest
import java.util.UUID
import java.util.concurrent.ArrayBlockingQueue
import java.util.concurrent.TimeUnit

internal const val PREVIEW_LIMIT = 16 * 1024 * 1024
private const val TEXT_LIMIT = 96 * 1024

// Loop extensions are optional. Only a trailer after exactly one image
// establishes a still GIF. Skip tables and sub-blocks without decoding them.
private fun singleFrameGif(bytes: ByteArray): Boolean {
    if (bytes.size < 13) return false
    fun byte(i: Int) = bytes[i].toInt() and 255
    fun table(flags: Int) = if (flags and 0x80 == 0) 0 else 3 shl ((flags and 7) + 1)
    var offset = 13 + table(byte(10))
    var image = false
    while (offset < bytes.size) {
        when (byte(offset++)) {
            0x3b -> return image
            0x21 -> offset++ // Extension label
            0x2c -> {
                if (image || offset + 9 > bytes.size) return false
                image = true
                offset += 9 + table(byte(offset + 8)) + 1 // Descriptor, local palette and LZW code size
            }
            else -> return false
        }
        while (offset < bytes.size) {
            val size = byte(offset++)
            if (size == 0) break
            offset += size
        }
    }
    return false
}

// Inspect only the existing bounded prefix. Warn when it cannot rule out
// animation. The isolated decoder and MIME checks still own validation.
private fun needsStillWarning(mime: String, bytes: ByteArray): Boolean {
    if (mime == "image/webp") return bytes.size < 16 || when (String(bytes, 12, 4, Charsets.US_ASCII)) {
        "VP8 ", "VP8L" -> false
        "VP8X" -> bytes.size <= 20 || (bytes[20].toInt() and 2) != 0
        else -> true
    }
    if (mime == "image/gif") return !singleFrameGif(bytes)
    if (mime != "image/png") return false
    val header = ByteBuffer.wrap(bytes)
    var offset = 8
    while (offset <= bytes.size - 8) {
        // acTL must precede IDAT. Only the chunk header needs to fit.
        when (String(bytes, offset + 4, 4, Charsets.US_ASCII)) {
            "acTL" -> return true
            "IDAT" -> return false
        }
        val length = header.getInt(offset)
        if (length !in 0..bytes.size - offset - 12) break
        offset += length + 12
    }
    return true
}

internal data class Preview(val name: String, val page: Int, val fingerprint: String?, val size: Int,
    val queue: QueueFile? = null, val html: HtmlArtifact? = null)

internal data class QueueFile(val id: String, val mime: String) {
    // Mirror WorkQueueAttachment.VerifiedFingerprint. The strong ETag pins
    // the raw bytes. The saved key also pins the original upload metadata.
    fun fingerprint(headers: Headers, name: String, size: Int): String {
        val tag = headers.values("ETag").singleOrNull() ?: fail(Status.STALE)
        if (!tag.matches(Regex("\"[a-f0-9]{64}\"")) ||
            headers.values("Content-Length").singleOrNull() != size.toString() ||
            headers.values("Content-Type").singleOrNull() != "application/octet-stream" ||
            headers["Transfer-Encoding"] != null || headers["Content-Encoding"] != null) fail(Status.STALE)
        val raw = tag.substring(1, 65)
        val original = if (name == id) "" else name
        val identity = "$raw:$original:${mime.trim().lowercase()}".encodeUtf8().sha256().hex()
        if (id.substringBefore('.') != "attachment-$identity") fail(Status.STALE)
        return raw
    }
}

internal fun textPreview(bytes: ByteArray, truncated: Boolean): Map<String, Any> {
    val chars = CharBuffer.allocate(bytes.size)
    val result = Charsets.UTF_8.newDecoder().decode(ByteBuffer.wrap(bytes), chars, !truncated)
    if (result.isError || bytes.contains(0)) fail(Status.DENIED)
    return mapOf("kind" to "text", "text" to chars.flip().toString(), "truncated" to truncated)
}

internal class Previews(private val files: Documents,
    private val raster: (RandomAccessFile, RandomAccessFile, Int, Boolean) -> Int) {
    private var ticket = ""
    private var rendered: RandomAccessFile? = null

    private var owner: String? = null

    @Synchronized fun clear(id: String? = null) {
        if (id != null && owner != id) return
        owner = null
        ticket = ""
        rendered?.close()
        rendered = null
    }

    // The only extra asset allowed by LocalClient is a single-use PNG,
    // freshly rasterized by the isolated service. Never serve source bytes.
    @Synchronized fun take(url: String): WebResourceResponse? {
        val output = rendered ?: return null
        if (url != ticket) return null
        rendered = null
        owner = null
        ticket = ""
        output.seek(0)
        val stream = object : java.io.InputStream() {
            override fun read() = output.read()
            override fun read(b: ByteArray, off: Int, len: Int) = output.read(b, off, len)
            override fun close() = output.close()
        }
        return WebResourceResponse("image/png", null, 200, "OK",
            mapOf("Cache-Control" to "no-store", "X-Content-Type-Options" to "nosniff",
                "Content-Security-Policy" to "default-src 'none'; sandbox"), stream)
    }

    fun download(spec: Preview, source: BufferedSource, work: Work, headers: Headers): Map<String, Any> {
        require(spec.html == null)
        scratch(files.dir).use { file ->
            verify(file, spec, source, work, headers)
            return preview(file, spec.name, spec.page, work, disposable = true, declared = spec.queue?.mime)
        }
    }

    fun verify(file: RandomAccessFile, spec: Preview, source: BufferedSource, work: Work, headers: Headers) {
        work.check()
        if (spec.size !in 0..PREVIEW_LIMIT) fail(Status.LIMIT)
        val expected = spec.queue?.fingerprint(headers, spec.name, spec.size) ?: spec.fingerprint
        val digest = MessageDigest.getInstance("SHA-256")
        val buffer = ByteArray(32768)
        var size = 0
        while (true) {
            work.check()
            val n = source.read(buffer, 0, minOf(buffer.size, spec.size - size + 1))
            if (n < 0) break
            if (n == 0 || n > spec.size - size) fail(Status.LIMIT)
            size += n
            digest.update(buffer, 0, n)
            file.write(buffer, 0, n)
        }
        val hash = digest.digest().joinToString("") { "%02x".format(it) }
        if (size != spec.size || hash != expected) fail(Status.STALE)
        work.check()
    }

    fun render(file: RandomAccessFile, name: String, page: Int, work: Work) =
        preview(file, name, page, work, disposable = false)

    private fun preview(file: RandomAccessFile, name: String, page: Int, work: Work,
        disposable: Boolean, declared: String? = null): Map<String, Any> {
        work.check()
        val length = file.length()
        if (length > PREVIEW_LIMIT) fail(Status.LIMIT)
        val bytes = ByteArray(minOf(length, TEXT_LIMIT.toLong()).toInt())
        val prefix = ByteBuffer.wrap(bytes)
        while (prefix.hasRemaining()) {
            work.check()
            if (file.channel.read(prefix, prefix.position().toLong()) <= 0) fail(Status.STALE)
        }
        if (declared != null) {
            // The saved key binds the original MIME. Only the content check
            // uses the canonical name for the host's JPEG alias.
            val type = declared.substringBefore(';').trim()
            checkedMime(name, if (type.equals("image/jpg", ignoreCase = true)) "image/jpeg" else type, bytes)
        }
        val mime = mediaType(bytes)
        if (mime == null) {
            if (page != 0 || name.substringAfterLast('.').lowercase() in
                setOf("png", "jpg", "jpeg", "gif", "webp", "pdf")) fail(Status.DENIED)
            return textPreview(bytes, length > bytes.size)
        }
        val output = scratch(files.dir)
        try {
            val pdf = mime == "application/pdf"
            // Binder duplicates the descriptor with its original write access.
            // Only disposable inputs may leave the process, never the upload.
            val pages = if (disposable) {
                file.seek(0)
                raster(file, output, page, pdf)
            } else scratch(files.dir).use { copy ->
                val buffer = ByteBuffer.allocate(32768)
                var offset = 0L
                while (offset < length) {
                    work.check()
                    buffer.clear()
                    buffer.limit(minOf(buffer.capacity().toLong(), length - offset).toInt())
                    val n = file.channel.read(buffer, offset)
                    if (n <= 0) fail(Status.STALE)
                    copy.write(buffer.array(), 0, n)
                    offset += n
                }
                copy.seek(0)
                raster(copy, output, page, pdf)
            }
            work.check()
            if (pages <= page || output.length() !in 1L..(12L shl 20)) fail(Status.DENIED)
            synchronized(this) {
                work.check()
                clear()
                ticket = "$ORIGIN/preview/" + UUID.randomUUID()
                owner = work.id
                rendered = output
                return mapOf("kind" to if (pdf) "pdf" else "image", "pages" to pages, "src" to ticket,
                    "frameOnly" to needsStillWarning(mime, bytes))
            }
        } catch (e: Exception) {
            output.close()
            work.check()
            fail(Status.DENIED)
        }
    }
}

internal class IsolatedRenderer(private val context: Context) {
    fun raster(input: RandomAccessFile, output: RandomAccessFile, page: Int, pdf: Boolean): Int {
        val connected = ArrayBlockingQueue<IBinder>(1)
        val connection = object : ServiceConnection {
            override fun onServiceConnected(name: ComponentName, binder: IBinder) { connected.offer(binder) }
            override fun onServiceDisconnected(name: ComponentName) = Unit
        }
        if (!context.bindService(Intent(context, RenderService::class.java), connection, Context.BIND_AUTO_CREATE)) return 0
        val data = Parcel.obtain()
        val completed = ArrayBlockingQueue<Int>(1)
        val callback = object : Binder() {
            override fun onTransact(code: Int, data: Parcel, reply: Parcel?, flags: Int): Boolean {
                if (code != FIRST_CALL_TRANSACTION) return super.onTransact(code, data, reply, flags)
                completed.offer(data.readInt())
                return true
            }
        }
        try {
            val service = connected.poll(4, TimeUnit.SECONDS) ?: return 0
            // Keep malformed decoders off the caller's synchronous binder
            // stack. Death and timeouts retire the binding without a page.
            service.linkToDeath({ completed.offer(0) }, 0)
            data.writeStrongBinder(callback)
            data.writeFileDescriptor(input.fd)
            data.writeFileDescriptor(output.fd)
            data.writeInt(page)
            data.writeInt(if (pdf) 1 else 0)
            if (!service.transact(IBinder.FIRST_CALL_TRANSACTION, data, null, IBinder.FLAG_ONEWAY)) return 0
            return completed.poll(10, TimeUnit.SECONDS) ?: 0
        } finally {
            data.recycle()
            context.unbindService(connection)
        }
    }
}
