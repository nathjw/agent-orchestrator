package io.aoagents.android

import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okio.Buffer
import org.junit.Assert.*
import org.junit.Test

class OperationTest {
    private val url = destination("https://example.invalid", false)
    private fun operation(name: String, args: String = "{}") = Operation.from(url, name, json.fromJson(args) as Map<*, *>)
    private val file = """{"name":"note.txt","mimeType":"text/plain","data":"YWJj"}"""
    private val draft = """{"projectId":"lab","body":{"title":"Title","prompt":"Try","laneId":"one","clientRequestId":"abc","draft":true,"attachments":[$file]}}"""
    private val move = """{"projectId":"lab","itemId":"item","body":{"revision":3,"laneId":"one"}}"""
    private val download = """{"sessionId":"task","version":2,"path":"results/a.txt"}"""

    @Test fun automationReadsAreBoundedAndOwnerSpecific() {
        val page = mapOf("limit" to 25.0, "cursor" to "MjU")
        val owner = mapOf("automationId" to "automation-1")
        val base = "/api/v1/automations"
        for ((name, args, expected) in listOf(
            Triple("listAutomations", page + ("cursor" to ""), "$base?limit=25"),
            Triple("listAutomations", page + ("projectId" to "lab"), "$base?limit=25&projectId=lab&cursor=MjU"),
            Triple("listHostAutomationRuns", page, "$base/runs?limit=25&cursor=MjU"),
            Triple("listAutomations", page + ("archived" to true), "$base?limit=25&archived=true&cursor=MjU"),
            Triple("getAutomation", owner, "$base/automation-1"),
            Triple("previewAutomationCheckpoint", owner + ("name" to "state.md"), "$base/automation-1/checkpoint/state.md"),
            Triple("getAutomationRun", owner + ("runId" to "run-1"), "$base/automation-1/runs/run-1"),
            Triple("listAutomationSources", emptyMap<String, Any>(), "$base/sources"),
            Triple("listAutomationChecks", page + owner, "$base/automation-1/checks?limit=25&cursor=MjU"),
            Triple("listAutomationVersions", page + owner, "$base/automation-1/versions?limit=25&cursor=MjU"),
            Triple("listAutomationRuns", page + owner, "$base/automation-1/runs?limit=25&cursor=MjU")
        )) {
            val op = Operation.from(url, name, args)
            assertEquals(expected, op.url.toString().removePrefix("https://example.invalid"))
            assertTrue(op.jsonRead)
            assertNull(op.post)
            for (bad in listOf("runId" to "../other", "body" to "{}", "url" to "/other", "automationId" to "../other", "projectId" to "",
                "limit" to 0.0, "limit" to 51.0, "limit" to 1.5, "cursor" to "a&b", "cursor" to "x".repeat(1025))) {
                assertThrows(Exception::class.java) { Operation.from(url, name, args + bad) }
            }
        }
        assertThrows(Exception::class.java) { Operation.from(url, "listAutomationRuns", page) }
        assertThrows(Exception::class.java) { Operation.from(url, "getAutomationRun", owner) }
        for (bad in listOf("", "state.html", "../state.md", "nul.txt", "a%2fb.md", "x".repeat(91) + ".txt")) {
            assertThrows(Exception::class.java) { Operation.from(url, "previewAutomationCheckpoint", owner + ("name" to bad)) }
        }
        assertTrue(Operation.from(url, "previewAutomationCheckpoint", owner + ("name" to "state.json")).largeRead)
        assertThrows(Exception::class.java) { Operation.from(url, "listAutomationVersions", owner) }
        assertThrows(Exception::class.java) { Operation.from(url, "deleteAutomation", owner) }
    }

    @Test fun automationControlsOnlyAcceptReviewedIdsAndAttempts() {
        val owner = mapOf("automationId" to "digest")
        val request = mapOf("requestId" to "confirmed", "expectedRevision" to 2.0)
        for ((op, suffix) in mapOf("resetAutomationCheckpoint" to "reset-checkpoint",
            "retryAutomationFinalization" to "retry-finalization", "runAutomationNow" to "run-now", "archiveAutomation" to "archive",
            "restoreAutomation" to "restore", "retryAutomationRun" to "retry", "stopAutomationRun" to "stop",
            "releaseAutomationRun" to "release", "skipAutomationRun" to "skip")) {
            val selected = op.endsWith("Run") || op == "retryAutomationFinalization"
            val args = if (selected) owner + ("runId" to "one") else owner
            val body = request.toMutableMap()
            if (suffix == "reset-checkpoint" || suffix == "retry-finalization") body["expectedGeneration"] = 0.0
            if (selected) body["expectedAttempt"] = 0.0
            if (suffix == "skip") body["reason"] = "No longer needed"
            fun call(fields: Map<*, *>) = Operation.from(url, op, args + ("body" to fields))
            val result = call(body)
            assertEquals("/api/v1/automations/digest" + (if (selected) "/runs/one" else "") + "/$suffix", result.url.encodedPath)
            assertFalse(result.jsonRead)
            assertEquals(body, json.fromJson(result.post!!))
            for (value in listOf(true, false, "true", 1.0, null)) {
                val override = body + ("markPendingOverride" to value)
                if (op == "runAutomationNow" && value is Boolean) assertEquals(override, json.fromJson(call(override).post!!))
                else assertThrows(Exception::class.java) { call(override) }
            }
            for (field in body.keys) assertThrows(Exception::class.java) { call(body - field) }
            for (extra in listOf("expectedGeneration" to -1.0, "expectedGeneration" to 1.5, "expectedRevision" to 0.0, "expectedAttempt" to -1.0, "expectedAttempt" to 0.1,
                "enabled" to true, "accountId" to "other", "requestId" to "", "reason" to "é".repeat(257))) {
                assertThrows(Exception::class.java) { call(body + extra) }
            }
            for (extra in listOf("runId" to "../bad", "automationId" to "../bad", "url" to "other")) {
                assertThrows(Exception::class.java) { Operation.from(url, op, args + extra + ("body" to body)) }
            }
        }
    }

    @Test fun linearOperationsBindCatalogScopeLabelAndTypedFilters() {
        val root = "f".repeat(64)
        val id = "11111111-1111-4111-8111-111111111111"
        val discovery = mapOf("kind" to "labels", "scope" to root, "after" to "page_2==")
        fun call(op: String, body: Map<*, *>) = Operation.from(url, op, mapOf("body" to body))
        val read = call("discoverAutomationLinear", discovery)
        assertTrue(read.jsonRead)
        assertEquals("/api/v1/automations/sources/linear", read.url.encodedPath)
        for (bad in listOf("token" to "secret", "after" to "x".repeat(513), "kind" to "workspace", "kind" to "issues", "scope" to id))
            assertThrows(Exception::class.java) { call("discoverAutomationLinear", discovery + bad) }
        val source = mapOf("source" to "linear.issue.label.added", "scope" to "$root.$id")
        assertTrue(call("testAutomationSource", source).jsonRead)
        assertFalse(call("resyncAutomationSource", source + ("expectedGaps" to 1.0)).jsonRead)
        val priority = mapOf("integer" to 0.0)
        val rule = mapOf("field" to "priority", "operator" to "equals", "value" to priority)
        val trigger = source + mapOf("kind" to "event", "match" to "all", "permission" to "automation.linear.read", "filters" to listOf(rule))
        val fields = mapOf("issueId" to mapOf("text" to id), "labelId" to mapOf("text" to id), "priority" to priority)
        val sample = mapOf("id" to "$id/$id", "occurredAt" to "2026-12-10T10:00:00Z", "fields" to fields)
        val preview = mapOf("trigger" to trigger, "samples" to listOf(sample, sample + ("fields" to (fields - "labelId"))))
        assertTrue(call("previewAutomationEvents", preview).jsonRead)
        val create = mapOf("kind" to "worker", "target" to "standalone", "trigger" to trigger, "enabled" to true,
            "prompt" to "Triage", "displayName" to "Issue", "requestId" to "a", "harness" to "codex", "approvalMode" to "default",
            "useMemories" to false, "memoryScope" to "")
        assertFalse(call("createAutomation", create).jsonRead)
        for (bad in listOf("permission" to "automation.github-actions.read", "scope" to root, "match" to "any",
            "filters" to listOf(rule + ("value" to mapOf("integer" to 5.0))), "filters" to listOf(rule + ("field" to "labelId"))))
            assertThrows(Exception::class.java) { call("createAutomation", create + ("trigger" to trigger + bad)) }
        assertThrows(Exception::class.java) { call("previewAutomationEvents", preview + ("trigger" to trigger + ("scope" to "$root." + id.replace('1', '2')))) }
    }

    @Test fun workflowOperationsUseOnlyBoundedHostScopesAndConfirmedGaps() {
        val root = "a".repeat(64)
        val scope = "$root.9007199254740993"
        val source = mapOf("source" to "github.workflow.completed", "scope" to scope)
        val discovery = mapOf("kind" to "workflows", "scope" to root, "page" to 200.0)
        fun call(name: String, body: Map<*, *>) = Operation.from(url, name, mapOf("body" to body))
        val resync = source + ("expectedGaps" to 2.0)
        val calls = listOf(Triple("discoverAutomationWorkflows", discovery, "workflows"),
            Triple("testAutomationSource", source, "test"), Triple("resyncAutomationSource", resync, "resync"))
        for ((name, body, suffix) in calls) {
            val result = call(name, body)
            assertEquals("/api/v1/automations/sources/$suffix", result.url.encodedPath)
            assertEquals(suffix != "resync", result.jsonRead)
            assertEquals(body, json.fromJson(result.post!!))
            for (bad in listOf("url" to "https://github.com", "token" to "abc", "scope" to "../x", "source" to "other",
                "page" to 201.0, "page" to 0.5, "expectedGaps" to -1.0))
                assertThrows(Exception::class.java) { call(name, body + bad) }
        }
        assertThrows(Exception::class.java) { call("resyncAutomationSource", source) }
        assertThrows(Exception::class.java) { call("resyncAutomationSource", resync + ("scope" to root)) }
        val rule = mapOf("field" to "conclusion", "operator" to "equals", "value" to mapOf("text" to "failure"))
        val trigger = source + mapOf("kind" to "event", "match" to "all", "permission" to "automation.github-actions.read", "filters" to listOf(rule))
        val fields = mapOf("workflowId" to mapOf("text" to "9007199254740993"), "attempt" to mapOf("integer" to 2.0))
        val sample = mapOf("id" to "1/2", "occurredAt" to "2026-12-10T10:00:00Z", "fields" to fields)
        val preview = mapOf("trigger" to trigger, "samples" to listOf(sample))
        assertTrue(call("previewAutomationEvents", preview).jsonRead)
        val create = mapOf("kind" to "worker", "target" to "standalone", "trigger" to trigger, "enabled" to true,
            "prompt" to "Triage", "displayName" to "Build", "requestId" to "a", "harness" to "codex", "approvalMode" to "default",
            "useMemories" to false, "memoryScope" to "")
        assertFalse(call("createAutomation", create).jsonRead)
        for (bad in listOf("scope" to root, "permission" to "automation.task-completions.read", "scope" to "$root.0",
            "filters" to listOf(rule + ("field" to "runLink")), "filters" to listOf(rule + ("field" to "taskId"))))
            assertThrows(Exception::class.java) { call("createAutomation", create + ("trigger" to trigger + bad)) }
        assertThrows(Exception::class.java) { call("previewAutomationEvents", preview + ("trigger" to trigger + ("scope" to "$root.1"))) }
    }

    @Test fun openingTriggersRequireTheMatchingPermissionRepositoryAndFields() {
        fun call(name: String, body: Map<*, *>) = Operation.from(url, name, mapOf("body" to body))
        val scope = "a".repeat(64)
        for (pr in listOf(true, false)) {
            val source = mapOf("source" to if (pr) "github.pull_request.opened" else "github.issue.opened", "scope" to scope)
            val permission = if (pr) "automation.github-pulls.read" else "automation.github-issues.read"
            val field = if (pr) "draft" else "label"
            val value = if (pr) mapOf("boolean" to false) else mapOf("text" to "bug")
            val rule = mapOf("field" to field, "operator" to "equals", "value" to value)
            val trigger = source + mapOf("kind" to "event", "permission" to permission, "match" to "all", "filters" to listOf(rule))
            val fields = mapOf(field to value, "number" to mapOf("integer" to 42.0), "action" to mapOf("text" to "opened"))
            val sample = mapOf("id" to "1/opened", "occurredAt" to "2026-12-10T10:00:00Z", "fields" to fields)
            val preview = mapOf("trigger" to trigger, "samples" to listOf(sample))
            assertTrue(call("previewAutomationEvents", preview).jsonRead)
            assertTrue(call("testAutomationSource", source).jsonRead)
            assertFalse(call("resyncAutomationSource", source + ("expectedGaps" to 1.0)).jsonRead)
            val create = mapOf("kind" to "worker", "target" to "standalone", "trigger" to trigger, "enabled" to true,
                "prompt" to "Triage", "displayName" to "Opening", "requestId" to "a", "harness" to "codex", "approvalMode" to "default",
                "useMemories" to false, "memoryScope" to "")
            assertFalse(call("createAutomation", create).jsonRead)
            for (bad in listOf("scope" to "$scope.1", "permission" to "automation.github-actions.read",
                "filters" to listOf(rule + ("field" to if (pr) "label" else "baseBranch")),
                "filters" to listOf(rule + ("value" to mapOf("integer" to 1.0))))) {
                assertThrows(Exception::class.java) { call("createAutomation", create + ("trigger" to trigger + bad)) }
            }
            assertThrows(Exception::class.java) {
                call("previewAutomationEvents", preview + ("samples" to listOf(sample + ("origin" to listOf("worker")))))
            }
            for (bad in listOf("link", "body", "title", "targetBranch", "branch", "url")) {
                val unsafe = sample + ("fields" to fields + (bad to mapOf("text" to "untrusted")))
                assertThrows(Exception::class.java) { call("previewAutomationEvents", preview + ("samples" to listOf(unsafe))) }
            }
        }
    }

    @Test fun taskCompletionPreviewAndWritesAreScopedAndTyped() {
        val rule = mapOf("field" to "epoch", "operator" to "differs", "value" to mapOf("integer" to 2.0))
        val trigger = mapOf("kind" to "event", "source" to "ao.task.completed", "scope" to "lab", "match" to "any",
            "permission" to "automation.task-completions.read", "filters" to listOf(rule))
        val fields = mapOf("projectId" to mapOf("text" to "lab"), "automationOrigin" to mapOf("boolean" to false))
        val sample = mapOf("id" to "one:1", "occurredAt" to "2026-12-10T10:00:00Z", "fields" to fields)
        val preview = mapOf("automationId" to "digest", "trigger" to trigger, "samples" to listOf(sample))
        fun check(body: Map<*, *>) = Operation.from(url, "previewAutomationEvents", mapOf("body" to body))
        val op = check(preview)
        assertTrue(op.jsonRead)
        assertEquals("/api/v1/automations/events/preview", op.url.encodedPath)
        assertTrue(op.post!!.contains("\"integer\":2}"))
        for (bad in listOf("automationId" to "../x", "requestId" to "a", "samples" to List(51) { sample },
            "samples" to listOf(sample + ("url" to "x")), "samples" to listOf(sample + ("fields" to
                (fields + ("projectId" to mapOf("text" to "other"))))))) {
            assertThrows(Exception::class.java) { check(preview + bad) }
        }
        val create = mapOf("target" to "worktree", "projectId" to "different", "kind" to "worker", "enabled" to true,
            "harness" to "codex", "approvalMode" to "default", "useMemories" to true, "memoryScope" to "project",
            "prompt" to "Read", "displayName" to "Digest", "requestId" to "a", "trigger" to trigger)
        fun save(body: Map<*, *>) = Operation.from(url, "createAutomation", mapOf("body" to body))
        assertFalse(save(create).jsonRead)
        val patch = create - "kind" - "enabled" + ("expectedRevision" to 1.0)
        fun edit(body: Map<*, *>) = Operation.from(url, "updateAutomation", mapOf("automationId" to "digest", "body" to body))
        assertTrue(edit(patch).patchSettings)
        assertTrue(edit(patch + mapOf("trigger" to mapOf("kind" to "timer"), "timezone" to "UTC", "rrule" to "FREQ=DAILY")).patchSettings)
        assertThrows(Exception::class.java) { edit(patch - "expectedRevision") }
        assertThrows(Exception::class.java) { edit(patch + ("rrule" to "FREQ=DAILY")) }
        assertThrows(Exception::class.java) { save(create + ("timezone" to "UTC")) }
        for (bad in listOf("source" to "other", "scope" to "../other", "kind" to "unknown", "permission" to "admin",
            "harness" to "codex", "filters" to emptyList<Any>(), "filters" to List(33) { rule },
            "filters" to listOf(rule + ("value" to mapOf("integer" to 1.5))),
            "filters" to listOf(rule + ("value" to mapOf("text" to "1"))),
            "filters" to listOf(rule + ("operator" to "contains")), "filters" to listOf(rule + ("token" to "x")))) {
            val invalid = "trigger" to (trigger + bad)
            assertThrows(Exception::class.java) { check(preview + invalid) }
            assertThrows(Exception::class.java) { save(create + invalid) }
        }
    }

    @Test fun mergePreviewAndWritesUseOnlyRepositoryScopedJournalFields() {
        val scope = "github.com/acme/repo"
        val rule = mapOf("field" to "targetBranch", "operator" to "equals", "value" to mapOf("text" to "main"))
        val trigger = mapOf("kind" to "event", "source" to "ao.pr.merged", "scope" to scope, "match" to "all",
            "permission" to "automation.pr-merges.read", "filters" to listOf(rule))
        val fields = mapOf("repository" to mapOf("text" to scope), "prNumber" to mapOf("integer" to 431.0),
            "stackLayer" to mapOf("integer" to 2.0), "attribution" to mapOf("text" to "ao"), "automationOrigin" to mapOf("boolean" to false))
        fun preview(values: Map<*, *>) = Operation.from(url, "previewAutomationEvents", mapOf("body" to mapOf(
            "trigger" to trigger, "samples" to listOf(mapOf("id" to "431:a", "occurredAt" to "2026-12-10T10:00:00Z", "fields" to values)))))
        fun save(value: Map<*, *>) = Operation.from(url, "createAutomation", mapOf("body" to mapOf(
            "target" to "standalone", "kind" to "worker", "enabled" to true, "harness" to "codex",
            "approvalMode" to "default", "useMemories" to false, "memoryScope" to "", "prompt" to "Read",
            "displayName" to "Notes", "requestId" to "a", "trigger" to value)))
        assertTrue(preview(fields).jsonRead)
        assertFalse(save(trigger).jsonRead)
        for (bad in listOf("scope" to "github.com/../repo", "scope" to "https://example.org/a/b",
            "permission" to "automation.task-completions.read", "filters" to listOf(rule + ("field" to "taskId")))) {
            assertThrows(Exception::class.java) { save(trigger + bad) }
        }
        for (key in listOf("taskId", "repository", "token", "stackLayer")) {
            assertThrows(Exception::class.java) { preview(fields + (key to mapOf("text" to "other"))) }
        }
    }

    @Test fun standaloneAutomationCallsAreNarrowAndConditional() {
        val profile = mapOf("harness" to "codex", "approvalMode" to "default", "useMemories" to false, "memoryScope" to "", "accountId" to "test", "model" to "demo", "effort" to "low")
        val preview = profile + mapOf("target" to "standalone", "count" to 3.0, "cron" to "30 8 * * 1-5", "timezone" to "UTC")
        val create = preview - "count" - "cron" + mapOf("kind" to "worker", "enabled" to false, "requestId" to "a",
            "displayName" to "Digest", "prompt" to "Read", "rrule" to "FREQ=DAILY")
        val owner = mapOf("automationId" to "digest")
        val pause = mapOf("enabled" to false, "expectedRevision" to 2.0, "requestId" to "p")
        val edit = pause - "enabled" + profile + mapOf("prompt" to "Write", "displayName" to "Report")
        fun call(name: String, body: Map<String, Any>) = Operation.from(url, name,
            (if (name == "updateAutomation") owner else emptyMap()) + ("body" to body))
        assertEquals("/api/v1/automations/capabilities", operation("getAutomationCapabilities").url.encodedPath)
        assertThrows(Exception::class.java) { Operation.from(url, "getAutomationCapabilities", owner) }
        assertEquals("projectId=lab", Operation.from(url, "getAutomationCapabilities", mapOf("projectId" to "lab")).url.encodedQuery)
        assertThrows(Exception::class.java) { Operation.from(url, "getAutomationCapabilities", mapOf("projectId" to "../lab")) }
        assertThrows(Exception::class.java) { call("updateAutomation", pause + ("target" to "standalone")) }
        assertTrue(call("previewAutomation", preview).jsonRead)
        assertTrue(call("previewAutomation", preview - "model" - "effort" + ("accountId" to "")).jsonRead)
        assertThrows(Exception::class.java) { call("createAutomation", create - "approvalMode") }
        assertFalse(call("createAutomation", create).jsonRead)
        assertTrue(call("updateAutomation", pause).patchSettings)
        assertTrue(call("updateAutomation", edit).patchSettings)
        val config = mapOf("model" to "demo", "permissions" to "default", "effort" to "low")
        val lead = mapOf("agent" to "codex", "agentConfig" to config)
        val grant = mapOf("hostId" to "h_test", "projectId" to "lab", "laneId" to "lane-1",
            "maxDrafts" to 2.0, "expiresAt" to "2030-01-01T00:00:00Z", "lead" to lead)
        val revoke = "revokeDraftGrant" to true
        val revokeOnly = pause - "enabled" + revoke
        assertTrue(call("updateAutomation", revokeOnly).patchSettings)
        for (invalid in listOf(revokeOnly - "requestId", revokeOnly - "expectedRevision",
            revokeOnly + ("revokeDraftGrant" to false), revokeOnly + ("prompt" to "changed"),
            revokeOnly + ("target" to "standalone"), revokeOnly + ("confirmCheckpointGeneration" to 1.0))) {
            assertThrows(Exception::class.java) { call("updateAutomation", invalid) }
        }
        call("updateAutomation", edit + revoke)
        call("previewAutomation", preview + owner + revoke)
        assertThrows(Exception::class.java) { call("createAutomation", create + revoke) }
        assertThrows(Exception::class.java) { call("updateAutomation", pause + revoke) }
        for ((op, body) in listOf("previewAutomation" to preview, "createAutomation" to create, "updateAutomation" to (edit + ("target" to "standalone")))) {
            val allowed = body + ("draftGrant" to grant)
            call(op, allowed)
            call(op, body + ("draftGrant" to (grant + ("markPending" to true))))
            call(op, allowed + mapOf("target" to "worktree", "projectId" to "lab"))
            assertThrows(Exception::class.java) { call(op, allowed + revoke) }
            assertThrows(Exception::class.java) { call(op, allowed + mapOf("target" to "worktree", "projectId" to "other")) }
            for (bad in listOf("laneId" to "../bad", "maxDrafts" to 11.0, "maxDrafts" to 1.5,
                "projectId" to "", "expiresAt" to "later", "promote" to true, "markPending" to "true", "markPending" to 1.0, "markPending" to null,
                "lead" to (lead + ("agentConfig" to (config + ("useMemories" to true)))))) {
                assertThrows(Exception::class.java) { call(op, body + ("draftGrant" to (grant + bad))) }
            }
        }
        val generation = "confirmCheckpointGeneration"
        val move = edit + ("target" to "standalone")
        assertTrue(call("updateAutomation", move + (generation to 0.0)).patchSettings)
        val continuation = "continueConversation"
        val compact = "compactAfterSuccess"
        for (key in listOf(continuation, compact)) {
            assertThrows(Exception::class.java) { call("updateAutomation", pause + (key to true)) }
            assertThrows(Exception::class.java) { call("createAutomation", create + (key to "true")) }
        }
        assertThrows(Exception::class.java) { call("updateAutomation", edit + (continuation to false)) }
        assertThrows(Exception::class.java) { call("createAutomation", create + (compact to true)) }
        assertTrue(call("updateAutomation", edit + (compact to false)).patchSettings)
        val file = "checkpointName"
        val confirmed = edit + (generation to 1.0)
        assertTrue(call("updateAutomation", confirmed + (file to "")).patchSettings)
        assertThrows(Exception::class.java) { call("updateAutomation", edit + (file to "state.json")) }
        assertThrows(Exception::class.java) { call("updateAutomation", pause + (file to "state.json")) }
        for ((op, body) in listOf("previewAutomation" to preview, "createAutomation" to create, "updateAutomation" to confirmed)) {
            val continued = body + mapOf(continuation to true, compact to true, file to "state.json")
            assertEquals(continued, json.fromJson(call(op, continued).post!!))
            assertThrows(Exception::class.java) { call(op, continued + (continuation to false)) }
            assertThrows(Exception::class.java) { call(op, continued + (compact to 1.0)) }
            call(op, body + (file to "state.json"))
            for (bad in listOf("../a.md", "CON.txt", "a..b.csv", "a.exe", "x".repeat(91) + ".md"))
                assertThrows(Exception::class.java) { call(op, body + (file to bad)) }
        }
        assertThrows(Exception::class.java) { call("updateAutomation", pause + (generation to 1.0)) }
        assertThrows(Exception::class.java) { call("updateAutomation", move + (generation to -1.0)) }
        assertThrows(Exception::class.java) { call("updateAutomation", move + (generation to 1.5)) }
        assertThrows(Exception::class.java) { call("createAutomation", create + (generation to 1.0)) }
        for ((op, body) in listOf("previewAutomation" to preview, "createAutomation" to create, "updateAutomation" to edit)) {
            val memories = body + mapOf("useMemories" to true, "memoryScope" to "host")
            call(op, memories)
            val project = memories + mapOf("target" to "worktree", "projectId" to "lab")
            call(op, project)
            call(op, project + ("memoryScope" to "project"))
            call(op, memories + ("target" to "standalone"))
            assertThrows(Exception::class.java) { call(op, project - "projectId") }
            assertThrows(Exception::class.java) { call(op, project + ("projectId" to "../lab")) }
            assertThrows(Exception::class.java) { call(op, project + ("branch" to "private")) }
            call(op, body + mapOf("harness" to "deepseek-harness", "approvalMode" to "auto"))
            call(op, body + mapOf("harness" to "claude-code", "approvalMode" to "bypass-permissions"))
            assertThrows(Exception::class.java) { call(op, body - "useMemories" - "memoryScope") }
            assertThrows(Exception::class.java) { call(op, memories + ("memoryScope" to "project")) }
            assertThrows(Exception::class.java) { call(op, memories + mapOf("harness" to "claude-code", "approvalMode" to "bypass-permissions")) }
            for (bad in listOf("approvalMode" to "auto", "approvalMode" to "accept-edits", "approvalMode" to "bypass-permissions",
                "harness" to "opencode-v2", "memoryScope" to "host", "expectedMemoryKey" to "a".repeat(64),
                "projectId" to "lab", "mode" to "chat", "useMemories" to true, "target" to "project",
                "accountId" to " ", "model" to "x".repeat(257), "prompt" to "é".repeat(2049), "expectedRevision" to 1.5,
                "requestId" to "", "count" to 17.0, "automationId" to "../other")) {
                assertThrows(Exception::class.java) { call(op, body + bad) }
            }
        }
        assertThrows(Exception::class.java) { call("previewAutomation", preview + ("rrule" to "FREQ=DAILY")) }
        assertThrows(Exception::class.java) { call("updateAutomation", pause - "expectedRevision") }
        assertThrows(Exception::class.java) { call("updateAutomation", pause + ("prompt" to "other")) }
        assertThrows(Exception::class.java) { Operation.from(url, "updateAutomation", mapOf("automationId" to "..", "body" to pause)) }
    }

    @Test fun conversationImageIsARevisionNotAPath() {
        val token = "a".repeat(64)
        val request = mapOf("sessionId" to "task", "sequence" to 5.0, "token" to token, "bytes" to 11.0,
            "identity" to "attachment-$token.png", "mimeType" to "image/png", "name" to "map.png", "thumbnail" to true)
        val op = Operation.from(url, "downloadConversationImage", request)
        assertEquals("/api/v1/sessions/task/conversation/image", op.url.encodedPath)
        assertEquals("sequence=5&token=$token", op.url.query)
        assertTrue(op.preview!!.thumbnail)
        val original = request + mapOf("thumbnail" to false, "bytes" to FILE_LIMIT.toDouble())
        assertEquals(FILE_LIMIT, Operation.from(url, "downloadConversationImage", original).preview!!.size)
        assertThrows(Failure::class.java) { Operation.from(url, "downloadConversationImage", original + ("bytes" to FILE_LIMIT + 1.0)) }
        val archive = original + mapOf("name" to "Survey.zip", "mimeType" to "application/zip", "identity" to "attachment-$token.zip")
        val zip = Operation.from(url, "downloadConversationImage", archive)
        assertEquals("/api/v1/sessions/task/conversation/attachment", zip.url.encodedPath)
        assertEquals("sequence=5&token=$token", zip.url.query)
        for (bad in listOf("thumbnail" to true, "reviewId" to "review", "token" to "", "mimeType" to "text/html"))
            assertThrows(Exception::class.java) { Operation.from(url, "downloadConversationImage", archive + bad) }
        val brief = original + mapOf("name" to "Brief.md", "mimeType" to "text/markdown", "identity" to "attachment-$token.md")
        val markdown = Operation.from(url, "downloadConversationImage", brief)
        assertEquals(zip.url, markdown.url)
        assertFalse(markdown.preview!!.thumbnail)
        for (bad in listOf("thumbnail" to true, "reviewId" to "review", "mimeType" to "text/html", "name" to "Brief.html"))
            assertThrows(Exception::class.java) { Operation.from(url, "downloadConversationImage", brief + bad) }
        assertEquals(16, overviewSample(4096, 3072, true))
        for (bad in listOf("token" to "../map", "bytes" to 16777217.0, "name" to "https://host/p.png",
            "identity" to "attachment-1.png", "path" to "file", "sessionId" to "../task", "mimeType" to "image/svg+xml",
            "sequence" to 0.5, "thumbnail" to "true")) {
            assertThrows(Exception::class.java) { Operation.from(url, "downloadConversationImage", request + bad) }
        }
    }

    @Test fun reviewerOperationsAreOwnerSpecificAndBounded() {
        val base = "/api/v1/reviews/panel-b/conversation"
        val owner = """{"reviewId":"panel-b"}"""
        val read = operation("getReviewerConversation", """{"reviewId":"panel-b","beforeSequence":22,"limit":4}""")
        assertEquals(base, read.url.encodedPath)
        assertEquals("promptFiles=true&mobilePage=true&limit=4&beforeSequence=22", read.url.query)
        assertTrue(read.largeRead)
        val pass = """"reviewId":"panel-b","expectedRunId":"run-b","expectedConversationId":"panel-thread","expectedActiveBranchId":"panel-thread:root""""
        val send = """{$pass,"text":"Which trail?","clientMessageId":"once"}"""
        val message = operation("sendReviewerConversationMessage", send)
        assertEquals("$base/messages", message.url.encodedPath)
        assertFalse(message.post!!.contains("reviewId"))
        assertEquals("expectedRunId=run-b&expectedConversationId=panel-thread&expectedActiveBranchId=panel-thread:root", message.url.query)
        val model = """{$pass,"body":{"model":"river","reasoningEffort":"high"}}"""
        assertEquals("$base/models", operation("listReviewerConversationModels", owner).url.encodedPath)
        assertTrue(operation("setReviewerConversationSettings", model).patchSettings)
        assertEquals("$base/settings", operation("setReviewerConversationSettings", model).url.encodedPath)
        assertEquals(message.url.query, operation("setReviewerConversationSettings", model).url.query)
        val stop = """{$pass,"expectedTurnId":"active","expectedProviderTurnId":"turn:1&x=y"}"""
        val interrupt = operation("interruptReviewerConversationTurn", stop)
        assertEquals("turn:1&x=y", interrupt.url.queryParameter("expectedProviderTurnId"))
        assertEquals("panel-thread:root", interrupt.url.queryParameter("expectedActiveBranchId"))
        assertEquals(5, interrupt.url.querySize)
        assertEquals("$base/interrupt", interrupt.url.encodedPath)
        assertTrue(interrupt.noContent)
        val target = """"reviewId":"panel-b","requestId":"0","expected":{"conversationId":"c","activityId":"a","revision":0}"""
        val decision = """{$target,"decisionId":"deny"}"""
        val input = """{$target,"content":{"path":"upper"}}"""
        assertEquals("$base/approvals/0/resolve", operation("resolveReviewerConversationApproval", decision).url.encodedPath)
        assertEquals("$base/inputs/0/resolve", operation("resolveReviewerConversationInput", input).url.encodedPath)
        for ((name, good) in listOf("getReviewerConversation" to owner, "sendReviewerConversationMessage" to send,
            "setReviewerConversationSettings" to model, "listReviewerConversationModels" to owner,
            "resolveReviewerConversationApproval" to decision, "resolveReviewerConversationInput" to input,
            "interruptReviewerConversationTurn" to stop)) {
            for (bad in listOf(good.replace("reviewId", "sessionId"), good.replace("panel-b", "../lead"),
                good.dropLast(1) + ""","url":"https://example.invalid"}""")) {
                assertThrows(Exception::class.java) { operation(name, bad) }
            }
        }
        for ((name, bad) in listOf(
            "getReviewerConversation" to """{"reviewId":"a","limit":25}""",
            "getReviewerConversation" to """{"reviewId":"a","outputLimit":1}""",
            "getReviewerConversation" to """{"reviewId":"a","beforeSequence":0}""",
            "sendReviewerConversationMessage" to send.replace(""","expectedActiveBranchId":"panel-thread:root"""", ""),
            "setReviewerConversationSettings" to model.replace("panel-thread:root", ""),
            "interruptReviewerConversationTurn" to stop.replace("panel-thread:root", "x".repeat(513)),
            "interruptReviewerConversationTurn" to owner,
            "interruptReviewerConversationTurn" to stop.replace("active", " "),
            "interruptReviewerConversationTurn" to stop.replace("expectedProviderTurnId", "provider"),
            "sendReviewerConversationMessage" to send.replace("run-b", ""),
            "sendReviewerConversationMessage" to send.replace("expectedRunId", "runId"),
            "setReviewerConversationSettings" to model.replace("panel-thread", "x".repeat(513)),
            "sendReviewerConversationMessage" to send.replace("once", ""),
            "sendReviewerConversationMessage" to send.replace("Which trail?", "x".repeat(102401)),
            "sendReviewerConversationMessage" to send.dropLast(1) + ""","attachments":[]}""",
            "setReviewerConversationSettings" to model.replace("model", "approvalMode"),
            "resolveReviewerConversationInput" to input.replace("revision", "decisionId"),
            "resolveReviewerConversationApproval" to decision.replace("expected", "policy"),
            "steerReviewerConversationTurn" to send, "resumeReviewer" to owner)) {
            assertThrows(Exception::class.java) { operation(name, bad) }
        }
    }

    @Test fun switchOnlyPostsThePositiveWorkflowRevision() {
        val name = "switchToImplementation"
        val request = """{"sessionId":"lead","expectedRevision":7}"""
        for (n in listOf("1", "7", "9007199254740991")) {
            val change = operation(name, request.replace("7", n))
            assertEquals("/api/v1/sessions/lead/workflow/implement", change.url.encodedPath)
            assertNull(change.url.query)
            assertFalse(change.put)
            assertEquals("""{"expectedRevision":$n}""", change.post)
        }
        for (bad in listOf("0", "-1", "0.1", "1.5", "null", "true", "\"7\"", "{}", "9007199254740992"))
            assertThrows(Exception::class.java) { operation(name, request.replace("7", bad)) }
        for (bad in listOf("", "..", "../other", "a/b", "%2f", "x?y", "x".repeat(129)))
            assertThrows(Exception::class.java) { operation(name, request.replace("lead", bad)) }
        for (bad in listOf("{}", """{"sessionId":"lead"}""", """{"expectedRevision":1}""",
            request.replace("\"lead\"", "1"), request.replace("expectedRevision", "revision"),
            request.replace("}", ""","workflowRef":"team.test@1"}"""), request.replace("}", ""","enabled":true}""")))
            assertThrows(Exception::class.java) { operation(name, bad) }
    }

    @Test fun projectPolicyRequiresCurrentMappedScopeAndDiscardsProjectResponses() {
        val live = "c".repeat(64)
        val revision = "b".repeat(64)
        val args = """{"sessionId":"lead","projectId":"lab","revision":"$revision","approvalRevision":"$live","sourceHarness":"codex","permissions":"default"}"""
        val save = operation("setProjectPermissions", args)
        val forget = operation("forgetProjectPermissions", args)
        assertEquals("/api/v1/projects/lab/permissions", save.url.encodedPath)
        assertTrue(save.patchSettings)
        assertFalse(save.delete)
        assertEquals(mapOf("permissions" to "default", "sourceHarness" to "codex"), json.fromJson(save.post!!))
        assertEquals(save.url, forget.url)
        assertTrue(forget.delete)
        assertNull(forget.post)
        val project = mapOf("projectId" to "lab", "name" to "Lab", "revision" to revision, "worker" to "auto")
        val policy = mapOf("sessionId" to "lead", "conversationId" to "thread", "harness" to "codex", "revision" to live,
            "approvalMode" to "default", "approvalModes" to listOf("default", "auto"), "providerBusy" to false, "project" to project)
        val body = mapOf("options" to emptyList<Any>(), "approvalPolicy" to policy)
        for (op in listOf(save, forget)) {
            val scope = op.approval!!
            scope.check(body)
            for (bad in listOf(policy - "project", policy + ("sessionId" to "child"), policy + ("revision" to revision),
                policy + ("approvalMode" to "auto"), policy + ("harness" to "claude-code"), policy + ("providerBusy" to true),
                policy + ("project" to project + ("revision" to live)), policy + ("project" to project + ("worker" to "plan")),
                policy + ("project" to project + ("config" to "private")), policy + ("project" to project + ("projectId" to "other"))))
                assertThrows(Failure::class.java) { scope.check(body + ("approvalPolicy" to bad)) }
            val receipt = mapOf("project" to mapOf("id" to "lab", "path" to "private", "config" to mapOf("token" to "private")))
            assertTrue(scope.project!!.receipt(200, receipt).isEmpty())
            assertTrue(scope.project.receipt(403, receipt).isEmpty())
            assertEquals(mapOf("code" to "DEVICE_REVOKED"), scope.project.receipt(401, receipt + ("code" to "DEVICE_REVOKED")))
            assertThrows(Failure::class.java) { scope.project.receipt(200, mapOf("project" to mapOf("id" to "other"))) }
        }
        for (name in listOf("setProjectPermissions", "forgetProjectPermissions")) {
            for (bad in listOf(args.replace("lab", "a/b"), args.replace("lead", ".."), args.replace("lab", "__standalone__"),
                args.replace("default", "plan"), args.replace("codex", "unknown"), args.replace(live, "bad"),
                args.replace(revision, "bad"), args.replace("\"lab\"", "42"), args.replace("}", ""","path":"other"}""")))
                assertThrows(Exception::class.java) { operation(name, bad) }
        }
    }

    @Test fun reviewerSettingsPreserveIdentityAndRequireAnEnabledPrimary() {
        val session = """{"sessionId":"lead"}"""
        val primary = """{"id":"primary","harness":"codex","disabled":false,"agentConfig":{"model":"atlas","effort":"high","useMemories":true}}"""
        val second = """{"id":"additional-1","harness":"codex","disabled":true,"agentConfig":{"permissions":"auto"}}"""
        val save = """{"sessionId":"lead","reviewers":[$primary,$second]}"""
        val get = operation("getTaskReviewerSettings", session)
        assertNull(get.post)
        assertEquals("/api/v1/sessions/lead/reviews/settings", get.url.encodedPath)
        val put = operation("setTaskReviewerSettings", save)
        assertTrue(put.put)
        assertEquals(get.url, put.url)
        assertEquals("""{"reviewers":[$primary,$second]}""", put.post)
        assertThrows(Exception::class.java) { operation("getTaskReviewerSettings", save) }
        for (bad in listOf(session, save.replace("lead", "../other"), save.replace("false", "true"),
            save.replace("additional-1", "primary"), save.replace("additional-1", ""),
            save.replace("disabled", "remove"), save.replace("auto", "unknown"), save.replace("codex", ""),
            save.replace("useMemories", "account"), save.replace("[$primary,$second]", "[]"),
            save.replace(second, (1..9).joinToString(",") { second.replace("additional-1", "extra-$it") }))) {
            assertThrows(Exception::class.java) { operation("setTaskReviewerSettings", bad) }
        }
    }

    @Test fun taskSettingsOnlyAllowExplicitPolicyChanges() {
        val session = """{"sessionId":"child"}"""
        val review = """{"sessionId":"child","enabled":false}"""
        val merge = """{"sessionId":"lead","enabled":true,"revision":0}"""
        val get = operation("getTaskAutoMerge", session)
        assertEquals("/api/v1/sessions/child/auto-merge", get.url.encodedPath)
        assertNull(get.post)
        assertFalse(get.put)
        val change = operation("setSessionAutoReview", review)
        assertTrue(change.put)
        assertEquals("/api/v1/sessions/child/auto-review", change.url.encodedPath)
        assertEquals("""{"enabled":false}""", change.post)
        for (revision in listOf("0", "7", "9007199254740991")) {
            val save = operation("setTaskAutoMerge", merge.replace("0", revision))
            assertTrue(save.put)
            assertEquals("/api/v1/sessions/lead/auto-merge", save.url.encodedPath)
            assertEquals("""{"enabled":true,"revision":$revision}""", save.post)
        }
        for ((op, args) in listOf("getTaskAutoMerge" to session, "setSessionAutoReview" to review, "setTaskAutoMerge" to merge)) {
            for (bad in listOf("{}", args.replace(Regex("lead|child"), "../other"), args.replace("}", ""","extra":true}"""),
                args.replace("sessionId", "taskId"))) assertThrows(Exception::class.java) { operation(op, bad) }
        }
        assertThrows(Exception::class.java) { operation("getTaskAutoMerge", review) }
        assertThrows(Exception::class.java) { operation("setSessionAutoReview", merge) }
        assertThrows(Exception::class.java) { operation("setTaskAutoMerge", review) }
        for (bad in listOf("null", "1", "\"true\"", "{}")) {
            assertThrows(Exception::class.java) { operation("setSessionAutoReview", review.replace("false", bad)) }
            assertThrows(Exception::class.java) { operation("setTaskAutoMerge", merge.replace("true", bad)) }
        }
        for (bad in listOf("null", "true", "\"0\"", "-1", "1.5", "9007199254740992")) {
            assertThrows(Exception::class.java) { operation("setTaskAutoMerge", merge.replace("0", bad)) }
        }
    }

    @Test fun policyOnlyPatchesMappedReviewedChoices() {
        val revision = "e".repeat(64)
        val read = operation("listSessionConversationConfigOptions", """{"sessionId":"task"}""")
        assertEquals("true", read.url.queryParameter("approvalPolicy"))
        val settings = "setSessionConversationTurnSettings"
        val name = "setSessionConversationConfigOption"
        val args = """{"sessionId":"task","configId":"mode","body":{"approvalRevision":"$revision","value":"acceptEdits"}}"""
        val native = """{"sessionId":"task","body":{"approvalRevision":"$revision","approvalMode":"accept-edits"}}"""
        assertEquals("/api/v1/sessions/task/conversation/settings", operation(settings, native).url.encodedPath)
        val pick = operation(name, args)
        assertTrue(pick.patchSettings)
        assertEquals("/api/v1/sessions/task/conversation/config-options/mode", pick.url.encodedPath)
        for (bad in listOf(args.replace("task", "../task"), args.replace(revision, "old"),
            args.replace("mode", "model"), args.replace("acceptEdits", "build"), args.replace("acceptEdits", "plan"),
            args.replace("acceptEdits", "dontAsk"), args.replace("\"acceptEdits\"", "true"), native))
            assertThrows(Exception::class.java) { operation(name, bad) }
        for (bad in listOf(args, native.replace("accept-edits", "acceptEdits"), native.replace("\"accept-edits\"", "null"),
            native.replace("\"approvalMode\"", "\"model\":\"x\",\"approvalMode\"")))
            assertThrows(Exception::class.java) { operation(settings, bad) }
        val policy = mapOf("sessionId" to "task", "conversationId" to "thread", "harness" to "claude-code",
            "revision" to revision, "approvalMode" to "auto", "approvalModes" to listOf("auto", "accept-edits"), "providerBusy" to false)
        val option = mapOf("id" to "mode", "type" to "select", "currentValue" to "auto", "choices" to listOf(
            mapOf("value" to "auto", "permissionMode" to "auto"), mapOf("value" to "acceptEdits", "permissionMode" to "accept-edits")))
        val response = mapOf("approvalPolicy" to policy, "options" to listOf(option))
        pick.approval!!.check(response)
        val pending = mapOf("approvalPolicy" to policy + mapOf("approvalMode" to "default", "approvalModes" to listOf("default"),
            "approvalModeLimits" to mapOf("confirmationRequired" to true, "requested" to "auto", "unavailable" to listOf("auto"))),
            "options" to listOf(option + mapOf("currentValue" to "default",
                "choices" to listOf(mapOf("value" to "default", "permissionMode" to "default")))))
        operation(name, args.replace("acceptEdits", "default")).approval!!.check(pending)
        assertThrows(Failure::class.java) { pick.approval.check(pending) }
        for (bad in listOf(response + ("options" to emptyList<Any>()), response + ("approvalPolicy" to policy + ("sessionId" to "other")),
            response + ("options" to listOf(option + ("currentValue" to "plan"))),
            response + ("options" to listOf(option + ("currentValue" to "acceptEdits"))),
            response + ("options" to listOf(option + ("category" to "model"))),
            response + ("approvalPolicy" to policy + ("harness" to "opencode-v2")), response + ("options" to listOf(option + ("id" to "other")))))
            assertThrows(Failure::class.java) { pick.approval.check(bad) }
    }

    @Test fun modelEffortOnlyPatchesReviewedSelections() {
        val revision = "b".repeat(64)
        val name = "changeSessionConversationModelEffort"
        val args = """{"sessionId":"task","body":{"revision":"$revision","model":"provider/new","reasoningEffort":""}}"""
        val read = operation("getSessionConversationModelEffort", """{"sessionId":"task"}""")
        assertEquals("/api/v1/sessions/task/conversation/model-effort", read.url.encodedPath)
        assertNull(read.post)
        val change = operation(name, args)
        assertEquals(read.url, change.url)
        assertTrue(change.patchSettings)
        assertEquals("", (json.fromJson(change.post!!) as Map<*, *>)["reasoningEffort"])
        for (bad in listOf(args.replace("task", "../task"), args.replace(revision, "stale"),
            args.replace("model", "approvalMode"), args.replace("model", "configId"),
            args.replace("reasoningEffort", "mode"), args.replace("provider/new", "a".repeat(513)),
            args.replace("provider/new", "bad\\nmodel"), args.replace("\"\"", "true"))) {
            assertThrows(Exception::class.java) { operation(name, bad) }
        }
        assertThrows(Exception::class.java) { operation("setSessionConversationConfigOption", args) }
    }

    @Test fun queueFilePinsExactItemAndOnlySendsReviewParameters() {
        val op = "downloadWorkQueueAttachment"
        val created = "2026-01-01T01:02:03.123456789+10:00"
        val id = "attachment-" + "1".repeat(64) + ".md"
        val args = """{"projectId":"lab","itemId":"wq-1","createdAt":"$created","revision":3,"attachmentId":"$id","name":"Field report.md","mimeType":"text/markdown","bytes":70042,"page":1}"""
        val read = operation(op, args)
        assertNull(read.post)
        assertNull(read.upload)
        assertFalse(read.delete)
        assertEquals("/api/v1/projects/lab/work-queue/items/wq-1/attachment", read.url.encodedPath)
        assertEquals(3, read.url.querySize)
        assertEquals(created, read.url.queryParameter("createdAt"))
        assertEquals("3", read.url.queryParameter("revision"))
        assertEquals(id, read.url.queryParameter("attachmentId"))
        assertEquals(70042, read.preview!!.size)
        assertEquals(16777217, operation(op, args.replace("70042", "16777217")).preview!!.size)
        for (bad in listOf(args.replace("lab", ".."), args.replace("wq-1", "a/b"), args.replace(created, "yesterday"),
            args.replace(":3,", ":0,"), args.replace(id, "../$id"), args.replace("Field", "/Field"),
            args.replace("70042", "0"), args.replace("70042", "52428801"), args.replace(":1}", ":2001}"),
            args.replace("}", ""","url":"https://example.invalid"}"""))) {
            assertThrows(Exception::class.java) { operation(op, bad) }
        }
    }

    @Test fun inboxIsBoundedAndReadOnly() {
        val args = """{"view":"activity","project":"lab","page":1}"""
        val read = operation("getInbox", args)
        assertNull(read.post)
        assertEquals("/api/v1/inbox", read.url.encodedPath)
        assertEquals("lab", read.url.queryParameter("project"))
        for (bad in listOf(args.replace("lab", "../lab"), args.replace("activity", "attention"),
            args.replace("1", "0"), args.replace("1", "1001"), args.replace("}", ""","resolve":true}"""))) {
            assertThrows(Exception::class.java) { operation("getInbox", bad) }
        }
    }

    @Test fun changesAreReadOnlyAndPrFileRequiresBothPins() {
        val session = """"sessionId":"lab-1""""
        val source = """"prNumber":34,"sourceUrl":"https://github.com/example/river/pull/34""""
        val target = """{$session,$source,"path":"src/a & b.ts","expectedTipSha":"${"a".repeat(40)}","expectedBaseSha":"${"b".repeat(40)}"}"""
        val file = operation("getSessionWorkspaceFile", target)
        assertNull(file.post)
        assertEquals("true", file.url.queryParameter("snapshot"))
        assertEquals("src/a & b.ts", file.url.queryParameter("path"))
        assertNull(operation("getSessionWorkspaceFile", """{$session,"path":"src/a.ts"}""").url.queryParameter("snapshot"))
        val range = operation("getSessionWorkspaceCommitSelection", "{$session,$source}")
        assertEquals("/api/v1/sessions/lab-1/workspace/history/selection", range.url.encodedPath)
        assertTrue(range.post!!.contains("[]"))
        for (name in listOf("listReviews", "listSessionPRs", "getSessionWorkspaceManifest")) {
            assertNull(operation(name, "{$session}").post)
            assertThrows(Exception::class.java) { operation(name, """{$session,"resolve":true}""") }
        }
        val stack = """{"id":"34","prUrl":"https://github.com/example/river/pull/34"}"""
        assertEquals("/api/v1/prs/34/stack", operation("getPRStack", stack).url.encodedPath)
        assertThrows(Exception::class.java) { operation("getPRStack", stack.replace("34", "../34")) }
        assertThrows(Exception::class.java) { operation("getSessionWorkspaceCommitSelection", target) }
        for (bad in listOf(target.replace("src/", "../"), target.replace("lab-1", "bad/path"),
            target.replace("expectedBaseSha", "branch"), target.replace("a".repeat(40), "main"),
            target.replace("34,", "0,"), target.replace("}", ""","editable":true}"""))) {
            assertThrows(Exception::class.java) { operation("getSessionWorkspaceFile", bad) }
        }
    }

    @Test fun externalProviderReceivesOnlyTheValidatedPage() {
        val host = Host("a".repeat(36), "Lab", "https://example.invalid", "id", "private-token", Status.ONLINE)
        val pages = mutableListOf<String>()
        DataChannel({ it() }, {}, browse = { pages.add(it) }).use { channel ->
            channel.bind(host)
            val url = "https://github.com/example/river/pull/34"
            fun open(page: String, main: Boolean = true) {
                val msg = """{"v":1,"id":"1","handle":"${host.handle}","generation":"${channel.generation}","op":"openPullRequest","args":{"url":"$page"}}"""
                channel.receive(ORIGIN, main, msg) { assertFalse(it.contains(host.token)) }
            }
            open(url, false)
            for (bad in listOf("$url?access=abc", "$url#note", url.replace("example", host.token),
                url.replace("example", ".."), url.replace("https", "http"), url.replace("github", "user@github"),
                url.replace("github", "github.com.bad"), url.replace("river", "%2f"), "intent:foo", "javascript:alert(1)")) open(bad)
            open(url)
            assertEquals(listOf(url), pages)
        }
    }

    @Test fun codexSignInAcceptsOnlyDeviceCodesAndOneLoginOperation() {
        val start = """{"agent":"codex","method":"device_code"}"""
        val one = """{"agent":"codex","operationId":"0b4c2c3e-login"}"""
        val started = operation("startAgentUILogin", start)
        assertEquals("/api/v1/agents/codex/auth/operations", started.url.encodedPath)
        assertEquals("""{"method":"device_code"}""", started.post)
        assertFalse(started.jsonRead)
        for ((name, remove) in listOf("getAgentUILogin" to false, "cancelAgentUILogin" to true)) {
            val op = operation(name, one)
            assertEquals("/api/v1/agents/codex/auth/operations/0b4c2c3e-login", op.url.encodedPath)
            assertEquals(remove, op.delete)
            assertEquals(!remove, op.jsonRead)
            assertNull(op.post)
            for (bad in listOf(one.replace("codex", "claude-code"), one.replace("0b4c", "../0b4c"), start,
                one.replace("}", ""","code":"x"}"""))) assertThrows(Exception::class.java) { operation(name, bad) }
        }
        for (bad in listOf(start.replace("codex", "claude-code"), start.replace("device_code", "api_key"),
            start.replace("device_code", "browser"), start.replace("}", ""","secret":"x"}"""), """{"agent":"codex"}"""))
            assertThrows(Exception::class.java) { operation("startAgentUILogin", bad) }
        val probe = operation("probeAgent", """{"agent":"codex"}""")
        assertEquals("/api/v1/agents/codex/probe", probe.url.encodedPath)
        assertTrue(probe.jsonRead)
        assertThrows(Exception::class.java) { operation("probeAgent", """{"agent":"grok"}""") }
    }

    @Test fun deviceCodeOpensOnlyTheFixedCodexPage() {
        val host = Host("a".repeat(36), "Lab", "https://example.invalid", "id", "private-token", Status.ONLINE)
        val pages = mutableListOf<String>()
        val copied = mutableListOf<String>()
        DataChannel({ it() }, {}, copy = { copied.add(it) }, browse = { pages.add(it) }).use { channel ->
            channel.bind(host)
            fun open(args: String, main: Boolean = true): String {
                var result = ""
                channel.receive(ORIGIN, main, """{"v":1,"id":"1","handle":"${host.handle}","generation":"${channel.generation}","op":"openCodexDevicePage","args":$args}""") { result = it }
                return result
            }
            assertEquals("", open("""{"code":"ABCD-12345"}""", false))
            for (bad in listOf("{}", """{"code":"abcd-12345"}""", """{"code":"ABCD-123456"}""", """{"code":"private-token"}""",
                """{"code":"ABCD-12345","url":"https://example.invalid"}""")) assertTrue(open(bad).contains("CANCELLED"))
            assertTrue(pages.isEmpty() && copied.isEmpty())
            assertTrue(open("""{"code":"ABCD-12345"}""").contains("200"))
            assertEquals(listOf("https://auth.openai.com/codex/device"), pages)
            assertEquals(listOf("ABCD-12345"), copied)
        }
    }

    @Test fun workflowOperationsBindOriginalEvidenceAndIsolateReceiptChecks() {
        val hash = "a".repeat(64)
        val pins = """"sessionId":"lead","run":"run-1","revision":4,"key":"$hash","evidence":"$hash","requestId":"once""""
        val choice = """{$pins,"choice":"revise","notes":"Check tests"}"""
        val lookup = """{$pins,"operation":"recheck"}"""
        val decide = operation("decideWorkflowGate", choice)
        assertEquals("/api/v1/sessions/lead/workflow/run", decide.url.encodedPath)
        assertTrue(decide.post!!.contains("\"revision\":4,"))
        assertFalse(decide.post.contains("sessionId"))
        assertFalse(operation("decideWorkflowGate", lookup).post!!.contains("choice"))
        for (bad in listOf(choice.replace("lead", "../lead"), choice.replace(":4,", ":4.1,"),
            choice.replace("Check tests", "é".repeat(8193)), choice.replace(hash, "short"),
            choice.replace("notes", "actor"), lookup.replace("recheck", "restart"),
            lookup.replace("}", ""","choice":"approve"}"""))) {
            assertThrows(Exception::class.java) { operation("decideWorkflowGate", bad) }
        }
        val history = """{"sessionId":"lead","beforeRevision":4}"""
        assertEquals("beforeRevision=4", operation("getWorkflowRun", history).url.encodedQuery)
        assertEquals("draftFor=run-1", operation("getWorkflowRun", """{"sessionId":"lead","draftFor":"run-1"}""").url.encodedQuery)
        assertThrows(Exception::class.java) { operation("getWorkflowRun", history.replace(":4", ":0")) }
    }

    @Test fun queueEditorChecksNestedSettingsAndKeepsNumbersIntegral() {
        val review = """{"harness":"codex","agentConfig":{"useMemories":false}}"""
        val agent = """"lead":{"agent":"codex","agentConfig":{"model":"test","permissions":"auto"}}"""
        val settings = """{$agent,"taskAgents":[],"reviewer":$review,"mode":"chat","autoReview":true,"maxCostUsd":7}"""
        val fields = """"prompt":"Try","laneId":"one","title":"Test","category":"bug","dependencyIds":["a"],"parallelisable":true"""
        val body = """{$fields,"settings":$settings,"draft":false,"revision":2,"taskGroup":{"id":"group","revision":4}}"""
        val scope = """{"project":"lab","owner":"item","instance":"sample","version":"2","kind":"queue","draft":"edit"}"""
        val args = """{"scope":$scope,"ids":[],"retained":[],"body":$body}"""
        val preset = """{"name":"Reader","harness":"codex","agentConfig":{"model":"test","permissions":"default"}}"""
        val primary = review.replace("false", """false,"permissions":"accept-edits" """)
        val support = """{"harness":"deepseek-harness","agentConfig":{"permissions":"bypass-permissions"}}"""
        val roles = args.replace("""[],"reviewer":$review""",
            """[$preset],"reviewer":$primary,"additionalReviewers":[$support]""")
        val wire = Buffer()
        operation("editWorkQueueItem", roles).upload!!.writeTo(wire)
        val sent = json.fromJson(wire.readUtf8()) as Map<*, *>
        assertEquals((json.fromJson(roles) as Map<*, *>)["body"], sent - "attachments")
        for (mode in listOf("default", "auto", "accept-edits", "bypass-permissions")) {
            for (bad in listOf("1", "true", "null", "{}", "[]", "\"\"", "\"ask\"", "\"bypassPermissions\"")) {
                assertThrows(Exception::class.java) {
                    operation("editWorkQueueItem", roles.replace("\"$mode\"", bad))
                }
            }
        }
        for (required in listOf("auto", "default")) {
            assertThrows(Exception::class.java) {
                operation("editWorkQueueItem", roles.replace(""","permissions":"$required" """.trim(), ""))
            }
        }
        val op = operation("editWorkQueueItem", args)
        val buffer = Buffer()
        op.upload!!.writeTo(buffer)
        assertTrue(op.edit)
        assertFalse(buffer.readUtf8().contains(".0"))
        for (bad in listOf(args.replace("7", "7.5"), args.replace("test", "x").replace("model", "url"),
            args.replace("[\"a\"]", "[\"item\"]"), args.replace("version\":\"2", "version\":\"3"),
            args.replace("codex", "unknown"), args.replace("4", "0"))) {
            assertThrows(Exception::class.java) { operation("editWorkQueueItem", bad) }
        }
        assertThrows(Exception::class.java) {
            operation("createFileDraft", args.replace("\"revision\":2", "\"clientRequestId\":\"one\""))
        }
        val workflow = args.replace("\"mode\"", "\"workflowRef\":\"lab.research@1\",\"mode\"")
        val key = "b".repeat(64)
        val reviewed = workflow.replace("\"revision\":2", "\"workflowReaderKey\":\"$key\",\"revision\":2")
        val newScope = """{"project":"lab","owner":"lab","instance":"lab","version":"1","kind":"queue","draft":"new"}"""
        val create = reviewed.replace(scope, newScope).replace("\"revision\":2", "\"clientRequestId\":\"proposal\"")
        for ((name, request) in listOf("editWorkQueueItem" to reviewed, "createPendingItem" to create)) {
            operation(name, request).upload!!.writeTo(buffer)
            assertEquals(key, (json.fromJson(buffer.readUtf8()) as Map<*, *>)["workflowReaderKey"])
        }
        for (bad in listOf(workflow, reviewed.replace(key, "invalid"), reviewed.replace("\"draft\":false", "\"draft\":true"),
            reviewed.replace("\"workflowRef\":\"lab.research@1\",", ""))) {
            assertThrows(Exception::class.java) { operation("editWorkQueueItem", bad) }
        }
        val panel = """{"autoReview":true,"autoMerge":true,"draft":false,"reviewers":[$review]}"""
        val preview = """{"queue":$panel,"projectId":"lab","worker":"codex","workflowRef":"test@1","taskType":"implementation","fileCount":2,"promptProvided":true}"""
        assertTrue(operation("previewWorkflow", preview).post!!.contains("\"queued\":true"))
        assertThrows(Exception::class.java) { operation("previewWorkflow", preview.replace("autoMerge", "other")) }
    }

    @Test fun returnToDraftCountsTitleCodePoints() {
        val title = "a".repeat(119) + "🧭"
        val args = """{"projectId":"lab","itemId":"item","body":{"revision":3,"laneId":"one","title":"$title","prompt":"Try","draft":true}}"""
        val op = operation("returnWorkQueueDraft", args)
        assertEquals(title, (json.fromJson(op.post!!) as Map<*, *>)["title"])
        assertThrows(Exception::class.java) { operation("returnWorkQueueDraft", args.replace(title, title + "a")) }
    }

    @Test fun queueManagementOnlyUsesRevisionedProjectItems() {
        val path = "/api/v1/projects/lab/work-queue/items/item"
        val item = """"projectId":"lab","itemId":"item""""
        val deletion = """{$item,"revision":3}"""
        val cancel = """{$item,"body":{"revision":3}}"""
        val draft = """{$item,"body":{"revision":3,"draft":true,"title":"Keep","prompt":"Try","laneId":"one"}}"""
        val down = move.replace("one", """one","afterId":"two""")
        val removed = operation("deleteWorkQueueItem", deletion)
        assertTrue(removed.delete)
        assertEquals(path, removed.url.encodedPath)
        assertEquals("revision=3", removed.url.query)
        assertEquals("$path/cancel", operation("cancelWorkQueueItem", cancel).url.encodedPath)
        assertTrue(operation("returnWorkQueueDraft", draft).put)
        assertEquals(path, operation("returnWorkQueueDraft", draft).url.encodedPath)
        assertTrue(operation("moveWorkQueueItem", down).post!!.contains("afterId"))
        for ((op, args) in listOf("deleteWorkQueueItem" to deletion, "cancelWorkQueueItem" to cancel,
            "returnWorkQueueDraft" to draft, "moveWorkQueueItem" to down)) {
            for (bad in listOf(args.replace("3", "0"), args.replace("3", "1.5"), args.replace("lab", ".."),
                args.replaceFirst("{", """{"actor":"agent","""))) {
                assertThrows(Exception::class.java) { operation(op, bad) }
            }
        }
        assertThrows(Exception::class.java) { operation("returnWorkQueueDraft", draft.replace("true","false")) }
        assertThrows(Exception::class.java) { operation("moveWorkQueueItem", down.replace("two","../")) }
    }

    @Test fun scopedSessionReadsRejectExtraFieldsAndInvalidArguments() {
        val list = """{"project":"lab","kind":"worker","active":false,"limit":40,"cursor":"page_2"}"""
        val url = operation("listSessions", list).url
        assertEquals("/api/v1/sessions", url.encodedPath)
        assertEquals("false", url.queryParameter("active"))
        assertEquals("page_2", url.queryParameter("cursor"))
        assertEquals("true", url.queryParameter("compact"))
        assertNull(url.queryParameter("standaloneChat"))
        val standalone = operation("listSessions", list.replace("lab", "")).url
        assertNull(standalone.queryParameter("project"))
        assertEquals("true", standalone.queryParameter("compact"))
        assertEquals("true", standalone.queryParameter("standaloneChat"))
        val ordered = list.replace("false", "true").replaceFirst("{", """{"sort":"tasks",""")
        assertEquals("tasks", operation("listSessions", ordered).url.queryParameter("sort"))
        for (invalid in listOf(ordered.replace("tasks", "other"), ordered.replace("true", "false"),
            ordered.replace("worker", "orchestrator"), ordered.replace("lab", ""),
            list.replace("40", "51"), list.replace("false", "1"), list.replaceFirst("{", """{"standaloneChat":true,"""),
            list.replace("worker", "all"), list.replace("lab", "../"), list.replace("page_2", "&x=1"))) {
            assertThrows(Exception::class.java) { operation("listSessions", invalid) }
        }
        for ((name, path) in mapOf("getSession" to "sessions/lab", "listTaskAgents" to "sessions/lab/task-agents",
            "listTaskGroups" to "projects/lab/task-groups")) {
            val key = if (name == "listTaskGroups") "projectId" else "sessionId"
            val read = operation(name, """{"$key":"lab"}""")
            assertEquals("/api/v1/$path", read.url.encodedPath)
            assertNull(read.post)
            assertThrows(Exception::class.java) { operation(name, """{"$key":".."}""") }
            assertThrows(Exception::class.java) { operation(name, """{"$key":"lab","url":"override"}""") }
        }
    }

    private val standalone = """{"scope":{"project":"","owner":"standalone","instance":"first","draft":"first","kind":"standalone","version":"1"},
            "ids":[],"retained":[],"body":{"harness":"codex","prompt":"Compare","clientRequestId":"first","useMemories":false}}"""

    @Test fun approvalCatalogAndUploadUseOnlyMappedChatModes() {
        val op = "listChatPermissionModes"
        val read = operation(op, """{"agents":"codex"}""")
        assertNull(read.post)
        assertEquals("/api/v1/agents/chat/permission-modes", read.url.encodedPath)
        assertEquals("agents=codex", read.url.query)
        for (bad in listOf("codex,claude-code", "", "codex&other", "../codex", "unknown"))
            assertThrows(Exception::class.java) { operation(op, """{"agents":"$bad"}""") }
        assertThrows(Exception::class.java) { operation(op, """{"agents":"codex","url":"other"}""") }
        val agent = requireNotNull(read.launchAgent)
        checkLaunchModes(agent, mapOf("agents" to emptyList<String>()))
        val row = mapOf("agent" to "codex", "modes" to listOf("default"))
        checkLaunchModes(agent, mapOf("agents" to listOf(row)))
        for (bad in listOf(listOf(row, row), listOf(row + ("agent" to "claude-code")),
            listOf(row + ("modes" to listOf("plan"))), listOf(row + ("modes" to listOf("auto", "auto")))))
            assertThrows(Failure::class.java) { checkLaunchModes(agent, mapOf("agents" to bad)) }
        for (mode in listOf("default", "accept-edits", "auto", "bypass-permissions")) {
            val sink = Buffer()
            val launch = standalone.replace("false", """false,"approvalMode":"$mode","expectedApprovalMode":"$mode" """)
            operation("spawnStandalone", launch).upload!!.writeTo(sink)
            assertEquals(mode, (json.fromJson(sink.readUtf8()) as Map<*, *>)["approvalMode"])
        }
        for (bad in listOf("1", "true", "null", "{}", "\"manual\"", "\"auto\",\"expectedApprovalMode\":\"default\""))
            assertThrows(Exception::class.java) {
                operation("spawnStandalone", standalone.replace("false", """false,"approvalMode":$bad """))
            }
    }

    @Test fun standaloneWaitsForColdStartBeforeResponseHeaders() {
        MockWebServer().use { server ->
            server.start(java.net.InetAddress.getByName("127.0.0.1"), 0)
            val origin = server.url("/")
            val host = Host("a", "Lab", origin.toString(), "lab", "aod_" + "a".repeat(64), Status.ONLINE)
            server.enqueue(MockResponse().setBody("""{"hostId":"lab","apiVersion":1}"""))
            server.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"BAD_PASSWORD"}"""))
            server.enqueue(MockResponse().setResponseCode(201).setHeadersDelay(12, java.util.concurrent.TimeUnit.SECONDS)
                .setBody("""{"session":{"id":"one"}}"""))
            val op = Operation.from(origin, "spawnStandalone", json.fromJson(standalone) as Map<*, *>)
            Daemon(origin, Work()).use { assertEquals(201, it.execute(host, op) {}["status"]) }
            assertEquals(3, server.requestCount)
        }
    }

    @Test fun standaloneCanOnlyLaunchTheScopedFirstMessage() {
        val launch = standalone
        val sink = Buffer()
        val op = operation("spawnStandalone", launch)
        assertEquals("/api/v1/sessions", op.url.encodedPath)
        op.upload!!.writeTo(sink)
        val body = json.fromJson(sink.readUtf8()) as Map<*, *>
        assertFalse("projectId" in body)
        assertEquals("chat", body["mode"])
        assertEquals("worker", body["kind"])
        for (key in listOf("projectId", "kind", "mode", "taskType", "taskParentId", "workflowRef", "expectedLaunchKey", "attachments", "autoReview", "autoMerge")) {
            assertThrows(Exception::class.java) { operation("spawnStandalone", launch.replace("false", """false,"$key":"other" """)) }
        }
        for (bad in listOf(launch.replace("Compare", " "), launch.replace("false", "true"),
            launch.replace("standalone", "launch"), launch.replace("\"project\":\"\"", "\"project\":\"lab\""),
            launch.replace("first", ".."), launch.replaceFirst("first", "two"))) {
            assertThrows(Exception::class.java) { operation("spawnStandalone", bad) }
        }
        assertThrows(Exception::class.java) { operation("spawnSession", launch) }
        assertThrows(Exception::class.java) { operation("getStandaloneLaunch", """{"worker":"codex","projectId":"lab"}""") }
        assertThrows(Exception::class.java) { operation("getStandaloneReceipt", """{"clientRequestId":"../other"}""") }
        assertNull(operation("getStandaloneLaunch", """{"worker":""}""").url.query)
    }

    @Test fun launchChecksAndUploadsStayProjectScoped() {
        val project = """"projectId":"lab""""
        val preview = """{$project,"workflowRef":"team.research@2","worker":"codex","taskType":"planning","fileCount":2,"promptProvided":true}"""
        val check = operation("previewWorkflow", preview)
        assertEquals("/api/v1/projects/lab/workflows", check.url.encodedPath)
        assertTrue(check.post!!.contains(""""operation":"preview""""))
        assertTrue(check.post.contains(""""fileCount":2,"""))
        for (bad in listOf(preview.replace("lab", ".."), preview.replace(":2,", ":9,"),
            preview.replace("planning", "pr_review"), preview.replace("@2", ""), preview.replace(project, "$project,\"operation\":\"publish\""))) {
            assertThrows(Exception::class.java) { operation("previewWorkflow", bad) }
        }
        val fresh = operation("listAgentAccounts", """{"refresh":true}""")
        assertEquals("/api/v1/agents/accounts", fresh.url.encodedPath)
        assertEquals("refresh=true", fresh.url.encodedQuery)
        assertNull(fresh.post)
        for (bad in listOf("""{"refresh":false}""", """{"refresh":"true"}""", """{"refresh":true,"extra":1}""")) {
            assertThrows(Exception::class.java) { operation("listAgentAccounts", bad) }
        }
        for ((name, args) in mapOf("getTaskTypes" to "{}", "getAgentReadiness" to "{}", "listAgentAccounts" to "{}",
            "getAgentModels" to """{"agent":"codex"}""", "getWorkflowCatalogue" to "{$project}",
            "getTaskLaunch" to """{$project,"worker":""}""", "getTaskReceipt" to """{$project,"clientRequestId":"phone"}""",
            "ensureAgentReadiness" to """{"agentIds":["codex"]}""")) {
            val op = operation(name, args)
            if (name == "ensureAgentReadiness") assertTrue(op.post!!.contains("launch")) else assertNull(op.post)
            assertThrows(Exception::class.java) { operation(name, args.dropLast(1) + (if (args == "{}") "" else ",") + """"extra":1}""") }
        }
        val launch = """{"scope":{"project":"lab","owner":"lab","instance":"lab","draft":"new","kind":"launch","version":"1"},
            "ids":[],"retained":[],"body":{"harness":"codex","prompt":"Check","clientRequestId":"phone","taskType":"implementation",
            "useMemories":false,"expectedLaunchKey":"${"a".repeat(64)}","workflowRef":"team.design@1","workflowReaderKey":"${"b".repeat(64)}","expectedDefaultAccountId":"device","workflowPanelKey":"key",
            "workflowPublisher":{"id":17,"login":"reviewer"}}}"""
        val guarded = launch.replace("codex", "claude-code").replace(":false,", """:false,"expectedApprovalMode":"auto",""")
        assertFalse(operation("spawnSession", guarded).standaloneLaunch)
        val sink = Buffer()
        operation("spawnSession", launch).upload!!.writeTo(sink)
        val payload = sink.readUtf8()
        assertTrue(payload.contains(""""mode":"chat"""") && payload.contains(""""id":17,"""))
        assertTrue(payload.contains(""""workflowReaderKey":"${"b".repeat(64)}""""))
        assertTrue(payload.contains(""""expectedDefaultAccountId":"device""""))
        assertTrue(payload.contains(""""useMemories":false""") && !payload.contains("expectedMemoryKey"))
        val enabled = launch.replace(":false,", """:true,"expectedMemoryKey":"${"c".repeat(64)}",""")
        operation("spawnSession", enabled).upload!!.writeTo(sink)
        val withMemories = sink.readUtf8()
        assertTrue(withMemories.contains(""""useMemories":true""") && withMemories.contains(""""expectedMemoryKey":"${"c".repeat(64)}""""))
        for (bad in listOf(launch.replace("false", "true"), launch.replace("false", "1"), launch.replace("useMemories", "memoryDirectory"),
            enabled.replace("true", "false"), enabled.replace("codex", "claude-code"), enabled.replace("c".repeat(64), "bad"),
            launch.replace("b".repeat(64), "invalid"), launch.replace(""""device"""", """"device","accountId":"a""""),
            launch.replace(":17,", ":1.5,"), launch.replace("implementation", "planning"),
            launch.replace("workflowPanelKey", "approvalMode"), launch.replace("launch", "queue"))) {
            assertThrows(Exception::class.java) { operation("spawnSession", bad) }
        }
    }

    @Test fun directAutomationStaysTypedAndDistinctFromQueueReviewers() {
        val preview = """{"projectId":"lab","workflowRef":"team.build@1","worker":"codex","taskType":"implementation",
            "fileCount":1,"promptProvided":true,"direct":POLICY}"""
        val upload = """{"scope":{"project":"lab","owner":"lab","instance":"lab","draft":"new","kind":"launch","version":"1"},
            "ids":[],"retained":[],"body":{"harness":"codex","prompt":"Check","clientRequestId":"phone","taskType":"implementation",
            "useMemories":false,"expectedLaunchKey":"${"a".repeat(64)}","workflowRef":"team.build@1","workflowReaderKey":"${"b".repeat(64)}",FIELDS}}"""
        fun request(policy: String) = upload.replace("FIELDS", policy.drop(1).dropLast(1))
        for (review in listOf(true, false)) for (merge in listOf(true, false)) {
            val policy = """{"autoReview":$review,"autoMerge":$merge}"""
            val post = json.fromJson(operation("previewWorkflow", preview.replace("POLICY", policy)).post!!) as Map<*, *>
            assertEquals(mapOf("worker" to "codex", "autoReview" to review), post["review"])
            val launch = post["launch"] as Map<*, *>
            assertEquals(false, launch["queued"])
            assertEquals(false, launch["draft"])
            assertEquals(merge, launch["autoMerge"])
            val sink = Buffer()
            operation("spawnSession", request(policy)).upload!!.writeTo(sink)
            val sent = json.fromJson(sink.readUtf8()) as Map<*, *>
            assertEquals(review, sent["autoReview"])
            assertEquals(merge, sent["autoMerge"])
            assertFalse("review" in sent)
        }
        val off = """{"autoReview":false,"autoMerge":false}"""
        val reviewer = """{"harness":"codex","agentConfig":{"model":"atlas","effort":"high","permissions":"default"}}"""
        val roster = """{"autoReview":true,"autoMerge":false,"reviewers":[$reviewer,{"harness":"claude-code"}]}"""
        val post = json.fromJson(operation("previewWorkflow", preview.replace("POLICY", roster)).post!!) as Map<*, *>
        val sink = Buffer()
        operation("spawnSession", request(roster)).upload!!.writeTo(sink)
        val sent = json.fromJson(sink.readUtf8()) as Map<*, *>
        assertEquals((json.fromJson(roster) as Map<*, *>)["reviewers"], sent["reviewers"])
        assertEquals(sent["reviewers"], (post["review"] as Map<*, *>)["reviewers"])
        assertEquals(false, (post["launch"] as Map<*, *>)["queued"])
        for (bad in listOf(roster.replace("model", "token"), roster.replace("codex", ""),
            roster.replace("agentConfig", "disabled"), roster.replace("default", "unsupported"),
            roster.replace(reviewer, List(9) { reviewer }.joinToString(",")))) {
            assertThrows(Exception::class.java) { operation("previewWorkflow", preview.replace("POLICY", bad)) }
            assertThrows(Exception::class.java) { operation("spawnSession", request(bad)) }
        }
        val direct = preview.replace("POLICY", off)
        for (bad in listOf("null", "1", "[]", """"false"""")) {
            for (field in listOf("autoReview", "autoMerge")) {
                val malformed = off.replace("$field\":false", "$field\":$bad")
                assertThrows(Exception::class.java) { operation("previewWorkflow", preview.replace("POLICY", malformed)) }
                assertThrows(Exception::class.java) { operation("spawnSession", request(malformed)) }
            }
        }
        for (bad in listOf(direct.replace("implementation", "planning"), direct.replace(off, """$off,"queue":{}"""),
            direct.replace(off, """{"autoReview":true}"""), direct.replace(off, """{"autoReview":true,"autoMerge":false,"reviewers":[]}"""))) {
            assertThrows(Exception::class.java) { operation("previewWorkflow", bad) }
        }
        for (bad in listOf(request(off).replace("implementation", "planning"),
            request(off).replace(""""autoReview":false""", """"autoReview":false,"workflowPanelKey":"p","workflowPublisher":{"id":1,"login":"user"}"""))) {
            assertThrows(Exception::class.java) { operation("spawnSession", bad) }
        }
    }

    @Test fun chatMemoryContextOnlyAcceptsASession() {
        val name = "getSessionMemoryContext"
        val read = operation(name, """{"sessionId":"task"}""")
        assertEquals("/api/v1/sessions/task/memory-context", read.url.encodedPath)
        assertNull(read.post)
        assertNull(read.url.query)
        for (bad in listOf("""{"sessionId":"../task"}""", """{"sessionId":"task","path":"file"}""")) {
            assertThrows(Exception::class.java) { operation(name, bad) }
        }
    }

    @Test fun chatCommandsAcceptOnlyTheSelectedSession() {
        val args = """{"sessionId":"lab-3"}"""
        val base = "/api/v1/sessions/lab-3/conversation"
        val target = """{"sessionId":"lab-3","expectedConversationId":"field","expectedActiveBranchId":"field:root&x=1"}"""
        val compact = operation("compactSessionConversation", target)
        assertEquals("$base/compact", compact.url.encodedPath)
        assertEquals(2, compact.url.querySize)
        assertEquals("field", compact.url.queryParameter("expectedConversationId"))
        assertEquals("field:root&x=1", compact.url.queryParameter("expectedActiveBranchId"))
        for (bad in listOf(args, target.replace("lab-3", "../lead"), target.replace("field:root&x=1", " "),
            target.replace("field:root&x=1", "a".repeat(513)), target.replace("expectedConversationId", "reviewId"),
            target.replace("\"field\"", "null"), target.dropLast(1) + ""","body":{}}""")) {
            assertThrows(Exception::class.java) { operation("compactSessionConversation", bad) }
        }
        assertEquals("", compact.post)
        assertFalse(compact.noContent)
        val skills = operation("listSessionConversationSkills", args)
        assertEquals("$base/skills", skills.url.encodedPath)
        assertNull(skills.url.query)
        assertNull(skills.post)
        for (name in listOf("compactSessionConversation", "listSessionConversationSkills")) {
            for (bad in listOf("{}", args.replace("lab-3", "../lead"), args.replace("sessionId", "reviewId"),
                """{"sessionId":"lab-3","body":{}}""", """{"sessionId":"lab-3","url":"https://example.invalid"}""")) {
                assertThrows(Exception::class.java) { operation(name, bad) }
            }
        }
        assertThrows(Exception::class.java) { operation("compactReviewerConversation", """{"reviewId":"r"}""") }
    }

    @Test fun chatIsPagedAndOnlyPostsReviewedFields() {
        val page = """{"sessionId":"task","beforeSequence":9,"limit":8}"""
        val read = operation("getSessionConversation", page)
        assertEquals("9", read.url.queryParameter("beforeSequence"))
        assertEquals("8", read.url.queryParameter("limit"))
        assertEquals("true", read.url.queryParameter("mobilePage"))
        assertEquals("true", read.url.queryParameter("steerSummaries"))
        assertEquals("true", read.url.queryParameter("promptFiles"))
        for (bad in listOf(page.replace("9", "0"), page.replace("9", "1.5"), page.replace("8", "25"),
            page.replace("limit", "url"))) {
            assertThrows(Exception::class.java) { operation("getSessionConversation", bad) }
        }
        val send = """{"sessionId":"task","text":"Check","clientMessageId":"key"}"""
        val quote = """{"conversationId":"task:1","messageId":"m1","revision":3,"text":"North"}"""
        val withQuote = send.dropLast(1) + ""","excerpts":[$quote]}"""
        assertTrue(operation("sendSessionConversationMessage", withQuote).post!!.contains(quote))
        assertThrows(Exception::class.java) { operation("sendSessionConversationMessage", withQuote.replace("3", "-1")) }
        assertThrows(Exception::class.java) { operation("steerSessionConversationTurn", withQuote) }
        assertThrows(Exception::class.java) { operation("steerSessionConversationTurn", send) }
        val receipt = send.replace("Check", "").dropLast(1) + ""","recoverOnly":true}"""
        assertTrue(operation("steerSessionConversationTurn", receipt).url.encodedPath.endsWith("/steer"))
        val promote = "promoteQueuedSessionConversationTurn"
        val ref = """{"turnId":"q","messageId":"m","revision":3}"""
        val body = """{"conversationId":"c","activeTurnId":"a","providerTurnId":"p","prefix":[$ref]}"""
        val request = """{"sessionId":"task","turnId":"q","body":$body}"""
        val checked = operation(promote, request)
        assertEquals("/api/v1/sessions/task/conversation/turns/q/steer", checked.url.encodedPath)
        assertEquals(body, checked.post)
        for (bad in listOf(send, request.replace("3", "-1"), request.replace("3", "1.5"),
            request.replace(ref, ""), request.replace(ref, "$ref,$ref"), request.replaceFirst("\"q\"", "\"x\""),
            request.replace("\"q\"", "\"../q\""), request.replace("prefix", "text"),
            request.replace("revision", "text"))) {
            assertThrows(Exception::class.java) { operation(promote, bad) }
        }
        assertThrows(Exception::class.java) { operation("interruptSessionConversationTurn", send) }
        assertTrue(operation("interruptSessionConversationTurn", """{"sessionId":"task"}""").noContent)
    }

    @Test fun taskOperationsStayNarrow() {
        val id = """{"sessionId":"task"}"""
        val hold = """{"sessionId":"task","command":"hold","requestId":"one","expectedRevision":2}"""
        assertTrue(operation("applyTaskCommand", hold).url.encodedPath.endsWith("/workflow"))
        assertTrue(operation("applyTaskCommand", hold.replace("hold", "release_hold")).post!!.contains("release_hold"))
        for (command in listOf("archive", "stop_and_archive", "restore", "reopen")) {
            val input = hold.replace("hold", command)
            val write = operation("applyTaskCommand", input)
            assertEquals("/api/v1/sessions/task/workflow", write.url.encodedPath)
            assertTrue(write.taskLifecycle)
            assertEquals("""{"command":"$command","requestId":"one","expectedRevision":2}""", write.post)
            for (bad in listOf(input.replace(":2", ":0"), input.replace(":2", ":1.5"),
                input.replace("one", ""), input.dropLast(1) + ""","reason":"accepted"}""",
                input.dropLast(1) + ""","projectId":"lab"}""")) {
                assertThrows(Exception::class.java) { operation("applyTaskCommand", bad) }
            }
        }
        val complete = hold.replace("hold", "complete")
        val accept = complete.dropLast(1) + ""","reason":"accepted"}"""
        assertTrue(operation("applyTaskCommand", accept).post!!.contains("accepted"))
        for (bad in listOf(complete, accept.replace("accepted", "prs_settled"), accept.replace(":2", ":0"),
            accept.replace("complete", "hold"), accept.replace("one", ""), hold.replace("hold", "resume"), hold.replace(":2", ":-1"), hold.replace("task", ".."))) {
            assertThrows(Exception::class.java) { operation("applyTaskCommand", bad) }
        }
        val scope = """"sessionId":"task","requestId":"acp:1","expected":{"conversationId":"c","activityId":"a","revision":1}"""
        val answer = """{$scope,"content":{"routes":["one","two"],"note":"north"}}"""
        val approval = """{$scope,"decisionId":"opaque"}"""
        val input = "resolveSessionConversationInput"
        val decision = "resolveSessionConversationApproval"
        assertTrue(operation(input, answer).post!!.contains("accept"))
        assertTrue(operation(decision, approval).noContent)
        assertThrows(Exception::class.java) { operation(input, approval) }
        assertThrows(Exception::class.java) { operation(decision, answer) }
        assertThrows(Exception::class.java) { operation(input, answer.replace("acp:1", "..")) }
        assertThrows(Exception::class.java) { operation(decision, approval.replace("revision", "other")) }
        val resume = """{"sessionId":"task","expectedOpenRevision":3}"""
        assertEquals("3", operation("resumeAgent", resume).url.queryParameter("expectedOpenRevision"))
        assertTrue(operation("resumeAgent", resume).taskLifecycle)
        assertTrue(operation("applyTaskCommand", hold).taskLifecycle)
        assertThrows(Exception::class.java) { operation("resumeAgent", id) }
        assertThrows(Exception::class.java) { operation("resumeAgent", resume.replace(":3", ":-1")) }
        assertNull(operation("getTaskCostLimit", id).post)
        assertThrows(Exception::class.java) { operation("getTaskCostLimit", hold) }
        assertThrows(Exception::class.java) { operation("getTaskUsage", id.replace("sessionId", "projectId")) }
        for (op in listOf("listCoordinationWork", "listReports", "listTaskGroupCosts")) {
            val key = if (op == "listCoordinationWork") "callerSessionId" else "projectId"
            assertNull(operation(op, id.replace("sessionId", key)).post)
            assertThrows(Exception::class.java) { operation(op, id) }
        }
    }

    @Test fun archiveOnlyPostsToTheReviewedRouteAndKeepsArtifacts() {
        val id = """{"sessionId":"task"}"""
        val project = """{"sessionId":"task","projectId":"lab"}"""
        for ((name, args, suffix) in listOf(
            Triple("archiveCompletedSession", project, "archive-completed"),
            Triple("killSession", id, "kill")
        )) {
            val op = operation(name, args)
            assertEquals("/api/v1/sessions/task/$suffix", op.url.encodedPath)
            assertNull(op.url.query)
            assertFalse(op.delete || op.put || op.patchSettings)
            assertEquals(if (args == id) "" else """{"projectId":"lab"}""", op.post)
            assertTrue(op.taskLifecycle)
            for (bad in listOf(if (args == id) project else id, args.replace("task", ".."),
                args.replaceFirst("{", """{"deleteArtifacts":false,"""),
                args.replaceFirst("{", """{"deleteArtifacts":true,"""),
                args.replaceFirst("{", """{"callerSessionId":"agent","""),
                args.replaceFirst("{", """{"path":"kill","""))) {
                assertThrows(Exception::class.java) { operation(name, bad) }
            }
        }
        assertThrows(Exception::class.java) { operation("archiveCompletedSession", project.replace("lab", "../lab")) }
    }

    @Test fun daemonUpdateUsesTheVerifiedIdentityForBothDirections() {
        val id = java.util.UUID.randomUUID().toString()
        val check = mapOf("action" to "check", "requestId" to id)
        val force = check + mapOf("action" to "force", "offeredTag" to "v2.0.0", "forceToken" to "selection")
        for (args in listOf(check + ("offeredTag" to ""), check + ("forceToken" to "x"), check + ("action" to "apply"),
            force + ("action" to "cancel"), force - "forceToken", force + ("hostId" to "other"), force + ("url" to "/"),
            force + ("requestId" to "arbitrary"), force + ("offeredTag" to "../release"), force + ("body" to "{}"))) {
            assertThrows(Exception::class.java) { Operation.from(url, "requestDaemonUpdate", args) }
        }
        for (args in listOf("""{"inspect":true}""", """{"inspect":"0"}""", """{"token":"x"}"""))
            assertThrows(Exception::class.java) { operation("getDaemonUpdate", args) }
        MockWebServer().use { server ->
            server.start(java.net.InetAddress.getByName("127.0.0.1"), 0)
            val origin = server.url("/")
            val host = Host("phone-handle", "Lab", origin.toString(), "lab", "aod_" + "a".repeat(64), Status.ONLINE)
            fun invoke(args: Map<String, String>, response: String, code: Int = 200, failure: Status? = null) {
                val write = "action" in args
                val operation = Operation.from(origin, if (write) "requestDaemonUpdate" else "getDaemonUpdate", args)
                server.enqueue(MockResponse().setBody("""{"hostId":"lab","apiVersion":1}"""))
                server.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"BAD_PASSWORD"}"""))
                server.enqueue(MockResponse().setResponseCode(code).setBody(response))
                Daemon(origin, Work()).use { daemon ->
                    fun execute() = daemon.execute(host, operation, transfer = JsonTransfer {
                        assertFalse("chunk" in it)
                    }) {}
                    if (failure != null)
                        assertEquals(failure, assertThrows(Failure::class.java) { execute() }.status)
                    else assertEquals(code, execute()["status"])
                }
                repeat(2) { assertNull(server.takeRequest().getHeader("Authorization")) }
                val request = server.takeRequest()
                assertEquals("lab", request.getHeader("X-AO-Expected-Host-ID"))
                assertTrue(request.getHeader("Authorization") == "Bearer " + host.token)
                assertEquals("/api/v1/daemon-update" + if ("inspect" in args) "?inspect=1" else "", request.path)
                assertEquals(if (write) "POST" else "GET", request.method)
                if (write) {
                    val expected = if (args == check) check + ("offeredTag" to "") else force
                    assertTrue(json.fromJson(request.body.readUtf8()) == expected + ("hostId" to "lab"))
                } else assertEquals(0L, request.bodySize)
            }
            invoke(emptyMap(), """{"hostId":"lab"}""")
            invoke(mapOf("inspect" to "1"), """{"hostId":"lab"}""")
            invoke(check, """{"hostId":"lab"}""")
            invoke(force, "{", failure = Status.MALFORMED)
            invoke(force, """{"hostId":"other"}""", failure = Status.IDENTITY)
            invoke(emptyMap(), """{"padding":"${"x".repeat(540000)}","hostId":"other"}""", failure = Status.IDENTITY)
            invoke(force, """{"code":"UPDATE_CONFLICT"}""", 409)
        }
    }

    @Test fun renameOnlyPatchesTheVerifiedSessionName() {
        val name = "🌊".repeat(100)
        val body = mapOf("displayName" to name)
        val args = mapOf("sessionId" to "lab-2.a", "body" to body)
        for (bad in listOf("sessionId" to "../other", "sessionId" to "a%2Fb", "sessionId" to "a?b",
            "sessionId" to "", "method" to "POST", "projectId" to "lab", "body" to (body + ("branch" to "main")),
            "body" to mapOf("displayName" to 42), "body" to emptyMap<String, String>(),
            "body" to mapOf("displayName" to "  "), "body" to mapOf("displayName" to name + "a"))) {
            assertThrows(Exception::class.java) { Operation.from(url, "renameSession", args + bad) }
        }
        MockWebServer().use { server ->
            server.start(java.net.InetAddress.getByName("127.0.0.1"), 0)
            val origin = server.url("/")
            val host = Host("a", "Lab", origin.toString(), "lab", "aod_" + "a".repeat(64), Status.ONLINE)
            val op = Operation.from(origin, "renameSession", args)
            assertFalse(op.jsonRead)
            server.enqueue(MockResponse().setBody("""{"hostId":"other","apiVersion":1}"""))
            assertThrows(Failure::class.java) { Daemon(origin, Work()).use { it.execute(host, op) {} } }
            assertNull(server.takeRequest().getHeader("Authorization"))
            server.enqueue(MockResponse().setBody("""{"hostId":"lab","apiVersion":1}"""))
            server.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"BAD_PASSWORD"}"""))
            server.enqueue(MockResponse().setBody(json.toJson(body + mapOf("ok" to true, "sessionId" to "lab-2.a"))))
            Daemon(origin, Work()).use { assertEquals(200, it.execute(host, op) {}["status"]) }
            repeat(2) { assertNull(server.takeRequest().getHeader("Authorization")) }
            val request = server.takeRequest()
            assertEquals("PATCH", request.method)
            assertEquals("/api/v1/sessions/lab-2.a", request.path)
            assertEquals("lab", request.getHeader("X-AO-Expected-Host-ID"))
            assertEquals("Bearer ${host.token}", request.getHeader("Authorization"))
            assertEquals(body, json.fromJson(request.body.readUtf8()))
            assertEquals(4, server.requestCount)
        }
    }

    @Test fun finishRequestsPostOnceToThePairedHost() {
        MockWebServer().use { server ->
            server.start(java.net.InetAddress.getByName("127.0.0.1"), 0)
            val origin = server.url("/")
            val host = Host("a", "Lab", origin.toString(), "lab", "aod_" + "a".repeat(64), Status.ONLINE)
            val accept = """{"command":"complete","reason":"accepted","expectedRevision":2,"requestId":"one"}"""
            for ((name, suffix, body) in listOf(
                Triple("applyTaskCommand", "workflow", accept),
                Triple("archiveCompletedSession", "archive-completed", """{"projectId":"lab"}"""),
                Triple("killSession", "kill", "")
            )) {
                server.enqueue(MockResponse().setBody("""{"hostId":"lab","apiVersion":1}"""))
                server.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"BAD_PASSWORD"}"""))
                server.enqueue(MockResponse().setBody("""{"ok":true,"sessionId":"task","cleanupPending":true}"""))
                val args = json.fromJson(body.ifEmpty { "{}" }) as Map<*, *>
                val operation = Operation.from(origin, name, args + ("sessionId" to "task"))
                Daemon(origin, Work()).use { assertEquals(200, it.execute(host, operation) {}["status"]) }
                repeat(2) { assertNull(server.takeRequest().getHeader("Authorization")) }
                val request = server.takeRequest()
                assertEquals("POST", request.method)
                assertEquals("/api/v1/sessions/task/$suffix", request.path)
                assertEquals("lab", request.getHeader("X-AO-Expected-Host-ID"))
                val payload = request.body.readUtf8()
                if (body.isEmpty()) assertEquals("", payload) else assertEquals(args, json.fromJson(payload))
            }
            assertEquals(9, server.requestCount)
        }
    }

    @Test fun slowTaskLifecycleResponseSurvivesOrdinaryCallAndReadDeadlines() {
        MockWebServer().use { server ->
            server.start(java.net.InetAddress.getByName("127.0.0.1"), 0)
            val origin = server.url("/")
            val host = Host("a", "Lab", origin.toString(), "lab", "aod_" + "a".repeat(64), Status.ONLINE)
            server.enqueue(MockResponse().setBody("""{"hostId":"lab","apiVersion":1}"""))
            server.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"BAD_PASSWORD"}"""))
            server.enqueue(MockResponse().setBody("""{"ok":true}""").setBodyDelay(11, java.util.concurrent.TimeUnit.SECONDS))
            val op = Operation.from(origin, "resumeAgent", mapOf("sessionId" to "task", "expectedOpenRevision" to 3.0))
            Daemon(origin, Work()).use { assertEquals(200, it.execute(host, op) {}["status"]) }
            assertEquals(3, server.requestCount)
        }
    }

    @Test fun queueWritesHaveFixedVerbsPathsAndExactBodies() {
        val root = "/api/v1/projects/lab/work-queue"
        val lane = """"projectId":"lab","laneId":"survey""""
        val create = """{"projectId":"lab","body":{"name":"Field","maxConcurrency":3}}"""
        val reviewed = """{"projectId":"lab","id":"survey","name":"North","createdAt":"2026-01-01T00:00:00.123456789Z","paused":false,"maxConcurrency":2}"""
        val edit = """{$lane,"body":{"reviewed":$reviewed,"name":"Field","maxConcurrency":3}}"""
        val pause = """{$lane,"body":{"reviewed":$reviewed,"paused":true}}"""
        val toggle = """{"projectId":"lab","body":{"revision":3,"running":false}}"""
        val retry = """{"projectId":"lab","itemId":"survey","body":{"revision":3}}"""
        for ((name, args, suffix) in listOf(
            Triple("createWorkQueueLane", create, "/lanes"),
            Triple("updateWorkQueueLane", edit, "/lanes/survey/settings"),
            Triple("updateWorkQueueLane", pause, "/lanes/survey/settings"),
            Triple("deleteWorkQueueLane", "{$lane}", "/lanes/survey"),
            Triple("setProjectWorkQueueRunning", toggle, ""),
            Triple("retryWorkQueueItem", retry, "/items/survey/retry")
        )) {
            val op = operation(name, args)
            assertEquals(root + suffix, op.url.encodedPath)
            assertEquals(name == "deleteWorkQueueLane", op.delete)
            assertEquals(name.startsWith("set") || name == "updateWorkQueueLane", op.put)
            if (op.delete) assertNull(op.post) else assertFalse(op.post!!.contains("3.0"))
            assertThrows(Exception::class.java) { operation(name, args.replace("lab", "../lab")) }
            assertThrows(Exception::class.java) { operation(name, args.replaceFirst("{", """{"method":"GET",""")) }
        }
        for (value in listOf("0", "101", "1.5", "null")) {
            assertThrows(Exception::class.java) { operation("updateWorkQueueLane", edit.replace(":3}", ":$value}")) }
            assertThrows(Exception::class.java) { operation("createWorkQueueLane", create.replace("3", value)) }
        }
        assertTrue(operation("updateWorkQueueLane", edit).post!!.contains(reviewed))
        for (bad in listOf(
            edit.replaceFirst("lab", "other"), edit.replaceFirst("survey", ".."), edit.replaceFirst("survey", "else"),
            edit.replace("false", "null"), edit.replace("2026-", "bad-"), edit.replace(":2}", ":101}"),
            edit.replace("North", "x".repeat(61)), edit.replace(""","maxConcurrency":3""", ""),
            edit.replace(""""name":"North"""", """"url":"bad","name":"North""""),
            pause.replace(""""paused":true""", """"paused":true,"name":"Field"""")
        )) assertThrows(Exception::class.java) { operation("updateWorkQueueLane", bad) }
        assertThrows(Exception::class.java) { operation("updateWorkQueueLane", edit.replace("Field", "x".repeat(61))) }
        assertThrows(Exception::class.java) { operation("deleteWorkQueueLane", "{$lane}".replace("survey", "..")) }
        assertThrows(Exception::class.java) { operation("setProjectWorkQueueRunning", toggle.replace("3", "0")) }
        assertThrows(Exception::class.java) { operation("retryWorkQueueItem", retry.replace("3", "1.5")) }
        assertThrows(Exception::class.java) { operation("updateWorkQueueLane", pause.replace("true", "1")) }
    }

    @Test fun fixedRoutesBodiesAndBoundedFiles() {
        assertEquals("/api/v1/projects/lab/work-queue/items", operation("createDraft", draft).url.encodedPath)
        assertTrue(operation("createDraft", draft).post!!.contains(file))
        assertEquals("""{"revision":3,"laneId":"one"}""", operation("moveWorkQueueItem", move).post)
        val saved = operation("getSessionArtifactVersion", download)
        assertEquals("/api/v1/sessions/task/artifact-versions/2", saved.url.encodedPath)
        assertEquals("results/a.txt", saved.url.queryParameter("path"))
        assertNull(saved.post)
        for (op in listOf("shutdown", "revokeDevice", "https://example.invalid", "/api/v1/mobile", "POST")) {
            assertThrows(Exception::class.java) { operation(op) }
        }
        for (key in listOf("url", "headers", "method", "token", "body")) {
            assertThrows(Exception::class.java) { operation("listProjects", """{"$key":"override"}""") }
        }
        for (id in listOf("..", "a/b", "%2f", "a?x", "#", "x:y", ".", "a".repeat(129))) {
            assertThrows(Exception::class.java) { operation("moveWorkQueueItem", move.replace("lab", id)) }
            assertThrows(Exception::class.java) { operation("getSessionArtifactVersion", download.replace("results", id.replace("/", "/../"))) }
        }
        for (body in listOf(draft.replace("true", "false"), draft.replace("data", "path"),
            draft.replace("YWJj", "A".repeat(131076)), draft.replace("YWJj", "-"), draft.replace(file, "$file,$file"))) {
            assertThrows(Exception::class.java) { operation("createDraft", body) }
        }
        assertThrows(Exception::class.java) { operation("moveWorkQueueItem", move.replace("3", "1.5")) }
    }

    @Test fun onlyTrustedCurrentScopeDispatchesAndRebindDropsQueuedResults() {
        val host = Host("a".repeat(36), "Lab", "https://example.invalid", "id", "not-used", Status.ONLINE)
        val tasks = java.util.concurrent.LinkedBlockingQueue<() -> Unit>()
        val replies = mutableListOf<String>()
        DataChannel({ tasks.add(it) }, {}).use { channel ->
            channel.bind(host)
            val msg = """{"v":1,"id":"1","handle":"${host.handle}","generation":"${channel.generation}","op":"unknown","args":{}}"""
            fun receive(raw: String, origin: String = ORIGIN, main: Boolean = true) {
                channel.receive(origin, main, raw) { replies.add(it) }
            }
            val update = msg.replace("unknown", "getDaemonUpdate")
            receive(update, main = false)
            receive(update, origin = "https://example.invalid")
            receive(update.replace(host.handle, "b".repeat(36)))
            receive(update.replace(channel.generation, "old"))
            receive(msg, main = false)
            receive(msg, origin = "null")
            receive(msg.replace(channel.generation, "stale"))
            receive(msg.replace(host.handle, "b".repeat(36)))
            receive(msg + " ".repeat(262144))
            receive(msg)
            val result = tasks.poll(2, java.util.concurrent.TimeUnit.SECONDS)!!
            channel.bind(host)
            result()
            assertTrue(tasks.isEmpty() && replies.isEmpty())
        }
    }

    @Test fun boundedFramesAndNoPayloadForwarding() {
        val frames = mutableListOf<Map<String, Any>>()
        val raw = "id: 1\nevent: cursor\ndata: {}\n\nevent: heartbeat\ndata: {}\n\n" +
            "id: 2\nevent: session_updated\ndata: " +
            """{"seq":2,"type":"session_updated","projectId":"same","payload":"private"}""" + "\n\n"
        assertThrows(java.io.IOException::class.java) { readChanges(Buffer().writeUtf8(raw)) { frames.add(it) } }
        assertEquals(3, frames.size)
        assertFalse(frames.toString().contains("private"))
        assertThrows(java.io.IOException::class.java) { readChanges(Buffer().writeUtf8("x".repeat(65538))) {} }
    }

    @Test fun verifiedSinglePostPreservesEnvelopeAndBoundsChunkedOrReflectedResponses() {
        MockWebServer().use { server ->
            server.start(java.net.InetAddress.getByName("127.0.0.1"), 0)
            val origin = server.url("/")
            val host = Host("a", "Lab", origin.toString(), "lab", "aod_" + "a".repeat(64), Status.ONLINE)
            fun invoke(response: MockResponse, queue: Boolean = false): Map<String, Any> {
                server.enqueue(MockResponse().setBody("""{"hostId":"lab","apiVersion":1}"""))
                server.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"BAD_PASSWORD"}"""))
                server.enqueue(response)
                return Daemon(origin, Work()).use {
                    val op = if (queue) Operation.from(origin, "getProjectWorkQueue", mapOf("projectId" to "lab"))
                        else Operation.from(origin, "createDraft", json.fromJson(draft) as Map<*, *>)
                    it.execute(host, op) {}
                }
            }
            val result = invoke(MockResponse().setResponseCode(409).setBody(
                """{"code":"CONFLICT","message":"Changed","requestId":"trace","details":{"revision":2}}"""))
            assertEquals(409, result["status"])
            assertEquals("trace", result["requestId"])
            assertTrue((result["body"] as Map<*, *>)["details"] is Map<*, *>)
            repeat(2) { assertNull(server.takeRequest().getHeader("Authorization")) }
            val request = server.takeRequest()
            assertEquals("POST", request.method)
            assertEquals("lab", request.getHeader("X-AO-Expected-Host-ID"))
            assertTrue(request.getHeader("Authorization") == "Bearer ${host.token}")
            assertTrue(request.body.readUtf8().contains("clientRequestId"))
            val tooBig = assertThrows(Failure::class.java) { invoke(MockResponse().setChunkedBody("x".repeat(524289), 4096)) }
            assertEquals(Status.LIMIT, tooBig.status)
            assertThrows(Failure::class.java) { invoke(MockResponse().setBody("""{"leak":"${host.token}"}""")) }
            assertThrows(Failure::class.java) { invoke(MockResponse().setResponseCode(307).addHeader("Location", "/shutdown")) }
            assertEquals(12, server.requestCount)
            val large = """{"items":[],"summary":"${"x".repeat(524289)}"}"""
            assertEquals(200, invoke(MockResponse().setBody(large), queue = true)["status"])
            val oversized = assertThrows(Failure::class.java) {
                invoke(MockResponse().setChunkedBody("x".repeat(3 * 1024 * 1024 + 1), 8192), queue = true)
            }
            assertEquals(Status.MALFORMED, oversized.status)
        }
    }

    @Test
    fun guardedAgentActionsNeverBroadenTheSelection() {
        val revision = "a".repeat(64)
        val guard = """"expectedAgentRevision":"$revision""""
        for (scope in listOf("agent", "task", "project")) {
            val key = if (scope == "project") "projectId" else "sessionId"
            val selection = """"scope":"$scope","$key":"river""""
            val op = operation("stopAgents", """{$selection,$guard}""")
            assertEquals("/api/v1/sessions/stop-agents", op.url.encodedPath)
            assertEquals("{$selection}", op.post)
            assertEquals(revision, op.url.queryParameter("expectedAgentRevision"))
            assertTrue(op.taskLifecycle)
            for (bad in listOf("{$selection}", """{$selection,$guard,"url":"evil"}""",
                """{$selection,$guard}""".replace("river", "../evil"), """{$selection,$guard}""".replace(scope, "host"))) {
                assertThrows(Exception::class.java) { operation("stopAgents", bad) }
            }
        }
        val target = """{"sessionId":"agent-1",$guard}"""
        for (name in listOf("resumeMember", "resumeOrchestrator")) {
            val op = operation(name, target)
            assertEquals("/api/v1/sessions/agent-1/resume-agent", op.url.encodedPath)
            assertEquals("expectedAgentRevision=$revision", op.url.query)
            assertEquals("", op.post)
            assertThrows(Exception::class.java) { operation(name, target.replace(revision, "bad")) }
        }
        assertThrows(Exception::class.java) { operation("resumeAgent", target) }
        val worker = operation("resumeAgent", target.replace("}", ""","expectedOpenRevision":4}"""))
        assertEquals("4", worker.url.queryParameter("expectedOpenRevision"))
        assertEquals(revision, worker.url.queryParameter("expectedAgentRevision"))
        val clean = """{"projectId":"river","clean":true,$guard}"""
        val reset = operation("spawnOrchestrator", clean)
        assertEquals("/api/v1/orchestrators", reset.url.encodedPath)
        assertEquals("""{"projectId":"river","clean":true}""", reset.post)
        assertEquals(revision, reset.url.queryParameter("expectedAgentRevision"))
        for (bad in listOf(clean.replace("true", "false"), clean.replace("river", "__standalone__"),
            clean.replace("projectId", "sessionId"), clean.replace("}", ""","mode":"chat"}"""))) {
            assertThrows(Exception::class.java) { operation("spawnOrchestrator", bad) }
        }
    }
}
