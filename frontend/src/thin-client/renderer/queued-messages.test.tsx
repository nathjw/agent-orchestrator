import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { QueuedMessageDock, type QueuedMessage } from "../../renderer/components/chat/QueuedMessageDock";
import { ChatWorkspace } from "../../renderer/components/chat/ChatWorkspace";
import { chatFixture } from "../../renderer/lib/chat-fixture";
import { renderChat } from "../../renderer/test/render-chat";
import { mergeConversationPages } from "../../renderer/hooks/useConversation";
import type { ConversationSnapshot } from "../../renderer/types/conversation";

afterEach(() => { cleanup(); vi.unstubAllEnvs(); });
const messages: QueuedMessage[] = ["a", "b", "c"].map((text, index) => ({
	turnId: text,
	message: { kind: "message", id: text, turnId: text, role: "user", origin: "human", text, sequence: index + 1, revision: 0, streaming: false, createdAt: "2026-11-28T00:00:00Z" },
}));

it("offers an explicit remove control on every confirmed queued message", async () => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	const cancel = vi.fn().mockResolvedValue(undefined);
	const steer = vi.fn().mockResolvedValue(undefined);
	render(<QueuedMessageDock messages={messages} canSteer onPromoteQueuedTurn={steer} onCancelQueuedTurn={cancel} />);
	const row = within(screen.getByTestId("queued-message-b"));
	const remove = row.getByRole("button", { name: "Delete queued message" });
	expect(remove).toHaveAttribute("title", "Remove queued message");
	expect(remove.querySelector("svg.icon-x")).toBeInTheDocument();
	expect(screen.getAllByRole("button", { name: "Delete queued message" })).toHaveLength(3);
	expect(row.getByRole("button", { name: "Steer this queued message into the running turn" })).toHaveAttribute("title", "Steer this and all earlier queued messages into the running turn");
	await userEvent.click(remove);
	await waitFor(() => expect(cancel).toHaveBeenCalledExactlyOnceWith("b"));
	expect(steer).not.toHaveBeenCalled();
});

it("keeps a queued message visible and reports a failed removal", async () => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	render(<QueuedMessageDock messages={messages} onCancelQueuedTurn={vi.fn().mockRejectedValue(new Error("Host unavailable"))} />);
	await userEvent.click(within(screen.getByTestId("queued-message-b")).getByRole("button", { name: "Delete queued message" }));
	await waitFor(() => expect(within(screen.getByTestId("queued-message-b")).getByRole("status")).toHaveTextContent("Host unavailable"));
	expect(screen.getByTestId("queued-message-b")).toBeVisible();
});

it.each([true, false])("renders a promoted queue prefix before its selected steer after reload (prior history loaded: %s)", (historyLoaded) => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	const at = "2026-11-28T00:00:00Z";
	let snapshot: ConversationSnapshot = {
		...chatFixture,
		latestSequence: 7,
		turns: [
			{ id: "run", state: "running", providerTurnId: "provider-run", requestedAt: at, startedAt: at },
			{ id: "c", state: "queued", requestedAt: at },
		],
		// The daemon hides the promoted B source. A keeps its own source turn,
		// and its delivery receipt links it to the activity carrying B.
		items: [
			{ kind: "message", id: "prompt", turnId: "run", sequence: 1, revision: 0, role: "user", origin: "human", text: "Initial request", streaming: false, createdAt: at },
			{ kind: "message", id: "a-message", turnId: "a", sequence: 2, revision: 0, role: "user", origin: "human", text: "Earlier queued prompt A", streaming: false, createdAt: at },
			{ kind: "message", id: "c-message", turnId: "c", sequence: 4, revision: 0, role: "user", origin: "human", text: "Later queued prompt C", streaming: false, createdAt: at },
			{ kind: "message", id: "work", turnId: "run", sequence: 5, revision: 0, role: "assistant", origin: "provider", text: "Work before steering", streaming: false, createdAt: at },
			{ kind: "activity", id: "steer-b", turnId: "run", sequence: 6, revision: 0, activityKind: "system", status: "completed", summary: "Selected queued prompt B", detail: { event: "steer", origin: "human", text: "Selected queued prompt B", clientMessageId: "queued-b", sourceTurnId: "b", providerInputSourceTurnIds: ["a", "b"] }, createdAt: at },
			{ kind: "message", id: "reply", turnId: "run", sequence: 7, revision: 0, role: "assistant", origin: "provider", text: "Reply after steering", streaming: false, createdAt: at },
		],
		batchedDeliveries: [{ turnId: "a", deliveredWithTurnId: "run", steerActivityId: "steer-b" }],
	};
	snapshot = mergeConversationPages([snapshot, {
		...snapshot,
		turns: ["a", "b", "c"].map(id => ({ id, state: "queued", requestedAt: at })),
		items: [
			...snapshot.items.filter(item => item.id === "a-message" || item.id === "c-message"),
			{ ...messages[1]!.message, id: "b-message", turnId: "b", sequence: 3, text: "Selected queued prompt B" },
		],
		batchedDeliveries: [],
	}])!;
	if (!historyLoaded) snapshot.items = snapshot.items.filter(item => item.id !== "prompt" && item.id !== "work");
	const assertOrder = () => {
		const texts = [...(historyLoaded ? ["Work before steering"] : []), "Earlier queued prompt A", "Selected queued prompt B", "Reply after steering"];
		const actual = [...texts].sort((a, b) => screen.getByText(a).compareDocumentPosition(screen.getByText(b)) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1);
		expect(actual).toEqual(texts);
		expect(within(screen.getByTestId("queued-message-c")).getByText("Later queued prompt C")).toBeVisible();
		expect(screen.queryByTestId("queued-message-a")).not.toBeInTheDocument();
		expect(screen.queryByTestId("queued-message-b")).not.toBeInTheDocument();
	};
	const view = renderChat(<ChatWorkspace snapshot={snapshot} />);
	assertOrder();
	view.unmount();
	renderChat(<ChatWorkspace snapshot={structuredClone(snapshot)} />);
	assertOrder();
});

it("keeps an ordinary batch after its leading message and before its reply", () => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	const at = "2026-11-28T00:00:00Z";
	renderChat(<ChatWorkspace snapshot={{
		...chatFixture,
		latestSequence: 3,
		turns: [{ id: "lead", state: "running", providerTurnId: "provider-lead", requestedAt: at, startedAt: at }],
		items: [
			{ kind: "message", id: "lead-message", turnId: "lead", sequence: 1, revision: 0, role: "user", origin: "human", text: "Leading batch message", streaming: false, createdAt: at },
			{ kind: "message", id: "follower-message", turnId: "follower", sequence: 2, revision: 0, role: "user", origin: "human", text: "Following batch message", streaming: false, createdAt: at },
			{ kind: "message", id: "reply", turnId: "lead", sequence: 3, revision: 0, role: "assistant", origin: "provider", text: "Ordinary batch reply", streaming: false, createdAt: at },
		],
		batchedDeliveries: [{ turnId: "follower", deliveredWithTurnId: "lead" }],
	}} />);
	const follower = screen.getByText("Following batch message");
	expect(screen.getByText("Leading batch message").compareDocumentPosition(follower) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
	expect(follower.compareDocumentPosition(screen.getByText("Ordinary batch reply")) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
});
