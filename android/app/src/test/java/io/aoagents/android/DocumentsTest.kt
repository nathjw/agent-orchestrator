package io.aoagents.android

import okhttp3.Headers
import okio.Buffer
import okio.ByteString.Companion.decodeHex
import okio.ByteString.Companion.encodeUtf8
import okio.ByteString.Companion.toByteString
import okio.buffer
import okio.source
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.InputStream
import java.io.RandomAccessFile
import java.util.Base64

class DocumentsTest {
    @get:Rule val temp = TemporaryFolder()
    private val scope = FileScope("a", "lab", "task", "task/1", "reply", "1", "chat")
    private val url = destination("https://example.invalid", false)
    private fun stream(length: Int, value: Byte = 0) = object : InputStream() {
        var remaining = length
        override fun read(): Int = error("expected bounded chunks")
        override fun read(b: ByteArray, off: Int, len: Int): Int {
            assertTrue(len in 1..32768)
            if (remaining == 0) return -1
            val n = minOf(len, remaining)
            b.fill(value, off, off + n)
            remaining -= n
            return n
        }
    }

    private fun frameOnly(name: String, bytes: ByteArray): Boolean {
        val previews = Previews(Documents(temp.root)) { _, output, _, _, _ -> output.write(1); RasterResult(1, 8, 8) }
        try {
            return RandomAccessFile(temp.newFile(), "rw").use { file ->
                file.write(bytes)
                previews.render(file, name, 0, Work()).getValue("frameOnly") as Boolean
            }
        } finally { previews.clear() }
    }

    @Test fun gifFramesDoNotRequireALoopExtension() {
        val header = "47494638396101000100800000000000ffffff"
        val black = "2c0000000001000100000202440100"
        val white = "2c00000000010001000002024c0100"
        fun gif(blocks: String) = frameOnly("dots.gif", (header + blocks + "3b").decodeHex().toByteArray())
        assertFalse(gif(black))
        assertFalse(gif("21fe032c3b2100" + black)) // A comment containing block markers
        assertTrue(gif(black + white))
        assertTrue(gif(black.dropLast(4)))
    }

    @Test fun webpUsesTheExtendedHeaderAnimationFlagWhenAvailable() {
        fun webp(chunk: String) = frameOnly("map.webp", "RIFF0000WEBP$chunk".toByteArray())
        assertFalse(webp("VP8L"))
        assertTrue(webp("VP8X"))
        assertTrue(webp("VP8X0000\u0002"))
        assertFalse(webp("VP8X0000\u0000"))
    }

    @Test fun pngRequiresImageDataBeforeRulingOutAnimation() {
        val prefix = "89504e470d0a1a0a".decodeHex().toByteArray()
        fun png(chunk: String) = frameOnly("map.png", Buffer().write(prefix).writeInt(96 * 1024)
            .writeUtf8(chunk).write(ByteArray(96 * 1024)).readByteArray())
        assertTrue(png("tEXt"))
        assertTrue(png("acTL"))
        assertFalse(png("IDAT"))
    }

    @Test fun oversizedTextStopsBeforeAllocatingStorage() {
        val size = FILE_LIMIT + 1
        val text = stream(size, 'x'.code.toByte())
        val spec = Preview("notes.md", 0, "a".repeat(64), size)
        val reader = Previews(Documents(temp.root)) { _, _, _, _, _ -> error("unexpected render") }
        text.source().buffer().use { source ->
            val failure = assertThrows(Failure::class.java) {
                reader.download(spec, source, Work(), Headers.headersOf())
            }
            assertEquals(size, text.remaining)
            assertEquals(Status.LIMIT, failure.status)
            assertEquals('x'.code.toByte(), source.readByte())
        }
        assertTrue(temp.root.listFiles()!!.isEmpty())
    }

    @Test fun textWindowsAreSequentialExactAndScoped() {
        val reader = Previews(Documents(temp.root)) { _, _, _, _, _ -> error("unexpected render") }
        val prefix = "a".repeat(TEXT_LIMIT - 1)
        fun open(text: String, id: String = "file", name: String = "field.md"): Map<String, Any> {
            val bytes = text.encodeUtf8()
            val spec = Preview(name, 0, bytes.sha256().hex(), bytes.size)
            return reader.download(spec, Buffer().write(bytes), Work(id), Headers.headersOf())
        }
        fun args(body: Map<String, Any>) = mapOf("textSource" to body["textSource"], "offset" to (body["next"] as Int).toDouble())
        fun rejects(status: Status, block: () -> Unit) {
            assertEquals(status, assertThrows(Failure::class.java, block).status)
        }
        try {
            for (text in listOf(prefix, prefix + "x", prefix + "xx", prefix + "🌉河", prefix + "\r\nEnd",
                prefix + "é" + "x".repeat(PREVIEW_LIMIT) + "Final marker")) {
                var frame = open(text)
                val size = text.toByteArray().size
                assertEquals(size > TEXT_LIMIT, frame["truncated"])
                assertEquals(size, frame["size"])
                val all = StringBuilder()
                var offset = 0
                while (true) {
                    val value = frame["text"] as String
                    assertEquals(offset, frame["offset"])
                    assertTrue(value.toByteArray().size in 1..TEXT_LIMIT)
                    assertFalse(value.endsWith("\r"))
                    all.append(value)
                    offset += value.toByteArray().size
                    assertEquals(offset, frame["next"])
                    if (frame["truncated"] == false) break
                    frame = reader.text(args(frame), Work("more"))
                }
                assertEquals(size, offset)
                assertTrue(text.contentEquals(all))
                reader.clear("file")
            }
            val args = args(open(prefix + "🌉Last"))
            for (bad in listOf(0.0, -1.0, 0.5, TEXT_LIMIT.toDouble(), 999999.0))
                rejects(Status.DENIED) { reader.text(args + ("offset" to bad), Work()) }
            rejects(Status.DENIED) { reader.text(args + ("path" to "x"), Work()) }
            rejects(Status.CANCELLED) { reader.text(args, Work().apply { cancel() }) }
            repeat(2) { assertEquals("🌉Last", reader.text(args, Work())["text"]) }
            reader.clear("file")
            open(prefix + "🌉Other", "new")
            rejects(Status.STALE) { reader.text(args, Work()) }
            val bad = args(open(prefix + "a\u0000"))
            rejects(Status.DENIED) { reader.text(bad, Work()) }
            rejects(Status.DENIED) { open("<!-- report -->\n<!DOCTYPE html>") }
            rejects(Status.DENIED) { open("report", name = "survey.HTML") }
        } finally { reader.clear() }
    }

    @Test fun separatesVerifiedOpaqueFilesAndMemoryPressureFromInvalidInput() {
        val reader = Previews(Documents(temp.root)) { _, _, _, _, _ -> RasterResult(-1) }
        fun failure(name: String, data: String, tag: String = data.encodeUtf8().sha256().hex()) = assertThrows(Failure::class.java) {
            reader.download(Preview(name, 0, tag, data.length), Buffer().writeUtf8(data), Work(), Headers.headersOf())
        }.status
        assertEquals(Status.PREVIEW_UNAVAILABLE, failure("survey.bin", "ab\u0000cd"))
        assertEquals(Status.PREVIEW_UNAVAILABLE, failure("survey.pdf", "%PDF-1.7"))
        assertEquals(Status.STALE, failure("survey.bin", "ab\u0000cd", "0".repeat(64)))
        assertEquals(Status.DENIED, failure("survey.pdf", "ab\u0000cd"))
        assertEquals(Status.MALFORMED, failure("survey.zip", "ab\u0000cd"))
        assertTrue(temp.root.list()!!.isEmpty())
    }

    @Test fun largeMediaStillVerifiesTheEntireBodyBeforeRendering() {
        val pdf = ByteArray(PREVIEW_LIMIT + 1)
        "%PDF-1.7".toByteArray().copyInto(pdf)
        val spec = Preview("survey.pdf", 0, pdf.toByteString().sha256().hex(), pdf.size)
        var renders = 0
        val reader = Previews(Documents(temp.root)) { input, output, _, isPdf, _ ->
            renders++
            assertTrue(isPdf)
            assertEquals('%'.code, input.read())
            output.write(1)
            RasterResult(1)
        }
        fun download() = reader.download(spec, Buffer().write(pdf), Work(), Headers.headersOf())
        try {
            pdf[pdf.lastIndex] = 1
            assertEquals(Status.STALE, assertThrows(Failure::class.java) { download() }.status)
            assertEquals(0, renders)
            pdf[pdf.lastIndex] = 0
            assertEquals("pdf", download()["kind"])
            assertEquals(1, renders)
        } finally { reader.clear() }
    }

    @Test fun verifyQueueIdentityAndEntireBodyBeforePreview() {
        val previews = Previews(Documents(temp.root)) { _, output, page, pdf, _ ->
            output.write(1)
            RasterResult(if (pdf) { assertEquals(1, page); 2 } else { assertEquals(0, page); 1 }, 8, 8)
        }
        val text = "x".repeat(96 * 1024)
        fun read(expected: String, actual: String = expected, name: String = "notes.md", mime: String = "text/markdown",
            tag: String = expected.encodeUtf8().sha256().hex(), length: Int = expected.length,
            work: Work = Work(), page: Int = 0, etag: String = "\"$tag\""): Map<String, Any> {
            val key = "${expected.encodeUtf8().sha256().hex()}:$name:$mime".encodeUtf8().sha256().hex()
            val file = QueueFile("attachment-$key.bin", mime.uppercase())
            val spec = Preview(name.ifEmpty { file.id }, page, null, expected.length, file)
            val headers = Headers.headersOf("Content-Length", length.toString(), "ETag", etag,
                "Content-Type", "application/octet-stream")
            return previews.download(spec, Buffer().writeUtf8(actual), work, headers)
        }
        assertEquals(text, read(text + "a")["text"])
        assertEquals(true, read(text + "a")["truncated"])
        assertEquals(false, read(text)["truncated"])
        assertEquals("unnamed", read("unnamed", name = "", mime = "")["text"])
        assertThrows(Failure::class.java) { read(text + "a", text + "b") }
        assertThrows(Failure::class.java) { read("abc", "ab") }
        assertThrows(Failure::class.java) { read("abc", "abcd") }
        assertThrows(Failure::class.java) { read("abc", length = 2) }
        assertThrows(Failure::class.java) { read("abc", etag = "W/\"${"a".repeat(64)}\"") }
        assertThrows(Failure::class.java) { read("abc", "xyz", tag = "xyz".encodeUtf8().sha256().hex()) }
        assertThrows(Failure::class.java) { read("abc", work = Work().apply { cancel() }) }
        assertThrows(Failure::class.java) { read("<svg/>", name = "a.svg", mime = "image/svg+xml") }
        assertEquals("image", read("GIF89a", name = "a.gif", mime = "image/gif")["kind"])
        assertEquals("pdf", read("%PDF-1.7", name = "a.pdf", mime = "application/pdf", page = 1)["kind"])
        previews.clear()
        assertTrue(temp.root.listFiles()!!.isEmpty())
    }

    @Test fun queueJpgAliasPreservesSavedMimeAndChecksContent() {
        val previews = Previews(Documents(temp.root)) { _, output, _, _, _ -> output.write(1); RasterResult(1, 8, 8) }
        fun download(bytes: ByteArray, declared: String = "image/jpg"): Map<String, Any> {
            val digest = bytes.toByteString().sha256().hex()
            val key = "$digest:photo.jpg:image/jpg".encodeUtf8().sha256().hex()
            val file = QueueFile("attachment-$key.jpg", declared)
            val headers = Headers.headersOf("Content-Length", bytes.size.toString(), "ETag", "\"$digest\"",
                "Content-Type", "application/octet-stream")
            return previews.download(Preview("photo.jpg", 0, null, bytes.size, file), Buffer().write(bytes), Work(), headers)
        }
        val jpeg = byteArrayOf(-1, -40, -1, -32)
        try {
            assertEquals("image", download(jpeg)["kind"])
            assertEquals(Status.STALE, assertThrows(Failure::class.java) { download(jpeg, "image/jpeg") }.status)
            assertEquals(Status.DENIED, assertThrows(Failure::class.java) { download("GIF89a".toByteArray()) }.status)
        } finally { previews.clear() }
    }

    @Test fun exactLimitsAndCancellationReleaseUnnamedFiles() {
        val files = Documents(temp.root)
        val cancelled = Work().also { it.cancel() }
        assertThrows(Failure::class.java) { files.import(scope, "empty", null, stream(0), Work()) }
        assertThrows(Failure::class.java) { files.import(scope, "cancel", null, stream(50), cancelled) }
        assertThrows(Failure::class.java) { files.import(scope, "large", null, stream(FILE_LIMIT + 1), Work()) }
        val first = files.import(scope, "large", null, stream(FILE_LIMIT), Work())
        val second = files.import(scope, "large", null, stream(FILE_LIMIT), Work())
        assertNotEquals(first.id, second.id)
        assertThrows(Failure::class.java) { files.import(scope, "extra", null, stream(1), Work()) }
        assertEquals(0, temp.root.list()!!.size)
        files.close()
        assertFalse(first.file.channel.isOpen || second.file.channel.isOpen)
    }

    @Test fun reviewerImageGrantsStayWithTheOriginalOwnerAndRound() {
        Documents(temp.root).use { files ->
            val address = mapOf("project" to "lab", "owner" to "panel-b", "kind" to "review",
                "instance" to "round-1", "draft" to "reply", "version" to "thread")
            val review = FileScope.parse("a", address)
            val png = Base64.getDecoder().decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
            val image = files.import(review, "map.png", "image/png", png.inputStream(), Work())
            val note = files.import(review, "map.txt", "text/plain", "note".byteInputStream(), Work())
            fun send(id: String, target: Map<String, String> = address, host: String = "a") =
                Operation.from(url, "sendReviewerConversationMessage", mapOf("reviewId" to "panel-b",
                    "expectedRunId" to "run-b", "expectedConversationId" to "panel-thread", "expectedActiveBranchId" to "panel-thread:root",
                    "clientMessageId" to "once", "text" to "", "images" to mapOf("scope" to target, "ids" to listOf(id))),
                    host, files)
            val op = send(image.id)
            assertTrue(op.reviewerImages)
            assertEquals("panel-thread:root", op.url.queryParameter("expectedActiveBranchId"))
            val sink = Buffer()
            op.upload!!.writeTo(sink)
            assertTrue(sink.readUtf8().contains("\"mimeType\":\"image/png\""))
            assertThrows(Exception::class.java) { send(note.id) }
            assertThrows(Exception::class.java) { send(image.id, host = "b") }
            for (other in listOf("instance" to "round-2", "kind" to "chat", "owner" to "panel-a")) {
                assertThrows(Exception::class.java) { send(image.id, address + other) }
            }
        }
    }

    @Test fun configurationHandoffPreservesDraftScopes() {
        Documents(temp.root).use { files ->
            val reply = files.import(scope, "plan.txt", "text/plain", "reply".byteInputStream(), Work())
            val launch = files.import(scope.copy(kind = "launch"), "plan.txt", "text/plain", "file".byteInputStream(), Work())
            val queue = files.import(scope.copy(kind = "queue"), "notes.txt", "text/plain", "q".byteInputStream(), Work())
            assertTrue(files.get(scope.copy(kind = "queue"), queue.id).file.channel.isOpen)
            assertThrows(Failure::class.java) { files.get(scope, queue.id) }
            assertTrue(files.get(scope, reply.id).file.channel.isOpen)
            assertTrue(files.get(scope.copy(kind = "launch"), launch.id).file.channel.isOpen)
            assertThrows(Failure::class.java) { files.get(scope, launch.id) }
            assertThrows(Failure::class.java) { files.get(scope.copy(version = "other"), reply.id) }
            files.retain(null)
            assertFalse(reply.file.channel.isOpen)
        }
    }

    @Test fun repeatedNamesAreNotHandlesAndCannotSurviveProcessDeathOrRebinding() {
        val files = Documents(temp.root)
        val first = files.import(scope, "../folder/a.txt", "text/plain", "first".byteInputStream(), Work())
        val next = files.import(scope, "a.txt", "text/plain", "next".byteInputStream(), Work())
        assertEquals(first.name, next.name)
        for (other in listOf(scope.copy(host = "b"), scope.copy(project = "x"), scope.copy(instance = "new"),
            scope.copy(version = "2"), scope.copy(owner = "other"), scope.copy(draft = "new"))) {
            assertThrows(Failure::class.java) { files.get(other, first.id) }
        }
        files.remove(scope, first.id)
        assertThrows(Failure::class.java) { files.get(scope, first.id) }
        assertEquals(next, files.get(scope, next.id))
        files.retain("b")
        assertFalse(next.file.channel.isOpen)
        assertThrows(Failure::class.java) { Documents(temp.root).get(scope, next.id) }
        assertEquals("safe_.md", safeName("C:\\private\\safe\u202e.md"))
    }

    @Test fun boundedTextAndContentDetectionRejectSpoofedTypesAndHugeImages() {
        for ((name, type, body) in listOf(Triple("note.txt", "image/jpeg", "not JPEG"),
            Triple("x.png", "text/plain", "not PNG"), Triple("renamed.txt", "text/plain", "<SVG onload='x'>"),
            Triple("invoice.pdf", "application/pdf", "<html>"), Triple("x.svg", "", "xml"))) {
            assertThrows(Failure::class.java) { checkedMime(name, type, body.toByteArray()) }
        }
        assertEquals("application/pdf", checkedMime("file.pdf", null, "%PDF-1.4".toByteArray()))
        assertThrows(IllegalArgumentException::class.java) { dimensions(10001, 10000) }
        assertThrows(IllegalArgumentException::class.java) { dimensions(Int.MAX_VALUE, Int.MAX_VALUE) }
        assertEquals(800 to 1600, dimensions(2000, 4000))
        assertThrows(Failure::class.java) { textPreview(byteArrayOf(0), false) }
        assertThrows(Failure::class.java) { textPreview(byteArrayOf(-1), false) }
        val prefix = textPreview(byteArrayOf(65, -30), true)
        assertEquals(true, prefix["truncated"])
        assertEquals("A", prefix["text"])
    }

    @Test fun streamedBodiesHaveEndpointSpecificFieldsAndExactBytes() {
        Documents(temp.root).use { files ->
            val bytes = "a".repeat(65537).toByteArray()
            val note = files.import(scope, "a.txt", "text/plain", bytes.inputStream(), Work())
            fun body(queue: Boolean): Map<*, *> {
                val sink = Buffer()
                Upload(mapOf("prompt" to "Brief"), listOf(note), if (queue) listOf("old") else emptyList(), queue).writeTo(sink)
                return json.fromJson(sink.readUtf8()) as Map<*, *>
            }
            for (queue in listOf(false, true)) {
                val list = body(queue)["attachments"] as List<*>
                val file = list.last() as Map<*, *>
                assertArrayEquals(bytes, Base64.getDecoder().decode(file["data"] as String))
                if (queue) {
                    assertEquals(mapOf("path" to "old"), list.first())
                    assertEquals("a.txt", file["name"])
                } else assertEquals(setOf("mimeType", "data"), file.keys)
            }
        }
    }

    @Test fun rendererCannotChangeSelectedUpload() {
        Documents(temp.root).use { files ->
            val bytes = "%PDF-1.4 original".toByteArray()
            val doc = files.import(scope, "a.pdf", "application/pdf", bytes.inputStream(), Work())
            lateinit var descriptor: java.io.RandomAccessFile
            val previews = Previews(files) { input, output, _, _, _ ->
                descriptor = input
                input.seek(0)
                assertThrows(java.io.IOException::class.java) { input.write("%PDF-1.4 modified".toByteArray()) }
                output.write(1)
                RasterResult(1)
            }
            previews.render(doc.file, doc.name, 0, Work())
            previews.clear()
            val sink = Buffer()
            Upload(emptyMap<String, String>(), listOf(doc), emptyList(), false).writeTo(sink)
            val body = json.fromJson(sink.readUtf8()) as Map<*, *>
            val upload = (body["attachments"] as List<*>).single() as Map<*, *>
            assertArrayEquals(bytes, Base64.getDecoder().decode(upload["data"] as String))
            assertFalse(descriptor.channel.isOpen)
            assertEquals(0, temp.root.list()!!.size)
        }
    }

    @Test fun previewEncodesOnceAndAlwaysPinsVersion() {
        val args = mapOf("sessionId" to "archived", "path" to "maps/a #100%.png", "version" to 3.0,
            "fingerprint" to "a".repeat(64), "size" to 11.0, "page" to 1.0)
        val op = Operation.from(url, "previewVersion", args)
        assertEquals("/api/v1/sessions/archived/preview/files/maps/a%20%23100%25.png", op.url.encodedPath)
        assertEquals("3", op.url.queryParameter("artifactVersion"))
        assertEquals("artifact", op.url.queryParameter("source"))
        for (bad in listOf(args - "version", args + ("path" to "a/../b"), args + ("size" to 1e9),
            args + ("url" to "file:///x"), args + ("fingerprint" to ""))) {
            assertThrows(Exception::class.java) { Operation.from(url, "previewVersion", bad) }
        }
        assertEquals("maps/a #100%.png", Operation.from(url, "listSessionArtifactVersions",
            args.filterKeys { it in setOf("path", "sessionId") }).url.queryParameter("path"))
    }

    @Test fun restrictedRoutesSendNoPolicyOrRawPaths() {
        fun read(name: String, suffix: String) {
            val fields = mapOf("sessionId" to "task")
            assertEquals("/api/v1/sessions/task/$suffix", Operation.from(url, name, fields).url.encodedPath)
            assertThrows(Exception::class.java) { Operation.from(url, name, fields + ("path" to "x")) }
        }
        read("getWorkflowRun", "workflow/run")
        read("getTaskWorkflow", "workflow")
        read("getSessionConversation", "conversation")
        val send = mapOf("sessionId" to "task", "text" to "sample", "clientMessageId" to "request")
        assertEquals("/api/v1/sessions/task/conversation/messages", Operation.from(url, "sendSessionConversationMessage", send).url.encodedPath)
        assertThrows(Exception::class.java) { Operation.from(url, "sendSessionConversationMessage", send + ("url" to "x")) }
        val boundary = "é".repeat(51200)
        Operation.from(url, "sendSessionConversationMessage", send + ("text" to boundary))
        assertThrows(Exception::class.java) {
            Operation.from(url, "sendSessionConversationMessage", send + ("text" to boundary + "a"))
        }
        val scope = mapOf("kind" to "queue", "project" to "lab", "owner" to "lab",
            "instance" to "lab", "draft" to "brief", "version" to "1")
        val brief = mapOf("prompt" to "Check", "laneId" to "one", "title" to "Files",
            "category" to "bug", "draft" to true, "dependencyIds" to listOf("other"), "parallelisable" to false,
            "settings" to mapOf("mode" to "chat", "autoReview" to false, "reviewer" to mapOf("harness" to ""),
                "taskAgents" to emptyList<String>(), "lead" to mapOf("agent" to "codex", "agentConfig" to mapOf("model" to "test", "permissions" to "auto"))))
        val create = mapOf("scope" to scope, "ids" to emptyList<String>(), "retained" to emptyList<String>(),
            "body" to brief + ("clientRequestId" to "abc"))
        val edit = create + ("scope" to scope + ("owner" to "item")) + ("body" to brief + ("revision" to 1.0))
        val launch = create + ("scope" to scope + ("kind" to "launch")) +
            ("body" to mapOf("prompt" to "Check", "taskType" to "planning", "clientRequestId" to "abc",
                "useMemories" to false, "expectedLaunchKey" to "a".repeat(64), "harness" to "codex"))
        for ((name, input) in listOf("createFileDraft" to create, "editWorkQueueItem" to edit, "spawnSession" to launch)) {
            val op = Operation.from(url, name, input)
            assertNotNull(op.upload)
            assertEquals(name == "editWorkQueueItem", op.edit)
            assertThrows(Exception::class.java) { Operation.from(url, name, input + ("autoMerge" to true)) }
            assertThrows(Exception::class.java) { Operation.from(url, name, input + ("retained" to listOf("/file"))) }
        }
    }
}
