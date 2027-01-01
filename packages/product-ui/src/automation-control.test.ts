import { expect, it, vi } from "vitest";
import { decision, differences, findReceipt, matches, runActions } from "./automation-control";

const definition = { id: "morning", revision: 4, createdAt: "2026-12-16T00:00:00Z", enabled: false };
const queued = { id: "one", automationId: "morning", scheduledFor: definition.createdAt,
	status: "pending", revision: 4, attemptCount: 0 };

it("does not confuse an overlapping run or stale attempt with an acknowledged decision", async () => {
	const d = decision("run-now", definition);
	const expected = { ...queued, source: "manual", requestId: d.body.requestId };
	const page = vi.fn().mockResolvedValueOnce({ rows: [{ ...expected, requestId: "other" }], cursor: "older" })
		.mockResolvedValueOnce({ rows: [expected] });
	expect(await findReceipt(d, page)).toEqual(expected);
	expect(page).toHaveBeenCalledWith("older");
	expect(matches(d, { run: { ...expected, automationId: "another" } })).toBe(false);
	const stop = decision("stop", definition, queued);
	expect(stop.body.expectedAttempt).toBe(0);
	expect(matches(stop, { run: queued })).toBe(false);
	expect(matches(stop, { run: { ...queued, attemptCount: 1, stopRequested: true } })).toBe(false);
	expect(matches(stop, { run: { ...queued, stopRequested: true } })).toBe(true);
	expect(runActions({ ...queued, stopRequested: true }, false, true, false)).toEqual([]);
	expect(runActions(queued, false, true, true)).toEqual([]);
});

it.each([false, true])("checks the actual one-run Pending override (%s) before acknowledging a lost reply", markPendingOverride => {
	const request = decision("run-now", definition);
	const d = { ...request, body: { ...request.body, markPendingOverride } };
	const run = { ...queued, source: "manual", requestId: d.body.requestId };
	expect(matches(d, { run })).toBe(false);
	expect(matches(d, { run: { ...run, markPendingOverride: !markPendingOverride } })).toBe(false);
	expect(matches(d, { run: { ...run, markPendingOverride } })).toBe(true);
});

it("requires a held decision, historical settings for retry, and restore paused", () => {
	const held = { ...queued, held: true };
	expect(runActions(held, false, true, false)).toEqual(["skip", "release"]);
	expect(decision("skip", definition, held).body.reason).toBeTruthy();
	expect(matches(decision("release", definition, held), { run: queued })).toBe(false);
	expect(runActions({ ...queued, status: "failed" }, false, false, false)).toEqual([]);
	const restored = decision("restore", definition);
	expect(matches(restored, { automation: { ...definition, revision: 5 } })).toBe(true);
	expect(matches(restored, { automation: { ...definition, revision: 5, enabled: true } })).toBe(false);
});

it("compares the original effective policy, login, target and memory source", () => {
	const before = { ...definition, projectId: "", harness: "codex", approvalMode: "default", accountId: "personal",
		useMemories: true, memoryScope: "host", prompt: "Read", rrule: "FREQ=DAILY", timezone: "UTC", displayName: "Digest" };
	expect(differences(before, { ...before, projectId: "lab", accountId: "work", memoryScope: "project" }, "accept-edits"))
		.toEqual(["Workspace · No repository → lab", "Login · personal → work", "Approval policy · Ask for approval → Full access",
			"AO memories · Host → Project"]);
});

it("offers Stop after turn capture only while a running attempt is compacting", () => {
	const run = { ...queued, status: "running", stage: "compacting", attemptCount: 1 };
	expect(runActions(run, false, true, true)).toEqual(["stop"]);
	expect(runActions({ ...run, stopRequested: true }, false, true, true)).toEqual([]);
	expect(runActions({ ...run, stage: "cleanup" }, false, true, true)).toEqual([]);
	expect(runActions({ ...run, stage: "compacted" }, false, true, true)).toEqual([]);
	expect(runActions({ ...run, status: "spawning" }, false, true, true)).toEqual([]);
	expect(runActions({ ...run, status: "completed" }, false, true, true)).toEqual([]);
});

it("shows a compaction-only change before retry and treats omitted compaction as off", () => {
	const original = { ...definition, projectId: "", continueConversation: true,
		prompt: "Read", rrule: "FREQ=DAILY", timezone: "UTC", displayName: "Digest" };
	const compact = { ...original, compactAfterSuccess: true };
	expect(differences(original, compact)).toEqual(["Compact after success · Off → On"]);
	expect(differences(compact, original)).toEqual(["Compact after success · On → Off"]);
	expect(differences(original, { ...original, compactAfterSuccess: false })).toEqual([]);
});
