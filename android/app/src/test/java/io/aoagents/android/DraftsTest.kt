package io.aoagents.android

import java.io.File
import java.io.IOException
import javax.crypto.KeyGenerator
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

class DraftsTest {
    @get:Rule val temp = TemporaryFolder()
    private val key = KeyGenerator.getInstance("AES").generateKey()
    private val codec = RegistryCipher(key)
    private val a = "a".repeat(36)
    private val b = "b".repeat(36)
    private val west = """["river","river","river","queue/new","1","draft"]"""
    private val east = west.replace("new", "lane-0")
    private val chat = """["river","task","lead","chat/reply","branch","draft"]"""
    private fun field(text: String) = json.toJson(mapOf("text" to text, "start" to 4, "end" to 7))
    private val original = "Bridge clearance at berth 1. ".repeat(2440)
    private val legacy = json.toJson(mapOf("v" to 1, "handle" to a,
        "entries" to listOf(listOf(west, json.fromJson(field(original))))))
    private val receipt = json.toJson(mapOf("v" to 1, "handle" to a,
        "entries" to listOf(listOf(chat.replace("draft", "intentId"), mapOf("id" to "one", "hash" to "reviewed")))))
    private var disk = codec.seal(RegistryState(listOf(
        Host(a, "A", "https://a.invalid", "first", "token", workspace = legacy),
        Host(b, "B", "https://b.invalid", "second", "token"),
    ), a))
    private var full = false
    private var uncertain = false
    private val directory get() = File(temp.root, "drafts")
    private val store = object : HostStore {
        override val draftFiles get() = DraftFiles(directory, key)
        override fun read() = codec.open(disk).also(draftFiles::sweep)
        override fun write(state: RegistryState) {
            if (full) throw IOException()
            disk = codec.seal(state)
            if (uncertain) throw IOException()
        }
    }

    private fun open(registry: HostRegistry, handle: String = a) = json.fromJson(
        registry.draft("""{"v":1,"op":"open","handle":"$handle","id":"1"}"""),
    ) as Map<*, *>

    private fun patch(session: Any?, id: Int, changes: Map<String, String>, migration: String = "", handle: String = a) =
        json.toJson(mapOf("v" to 1, "id" to id.toString(), "handle" to handle, "op" to "patch",
            "session" to session, "changes" to changes, "migration" to migration))

    private val replyFiles = chat.replace("draft", "files")
    private val screenshot = mapOf(
        "id" to "635d4fcc-be70-48b4-b4e2-66259168f186",
        "name" to "Screenshot_2026-12-30-22-21-32-65_fc7dae0525afffca7c529b7395a95e62.jpg",
        "mimeType" to "image/jpeg", "bytes" to 802708,
        "staged" to ".ao/attachments/attachment-1.jpg",
    )
    private val requestId = "0e2a2df9-d283-4eb5-8bc8-52c763eb9734"

    @Test fun stagedReplyKeepsItsClientMessageIdAcrossReopenAndRestart() {
        val registry = HostRegistry(store)
        val session = open(registry)["session"]
        val legacyFiles = json.toJson(listOf(screenshot))
        registry.draft(patch(session, 2, mapOf(replyFiles to legacyFiles)))
        val reopened = open(registry)
        assertEquals(mapOf(replyFiles to legacyFiles), reopened["entries"])

        val bound = json.toJson(listOf(screenshot + ("bound" to requestId)))
        val changes = mapOf(replyFiles to bound)
        val ack = json.fromJson(registry.draft(patch(reopened["session"], 2, changes))) as Map<*, *>
        assertEquals("2", ack["id"])
        assertEquals(reopened["session"], ack["session"])
        assertEquals(a, ack["handle"])
        assertEquals(changes, open(registry)["entries"])
        assertEquals(changes, open(HostRegistry(store))["entries"])
        assertFalse(String(disk).contains(requestId))
        assertTrue(directory.listFiles()!!.none { String(it.readBytes()).contains(requestId) })
    }

    @Test fun acceptsBindingsOnlyOnCompleteLocalStagedChatReferences() {
        val registry = HostRegistry(store)
        val session = open(registry)["session"]
        val local = screenshot - "staged"
        val saved = local - "id" + ("path" to "attachment-" + "a".repeat(64) + ".jpg")
        val bound = screenshot + ("bound" to "Send_1-retry")
        val general = """["","instance","standalone-1","chat/reply","branch","files"]"""
        val other = listOf(replyFiles.replace("chat/", "review/"), replyFiles.replace("chat/reply", "launch/new"),
            """["","first","standalone","standalone/first","1","files"]""", west.replace("draft", "files"))
        val copy = other.associateWith { json.toJson(listOf(local)) } + mapOf(
            other.last() to json.toJson(listOf(saved, local)),
            general to json.toJson(listOf(bound, local + ("id" to "second"))),
        )
        registry.draft(patch(session, 2, copy))
        var sequence = 2
        fun reject(entry: Any, key: String = replyFiles) {
            val changes = mapOf(general to "", key to json.serializeNulls().toJson(listOf(entry)))
            assertThrows(IllegalArgumentException::class.java) { registry.draft(patch(session, ++sequence, changes)) }
        }
        for (key in other + listOf(replyFiles.replace("branch", ""), replyFiles.replace("lead", ""),
            replyFiles.replace("task", ""), replyFiles.replace("reply", "first"))) reject(bound, key)
        for (bad in listOf(null, true, 123, listOf("id"), "", "two words", "id/", "x".repeat(65)))
            reject(bound + ("bound" to bad))
        for (key in listOf("id", "name", "mimeType", "bytes", "staged")) reject(bound - key)
        for (path in listOf("", "content://file", ".ao/attachments/../file", ".ao/attachments/other.jpg",
            ".ao/attachments/attachment-1.jpg/child")) reject(bound + ("staged" to path))
        for (bad in listOf("id" to "", "name" to true, "mimeType" to 1, "bytes" to "10", "bytes" to -1,
            "bytes" to 0.5, "staged" to false, "data" to "inline", "extra" to "value", "path" to "saved"))
            reject(bound + bad)
        reject(saved + ("bound" to requestId))
        assertEquals(copy, open(HostRegistry(store))["entries"])
    }

    @Test fun migratesOnlyAfterCommitAndSurvivesRestartWithLargeSiblingsAndReceipt() {
        var registry = HostRegistry(store)
        val first = open(registry)
        assertTrue(first["workspace"] == legacy)
        val migration = patch(first["session"], 2, mapOf(west to field(original)), receipt)
        full = true
        assertThrows(Failure::class.java) { registry.draft(migration) }
        full = false
        registry = HostRegistry(store)
        assertTrue(registry.selected()!!.workspace == legacy)
        val session = open(registry)["session"]
        registry.draft(patch(session, 2, mapOf(west to field(original)), receipt))
        val other = field(original.replace('1', '2'))
        val escaped = "🔭\"\\\n".repeat(14628)
        assertEquals(102396, escaped.toByteArray().size)
        registry.draft(patch(session, 3, mapOf(east to other, chat to field(escaped))))
        assertFalse(String(disk).contains("Bridge"))
        val records = directory.listFiles()!!
        assertEquals(3, records.size)
        assertTrue(records.none { String(it.readBytes()).contains("Bridge") })
        val saved = registry.selected()!!.drafts
        assertThrows(Exception::class.java) { store.draftFiles.read(b, saved.getValue(west)) }
        full = true
        assertThrows(Failure::class.java) { registry.draft(patch(session, 4, mapOf(east to "", west to field("changed")))) }
        full = false
        registry = HostRegistry(store)
        val restored = open(registry)
        assertTrue(restored["workspace"] == receipt)
        assertTrue(restored["entries"] == mapOf(west to field(original), east to other, chat to field(escaped)))
        assertEquals(3, directory.listFiles()!!.size)
        registry.draft(patch(restored["session"], 2, mapOf(east to "")))
        assertEquals(saved - east, registry.selected()!!.drafts)
        assertEquals(2, directory.listFiles()!!.size)
    }

    @Test fun rejectsStaleWritesAndDeletesAndOnlyErasesTheRetiredPairing() {
        val registry = HostRegistry(store)
        val old = open(registry)["session"]
        val session = open(registry)["session"]
        registry.draft(patch(session, 4, mapOf(west to field("current")), receipt))
        for (request in listOf(
            patch(old, 5, mapOf(west to "")), patch(session, 3, mapOf(west to field("older"))),
            patch(session, 4, mapOf(west to "")), patch(session, 6, mapOf(west to ""), handle = b),
            patch(session, 7, mapOf(west.replace("draft", "consent") to "true")),
        )) assertThrows(IllegalArgumentException::class.java) { registry.draft(request) }
        assertTrue(open(registry)["entries"] == mapOf(west to field("current")))
        val state = store.read()
        store.write(RegistryState(state.hosts, b))
        val other = HostRegistry(store)
        val second = open(other, b)
        assertTrue((second["entries"] as Map<*, *>).isEmpty())
        other.draft(patch(second["session"], 2, mapOf(west to field("other")), handle = b))
        assertEquals(2, directory.listFiles()!!.size)
        other.revoke(state.hosts.first())
        assertEquals(1, directory.listFiles()!!.size)
        assertTrue(open(other, b)["entries"] == mapOf(west to field("other")))
        other.run(Command("forget", b), Work())
        assertEquals(0, directory.listFiles()!!.size)
        assertThrows(IllegalArgumentException::class.java) { open(other) }
    }

    @Test fun unreadableRecordDoesNotPreventOpeningAnIntactPairing() {
        val state = store.read()
        val damaged = store.draftFiles.write(a, field("first"))
        val intact = store.draftFiles.write(b, field("second"))
        val hosts = state.hosts.map {
            it.updated(drafts = mapOf(west to if (it.handle == a) damaged else intact))
        }
        store.write(RegistryState(hosts, a))
        File(directory, damaged.file).writeBytes(ByteArray(32))
        val registry = HostRegistry(store)
        assertThrows(Exception::class.java) { open(registry) }
        val saved = store.read()
        assertEquals(legacy, saved.hosts.first().workspace)
        assertEquals(damaged, saved.hosts.first().drafts[west])
        store.write(RegistryState(saved.hosts, b))
        assertTrue(open(HostRegistry(store), b)["entries"] == mapOf(west to field("second")))
        assertTrue(File(directory, damaged.file).exists())
    }

    @Test fun lostAcknowledgementKeepsTheCommittedFilesAndCorrelatesOnlyThatFailure() {
        val registry = HostRegistry(store)
        val session = open(registry)["session"]
        val message = patch(session, 2, mapOf(west to field(original)), receipt)
        assertEquals("""{"id":"2","error":"STORAGE"}""", draftError(message))
        uncertain = true
        assertThrows(Failure::class.java) { registry.draft(message) }
        val restored = open(HostRegistry(store))
        assertTrue(restored["entries"] == mapOf(west to field(original)))
        assertEquals(receipt, restored["workspace"])
    }

    @Test fun firstMessageAndPendingRequestStayWithTheirStandaloneCreation() {
        val registry = HostRegistry(store)
        val session = open(registry)["session"]
        val key = """["","first","standalone","standalone/first","1","form"]"""
        val value = """{"body":{"clientRequestId":"first","prompt":"Hello"},"ids":[]}"""
        val copy = mapOf(key to value, key.replace("form", "draft") to field("Later edit"))
        registry.draft(patch(session, 2, copy, receipt))
        assertThrows(IllegalArgumentException::class.java) {
            registry.draft(patch(session, 3, mapOf(key to value.replace("first", "second"))))
        }
        assertThrows(IllegalArgumentException::class.java) {
            registry.draft(patch(session, 4, mapOf(key to value.replace("Hello", """Hello","approvalMode":"plan"""))))
        }
        val setting = key.replace("form", "settings")
        assertThrows(IllegalArgumentException::class.java) {
            registry.draft(patch(session, 5, mapOf(setting to """{"approval":{"harness":"codex","mode":true}}""")))
        }
        val choice = """{"approval":{"harness":"codex","mode":"accept-edits"}}"""
        registry.draft(patch(session, 6, mapOf(setting to choice)))
        assertEquals(copy + (setting to choice), open(HostRegistry(store))["entries"])
    }

    @Test fun limitsAndNonReferenceFileDataFailWithoutEvictingThePreviousDraft() {
        val registry = HostRegistry(store)
        val session = open(registry)["session"]
        val file = west.replace("draft", "files")
        val reference = """[{"id":"one","name":"map.md","mimeType":"text/markdown","bytes":42}]"""
        val copy = mapOf(west to field(original), file to reference)
        registry.draft(patch(session, 2, copy, receipt))
        val invalid = reference.replace("42", """42,"data":"unwanted" """)
        assertThrows(IllegalArgumentException::class.java) {
            registry.draft(patch(session, 3, mapOf(west to "", file to invalid)))
        }
        val oversized = west.replace("river", "x".repeat(MAX_WORKSPACE))
        assertThrows(IllegalArgumentException::class.java) {
            registry.draft(patch(session, 4, mapOf(oversized to field("too large"))))
        }
        assertTrue(open(HostRegistry(store))["entries"] == copy)
    }

    @Test fun writeFailurePreservesTheOnlyLegacyCopy() {
        val registry = HostRegistry(store)
        val session = open(registry)["session"]
        assertTrue(directory.createNewFile())
        assertThrows(IOException::class.java) { registry.draft(patch(session, 2, mapOf(west to field(original)), receipt)) }
        assertTrue(store.read().hosts.first().workspace == legacy)
    }
}
