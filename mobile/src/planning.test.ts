import { planningLead } from "../../packages/product-ui/src/task-automation";
import { switchBlock } from "./SwitchToImplementation";
import { expect, it, vi } from "vitest";
import type { PairedClient, Session, Workflow } from "./client";
import { acceptanceBlock, current, fileTarget, impact, inspectResults, ready, reviewKey, runBlocked, teamKey, verifyFiles,
	type Delivery, type Reference } from "./planning";
import type { Queue } from "./queue";

const lead = { id: "lead", projectId: "lab", kind: "worker", createdAt: "2026-01-01", updatedAt: "2026-01-02",
	prs: [] as Session["prs"], statusReadiness: "ready", taskLifecycle: "open", taskType: "planning", interactionState: "available" } as Session;
const file: Reference = { kind: "artifact", sessionId: "reader", projectId: "lab", artifactId: "saved",
	reference: "report.md", fingerprint: "a".repeat(64), version: 2 };
const result: Delivery = { current: true, id: "delivered", epoch: 1, taskId: lead.id, deliveredAt: "2026-01-01",
	summary: "Regional pack", references: [file] };
const task: Workflow = { taskId: lead.id, lifecycle: "open", outputReady: true, revision: 7, epoch: 1,
	updatedAt: "2026-01-01", planningResults: [result], reviewAutoArchiveOnMerge: false };

it("requires explicit delivery and binds the entire current set to this revision", () => {
	expect(ready(task)).toBe(true);
	for (const patch of [{ current: false }, { presentationOnly: true }, { epoch: 2 }, { taskId: "other" }, { references: [] }])
		expect(ready({ ...task, planningResults: [{ ...result, ...patch }] })).toBe(false);
	expect(ready({ ...task, planningResults: undefined })).toBe(false);
	expect(ready({ ...task, outputReady: false })).toBe(false);
	expect(ready({ ...task, revision: 0 })).toBe(false);
	const second = { ...result, id: "second" };
	const both = { ...task, planningResults: [{ ...result, current: false }, result, second] };
	expect(current(both)).toEqual([result, second]);
	const key = reviewKey(lead, task, undefined, []);
	for (const changed of [both, { ...task, revision: 8 }, { ...task, epoch: 2 },
		{ ...task, planningResults: [{ ...result, references: [{ ...file, version: 3 }] }] }])
		expect(reviewKey(lead, changed, undefined, [])).not.toEqual(key);
});

it("keeps design decisions, holds and non-Planning work outside acceptance", () => {
	expect(acceptanceBlock(lead, task)).toBeUndefined();
	for (const patch of [{ taskType: "implementation" as const }, { taskParentId: "other" },
		{ taskOperationId: "busy" }, { interactionState: "checkpoint" as const }, { taskCostLimitReached: true },
		{ taskAgentStopPending: true }, { queueOwned: true }, { isTerminated: true }])
		expect(acceptanceBlock({ ...lead, ...patch }, task)).toBeTruthy();
	for (const lifecycle of ["on_hold", "completed", "archived"] as const)
		expect(acceptanceBlock(lead, { ...task, lifecycle })).toBeTruthy();
	expect(runBlocked({ currentEpoch: true, steps: [{ control: "decide" }] } as Parameters<typeof runBlocked>[0])).toBe(true);
});

it("requires confirmed submissions and ignores superseded attempts", () => {
	const blocked = (step: object) => runBlocked({ currentEpoch: true, steps: [{ kind: "agent", ...step }] } as Parameters<typeof runBlocked>[0]);
	expect(blocked({ receipt: "accepted", received: true })).toBe(false);
	expect(blocked({ receipt: "failed", superseded: true })).toBe(false);
	for (const step of [{}, { failed: true }, { receipt: "unknown" }, { received: true, status: "missing evidence" }])
		expect(blocked(step)).toBe(true);
});

it("accepts a confirmed retry only for the same execution path", () => {
	const failed = { kind: "agent", path: "$/reader/1", revision: 1, attempt: 1, status: "settled", failed: true };
	const retry = { ...failed, revision: 2, attempt: 2, failed: false, received: true };
	const blocked = (...steps: object[]) => runBlocked({ currentEpoch: true, steps } as Parameters<typeof runBlocked>[0]);
	expect(blocked(failed, retry)).toBe(false);
	expect(blocked(retry, failed)).toBe(false);
	expect(blocked(failed, retry, { ...failed, path: "$/reader/2" })).toBe(true);
	expect(blocked(failed, retry, { ...failed, revision: 3, attempt: 3 })).toBe(true);
});

it("describes queue neighbours and dependent work without including drafts or promising admission", () => {
	const queue = { queue: { running: true }, lanes: [{ id: "lane", name: "Research", paused: true, maxConcurrency: 1 },
		{ id: "other", name: "Review", paused: false }], items: [
		{ id: "origin", leadSessionId: lead.id, state: "in_progress", laneId: "lane" },
		{ id: "draft", state: "pending", draft: true, laneId: "lane" },
		{ id: "cross", state: "pending", laneId: "other", dependencies: [{ id: "origin" }] },
		{ id: "same", state: "pending", laneId: "lane" },
		{ id: "other", state: "pending", laneId: "other" },
	] } as Queue;
	expect(impact(task, queue)).toMatchObject({ paused: true, waiting: [
		{ id: "cross", lane: "Review", reason: undefined }, { id: "same", reason: "Lane paused" },
	] });
	const reviewed = reviewKey(lead, task, queue, []);
	queue.items[4].revision++;
	queue.items[1].revision++;
	expect(reviewKey({ ...lead, updatedAt: "later" }, task, queue, [])).toBe(reviewed);
	queue.lanes[0].maxConcurrency = 2;
	expect(reviewKey(lead, task, queue, [])).not.toBe(reviewed);
	queue.lanes[0].maxConcurrency = 1;
	queue.lanes[1].paused = true;
	expect(reviewKey(lead, task, queue, [])).not.toBe(reviewed);
	queue.queue.running = false;
	expect(acceptanceBlock(lead, task, queue)).toMatch(/stopped/);
});

it("never substitutes a live path, different fingerprint, archived owner or truncated bytes", async () => {
	for (const patch of [{ version: 0 }, { fingerprint: undefined }, { artifactId: undefined }, { sessionId: undefined }])
		expect(fileTarget({ ...file, ...patch }, "host")).toBeUndefined();
	const reader = { ...lead, taskParentId: lead.id, id: "reader", taskAgentArchived: true,
		artifactFiles: [{ id: "saved", path: "renamed.md", size: 42 }] };
	const read = vi.fn(async (op: string) => ({ body: op === "getSession" ? { session: reader } :
		op === "listSessionArtifactVersions" ? { path: "renamed.md", versions: [{ version: 2, size: 42, fileFingerprint: file.fingerprint }] } :
			{ kind: "text", truncated: true } }));
	const api = { read, scope: { handle: "phone" } } as unknown as PairedClient;
	const signal = new AbortController().signal;
	const check = async (ref: Reference) => (await inspectResults(api, lead,
		[{ ...result, references: [ref] }], undefined, signal))[0];
	const reviewed = await check(file);
	expect(reviewed.file).toMatchObject({ handle: "phone", version: 2, artifactId: "saved", pinned: true });
	expect(await verifyFiles(api, [reviewed], signal)).toMatch(/partial/);
	expect(read).toHaveBeenCalledWith("previewVersion", { sessionId: "reader", path: "renamed.md",
		version: 2, size: 42, fingerprint: file.fingerprint, page: 1 }, expect.objectContaining({ aborted: true }));
	expect(signal.aborted).toBe(false);
	expect((await check({ ...file, fingerprint: "b".repeat(64) })).error).toBeTruthy();
	reader.taskParentId = "other";
	expect((await check(file)).error).toBeTruthy();
	expect(read.mock.calls.filter(([op]) => op === "previewVersion")).toHaveLength(1);
});

it("resolves the exact completed assistant turn and rejects another conversation or rollback", async () => {
	const ref: Reference = { kind: "response", reference: "m", sessionId: "lead", projectId: "lab",
		conversationId: "original", turnId: "turn" };
	const chat = { sessionId: "lead", conversationId: "original", mode: "chat", activities: [],
		turns: [{ id: "turn", state: "completed", rolledBack: false }],
		messages: [{ kind: "message", id: "m", turnId: "turn", role: "assistant", revision: 2, text: "Research" }] };
	const api = { read: async (op: string) => ({ body: op === "getSession" ? { session: lead } : chat }) } as unknown as PairedClient;
	const check = async () => (await inspectResults(api, lead, [{ ...result, references: [ref] }],
		undefined, new AbortController().signal))[0];
	expect((await check()).response).toBe("Research");
	chat.turns[0].rolledBack = true;
	expect((await check()).error).toBeTruthy();
	chat.turns[0].rolledBack = false;
	chat.conversationId = "new";
	expect((await check()).error).toBeTruthy();
});

it("pins large image evidence and releases its verified snapshot before acceptance", async () => {
	const ref = { ...file, reference: "display.png" };
	const owner = { ...lead, taskParentId: lead.id, id: "reader",
		artifactFiles: [{ id: ref.artifactId, path: ref.reference, registered: true, size: 100 }] };
	const read = vi.fn(async (op: string) => ({ body: op === "getSession" ? { session: owner } :
		op === "listSessionArtifactVersions" ? { path: ref.reference, versions: [
			{ version: 3, size: 100, fileFingerprint: "c".repeat(64) }, { version: 2, size: 52428799, fileFingerprint: ref.fingerprint }] } :
			{ kind: "image" } }));
	const api = { read, scope: { handle: "phone" } } as unknown as PairedClient;
	const signal = new AbortController().signal;
	const checks = await inspectResults(api, lead, [{ ...result, references: [ref] }], undefined, signal);
	expect(await verifyFiles(api, checks, signal)).toBeUndefined();
	expect(read).toHaveBeenLastCalledWith("previewVersion", { sessionId: "reader", path: ref.reference,
		version: 2, size: 52428799, fingerprint: ref.fingerprint, page: 1 }, expect.objectContaining({ aborted: true }));
});

it("verifies delivered HTML for acceptance without opening the viewer or reading text", async () => {
	const ref = { ...file, reference: "charts/bridge.HTM" };
	const owner = { ...lead, taskParentId: lead.id, id: "reader",
		artifactFiles: [{ id: ref.artifactId, path: ref.reference, registered: true, size: 100 }] };
	const read = vi.fn(async (op: string) => ({ body: op === "getSession" ? { session: owner } :
		op === "listSessionArtifactVersions" ? { path: ref.reference, versions: [
			{ version: 3, size: 100, fileFingerprint: "c".repeat(64) }, { version: 2, size: 52428799, fileFingerprint: ref.fingerprint }] } :
			{ verified: true } }));
	const api = { read, scope: { handle: "phone" } } as unknown as PairedClient;
	const signal = new AbortController().signal;
	const checks = await inspectResults(api, lead, [{ ...result, references: [ref] }], undefined, signal);
	expect(read.mock.calls.map(([op]) => op)).toEqual(["getSession", "listSessionArtifactVersions"]);
	expect(await verifyFiles(api, checks, signal)).toBeUndefined();
	expect(read).toHaveBeenLastCalledWith("openHtmlArtifact", { projectId: "lab", sessionId: "reader",
		createdAt: owner.createdAt, artifactId: ref.artifactId, path: ref.reference, version: 2, size: 52428799,
		fingerprint: ref.fingerprint, light: false, saved: true, verifyOnly: true }, signal);
	owner.artifactFiles[0].path = "renamed.txt";
	const [changed] = await inspectResults(api, lead, [{ ...result, references: [ref] }], undefined, signal);
	expect(changed.error).toBeTruthy();
	expect(changed.file).toBeUndefined();
});


it("pins team instances and linked proposal identity while ignoring unrelated activity", async () => {
	const child = { ...lead, id: "child", taskParentId: lead.id };
	const other = { ...child, id: "other" };
	expect(teamKey(lead, [child, other])).toEqual(teamKey(lead, [other, { ...child, updatedAt: "later" }]));
	expect(teamKey(lead, [child])).not.toEqual(teamKey(lead, [{ ...child, createdAt: "later" }]));
	expect(teamKey(lead, [{ ...child, taskAgentLocked: true }])).toBeUndefined();
	const ref: Reference = { kind: "proposal", reference: "row", sessionId: lead.id, projectId: lead.projectId };
	const item = { id: "row", revision: 1, createdAt: "one", raisedByAgent: { sessionId: lead.id } };
	const queue = { items: [item] } as Queue;
	const check = async () => reviewKey(lead, task, queue, await inspectResults({} as PairedClient, lead,
		[{ ...result, references: [ref] }], queue, new AbortController().signal));
	const original = await check();
	item.createdAt = "two";
	expect(await check()).not.toBe(original);
});

it("offers conversion only for an open Planning worker lead, even before delivery", () => {
	expect(planningLead(lead)).toBe(true);
	for (const patch of [{ kind: "orchestrator" }, { taskParentId: "lead" }, { taskType: "implementation" },
		{ taskType: "pr_review" }, { isTerminated: true }, { taskOperationId: "pending" },
		{ taskLifecycle: "on_hold" }, { taskLifecycle: "completed" }, { taskLifecycle: "archived" }])
		expect(planningLead({ ...lead, ...patch })).toBe(false);
	expect(switchBlock(lead, [])).toBeUndefined();
	expect(switchBlock(lead, [], true)).toMatch(/original workflow/);
	for (const patch of [{ taskAgentLocked: true }, { taskAgentStopPending: true }, { hasActiveTaskAgent: true },
		{ taskCostLimitReached: true }, { provisionState: "provisioning" as const },
		...["active", "blocked", "unknown"].map(state => ({ activity: { state, lastActivityAt: "" } }))]) {
		const busy = { ...lead, ...patch };
		expect(switchBlock(busy, [])).toBeTruthy();
		expect(switchBlock(lead, [busy])).toBeTruthy();
	}
});

it("blocks Planning acceptance when the conclusion follows a projected response excerpt", async () => {
	const ref: Reference = { kind: "response", reference: "m", sessionId: "lead", projectId: "lab",
		conversationId: "original", turnId: "turn" };
	const full = "Initial checks passed. ".repeat(1850) + "Conclusion: do not ship.";
	const chat = { sessionId: "lead", conversationId: "original", mode: "chat", mobilePage: true, activities: [],
		turns: [{ id: "turn", state: "completed" }],
		messages: [{ kind: "message", id: "m", turnId: "turn", role: "assistant", revision: 2, text: full.slice(0, 320),
			bodyRef: { token: "a".repeat(64), bytes: full.length, format: "markdown" } }] };
	const api = { read: async (op: string) => ({ body: op === "getSession" ? { session: lead } : chat }) } as unknown as PairedClient;
	const [check] = await inspectResults(api, lead, [{ ...result, references: [ref] }], undefined, new AbortController().signal);
	expect(check.response).toBeUndefined();
	expect(check.error).toMatch(/incomplete.*Desktop/);
	expect(check.owner).toEqual(lead);
});

it("verifies every pinned text window before acceptance and rejects mismatched or missing endings", async () => {
	const prefix = "x".repeat(98304);
	const size = prefix.length + 4;
	const source = { kind: "text", textSource: "snapshot", size };
	const start = { ...source, offset: 0, text: prefix, next: prefix.length, truncated: true };
	const end = { ...source, offset: prefix.length, text: "🌉", next: size, truncated: false };
	const checks = [{ file: { handle: "phone", sessionId: "reader", project: "lab", path: "file.md",
		version: 2, fingerprint: "a".repeat(64), size } }];
	const controller = new AbortController();
	const other = { read: vi.fn(), scope: { handle: "other" } } as unknown as PairedClient;
	expect(await verifyFiles(other, checks, controller.signal)).toMatch(/original host/);
	expect(other.read).not.toHaveBeenCalled();
	for (const patch of [{}, { textSource: "other" }, { offset: 0 }, { next: size - 1 }, { text: "" }, { truncated: true }]) {
		const read = vi.fn().mockResolvedValueOnce({ body: start }).mockResolvedValueOnce({ body: { ...end, ...patch } });
		const api = { read, scope: { handle: "phone" } } as unknown as PairedClient;
		expect(!!await verifyFiles(api, checks, controller.signal)).toBe(!!Object.keys(patch).length);
		expect(read.mock.calls[1][1]).toEqual({ textSource: "snapshot", offset: 98304 });
		expect(read.mock.calls[0][2].aborted).toBe(true);
	}
	const read = vi.fn().mockResolvedValueOnce({ body: start }).mockImplementationOnce(() => {
		controller.abort();
		return { body: end };
	});
	await expect(verifyFiles({ read, scope: { handle: "phone" } } as unknown as PairedClient, checks, controller.signal)).rejects.toThrow();
});

it("pins the entire returned response including its token and refuses source truncation", async () => {
	const ref: Reference = { kind: "response", reference: "m", sessionId: "lead", projectId: "lab",
		conversationId: "original", turnId: "turn" };
	const bodyRef = { token: "a".repeat(64), bytes: 8, format: "markdown", truncated: false, partial: false };
	const chat = { sessionId: "lead", conversationId: "original", mode: "chat", mobilePage: true, activities: [],
		turns: [{ id: "turn", state: "completed" }],
		messages: [{ kind: "message", id: "m", turnId: "turn", role: "assistant", revision: 2, sequence: 1, text: "Read", bodyRef }] };
	const read = vi.fn(async (op: string, { offset }: { offset: number }) => ({ body: op === "getSession" ? { session: lead } :
		op === "getSessionConversation" ? chat : { token: bodyRef.token, offset, next: offset + 4, text: offset ? " end" : "Read" } }));
	const api = { read, scope: { handle: "home" } } as unknown as PairedClient;
	const signal = new AbortController().signal;
	const inspect = () => inspectResults(api, lead, [{ ...result, references: [ref] }], undefined, signal);
	const checks = await inspect();
	expect(checks[0].response).toBeUndefined();
	expect(await verifyFiles(api, checks, signal)).toBeUndefined();
	expect(read.mock.calls.slice(-2).map(call => call[1].offset)).toEqual([0, 4]);
	const key = reviewKey(lead, task, undefined, checks);
	bodyRef.token = "b".repeat(64);
	expect(reviewKey(lead, task, undefined, await inspect())).not.toBe(key);
	bodyRef.truncated = true;
	expect(await verifyFiles(api, await inspect(), signal)).toMatch(/truncated/);
});

it("keeps a registered delivery beyond preview limits downloadable without enabling acceptance", async () => {
	const owner = { ...lead, taskParentId: lead.id, id: "reader",
		artifactFiles: [{ id: file.artifactId, path: file.reference, registered: true, size: 100 }] };
	const read = vi.fn(async (op: string) => ({ body: op === "getSession" ? { session: owner } :
		{ path: file.reference, versions: [{ version: 3, size: 100, fileFingerprint: "3".repeat(64) },
			{ version: 2, size: 60000000, fileFingerprint: file.fingerprint }] } }));
	const api = { read, scope: { handle: "phone" } } as unknown as PairedClient;
	const signal = new AbortController().signal;
	const checks = await inspectResults(api, lead, [{ ...result, references: [file] }], undefined, signal);
	expect(checks[0].file).toMatchObject({ sessionId: owner.id, version: 2, size: 60000000, pinned: true });
	expect(checks[0].owner).toEqual(owner);
	expect(checks[0].error).toMatch(/too large/i);
	expect(await verifyFiles(api, checks, signal)).toMatch(/too large/i);
	expect(await verifyFiles(api, [{ ...checks[0], error: undefined }], signal)).toMatch(/too large/i);
	expect(read.mock.calls.map(([op]) => op)).toEqual(["getSession", "listSessionArtifactVersions"]);
});
