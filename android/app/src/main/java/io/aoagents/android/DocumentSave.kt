package io.aoagents.android

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.CancellationSignal
import android.os.Handler
import android.os.Looper
import android.os.ParcelFileDescriptor
import android.provider.DocumentsContract
import android.provider.DocumentsContract.Document
import android.provider.OpenableColumns
import android.webkit.MimeTypeMap
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicInteger

// https://developer.android.com/training/data-storage/shared/documents-files#create-file
internal fun createDocument(name: String) = Intent(Intent.ACTION_CREATE_DOCUMENT).apply {
    addCategory(Intent.CATEGORY_OPENABLE)
    val extension = name.substringAfterLast('.', "").lowercase()
    type = when (extension) {
        "md", "markdown" -> "text/markdown"
        else -> MimeTypeMap.getSingleton().getMimeTypeFromExtension(extension) ?: "application/octet-stream"
    }
    putExtra(Intent.EXTRA_TITLE, name)
}

internal fun HostRegistry.revokeDownload(host: Host): String = try {
    revoke(host)
    "ao-network"
} catch (e: Failure) {
    if (e.status != Status.STORAGE) throw e
    "ao-revocation-storage-failure"
}

// One result slot per launch. A cancelled chooser never donates its callback
// to a new request or to the import picker (901).
internal class DocumentSave(private val context: Context, private val previews: Previews, private val selected: () -> Host?,
    private val revoke: (Host) -> Unit, private val launch: (Intent, Int) -> Unit) : AutoCloseable {
    private val main = Handler(Looper.getMainLooper())
    private val worker = Executors.newSingleThreadExecutor()
    private val resolver = context.contentResolver
    // Request IDs belong to one shell. A native or reattached save has
    // no bridge owner, even when a new shell reuses the same number.
    private class Job(val host: Host, val work: Work, val source: DownloadSource,
        val bridgeId: String? = null, val send: (String, String, Int) -> Unit) {
        val signal = CancellationSignal()
        @Volatile var descriptor: ParcelFileDescriptor? = null
        var destination = false
        var launchedAt = 0L
        var code = -1
    }
    private var pending: Job? = null
    val choosing get() = (pending?.code ?: -1) >= 0

    // Between launch and result no worker owns the job. Transfer just the
    // pinned request, never a reference to the old Activity or reply port.
    class Chooser(val host: Host, val work: Work, val source: DownloadSource, val code: Int, val launchedAt: Long)

    fun detachChooser(): Chooser? {
        val job = pending?.takeIf { it.code >= 0 } ?: return null
        pending = null
        return Chooser(job.host, job.work, job.source, job.code, job.launchedAt)
    }

    fun attachChooser(chooser: Chooser, reply: (String, String) -> Unit) {
        check(pending == null)
        pending = Job(chooser.host, chooser.work, chooser.source) { status, name, _ ->
            if (status != "SAVING") reply(status, name)
        }.apply {
            code = chooser.code
            launchedAt = chooser.launchedAt
        }
    }

    fun receive(raw: String, generation: String, send: (String) -> Unit) {
        if (raw.length > 16384) return
        val msg = runCatching { json.fromJson(raw) as? Map<*, *> }.getOrNull() ?: return
        val id = msg["id"] as? String ?: return
        val handle = msg["handle"] as? String ?: return
        if (msg["v"] != 1.0 || !Regex("[1-9][0-9]{0,15}").matches(id)) return
        fun reply(status: String, name: String = "", progress: Int = 0) {
            send(json.toJson(mapOf("v" to 1, "id" to id, "handle" to handle, "status" to status,
                "name" to name, "progress" to progress)))
        }
        if (msg["op"] == "cancel") {
            if (pending?.bridgeId == id && pending?.host?.handle == handle) cancel()
            return
        }
        if (pending != null) {
            if (pending?.bridgeId != id || pending?.host?.handle != handle) reply("BUSY")
            return
        }
        val host = selected()
        if (host == null || host.handle != handle || host.status != Status.ONLINE || host.token.isEmpty() ||
            generation.isEmpty() || msg["generation"] != generation) return reply("OFFLINE")
        val work = Work()
        val source = try {
            require(msg.keys == setOf("v", "id", "handle", "generation", "op", "source") &&
                msg["op"] == "save" && !raw.contains(host.token))
            val fields = msg["source"] as Map<*, *>
            when (fields["kind"]) {
                "change" -> ChangeDownload(host, work, fields)
                "archive" -> previews.downloadSource(fields, host, work)
                else -> ArtifactDownload(host, work, fields)
            }
        } catch (_: Exception) { return reply("STALE") }
        start(Job(host, work, source, id, ::reply))
    }

    fun report(document: HtmlDocument, reply: (String, String) -> Unit) {
        if (pending != null) return reply("BUSY", "")
        val host = document.host
        val current = selected()
        if (!host.matchesPairing(current) || current?.status != Status.ONLINE) return reply("OFFLINE", "")
        val work = Work()
        val source = ArtifactDownload(host, work, document.artifact)
        start(Job(host, work, source) { status, name, _ -> if (status != "SAVING") reply(status, name) })
    }

    private fun start(job: Job) {
        pending = job
        run(job) {
            val name = job.source.verify()
            main.post {
                if (pending !== job) return@post
                try {
                    checkActive(job)
                    job.code = codes.getAndUpdate { if (it == 65535) 902 else it + 1 }
                    job.launchedAt = System.currentTimeMillis()
                    if (job.source is ArchiveDownload) previews.park(job.source)
                    launch(createDocument(name), job.code)
                } catch (_: Exception) { finish(job, "ERROR") }
            }
        }
    }

    private fun checkActive(job: Job) {
        job.work.check()
        if (!job.host.matchesPairing(selected())) fail(Status.CANCELLED)
    }

    private fun run(job: Job, action: () -> Unit) = worker.execute {
        try {
            checkActive(job)
            action()
        } catch (e: Exception) {
            val status = (e as? Failure)?.status
            if (status == Status.REVOKED) revoke(job.host)
            main.post {
                finish(job, when (status) {
                    Status.STALE, Status.IDENTITY -> "STALE"
                    Status.MALFORMED -> "DAMAGED"
                    Status.DENIED -> "DENIED"
                    Status.CANCELLED, Status.REVOKED -> "CANCELLED"
                    Status.INCOMPATIBLE -> "UPDATE_HOST"
                    Status.OFFLINE -> "OFFLINE"
                    else -> if (job.destination) "ERROR" else "INTERRUPTED"
                })
            }
        }
    }

    fun result(code: Int, ok: Boolean, data: Intent?) {
        val job = pending?.takeIf { it.code == code } ?: return
        job.code = -1
        if (!ok) return finish(job, "CANCELLED")
        val uri = data?.data
        if (uri == null || uri.scheme != "content" || uri.authority.isNullOrBlank() ||
            data.clipData != null) return finish(job, "ERROR")
        job.send("SAVING", "", 0)
        run(job) {
            job.destination = true
            val initial = metadata(uri, job.signal)
            if ((initial?.size ?: 0) > 0) fail(Status.FILE_STORAGE)
            job.destination = false
            var complete = false
            try {
                saveOriginal(context.cacheDir, job.source, { checkActive(job) }, { percent ->
                    main.post { if (pending === job) job.send("SAVING", "", percent) }
                }) {
                    // The picker grant can outlive a slow transfer. Another
                    // writer may have filled the placeholder in the meantime.
                    job.destination = true
                    val current = metadata(uri, job.signal)
                    if ((current?.size ?: 0) > 0 || initial != null && current != initial) fail(Status.FILE_STORAGE)
                    checkActive(job)
                    val descriptor = resolver.openFileDescriptor(uri, "w", job.signal) ?: fail(Status.FILE_STORAGE)
                    job.descriptor = descriptor
                    object : ParcelFileDescriptor.AutoCloseOutputStream(descriptor) {
                        override fun flush() {
                            super.flush()
                            if (descriptor.canDetectErrors()) descriptor.checkError()
                            if (descriptor.statSize >= 0) descriptor.fileDescriptor.sync()
                        }
                    }
                }
                complete = true
            } finally {
                val opened = job.descriptor != null
                job.descriptor = null
                if (!complete && initial?.createdSince(job.launchedAt) == true) runCatching {
                    // A cancelled job's signal cannot be used to check ownership.
                    if (opened || metadata(uri, null) == initial) DocumentsContract.deleteDocument(resolver, uri)
                }
            }
            val name = runCatching {
                resolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null, job.signal)?.use {
                    if (it.moveToFirst()) it.getString(0)?.takeIf { value ->
                        value.isNotBlank() && value.length <= 255 && '/' !in value
                    }?.replace(Regex("[\\p{C}]"), "_") else null
                }
            }.getOrNull()?.takeUnless { job.host.token in it }
            main.post { finish(job, "SAVED", name.orEmpty()) }
        }
    }

    // Some providers cannot establish ownership. Leave those destinations alone.
    private data class Metadata(val size: Long?, val modified: Long?, val flags: Int) {
        fun createdSince(launch: Long) = size == 0L && (modified ?: 0) >= launch &&
            flags and Document.FLAG_SUPPORTS_DELETE != 0
    }

    private fun metadata(uri: Uri, signal: CancellationSignal?): Metadata? {
        if (!DocumentsContract.isDocumentUri(context, uri)) return null
        val columns = arrayOf(Document.COLUMN_SIZE, Document.COLUMN_LAST_MODIFIED, Document.COLUMN_FLAGS)
        val metadata = runCatching {
            resolver.query(uri, columns, null, null, null, signal)?.use { cursor ->
                if (!cursor.moveToFirst()) return@use null
                fun value(key: String) = cursor.getColumnIndex(key)
                    .takeIf { it >= 0 && !cursor.isNull(it) }?.let(cursor::getLong)
                Metadata(value(Document.COLUMN_SIZE), value(Document.COLUMN_LAST_MODIFIED),
                    value(Document.COLUMN_FLAGS)?.toInt() ?: 0)
            }
        }.getOrNull()
        // Downloads can still report a cached zero after another process
        // writes to the file. Stat a read-only descriptor without truncating it.
        val length = runCatching {
            resolver.openFileDescriptor(uri, "r", signal)?.use { it.statSize }
        }.getOrNull()
        if (length != null && length > 0) fail(Status.FILE_STORAGE)
        return metadata
    }

    private fun finish(job: Job, status: String, name: String = "") {
        if (pending !== job) return
        pending = null
        if (job.source is ArchiveDownload) {
            job.source.close()
            // A failed reconnect or a closed reader may never reclaim it.
            val source = job.source
            main.postDelayed({ previews.discard(source) }, 30_000)
        }
        job.send(if (job.host.matchesPairing(selected())) status else "CANCELLED", name, 0)
    }

    fun cancel() {
        val job = pending ?: return
        job.work.cancel()
        // Provider cancellation can make a blocking binder call.
        Thread {
            job.signal.cancel()
            runCatching { job.descriptor?.closeWithError("Cancelled") }
        }.start()
        finish(job, "CANCELLED")
    }

    override fun close() {
        cancel()
        worker.shutdown()
    }

    companion object {
        private val codes = AtomicInteger(902)
    }
}
