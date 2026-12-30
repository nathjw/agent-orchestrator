package io.aoagents.android

import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okio.ByteString.Companion.encodeUtf8
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.ByteArrayOutputStream
import java.io.IOException

class DownloadTest {
    @get:Rule val temp = TemporaryFolder()
    private val bytes = "review\u0000".repeat(12000)
    private val hash = bytes.encodeUtf8().sha256().hex()
    private val fields = mapOf("kind" to "artifact", "projectId" to "", "sessionId" to "chat",
        "artifactId" to "file", "createdAt" to "2026-01-01T00:00:00Z", "path" to "files/Review.bin",
        "size" to bytes.length.toDouble(), "fingerprint" to hash, "version" to 2.0)

    private val change = mapOf("kind" to "change", "projectId" to "lab", "sessionId" to "chat",
        "createdAt" to fields["createdAt"], "path" to "src/new.txt", "originalPath" to "old.txt", "side" to "before",
        "expectedEntryFingerprint" to "e".repeat(64), "expectedFileFingerprint" to hash,
        "expectedBaseSha" to "a".repeat(40), "workspaceVersion" to "c".repeat(64))

    @Test fun revisionOperationRequiresACompleteComparisonAndNeverOpensTheProvider() {
        val url = destination("https://lab.invalid", false)
        val pr = change - "workspaceVersion" + mapOf("prNumber" to 42.0, "sourceUrl" to "https://github.com/lab/code/pull/42",
            "expectedTipSha" to "b".repeat(40))
        val op = Operation.changeRevision(url, pr, hash)
        assertTrue(op.jsonRead)
        assertEquals("lab.invalid", op.url.host)
        assertEquals("/api/v1/sessions/chat/workspace/file/revision", op.url.encodedPath)
        assertEquals("true", op.url.queryParameter("snapshot"))
        for (key in listOf("path", "sourceUrl", "expectedBaseSha", "expectedTipSha", "side", "expectedFileFingerprint"))
            assertEquals(pr[key], op.url.queryParameter(key))
        assertEquals(hash, op.url.queryParameter("expectedRevision"))
        assertThrows(Exception::class.java) { Operation.from(url, "getSessionWorkspaceFileRevision", pr) }
        for (bad in listOf(pr - "expectedTipSha", change - "expectedBaseSha", change - "workspaceVersion",
            change + ("path" to "../x"), change + ("side" to "other"), change + ("expectedFileFingerprint" to ""),
            change + ("expectedBaseSha" to "HEAD"), change + ("uri" to "file:///x"), change + ("originalPath" to "/x")))
            assertThrows(Exception::class.java) { Operation.changeRevision(url, bad) }
    }

    @Test fun changesReverifyOriginalBytesAndOwnerAfterPicker() {
        val owner = mapOf("session" to mapOf("id" to "chat", "projectId" to "lab", "createdAt" to fields["createdAt"]))
        fun MockWebServer.send(body: Map<*, *>) = response(MockResponse().setBody(json.toJson(body)))
        MockWebServer().use { server ->
            for (text in listOf("", "Café 🏔\r\n", "a".repeat(300000), "PNG\u0000")) {
                val source = ChangeDownload(server.host(), Work(), change)
                val data = text.toByteArray()
                val digest = ("${data.size}:" + text).encodeUtf8().sha256().hex()
                val binary = text.contains('\u0000')
                val row = mapOf("sessionId" to "chat", "path" to change["path"], "side" to "before", "originalPath" to "old.txt",
                    "revision" to digest, "fileFingerprint" to hash, "workspaceVersion" to change["workspaceVersion"],
                    "size" to data.size, "exists" to true, "truncated" to false, "binary" to binary,
                    "encoding" to if (binary) "base64" else "utf-8",
                    "content" to if (binary) java.util.Base64.getEncoder().encodeToString(data) else text)
                server.send(owner)
                server.send(row)
                assertEquals("old.txt", source.verify())
                server.send(row)
                server.send(owner)
                val output = ByteArrayOutputStream()
                saveOriginal(temp.root, source, {}, {}) { output }
                assertArrayEquals(data, output.toByteArray())
                if (binary) for (bad in listOf("content" to "", "content" to "AAAAAA==", "binary" to false,
                    "encoding" to "utf-8", "side" to "after", "path" to "another", "originalPath" to "new.txt",
                    "fileFingerprint" to "", "revision" to "", "truncated" to true, "exists" to false,
                    "workspaceVersion" to "d".repeat(64), "size" to 3)) {
                    server.send(row + bad)
                    assertEquals(Status.STALE, assertThrows(Failure::class.java) {
                        saveOriginal(temp.root, source, {}, {}) { error("Unverified original") }
                    }.status)
                }
            }
            server.send(mapOf("session" to mapOf("id" to "chat", "createdAt" to fields["createdAt"], "projectId" to "other")))
            assertEquals(Status.STALE, assertThrows(Failure::class.java) {
                ChangeDownload(server.host(), Work(), change).verify()
            }.status)
        }
    }

    @Test fun closedSourceAndName() {
        val url = destination("https://lab.invalid", false)
        for (suffix in listOf("html", "md", "txt", "png", "pdf", "zip", "bin")) {
            val op = Operation.download(url, fields + mapOf("path" to "a/Review #1.$suffix", "size" to 33e9))
            assertEquals("/api/v1/sessions/chat/preview/files/a/Review%20%231.$suffix", op.url.encodedPath)
            assertEquals("source=artifact&raw=true&artifactVersion=2", op.url.encodedQuery)
            assertNull(op.preview)
            assertNull(op.html)
            assertFalse(op.jsonRead)
            assertEquals(33000000000L, op.original!!.size)
        }
        for (bad in listOf("kind" to "url", "uri" to "content://provider/id", "path" to "../x", "path" to "/etc/file",
            "path" to "http://a", "artifactId" to "", "version" to 2.5, "size" to -1.0, "fingerprint" to "")) {
            assertThrows(Exception::class.java) { Operation.download(url, fields + bad) }
        }
        assertThrows(Exception::class.java) { Operation.from(url, "download", fields) }
        assertEquals("note_.txt", suggestedName("bundle/note\u202e.txt", null))
        assertEquals("Review (v2).md", suggestedName("files/Review.md", 2))
        val long = suggestedName("📷".repeat(200) + ".png", 2)
        assertTrue(long.endsWith(" (v2).png") && long.toByteArray().size <= 255)
    }

    private fun MockWebServer.response(reply: MockResponse) {
        enqueue(MockResponse().setBody("""{"hostId":"lab","apiVersion":1}"""))
        enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"BAD_PASSWORD"}"""))
        enqueue(reply)
    }

    private fun MockWebServer.history(created: String = fields["createdAt"].toString()) {
        val row = mapOf("version" to 2, "size" to bytes.length, "fileFingerprint" to hash)
        response(MockResponse().setBody(json.toJson(mapOf("path" to fields["path"],
            "versions" to listOf(row + ("version" to 3), row)))))
        val file = mapOf("registered" to true, "path" to fields["path"], "id" to "file", "sha256" to hash, "size" to bytes.length)
        response(MockResponse().setBody(json.toJson(mapOf("session" to mapOf(
            "createdAt" to created, "id" to "chat", "artifactFiles" to listOf(file))))))
    }

    private fun MockWebServer.host() = Host("device", "Lab", url("/").toString(), "lab", "aod_" + "b".repeat(64))
    private fun raw() = MockResponse().setBody(bytes).setHeader("ETag", "\"$hash\"")

    @Test fun savesExactAttachmentBytesOnlyThroughPinnedRoutes() {
        MockWebServer().use { server ->
            val name = "survey.gif"
            val id = "attachment-" + "$hash:$name:image/gif".encodeUtf8().sha256().hex() + ".gif"
            val file = mapOf("name" to name, "mimeType" to "image/gif", "bytes" to bytes.length.toDouble())
            val prompt = file + mapOf("kind" to "prompt", "sessionId" to "chat", "sequence" to 7.0,
                "token" to "a".repeat(64), "identity" to id)
            val queue = file + mapOf("kind" to "queue", "projectId" to "lab", "itemId" to "task",
                "createdAt" to fields["createdAt"], "revision" to 3.0, "attachmentId" to id)
            for (args in listOf(prompt, queue)) {
                val source = ArtifactDownload(server.host(), Work(), args)
                assertEquals(name, source.verify())
                server.response(raw().setHeader("Content-Type", "application/octet-stream"))
                val output = ByteArrayOutputStream()
                saveOriginal(temp.root, source, {}, {}) { output }
                assertArrayEquals(bytes.toByteArray(), output.toByteArray())
                repeat(2) { server.takeRequest() }
                val path = server.takeRequest().path!!
                if (args == prompt) assertTrue(path.endsWith("/chat/conversation/image?sequence=7&token=" + "a".repeat(64)))
                else assertTrue(path.endsWith("&revision=3&attachmentId=$id"))
                server.response(raw().setHeader("Content-Type", "application/octet-stream").setHeader("ETag", "\"${"0".repeat(64)}\""))
                assertEquals(Status.STALE, assertThrows(Failure::class.java) {
                    saveOriginal(temp.root, source, {}, {}) { error("Must not write stale bytes") }
                }.status)
                repeat(3) { server.takeRequest() }
                assertThrows(Exception::class.java) { ArtifactDownload(server.host(), Work(), args + ("url" to "other")) }
            }
        }
    }

    @Test fun rechecksTheExactHistoricalRowAndOwnerBeforeWriting() {
        MockWebServer().use { server ->
            val host = server.host()
            val source = ArtifactDownload(host, Work(), fields)
            server.history()
            assertEquals("Review (v2).bin", source.verify())
            server.response(raw())
            server.history("2026-02-01T00:00:00Z")
            assertEquals(Status.STALE, assertThrows(Failure::class.java) {
                saveOriginal(temp.root, source, {}, {}) { error("Changed owner") }
            }.status)
            server.response(MockResponse().setResponseCode(401).setBody("""{"code":"DEVICE_REVOKED"}"""))
            assertEquals(Status.REVOKED, assertThrows(Failure::class.java) {
                saveOriginal(temp.root, source, {}, {}) { error("Revoked") }
            }.status)
            assertFalse(host.matchesPairing(host.updated(status = Status.REVOKED)))
            assertFalse(host.matchesPairing(host.updated(address = "https://new.invalid")))
            assertFalse(host.matchesPairing(Host("other", host.label, host.address, host.identity, host.token)))
            assertTrue(host.matchesPairing(host.updated(workspace = "new view")))
            assertTrue(temp.root.list()!!.isEmpty())
        }
    }

    @Test fun warnsWhenRevokedDownloadCannotBePersisted() {
        MockWebServer().use { server ->
            val host = server.host().updated(workspace = "saved draft")
            val disk = RegistryState(listOf(host), host.handle)
            val registry = HostRegistry(object : HostStore {
                override fun read() = disk
                override fun write(state: RegistryState) = error("Storage full")
            })
            server.response(MockResponse().setResponseCode(401).setBody("""{"code":"DEVICE_REVOKED"}"""))
            val source = ArtifactDownload(host, Work(), fields)
            assertEquals(Status.REVOKED, assertThrows(Failure::class.java) {
                saveOriginal(temp.root, source, {}, {}) { error("Revoked") }
            }.status)
            assertEquals("ao-revocation-storage-failure", registry.revokeDownload(host))
            assertEquals("", registry.selected()!!.token)
            assertEquals("", registry.selected()!!.workspace)
            assertTrue(disk.hosts.single().token.isNotEmpty())
            assertEquals("saved draft", disk.hosts.single().workspace)
        }
    }

    @Test fun errorsAndCancellationNeverReportACompleteWrite() {
        MockWebServer().use { server ->
            for (fault in listOf("eof", "open", "write", "close", "cancel", "success")) {
                val work = Work()
                val source = ArtifactDownload(server.host(), work, fields)
                server.response(if (fault == "eof") raw().setChunkedBody(bytes.dropLast(1), 8192) else raw())
                if (fault != "eof") server.history()
                var closed = false
                val output = object : ByteArrayOutputStream() {
                    override fun write(b: ByteArray, off: Int, len: Int) {
                        check(len <= 32768)
                        if (fault == "write") throw IOException("Full")
                        super.write(b, off, len)
                        if (fault == "cancel") work.cancel()
                    }
                    override fun close() {
                        closed = true
                        if (fault == "close") throw IOException("Close error")
                    }
                }
                fun save() = saveOriginal(temp.root, source, work::check, {}) {
                    check(fault != "eof")
                    if (fault == "open") throw IOException("Denied")
                    output
                }
                if (fault == "success") {
                    save()
                    assertArrayEquals(bytes.toByteArray(), output.toByteArray())
                } else assertThrows(IOException::class.java) { save() }
                assertEquals(fault !in setOf("open", "eof"), closed)
                if (fault == "cancel") assertEquals(32768, output.size())
                assertTrue(temp.root.list()!!.isEmpty())
            }
        }
    }
}
