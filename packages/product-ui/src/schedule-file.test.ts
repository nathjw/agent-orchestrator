import { expect, it } from "vitest";
import { checkpointActions, decision, matches, runActions } from "./automation-control";
import { checkpointText, fileIssue, fileResult, nextFile, reports, selectedFile } from "./schedule-file";
import { scheduleReview } from "./schedule-workspace";

const caps = { checkpointMaxBytes: 262144 };
const pin = { name: "triage.json", artifactId: "file", runId: "six", sessionId: "owner", version: 2, size: 30, sha256: "a".repeat(64) };
const head = { name: pin.name, generation: 3, status: "ready", inputs: [pin] };
const item = { id: "daily", projectId: "project", revision: 4, createdAt: "2026-12-16T00:00:00Z", enabled: true, prompt: "Read",
	checkpoint: head, checkpointName: pin.name, checkpointGeneration: 3, useMemories: true, memoryScope: "project" };
const run = { id: "seven", automationId: item.id, attemptCount: 2, scheduledFor: item.createdAt, status: "failed",
	stage: "checkpoint-finalize", checkpoint: { ...head, status: "failed" } };

it("checks portable names and host support independently of memories", () => {
	for (const name of ["", "../state.md", "a\\b.txt", "state..csv", "COM0.txt", "nul.extra.md", "run.JSON", ".hidden.md",
		"file.txt\n", "a".repeat(91) + ".txt", "state.html", "state", "my file.yml"]) expect(fileIssue(name, caps)).toBeTruthy();
	for (const ext of ["json", "jsonl", "md", "csv", "yaml", "yml", "txt"])
		expect(fileIssue("a".repeat(90) + "." + ext, caps)).toBeUndefined();
	expect(fileIssue(pin.name, {})).toBeTruthy();
	expect(fileIssue(null, {})).toBeUndefined();
});

it("distinguishes empty input, missing bytes and a pinned input after a later failure", () => {
	expect(nextFile({}, pin.name)).toMatch(/first successful/);
	expect(nextFile({ ...item, checkpoint: { ...head, status: "ready", inputs: [] } })).toMatch(/starts without a file/);
	const missing = { ...item, checkpoint: { ...head, status: "missing" } };
	expect(nextFile(missing)).toMatch(/v2.*blocked/);
	expect(selectedFile(missing)).toBeUndefined();
	expect(selectedFile({ ...item, checkpoint: { ...head, inputs: [{ ...pin, version: 0 }] } })).toBeUndefined();
	expect(selectedFile({ ...item, checkpoint: { ...head, inputs: [{ ...pin, sha256: "" }] } })).toBeUndefined();
	expect(nextFile(item)).toMatch(/triage.json · v2.*Run six/);
	expect(fileResult(run)).toMatch(/previous input was preserved/);
	expect(fileResult({ ...run, stage: "turn" })).toMatch(/No replacement/);
	expect(fileResult({ ...run, status: "completed", checkpoint: { ...head, status: "superseded" } })).toMatch(/cannot restore/);
});

it("keeps identical bytes even when the conversation advances and separates reports from candidates", () => {
	const output = { ...pin, artifactId: "replacement", runId: run.id, sessionId: "other" };
	const saved = { ...run, status: "completed", checkpoint: { ...head, status: "saved", outputs: [output] } };
	expect(fileResult(saved)).toMatch(/unchanged/);
	expect(reports([{ id: "replacement", path: "renamed.md" }, { id: "report", path: "report.md" }], saved))
		.toEqual([{ id: "report", path: "report.md" }]);
	expect(fileResult({ ...saved, checkpoint: { ...saved.checkpoint, outputs: [{ ...output, sha256: "b".repeat(64) }] } })).toMatch(/Saved for/);
});

it("confirms file changes against the current generation and clears only per-automation state", () => {
	for (const savedFile of [null, "other.md"]) {
		const review = scheduleReview(item, { ...item, savedFile });
		expect(review?.generation).toBe(3);
		expect(review?.warning).toMatch(/will be cleared/);
	}
	const clear = decision("reset-checkpoint", item);
	expect(clear.body).toEqual({ requestId: expect.any(String), expectedRevision: 4, expectedGeneration: 3 });
	expect(matches(clear, { automation: item })).toBe(false);
	const reset = { ...item, checkpointGeneration: 4, checkpoint: { status: "empty" } };
	expect(matches(clear, { automation: reset })).toBe(true);
	expect(checkpointActions(reset, run)).toEqual([]);
});

it("offers save-only retry for the exact failed generation and verifies its outcome", () => {
	expect(runActions(run, false, true, true)).toEqual([]);
	expect(checkpointActions(item, run)).toEqual(["retry-finalization"]);
	expect(checkpointActions(item, { ...run, stage: "turn" })).toEqual([]);
	const retry = decision("retry-finalization", item, run);
	expect(retry.body).toMatchObject({ expectedRevision: 4, expectedAttempt: 2, expectedGeneration: 3 });
	expect(matches(retry, { run })).toBe(false);
	const saved = { ...run, status: "completed", checkpoint: { ...head, status: "unchanged" } };
	expect(matches(retry, { run: saved })).toBe(true);
	expect(matches(retry, { run: { ...saved, attemptCount: 3 } })).toBe(false);
});

it("allows a guarded save and reset when only conversation retention remains", () => {
	const conversation = { ...item, checkpointName: undefined, continueConversation: true };
	const failed = { ...run, checkpoint: { generation: 3, name: "", status: "failed" } };
	expect(checkpointActions(conversation)).toEqual(["reset-checkpoint"]);
	expect(checkpointActions(conversation, failed)).toEqual(["retry-finalization"]);
	expect(checkpointActions({ ...conversation, checkpointGeneration: 4 }, failed)).toEqual([]);
	expect(checkpointActions(conversation, { ...failed, attemptCount: -1 })).toEqual([]);
	expect(checkpointActions(conversation, run)).toEqual([]);
	expect(checkpointActions({ ...conversation, continueConversation: false })).toEqual([]);
	const d = decision("retry-finalization", conversation, failed);
	expect(d.body).toMatchObject({ expectedAttempt: 2, expectedGeneration: 3 });
	const saved = { ...failed, status: "completed", checkpoint: { ...failed.checkpoint, status: "saved" } };
	expect(matches(d, { run: saved })).toBe(true);
	expect(matches(d, { run: { ...saved, attemptCount: 3 } })).toBe(false);
});

it.each(["", pin.name])("does not blame the file for unverifiable conversation input with name %s", name => {
	const checkpoint = { ...head, status: "missing", name, conversationInput: { runId: "other" }, inputs: name ? [pin] : [] };
	const message = nextFile({ ...item, checkpointName: name || undefined, checkpoint });
	expect(message).toMatch(/retained context.*Launch is blocked/i);
	expect(message).not.toMatch(/missing checkpoint|version is missing/i);
	expect(fileResult({ ...run, stage: "checkpoint-input", checkpoint })).toMatch(/retained context/i);
});

it("checks the current generation, full pin and byte count before showing preview text", () => {
	const text = "é".repeat(15);
	expect(checkpointText(pin, 3, { checkpoint: head, text })).toBe(text);
	expect(checkpointText(pin, 4, { checkpoint: head, text })).toBeUndefined();
	expect(checkpointText(pin, 3, { checkpoint: head, text: "short" })).toBeUndefined();
	for (const patch of [{ version: 3 }, { runId: "new" }, { artifactId: "other" }, { sessionId: "elsewhere" },
		{ name: "other.md" }, { size: 31 }, { sha256: "c".repeat(64) }]) {
		const checkpoint = { ...head, inputs: [{ ...pin, ...patch }] };
		expect(checkpointText(pin, 3, { checkpoint, text })).toBeUndefined();
	}
});
