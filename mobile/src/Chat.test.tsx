import "@testing-library/jest-dom/vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import type { NativePort } from "./bridge";
import { Chat } from "./Chat";
import { PairedClient, type Conversation, type Session } from "./client";
import { mergeHistory, type Message } from "./conversation";
import type { Navigation } from "./Shell";
import { Workspace } from "./Workspace";

const row = { id: "one", projectId: "park", createdAt: "now", status: "idle", statusReadiness: "ready", mode: "chat",
	activity: { state: "idle" }, harness: "codex", prs: [] } as unknown as Session;
function message(sequence: number, text: string, clientMessageId?: string): Message {
	return { kind: "message", id: String(sequence), role: clientMessageId ? "user" : "assistant",
		origin: clientMessageId ? "human" : "provider", revision: 1, sequence, text, clientMessageId,
		streaming: false, createdAt: "", editAvailable: false };
}
function snapshot(id = "main"): Conversation {
	return { conversationId: id, sessionId: row.id, latestSequence: 1, oldestSequence: 1, hasMoreBefore: false,
		controller: "ready", mode: "chat", messages: [message(1, "First reply")], activities: [], turns: [],
		settings: {}, branchedFromEarlierMessage: false, nativeForkAvailableAfterSequence: 0, continueTurnId: "" };
}

function fixture() {
	const state = { chat: snapshot(), saved: "" };
	const calls: { op: string; args: { clientMessageId: string; text: string; recoverOnly?: boolean };
		respond: (status: number, body: object) => void }[] = [];
	const port: NativePort = { onmessage: null, postMessage(raw) {
		const request = JSON.parse(raw);
		if (request.op === "checkpoint") { state.saved = request.workspace; return; }
		const respond = (status: number, body: object) => {
			const data = JSON.stringify({ ...request, status, body });
			queueMicrotask(() => port.onmessage?.(new MessageEvent("message", { data })));
		};
		if (request.op === "getSession") respond(200, { session: row });
		else if (request.op === "getSessionConversation") respond(200, state.chat);
		else if (request.op !== "cancel") calls.push({ ...request, respond });
	} };
	let generation = 0;
	const connect = () => {
		const client = new PairedClient(port, { handle: "test", generation: String(++generation) }, vi.fn());
		client.reconciled(0);
		return client;
	};
	const view = (client?: PairedClient) => <Workspace handle="test" port={port} initial={state.saved}>
		<Chat nav={{} as Navigation} handle="test" client={client} row={row} lead={row} stale={false} />
	</Workspace>;
	return { state, calls, view, connect };
}

const button = (name: string) => screen.getByRole("button", { name });
const text = (value: string) => fireEvent.change(screen.getByLabelText("Message"), { target: { value } });
const running = { id: "live", state: "running" as const, requestedAt: "" };

it("coalesces taps and IME submit, preserves edits through a late acknowledgement and reconciles the desktop copy", async () => {
	const { state, calls, view, connect } = fixture();
	const client = connect();
	state.chat.turns = [running];
	state.chat.controller = "busy";
	const app = render(view(client));
	const field = await screen.findByLabelText("Message");
	expect(screen.queryByText("Steer")).toBeNull();
	text("First line\nSecond line");
	const submit = () => fireEvent.keyDown(field, { key: "Enter", ctrlKey: true });
	fireEvent.compositionStart(field);
	submit();
	fireEvent.compositionEnd(field);
	fireEvent.keyDown(field, { key: "Enter" });
	fireEvent.keyDown(field, { key: "Enter", ctrlKey: true, repeat: true });
	await waitFor(() => expect(button("Queue message")).toBeEnabled());
	expect(calls).toHaveLength(0);
	const queue = button("Queue message");
	act(() => { submit(); fireEvent.click(queue); submit(); });
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(calls[0].op).toBe("sendSessionConversationMessage");
	const { clientMessageId, text: sent } = calls[0].args;
	expect(sent).toBe("First line\nSecond line");
	text("Keep this draft");
	await act(async () => calls[0].respond(202, { duplicate: false, state: "queued", turnId: "queued" }));
	expect(field).toHaveValue("Keep this draft");
	expect(screen.getByRole("status")).toHaveTextContent("Queued");
	state.chat.messages.push(message(2, "From Desktop", "desktop"), message(3, sent, clientMessageId));
	state.chat.latestSequence = 3;
	await screen.findByText("From Desktop");
	expect(screen.getAllByText(/First line/)).toHaveLength(1);
	expect(field).toHaveValue("Keep this draft");
	app.unmount();
});

it("restores the quote and unsent text on recreation and never replays a lost receipt on reconnect", async () => {
	const { state, calls, view, connect } = fixture();
	const client = connect();
	const app = render(view(client));
	await screen.findByText("First reply");
	fireEvent.click(button("Quote"));
	text("North");
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls).toHaveLength(1));
	act(() => client.close());
	app.unmount();
	const restored = connect();
	const next = render(view(restored));
	expect(await screen.findByLabelText("Message")).toHaveValue("North");
	expect(button("Remove quote")).toBeEnabled();
	expect(calls).toHaveLength(1);
	next.rerender(view());
	expect(button("Send message")).toBeDisabled();
	state.chat.messages.push(message(2, "North", calls[0].args.clientMessageId));
	state.chat.latestSequence = 2;
	next.rerender(view(restored));
	await screen.findByText("Message recorded");
	expect(screen.getByLabelText("Message")).toHaveValue("");
	expect(screen.queryByRole("button", { name: "Remove quote" })).toBeNull();
	expect(screen.getAllByText("North")).toHaveLength(1);
	expect(calls).toHaveLength(1);
});

it("checks uncertain steering with the original receipt only and never falls through to queue", async () => {
	const { state, calls, view, connect } = fixture();
	state.chat.turns = [running];
	state.chat.capabilities = ["steer"];
	const client = connect();
	render(view(client));
	await screen.findByText("First reply");
	text("Go north");
	await waitFor(() => expect(button("Steer current turn")).toBeEnabled());
	fireEvent.click(button("Steer current turn"));
	fireEvent.click(button("Send guidance"));
	await waitFor(() => expect(calls).toHaveLength(1));
	await act(async () => calls[0].respond(409, { code: "CHAT_STEER_UNCERTAIN" }));
	act(() => client.reconciled(client.version));
	expect(button("Queue message")).toBeDisabled();
	expect(screen.getByRole("alert")).toHaveTextContent(/uncertain/);
	fireEvent.click(button("Check guidance receipt"));
	await waitFor(() => expect(calls).toHaveLength(2));
	expect(calls.map(c => c.op)).toEqual(["steerSessionConversationTurn", "steerSessionConversationTurn"]);
	expect(calls[1].args).toEqual({ sessionId: row.id, clientMessageId: calls[0].args.clientMessageId, text: "", recoverOnly: true });
	await act(async () => calls[1].respond(202, { providerTurnId: "live" }));
	expect(screen.getByLabelText("Message")).toHaveValue("");
});

it("refuses a replaced turn between interrupt confirmation and dispatch", async () => {
	const { state, calls, view, connect } = fixture();
	state.chat.turns = [running];
	render(view(connect()));
	await screen.findByText("First reply");
	fireEvent.click(button("Interrupt"));
	state.chat.turns = [{ ...running, id: "replacement" }];
	fireEvent.click(screen.getAllByText("Interrupt").at(-1)!);
	await screen.findByText(/active turn changed/);
	expect(calls).toHaveLength(0);
});

it("merges revisions by sequence and discards the prior branch on a desktop switch", () => {
	const older = snapshot();
	older.messages.push(message(2, "Old"));
	const next = { ...snapshot(), hasMoreBefore: true, oldestSequence: 2, latestSequence: 2,
		messages: [{ ...message(2, "Updated"), revision: 3 }] };
	expect(mergeHistory(older, next).messages.map(m => m.text)).toEqual(["First reply", "Updated"]);
	expect(mergeHistory(older, { ...next, activeBranchId: "new" }).messages).toHaveLength(1);
});

it("keeps diagnostics collapsed, never executes markup and isolates drafts by conversation", async () => {
	const { state, view, connect } = fixture();
	state.chat.activities = [{ kind: "activity", id: "a", activityKind: "command", revision: 1, createdAt: "", summary: "Check",
		sequence: 2, status: "completed", detail: { output: "One result" } }];
	state.chat.messages.push(message(3, '<img src="https://invalid" /> [link](javascript:bad)'));
	const client = connect();
	const app = render(view(client));
	await screen.findByText("First reply");
	expect(screen.getByText("One result").closest("details")?.open).toBe(false);
	expect(document.querySelector("img, a")).toBeNull();
	text("Private");
	app.rerender(view());
	state.chat = snapshot("other");
	app.rerender(view(client));
	await waitFor(() => expect(screen.getByLabelText("Message")).toHaveValue(""));
	app.rerender(view());
	state.chat = snapshot();
	app.rerender(view(client));
	await waitFor(() => expect(screen.getByLabelText("Message")).toHaveValue("Private"));
});
