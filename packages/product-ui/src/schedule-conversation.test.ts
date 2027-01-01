import { expect, it } from "vitest";
import { cleanRun, compactionResult, conversationChanges, conversationIssue, incompatible, nextConversation } from "./schedule-conversation";
import { scheduleReview } from "./schedule-workspace";

const ref = { runId: "first", sessionId: "one", turnId: "assigned", providerTurnId: "provider", turnCount: 3,
	driver: "example", model: "one", accountId: "work" };
const row = { projectId: "", prompt: "Read", model: "one", accountId: "work", harness: "example", approvalMode: "auto",
	useMemories: true, memoryScope: "host", continueConversation: true, checkpointGeneration: 4,
	checkpoint: { generation: 4, status: "ready", conversationInput: ref } };
const run = { id: ref.runId, status: "completed", checkpoint: { generation: 2, status: "saved", conversationOutput: ref } };

it("only labels a verified source, independently of later edits and preferences", () => {
	expect(nextConversation({ ...row, compactAfterSuccess: true }, run)).toContain("Intact conversation · Run first");
	const compacted = { ...run, checkpoint: { ...run.checkpoint, compaction: { status: "compacted" } } };
	expect(nextConversation(row, compacted)).toContain("Compacted conversation · Run first");
	expect(nextConversation(row, { ...compacted, status: "failed" })).toContain("status unavailable");
	expect(nextConversation(row, { ...run, checkpoint: { ...run.checkpoint, conversationOutput: { ...ref, turnId: "other" } } })).toContain("status unavailable");
	expect(nextConversation({ ...row, checkpointGeneration: 5 }, run)).toContain("unavailable");
	expect(nextConversation(row, run, true)).toContain("First run");
});

it("keeps the generation and recipient explicit when file and conversation policies change separately", () => {
	const file = { ...row, checkpointName: "cursor.json" };
	const off = { ...row, continueConversation: false };
	expect(scheduleReview(file, off)).toMatchObject({ generation: 4, warning: expect.stringMatching(/cursor.json .*will be kept.*Conversation checkpoint .*will be cleared/) });
	expect(scheduleReview(off, row)).toMatchObject({ generation: 4, action: "Change conversation" });
	expect(scheduleReview(file, { ...row, savedFile: null })?.warning).toMatch(/cursor.json .*will be cleared.*Conversation checkpoint .*will be kept/);
	expect(scheduleReview(row, { ...row, projectId: "new" })?.warning).toContain("new generation");
	expect(conversationChanges({ ...row, compactAfterSuccess: true }, row)).toEqual({ compactAfterSuccess: true });
	expect(conversationChanges(off, { ...row, compactAfterSuccess: true })).toEqual({ continueConversation: false, compactAfterSuccess: false });
	for (const changed of [{ model: "other" }, { accountId: "personal" }, { harness: "other" }]) {
		expect(conversationIssue(row, { ...row, ...changed }, row)).toBe(incompatible);
		expect(conversationIssue(row, { ...row, ...changed, projectId: "new" }, row)).toBeUndefined();
	}
	expect(conversationIssue({}, off, row)).toBeUndefined();
	expect(conversationIssue(row, { ...row, compactAfterSuccess: true }, row)).toContain("unavailable");
});

it("requires three independent opt-outs for a clean run", () => {
	expect(cleanRun({})).toContain("Clean start");
	for (const policy of [{ continueConversation: true }, { useMemories: true }, { checkpointName: "cursor.json" }])
		expect(cleanRun(policy)).toBeUndefined();
});

it("distinguishes verified compaction from publication and from a failure before compaction", () => {
	const checkpoint = { ...run.checkpoint, status: "failed", compaction: { status: "compacted", recovered: true } };
	expect(compactionResult({ ...run, status: "failed", checkpoint })).toMatch(/verified after recovery.*not been saved/);
	const failed = { ...run, status: "failed", checkpoint: { ...checkpoint, compaction: { status: "failed" } } };
	expect(compactionResult({ ...failed, stage: "checkpoint-compaction" })).toMatch(/previous checkpoint was preserved/);
	expect(compactionResult({ ...failed, stage: "spawn" })).toBeUndefined();
});
