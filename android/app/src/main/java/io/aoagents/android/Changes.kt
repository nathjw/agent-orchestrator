package io.aoagents.android

import okio.BufferedSource

// AO's events.go emits single-line JSON and named cursor/heartbeat frames.
// Never forward the arbitrary payload, only the keys for invalidation.
internal fun readChanges(source: BufferedSource, emit: (Map<String, Any>) -> Unit): Nothing {
    var opened = false
    while (true) {
        var id: String? = null
        var name = ""
        var data = ""
        var remaining = 65536L
        while (true) {
            val line = source.readUtf8LineStrict(remaining)
            if (line.isEmpty()) break
            remaining -= line.toByteArray().size + 1
            if (remaining <= 0) fail(Status.LIMIT)
            when {
                line.startsWith("id: ") -> id = line.substring(4)
                line.startsWith("event: ") -> name = line.substring(7)
                line.startsWith("data: ") -> data = line.substring(6)
            }
        }
        if (opened && name == "heartbeat") {
            emit(mapOf("type" to name))
            continue
        }
        val seq = id?.toLongOrNull() ?: fail(Status.INCOMPATIBLE)
        if (seq < 0 || name.isEmpty() || name.length > 128) fail(Status.INCOMPATIBLE)
        val body = json.fromJson(data) as? Map<*, *> ?: fail(Status.INCOMPATIBLE)
        if (!opened) {
            if (name != "cursor") fail(Status.INCOMPATIBLE)
            opened = true
            emit(mapOf("type" to name, "seq" to seq.toString()))
        } else {
            if (name == "cursor" || body["type"] != name || body["seq"] != seq.toDouble()) fail(Status.INCOMPATIBLE)
            val project = body["projectId"] as? String ?: fail(Status.INCOMPATIBLE)
            val session = body["sessionId"] as? String ?: ""
            emit(mapOf("type" to name, "seq" to seq.toString(), "projectId" to project, "sessionId" to session))
        }
    }
}
