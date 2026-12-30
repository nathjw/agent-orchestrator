package io.aoagents.android

internal open class ArtifactPin(
    val project: String, val session: String, val createdAt: String, val id: String,
    val path: String, val version: Long, val size: Long, val fingerprint: String,
    val saved: Boolean = false,
) {
    fun sameVersion(other: ArtifactPin) = project == other.project && session == other.session &&
        createdAt == other.createdAt && id == other.id && path == other.path && version == other.version &&
        size == other.size && fingerprint == other.fingerprint

    fun checkOwner(body: Map<*, *>): Boolean {
        val row = body["session"] as? Map<*, *> ?: fail(Status.STALE)
        val files = row["artifactFiles"] as? List<*> ?: fail(Status.STALE)
        val file = files.filterIsInstance<Map<*, *>>().singleOrNull { it["id"] == id || it["path"] == path }
            ?: fail(Status.STALE)
        // Standalone owners omit projectId on the wire. An explicit invalid value must still fail.
        val ownerProject = if ("projectId" in row) row["projectId"] else ""
        if (row["id"] != session || ownerProject != project || row["createdAt"] != createdAt ||
            file["registered"] != true || file["id"] != id || file["path"] != path) fail(Status.STALE)
        val live = file["sha256"] == fingerprint && file["size"] == size.toDouble()
        if (!saved && !live) fail(Status.STALE)
        return live
    }

    fun checkVersion(body: Map<*, *>): Boolean {
        // Same bytes can be saved twice. Only a deliberate pin may open an older row.
        val rows = body["versions"] as? List<*> ?: fail(Status.STALE)
        val row = rows.filterIsInstance<Map<*, *>>().singleOrNull { it["version"] == version.toDouble() }
            ?: fail(Status.STALE)
        val latest = rows.first() === row
        if (body["path"] != path || !saved && !latest ||
            row["fileFingerprint"] != fingerprint || row["size"] != size.toDouble()) fail(Status.STALE)
        return latest
    }
}
