package io.aoagents.android

import okhttp3.HttpUrl
import java.util.Base64

private val segment = Regex("[A-Za-z0-9_-][A-Za-z0-9_.-]{0,127}")
private val creationId = Regex("[A-Za-z0-9_-]{1,64}")

private fun Map<*, *>.text(key: String) = (get(key) as? String) ?: fail(Status.CANCELLED)
private fun Map<*, *>.identifier(key: String) = text(key).also { require(segment.matches(it)) }
private fun Map<*, *>.positive(key: String): Long {
    val n = get(key) as? Double ?: fail(Status.CANCELLED)
    require(n in 1.0..9007199254740991.0 && n % 1 == 0.0)
    return n.toLong()
}

// Only this table can construct a daemon destination. In particular, an
// attachment is content, never a path on the phone or the host.
internal class Operation private constructor(
    val url: HttpUrl,
    val post: String? = null,
    val stream: Boolean = false,
) {
    companion object {
        fun from(origin: HttpUrl, name: String, args: Map<*, *>): Operation {
            fun route(path: String) = origin.newBuilder().addPathSegments("api/v1/$path").build()
            fun fields(vararg keys: String) = require(args.keys == keys.toSet())
            fun queue() = "projects/${args.identifier("projectId")}/work-queue"
            fun item() = "${queue()}/items/${args.identifier("itemId")}"
            return when (name) {
                "listProjects" -> {
                    fields()
                    Operation(route("projects"))
                }
                "listSessions" -> {
                    fields("project", "active", "kind", "limit", "cursor")
                    val project = args.text("project")
                    require(project.isEmpty() || segment.matches(project))
                    val active = args["active"] as? Boolean ?: fail(Status.CANCELLED)
                    val kind = args.text("kind")
                    require(kind == "worker" || kind == "orchestrator")
                    val limit = args.positive("limit")
                    require(limit <= 50)
                    val cursor = args.text("cursor")
                    require(Regex("[A-Za-z0-9_-]{0,1024}").matches(cursor))
                    val url = route("sessions").newBuilder()
                        .addQueryParameter("active", active.toString())
                        .addQueryParameter("kind", kind)
                        .addQueryParameter("limit", limit.toString())
                    if (project.isNotEmpty()) url.addQueryParameter("project", project)
                    if (cursor.isNotEmpty()) url.addQueryParameter("cursor", cursor)
                    Operation(url.build())
                }
                "getSession", "listTaskAgents" -> {
                    fields("sessionId")
                    val suffix = if (name == "listTaskAgents") "/task-agents" else ""
                    Operation(route("sessions/${args.identifier("sessionId")}$suffix"))
                }
                "listTaskGroups" -> {
                    fields("projectId")
                    Operation(route("projects/${args.identifier("projectId")}/task-groups"))
                }
                "events" -> {
                    fields()
                    Operation(route("events").newBuilder().addQueryParameter("after", "latest").build(), stream = true)
                }
                "getProjectWorkQueue" -> {
                    fields("projectId")
                    Operation(route(queue()))
                }
                "getWorkQueueItem" -> {
                    fields("projectId", "itemId")
                    Operation(route(item()))
                }
                "createDraft" -> {
                    fields("projectId", "body")
                    val body = args["body"] as? Map<*, *> ?: fail(Status.CANCELLED)
                    require(body.keys.all { it in setOf("clientRequestId", "title", "prompt", "laneId", "draft", "attachments") })
                    require(body["draft"] == true && creationId.matches(body.text("clientRequestId")))
                    body.identifier("laneId")
                    require(body.text("title").length in 1..120 && body.text("prompt").length in 1..65536)
                    if ("attachments" in body) {
                        val file = (body["attachments"] as? List<*>)?.singleOrNull() as? Map<*, *> ?: fail(Status.CANCELLED)
                        require(file.keys == setOf("name", "mimeType", "data"))
                        file.identifier("name")
                        require(file.text("mimeType") in setOf("text/plain", "image/png", "image/jpeg", "application/pdf"))
                        val data = file.text("data")
                        require(data.length in 1..131072 && Base64.getDecoder().decode(data).size in 1..98304)
                    }
                    Operation(route("${queue()}/items"), json.toJson(body))
                }
                "moveWorkQueueItem" -> {
                    fields("projectId", "itemId", "body")
                    val body = args["body"] as? Map<*, *> ?: fail(Status.CANCELLED)
                    require(body.keys.all { it in setOf("laneId", "revision", "beforeId") })
                    body.identifier("laneId")
                    if ("beforeId" in body) body.identifier("beforeId")
                    val payload = body + ("revision" to body.positive("revision"))
                    Operation(route("${item()}/move"), json.toJson(payload))
                }
                "getSessionArtifactVersion" -> {
                    fields("sessionId", "version", "path")
                    val path = args.text("path")
                    require(path.length in 1..1024 && path.split('/').all { segment.matches(it) })
                    val url = route("sessions/${args.identifier("sessionId")}/artifact-versions/${args.positive("version")}")
                    Operation(url.newBuilder().addQueryParameter("path", path).build())
                }
                else -> fail(Status.CANCELLED)
            }
        }
    }
}
