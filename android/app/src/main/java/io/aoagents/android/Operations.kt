package io.aoagents.android

import okhttp3.HttpUrl
import java.util.Base64

private val segment = Regex("[A-Za-z0-9_-][A-Za-z0-9_.-]{0,127}")
internal val creationId = Regex("[A-Za-z0-9_-]{1,64}")

private fun String.isHtmlArtifact() = endsWith(".html", ignoreCase = true) || endsWith(".htm", ignoreCase = true)

private fun Map<*, *>.text(key: String) = (get(key) as? String) ?: fail(Status.CANCELLED)
private fun Map<*, *>.artifactPath() = text("path").also { path ->
    require(path.length in 1..1024 && path.split('/').all {
        it.isNotBlank() && it != "." && it != ".." && it.none { c -> c.isISOControl() || c == '\\' }
    })
}
private fun Map<*, *>.ownerProject() = text("projectId").also { require(it.isEmpty() || segment.matches(it)) }
private fun Map<*, *>.identifier(key: String) = text(key).also { require(segment.matches(it)) }
private fun Map<*, *>.positive(key: String) = integer(key, 1.0)
private fun Map<*, *>.integer(key: String, minimum: Double): Long {
    val n = get(key) as? Double ?: fail(Status.CANCELLED)
    require(n in minimum..9007199254740991.0 && n % 1 == 0.0)
    return n.toLong()
}

private fun Map<*, *>.laneSettings(): Map<*, *> {
    val label = text("name")
    require(label.isNotBlank() && label == label.trim() &&
        label.codePointCount(0, label.length) <= 60 && label.none { it.isISOControl() })
    val limit = positive("maxConcurrency")
    require(limit <= 100)
    return this + ("maxConcurrency" to limit)
}

private val approvalModes = setOf("default", "accept-edits", "auto", "bypass-permissions")
private val providerPermissions = mapOf(
    "claude-code" to mapOf("manual" to "default", "default" to "default", "acceptEdits" to "accept-edits",
        "auto" to "auto", "bypassPermissions" to "bypass-permissions"),
    "opencode-v2" to mapOf("ao-default" to "default", "ao-accept-edits" to "accept-edits",
        "ao-auto" to "auto", "ao-bypass" to "bypass-permissions")
)

private val revisionKey = Regex("[a-f0-9]{64}")
private val policyRoles = setOf("shared", "worker", "orchestrator")

internal data class ProjectPolicy(val id: String, val revision: String, val live: String,
    val harness: String, val mode: String) {
    // Even successful project mutations return the entire project. Reconcile
    // from the scoped catalog instead. Preserve only the revocation signal.
    fun receipt(status: Int, body: Map<*, *>?): Map<String, String> {
        if (status in 200..299 && (status != 200 || (body?.get("project") as? Map<*, *>)?.get("id") != id))
            fail(Status.INCOMPATIBLE)
        return if (status == 401 && body?.get("code") == "DEVICE_REVOKED") mapOf("code" to "DEVICE_REVOKED") else emptyMap()
    }
}

internal data class ApprovalScope(val session: String, val change: Map<*, *>? = null, val project: ProjectPolicy? = null) {
    // The original settings route on older daemons ignores unknown fields
    // and clears omitted ones. Require a fresh scoped catalog before PATCH.
    fun check(body: Map<*, *>) {
        val policy = body["approvalPolicy"] as? Map<*, *> ?: fail(Status.INCOMPATIBLE)
        val options = body["options"] as? List<*> ?: fail(Status.INCOMPATIBLE)
        val modes = policy["approvalModes"] as? List<*> ?: fail(Status.INCOMPATIBLE)
        if (policy["sessionId"] != session || (policy["conversationId"] as? String).isNullOrBlank() ||
            policy["harness"] !in chatAgents || modes.any { it !in approvalModes } ||
            !revisionKey.matches(policy["revision"] as? String ?: "") || options.size > 1) fail(Status.INCOMPATIBLE)
        val choices = if (options.isEmpty()) emptyList() else {
            val option = options.single() as? Map<*, *> ?: fail(Status.INCOMPATIBLE)
            val allowed = providerPermissions[policy["harness"]] ?: fail(Status.INCOMPATIBLE)
            val rows = option["choices"] as? List<*> ?: fail(Status.INCOMPATIBLE)
            if (option["id"] != "mode" || option["type"] != "select" || option["category"] == "model" || rows.isEmpty() ||
                rows.any { it !is Map<*, *> || it["permissionMode"] !in modes ||
                    allowed[it["value"]] != it["permissionMode"] }) fail(Status.INCOMPATIBLE)
            val offered = rows.map { (it as Map<*, *>)["value"] }
            if (offered.distinct().size != offered.size) fail(Status.INCOMPATIBLE)
            val current = option["currentValue"]
            if ((change != null || project != null) && (current !in offered || allowed[current] != policy["approvalMode"])) fail(Status.STALE)
            offered
        }
        val saved = policy["project"] as? Map<*, *>
        if ("project" in policy && (saved == null || saved.keys.any { it !in policyRoles && it !in setOf("projectId", "name", "revision") } ||
            !segment.matches(saved["projectId"] as? String ?: "") || saved["projectId"] == "__standalone__" ||
            (saved["name"] as? String).isNullOrBlank() || !revisionKey.matches(saved["revision"] as? String ?: "") ||
            policyRoles.any { it in saved && saved[it] !in approvalModes })) fail(Status.INCOMPATIBLE)
        if (project != null && (saved == null || saved["projectId"] != project.id || saved["revision"] != project.revision ||
            policy["revision"] != project.live || policy["harness"] != project.harness || policy["providerBusy"] != false ||
            policy["approvalMode"] != project.mode || project.mode !in modes ||
            (policy["approvalModeLimits"] as? Map<*, *>)?.get("confirmationRequired") == true)) fail(Status.STALE)
        if (change == null) return
        if (policy["revision"] != change["approvalRevision"] || policy["providerBusy"] != false ||
            policy["approvalMode"] !in modes || (if (choices.isEmpty()) change["approvalMode"] !in modes
                else change["value"] !in choices)) fail(Status.STALE)
    }
}

private val taskKinds = setOf("implementation", "planning")
private val chatAgents = setOf("codex", "claude-code", "opencode-v2", "deepseek-harness", "grok")

private fun Map<*, *>.workflowRef() = text("workflowRef").also {
    require(it.length in 3..256 && it.matches(Regex("[^\\s@]+@[1-9][0-9]*")))
}

private val chatStrings = mapOf("displayName" to 100, "accountId" to 128, "expectedDefaultAccountId" to 128,
    "model" to 256, "effort" to 32)

internal fun validLaunchApproval(body: Map<*, *>): Boolean =
    ("approvalMode" !in body || body["approvalMode"] in approvalModes) &&
    ("expectedApprovalMode" !in body || body["expectedApprovalMode"] in approvalModes &&
        ("approvalMode" !in body || body["approvalMode"] == body["expectedApprovalMode"]))

internal fun validApprovalPick(value: Any?) = value is Map<*, *> && value.keys == setOf("harness", "mode") &&
    value["harness"] in chatAgents && value["mode"] in approvalModes

internal fun checkLaunchModes(agent: String, body: Map<*, *>) {
    val rows = body["agents"] as? List<*> ?: fail(Status.INCOMPATIBLE)
    if ("launchApprovalCheck" in body && body["launchApprovalCheck"] !is Boolean) fail(Status.INCOMPATIBLE)
    if (rows.isEmpty()) return // Readiness is still pending.
    val row = rows.singleOrNull() as? Map<*, *> ?: fail(Status.INCOMPATIBLE)
    val modes = row["modes"] as? List<*> ?: fail(Status.INCOMPATIBLE)
    if (row["agent"] != agent || modes.isEmpty() || modes.any { it !in approvalModes } ||
        modes.distinct().size != modes.size) fail(Status.INCOMPATIBLE)
}

private fun validCheckpointName(file: String) =
    file.matches(Regex("[a-zA-Z0-9][a-zA-Z0-9_.-]{0,89}[.](json|txt|md|csv|yaml|yml|jsonl)")) &&
        ".." !in file && !Regex("(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])[.]").containsMatchIn(file)

// Only scheduled Chat workers cross this bridge. A state change is
// intentionally a separate patch so a pause survives credential removal.
// The host supplies opaque scopes. Only decimal workflow IDs and Linear
// label UUIDs can select a child. No provider endpoint crosses the bridge.
private const val linearSource = "linear.issue.label.added"
private const val uuidPattern = "[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}"
private val linearId = Regex(uuidPattern)
private val linearScope = Regex("[a-f0-9]{64}[.]$uuidPattern")

private fun linearValue(field: Any?, input: Any?, sample: Boolean): Map<*, *> {
    val value = input as? Map<*, *> ?: fail(Status.CANCELLED)
    require(value.size == 1)
    when (field) {
        "priority" -> return mapOf("integer" to value.integer("integer", 0.0).also { require(it <= 4) })
        "teamId", "statusId" -> require(linearId.matches(value.text("text")))
        "labelId", "issueId" -> require(sample && linearId.matches(value.text("text")))
        "issueKey" -> require(sample && Regex("[A-Z0-9]{1,32}-[1-9][0-9]{0,18}").matches(value.text("text")))
        else -> fail(Status.CANCELLED)
    }
    return value
}

private const val workflowSource = "github.workflow.completed"
private const val issueSource = "github.issue.opened"
private const val pullSource = "github.pull_request.opened"
private val repositoryScope = Regex("[a-f0-9]{64}")
private val workflowScope = Regex("[a-f0-9]{64}[.][1-9][0-9]{0,18}")

private fun workflowValue(field: Any?, input: Any?, sample: Boolean): Map<*, *> {
    val value = input as? Map<*, *> ?: fail(Status.CANCELLED)
    require(value.size == 1)
    if (sample && field == "attempt") return mapOf("integer" to value.positive("integer"))
    require(field in setOf("conclusion", "branch", "event") ||
        sample && field in setOf("workflowId", "runId", "headSha", "createdAt", "startedAt", "updatedAt"))
    require(value.text("text").toByteArray().size in 1..4096)
    return value
}

private const val mergeSource = "ao.pr.merged"
private val mergeScope = Regex("[a-z0-9.-]+(:[0-9]+)?(/[a-z0-9_.-]+){2,}")
private val mergeFields = setOf("targetBranch", "repository", "prNumber", "mergeCommit", "prLink",
    "title", "action", "stackLayer", "attribution", "automationOrigin")

private fun localEventValue(source: Any?, field: Any?, input: Any?): Map<*, *> {
    val value = input as? Map<*, *> ?: fail(Status.CANCELLED)
    require(value.size == 1)
    if (source == mergeSource) require(field in mergeFields)
    else require(field !in mergeFields || field == "automationOrigin")
    when (field) {
        "epoch", "prNumber", "stackLayer" -> return mapOf("integer" to value.integer("integer", -9007199254740991.0))
        "automationOrigin" -> require(value["boolean"] is Boolean)
        "targetBranch", "repository", "mergeCommit", "prLink", "title", "action", "attribution",
        "projectId", "taskId", "taskType", "outcome", "completionReason", "taskLink" ->
            require(value.text("text").toByteArray().size <= 4096)
        else -> fail(Status.CANCELLED)
    }
    return value
}

private fun eventValue(source: Any?, field: Any?, input: Any?, sample: Boolean): Map<*, *> {
    if (source == workflowSource) return workflowValue(field, input, sample)
    if (source == "ao.task.completed" || source == mergeSource) return localEventValue(source, field, input)
    require(source == issueSource || source == pullSource)
    val value = input as? Map<*, *> ?: fail(Status.CANCELLED)
    require(value.size == 1)
    when {
        sample && field == "number" -> return mapOf("integer" to value.positive("integer"))
        source == pullSource && field == "draft" -> require(value["boolean"] is Boolean)
        field == "authorType" || source == issueSource && field == "label" ||
            source == pullSource && field == "baseBranch" || sample && field in setOf("kind", "action") -> {
            val text = value.text("text")
            require(text.toByteArray().size in 1..4096 && (sample || text.none { it.isISOControl() }))
        }
        else -> fail(Status.CANCELLED)
    }
    return value
}

private fun eventTrigger(input: Any?): Map<*, *> {
    val trigger = input as? Map<*, *> ?: fail(Status.CANCELLED)
    val keys = setOf("kind", "source", "permission", "scope", "match")
    require(trigger.keys == keys || trigger.keys == keys + "filters")
    require(trigger["kind"] == "event")
    val source = trigger["source"]
    val scope = trigger.text("scope")
    when (source) {
        linearSource -> require(trigger["permission"] == "automation.linear.read" && linearScope.matches(scope) && trigger["match"] == "all")
        workflowSource -> require(trigger["permission"] == "automation.github-actions.read" && workflowScope.matches(scope))
        issueSource -> require(trigger["permission"] == "automation.github-issues.read" && repositoryScope.matches(scope))
        pullSource -> require(trigger["permission"] == "automation.github-pulls.read" && repositoryScope.matches(scope))
        mergeSource -> {
            require(trigger["permission"] == "automation.pr-merges.read")
            require(scope.length <= 128 && mergeScope.matches(scope) && scope.split('/').none { it == "." || it == ".." })
        }
        "ao.task.completed" -> {
            require(trigger["permission"] == "automation.task-completions.read")
            trigger.identifier("scope")
        }
        else -> fail(Status.CANCELLED)
    }
    val filters = if ("filters" in trigger) trigger["filters"] as? List<*> ?: fail(Status.CANCELLED) else emptyList<Any>()
    require(filters.size <= 32 && (trigger["match"] == "all" || trigger["match"] == "any" && filters.isNotEmpty()))
    if ("filters" !in trigger) return trigger
    val linearFields = mutableSetOf<Any?>()
    return trigger + ("filters" to filters.map {
        val rule = it as? Map<*, *> ?: fail(Status.CANCELLED)
        require(rule.keys == setOf("field", "operator", "value"))
        require(rule["operator"] == "equals" || rule["operator"] == "differs")
        val value = if (source == linearSource) {
            require(rule["operator"] == "equals" && linearFields.add(rule["field"]))
            linearValue(rule["field"], rule["value"], false)
        } else eventValue(source, rule["field"], rule["value"], false)
        rule + ("value" to value)
    })
}

private fun eventPreview(body: Map<*, *>): String {
    val keys = setOf("trigger", "samples")
    require(body.keys == keys || body.keys == keys + "automationId")
    if ("automationId" in body) body.identifier("automationId")
    val trigger = eventTrigger(body["trigger"])
    val samples = body["samples"] as? List<*> ?: fail(Status.CANCELLED)
    require(samples.size in 1..50)
    val checked = samples.map {
        val sample = it as? Map<*, *> ?: fail(Status.CANCELLED)
        val names = setOf("id", "occurredAt", "fields")
        require(sample.keys == names || sample.keys == names + "origin")
        require(sample.text("id").toByteArray().size in 1..256 && sample.text("id").isNotBlank())
        require(sample.text("occurredAt").length in 1..64)
        if ("origin" in sample) {
            val origin = sample["origin"] as? List<*> ?: fail(Status.CANCELLED)
            require(origin.size <= 9 && origin.all { id -> id is String && segment.matches(id) })
        }
        val fields = sample["fields"] as? Map<*, *> ?: fail(Status.CANCELLED)
        val values = fields.mapValues { (key, value) ->
            if (trigger["source"] == linearSource) linearValue(key, value, true)
            else eventValue(trigger["source"], key, value, true)
        }
        if (trigger["source"] in setOf(workflowSource, issueSource, pullSource)) require("origin" !in sample)
        if (trigger["source"] == workflowSource) {
            require(values["workflowId"]?.get("text") == trigger.text("scope").substringAfter('.'))
        }
        if (trigger["source"] == mergeSource) require(values["repository"]?.get("text") == trigger["scope"])
        if (trigger["source"] == linearSource) {
            require("origin" !in sample && ("labelId" !in values || values["labelId"]?.get("text") == trigger.text("scope").substringAfter('.')))
            require('/' in sample.text("id") && sample.text("id").substringBefore('/') == values["issueId"]?.get("text") &&
                linearId.matches(sample.text("id").substringAfter('/')))
        }
        require("projectId" !in values || values["projectId"]?.get("text") == trigger["scope"])
        sample + ("fields" to values)
    }
    return json.toJson(body + ("trigger" to trigger) + ("samples" to checked)).also { require(it.toByteArray().size <= 65536) }
}

private fun draftGrant(body: Map<*, *>): Map<*, *> {
    val grant = body["draftGrant"] as Map<*, *>
    val fields = setOf("hostId", "projectId", "laneId", "maxDrafts", "expiresAt", "lead")
    require(grant.keys == fields || grant.keys == fields + "markPending" && grant["markPending"] is Boolean)
    grant.identifier("hostId")
    val project = grant.identifier("projectId")
    require(body["target"] == "standalone" || body["target"] == "worktree" && body["projectId"] == project)
    require(Regex("[a-zA-Z0-9_-]{1,96}").matches(grant.text("laneId")))
    val limit = grant.positive("maxDrafts")
    require(limit <= 10)
    val expiry = grant.text("expiresAt")
    require(expiry.length <= 40)
    java.time.Instant.parse(expiry)
    val lead = grant["lead"] as Map<*, *>
    require(lead.keys == setOf("agent", "agentConfig") && lead["agent"] in chatAgents)
    val config = lead["agentConfig"] as Map<*, *>
    require("useMemories" !in config && ("model" in config || "mode" in config))
    checkConfig(config)
    require(config.values.all { it is String && it.isNotBlank() && it == it.trim() && it.none { c -> c.isISOControl() } })
    return grant + ("maxDrafts" to limit)
}

private fun automationBody(name: String, body: Map<*, *>): String {
    val preview = name == "previewAutomation"
    val patch = name == "updateAutomation"
    val fields = mutableSetOf<String>()
    fun bounded(key: String, limit: Int) {
        fields.add(key)
        val value = body.text(key)
        require(value.isNotBlank() && value.length <= limit && value.none { it.isISOControl() })
    }
    var payload = body
    if (!patch || "target" in body) {
        require(!patch || "enabled" !in body)
        fields.add("target")
        if (body["target"] == "worktree") {
            fields.add("projectId")
            body.identifier("projectId")
        } else require(body["target"] == "standalone")
    }
    if (preview) {
        fields.add("count")
        val count = body.positive("count")
        require(count <= 16)
        payload = body + ("count" to count)
        if ("automationId" in body) {
            fields.add("automationId")
            body.identifier("automationId")
        }
    } else {
        fields.add("requestId")
        require(creationId.matches(body.text("requestId")))
        if (patch) {
            fields.add("expectedRevision")
            payload = body + ("expectedRevision" to body.positive("expectedRevision"))
            if ("enabled" !in body && "confirmCheckpointGeneration" in body) {
                fields.add("confirmCheckpointGeneration")
                payload = payload + ("confirmCheckpointGeneration" to body.integer("confirmCheckpointGeneration", 0.0))
            }
        } else {
            fields.add("kind")
            require(body["kind"] == "worker")
        }
        if (!patch || "enabled" in body) {
            fields.add("enabled")
            require(body["enabled"] is Boolean)
        }
    }
    // The request ID and revision have already been validated. Only this
    // exact change may drop the grant without supplying a worker profile.
    if (patch && body.keys == setOf("requestId", "expectedRevision", "revokeDraftGrant")) {
        require(body["revokeDraftGrant"] == true)
        fields.add("revokeDraftGrant")
    } else if (!patch || "enabled" !in body) {
        for (key in listOf("continueConversation", "compactAfterSuccess")) {
            if (key in body) {
                fields.add(key)
                require(body[key] is Boolean)
            }
        }
        if (patch && "continueConversation" in body) require("confirmCheckpointGeneration" in body)
        if (body["compactAfterSuccess"] == true) {
            // A partial edit may inherit continuation from the saved definition.
            require(body["continueConversation"] == true ||
                "continueConversation" !in body && (patch || preview && "automationId" in body))
        }
        if ("draftGrant" in body) {
            fields.add("draftGrant")
            payload = payload + ("draftGrant" to draftGrant(body))
        } else if ("revokeDraftGrant" in body) {
            require((patch || preview && "automationId" in body) && body["revokeDraftGrant"] == true)
            fields.add("revokeDraftGrant")
        }
        if ("checkpointName" in body) {
            fields.add("checkpointName")
            val file = body.text("checkpointName")
            require(file.isEmpty() && (patch || preview && "automationId" in body) ||
                validCheckpointName(file))
            if (patch) require("confirmCheckpointGeneration" in body)
        }
        fields.add("harness")
        require(body["harness"] in chatAgents)
        fields.add("approvalMode")
        // Mirror the daemon's unattended ceiling even for a stale WebView.
        val mode = body["approvalMode"]
        require(when (body["harness"]) {
            "codex" -> mode == "default"
            "deepseek-harness" -> mode == "auto" || mode == "bypass-permissions"
            "claude-code" -> mode == "bypass-permissions"
            else -> false
        })
        fields.addAll(listOf("useMemories", "memoryScope"))
        require(body["useMemories"] is Boolean)
        if (body["useMemories"] == true) {
            require(body["harness"] != "claude-code" && (body["memoryScope"] == "host" ||
                body["target"] == "worktree" && body["memoryScope"] == "project"))
        } else require(body["memoryScope"] == "")
        for ((key, limit) in mapOf("model" to 256, "accountId" to 128, "effort" to 32)) {
            if (key in body) {
                fields.add(key)
                val value = body.text(key)
                require(value.length <= limit && value == value.trim() && value.none { it.isISOControl() })
            }
        }
        if (!preview) {
            fields.addAll(listOf("displayName", "prompt"))
            val title = body.text("displayName")
            val prompt = body.text("prompt")
            require(title.isNotBlank() && title.codePointCount(0, title.length) <= 120)
            require(prompt.isNotBlank() && prompt.toByteArray().size <= 4096)
        }
        val event = "trigger" in body && (body["trigger"] as? Map<*, *>)?.get("kind") == "event"
        if ("trigger" in body) {
            require(!preview)
            fields.add("trigger")
            if (event) payload = payload + ("trigger" to eventTrigger(body["trigger"]))
            else require(patch && body["trigger"] == mapOf("kind" to "timer"))
        }
        val existing = (patch && "trigger" !in body) || "automationId" in fields
        if (!event && (!existing || "timezone" in body)) bounded("timezone", 128)
        if (preview && "cron" in body) bounded("cron", 256)
        else if (!event && (!existing || "rrule" in body)) {
            fields.add("rrule")
            val rule = body.text("rrule")
            require(rule.isNotBlank() && rule.length <= 8192 && '\u0000' !in rule)
        }
    }
    require(body.keys == fields)
    return json.toJson(payload).also { require(it.toByteArray().size <= 65536) }
}

private fun checkChatFields(body: Map<*, *>) {
    require(validLaunchApproval(body))
    require(body.text("harness") in chatAgents)
    require("accountId" !in body || "expectedDefaultAccountId" !in body)
    require(body["useMemories"] is Boolean)
    if (body["useMemories"] == true) {
        require(body["harness"] != "claude-code" && body.text("expectedMemoryKey").matches(Regex("[0-9a-f]{64}")))
    } else require("expectedMemoryKey" !in body)
    for ((key, max) in chatStrings) if (key in body) require(body.text(key).length in 1..max)
}

// Construct nested integer fields explicitly. Moshi decodes generic JSON
// numbers as Double, while the daemon requires integer revisions and IDs.
private fun launchFields(body: Map<*, *>): Map<*, *> {
    require(body.keys.all { it in chatStrings.keys || it in setOf("prompt", "taskType", "clientRequestId",
        "expectedLaunchKey", "useMemories", "expectedMemoryKey", "harness", "taskGroup", "requestedOutput", "maxCostUsd",
        "workflowRef", "workflowPublisher", "workflowPanelKey", "workflowReaderKey", "autoReview", "autoMerge",
        "approvalMode", "expectedApprovalMode", "reviewers") })
    require(body.text("taskType") in taskKinds)
    if ("autoReview" in body || "autoMerge" in body || "reviewers" in body) {
        require(body["taskType"] == "implementation" && "workflowRef" in body)
        require(body["autoMerge"] is Boolean && ("autoReview" !in body || body["autoReview"] is Boolean))
        require(body["autoReview"] != false || "workflowPublisher" !in body && "workflowPanelKey" !in body)
        if ("reviewers" in body) checkTaskReviewers(body["reviewers"] as List<*>)
    }
    require(body.text("expectedLaunchKey").matches(Regex("[0-9a-f]{64}")))
    checkChatFields(body)
    val fields = body.toMutableMap()
    if ("displayName" in body) fields["displayNameExplicit"] = true
    if ("maxCostUsd" in body) fields["maxCostUsd"] = body.positive("maxCostUsd").also { require(it <= 1000000000) }
    if ("taskGroup" in body) {
        val task = body["taskGroup"] as Map<*, *>
        val group = task["group"] as Map<*, *>
        require(task.keys == setOf("group") && group.keys == setOf("id", "revision"))
        fields["taskGroup"] = mapOf("group" to mapOf("id" to group.identifier("id"), "revision" to group.positive("revision")))
    }
    if ("requestedOutput" in body) require(body.text("taskType") == "planning" &&
        body.text("requestedOutput") in setOf("plan", "artifact", "exploration", "work_proposals"))
    require(("workflowRef" in body) == ("workflowReaderKey" in body))
    if ("workflowRef" in body) {
        body.workflowRef()
        require(body.text("workflowReaderKey").matches(Regex("[0-9a-f]{64}")))
    }
    if ("workflowPublisher" in body || "workflowPanelKey" in body) {
        require("workflowRef" in body && body.text("taskType") == "implementation")
        require(body.text("workflowPanelKey").length in 1..256)
        val publisher = body["workflowPublisher"] as Map<*, *>
        require(publisher.keys == setOf("login", "id") && publisher.text("login").length in 1..128)
        fields["workflowPublisher"] = publisher + ("id" to publisher.positive("id"))
    }
    return fields
}

private fun checkConfig(config: Map<*, *>, reviewer: Boolean = false) {
    if (!reviewer || "permissions" in config) require(config["permissions"] in approvalModes)
    for ((key, value) in config) {
        if (key == "useMemories") require(value is Boolean)
        else require(key in setOf("model", "effort", "mode", "permissions") && value is String && value.length <= 512)
    }
}

private fun checkReviewers(rows: List<*>) {
    require(rows.size <= 9)
    for (entry in rows) {
        val row = entry as Map<*, *>
        require(row.keys.all { it == "harness" || it == "agentConfig" })
        require(row.text("harness") in chatAgents || row.text("harness").isEmpty())
        if ("agentConfig" in row) checkConfig(row["agentConfig"] as Map<*, *>, reviewer = true)
    }
}

// A task always has a primary. Only an existing task sends stable slot
// identities and skip decisions, which can release a waiting review.
private fun checkTaskReviewers(rows: List<*>, saved: Boolean = false) {
    require(rows.size in 1..9)
    val ids = mutableSetOf<String>()
    for ((index, entry) in rows.withIndex()) {
        val row = entry as Map<*, *>
        if (saved) {
            require(row.keys == setOf("id", "harness", "agentConfig", "disabled"))
            val id = row.identifier("id")
            require(ids.add(id) && (index != 0 || id == "primary"))
            require(row["disabled"] is Boolean && (index != 0 || row["disabled"] == false))
        } else require(row.keys.all { it == "harness" || it == "agentConfig" })
        require(row.text("harness") in chatAgents)
        if ("agentConfig" in row) {
            val config = row["agentConfig"] as Map<*, *>
            checkConfig(config, reviewer = true)
            if ("mode" in config) require(config["mode"] in setOf("", "low", "medium", "high", "ultra"))
        }
    }
}

private fun queueSettings(settings: Map<*, *>, draft: Boolean): Map<*, *> {
    require(settings.keys.all { it in setOf("taskType", "workflowRef", "requestedOutput", "mode", "useMemories",
        "autoReview", "autoMerge", "reviewer", "additionalReviewers", "taskAgents", "lead", "maxCostUsd",
        "workflowPanelKey", "workflowPublisher") })
    val type = settings["taskType"] ?: "implementation"
    require(type in taskKinds && settings["mode"] == "chat")
    require(settings["autoReview"] is Boolean && (settings["autoMerge"] ?: false) is Boolean)
    require(type == "implementation" || (settings["autoReview"] == false && settings["autoMerge"] != true))
    if ("useMemories" in settings) require(settings["useMemories"] is Boolean)
    if ("requestedOutput" in settings) require(type == "planning" &&
        settings.text("requestedOutput") in setOf("plan", "exploration", "work_proposals", "artifact"))
    if ("workflowRef" in settings) settings.workflowRef()
    val lead = settings["lead"] as Map<*, *>
    require(lead.keys == setOf("agent", "agentConfig") && lead.text("agent") in chatAgents)
    checkConfig(lead["agentConfig"] as Map<*, *>)
    val additional = if ("additionalReviewers" in settings) settings["additionalReviewers"] as List<*> else emptyList<Any>()
    checkReviewers(listOf(settings["reviewer"]) + additional)
    val presets = settings["taskAgents"] as List<*>
    require(presets.size <= 100)
    for (entry in presets) {
        val row = entry as Map<*, *>
        require(row.keys.all { it in setOf("name", "harness", "agentConfig", "useMemories") })
        require(row.text("name").length <= 100 && row.text("harness") in chatAgents)
        if ("useMemories" in row) require(row["useMemories"] is Boolean)
        checkConfig(row["agentConfig"] as Map<*, *>)
    }
    val fields = settings.toMutableMap()
    if ("maxCostUsd" in settings) fields["maxCostUsd"] = if (settings["maxCostUsd"] == 0.0) 0L
        else settings.positive("maxCostUsd").also { require(it <= 1000000000) }
    if ("workflowPanelKey" in settings || "workflowPublisher" in settings) {
        require("workflowRef" in settings && settings["autoReview"] == true && settings.text("workflowPanelKey").length in 1..256)
        require(draft == ("workflowPublisher" !in settings))
        if (!draft) {
            val publisher = settings["workflowPublisher"] as Map<*, *>
            require(publisher.keys == setOf("login", "id") && publisher.text("login").length in 1..128)
            fields["workflowPublisher"] = publisher + ("id" to publisher.positive("id"))
        }
    }
    return fields
}

private fun queueFields(body: Map<*, *>, scope: FileScope, edit: Boolean): Map<*, *> {
    val expected = setOf("title", "prompt", "category", "laneId", "parallelisable", "dependencyIds", "settings",
        "draft", if (edit) "revision" else "clientRequestId")
    require(body.keys - "taskGroup" - "workflowReaderKey" == expected && scope.kind == "queue")
    val draft = body["draft"] as Boolean
    // A separate draft after conflict can retain the original local file handles.
    // It cannot retain any remote references or submit an executable create.
    if (!edit) require(scope.owner == scope.project || (draft && scope.draft == "edit"))
    body.identifier("laneId")
    require(body.text("title").length <= 120 && body["parallelisable"] is Boolean)
    require(body.text("category") in setOf("feature", "bug", "chore", "other"))
    val ids = body["dependencyIds"] as List<*>
    require(ids.size <= 1000 && ids.distinct() == ids && ids.all { it is String && segment.matches(it) && (!edit || it != scope.owner) })
    val fields = body.toMutableMap()
    val settings = queueSettings(body["settings"] as Map<*, *>, draft)
    require(("workflowReaderKey" in body) == (!draft && "workflowRef" in settings))
    if ("workflowReaderKey" in body) require(body.text("workflowReaderKey").matches(Regex("[0-9a-f]{64}")))
    fields["settings"] = settings
    if ("taskGroup" in body) {
        val group = body["taskGroup"] as Map<*, *>
        require(group.keys == setOf("id", "revision"))
        fields["taskGroup"] = if (edit && group["id"] == "" && group["revision"] == 0.0)
            mapOf("id" to "", "revision" to 0)
        else mapOf("id" to group.identifier("id"), "revision" to group.positive("revision"))
    }
    if (edit) fields["revision"] = body.positive("revision").also { require(it.toString() == scope.version) }
    return fields
}

// Only this table can construct a daemon destination. In particular, an
// attachment is content, never a path on the phone or the host.
internal class Operation private constructor(
    val url: HttpUrl,
    val post: String? = null,
    val patchSettings: Boolean = false,
    val approval: ApprovalScope? = null,
    val launchAgent: String? = null,
    val put: Boolean = false,
    val delete: Boolean = false,
    val largeRead: Boolean = false,
    private val readOnlyPost: Boolean = false,
    val stream: Boolean = false,
    val taskLifecycle: Boolean = false,
    val standaloneLaunch: Boolean = false,
    val noContent: Boolean = false,
    val upload: Upload? = null,
    val reviewerImages: Boolean = false,
    val edit: Boolean = false,
    val preview: Preview? = null,
    val html: HtmlArtifact? = null,
    val original: ArtifactPin? = html,
    val attachment: Preview? = null,
    // Empty for status. Only Daemon can complete a decision with its verified host ID.
    val daemonUpdate: Map<String, String>? = null,
) {
    val jsonRead get() = daemonUpdate.isNullOrEmpty() && !stream && preview == null && attachment == null && original == null && !delete && upload == null && (post == null || readOnlyPost)

    // Older queue controllers accept only the three review fields. Keep the
    // same verified attachment and remove only the optional download flag.
    fun legacyQueueRead(): Operation? {
        if (attachment == null || url.queryParameter("original") != "true") return null
        return Operation(url.newBuilder().removeAllQueryParameters("original").build(), attachment = attachment)
    }

    companion object {
        private fun pin(args: Map<*, *>, saved: Boolean) = ArtifactPin(
            args.ownerProject(), args.identifier("sessionId"),
            args.text("createdAt").also { java.time.Instant.parse(it) }, args.identifier("artifactId"),
            args.artifactPath(), args.positive("version"), args.integer("size", 0.0),
            args.text("fingerprint").also { require(revisionKey.matches(it)) }, saved)

        private fun originalUrl(origin: HttpUrl, session: String, path: String, version: Long): HttpUrl {
            val url = origin.newBuilder().addPathSegments("api/v1/sessions/$session/preview/files")
            path.split('/').forEach { url.addPathSegment(it) }
            return url.addQueryParameter("source", "artifact").addQueryParameter("raw", "true")
                .addQueryParameter("artifactVersion", version.toString()).build()
        }

        private fun attachment(origin: HttpUrl, args: Map<*, *>, prompt: Boolean, save: Boolean): Operation {
            val keys = mutableSetOf("name", "mimeType", "bytes")
            if (prompt) {
                keys.addAll(listOf("sessionId", "sequence", "token", "identity"))
                if ("reviewId" in args) keys.add("reviewId")
            } else keys.addAll(listOf("projectId", "itemId", "createdAt", "revision", "attachmentId"))
            keys.add(if (save) "kind" else if (prompt) "thumbnail" else "page")
            require(args.keys == keys)
            val id = args.text(if (prompt) "identity" else "attachmentId")
            require(id.length <= 255 && id.matches(Regex("attachment-[a-f0-9]{64}([.][A-Za-z0-9_-]+)+")))
            val name = args.text("name")
            val mime = args.text("mimeType")
            require(name.toByteArray().size in 1..255 && name !in setOf(".", "..") &&
                name.none { it.isISOControl() || it == '/' || it == '\\' })
            require(mime.toByteArray().size <= 255 && mime.none { it.isISOControl() })
            val size = args.positive("bytes")
            val thumbnail = prompt && !save && args["thumbnail"] as Boolean
            if (size > FILE_LIMIT || thumbnail && size > PREVIEW_LIMIT) fail(Status.LIMIT)
            val page = if (prompt || save) 1L else args.positive("page")
            require(page <= 2000)
            val url = origin.newBuilder().addPathSegments("api/v1")
            if (prompt) {
                val token = args.text("token")
                require(revisionKey.matches(token))
                val raster = mime in setOf("image/jpeg", "image/jpg", "image/png", "image/gif", "image/webp")
                val archive = !thumbnail && name.endsWith(".zip", true) &&
                    mime.lowercase() in setOf("application/zip", "application/x-zip-compressed", "application/octet-stream")
                val markdown = !thumbnail && name.substringAfterLast('.', "").lowercase() in setOf("md", "markdown") &&
                    mime.substringBefore(';').trim().lowercase() in setOf("text/markdown", "text/plain", "text/x-markdown", "application/octet-stream")
                require(raster || (save || archive || markdown) && "reviewId" !in args)
                val route = if (raster && "reviewId" !in args) "image" else "attachment"
                url.addPathSegments("sessions/${args.identifier("sessionId")}/conversation/$route")
                    .addQueryParameter("sequence", args.positive("sequence").toString())
                    .addQueryParameter("token", token)
                if ("reviewId" in args) url.addQueryParameter("reviewId", args.identifier("reviewId"))
            } else {
                val created = args.text("createdAt")
                require(created.matches(Regex("""\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?(?:Z|[+-]\d\d:\d\d)""")))
                java.time.OffsetDateTime.parse(created)
                url.addPathSegments("projects/${args.identifier("projectId")}/work-queue/items/${args.identifier("itemId")}/attachment")
                    .addQueryParameter("createdAt", created)
                    .addQueryParameter("revision", args.positive("revision").toString())
                    .addQueryParameter("attachmentId", id)
                if (save && size > PREVIEW_LIMIT) url.addQueryParameter("original", "true")
            }
            val file = Preview(name, page.toInt() - 1, null, size.toInt(), QueueFile(id, mime), thumbnail)
            return if (save) Operation(url.build(), attachment = file) else Operation(url.build(), preview = file)
        }

        // This factory is deliberately outside from(): aoData cannot fetch raw originals.
        fun download(origin: HttpUrl, args: Map<*, *>): Operation {
            if (args["kind"] == "prompt" || args["kind"] == "queue")
                return attachment(origin, args, prompt = args["kind"] == "prompt", save = true)
            require(args["kind"] == "artifact" && args.keys == setOf("kind", "projectId", "sessionId",
                "createdAt", "artifactId", "path", "version", "size", "fingerprint"))
            return download(origin, pin(args, saved = true))
        }

        fun download(origin: HttpUrl, pin: ArtifactPin): Operation {
            require(pin.saved && ':' !in pin.path)
            return Operation(originalUrl(origin, pin.session, pin.path, pin.version), original = pin)
        }

        private fun changePath(path: String): String {
            require(path.length in 1..4096 && !path.contains('\\') && path.none { it.isISOControl() } &&
                path.split('/').none { it in setOf("", ".", "..") } && ':' !in path)
            return path
        }

        // getSessionWorkspaceFileRevision is for the Save listener only. Reuse
        // the exact path and snapshot validation used to obtain the patch.
        fun changeRevision(origin: HttpUrl, args: Map<*, *>, revision: String? = null): Operation {
            val common = setOf("kind", "projectId", "sessionId", "createdAt", "path", "originalPath", "side",
                "expectedEntryFingerprint", "expectedFileFingerprint")
            val pr = "prNumber" in args
            val keys = if (pr) setOf("prNumber", "sourceUrl", "expectedTipSha", "expectedBaseSha")
                else if (args["side"] == "before") setOf("workspaceVersion", "expectedBaseSha") else setOf("workspaceVersion")
            require(args["kind"] == "change" && args.keys == common + keys)
            args.ownerProject()
            java.time.Instant.parse(args.text("createdAt"))
            require(args["side"] == "before" || args["side"] == "after")
            val file = args.filterKeys { it == "sessionId" || it == "path" || pr && it in keys }
            val patch = from(origin, "getSessionWorkspaceFile", file).url
            val path = args.text("path")
            require(path == path.trim())
            val original = changePath(args.text("originalPath"))
            require(original == path || args["side"] == "before" && original == original.trim())
            val url = patch.newBuilder().addPathSegment("revision").addQueryParameter("side", args.text("side"))
            for (key in listOf("expectedEntryFingerprint", "expectedFileFingerprint", "workspaceVersion")) {
                if (key in args) url.addQueryParameter(key, args.text(key).also { require(revisionKey.matches(it)) })
            }
            if (!pr && "expectedBaseSha" in args) url.addQueryParameter("expectedBaseSha",
                args.text("expectedBaseSha").also { require(Regex("[0-9a-f]{40}([0-9a-f]{24})?").matches(it)) })
            if (revision != null) url.addQueryParameter("expectedRevision", revision.also { require(revisionKey.matches(it)) })
            return Operation(url.build(), largeRead = true)
        }

        fun from(origin: HttpUrl, name: String, args: Map<*, *>, host: String = "", files: Documents? = null): Operation {
            fun route(path: String) = origin.newBuilder().addPathSegments("api/v1/$path").build()
            fun fields(vararg keys: String) = require(args.keys == keys.toSet())
            fun guarded(url: HttpUrl, keys: List<String>): HttpUrl {
                val builder = url.newBuilder()
                for (key in keys) {
                    val value = args.text(key)
                    require(value.isNotBlank() && value.length <= 512 && value == value.trim() && value.none { it.isISOControl() })
                    builder.addQueryParameter(key, value)
                }
                return builder.build()
            }
            fun reviewedAgent(url: HttpUrl): HttpUrl {
                require(revisionKey.matches(args.text("expectedAgentRevision")))
                return guarded(url, listOf("expectedAgentRevision"))
            }
            fun reviewerWrite(action: String, vararg payload: String): HttpUrl {
                val keys = mutableListOf("expectedRunId", "expectedConversationId", "expectedActiveBranchId")
                if (action == "interrupt") keys.addAll(listOf("expectedTurnId", "expectedProviderTurnId"))
                fields("reviewId", *keys.toTypedArray(), *payload)
                return guarded(route("reviews/${args.identifier("reviewId")}/conversation/$action"), keys)
            }
            fun queue() = "projects/${args.identifier("projectId")}/work-queue"
            fun item() = "${queue()}/items/${args.identifier("itemId")}"
            return when (name) {
                "getDaemonUpdate" -> {
                    val url = route("daemon-update")
                    if (args.isEmpty()) Operation(url, daemonUpdate = emptyMap())
                    else {
                        fields("inspect")
                        require(args["inspect"] == "1")
                        Operation(url.newBuilder().addQueryParameter("inspect", "1").build(), daemonUpdate = emptyMap())
                    }
                }
                "requestDaemonUpdate" -> {
                    val id = args.text("requestId")
                    require(Regex("[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}").matches(id))
                    val decision = when (args.text("action")) {
                        "check" -> {
                            fields("action", "requestId")
                            mapOf("action" to "check", "requestId" to id, "offeredTag" to "")
                        }
                        "force" -> {
                            fields("action", "requestId", "offeredTag", "forceToken")
                            val tag = args.text("offeredTag")
                            val token = args.text("forceToken")
                            require(tag.length < 160 && Regex("v(0|[1-9][0-9]*)([.](0|[1-9][0-9]*)){2}").matches(tag))
                            require(Regex("[!-~]{1,256}").matches(token))
                            mapOf("action" to "force", "requestId" to id, "offeredTag" to tag, "forceToken" to token)
                        }
                        else -> fail(Status.CANCELLED)
                    }
                    Operation(route("daemon-update"), daemonUpdate = decision)
                }
                "getTaskTypes", "getAgentReadiness" -> {
                    fields()
                    Operation(route(if (name == "getTaskTypes") "task-types" else "agents/readiness"))
                }
                "listAgentAccounts" -> {
                    val url = route("agents/accounts").newBuilder()
                    if (args.isNotEmpty()) {
                        fields("refresh")
                        require(args["refresh"] == true)
                        url.addQueryParameter("refresh", "true")
                    }
                    Operation(url.build())
                }
                "ensureAgentReadiness" -> {
                    fields("agentIds")
                    val ids = args["agentIds"] as List<*>
                    require(ids.size in 1..chatAgents.size && ids.distinct() == ids && ids.all { it in chatAgents })
                    Operation(route("agents/readiness/ensure"), json.toJson(args + ("purpose" to "launch")), readOnlyPost = true)
                }
                // Only Codex device codes. Credentials and other login methods
                // never cross the bridge.
                "startAgentUILogin" -> {
                    fields("agent", "method")
                    require(args["agent"] == "codex" && args["method"] == "device_code")
                    Operation(route("agents/codex/auth/operations"), json.toJson(mapOf("method" to "device_code")))
                }
                "getAgentUILogin", "cancelAgentUILogin" -> {
                    fields("agent", "operationId")
                    require(args["agent"] == "codex")
                    Operation(route("agents/codex/auth/operations/${args.identifier("operationId")}"),
                        delete = name == "cancelAgentUILogin")
                }
                "probeAgent" -> {
                    fields("agent")
                    require(args["agent"] == "codex")
                    Operation(route("agents/codex/probe"), "", readOnlyPost = true)
                }
                "listChatPermissionModes" -> {
                    fields("agents")
                    val agent = args.text("agents")
                    require(agent in chatAgents)
                    Operation(route("agents/chat/permission-modes").newBuilder().addQueryParameter("agents", agent).build(),
                        launchAgent = agent)
                }
                "getAgentModels" -> {
                    fields("agent")
                    val agent = args.identifier("agent")
                    require(agent in chatAgents)
                    Operation(route("agents/$agent/models").newBuilder().addQueryParameter("catalogOnly", "true").build())
                }
                "getStandaloneLaunch" -> {
                    fields("worker")
                    val worker = args.text("worker")
                    require(worker.isEmpty() || worker in chatAgents)
                    val url = route("standalone/launch").newBuilder()
                    if (worker.isNotEmpty()) url.addQueryParameter("worker", worker)
                    Operation(url.build())
                }
                "getStandaloneReceipt" -> {
                    fields("clientRequestId")
                    val id = args.text("clientRequestId")
                    require(creationId.matches(id))
                    Operation(route("standalone/receipts/$id"))
                }
                "getTaskLaunch" -> {
                    fields("projectId", "worker")
                    val worker = args.text("worker")
                    require(worker.isEmpty() || worker in chatAgents)
                    Operation(route("projects/${args.identifier("projectId")}/task-launch").newBuilder()
                        .addQueryParameter("worker", worker).build())
                }
                "getTaskReceipt" -> {
                    fields("projectId", "clientRequestId")
                    require(creationId.matches(args.text("clientRequestId")))
                    Operation(route("projects/${args.identifier("projectId")}/task-receipts/${args.text("clientRequestId")}"))
                }
                "getWorkflowCatalogue" -> {
                    fields("projectId")
                    Operation(route("projects/${args.identifier("projectId")}/workflows").newBuilder()
                        .addQueryParameter("launchOnly", "true").build())
                }
                "previewWorkflow" -> {
                    val queue = args["queue"] as? Map<*, *>
                    val keys = setOf("projectId", "workflowRef", "worker", "taskType", "fileCount", "promptProvided")
                    val direct = args["direct"] as? Map<*, *>
                    require(args.keys == when {
                        queue != null -> keys + "queue"
                        direct != null -> keys + "direct"
                        else -> keys
                    })
                    val review = mutableMapOf<String, Any>("worker" to args.text("worker"))
                    if (queue != null) {
                        require(queue.keys == setOf("autoReview", "autoMerge", "draft", "reviewers"))
                        checkReviewers(queue["reviewers"] as List<*>)
                        review["autoReview"] = queue["autoReview"] as Boolean
                        review["reviewers"] = queue["reviewers"] as List<*>
                    } else if (direct != null) {
                        require(args["taskType"] == "implementation" && direct.keys - "reviewers" == setOf("autoReview", "autoMerge"))
                        require(direct["autoMerge"] is Boolean)
                        review["autoReview"] = direct["autoReview"] as Boolean
                        if ("reviewers" in direct) {
                            val rows = direct["reviewers"] as List<*>
                            checkTaskReviewers(rows)
                            review["reviewers"] = rows
                        }
                    }
                    val count = if (args["fileCount"] == 0.0) 0L else args.positive("fileCount")
                    require(count <= 8 && args.text("taskType") in taskKinds && args.text("worker") in chatAgents)
                    val launch = mapOf("fileCount" to count, "promptProvided" to (args["promptProvided"] as Boolean),
                        "taskType" to args.text("taskType"), "queued" to (queue != null),
                        "autoMerge" to ((queue ?: direct)?.get("autoMerge") ?: false) as Boolean,
                        "draft" to (queue?.get("draft") ?: false) as Boolean)
                    val body = mapOf("operation" to "preview", "definition" to mapOf("ref" to args.workflowRef()),
                        "review" to review, "launch" to launch)
                    Operation(route("projects/${args.identifier("projectId")}/workflows"), json.toJson(body), readOnlyPost = true)
                }
                "getInbox" -> {
                    fields("view", "project", "page")
                    val view = args.text("view")
                    val project = args.text("project")
                    val page = args.positive("page")
                    require(page <= 1000 && (view == "activity" || view == "attention" && project.isEmpty()))
                    require(project.isEmpty() || segment.matches(project))
                    Operation(route("inbox").newBuilder().addQueryParameter("view", view)
                        .addQueryParameter("project", project).addQueryParameter("page", page.toString()).build())
                }
                "setProjectPermissions", "forgetProjectPermissions" -> {
                    fields("sessionId", "projectId", "revision", "approvalRevision", "sourceHarness", "permissions")
                    val policy = ProjectPolicy(args.identifier("projectId"), args.text("revision"), args.text("approvalRevision"),
                        args.text("sourceHarness"), args.text("permissions"))
                    require(policy.id != "__standalone__" && revisionKey.matches(policy.revision) && revisionKey.matches(policy.live) &&
                        policy.harness in chatAgents && policy.mode in approvalModes)
                    val save = name == "setProjectPermissions"
                    val body = if (save) json.toJson(mapOf("permissions" to policy.mode, "sourceHarness" to policy.harness)) else null
                    Operation(route("projects/${policy.id}/permissions"), body, patchSettings = save, delete = !save,
                        approval = ApprovalScope(args.identifier("sessionId"), project = policy))
                }
                "listProjects" -> {
                    fields()
                    Operation(route("projects"))
                }
                "listAutomationSources" -> {
                    fields()
                    Operation(route("automations/sources"), largeRead = true)
                }
                "discoverAutomationLinear" -> {
                    fields("body")
                    val body = args["body"] as? Map<*, *> ?: fail(Status.CANCELLED)
                    require(body.keys - "after" == setOf("kind", "scope") && repositoryScope.matches(body.text("scope")))
                    require(body["kind"] in setOf("workspace", "teams", "labels", "statuses"))
                    if ("after" in body) require(body["kind"] != "workspace" &&
                        Regex("[A-Za-z0-9_./+=:-]{1,512}").matches(body.text("after")))
                    Operation(route("automations/sources/linear"), json.toJson(body), readOnlyPost = true)
                }
                "discoverAutomationWorkflows" -> {
                    fields("body")
                    val body = args["body"] as? Map<*, *> ?: fail(Status.CANCELLED)
                    require(body.keys == setOf("kind", "scope", "page") && repositoryScope.matches(body.text("scope")))
                    require(body["kind"] == "repositories" || body["kind"] == "workflows")
                    val page = body.positive("page")
                    require(page <= 200)
                    Operation(route("automations/sources/workflows"), json.toJson(body + ("page" to page)), readOnlyPost = true)
                }
                "testAutomationSource", "resyncAutomationSource" -> {
                    fields("body")
                    val body = args["body"] as? Map<*, *> ?: fail(Status.CANCELLED)
                    val scope = body.text("scope")
                    val selected = when (body["source"]) {
                        workflowSource -> workflowScope.matches(scope)
                        linearSource -> linearScope.matches(scope)
                        issueSource, pullSource -> repositoryScope.matches(scope)
                        else -> fail(Status.CANCELLED)
                    }
                    if (name == "testAutomationSource") {
                        require(body.keys == setOf("source", "scope") && (selected || repositoryScope.matches(scope)))
                        Operation(route("automations/sources/test"), json.toJson(body), readOnlyPost = true)
                    } else {
                        require(body.keys == setOf("source", "scope", "expectedGaps") && selected)
                        val gaps = body.positive("expectedGaps")
                        Operation(route("automations/sources/resync"), json.toJson(body + ("expectedGaps" to gaps)))
                    }
                }
                "previewAutomationEvents" -> {
                    fields("body")
                    val body = args["body"] as? Map<*, *> ?: fail(Status.CANCELLED)
                    Operation(route("automations/events/preview"), eventPreview(body), readOnlyPost = true)
                }
                "getAutomationCapabilities" -> {
                    val url = route("automations/capabilities").newBuilder()
                    if ("projectId" in args) {
                        fields("projectId")
                        url.addQueryParameter("projectId", args.identifier("projectId"))
                    } else fields()
                    Operation(url.build())
                }
                "previewAutomation", "createAutomation", "updateAutomation" -> {
                    val patch = name == "updateAutomation"
                    if (patch) fields("automationId", "body") else fields("body")
                    val path = when (name) {
                        "previewAutomation" -> "automations/preview"
                        "updateAutomation" -> "automations/${args.identifier("automationId")}"
                        else -> "automations"
                    }
                    val body = args["body"] as? Map<*, *> ?: fail(Status.CANCELLED)
                    Operation(route(path), automationBody(name, body), patchSettings = patch, readOnlyPost = name == "previewAutomation")
                }
                "resetAutomationCheckpoint", "retryAutomationFinalization",
                "runAutomationNow", "archiveAutomation", "restoreAutomation",
                "stopAutomationRun", "retryAutomationRun", "releaseAutomationRun", "skipAutomationRun" -> {
                    val action = when (name) {
                        "resetAutomationCheckpoint" -> "reset-checkpoint"
                        "retryAutomationFinalization" -> "retry-finalization"
                        "runAutomationNow" -> "run-now"
                        "archiveAutomation" -> "archive"
                        "restoreAutomation" -> "restore"
                        "stopAutomationRun" -> "stop"
                        "retryAutomationRun" -> "retry"
                        "releaseAutomationRun" -> "release"
                        else -> "skip"
                    }
                    val run = action in setOf("stop", "retry-finalization", "retry", "release", "skip")
                    if (run) fields("automationId", "runId", "body") else fields("automationId", "body")
                    val path = "automations/${args.identifier("automationId")}" +
                        if (run) "/runs/${args.identifier("runId")}" else ""
                    val body = args["body"] as? Map<*, *> ?: fail(Status.CANCELLED)
                    val request = body.text("requestId")
                    require(creationId.matches(request))
                    val payload = mutableMapOf<String, Any>("requestId" to request, "expectedRevision" to body.positive("expectedRevision"))
                    if (action == "run-now" && "markPendingOverride" in body)
                        payload["markPendingOverride"] = body["markPendingOverride"] as Boolean
                    if (action == "reset-checkpoint" || action == "retry-finalization")
                        payload["expectedGeneration"] = body.integer("expectedGeneration", 0.0)
                    if (run) payload["expectedAttempt"] = body.integer("expectedAttempt", 0.0)
                    if (action == "skip") {
                        val reason = body.text("reason")
                        require(reason.isNotBlank() && reason.toByteArray().size <= 512 && reason.none { it.isISOControl() })
                        payload["reason"] = reason
                    }
                    require(body.keys == payload.keys)
                    Operation(route("$path/$action"), json.toJson(payload))
                }
                "getAutomation" -> {
                    fields("automationId")
                    Operation(route("automations/${args.identifier("automationId")}"))
                }
                "previewAutomationCheckpoint" -> {
                    fields("automationId", "name")
                    val file = args.text("name")
                    require(validCheckpointName(file))
                    // Escaped JSON can exceed the small read limit for 256 KiB of text.
                    Operation(route("automations/${args.identifier("automationId")}/checkpoint/$file"), largeRead = true)
                }
                "getAutomationRun" -> {
                    fields("automationId", "runId")
                    Operation(route("automations/${args.identifier("automationId")}/runs/${args.identifier("runId")}"))
                }
                "listAutomations", "listAutomationRuns", "listAutomationVersions", "listAutomationChecks", "listHostAutomationRuns" -> {
                    val child = when (name) {
                        "listAutomationRuns" -> "runs"
                        "listAutomationVersions" -> "versions"
                        "listAutomationChecks" -> "checks"
                        else -> null
                    }
                    if (child != null) fields("automationId", "limit", "cursor")
                    else if (name == "listHostAutomationRuns") fields("limit", "cursor")
                    else if ("archived" in args) fields("archived", "limit", "cursor")
                    else if ("projectId" in args) fields("projectId", "limit", "cursor")
                    else fields("limit", "cursor")
                    val path = when {
                        child != null -> "automations/${args.identifier("automationId")}/$child"
                        name == "listHostAutomationRuns" -> "automations/runs"
                        else -> "automations"
                    }
                    val limit = args.positive("limit")
                    require(limit <= 50)
                    val cursor = args.text("cursor")
                    require(Regex("[A-Za-z0-9_-]{0,1024}").matches(cursor))
                    val url = route(path).newBuilder().addQueryParameter("limit", limit.toString())
                    if ("projectId" in args) url.addQueryParameter("projectId", args.identifier("projectId"))
                    if ("archived" in args) {
                        require(args["archived"] == true)
                        url.addQueryParameter("archived", "true")
                    }
                    if (cursor.isNotEmpty()) url.addQueryParameter("cursor", cursor)
                    Operation(url.build(), largeRead = true)
                }
                "listSessions" -> {
                    val ordered = "sort" in args
                    if (ordered) fields("project", "active", "kind", "limit", "cursor", "sort")
                    else fields("project", "active", "kind", "limit", "cursor")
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
                    if (ordered) {
                        require(active && kind == "worker" && project.isNotEmpty() && args.text("sort") == "tasks")
                        url.addQueryParameter("sort", "tasks")
                    }
                    if (project.isNotEmpty()) url.addQueryParameter("project", project)
                    if (kind == "worker") {
                        url.addQueryParameter("compact", "true")
                        if (project.isEmpty()) url.addQueryParameter("standaloneChat", "true")
                    }
                    if (cursor.isNotEmpty()) url.addQueryParameter("cursor", cursor)
                    Operation(url.build())
                }
                "getTaskWorkflow" -> {
                    fields("sessionId")
                    Operation(route("sessions/${args.identifier("sessionId")}/workflow"))
                }
                "switchToImplementation" -> {
                    fields("sessionId", "expectedRevision")
                    val body = mapOf("expectedRevision" to args.positive("expectedRevision"))
                    Operation(route("sessions/${args.identifier("sessionId")}/workflow/implement"), json.toJson(body))
                }
                "getWorkflowRun" -> {
                    val url = route("sessions/${args.identifier("sessionId")}/workflow/run").newBuilder()
                    when {
                        "beforeRevision" in args -> {
                            fields("sessionId", "beforeRevision")
                            url.addQueryParameter("beforeRevision", args.positive("beforeRevision").toString())
                        }
                        "draftFor" in args -> {
                            fields("sessionId", "draftFor")
                            url.addQueryParameter("draftFor", args.identifier("draftFor"))
                        }
                        else -> fields("sessionId")
                    }
                    Operation(url.build())
                }
                "decideWorkflowGate" -> {
                    val pins = arrayOf("sessionId", "run", "revision", "key", "evidence", "requestId")
                    if ("operation" in args) {
                        fields(*pins, "operation")
                        require(args.text("operation") == "recheck")
                    } else {
                        fields(*pins, "choice", "notes")
                        require(args.text("choice").isNotBlank() && args.text("choice").length <= 1024)
                        require(args.text("notes").toByteArray().size <= 16384)
                    }
                    args.identifier("run")
                    require(creationId.matches(args.text("requestId")))
                    for (key in listOf("key", "evidence")) require(args.text(key).matches(Regex("[0-9a-f]{64}")))
                    val body = args.filterKeys { it != "sessionId" }.toMutableMap()
                    body["revision"] = args.positive("revision")
                    Operation(route("sessions/${args.identifier("sessionId")}/workflow/run"), json.toJson(body))
                }
                "listTaskGroupCosts", "listReports" -> {
                    fields("projectId")
                    val project = args.identifier("projectId")
                    if (name == "listTaskGroupCosts") Operation(route("projects/$project/task-groups/costs"))
                    else Operation(route("reports").newBuilder().addQueryParameter("projectId", project).build())
                }
                "listCoordinationWork" -> {
                    fields("callerSessionId")
                    Operation(route("work-requests").newBuilder()
                        .addQueryParameter("callerSessionId", args.identifier("callerSessionId"))
                        .addQueryParameter("limit", "100").build())
                }
                "getTaskReviewerSettings" -> {
                    fields("sessionId")
                    Operation(route("sessions/${args.identifier("sessionId")}/reviews/settings"))
                }
                "setTaskReviewerSettings" -> {
                    fields("sessionId", "reviewers")
                    val rows = args["reviewers"] as List<*>
                    checkTaskReviewers(rows, saved = true)
                    Operation(route("sessions/${args.identifier("sessionId")}/reviews/settings"),
                        json.toJson(mapOf("reviewers" to rows)), put = true)
                }
                "getTaskAutoMerge" -> {
                    fields("sessionId")
                    Operation(route("sessions/${args.identifier("sessionId")}/auto-merge"))
                }
                "setTaskAutoMerge", "setSessionAutoReview" -> {
                    val merge = name == "setTaskAutoMerge"
                    if (merge) fields("sessionId", "enabled", "revision") else fields("sessionId", "enabled")
                    val body = mutableMapOf<String, Any>("enabled" to (args["enabled"] as Boolean))
                    if (merge) body["revision"] = args.integer("revision", 0.0)
                    val suffix = if (merge) "auto-merge" else "auto-review"
                    Operation(route("sessions/${args.identifier("sessionId")}/$suffix"), json.toJson(body), put = true)
                }
                "getTaskCostLimit" -> {
                    fields("sessionId")
                    Operation(route("sessions/${args.identifier("sessionId")}/cost-limit"))
                }
                "archiveCompletedSession" -> {
                    fields("sessionId", "projectId")
                    val body = mapOf("projectId" to args.identifier("projectId"))
                    Operation(route("sessions/${args.identifier("sessionId")}/archive-completed"), json.toJson(body), taskLifecycle = true)
                }
                "killSession" -> {
                    fields("sessionId")
                    Operation(route("sessions/${args.identifier("sessionId")}/kill"), "", taskLifecycle = true)
                }
                "stopAgents" -> {
                    val scope = args.text("scope")
                    val key = when (scope) {
                        "task", "agent" -> "sessionId"
                        "project" -> "projectId"
                        else -> fail(Status.CANCELLED)
                    }
                    fields("scope", key, "expectedAgentRevision")
                    val id = args.identifier(key)
                    require(id != "__standalone__")
                    val body = mapOf("scope" to scope, key to id)
                    Operation(reviewedAgent(route("sessions/stop-agents")), json.toJson(body), taskLifecycle = true)
                }
                "spawnOrchestrator" -> {
                    fields("projectId", "clean", "expectedAgentRevision")
                    val project = args.identifier("projectId")
                    require(project != "__standalone__" && args["clean"] == true)
                    val body = mapOf("projectId" to project, "clean" to true)
                    Operation(reviewedAgent(route("orchestrators")), json.toJson(body), taskLifecycle = true)
                }
                "resumeMember", "resumeOrchestrator" -> {
                    fields("sessionId", "expectedAgentRevision")
                    val url = reviewedAgent(route("sessions/${args.identifier("sessionId")}/resume-agent"))
                    Operation(url, "", taskLifecycle = true)
                }
                "resumeAgent" -> {
                    val reviewed = "expectedAgentRevision" in args
                    if (reviewed) fields("sessionId", "expectedOpenRevision", "expectedAgentRevision")
                    else fields("sessionId", "expectedOpenRevision")
                    val revision = if (args["expectedOpenRevision"] == 0.0) 0L else args.positive("expectedOpenRevision")
                    val url = route("sessions/${args.identifier("sessionId")}/resume-agent").newBuilder()
                        .addQueryParameter("expectedOpenRevision", revision.toString()).build()
                    Operation(if (reviewed) reviewedAgent(url) else url, "", taskLifecycle = true)
                }
                "applyTaskCommand" -> {
                    val revision = if (args.text("command") == "complete") {
                        fields("sessionId", "command", "expectedRevision", "requestId", "reason")
                        require(args.text("reason") == "accepted")
                        args.positive("expectedRevision")
                    } else {
                        fields("sessionId", "command", "expectedRevision", "requestId")
                        when (args.text("command")) {
                            "hold", "release_hold" -> if (args["expectedRevision"] == 0.0) 0L else args.positive("expectedRevision")
                            "archive", "stop_and_archive", "restore", "reopen" -> args.positive("expectedRevision")
                            else -> fail(Status.CANCELLED)
                        }
                    }
                    require(creationId.matches(args.text("requestId")))
                    val body = args.filterKeys { it != "sessionId" } + ("expectedRevision" to revision)
                    Operation(route("sessions/${args.identifier("sessionId")}/workflow"), json.toJson(body), taskLifecycle = true)
                }
                "resolveReviewerConversationInput", "resolveReviewerConversationApproval",
                "resolveSessionConversationInput", "resolveSessionConversationApproval" -> {
                    val approval = name.endsWith("Approval")
                    val reviewer = name.startsWith("resolveReviewer")
                    fields(if (reviewer) "reviewId" else "sessionId", "requestId", "expected", if (approval) "decisionId" else "content")
                    val ref = args["expected"] as Map<*, *>
                    require(ref.keys == setOf("conversationId", "activityId", "revision"))
                    for (key in listOf("conversationId", "activityId")) require(ref.text(key).length in 1..512)
                    val revision = if (ref["revision"] == 0.0) 0L else ref.positive("revision")
                    val body = mutableMapOf<String, Any>("expected" to (ref + ("revision" to revision)))
                    if (approval) {
                        body["decisionId"] = args.text("decisionId").also { require(it.isNotBlank() && it.length <= 512) }
                    } else {
                        val content = args["content"] as Map<*, *>
                        require(content.size in 1..64 && content.all { (key, value) ->
                            key is String && key.length in 1..256 && (value is Boolean || value is String ||
                                value is List<*> && value.size <= 128 && value.all { it is String })
                        })
                        body["action"] = "accept"
                        body["content"] = content
                    }
                    val request = args.text("requestId")
                    require(request.length in 1..512 && request !in setOf(".", "..") &&
                        request.none { it.isISOControl() || it == '\\' })
                    val path = if (approval) "approvals" else "inputs"
                    val owner = if (reviewer) "reviews/${args.identifier("reviewId")}" else "sessions/${args.identifier("sessionId")}"
                    val url = route("$owner/conversation/$path")
                        .newBuilder().addPathSegment(request).addPathSegment("resolve").build()
                    Operation(url, json.toJson(body), noContent = true)
                }
                "getSessionMemoryContext" -> {
                    fields("sessionId")
                    Operation(route("sessions/${args.identifier("sessionId")}/memory-context"))
                }
                "listSessionConversationConfigOptions" -> {
                    fields("sessionId")
                    val id = args.identifier("sessionId")
                    Operation(route("sessions/$id/conversation/config-options").newBuilder()
                        .addQueryParameter("approvalPolicy", "true").build(), approval = ApprovalScope(id))
                }
                "setSessionConversationTurnSettings", "setSessionConversationConfigOption" -> {
                    val provider = name == "setSessionConversationConfigOption"
                    if (provider) {
                        fields("sessionId", "configId", "body")
                        require(args["configId"] == "mode")
                    } else fields("sessionId", "body")
                    val id = args.identifier("sessionId")
                    val body = args["body"] as Map<*, *>
                    require(body.keys == setOf("approvalRevision", if (provider) "value" else "approvalMode"))
                    require(body.text("approvalRevision").matches(Regex("[a-f0-9]{64}")))
                    if (provider) require(providerPermissions.values.any { body.text("value") in it })
                    else require(body.text("approvalMode") in approvalModes)
                    val suffix = if (provider) "config-options/mode" else "settings"
                    Operation(route("sessions/$id/conversation/$suffix"), post = json.toJson(body),
                        patchSettings = true, approval = ApprovalScope(id, body))
                }
                "getSessionConversationModelEffort" -> {
                    fields("sessionId")
                    Operation(route("sessions/${args.identifier("sessionId")}/conversation/model-effort"))
                }
                "changeSessionConversationModelEffort" -> {
                    fields("sessionId", "body")
                    val body = args["body"] as Map<*, *>
                    require(body.text("revision").matches(Regex("[0-9a-f]{64}")))
                    require(body.size >= 2 && body.keys.all { it in setOf("revision", "model", "reasoningEffort") })
                    // Empty explicitly restores a native default. Live membership
                    // is checked under the controller's settings lock on the host.
                    for (key in listOf("model", "reasoningEffort")) if (key in body) {
                        val value = body.text(key)
                        require(value.length <= 512 && value == value.trim() && value.none { it.isISOControl() })
                    }
                    Operation(route("sessions/${args.identifier("sessionId")}/conversation/model-effort"),
                        post = json.toJson(body), patchSettings = true)
                }
                "getSessionConversationSection", "getReviewerConversationSection" -> {
                    val review = name == "getReviewerConversationSection"
                    val owner = if (review) "reviewId" else "sessionId"
                    val metadata = "pageLimit" in args
                    val sequence = args.integer("sequence", 0.0)
                    require(metadata || sequence > 0L)
                    val token = args.text("token")
                    require(Regex("[a-f0-9]{64}").matches(token))
                    val routeOwner = if (review) "reviews" else "sessions"
                    val url = route("$routeOwner/${args.identifier(owner)}/conversation/section").newBuilder()
                    if (metadata) {
                        require(args.keys.all { it in setOf(owner, "sequence", "token", "offset", "pageLimit", "beforeSequence", "afterSequence") })
                        val limit = args.positive("pageLimit")
                        require(limit <= 24 && !(review && "afterSequence" in args))
                        url.addQueryParameter("pageLimit", limit.toString())
                        for (key in listOf("beforeSequence", "afterSequence")) {
                            if (key in args) {
                                val bound = args.positive(key)
                                require(sequence == 0L || if (key == "beforeSequence") sequence < bound else sequence > bound)
                                url.addQueryParameter(key, bound.toString())
                            }
                        }
                    } else fields(owner, "sequence", "token", "offset")
                    Operation(url.addQueryParameter("sequence", sequence.toString())
                        .addQueryParameter("token", token)
                        .addQueryParameter("offset", args.integer("offset", 0.0).toString()).build())
                }
                "getReviewerConversation" -> {
                    require(args.keys.all { it in setOf("reviewId", "beforeSequence", "limit") })
                    val limit = if ("limit" in args) args.positive("limit") else 12L
                    require(limit <= 24)
                    val url = route("reviews/${args.identifier("reviewId")}/conversation").newBuilder()
                        .addQueryParameter("promptFiles", "true")
                        .addQueryParameter("mobilePage", "true")
                        .addQueryParameter("limit", limit.toString())
                    if ("beforeSequence" in args) url.addQueryParameter("beforeSequence", args.positive("beforeSequence").toString())
                    // Reviewer history includes tool output without a separate outputLimit.
                    Operation(url.build(), largeRead = true)
                }
                "listReviewerConversationModels" -> {
                    fields("reviewId")
                    Operation(route("reviews/${args.identifier("reviewId")}/conversation/models"))
                }
                "interruptReviewerConversationTurn" -> Operation(reviewerWrite("interrupt"), "", noContent = true)
                "setReviewerConversationSettings" -> {
                    val url = reviewerWrite("settings", "body")
                    val body = args["body"] as Map<*, *>
                    require(body.keys == setOf("model", "reasoningEffort"))
                    for (key in listOf("model", "reasoningEffort")) {
                        val value = body.text(key)
                        require(value.length <= 512 && value == value.trim() && value.none { it.isISOControl() })
                    }
                    Operation(url, post = json.toJson(body), patchSettings = true)
                }
                "sendReviewerConversationMessage" -> {
                    val url = if ("images" in args) reviewerWrite("messages", "clientMessageId", "text", "images")
                        else reviewerWrite("messages", "clientMessageId", "text")
                    val owner = args.identifier("reviewId")
                    val text = args.text("text")
                    require(text.toByteArray().size <= 102400 && (text.isNotBlank() || "images" in args))
                    val id = args.text("clientMessageId")
                    require(creationId.matches(id))
                    val body = mapOf("clientMessageId" to id, "text" to text)
                    if ("images" !in args) return Operation(url, json.toJson(body))
                    val images = args["images"] as Map<*, *>
                    require(images.keys == setOf("scope", "ids"))
                    val scope = FileScope.parse(host, images["scope"])
                    require(scope.kind == "review" && scope.owner == owner)
                    val ids = images["ids"] as List<*>
                    require(ids.size in 1..8 && ids.distinct() == ids)
                    val selected = ids.map { requireNotNull(files).get(scope, it as String) }
                    require(selected.all { it.bytes in 1..10 * 1048576 &&
                        it.mime in setOf("image/png", "image/jpeg", "image/gif", "image/webp") })
                    require(selected.sumOf { it.bytes } <= 25 * 1048576)
                    Operation(url, upload = Upload(body, selected, emptyList(), false), reviewerImages = true)
                }
                "listSessionConversationSkills" -> {
                    fields("sessionId")
                    Operation(route("sessions/${args.identifier("sessionId")}/conversation/skills"))
                }
                "compactSessionConversation" -> {
                    val keys = listOf("expectedConversationId", "expectedActiveBranchId")
                    fields("sessionId", *keys.toTypedArray())
                    Operation(guarded(route("sessions/${args.identifier("sessionId")}/conversation/compact"), keys), post = "")
                }
                "getSessionConversation" -> {
                    require(args.keys.all { it in setOf("sessionId", "beforeSequence", "limit") })
                    val limit = if ("limit" in args) args.positive("limit") else 12L
                    require(limit <= 24)
                    val url = route("sessions/${args.identifier("sessionId")}/conversation").newBuilder()
                        .addQueryParameter("mobilePage", "true")
                        .addQueryParameter("limit", limit.toString()).addQueryParameter("outputLimit", "1024")
                        .addQueryParameter("steerSummaries", "true")
                        .addQueryParameter("promptFiles", "true")
                    if ("beforeSequence" in args) url.addQueryParameter("beforeSequence", args.positive("beforeSequence").toString())
                    Operation(url.build())
                }
                "listSessionPRs", "listReviews", "getSessionWorkspaceManifest" -> {
                    fields("sessionId")
                    val suffix = when (name) {
                        "listSessionPRs" -> "pr"
                        "listReviews" -> "reviews"
                        else -> "workspace/manifest"
                    }
                    Operation(route("sessions/${args.identifier("sessionId")}/$suffix"), largeRead = true)
                }
                "getPRStack" -> {
                    fields("id", "prUrl")
                    val id = args.text("id").also { require(Regex("[1-9][0-9]{0,14}").matches(it)) }
                    val url = args.text("prUrl").also { require(it.length in 1..2048) }
                    Operation(route("prs/$id/stack").newBuilder().addQueryParameter("prUrl", url).build())
                }
                "getSessionWorkspaceCommitSelection" -> {
                    fields("sessionId", "prNumber", "sourceUrl")
                    // Read the entire PR range, never a client-supplied set of commits.
                    val body = mapOf("commitShas" to emptyList<String>(), "prNumber" to args.positive("prNumber"),
                        "sourceUrl" to args.text("sourceUrl").also { require(it.length in 1..2048) })
                    Operation(route("sessions/${args.identifier("sessionId")}/workspace/history/selection"),
                        post = json.toJson(body), largeRead = true, readOnlyPost = true)
                }
                "getSessionWorkspaceFile" -> {
                    val path = changePath(args.text("path"))
                    val url = route("sessions/${args.identifier("sessionId")}/workspace/file").newBuilder()
                        .addQueryParameter("path", path)
                    if ("prNumber" in args) {
                        fields("sessionId", "path", "prNumber", "sourceUrl", "expectedTipSha", "expectedBaseSha")
                        url.addQueryParameter("snapshot", "true")
                            .addQueryParameter("prNumber", args.positive("prNumber").toString())
                            .addQueryParameter("sourceUrl", args.text("sourceUrl").also { require(it.length in 1..2048) })
                        for (key in listOf("expectedTipSha", "expectedBaseSha")) {
                            val sha = args.text(key)
                            require(Regex("[0-9a-f]{40}([0-9a-f]{24})?").matches(sha))
                            url.addQueryParameter(key, sha)
                        }
                    } else fields("sessionId", "path")
                    Operation(url.build(), largeRead = true)
                }
                "renameSession" -> {
                    fields("sessionId", "body")
                    val id = args.identifier("sessionId")
                    val body = args["body"] as Map<*, *>
                    require(body.keys == setOf("displayName"))
                    val displayName = body.text("displayName").trim()
                    require(displayName.codePointCount(0, displayName.length) in 1..100)
                    Operation(route("sessions/$id"), post = json.toJson(mapOf("displayName" to displayName)), patchSettings = true)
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
                    Operation(route(queue()), largeRead = true)
                }
                "deleteWorkQueueLane" -> {
                    fields("projectId", "laneId")
                    Operation(route("${queue()}/lanes/${args.identifier("laneId")}"), delete = true)
                }
                "createWorkQueueLane" -> {
                    fields("projectId", "body")
                    val body = args["body"] as Map<*, *>
                    require(body.keys == setOf("name", "maxConcurrency"))
                    Operation(route("${queue()}/lanes"), json.toJson(body.laneSettings()))
                }
                "updateWorkQueueLane" -> {
                    fields("projectId", "laneId", "body")
                    val lane = args.identifier("laneId")
                    val body = args["body"] as Map<*, *>
                    val reviewed = body["reviewed"] as Map<*, *>
                    require(reviewed.keys == setOf("projectId", "id", "createdAt", "name", "maxConcurrency", "paused"))
                    require(reviewed.identifier("projectId") == args.identifier("projectId") && reviewed.identifier("id") == lane)
                    require(reviewed["paused"] is Boolean && reviewed.text("createdAt").length in 20..40)
                    java.time.Instant.parse(reviewed.text("createdAt"))
                    val update = if ("paused" in body) {
                        require(body.keys == setOf("reviewed", "paused") && body["paused"] is Boolean)
                        body
                    } else {
                        require(body.keys == setOf("reviewed", "name", "maxConcurrency"))
                        body.laneSettings()
                    }
                    val payload = update + ("reviewed" to reviewed.laneSettings())
                    Operation(route("${queue()}/lanes/$lane/settings"), json.toJson(payload), put = true)
                }
                "deleteWorkQueueItem" -> {
                    fields("projectId", "itemId", "revision")
                    Operation(route(item()).newBuilder()
                        .addQueryParameter("revision", args.positive("revision").toString()).build(), delete = true)
                }
                "returnWorkQueueDraft" -> {
                    fields("projectId", "itemId", "body")
                    val body = args["body"] as Map<*, *>
                    require(body.keys == setOf("revision", "laneId", "title", "prompt", "draft") && body["draft"] == true)
                    body.identifier("laneId")
                    val title = body.text("title")
                    require(title.codePointCount(0, title.length) <= 120 && body.text("prompt").toByteArray().size in 1..102400)
                    Operation(route(item()), json.toJson(body + ("revision" to body.positive("revision"))), put = true)
                }
                "setProjectWorkQueueRunning", "retryWorkQueueItem", "cancelWorkQueueItem" -> {
                    val running = name == "setProjectWorkQueueRunning"
                    if (running) fields("projectId", "body") else fields("projectId", "itemId", "body")
                    val body = args["body"] as Map<*, *>
                    if (running) require(body.keys == setOf("running", "revision") && body["running"] is Boolean)
                    else require(body.keys == setOf("revision"))
                    val path = when (name) {
                        "setProjectWorkQueueRunning" -> queue()
                        "cancelWorkQueueItem" -> "${item()}/cancel"
                        else -> "${item()}/retry"
                    }
                    Operation(route(path), json.toJson(body + ("revision" to body.positive("revision"))), put = running)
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
                    require(body.keys.all { it in setOf("laneId", "revision", "beforeId", "afterId") })
                    body.identifier("laneId")
                    if ("beforeId" in body) body.identifier("beforeId")
                    if ("afterId" in body) body.identifier("afterId")
                    val payload = body + ("revision" to body.positive("revision"))
                    Operation(route("${item()}/move"), json.toJson(payload))
                }
                "stageSessionAttachments", "spawnStandalone", "spawnSession", "createFileDraft", "createPendingItem", "editWorkQueueItem" -> {
                    fields("scope", "ids", "retained", "body")
                    val scope = FileScope.parse(host, args["scope"])
                    val body = args["body"] as Map<*, *>
                    val ids = args["ids"] as List<*>
                    val old = args["retained"] as List<*>
                    require(ids.size + old.size <= 8 && ids.distinct() == ids && old.distinct() == old)
                    val selected = ids.map { requireNotNull(files).get(scope, it as String) }
                    var total = selected.sumOf { it.bytes.toLong() }
                    val retained = old.map {
                        val ref = it as Map<*, *>
                        require(name == "editWorkQueueItem" && ref.keys == setOf("path", "bytes"))
                        total += ref.positive("bytes").also { size -> require(size <= FILE_LIMIT) }
                        ref.text("path").also { path ->
                            require(Regex("attachment-[a-f0-9]{64}[.][a-zA-Z0-9_.-]{1,179}").matches(path) &&
                                ".." !in path && !path.endsWith("."))
                        }
                    }
                    require(total <= TOTAL_LIMIT && segment.matches(scope.owner))
                    if (name == "stageSessionAttachments") {
                        require(scope.kind == "chat" && selected.isNotEmpty())
                        require(body.isEmpty() || body.keys == setOf("clientMessageId", "prompt") &&
                            creationId.matches(body.text("clientMessageId")) && body.text("prompt").toByteArray().size <= 102400)
                        val binding = if (body.isEmpty()) body else body + ("names" to selected.map { it.name })
                        return Operation(route("sessions/${scope.owner}/attachments"),
                            upload = Upload(binding, selected, retained, false))
                    }
                    if (name == "spawnStandalone") {
                        require(scope.kind == "standalone" && scope.instance == body.text("clientRequestId"))
                        require(body.keys.all { it in chatStrings || it in setOf("prompt", "clientRequestId",
                            "harness", "useMemories", "expectedMemoryKey", "approvalMode", "expectedApprovalMode") })
                        require(body.text("prompt").isNotBlank() && body.text("prompt").toByteArray().size <= 102400)
                        checkChatFields(body)
                        return Operation(route("sessions"), standaloneLaunch = true, upload = Upload(body + mapOf("kind" to "worker",
                            "mode" to "chat"), selected, retained, false))
                    }
                    require(segment.matches(scope.project))
                    require(body.text("prompt").toByteArray().size in (if (body["draft"] == true) 0 else 1)..102400)
                    if (name != "editWorkQueueItem") require(creationId.matches(body.text("clientRequestId")))
                    if (name == "spawnSession") {
                        require(scope.kind == "launch" && scope.owner == scope.project)
                        return Operation(route("sessions"), upload = Upload(launchFields(body) + mapOf("projectId" to scope.project,
                            "mode" to "chat", "kind" to "worker", "async" to true), selected, retained, false))
                    }
                    val edit = name == "editWorkQueueItem"
                    if (!edit) require(body["draft"] == (name == "createFileDraft"))
                    if (name == "createPendingItem") require(scope.instance == scope.project && scope.draft != "edit")
                    val payload = queueFields(body, scope, edit)
                    val suffix = if (edit) "/${scope.owner}" else ""
                    Operation(route("projects/${scope.project}/work-queue/items$suffix"),
                        upload = Upload(payload, selected, retained, true), edit = edit)
                }
                "promoteQueuedSessionConversationTurn" -> {
                    fields("sessionId", "turnId", "body")
                    val source = args.identifier("turnId")
                    val body = args["body"] as Map<*, *>
                    require(body.keys == setOf("conversationId", "activeTurnId", "providerTurnId", "prefix"))
                    for (key in listOf("conversationId", "activeTurnId", "providerTurnId"))
                        require(body.text(key).length in 1..512 && body.text(key).isNotBlank())
                    val prefix = (body["prefix"] as List<*>).map {
                        val item = it as Map<*, *>
                        require(item.keys == setOf("turnId", "messageId", "revision"))
                        item.identifier("turnId")
                        require(item.text("messageId").length in 1..512)
                        item + ("revision" to if (item["revision"] == 0.0) 0L else item.positive("revision"))
                    }
                    require(prefix.isNotEmpty() && prefix.last()["turnId"] == source)
                    require(prefix.map { it["turnId"] }.distinct().size == prefix.size)
                    val url = route("sessions/${args.identifier("sessionId")}/conversation/turns/$source/steer")
                    Operation(url, json.toJson(body + ("prefix" to prefix)))
                }
                "interruptSessionConversationTurn" -> {
                    fields("sessionId")
                    Operation(route("sessions/${args.identifier("sessionId")}/conversation/interrupt"), "", noContent = true)
                }
                "steerSessionConversationTurn", "sendSessionConversationMessage" -> {
                    val steer = name == "steerSessionConversationTurn"
                    val extra = if (steer) "recoverOnly" else "excerpts"
                    if (extra in args) fields("sessionId", "text", "clientMessageId", extra)
                    else fields("sessionId", "text", "clientMessageId")
                    require(creationId.matches(args.text("clientMessageId")))
                    val recovery = "recoverOnly" in args
                    if (steer) require(recovery)
                    if (recovery) require(args["recoverOnly"] == true && args.text("text").isEmpty())
                    else require(args.text("text").toByteArray().size in 1..102400)
                    val body = args.filterKeys { it != "sessionId" }.toMutableMap()
                    if ("excerpts" in args) {
                        val quote = (args["excerpts"] as List<*>).single() as Map<*, *>
                        require(quote.keys == setOf("conversationId", "messageId", "revision", "text"))
                        for (key in listOf("conversationId", "messageId")) require(quote.text(key).length in 1..512)
                        require(quote.text("text").toByteArray().size in 1..24576)
                        val revision = if (quote["revision"] == 0.0) 0L else quote.positive("revision")
                        body["excerpts"] = listOf(quote + ("revision" to revision))
                    }
                    val action = if (steer) "steer" else "messages"
                    Operation(route("sessions/${args.identifier("sessionId")}/conversation/$action"), json.toJson(body))
                }
                "downloadConversationImage" -> attachment(origin, args, prompt = true, save = false)
                "downloadWorkQueueAttachment" -> attachment(origin, args, prompt = false, save = false)
                "listSessionArtifactVersions", "previewVersion", "openHtmlArtifact" -> {
                    val path = args.artifactPath()
                    val session = "sessions/${args.identifier("sessionId")}"
                    if (name == "listSessionArtifactVersions") {
                        fields("sessionId", "path")
                        return Operation(route("$session/artifact-versions").newBuilder().addQueryParameter("path", path).build())
                    }
                    val html = name == "openHtmlArtifact"
                    if (html) {
                        val keys = setOf("projectId", "sessionId", "createdAt", "artifactId", "path", "version", "size", "fingerprint", "light")
                        require(args.keys == keys || args["saved"] == true && (
                            args.keys == keys + "saved" ||
                            args.keys == keys + "saved" + "reader" && Regex("[a-f0-9-]{36}").matches(args.text("reader")) ||
                            args.keys == keys + "saved" + "verifyOnly" && args["verifyOnly"] == true))
                        require(path.isHtmlArtifact() &&
                            ':' !in path && path.none { it in '\u202a'..'\u202e' || it in '\u2066'..'\u2069' })
                    } else {
                        fields("sessionId", "path", "version", "page", "size", "fingerprint")
                        require(!path.isHtmlArtifact())
                    }
                    val size = args.integer("size", 0.0)
                    if (!html && size > FILE_LIMIT) fail(Status.LIMIT)
                    val hash = args.text("fingerprint")
                    require(Regex("[0-9a-f]{64}").matches(hash))
                    val page = if (html) 1L else args.positive("page")
                    require(page <= 2000)
                    val version = args.positive("version")
                    val url = originalUrl(origin, args.identifier("sessionId"), path, version)
                    if (html) Operation(url, html = HtmlArtifact(pin(args, args["saved"] == true), args["light"] as Boolean, args["verifyOnly"] == true))
                    else Operation(url, preview = Preview(path, page.toInt() - 1, hash, size.toInt()))
                }
                "getSessionArtifactVersion" -> {
                    fields("sessionId", "version", "path")
                    val path = args.text("path")
                    require(!path.isHtmlArtifact())
                    require(path.length in 1..1024 && path.split('/').all { segment.matches(it) })
                    val url = route("sessions/${args.identifier("sessionId")}/artifact-versions/${args.positive("version")}")
                    Operation(url.newBuilder().addQueryParameter("path", path).build())
                }
                else -> fail(Status.CANCELLED)
            }
        }
    }
}
