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
            val metadata = args + mapOf("sequence" to 0.0, "pageLimit" to 12.0, "beforeSequence" to 20.0)
            assertEquals("20", op(metadata).url.queryParameter("beforeSequence"))
            assertEquals("12", op(metadata).url.queryParameter("pageLimit"))
            assertEquals("1", op(metadata + ("sequence" to 1.0)).url.queryParameter("sequence"))
            for (bad in listOf("pageLimit" to 25.0, "beforeSequence" to 0.0, "sequence" to 20.0, "other" to 1.0)) {
                assertThrows(Exception::class.java) { op(metadata + bad) }
            }
            if (name == "Reviewer") assertThrows(Exception::class.java) { op(metadata + ("afterSequence" to 1.0)) }
            for (bad in listOf(key to "../other", "sequence" to 0.0, "offset" to -1.0, "token" to "?", "url" to "/")) {
                assertThrows(Exception::class.java) { op(args + bad) }
            }
        }
    }

    @Test fun decodedBodyAndSerializedEnvelopeFallBackIndependently() {
        MockWebServer().use { server ->
            server.start(java.net.InetAddress.getByName("127.0.0.1"), 0)
            val origin = server.url("/")
            val host = Host("a", "Lab", origin.toString(), "lab", "aod_" + "a".repeat(64), Status.ONLINE)
            val envelope = mapOf("id" to "1", "generation" to "mock", "handle" to "a", "v" to 1)
            fun read(reviewer: Boolean, text: String, stream: Boolean, split: Boolean) {
                val name = if (reviewer) "getReviewerConversation" else "getSessionConversation"
                val owner = if (reviewer) "reviewId" else "sessionId"
                val op = Operation.from(origin, name, mapOf(owner to "task", "limit" to 1.0))
                val raw = """{"messages":[{"text":"$text"}],"requestId":"test"}"""
                server.enqueue(MockResponse().setBody("""{"hostId":"lab","apiVersion":1}"""))
                server.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"BAD_PASSWORD"}"""))
                server.enqueue(MockResponse().setChunkedBody(raw, 8192))
                val parts = mutableListOf<String>()
                val transfer = JsonTransfer {
                    if ("chunk" in it) {
                        assertEquals(parts.size, it["index"])
                        parts.add(it["chunk"] as String)
                        assertTrue(parts.last().length in 1..32768)
                    }
                }
                val response = Daemon(origin, Work()).use { it.execute(host, op, transfer = transfer) {} }
                assertEquals(stream, parts.isNotEmpty())
                val reply = bridgeReply(name, host.token, envelope, response, transfer)
                val terminal = json.fromJson(reply) as Map<*, *>
                assertEquals(split, parts.isNotEmpty())
                if (split) assertEquals(parts.size.toDouble(), terminal["chunks"])
                val encoded = if (split) parts.joinToString("") else reply
                val result = json.fromJson(encoded) as Map<*, *>
                assertEquals("test", result["requestId"])
                assertEquals(200.0, result["status"])
                assertTrue(json.fromJson(raw) == result["body"])
                println("$name decoded=${raw.toByteArray().size} encoded=${encoded.length} chunks=${parts.size}")
            }
            read(false, "ordinary", stream = false, split = false)
            read(false, "🌊".repeat(140000), stream = true, split = true)
            read(true, "x".repeat(3 * 1024 * 1024 + 1), stream = true, split = true)
            // 1.8 MB raw, but JSON-escaping each line separator doubles it beyond the larger bridge budget.
            read(true, "\u2028".repeat(600000), stream = false, split = true)
            assertEquals(12, server.requestCount)
        }
    }
}
