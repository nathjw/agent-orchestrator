import { afterEach, expect, it, vi, expectTypeOf } from "vitest";
import type { components } from "../../frontend/src/api/schema";
import type { NativePort } from "./bridge";
import { HostError, PairedClient, type Projects, type Writes } from "./client";
import { triggerGuard } from "./automationEvents";
import { foreground } from "./foreground";
import { verifyFiles } from "./planning";
import { WriteAttempt } from "./writes";

const a = { handle: "a".repeat(36), generation: "1".repeat(36) };
const b = { handle: "b".repeat(36), generation: "2".repeat(36) };
const projects = (name: string): Projects => ({
	projects: [{ id: "same", name, kind: "scratch", path: "", folderMissing: false, sessionPrefix: "lab" }],
});
const queue = { lanes: [{ id: "lane", projectId: "same" }] };
const draft = (): Writes["createDraft"] => ({
	projectId: "same", body: { laneId: "lane", title: "Title", prompt: "Text", draft: true, clientRequestId: "abc" },
});
function fixture() {
	const sent: { id: string; op: string; handle: string; generation: string; args: unknown }[] = [];
	const port: NativePort = { onmessage: null, postMessage: raw => sent.push(JSON.parse(raw)) };
	function deliver(payload: object, request = sent.at(-1)!) {
		port.onmessage?.(new MessageEvent("message", { data: JSON.stringify({ v: 1, ...request, ...payload }) }));
	}
	const reply = (body: unknown, status = 200) => deliver({ body, status, requestId: "correlation" });
	const event = (seq: string, request = sent.find(x => x.op === "events")!) =>
		deliver({ event: { type: "session_updated", seq, projectId: "same", sessionId: "task" } }, request);
	const ops = () => sent.map(x => x.op);
	return { port, sent, reply, deliver, event, ops };
}
afterEach(() => vi.useRealTimers());

it("releases each Planning ZIP verification and keeps a normal reader open until dismissed", async () => {
	const f = fixture();
	const client = new PairedClient(f.port, a, vi.fn());
	const version = { sessionId: "lead", path: "delivery.zip", version: 2, fingerprint: "a".repeat(64), size: 400 };
	const file = { handle: a.handle, project: "lab", ...version };
	const caller = new AbortController();
	const listing = { kind: "archive", archive: "saved", entries: [] };
	for (let i = 0; i < 3; i++) {
		const check = verifyFiles(client, [{ file }], caller.signal);
		const request = f.sent.at(-1)!;
		expect(request.op).toBe("previewVersion");
		f.reply(listing);
		expect(await check).toMatch(/partial/);
		expect(f.sent.at(-1)).toMatchObject({ id: request.id, op: "cancel" });
		expect(caller.signal.aborted).toBe(false);
	}
	const pending = verifyFiles(client, [{ file }], caller.signal);
	const last = f.sent.at(-1)!;
	caller.abort();
	await expect(pending).rejects.toMatchObject({ name: "AbortError" });
	expect(f.sent.at(-1)).toMatchObject({ id: last.id, op: "cancel" });

	const reader = new AbortController();
	const open = client.read("previewVersion", { ...version, page: 1 }, reader.signal);
	const request = f.sent.at(-1)!;
	f.reply(listing);
	expect((await open).body).toEqual(listing);
	expect(f.sent.at(-1)?.op).toBe("previewVersion");
	reader.abort();
	expect(f.sent.at(-1)).toMatchObject({ id: request.id, op: "cancel" });
});

it("waits for a complete read across slow chunks and acknowledges each one on its own call", async () => {
	vi.useFakeTimers();
	const f = fixture(), lost = vi.fn();
	const client = new PairedClient(f.port, a, lost);
	const read = client.read("listProjects", {});
	const request = f.sent[0];
	const encoded = JSON.stringify({ status: 200, requestId: "trace", body: projects("Atlas") });
	await vi.advanceTimersByTimeAsync(60000);
	f.deliver({ progress: true }, request);
	for (const [index, chunk] of [encoded.slice(0, 19), encoded.slice(19)].entries()) {
		await vi.advanceTimersByTimeAsync(60000);
		f.deliver({ index, chunk }, request);
		expect(f.sent.at(-1)).toMatchObject({ op: "ack", id: request.id, ...a, args: { index } });
	}
	f.deliver({ chunks: 2 }, request);
	expect(await read).toEqual({ status: 200, requestId: "trace", body: projects("Atlas") });
	expect(f.ops()).toEqual(["listProjects", "ack", "ack"]);
	expect(lost).not.toHaveBeenCalled();
	expect(vi.getTimerCount()).toBe(0);
	client.close();
});

it("discards a partial download on cancellation or pairing change, even with colliding project IDs", async () => {
	const f = fixture();
	const old = new PairedClient(f.port, a, vi.fn());
	const signal = new AbortController();
	const cancelled = old.read("listProjects", {}, signal.signal);
	f.deliver({ chunk: "{", index: 0 });
	signal.abort();
	await expect(cancelled).rejects.toMatchObject({ name: "AbortError" });
	const pending = old.read("listProjects", {});
	const previous = f.sent.at(-1)!;
	f.deliver({ chunk: "{", index: 0 });
	old.close();
	await expect(pending).rejects.toMatchObject({ name: "AbortError" });
	const current = new PairedClient(f.port, b, vi.fn());
	const read = current.read("listProjects", {});
	f.deliver({ chunk: "}", index: 1 }, previous);
	f.deliver({ chunks: 2 }, previous);
	f.reply(projects("Office"));
	expect((await read).body).toEqual(projects("Office"));
	expect(f.ops()).toEqual(["listProjects", "ack", "cancel", "listProjects", "ack", "cancel", "listProjects"]);
	current.close();
});

it("rejects gaps, malformed transfers and native errors without replaying requests", async () => {
	const f = fixture(), lost = vi.fn();
	const client = new PairedClient(f.port, a, lost);
	for (const last of [{ index: 0, chunk: "duplicate" }, { chunks: 2 }, { chunks: 1 }, { status: 200, body: {} }]) {
		const read = client.read("listProjects", {});
		const request = f.sent.at(-1)!;
		f.deliver({ index: 0, chunk: "{" });
		f.deliver(last, request);
		await expect(read).rejects.toMatchObject({ failure: "MALFORMED" });
	}
	const read = client.read("listProjects", {});
	const request = f.sent.at(-1)!;
	f.deliver({ index: 0, chunk: "{" });
	f.deliver({ failure: "OFFLINE" }, request);
	await expect(read).rejects.toMatchObject({ failure: "OFFLINE" });
	expect(lost).toHaveBeenCalledOnce();
	client.reconciled(0);
	const write = client.write("createDraft", draft(), client.guard("same"));
	f.deliver({ failure: "LIMIT" });
	await expect(write).rejects.toMatchObject({ failure: "LIMIT" });
	expect(f.ops().filter(op => op === "createDraft")).toHaveLength(1);
	client.close();
});

it("uses the generated operation response, preserves errors, cancels requests and caches only missing capabilities", async () => {
	const f = fixture();
	const client = new PairedClient(f.port, a, vi.fn());
	const read = client.read("listProjects", {});
	expectTypeOf<Awaited<typeof read>["body"]>().toEqualTypeOf<components["schemas"]["ListProjectsResponse"]>();
	f.deliver({ ...b, status: 200, body: projects("wrong") });
	f.reply(projects("right"));
	expect(await read).toEqual({ status: 200, body: projects("right"), requestId: "correlation" });
	const args = { sessionId: "same", path: "a/test.txt", version: 1 };
	const abort = new AbortController();
	const file = client.read("getSessionArtifactVersion", args, abort.signal);
	abort.abort();
	await expect(file).rejects.toMatchObject({ name: "AbortError" });
	expect(f.sent.at(-1)).toMatchObject({ op: "cancel", ...a, id: f.sent[1].id });
	const unavailable = client.read("getSessionArtifactVersion", args);
	const error = { code: "ROUTE_NOT_FOUND", message: "Unavailable", error: "not_found", details: { capabilities: ["read"] } };
	f.reply(error, 404);
	await expect(unavailable).rejects.toMatchObject({ status: 404, requestId: "correlation", body: error, unsupported: true });
	await expect(client.read("getSessionArtifactVersion", args)).rejects.toBeInstanceOf(HostError);
	expect(f.sent).toHaveLength(4);
	client.close();
	expect(f.port.onmessage).toBeNull();
});

it("deduplicates events, reconciles gaps, coalesces bursts and discards late events and reads after a switch", async () => {
	vi.useFakeTimers();
	const f = fixture();
	const update = vi.fn(), lost = vi.fn(), invalidated = vi.fn();
	const first = foreground(f.port, a, update, lost);
	first.subscribe(invalidated);
	expect(first.writable).toBe(false);
	const stream = f.sent[0];
	f.deliver({ event: { type: "cursor", seq: "7" } });
	await vi.advanceTimersByTimeAsync(500);
	f.reply(projects("A"));
	await vi.advanceTimersByTimeAsync(0);
	expect(first.writable).toBe(true);
	f.event("8");
	expect(first.writable).toBe(true);
	f.event("8");
	f.event("6");
	expect(invalidated).toHaveBeenCalledTimes(2);
	expect(invalidated).toHaveBeenLastCalledWith(expect.objectContaining({ seq: "8" }));
	f.event("12");
	expect(first.writable).toBe(false);
	expect(invalidated).toHaveBeenLastCalledWith(undefined);
	await vi.advanceTimersByTimeAsync(500);
	for (let n = 13; n < 90; n++) f.event(String(n));
	expect(f.ops()).toEqual(["events", "listProjects", "listProjects"]);
	const late = f.sent.at(-1)!;
	first.close();
	expect(f.ops().slice(-2)).toEqual(["cancel", "cancel"]);
	const second = foreground(f.port, b, update, lost);
	expect(first.key("same")).not.toEqual(second.key("same"));
	f.deliver({ event: { type: "cursor", seq: "0" } });
	f.event("91", stream);
	await vi.advanceTimersByTimeAsync(500);
	f.deliver({ status: 200, body: projects("old A") }, late);
	f.reply(projects("B"));
	for (let i = 0; i < 3; i++) {
		f.deliver({ event: { type: "heartbeat" } }, f.sent.find(x => x.op === "events" && x.handle === b.handle));
		await vi.advanceTimersByTimeAsync(30000);
	}
	expect(update).toHaveBeenCalledTimes(2);
	expect(update.mock.calls.at(-1)![0]).toMatchObject({ ...projects("B"), handle: b.handle });
	expect(second.writable).toBe(true);
	await vi.advanceTimersByTimeAsync(500);
	expect(f.sent.at(-1)).toMatchObject({ op: "listProjects", ...b });
	expect(second.writable).toBe(true);
	f.reply(projects("Renamed"));
	await vi.advanceTimersByTimeAsync(0);
	expect(update.mock.calls.at(-1)![0]).toMatchObject(projects("Renamed"));
	second.close();
	await vi.runAllTimersAsync();
	expect(lost).not.toHaveBeenCalled();
	expect(vi.getTimerCount()).toBe(0);
});

it("defers periodic project reads after a slow snapshot while coalescing live changes promptly", async () => {
	vi.useFakeTimers();
	const f = fixture(), update = vi.fn(), lost = vi.fn();
	const client = foreground(f.port, a, update, lost);
	const stream = f.sent[0];
	f.deliver({ event: { type: "cursor", seq: "0" } }, stream);
	await vi.advanceTimersByTimeAsync(500);
	const reads = () => f.sent.filter(request => request.op === "listProjects");
	async function advance(seconds: number, reading = false) {
		for (let i = 0; i < seconds; i += 30) {
			f.deliver({ event: { type: "heartbeat" } }, stream);
			if (reading) f.deliver({ progress: true }, reads().at(-1)!);
			await vi.advanceTimersByTimeAsync(30000);
		}
	}
	await advance(120, true);
	f.reply(projects("First"));
	await vi.advanceTimersByTimeAsync(0);
	expect(update).toHaveBeenLastCalledWith(expect.objectContaining(projects("First")));
	await advance(90);
	expect(reads()).toHaveLength(1);
	await vi.advanceTimersByTimeAsync(500);
	expect(reads()).toHaveLength(2);

	// A real change followed by a periodic tick still gets a prompt follow-up.
	f.event("1");
	await advance(120, true);
	f.reply(projects("Second"));
	await vi.advanceTimersByTimeAsync(500);
	expect(reads()).toHaveLength(3);
	expect(update).toHaveBeenLastCalledWith(expect.objectContaining(projects("Second")));
	await advance(120, true);
	f.reply(projects("Third"));
	await vi.advanceTimersByTimeAsync(0);
	expect(update).toHaveBeenCalledTimes(3);
	// A live change also preempts an already deferred poll.
	f.event("2");
	await vi.advanceTimersByTimeAsync(500);
	expect(reads()).toHaveLength(4);
	await advance(120, true);
	f.reply(projects("Fourth"));
	await vi.advanceTimersByTimeAsync(0);
	expect(update).toHaveBeenCalledTimes(4);
	expect(lost).not.toHaveBeenCalled();
	client.close();
	expect(vi.getTimerCount()).toBe(0);
});

it("publishes each active snapshot during sustained change traffic and verifies without a quiet read", async () => {
	vi.useFakeTimers();
	const f = fixture();
	const update = vi.fn();
	const client = foreground(f.port, a, update, vi.fn());
	f.deliver({ event: { type: "cursor", seq: "0" } });
	for (let n = 1; n <= 3; n++) {
		await vi.advanceTimersByTimeAsync(500);
		expect(f.ops().filter(op => op === "listProjects")).toHaveLength(n);
		expect(client.writable).toBe(n !== 1);
		f.event(String(n));
		f.reply(projects("Lab " + n));
		await vi.advanceTimersByTimeAsync(0);
		expect(update).toHaveBeenLastCalledWith(expect.objectContaining(projects("Lab " + n)));
		expect(client.writable).toBe(true);
	}
	await vi.advanceTimersByTimeAsync(500);
	f.reply(projects("Current"));
	await vi.advanceTimersByTimeAsync(1000);
	expect(update).toHaveBeenCalledTimes(4);
	expect(client.writable).toBe(true);
	client.close();
});

it("coalesces taps, never replays on reconnect and checks the original receipt before an explicit identical retry", async () => {
	const f = fixture();
	const client = new PairedClient(f.port, a, vi.fn());
	const args = draft();
	const attempt = new WriteAttempt(a.handle, { operation: "createDraft", args });
	expect(() => attempt.submit(client)).toThrow(HostError);
	client.reconciled(0);
	const send = attempt.submit(client);
	expect(attempt.submit(client)).toBe(send);
	f.reply(queue);
	await Promise.resolve();
	expect(f.sent.at(-1)).toMatchObject({ op: "createDraft", args });
	client.close();
	expect(await send).toBe("uncertain");
	const next = new PairedClient(f.port, { ...a, generation: b.generation }, vi.fn());
	next.reconciled(0);
	args.body.prompt = "Changed";
	expect(await attempt.submit(next)).toBe("uncertain");
	expect(f.ops()).toEqual(["getProjectWorkQueue", "createDraft", "cancel"]);
	const retry = attempt.submit(next, true);
	expect(f.sent.at(-1)).toMatchObject({ op: "getWorkQueueItem", args: { itemId: "wq-abc" } });
	f.reply({ code: "WORK_ITEM_NOT_FOUND" }, 404);
	await Promise.resolve();
	await Promise.resolve();
	expect(f.sent.at(-1)?.op).toBe("getProjectWorkQueue");
	f.reply(queue);
	await Promise.resolve();
	expect(f.sent.at(-1)).toMatchObject({ op: "createDraft", args: draft() });
	f.reply({ item: { id: "wq-abc", projectId: "same" } }, 201);
	expect(await retry).toBe("confirmed");
	next.close();
});

it("blocks an invalidated preflight and re-reads a conflicting revision without repeating the move", async () => {
	const f = fixture();
	const client = new PairedClient(f.port, a, vi.fn());
	client.reconciled(0);
	const attempt = new WriteAttempt(a.handle, { operation: "moveWorkQueueItem",
		args: { projectId: "same", itemId: "item", body: { revision: 3, laneId: "lane" } } });
	const stale = attempt.submit(client);
	client.loseContinuity();
	f.reply(queue);
	await expect(stale).rejects.toThrow(HostError);
	client.reconciled(1);
	const move = attempt.submit(client);
	f.reply(queue);
	await Promise.resolve();
	const item = { projectId: "same", id: "item", revision: 3 };
	f.reply({ item });
	await Promise.resolve();
	await Promise.resolve();
	expect(f.sent.at(-1)?.op).toBe("moveWorkQueueItem");
	f.reply({ code: "WORK_QUEUE_CONFLICT" }, 409);
	await Promise.resolve();
	expect(f.sent.at(-1)?.op).toBe("getWorkQueueItem");
	f.reply({ item: { ...item, revision: 4 } });
	expect(await move).toBe("conflict");
	expect(attempt.current?.revision).toBe(4);
	expect(await attempt.submit(client, true)).toBe("conflict");
	expect(f.ops().filter(x => x === "moveWorkQueueItem")).toHaveLength(1);
	client.close();
});

it("finds a moved draft after the original lane was deleted and refuses cross-host recovery", async () => {
	const f = fixture();
	const old = new PairedClient(f.port, a, vi.fn());
	old.reconciled(0);
	const attempt = new WriteAttempt(a.handle, { operation: "createDraft", args: draft() });
	const send = attempt.submit(old);
	f.reply(queue);
	await Promise.resolve();
	old.close();
	expect(await send).toBe("uncertain");
	const other = new PairedClient(f.port, b, vi.fn());
	other.reconciled(0);
	expect(() => attempt.submit(other, true)).toThrow(HostError);
	other.close();
	const next = new PairedClient(f.port, { ...a, generation: "3".repeat(36) }, vi.fn());
	next.reconciled(0);
	const retry = attempt.submit(next, true);
	// Only the destination lane remains. A lane check before the receipt would report conflict.
	const moved = { projectId: "same", id: "wq-abc", revision: 2, laneId: "destination" };
	const remainingQueue = { lanes: [{ id: moved.laneId, projectId: moved.projectId }] };
	f.reply(f.sent.at(-1)?.op === "getProjectWorkQueue" ? remainingQueue : { item: moved });
	expect(await retry).toBe("recorded");
	expect(attempt.current).toEqual(moved);
	expect(f.ops()).toEqual(["getProjectWorkQueue", "createDraft", "cancel", "getWorkQueueItem"]);
	expect(await attempt.submit(next, true)).toBe("recorded");
	expect(f.ops().filter(op => op === "createDraft")).toHaveLength(1);
	next.close();
});

it("rejects an oversized upload locally and a missing stream capability without enabling writes", async () => {
	const f = fixture();
	const lost = vi.fn();
	const client = foreground(f.port, a, vi.fn(), lost);
	f.reply({ code: "NOT_IMPLEMENTED" }, 501);
	await Promise.resolve();
	expect(lost).toHaveBeenCalledWith(expect.objectContaining({ unsupported: true }));
	expect(client.writable).toBe(false);
	const next = new PairedClient(f.port, b, vi.fn());
	next.reconciled(0);
	const args = draft();
	args.body.attachments = [{ name: "test.txt", data: "a".repeat(262144), mimeType: "text/plain" }];
	await expect(next.write("createDraft", args, next.guard("same"))).rejects.toMatchObject({ status: 413 });
	expect(f.ops()).toEqual(["events"]);
	next.close();
});

it("drops cancelled and stale queued operations without posting them or using the stream slot", async () => {
	const f = fixture();
	const client = new PairedClient(f.port, a, vi.fn());
	client.reconciled(0);
	const reads = Array.from({ length: 4 }, () => client.read("listProjects", {}));
	const stream = client.stream(vi.fn()).catch(e => e);
	const controller = new AbortController();
	const cancelled = client.read("getSession", { sessionId: "task" }, controller.signal);
	const write = client.write("createDraft", draft(), client.guard("same"));
	const next = client.read("getSession", { sessionId: "next" });
	controller.abort();
	await expect(cancelled).rejects.toMatchObject({ name: "AbortError" });
	expect(f.ops()).toEqual([...Array(4).fill("listProjects"), "events"]);
	client.loseContinuity();
	f.deliver({ body: projects("lab"), status: 200 }, f.sent[0]);
	await expect(write).rejects.toMatchObject({ failure: "STALE" });
	expect(f.ops().slice(5)).toEqual(["getSession"]);
	expect(f.sent.at(-1)?.args).toEqual({ sessionId: "next" });
	const waiting = client.read("listProjects", {});
	client.close();
	await expect(waiting).rejects.toMatchObject({ name: "AbortError" });
	await Promise.allSettled([...reads, next, stream]);
	expect(f.ops().filter(op => op === "cancel")).toHaveLength(5);
});

it.each(["resumeAgent", "applyTaskCommand", "archiveCompletedSession", "killSession"] as const)("keeps a slow %s alive for the daemon budget", async op => {
	vi.useFakeTimers();
	const f = fixture(), lost = vi.fn();
	const client = new PairedClient(f.port, a, lost);
	client.reconciled(0);
	const pending = op === "archiveCompletedSession" ?
		client.write(op, { sessionId: "task", projectId: "same" }, client.guard("same")) : op === "killSession" ?
		client.write(op, { sessionId: "task" }, client.guard("same")) : op === "resumeAgent" ?
		client.write(op, { sessionId: "task", expectedOpenRevision: 2 }, client.guard("same")) :
		client.write(op, { sessionId: "task", expectedRevision: 2, command: "hold", requestId: "hold" }, client.guard("same"));
	const received = expect(pending).resolves.toMatchObject({ status: 200 });
	vi.advanceTimersByTime(600000);
	f.reply({ ok: true });
	await received;
	expect(lost).not.toHaveBeenCalled();
	expect(f.ops()).toEqual([op]);
	client.close();
});

it("keeps lane conflicts, uncertain delivery and missing support distinct on the paired connection", async () => {
	const f = fixture();
	const client = new PairedClient(f.port, a, vi.fn());
	client.reconciled(0);
	const reviewed = { projectId: "same", id: "lane", name: "Build", createdAt: "2026-01-01T00:00:00.123456789Z",
		maxConcurrency: 1, paused: false };
	const send = () => client.write("updateWorkQueueLane", { projectId: "same", laneId: "lane",
		body: { reviewed, name: "Checks", maxConcurrency: 2 } }, client.guard("same", []));
	const conflict = send();
	f.reply({ code: "WORK_QUEUE_LANE_CHANGED" }, 409);
	await expect(conflict).rejects.toMatchObject({ body: { code: "WORK_QUEUE_LANE_CHANGED" }, unsupported: false });
	const lost = send();
	f.deliver({ failure: "UNCERTAIN" });
	await expect(lost).rejects.toMatchObject({ failure: "UNCERTAIN", unsupported: false });
	expect(f.ops()).toEqual(["updateWorkQueueLane", "updateWorkQueueLane"]);
	expect(client.laneUpdatesUnavailable).toBe(false);
	const unavailable = send();
	f.reply({ code: "ROUTE_NOT_FOUND" }, 404);
	await expect(unavailable).rejects.toMatchObject({ unsupported: true });
	expect(client.laneUpdatesUnavailable).toBe(true);
	await expect(send()).rejects.toMatchObject({ unsupported: true });
	expect(f.sent).toHaveLength(3);
	client.close();
});

it("discards a pre-gap read and recovers on a post-gap snapshot even as events continue", async () => {
	vi.useFakeTimers();
	const f = fixture(), update = vi.fn(), ready = vi.fn();
	const client = foreground(f.port, a, update, vi.fn());
	client.observeReadiness(ready);
	f.deliver({ event: { type: "cursor", seq: "5" } });
	await vi.advanceTimersByTimeAsync(500);
	f.reply(projects("Verified"));
	await vi.advanceTimersByTimeAsync(0);
	const guard = client.guard("same", []);
	client.invalidate();
	await vi.advanceTimersByTimeAsync(500);
	expect(ready).toHaveBeenCalledTimes(1);
	f.event("8");
	expect(client.writable).toBe(false);
	f.reply(projects("Too early"));
	await vi.advanceTimersByTimeAsync(500);
	expect(update).toHaveBeenCalledOnce();
	f.event("9");
	f.reply(projects("Current"));
	await vi.advanceTimersByTimeAsync(0);
	expect(client.writable).toBe(true);
	expect(ready).toHaveBeenCalledTimes(3);
	expect(update).toHaveBeenLastCalledWith(expect.objectContaining(projects("Current")));
	expect(() => client.write("createDraft", draft(), guard)).toThrow(HostError);
	expect(f.ops()).toEqual(["events", "listProjects", "listProjects", "listProjects"]);
	client.close();
});

it.each(["progress", "target", "gap", "removed", "cancel"])(
	"checks the original intent behind four reads at dispatch (%s)", async scenario => {
		const f = fixture();
		const client = new PairedClient(f.port, a, vi.fn());
		client.reconciled(0, projects("A").projects);
		const reads = Array.from({ length: 4 }, () => client.read("listProjects", {}));
		const controller = new AbortController();
		const guard = client.guard("same", ["task"]);
		const change = { type: "session_updated", projectId: "same", sessionId: "other", seq: "1" };
		client.invalidate(change);
		const write = client.write("interruptSessionConversationTurn", { sessionId: "task" }, guard, controller.signal);
		expect(f.sent).toHaveLength(4);
		client.invalidate({ ...change, projectId: "elsewhere", sessionId: "task" });
		client.invalidate();
		if (scenario === "target") client.invalidate({ ...change, sessionId: "task" });
		if (scenario === "gap") { client.loseContinuity(); client.reconciled(client.continuity); }
		if (scenario === "cancel") controller.abort();
		if (scenario === "removed") client.reconciled(0, []);
		f.deliver({ body: projects("A"), status: 200 }, f.sent[0]);
		if (scenario === "progress") {
			await reads[0];
			expect(f.sent[4]).toMatchObject({ ...a, op: "interruptSessionConversationTurn", args: { sessionId: "task" } });
			f.reply({});
			await write;
			expect(f.sent).toHaveLength(5);
		} else {
			await expect(write).rejects.toMatchObject(scenario === "cancel" ? { name: "AbortError" } : { failure: "STALE" });
			expect(f.sent).toHaveLength(4);
		}
		client.close();
		await Promise.allSettled(reads);
	});

it("refuses a guard from another pairing even at the same cursor and generation", () => {
	const home = new PairedClient(fixture().port, a, vi.fn());
	const away = fixture();
	const other = new PairedClient(away.port, { ...a, handle: b.handle }, vi.fn());
	home.reconciled(0);
	other.reconciled(0);
	expect(() => other.write("createDraft", draft(), home.guard("same"))).toThrow(HostError);
	expect(away.sent).toEqual([]);
	home.close();
	other.close();
});

it.each([200, 403])("applies a project refresh (%s) before releasing its slot to a queued write", async status => {
	vi.useFakeTimers();
	const f = fixture();
	const client = foreground(f.port, a, vi.fn(), vi.fn());
	f.deliver({ event: { type: "cursor", seq: "7" } });
	await vi.advanceTimersByTimeAsync(500);
	f.reply(projects("Home"));
	await vi.advanceTimersByTimeAsync(0);
	client.invalidate();
	await vi.advanceTimersByTimeAsync(500);
	const held = f.sent.at(-1)!;
	const reads = Array.from({ length: 3 }, () => client.read("getSession", { sessionId: "task" }));
	const write = client.write("createDraft", draft(), client.guard("same", []));
	f.deliver({ body: { projects: [] }, status }, held);
	await expect(write).rejects.toMatchObject(status === 200 ? { failure: "STALE" } : { name: "AbortError" });
	expect(f.ops()).not.toContain("createDraft");
	client.close();
	await Promise.allSettled(reads);
});

it("keeps automation writes bound to the pairing and distinguishes a lost receipt from a missing route", async () => {
	const f = fixture();
	const client = new PairedClient(f.port, a, vi.fn());
	client.reconciled(0);
	const guard = client.guard("same", ["lead", "child"]);
	const read = client.read("getTaskAutoMerge", { sessionId: "child" });
	expectTypeOf<Awaited<typeof read>["body"]>().toEqualTypeOf<components["schemas"]["TaskAutoMergeResponse"]>();
	f.reply({ taskId: "lead", revision: 0, enabled: false });
	const { body } = await read;
	const merge = client.write("setTaskAutoMerge", { sessionId: body.taskId, enabled: true, revision: body.revision }, guard);
	f.deliver({ ...b, status: 200, body: { enabled: true } });
	f.deliver({ failure: "INCOMPATIBLE" });
	await expect(merge).rejects.toMatchObject({ unsupported: false });
	const review = () => client.write("setSessionAutoReview", { sessionId: "child", enabled: false }, guard);
	const missing = review();
	f.reply({ code: "ROUTE_NOT_FOUND" }, 404);
	await expect(missing).rejects.toMatchObject({ unsupported: true });
	await expect(review()).rejects.toMatchObject({ unsupported: true });
	expect(f.ops()).toEqual(["getTaskAutoMerge", "setTaskAutoMerge", "setSessionAutoReview"]);
	expect(f.sent[1]).toMatchObject({ ...a, args: { sessionId: "lead", enabled: true, revision: 0 } });
	guard.dispose();
	client.close();
});

it("binds a single Implementation POST to the current pairing and workflow revision", async () => {
	const f = fixture();
	const client = new PairedClient(f.port, a, vi.fn());
	client.reconciled(0);
	const guard = client.guard("same", ["lead"]);
	const args = { sessionId: "lead", expectedRevision: 11 };
	const write = client.write("switchToImplementation", args, guard);
	expectTypeOf<Awaited<typeof write>["body"]>().toEqualTypeOf<components["schemas"]["ControllersTaskWorkflowResponse"]>();
	f.deliver({ ...b, status: 200, body: { task: {} } });
	f.deliver({ failure: "INCOMPATIBLE" });
	await expect(write).rejects.toMatchObject({ unsupported: false });
	expect(f.sent).toEqual([expect.objectContaining({ ...a, op: "switchToImplementation", args })]);
	guard.dispose();
	client.close();
});

it("isolates policy reads on hosts with colliding session ids and never replays a timed-out or revoked change", async () => {
	vi.useFakeTimers();
	const f = fixture();
	const first = new PairedClient(f.port, a, vi.fn());
	const args = { sessionId: "same" };
	const old = first.read("listSessionConversationConfigOptions", args);
	const request = f.sent[0];
	first.close();
	await expect(old).rejects.toMatchObject({ name: "AbortError" });
	const lost = vi.fn();
	const other = new PairedClient(f.port, b, lost);
	other.reconciled(0);
	const read = other.read("listSessionConversationConfigOptions", args);
	f.deliver({ status: 200, body: { approvalPolicy: { approvalMode: "default" } } }, request);
	f.deliver({ ...a, status: 200, body: { approvalPolicy: { approvalMode: "default" } } });
	f.reply({ approvalPolicy: { approvalMode: "auto" } });
	expect((await read).body.approvalPolicy?.approvalMode).toBe("auto");
	const guard = other.guard("", ["same"]);
	const write = other.write("setSessionConversationTurnSettings", { ...args,
		body: { approvalRevision: "e".repeat(64), approvalMode: "accept-edits" } }, guard);
	const failed = expect(write).rejects.toMatchObject({ name: "AbortError" });
	await vi.advanceTimersByTimeAsync(31000);
	await failed;
	const verify = other.read("listSessionConversationConfigOptions", args);
	f.reply({ code: "DEVICE_REVOKED" }, 401);
	await expect(verify).rejects.toMatchObject({ status: 401 });
	expect(lost).toHaveBeenCalledTimes(2);
	expect(f.sent.filter(r => r.op.startsWith("set"))).toEqual([expect.objectContaining({ ...b, op: "setSessionConversationTurnSettings" })]);
	guard.dispose();
	other.close();
});

it("sends only reviewed lifecycle fields and never falls back to an unguarded resume", async () => {
	const f = fixture();
	const client = new PairedClient(f.port, a, vi.fn());
	client.reconciled(0);
	const guard = client.guard("");
	for (const command of ["stop_and_archive", "archive", "restore", "reopen"] as const) {
		const args = { sessionId: "chat", expectedRevision: 8, command, requestId: crypto.randomUUID() };
		const pending = client.write("applyTaskCommand", args, guard);
		expect(f.sent.at(-1)).toMatchObject({ ...a, op: "applyTaskCommand" });
		expect(f.sent.at(-1)?.args).toEqual(args);
		f.reply({ task: {} });
		await pending;
	}
	const resume = () => client.write("resumeAgent", { sessionId: "chat", expectedOpenRevision: 9 }, guard);
	const lost = resume();
	f.deliver({ failure: "INCOMPATIBLE" });
	await expect(lost).rejects.toMatchObject({ unsupported: false });
	const unsupported = resume();
	f.reply({}, 405);
	await expect(unsupported).rejects.toMatchObject({ unsupported: true });
	await expect(resume()).rejects.toMatchObject({ unsupported: true });
	expect(f.sent.slice(4).map(c => c.args)).toEqual(Array(2).fill({ sessionId: "chat", expectedOpenRevision: 9 }));
	guard.dispose();
	client.close();
});

it("keeps a changed target retryable and caches an explicit stop capability conflict", async () => {
	const f = fixture();
	const client = new PairedClient(f.port, a, vi.fn());
	client.reconciled(0);
	const guard = client.guard("same");
	const stop = () => client.write("stopAgents", { scope: "agent", sessionId: "orch", expectedAgentRevision: "a".repeat(64) }, guard);
	const changed = stop();
	f.reply({ code: "TASK_CHANGED" }, 409);
	await expect(changed).rejects.toMatchObject({ unsupported: false });
	expect(client.stopAgentsUnavailable).toBe(false);
	const unsupported = stop();
	f.reply({ code: "AGENT_STOP_UNSUPPORTED" }, 409);
	await expect(unsupported).rejects.toMatchObject({ unsupported: true });
	expect(client.stopAgentsUnavailable).toBe(true);
	await expect(stop()).rejects.toMatchObject({ unsupported: true });
	expect(f.ops()).toEqual(["stopAgents", "stopAgents"]);
	guard.dispose();
	client.close();
});

it("binds stop, guarded resumes and clean replacement to the paired write guard without replay", async () => {
	const f = fixture();
	const client = new PairedClient(f.port, a, vi.fn());
	client.reconciled(client.continuity, projects("Lab").projects);
	const guard = client.guard("same");
	const expectedAgentRevision = "a".repeat(64);
	const child = { sessionId: "child", expectedAgentRevision };
	const stop = client.write("stopAgents", { ...child, scope: "agent" }, guard);
	expect(f.sent.at(-1)).toMatchObject({ ...a, op: "stopAgents", args: { ...child, scope: "agent" } });
	f.reply({ agents: [{ sessionId: "child", state: "stopped" }] });
	expect((await stop).body.agents[0].state).toBe("stopped");
	const resume = client.write("resumeMember", child, guard);
	f.deliver({ failure: "INCOMPATIBLE" });
	await expect(resume).rejects.toMatchObject({ unsupported: false });
	expect(f.ops()).toEqual(["stopAgents", "resumeMember"]);
	const old = client.write("spawnOrchestrator", { projectId: "same", clean: true, expectedAgentRevision }, guard);
	f.reply({ code: "ROUTE_NOT_FOUND" }, 404);
	await expect(old).rejects.toMatchObject({ unsupported: true });
	await expect(client.write("spawnOrchestrator", { projectId: "same", clean: true, expectedAgentRevision }, guard))
		.rejects.toMatchObject({ unsupported: true });
	client.loseContinuity();
	client.reconciled(client.continuity);
	expect(() => client.write("resumeOrchestrator", child, guard)).toThrow();
	expect(f.ops()).toEqual(["stopAgents", "resumeMember", "spawnOrchestrator"]);
	guard.dispose();
	client.close();
});

it("discards run and version responses from other pairings and retired generations", async () => {
	const f = fixture();
	const client = new PairedClient(f.port, a, vi.fn());
	const args = { automationId: "morning", runId: "first" };
	const detail = client.read("getAutomationRun", args);
	expect(f.sent.at(-1)).toMatchObject({ ...a, op: "getAutomationRun", args });
	f.deliver({ ...b, status: 200, body: { run: { id: "wrong" } } });
	f.deliver({ generation: b.generation, status: 200, body: { run: { id: "stale" } } });
	f.reply({ run: { id: "first" } });
	expect((await detail).body.run.id).toBe("first");
	const selection = { automationId: "morning", name: "state.md" };
	const preview = client.read("previewAutomationCheckpoint", selection);
	expect(f.sent.at(-1)).toMatchObject({ ...a, op: "previewAutomationCheckpoint", args: selection });
	f.deliver({ handle: b.handle, status: 200, body: { text: "other" } });
	f.deliver({ generation: b.generation, status: 200, body: { text: "retired" } });
	f.reply({ text: "current" });
	expect((await preview).body.text).toBe("current");
	const page = { automationId: "morning", limit: 25, cursor: "" };
	const versions = client.read("listAutomationVersions", page);
	expect(f.sent.at(-1)).toMatchObject({ ...a, op: "listAutomationVersions", args: page });
	f.deliver({ handle: b.handle, status: 200, body: { versions: [{ revision: 99 }] } });
	f.reply({ versions: [] });
	expect((await versions).body.versions).toEqual([]);
	client.close();
});

it("scopes named schedule reads to one pairing generation and remembers an unsupported operation", async () => {
	const f = fixture();
	const client = new PairedClient(f.port, a, vi.fn());
	const page = { limit: 25, cursor: "MjU" };
	const owner = { automationId: "morning" };
	const listing = client.read("listAutomations", { ...page, projectId: "lab" });
	expect(f.sent[0]).toMatchObject({ ...a, op: "listAutomations", args: { ...page, projectId: "lab" } });
	f.deliver({ ...b, status: 200, body: { automations: [{ id: "other" }] } });
	f.deliver({ generation: b.generation, status: 200, body: { automations: [{ id: "stale" }] } });
	f.reply({ automations: [] });
	expect((await listing).body.automations).toEqual([]);
	const definition = client.read("getAutomation", owner);
	expect(f.sent.at(-1)).toMatchObject({ ...a, op: "getAutomation", args: owner });
	f.reply({ automation: { id: "morning" } });
	expect((await definition).body.automation.id).toBe("morning");
	const runs = client.read("listAutomationRuns", { ...owner, ...page });
	expect(f.sent.at(-1)).toMatchObject({ ...a, op: "listAutomationRuns", args: { ...page, ...owner } });
	f.reply({}, 501);
	await expect(runs).rejects.toMatchObject({ unsupported: true });
	await expect(client.read("listAutomationRuns", { ...owner, ...page })).rejects.toMatchObject({ unsupported: true });
	expect(f.ops()).toEqual(["listAutomations", "getAutomation", "listAutomationRuns"]);
	client.close();
});

it("rejects stale schedule writes and drops retired previews without replaying uncertain creates", async () => {
	const f = fixture(), next = fixture();
	const client = new PairedClient(f.port, a, vi.fn());
	const replacement = new PairedClient(next.port, { ...a, generation: b.generation }, vi.fn());
	client.reconciled(0);
	replacement.reconciled(0);
	const draftGrant = { markPending: true, hostId: "host", projectId: "demo", laneId: "lane", maxDrafts: 1, expiresAt: "2030-01-01T00:00:00Z",
		lead: { agent: "codex", agentConfig: { model: "demo", permissions: "default" } } };
	const profile = { draftGrant, target: "standalone" as const, approvalMode: "default", useMemories: false, memoryScope: "", accountId: "a", harness: "codex", model: "demo", effort: "high",
		timezone: "UTC", rrule: "FREQ=DAILY" };
	const preview = client.read("previewAutomation", { body: { ...profile, count: 3 } });
	f.deliver({ generation: b.generation, status: 200, body: { timezone: "Other" } });
	f.reply({ timezone: "UTC" });
	expect((await preview).body.timezone).toBe("UTC");
	const guard = client.guard("", []);
	const create = client.write("createAutomation", { body: { ...profile, kind: "worker", enabled: false,
		displayName: "Digest", prompt: "Read", requestId: "once" } }, guard);
	expect(f.sent.at(-1)).toMatchObject({ ...a, op: "createAutomation", args: { body: { requestId: "once", draftGrant } } });
	client.close();
	await expect(create).rejects.toMatchObject({ name: "AbortError" });
	expect(() => replacement.write("updateAutomation", { automationId: "a",
		body: { expectedRevision: 1, enabled: true, requestId: "resume" } }, guard)).toThrow(HostError);
	expect(next.ops()).toEqual([]);
	guard.dispose();
	replacement.close();
});

it("binds manual actions, stop and host history to the active pairing and never replays a lost acknowledgement", async () => {
	const f = fixture();
	const client = new PairedClient(f.port, a, vi.fn());
	client.reconciled(0);
	const guard = client.guard("", []);
	const args = { automationId: "morning", body: { requestId: "once", expectedRevision: 2 } };
	const once = { ...args, body: { ...args.body, markPendingOverride: false } };
	const sent = client.write("runAutomationNow", once, guard);
	expect(f.sent.at(-1)).toMatchObject({ ...a, op: "runAutomationNow", args: once });
	f.deliver({ ...b, status: 200, body: { run: { id: "wrong" } } });
	f.deliver({ failure: "INCOMPATIBLE" });
	await expect(sent).rejects.toMatchObject({ unsupported: false });
	const feed = client.read("listHostAutomationRuns", { limit: 25, cursor: "" });
	f.deliver({ generation: b.generation, status: 200, body: { runs: [{ id: "stale" }] } });
	f.reply({ runs: [] });
	expect((await feed).body.runs).toEqual([]);
	client.loseContinuity();
	expect(() => client.write("stopAutomationRun", { ...args, runId: "one", body: { ...args.body, expectedAttempt: 0 } }, guard)).toThrow();
	expect(f.ops()).toEqual(["runAutomationNow", "listHostAutomationRuns"]);
	guard.dispose();
	client.close();
});

it("isolates task source, sample and checks reads across reconnect without dispatching a run", async () => {
	const f = fixture();
	const client = new PairedClient(f.port, a, vi.fn());
	client.reconciled(0);
	const guard = client.guard("", []);
	const catalog = client.read("listAutomationSources", {});
	f.deliver({ ...b, status: 200, body: { sources: ["other"] } });
	f.reply({ sources: [] });
	expect((await catalog).body.sources).toEqual([]);
	const trigger = { kind: "event", source: "ao.task.completed", scope: "same",
		permission: "automation.task-completions.read", match: "all" } as const;
	const body = { trigger, automationId: "digest", samples: [{ id: "a:1", fields: {}, occurredAt: "2026-12-16T22:30:00Z" }] };
	const preview = client.read("previewAutomationEvents", { body });
	expect(f.sent.at(-1)).toMatchObject({ ...a, args: { body } });
	f.deliver({ generation: b.generation, status: 200, body: { decisions: [{ matched: true }] } });
	f.reply({ decisions: [{ matched: false, reason: "required" }] });
	expect((await preview).body.decisions[0].matched).toBe(false);
	const args = { automationId: "digest", cursor: "Mg", limit: 25 };
	const pending = client.read("listAutomationChecks", args);
	expect(f.sent.at(-1)).toMatchObject({ ...a, args });
	expect(f.ops()).toEqual(["listAutomationSources", "previewAutomationEvents", "listAutomationChecks"]);
	client.close();
	await expect(pending).rejects.toMatchObject({ name: "AbortError" });
	const next = new PairedClient(f.port, { ...a, generation: b.generation }, vi.fn());
	next.reconciled(0);
	const head = next.read("listAutomationChecks", { ...args, cursor: "" });
	f.deliver({ ...a, status: 200, body: { checks: [{ revision: 1 }] } });
	f.reply({ checks: [] });
	expect((await head).body.checks).toEqual([]);
	expect(() => next.write("updateAutomation", { automationId: "digest", body: { trigger, expectedRevision: 1,
		requestId: "once", harness: "codex", accountId: "", model: "", effort: "", useMemories: false, memoryScope: "",
		approvalMode: "default", prompt: "Read", displayName: "Follow up" } }, guard)).toThrow(HostError);
	expect(f.ops()).not.toContain("updateAutomation");
	guard.dispose();
	next.close();
});

it("guards the task source, workspace and draft destination up to dispatch", () => {
	const f = fixture();
	const client = new PairedClient(f.port, a, vi.fn());
	client.reconciled(0);
	for (const projectId of ["source", "workspace", "destination"]) {
		const guard = triggerGuard(client, "workspace", { kind: "event", source: "ao.task.completed", scope: "source",
			permission: "automation.task-completions.read", match: "all" }, "destination");
		client.invalidate({ type: "session_updated", projectId, sessionId: "task", seq: "1" });
		expect(guard.current()).toBe(true);
		client.invalidate({ type: "project_updated", projectId, sessionId: "", seq: "2" });
		expect(guard.current()).toBe(false);
		guard.dispose();
	}
	client.close();
});

it("isolates GitHub discovery, access tests and gap acknowledgement by pairing generation", async () => {
	const f = fixture();
	const client = new PairedClient(f.port, a, vi.fn());
	client.reconciled(0);
	const scope = "a".repeat(64);
	const health = { gaps: 2, more: false };
	const choice = client.read("discoverAutomationWorkflows", { body: { scope, page: 2, kind: "workflows" } });
	f.deliver({ generation: b.generation, status: 200, body: { repositoryId: "wrong" } });
	f.reply({ repositoryId: "42", health });
	expect((await choice).body.repositoryId).toBe("42");
	const source = { source: "github.workflow.completed", scope: scope + ".10" } as const;
	const probe = client.read("testAutomationSource", { body: source });
	f.reply(health);
	expect((await probe).body).toEqual(health);
	const guard = client.guard("", []);
	const body = { ...source, expectedGaps: 2 };
	const resync = client.write("resyncAutomationSource", { body }, guard);
	expect(f.sent.at(-1)).toMatchObject({ ...a, args: { body } });
	client.close();
	await expect(resync).rejects.toThrow();
	const next = new PairedClient(f.port, { ...a, generation: b.generation }, vi.fn());
	next.reconciled(0);
	expect(() => next.write("resyncAutomationSource", { body }, guard)).toThrow(HostError);
	expect(f.ops().filter(op => op === "resyncAutomationSource")).toHaveLength(1);
	guard.dispose();
	next.close();
});

it("guards the draft destination without requiring the merge repository to be a project", () => {
	const client = new PairedClient(fixture().port, a, vi.fn());
	client.reconciled(0, projects("Destination").projects);
	const guard = triggerGuard(client, "", { kind: "event", source: "ao.pr.merged", scope: "github.com/acme/widgets",
		permission: "automation.pr-merges.read", match: "all" }, "same");
	expect(guard.current()).toBe(true);
	client.invalidate({ type: "project_updated", projectId: "same", sessionId: "", seq: "1" });
	expect(guard.current()).toBe(false);
	guard.dispose();
	client.close();
});

it("isolates Linear discovery and confirmed resync by pairing generation", async () => {
	const f = fixture();
	const client = new PairedClient(f.port, a, vi.fn());
	client.reconciled(0);
	const scope = "e".repeat(64);
	const body = { scope, kind: "labels", after: "page2" } as const;
	const read = client.read("discoverAutomationLinear", { body });
	expect(f.sent.at(-1)).toMatchObject({ ...a, args: { body } });
	f.deliver({ generation: b.generation, status: 200, body: { workspaceName: "other" } });
	f.reply({ workspaceName: "Engineering" });
	expect((await read).body.workspaceName).toBe("Engineering");
	const guard = client.guard("", []);
	const resync = { source: "linear.issue.label.added", scope: scope + ".11111111-1111-4111-8111-111111111111", expectedGaps: 1 } as const;
	const write = client.write("resyncAutomationSource", { body: resync }, guard);
	expect(f.sent.at(-1)).toMatchObject({ ...a, args: { body: resync } });
	client.close();
	await expect(write).rejects.toThrow();
	guard.dispose();
});
