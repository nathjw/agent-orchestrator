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

private enum class Operation { BOOTSTRAP, READY, CANCEL }
private data class Request(val id: String, val operation: Operation)
private val validId = Regex("[1-9][0-9]{0,15}")

private fun parse(raw: String): Request? {
    if (raw.length > 512) return null
    val reader = JsonReader.of(Buffer().writeUtf8(raw))
    var id: String? = null
    var op: Operation? = null
    var version = false
    reader.beginObject()
    while (reader.hasNext()) {
        when (reader.nextName()) {
            "v" -> {
                if (version || reader.peek() != JsonReader.Token.NUMBER || reader.nextString() != "1") return null
                version = true
            }
            "id" -> {
                if (id != null || reader.peek() != JsonReader.Token.STRING) return null
                id = reader.nextString().takeIf(validId::matches) ?: return null
            }
            "op" -> {
                if (op != null || reader.peek() != JsonReader.Token.STRING) return null
                op = when (reader.nextString()) {
                    "bootstrap" -> Operation.BOOTSTRAP
                    "ready" -> Operation.READY
                    "cancel" -> Operation.CANCEL
                    else -> return null
                }
            }
            else -> return null
        }
    }
    reader.endObject()
    if (!version || reader.peek() != JsonReader.Token.END_DOCUMENT) return null
    return Request(id ?: return null, op ?: return null)
}

// Confined to the UI thread. Only one tiny request may be outstanding per WebView.
internal class Bootstrap(
    private val enqueue: (() -> Unit) -> Unit,
    private val ready: () -> Unit,
) {
    private var pending: Request? = null
    private var started = false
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
        if (request.operation == Operation.CANCEL) {
            if (pending?.id == id) pending = null
            return
        }
        if (pending != null || (request.operation == Operation.READY && !started)) {
            reply("""{"v":1,"id":"$id","error":"unavailable"}""")
            return
        }
        pending = request
        enqueue {
            if (pending !== request) return@enqueue
            pending = null
            val result = if (request.operation == Operation.BOOTSTRAP) {
                started = true
                "unpaired"
            } else {
                ready()
                "ready"
            }
            reply("""{"v":1,"id":"$id","result":"$result"}""")
        }
    }

    fun close() {
        closed = true
        pending = null
    }
}
