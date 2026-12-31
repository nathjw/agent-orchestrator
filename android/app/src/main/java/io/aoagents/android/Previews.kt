package io.aoagents.android

import android.app.ActivityManager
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
import java.util.UUID
import java.util.concurrent.ArrayBlockingQueue
import java.util.concurrent.TimeUnit

internal const val PREVIEW_LIMIT = 16 * 1024 * 1024
internal const val TEXT_LIMIT = 96 * 1024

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
    val queue: QueueFile? = null, val thumbnail: Boolean = false)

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

internal fun textPreview(bytes: ByteArray, truncated: Boolean, offset: Int = 0): Map<String, Any> {
    val input = ByteBuffer.wrap(bytes)
    val chars = CharBuffer.allocate(bytes.size)
    val result = Charsets.UTF_8.newDecoder().decode(input, chars, !truncated)
    if (result.isError || bytes.contains(0)) fail(Status.DENIED)
    // The decoder leaves a partial scalar unread. Keep CRLF together too.
    val hold = if (truncated && input.position() == bytes.size && bytes.lastOrNull() == 13.toByte()) 1 else 0
    return mapOf("kind" to "text", "text" to String(chars.array(), 0, chars.position() - hold),
        "truncated" to truncated, "offset" to offset, "next" to offset + input.position() - hold)
}

internal class Previews(private val files: Documents,
    private val raster: (RandomAccessFile, RandomAccessFile, Int, Boolean, ImageRegion?) -> RasterResult) {
    // A random capability owns exactly one verified snapshot. It lives until
    // the originating preview is released, independent of the one-use PNGs.
    private class Source(val owner: String, val file: RandomAccessFile, val size: RasterResult, val archive: ZipArchive?, val pdf: Boolean)
    private class Output(val owner: String, val source: Source?, val file: RandomAccessFile,
        val archive: ZipArchive?, var taken: Boolean = false)
    private class Text(val owner: String, val file: RandomAccessFile, val archive: ZipArchive?, val size: Int,
        val offsets: MutableSet<Int>)
    private val texts = mutableMapOf<String, Text>()
    private val archives = mutableMapOf<String, ZipArchive>()
    private val sources = mutableMapOf<String, Source>()
    private val outputs = mutableMapOf<String, Output>()
    private val decoder = Any()

    @Synchronized fun clear(id: String? = null) {
        archives.values.removeAll {
            val remove = id == null || it.owner == id
            if (remove) {
                // Explicitly closing the restored reader ends the return window.
                if (id != null && it !== parked?.archive && it.snapshot === parked?.archive?.snapshot) discard()
                it.close()
            }
            remove
        }
        outputs.values.removeAll {
            val remove = id == null || it.owner == id || it.source?.owner == id || it.archive?.owner == id
            if (remove) it.file.close()
            remove
        }
        texts.values.removeAll {
            val remove = id == null || it.owner == id || it.archive?.owner == id
            if (remove) it.file.close()
            remove
        }
        sources.values.removeAll {
            val remove = id == null || it.owner == id || it.archive?.owner == id
            if (remove) it.file.close()
            remove
        }
    }

    @Synchronized fun take(url: String): WebResourceResponse? {
        val entry = outputs[url]?.takeUnless { it.taken } ?: return null
        entry.taken = true
        val output = entry.file
        output.seek(0)
        val stream = object : java.io.InputStream() {
            override fun read() = output.read()
            override fun read(b: ByteArray, off: Int, len: Int) = output.read(b, off, len)
            override fun close() {
                synchronized(this@Previews) { outputs.remove(url) }
                output.close()
            }
        }
        return WebResourceResponse("image/png", null, 200, "OK",
            mapOf("Cache-Control" to "no-store", "X-Content-Type-Options" to "nosniff",
                "Content-Security-Policy" to "default-src 'none'; sandbox"), stream)
    }

    fun download(spec: Preview, source: BufferedSource, work: Work, headers: Headers,
        origin: ArchiveOrigin? = null, progress: ((Long) -> Unit)? = null): Map<String, Any> {
        if (spec.size !in 0..FILE_LIMIT || spec.thumbnail && spec.size > PREVIEW_LIMIT) fail(Status.LIMIT)
        val expected = spec.queue?.fingerprint(headers, spec.name, spec.size) ?: requireNotNull(spec.fingerprint)
        val file = snapshot(files.dir) { verifyDownload(it, source, work, spec.size.toLong(), expected, progress) }
        var retained = false
        try {
            val body = preview(file, spec.name, spec.page, work, spec.queue?.mime, downloaded = true, thumbnail = spec.thumbnail, origin = origin)
            retained = "textSource" in body || "document" in body || "detail" in body || "archive" in body
            return body
        } finally {
            if (!retained) file.close()
        }
    }

    fun render(file: RandomAccessFile, name: String, page: Int, work: Work) =
        preview(file, name, page, work)

    // Only the accepted chooser may park a snapshot across foreground
    // teardown. Its old archive and entry IDs are retired by clear as usual.
    private var parked: ArchiveDownload? = null

    @Synchronized fun downloadSource(fields: Map<*, *>, host: Host, work: Work): ArchiveDownload {
        val archive = archives[fields["archive"] as? String] ?: fail(Status.STALE)
        return ArchiveDownload(archive, work, host, fields)
    }

    @Synchronized fun park(source: ArchiveDownload) {
        if (archives[source.archive.id] !== source.archive) fail(Status.STALE)
        discard()
        source.archive.snapshot.retain()
        parked = source
    }

    @Synchronized fun discard(source: ArchiveDownload? = parked) {
        if (source === parked) {
            parked?.archive?.snapshot?.close()
            parked = null
        }
    }

    fun resume(origin: ArchiveOrigin, work: Work): Map<String, Any>? {
        val snapshot = synchronized(this) {
            val file = parked?.archive?.snapshot ?: return null
            if (file.origin?.matches(origin) != true) return null
            // Visibility and network callbacks can retire a foreground
            // generation again while its listing is being delivered.
            file.retain()
        }
        try {
            return listArchive(snapshot, work)
        } catch (e: Throwable) {
            snapshot.close()
            throw e
        }
    }

    private fun listArchive(snapshot: ArchiveFile, work: Work): Map<String, Any> {
        val archive = ZipArchive(work.id, snapshot, work)
        val body = archive.listing()
        synchronized(this) {
            work.check()
            if (archives.size >= 2) fail(Status.LIMIT)
            archives[archive.id] = archive
        }
        return body
    }

    fun member(args: Map<*, *>, work: Work): Map<String, Any> {
        if (args.keys != setOf("archive", "entry", "page")) fail(Status.DENIED)
        val page = args["page"] as? Double ?: fail(Status.DENIED)
        if (page !in 1.0..2000.0 || page % 1 != 0.0) fail(Status.DENIED)
        val archive = synchronized(this) { archives[args["archive"] as? String] } ?: fail(Status.STALE)
        val entry = args["entry"] as? String ?: fail(Status.DENIED)
        work.check()
        lateinit var name: String
        val file = snapshot(files.dir) { name = archive.read(entry, it, work) }
        var retained = false
        try {
            val body = preview(file, name, page.toInt() - 1, work, downloaded = true, archive = archive)
            retained = "textSource" in body || "document" in body || "detail" in body
            synchronized(this) {
                work.check()
                if (archives[archive.id] !== archive) fail(Status.STALE)
            }
            return body
        } finally {
            if (!retained) file.close()
        }
    }

    private fun preview(file: RandomAccessFile, name: String, page: Int, work: Work,
        declared: String? = null, downloaded: Boolean = false, archive: ZipArchive? = null, thumbnail: Boolean = false, origin: ArchiveOrigin? = null): Map<String, Any> {
        work.check()
        val length = file.length()
        if (length > FILE_LIMIT) fail(Status.LIMIT)
        fun prefix(count: Int): ByteArray {
            val buffer = ByteBuffer.allocate(minOf(length, count.toLong()).toInt())
            while (buffer.hasRemaining()) {
                work.check()
                if (file.channel.read(buffer, buffer.position().toLong()) <= 0) fail(Status.STALE)
            }
            return buffer.array()
        }
        val signature = prefix(4)
        val zip = zipSignature(signature)
        if (zip || name.endsWith(".zip", true)) {
            if (archive != null || page != 0) fail(Status.DENIED)
            if (!zip) fail(Status.MALFORMED)
            if (declared != null) checkedMime(name, declared, signature)
            val snapshot = ArchiveFile(if (downloaded) file else copy(file, work), origin)
            try {
                return listArchive(snapshot, work)
            } catch (e: Throwable) {
                if (!downloaded) snapshot.close()
                throw e
            }
        }
        val bytes = prefix(TEXT_LIMIT)
        if (declared != null) {
            // The saved key binds the original MIME. Only the content check
            // uses the canonical name for the host's JPEG alias.
            val type = declared.substringBefore(';').trim()
            checkedMime(name, if (type.equals("image/jpg", ignoreCase = true)) "image/jpeg" else type, bytes)
        }
        val mime = mediaType(bytes)
        if (archive != null) checkMemberType(name, mime, bytes)
        if (mime == null) {
            if (page != 0 || name.substringAfterLast('.').lowercase() in
                setOf("png", "jpg", "jpeg", "gif", "webp", "pdf", "html", "htm", "mhtml", "xhtml") ||
                declared?.substringBefore(';')?.trim()?.lowercase() in setOf("text/html", "application/xhtml+xml") ||
                startsHtmlDocument(bytes.toString(Charsets.UTF_8))) fail(Status.DENIED)
            val body = try {
                textPreview(bytes, length > bytes.size) + ("size" to length.toInt())
            } catch (error: Failure) {
                // A verified opaque file need not be UTF-8. Keep format,
                // HTML, archive and declared-type denials above separate.
                if (downloaded && archive == null && error.status == Status.DENIED &&
                    declared?.startsWith("text/", true) != true) fail(Status.PREVIEW_UNAVAILABLE)
                throw error
            }
            if (length <= bytes.size) return body
            val token = UUID.randomUUID().toString()
            val input = if (downloaded) file else copy(file, work)
            try {
                synchronized(this) {
                    work.check()
                    if (archive != null && archives[archive.id] !== archive) fail(Status.STALE)
                    if (texts.size >= 4) fail(Status.LIMIT)
                    texts[token] = Text(work.id, input, archive, length.toInt(), mutableSetOf(body["next"] as Int))
                }
                return body + ("textSource" to token)
            } catch (e: Throwable) {
                if (!downloaded) input.close()
                throw e
            }
        }
        return renderPng(file, work, page, mime, needsStillWarning(mime, bytes), downloaded, archive = archive, thumbnail = thumbnail)
    }

    // Allow retries and reading backwards, but never seek to an offset
    // that was not returned for this exact snapshot. No shared file cursor.
    fun text(args: Map<*, *>, work: Work): Map<String, Any> {
        if (args.keys != setOf("textSource", "offset")) fail(Status.DENIED)
        val token = args["textSource"] as? String ?: fail(Status.DENIED)
        val at = args["offset"] as? Double ?: fail(Status.DENIED)
        if (at % 1 != 0.0 || at !in 1.0..FILE_LIMIT.toDouble()) fail(Status.DENIED)
        val offset = at.toInt()
        val source = synchronized(this) {
            val source = texts[token] ?: fail(Status.STALE)
            if (offset !in source.offsets || offset >= source.size) fail(Status.DENIED)
            source
        }
        val buffer = ByteBuffer.allocate(minOf(TEXT_LIMIT, source.size - offset))
        try {
            while (buffer.hasRemaining()) {
                work.check()
                if (source.file.channel.read(buffer, offset.toLong() + buffer.position()) <= 0) fail(Status.STALE)
            }
        } catch (e: Failure) { throw e } catch (_: java.io.IOException) { fail(Status.STALE) }
        val body = textPreview(buffer.array(), offset + buffer.capacity() < source.size, offset)
        synchronized(this) {
            work.check()
            if (texts[token] !== source) fail(Status.STALE)
            source.offsets.add(body["next"] as Int)
        }
        return body + mapOf("size" to source.size, "textSource" to token)
    }

    fun region(args: Map<*, *>, work: Work): Map<String, Any> {
        val source = synchronized(this) { sources[args["source"] as? String] } ?: fail(Status.STALE)
        if (source.pdf) fail(Status.DENIED)
        val crop = try {
            ImageRegion.parse(args).also { it.check(source.size.width, source.size.height) }
        } catch (_: Exception) { fail(Status.DENIED) }
        return renderPng(source.file, work, source = source, crop = crop)
    }

    fun page(args: Map<*, *>, work: Work): Map<String, Any> {
        if (args.keys != setOf("document", "page")) fail(Status.DENIED)
        val source = synchronized(this) { sources[args["document"] as? String] } ?: fail(Status.STALE)
        val page = args["page"] as? Double ?: fail(Status.DENIED)
        if (!source.pdf || page !in 1.0..source.size.pages.toDouble() || page % 1 != 0.0) fail(Status.DENIED)
        return renderPng(source.file, work, page.toInt() - 1, "application/pdf", source = source)
    }

    private fun copy(file: RandomAccessFile, work: Work): RandomAccessFile =
        snapshot(files.dir) { copy ->
            copySnapshot(file, copy, work)
        }

    private fun renderPng(file: RandomAccessFile, work: Work, page: Int = 0, mime: String? = null,
        warning: Boolean = false, downloaded: Boolean = false, source: Source? = null,
        crop: ImageRegion? = null, archive: ZipArchive? = source?.archive, thumbnail: Boolean = false): Map<String, Any> = synchronized(decoder) {
        work.check()
        val pdf = mime == "application/pdf"
        val canRefine = !thumbnail && crop == null && !pdf && mime != "image/gif"
        var output: RandomAccessFile? = null
        var local: RandomAccessFile? = null
        var retained = false
        var published = false
        try {
            output = fileAccess { scratch(files.dir) }
            // Only picker files need a separate lifetime from their upload.
            if (!downloaded && source == null) local = copy(file, work)
            val input = local ?: file
            work.check()
            input.seek(0)
            val result = raster(input, output, if (thumbnail) THUMBNAIL_PAGE else page, pdf, crop)
            work.check()
            if (result.pages == -1) {
                if (archive != null) fail(Status.RENDER_FAILED)
                if (downloaded || source?.pdf == true) fail(Status.PREVIEW_UNAVAILABLE)
            }
            if (result.pages == 0) fail(Status.RENDER_FAILED)
            require(result.pages in (page + 1)..2000 && output.length() in 1L..RASTER_BYTES)
            if (!pdf) dimensions(result.width, result.height)
            if (source != null) require(result == source.size)
            retained = source == null && (pdf && result.pages > 1 || canRefine && overviewSample(result.width, result.height) > 1)
            synchronized(this) {
                work.check()
                if (archive != null && archives[archive.id] !== archive) fail(Status.STALE)
                if (source != null && source !in sources.values) fail(Status.STALE)
                require(outputs.size < 4)
                val ticket = "$ORIGIN/preview/" + UUID.randomUUID()
                val body = mutableMapOf<String, Any>("src" to ticket)
                if (crop == null) {
                    body["kind"] = if (pdf) "pdf" else "image"
                    body["pages"] = result.pages
                    body["frameOnly"] = warning
                }
                if (retained) {
                    require(sources.size < 4)
                    val token = UUID.randomUUID().toString()
                    sources[token] = Source(work.id, input, result, archive, pdf)
                    if (pdf) body["document"] = token
                    else body["detail"] = mapOf("source" to token, "width" to result.width, "height" to result.height)
                }
                outputs[ticket] = Output(work.id, source, output, archive)
                published = true
                body
            }
        } catch (e: Failure) {
            throw e
        } catch (e: Exception) {
            work.check()
            fail(Status.DENIED)
        } finally {
            if (!published) output?.close()
            if (!published || !retained) local?.close()
        }
    }
}

internal class IsolatedRenderer(private val context: Context) {
    fun raster(input: RandomAccessFile, output: RandomAccessFile, page: Int, pdf: Boolean, region: ImageRegion?): RasterResult {
        if (region != null) {
            val memory = ActivityManager.MemoryInfo()
            context.getSystemService(ActivityManager::class.java).getMemoryInfo(memory)
            if (memory.lowMemory) return RasterResult(0)
        }
        val connected = ArrayBlockingQueue<IBinder>(1)
        val connection = object : ServiceConnection {
            override fun onServiceConnected(name: ComponentName, binder: IBinder) { connected.offer(binder) }
            override fun onServiceDisconnected(name: ComponentName) = Unit
        }
        if (!context.bindService(Intent(context, RenderService::class.java), connection, Context.BIND_AUTO_CREATE)) return RasterResult(0)
        val data = Parcel.obtain()
        val completed = ArrayBlockingQueue<RasterResult>(1)
        val callback = object : Binder() {
            override fun onTransact(code: Int, data: Parcel, reply: Parcel?, flags: Int): Boolean {
                if (code != FIRST_CALL_TRANSACTION) return super.onTransact(code, data, reply, flags)
                completed.offer(RasterResult(data.readInt(), data.readInt(), data.readInt()))
                return true
            }
        }
        try {
            val service = connected.poll(4, TimeUnit.SECONDS) ?: return RasterResult(0)
            // Keep malformed decoders off the caller's synchronous binder
            // stack. Death and timeouts retire the binding without a page.
            service.linkToDeath({ completed.offer(RasterResult(0)) }, 0)
            data.writeStrongBinder(callback)
            data.writeFileDescriptor(input.fd)
            data.writeFileDescriptor(output.fd)
            data.writeInt(page)
            data.writeInt(if (pdf) 1 else 0)
            data.writeInt(if (region == null) 0 else 1)
            if (region != null) {
                data.writeInt(region.left)
                data.writeInt(region.top)
                data.writeInt(region.right)
                data.writeInt(region.bottom)
                data.writeInt(region.sample)
            }
            if (!service.transact(IBinder.FIRST_CALL_TRANSACTION, data, null, IBinder.FLAG_ONEWAY)) return RasterResult(0)
            return completed.poll(10, TimeUnit.SECONDS) ?: RasterResult(0)
        } finally {
            data.recycle()
            context.unbindService(connection)
        }
    }
}

internal fun copySnapshot(file: RandomAccessFile, copy: RandomAccessFile, work: Work) {
    val length = file.length()
    require(length <= FILE_LIMIT)
    val buffer = ByteBuffer.allocate(32768)
    var offset = 0L
    while (offset < length) {
        work.check()
        buffer.clear()
        buffer.limit(minOf(buffer.capacity().toLong(), length - offset).toInt())
        val n = file.channel.read(buffer, offset)
        if (n <= 0) fail(Status.STALE)
        fileAccess { copy.write(buffer.array(), 0, n) }
        offset += n
    }
}
