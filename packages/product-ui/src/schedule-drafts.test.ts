import { expect, it } from "vitest";
import { staleGrant, pendingSupported, launchPending, runChoice, queueWait, attributed, currentDraft, draftPermission, grantFields, grantForRun, grantIssue, matchesGrantReceipt, newGrant, selectLane } from "./schedule-drafts";

const caps = { standalone: true, worktree: true, draftGrantHostId: "host", workspaceProjects: { api: "API" } };
const lanes = [{ id: "triage", projectId: "api", paused: true, name: "Triage" }];
const grant = { ...newGrant("host", "api"), ...selectLane("triage", "codex", "model", "low") };

it("keeps approval out of the opt-in, requires an explicit destination and revokes separately", () => {
	expect(grantFields()).toEqual({});
	expect(draftPermission()).toMatch(/off/);
	expect(newGrant("host", "")).toMatchObject({ projectId: "", laneId: "" });
	expect(grantFields(grant, { ...grant })).toEqual({});
	expect(grantFields(grant, { ...grant }, true)).toEqual({ draftGrant: grant });
	expect(grantFields(undefined, undefined, true)).toEqual({});
	expect(grantFields(undefined, grant)).toEqual({ revokeDraftGrant: true });
	expect(grantIssue(caps, "", grant, lanes)).toBeUndefined();
	expect(grantIssue(caps, "other", grant, lanes)).toMatch(/workspace/);
	expect(grantIssue(caps, "api", { ...grant, hostId: "other" }, lanes)).toMatch(/host changed/);
	expect(grantIssue(caps, "api", { ...grant, expiresAt: "2000-01-01" }, lanes)).toMatch(/expired/);
	expect(draftPermission(grant, false)).toMatch(/off while paused/);
	expect(grantIssue(caps, "api", { ...grant, lead: { agent: "codex" } }, lanes)).toMatch(/Planning lead/);
});

it("defers expiry to the receipt lookup only on replay of the same grant", () => {
	const expired = { ...grant, markPending: true, expiresAt: "2000-01-01T00:00:00Z" };
	expect(grantIssue(caps, "api", expired, lanes)).toMatch(/expired/);
	expect(grantIssue(caps, "api", expired, lanes, { ...expired })).toBeUndefined();
	expect(grantIssue(caps, "api", expired, lanes, { ...expired, maxDrafts: 2 })).toMatch(/expired/);
	expect(grantIssue(caps, "api", expired, [], expired)).toMatch(/lane is no longer available/);
	expect(grantIssue({ ...caps, draftGrantHostId: "other" }, "api", expired, lanes, expired)).toMatch(/host changed/);
});

it("only renews Pending with explicit confirmation and matching daemon support", () => {
	const saved = { ...grant, markPending: true };
	expect(draftPermission(saved)).toContain("pick them up immediately");
	expect(draftPermission(saved)).not.toContain("await human approval");
	expect(grantFields(saved, saved)).toEqual({});
	expect(pendingSupported(caps, saved)).toBe(false);
	expect(pendingSupported({ ...caps, markPending: false }, saved)).toBe(false);
	expect(pendingSupported({ ...caps, markPending: true }, saved)).toBe(true);
	expect(pendingSupported({ ...caps, markPending: true }, { ...saved, hostId: "other" })).toBe(false);
	expect(grantFields(saved, saved, false, true)).toEqual({ draftGrant: saved });
	expect(grantFields(saved, undefined, false, true)).toEqual({ draftGrant: saved });
	expect(launchPending({ ...caps, markPending: false }, saved, "run-now").unavailable).toBe(true);
	expect(launchPending(caps, grant, "run-now", true).unavailable).toBe(true);
	expect(launchPending({ ...caps, markPending: true }, grant, "retry").manual).toBe(false);
	expect(runChoice(saved, false)).toBe(false);
	expect(runChoice(grant, true)).toBe(true);
	expect(runChoice(saved, true)).toBeUndefined();
	expect(grantFields(saved, saved, true)).toEqual({ draftGrant: grant });
	expect(grantFields({ ...saved, maxDrafts: 3 }, saved)).toEqual({ draftGrant: { ...grant, maxDrafts: 3 } });
	expect(grantFields(grant, saved)).toEqual({ draftGrant: grant });
	expect(matchesGrantReceipt(grant, saved)).toBe(true);
	expect(matchesGrantReceipt(saved, grant)).toBe(false);
});

it("applies per-run overrides before release and automation event restrictions without changing the version", () => {
	const saved = { ...grant, markPending: true };
	const version = { enabled: true, draftGrant: saved };
	expect(grantForRun({ enabled: true }, { markPendingOverride: true })).toBeUndefined();
	expect(grantForRun({ ...version, enabled: false }, { markPendingOverride: true })).toBeUndefined();
	expect(grantForRun(version, { markPendingOverride: null })).toEqual(saved);
	expect(grantForRun({ enabled: true, draftGrant: grant }, { markPendingOverride: true })).toEqual(saved);
	expect(grantForRun(version, { markPendingOverride: false })?.markPending).toBe(false);
	for (const restriction of [{ releasedFrom: 2 }, { automationOrigin: true }]) {
		expect(grantForRun(version, { ...restriction, markPendingOverride: true })).toEqual(grant);
	}
	expect(saved.markPending).toBe(true);
});

it("binds a retry receipt to the original occurrence, pinned settings and actual worker before reading the item", () => {
	const run = { automationId: "digest", id: "retry", revision: 3, sessionId: "worker", retryContext: { originalRunId: "original" } };
	const source = { run, settings: { draftGrant: grant } };
	const receipt = { automationId: "digest", revision: 3, runId: "retry", originalRunId: "original", sessionId: "worker",
		hostId: "host", projectId: "api", laneId: "triage", itemId: "proposal", createdAt: "2026-01-01T00:00:00Z" };
	expect(attributed(receipt, source, "host")).toBe(true);
	expect(staleGrant(source, { id: "digest", revision: 3 })).toBeUndefined();
	expect(staleGrant(source, { id: "digest", revision: 4 })).toMatch(/Draft creation was revoked/);
	expect(staleGrant({ run, settings: { draftGrant: { ...grant, markPending: true } } },
		{ id: "digest", revision: 4, draftGrant: grant })).toMatch(/Pending permission was revoked/);
	expect(attributed(receipt, source, "other")).toBe(false);
	for (const patch of [{ revision: 4 }, { sessionId: "other" }, { runId: "original" }, { originalRunId: "retry" },
		{ projectId: "other" }, { laneId: "other" }, { itemId: "../other" }]) {
		expect(attributed({ ...receipt, ...patch }, source)).toBe(false);
	}
	const item = { id: "proposal", projectId: "api", revision: 2, state: "pending", phase: "pending", laneId: "next",
		createdAt: receipt.createdAt, raisedByAgent: { runId: run.id, sessionId: run.sessionId } };
	expect(queueWait(item, false)).toContain("queue is stopped");
	expect(queueWait(item, true)).toContain("Waiting for pickup");
	expect(queueWait({ ...item, state: "in_progress", phase: "running" }, false)).toBeUndefined();
	expect(queueWait({ ...item, draft: true }, false)).toBeUndefined();
	expect(currentDraft(receipt, item)).toBe("Now · Pending · v2 · Lane next");
	expect(currentDraft(receipt, { ...item, raisedByAgent: undefined })).toBeUndefined();
});
