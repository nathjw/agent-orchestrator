package io.aoagents.android

import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.util.concurrent.CountDownLatch
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit

class ImageRegionChannelTest {
    @get:Rule val temp = TemporaryFolder()
    private val ui = LinkedBlockingQueue<() -> Unit>()
    private val replies = mutableMapOf<String, Map<*, *>>()
    private val server = MockWebServer()
    private val directory by lazy { temp.newFolder("cache") }
    private var decode = {}

    private fun withSource(test: (DataChannel, Map<String, Any>) -> Unit) {
        server.use {
            server.start(java.net.InetAddress.getByName("127.0.0.1"), 0)
            val host = Host("a", "Lab", server.url("/").toString(), "lab", "aod_" + "a".repeat(64), Status.ONLINE)
            val previews = Previews(Documents(directory)) { _, output, _, _, region ->
                if (region != null) decode()
                output.write(1)
                RasterResult(1, 3600, 2400)
            }
            DataChannel({ ui.add(it) }, {}, previews = previews).use { channel ->
                channel.bind(host)
                val image = scratch(directory).use { file ->
                    file.write(byteArrayOf(-1, -40, -1, 0))
                    previews.render(file, "photo.jpg", 0, Work("1"))
                }
                val token = (image["detail"] as Map<*, *>)["source"] as String
                test(channel, mapOf("source" to token, "top" to 0, "left" to 120,
                    "right" to 900, "bottom" to 450, "sample" to 1))
            }
        }
    }

    private fun DataChannel.send(id: String, op: String, args: Map<String, Any> = emptyMap()) {
        val msg = mapOf("v" to 1, "id" to id, "handle" to "a", "generation" to generation, "op" to op, "args" to args)
        receive(ORIGIN, true, json.toJson(msg)) { replies[id] = json.fromJson(it) as Map<*, *> }
    }

    private fun reply(id: String): Map<*, *> {
        while (id !in replies) {
            val deliver = ui.poll(3, TimeUnit.SECONDS) ?: error("No reply for $id")
            deliver()
        }
        return replies.getValue(id)
    }

    private fun DataChannel.checkRead() {
        server.enqueue(MockResponse().setBody("""{"hostId":"lab","apiVersion":1}"""))
        server.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"BAD_PASSWORD"}"""))
        server.enqueue(MockResponse().setBody("""{"projects":[]}"""))
        send("100", "listProjects")
        assertEquals(200.0, reply("100")["status"])
    }

    @Test fun scratchFailureIsRecoverable() = withSource { channel, args ->
        val binding = channel.generation
        // Open, unlinked source descriptors remain valid without the directory.
        assertTrue(directory.delete())
        channel.send("2", "imageRegion", args)
        assertEquals("FILE_STORAGE", reply("2")["failure"])
        assertEquals(binding, channel.generation)
        channel.checkRead()
        assertTrue(directory.mkdir())
        channel.send("3", "imageRegion", args)
        assertEquals(200.0, reply("3")["status"])
    }

    @Test fun cancelledRegionsLeaveRoomForHostReads() = withSource { channel, args ->
        val started = CountDownLatch(1)
        val release = CountDownLatch(1)
        decode = {
            started.countDown()
            check(release.await(12, TimeUnit.SECONDS))
        }
        try {
            channel.send("2", "imageRegion", args)
            assertTrue(started.await(3, TimeUnit.SECONDS))
            channel.send("2", "cancel")
            for (id in 3..12) {
                channel.send(id.toString(), "imageRegion", args)
                Thread.sleep(140) // Viewer settle interval
                channel.send(id.toString(), "cancel")
            }
            channel.send("13", "imageRegion", args)
            channel.checkRead()
        } finally { release.countDown() }
        assertEquals(200.0, reply("13")["status"])
        assertEquals(setOf("100", "13"), replies.keys)
    }
}
