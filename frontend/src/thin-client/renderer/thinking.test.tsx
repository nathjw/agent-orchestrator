import { cleanup, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ChatWorkspace } from "../../renderer/components/chat/ChatWorkspace";
import { chatFixture } from "../../renderer/lib/chat-fixture";
import { renderChat } from "../../renderer/test/render-chat";
import type { ConversationSnapshot } from "../../renderer/types/conversation";

function snapshot(status: "running" | "completed", text = "Local model thinking text"): ConversationSnapshot {
	return {
		...chatFixture,
		turns: [],
		items: [
			{
				kind: "activity",
				id: "local-thought",
				sequence: 1,
				revision: 0,
				activityKind: "reasoning",
				status,
				summary: "Reasoning",
				detail: { text },
				createdAt: "2026-11-22T00:00:00Z",
			},
		],
		latestSequence: 1,
	};
}

beforeEach(() => vi.stubEnv("VITE_AO_THIN_CLIENT", "1"));
afterEach(() => {
	cleanup();
	vi.unstubAllEnvs();
});

it("lets the reader expand and collapse completed model thinking in the conversation", async () => {
	renderChat(<ChatWorkspace snapshot={snapshot("completed")} />);
	await screen.findByText("Thought", { exact: true });
	expect(screen.getByText("Local model thinking text")).not.toBeVisible();
	await userEvent.click(screen.getByText("Thought", { exact: true }));
	expect(screen.getByText("Local model thinking text")).toBeVisible();
	await userEvent.click(screen.getByText("Thought", { exact: true }));
	expect(screen.getByText("Local model thinking text")).not.toBeVisible();
});

it("opens streaming thought text and keeps it separate from the assistant's answer", async () => {
	renderChat(<ChatWorkspace snapshot={snapshot("running")} />);
	expect(await screen.findByLabelText("still thinking")).toBeVisible();
	expect(screen.getByText("Local model thinking text")).toBeVisible();
});

it("keeps a completed turn's thought reachable without opening its work history", async () => {
	const value = snapshot("completed");
	value.turns = [{ id: "turn-1", state: "completed", requestedAt: "2026-11-22T00:00:00Z", startedAt: "2026-11-22T00:00:00Z", completedAt: "2026-11-22T00:00:05Z" }];
	value.items = [
		{ kind: "message", id: "prompt", turnId: "turn-1", role: "user", origin: "human", text: "A reasoning problem", sequence: 1, revision: 0, streaming: false, createdAt: "2026-11-22T00:00:00Z" },
		{ ...value.items[0]!, turnId: "turn-1", sequence: 2 },
		{ kind: "message", id: "answer", turnId: "turn-1", role: "assistant", origin: "provider", text: "The answer", sequence: 3, revision: 0, streaming: false, createdAt: "2026-11-22T00:00:05Z" },
	];
	value.latestSequence = 3;
	renderChat(<ChatWorkspace snapshot={value} />);
	await userEvent.click(await screen.findByText("Thought", { exact: true }));
	expect(screen.getByText("Local model thinking text")).toBeVisible();
	expect(screen.getByText("The answer")).toBeVisible();
});

it("does not add blank thought rows when the provider supplies no text", () => {
	renderChat(<ChatWorkspace snapshot={snapshot("completed", "")} />);
	expect(screen.queryByText("Thought", { exact: true })).not.toBeInTheDocument();
});
