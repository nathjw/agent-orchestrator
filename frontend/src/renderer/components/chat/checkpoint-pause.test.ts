import { expect, it } from "vitest";
import { readCheckpointPause } from "./checkpoint-pause";

it("reads a correlated pause request", () => {
	expect(readCheckpointPause("[AO pause requested: checkpoint-1]\nCheckpoint: Before publication\nReason: Waiting for a decision")).toMatchObject({ id: "checkpoint-1", state: "requested", checkpoint: "Before publication", reason: "Waiting for a decision" });
});

it.each([ ["paused", "paused"], ["resume", "resumed"], ["pause cancelled", "cancelled"] ])("preserves the identity and state of %s", (marker, state) => {
	expect(readCheckpointPause(`[AO ${marker}: checkpoint-1]\nCheckpoint: Before publication\nReason: Wait`)?.state).toBe(state);
});

it("leaves ordinary prose and malformed pause identities alone", () => {
	expect(readCheckpointPause("The lead is paused")).toBeUndefined();
	expect(readCheckpointPause("[AO paused: ../other]\nCheckpoint: Publish\nReason: Wait")).toBeUndefined();
	expect(readCheckpointPause("[AO paused: safe]\nReason: Wait")).toBeUndefined();
});
