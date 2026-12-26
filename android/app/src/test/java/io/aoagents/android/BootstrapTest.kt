package io.aoagents.android

import org.junit.Assert.*
import org.junit.Test

class BootstrapTest {
    private val tasks = mutableListOf<() -> Unit>()
    private val replies = mutableListOf<String>()
    private var ready = false
    private val bridge = Bootstrap({ tasks.add(it) }, { ready = true })
    private val boot = """{"v":1,"id":"12","op":"bootstrap"}"""

    private fun send(raw: String, origin: String = ORIGIN, main: Boolean = true) {
        bridge.receive(origin, main, raw) { replies.add(it) }
    }

    @Test fun onlyBundleAssetsAndTheEntryDocumentCanLoad() {
        assertEquals("index.html", assetPath(ENTRY, true, "GET"))
        assertEquals("assets/index-a_b.js", assetPath("$ORIGIN/assets/index-a_b.js", false, "GET"))
        assertNull(assetPath(ENTRY, false, "GET"))
        assertNull(assetPath(ENTRY, true, "POST"))
        assertNull(assetPath("$ORIGIN/assets/index-a.js", true, "GET"))
        for (url in listOf(
            "$ENTRY?x", "$ORIGIN.evil/index.html", "file:///android_asset/index.html",
            "content://app/index.html", "javascript:alert(1)", "$ORIGIN/assets/../index.html",
            "$ORIGIN/assets/%2findex-a.js", "$ORIGIN/assets/index-a.js?bad", "$ORIGIN/secret",
        )) {
            assertNull(url, assetPath(url, true, "GET"))
            assertNull(url, assetPath(url, false, "GET"))
        }
    }

    @Test fun rejectsUntrustedSendersWithoutAReply() {
        send(boot, main = false)
        send(boot, "$ORIGIN.evil")
        send(boot, "$ORIGIN:444")
        send(boot, "null")
        assertTrue(tasks.isEmpty() && replies.isEmpty())
    }

    @Test fun startupIsOrderedAndCorrelated() {
        val mounted = """{"id":"13","op":"ready","v":1}"""
        send(mounted)
        assertEquals("""{"v":1,"id":"13","error":"unavailable"}""", replies.single())
        send(boot)
        tasks.removeAt(0)()
        assertEquals("""{"v":1,"id":"12","result":"started"}""", replies.last())
        assertFalse(ready)
        send(mounted)
        tasks.removeAt(0)()
        assertTrue(ready)
        assertEquals("""{"v":1,"id":"13","result":"ready"}""", replies.last())
    }

    @Test fun malformedMessagesAreBoundedAndNeverReflected() {
        for (raw in listOf(
            "", "{", "[]", "null", boot + boot, boot + " ".repeat(512),
            boot.replace("bootstrap", "fetch"), boot.replace("12", "bad-id"),
            boot.replace("\"12\"", "12"), boot.replace(":1,", ":2,"),
            boot.replace(":1,", ":\"1\","), boot.replace(":1,", ":1,\"v\":1,"),
            boot.replace("}", ""","path":"/private"}"""),
        )) {
            send(raw)
            assertEquals(raw, """{"v":1,"error":"invalid"}""", replies.removeAt(0))
        }
        assertTrue(tasks.isEmpty())
    }

    @Test fun invalidHostLabelGetsACorrelatedReplyAndCanBeCorrected() {
        send(boot)
        tasks.removeAt(0)()
        send(boot.replace("bootstrap", "ready"))
        tasks.removeAt(0)()
        val pair = """{"v":1,"id":"3","op":"pair","label":"Home\tLab","address":"host","trusted":true}"""
        send(pair)
        assertEquals("""{"v":1,"id":"3","result":{"error":"LABEL"}}""", replies.last())
        assertTrue(tasks.isEmpty())
        send(pair.replace("\\t", " ").replace("3", "4"))
        assertEquals(1, tasks.size)
    }

    @Test fun rejectsCredentialsAndArbitraryRoutesEvenAfterStartup() {
        send(boot)
        tasks.removeAt(0)()
        send(boot.replace("bootstrap", "ready"))
        tasks.removeAt(0)()
        val pair = """{"v":1,"id":"3","op":"pair","label":"Lab","address":"host","trusted":true}"""
        for (field in listOf("url", "path", "headers", "token", "code", "method")) {
            send(pair.replace("}", ""","$field":"private"}"""))
            assertEquals("""{"v":1,"error":"invalid"}""", replies.last())
            assertTrue(tasks.isEmpty())
        }
        send(pair)
        assertEquals(1, tasks.size)
    }

    @Test fun boundsConcurrencyCancelsAndDropsWorkAfterTeardown() {
        send(boot)
        send(boot.replace("12", "13"))
        assertEquals("""{"v":1,"id":"13","error":"unavailable"}""", replies.single())
        send(boot.replace("bootstrap", "cancel"))
        send(boot)
        tasks.removeAt(0)()
        assertEquals(1, replies.size)
        bridge.close()
        tasks.removeAt(0)()
        send(boot)
        assertTrue(tasks.isEmpty())
        assertEquals(1, replies.size)
    }
}
