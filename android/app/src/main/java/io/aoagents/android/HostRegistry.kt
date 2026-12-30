package io.aoagents.android

import java.util.UUID
import java.util.concurrent.Executors

internal class Host(
    val handle: String,
    val label: String,
    val address: String,
    val identity: String,
    val token: String,
    val status: Status = if (token.isEmpty()) Status.REVOKED else Status.STALE,
    val workspace: String = "",
    val drafts: Map<String, DraftRef> = emptyMap(),
) {
    fun updated(
        label: String = this.label,
        address: String = this.address,
        status: Status = this.status,
        workspace: String = this.workspace,
        drafts: Map<String, DraftRef> = this.drafts,
    ): Host {
        val revoked = status == Status.REVOKED
        return Host(handle, label, address, identity, if (revoked) "" else token, status, if (revoked) "" else workspace,
            if (revoked) emptyMap() else drafts)
    }

    fun metadata() = mapOf("handle" to handle, "label" to label, "address" to address, "status" to status.name)
}

// Settings can edit a different pairing from the active workspace.
internal data class HostEditor(val handle: String, val view: String)

internal class RegistryState(val hosts: List<Host> = emptyList(), val active: String = "", editor: HostEditor? = null) {
    val editor = editor?.takeIf { draft -> hosts.any { it.handle == draft.handle && it.token.isNotEmpty() } }
}

internal interface HostStore {
    val draftFiles: DraftFiles? get() = null
    fun read(): RegistryState
    fun write(state: RegistryState)
}

internal class Command(
    val op: String,
    val handle: String = "",
    val label: String = "",
    val address: String = "",
    val trusted: Boolean = false,
    val editor: String = "",
    val workspace: String = "",
) {
    val local get() = op == "checkpoint" || op == "commitCheckpoint" || op == "editor"
}

// Drain prior checkpoints before dispatching a request (including a replacement
// Activity's initial read). Later edits need never wait behind a network call.
internal class RegistryWorker : AutoCloseable {
    private val local = Executors.newSingleThreadExecutor()
    private val requests = Executors.newSingleThreadExecutor()

    fun execute(command: Command, block: () -> Unit) = local.execute {
        if (command.local) block() else requests.execute { block() }
    }

    fun draft(block: () -> Unit) = local.execute(block)

    override fun close() {
        local.shutdownNow()
        requests.shutdownNow()
    }
}

// Never key a cache or operation by a project ID or mutable origin alone.
internal class HostRegistry(private val store: HostStore, private val publish: (Appearance?) -> Unit = {}) {
    @Volatile private var state = store.read()

    private val drafts = DraftChannel()

    @Synchronized fun draft(raw: String): String {
        val host = selected() ?: fail(Status.CANCELLED)
        return drafts.receive(raw, host, checkNotNull(store.draftFiles)) { next ->
            replace(host.handle, saved = false) { next }
        }
    }

    private fun RegistryState.selected() = hosts.find { it.handle == active }
    fun selected() = state.selected()

    private fun RegistryState.appearance(): Appearance {
        val host = selected() ?: return Appearance()
        return if (host.status == Status.REVOKED) Appearance() else Appearance.from(host.handle, host.workspace)
    }

    private var hint = state.appearance().also(publish)

    fun revoke(host: Host) = failed(host, Status.REVOKED)

    @Synchronized private fun failed(host: Host, status: Status) {
        val previous = state
        state = RegistryState(state.hosts.map {
            if (it.handle == host.handle && it.token.isNotEmpty()) it.updated(status = status) else it
        }, state.active, state.editor)
        if (status == Status.REVOKED) persist(state, previous)
    }

    private fun persist(next: RegistryState, previous: RegistryState = state) {
        // Revocation clears the in-memory workspace even when its write
        // fails. The next successful write must also retire the old hint.
        val selected = next.selected()
        val changed = previous.active != next.active || previous.selected()?.workspace !== selected?.workspace
        val appearance = if (changed || selected?.status == Status.REVOKED) next.appearance() else hint
        // A process stop between the two writes must leave either a matching
        // hint or a cache miss. A miss is rebuilt from the encrypted registry.
        if (appearance != hint) publish(null)
        try {
            store.write(next)
        } catch (_: Exception) {
            if (appearance != hint) publish(hint)
            fail(Status.STORAGE)
        }
        if (appearance != hint) {
            hint = appearance
            publish(hint)
        }
        if (previous.active != next.active || next.hosts.none { it.handle == next.active && it.token.isNotEmpty() })
            drafts.reset()
        previous.hosts.forEach { old ->
            val current = next.hosts.find { it.handle == old.handle }?.drafts
            if (current !== old.drafts) old.drafts.forEach { (name, ref) ->
                if (current?.get(name) != ref) store.draftFiles?.remove(ref)
            }
        }
    }

    // Only network-free changes hold this lock. Derive every write from the
    // latest immutable snapshot, including changes made during a probe.
    @Synchronized private fun commit(change: RegistryState.() -> RegistryState) {
        val next = state.change()
        if (next === state) return
        persist(next)
        state = next
    }

    private fun host(handle: String) = state.hosts.firstOrNull { it.handle == handle } ?: fail(Status.CANCELLED)

    private fun replace(handle: String, saved: Boolean, change: (Host) -> Host) = commit {
        val current = host(handle)
        val updated = hosts.map { if (it === current) change(it) else it }
        RegistryState(updated, active, editor?.takeUnless { saved && it.handle == handle })
    }

    private fun pair(command: Command, code: String, work: Work) {
        if (state.hosts.size >= 32) fail(Status.LIMIT)
        val url = destination(command.address, command.trusted)
        val address = url.toString().trimEnd('/')
        if (state.hosts.any { it.address == address }) fail(Status.DUPLICATE)
        val paired = Daemon(url, work).use { daemon ->
            val id = daemon.verify(null)
            if (state.hosts.any { it.identity == id }) fail(Status.DUPLICATE)
            Host(UUID.randomUUID().toString(), command.label, address, id, daemon.register(code))
        }
        // The code is spent. Commit even if the Activity closed during registration.
        commit { RegistryState(hosts + paired, paired.handle, editor) }
        reconnect(paired, work)
    }

    private fun reconnect(host: Host, work: Work, edited: Host = host) {
        if (host.token.isEmpty()) fail(Status.REVOKED)
        val changed = edited.address != host.address
        try {
            Daemon(destination(edited.address, true), work).use { daemon ->
                daemon.verify(host.identity)
                daemon.health(host.token)
            }
            work.check()
            replace(host.handle, saved = changed) { current ->
                if (current.token.isEmpty()) fail(Status.REVOKED)
                current.updated(edited.label, edited.address, Status.ONLINE)
            }
        } catch (failure: Failure) {
            // A failed edit keeps the previous address. Revocation applies to
            // the whole device and takes effect even if storage is unavailable.
            if (failure.status == Status.REVOKED || (!changed && failure.status != Status.CANCELLED)) {
                failed(host, failure.status)
            }
            throw failure
        }
    }

    fun run(command: Command, work: Work, code: String = ""): String {
        val error = try {
            work.check()
            when (command.op) {
                "hosts" -> Unit
                "editor" -> commit {
                    val target = host(command.handle)
                    if (target.token.isEmpty()) fail(Status.CANCELLED)
                    val draft = if (command.editor.isEmpty()) editor?.takeUnless { it.handle == target.handle }
                        else HostEditor(target.handle, command.editor)
                    if (draft == editor) this else RegistryState(hosts, active, draft)
                }
                "checkpoint", "commitCheckpoint" -> commit {
                    val current = host(command.handle)
                    if (current.handle != active || current.token.isEmpty()) fail(Status.CANCELLED)
                    if (current.workspace == command.workspace) this else RegistryState(hosts.map {
                        if (it === current) it.updated(workspace = command.workspace) else it
                    }, active, editor)
                }
                "pair" -> pair(command, code, work)
                "forget" -> commit {
                    val forgotten = host(command.handle)
                    val remaining = hosts - forgotten
                    RegistryState(remaining, if (active == forgotten.handle) remaining.firstOrNull()?.handle.orEmpty() else active, editor)
                }
                "save" -> {
                    val old = host(command.handle)
                    val address = destination(command.address, command.trusted || command.address == old.address)
                        .toString().trimEnd('/')
                    if (address == old.address) {
                        replace(old.handle, saved = true) { it.updated(label = command.label) }
                    } else {
                        if (state.hosts.any { it.address == address }) fail(Status.DUPLICATE)
                        reconnect(old, work, old.updated(command.label, address))
                    }
                }
                "select", "reconnect" -> {
                    val selected = host(command.handle)
                    if (command.op == "select") commit { RegistryState(hosts, selected.handle, editor) }
                    reconnect(selected, work)
                }
                else -> fail(Status.CANCELLED)
            }
            ""
        } catch (failure: Failure) {
            failure.status.name
        }
        if (command.local) return json.toJson(mapOf("error" to error))
        // Only this projection crosses the bridge. No wire responses or exception text.
        val snapshot = state
        val result = mutableMapOf<String, Any>("hosts" to snapshot.hosts.map { it.metadata() }, "active" to snapshot.active, "error" to error)
        // The caller can learn of a committed switch through any response.
        result["workspace"] = snapshot.hosts.find { it.handle == snapshot.active }?.workspace.orEmpty()
        if (command.op == "hosts") snapshot.editor?.let { result["editor"] = it.view }
        return json.toJson(result)
    }
}
