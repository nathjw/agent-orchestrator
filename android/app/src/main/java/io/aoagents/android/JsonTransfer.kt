package io.aoagents.android

import com.squareup.moshi.JsonDataException
import com.squareup.moshi.JsonReader
import com.squareup.moshi.JsonWriter
import okio.Buffer
import okio.BufferedSource
import okio.ByteString.Companion.encodeUtf8
import okio.ForwardingSource
import okio.buffer
import java.util.concurrent.TimeUnit

// Check the decompressed wire bytes even across socket reads. The JSON decoder
// separately checks unescaped strings before they can cross the bridge.
internal fun checkedSource(source: BufferedSource, token: String, work: Work, progress: () -> Unit): BufferedSource {
    val secret = token.encodeUtf8()
    val tail = Buffer()
    var last = System.nanoTime()
    return object : ForwardingSource(source) {
        override fun read(sink: Buffer, byteCount: Long): Long {
            work.check()
            val n = super.read(sink, byteCount)
            if (n <= 0) return n
            sink.copyTo(tail, sink.size - n, n)
            if (tail.indexOf(secret) >= 0) fail(Status.IDENTITY)
            tail.skip(maxOf(0L, tail.size - secret.size + 1))
            val now = System.nanoTime()
            if (now - last >= TimeUnit.SECONDS.toNanos(5)) {
                progress()
                last = now
            }
            return n
        }
    }.buffer()
}

private val errorFields = setOf("error", "code", "message", "requestId")
private const val ERROR_FIELD_BYTES = 8192L

// Validate the envelope before trusting a revocation. Only keep the four
// strings the phone uses, even if a large diagnostic precedes the code.
internal fun readErrorEnvelope(input: JsonReader): Map<String, String> {
    val result = mutableMapOf<String, String>()
    val seen = mutableSetOf<String>()
    input.beginObject()
    while (input.hasNext()) {
        val name = input.nextName()
        if (name in errorFields && !seen.add(name)) throw JsonDataException("Duplicate error field")
        readErrorValue(input, name in errorFields)?.let { result[name] = it }
    }
    input.endObject()
    return result
}

// Walk containers with Moshi so malformed details cannot authorize revocation.
// Stream individual strings to bound memory even for one huge diagnostic.
private fun readErrorValue(input: JsonReader, retain: Boolean = false): String? {
    when (input.peek()) {
        JsonReader.Token.BEGIN_OBJECT -> {
            input.beginObject()
            while (input.hasNext()) {
                input.skipName()
                readErrorValue(input)
            }
            input.endObject()
        }
        JsonReader.Token.BEGIN_ARRAY -> {
            input.beginArray()
            while (input.hasNext()) readErrorValue(input)
            input.endArray()
        }
        JsonReader.Token.STRING -> input.nextSource().use { value ->
            if (value.request(ERROR_FIELD_BYTES + 1)) validateDiscardedString(value)
            else if (retain) return JsonReader.of(value).nextString()
            else JsonReader.of(value).skipValue()
        }
        else -> input.skipValue()
    }
    return null
}

// nextSource delimits the quoted string, but it skips the byte following
// each backslash without validating the escape. Check it in a bounded pass
// before an error code elsewhere in the response can revoke the pairing.
private fun validateDiscardedString(value: BufferedSource) {
    fun next() = (value.readByte().toInt() and 0xff).toChar()
    fun invalid(): Nothing = throw JsonDataException("Invalid JSON error string")
    if (next() != '"') invalid()
    while (true) {
        when (next()) {
            '"' -> return
            in '\u0000'..'\u001f' -> invalid()
            '\\' -> when (next()) {
                '"', '\\', '/', 'b', 'f', 'n', 'r', 't' -> Unit
                'u' -> repeat(4) { if (next().digitToIntOrNull(16) == null) invalid() }
                else -> invalid()
            }
        }
    }
}

// Only the terminal frame publishes a result. Earlier frames carry pieces of
// one JSON object, never independent responses or instructions to retry HTTP.
internal class JsonTransfer(private val send: (Map<String, Any>) -> Unit) {
    private var index = 0
    fun progress() = send(mapOf("progress" to true))

    private fun chunk(text: String) {
        send(mapOf("index" to index++, "chunk" to text))
    }

    // A small HTTP body can still expand beyond the inline bridge budget
    // (e.g. line separators become six-character JSON escapes).
    fun encoded(text: String): Map<String, Any> {
        var start = 0
        while (start < text.length) {
            var end = minOf(start + CHUNK, text.length)
            if (end < text.length && text[end - 1].isHighSurrogate()) end--
            chunk(text.substring(start, end))
            start = end
        }
        return mapOf("chunks" to index)
    }

    // Transcode a large result one value at a time. No full native response
    // tree or second full serialized string. Preserve Moshi's object, number,
    // duplicate-key and single-document checks, including for older hosts.
    fun stream(input: JsonReader, token: String, status: Int, requestId: String): Map<String, Any> {
        val bytes = Buffer()
        val output = JsonWriter.of(bytes)
        var correlation = requestId
        fun safe(text: String): String {
            if (text.contains(token)) fail(Status.IDENTITY)
            return text
        }
        fun copy(root: Boolean = false) {
            when (input.peek()) {
                JsonReader.Token.BEGIN_OBJECT -> {
                    input.beginObject()
                    output.beginObject()
                    val names = HashSet<String>()
                    while (input.hasNext()) {
                        val name = safe(input.nextName())
                        if (!names.add(name)) fail(Status.MALFORMED)
                        output.name(name)
                        if (root && name == "requestId" && input.peek() == JsonReader.Token.STRING) {
                            correlation = safe(input.nextString())
                            output.value(correlation)
                        } else copy()
                    }
                    input.endObject()
                    output.endObject()
                }
                JsonReader.Token.BEGIN_ARRAY -> {
                    input.beginArray()
                    output.beginArray()
                    while (input.hasNext()) copy()
                    input.endArray()
                    output.endArray()
                }
                JsonReader.Token.STRING -> output.value(safe(input.nextString()))
                JsonReader.Token.NUMBER -> output.value(input.nextDouble())
                JsonReader.Token.BOOLEAN -> output.value(input.nextBoolean())
                JsonReader.Token.NULL -> {
                    input.nextNull<Unit>()
                    output.nullValue()
                }
                else -> fail(Status.MALFORMED)
            }
            while (bytes.size > CHUNK) {
                var end = CHUNK.toLong()
                while (bytes[end].toInt() and 0xc0 == 0x80) end--
                chunk(bytes.readUtf8(end))
            }
        }
        if (input.peek() != JsonReader.Token.BEGIN_OBJECT) fail(Status.MALFORMED)
        output.beginObject().name("status").value(status.toLong()).name("body")
        copy(root = true)
        if (input.peek() != JsonReader.Token.END_DOCUMENT) fail(Status.MALFORMED)
        output.name("requestId").value(correlation).endObject()
        return encoded(bytes.readUtf8())
    }

    private companion object { const val CHUNK = 32768 }
}
