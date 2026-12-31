package io.aoagents.android

import java.io.File
import java.io.OutputStream
import java.io.RandomAccessFile

internal fun suggestedName(path: String, historical: Long?): String {
    val leaf = path.substringAfterLast('/').replace(Regex("[\\p{C}<>:\"|?*]"), "_").trim().trim('.').ifBlank { "download" }
    val suffix = leaf.lastIndexOf('.').takeIf { it > 0 && leaf.length - it <= 32 }?.let { leaf.substring(it) }.orEmpty()
    val ending = (historical?.let { " (v$it)" } ?: "") + suffix
    var stem = leaf.removeSuffix(suffix)
    while ((stem + ending).toByteArray().size > 255) stem = stem.substring(0, stem.offsetByCodePoints(stem.length, -1))
    return stem + ending
}

internal fun Host.matchesPairing(other: Host?) = other != null && handle == other.handle &&
    identity == other.identity && address == other.address && token.isNotEmpty() && token == other.token

// Only the typed source adapter knows the host routes. The picker and writer
// work with an immutable identity and a private, fully verified descriptor.
internal sealed interface DownloadSource {
    val size: Long
    fun verify(): String
    fun stage(file: RandomAccessFile, progress: (Long) -> Unit)
}

internal abstract class HostDownload(private val host: Host, private val work: Work) : DownloadSource {
    protected val url = destination(host.address, true)
    private var legacyQueue = false

    protected fun request(op: Operation, file: RandomAccessFile? = null, progress: (Long) -> Unit = {}): Map<*, *> {
        work.check()
        val read = if (legacyQueue) op.legacyQueueRead() ?: op else op
        val response = Daemon(url, work).use { daemon ->
            daemon.execute(host, read, original = file) { progress(it.getValue("received") as Long) }
        }
        val body = response["body"] as? Map<*, *>
        return when (response["status"]) {
            200 -> body ?: fail(Status.STALE)
            400 -> when (body?.get("code")) {
                "INVALID_ATTACHMENT_REVIEW" -> {
                    // Negotiate once per save, including the post-picker read and ownership check.
                    if (read.legacyQueueRead() == null) fail(Status.STALE)
                    legacyQueue = true
                    request(op, file, progress)
                }
                "WORK_QUEUE_ATTACHMENT_TOO_LARGE" -> fail(Status.INCOMPATIBLE)
                else -> fail(Status.STALE)
            }
            401 -> fail(if (body?.get("code") == "DEVICE_REVOKED") Status.REVOKED else Status.DENIED)
            403 -> fail(Status.DENIED)
            404, 409, 410 -> fail(Status.STALE)
            else -> fail(Status.OFFLINE)
        }
    }
}

internal class ArtifactDownload private constructor(host: Host, work: Work,
    build: (okhttp3.HttpUrl) -> Operation) : HostDownload(host, work) {
    constructor(host: Host, work: Work, fields: Map<*, *>) : this(host, work, { Operation.download(it, fields) })
    constructor(host: Host, work: Work, pin: HtmlArtifact) : this(host, work, {
        Operation.download(it, ArtifactPin(pin.project, pin.session, pin.createdAt, pin.id, pin.path,
            pin.version, pin.size, pin.fingerprint, saved = true))
    })

    val operation = build(url)
    override val size = operation.original?.size ?: requireNotNull(operation.attachment).size.toLong()

    override fun verify(): String {
        operation.attachment?.let {
            request(operation)
            return suggestedName(it.name, null)
        }
        val pin = requireNotNull(operation.original)
        val session = mapOf("sessionId" to pin.session)
        val latest = pin.checkVersion(request(Operation.from(url, "listSessionArtifactVersions", session + ("path" to pin.path))))
        val current = pin.checkOwner(request(Operation.from(url, "getSession", session)))
        return suggestedName(pin.path, if (latest && current) null else pin.version)
    }

    override fun stage(file: RandomAccessFile, progress: (Long) -> Unit) {
        request(operation, file, progress)
    }
}

internal fun saveOriginal(dir: File, source: DownloadSource, check: () -> Unit,
    progress: (Int) -> Unit, open: () -> OutputStream) {
    check()
    fileAccess { scratch(dir) }.use { file ->
        val size = source.size
        source.stage(file) { check(); if (size > 0) progress((it * 50 / size).toInt()) }
        // Re-authorize the exact pin after the chooser and the network read.
        check()
        source.verify()
        file.seek(0)
        if (file.length() != size) fail(Status.STALE)
        check()
        progress(50)
        open().use { output ->
            val buffer = ByteArray(32768)
            var copied = 0L
            var percent = 50
            while (copied < size) {
                check()
                val n = file.read(buffer, 0, minOf(size - copied, buffer.size.toLong()).toInt())
                if (n <= 0) fail(Status.STALE)
                check()
                output.write(buffer, 0, n)
                copied += n
                val next = 50 + (copied * 49 / size).toInt()
                if (next > percent) { progress(next); percent = next }
            }
            check()
            output.flush()
            check()
        }
    }
}
