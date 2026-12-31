package io.aoagents.android

import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okio.Buffer
import okio.ByteString.Companion.encodeUtf8
import okio.ByteString.Companion.toByteString
import java.util.zip.ZipEntry
import java.util.zip.ZipOutputStream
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

    private val standalone = mapOf("id" to "chat", "createdAt" to fields["createdAt"])
    private val owner = mapOf("session" to (standalone + ("projectId" to "lab")))
    private fun MockWebServer.send(body: Map<*, *>) = response(MockResponse().setBody(json.toJson(body)))

    private fun revision(text: String, pin: Map<*, *> = change): Map<String, Any?> {
        val data = text.toByteArray()
        val binary = text.contains('\u0000')
        return mapOf("sessionId" to "chat", "path" to pin["path"], "side" to pin["side"], "originalPath" to pin["originalPath"],
            "revision" to ("${data.size}:" + text).encodeUtf8().sha256().hex(), "fileFingerprint" to hash,
            "workspaceVersion" to pin["workspaceVersion"], "size" to data.size, "exists" to true, "truncated" to false,
            "binary" to binary, "encoding" to if (binary) "base64" else "utf-8",
            "content" to if (binary) java.util.Base64.getEncoder().encodeToString(data) else text)
    }

    @Test fun decodedPairingTokenBlocksBothReadsBeforeOpeningDestination() {
        for (duringSave in listOf(false, true)) MockWebServer().use { server ->
            val host = server.host()
            val source = ChangeDownload(host, Work(), change)
            val unsafe = revision("prefix\u0000${host.token}\u0000suffix")
            server.send(owner)
            server.send(if (duringSave) revision("safe") else unsafe)
            server.send(unsafe)
            server.send(owner)
            var opened = false
            if (duringSave) source.verify()
            assertEquals(Status.IDENTITY, assertThrows(Failure::class.java) {
                if (!duringSave) source.verify()
                saveOriginal(temp.root, source, {}, {}) { opened = true; ByteArrayOutputStream() }
            }.status)
            assertFalse(opened)
        }
    }

    @Test fun standaloneWorkingFileRequiresAnUnassignedOwnerThroughoutSave() {
        val pin = change - "expectedBaseSha" + mapOf("projectId" to "", "side" to "after", "originalPath" to change["path"])
        MockWebServer().use { server ->
            val source = ChangeDownload(server.host(), Work(), pin)
            val session = mapOf("session" to standalone)
            val row = revision("scratch", pin)
            server.send(session)
            server.send(row)
            assertEquals("new.txt", source.verify())
            server.send(row)
            server.send(session)
            val output = ByteArrayOutputStream()
            saveOriginal(temp.root, source, {}, {}) { output }
            assertArrayEquals("scratch".toByteArray(), output.toByteArray())
            server.send(row)
            server.send(owner)
            assertEquals(Status.STALE, assertThrows(Failure::class.java) {
                saveOriginal(temp.root, source, {}, {}) { error("Changed project") }
            }.status)
            server.send(session)
            assertEquals(Status.STALE, assertThrows(Failure::class.java) {
                ChangeDownload(server.host(), Work(), change).verify()
            }.status)
        }
    }

    @Test fun changesReverifyOriginalBytesAndOwnerAfterPicker() {
        MockWebServer().use { server ->
            for (text in listOf("", "Café 🏔\r\n", "a".repeat(300000), "PNG\u0000")) {
                val source = ChangeDownload(server.host(), Work(), change)
                val row = revision(text)
                server.send(owner)
                server.send(row)
                assertEquals("old.txt", source.verify())
                server.send(row)
                server.send(owner)
                val output = ByteArrayOutputStream()
                saveOriginal(temp.root, source, {}, {}) { output }
                assertArrayEquals(text.toByteArray(), output.toByteArray())
                if (row["binary"] == true) for (bad in listOf("content" to "", "content" to "AAAAAA==", "binary" to false,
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

    @Test fun attachmentPinsStaySeparateFromPreviewAndRecheckOwnershipAfterTransfer() {
        val url = destination("https://lab.invalid", false)
        val key = "$hash:Brief.txt:text/plain".encodeUtf8().sha256().hex()
        val id = "attachment-$key.txt"
        val common = mapOf("bytes" to bytes.length.toDouble(), "name" to "Brief.txt", "mimeType" to "text/plain")
        val prompt = common + mapOf("kind" to "prompt", "sessionId" to "child", "token" to hash, "sequence" to 7.0, "identity" to id)
        val queue = common + mapOf("kind" to "queue", "projectId" to "lab", "itemId" to "plan", "revision" to 2.0,
            "createdAt" to "2026-01-01T00:00:00Z", "attachmentId" to id)
        assertEquals("/api/v1/sessions/child/conversation/attachment?sequence=7&token=$hash",
            Operation.download(url, prompt).url.encodedPath + "?" + Operation.download(url, prompt).url.query)
        assertEquals("createdAt=2026-01-01T00:00:00Z&revision=2&attachmentId=$id", Operation.download(url, queue).url.query)
        val review = prompt + mapOf("reviewId" to "panel", "mimeType" to "image/png")
        assertEquals("panel", Operation.download(url, review).url.queryParameter("reviewId"))
        for (fields in listOf(prompt, queue)) {
            val op = Operation.download(url, fields + ("bytes" to FILE_LIMIT.toDouble()))
            assertNull(op.preview)
            assertEquals(if (fields == queue) "true" else null, op.url.queryParameter("original"))
            assertFalse(op.jsonRead)
            for (bad in listOf("path" to "/tmp/file", "name" to "../file", "thumbnail" to true, "page" to 1.0,
                "bytes" to FILE_LIMIT + 1.0, "token" to "bad", "revision" to 0.0, "reviewId" to "../panel"))
                assertThrows(Exception::class.java) { Operation.download(url, fields + bad) }
            MockWebServer().use { server ->
                fun original() = server.response(raw().setHeader("Content-Type", "application/octet-stream"))
                val source = ArtifactDownload(server.host(), Work(), fields)
                original()
                assertEquals("Brief.txt", source.verify())
                original()
                original()
                val output = ByteArrayOutputStream()
                saveOriginal(temp.root, source, {}, {}) { output }
                assertArrayEquals(bytes.toByteArray(), output.toByteArray())
                original()
                server.response(MockResponse().setResponseCode(409).setBody("{}"))
                assertEquals(Status.STALE, assertThrows(Failure::class.java) {
                    saveOriginal(temp.root, source, {}, {}) { error("Changed revision") }
                }.status)
                original()
                assertEquals(Status.STALE, assertThrows(Failure::class.java) {
                    ArtifactDownload(server.host(), Work(), fields + ("name" to "Other.txt")).verify()
                }.status)
            }
        }
    }

    private val largeSize = 17 * 1024 * 1024
    private fun largeQueue(name: String, mime: String, digest: String): Map<String, Any> {
        val key = "$digest:$name:$mime".encodeUtf8().sha256().hex()
        return mapOf("kind" to "queue", "projectId" to "lab", "itemId" to "plan", "revision" to 2.0,
            "createdAt" to "2026-01-01T00:00:00Z", "attachmentId" to "attachment-$key.${name.substringAfterLast('.')}",
            "bytes" to largeSize.toDouble(), "name" to name, "mimeType" to mime)
    }

    private fun MockWebServer.reject(code: String) =
        response(MockResponse().setResponseCode(400).setBody("""{"code":"$code"}"""))

    @Test fun olderHostKeepsTheSameLargePdfPinThroughStagingAndRevalidation() {
        val data = Buffer().writeUtf8("%PDF-1.7\n").apply { write(ByteArray(largeSize - size.toInt())) }
        val digest = data.sha256().hex()
        val queue = largeQueue("manual.pdf", "application/pdf", digest)
        MockWebServer().use { server ->
            val source = ArtifactDownload(server.host(), Work(), queue)
            fun pdf() = server.response(MockResponse().setBody(data.clone()).setHeader("ETag", "\"$digest\"")
                .setHeader("Content-Type", "application/octet-stream"))
            server.reject("INVALID_ATTACHMENT_REVIEW")
            pdf()
            assertEquals("manual.pdf", source.verify())
            pdf()
            pdf()
            val output = ByteArrayOutputStream(largeSize)
            saveOriginal(temp.root, source, {}, {}) { output }
            assertArrayEquals(data.clone().readByteArray(), output.toByteArray())
            val reads = List(server.requestCount) { server.takeRequest().requestUrl!! }
                .filter { it.encodedPath.endsWith("/attachment") }
            val pin = "createdAt=2026-01-01T00:00:00Z&revision=2&attachmentId=${queue["attachmentId"]}"
            assertEquals(listOf("$pin&original=true", pin, pin, pin), reads.map { it.query })
            assertTrue(reads.all { it.encodedPath == "/api/v1/projects/lab/work-queue/items/plan/attachment" })

            // A matching ETag alone cannot authorize changed bytes.
            data.skip(1)
            data.writeByte(0)
            pdf()
            assertEquals(Status.STALE, assertThrows(Failure::class.java) {
                saveOriginal(temp.root, source, {}, {}) { error("Corrupt PDF") }
            }.status)
        }
    }

    @Test fun olderHostRequiresUpdateForUnsupportedLargeBinary() {
        MockWebServer().use { server ->
            val source = ArtifactDownload(server.host(), Work(), largeQueue("data.bin", "application/octet-stream", hash))
            server.reject("INVALID_ATTACHMENT_REVIEW")
            server.reject("WORK_QUEUE_ATTACHMENT_TOO_LARGE")
            assertEquals(Status.INCOMPATIBLE, assertThrows(Failure::class.java) { source.verify() }.status)
        }
    }

    @Test fun onlyTheLegacyQueryRejectionCanRemoveTheDownloadFlagOnce() {
        MockWebServer().use { server ->
            val source = ArtifactDownload(server.host(), Work(), largeQueue("manual.pdf", "application/pdf", hash))
            server.reject("OTHER_BAD_REQUEST")
            server.response(MockResponse().setResponseCode(409).setBody("""{"code":"INVALID_ATTACHMENT_REVIEW"}"""))
            server.reject("INVALID_ATTACHMENT_REVIEW")
            server.reject("INVALID_ATTACHMENT_REVIEW")
            for (status in listOf(Status.STALE, Status.STALE, Status.STALE)) {
                assertEquals(status, assertThrows(Failure::class.java) { source.verify() }.status)
            }
            val reads = List(server.requestCount) { server.takeRequest().requestUrl!! }
                .filter { it.encodedPath.endsWith("/attachment") }
            assertEquals(listOf("true", "true", "true", null), reads.map { it.queryParameter("original") })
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

    @Test fun saveArchiveAcrossPickerWithoutAnotherBodyOrStaleTokens() {
        val output = ByteArrayOutputStream()
        ZipOutputStream(output).use { zip ->
            zip.setComment("preserve me")
            for ((name, data) in listOf("North/map?.bin" to bytes.take(512), "South/map?.bin" to "other", "empty.bin" to "")) {
                zip.putNextEntry(ZipEntry(name))
                zip.write(data.toByteArray())
                zip.closeEntry()
            }
        }
        val bundle = output.toByteArray()
        val digest = bundle.toByteString().sha256().hex()
        MockWebServer().use { server ->
            val host = server.host()
            val url = destination(host.address, true)
            val pin = fields + mapOf("path" to "files/original\u202e.zip", "size" to bundle.size.toDouble(), "fingerprint" to digest)
            val op = Operation.download(url, pin)
            val spec = Preview("files/original\u202e.zip", 0, digest, bundle.size)
            val origin = ArchiveOrigin(host, op.url, spec)
            val previews = Previews(Documents(temp.root)) { _, _, _, _, _ -> error("No renderer") }
            var listing = previews.download(spec, Buffer().write(bundle), Work("reader"), okhttp3.Headers.headersOf(), origin)
            fun history() {
                val row = mapOf("version" to 2, "size" to bundle.size, "fileFingerprint" to digest)
                server.send(mapOf("path" to spec.name, "versions" to listOf(row + ("version" to 3), row)))
                val file = mapOf("registered" to true, "id" to "file", "path" to spec.name)
                server.send(mapOf("session" to (standalone + ("artifactFiles" to listOf(file)))))
            }
            for ((name, content) in listOf("original\u202e.zip" to bundle, "map?.bin" to bytes.take(512).toByteArray(), "empty.bin" to byteArrayOf())) {
                val row = (listing["entries"] as List<*>).filterIsInstance<Map<*, *>>().firstOrNull { it["name"] == name }
                val request = mapOf("kind" to "archive", "original" to pin, "archive" to listing["archive"],
                    "bytes" to content.size.toDouble(), "name" to name) +
                    (if (row != null) mapOf("entry" to row["id"]) else emptyMap())
                fun source(args: Map<*, *> = request, current: Host = host) = previews.downloadSource(args, current, Work())
                for (bad in listOf(request + ("original" to pin + ("version" to 3.0)), request + ("entry" to name),
                    request + ("original" to pin + ("sessionId" to "other")), request + ("name" to "other.bin")))
                    assertThrows(Exception::class.java) { source(bad) }
                assertThrows(Failure::class.java) { source(current = host.updated(address = "https://other.invalid")) }
                val snapshot = source().use { save ->
                    history()
                    val suggested = when (name) {
                        "map?.bin" -> "map_.bin"
                        "empty.bin" -> name
                        else -> "original_ (v2).zip"
                    }
                    assertEquals(suggested, save.verify())
                    previews.park(save)
                    previews.clear()
                    assertThrows(Failure::class.java) { source() }
                    assertNull(previews.resume(ArchiveOrigin(host, op.url, spec.copy(fingerprint = hash)), Work()))
                    val interrupted = checkNotNull(previews.resume(origin, Work("interrupted")))
                    previews.clear()
                    listing = checkNotNull(previews.resume(origin, Work("reopened")))
                    assertNotEquals(interrupted["archive"], listing["archive"])
                    assertThrows(Failure::class.java) { source() }
                    history()
                    val saved = ByteArrayOutputStream()
                    saveOriginal(temp.root, save, {}, {}) { saved }
                    assertArrayEquals(content, saved.toByteArray())
                    save.archive.snapshot
                }
                assertTrue(snapshot.file.channel.isOpen)
                if (name == "empty.bin") {
                    previews.clear("reopened")
                    assertFalse(snapshot.file.channel.isOpen)
                    assertNull(previews.resume(origin, Work()))
                }
            }
            assertTrue(temp.root.listFiles()!!.isEmpty())
            assertEquals(36, server.requestCount) // metadata and identity checks only
        }
    }

    @Test fun onlyBadMemberBytesMarkAnEntryDamaged() {
        val output = ByteArrayOutputStream()
        val data = "test".toByteArray()
        ZipOutputStream(output).use { zip ->
            for (name in listOf("bad.bin", "ok.bin")) {
                zip.putNextEntry(ZipEntry(name).apply {
                    method = ZipEntry.STORED
                    size = data.size.toLong()
                    crc = java.util.zip.CRC32().apply { update(data) }.value
                })
                zip.write(data)
                zip.closeEntry()
            }
        }
        val bundle = output.toByteArray().apply { this[30 + "bad.bin".length] = 0 }
        val digest = bundle.toByteString().sha256().hex()
        MockWebServer().use { server ->
            val host = server.host()
            val pin = fields + mapOf("path" to "files/archive.zip", "size" to bundle.size.toDouble(), "fingerprint" to digest)
            val spec = Preview("files/archive.zip", 0, digest, bundle.size)
            val origin = ArchiveOrigin(host, Operation.download(destination(host.address, true), pin).url, spec)
            val previews = Previews(Documents(temp.root)) { _, _, _, _, _ -> error("No renderer") }
            val listing = previews.download(spec, Buffer().write(bundle), Work("reader"), okhttp3.Headers.headersOf(), origin)
            fun source(name: String): ArchiveDownload {
                val row = (listing["entries"] as List<*>).filterIsInstance<Map<*, *>>().single { it["name"] == name }
                return previews.downloadSource(mapOf("kind" to "archive", "original" to pin, "archive" to listing["archive"],
                    "bytes" to data.size.toDouble(), "name" to name, "entry" to row["id"]), host, Work())
            }
            source("bad.bin").use { save ->
                val failure = assertThrows(Failure::class.java) {
                    saveOriginal(temp.root, save, {}, {}) { error("Destination opened") }
                }
                assertEquals("DAMAGED", downloadFailure(failure.status, false))
            }
            fun malformedHistory(save: DownloadSource) {
                server.response(MockResponse().setBody("{"))
                val failure = assertThrows(Failure::class.java) { save.verify() }
                assertEquals(Status.MALFORMED, failure.status)
                assertEquals("INTERRUPTED", downloadFailure(failure.status, false))
            }
            malformedHistory(ArtifactDownload(host, Work(), pin))
            source("ok.bin").use { malformedHistory(it) }
            source("ok.bin").use { save ->
                scratch(temp.root).use { out ->
                    save.stage(out) {}
                    out.seek(0)
                    assertArrayEquals(data, ByteArray(data.size).also { out.readFully(it) })
                }
            }
            previews.clear()
        }
    }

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
                fun original() = server.response(raw().setHeader("Content-Type", "application/octet-stream"))
                original()
                assertEquals(name, source.verify())
                original()
                original()
                val output = ByteArrayOutputStream()
                saveOriginal(temp.root, source, {}, {}) { output }
                assertArrayEquals(bytes.toByteArray(), output.toByteArray())
                repeat(8) { server.takeRequest() }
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
