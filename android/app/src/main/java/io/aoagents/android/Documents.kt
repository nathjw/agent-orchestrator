package io.aoagents.android

import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody
import okio.BufferedSink
import java.io.Closeable
import java.io.File
import java.io.InputStream
import java.io.RandomAccessFile
import java.nio.ByteBuffer
import java.util.Base64
import java.util.UUID

internal const val FILE_LIMIT = 50 * 1024 * 1024
internal const val TOTAL_LIMIT = FILE_LIMIT * 2

internal data class FileScope(val host: String, val project: String, val owner: String,
    val instance: String, val draft: String, val version: String, val kind: String) {
    companion object {
        fun parse(host: String, raw: Any?): FileScope {
            val fields = raw as? Map<*, *> ?: fail(Status.CANCELLED)
            require(fields.keys == setOf("project", "owner", "instance", "draft", "version", "kind"))
            fun field(key: String) = (fields[key] as String).also { require(it.length <= 512) }
            return FileScope(host, field("project"), field("owner"), field("instance"), field("draft"),
                field("version"), field("kind")).also {
                if (it.kind == "standalone") {
                    require(it.project.isEmpty() && it.owner == "standalone" && creationId.matches(it.instance) &&
                        it.draft == "first" && it.version == "1")
                } else if (it.kind == "review") {
                    require(it.project.isNotBlank() && it.owner.isNotBlank() && it.draft == "reply" &&
                        it.instance.isNotBlank() && it.version.isNotBlank())
                } else require(it.kind in setOf("chat", "launch", "queue") && it.draft.isNotBlank() &&
                    it.owner.isNotBlank() && it.instance.isNotBlank() && it.version.isNotBlank())
            }
        }
    }
}

// No persistent URI permissions or readable cache names. An unlinked private
// descriptor survives provider changes and disappears even on process death.
internal fun scratch(dir: File): RandomAccessFile {
    val path = File.createTempFile("ao-", ".bin", dir)
    try {
        val file = RandomAccessFile(path, "rw")
        if (!path.delete()) { file.close(); fail(Status.STORAGE) }
        return file
    } finally {
        if (path.exists()) path.delete()
    }
}

// Open both handles before unlinking. The decoder only receives a read-only
// descriptor, even for later page and region requests on the same snapshot.
internal fun snapshot(dir: File, write: (RandomAccessFile) -> Unit): RandomAccessFile {
    val path = fileAccess { File.createTempFile("ao-", ".bin", dir) }
    try {
        fileAccess { RandomAccessFile(path, "rw") }.use { writer ->
            val reader = fileAccess { RandomAccessFile(path, "r") }
            try {
                if (!path.delete()) fail(Status.FILE_STORAGE)
                write(writer)
                return reader
            } catch (e: Throwable) {
                reader.close()
                throw e
            }
        }
    } finally {
        if (path.exists()) path.delete()
    }
}

internal fun safeName(value: String): String {
    val name = value.substringAfterLast('/').substringAfterLast('\\')
        .replace(Regex("[\\p{C}<>:\"|?*]"), "_").trim().trim('.')
    require(name.isNotBlank() && name.toByteArray().size <= 255)
    return name
}

internal fun mediaType(bytes: ByteArray): String? {
    fun starts(vararg signature: Int) = bytes.size >= signature.size &&
        signature.indices.all { bytes[it].toInt() and 255 == signature[it] }
    return when {
        starts(137, 80, 78, 71, 13, 10, 26, 10) -> "image/png"
        starts(255, 216, 255) -> "image/jpeg"
        starts(71, 73, 70, 56) -> "image/gif"
        starts(82, 73, 70, 70) && bytes.size >= 12 && String(bytes, 8, 4, Charsets.US_ASCII) == "WEBP" -> "image/webp"
        starts(37, 80, 68, 70, 45) -> "application/pdf"
        else -> null
    }
}

internal fun zipSignature(bytes: ByteArray): Boolean {
    if (bytes.size < 4) return false
    val tag = ByteBuffer.wrap(bytes).int
    return tag == 0x504b0304 || tag == 0x504b0506
}

internal fun checkedMime(name: String, declared: String?, prefix: ByteArray): String {
    val mime = declared.orEmpty().lowercase().substringBefore(';').trim()
    val ext = name.substringAfterLast('.', "").lowercase()
    val expected = when (ext) {
        "jpg", "jpeg" -> "image/jpeg"
        "gif", "webp", "png" -> "image/$ext"
        "pdf" -> "application/pdf"
        "svg", "svgz" -> fail(Status.DENIED)
        else -> null
    }
    val actual = mediaType(prefix)
    // Stored ZIP members may contain SVG markup. Only inspect that content
    // when a member is selected, never as the outer document's MIME.
    val zip = zipSignature(prefix)
    val text = if (zip) "" else prefix.toString(Charsets.UTF_8)
    if (mime == "image/svg+xml" || Regex("(?i)<svg[\\s/>]").containsMatchIn(text) ||
        expected != null && expected != actual ||
        (mime.startsWith("image/") || mime == "application/pdf") && mime != actual ||
        mime.startsWith("text/") && (zip || actual != null || 0.toByte() in prefix)) fail(Status.DENIED)
    return actual ?: when {
        zip || 0.toByte() in prefix -> "application/octet-stream"
        ext in setOf("md", "markdown") -> "text/markdown"
        ext == "csv" -> "text/csv"
        ext == "json" -> "application/json"
        mime.startsWith("text/") || ext in setOf("txt", "log") -> "text/plain"
        else -> "application/octet-stream"
    }
}

internal class Document(val scope: FileScope, val name: String, val mime: String,
    val bytes: Int, val file: RandomAccessFile) : Closeable {
    val id = UUID.randomUUID().toString()
    fun metadata() = mapOf("id" to id, "name" to name, "mimeType" to mime, "bytes" to bytes)
    override fun close() = file.close()
}

internal class Documents(val dir: File) : Closeable {
    private val entries = mutableMapOf<String, Document>()

    @Synchronized fun get(scope: FileScope, id: String) =
        entries[id]?.takeIf { it.scope == scope } ?: fail(Status.STALE)

    @Synchronized fun remove(scope: FileScope, id: String) {
        if (entries[id]?.scope == scope) entries.remove(id)?.close()
    }

    @Synchronized fun retain(host: String?) {
        entries.values.filter { host == null || it.scope.host != host }.forEach { remove(it.scope, it.id) }
    }

    override fun close() = retain(null)

    // A single picker worker imports batches. Never trust provider sizes.
    fun import(scope: FileScope, rawName: String, mime: String?, input: InputStream, work: Work): Document {
        val name = safeName(rawName)
        val limit = synchronized(this) {
            val selected = entries.values.filter { it.scope == scope }
            if (selected.size >= 8 || entries.size >= 32) fail(Status.LIMIT)
            minOf(FILE_LIMIT, TOTAL_LIMIT - selected.sumOf { it.bytes },
                2 * TOTAL_LIMIT - entries.values.sumOf { it.bytes })
        }
        val file = scratch(dir)
        try {
            val buffer = ByteArray(32768)
            var size = 0
            while (true) {
                work.check()
                val n = input.read(buffer, 0, minOf(buffer.size, limit - size + 1))
                if (n < 0) break
                if (n == 0 || n > limit - size) fail(Status.LIMIT)
                file.write(buffer, 0, n)
                size += n
            }
            if (size == 0) fail(Status.DENIED)
            val prefix = ByteArray(minOf(size, 8192))
            file.seek(0)
            file.readFully(prefix)
            val doc = Document(scope, name, checkedMime(name, mime, prefix), size, file)
            synchronized(this) {
                work.check()
                entries[doc.id] = doc
            }
            return doc
        } catch (e: Exception) {
            file.close()
            throw e
        }
    }
}

// Encode only on the wire. Independent positional reads allow preview and
// submission without sharing a cursor. All non-final chunks are triples.
internal class Upload(private val fields: Map<*, *>, private val files: List<Document>,
    private val retained: List<String>, private val queue: Boolean) : RequestBody() {
    override fun contentType() = "application/json".toMediaType()
    override fun isOneShot() = true
    override fun writeTo(sink: BufferedSink) {
        sink.writeUtf8(json.toJson(fields).dropLast(1))
        if (fields.isNotEmpty()) sink.writeByte(','.code)
        sink.writeUtf8("\"attachments\":[")
        var separator = ""
        for (path in retained) {
            sink.writeUtf8(separator + json.toJson(mapOf("path" to path)))
            separator = ","
        }
        val chunk = ByteArray(3 * 8192)
        for (doc in files) {
            sink.writeUtf8(separator + "{")
            separator = ","
            if (queue) sink.writeUtf8("\"name\":" + json.toJson(doc.name) + ",")
            sink.writeUtf8("\"mimeType\":" + json.toJson(doc.mime) + ",\"data\":\"")
            var offset = 0
            while (offset < doc.bytes) {
                val length = minOf(chunk.size, doc.bytes - offset)
                val buffer = ByteBuffer.wrap(chunk, 0, length)
                while (buffer.hasRemaining()) {
                    if (doc.file.channel.read(buffer, offset.toLong() + buffer.position()) <= 0) fail(Status.STALE)
                }
                sink.write(Base64.getEncoder().encode(if (length == chunk.size) chunk else chunk.copyOf(length)))
                offset += length
            }
            sink.writeUtf8("\"}")
        }
        sink.writeUtf8("]}")
    }
}
