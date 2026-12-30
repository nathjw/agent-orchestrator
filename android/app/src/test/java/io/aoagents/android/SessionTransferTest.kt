package io.aoagents.android

import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.SocketPolicy
import okio.Buffer
import okio.GzipSink
import okio.buffer
import org.junit.After
import org.junit.Assert.*
import org.junit.Before
import org.junit.Test
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit

class SessionTransferTest {
    private val server = MockWebServer()
    private val ui = LinkedBlockingQueue<() -> Unit>()
    private val replies = ArrayDeque<Map<*, *>>()
    private var revoked: Host? = null
    private val channel = DataChannel({ ui.add(it) }, { revoked = it })
    private lateinit var host: Host
    private val list = mapOf("project" to "lab", "active" to true, "kind" to "worker", "limit" to 40, "cursor" to "")
    private val inventory by lazy {
        (1..1380).joinToString(",", "[", "]") {
            """{"id":"file-$it","path":"survey/report-$it.html","name":"report-$it.html","kind":"html","size":321,"sha256":"${"a".repeat(64)}","rawUrl":"https://example.invalid/${"route/".repeat(36)}$it"}"""
        }
    }
    private val page get() = """{"sessions":[{"id":"lab-1","artifactFiles":$inventory}],"nextCursor":"more"}"""

    @Before fun start() {
        server.start(java.net.InetAddress.getByName("127.0.0.1"), 0)
        host = Host("a", "Lab", server.url("/").toString(), "lab", "aod_" + "a".repeat(64), Status.ONLINE)
        channel.bind(host)
    }

    @After fun close() {
        channel.close()
        server.close()
    }

    private fun send(id: String, op: String, args: Map<String, Any>, generation: String = channel.generation) {
        val msg = mapOf("v" to 1, "handle" to host.handle, "generation" to generation,
            "id" to id, "op" to op, "args" to args)
        channel.receive(ORIGIN, true, json.toJson(msg)) {
            assertFalse(it.contains(host.token))
            assertTrue(it.length <= 262144)
            replies.add(json.fromJson(it) as Map<*, *>)
        }
    }

    private fun request(id: String, response: MockResponse, op: String = "listSessions", args: Map<String, Any> = list) {
        server.enqueue(MockResponse().setBody("""{"hostId":"lab","apiVersion":1}"""))
        server.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"BAD_PASSWORD"}"""))
        server.enqueue(response)
        send(id, op, args)
    }

    private fun next(id: String): Map<*, *> {
        while (replies.isEmpty()) (ui.poll(12, TimeUnit.SECONDS) ?: error("Missing bridge reply"))()
        return replies.removeFirst().also { assertEquals(id, it["id"]) }
    }

    private fun receive(id: String, slow: Boolean = false): Map<*, *> {
        val parts = StringBuilder()
        var count = 0
        var progress = false
        while (true) {
            val reply = next(id)
            if (reply["progress"] == true) {
                progress = true
                continue
            }
            val part = reply["chunk"] as? String
            if (part == null) {
                if (slow) assertTrue(progress)
                if ("chunks" !in reply) return reply
                assertEquals(count.toDouble(), reply["chunks"])
                assertTrue(count > 1)
                return json.fromJson(parts.toString()) as Map<*, *>
            }
            assertEquals(count.toDouble(), reply["index"])
            assertTrue(part.length in 1..32768)
            parts.append(part)
            assertFalse(parts.contains(host.token))
            send(id, "ack", mapOf("index" to count++))
        }
    }

    @Test fun largeTaskAndQueueReadsReachTheirLastRowWithoutReplay() {
        for ((index, operation) in listOf("listSessions", "getProjectWorkQueue").withIndex()) {
            val tasks = index == 0
            val key = if (tasks) "sessions" else "items"
            val rows = (1..40).joinToString(",") {
                val detail = if (tasks) "summary" else "prompt"
                """{"id":"lab-$it","$detail":"${"🌊".repeat(21000)}-end-$it"}"""
            }
            val raw = """{"$key":[$rows]}"""
            assertTrue(raw.toByteArray().size > 3 * 1024 * 1024)
            val id = (index + 1).toString()
            request(id, MockResponse().setChunkedBody(raw, 8191), operation, if (tasks) list else mapOf("projectId" to "lab"))
            val body = receive(id)["body"] as Map<*, *>
            val last = (body[key] as List<*>).last() as Map<*, *>
            assertEquals("lab-40", last["id"])
            assertTrue((last[if (tasks) "summary" else "prompt"] as String).endsWith("-end-40"))
        }
        assertEquals(6, server.requestCount)
    }

    @Test fun slowCompressedLegacyPagesAndDetailStayOnOneVerifiedTransactionEach() {
        val compressed = Buffer()
        GzipSink(compressed).buffer().use { it.writeUtf8(page) }
        println("legacy list: decoded=${page.toByteArray().size} gzip=${compressed.size}")
        assertTrue(page.length > 524288 && compressed.size < 524288)
        request("1", MockResponse().setHeader("Content-Encoding", "gzip").setBody(compressed)
            .setBodyDelay(9, TimeUnit.SECONDS))
        assertTrue(receive("1", slow = true)["body"] == json.fromJson(page))
        val later = """{"sessions":[{"id":"lab-2","artifactFiles":$inventory}]}"""
        request("2", MockResponse().setChunkedBody(later, 8192), args = list + ("cursor" to "more"))
        assertTrue(receive("2")["body"] == json.fromJson(later))
        val detail = """{"session":{"id":"lab-2","artifactFiles":$inventory}}"""
        request("3", MockResponse().setBody(detail), "getSession", mapOf("sessionId" to "lab-2"))
        assertTrue(receive("3")["body"] == json.fromJson(detail))
        assertEquals(9, server.requestCount)
        repeat(3) { index ->
            repeat(2) { assertNull(server.takeRequest().getHeader("Authorization")) }
            val read = server.takeRequest()
            assertEquals("GET", read.method)
            assertEquals(2, read.sequenceNumber)
            if (index == 1) assertEquals("more", read.requestUrl!!.queryParameter("cursor"))
        }
    }

    @Test fun cancellationAndRebindingRetireUnacknowledgedChunks() {
        for (id in listOf("1", "2")) {
            request(id, MockResponse().setBody(page))
            assertEquals(0.0, next(id)["index"])
            val old = channel.generation
            send(id, "ack", mapOf("index" to 1))
            if (id == "1") send(id, "cancel", emptyMap()) else channel.bind(host)
            send(id, "ack", mapOf("index" to 0), old)
        }
        request("3", MockResponse().setBody("""{"sessions":[]}"""))
        assertEquals(200.0, next("3")["status"])
        assertEquals(9, server.requestCount)
    }

    @Test fun smallHttpReadExpandsPastOrdinaryBridgeBudget() {
        // Generic numbers become Doubles when Moshi writes the bridge reply.
        val raw = """{"sessions":[],"values":[${"1e6,".repeat(119999)}1e6]}"""
        val encoded = json.toJson(json.fromJson(raw))
        println("ordinary expansion: decoded=${raw.length} encoded=${encoded.length}")
        assertTrue(raw.length < 524288 && encoded.length > 1100000)
        request("1", MockResponse().setBody(raw))
        val result = receive("1")
        assertEquals(200.0, result["status"])
        assertEquals(120000, ((result["body"] as Map<*, *>)["values"] as List<*>).size)
        assertEquals(3, server.requestCount)
    }

    @Test fun failedReadDoesNotPublishPartialSuccessOrBypassNativeChecks() {
        request("1", MockResponse().setSocketPolicy(SocketPolicy.DISCONNECT_DURING_RESPONSE_BODY)
            .setBody("""{"first":$page,"second":$page}"""))
        assertEquals("OFFLINE", receive("1")["failure"])
        request("2", MockResponse().setBody("""{"extra":$page,"agents":[{"agent":"other","modes":["auto"]}]}"""),
            "listChatPermissionModes", mapOf("agents" to "codex"))
        assertEquals("INCOMPATIBLE", next("2")["failure"])
        assertEquals(6, server.requestCount)
    }

    @Test fun compressedErrorsKeepOnlyTheEnvelopeAndRevokeBeforeDelivery() {
        for ((status, code) in listOf(403 to "DENIED", 500 to "UNAVAILABLE", 401 to "DEVICE_REVOKED")) {
            val id = status.toString()
            val message = if (status == 500) "x".repeat(600000) else "Check access"
            val error = """{"details":{"files":$inventory},"error":"blocked","message":"$message","code":"$code","requestId":"trace-$id"}"""
            val compressed = Buffer()
            GzipSink(compressed).buffer().use { it.writeUtf8(error) }
            println("error $status: decoded=${error.length} gzip=${compressed.size}")
            assertTrue(error.length > 524288 && compressed.size < 524288)
            request(id, MockResponse().setResponseCode(status).setHeader("Content-Encoding", "gzip").setBody(compressed))
            // The very first reply must be the error, without chunking details or waiting for an ack.
            val reply = next(id)
            assertEquals(status.toDouble(), reply["status"])
            assertEquals("trace-$id", reply["requestId"])
            val body = reply["body"] as Map<*, *>
            assertEquals(code, body["code"])
            assertEquals("blocked", body["error"])
            assertEquals("trace-$id", body["requestId"])
            assertFalse("details" in body)
            if (status == 500) assertFalse("message" in body) else assertEquals(message, body["message"])
            if (status == 401) {
                assertSame(host, revoked)
                assertEquals("", channel.generation)
            } else {
                assertNull(revoked)
                assertNotEquals("", channel.generation)
            }
        }
        assertEquals(9, server.requestCount)
    }

    @Test fun malformedLargeErrorsCannotRevokeOrReflectCredentials() {
        val start = """{"details":{"files":$inventory"""
        request("1", MockResponse().setResponseCode(401).setBody(start + ""","bad":},"code":"DEVICE_REVOKED"}"""))
        assertNoRevocation("1")
        request("2", MockResponse().setResponseCode(401).setBody(start + """},"code":"DENIED","code":"DEVICE_REVOKED"}"""))
        assertNoRevocation("2")
        val escaped = "\\u0061" + host.token.drop(1)
        request("3", MockResponse().setResponseCode(403).setBody(start + """},"message":"$escaped"}"""))
        assertEquals("IDENTITY", next("3")["failure"])

        val binding = channel.generation
        fun revocation(ending: String) =
            """{"message":"${ending.padStart(600000, 'x')}","code":"DEVICE_REVOKED"}"""
        for ((index, invalid) in listOf("\\q", "\\u12g4", "\\u123", "\n").withIndex()) {
            val id = (index + 4).toString()
            request(id, MockResponse().setResponseCode(401).setBody(revocation(invalid)))
            assertNoRevocation(id)
            assertEquals(binding, channel.generation)
        }
        // A valid discarded message, including a literal backslash before q,
        // must still allow native revocation when the code follows it.
        val valid = """\\q\"\/\b\f\n\r\t\u00e9"""
        request("8", MockResponse().setResponseCode(401).setChunkedBody(revocation(valid), 4093))
        assertEquals(401.0, next("8")["status"])
        assertSame(host, revoked)
        assertEquals("", channel.generation)
    }

    private fun assertNoRevocation(id: String) {
        val reply = next(id)
        assertEquals(401.0, reply["status"])
        assertNull(revoked)
        assertNotEquals("", channel.generation)
        assertTrue((reply["body"] as Map<*, *>).isEmpty())
    }

    @Test fun rejectsReflectedSecretsAndBadJsonWithoutMaskingAccessErrors() {
        val prefix = """{"sessions":[{"artifactFiles":$inventory}],"extra":"""
        val escaped = "\\u0061" + host.token.drop(1)
        request("1", MockResponse().setChunkedBody(prefix + "\"$escaped\"}", 4096))
        assertEquals("IDENTITY", receive("1")["failure"])
        request("2", MockResponse().setBody(prefix + "true}{}"))
        assertEquals("MALFORMED", receive("2")["failure"])
        request("3", MockResponse().setBody(prefix + "1,\"extra\":2}"))
        assertEquals("MALFORMED", receive("3")["failure"])
        request("4", MockResponse().setResponseCode(403).setBody("""{"code":"DENIED","requestId":"test"}"""))
        val denied = receive("4")
        assertEquals(403.0, denied["status"])
        assertEquals("test", denied["requestId"])
        request("5", MockResponse().setResponseCode(401).setBody("""{"code":"DEVICE_REVOKED"}"""))
        assertEquals(401.0, receive("5")["status"])
        assertSame(host, revoked)
        assertEquals("", channel.generation)
        assertEquals(15, server.requestCount)
    }
}
