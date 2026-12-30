package io.aoagents.android

import okhttp3.HttpUrl
import java.io.Closeable
import java.io.File
import java.io.InputStream
import java.io.RandomAccessFile
import java.nio.charset.CharacterCodingException

internal class HtmlArtifact(
    pin: ArtifactPin, val light: Boolean, val verifyOnly: Boolean,
) : ArtifactPin(pin.project, pin.session, pin.createdAt, pin.id, pin.path, pin.version, pin.size, pin.fingerprint, pin.saved)

internal fun validateHtml(stream: InputStream, work: Work, token: String) {
    val reader = java.io.InputStreamReader(stream, Charsets.UTF_8.newDecoder())
    // Retain just enough overlap to catch a credential split across reads.
    val buffer = CharArray(16384 + token.length)
    var overlap = 0
    var empty = true
    try {
        while (true) {
            work.check()
            val count = reader.read(buffer, overlap, buffer.size - overlap)
            if (count < 0) break
            val end = overlap + count
            val chunk = String(buffer, 0, end)
            if ('\u0000' in chunk || token in chunk) fail(Status.DENIED)
            if (empty && chunk.any { !it.isWhitespace() && it != '\ufeff' }) empty = false
            overlap = minOf(end, token.length)
            buffer.copyInto(buffer, 0, end - overlap, end)
        }
    } catch (_: CharacterCodingException) {
        fail(Status.DENIED)
    }
    if (empty) fail(Status.DENIED)
}

// A single unlinked descriptor changes owners only after the entire pinned
// response, UTF-8 and current registration have been checked.
internal class HtmlDocument private constructor(val artifact: HtmlArtifact, val host: Host, private val file: RandomAccessFile) : Closeable {
    val reader = java.util.UUID.randomUUID().toString()
    var current = false
        private set
    val stream = object : InputStream() {
        override fun read() = file.read()
        override fun read(bytes: ByteArray, offset: Int, length: Int) = file.read(bytes, offset, length)
        override fun close() = file.close()
    }
    override fun close() = file.close()

    companion object {
        fun load(dir: File, url: HttpUrl, host: Host, work: Work, operation: Operation,
            retained: HtmlDocument?, progress: (Map<String, Any>) -> Unit,
            ready: (HtmlDocument) -> Unit): Map<String, Any> {
            val artifact = requireNotNull(operation.html)
            val session = mapOf("sessionId" to artifact.session)
            fun read(name: String, args: Map<String, String>, check: (Map<*, *>) -> Unit): Map<String, Any>? {
                work.check()
                val result = Daemon(url, work).use { it.execute(host, Operation.from(url, name, args)) {} }
                if (result["status"] != 200) return result
                check(result["body"] as Map<*, *>)
                return null
            }
            fun authorize(page: HtmlDocument): Map<String, Any>? {
                var latest = false
                read("listSessionArtifactVersions", session + ("path" to artifact.path)) {
                    latest = artifact.checkVersion(it)
                }?.let { return it }
                return read("getSession", session) { page.current = artifact.checkOwner(it) && latest }
            }
            // The retained WebView has consumed its one-use stream. Recheck
            // access and the entire pin before making that page visible again.
            if (retained != null && retained.host.matchesPairing(host) && artifact.saved &&
                retained.artifact.sameVersion(artifact) && retained.artifact.light == artifact.light) {
                authorize(retained)?.let { return it }
                work.check()
                ready(retained)
                return mapOf("status" to 200)
            }
            read("getSession", session) { artifact.checkOwner(it) }?.let { return it }
            // Free-space estimates can change while downloading. Handle both
            // creation and each actual write without reserving the whole file.
            val file = fileAccess { scratch(dir) }
            var transferred = false
            try {
                val result = Daemon(url, work).use { it.execute(host, operation, original = file, emit = progress) }
                if (result["status"] != 200) return result
                val page = HtmlDocument(artifact, host, file)
                fileAccess {
                    file.seek(0)
                    validateHtml(page.stream, work, host.token)
                    file.seek(0)
                }
                // Detect replacement or a new save during a slow transfer.
                authorize(page)?.let { return it }
                work.check()
                ready(page)
                transferred = true
                return result
            } finally {
                if (!transferred) file.close()
            }
        }
    }
}
