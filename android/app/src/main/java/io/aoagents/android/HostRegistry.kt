package io.aoagents.android

import java.util.UUID

internal class Host(
    val handle: String,
    val label: String,
    val address: String,
    val identity: String,
    val token: String,
    val status: Status = if (token.isEmpty()) Status.REVOKED else Status.STALE,
) {
    fun updated(label: String = this.label, address: String = this.address, status: Status = this.status) =
        Host(handle, label, address, identity, if (status == Status.REVOKED) "" else token, status)

    fun metadata() = mapOf("handle" to handle, "label" to label, "address" to address, "status" to status.name)
}

internal class RegistryState(val hosts: List<Host> = emptyList(), val active: String = "")

internal interface HostStore {
    fun read(): RegistryState
    fun write(state: RegistryState)
}

internal class Command(
    val op: String,
    val handle: String = "",
    val label: String = "",
    val address: String = "",
    val trusted: Boolean = false,
)

// Owned by one application worker, including across Activity replacements.
// Never key a cache or operation by a project ID or mutable origin alone.
internal class HostRegistry(private val store: HostStore) {
    private var state = store.read()

    private fun persist(next: RegistryState) {
        try {
            store.write(next)
        } catch (_: Exception) {
            fail(Status.STORAGE)
        }
    }

    private fun commit(hosts: List<Host>, active: String = state.active) {
        val next = RegistryState(hosts, active)
        persist(next)
        state = next
    }

    private fun host(handle: String) = state.hosts.firstOrNull { it.handle == handle } ?: fail(Status.CANCELLED)

    private fun replace(host: Host) = commit(state.hosts.map { if (it.handle == host.handle) host else it })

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
        commit(state.hosts + paired, paired.handle)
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
            replace(edited.updated(status = Status.ONLINE))
        } catch (failure: Failure) {
            // A failed edit keeps the previous address. Revocation applies to
            // the whole device and takes effect even if storage is unavailable.
            if (failure.status == Status.REVOKED || (!changed && failure.status != Status.CANCELLED)) {
                state = RegistryState(state.hosts.map {
                    if (it === host) host.updated(status = failure.status) else it
                }, state.active)
                if (failure.status == Status.REVOKED) persist(state)
            }
            throw failure
        }
    }

    fun run(command: Command, work: Work, code: String = ""): String {
        val error = try {
            work.check()
            when (command.op) {
                "hosts" -> Unit
                "pair" -> pair(command, code, work)
                "forget" -> {
                    val forgotten = host(command.handle)
                    val remaining = state.hosts - forgotten
                    commit(remaining, if (state.active == forgotten.handle) remaining.firstOrNull()?.handle.orEmpty() else state.active)
                }
                "save" -> {
                    val old = host(command.handle)
                    val address = destination(command.address, command.trusted || command.address == old.address)
                        .toString().trimEnd('/')
                    val edited = old.updated(command.label, address)
                    if (address == old.address) replace(edited)
                    else {
                        if (state.hosts.any { it.address == address }) fail(Status.DUPLICATE)
                        reconnect(old, work, edited)
                    }
                }
                "select", "reconnect" -> {
                    val selected = host(command.handle)
                    if (command.op == "select") commit(state.hosts, selected.handle)
                    reconnect(selected, work)
                }
                else -> fail(Status.CANCELLED)
            }
            ""
        } catch (failure: Failure) {
            failure.status.name
        }
        // Only this projection crosses the bridge. No wire responses or exception text.
        return json.toJson(mapOf("hosts" to state.hosts.map { it.metadata() }, "active" to state.active, "error" to error))
    }
}
