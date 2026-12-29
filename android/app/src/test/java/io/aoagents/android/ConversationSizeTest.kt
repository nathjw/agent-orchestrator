package io.aoagents.android

import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.*
import org.junit.Test

class ConversationSizeTest {
    @Test fun sectionsAreNarrowOwnerBoundReads() {
        val base = destination("https://example.invalid", false)
        for ((name, key, path) in listOf(Triple("Session", "sessionId", "sessions"), Triple("Reviewer", "reviewId", "reviews"))) {
            val args = mapOf(key to "owner", "sequence" to 2.0, "token" to "a".repeat(64), "offset" to 0.0)
            fun op(input: Map<String, Any>) = Operation.from(base, "get${name}ConversationSection", input)
            val read = op(args)
            assertEquals("/api/v1/$path/owner/conversation/section", read.url.encodedPath)
            assertEquals("0", read.url.queryParameter("offset"))
            assertFalse(read.largeRead)
            for (bad in listOf(key to "../other", "sequence" to 0.0, "offset" to -1.0, "token" to "?", "url" to "/")) {
                assertThrows(Exception::class.java) { op(args + bad) }
            }
        }
    }

    @Test fun decodedBodyAndSerializedEnvelopeHaveIndependentLimits() {
        MockWebServer().use { server ->
            server.start(java.net.InetAddress.getByName("127.0.0.1"), 0)
            val origin = server.url("/")
            val host = Host("a", "Lab", origin.toString(), "lab", "aod_" + "a".repeat(64), Status.ONLINE)
            val envelope = mapOf("id" to "1", "generation" to "mock", "handle" to "a", "v" to 1)
            fun read(reviewer: Boolean, text: String): String {
                val name = if (reviewer) "getReviewerConversation" else "getSessionConversation"
                val owner = if (reviewer) "reviewId" else "sessionId"
                val op = Operation.from(origin, name, mapOf(owner to "task", "limit" to 1.0))
                val raw = """{"messages":[{"text":"$text"}]}"""
                server.enqueue(MockResponse().setBody("""{"hostId":"lab","apiVersion":1}"""))
                server.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"BAD_PASSWORD"}"""))
                server.enqueue(MockResponse().setChunkedBody(raw, 8192))
                val response = Daemon(origin, Work()).use { it.execute(host, op) {} }
                val encoded = json.toJson(envelope + response)
                val result = bridgeReply(name, host.token, envelope, response)
                val type = if ("failure" in (json.fromJson(result) as Map<*, *>)) "LIMIT" else "body"
                println("$name decoded=${raw.toByteArray().size} envelope=${encoded.length} result=$type")
                return type
            }
            for (review in listOf(false, true)) {
                val cap = if (review) 3 * 1024 * 1024 else 524288
                assertEquals(Status.LIMIT, assertThrows(Failure::class.java) { read(review, "x".repeat(cap)) }.status)
                assertEquals("body", read(review, "\u2028".repeat(60000)))
            }
            assertEquals("LIMIT", read(true, "\u2028".repeat(600000)))
        }
    }
}
