import { expect, it, vi } from "vitest";
import { type PairedClient, type Session } from "./client";
import { checkDestination, readPage, reviewInstance, reviewerLive, reviewWriteTarget } from "./conversation";
import { supportsTarget, taskRoute } from "./discovery";
import { checkLimits } from "./files";
import { catalogue, reviewsApply } from "./reviewers";
import { restoreRoutes } from "./Shell";

const lead = { id: "task", createdAt: "2026-10-01", kind: "worker", projectId: "lab", prs: [{ url: "pr", number: 1 }],
	mode: "chat", harness: "codex", status: "idle", statusReadiness: "ready", interactionState: "available" } as Session;
const primary = { reviewId: "primary", harness: "codex", mode: "chat" } as const;
const pass = { ...primary, sessionId: lead.id, id: "first", createdAt: "2026-10-02", targetSha: "sha", prUrl: "pr",
	batchId: "first-batch", status: "complete", verdict: "approved" };
const data = (runs: object[], activeReviewers: object[] = []) => ({ reviewerSurface: primary, activeReviewers,
	reviews: [{ prUrl: "pr", prNumber: 1, targetSha: "sha" }], runs }) as Parameters<typeof catalogue>[1];

it("keeps same-harness reviewers distinct and joins panel reports via the batch's primary, PR and head", () => {
	const one = { ...primary, reviewId: "one" }, two = { ...primary, reviewId: "two" };
	const sibling = { ...pass, id: "sibling", prUrl: "second" };
	const support = { ...pass, parentRunId: sibling.id, batchId: "support", ...one, id: "one-pass" };
	const result = catalogue(lead, data([pass, sibling, support, { ...support, ...two, id: "two-pass" },
		{ ...support, id: "orphan", targetSha: "other", reviewId: "other" },
		{ ...pass, id: "foreign", sessionId: "another", reviewId: "foreign" }], [primary, one, two]));
	const panel = result.groups.get("pr")![0].members;
	expect(panel.map(r => [r.name, r.reviewId, r.role])).toEqual([
		["Codex 1", "primary", "Primary"], ["Codex 2", "one", "Supporting"], ["Codex 3", "two", "Supporting"],
	]);
	expect(panel.every(r => !r.readOnly)).toBe(true);
	expect(result.count).toBe(4);
	expect(result.unmatched[0].readOnly).toMatch(/unverified/);
	expect(result.groups.get("second")![0].members).toHaveLength(1);
});

it("supports dedicated reviews without widening discovery to child tasks or unrelated sessions", () => {
	const task = { ...lead, taskType: "pr_review" as const, prs: [] };
	expect(reviewsApply(task)).toBe(true);
	expect(reviewsApply({ ...task, taskParentId: lead.id })).toBe(false);
	expect(reviewsApply({ ...lead, prs: [] })).toBe(false);
	const result = catalogue(task, data([pass, { ...pass, id: "cancel", status: "cancelled", createdAt: "2026-10-03" }]));
	const [cancelled, delivered] = result.groups.get("pr")!;
	expect(cancelled.members[0].unavailable).toBe("Cancelled");
	expect(delivered.members[0].readOnly).toMatch(/Superseded/);
	expect(delivered.members[0].pr).toBe("#1");
	expect(catalogue(task, data([])).unmatched[0].readOnly).toBeTruthy();
	expect(catalogue({ ...task, createdAt: "2026-10-04" }, data([pass])).groups.size).toBe(0);
});

it("restores each pass, its source row and task instance even when the same controller is reused", () => {
	const result = catalogue(lead, data([pass, { ...pass, createdAt: "2026-10-03", id: "next", batchId: "other" }]));
	const [fresh, old] = result.groups.get("pr")!.map(group => group.members[0]);
	expect(result.count).toBe(1);
	expect(old.readOnly).toMatch(/Superseded/);
	expect(reviewInstance(lead, old)).not.toBe(reviewInstance(lead, fresh));
	expect(reviewInstance(lead, old)).not.toBe(reviewInstance({ ...lead, createdAt: "new" }, old));
	const stack = [taskRoute(lead), taskRoute(lead, { tab: "Team" }), taskRoute(lead, { reviewer: old.pin }),
		taskRoute(lead, { reviewer: fresh.pin })].map(detail => ({ page: "Tasks" as const, detail, sourceAnchor: detail.reviewer }));
	expect(restoreRoutes(stack)).toEqual(stack);
	const pinned = stack[2].detail;
	expect(supportsTarget(pinned, lead)).toBe(true);
	expect(supportsTarget({ ...pinned, messageId: "lead" }, lead)).toBe(false);
	expect(supportsTarget({ ...pinned, reviewer: "" }, lead)).toBe(false);
	expect(supportsTarget(pinned, { ...lead, taskParentId: "another" })).toBe(false);
});

it("rejects a changed owner or worker, a superseding pass on another PR, and an unbound review address", async () => {
	const member = catalogue(lead, data([pass])).groups.get("pr")![0].members[0];
	const signal = new AbortController().signal;
	const scope = { project: "lab", kind: "review" as const, owner: member.reviewId, instance: reviewInstance(lead, member),
		version: "1", draft: "reply", reviewer: member };
	const body = { ...primary, sessionId: lead.id, conversationId: "chat", controller: "ready", messages: [], activities: [], turns: [] };
	const read = vi.fn().mockResolvedValueOnce({ body });
	const api = { read } as unknown as PairedClient;
	const chat = await readPage(api, lead.id, signal, 24, member);
	expect(read).toHaveBeenCalledWith("getReviewerConversation", { reviewId: "primary", limit: 12, beforeSequence: 24 }, signal);
	for (const replaced of [{ sessionId: "other" }, { reviewId: "other" }, { harness: "other" }]) {
		read.mockResolvedValueOnce({ body: { ...body, ...replaced } });
		await expect(readPage(api, lead.id, signal, undefined, member)).rejects.toMatchObject({ status: 409 });
	}
	await expect(checkDestination(api, { ...scope, reviewer: undefined }, signal, chat, lead)).rejects.toThrow();
	read.mockResolvedValueOnce({ body: { session: lead } }).mockResolvedValueOnce({ body: data([pass,
		{ ...pass, prUrl: "another", batchId: "next", id: "next", createdAt: "2026-10-03" }]) });
	await expect(checkDestination(api, scope, signal, chat, lead)).rejects.toThrow();
	expect(read.mock.calls.map(c => c[0])).not.toContain("getSessionConversation");
});

it("keeps reviewer attachments within the inline image contract", () => {
	const file = { name: "tile.png", id: "opaque", mimeType: "image/png", bytes: 10 * 1048576 };
	expect(() => checkLimits([file], true)).not.toThrow();
	expect(() => checkLimits([{ ...file, mimeType: "text/plain" }], true)).toThrow("IMAGES");
	expect(() => checkLimits([file, file, file], true)).toThrow("IMAGES");
});

it("keeps a live two-PR primary writable and preserves the later draft alongside synthesis", () => {
	const sibling = { ...pass, prUrl: "second", id: "second", targetSha: "sha2" };
	const draft = { ...pass, parentRunId: pass.id, id: "first-draft", batchId: "draft",
		createdAt: "2026-10-02T00:00:00.001Z", verdict: "changes_requested", body: "Missing test" };
	const second = { ...draft, prUrl: sibling.prUrl, targetSha: sibling.targetSha, id: "second-draft" };
	const result = catalogue(lead, data([second, draft, sibling, pass]));
	for (const run of [pass, sibling]) {
		const { members } = result.groups.get(run.prUrl)![0];
		expect(members).toHaveLength(1);
		expect(members[0].readOnly).toBeUndefined();
		expect(members[0].run).toEqual(run);
		expect(members[0].reports).toEqual([run === pass ? draft : second]);
	}
});

it("retains workflow evidence without routing reservations to the native reviewer on that row", () => {
	const reservation = { ...pass, id: "workflow-42", batchId: "workflow", createdAt: "2026-10-03", body: "Workflow findings" };
	const result = catalogue(lead, data([reservation, pass]));
	const [workflow, history] = result.groups.get("pr")!;
	expect(workflow.members[0].run?.body).toBe("Workflow findings");
	expect(workflow.members[0].unavailable).toMatch(/Workflow/);
	expect(history.members[0].unavailable).toBeUndefined();
	expect(history.members[0].readOnly).toBeTruthy();
	expect(catalogue(lead, data([reservation])).count).toBe(0);
});

it("pins guarded writes to the observed branch and rejects a restart on the same run", async () => {
	const member = catalogue(lead, data([pass])).groups.get("pr")![0].members[0];
	const signal = new AbortController().signal;
	const scope = { project: "lab", kind: "review" as const, owner: member.reviewId, instance: reviewInstance(lead, member),
		version: "1", draft: "reply", reviewer: member };
	const body = { ...primary, sessionId: lead.id, conversationId: "chat", activeBranchId: "chat:root", reviewBranchGuard: true,
		controller: "ready", messages: [], activities: [], turns: [] };
	const read = vi.fn().mockResolvedValueOnce({ body });
	const api = { read } as unknown as PairedClient;
	const chat = await readPage(api, lead.id, signal, undefined, member);
	expect(reviewWriteTarget(member, chat)).toEqual({ reviewId: "primary", expectedRunId: pass.id,
		expectedConversationId: "chat", expectedActiveBranchId: "chat:root" });
	for (const unverified of [{ ...chat, activeBranchId: undefined }, { ...chat, reviewBranchGuard: undefined }]) {
		expect(reviewerLive(unverified)).toBe(false);
		expect(() => reviewWriteTarget(member, unverified)).toThrow();
	}
	read.mockResolvedValueOnce({ body: { session: lead } }).mockResolvedValueOnce({ body: data([pass]) })
		.mockResolvedValueOnce({ body: { ...body, activeBranchId: "replacement" } });
	await expect(checkDestination(api, scope, signal, chat, lead)).rejects.toMatchObject({ reason: "branch" });
});

it("keeps independent running reviewers on the same head writable until their owner is reused", () => {
	const current = { ...pass, status: "running", verdict: "" };
	const parallel = { ...current, id: "second", batchId: "other-batch", reviewId: "another",
		harness: "claude-code", createdAt: "2026-10-03" };
	const replacement = { ...current, id: "third", batchId: "new-batch", createdAt: "2026-10-04" };
	const writable = (runs: object[]) => catalogue(lead, data(runs, [primary, parallel])).groups.get("pr")!
		.filter(round => !round.members[0].readOnly).map(round => round.primary.id);
	expect(writable([current, parallel])).toEqual(["second", "first"]);
	expect(writable([replacement, parallel, current])).toEqual(["third", "second"]);
});
