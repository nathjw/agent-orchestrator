import { expect, it, vi } from "vitest";
import { projectRun, type Run, type Step } from "../../frontend/src/renderer/lib/workflow-run";
import { consequence } from "../../frontend/src/renderer/lib/workflow-status";
import { withHistory } from "../../frontend/src/renderer/lib/workflow-history";
import type { PairedClient, Session, Workflow } from "./client";
import { gateId, permitted, reviewId, validation, verify } from "./run";

const workflowRef = "field.route@1";
const lead = { id: "lead", projectId: "lab", kind: "worker", createdAt: "2026-01-01", updatedAt: "2026-01-02",
	prs: [] as Session["prs"], statusReadiness: "ready", taskLifecycle: "open", taskType: "planning", workflowRef } as Session;
const task: Workflow = { taskId: lead.id, lifecycle: "open", outputReady: false, revision: 7, epoch: 1,
	updatedAt: "2026-01-01", workflowRef, workflowRun: "run", reviewAutoArchiveOnMerge: false };
const gate: Step = { path: "route", name: "Which route?", kind: "human", status: "gate", control: "decide",
	location: { node: "ask" }, attempt: 1, revision: 2, key: "a".repeat(64), effectKey: "a".repeat(64),
	evidence: "b".repeat(64), choices: ["north", "south"], requireNotes: ["south"], detail: "Two tracks" };
const run: Run = { taskType: "planning", lifecycle: "open", currentEpoch: true, epoch: 1, revision: 2,
	run: "run", snapshot: "published", workflowRef, active: true, sequence: 3, steps: [gate], graphAvailable: true,
	topology: { root: workflowRef, nodes: [{ id: "ask", kind: "human", arm: "main", workflow: workflowRef, choices: gate.choices }] } };

it("only offers the pinned custom choices, with no inferred continuation", () => {
	expect(permitted(lead, task, run, gate)).toBe(true);
	expect(consequence(gate, "north")).toMatch(/depends on the workflow/);
	expect(validation(gate, "north", "")).toBeUndefined();
	expect(validation(gate, "south", " ")).toMatch(/notes/);
	expect(validation(gate, "south", "é".repeat(8192))).toBeUndefined();
	expect(validation(gate, "north", "é".repeat(8193))).toMatch(/Shorten/);
	expect(validation(gate, "approve", "ok")).toBeTruthy();
	for (const patch of [{ control: undefined }, { key: undefined }, { evidence: "" }, { attempt: 0 }, { superseded: true },
		{ status: "missing evidence" }, { status: "blocked" }, { choices: ["approve"] }, { location: { node: "other" } },
		{ candidate: { content: "", version: "a" } }, { decision: { choice: "south", actor: "operator" } }]) {
		const step = { ...gate, ...patch };
		expect(permitted(lead, task, { ...run, steps: [step] }, step)).toBe(false);
	}
	for (const patch of [{ active: false }, { currentEpoch: false }, { hold: "paused" }, { exit: {} }, { epoch: 2 },
		{ topology: undefined }, { graphAvailable: false }, { snapshot: "" }, { workflowRef: "new" }])
		expect(permitted(lead, task, { ...run, ...patch } as Run, gate)).toBe(false);
});

it("distinguishes iteration and both pinned files from task and journal refresh", () => {
	const id = gateId(run, gate);
	for (const patch of [{ revision: 3 }, { target: "new head" }, { path: "other" }, { attempt: 2 }, { key: "c".repeat(64) },
		{ evidence: "f".repeat(64) }, { previous: { content: "x", version: "1" } }, { candidate: { content: "y", version: "2" } }])
		expect(gateId(run, { ...gate, ...patch })).not.toEqual(id);
	expect(gateId({ ...run, revision: 10 }, gate)).toEqual(id);
	expect(gateId({ ...run, snapshot: "different" }, gate)).not.toEqual(id);
});

it("requires a fresh identical task, gate and evidence before returning the exact host payload", async () => {
	const state = { getSession: { session: lead }, getTaskWorkflow: { task },
		getTaskCostLimit: { taskId: lead.id, revision: 0, maxCostUsd: null, reached: false, stopPending: false }, getWorkflowRun: run };
	const reviewed = reviewId(lead, { task, run }, gate);
	const check = (patch: Partial<typeof state>, choice = "north") => {
		const read = vi.fn(async (op: keyof typeof state) => ({ body: { ...state, ...patch }[op] }));
		return verify({ read } as unknown as PairedClient, lead, reviewed, gate, choice, "", "id", new AbortController().signal);
	};
	expect(await check({})).toEqual({ run: "run", revision: 2, key: gate.key, evidence: gate.evidence,
		choice: "north", notes: "", requestId: "id" });
	// A journal update outside this gate does not change the decision.
	expect(await check({ getWorkflowRun: { ...run, revision: 5, sequence: 6 } })).toMatchObject({ key: gate.key, revision: 2 });
	for (const change of [{ target: "another recipient" }, { effectKey: "d".repeat(64) },
		{ evidence: "e".repeat(64) }, { candidate: { version: "new", content: "replacement" } }])
		await expect(check({ getWorkflowRun: { ...run, steps: [{ ...gate, ...change }] } })).rejects.toThrow();
	await expect(check({ getWorkflowRun: { ...run, steps: [{ ...gate, control: undefined, status: "settled",
		decision: { choice: "south", actor: "operator" } }] } })).rejects.toThrow(/Already answered/);
	await expect(check({}, "south")).rejects.toThrow();
	await expect(check({ getTaskWorkflow: { task: { ...task, revision: 8 } } })).rejects.toThrow();
	await expect(check({ getSession: { session: { ...lead, createdAt: "replaced" } } })).rejects.toThrow();
	await expect(check({ getTaskCostLimit: { ...state.getTaskCostLimit, stopPending: true } })).rejects.toThrow();
	for (const patch of [{ detail: "changed" }, { receipt: "accepted" as const }, { receiptId: "other" }, { attempt: 2 }, { revision: 1 }, { status: "settled" }])
		await expect(check({ getWorkflowRun: { ...run, steps: [{ ...gate, ...patch }] } })).rejects.toThrow();
});

it("keeps earlier attempts inspectable without inheriting a historical control", () => {
	const earlier = { ...gate, revision: 1, attempt: 1, status: "settled", effectKey: "old",
		decision: { actor: "daemon-control", choice: "south", notes: "Old" } };
	const page = { ...run, steps: [earlier, gate] };
	const live = { ...run, revision: 6, steps: [], truncated: true, olderBefore: 5 };
	const history = withHistory(live, [{ before: 3, data: page }]);
	expect(history.gapBefore).toBe(5);
	expect(history.run.steps).toEqual([earlier]);
	expect(projectRun(history.run, false, projectRun(live).presentation).actions).toEqual([]);
});

it("reviews the exact guidance without granting permission or discarding notes on refresh", async () => {
	const step: Step = { ...gate, location: { node: "ask", round: 2 }, guidance: { round: 2, limit: 4,
		choices: [{ choice: "south", kind: "decision", nextRound: 3 }, { choice: "north", kind: "unknown" }] } };
	const live = { ...run, steps: [step] };
	expect(permitted(lead, task, live, step)).toBe(true);
	expect(consequence(step, "north")).toMatch(/depends on the workflow/);
	expect(consequence(step, "south")).toBe("Continues to round 3.");
	const revised = { ...step, guidance: { ...step.guidance!, choices: [{ choice: "north", kind: "complete" as const }] } };
	expect(gateId(live, step)).toEqual(gateId(live, revised));
	const reviewed = reviewId(lead, { task, run: live }, step);
	expect(reviewed).not.toEqual(reviewId(lead, { task, run: live }, revised));
	const state = { getSession: { session: lead }, getTaskWorkflow: { task },
		getTaskCostLimit: { taskId: lead.id, revision: 0, maxCostUsd: null, reached: false, stopPending: false }, getWorkflowRun: { ...live, steps: [revised] } };
	const read = vi.fn(async (op: keyof typeof state) => ({ body: state[op] }));
	await expect(verify({ read } as unknown as PairedClient, lead, reviewed, step, "north", "", "id", new AbortController().signal)).rejects.toThrow();
	for (const patch of [{ control: undefined }, { superseded: true }, { inputVersions: [{ input: "candidate", id: "v1", version: 1 }] },
		{ previous: { version: "v3", content: "fresh" }, inputVersions: [{ input: "previous", id: "v2", version: 2 }] }]) {
		const invalid = { ...step, ...patch };
		expect(permitted(lead, task, { ...live, steps: [invalid] }, invalid)).toBe(false);
	}
});
