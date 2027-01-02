import { expect, it, vi } from "vitest";
import type { PairedClient } from "./client";
import { hostHistory, lastFinishedRun, readAutomation, readRun, runResult, versionPage, type Schedule } from "./automationModel";
import { capabilities } from "./schedule";

const at = "2026-12-16T22:30:00Z";
const target: Schedule = { kind: "automation", automationId: "morning", projectId: "", createdAt: at };
const run = { id: "one", automationId: target.automationId, sessionId: "digest", scheduledFor: at,
	status: "completed" as const, revision: 1, attemptCount: 2 };
const turn = { id: run.id, sessionId: run.sessionId, startedAt: at, finishedAt: at, outcome: "completed",
	answer: "Saved", truncated: false, artifacts: [{ id: "file", path: "notes.md" }] };
const settings = { automationId: target.automationId, revision: 1, projectId: "", savedAt: at, kind: "worker",
	displayName: "Morning", prompt: "Read", timezone: "UTC", rrule: "FREQ=DAILY", enabled: true };
const signal = new AbortController().signal;
function api(body: unknown) {
	return { read: vi.fn().mockResolvedValue({ body }) } as unknown as PairedClient;
}

it("accepts read capabilities without requiring authoring or an available profile", async () => {
	expect(await capabilities(api({ runDetail: true, versions: true }), signal))
		.toEqual({ context: false, files: false, runControls: false, runDetail: true, versions: true, author: undefined });
	expect(await capabilities(api({ agents: [{ continueConversation: true }] }), signal)).toMatchObject({ context: true, files: false });
	expect(await capabilities(api({ checkpointMaxBytes: 262144 }), signal)).toMatchObject({ files: true, runControls: false });
	expect(await capabilities(api({ checkpointMaxBytes: "262144" }), signal)).toMatchObject({ files: false });
	expect(await capabilities(api({ runDetail: "true" }), signal)).toMatchObject({ runDetail: false, versions: false });
});

it("requires an assigned result for success and separates cancelled turns from failed launches", () => {
	expect(runResult(run)).toBe("Completed");
	expect(runResult({ ...run, status: "skipped" })).toBe("Skipped");
	expect(runResult({ ...run, status: "cancelled" })).toBe("Cancelled");
	expect(runResult(run, "completed")).toBe("Succeeded");
	expect(runResult({ ...run, status: "failed" }, "cancelled")).toBe("Cancelled");
	expect(runResult({ ...run, status: "failed", sessionId: undefined, stage: "spawn" })).toBe("Failed");
	expect(runResult({ ...run, status: "running", stage: "cleanup" }, "completed")).toBe("Running");
	expect(runResult({ ...run, status: "pending", held: true })).toBe("Held");
});

it("selects the last finished run across loaded history without changing schedule order", () => {
	const manual = { ...run, id: "manual", scheduledFor: "2026-12-16T22:35:00Z", finishedAt: "2026-12-16T22:36:00Z" };
	const released = { ...run, id: "released", status: "failed" as const, finishedAt: "2026-12-17T08:38:00+10:00" };
	const active = { ...run, id: "active", status: "running" as const, scheduledFor: "2026-12-16T22:39:00Z" };
	const history = [active, manual, released];
	expect(lastFinishedRun(history)).toBe(released);
	expect(history).toEqual([active, manual, released]);
	expect(lastFinishedRun([active])).toBeUndefined();
});

it("uses scheduled time for a last finished run missing its finish time and keeps ties stable", () => {
	const earlier = { ...run, id: "older", scheduledFor: "2026-12-16T22:25:00Z" };
	expect(lastFinishedRun([run, earlier])).toBe(run);
	expect(lastFinishedRun([run, { ...earlier, finishedAt: at }])).toBe(run);
	const later = { ...earlier, finishedAt: "2026-12-16T22:31:00Z" };
	expect(lastFinishedRun([run, later])).toBe(later);
});

it("keeps legacy settings absent and accepts the session assigned after dispatch", async () => {
	const legacy = { ...run, revision: null };
	expect(await readRun(api({ run: legacy }), signal, target, legacy)).toEqual({ run: legacy });
	const detail = { run, settings, turn, brief: "Original trigger" };
	expect(await readRun(api(detail), signal, target, { ...run, sessionId: undefined })).toEqual(detail);
});

it.each([undefined, run.sessionId])("keeps terminal receipts after deletion with previous link %s", async sessionId => {
	const deleted = { ...run, sessionId: undefined };
	const pin = { ...run, sessionId };
	const detail = { run: deleted, settings, turn };
	expect(await readRun(api(detail), signal, target, pin)).toEqual(detail);
	const cancelled = { ...detail, run: { ...deleted, status: "failed" }, turn: { ...turn, outcome: "cancelled" } };
	expect(await readRun(api(cancelled), signal, target, pin)).toEqual(cancelled);
	for (const patch of [{ run: { ...deleted, status: "running" } }, { turn: { ...turn, id: "other" } },
		{ turn: { ...turn, sessionId: 123 } }]) {
		await expect(readRun(api({ ...detail, ...patch }), signal, target, pin)).rejects.toMatchObject({ failure: "MALFORMED" });
	}
	await expect(readRun(api(detail), signal, target, { ...pin, sessionId: "wrong" })).rejects.toMatchObject({ failure: "MALFORMED" });
});

it.each([
	{ run: { ...run, automationId: "other" } }, { run: { ...run, id: "other" } },
	{ run: { ...run, scheduledFor: "2026-12-17T22:30:00Z" } }, { run: { ...run, sessionId: "other" } },
	{ run: { ...run, attemptCount: -1 } }, { turn: { ...turn, id: "other" } },
	{ turn: { ...turn, sessionId: "other" } }, { turn: { ...turn, artifacts: [{ path: "notes.md" }] } },
	{ settings: { ...settings, revision: 2 } }, { settings: { ...settings, projectId: "other" } },
])("rejects mismatched or malformed evidence %#", async patch => {
	await expect(readRun(api({ run, settings, turn, ...patch }), signal, target, run)).rejects.toMatchObject({ failure: "MALFORMED" });
});

it("binds historical versions to the selected automation and owner", async () => {
	const page = api({ versions: [settings], nextCursor: "Mg" });
	expect(await versionPage(page, signal, "", target)).toMatchObject({ rows: [{ revision: 1 }], cursor: "Mg" });
	expect(page.read).toHaveBeenCalledWith("listAutomationVersions", { automationId: "morning", cursor: "", limit: 25 }, signal);
	for (const patch of [{ automationId: "other" }, { projectId: "other" }, { revision: 0 }]) {
		await expect(versionPage(api({ versions: [{ ...settings, ...patch }] }), signal, "Mg", target))
			.rejects.toMatchObject({ failure: "MALFORMED" });
	}
});

it("reconciles workspace changes only for the same scheduled worker instance", async () => {
	const moved = { ...settings, id: target.automationId, createdAt: at, nextRunAt: at, revision: 2, target: "worktree", projectId: "lab" };
	expect(await readAutomation(api({ automation: moved }), signal, target)).toEqual(moved);
	const detached = { ...moved, revision: 3, projectId: "", target: "standalone" };
	expect(await readAutomation(api({ automation: detached }), signal, { ...target, projectId: "lab" })).toEqual(detached);
	for (const patch of [{ createdAt: "2026-12-17T22:30:00Z" }, { id: "other" }, { kind: "orchestrator" },
		{ target: "project" }, { target: "standalone" }, { revision: 0 }]) {
		await expect(readAutomation(api({ automation: { ...moved, ...patch } }), signal, target)).rejects.toMatchObject({ failure: "MALFORMED" });
	}
});

it("validates the owner of every cross-project run and its frozen settings", async () => {
	const other = { ...run, automationId: "digest" };
	const page = api({ runs: [run, other], nextCursor: "Mg" });
	expect(await hostHistory(page, signal, "")).toEqual({ rows: [run, other], cursor: "Mg" });
	await expect(hostHistory(api({ runs: [run, { ...other, automationId: "../other" }] }), signal, ""))
		.rejects.toMatchObject({ failure: "MALFORMED" });
	const owner = { automationId: run.automationId };
	const detail = { run, settings: { ...settings, projectId: "lab-0", target: "worktree" }, turn };
	expect(await readRun(api(detail), signal, owner, run)).toEqual(detail);
	for (const patch of [{ run: other }, { settings: { ...settings, automationId: other.automationId } }, { settings: { ...settings, target: "unknown" } }]) {
		await expect(readRun(api({ ...detail, ...patch }), signal, owner, run)).rejects.toMatchObject({ failure: "MALFORMED" });
	}
});

it("accepts project run summaries across the host while enforcing any supplied owner", async () => {
	const owner = { automationId: run.automationId };
	const version = { ...settings, target: "project", projectId: "lab-0" };
	const detail = { run, settings: version, turn };
	expect(await readRun(api(detail), signal, owner, run)).toEqual(detail);
	expect(await readRun(api(detail), signal, { ...owner, projectId: version.projectId }, run)).toEqual(detail);
	await expect(readRun(api(detail), signal, { ...owner, projectId: "lab-1" }, run)).rejects.toMatchObject({ failure: "MALFORMED" });
	for (const projectId of ["", "../other"]) {
		await expect(readRun(api({ ...detail, settings: { ...version, projectId } }), signal, owner, run))
			.rejects.toMatchObject({ failure: "MALFORMED" });
	}
});
