package io.aoagents.android

import com.squareup.moshi.JsonReader
import okio.Buffer
import java.io.IOException

internal const val ORIGIN = "https://appassets.androidplatform.net"
internal const val ENTRY = "$ORIGIN/index.html"
private val bundleFile = Regex("""assets/(index-[\w-]+\.(js|css)|ao-logo-[\w-]+\.svg)""")

internal fun assetPath(url: String, mainFrame: Boolean, method: String): String? {
    if (method != "GET" || !url.startsWith("$ORIGIN/")) return null
    if (mainFrame) return if (url == ENTRY) "index.html" else null
    return url.removePrefix("$ORIGIN/").takeIf(bundleFile::matches)
}

private class Request(val id: String, val command: Command, val view: String)
internal const val MAX_WORKSPACE = 131072
private val editorFields = setOf("page", "label", "address", "field", "start", "end", "listTop", "detailTop")
// Same authority characters as destination(), allowing an unfinished host or port.
private val draftAddress = Regex("""(?i)(?:https?://)?[a-z0-9.\-:\[\]]*/?""")
private val validId = Regex("[1-9][0-9]{0,15}")
private val operations = mapOf(
    "bootstrap" to emptySet(), "ready" to emptySet(), "cancel" to emptySet(), "hosts" to emptySet(),
    "remember" to setOf("view"), "editor" to setOf("handle", "view"), "checkpoint" to setOf("handle", "workspace"),
    "commitCheckpoint" to setOf("handle", "workspace"),
    "pair" to setOf("label", "address", "trusted"),
    "save" to setOf("handle", "label", "address", "trusted"),
    "select" to setOf("handle"), "reconnect" to setOf("handle"), "forget" to setOf("handle"),
)

private fun parse(raw: String): Request? {
    if (raw.length > MAX_WORKSPACE * 2 + 512) return null
    val reader = JsonReader.of(Buffer().writeUtf8(raw))
    val fields = mutableMapOf<String, String>()
    reader.beginObject()
    while (reader.hasNext()) {
        val key = reader.nextName()
        if (key in fields) return null
        fields[key] = when (key) {
            "v" -> if (reader.peek() == JsonReader.Token.NUMBER && reader.nextString() == "1") "1" else return null
            "trusted" -> reader.nextBoolean().toString()
            "id", "op", "label", "address", "handle", "view", "workspace" ->
                if (reader.peek() == JsonReader.Token.STRING) reader.nextString() else return null
            else -> return null
        }
    }
    reader.endObject()
    if (reader.peek() != JsonReader.Token.END_DOCUMENT || fields.remove("v") == null) return null
    val id = fields.remove("id")?.takeIf(validId::matches) ?: return null
    val op = fields.remove("op") ?: return null
    if (fields.keys != operations[op]) return null
    if (op == "editor") {
        val handle = fields.getValue("handle")
        val view = fields.getValue("view")
        if (!Regex("[a-f0-9-]{36}").matches(handle) || view.length > 4096) return null
        if (view.isNotEmpty()) {
            val edit = json.fromJson(view) as? Map<*, *> ?: return null
            if (edit["page"] != handle || edit.keys.any { it !is String || it !in editorFields }) return null
            if (edit.values.any { it !is String && it !is Number }) return null
            if ("address" in edit && !draftAddress.matches((edit["address"] as? String ?: return null).trim())) return null
        }
        return Request(id, Command(op, handle, editor = view), "")
    }
    if (op == "checkpoint" || op == "commitCheckpoint") {
        val handle = fields.getValue("handle")
        val workspace = fields.getValue("workspace")
        if (!Regex("[a-f0-9-]{36}").matches(handle) || workspace.length > MAX_WORKSPACE) return null
        return Request(id, Command(op, handle, workspace = workspace), "")
    }
    val limit = if (op == "remember") 4096 else 512
    if (raw.length > limit) return null
    val label = fields["label"]?.trim().orEmpty()
    val address = fields["address"].orEmpty()
    val handle = fields["handle"].orEmpty()
    if (address.length > 300 || handle.length > 36) return null
    return Request(id, Command(op, handle, label, address, fields["trusted"] == "true"), fields["view"].orEmpty())
}

// Confined to the UI thread. One cancellable operation per trusted frame.
internal class Bootstrap(
    private val enqueue: (() -> Unit) -> Unit,
    private val ready: () -> Unit,
    private val dispatch: (Command, Work, (String) -> Unit) -> Unit = { _, _, _ -> },
    var view: String = "",
    private val coldLaunch: Boolean = false,
    private val generation: () -> String = { "" },
) {
    private var pending: Work? = null
    private var pendingId = ""
    private var started = false
    private var mounted = false
    private var closed = false

    fun receive(origin: String, mainFrame: Boolean, raw: String, reply: (String) -> Unit) {
        if (closed || !mainFrame || origin != ORIGIN) return
        val request = try {
            parse(raw)
        } catch (_: IOException) {
            null
        } catch (_: com.squareup.moshi.JsonDataException) {
            null
        }
        if (request == null) {
            reply("""{"v":1,"error":"invalid"}""")
            return
        }
        val id = request.id
        val op = request.command.op
        if (op == "cancel") {
            if (pendingId == id) cancel()
            return
        }
        // Serialize local checkpoints on the registry worker, independently
        // of the one cancellable network operation. Survive Activity teardown.
        if (request.command.local && mounted) {
            dispatch(request.command, Work()) { result ->
                if (!closed && op == "commitCheckpoint") reply("""{"v":1,"id":"$id","result":$result}""")
            }
            return
        }
        if (op == "remember" && mounted) {
            view = request.view
            return
        }
        if (pending != null || !mounted && op != "bootstrap" && !(started && op == "ready")) {
            reply("""{"v":1,"id":"$id","error":"unavailable"}""")
            return
        }
        // The envelope is valid. Correlate field errors so the form can retry
        // without opening a code prompt or waiting for a network deadline.
        val label = request.command.label
        if ((op == "pair" || op == "save") &&
            (label.isBlank() || label.length > 50 || label.any { it.isISOControl() })
        ) {
            reply("""{"v":1,"id":"$id","result":{"error":"LABEL"}}""")
            return
        }
        val work = Work()
        pending = work
        pendingId = id
        enqueue {
            if (pending !== work) return@enqueue
            fun finish(result: String) {
                if (pending !== work) return
                pending = null
                val extra = if (op == "hosts") ""","view":${json.toJson(view)},"coldLaunch":$coldLaunch""" else ""
                val scope = generation().takeIf { it.isNotEmpty() }?.let { ""","generation":"$it"""" }.orEmpty()
                reply("""{"v":1,"id":"$id","result":$result$extra$scope}""")
            }
            when (op) {
                "bootstrap" -> {
                    started = true
                    finish("\"started\"")
                }
                "ready" -> {
                    mounted = true
                    ready()
                    finish("\"ready\"")
                }
                else -> dispatch(request.command, work) {
                    if (op == "forget") view = ""
                    finish(it)
                }
            }
        }
    }

    private fun cancel() {
        pending?.cancel()
        pending = null
    }

    fun close() {
        closed = true
        cancel()
    }
}
