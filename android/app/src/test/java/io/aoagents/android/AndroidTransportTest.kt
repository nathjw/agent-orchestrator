package io.aoagents.android

import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import org.junit.Assert.*
import org.junit.Assume.assumeNotNull
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

class AndroidTransportTest {
    @get:Rule val temp = TemporaryFolder()

    @Test(timeout = 30000) fun authenticatedSecondaryProjectsChangesReopenAndRevocation() {
        val binary = System.getenv("AO_ANDROID_FIXTURE")
        assumeNotNull(binary)
        val daemon = ProcessBuilder(binary, "-test.run=^TestAndroidSecondaryFixture$", "-test.timeout=25s")
            .apply { environment()["AO_ANDROID_TEST_DIR"] = temp.root.absolutePath }.start()
        val input = daemon.inputStream.bufferedReader()
        val output = daemon.outputStream.bufferedWriter()
        fun command(name: String) {
            output.write("$name\n")
            output.flush()
            assertEquals("ok", input.readLine())
        }
        try {
            val address = "http://127.0.0.1:${input.readLine().toInt()}"
            val store = object : HostStore {
                var state = RegistryState()
                override fun read() = state
                override fun write(state: RegistryState) { this.state = state }
            }
            val registry = HostRegistry(store)
            val pairing = temp.root.resolve("pairing")
            registry.run(Command("pair", label = "Lab", address = address, trusted = true), Work(), pairing.readText())
            assertTrue(pairing.delete())
            val host = registry.selected()!!
            assertEquals(Status.ONLINE, host.status)
            val ui = LinkedBlockingQueue<() -> Unit>()
            val replies = mutableListOf<Map<*, *>>()
            DataChannel({ ui.add(it) }, registry::revoke).use { channel ->
                fun send(id: String, op: String) {
                    val msg = mapOf("v" to 1, "handle" to host.handle, "generation" to channel.generation,
                        "id" to id, "op" to op, "args" to emptyMap<String, Any>())
                    channel.receive(ORIGIN, true, json.toJson(msg)) {
                        assertFalse(it.contains(host.token))
                        replies.add(json.fromJson(it) as Map<*, *>)
                    }
                }
                fun next(id: String): Map<*, *> {
                    while (replies.isEmpty()) {
                        val delivery = ui.poll(4, TimeUnit.SECONDS) ?: error("No transport response")
                        delivery()
                    }
                    return replies.removeAt(0).also { assertEquals(id, it["id"]) }
                }
                fun projects(id: String, label: String) {
                    send(id, "listProjects")
                    val result = next(id)
                    assertEquals(200.0, result["status"])
                    val list = (result["body"] as Map<*, *>)["projects"] as List<*>
                    assertEquals(label, (list.single() as Map<*, *>)["name"])
                }
                channel.bind(host)
                send("1", "events")
                assertEquals("0", (next("1")["event"] as Map<*, *>)["seq"])
                projects("2", "Lab 0")
                command("change")
                assertEquals("lab", (next("1")["event"] as Map<*, *>)["projectId"])
                projects("3", "Lab 1")
                send("1", "cancel")
                command("closed")
                command("change")
                channel.bind(host)
                send("4", "events")
                assertEquals("2", (next("4")["event"] as Map<*, *>)["seq"])
                projects("5", "Lab 2")
                command("revoked")
                assertEquals("OFFLINE", next("4")["failure"])
                command("closed")
                send("6", "listProjects")
                assertEquals(401.0, next("6")["status"])
                assertEquals(Status.REVOKED, registry.selected()?.status)
                assertTrue(channel.generation.isEmpty())
            }
            output.close()
            assertTrue(daemon.waitFor(3, TimeUnit.SECONDS))
            assertEquals(0, daemon.exitValue())
        } finally {
            daemon.destroyForcibly()
        }
    }
}
