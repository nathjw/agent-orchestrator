package io.aoagents.android

import java.util.UUID
import java.util.concurrent.ArrayBlockingQueue
import java.util.concurrent.CountDownLatch
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.Semaphore
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit

private val largeReplies = setOf("getProjectWorkQueue", "listSessionPRs", "listReviews", "getReviewerConversation",
    "getSessionWorkspaceManifest", "getSessionWorkspaceCommitSelection", "getSessionWorkspaceFile")

internal fun bridgeReply(name: String, token: String, envelope: Map<String, Any>, message: Map<String, Any>,
    transfer: JsonTransfer? = null): String {
    val encoded = json.toJson(envelope + message)
    return when {
        encoded.contains(token) -> json.toJson(envelope + ("failure" to "IDENTITY"))
        encoded.length > (if (name in largeReplies) 3500000 else 1100000) ->
            json.toJson(envelope + (transfer?.encoded(encoded) ?: mapOf("failure" to "LIMIT")))
        else -> encoded
    }
}

// Exact public provider pages only. Reject user info, escapes, ports, queries and fragments.
internal fun providerPage(url: String): Boolean {
    if (url.length > 2048) return false
    val part = "[a-zA-Z0-9_-][a-zA-Z0-9_.-]*"
    return Regex("https://(github[.]com/$part/$part/pull|gitlab[.]com/$part(/$part)+/-/merge_requests)/[1-9][0-9]*").matches(url)
}

// The only address a device code opens. It never comes from the frame or the host.
internal const val CODEX_DEVICE_PAGE = "https://auth.openai.com/codex/device"
private val deviceCode = Regex("[A-Z0-9]{4}-[A-Z0-9]{4,5}")

// The trusted frame has one foreground subscription and four short operations.
// All ownership changes and deliveries happen on the Activity thread.
internal class DataChannel(
    private val enqueue: (() -> Unit) -> Unit,
    private val revoke: (Host) -> Unit,
    private val files: Documents? = null,
    private val previews: Previews? = null,
    private val viewer: HtmlViewer? = null,
    private val copy: (String) -> Unit = {},
    private val browse: (String) -> Boolean = { false },
) : AutoCloseable {
    private val workers = ThreadPoolExecutor(5, 5, 30, TimeUnit.SECONDS, ArrayBlockingQueue(5))
    // A native decode can finish after cancellation. Keep subsequent region
    // requests off the shared workers and remove obsolete pans before dispatch.
    private class RegionTask(val work: Work, task: Runnable) : Runnable by task
    private val regions = ThreadPoolExecutor(1, 1, 30, TimeUnit.SECONDS, ArrayBlockingQueue(4)).apply {
        allowCoreThreadTimeOut(true)
    }
    private val jobs = mutableMapOf<String, Work>()
    private class Receipt(val index: Int, val ack: CountDownLatch)
    private val receipts = mutableMapOf<String, Receipt>()
    private var html: Work? = null
    private var stream: Work? = null
    private var bound: Host? = null
    var generation = ""
        private set

    fun bind(host: Host?) {
        jobs.values.forEach { it.cancel() }
        jobs.clear()
        receipts.values.forEach { it.ack.countDown() }
        receipts.clear()
        regions.queue.clear()
        html = null
        viewer?.close()
        previews?.clear()
        stream = null
        bound = host?.takeIf { it.status == Status.ONLINE && it.token.isNotEmpty() }
        generation = if (bound == null) "" else UUID.randomUUID().toString()
    }

    fun receive(origin: String, main: Boolean, raw: String, reply: (String) -> Unit) {
        if (origin != ORIGIN || !main || raw.length > 262144) return
        val msg = try { json.fromJson(raw) as? Map<*, *> } catch (_: Exception) { null } ?: return
        // Local disposal only. The trusted frame can outlive the host
        // connection, and the reader ID addresses just its parked page.
        if (msg["op"] == "releaseHtml") {
            if (msg["v"] != 1.0 || msg.keys != setOf("v", "op", "args")) return
            val args = msg["args"] as? Map<*, *> ?: return
            val reader = args["reader"] as? String ?: return
            if (args.size == 1 && Regex("[a-f0-9-]{36}").matches(reader)) viewer?.release(reader)
            return
        }
        val id = (msg["id"] as? String)?.takeIf { Regex("[1-9][0-9]{0,15}").matches(it) } ?: return
        val host = bound ?: return
        if (msg["v"] != 1.0 || msg["handle"] != host.handle || msg["generation"] != generation) return
        val envelope = mapOf("v" to 1, "handle" to host.handle, "generation" to generation, "id" to id)
        fun reject() = reply(json.toJson(envelope + ("failure" to "CANCELLED")))
        if (msg.keys != envelope.keys + setOf("op", "args")) return reject()
        val name = msg["op"] as? String ?: return reject()
        val args = msg["args"] as? Map<*, *> ?: return reject()
        if (name == "ack") {
            val receipt = receipts[id] ?: return
            if (args.size == 1 && args["index"] == receipt.index.toDouble()) receipts.remove(id)?.ack?.countDown()
            return
        }
        if (name == "cancel" && args.isEmpty()) {
            val old = jobs.remove(id)
            old?.cancel()
            receipts.remove(id)?.ack?.countDown()
            regions.queue.removeIf { it is RegionTask && it.work === old }
            previews?.clear(id)
            if (html != null && html === old) {
                html = null
                viewer?.close()
            }
            if (stream === old) stream = null
            return
        }
        if (id in jobs) return
        if (name == "openPullRequest") {
            val url = args["url"] as? String ?: return reject()
            if (args.size != 1 || !providerPage(url) || url.contains(host.token) || !browse(url)) return reject()
            reply(json.toJson(envelope + mapOf("status" to 200, "body" to emptyMap<String, Any>())))
            return
        }
        if (name == "openCodexDevicePage") {
            val code = args["code"] as? String ?: return reject()
            if (args.size != 1 || !deviceCode.matches(code)) return reject()
            copy(code)
            if (!browse(CODEX_DEVICE_PAGE)) return reject()
            reply(json.toJson(envelope + mapOf("status" to 200, "body" to emptyMap<String, Any>())))
            return
        }
        val events = name == "events"
        val activeRequests = jobs.size - if (stream == null) 0 else 1
        if (events && stream != null || !events && activeRequests >= 4) return reject()
        val work = Work(id)
        // Verification uses a normal bounded job and never owns the displayed page.
        if (name == "openHtmlArtifact" && args["verifyOnly"] != true) {
            if (html != null || viewer == null) return reject()
            html = work
        }
        val retained = if (html === work) viewer?.retained(args["reader"] as? String) else null
        jobs[id] = work
        if (events) stream = work
        val slots = Semaphore(16) // Bound frames posted but not delivered on the UI thread.
        fun deliver(message: Map<String, Any>, terminal: Boolean, revoked: Boolean = false, transfer: JsonTransfer? = null) {
            val safe = bridgeReply(name, host.token, envelope, message, transfer)
            enqueue {
                if (!terminal) slots.release()
                if (jobs[id] !== work) return@enqueue
                if (terminal) {
                    jobs.remove(id)
                    receipts.remove(id)
                    if (html === work) html = null
                    if (stream === work) stream = null
                }
                if (revoked) bind(null)
                reply(safe)
            }
        }
        try {
            val task = Runnable {
                try {
                    work.check()
                    if (name == "previewMember") {
                        val body = try { requireNotNull(previews).member(args, work) }
                            catch (e: Failure) { throw e } catch (_: Exception) { fail(Status.DENIED) }
                        deliver(mapOf("status" to 200, "body" to body), true)
                        return@Runnable
                    }
                    if (name == "imageRegion" || name == "pdfPage" || name == "previewText") {
                        val reader = requireNotNull(previews)
                        val body = when (name) {
                            "previewText" -> reader.text(args, work)
                            "pdfPage" -> reader.page(args, work)
                            else -> reader.region(args, work)
                        }
                        deliver(mapOf("status" to 200, "body" to body), true)
                        return@Runnable
                    }
                    val url = destination(host.address, true)
                    if (name == "previewLocal") {
                        val (doc, page) = try {
                            require(args.keys == setOf("scope", "file", "page"))
                            val scope = FileScope.parse(host.handle, args["scope"])
                            val page = args["page"] as Double
                            require(page in 1.0..2000.0 && page % 1 == 0.0)
                            requireNotNull(files).get(scope, args["file"] as String) to page.toInt()
                        } catch (_: Exception) { fail(Status.STALE) }
                        val body = try { requireNotNull(previews).render(doc.file, doc.name, page - 1, work) }
                            catch (e: Failure) { throw e } catch (_: Exception) { fail(Status.STALE) }
                        deliver(mapOf("status" to 200, "body" to body), true)
                        return@Runnable
                    }
                    val operation = try { Operation.from(url, name, args, host.handle, files) }
                        catch (e: Failure) { throw e } catch (_: Exception) { fail(Status.CANCELLED) }
                    // One frame outstanding per read, all the way through the
                    // WebView queue. Only this call's worker waits for the ack.
                    val transfer = if (!operation.jsonRead) null else JsonTransfer { frame ->
                        work.check()
                        val encoded = json.toJson(envelope + frame)
                        val receipt = (frame["index"] as? Int)?.let { Receipt(it, CountDownLatch(1)) }
                        enqueue {
                            if (jobs[id] !== work) receipt?.ack?.countDown()
                            else {
                                if (receipt != null) receipts[id] = receipt
                                reply(encoded)
                            }
                        }
                        if (receipt != null && !receipt.ack.await(60, TimeUnit.SECONDS)) fail(Status.OFFLINE)
                        work.check()
                    }
                    val response = if (operation.html != null) {
                        val result = HtmlDocument.load(requireNotNull(files).dir, url, host, work, operation, retained,
                            progress = { frame ->
                                if (slots.tryAcquire()) deliver(frame, false)
                            }) { page ->
                            enqueue {
                                if (jobs[id] !== work || work.cancelled) {
                                    if (page !== retained) page.close()
                                } else if (page === retained && viewer?.retained(page.reader) !== page) {
                                    deliver(mapOf("failure" to "EXPIRED"), true)
                                } else if (page.artifact.verifyOnly) {
                                    page.close()
                                    deliver(mapOf("status" to 200, "body" to mapOf("verified" to true)), true)
                                } else requireNotNull(viewer).show(page) { result ->
                                    if (result == "DISPLAYED") {
                                        reply(json.toJson(envelope + ("reader" to page.reader)))
                                        return@show
                                    }
                                    val message = when (result) {
                                        null -> mapOf("status" to 200, "body" to mapOf("closed" to true))
                                        "VERSIONS" -> mapOf("status" to 200, "body" to mapOf("versions" to true))
                                        else -> mapOf("failure" to result)
                                    }
                                    deliver(message, true)
                                }
                            }
                        }
                        // The outstanding call owns both the download and the displayed page.
                        if (result["status"] == 200) return@Runnable
                        // Do not forward arbitrary response content from a report URL.
                        val revoked = (result["body"] as? Map<*, *>)?.get("code") == "DEVICE_REVOKED"
                        mapOf("status" to result.getValue("status"), "body" to mapOf(
                            "code" to if (revoked) "DEVICE_REVOKED" else "REPORT_UNAVAILABLE"))
                    } else Daemon(url, work).use { daemon ->
                        daemon.execute(host, operation, previews, transfer = transfer) { frame ->
                            if (!slots.tryAcquire(1, TimeUnit.SECONDS)) fail(Status.OFFLINE)
                            work.check()
                            deliver(if (operation.preview != null) frame else mapOf("event" to frame), false)
                        }
                    }
                    val revoked = response["status"] == 401 && (response["body"] as? Map<*, *>)?.get("code") == "DEVICE_REVOKED"
                    if (revoked) revoke(host)
                    deliver(response, true, revoked, transfer)
                } catch (error: Exception) {
                    val reason = (error as? Failure)?.status ?: Status.OFFLINE
                    deliver(mapOf("failure" to reason.name), true, reason == Status.STORAGE)
                }
            }
            if (name == "imageRegion") regions.execute(RegionTask(work, task))
            else workers.execute(task)
        } catch (_: RejectedExecutionException) {
            jobs.remove(id)
            if (html === work) html = null
            if (stream === work) stream = null
            reject()
        }
    }

    override fun close() {
        bind(null)
        previews?.discard()
        regions.shutdownNow()
        workers.shutdownNow()
    }
}
