import { expect, it } from "vitest";
import type { PairedClient, Session } from "./client";
import { inspectFinish, lifecycleLead, type Step } from "./finishReview";
import { confirmed } from "./lifecycle";
import { available } from "./taskState";

const lead = { id: "lead", projectId: "lab", kind: "worker", createdAt: "2026-01-01", updatedAt: "2026-01-02",
	prs: [], mode: "chat", statusReadiness: "ready", activity: { state: "idle" }, status: "idle",
	taskLifecycle: "open", taskType: "implementation", interactionState: "available" } as unknown as Session;
const child = { ...lead, id: "field", taskParentId: lead.id, kind: "task_agent" };
const owner = { projectId: "lab", id: "origin", leadSessionId: "lead", laneId: "lane", revision: 2,
	createdAt: lead.createdAt, state: "in_progress" };

function inspect(action: Step, patch: {
	general?: boolean; reads?: string[];
	member?: object; lead?: object; task?: object; budget?: object; chat?: object; run?: object; items?: object[];
} = {}) {
	const lifecycle = action === "restore" ? "archived" : action === "archive" || action === "reopen" ? "completed" : "open";
	const expected = patch.general ? { ...lead, projectId: undefined } : lead;
	const session = { ...expected, isTerminated: lifecycle === "archived", taskLifecycle: lifecycle, ...patch.lead };
	const bodies = {
		getSession: { session },
		listTaskAgents: { agents: [{ ...child, projectId: expected.projectId, ...patch.member }] },
		getTaskCostLimit: { taskId: "lead", revision: 2, reached: false, stopPending: false, ...patch.budget },
		getTaskWorkflow: { task: { taskId: "lead", lifecycle, epoch: 3, revision: 8, ...patch.task } },
		getProjectWorkQueue: { queue: { projectId: "lab", running: true, revision: 1 }, items: patch.items ?? [],
			lanes: [{ projectId: "lab", id: "lane", maxConcurrency: 1, name: "Main", paused: false }] },
		getWorkflowRun: { run: "run", revision: 1, currentEpoch: true, epoch: 3, lifecycle, steps: [], ...patch.run },
	};
	const api = { async read(op: keyof typeof bodies | "getSessionConversation", { sessionId }: { sessionId: string }) {
		patch.reads?.push(op);
		return { body: op === "getSessionConversation" ? { sessionId, controller: "ready", mode: "chat", conversationId: sessionId,
			messages: [], activities: [], turns: [], ...patch.chat } : bodies[op] };
	} } as unknown as PairedClient;
	return inspectFinish(api, new AbortController().signal, expected, action, patch.general ? "" : "lab");
}

it.each(["archive", "complete", "stop"] as const)("requires a verified root, team, operation and owner for %s", async action => {
	expect((await inspect(action)).key).toBeTruthy();
	for (const lead of [{ projectId: "other" }, { id: "other" }, { kind: "orchestrator" }, { taskParentId: "other" },
		{ createdAt: "later" }, { taskLifecycle: "archived" }]) await expect(inspect(action, { lead })).rejects.toThrow();
	for (const patch of [{ lead: { isTerminated: true } }, { lead: { taskAgentLocked: true } }, { lead: { interactionState: "checkpoint" } },
		{ member: { taskAgentStopPending: true } }, { member: { projectId: "other" } }, { member: { statusReadiness: "checking" } },
		{ task: { operation: { phase: "recovery_required" } } }, { budget: { groupResumeRequired: true } },
		{ lead: { queueOwned: true } }, { items: [owner] }, { items: [owner, owner] }])
		expect((await inspect(action, patch)).block).toBeTruthy();
});

it("keeps a live follow-up under queue control even after the item completes", async () => {
	const item = { ...owner, state: "completed", outcome: "completed" };
	const lead = { queueOwned: true, status: "working", activity: { state: "active" } };
	expect((await inspect("stop", { lead, items: [item] })).key).toBeTruthy();
	for (const action of ["stop", "complete", "archive"] as const) {
		const result = await inspect(action, { lead, items: [{ ...item, canCancelFollowup: true }] });
		expect(result.block).toMatch(/queue item/);
		expect(result.key).toBeUndefined();
	}
});

it("reserves acceptance for settled work and directs Planning to evidence", async () => {
	for (const patch of [{ lead: { activity: { state: "unknown" } } }, { member: { status: "working" } },
		{ member: { activity: { state: "waiting_input" } } }, { chat: { turns: [{ id: "one", state: "queued" }] } },
		{ chat: { activities: [{ id: "request", kind: "activity", activityKind: "approval", status: "pending" }] } },
		{ task: { workflowRun: "run" }, run: { steps: [{ status: "gate" }] } }, { lead: { taskType: "planning" } }]) {
		expect((await inspect("complete", patch)).block).toBeTruthy();
		expect((await inspect("stop", patch)).key).toBeTruthy();
	}
});

it("ignores passive timestamp changes and binds all material facts", async () => {
	const { key } = await inspect("complete");
	expect((await inspect("complete", { member: { updatedAt: "later" } })).key).toEqual(key);
	for (const patch of [{ lead: { displayName: "New title" } }, { task: { revision: 9 } }, { task: { epoch: 4 } },
		{ member: { createdAt: "new" } }, { member: { terminalGeneration: "new" } }, { chat: { conversationId: "new" } },
		{ items: [{ ...owner, state: "completed" }] }, { budget: { revision: 3 } }])
		expect((await inspect("complete", patch)).key).not.toEqual(key);
});

it("requires General Chat scope, a worker root and a standalone implementation chat", async () => {
	const chat = { ...lead, projectId: undefined };
	expect(lifecycleLead(chat, "")).toBe(true);
	expect(lifecycleLead(chat, "lab")).toBe(false);
	for (const patch of [{ kind: "reviewer" }, { kind: "task_agent" }, { kind: "orchestrator" }, { taskParentId: "parent" },
		{ taskGroupId: "g" }, { mode: "tui" }, { taskType: undefined }, { projectId: "__standalone__" },
		{ projectId: "lab" }, { queueOwned: true }])
		expect(lifecycleLead({ ...chat, ...patch } as Session, "")).toBe(false);
	for (const action of ["complete", "stop", "archive", "restore", "reopen", "start"] as const) {
		const reads: string[] = [];
		expect((await inspect(action, { general: true, reads })).key).toBeTruthy();
		expect(reads).toEqual(["getSession", "getTaskWorkflow", "getTaskCostLimit", "listTaskAgents",
			"getSessionConversation", "getSessionConversation"]);
		for (const patch of [{ budget: { reached: true } }, { member: { taskAgentLocked: true } },
			{ lead: { interactionState: "checkpoint" } }, { lead: { taskOperationId: "active" } },
			{ chat: { activities: [{ id: "a", kind: "activity", activityKind: "user_input", status: "pending" }] } }])
			expect((await inspect(action, { general: true, ...patch })).block).toBeTruthy();
	}
});

it.each(["reopen", "restore", "start"] as const)("respects queue control and accepted deliveries during %s", async action => {
	const settled = { ...owner, state: "completed", outcome: "completed" };
	for (const taskType of ["planning", "implementation", "pr_review"]) {
		const lead = { taskType, queueOwned: true };
		expect((await inspect(action, { lead, items: [settled], task: { completionReason: "accepted" } })).key).toBeTruthy();
		for (const patch of [{ items: [] }, { items: [owner] }, { items: [{ ...settled, outcome: "cancelled" }] },
			{ items: [{ ...settled, cancelRequested: true }] }, { items: [{ ...settled, canCancelFollowup: true }] },
			{ lead: { interactionState: "queue_hold" } }, { budget: { stopPending: true } }])
			expect((await inspect(action, { lead, items: [settled], ...patch })).block).toBeTruthy();
	}
});

it("accepts controller updates only within the verified open epoch after start", async () => {
	const { task } = (await inspect("start")).data!;
	const attempt = { action: "start" as const, epoch: task.epoch, revision: task.revision, requestId: "one" };
	for (const revision of [task.revision, task.revision + 2])
		expect(confirmed(attempt, { ...task, revision }, "lead")).toBe(true);
	for (const patch of [{ taskId: "other" }, { lifecycle: "completed" as const }, { revision: task.revision - 1 },
		{ epoch: task.epoch - 1 }, { epoch: task.epoch + 1 }])
		expect(confirmed(attempt, { ...task, ...patch }, "lead")).toBe(false);
});

it("checks the next epoch and lifecycle, and only starts an eligible open lead", async () => {
	const { data, start } = await inspect("start");
	expect(start).toBe(false);
	expect((await inspect("start", { lead: { activity: { state: "exited" } } })).start).toBe(true);
	expect((await inspect("start", { lead: { statusReadiness: "checking" } })).block).toBeTruthy();
	const attempt = { epoch: 2, revision: 7, action: "reopen" as const, requestId: "one" };
	const { task } = data!;
	expect(confirmed(attempt, task, "lead")).toBe(true);
	for (const patch of [{ taskId: "other" }, { lifecycle: "completed" as const }, { revision: 7 }, { epoch: 2 }, { epoch: 4 }])
		expect(confirmed(attempt, { ...task, ...patch }, "lead")).toBe(false);
	for (const lifecycle of ["archived", "completed", "on_hold"] as const)
		expect(available({ ...data!, lead: { ...lead, needsResume: true, taskLifecycle: lifecycle },
			task: { ...task, lifecycle } })).not.toBe("resume");
});
