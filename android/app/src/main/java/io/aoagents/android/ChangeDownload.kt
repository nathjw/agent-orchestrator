package io.aoagents.android

import java.io.RandomAccessFile
import java.security.MessageDigest
import java.util.Base64
import okio.ByteString.Companion.encodeUtf8
import okio.ByteString.Companion.toByteString

// Only the digest and comparison pins survive DocumentsUI. Read again
// with expectedRevision before allowing the provider to receive any bytes.
internal class ChangeDownload(host: Host, work: Work, private val pin: Map<*, *>) : HostDownload(host, work) {
    private val secret = host.token.encodeUtf8()
    private val initial = Operation.changeRevision(url, pin)
    private val session = Operation.from(url, "getSession", mapOf("sessionId" to pin["sessionId"]))
    private var revision: String? = null
    private var version = pin["workspaceVersion"] as? String
    override var size = 0L
        private set

    override fun verify(): String {
        val row = request(session)["session"] as? Map<*, *> ?: fail(Status.STALE)
        val ownerProject = if ("projectId" in row) row["projectId"] else ""
        if (row["id"] != pin["sessionId"] || row["createdAt"] != pin["createdAt"] ||
            ownerProject != pin["projectId"]) fail(Status.STALE)
        if (revision == null) read(initial)
        return suggestedName(pin["originalPath"] as String, null)
    }

    override fun stage(file: RandomAccessFile, progress: (Long) -> Unit) {
        val bytes = read(Operation.changeRevision(url, pin, requireNotNull(revision)))
        fileAccess { file.write(bytes) }
        if (size > 0) progress(size)
    }

    private fun read(op: Operation): ByteArray {
        val body = request(op)
        val workspace = body["workspaceVersion"] as? String ?: fail(Status.STALE)
        if (body["sessionId"] != pin["sessionId"] || body["path"] != pin["path"] ||
            body["originalPath"] != pin["originalPath"] || body["side"] != pin["side"] ||
            body["fileFingerprint"] != pin["expectedFileFingerprint"] || body["exists"] != true ||
            body["truncated"] != false || !Regex("[0-9a-f]{64}").matches(workspace) ||
            version != null && workspace != version) fail(Status.STALE)
        val content = body["content"] as? String ?: fail(Status.STALE)
        val bytes = when {
            body["binary"] == false && body["encoding"] == "utf-8" ->
                content.toByteArray().also { if (String(it, Charsets.UTF_8) != content) fail(Status.STALE) }
            body["binary"] == true && body["encoding"] == "base64" && content.isNotEmpty() ->
                try { Base64.getDecoder().decode(content) } catch (_: IllegalArgumentException) { fail(Status.STALE) }
            else -> fail(Status.STALE)
        }
        // Wire checks see only the base64 envelope. Guard the actual file on both reads.
        if (bytes.toByteString().indexOf(secret) >= 0) fail(Status.IDENTITY)
        if (bytes.size > 2 * 1024 * 1024 || body["size"] != bytes.size.toDouble()) fail(Status.STALE)
        // hashWorkspaceReviewValue frames each part with its decimal byte count.
        val digest = MessageDigest.getInstance("SHA-256")
        digest.update("${bytes.size}:".toByteArray())
        val hash = digest.digest(bytes).toByteString().hex()
        if (body["revision"] != hash || revision != null && revision != hash) fail(Status.STALE)
        revision = hash
        version = workspace
        size = bytes.size.toLong()
        return bytes
    }
}
