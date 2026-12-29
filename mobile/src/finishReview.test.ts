import { expect, it } from "vitest";
import type { PairedClient, Session } from "./client";
import { inspectFinish, type Finish } from "./finishReview";

const lead = { id: "lead", projectId: "lab", kind: "worker", createdAt: "2026-01-01", updatedAt: "2026-01-02",
	prs: [], mode: "chat", statusReadiness: "ready", activity: { state: "idle" }, status: "idle",
	taskLifecycle: "open", taskType: "implementation", interactionState: "available" } as unknown as Session;
const child = { ...lead, id: "field", taskParentId: lead.id, kind: "task_agent" };
const owner = { projectId: "lab", id: "origin", leadSessionId: "lead", laneId: "lane", revision: 2,
	createdAt: lead.createdAt, state: "in_progress" };

function inspect(action: Finish, patch: {
	member?: object; lead?: object; task?: object; budget?: object; chat?: object; run?: object; items?: object[];
} = {}) {
	const lifecycle = action === "archive" ? "completed" : "open";
	const session = { ...lead, taskLifecycle: lifecycle, ...patch.lead };
	const bodies = {
		getSession: { session },
		listTaskAgents: { agents: [{ ...child, ...patch.member }] },
		getTaskCostLimit: { taskId: "lead", revision: 2, reached: false, stopPending: false, ...patch.budget },
		getTaskWorkflow: { task: { taskId: "lead", lifecycle, epoch: 3, revision: 8, ...patch.task } },
		getProjectWorkQueue: { queue: { projectId: "lab", running: true, revision: 1 }, items: patch.items ?? [],
			lanes: [{ projectId: "lab", id: "lane", maxConcurrency: 1, name: "Main", paused: false }] },
		getWorkflowRun: { run: "run", revision: 1, currentEpoch: true, epoch: 3, lifecycle, steps: [], ...patch.run },
	};
	const api = { async read(op: keyof typeof bodies | "getSessionConversation", { sessionId }: { sessionId: string }) {
		return { body: op === "getSessionConversation" ? { sessionId, controller: "ready", mode: "chat", conversationId: sessionId,
			messages: [], activities: [], turns: [], ...patch.chat } : bodies[op] };
	} } as unknown as PairedClient;
	return inspectFinish(api, new AbortController().signal, lead, action);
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
