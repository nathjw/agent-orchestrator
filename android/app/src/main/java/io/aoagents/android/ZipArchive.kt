package io.aoagents.android

import java.io.RandomAccessFile
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.text.Normalizer
import java.util.UUID
import java.util.zip.CRC32
import java.util.zip.Inflater

// Classic single-volume ZIP only. The source descriptor is already unlinked,
// so ZipFile (which reopens by path) cannot own this snapshot. Inspect the
// central directory and local record boundaries without inflating any data.
private const val MAX_RECORDS = 2048
private const val MAX_NODES = 3072
private const val MAX_TOTAL = 128L * 1024 * 1024
private const val MAX_RATIO = 200
private const val DESCRIPTOR = 8

private fun valid(condition: Boolean) {
    if (!condition) fail(Status.MALFORMED)
}

private fun limit(condition: Boolean) {
    if (!condition) fail(Status.LIMIT)
}

private fun ByteBuffer.word(at: Int) = getShort(at).toInt() and 65535
private fun ByteBuffer.uint(at: Int) = getInt(at).toLong() and 0xffffffffL
private fun ByteBuffer.bytes(at: Int, count: Int) = ByteArray(count).also {
    position(at)
    get(it)
}

private fun RandomAccessFile.block(at: Long, count: Int): ByteBuffer {
    valid(at >= 0 && count >= 0 && at + count <= length())
    val buffer = ByteBuffer.allocate(count).order(ByteOrder.LITTLE_ENDIAN)
    while (buffer.hasRemaining()) valid(channel.read(buffer, at + buffer.position()) > 0)
    return buffer
}

private class Budget(private val work: Work) {
    private val start = System.nanoTime()
    fun check() {
        work.check()
        limit(System.nanoTime() - start < 5_000_000_000L)
    }
}

private val sourceTypes = setOf(
    "txt", "log", "csv", "tsv", "json", "jsonl", "xml", "yml", "yaml", "toml", "ini", "conf", "properties",
    "diff", "patch", "sql", "sh", "bash", "bat", "ps1", "c", "cc", "cpp", "h", "hpp", "cs", "java", "kt",
    "kts", "gradle", "go", "rs", "swift", "py", "rb", "php", "js", "jsx", "mjs", "cjs", "ts", "tsx", "css",
    "scss", "vue", "svelte", "dart", "r", "lua", "proto", "graphql", "tex", "rst", "env", "gitignore",
)

private fun kind(name: String): String = when (name.substringAfterLast('/').substringAfterLast('.').lowercase()) {
    "png", "jpeg", "jpg", "webp", "gif" -> "image"
    "pdf" -> "pdf"
    "md", "markdown" -> "markdown"
    "html", "htm", "xhtml", "mhtml" -> "html"
    "zip", "jar", "apk", "tar", "gz", "7z", "rar" -> "nested"
    in sourceTypes, "readme", "license", "makefile", "dockerfile" -> "text"
    else -> "unsupported"
}

private val htmlStart = Regex("""(?i)<(?:!doctype\s+html|html|head|body|script|iframe|object|embed|frameset|meta|title|link|style)\b""")

// Inspect the first token after a possible BOM, XML declaration or comments.
// The literal and Markdown readers can safely show embedded code examples.
internal fun startsHtmlDocument(text: String): Boolean {
    var at = 0
    while (at < text.length) {
        while (at < text.length && (text[at].isWhitespace() || text[at] == '\uFEFF')) at++
        val terminator = when {
            text.startsWith("<!--", at) -> "-->"
            text.startsWith("<?xml", at, ignoreCase = true) -> "?>"
            else -> return htmlStart.matchesAt(text, at)
        }
        val end = text.indexOf(terminator, at + 4)
        if (end < 0) return false
        at = end + terminator.length
    }
    return false
}

internal fun checkMemberType(name: String, mime: String?, prefix: ByteArray) {
    // Do not let a disguised document fall through to the literal reader.
    when (kind(name)) {
        "image", "pdf" -> checkedMime(name, null, prefix)
        "text", "markdown" -> if (mime != null || startsHtmlDocument(prefix.toString(Charsets.UTF_8)))
            fail(Status.DENIED)
        else -> fail(Status.DENIED)
    }
}

private data class Record(
    val offset: Long, val name: String, val flags: Int, val method: Int,
    val crc: Long, val packed: Long, val size: Long,
) {
    val directory = name.endsWith('/')
    private val encrypted = flags and 0x2041 != 0 || method == 99
    private val supported = method in setOf(0, 8) && flags and 0x080e.inv() == 0
    val exportable = !directory && !encrypted && supported && size <= FILE_LIMIT && size <= packed * MAX_RATIO
    val type = when {
        directory -> "folder"
        encrypted -> "encrypted"
        !supported -> "unsupported"
        !exportable -> "limit"
        else -> kind(name)
    }

    fun matches(header: ByteBuffer, at: Int) = header.uint(at) == crc &&
        header.uint(at + 4) == packed && header.uint(at + 8) == size

    fun dataOffset(file: RandomAccessFile, end: Long): Long {
        val header = file.block(offset, 30)
        valid(header.getInt(0) == 0x04034b50 && header.word(6) == flags && header.word(8) == method)
        val names = header.word(26)
        val extra = header.word(28)
        valid(offset + 30 + names + extra <= end)
        val fields = file.block(offset + 30, names + extra)
        valid(name == fields.name(0, names, extra))
        val data = offset + 30 + names + extra
        val after = data + packed
        if (flags and DESCRIPTOR == 0) {
            valid(after == end && matches(header, 14))
        } else {
            valid(matches(header, 14) || (14..22 step 4).all { header.getInt(it) == 0 })
            val length = end - after
            valid(length == 12L || length == 16L)
            val descriptor = file.block(after, length.toInt())
            valid(length == 12L || descriptor.getInt(0) == 0x08074b50)
            valid(matches(descriptor, length.toInt() - 12))
        }
        valid(encrypted || method != 0 || size == packed)
        valid(!directory || size == 0L && crc == 0L && !encrypted)
        return data
    }
}

private fun ByteBuffer.name(start: Int, names: Int, extra: Int): String {
    limit(names <= 1024)
    val raw = bytes(start, names)
    val name = raw.decodeToString(throwOnInvalidSequence = true)
    var at = start + names
    val end = at + extra
    while (at < end) {
        valid(at + 4 <= end)
        val tag = word(at)
        val size = word(at + 2)
        at += 4
        valid(at + size <= end)
        when (tag) {
            1 -> fail(Status.LIMIT) // ZIP64
            0x000d, 0x756e -> fail(Status.MALFORMED) // Unix links and alternate file modes
            0x7075 -> valid(size == names + 5 && get(at).toInt() == 1 &&
                uint(at + 1) == CRC32().apply { update(raw) }.value && raw.contentEquals(bytes(at + 5, names)))
        }
        at += size
    }
    return name
}

private fun index(file: RandomAccessFile, budget: Budget): List<Record> {
    val length = file.length()
    // The end record is 22 bytes plus an optional 16-bit comment.
    val tail = file.block(maxOf(0L, length - 65557), minOf(65557L, length).toInt())
    val at = (tail.capacity() - 22 downTo 0).firstOrNull {
        tail.getInt(it) == 0x06054b50 && it + 22 + tail.word(it + 20) == tail.capacity()
    } ?: fail(Status.MALFORMED)
    val count = tail.word(at + 10)
    val size = tail.uint(at + 12)
    val start = tail.uint(at + 16)
    valid(tail.getInt(at + 4) == 0 && tail.word(at + 8) == count)
    limit(count <= MAX_RECORDS && size <= 2 * 1024 * 1024)
    valid(start + size == length - tail.capacity() + at)
    val central = file.block(start, size.toInt())
    var pos = 0
    var nameBytes = 0
    var total = 0L
    val records = List(count) {
        budget.check()
        valid(pos + 46 <= size && central.getInt(pos) == 0x02014b50 && central.word(pos + 34) == 0)
        val names = central.word(pos + 28)
        nameBytes += names
        limit(nameBytes <= 256 * 1024)
        val extra = central.word(pos + 30)
        val next = pos + 46 + names + extra + central.word(pos + 32)
        valid(next <= size)
        val name = central.name(pos + 46, names, extra)
        val mode = central.word(pos + 40) and 0xf000
        val dos = central.word(pos + 38)
        valid(mode == 0 || mode == (if (name.endsWith('/')) 0x4000 else 0x8000))
        valid(dos and 0x408 == 0 && (dos and 16 == 0 || name.endsWith('/')))
        val record = Record(central.uint(pos + 42), name, central.word(pos + 8), central.word(pos + 10),
            central.uint(pos + 16), central.uint(pos + 20), central.uint(pos + 24))
        if (record.exportable) total += record.size
        limit(total <= MAX_TOTAL)
        pos = next
        record
    }.sortedBy { it.offset }
    valid(pos.toLong() == size && (records.firstOrNull()?.offset ?: start) == 0L)
    return records.mapIndexed { i, record ->
        budget.check()
        record.copy(offset = record.dataOffset(file, records.getOrNull(i + 1)?.offset ?: start))
    }
}

private class Node(val name: String, val parent: String?, val folder: Boolean) {
    val id = UUID.randomUUID().toString()
    var record: Record? = null
    fun metadata() = mapOf("id" to id, "parent" to parent, "name" to name,
        "exportable" to (record?.exportable == true), "kind" to (record?.type ?: "folder"), "bytes" to (record?.size ?: 0L))
}

private val unsafe = Regex("""[\\:\p{Cc}\p{Cf}\u2044\u2215\uff0f\uff3c]""")

private fun tree(records: List<Record>, budget: Budget): Map<String, Node> {
    val paths = mutableMapOf<Pair<String?, String>, Node>()
    for (record in records) {
        budget.check()
        val parts = record.name.removeSuffix("/").split('/')
        limit(parts.size <= 16)
        var parent: String? = null
        for ((i, name) in parts.withIndex()) {
            limit(name.toByteArray().size <= 255)
            valid(name.isNotBlank() && name == name.trim() && !name.endsWith('.') && !unsafe.containsMatchIn(name))
            val key = Normalizer.normalize(name, Normalizer.Form.NFC).uppercase()
            val folder = i < parts.lastIndex || record.directory
            val node = paths.getOrPut(parent to key) {
                limit(paths.size < MAX_NODES)
                Node(name, parent, folder)
            }
            valid(node.folder == folder && node.name == name)
            if (i == parts.lastIndex) {
                valid(node.record == null)
                node.record = record
            }
            parent = node.id
        }
    }
    return paths.values.associateBy { it.id }
}

// Reader, accepted save and picker return share one read-only, unlinked
// descriptor. All reads are positional. Reopening issues fresh capabilities.
internal class ArchiveFile(val file: RandomAccessFile, val origin: ArchiveOrigin?) : AutoCloseable {
    private var references = 1

    @Synchronized fun retain(): ArchiveFile {
        if (references == 0) fail(Status.STALE)
        references++
        return this
    }

    @Synchronized override fun close() {
        check(references > 0)
        if (--references == 0) file.close()
    }
}

internal class ZipArchive(val owner: String, val snapshot: ArchiveFile, work: Work) : AutoCloseable {
    private val file = snapshot.file
    val id = UUID.randomUUID().toString()
    private val entries = try {
        val budget = Budget(work)
        tree(index(file, budget), budget)
    } catch (e: Failure) { throw e } catch (_: Exception) { fail(Status.MALFORMED) }

    fun listing() = mapOf("kind" to "archive", "archive" to id, "entries" to entries.values.map { it.metadata() })

    override fun close() = snapshot.close()

    // Only a token issued for this exact snapshot can select data. Never
    // use a name to look up bytes, or give the decoder the ZIP descriptor.
    fun read(entry: String, output: RandomAccessFile, work: Work): String {
        val record = entries[entry]?.record ?: fail(Status.STALE)
        if (record.type == "limit") fail(Status.LIMIT)
        if (record.type !in setOf("image", "pdf", "text", "markdown")) fail(Status.DENIED)
        return extract(record, output, work)
    }

    private fun selectable(entry: String): Record {
        val record = entries[entry]?.record ?: fail(Status.STALE)
        if (!record.exportable) fail(Status.DENIED)
        return record
    }

    fun selection(entry: String): Pair<String, Long> = selectable(entry).let { it.name.substringAfterLast('/') to it.size }

    fun export(entry: String, output: RandomAccessFile, work: Work) = extract(selectable(entry), output, work)

    private fun extract(record: Record, output: RandomAccessFile, work: Work): String {
        val budget = Budget(work)
        val input = ByteBuffer.allocate(32768)
        val decoded = ByteArray(32768)
        val inflater = if (record.method == 8) Inflater(true) else null
        val crc = CRC32()
        var read = 0L
        var written = 0L
        try {
            while (true) {
                budget.check()
                if (inflater == null && read == record.packed) break
                if (read < record.packed && (inflater == null || inflater.needsInput())) {
                    input.clear()
                    input.limit(minOf(input.capacity().toLong(), record.packed - read).toInt())
                    val n = file.channel.read(input, record.offset + read)
                    valid(n > 0)
                    read += n
                    inflater?.setInput(input.array(), 0, n)
                }
                val n = inflater?.inflate(decoded) ?: input.position()
                val bytes = if (inflater == null) input.array() else decoded
                written += n
                valid(written <= record.size)
                crc.update(bytes, 0, n)
                fileAccess { output.write(bytes, 0, n) }
                if (inflater != null) {
                    if (inflater.finished()) {
                        valid(inflater.bytesRead == record.packed)
                        break
                    }
                    valid(n > 0 || inflater.needsInput() && read < record.packed)
                }
            }
            valid(written == record.size && crc.value == record.crc)
            budget.check()
            return record.name.substringAfterLast('/')
        } catch (e: Failure) { throw e } catch (_: Exception) {
            work.check()
            if (!file.channel.isOpen) fail(Status.STALE)
            fail(Status.MALFORMED)
        } finally {
            inflater?.end()
        }
    }
}
