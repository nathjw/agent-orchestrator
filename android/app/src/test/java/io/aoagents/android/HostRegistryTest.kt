package io.aoagents.android

import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import java.util.concurrent.CountDownLatch
import java.util.concurrent.FutureTask
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import javax.crypto.KeyGenerator
import kotlin.concurrent.thread
import org.junit.After
import org.junit.Assert.*
import org.junit.Test

class HostRegistryTest {
    private val code = "AbCd9876"
    private val token = "aod_" + "b".repeat(64)
    private val desktop = "aod_" + "a".repeat(64)
    private var identity = "h_fixture"
    private var version = 1
    private var primary = false
    private var failHealth = false
    private var revoked = false
    private var registrationStatus = 200
    private var registrations = 0
    private var authenticated = 0
    private var redirected = 0
    private var redirectProbe = false
    private var healthStatus = 200
    private var closeProbe = false
    private var registeredAndroid = false
    private var challengeStatus = 401
    private var barrier: (() -> Unit)? = null
    private val server = MockWebServer().apply {
        dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest) = serve(request)
        }
        start(java.net.InetAddress.getByName("127.0.0.1"), 0)
    }
    private val address = "http://127.0.0.1:${server.port}"
    private val pair = Command("pair", label = "Lab", address = address, trusted = true)
    private val codec = RegistryCipher(KeyGenerator.getInstance("AES").generateKey())
    private var failWrite = false
    private var disk = codec.seal(RegistryState())
    private val store = object : HostStore {
        override fun read() = codec.open(disk)
        override fun write(state: RegistryState) {
            check(!failWrite) { "Disk unavailable" }
            disk = codec.seal(state)
        }
    }
    private var registry = HostRegistry(store)

    @After fun stop() = server.shutdown()

    private fun serve(request: RecordedRequest): MockResponse {
        val auth = request.getHeader("Authorization")
        val expected = request.getHeader("X-AO-Expected-Host-ID")
        val response = MockResponse()
        fun reply(status: Int, body: String = "{}") = response.setResponseCode(status).setBody(body)
        if (auth != null) {
            authenticated++
            if (expected != identity) return reply(421)
        }
        val health = """{"service":"agent-orchestrator-daemon","pid":1,"status":"ok","executablePath":"/private"}"""
        return when (request.method + " " + request.path) {
            "GET /api/v1/identity" -> {
                if (redirectProbe) {
                    response.addHeader("Location", "/unexpected")
                    return reply(302)
                }
                barrier?.invoke()
                if (closeProbe) response.addHeader("Connection", "close")
                reply(200, """{"hostId":"$identity","apiVersion":$version}""")
            }
            "POST /api/v1/remote-host/devices" -> {
                registrations++
                registeredAndroid = request.body.readUtf8().contains(""""platform":"android"""")
                response.addHeader("Location", "/unexpected")
                if (auth != "Bearer $code") return reply(401)
                reply(registrationStatus, """{"hostId":"$identity","token":"$token","code":"TOO_MANY_DEVICES"}""")
            }
            "GET /healthz" -> when {
                primary -> reply(200, health)
                auth == null -> reply(challengeStatus, """{"code":"BAD_PASSWORD"}""")
                auth == "Bearer $desktop" -> reply(200, health)
                revoked -> reply(401, """{"code":"DEVICE_REVOKED"}""")
                failHealth || auth != "Bearer $token" -> reply(503)
                else -> {
                    response.addHeader("Location", "/unexpected")
                    reply(healthStatus, health)
                }
            }
            else -> { redirected++; reply(404) }
        }
    }

    private fun run(command: Command, expected: String = ""): Map<*, *> {
        val wire = registry.run(command, Work(), code)
        for (privateValue in listOf(token, code, identity, "token", "/private", "Authorization")) {
            assertFalse(wire.contains(privateValue))
        }
        val result = json.fromJson(wire) as Map<*, *>
        assertEquals(expected, result["error"])
        return result
    }

    @Test fun commitsBeforeHealthRestoresAndForgetsLastHost() {
        failHealth = true
        val handle = run(pair, "OFFLINE")["active"] as String
        assertTrue(registeredAndroid)
        assertFalse(String(disk).contains(token))
        assertFalse(String(disk).contains(code))
        assertEquals(Status.STALE, store.read().hosts.single().status)
        registry = HostRegistry(store)
        failHealth = false
        val host = (run(Command("reconnect", handle))["hosts"] as List<*>).single() as Map<*, *>
        assertEquals(setOf("label", "address", "status", "handle"), host.keys)
        assertEquals("ONLINE", host["status"])
        run(Command("save", handle, "Renamed", address))
        assertEquals("Renamed", store.read().hosts.single().label)
        assertEquals(1, registrations)
        assertEquals("", run(Command("forget", handle))["active"])
        registry = HostRegistry(store)
        run(Command("reconnect", handle), "CANCELLED")
        assertTrue(store.read().hosts.isEmpty())
        assertNotEquals(handle, run(pair)["active"])
    }

    @Test fun wrongIdentityAddressChangeAndDuplicatesStopBeforeAuthentication() {
        val handle = run(pair)["active"] as String
        val alias = address.replace("127.0.0.1", "localhost")
        val before = authenticated
        run(pair, "DUPLICATE")
        run(Command("pair", label = "Alias", address = alias, trusted = true), "DUPLICATE")
        identity = "h_different"
        run(Command("reconnect", handle), "IDENTITY")
        run(Command("save", handle, "Change", alias, true), "IDENTITY")
        assertEquals(address, store.read().hosts.single().address)
        assertEquals(before, authenticated)
        identity = "h_fixture"
        run(Command("save", handle, "Change", alias, true))
        assertEquals(alias, store.read().hosts.single().address)
    }

    @Test fun rejectsIncompatiblePrimaryAndStaleConnection() {
        version = 2
        run(pair, "INCOMPATIBLE")
        version = 1
        primary = true
        run(pair, "IDENTITY")
        primary = false
        closeProbe = true
        run(pair, "IDENTITY")
        assertEquals(0, authenticated)
    }

    @Test fun phoneRevocationDoesNotInvalidateDesktopOrKeepTrying() {
        val handle = run(pair)["active"] as String
        revoked = true
        run(Command("reconnect", handle), "REVOKED")
        assertTrue(store.read().hosts.single().token.isEmpty())
        val count = authenticated
        registry = HostRegistry(store)
        run(Command("reconnect", handle), "REVOKED")
        assertEquals(count, authenticated)
        Daemon(destination(address, true), Work()).use {
            it.verify(identity)
            it.health(desktop)
        }
    }

    @Test fun revokedPairingCanBeRenamedLocallyWithoutRestoringAccess() {
        val handle = run(pair)["active"] as String
        run(Command("checkpoint", handle, workspace = "private draft"))
        registry.revoke(registry.selected()!!)
        val before = authenticated
        run(Command("save", handle, "Retired", address))
        assertEquals("Retired", registry.selected()?.label)
        registry = HostRegistry(store)
        val restored = registry.selected()!!
        assertEquals("Retired", restored.label)
        assertEquals(Status.REVOKED, restored.status)
        assertTrue(restored.token.isEmpty() && restored.workspace.isEmpty())
        run(Command("reconnect", handle), "REVOKED")
        assertEquals(before, authenticated)
    }

    @Test fun successfulProbeCannotUndoConcurrentRevocation() {
        val handle = run(pair)["active"] as String
        barrier = { registry.revoke(registry.selected()!!) }
        run(Command("reconnect", handle), "REVOKED")
        assertEquals(Status.REVOKED, registry.selected()?.status)
        assertTrue(store.read().hosts.single().token.isEmpty())
    }

    @Test fun revocationSurvivesStorageFailureInMemory() {
        val handle = run(pair)["active"] as String
        failWrite = true
        revoked = true
        val reconnect = Command("reconnect", handle)
        val result = run(reconnect, "STORAGE")
        val metadata = (result["hosts"] as List<*>).single() as Map<*, *>
        assertEquals("REVOKED", metadata["status"])
        val count = authenticated
        run(reconnect, "REVOKED")
        assertEquals(count, authenticated)
    }

    @Test fun explicitRetryAfterDenialNoRedirectOrCodeReplay() {
        challengeStatus = 403
        run(pair, "DENIED")
        challengeStatus = 429
        run(pair, "LOCKED")
        assertEquals(0, registrations)
        challengeStatus = 401
        for ((status, error) in listOf(307 to "IDENTITY", 401 to "INVALID_CODE", 409 to "LIMIT", 503 to "UNCERTAIN")) {
            registrationStatus = status
            run(pair, error)
        }
        assertEquals(4, registrations)
        assertEquals(0, redirected)
        registrationStatus = 200
        run(pair)
    }

    @Test fun savedTokensNeverFollowRedirects() {
        val handle = run(pair)["active"] as String
        val before = authenticated
        redirectProbe = true
        run(Command("reconnect", handle), "IDENTITY")
        assertEquals(before, authenticated)
        redirectProbe = false
        healthStatus = 307
        run(Command("reconnect", handle), "IDENTITY")
        assertEquals(before + 1, authenticated)
        assertEquals(0, redirected)
    }

    private fun lightWorkspace(handle: String) = json.toJson(mapOf("v" to 1, "handle" to handle, "entries" to listOf(
        listOf("""["",null,null,null,null,"theme"]""", "light"),
        listOf("""["",null,null,null,null,"compact"]""", false),
    )))

    @Test fun heldRegistryReadCannotBlockLaunchOrLaunchTwice() = checkLaunch(deadlineFirst = true)

    @Test fun promptRegistryReadUsesSavedAppearanceBeforeDeadline() = checkLaunch(deadlineFirst = false)

    private fun checkLaunch(deadlineFirst: Boolean) {
        val entered = CountDownLatch(1)
        val release = CountDownLatch(1)
        val held = object : HostStore by store {
            override fun read(): RegistryState {
                entered.countDown()
                check(release.await(5, TimeUnit.SECONDS))
                return store.read()
            }
        }
        val main = LinkedBlockingQueue<Runnable>()
        var deadline: Runnable? = null
        val launches = mutableListOf<Appearance>()
        var hint = Appearance()
        val handle = run(pair)["active"] as String
        run(Command("checkpoint", handle, workspace = lightWorkspace(handle)))
        RegistryWorker().use { worker ->
            worker.loadAppearance({ main.add(it) }, { task, delay ->
                assertEquals(2_000L, delay)
                deadline = task
            }, read = { HostRegistry(held) { hint = checkNotNull(it) } }) { launches.add(hint) }
            try {
                assertTrue(entered.await(3, TimeUnit.SECONDS))
                assertTrue(launches.isEmpty())
                if (deadlineFirst) {
                    checkNotNull(deadline).run()
                    assertEquals(listOf(Appearance()), launches)
                }
            } finally {
                release.countDown()
            }
            checkNotNull(main.poll(3, TimeUnit.SECONDS)).run()
            assertEquals(Appearance(light = true, compact = false), hint)
            val expected = if (deadlineFirst) Appearance() else hint
            assertEquals(listOf(expected), launches)
            if (!deadlineFirst) checkNotNull(deadline).run()
            assertEquals(listOf(expected), launches)
        }
    }

    @Test fun renameCommitsDefaultHintAfterFailedRevocation() {
        val handle = run(pair)["active"] as String
        run(Command("checkpoint", handle, workspace = lightWorkspace(handle)))
        val hints = mutableListOf<Appearance?>()
        registry = HostRegistry(store) { hints.add(it) }
        val saved = Appearance(light = true, compact = false)
        failWrite = true
        revoked = true
        run(Command("reconnect", handle), "STORAGE")
        assertEquals(Status.REVOKED, registry.selected()?.status)
        assertEquals(listOf(saved, null, saved), hints)

        failWrite = false
        run(Command("save", handle, "Retired", address))
        assertEquals(Status.REVOKED, store.read().hosts.single().status)
        assertEquals(listOf(saved, null, saved, null, Appearance()), hints)
    }

    @Test fun launchHintFollowsOnlyTheCommittedActivePairing() {
        val first = run(pair)["active"] as String
        val workspace = lightWorkspace(first)
        run(Command("checkpoint", first, workspace = workspace))
        val hints = mutableListOf<Appearance?>()
        registry = HostRegistry(store) { hints.add(it) }
        val saved = Appearance(light = true, compact = false)
        assertEquals(saved, hints.single())
        failWrite = true
        run(Command("checkpoint", first, workspace = ""), "STORAGE")
        failWrite = false
        assertEquals(listOf(saved, null, saved), hints)

        identity = "h_other"
        val alias = address.replace("127.0.0.1", "localhost")
        val second = run(Command("pair", label = "Other", address = alias, trusted = true))["active"] as String
        assertEquals(Appearance(), hints.last())
        run(Command("checkpoint", second, workspace = workspace))
        assertEquals(Appearance(), hints.last())
        identity = "h_fixture"
        run(Command("select", first))
        assertEquals(saved, hints.last())
        run(Command("forget", first))
        assertEquals(Appearance(), hints.last())
        run(Command("commitCheckpoint", second, workspace = workspace.replace(first, second)))
        assertEquals(saved, hints.last())
        registry.revoke(registry.selected()!!)
        assertEquals(Appearance(), hints.last())
    }

    @Test fun anotherHostHasAnIndependentHandleAndSelection() {
        val first = run(pair)["active"] as String
        identity = "h_other"
        val alias = address.replace("127.0.0.1", "localhost")
        val second = run(Command("pair", label = "Another", address = alias, trusted = true))["active"] as String
        assertNotEquals(first, second)
        identity = "h_fixture"
        run(Command("select", first))
        registry = HostRegistry(store)
        assertEquals(first, run(Command("hosts"))["active"])
        assertEquals(second, run(Command("forget", first))["active"])
        run(Command("reconnect", first), "CANCELLED")
    }

    @Test fun stalledReconnectAllowsDurableEditsAndMergesLatestWorkspace() = stalledReconnect(false)

    @Test fun revocationStillClearsEditsMadeDuringTheProbe() = stalledReconnect(true)

    private fun stalledReconnect(revokeDuringProbe: Boolean) {
        val handle = run(pair)["active"] as String
        revoked = revokeDuringProbe
        val entered = CountDownLatch(1)
        val release = CountDownLatch(1)
        barrier = {
            entered.countDown()
            release.await(8, TimeUnit.SECONDS)
        }
        val draft = Command("editor", handle, editor = """{"page":"$handle","label":"Mid-edit"}""")
        fun verifyColdStart() {
            val restored = HostRegistry(store).run(Command("hosts"), Work())
            val snapshot = json.fromJson(restored) as Map<*, *>
            assertEquals(draft.editor, snapshot["editor"])
            assertEquals("Mid-sentence", snapshot["workspace"])
        }
        RegistryWorker().use { worker ->
            fun submit(command: Command, expected: String = "") = FutureTask { run(command, expected) }.also { task ->
                worker.execute(command) { task.run() }
            }
            val reconnect = submit(Command("reconnect", handle), if (revokeDuringProbe) "REVOKED" else "")
            try {
                assertTrue(entered.await(3, TimeUnit.SECONDS))
                submit(draft).get(2, TimeUnit.SECONDS)
                submit(Command("checkpoint", handle, workspace = "Mid-sentence")).get(2, TimeUnit.SECONDS)
                verifyColdStart()
            } finally {
                release.countDown()
            }
            reconnect.get(3, TimeUnit.SECONDS)
            if (revokeDuringProbe) {
                val state = store.read()
                assertNull(state.editor)
                assertEquals("", state.hosts.single().workspace)
            } else verifyColdStart()
        }
    }

    @Test fun cancellationClosesOutstandingProbe() {
        val entered = CountDownLatch(1)
        val release = CountDownLatch(1)
        barrier = {
            entered.countDown()
            release.await(5, TimeUnit.SECONDS)
        }
        val work = Work()
        val worker = thread { registry.run(pair, work, code) }
        assertTrue(entered.await(3, TimeUnit.SECONDS))
        work.cancel()
        worker.join(2000)
        release.countDown()
        assertFalse(worker.isAlive)
        assertEquals(0, authenticated)
    }

    @Test fun rejectsAmbiguousAddressesAndRequiresExplicitCleartextConsent() {
        for (raw in listOf("file:///host", "https://user@host", "https://host?q", "https://host/#",
            "https://host/shutdown", "https://host/../", "http://host%2Fpath", "http://host\\@other")) {
            assertThrows(Failure::class.java) { destination(raw, true) }
        }
        assertThrows(Failure::class.java) { destination("host:3011", false) }
        assertEquals("http://[::1]:3011/", destination("[::1]:3011", true).toString())
        assertEquals("https://vpn.example/", destination("https://vpn.example", false).toString())
    }

    @Test fun workspaceIsEncryptedBoundToPairingAndNotRestoredAfterForgetOrRevocation() {
        val first = run(pair)["active"] as String
        val text = "Draft sentence ".repeat(5000)
        val checkpoint = Command("checkpoint", first, workspace = text)
        run(Command("commitCheckpoint", first, workspace = text))
        assertFalse(String(disk).contains("Draft sentence"))
        registry = HostRegistry(store)
        assertTrue(run(Command("hosts"))["workspace"] == text)
        assertTrue(run(Command("reconnect", first))["workspace"] == text)
        failWrite = true
        run(Command("checkpoint", first, workspace = "different"), "STORAGE")
        run(Command("commitCheckpoint", first, workspace = "launch"), "STORAGE")
        registry = HostRegistry(store)
        failWrite = false
        assertTrue(run(Command("hosts"))["workspace"] == text)
        identity = "h_other"
        val alias = address.replace("127.0.0.1", "localhost")
        val second = run(Command("pair", label = "Other", address = alias, trusted = true))["active"] as String
        assertEquals("", run(Command("hosts"))["workspace"])
        run(checkpoint, "CANCELLED")
        run(Command("checkpoint", second, workspace = "other"))
        // A stale caller still thinks first is active after losing the selection reply.
        identity = "h_fixture"
        val recovered = run(Command("reconnect", first))
        assertEquals(second, recovered["active"])
        assertEquals("other", recovered["workspace"])
        identity = "h_other"
        revoked = true
        run(Command("reconnect", second), "REVOKED")
        assertEquals("", store.read().hosts.last().workspace)
        run(Command("checkpoint", second, workspace = "late"), "CANCELLED")
        assertTrue(run(Command("forget", second))["workspace"] == text)
        run(Command("forget", first))
        registry = HostRegistry(store)
        run(checkpoint, "CANCELLED")
        assertEquals("", run(Command("hosts"))["workspace"])
    }

    @Test fun editorFollowsTheEditedHandleAndClearsOnDiscardSaveRevocationOrForget() {
        val first = run(pair)["active"] as String
        identity = "h_other"
        val alias = address.replace("127.0.0.1", "localhost")
        val second = run(Command("pair", label = "Other", address = alias, trusted = true))["active"] as String
        val draft = Command("editor", first, editor = """{"page":"$first","label":"Independent edit"}""")
        run(draft)
        assertFalse(String(disk).contains("Independent edit"))
        registry = HostRegistry(store)
        assertEquals(draft.editor, run(Command("hosts"))["editor"])
        run(Command("reconnect", second))
        assertEquals(first, store.read().editor?.handle)
        run(Command("editor", first))
        assertNull(store.read().editor)
        run(draft)
        run(Command("save", first, "Saved", address))
        assertNull(store.read().editor)
        run(draft)
        run(Command("forget", first))
        assertNull(store.read().editor)
        run(draft, "CANCELLED")
        run(Command("editor", second, editor = "local"))
        revoked = true
        run(Command("reconnect", second), "REVOKED")
        assertNull(store.read().editor)
    }
}
