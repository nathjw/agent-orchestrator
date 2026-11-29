import { describe, expect, it } from "vitest";
import { chatFixtureEmpty } from "../lib/chat-fixture";
import { mergeConversationPages } from "./useConversation";

describe("mergeConversationPages", () => {
	it("keeps every page's batched deliveries, the live page winning a repeat", () => {
		const live = { ...chatFixtureEmpty, batchedDeliveries: [{ turnId: "t2", deliveredWithTurnId: "lead-2" }, { turnId: "t1", deliveredWithTurnId: "lead-1", steerActivityId: "steer-new" }] };
		const older = { ...chatFixtureEmpty, batchedDeliveries: [{ turnId: "t0", deliveredWithTurnId: "lead-0" }, { turnId: "t1", deliveredWithTurnId: "lead-1" }] };
		const merged = mergeConversationPages([live, older]);
		expect(merged?.batchedDeliveries?.map((delivery) => delivery.turnId).sort()).toEqual(["t0", "t1", "t2"]);
		expect(merged?.batchedDeliveries?.find((delivery) => delivery.turnId === "t1")?.steerActivityId).toBe("steer-new");
	});
});

it("preserves the live delivery projection and tolerates legacy pages without it", () => {
 const base = { kind: "message" as const, id: "m", sequence: 1, revision: 1, role: "user" as const, origin: "automation" as const, text: "guidance", createdAt: "", streaming: false };
 const presentation = { version: 1, direction: "incoming" as const, metadata: {version: 1, sourceKind: "agent_message", intent: "guidance", emitter: {kind:"session",sessionId:"sender"}}, source: {kind:"conversation_message" as const,id:"m"}, text: {kind:"conversation_message" as const,id:"m",field:"text"}, delivery: {state:"processed" as const, queuedAt:"2026-11-29T01:00:00Z",processedAt:"2026-11-29T01:01:00Z"} };
 const older = {...chatFixtureEmpty,items:[base]};
 const live = {...chatFixtureEmpty,items:[{...base,revision:2,presentation}]};
 expect(mergeConversationPages([live,older])?.items[0].presentation).toEqual(presentation);
 expect(mergeConversationPages([older])?.items[0].presentation).toBeUndefined();
});

it.each(["running", "failed"] as const)("does not retire a queued source for a %s steer attempt", status => {
	const source = { ...chatFixtureEmpty, turns: [{ id: "q", state: "queued" as const, requestedAt: "" }] };
	const live = { ...chatFixtureEmpty, items: [{ kind: "activity" as const, id: "attempt", sequence: 4, revision: 0, activityKind: "system" as const, status, summary: "guidance", createdAt: "", detail: { event: "steer" as const, sourceTurnId: "q" } }] };
	expect(mergeConversationPages([live, source])?.turns).toEqual(source.turns);
});

it.each(["conversationId", "activeBranchId"] as const)("does not merge another %s into the live history", field => {
	const old = { ...chatFixtureEmpty, [field]: "different", oldestSequence: 1, hasMoreBefore: true, turns: [{ id: "foreign", state: "queued" as const, requestedAt: "" }], batchedDeliveries: [{ turnId: "foreign", deliveredWithTurnId: "lead" }] };
	const live = { ...chatFixtureEmpty, oldestSequence: 9, hasMoreBefore: false };
	expect(mergeConversationPages([live, old])).toMatchObject({ turns: [], items: [], oldestSequence: 9, hasMoreBefore: false, batchedDeliveries: undefined });
});
