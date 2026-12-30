package io.aoagents.android

import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.SocketPolicy
import okio.Source
import okio.Timeout
import okio.buffer
import okio.ByteString.Companion.toByteString
import java.security.MessageDigest
import okio.Buffer
import okio.ByteString.Companion.encodeUtf8
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

class HtmlArtifactTest {
    @get:Rule val temp = TemporaryFolder()
    private val url = destination("https://example.invalid", false)
    private val args = mapOf("projectId" to "park", "sessionId" to "r-1", "artifactId" to "report",
        "createdAt" to "2026-11-01T08:00:00Z", "path" to "guide #1.html", "size" to 12.0,
        "version" to 2.0, "fingerprint" to "a".repeat(64), "light" to false)
    private fun operation(fields: Map<String, Any>) = Operation.from(url, "openHtmlArtifact", fields)

    @Test fun onlyTrustedFrameCanReleaseAnOfflineReader() {
        val released = mutableListOf<String>()
        val viewer = object : HtmlViewer {
            override fun release(reader: String) { released.add(reader) }
            override fun show(document: HtmlDocument, done: (String?) -> Unit) = error("unexpected open")
            override fun close() {}
        }
        DataChannel({ error("unexpected request") }, { error("unexpected revocation") }, viewer = viewer).use { channel ->
            val reader = java.util.UUID.randomUUID().toString()
            val message = mapOf("v" to 1, "op" to "releaseHtml", "args" to mapOf("reader" to reader))
            fun send(origin: String = ORIGIN, main: Boolean = true, raw: String = json.toJson(message)) {
                channel.receive(origin, main, raw) { error("unexpected reply") }
            }
            send(origin = "https://report.invalid")
            send(main = false)
            send(raw = json.toJson(message + ("id" to "1")))
            send(raw = json.toJson(message + ("args" to mapOf("reader" to "bad"))))
            send(raw = json.toJson(message + ("op" to "openHtmlArtifact")))
            assertTrue(released.isEmpty())
            send()
            assertEquals(listOf(reader), released)
        }
    }

    @Test fun acceptsOnlyExactPinnedReports() {
        val op = operation(args)
        assertEquals("/api/v1/sessions/r-1/preview/files/guide%20%231.html", op.url.encodedPath)
        assertEquals("source=artifact&raw=true&artifactVersion=2", op.url.encodedQuery)
        for (key in args.keys) assertThrows(Exception::class.java) { operation(args - key) }
        for (bad in listOf("projectId" to "../park", "url" to "https://example.invalid", "html" to "<script>", "path" to "../demo.html",
            "path" to "content://a/b.html", "path" to "file:///a.html", "path" to "demo.svg", "path" to "demo.pdf",
            "path" to "notes.md", "path" to "index.html?x", "path" to "a/./b.html", "version" to 0.0,
            "fingerprint" to "", "size" to -1.0, "size" to 1.5, "size" to 9007199254740992.0)) {
            assertThrows(Exception::class.java) { operation(args + bad) }
        }
        assertThrows(Exception::class.java) { operation(args + ("saved" to "true")) }
        assertThrows(Exception::class.java) { operation(args + ("verifyOnly" to true)) }
        assertThrows(Exception::class.java) {
            Operation.from(url, "previewVersion", args - setOf("projectId", "createdAt", "artifactId", "light") + ("page" to 1.0))
        }
        assertNull(op.preview)
        assertFalse(op.jsonRead)
        for (size in listOf(PREVIEW_LIMIT + 1L, 52428800L, Int.MAX_VALUE + 1L)) {
            assertEquals(size, requireNotNull(operation(args + ("size" to size.toDouble())).html).size)
        }
        val resume = args + mapOf("saved" to true, "reader" to "a".repeat(36))
        assertEquals(op.url, operation(resume).url)
        assertThrows(Exception::class.java) { operation(resume - "saved") }
        assertThrows(Exception::class.java) { operation(resume + ("verifyOnly" to true)) }
        assertThrows(Exception::class.java) { operation(resume + ("reader" to "bad")) }
        val report = requireNotNull(op.html)
        val saved = mapOf("fileFingerprint" to report.fingerprint, "size" to 12.0, "version" to 2.0)
        assertThrows(Failure::class.java) {
            report.checkVersion(mapOf("path" to report.path, "versions" to listOf(saved + ("version" to 3.0), saved)))
        }
    }

    @Test fun textOperationsRejectHtmlRegardlessOfCase() {
        for (path in listOf("report.HtM", "reports/report.hTmL")) {
            val ref = mapOf("sessionId" to "r-1", "path" to path, "version" to 2.0)
            assertThrows(Exception::class.java) {
                Operation.from(url, "previewVersion", ref + mapOf("page" to 1.0, "size" to 12.0,
                    "fingerprint" to "a".repeat(64)))
            }
            assertThrows(Exception::class.java) { Operation.from(url, "getSessionArtifactVersion", ref) }
        }
    }

    @Test fun savedRequiresOneExactVersionAndRegisteredOwner() {
        val artifact = requireNotNull(operation(args + ("saved" to true)).html)
        val row = mapOf("version" to 2.0, "size" to 12.0, "fileFingerprint" to artifact.fingerprint)
        fun check(vararg rows: Map<String, Any>) = artifact.checkVersion(mapOf("path" to artifact.path, "versions" to rows.toList()))
        assertFalse(check(row + ("version" to 3.0), row))
        assertThrows(Failure::class.java) { check(row, row) }
        assertThrows(Failure::class.java) { check(row + ("version" to 3.0)) }
        assertThrows(Failure::class.java) { check(row + ("size" to 8.0)) }
        assertThrows(Failure::class.java) { check(row + ("fileFingerprint" to "b".repeat(64))) }
        val file = mapOf("id" to artifact.id, "path" to artifact.path, "registered" to true)
        fun owner(item: Map<String, Any>) = artifact.checkOwner(mapOf("session" to mapOf("id" to artifact.session,
            "projectId" to artifact.project, "createdAt" to artifact.createdAt, "artifactFiles" to listOf(item))))
        assertFalse(owner(file))
        assertThrows(Failure::class.java) { owner(file + ("registered" to false)) }
        assertThrows(Failure::class.java) { owner(file + ("id" to "different")) }
    }

    @Test fun completeDigestAndStrictDecodeBeforeHandOff() {
        val bytes = "<p>Field report</p>"
        val fingerprint = bytes.encodeUtf8().sha256().hex()
        for (bad in listOf(bytes.dropLast(1), bytes + "!", bytes.replace("p", "b"))) {
            scratch(temp.root).use {
                assertThrows(Failure::class.java) { verifyDownload(it, Buffer().writeUtf8(bad), Work(), bytes.length.toLong(), fingerprint) }
            }
        }
        val token = "aod_" + "a".repeat(64)
        val prefix = "a".repeat(16383 + token.length)
        validateHtml((prefix + "🗺").byteInputStream(), Work(), token)
        for (bad in listOf(byteArrayOf(-16, -97), byteArrayOf(0), " ".toByteArray(), (prefix + token).toByteArray())) {
            assertEquals(Status.DENIED, assertThrows(Failure::class.java) {
                validateHtml(bad.inputStream(), Work(), token)
            }.status)
        }
        assertEquals(Status.CANCELLED, assertThrows(Failure::class.java) {
            validateHtml(bytes.byteInputStream(), Work().apply { cancel() }, token)
        }.status)
        assertTrue(temp.root.list()!!.isEmpty())
    }

    @Test fun boundedTransferAndCancellation() {
        val block = "<p>Survey</p>\n".repeat(512).encodeToByteArray()
        val blocks = 7300
        val size = blocks.toLong() * block.size
        val digest = MessageDigest.getInstance("SHA-256")
        repeat(blocks) { digest.update(block) }
        val hash = digest.digest().toByteString().hex()
        for (cancel in listOf(false, true)) {
            val work = Work()
            var written = 0
            val source = object : Source {
                override fun timeout() = Timeout.NONE
                override fun close() = Unit
                override fun read(sink: Buffer, byteCount: Long): Long {
                    check(byteCount in block.size.toLong()..32768)
                    check(sink.size == 0L)
                    if (written == blocks) return -1
                    sink.write(block)
                    if (++written == 32 && cancel) work.cancel()
                    return block.size.toLong()
                }
            }.buffer()
            val file = scratch(temp.root)
            file.use {
                assertTrue(temp.root.list()!!.isEmpty())
                if (cancel) {
                    assertEquals(Status.CANCELLED, assertThrows(Failure::class.java) {
                        verifyDownload(it, source, work, size, hash)
                    }.status)
                    assertEquals(32, written)
                } else {
                    verifyDownload(it, source, work, size, hash)
                    assertEquals(size, it.length())
                }
            }
            assertThrows(java.io.IOException::class.java) { file.read() }
        }
    }

    @Test fun storageErrorsDoNotInvalidatePairing() {
        val missing = temp.root.resolve("missing/dir")
        assertEquals(Status.FILE_STORAGE, assertThrows(Failure::class.java) {
            fileAccess { scratch(missing) }
        }.status)
        val file = scratch(temp.root)
        file.close()
        assertEquals(Status.FILE_STORAGE, assertThrows(Failure::class.java) {
            verifyDownload(file, Buffer().writeUtf8("x"), Work(), 1, "a".repeat(64))
        }.status)
    }

    @Test fun requiresStrongTagAndCompleteResponse() {
        val body = "<b>Hello</b>"
        val hash = body.encodeUtf8().sha256().hex()
        MockWebServer().use { server ->
            val origin = server.url("/")
            val host = Host("phone", "Lab", origin.toString(), "lab", "aod_" + "1".repeat(64))
            val op = Operation.from(origin, "openHtmlArtifact", args + ("fingerprint" to hash))
            fun download(reply: MockResponse) {
                server.enqueue(MockResponse().setBody("""{"hostId":"lab","apiVersion":1}"""))
                server.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"BAD_PASSWORD"}"""))
                server.enqueue(reply)
                scratch(temp.root).use { file ->
                    Daemon(origin, Work()).use { it.execute(host, op, original = file) {} }
                    assertEquals(body.length.toLong(), file.length())
                }
            }
            fun response() = MockResponse().setBody(body).setHeader("ETag", "\"$hash\"")
            download(response().setChunkedBody(body, 3))
            assertThrows(java.io.IOException::class.java) {
                download(response().setSocketPolicy(SocketPolicy.DISCONNECT_DURING_RESPONSE_BODY))
            }
            for (bad in listOf(response().setResponseCode(206), response().setHeader("ETag", "W/\"$hash\""),
                response().setHeader("Content-Range", "bytes 0-11/12"), response().setBody(body.dropLast(1)),
                response().setChunkedBody(body + "!", 2), response().setBody(body.replace("Hello", "Other")))) {
                assertEquals(Status.STALE, assertThrows(Failure::class.java) { download(bad) }.status)
            }
        }
    }
}
