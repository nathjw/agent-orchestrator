import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it } from "vitest";
import { CheckpointPausePost, readCheckpointPause } from "./CheckpointPausePost";

afterEach(cleanup);

it("renders correlated lifecycle states without exposing executable guidance", async () => {
	const text = "[AO pause requested: checkpoint-1]\nCheckpoint: Before publication\nReason: Waiting for a decision\nRun `ao work pause ack checkpoint-1` then end this turn.";
	const pause = readCheckpointPause(text)!;
	render(<CheckpointPausePost pause={pause} originalText={text} createdAt="2026-11-28T00:00:00Z" />);
	expect(screen.getByLabelText("Pause requested")).toHaveTextContent("Before publication");
	expect(screen.getByText("Waiting for a decision")).toBeVisible();
	expect(screen.getByText(/Run `ao work/)).not.toBeVisible();
	await userEvent.click(screen.getByText("Pause details"));
	expect(screen.getByText(/Run `ao work/)).toBeVisible();
});

it.each([ ["paused", "paused"], ["resume", "resumed"], ["pause cancelled", "cancelled"] ])("preserves the identity and state of %s", (marker, state) => {
	expect(readCheckpointPause(`[AO ${marker}: checkpoint-1]\nCheckpoint: Before publication\nReason: Wait`)?.state).toBe(state);
});

it("leaves ordinary prose and malformed pause identities alone", () => {
	expect(readCheckpointPause("The lead is paused")).toBeUndefined();
	expect(readCheckpointPause("[AO paused: ../other]\nCheckpoint: Publish\nReason: Wait")).toBeUndefined();
	expect(readCheckpointPause("[AO paused: safe]\nReason: Wait")).toBeUndefined();
});
