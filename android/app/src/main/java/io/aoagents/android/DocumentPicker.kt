package io.aoagents.android

import android.content.Context
import android.os.Handler
import android.os.Looper
import android.content.Intent
import android.net.Uri
import android.os.CancellationSignal
import android.provider.OpenableColumns
import java.util.concurrent.Executors

internal const val PICK_DOCUMENTS = 901

// Opening DocumentsUI backgrounds the WebView and retires the network
// generation. Keep this local operation independent, tied to the pairing.
internal class DocumentPicker(private val context: Context, private val files: Documents,
    private val current: () -> String?,
    private val launch: (Intent) -> Unit) : AutoCloseable {
    private val worker = Executors.newSingleThreadExecutor()
    private class Pending(val id: String, val scope: FileScope, val reply: (String) -> Unit, val work: Work = Work()) {
        val signal = CancellationSignal()
        @Volatile var stream: java.io.InputStream? = null

        fun cancel() {
            work.cancel()
            signal.cancel()
            runCatching { stream?.close() }
        }
    }
    private var pending: Pending? = null
    var launched = false
        private set
    private var importing = false

    fun receive(raw: String, send: (String) -> Unit) {
        if (raw.length > 8192) return
        val request = runCatching { json.fromJson(raw) as? Map<*, *> }.getOrNull() ?: return
        val id = request["id"] as? String ?: return
        val handle = request["handle"] as? String ?: return
        if (request["v"] != 1.0 || !Regex("[0-9]{1,16}").matches(id)) return
        fun reply(result: Any) = send(json.toJson(mapOf("v" to 1, "id" to id, "handle" to handle, "result" to result)))
        try {
            val fields = setOf("v", "id", "handle", "op", "scope")
            require(request.keys == if (request["op"] in listOf("check", "remove")) fields + "file" else fields)
            val scope = FileScope.parse(handle, request["scope"])
            require(handle == current())
            when (request["op"]) {
                "cancel" -> pending?.takeIf { it.id == id && it.scope == scope }?.let { cancel() }
                "remove" -> files.remove(scope, request["file"] as String)
                "check" -> reply(files.get(scope, request["file"] as String).metadata())
                "pick" -> {
                    if (pending != null || launched || importing) return reply("BUSY")
                    pending = Pending(id, scope, send)
                    val intent = Intent(Intent.ACTION_OPEN_DOCUMENT).apply {
                        addCategory(Intent.CATEGORY_OPENABLE)
                        type = "*/*"
                        putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true)
                        addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                    }
                    try {
                        launch(intent)
                        launched = true
                    } catch (_: Exception) {
                        pending = null
                        reply("DENIED")
                    }
                }
                else -> reply("DENIED")
            }
        } catch (_: Exception) { reply("STALE") }
    }

    fun result(ok: Boolean, data: Intent?) {
        launched = false
        val job = pending ?: return
        val clip = data?.clipData
        val count = clip?.itemCount ?: 0
        val uris = when {
            !ok -> emptyList()
            count > 8 -> return finish(job, "LIMIT")
            clip != null -> (0 until count).map { clip.getItemAt(it).uri }
            else -> listOfNotNull(data?.data)
        }
        if (uris.isEmpty()) return finish(job, "CANCELLED")
        importing = true
        worker.execute {
            val batch = mutableListOf<Document>()
            val result = try {
                for (uri in uris) {
                    job.work.check()
                    require(uri.scheme == "content" && !uri.authority.isNullOrEmpty())
                    batch.add(read(uri, job))
                }
                batch.map { it.metadata() }
            } catch (e: Exception) {
                if ((e as? Failure)?.status == Status.LIMIT) "LIMIT" else "DENIED"
            }
            Handler(Looper.getMainLooper()).post {
                importing = false
                if (result is String || job.work.cancelled || current() != job.scope.host) {
                    batch.forEach { files.remove(job.scope, it.id) }
                }
                finish(job, result)
            }
        }
    }

    private fun read(uri: Uri, job: Pending): Document {
        val resolver = context.contentResolver
        val name = resolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null, job.signal)?.use {
            if (it.moveToFirst()) it.getString(0) else null
        } ?: fail(Status.DENIED)
        val type = resolver.getType(uri)
        job.work.check()
        val descriptor = resolver.openAssetFileDescriptor(uri, "r", job.signal) ?: fail(Status.DENIED)
        return descriptor.use { asset ->
            if (asset.length > FILE_LIMIT) fail(Status.LIMIT)
            asset.createInputStream().use { input ->
                job.stream = input
                try { files.import(job.scope, name, type, input, job.work) }
                finally { job.stream = null }
            }
        }
    }

    private fun finish(job: Pending, result: Any) {
        if (pending !== job) return
        pending = null
        job.reply(json.toJson(mapOf("id" to job.id, "v" to 1, "handle" to job.scope.host,
            "result" to if (current() == job.scope.host) result else "STALE")))
    }

    fun cancel() {
        pending?.let { it.cancel(); finish(it, "CANCELLED") }
    }

    fun detach() {
        pending?.cancel()
        pending = null
        worker.shutdownNow()
    }

    override fun close() {
        detach()
        files.close()
    }
}
