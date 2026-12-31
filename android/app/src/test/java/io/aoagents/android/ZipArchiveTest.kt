package io.aoagents.android

import okhttp3.Headers
import okio.Buffer
import okio.ByteString.Companion.encodeUtf8
import okio.ByteString.Companion.toByteString
import org.junit.After
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.ByteArrayOutputStream
import java.io.RandomAccessFile
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.util.zip.CRC32
import java.util.zip.ZipEntry
import java.util.zip.ZipOutputStream

class ZipArchiveTest {
    @get:Rule val temp = TemporaryFolder()
    private val outputs = mutableListOf<RandomAccessFile>()
    private var onRender = {}
    private val previews by lazy {
        Previews(Documents(temp.root)) { input, output, page, pdf, _ ->
            input.seek(0)
            assertEquals(if (pdf) '%'.code else 0xff, input.read())
            assertEquals(if (pdf) 1 else 0, page)
            output.write(1)
            outputs.add(output)
            onRender()
            RasterResult(if (pdf) 2 else 1, 3600, 2400)
        }
    }

    @After fun clean() {
        previews.clear()
        previews.discard()
        assertTrue(outputs.all { !it.channel.isOpen })
        assertTrue(temp.root.listFiles()!!.isEmpty())
    }

    private fun zip(vararg items: Pair<String, String>, stored: Boolean = false): ByteArray {
        val out = ByteArrayOutputStream()
        ZipOutputStream(out).use { stream ->
            stream.setComment("Fixture with a comment")
            for ((name, text) in items) {
                val bytes = if (name.endsWith(".jpg")) byteArrayOf(-1, -40, -1, 0) else text.toByteArray()
                val entry = ZipEntry(name)
                if (stored) {
                    entry.method = ZipEntry.STORED
                    entry.size = bytes.size.toLong()
                    entry.crc = CRC32().apply { update(bytes) }.value
                }
                stream.putNextEntry(entry)
                stream.write(bytes)
                stream.closeEntry()
            }
        }
        return out.toByteArray()
    }

    private fun ByteArray.change(edit: ByteBuffer.(Int) -> Unit): ByteArray {
        val buffer = ByteBuffer.wrap(copyOf()).order(ByteOrder.LITTLE_ENDIAN)
        val central = (0..size - 4).first { buffer.getInt(it) == 0x02014b50 }
        buffer.edit(central)
        return buffer.array()
    }

    private fun download(data: ByteArray, id: String = "request", name: String = "bundle.zip",
        hash: String = data.toByteString().sha256().hex()): Map<String, Any> =
        previews.download(Preview(name, 0, hash, data.size), Buffer().write(data), Work(id), Headers.headersOf())

    private fun Map<String, Any>.rows() = (getValue("entries") as List<*>).map { it as Map<*, *> }
    private fun Map<String, Any>.args(name: String, parent: String? = null, page: Int = 1): Map<String, Any> {
        val id = parent?.let { p -> rows().single { it["name"] == p }["id"] }
        val row = rows().single { it["name"] == name && it["parent"] == id }
        return mapOf("archive" to getValue("archive"), "entry" to row["id"]!!, "page" to page.toDouble())
    }

    private fun rejects(status: Status, action: () -> Unit) {
        assertEquals(status, assertThrows(Failure::class.java, action).status)
    }

    @Test fun verifiedIndexAndLazyReaders() {
        val long = "測".repeat(82) + ".kt"
        val source = (1..18000).joinToString("\n") { "val value$it = $it" }
        val bytes = zip("Notes/guide.md" to "# Creek", "Notes/" to "", "空/" to "", "川/guide.md" to "# River",
            "川/$long" to source, "Screens/detail.jpg" to "", "report.pdf" to "%PDF-1.5", "zero.txt" to "")
        rejects(Status.STALE) { download(bytes, hash = "a".repeat(64)) }
        val listing = download(bytes, name = "arbitrary.bin")
        assertEquals("archive", listing["kind"])
        assertEquals(10, listing.rows().size)
        assertTrue(listing.rows().all { it.keys == setOf("kind", "id", "parent", "name", "bytes", "exportable") })
        assertTrue(listing.rows().none { (it["name"] as String).contains('/') })
        assertTrue(outputs.isEmpty())
        assertFalse(json.toJson(listing).contains("Creek"))
        assertEquals("# River", previews.member(listing.args("guide.md", "川"), Work())["text"])
        assertEquals("# Creek", previews.member(listing.args("guide.md", "Notes"), Work())["text"])
        val large = previews.member(listing.args(long, "川"), Work())
        assertEquals(true, large["truncated"])
        assertEquals(source.take(96 * 1024), large["text"])
        fun next(frame: Map<String, Any>) = previews.text(mapOf("textSource" to frame["textSource"],
            "offset" to (frame["next"] as Int).toDouble()), Work())
        val content = generateSequence(large) { if (it["truncated"] == true) next(it) else null }
        assertEquals(source, content.joinToString("") { it["text"] as String })
        assertEquals("", previews.member(listing.args("zero.txt"), Work())["text"])
        assertEquals("pdf", previews.member(listing.args("report.pdf", page = 2), Work("pdf"))["kind"])
        val image = previews.member(listing.args("detail.jpg", "Screens"), Work("member"))
        val crop = mapOf("source" to (image["detail"] as Map<*, *>)["source"], "left" to 10.0, "top" to 20.0,
            "right" to 900.0, "bottom" to 300.0, "sample" to 1.0)
        assertTrue("src" in previews.region(crop, Work("region")))
        previews.clear("request")
        rejects(Status.STALE) { next(large) }
        assertTrue(outputs.all { !it.channel.isOpen })
        rejects(Status.STALE) { previews.region(crop, Work()) }
        rejects(Status.STALE) { previews.member(listing.args("guide.md", "Notes"), Work()) }
    }

    @Test fun memberRendererMemoryPressureIsNotAnAccessDenial() {
        val reader = Previews(Documents(temp.root)) { _, output, _, _, _ ->
            outputs.add(output)
            RasterResult(-1)
        }
        val data = zip("map.pdf" to "%PDF-1.7", "site.jpg" to "", "fake.pdf" to "<html>")
        val spec = Preview("survey.zip", 0, data.toByteString().sha256().hex(), data.size)
        val listing = reader.download(spec, Buffer().write(data), Work("reader"), Headers.headersOf())
        try {
            for (name in listOf("map.pdf", "site.jpg")) {
                rejects(Status.RENDER_FAILED) { reader.member(listing.args(name), Work()) }
            }
            rejects(Status.DENIED) { reader.member(listing.args("fake.pdf"), Work()) }
            assertEquals(2, outputs.size)
        } finally { reader.clear() }
    }

    @Test fun verifiedSavedQueueAndPickerAreIndependent() {
        val data = zip("note.md" to "# Selected", "nested.zip" to "no", "drawing.svg" to "<svg/>", stored = true)
        val hash = data.toByteString().sha256().hex()
        assertEquals("application/octet-stream", checkedMime("source.zip", "application/zip", data))
        val key = "$hash:source.zip:application/zip".encodeUtf8().sha256().hex()
        val spec = Preview("source.zip", 0, null, data.size, QueueFile("attachment-$key.zip", "application/zip"))
        val headers = Headers.headersOf("Content-Length", data.size.toString(), "ETag", "\"$hash\"",
            "Content-Type", "application/octet-stream")
        rejects(Status.STALE) { previews.download(spec, Buffer().write(data.change { put(39, 1) }), Work(), headers) }
        val saved = previews.download(spec, Buffer().write(data), Work("saved"), headers)
        val local = scratch(temp.root).use { it.write(data); previews.render(it, "source.zip", 0, Work("local")) }
        val args = saved.args("note.md")
        rejects(Status.STALE) { previews.member(args + ("archive" to local["archive"]), Work()) }
        rejects(Status.STALE) { previews.member(args + ("entry" to "note.md"), Work()) }
        rejects(Status.DENIED) { previews.member(args + ("path" to "note.md"), Work()) }
        rejects(Status.DENIED) { previews.member(args + ("page" to 1.5), Work()) }
        assertEquals("# Selected", previews.member(args, Work())["text"])
        previews.clear("saved")
        rejects(Status.STALE) { previews.member(args, Work()) }
        assertEquals("# Selected", previews.member(local.args("note.md"), Work())["text"])
        previews.clear()
        rejects(Status.STALE) { previews.member(local.args("note.md"), Work()) }
    }

    @Test fun blockedEntriesLeaveSafeSiblingsUsable() {
        val data = zip("private.txt" to "secret", "safe.go" to "package main", "Export.bin" to "binary", "more.zip" to "nested",
            "x.htm" to "<body>not shell</body>", "x.txt" to "<!doctype html><script>throw 1</script>",
            "ratio.txt" to "a".repeat(1_000_000)).change {
            putShort(6, (getShort(6).toInt() or 1).toShort())
            putShort(it + 8, (getShort(it + 8).toInt() or 1).toShort())
        }
        val listing = download(data)
        for ((name, kind) in mapOf("private.txt" to "encrypted", "Export.bin" to "unsupported",
            "more.zip" to "nested", "x.htm" to "html", "ratio.txt" to "limit")) {
            val row = listing.rows().single { it["name"] == name }
            assertEquals(kind, row["kind"])
            assertEquals(kind !in listOf("limit", "encrypted"), row["exportable"])
            rejects(if (kind == "limit") Status.LIMIT else Status.DENIED) { previews.member(listing.args(name), Work()) }
        }
        rejects(Status.DENIED) { previews.member(listing.args("x.txt"), Work()) }
        assertEquals("package main", previews.member(listing.args("safe.go"), Work())["text"])
    }

    @Test fun extractionIsIndependentOfRenderingAndNeverVisitsSiblings() {
        val data = zip("bad.bin" to "broken", "left/site.txt" to "North", "right/site.txt" to "South",
            "empty.bin" to "", "data.bin" to "x\u0000y", "link.html" to "<script>throw 1</script>",
            "inner.zip" to "PK\u0003\u0004", stored = true).change { put(37, 1) }
        scratch(temp.root).use { file ->
            file.write(data)
            val archive = ZipArchive("one", ArchiveFile(file, null), Work())
            val index = archive.listing()
            fun token(name: String, parent: String? = null) = index.args(name, parent)["entry"] as String
            fun extract(name: String, parent: String? = null) = scratch(temp.root).use { out ->
                assertEquals(name, archive.export(token(name, parent), out, Work()))
                out.seek(0)
                ByteArray(out.length().toInt()).also { out.readFully(it) }.decodeToString()
            }
            assertEquals("South", extract("site.txt", "right"))
            assertEquals("North", extract("site.txt", "left"))
            assertEquals("", extract("empty.bin"))
            assertEquals("PK\u0003\u0004", extract("inner.zip"))
            assertEquals("<script>throw 1</script>", extract("link.html"))
            rejects(Status.MALFORMED) { extract("bad.bin") }
            rejects(Status.STALE) { extract("left") }
            assertEquals("x\u0000y", extract("data.bin"))
            assertTrue(outputs.isEmpty())
        }
    }

    @Test fun unsupportedMethodsAreNotUnknownFileTypes() {
        val data = zip("data.bin" to "opaque", "safe.bin" to "allowed", stored = true).change {
            putShort(8, 12)
            putShort(it + 10, 12)
        }
        scratch(temp.root).use { file ->
            file.write(data)
            val archive = ZipArchive("one", ArchiveFile(file, null), Work())
            val index = archive.listing()
            assertEquals(listOf(false, true), index.rows().map { it["exportable"] })
            scratch(temp.root).use { out ->
                rejects(Status.DENIED) { archive.export(index.args("data.bin")["entry"] as String, out, Work()) }
                assertEquals(0L, out.length())
            }
        }
    }

    @Test fun allowJavaGenericsInSource() {
        val source = "class Example { List<Object> values; }"
        val listing = download(zip("Example.java" to source))
        assertEquals(source, previews.member(listing.args("Example.java"), Work())["text"])
    }

    @Test fun allowFencedMarkupButDenyDisguisedDocuments() {
        val markdown = "# Usage\n\n```html\n<script>alert(1)</script>\n```"
        val listing = download(zip("README.md" to markdown,
            "page.md" to "\uFEFF  <!-- saved -->\n<HTML lang=en><body>hidden</body></HTML>",
            "page.xml" to "<?xml version=\"1.0\"?>\n<!-- exported --><html xmlns=\"http://www.w3.org/1999/xhtml\"/>",
            "script.txt" to " \t\n<ScRiPt>alert(1)</ScRiPt>"))
        for (name in listOf("page.md", "page.xml", "script.txt"))
            rejects(Status.DENIED) { previews.member(listing.args(name), Work()) }
        assertEquals(markdown, previews.member(listing.args("README.md"), Work())["text"])
    }

    @Test fun rejectAmbiguousPathsLinksBoundariesAndHeaders() {
        for (name in listOf("../a", "ab/../c", "/a", "C:/a", "ab//c", "a\\b", "./a", "a./b", "a/ /b",
            "a\u0000b", "a\u202eb", "a\uff0fb")) rejects(Status.MALFORMED) { download(zip(name to "x")) }
        for ((a, b) in listOf("dup" to "DUP", "a" to "a/b", "a/b" to "a", "a/" to "a",
            "one/a" to "One/b", "è" to "e\u0300")) rejects(Status.MALFORMED) { download(zip(a to "", b to "")) }
        val data = zip("x.txt" to "payload", "y.txt" to "second")
        val duplicate = data.change {
            for (i in 0 until capacity() - 4) if (getInt(i) == 0x04034b50 || getInt(i) == 0x02014b50)
                put(i + (if (getInt(i) == 0x04034b50) 30 else 46), 'x'.code.toByte())
        }
        for (bad in listOf(duplicate, data.copyOf(data.size - 1), data.change { put(30, 65) },
            data.change { putShort(it + 40, 0xa1ff.toShort()) }, data.change { putShort(it + 38, 0x400) },
            data.change { putInt(it + 42, 1) }, data.change { putShort(8, 0) }, data.change { putShort(6, 0) },
            data.change { putInt(it + 16, 42) }, data.change { putInt(it + 20, Int.MAX_VALUE) },
            data.change { putInt(it, 0) }, data.change { putInt(0, 0) })) {
            rejects(Status.MALFORMED) { download(bad) }
        }
    }

    @Test fun crcAndActualSizeBeforeAnyReader() {
        val bytes = zip("bad.jpg" to "", "good.txt" to "readable", stored = true)
        val listing = download(bytes.change { put(37, 1) })
        rejects(Status.MALFORMED) { previews.member(listing.args("bad.jpg"), Work()) }
        assertTrue(outputs.isEmpty())
        assertEquals("readable", previews.member(listing.args("good.txt"), Work())["text"])
        val forged = zip("bad.txt" to "a".repeat(500_000)).change {
            putInt(it - 4, 1) // Matching descriptor and directory understate actual output
            putInt(it + 24, 1)
        }
        val small = download(forged)
        rejects(Status.MALFORMED) { previews.member(small.args("bad.txt"), Work()) }
    }

    @Test fun archiveAndDirectoryLimits() {
        rejects(Status.LIMIT) { download(zip(*Array(2049) { "$it.txt" to "" })) }
        rejects(Status.LIMIT) { download(zip("x/".repeat(16) + "file" to "")) }
        rejects(Status.LIMIT) { download(zip("a".repeat(256) to "")) }
        rejects(Status.LIMIT) { download(zip(("x".repeat(240) + "/").repeat(5) + "a" to "")) }
        rejects(Status.MALFORMED) { download(zip("huge" to "").change { putInt(it + 24, 129 * 1024 * 1024) }) }
        val data = zip("large.txt" to "x").change {
            putInt(it - 4, PREVIEW_LIMIT + 1)
            putInt(it + 24, PREVIEW_LIMIT + 1)
        }
        val listing = download(data)
        rejects(Status.LIMIT) { previews.member(listing.args("large.txt"), Work()) }
        assertTrue(download(zip(), id = "empty").rows().isEmpty())
    }

    @Test fun largeMemberAndInaccessibleBombDoNotBlockSafeNavigation() {
        val data = zip("huge.pdf" to "x", "safe.txt" to "ok").change {
            putInt(it + 24, 129 * 1024 * 1024)
            val descriptor = (0 until it).first { pos -> getInt(pos) == 0x08074b50 }
            putInt(descriptor + 12, 129 * 1024 * 1024)
        }
        val mixed = download(data)
        rejects(Status.LIMIT) { previews.member(mixed.args("huge.pdf"), Work()) }
        assertEquals("ok", previews.member(mixed.args("safe.txt"), Work())["text"])
        val large = zip("large.pdf" to ("%PDF-" + "a".repeat(PREVIEW_LIMIT)), stored = true)
        val listing = download(large, "large")
        assertTrue(outputs.isEmpty())
        assertEquals("pdf", previews.member(listing.args("large.pdf", page = 2), Work("doc"))["kind"])
    }

    @Test fun cancelInflationAtAChunkBoundary() {
        val text = (1..60000).joinToString("\n") { "measurement $it" }
        val data = zip("samples.txt" to text)
        val work = Work()
        val path = temp.newFile()
        val output = object : RandomAccessFile(path, "rw") {
            override fun write(bytes: ByteArray, off: Int, len: Int) {
                super.write(bytes, off, len)
                work.cancel()
            }
        }
        assertTrue(path.delete())
        output.use {
            scratch(temp.root).use { file ->
                file.write(data)
                val archive = ZipArchive("a", ArchiveFile(file, null), work)
                val token = archive.listing().args("samples.txt")["entry"] as String
                rejects(Status.CANCELLED) { archive.export(token, output, work) }
                assertTrue(output.length() in 1..32768L)
            }
        }
    }

    @Test fun cancellationAndReleaseDuringRaster() {
        val data = zip("image.jpg" to "")
        val cancelled = Work().apply { cancel() }
        scratch(temp.root).use { file ->
            file.write(data)
            rejects(Status.CANCELLED) { ZipArchive("a", ArchiveFile(file, null), cancelled) }
        }
        val args = download(data).args("image.jpg")
        rejects(Status.CANCELLED) { previews.member(args, cancelled) }
        val work = Work("member")
        onRender = { work.cancel() }
        rejects(Status.CANCELLED) { previews.member(args, work) }
        onRender = { previews.clear("request") }
        assertThrows(Failure::class.java) { previews.member(args, Work()) }
        assertTrue(outputs.all { !it.channel.isOpen })
    }
}
