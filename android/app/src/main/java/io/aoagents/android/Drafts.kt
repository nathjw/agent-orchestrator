package io.aoagents.android

import java.io.File
import java.io.FileOutputStream
import java.util.UUID
import javax.crypto.Cipher
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

// JSON escaping can expand a 100 KiB brief sixfold, before bridge quoting.
internal const val MAX_PATCH = 2 * 1024 * 1024
internal const val MAX_DRAFTS = 4 * 1024 * 1024
internal const val MAX_FIELDS = 4096
internal data class DraftRef(val file: String, val size: Int)

// Immutable ciphertext. The encrypted registry is the only commit point, including
// when replacing a v1 workspace. Unreferenced files are swept on startup too.
internal class DraftFiles(private val directory: File, private val key: SecretKey) {
    private fun cipher(mode: Int, host: String, file: String, bytes: ByteArray? = null): Cipher {
        return Cipher.getInstance("AES/GCM/NoPadding").apply {
            if (bytes == null) init(mode, key) else init(mode, key, GCMParameterSpec(128, bytes, 0, 12))
            updateAAD("ao.drafts.v1/$host/$file".toByteArray())
        }
    }

    fun write(host: String, value: String): DraftRef {
        val id = UUID.randomUUID().toString()
        val cipher = cipher(Cipher.ENCRYPT_MODE, host, id)
        check(cipher.iv.size == 12)
        val bytes = cipher.iv + cipher.doFinal(value.toByteArray())
        directory.mkdirs()
        val file = File(directory, id)
        check(file.createNewFile())
        try {
            FileOutputStream(file).use {
                it.write(bytes)
                it.fd.sync()
            }
            check(file.readBytes().contentEquals(bytes))
            return DraftRef(id, value.length)
        } catch (failure: Exception) {
            file.delete()
            throw failure
        }
    }

    fun read(host: String, ref: DraftRef): String {
        val file = File(directory, ref.file)
        check(file.length() in 28L..(ref.size * 4L + 28))
        val bytes = file.readBytes()
        return cipher(Cipher.DECRYPT_MODE, host, ref.file, bytes)
            .doFinal(bytes, 12, bytes.size - 12).decodeToString().also { check(it.length == ref.size) }
    }

    fun remove(ref: DraftRef) { File(directory, ref.file).delete() }

    fun sweep(state: RegistryState) {
        val keep = state.hosts.flatMap { it.drafts.values }.mapTo(mutableSetOf()) { it.file }
        directory.listFiles()?.forEach { if (it.name !in keep) it.delete() }
    }
}

private val fields = setOf("draft", "title", "files", "form", "settings", "changed", "quote", "answers",
    "choice", "notes", "edits", "new", "Title-range", "Title · optional-range", "Max cost · USD-range")

// Only the numeric correlation id is echoed, never input or an exception.
private val draftId = Regex("""^[{]"v":1,"id":"([1-9][0-9]{0,15})","handle":""")
internal fun draftError(raw: String): String {
    val id = draftId.find(raw.take(64))?.groupValues?.get(1).orEmpty()
    return """{"id":"$id","error":"STORAGE"}"""
}

private val referenceKeys = setOf("id", "name", "mimeType", "bytes", "path", "staged")
private val boundKeys = referenceKeys - "path" + "bound"
// Same direct workspace references as isStagedAttachmentPath in the composer.
private val stagedPath = Regex("""\.ao/attachments/(?:attachment|image)-[A-Za-z0-9][A-Za-z0-9._-]*""")

private fun reference(entry: Any?, parts: List<*>): Boolean {
    if (entry !is Map<*, *> || entry["bytes"] !is Number) return false
    if ("bound" !in entry) {
        return (entry["id"] is String || entry["path"] is String) &&
            entry.all { (key, value) -> key in referenceKeys && (key == "bytes" || value is String) }
    }
    // Only an existing conversation stages local documents. General Chat
    // uses the same reply scope with an empty project.
    if (parts[3] != "chat/reply" || entry.keys != boundKeys ||
        listOf(1, 2, 4).any { (parts[it] as? String).isNullOrBlank() }) return false
    val bytes = (entry["bytes"] as Number).toDouble()
    return creationId.matches(entry["bound"] as? String ?: return false) &&
        creationId.matches(entry["id"] as? String ?: return false) &&
        stagedPath.matches(entry["staged"] as? String ?: return false) &&
        !(entry["name"] as? String).isNullOrBlank() && !(entry["mimeType"] as? String).isNullOrBlank() &&
        bytes in 1.0..FILE_LIMIT.toDouble() && bytes % 1 == 0.0
}

private fun field(name: String, value: String): Boolean {
    val parts = json.fromJson(name) as? List<*> ?: return false
    if (parts.size != 6 || parts.first() !is String || parts.any { it != null && it !is String } ||
        parts.last() !in fields) return false
    val form = parts[3] as? String
    if (parts.lastOrNull() == "settings" && value.isNotEmpty() &&
        (form == "standalone/first" || form?.startsWith("launch/") == true)) {
        val settings = json.fromJson(value) as? Map<*, *> ?: return false
        if ("approval" in settings && !validApprovalPick(settings["approval"])) return false
    }
    if (form == "standalone/first") {
        val id = parts[1] as? String ?: return false
        if (!creationId.matches(id) || parts[0] != "" || parts[2] != "standalone" || parts.getOrNull(4) != "1") return false
        if (parts.last() == "form" && value.isNotEmpty()) {
            val request = json.fromJson(value) as? Map<*, *> ?: return false
            val body = request["body"] as? Map<*, *> ?: return false
            if (body["clientRequestId"] != id || !validLaunchApproval(body)) return false
        }
    }
    if (parts.lastOrNull() == "files" && value.isNotEmpty()) {
        val entries = json.fromJson(value) as? List<*> ?: return false
        if (entries.size > 8 || entries.any { !reference(it, parts) }) return false
    }
    return true
}

// Confined to the registry worker. Only the latest opened frame may mutate
// this pairing. Sequence numbers fence stale updates, including deletions.
internal class DraftChannel {
    private var session = ""
    private var last = 0L
    private var canMigrate = false

    fun reset() { session = "" }

    fun receive(raw: String, host: Host, files: DraftFiles, commit: (Host) -> Unit): String {
        require(raw.length <= MAX_PATCH && host.token.isNotEmpty())
        val message = json.fromJson(raw) as Map<*, *>
        val id = (message["id"] as String).toLong()
        require(id > 0 && message["v"] == 1.0 && message["handle"] == host.handle)
        val response = mutableMapOf<String, Any>("v" to 1, "id" to id.toString(), "handle" to host.handle)
        when (message["op"]) {
            "open" -> {
                require(message.keys == setOf("v", "id", "op", "handle"))
                val entries = host.drafts.mapValues { files.read(host.handle, it.value) }
                session = UUID.randomUUID().toString()
                last = id
                canMigrate = host.drafts.isEmpty()
                response["workspace"] = host.workspace
                response["entries"] = entries
            }
            "patch" -> {
                require(message.keys == setOf("v", "id", "op", "handle", "session", "changes", "migration"))
                require(session.isNotEmpty() && message["session"] == session && id > last)
                last = id
                val migration = message["migration"] as String
                require(migration.length <= MAX_WORKSPACE && (migration.isEmpty() || canMigrate))
                val changes = message["changes"] as Map<*, *>
                require(changes.size <= MAX_FIELDS)
                val next = host.drafts.toMutableMap()
                val created = mutableListOf<DraftRef>()
                try {
                    for ((name, value) in changes) {
                        require(name is String && value is String && field(name, value))
                        if (value.isEmpty()) next.remove(name)
                        else next[name] = files.write(host.handle, value).also { created.add(it) }
                    }
                    require(next.size <= MAX_FIELDS && next.entries.sumOf { it.key.length + it.value.size } <= MAX_DRAFTS)
                    require(next.keys.sumOf { it.length } <= MAX_WORKSPACE * 2)
                } catch (failure: Exception) {
                    created.forEach(files::remove)
                    throw failure
                }
                // Once commit starts a read-back error can mean either revision
                // is durable. Never unlink either copy on an uncertain result.
                commit(host.updated(workspace = migration.ifEmpty { host.workspace }, drafts = next))
                if (migration.isEmpty()) canMigrate = false
            }
            else -> error("Invalid operation")
        }
        response["session"] = session
        return json.toJson(response)
    }
}
