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

function orchestrator() {
	const f = fixture();
	f.lead.kind = "orchestrator";
	f.target.row = f.lead;
	f.target.projectLabel = "Lake";
	return f;
}

it.each(["idle", "active", "waiting_input", "blocked"] as const)("stops only the verified %s orchestrator", async state => {
	const f = orchestrator();
	f.lead.activity.state = state;
	f.lead.status = state === "idle" ? "idle" : state === "active" ? "working" : "needs_input";
	// Only getSession supplies interactionState on the daemon.
	const listed = { ...f.lead };
	delete listed.interactionState;
	f.list.sessions[0] = listed;
	f.conversation.controller = state === "idle" ? "ready" : "busy";
	const review = (await f.inspect())!;
	expect(permits(review, "stop")).toBe(true);
	expect(permits(review, "resume")).toBe(false);
	const guard = {} as WriteGuard, sent = vi.fn();
	f.write.mockResolvedValue({ body: { agents: [{ sessionId: "lead", state: "already_stopped" }] } });
	const result = await dispatchAgent(f.client, f.signal, guard, sent, f.target, review, "stop");
	expect(result.results).toEqual([{ name: "the orchestrator", state: "already_stopped" }]);
	expect(f.write.mock.calls).toEqual([["stopAgents",
		{ scope: "agent", sessionId: "lead", expectedAgentRevision: "a".repeat(64) }, guard, f.signal, sent]]);
});

it("keeps single stop off leads, unverified orchestrators and exited sessions", async () => {
	const worker = fixture();
	worker.target.row = worker.lead;
	expect(permits((await worker.inspect())!, "stop")).toBe(false);
	const f = orchestrator();
	f.lead.mode = "tui";
	expect(permits((await f.inspect())!, "stop")).toBe(true);
	for (const patch of [{ agentRevision: undefined }, { agentRevision: "b".repeat(64) }, { statusReadiness: "checking" },
		{ status: "unknown" }, { interactionState: "transition" }, { activity: { state: "exited" } },
		{ mode: "unknown" }, { activity: { state: "unknown" } }, { needsResume: true }]) {
		f.list.sessions[0] = Object.assign({ ...f.lead }, patch);
		expect(permits((await f.inspect())!, "stop")).toBe(false);
	}
	f.list.sessions[0] = f.lead;
	delete f.lead.interactionState;
	expect(await f.inspect()).toBeUndefined();
	f.lead.interactionState = "available";
	f.lead.mode = "chat";
	f.lead.activity.state = "exited";
	f.lead.status = "exited";
	f.conversation.controller = "stopped";
	const review = (await f.inspect())!;
	expect(permits(review, "stop")).toBe(false);
	expect(permits(review, "resume")).toBe(true);
});

it.each(["revision", "creation", "branch", "reset", "ambiguous", "project", "incomplete"])(
	"does not stop after a change during confirmation (%s)", async change => {
		const f = orchestrator();
		const review = (await f.inspect())!;
		switch (change) {
			case "revision": f.lead.agentRevision = "b".repeat(64); break;
			case "creation": f.lead.createdAt = "later"; break;
			case "branch": Object.assign(f.conversation, { activeBranchId: "other" }); break;
			case "reset": f.list.sessions[0] = { ...f.lead, id: "replacement" }; break;
			case "ambiguous": f.list.sessions.push({ ...f.lead, id: "other" }); break;
			case "project": f.target.projectLabel = "Elsewhere"; break;
			case "incomplete": Object.assign(f.conversation, { liveStateIncomplete: true }); break;
		}
		const run = dispatchAgent(f.client, f.signal, {} as WriteGuard, vi.fn(), f.target, review, "stop");
		if (change === "reset" || change === "ambiguous") await expect(run).rejects.toThrow();
		else expect((await run).changed).toBe(true);
		expect(f.write).not.toHaveBeenCalled();
	});

it("requires exactly one consistent outcome for the selected orchestrator", async () => {
	const review = (await orchestrator().inspect())!;
	const stopped = { sessionId: "lead", state: "stopped" } as const;
	const other = { ...stopped, sessionId: "other" };
	for (const rows of [[], [other], [stopped, other], [stopped, stopped], [{ ...stopped, agentState: "failed" as const }]])
		expect(outcomes(review, false, rows)[0].state).toBe("unknown");
	expect(outcomes(review, false, [{ ...stopped, state: "failed" }])[0].state).toBe("failed");
});

it.each(["stopped", "already_stopped"] as const)("keeps contradictory %s receipts unconfirmed", async state => {
	const review = (await orchestrator().inspect())!;
	for (const failure of [{ errorCode: "STOP_FAILED" }, { error: "Stop failed" }, { reviewerFailed: true }])
		expect(outcomes(review, false, [{ sessionId: "lead", state, ...failure }])[0].state).toBe("unknown");
});

it("requires the sole current orchestrator, same project and verified new session", async () => {
	const f = orchestrator();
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
