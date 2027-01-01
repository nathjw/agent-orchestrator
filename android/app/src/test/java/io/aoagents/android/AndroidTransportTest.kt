package io.aoagents.android

import okio.ByteString.Companion.encodeUtf8
import java.io.ByteArrayOutputStream
import java.util.zip.ZipEntry
import java.util.zip.ZipOutputStream
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import org.junit.Assert.*
import org.junit.Assume.assumeNotNull
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

class AndroidTransportTest {
    @get:Rule val temp = TemporaryFolder()

    @Test(timeout = 30000) fun authenticatedSecondaryProjectsChangesReopenAndRevocation() {
        val binary = System.getenv("AO_ANDROID_FIXTURE")
        assumeNotNull(binary)
        val daemon = ProcessBuilder(binary, "-test.run=^TestAndroidSecondaryFixture$", "-test.timeout=25s")
            .apply { environment()["AO_ANDROID_TEST_DIR"] = temp.root.absolutePath }.start()
        val input = daemon.inputStream.bufferedReader()
        val output = daemon.outputStream.bufferedWriter()
        fun command(name: String) {
            output.write("$name\n")
            output.flush()
            assertEquals("ok", input.readLine())
        }
        try {
            val address = "http://127.0.0.1:${input.readLine().toInt()}"
            fun newRegistry() = HostRegistry(object : HostStore {
                var state = RegistryState()
                override fun read() = state
                override fun write(state: RegistryState) { this.state = state }
            })
            val registry = newRegistry()
            val pairing = temp.root.resolve("pairing")
            registry.run(Command("pair", label = "Lab", address = address, trusted = true), Work(), pairing.readText())
            assertTrue(pairing.delete())
            val host = registry.selected()!!
            assertEquals(Status.ONLINE, host.status)
            val ui = LinkedBlockingQueue<() -> Unit>()
            val replies = mutableListOf<Map<*, *>>()
            val documents = Documents(temp.root)
            val png = java.util.Base64.getDecoder().decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
            val rendered = mutableListOf<Int>()
            val previews = Previews(documents) { inputFile, raster, page, pdf, _ ->
                assertFalse(pdf)
                assertArrayEquals(png, ByteArray(png.size).also { inputFile.readFully(it) })
                rendered.add(page)
                raster.write(png)
                RasterResult(1, 1, 1)
            }
            val viewer = object : HtmlViewer {
                var page: HtmlDocument? = null
                lateinit var done: (String?) -> Unit
                override fun show(document: HtmlDocument, done: (String?) -> Unit) {
                    check(page == null)
                    page = document
                    this.done = done
                }
                override fun close() { page?.close(); page = null }
            }
            DataChannel({ ui.add(it) }, registry::revoke, documents, previews, viewer).use { channel ->
                fun send(id: String, op: String, args: Map<String, Any> = emptyMap()) {
                    val msg = mapOf("v" to 1, "handle" to host.handle, "generation" to channel.generation,
                        "id" to id, "op" to op, "args" to args)
                    channel.receive(ORIGIN, true, json.toJson(msg)) {
                        assertFalse(it.contains(host.token))
                        replies.add(json.fromJson(it) as Map<*, *>)
                    }
                }
                fun next(id: String): Map<*, *> {
                    while (replies.isEmpty()) {
                        val delivery = ui.poll(4, TimeUnit.SECONDS) ?: error("No transport response")
                        delivery()
                    }
                    return replies.removeAt(0).also { assertEquals(id, it["id"]) }
                }
                fun projects(id: String, label: String) {
                    send(id, "listProjects")
                    val result = next(id)
                    assertEquals(200.0, result["status"])
                    val list = (result["body"] as Map<*, *>)["projects"] as List<*>
                    assertEquals(label, (list.single() as Map<*, *>)["name"])
                }
                channel.bind(host)
                send("1", "events")
                assertEquals("0", (next("1")["event"] as Map<*, *>)["seq"])
                projects("2", "Lab 0")
                val schedulePage = mapOf("limit" to 25, "cursor" to "")
                send("2901", "listAutomations", schedulePage + ("projectId" to "lab"))
                val schedules = (next("2901")["body"] as Map<*, *>)["automations"] as List<*>
                val automation = schedules.single() as Map<*, *>
                val owner = mapOf("automationId" to automation["id"] as String)
                send("2902", "getAutomation", owner)
                assertEquals(automation, (next("2902")["body"] as Map<*, *>)["automation"])
                send("2903", "listAutomationRuns", schedulePage + owner)
                val runs = (next("2903")["body"] as Map<*, *>)["runs"] as List<*>
                assertEquals("survey-run", (runs.single() as Map<*, *>)["id"])
                send("2908", "getAutomationRun", owner + ("runId" to "survey-run"))
                assertEquals(runs.single(), (next("2908")["body"] as Map<*, *>)["run"])
                send("2909", "listAutomationVersions", schedulePage + owner)
                val versions = (next("2909")["body"] as Map<*, *>)["versions"] as List<*>
                assertEquals(automation["id"], (versions.single() as Map<*, *>)["automationId"])
                send("2904", "getAutomationCapabilities")
                val capabilities = next("2904")["body"] as Map<*, *>
                assertEquals(true, capabilities["standalone"])
                send("2914", "getAutomationCapabilities", mapOf("projectId" to "lab"))
                val workspace = next("2914")["body"] as Map<*, *>
                assertEquals(true, workspace["workspaceUpdates"])
                assertTrue((workspace["workspaceProjects"] as Map<*, *>).containsKey("lab"))
                val codex = (capabilities["agents"] as List<*>).filterIsInstance<Map<*, *>>().single { it["harness"] == "codex" }
                assertEquals(listOf("default"), codex["approvalModes"])
                assertEquals("host", codex["memoryScope"])
                send("2912", "listAgentAccounts")
                val accounts = (next("2912")["body"] as Map<*, *>)["accounts"] as List<*>
                send("29120", "listAgentAccounts", mapOf("refresh" to true))
                val refreshed = (next("29120")["body"] as Map<*, *>)["accounts"] as List<*>
                val login = accounts.single() as Map<*, *>
                assertEquals(login["id"], (refreshed.single() as Map<*, *>)["id"])
                assertEquals(true, login["signedIn"])
                assertEquals(true, login["default"])
                send("2913", "getAgentModels", mapOf("agent" to "codex"))
                val models = (next("2913")["body"] as Map<*, *>)["models"] as List<*>
                val model = models.filterIsInstance<Map<*, *>>().single { it["isDefault"] == true }
                val selection = mapOf("target" to "standalone", "harness" to "codex", "approvalMode" to "default",
                    "useMemories" to false, "memoryScope" to "", "accountId" to login["id"] as String,
                    "model" to model["id"] as String, "effort" to "low", "timezone" to "UTC")
                send("2905", "previewAutomation", mapOf("body" to selection + mapOf("cron" to "30 8 * * 1-5", "count" to 3)))
                val schedulePreview = next("2905")["body"] as Map<*, *>
                assertEquals(3, (schedulePreview["nextRuns"] as List<*>).size)
                val create = selection + mapOf("kind" to "worker", "requestId" to "new", "displayName" to "Digest",
                    "prompt" to "Summarise", "enabled" to false, "rrule" to schedulePreview["rrule"] as String)
                send("2906", "createAutomation", mapOf("body" to create))
                val savedSchedule = (next("2906")["body"] as Map<*, *>)["automation"] as Map<*, *>
                assertEquals(false, savedSchedule["enabled"])
                val resume = mapOf("automationId" to savedSchedule["id"] as String, "body" to mapOf("requestId" to "resume",
                    "expectedRevision" to 1, "enabled" to true))
                send("2907", "updateAutomation", resume)
                assertEquals(true, ((next("2907")["body"] as Map<*, *>)["automation"] as Map<*, *>)["enabled"])
                val digest = mapOf("automationId" to savedSchedule["id"] as String)
                val scheduleEdit = selection - "target" + mapOf("requestId" to "scheduleEdit", "expectedRevision" to 2,
                    "prompt" to "List changes", "model" to "other", "effort" to "high", "displayName" to "Digest",
                    "useMemories" to true, "memoryScope" to "host", "rrule" to "FREQ=DAILY;BYHOUR=10;BYMINUTE=15")
                send("2910", "updateAutomation", digest + ("body" to scheduleEdit))
                val edited = (next("2910")["body"] as Map<*, *>)["automation"] as Map<*, *>
                for (field in listOf("prompt", "model", "effort", "approvalMode", "accountId", "useMemories", "memoryScope")) {
                    assertEquals(field, scheduleEdit[field], edited[field])
                }
                assertEquals(scheduleEdit["rrule"], (edited["rrule"] as String).substringAfter("RRULE:"))
                send("2911", "listAutomationVersions", schedulePage + digest)
                val scheduleHistory = (next("2911")["body"] as Map<*, *>)["versions"] as List<*>
                assertEquals(3, scheduleHistory.size)
                assertEquals("List changes", (scheduleHistory.first() as Map<*, *>)["prompt"])
                assertEquals(true, (scheduleHistory.first() as Map<*, *>)["useMemories"])
                val initialSchedule = scheduleHistory.last() as Map<*, *>
                assertEquals("Summarise", initialSchedule["prompt"])
                assertEquals(false, initialSchedule["useMemories"] ?: false)
                val workspaceFields = mapOf("target" to "worktree", "projectId" to "lab")
                send("2915", "previewAutomation", mapOf("body" to selection + workspaceFields + digest + ("count" to 1)))
                val repos = (next("2915")["body"] as Map<*, *>)["repositories"] as List<*>
                assertEquals("main", (repos.single() as Map<*, *>)["branch"])
                send("2916", "updateAutomation", digest + ("body" to scheduleEdit + workspaceFields +
                    mapOf("requestId" to "project", "expectedRevision" to 3)))
                val attached = (next("2916")["body"] as Map<*, *>)["automation"] as Map<*, *>
                assertEquals("lab", attached["projectId"])
                for (field in listOf("harness", "accountId", "model", "effort", "approvalMode", "useMemories", "memoryScope")) {
                    assertEquals(field, edited[field], attached[field])
                }
                send("2917", "updateAutomation", digest + ("body" to scheduleEdit +
                    mapOf("requestId" to "detach", "expectedRevision" to 4, "target" to "standalone")))
                val detached = (next("2917")["body"] as Map<*, *>)["automation"] as Map<*, *>
                assertEquals("", detached["projectId"])
                val manual = digest + ("body" to mapOf("requestId" to "once", "expectedRevision" to 5))
                send("2918", "runAutomationNow", manual)
                val manualRun = (next("2918")["body"] as Map<*, *>)["run"] as Map<*, *>
                assertEquals("manual", manualRun["source"])
                send("2919", "listHostAutomationRuns", schedulePage)
                val feed = (next("2919")["body"] as Map<*, *>)["runs"] as List<*>
                assertEquals(manualRun["id"], (feed.first() as Map<*, *>)["id"])
                send("2920", "stopAutomationRun", digest + mapOf("runId" to manualRun["id"]!!,
                    "body" to mapOf("expectedRevision" to 5, "expectedAttempt" to 0, "requestId" to "cancel-once")))
                assertEquals("cancelled", ((next("2920")["body"] as Map<*, *>)["run"] as Map<*, *>)["status"])
                val fileEdit = scheduleEdit + mapOf("requestId" to "save-file", "expectedRevision" to 5,
                    "checkpointName" to "cursor.json", "confirmCheckpointGeneration" to 0)
                send("2931", "updateAutomation", digest + ("body" to fileEdit))
                val named = (next("2931")["body"] as Map<*, *>)["automation"] as Map<*, *>
                assertEquals("cursor.json", named["checkpointName"])
                send("2934", "previewAutomationCheckpoint", digest + ("name" to "cursor.json"))
                val previewed = next("2934")["body"] as Map<*, *>
                assertEquals(named["checkpoint"], previewed["checkpoint"])
                assertFalse(previewed.containsKey("text"))
                val reset = mapOf("expectedGeneration" to named["checkpointGeneration"]!!, "expectedRevision" to 6, "requestId" to "reset-file")
                send("2932", "resetAutomationCheckpoint", digest + ("body" to reset))
                val cleared = (next("2932")["body"] as Map<*, *>)["automation"] as Map<*, *>
                assertEquals("empty", (cleared["checkpoint"] as Map<*, *>)["status"])
                assertEquals(true, cleared["useMemories"])
                send("2933", "retryAutomationFinalization", digest + mapOf("runId" to manualRun["id"]!!,
                    "body" to reset + mapOf("requestId" to "stale-save", "expectedAttempt" to 0)))
                assertEquals(409.0, next("2933")["status"])
                send("2921", "listAutomationSources")
                val taskCatalog = (next("2921")["body"] as Map<*, *>)["sources"] as List<*>
                val taskSource = taskCatalog.map { (it as Map<*, *>)["source"] as Map<*, *> }
                    .single { it["id"] == "ao.task.completed" && it["scope"] == "lab" }
                val filter = mapOf("field" to "taskType", "operator" to "equals", "value" to mapOf("text" to "implementation"))
                val trigger = mapOf("kind" to "event", "source" to taskSource["id"], "scope" to "lab",
                    "permission" to taskSource["permission"], "match" to "all", "filters" to listOf(filter))
                val eventEdit = scheduleEdit - "timezone" - "rrule" +
                    mapOf("requestId" to "listen", "expectedRevision" to 6, "trigger" to trigger)
                send("2922", "updateAutomation", digest + ("body" to eventEdit))
                val listening = (next("2922")["body"] as Map<*, *>)["automation"] as Map<*, *>
                assertEquals(trigger, listening["trigger"])
                assertEquals("", listening["projectId"])
                assertEquals("host", listening["memoryScope"])
                send("2923", "previewAutomationEvents", mapOf("body" to digest +
                    mapOf("trigger" to trigger, "samples" to taskSource["examples"])))
                val decisions = (next("2923")["body"] as Map<*, *>)["decisions"] as List<*>
                assertEquals(listOf("matched", "filter", "origin"), decisions.map { (it as Map<*, *>)["reason"] })
                val merge = taskCatalog.map { (it as Map<*, *>)["source"] as Map<*, *> }
                    .single { it["id"] == "ao.pr.merged" && it["scope"] == "github.com/example/river" }
                val branch = mapOf("field" to "targetBranch", "operator" to "equals", "value" to mapOf("text" to "main"))
                val mergeTrigger = trigger + mapOf("source" to merge["id"], "scope" to merge["scope"],
                    "permission" to merge["permission"], "filters" to listOf(branch))
                send("2926", "previewAutomationEvents", mapOf("body" to digest +
                    mapOf("trigger" to mergeTrigger, "samples" to merge["examples"])))
                val mergePreview = (next("2926")["body"] as Map<*, *>)["decisions"] as List<*>
                assertEquals(listOf("matched", "required", "filter", "uncertain"), mergePreview.map { (it as Map<*, *>)["reason"] })
                send("2924", "listAutomationChecks", schedulePage + digest)
                assertEquals(emptyList<Any>(), (next("2924")["body"] as Map<*, *>)["checks"])
                send("2925", "listAutomationRuns", schedulePage + digest)
                val afterTest = (next("2925")["body"] as Map<*, *>)["runs"] as List<*>
                assertEquals(manualRun["id"], (afterTest.single() as Map<*, *>)["id"])
                send("700", "getInbox", mapOf("view" to "attention", "project" to "", "page" to 1))
                val entries = (next("700")["body"] as Map<*, *>)["entries"] as List<*>
                assertTrue(entries.filterIsInstance<Map<*, *>>().any { it["run"] == "routes" && it["kind"] == "gate" })
                val reviewer = mapOf("reviewId" to "panel-b")
                val pass = reviewer + mapOf("expectedRunId" to "run-b", "expectedConversationId" to "panel-thread",
                    "expectedActiveBranchId" to "panel-thread:root")
                val reviewPrompt = pass + mapOf("text" to "Which trail?", "clientMessageId" to "once")
                send("1805", "sendReviewerConversationMessage", reviewPrompt + ("expectedRunId" to "replaced"))
                assertEquals(409.0, next("1805")["status"])
                val staleBranch = "expectedActiveBranchId" to "previous"
                send("1808", "sendReviewerConversationMessage", reviewPrompt + staleBranch)
                assertEquals(409.0, next("1808")["status"])
                val reviewSettings = pass + ("body" to mapOf("model" to "river", "reasoningEffort" to "high"))
                send("1809", "setReviewerConversationSettings", reviewSettings + staleBranch)
                assertEquals(409.0, next("1809")["status"])
                send("1806", "setReviewerConversationSettings", reviewSettings)
                assertEquals(200.0, next("1806")["status"])
                send("1807", "interruptReviewerConversationTurn", pass + mapOf("expectedTurnId" to "turn", "expectedProviderTurnId" to "provider"))
                assertEquals(204.0, next("1807")["status"])
                send("800", "sendReviewerConversationMessage", reviewPrompt)
                assertEquals(202.0, next("800")["status"])
                val largeOwner = mapOf("reviewId" to "large")
                send("2801", "getReviewerConversation", largeOwner)
                val largePage = next("2801")["body"] as Map<*, *>
                assertEquals(true, largePage["mobilePage"])
                val excerpt = (largePage["messages"] as List<*>).single() as Map<*, *>
                val largeRef = excerpt["bodyRef"] as Map<*, *>
                assertEquals(3600000.0, largeRef["bytes"])
                val cursor = largeOwner + mapOf("token" to largeRef["token"] as String, "sequence" to 1, "offset" to 0)
                send("2802", "getReviewerConversationSection", cursor)
                val section = next("2802")["body"] as Map<*, *>
                assertEquals(16384.0, section["next"])
                assertTrue(section["text"] == "🌊".repeat(4096))
                val metadata = largePage["metadataRef"] as Map<*, *>
                val end = (metadata["bytes"] as Double).toInt()
                assertTrue(end > 262144)
                send("2803", "getReviewerConversationSection", largeOwner + mapOf(
                    "token" to metadata["token"] as String, "sequence" to 0, "pageLimit" to 12, "offset" to end - 1))
                val last = next("2803")["body"] as Map<*, *>
                assertEquals("}", last["text"])
                assertEquals(end.toDouble(), last["next"])
                send("801", "getReviewerConversation", reviewer)
                val reviewSnapshot = next("801")["body"] as Map<*, *>
                assertEquals("panel-b", reviewSnapshot["reviewId"])
                assertEquals(true, reviewSnapshot["reviewBranchGuard"])
                assertEquals(pass["expectedActiveBranchId"], reviewSnapshot["activeBranchId"])
                assertEquals("lab-1", reviewSnapshot["sessionId"])
                assertEquals("Which trail?", ((reviewSnapshot["messages"] as List<*>).single() as Map<*, *>)["text"])
                val expected = mapOf("conversationId" to "panel-thread", "activityId" to "first", "revision" to 2)
                val reviewRequest = reviewer + ("expected" to expected)
                send("802", "resolveReviewerConversationInput", reviewRequest +
                    mapOf("requestId" to "q:1", "content" to mapOf("trail" to "north")))
                assertEquals(204.0, next("802")["status"])
                send("803", "resolveReviewerConversationApproval", reviewRequest + mapOf("requestId" to "0", "decisionId" to "deny"))
                assertEquals(204.0, next("803")["status"])
                send("804", "getReviewerConversation", mapOf("reviewId" to "missing"))
                assertEquals(404.0, next("804")["status"])
                val changeSession = mapOf("sessionId" to "lab-1")
                val pr = changeSession + mapOf("prNumber" to 34, "sourceUrl" to "https://github.com/example/river/pull/34")
                send("701", "listSessionPRs", changeSession)
                assertEquals(200.0, next("701")["status"])
                send("702", "getSessionWorkspaceManifest", changeSession)
                assertEquals("workspace", (next("702")["body"] as Map<*, *>)["workspaceVersion"])
                send("703", "getSessionWorkspaceCommitSelection", pr)
                assertEquals("b".repeat(40), (next("703")["body"] as Map<*, *>)["tipSha"])
                val pinned = pr + mapOf("path" to "src/a & b.ts", "expectedTipSha" to "b".repeat(40),
                    "expectedBaseSha" to "a".repeat(40))
                send("704", "getSessionWorkspaceFile", pinned)
                assertTrue((next("704")["body"] as Map<*, *>)["historical"] == true)
                send("705", "getSessionWorkspaceFile", pinned + ("expectedBaseSha" to "c".repeat(40)))
                assertEquals(409.0, next("705")["status"])
                var queueID = 100
                fun queue(op: String, args: Map<String, Any>, status: Int = 200): Map<*, *> {
                    val id = (++queueID).toString()
                    send(id, op, args + ("projectId" to "lab"))
                    val result = next(id)
                    assertEquals(status.toDouble(), result["status"])
                    return result["body"] as Map<*, *>
                }
                fun view() = queue("getProjectWorkQueue", emptyMap())
                val original = ((view()["lanes"] as List<*>).single() as Map<*, *>)["id"] as String
                val queueScope = mapOf("kind" to "queue", "project" to "lab", "owner" to "lab",
                    "instance" to "lab", "draft" to "new", "version" to "1")
                val payload = mapOf("title" to "Try", "prompt" to "Check", "category" to "bug", "draft" to true,
                    "parallelisable" to true, "laneId" to original, "dependencyIds" to emptyList<String>(),
                    "settings" to view()["defaults"]!!)
                val markdown = "# Creek survey\n".padEnd(70042, 'x')
                val file = documents.import(FileScope.parse(host.handle, queueScope), "Field report.md", "text/markdown",
                    markdown.byteInputStream(), Work())
                var queueFile = emptyList<Map<*, *>>()
                fun writeItem(edit: Boolean, status: Int) {
                    val id = (++queueID).toString()
                    val target = if (edit) queueScope + ("owner" to "wq-mobile") else queueScope
                    val body = if (edit) payload + mapOf("revision" to 1, "title" to "Updated")
                        else payload + ("clientRequestId" to "mobile")
                    send(id, if (edit) "editWorkQueueItem" else "createFileDraft", mapOf("scope" to target,
                        "ids" to if (edit) emptyList<String>() else listOf(file.id),
                        "retained" to if (edit) queueFile else emptyList<Map<*, *>>(), "body" to body))
                    val result = next(id)
                    assertEquals(status.toDouble(), result["status"])
                    if (status == 409) return
                    val item = (result["body"] as Map<*, *>)["item"] as Map<*, *>
                    val attachment = (item["attachments"] as List<*>).single() as Map<*, *>
                    val saved = listOf(attachment.filterKeys { it == "path" || it == "bytes" })
                    if (queueFile.isEmpty()) queueFile = saved
                    assertEquals(queueFile, saved)
                }
                writeItem(false, 201)
                writeItem(false, 201)
                val reviewed = queue("getWorkQueueItem", mapOf("itemId" to "wq-mobile"))["item"] as Map<*, *>
                val savedFile = (reviewed["attachments"] as List<*>).single() as Map<*, *>
                val read = mapOf("itemId" to reviewed["id"]!!, "revision" to reviewed["revision"]!!,
                    "createdAt" to reviewed["createdAt"]!!, "attachmentId" to savedFile["path"]!!,
                    "name" to savedFile["name"]!!, "mimeType" to savedFile["mimeType"]!!,
                    "bytes" to savedFile["bytes"]!!, "page" to 1)
                // No picker descriptor is available to a second client.
                documents.remove(file.scope, file.id)
                val download = "downloadWorkQueueAttachment"
                val queueOriginal = ArtifactDownload(host, Work(), read - "page" + mapOf("projectId" to "lab", "kind" to "queue"))
                val queueBytes = ByteArrayOutputStream()
                saveOriginal(temp.root, queueOriginal, {}, {}) { queueBytes }
                assertArrayEquals(markdown.toByteArray(), queueBytes.toByteArray())
                val contents = queue(download, read)
                assertEquals(markdown, contents["text"])
                assertEquals(false, contents["truncated"])
                assertEquals(reviewed, queue("getWorkQueueItem", mapOf("itemId" to "wq-mobile"))["item"])
                send("710", download, read + mapOf("projectId" to "lab", "name" to "other.md"))
                assertEquals("STALE", next("710")["failure"])
                writeItem(true, 200)
                assertEquals("WORK_QUEUE_CHANGED", queue(download, read, 409)["code"])
                assertEquals(Status.STALE, assertThrows(Failure::class.java) { queueOriginal.verify() }.status)
                writeItem(true, 409)
                assertEquals("Updated", ((view()["items"] as List<*>).single() as Map<*, *>)["title"])
                queue("deleteWorkQueueLane", mapOf("laneId" to original), 409)
                val created = queue("createWorkQueueLane",
                    mapOf("body" to mapOf("name" to "Survey", "maxConcurrency" to 2)), 201)
                val lane = mapOf("laneId" to ((created["lane"] as Map<*, *>)["id"] as String))
                fun reviewed() = ((view()["lanes"] as List<*>).last() as Map<*, *>).filterKeys { it != "position" }
                val originalLane = reviewed()
                val edit = mapOf("reviewed" to originalLane, "name" to "Field", "maxConcurrency" to 4)
                queue("updateWorkQueueLane", lane + ("body" to edit))
                val stale = mapOf("reviewed" to originalLane, "paused" to true)
                assertEquals("WORK_QUEUE_LANE_CHANGED", queue("updateWorkQueueLane", lane + ("body" to stale), 409)["code"])
                fun pause(paused: Boolean) = queue("updateWorkQueueLane",
                    lane + ("body" to mapOf("reviewed" to reviewed(), "paused" to paused)))
                pause(true)
                for (running in listOf(true, false)) {
                    val revision = (view()["queue"] as Map<*, *>)["revision"]!!
                    queue("setProjectWorkQueueRunning", mapOf("body" to mapOf("revision" to revision, "running" to running)), 202)
                    val snapshot = view()
                    assertEquals(running, (snapshot["queue"] as Map<*, *>)["running"])
                    val savedLane = (snapshot["lanes"] as List<*>).last() as Map<*, *>
                    assertEquals(true, savedLane["paused"])
                    assertEquals(4.0, savedLane["maxConcurrency"])
                    assertEquals("Field", savedLane["name"])
                }
                val first = mapOf("itemId" to "wq-mobile")
                fun current(target: Map<String, String>) = queue("getWorkQueueItem", target)["item"] as Map<*, *>
                fun revision(target: Map<String, String>) = current(target)["revision"] as Double
                queue("moveWorkQueueItem", first + ("body" to lane + ("revision" to revision(first))))
                val proposal = current(first)
                val approved = payload + lane + mapOf("title" to "Updated", "draft" to false, "revision" to proposal["revision"])
                fun approve(status: Int) {
                    val id = (++queueID).toString()
                    val target = queueScope + mapOf("owner" to "wq-mobile", "version" to (proposal["revision"] as Double).toInt().toString())
                    send(id, "editWorkQueueItem", mapOf("scope" to target, "ids" to emptyList<String>(),
                        "retained" to queueFile, "body" to approved))
                    assertEquals(status.toDouble(), next(id)["status"])
                }
                approve(200)
                approve(409)
                assertNotEquals(true, current(first)["draft"])
                val second = mapOf("itemId" to "wq-second")
                val pending = payload + mapOf("draft" to false, "clientRequestId" to "second", "dependencyIds" to listOf("wq-mobile"))
                val createID = (++queueID).toString()
                send(createID, "createPendingItem", mapOf("scope" to queueScope, "ids" to emptyList<String>(),
                    "retained" to emptyList<String>(), "body" to pending))
                assertEquals(201.0, next(createID)["status"])
                queue("returnWorkQueueDraft", first + ("body" to lane + mapOf("revision" to revision(first),
                    "draft" to true, "title" to "Updated", "prompt" to "Check")))
                assertEquals(true, current(first)["draft"])
                assertEquals(1, (current(first)["attachments"] as List<*>).size)
                queue("deleteWorkQueueItem", first + ("revision" to revision(first)), 409)
                queue("cancelWorkQueueItem", second + ("body" to mapOf("revision" to revision(second))), 409)
                queue("deleteWorkQueueItem", second + ("revision" to revision(second)))
                queue("deleteWorkQueueItem", first + ("revision" to revision(first)))
                queue(download, read, 404)

                // Real staging, saved identity and verified read through the
                // secondary. Only the archive and entry IDs cross back in.
                val bytes = ByteArrayOutputStream()
                ZipOutputStream(bytes).use { zip ->
                    zip.putNextEntry(ZipEntry("測定/guide.md"))
                    zip.write("# Saved field notes".toByteArray())
                    zip.closeEntry()
                }
                val bundle = documents.import(file.scope, "notes.zip", "application/zip",
                    bytes.toByteArray().inputStream(), Work())
                send("711", "createFileDraft", mapOf("scope" to queueScope, "ids" to listOf(bundle.id),
                    "retained" to emptyList<Any>(), "body" to payload + ("clientRequestId" to "notes")))
                val item = (next("711")["body"] as Map<*, *>)["item"] as Map<*, *>
                documents.remove(bundle.scope, bundle.id)
                val attachment = (item["attachments"] as List<*>).single() as Map<*, *>
                val pin = mapOf("itemId" to item["id"]!!, "revision" to item["revision"]!!)
                val zipPin = pin + mapOf("projectId" to "lab", "createdAt" to item["createdAt"]!!,
                    "attachmentId" to attachment["path"]!!, "name" to attachment["name"]!!,
                    "mimeType" to attachment["mimeType"]!!, "bytes" to attachment["bytes"]!!)
                send("712", download, zipPin + ("page" to 1))
                val archive = next("712")["body"] as Map<*, *>
                assertEquals("archive", archive["kind"])
                val zipRows = (archive["entries"] as List<*>).filterIsInstance<Map<*, *>>()
                val entry = zipRows.single { it["name"] == "guide.md" }
                assertEquals(zipRows.single { it["name"] == "測定" }["id"], entry["parent"])
                val member = mapOf("archive" to archive["archive"]!!, "entry" to entry["id"]!!, "page" to 1)
                send("713", "previewMember", member)
                assertEquals("# Saved field notes", (next("713")["body"] as Map<*, *>)["text"])
                val saveMember = member - "page" + mapOf("kind" to "archive", "name" to entry["name"],
                    "bytes" to entry["bytes"], "original" to zipPin + ("kind" to "queue"))
                previews.downloadSource(saveMember, host, Work()).use { selected ->
                    assertEquals("guide.md", selected.verify())
                    val output = ByteArrayOutputStream()
                    saveOriginal(temp.root, selected, {}, {}) { output }
                    assertArrayEquals("# Saved field notes".toByteArray(), output.toByteArray())
                }
                send("712", "cancel")
                assertThrows(Failure::class.java) { previews.downloadSource(saveMember, host, Work()) }
                send("714", "previewMember", member)
                assertEquals("STALE", next("714")["failure"])
                queue("deleteWorkQueueItem", pin)
                pause(false)
                queue("deleteWorkQueueLane", lane)
                assertEquals(1, (view()["lanes"] as List<*>).size)
                send("7", "listTaskGroups", mapOf("projectId" to "lab"))
                val groups = (next("7")["body"] as Map<*, *>)["groups"] as List<*>
                assertEquals("Parks", (groups.single() as Map<*, *>)["name"])
                send("8", "listSessions", mapOf("project" to "lab", "kind" to "worker", "active" to true,
                    "limit" to 40, "cursor" to ""))
                val listed = (next("8")["body"] as Map<*, *>)["sessions"] as List<*>
                val selected = (listed.single() as Map<*, *>)["id"] as String
                send("9", "getSession", mapOf("sessionId" to selected))
                val session = (next("9")["body"] as Map<*, *>)["session"] as Map<*, *>
                assertEquals("Survey creek crossings", session["displayName"])
                val changeFile = ChangeDownload(host, Work(), pinned + mapOf("kind" to "change", "prNumber" to 34.0,
                    "projectId" to "lab", "createdAt" to session["createdAt"], "side" to "after", "originalPath" to pinned["path"],
                    "expectedEntryFingerprint" to "c".repeat(64), "expectedFileFingerprint" to "d".repeat(64)))
                assertEquals("a & b.ts", changeFile.verify())
                val outputFile = java.io.ByteArrayOutputStream()
                saveOriginal(temp.root, changeFile, {}, {}) { outputFile }
                assertArrayEquals("Café 🏔\r\n".toByteArray(), outputFile.toByteArray())
                send("10", "listTaskAgents", mapOf("sessionId" to selected))
                val agents = (next("10")["body"] as Map<*, *>)["agents"] as List<*>
                assertEquals(selected, (agents.single() as Map<*, *>)["taskParentId"])
                send("11", "getSession", mapOf("sessionId" to "missing"))
                assertEquals(404.0, next("11")["status"])
                val reference = mapOf("sessionId" to selected, "path" to "field notes #100%.md")
                send("14", "listSessionArtifactVersions", reference)
                val rows = (next("14")["body"] as Map<*, *>)["versions"] as List<*>
                val saved = rows.single() as Map<*, *>
                val preview = reference + mapOf("version" to 3, "page" to 1, "size" to saved["size"]!!,
                    "fingerprint" to saved["fileFingerprint"]!!)
                send("15", "previewVersion", preview)
                val shown = next("15")
                assertEquals(200.0, shown["status"])
                assertEquals("# Survey\nNorth track", (shown["body"] as Map<*, *>)["text"])
                send("16", "previewVersion", preview + ("version" to 1))
                assertEquals(404.0, next("16")["status"])
                send("17", "previewVersion", preview + ("fingerprint" to "0".repeat(64)))
                assertEquals("STALE", next("17")["failure"])
                val report = (session["artifactFiles"] as List<*>).filterIsInstance<Map<*, *>>().single { it["id"] == "creek" }
                val html = mapOf("projectId" to "lab", "sessionId" to selected, "createdAt" to session["createdAt"]!!,
                    "artifactId" to "creek", "path" to "creek #1.HTM", "size" to report["size"]!!,
                    "fingerprint" to report["sha256"]!!, "version" to 7, "light" to false)
                for ((key, value) in mapOf("projectId" to "other", "createdAt" to "2025-11-01T00:00:00Z",
                    "artifactId" to "other", "path" to "other.html", "size" to 2, "fingerprint" to "f".repeat(64))) {
                    send("801", "openHtmlArtifact", html + (key to value))
                    assertEquals("STALE", next("801")["failure"])
                }
                send("802", "openHtmlArtifact", html + ("version" to 6))
                assertEquals(404.0, next("802")["status"])
                fun openReport(id: String, owner: Map<String, Any> = html): HtmlDocument {
                    assertNull(viewer.page)
                    send(id, "openHtmlArtifact", owner)
                    val deadline = System.nanoTime() + TimeUnit.SECONDS.toNanos(4)
                    while (true) {
                        assertTrue("Report $id replied before closing", replies.isEmpty())
                        viewer.page?.let { return it }
                        val remaining = deadline - System.nanoTime()
                        check(remaining > 0) { "Report $id did not open" }
                        val delivery = ui.poll(remaining, TimeUnit.NANOSECONDS) ?: error("Report $id did not open")
                        delivery()
                    }
                }
                // Exercise a UI callback queued before the report is ready.
                ui.add { assertNull(viewer.page) }
                val page = openReport("803")
                assertEquals(7L, page.artifact.version)
                // Acceptance verifies the delivered report independently while
                // Results and the displayed page share the window.
                send("812", "openHtmlArtifact", html + mapOf("saved" to true, "verifyOnly" to true))
                assertEquals(mapOf("verified" to true), next("812")["body"])
                assertSame(page, viewer.page)
                send("813", "openHtmlArtifact", html)
                assertEquals("CANCELLED", next("813")["failure"])
                assertTrue(page.stream.readBytes().decodeToString().endsWith("First</button>"))
                viewer.close()
                viewer.done(null)
                assertEquals(mapOf("closed" to true), next("803")["body"])
                val old = "<button onclick='this.textContent++'>1</button>"
                val savedReport = html + mapOf("saved" to true, "version" to 5, "size" to old.length,
                    "fingerprint" to old.encodeUtf8().sha256().hex())
                val previous = openReport("809", savedReport)
                assertFalse(previous.current)
                assertEquals(old, previous.stream.readBytes().decodeToString())
                viewer.close()
                viewer.done("VERSIONS")
                assertEquals(mapOf("versions" to true), next("809")["body"])
                send("810", "openHtmlArtifact", savedReport + ("verifyOnly" to true))
                assertEquals(mapOf("verified" to true), next("810")["body"])
                assertNull(viewer.page)
                send("811", "openHtmlArtifact", savedReport + ("createdAt" to "2025-11-01T00:00:00Z"))
                assertEquals("STALE", next("811")["failure"])
                val interrupted = openReport("804")
                send("804", "cancel")
                assertThrows(java.io.IOException::class.java) { interrupted.stream.read() }
                assertNull(viewer.page)
                val scope = mapOf("project" to "lab", "owner" to selected, "instance" to "one",
                    "kind" to "chat", "draft" to "one", "version" to "1")
                val note = documents.import(FileScope.parse(host.handle, scope), "field.txt", "text/plain",
                    "survey notes".byteInputStream(), Work())
                val upload = mapOf("scope" to scope, "body" to emptyMap<String, String>(),
                    "ids" to listOf(note.id), "retained" to emptyList<String>())
                send("12", "stageSessionAttachments", upload)
                val staged = next("12")
                assertEquals(201.0, staged["status"])
                assertEquals(listOf(".ao/attachments/attachment-0123456789.txt"), (staged["body"] as Map<*, *>)["paths"])
                val photo = documents.import(FileScope.parse(host.handle, scope), "field.png", "image/png",
                    png.inputStream(), Work())
                send("920", "stageSessionAttachments", upload + mapOf("ids" to listOf(photo.id),
                    "body" to mapOf("clientMessageId" to "phone", "prompt" to "Check the north route")))
                assertEquals(true, (next("920")["body"] as Map<*, *>)["bound"])
                send("938", "listChatPermissionModes", mapOf("agents" to "codex"))
                val catalog = next("938")["body"] as Map<*, *>
                assertEquals(true, catalog["launchApprovalCheck"])
                assertEquals("codex", ((catalog["agents"] as List<*>).single() as Map<*, *>)["agent"])
                send("40", "getTaskLaunch", mapOf("projectId" to "lab", "worker" to "codex"))
                val config = (next("40")["body"] as Map<*, *>)["defaults"] as Map<*, *>
                val memories = config["memories"] as Map<*, *>
                assertEquals("available", memories["status"])
                assertEquals("project", memories["source"])
                val launchScope = scope + mapOf("owner" to "lab", "instance" to "lab", "kind" to "launch", "draft" to "new")
                val source = documents.import(FileScope.parse(host.handle, launchScope), "field.txt", "text/plain",
                    "survey notes".byteInputStream(), Work())
                val body = mapOf("displayName" to "Report", "prompt" to "Compare", "clientRequestId" to "first-launch",
                    "taskType" to "planning", "harness" to "codex", "requestedOutput" to "artifact",
                    "maxCostUsd" to 12, "expectedLaunchKey" to config["key"]!!, "expectedDefaultAccountId" to "device",
                    "workflowRef" to "team.research@1", "workflowReaderKey" to "b".repeat(64),
                    "taskGroup" to mapOf("group" to mapOf("id" to "park", "revision" to 1)))
                val launch = upload + mapOf("scope" to launchScope, "ids" to listOf(source.id))
                send("41", "spawnSession", launch + ("body" to body + mapOf("approvalMode" to "auto", "useMemories" to true, "expectedMemoryKey" to memories["key"]!!)))
                assertEquals(201.0, next("41")["status"])
                send("42", "getTaskReceipt", mapOf("projectId" to "lab", "clientRequestId" to "first-launch"))
                assertEquals("lab-1", (next("42")["body"] as Map<*, *>)["sessionId"])
                send("43", "spawnSession", launch + ("body" to body + mapOf("useMemories" to false, "clientRequestId" to "opt-out")))
                assertEquals(201.0, next("43")["status"])
                fun checkLaunchAutomation() {
                    // A real paired creation with an attachment. Lose the reply after
                    // commit, recover by ID and read both policies before any PR exists.
                    val project = mapOf("projectId" to "phone", "worker" to "codex")
                    send("930", "getTaskLaunch", project)
                    val defaults = next("930")["body"] as Map<*, *>
                    assertEquals(true, (defaults["defaults"] as Map<*, *>)["autoReview"])
                    assertTrue("codex" in (defaults["reviewerHarnesses"] as List<*>))
                    val primary = mapOf("harness" to "codex", "agentConfig" to mapOf("model" to "ridge", "effort" to "high"))
                    val second = mapOf("harness" to "claude-code", "agentConfig" to emptyMap<String, Any>())
                    val policy = mapOf("autoReview" to false, "autoMerge" to true, "reviewers" to listOf(primary, second))
                    val choice = (defaults["automation"] as List<*>).filterIsInstance<Map<*, *>>()
                        .single { it["autoReview"] == false && it["autoMerge"] == true }
                    val workflow = mapOf("workflowRef" to "ao.implementation@1", "taskType" to "implementation")
                    send("931", "previewWorkflow", project + workflow + mapOf("direct" to policy, "fileCount" to 1, "promptProvided" to true))
                    val flow = next("931")["body"] as Map<*, *>
                    val taskScope = launchScope + mapOf("owner" to "phone", "project" to "phone", "instance" to "phone")
                    val file = documents.import(FileScope.parse(host.handle, taskScope), "routes.txt", "text/plain",
                        "survey notes".byteInputStream(), Work())
                    val task = workflow + policy + mapOf("prompt" to "Implement", "clientRequestId" to "phone-launch",
                        "expectedLaunchKey" to choice["key"]!!, "workflowReaderKey" to flow["readerKey"]!!,
                        "harness" to "codex", "useMemories" to false)
                    command("lose-launch-reply")
                    send("932", "spawnSession", launch + mapOf("scope" to taskScope, "ids" to listOf(file.id), "body" to task))
                    assertNotNull(next("932")["failure"])
                    send("933", "getTaskReceipt", mapOf("projectId" to "phone", "clientRequestId" to "phone-launch"))
                    val created = mapOf("sessionId" to (next("933")["body"] as Map<*, *>)["sessionId"]!!)
                    send("934", "getSession", created)
                    val initial = (next("934")["body"] as Map<*, *>)["session"] as Map<*, *>
                    assertEquals(false, initial["autoReviewEnabled"])
                    assertEquals(emptyList<Any>(), initial["prs"])
                    send("935", "getTaskAutoMerge", created)
                    val initialMerge = next("935")["body"] as Map<*, *>
                    assertEquals(created["sessionId"], initialMerge["taskId"])
                    assertEquals(true, initialMerge["enabled"])
                    assertEquals("task", initialMerge["owner"])
                    fun reviewers(id: String) = (next(id)["body"] as Map<*, *>)["reviewers"]
                    send("940", "getTaskReviewerSettings", created)
                    val one = primary + mapOf("id" to "primary", "disabled" to false)
                    val two = second + mapOf("id" to "additional-1", "disabled" to false)
                    val settings = next("940")["body"] as Map<*, *>
                    assertEquals("native", settings["mode"])
                    assertEquals(listOf(one, two), settings["reviewers"])
                    val changes = listOf(one + ("agentConfig" to mapOf("model" to "island")), two + ("disabled" to true))
                    send("941", "setTaskReviewerSettings", created + ("reviewers" to changes))
                    assertEquals(changes, reviewers("941"))
                    send("942", "getTaskReviewerSettings", created)
                    assertEquals(changes, reviewers("942"))
                    send("936", "getTaskLaunch", project)
                    assertEquals(defaults, next("936")["body"])
                }
                checkLaunchAutomation()
                send("44", "getStandaloneLaunch", mapOf("worker" to "codex"))
                val standalone = (next("44")["body"] as Map<*, *>)["memories"] as Map<*, *>
                assertEquals("host", standalone["source"])
                val chatScope = scope + mapOf("project" to "", "owner" to "standalone", "instance" to "first-chat",
                    "kind" to "standalone", "draft" to "first")
                val chatFile = documents.import(FileScope.parse(host.handle, chatScope), "field.txt", "text/plain",
                    "survey notes".byteInputStream(), Work())
                val request = mapOf("clientRequestId" to "first-chat")
                val opening = upload + mapOf("scope" to chatScope, "ids" to listOf(chatFile.id), "body" to request +
                    mapOf("prompt" to "Compare", "harness" to "codex", "accountId" to "chosen", "model" to "atlas",
                        "effort" to "high", "approvalMode" to "accept-edits", "expectedApprovalMode" to "accept-edits",
                        "useMemories" to true, "expectedMemoryKey" to standalone["key"]!!))
                send("45", "spawnStandalone", opening + ("ids" to listOf(source.id)))
                assertEquals("STALE", next("45")["failure"])
                send("46", "spawnStandalone", opening)
                assertEquals(201.0, next("46")["status"])
                send("47", "getStandaloneReceipt", request)
                assertEquals(request + mapOf("projectId" to "", "sessionId" to "general-1"), next("47")["body"])
                send("48", "getSession", mapOf("sessionId" to "general-1"))
                val general = (next("48")["body"] as Map<*, *>)["session"] as Map<*, *>
                assertEquals("chat", general["mode"])
                assertEquals("codex", general["harness"])
                assertNull(general["projectId"])
                val generalReport = html + ("sessionId" to "general-1")
                send("806", "openHtmlArtifact", generalReport)
                assertEquals("STALE", next("806")["failure"])
                send("807", "openHtmlArtifact", html + ("projectId" to ""))
                assertEquals("STALE", next("807")["failure"])
                val standalonePage = openReport("808", generalReport + ("projectId" to ""))
                assertEquals("", standalonePage.artifact.project)
                assertEquals("general-1", standalonePage.artifact.session)
                assertEquals(7L, standalonePage.artifact.version)
                viewer.close()
                viewer.done(null)
                assertEquals(mapOf("closed" to true), next("808")["body"])
                documents.close()
                send("13", "stageSessionAttachments", upload)
                assertEquals("STALE", next("13")["failure"])
                val thread = mapOf("sessionId" to selected)
                send("601", "getSessionConversationModelEffort", thread)
                val choices = next("601")["body"] as Map<*, *>
                assertEquals("thread", choices["conversationId"])
                val pick = thread + ("body" to mapOf("revision" to choices["revision"], "model" to "river"))
                send("602", "changeSessionConversationModelEffort", pick)
                assertEquals("river", (next("602")["body"] as Map<*, *>)["model"])
                send("603", "changeSessionConversationModelEffort", pick)
                assertEquals(409.0, next("603")["status"])
                send("604", "listSessionConversationConfigOptions", thread)
                val policy = (next("604")["body"] as Map<*, *>)["approvalPolicy"] as Map<*, *>
                assertEquals("auto", policy["approvalMode"])
                val changePolicy = thread + ("body" to mapOf("approvalRevision" to policy["revision"], "approvalMode" to "accept-edits"))
                send("605", "setSessionConversationTurnSettings", changePolicy)
                val settings = next("605")["body"] as Map<*, *>
                assertEquals("river", settings["model"])
                assertEquals("accept-edits", settings["approvalMode"])
                send("606", "setSessionConversationTurnSettings", changePolicy)
                assertEquals("STALE", next("606")["failure"])
                fun mutations(): Int {
                    output.write("count\n")
                    output.flush()
                    return input.readLine().toInt()
                }
                val initialMutations = mutations()
                fun defaults(id: String): Map<*, *> {
                    send(id, "listSessionConversationConfigOptions", thread)
                    val current = (next(id)["body"] as Map<*, *>)["approvalPolicy"] as Map<*, *>
                    assertEquals("accept-edits", current["approvalMode"])
                    return current["project"] as Map<*, *>
                }
                val priorPolicy = defaults("607")
                assertEquals(setOf("projectId", "name", "revision"), priorPolicy.keys)
                val args = thread + mapOf("projectId" to "lab", "revision" to priorPolicy["revision"]!!,
                    "approvalRevision" to "d".repeat(64), "sourceHarness" to "codex", "permissions" to "accept-edits")
                send("608", "setProjectPermissions", args + ("projectId" to "phone"))
                assertEquals("STALE", next("608")["failure"])
                send("609", "setProjectPermissions", args)
                assertEquals(emptyMap<String, Any>(), next("609")["body"])
                val updated = defaults("610")
                assertEquals("accept-edits", updated["shared"])
                send("611", "forgetProjectPermissions", args)
                assertEquals("STALE", next("611")["failure"])
                send("612", "forgetProjectPermissions", args + ("revision" to updated["revision"]!!))
                assertEquals(emptyMap<String, Any>(), next("612")["body"])
                assertEquals(priorPolicy, defaults("613"))
                command("lose-policy-reply")
                send("614", "setProjectPermissions", args)
                assertNotNull(next("614")["failure"])
                assertEquals(updated, defaults("615"))
                assertEquals(initialMutations + 3, mutations())
                val message = thread + mapOf("text" to "Check the north route\n\nAttached files (read these files in the workspace):\n- .ao/attachments/attachment-0123456789.png", "clientMessageId" to "phone")
                send("20", "sendSessionConversationMessage", message)
                assertEquals(202.0, next("20")["status"])
                send("21", "sendSessionConversationMessage", message)
                assertEquals(true, (next("21")["body"] as Map<*, *>)["duplicate"])
                send("501", "getSessionMemoryContext", thread)
                assertEquals("/lab/memories", (next("501")["body"] as Map<*, *>)["directory"])
                send("22", "getSessionConversation", thread)
                val chat = next("22")["body"] as Map<*, *>
                val sent = (chat["messages"] as List<*>).single() as Map<*, *>
                assertEquals("Check the north route", sent["text"])
                val imagePin = (sent["promptFiles"] as List<*>).single() as Map<*, *>
                assertEquals("field.png", imagePin["name"])
                val image = thread + mapOf("sequence" to sent["sequence"]!!, "name" to imagePin["name"]!!, "bytes" to imagePin["bytes"]!!,
                    "mimeType" to imagePin["mimeType"]!!, "identity" to imagePin["identity"]!!, "token" to imagePin["token"]!!)
                for ((id, small) in listOf("921" to true, "922" to false)) {
                    send(id, "downloadConversationImage", image + ("thumbnail" to small))
                    val result = next(id)["body"] as Map<*, *>
                    assertEquals("image", result["kind"])
                    assertTrue((result["src"] as String).startsWith("$ORIGIN/preview/"))
                    send(id, "cancel")
                }
                assertEquals(listOf(THUMBNAIL_PAGE, 0), rendered)

                // A separate pairing, document store, channel and generation must
                // reconstruct the same image from the conversation alone.
                documents.remove(photo.scope, photo.id)
                command("second")
                val secondRegistry = newRegistry()
                val code = temp.root.resolve("second")
                secondRegistry.run(Command("pair", label = "Lab", address = address, trusted = true), Work(), code.readText())
                assertTrue(code.delete())
                val device = secondRegistry.selected()!!
                assertNotEquals(host.token, device.token)
                val coldFiles = Documents(temp.newFolder())
                val coldPreviews = Previews(coldFiles) { inputFile, outputFile, _, _, _ ->
                    assertArrayEquals(png, ByteArray(png.size).also { inputFile.readFully(it) })
                    outputFile.write(png)
                    RasterResult(1, 1, 1)
                }
                DataChannel({ ui.add(it) }, secondRegistry::revoke, coldFiles, coldPreviews, viewer).use { cold ->
                    cold.bind(device)
                    fun read(id: String, op: String, args: Map<String, Any>): Map<*, *> {
                        val msg = mapOf("v" to 1, "handle" to device.handle, "generation" to cold.generation,
                            "id" to id, "op" to op, "args" to args)
                        cold.receive(ORIGIN, true, json.toJson(msg)) { replies.add(json.fromJson(it) as Map<*, *>) }
                        return next(id)["body"] as Map<*, *>
                    }
                    val lead = mapOf("sessionId" to "lab-2")
                    val name = mapOf("displayName" to "Audit map tile expiry 🌊")
                    send("9251", "renameSession", lead + ("body" to name))
                    assertEquals(lead + name + ("ok" to true), next("9251")["body"])
                    val renamed = read("9252", "getSession", lead)["session"] as Map<*, *>
                    assertEquals(lead["sessionId"], renamed["id"])
                    assertEquals(name["displayName"], renamed["displayName"])
                    val history = read("923", "getSessionConversation", thread)
                    val entry = (history["messages"] as List<*>).single() as Map<*, *>
                    val pin = (entry["promptFiles"] as List<*>).single() as Map<*, *>
                    assertEquals(imagePin, pin)
                    val request = thread + mapOf("sequence" to entry["sequence"]!!, "name" to pin["name"]!!,
                        "bytes" to pin["bytes"]!!, "mimeType" to pin["mimeType"]!!, "identity" to pin["identity"]!!,
                        "token" to pin["token"]!!, "thumbnail" to false)
                    assertEquals("image", read("924", "downloadConversationImage", request)["kind"])
                    val coldOriginal = ArtifactDownload(device, Work(), request - "thumbnail" + ("kind" to "prompt"))
                    val restored = ByteArrayOutputStream()
                    saveOriginal(temp.root, coldOriginal, {}, {}) { restored }
                    assertArrayEquals(png, restored.toByteArray())
                }
                assertEquals(listOf("steer"), chat["capabilities"])
                val receipt = thread + mapOf("clientMessageId" to "guide", "text" to "", "recoverOnly" to true)
                send("23", "steerSessionConversationTurn", receipt)
                assertEquals(202.0, next("23")["status"])
                send("27", "sendSessionConversationMessage", message + ("clientMessageId" to "desk"))
                assertEquals("queued", (next("27")["body"] as Map<*, *>)["state"])
                send("90", "getSessionConversation", thread)
                val snapshot = next("90")["body"] as Map<*, *>
                assertEquals(listOf("steer"), snapshot["capabilities"])
                val queued = (snapshot["turns"] as List<*>).last() as Map<*, *>
                val prompt = queued["queuedPrompt"] as Map<*, *>
                assertEquals("m2", prompt["messageId"])
                val prefix = listOf(mapOf("turnId" to queued["id"], "messageId" to prompt["messageId"], "revision" to prompt["revision"]))
                val review = mapOf("conversationId" to "thread", "providerTurnId" to "1", "activeTurnId" to "1", "prefix" to prefix)
                val promote = thread + mapOf("turnId" to "2", "body" to review)
                send("28", "promoteQueuedSessionConversationTurn", promote)
                assertEquals(mapOf("sourceTurnId" to "2", "activityId" to "activity", "providerTurnId" to "1"), next("28")["body"])
                send("91", "getSessionConversation", thread + ("limit" to 1))
                val promoted = next("91")["body"] as Map<*, *>
                val activity = (promoted["activities"] as List<*>).single() as Map<*, *>
                assertEquals("activity", activity["id"])
                val detail = activity["detail"] as Map<*, *>
                assertEquals("2", detail["sourceTurnId"])
                assertEquals("desk", detail["clientMessageId"])
                assertFalse(detail.containsKey("providerInputContent") || detail.containsKey("content"))
                val summary = (activity["content"] as List<*>).single() as Map<*, *>
                assertEquals("map.png", summary["name"])
                assertFalse(summary.containsKey("data"))
                send("29", "promoteQueuedSessionConversationTurn", promote)
                assertEquals(409.0, next("29")["status"])
                send("24", "interruptSessionConversationTurn", thread)
                assertEquals(204.0, next("24")["status"])
                send("25", "steerSessionConversationTurn", receipt + ("clientMessageId" to "late"))
                assertEquals(409.0, next("25")["status"])
                send("26", "sendSessionConversationMessage", message + ("clientMessageId" to "followup"))
                assertEquals(202.0, next("26")["status"])
                val ref = mapOf("activityId" to "first", "conversationId" to "thread", "revision" to 2)
                val target = thread + ("expected" to ref)
                send("30", "resolveSessionConversationInput", target + mapOf("requestId" to "acp:1",
                    "content" to mapOf("trail" to "north")))
                assertEquals(204.0, next("30")["status"])
                val approval = target + mapOf("requestId" to "2", "decisionId" to "deny")
                send("31", "resolveSessionConversationApproval", approval)
                assertEquals(204.0, next("31")["status"])
                send("32", "resolveSessionConversationApproval", approval + ("expected" to (ref + ("revision" to 1))))
                assertEquals(409.0, next("32")["status"])
                val lead = mapOf("sessionId" to "lab-2")
                val child = mapOf("sessionId" to "lab-3")
                fun workflow(id: String, source: Map<String, String>): Map<*, *> {
                    send(id, "getTaskWorkflow", source)
                    return (next(id)["body"] as Map<*, *>)["task"] as Map<*, *>
                }
                command("deliver-plan")
                val plan = workflow("930", lead)
                val revision = (plan["revision"] as Double).toLong()
                send("931", "switchToImplementation", lead + ("expectedRevision" to revision + 1))
                assertEquals(409.0, next("931")["status"])
                val start = mutations()
                send("932", "switchToImplementation", lead + ("expectedRevision" to revision))
                val converted = (next("932")["body"] as Map<*, *>)["task"] as Map<*, *>
                assertEquals("open", converted["lifecycle"])
                assertEquals((plan["epoch"] as Double) + 1, converted["epoch"])
                assertEquals(converted, workflow("933", lead))
                assertEquals(false, converted["outputReady"])
                val delivery = (plan["planningResults"] as List<*>).single() as Map<*, *>
                val previousDelivery = (converted["planningResults"] as List<*>).single() as Map<*, *>
                assertEquals(true, delivery["current"])
                assertEquals(delivery["id"], previousDelivery["id"])
                assertEquals(delivery["references"], previousDelivery["references"])
                assertNotEquals(true, previousDelivery["current"])
                for ((index, member) in listOf(lead, child).withIndex()) {
                    val call = (934 + index).toString()
                    send(call, "getSession", member)
                    val row = (next(call)["body"] as Map<*, *>)["session"] as Map<*, *>
                    assertEquals(member["sessionId"], row["id"])
                    assertEquals("implementation", row["taskType"])
                    assertEquals(false, row["autoReviewEnabled"])
                    assertEquals("idle", (row["activity"] as Map<*, *>)["state"])
                }
                assertEquals(start + 1, mutations())
                val other = mapOf("sessionId" to "lab-4")
                val beforeLoss = workflow("936", other)
                send("937", "switchToImplementation", other + ("expectedRevision" to beforeLoss["revision"]!!))
                assertNotNull(next("937")["failure"])
                assertEquals((beforeLoss["epoch"] as Double) + 1, workflow("938", other)["epoch"])
                assertEquals(start + 2, mutations())
                val prior = mutations()
                send("920", "getTaskAutoMerge", child)
                val initial = next("920")["body"] as Map<*, *>
                assertEquals("lab-2", initial["taskId"])
                assertEquals(false, initial["enabled"])
                assertEquals(0.0, initial["revision"])
                send("921", "setSessionAutoReview", lead + ("enabled" to true))
                val reviewSession = (next("921")["body"] as Map<*, *>)["session"] as Map<*, *>
                assertEquals("lab-2", reviewSession["id"])
                assertEquals(true, reviewSession["autoReviewEnabled"])
                val optIn = lead + mapOf("enabled" to true, "revision" to 0)
                command("lose-merge-reply")
                send("922", "setTaskAutoMerge", optIn)
                assertNotNull(next("922")["failure"])
                send("923", "getTaskAutoMerge", child)
                val current = next("923")["body"] as Map<*, *>
                assertEquals(true, current["enabled"])
                assertEquals(1.0, current["revision"])
                assertEquals(prior + 2, mutations())
                send("924", "setTaskAutoMerge", optIn + ("enabled" to false))
                assertEquals(409.0, next("924")["status"])
                send("925", "setTaskAutoMerge", lead + mapOf("enabled" to false, "revision" to 1))
                assertEquals(false, (next("925")["body"] as Map<*, *>)["enabled"])
                send("926", "getSession", lead)
                assertEquals(true, ((next("926")["body"] as Map<*, *>)["session"] as Map<*, *>)["autoReviewEnabled"])
                send("927", "setSessionAutoReview", lead + ("enabled" to false))
                assertEquals(false, ((next("927")["body"] as Map<*, *>)["session"] as Map<*, *>)["autoReviewEnabled"])
                assertEquals(prior + 5, mutations())
                send("33", "getTaskCostLimit", thread)
                assertEquals(1.25, (next("33")["body"] as Map<*, *>)["reportedCostUsd"])
                send("34", "listTaskGroupCosts", mapOf("projectId" to "lab"))
                assertEquals(200.0, next("34")["status"])
                send("83", "getWorkflowRun", thread)
                val run = next("83")["body"] as Map<*, *>
                val gate = (run["steps"] as List<*>).single() as Map<*, *>
                assertEquals("decide", gate["control"])
                val answer = thread + mapOf("run" to run["run"]!!, "revision" to gate["revision"]!!,
                    "key" to gate["key"]!!, "evidence" to gate["evidence"]!!, "requestId" to "phone")
                send("84", "decideWorkflowGate", answer + ("operation" to "recheck"))
                assertEquals(409.0, next("84")["status"])
                send("85", "decideWorkflowGate", answer + mapOf("choice" to "north", "notes" to ""))
                assertEquals(200.0, next("85")["status"])
                send("86", "getWorkflowRun", thread + ("beforeRevision" to 10))
                val history = next("86")["body"] as Map<*, *>
                val firstStep = (history["steps"] as List<*>).first() as Map<*, *>
                assertEquals("north", (firstStep["decision"] as Map<*, *>)["choice"])
                assertNull(firstStep["control"])
                val hold = thread + mapOf("command" to "hold", "expectedRevision" to 3, "requestId" to "one")
                send("35", "applyTaskCommand", hold)
                assertEquals(200.0, next("35")["status"])
                send("36", "applyTaskCommand", hold + ("expectedRevision" to 2))
                assertEquals(409.0, next("36")["status"])
                val accept = hold + mapOf("command" to "complete", "reason" to "accepted", "requestId" to "plan")
                send("81", "applyTaskCommand", accept)
                val accepted = (next("81")["body"] as Map<*, *>)["task"] as Map<*, *>
                assertEquals("accepted", accepted["completionReason"])
                send("82", "applyTaskCommand", accept + ("expectedRevision" to 1))
                assertEquals(409.0, next("82")["status"])
                send("38", "resumeAgent", thread + ("expectedOpenRevision" to 2))
                assertEquals(409.0, next("38")["status"])
                send("37", "resumeAgent", thread + ("expectedOpenRevision" to 3))
                assertEquals(200.0, next("37")["status"])
                command("change")
                assertEquals("lab", (next("1")["event"] as Map<*, *>)["projectId"])
                projects("3", "Lab 1")
                send("1", "cancel")
                command("closed")
                fun update(id: String, decision: Map<String, Any> = emptyMap()): Map<*, *> {
                    val read = "action" !in decision
                    send(id, if (read) "getDaemonUpdate" else "requestDaemonUpdate", decision)
                    val reply = next(id)
                    assertEquals(200.0, reply["status"])
                    val body = reply["body"] as Map<*, *>
                    assertEquals(host.identity, body["hostId"])
                    assertNotEquals(host.handle, body["hostId"])
                    return body
                }
                fun decisionId() = java.util.UUID.randomUUID().toString()
                assertEquals(0.0, update("901")["checkedAt"])
                val check = mapOf("action" to "check", "requestId" to decisionId())
                assertEquals("checking", update("902", check)["checkState"])
                command("update-step")
                val offer = update("903")
                assertEquals("idle", offer["phase"])
                assertEquals("v2.0.0", offer["offeredTag"])
                command("update-wait")
                val waiting = update("904", mapOf("inspect" to "1"))
                assertEquals("deferred", waiting["phase"])
                assertEquals("lab-3", ((waiting["blockers"] as List<*>).single() as Map<*, *>)["sessionId"])
                val force = mapOf("action" to "force", "requestId" to decisionId(),
                    "offeredTag" to "v2.0.0", "forceToken" to waiting["forceToken"]!!)
                send("905", "requestDaemonUpdate", force + ("forceToken" to offer["forceToken"]!!))
                assertEquals(409.0, next("905")["status"])
                val escalation = update("906", force)
                assertEquals(true, escalation["forced"])
                assertEquals(force["requestId"], escalation["requestId"])
                assertEquals(waiting["waitingSince"], escalation["waitingSince"])
                command("update-restart")
                channel.bind(host)
                val finished = update("907")
                assertEquals("idle", finished["phase"])
                assertEquals("ready", finished["lastResult"])
                assertEquals("v2.0.0", finished["installedTag"])
                assertEquals(finished["installedTag"], finished["lastTag"])
                assertEquals(force["requestId"], finished["requestId"])
                command("change")
                channel.bind(host)
                send("4", "events")
                assertEquals("2", (next("4")["event"] as Map<*, *>)["seq"])
                projects("5", "Lab 2")
                val revoked = openReport("805")
                command("revoked")
                assertEquals("OFFLINE", next("4")["failure"])
                command("closed")
                send("6", "getDaemonUpdate")
                assertEquals(401.0, next("6")["status"])
                assertEquals(Status.REVOKED, registry.selected()?.status)
                assertTrue(channel.generation.isEmpty())
                assertThrows(java.io.IOException::class.java) { revoked.stream.read() }
            }
            output.close()
            assertTrue(daemon.waitFor(3, TimeUnit.SECONDS))
            assertEquals(0, daemon.exitValue())
        } finally {
            daemon.destroyForcibly()
        }
    }
}
