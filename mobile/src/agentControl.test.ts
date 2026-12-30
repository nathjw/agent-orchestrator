import { expect, it, vi } from "vitest";
import { dispatchAgent, eligible, inspectAgent, outcomes, permits, selection, type Target } from "./agentControl";
import type { PairedClient, Session, WriteGuard } from "./client";

function fixture() {
	const lead = { id: "lead", projectId: "lake", kind: "worker", taskType: "implementation", mode: "chat", harness: "codex",
		activity: { state: "idle" }, statusReadiness: "ready", interactionState: "available", status: "idle", taskLifecycle: "open",
		createdAt: "created", updatedAt: "updated", prs: [], agentRevision: "a".repeat(64) } as unknown as Session;
	const child = { ...lead, kind: "task_agent", id: "child", displayName: "Reader", taskParentId: lead.id };
	const target: Target = { lead, row: child, project: "lake" };
	const task = { taskId: "lead", revision: 1, epoch: 1, lifecycle: "open", operation: undefined as unknown };
	const budget = { taskId: "lead", revision: 1, reached: false, stopPending: false };
	const conversation = { mode: "chat", conversationId: "chat", controller: "ready", turns: [], messages: [], activities: [] };
	const list = { sessions: [lead] };
	const items: object[] = [];
	const write = vi.fn();
	const client = { write, read: async (op: string, args: { sessionId: string }) => ({ body: {
		getProjectWorkQueue: { queue: { projectId: "lake", revision: 1, running: true }, lanes: [], items },
		getSession: { session: lead }, getTaskWorkflow: { task }, listTaskAgents: { agents: [child] },
		getSessionConversation: { ...conversation, sessionId: args.sessionId }, getTaskCostLimit: budget,
		listProjects: { projects: [{ id: "lake", name: "Lake" }] }, listSessions: list,
	}[op] }) } as unknown as PairedClient;
	const signal = new AbortController().signal;
	const inspect = () => inspectAgent(client, signal, target);
	return { client, signal, lead, child, target, budget, task, write, inspect, conversation, list, items };
}

it.each([
	{ taskAgentLocked: true }, { taskAgentArchived: true }, { taskAgentStopPending: true }, { taskCostLimitReached: true },
	{ taskOperationId: "operation" }, { isTerminated: true }, { status: "no_signal" }, { statusReadiness: "checking" },
	{ taskLifecycle: "completed" }, { taskLifecycle: "on_hold" }, { interactionState: "queue_hold" },
	{ interactionState: "transition" }, { interactionState: "workflow" }, { interactionState: "checkpoint" },
	{ agentRevision: undefined }, { interactionState: undefined }, { harness: "unknown" }, { provisionState: "failed" },
])("blocks incomplete or fenced runtime facts %j", patch => {
	const { child } = fixture();
	expect(eligible(Object.assign(child, patch))).toBe(false);
});

it("validates the team and budget separately from the chosen member", async () => {
	const f = fixture();
	const review = (await f.inspect())!;
	expect(selection(review, true)).toEqual({ scope: "task", sessionId: "lead" });
	expect(selection(review, false)).toEqual({ scope: "agent", sessionId: "child" });
	expect(permits(review, "reset")).toBe(false);
	expect(permits(review, "resume")).toBe(false);
	expect(outcomes(review, true, [{ sessionId: "lead", state: "failed", reviewerFailed: true }])).toEqual([
		{ name: "Codex", state: "unknown" }, { name: "Codex · reviewer", state: "failed" }, { name: "Reader", state: "unknown" },
	]);
	for (const agentState of ["failed", "stopped", "already_stopped"] as const) {
		expect(outcomes(review, true, [{ sessionId: "lead", state: "failed", reviewerFailed: true, agentState,
			errorCode: "STOP_FAILED" }, { sessionId: "child", state: "stopped" }])).toEqual([
			{ name: "Codex", state: agentState }, { name: "Codex · reviewer", state: "failed" }, { name: "Reader", state: "stopped" },
		]);
	}
	const stopped = { sessionId: "child", state: "stopped" } as const;
	for (const rows of [[], [stopped, stopped], [{ ...stopped, sessionId: "lead" }], [{ ...stopped, error: "reviewer" }]])
		expect(outcomes(review, false, rows)[0].state).not.toBe("stopped");
	expect(outcomes(review, false, [{ ...stopped, state: "already_stopped" }])[0].state).toBe("already_stopped");
	f.budget.stopPending = true;
	expect(await f.inspect()).toBeUndefined();
	f.budget.stopPending = false;
	f.task.operation = { phase: "stopping" };
	expect(await f.inspect()).toBeUndefined();
	f.task.operation = undefined;
	f.lead.queueOwned = true;
	expect(await f.inspect()).toBeUndefined();
	f.lead.queueOwned = false;
	f.conversation.controller = "recovering";
	expect(await f.inspect()).toBeUndefined();
	f.conversation.controller = "ready";
	f.child.taskParentId = "other";
	expect(await f.inspect()).toBeUndefined();
});

it.each(["epoch", "createdAt", "generation", "project", "provider", "signal", "conversation", "hold"])(
	"refuses a changed %s between stop and resume", async change => {
		const f = fixture();
		const review = (await f.inspect())!;
		f.child.activity = { ...f.child.activity, state: "exited" };
		f.conversation.controller = "stopped";
		f.task.revision++;
		switch (change) {
			case "epoch": f.task.epoch++; break;
			case "createdAt": f.child.createdAt = "new"; break;
			case "generation": f.child.agentRevision = "b".repeat(64); break;
			case "project": f.child.projectId = "other"; break;
			case "provider": f.child.harness = "claude-code"; break;
			case "signal": f.child.status = "no_signal"; break;
			case "conversation": f.conversation.conversationId = "next"; break;
			case "hold": f.task.lifecycle = f.lead.taskLifecycle = "on_hold"; break;
		}
		const result = await dispatchAgent(f.client, f.signal, {} as WriteGuard, vi.fn(), f.target, review, "resume", true);
		expect(result.changed).toBe(true);
		expect(f.write).not.toHaveBeenCalled();
	});

it("requires the sole current orchestrator, same project and verified new session", async () => {
	const f = fixture();
	f.lead.kind = "orchestrator";
	f.target.row = f.lead;
	f.target.projectLabel = "Lake";
	const review = (await f.inspect())!;
	expect(permits(review, "reset")).toBe(true);
	expect(selection(review, true)).toEqual({ scope: "project", projectId: "lake" });
	for (const orchestrator of [{ id: "lead", projectId: "lake" }, { id: "new", projectId: "other" }, { id: "new", projectId: "lake" }]) {
		f.write.mockResolvedValueOnce({ body: { orchestrator } });
		await expect(dispatchAgent(f.client, f.signal, {} as WriteGuard, vi.fn(), f.target, review, "reset")).rejects.toThrow();
	}
	f.list.sessions.push({ ...f.lead, id: "new" });
	await expect(f.inspect()).rejects.toThrow();
});

it("offers only resume for an exited lead owned by a verified successful item", async () => {
	const f = fixture();
	f.target.row = f.lead;
	Object.assign(f.lead, { createdAt: "2026-10-01", queueOwned: true, activity: { state: "exited" }, status: "exited" });
	f.conversation.controller = "stopped";
	const owner = { id: "item", revision: 2, projectId: "lake", leadSessionId: "lead", createdAt: "2026-09-30",
		state: "completed", phase: "completed", outcome: "completed" };
	expect(await f.inspect()).toBeUndefined();
	f.items.push(owner);
	const reviewed = (await f.inspect())!;
	expect(permits(reviewed, "resume")).toBe(true);
	for (const action of ["restart", "stop", "all", "reset"] as const) expect(permits(reviewed, action)).toBe(false);
	for (const patch of [{ outcome: "cancelled" }, { cancelRequested: true }, { followupFailed: true },
		{ phase: "paused" }, { canCancelFollowup: true }, { createdAt: "2026-10-02" }, { draft: true }]) {
		f.items[0] = { ...owner, ...patch };
		expect(await f.inspect()).toBeUndefined();
	}
	f.items[0] = { ...owner, revision: 3 };
	const result = await dispatchAgent(f.client, f.signal, {} as WriteGuard, vi.fn(), f.target, reviewed, "resume");
	expect(result.changed).toBe(true);
	expect(f.write).not.toHaveBeenCalled();
});
