package io.aoagents.android

import okhttp3.Headers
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

    @Test fun acceptsOnlyBoundedPinnedReports() {
        val op = operation(args)
        assertEquals("/api/v1/sessions/r-1/preview/files/guide%20%231.html", op.url.encodedPath)
        assertEquals("source=artifact&raw=true&artifactVersion=2", op.url.encodedQuery)
        for (key in args.keys) assertThrows(Exception::class.java) { operation(args - key) }
        for (bad in listOf("projectId" to "../park", "url" to "https://example.invalid", "html" to "<script>", "path" to "../demo.html",
            "path" to "content://a/b.html", "path" to "file:///a.html", "path" to "demo.svg", "path" to "demo.pdf",
            "path" to "notes.md", "path" to "index.html?x", "path" to "a/./b.html", "version" to 0.0,
            "fingerprint" to "", "size" to -1.0, "size" to 1.5, "size" to PREVIEW_LIMIT + 1.0)) {
            assertThrows(Exception::class.java) { operation(args + bad) }
        }
        assertThrows(Exception::class.java) { operation(args + ("saved" to "true")) }
        assertThrows(Exception::class.java) { operation(args + ("verifyOnly" to true)) }
        assertThrows(Exception::class.java) {
            Operation.from(url, "previewVersion", args - setOf("projectId", "createdAt", "artifactId", "light") + ("page" to 1.0))
        }
        val report = requireNotNull(op.preview?.html)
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
        val artifact = requireNotNull(operation(args + ("saved" to true)).preview?.html)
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
        val previews = Previews(Documents(temp.root)) { _, _, _, _, _ -> error("Unexpected raster") }
        val preview = requireNotNull(operation(args + mapOf("size" to bytes.length.toDouble(),
            "fingerprint" to bytes.encodeUtf8().sha256().hex())).preview)
        for (bad in listOf(bytes.dropLast(1), bytes + "!", bytes.replace("p", "b"))) {
            scratch(temp.root).use {
                assertThrows(Failure::class.java) { previews.verify(it, preview, Buffer().writeUtf8(bad), Work(), Headers.headersOf()) }
            }
        }
        assertThrows(Exception::class.java) { previews.download(preview, Buffer().writeUtf8(bytes), Work(), Headers.headersOf()) }
        val token = "aod_" + "a".repeat(64)
        val prefix = "a".repeat(16383)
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
}
