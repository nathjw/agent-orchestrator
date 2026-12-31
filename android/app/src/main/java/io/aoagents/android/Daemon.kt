package io.aoagents.android

import com.squareup.moshi.JsonDataException
import com.squareup.moshi.JsonEncodingException
import com.squareup.moshi.JsonReader
import com.squareup.moshi.Moshi
import okhttp3.Call
import okhttp3.Connection
import okhttp3.ConnectionPool
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import java.io.EOFException
import java.io.IOException
import java.io.RandomAccessFile
import java.net.Proxy
import java.util.concurrent.TimeUnit
import javax.net.ssl.SSLException

internal enum class Status {
    STALE, ONLINE, OFFLINE, IDENTITY, INCOMPATIBLE, DENIED, LOCKED, REVOKED, INVALID_CODE,
    LIMIT, DUPLICATE, ADDRESS, TRUST, STORAGE, CANCELLED, UNCERTAIN, TLS, MALFORMED, DAMAGED_MEMBER, FILE_STORAGE,
    PREVIEW_UNAVAILABLE, RENDER_FAILED
}

internal class Failure(val status: Status) : IOException()
internal fun fail(status: Status): Nothing = throw Failure(status)
internal val json = Moshi.Builder().build().adapter(Any::class.java)

internal fun destination(raw: String, trusted: Boolean): HttpUrl {
    val value = raw.trim().let { if ("://" in it) it else "http://$it" }
    // Reject ambiguous authority, userinfo, dot segments and encoded delimiters before normalization.
    if (!Regex("""(?i)https?://[a-z0-9.\-:\[\]]+/?""").matches(value)) fail(Status.ADDRESS)
    val url = value.toHttpUrlOrNull() ?: fail(Status.ADDRESS)
    if (!url.isHttps && !trusted) fail(Status.TRUST)
    return url
}

internal class Work(val id: String = "") {
    @Volatile var cancelled = false
        private set
    @Volatile private var current: Call? = null

    fun cancel() {
        cancelled = true
        current?.cancel()
    }

    fun check() {
        if (cancelled) fail(Status.CANCELLED)
    }

    fun start(call: Call) {
        current = call
        check()
    }
}

private const val IDENTITY = "/api/v1/identity"
private const val REGISTER = "/api/v1/remote-host/devices"
private const val HEALTH = "/healthz"
private const val MAX_BYTES = 64L * 1024
private val baseClient by lazy {
    OkHttpClient.Builder()
        .proxy(Proxy.NO_PROXY)
        .followRedirects(false)
        .followSslRedirects(false)
        .retryOnConnectionFailure(false)
        .callTimeout(8, TimeUnit.SECONDS)
        .build()
}

// Each transaction owns a private pool. A closed socket, DNS change or internal
// HTTP follow-up must never move a credential to an unprobed connection.
internal class Daemon(private val url: HttpUrl, private val work: Work) : AutoCloseable {
    private var verified: Connection? = null
    private var hostId: String? = null
    private var sent = false
    private val client = baseClient.newBuilder().connectionPool(ConnectionPool())
        .addNetworkInterceptor { chain ->
            val connection = chain.connection() ?: fail(Status.OFFLINE)
            if (chain.request().url.encodedPath == IDENTITY) {
                verified = connection
            } else if (connection !== verified) {
                fail(Status.IDENTITY)
            }
            if (chain.request().header("Authorization") != null) {
                if (sent) fail(Status.UNCERTAIN)
                sent = true
            }
            chain.proceed(chain.request())
        }.build()

    override fun close() = client.connectionPool.evictAll()

    fun verify(expected: String?): String {
        val body = exchange(IDENTITY)
        val id = body["hostId"] as? String ?: fail(Status.IDENTITY)
        if (!Regex("[!-~]{1,256}").matches(id) || id == "local" || expected != null && id != expected) {
            fail(Status.IDENTITY)
        }
        if (body["apiVersion"] != 1.0) fail(Status.INCOMPATIBLE)
        // The primary also answers identity. Only the authenticated listener
        // challenges a credential-free health request with BAD_PASSWORD.
        exchange(HEALTH)
        hostId = id
        return id
    }

    fun register(code: String): String {
        if (!Regex("[a-zA-Z0-9]{8}").matches(code)) fail(Status.INVALID_CODE)
        val result = exchange(REGISTER, code)
        if (result["hostId"] != hostId) fail(Status.IDENTITY)
        return (result["token"] as? String)?.takeIf { Regex("aod_[a-f0-9]{64}").matches(it) }
            ?: fail(Status.UNCERTAIN)
    }

    fun health(token: String) {
        val body = exchange(HEALTH, token)
        val pid = body["pid"] as? Double
        if (body["status"] != "ok" || body["service"] != "agent-orchestrator-daemon" ||
            pid == null || pid % 1 != 0.0
        ) fail(Status.IDENTITY)
    }

    fun execute(host: Host, operation: Operation, previews: Previews? = null,
        original: RandomAccessFile? = null, transfer: JsonTransfer? = null, emit: (Map<String, Any>) -> Unit): Map<String, Any> {
        if (operation.url.newBuilder().encodedPath("/").query(null).build() != url) fail(Status.IDENTITY)
        val approval = operation.approval
        val project = approval?.project
        if (approval != null && (approval.change != null || project != null)) {
            val read = Operation.from(url, "listSessionConversationConfigOptions", mapOf("sessionId" to approval.session))
            val current = Daemon(url, work).use { it.execute(host, read, emit = emit) }
            if (current["status"] != 200) return current
            approval.check(current["body"] as Map<*, *>)
        }
        val verifiedId = verify(host.identity)
        val requestId = java.util.UUID.randomUUID().toString()
        val request = Request.Builder().url(operation.url)
            .header("Authorization", "Bearer ${host.token}")
            .header("X-AO-Expected-Host-ID", host.identity)
            .header("X-Request-Id", requestId)
            .header("Accept", if (operation.stream) "text/event-stream" else "application/json")
        val pin = operation.original
        val preview = operation.preview
        val attachment = operation.attachment
        val origin = preview?.let { ArchiveOrigin(host, operation.url, it) }
        // Artifact history has already been checked on the new connection.
        // Attachments require the reviewed endpoint's current headers too.
        if (origin != null && preview.queue == null) previews?.resume(origin, work)?.let {
            return mapOf("status" to 200, "body" to it, "requestId" to requestId)
        }
        val download = pin != null || preview != null || attachment != null
        if (download) {
            request.header("Accept", "application/octet-stream").header("Accept-Encoding", "identity")
        }
        if (project != null) request.header("X-AO-Project-Policy", "${approval.session}:${project.live}:${project.revision}")
        if (operation.delete) request.delete()
        val update = operation.daemonUpdate
        val post = update?.takeIf { it.isNotEmpty() }?.let { json.toJson(it + ("hostId" to verifiedId)) }
        (post ?: operation.post)?.let {
            request.header("X-AO-Client-Time-Zone", java.util.TimeZone.getDefault().id)
            val body = it.toRequestBody("application/json".toMediaType())
            when {
                operation.patchSettings -> request.patch(body)
                operation.put -> request.put(body)
                else -> request.post(body)
            }
        }
        operation.upload?.let {
            if (operation.reviewerImages) request.header("X-AO-Attachment-Upload", "1")
            request.header("X-AO-Client-Time-Zone", java.util.TimeZone.getDefault().id)
            if (operation.edit) request.put(it) else request.post(it)
        }
        val transport = if (operation.stream) client.newBuilder()
            .callTimeout(0, TimeUnit.SECONDS).readTimeout(35, TimeUnit.SECONDS).build()
        // Bound inactivity, not total download time. Identity probes still
        // have their own short deadlines, and no request is replayed.
        else if (operation.jsonRead || download) client.newBuilder()
            .callTimeout(0, TimeUnit.SECONDS).readTimeout(60, TimeUnit.SECONDS).build()
        // Native history restore can take ten minutes. Hold drains agents sequentially.
        // Keep this below the bridge deadline, with room for the identity probes.
        else if (operation.taskLifecycle) client.newBuilder()
            .callTimeout(11, TimeUnit.MINUTES).readTimeout(11, TimeUnit.MINUTES).build()
        else if (operation.upload != null) {
            val builder = client.newBuilder().callTimeout(120, TimeUnit.SECONDS)
            // Standalone startup delivers the first turn before sending response headers.
            if (operation.standaloneLaunch) builder.readTimeout(120, TimeUnit.SECONDS)
            builder.build()
        } else client
        val call = transport.newCall(request.build())
        work.start(call)
        call.execute().use { response ->
            val status = response.code
            if (status in 300..399) fail(Status.IDENTITY)
            if (status == 204 && operation.noContent)
                return mapOf("status" to status, "body" to emptyMap<String, Any>(), "requestId" to requestId)
            val source = response.body?.source() ?: fail(Status.OFFLINE)
            if (operation.stream && response.isSuccessful) {
                if (response.header("Content-Type")?.substringBefore(';') != "text/event-stream") fail(Status.INCOMPATIBLE)
                readChanges(source, emit)
            }
            if (response.isSuccessful && download) {
                if (status != 200) fail(Status.STALE)
                if (response.header("Content-Range") != null || response.header("Content-Encoding") != null) fail(Status.STALE)
                val hash = pin?.fingerprint ?: preview?.fingerprint
                if (hash != null) {
                    val lengths = response.headers.values("Content-Length")
                    val size = pin?.size ?: requireNotNull(preview).size.toLong()
                    if (response.headers.values("ETag").singleOrNull() != "\"$hash\"" ||
                        lengths.isNotEmpty() && lengths.singleOrNull() != size.toString()) fail(Status.STALE)
                }
                if (origin != null && preview.queue != null) {
                    preview.queue.fingerprint(response.headers, preview.name, preview.size)
                    previews?.resume(origin, work)?.let {
                        return mapOf("status" to 200, "body" to it, "requestId" to requestId)
                    }
                }
                val body = if (attachment != null) {
                    val digest = requireNotNull(attachment.queue).fingerprint(response.headers, attachment.name, attachment.size)
                    // Ownership probes need only the verified headers. The one
                    // transfer into scratch must also match every original byte.
                    if (original != null) verifyDownload(original, checkedSource(source, host.token, work) {}, work,
                        attachment.size.toLong(), digest) { emit(mapOf("received" to it)) }
                    emptyMap()
                } else if (pin != null) {
                    verifyDownload(requireNotNull(original), checkedSource(source, host.token, work) {}, work, pin.size, pin.fingerprint) {
                        emit(mapOf("received" to it))
                    }
                    emptyMap()
                } else requireNotNull(previews).download(requireNotNull(preview), source, work, response.headers, origin) {
                    emit(mapOf("received" to it))
                }
                return mapOf("status" to status, "body" to body, "requestId" to requestId)
            }
            // Decide from decompressed bytes on this connection, including for
            // chunked HTTP. request() leaves the prefix available to the reader.
            val limit = if (operation.largeRead && response.isSuccessful) 3L * 1024 * 1024 else 524288L
            val checked = checkedSource(source, host.token, work) { transfer?.progress() }
            val large = checked.request(limit + 1)
            if (large && !operation.jsonRead) fail(Status.LIMIT)
            val reader = JsonReader.of(checked)
            val body = try {
                // Native policy checks and HTML ownership need the full result.
                // Revocation only needs the code in the error envelope.
                if (large && transfer != null && response.isSuccessful && operation.launchAgent == null && approval == null && update == null)
                    return transfer.stream(reader, host.token, status, requestId)
                val value = if (large && !response.isSuccessful) readErrorEnvelope(reader)
                    else json.fromJson(reader) as? Map<*, *>
                if (reader.peek() == JsonReader.Token.END_DOCUMENT) value else null
            } catch (_: JsonDataException) {
                null
            } catch (_: JsonEncodingException) {
                null
            } catch (_: EOFException) {
                null
            }
            if (body == null && response.isSuccessful)
                fail(if (operation.jsonRead || update != null) Status.MALFORMED else Status.INCOMPATIBLE)
            // Check even oversized statuses before the first chunk reaches the trusted frame.
            if (update != null && response.isSuccessful) {
                if (status != 200) fail(Status.INCOMPATIBLE)
                if (body?.get("hostId") != verifiedId) fail(Status.IDENTITY)
            }
            if (project != null) return mapOf("status" to status, "body" to project.receipt(status, body), "requestId" to requestId)
            if (response.isSuccessful && operation.launchAgent != null)
                checkLaunchModes(operation.launchAgent, requireNotNull(body))
            if (response.isSuccessful && approval != null && approval.change?.containsKey("approvalMode") != true)
                ApprovalScope(approval.session).check(requireNotNull(body))
            return mapOf("status" to status, "body" to (body ?: emptyMap<String, Any>()),
                "requestId" to (body?.get("requestId") as? String ?: requestId))
        }
    }

    private fun exchange(path: String, secret: String? = null): Map<*, *> {
        val request = Request.Builder().url(url.resolve(path)!!)
        if (secret != null) {
            request.header("Authorization", "Bearer $secret")
                .header("X-AO-Expected-Host-ID", hostId ?: fail(Status.IDENTITY))
        }
        if (path == REGISTER) {
            request.post("""{"name":"AO Android","platform":"android"}""".toRequestBody("application/json".toMediaType()))
        }
        val call = client.newCall(request.build())
        work.start(call)
        val fallback = if (path == REGISTER) Status.UNCERTAIN else Status.IDENTITY
        try {
            call.execute().use { response ->
                val status = response.code
                when (status) {
                    in 300..399, 421 -> fail(Status.IDENTITY)
                    403 -> fail(Status.DENIED)
                    429 -> fail(Status.LOCKED)
                    404, 501 -> fail(Status.INCOMPATIBLE)
                    in 500..599 -> fail(if (path == REGISTER) Status.UNCERTAIN else Status.OFFLINE)
                }
                val source = response.body?.source() ?: fail(fallback)
                if (source.request(MAX_BYTES + 1)) fail(fallback)
                val body = try {
                    json.fromJson(source.readUtf8()) as? Map<*, *> ?: fail(fallback)
                } catch (_: com.squareup.moshi.JsonDataException) {
                    fail(fallback)
                } catch (_: com.squareup.moshi.JsonEncodingException) {
                    fail(fallback)
                }
                if (path == HEALTH && secret == null) {
                    if (status != 401 || body["code"] != "BAD_PASSWORD") fail(Status.IDENTITY)
                    return body
                }
                if (status == 401) {
                    if (path == REGISTER) fail(Status.INVALID_CODE)
                    if (path == HEALTH && body["code"] == "DEVICE_REVOKED") fail(Status.REVOKED)
                    fail(Status.DENIED)
                }
                if (status == 409 && body["code"] == "TOO_MANY_DEVICES") fail(Status.LIMIT)
                if (status != 200) fail(fallback)
                return body
            }
        } catch (failure: Failure) {
            throw failure
        } catch (_: SSLException) {
            fail(Status.TLS)
        } catch (_: SecurityException) {
            fail(Status.DENIED)
        } catch (error: IOException) {
            work.check()
            if (error.message?.contains(Regex("EACCES|EPERM|Permission denied")) == true) fail(Status.DENIED)
            fail(if (path == REGISTER && sent) Status.UNCERTAIN else Status.OFFLINE)
        }
    }
}
