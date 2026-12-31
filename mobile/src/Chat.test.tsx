import "@testing-library/jest-dom/vitest";
import { Profiler } from "react";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { expect, it, onTestFinished, vi } from "vitest";
import type { NativePort } from "./bridge";
import { busyWorkspace, nearLimit } from "./test/itemHistory";
import { delayed, full, phone } from "./test/setup";
import { digest } from "./Attachments";
import { workspaceLimit } from "./hosts";
import { Frame, ScreenHeader } from "./Header";
import { DownloadProvider } from "./Download";
import { Chat } from "./Chat";
import type { Reviewer } from "./reviewers";
import type { RequestInbox } from "./ChatRequest";
import { PairedClient, type Conversation, type Session } from "./client";
import { withAttachmentReferences } from "../../frontend/src/renderer/components/chat/messageAttachments";
import { promptParts } from "./PromptFiles";
import { mergeHistory, retainHistory, type Message } from "./conversation";
import type { Navigation } from "./Shell";
import { useView, Workspace } from "./Workspace";

const row = { id: "one", projectId: "park", createdAt: "now", status: "idle", interactionState: "available", statusReadiness: "ready", mode: "chat",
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

const metadataLimit = "CHAT_PAGE_METADATA_LIMIT";
type PageLimit = "LIMIT" | typeof metadataLimit;

function fixture(pin?: { messageId?: string; turnId?: string; conversationId?: string }, recipient = row, lead = recipient) {
	const state = { limits: [] as number[], over: undefined as PageLimit | undefined, policy: false, chat: snapshot(), session: recipient, sessionStatus: 200, holdPage: undefined as ((deliver: () => void) => void) | undefined,
		checkpoint: undefined as (() => void) | undefined, saved: "", full: false, page: undefined as Conversation | undefined,
		earlier: undefined as ((before: number, limit: number) => Conversation | PageLimit) | undefined };
	const calls: { op: string; args: { clientMessageId: string; text: string; recoverOnly?: boolean };
		respond: (status: number, body: object, failure?: string) => void }[] = [];
	const port: NativePort = { onmessage: null, postMessage(raw) {
		const request = JSON.parse(raw);
		if (request.op === "checkpoint") { state.saved = request.workspace; return; }
		const respond = (status: number, body: object, failure?: string) => {
			const data = JSON.stringify({ ...request, status, body, failure });
			queueMicrotask(() => port.onmessage?.(new MessageEvent("message", { data })));
		};
		if (state.policy && request.op === "getSessionConversationModelEffort") respond(501, {});
		else if (!state.policy && request.op === "listSessionConversationConfigOptions") respond(501, {});
		else if (request.op === "getSessionMemoryContext") respond(200, { directory: "/lab/memories", workspacePath: "/lab" });
		else if (request.op === "getSession") respond(state.sessionStatus, { session: request.args.sessionId === lead.id && lead !== recipient ? lead : state.session });
		else if (request.op === "getSessionConversation" || request.op === "getReviewerConversation") {
			const { beforeSequence, limit } = request.args;
			if (!beforeSequence) state.limits.push(limit);
			const range = beforeSequence ? state.earlier?.(beforeSequence, limit) ?? state.page : state.over ?? state.chat;
			if (range === metadataLimit) respond(409, { code: range });
			else if (range === "LIMIT") respond(0, {}, range);
			else if (state.holdPage) {
				const saved = structuredClone(range ?? state.chat);
				state.holdPage(() => respond(200, saved));
			} else respond(200, range ?? state.chat);
		}
		else if (request.op !== "cancel") calls.push({ ...request, respond });
	} };
	let generation = 0;
	const connect = () => {
		const client = new PairedClient(port, { handle: "test", generation: String(++generation) }, vi.fn());
		client.reconciled(0);
		return client;
	};
	const storage: NativePort = { onmessage: null, postMessage(raw) {
		const { id, op, workspace } = JSON.parse(raw);
		state.saved = workspace;
		if (op === "commitCheckpoint") {
			state.checkpoint?.();
			queueMicrotask(() => storage.onmessage?.(new MessageEvent("message", {
				data: JSON.stringify({ v: 1, id, result: { error: state.full ? "STORAGE" : "" } }),
			})));
		}
	} };
	const view = (client?: PairedClient, options?: { reviewer?: Reviewer; inbox?: RequestInbox; readOnlyHeader?: boolean }) => <Workspace handle="test" port={storage} initial={state.saved}>
		<Frame drawer={<div />} project="Park" search={() => {}} host={{ handle: "test", label: "Home", status: "ONLINE", address: "https://test.invalid" }}>
			<ScreenHeader title="Chat" />
			<Chat {...pin} {...options} nav={{} as Navigation} handle="test" client={client} row={recipient} lead={lead} stale={false} />
		</Frame>
	</Workspace>;
	return { state, calls, view, connect, storage };
}

it("waits for verified empty history and keeps cached messages during a new connection", async () => {
	vi.useFakeTimers();
	onTestFinished(() => { vi.useRealTimers(); });
	const { state, view, connect } = fixture();
	let release!: () => void;
	state.holdPage = deliver => { release = deliver; };
	state.chat = { ...snapshot(), controller: "connecting", messages: [], latestSequence: 0 };
	const client = connect();
	const app = render(view(client));
	const tick = async (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
	await tick(100);
	expect(screen.queryByText("Connecting…")).toBeNull();
	await tick(120);
	const connecting = screen.getByText("Connecting…");
	expect(connecting.querySelectorAll(".chat-lattice-dot")).toHaveLength(16);
	await act(async () => release());
	expect(screen.getByText("Connecting…")).toBe(connecting);
	expect(screen.queryByText(/No messages|Read-only/)).toBeNull();
	expect(screen.queryByRole("textbox")).toBeNull();
	const refresh = async () => {
		client.invalidate();
		await tick(610);
		await act(async () => release());
	};
	state.chat.controller = "ready";
	await refresh();
	expect(screen.getByText("No messages yet.")).toBeVisible();
	state.chat = snapshot();
	await refresh();
	client.invalidate();
	await tick(900);
	expect(screen.getByText("First reply")).toBeVisible();
	expect(screen.queryByText(/Connecting…|No messages/)).toBeNull();
	app.rerender(view());
	client.close();
	const replacement = connect();
	app.rerender(view(replacement));
	await tick(100);
	expect(screen.queryByText("Last known messages")).toBeNull();
	await tick(200);
	expect(within(screen.getByRole("banner")).getByRole("status")).toHaveTextContent("Last known messages");
	expect(screen.getByText("First reply")).toBeVisible();
	expect(screen.queryByText(/Connecting…|No messages/)).toBeNull();
	expect(screen.getByRole("button", { name: "Send message" })).toBeDisabled();
	await act(async () => release());
	expect(screen.queryByText("Last known messages")).toBeNull();
	expect(screen.getByText("First reply")).toBeVisible();
});

it("replaces an empty snapshot with failure when the latest read fails", async () => {
	const { state, view, connect } = fixture();
	state.chat.messages = [];
	render(view(connect()));
	await screen.findByText("No messages yet.");
	state.over = "LIMIT";
	fireEvent.click(screen.getByRole("button", { name: "Refresh conversation" }));
	await screen.findByText(/Latest messages unverified/);
	expect(screen.queryByText(/Connecting…|No messages/)).toBeNull();
});

it.each([
	{ messageId: "absent" }, { turnId: "old-turn" }, { messageId: "1", turnId: "old-turn" },
	{ messageId: "1", conversationId: "different" },
])("keeps the current thread hidden when a pinned destination changed %j", async pin => {
	const { view, connect } = fixture(pin);
	render(view(connect()));
	expect(await screen.findByText(/isn’t in this page|no longer available/)).toBeVisible();
	expect(screen.queryByText("First reply")).toBeNull();
	expect(screen.queryByLabelText(/^Message Codex · one/)).toBeNull();
});

it("finds the pinned response on an earlier page of the same turn", async () => {
	const { state, view, connect } = fixture({ messageId: "1", turnId: "report", conversationId: "main" });
	state.page = { ...snapshot(), messages: [{ ...message(1, "Pinned reply"), turnId: "report" }] };
	state.chat = { ...snapshot(), messages: [{ ...message(3, "Later reply"), turnId: "report" }],
		hasMoreBefore: true, oldestSequence: 3, latestSequence: 3 };
	render(view(connect()));
	expect(await screen.findByText("Pinned reply")).toBeVisible();
});

const button = (name: string | RegExp) => screen.getByRole("button", { name });
const text = (value: string) => fireEvent.change(screen.getByLabelText(/^Message Codex · one/), { target: { value } });
const running = { id: "live", state: "running" as const, requestedAt: "" };

it.each([
	[{}, "Agent stopped"],
	[{ status: "exited" }, "Agent stopped"],
	[{ statusReadiness: "checking" }, "Checking…"],
	[{ statusReadiness: "unavailable" }, "Status unavailable"],
	[{ needsResume: true }, "Resume from the task menu"],
	[{ interactionState: "queue_hold" }, "Stopped by the queue"],
	[{ taskAgentLocked: true }, "Agent locked"],
	[{ provisionState: "failed" }, "Setup failed"],
] as const)("keeps the transcript and the specific read-only reason on stop %j", async (changes, reason) => {
	const { state, view, connect } = fixture(undefined, { ...row, ...changes });
	state.chat.controller = "stopped";
	render(view(connect()));
	await screen.findByText("First reply");
	expect(screen.getByText(new RegExp(reason))).toBeVisible();
	expect(screen.getAllByText(/Read-only/)).toHaveLength(1);
	expect(screen.queryByText(/Idle · stopped|Exited · stopped/)).toBeNull();
	expect(screen.queryByRole("textbox")).toBeNull();
	expect(document.querySelectorAll(".chat-stopped")).toHaveLength(reason === "Agent stopped" ? 1 : 0);
});

it("leaves the finished lead's read-only state in the header", async () => {
	const { state, view, connect } = fixture(undefined, { ...row, kind: "worker", taskLifecycle: "completed" });
	state.chat.controller = "stopped";
	render(view(connect(), { readOnlyHeader: true }));
	await screen.findByText("First reply");
	expect(screen.queryByText(/Read-only|Agent stopped/)).toBeNull();
	expect(screen.queryByRole("textbox")).toBeNull();
});

function holdPicker() {
	const picks: string[] = [];
	const original = window.aoDocuments;
	window.aoDocuments = { onmessage: null, postMessage: raw => picks.push(JSON.parse(raw).op) };
	onTestFinished(() => { window.aoDocuments = original; });
	return picks;
}

it("cancels only file preparation in the expanded reply and restores Queue", async () => {
	const { state, calls, view, connect } = fixture();
	state.chat.turns = [running];
	state.chat.controller = "busy";
	const picks = holdPicker();
	render(view(connect()));
	await screen.findByText("Working…");
	const grid = screen.getByTestId("lattice-loader");
	expect(grid.children).toHaveLength(16);
	expect(grid.querySelectorAll("[data-trail-step]")).toHaveLength(12);
	expect(grid).toHaveAttribute("aria-hidden", "true");
	fireEvent.click(button("More"));
	fireEvent.click(button("Expand reply"));
	text("Keep this");
	fireEvent.click(button("Attach files"));
	expect(screen.getByText("Preparing files…").querySelector(".chat-lattice")).toBeInTheDocument();
	expect(screen.queryByRole("button", { name: /Queue message|Send message/ })).toBeNull();
	fireEvent.click(button("Cancel file preparation"));
	await waitFor(() => expect(button("Queue message")).toBeEnabled());
	expect(screen.queryByText("Preparing files…")).toBeNull();
	expect(within(screen.getByRole("dialog")).getByRole("textbox")).toHaveValue("Keep this");
	expect(picks).toEqual(["pick", "cancel"]);
	expect(calls).toHaveLength(0);
});

it("keeps the receipt and draft when cancelling after dispatch, then reconciles history", async () => {
	const { state, calls, view, connect } = fixture();
	const client = connect();
	render(view(client));
	await screen.findByText("First reply");
	text("Check the crossing");
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls).toHaveLength(1));
	const { clientMessageId } = calls[0].args;
	expect(screen.queryByRole("button", { name: "Send message" })).toBeNull();
	fireEvent.click(button("Cancel submission"));
	await screen.findByText(/Delivery uncertain/);
	expect(state.saved).toContain(clientMessageId);
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Check the crossing");
	state.chat.messages.push(message(++state.chat.latestSequence, "Check the crossing", clientMessageId));
	act(() => client.invalidate());
	await screen.findByText("Message recorded");
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("");
	expect(calls.map(call => call.op)).toEqual(["sendSessionConversationMessage"]);
});

it("never releases a pending Send when local retry saves the quote and text", async () => {
	const { calls, view, connect } = fixture();
	const client = connect();
	const app = render(view(client));
	await screen.findByText("First reply");
	let rejectQuote!: () => void, saveText!: () => void;
	delayed.set("test", new Promise((_, reject) => { rejectQuote = reject; }));
	await act(async () => { fireEvent.click(button("Quote")); });
	delayed.set("test", new Promise(resolve => { saveText = resolve; }));
	await act(async () => { text("Wait for my tap"); });
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	fireEvent.click(button("Send message"));
	await act(async () => rejectQuote());
	expect(screen.getByText(/Your message was not sent/)).toBeVisible();
	expect(screen.queryByText("Submitting…")).toBeNull();
	expect(JSON.stringify(phone.get("test"))).not.toContain("First reply");
	delayed.delete("test");
	fireEvent.click(await screen.findByText("Retry save"));
	await act(async () => saveText());
	await waitFor(() => expect(screen.queryByText("Brief not saved")).toBeNull());
	expect(calls).toHaveLength(0);
	expect(JSON.stringify(phone.get("test"))).toContain("Wait for my tap");
	app.unmount();
	render(view(client));
	expect(await screen.findByLabelText(/^Message Codex · one/)).toHaveValue("Wait for my tap");
	fireEvent.click(screen.getByRole("button", { name: /^Quote · First reply/ }));
	expect(button("Remove quote")).toBeEnabled();
	fireEvent.click(button("Close Included in reply"));
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	expect(calls).toHaveLength(0);
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(calls[0].op).toBe("sendSessionConversationMessage");
	await act(async () => calls[0].respond(200, { duplicate: false, state: "accepted" }));
});

const screenshot = { id: "photo", name: "Screenshot_2026-12-30-22-21-32-65_fc7dae0525afffca7c529b7395a95e62.jpg",
	bytes: 802708, mimeType: "image/jpeg" };
const photoPath = ".ao/attachments/attachment-01.jpg";
function pickReplyFiles(files = [screenshot], ...more: (typeof files)[]) {
	const batches = [files, ...more];
	const selected = batches.flat();
	const documents: NativePort = { onmessage: null, postMessage(raw) {
		const msg = JSON.parse(raw);
		if (msg.op === "remove") return;
		const data = JSON.stringify({ ...msg, result: msg.op === "pick" ? batches.shift() : selected.find(f => f.id === msg.file) });
		queueMicrotask(() => documents.onmessage?.(new MessageEvent("message", { data })));
	} };
	window.aoDocuments = documents;
	onTestFinished(() => { delete window.aoDocuments; });
}

async function pendingPhotoReply(bound: boolean | undefined, paths = [photoPath]) {
	const { state, calls, view, connect } = fixture();
	pickReplyFiles(paths.map((_, i) => i ? { ...screenshot, id: "other" } : screenshot), [{ ...screenshot, id: "extra" }]);
	const client = connect();
	const app = render(view(client));
	await screen.findByText("First reply");
	text("Photo A");
	fireEvent.click(button("Attach files"));
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls[0]?.op).toBe("stageSessionAttachments"));
	await act(async () => calls[0].respond(201, { sessionId: row.id, paths, bound }));
	await waitFor(() => expect(calls[1]?.op).toBe("sendSessionConversationMessage"));
	const first = calls[1].args;
	expect(first.text).toBe(withAttachmentReferences("Photo A", paths));
	return { state, calls, view, connect, client, app, first };
}

it.each(["response", "history"])("retires only the confirmed upload after an in-flight edit (%s)", async confirmation => {
	const { state, calls, view, connect, client, app, first } = await pendingPhotoReply(true);
	text("Keep edit B");
	if (confirmation === "history") await act(async () => calls[1].respond(504, {}));
	state.chat.messages.push(message(++state.chat.latestSequence, first.text, first.clientMessageId));
	if (confirmation === "response") await act(async () => calls[1].respond(202, { duplicate: false }));
	else act(() => client.invalidate());
	await waitFor(() => expect(state.saved).not.toContain("intentId"));
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Keep edit B");
	app.unmount();
	client.close();
	render(view(connect()));
	expect(await screen.findByLabelText(/^Message Codex/)).toHaveValue("Keep edit B");
	expect(button(/^1 file/)).toBeEnabled();
	text("Photo A");
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	expect(calls).toHaveLength(2);
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls[2]?.op).toBe("stageSessionAttachments"));
	const secondPath = ".ao/attachments/attachment-second.jpg";
	await act(async () => calls[2].respond(201, { sessionId: row.id, paths: [secondPath], bound: true }));
	await waitFor(() => expect(calls[3]?.op).toBe("sendSessionConversationMessage"));
	const { clientMessageId } = calls[3].args;
	expect(clientMessageId).not.toBe(first.clientMessageId);
	expect(calls[2].args).toMatchObject({ ids: [screenshot.id], body: { clientMessageId, prompt: "Photo A" } });
	expect(calls[3].args.text).toBe(withAttachmentReferences("Photo A", [secondPath]));
	await act(async () => calls[3].respond(202, { duplicate: false }));
	expect(calls).toHaveLength(4);
	expect(phone.get("test")).toEqual({});
});

it("preserves a newer staged upload when history confirms an earlier edit", async () => {
	const { state, calls, client, first } = await pendingPhotoReply(true);
	await act(async () => calls[1].respond(504, {}));
	text("Photo B");
	fireEvent.click(button("Retry · Send message"));
	await waitFor(() => expect(calls[2]?.op).toBe("stageSessionAttachments"));
	const paths = [".ao/attachments/attachment-new.jpg"];
	state.full = true;
	await act(async () => calls[2].respond(201, { sessionId: row.id, paths, bound: true }));
	await screen.findByText(/Your message was not sent/);
	state.full = false;
	state.chat.messages.push(message(++state.chat.latestSequence, first.text, first.clientMessageId));
	act(() => client.invalidate());
	await screen.findByText("Message recorded");
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Photo B");
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls[3]?.op).toBe("sendSessionConversationMessage"));
	const { clientMessageId } = calls[3].args;
	expect(clientMessageId).not.toBe(first.clientMessageId);
	expect(calls[2].args).toMatchObject({ body: { clientMessageId, prompt: "Photo B" } });
	expect(calls[3].args.text).toBe(withAttachmentReferences("Photo B", paths));
	await act(async () => calls[3].respond(202, { duplicate: false }));
	expect(calls).toHaveLength(4);
});

it.each([
	{ bound: true, original: [photoPath] },
	{ bound: true, original: [photoPath, ".ao/attachments/attachment-other.jpg"] },
	{ bound: undefined, original: [photoPath] },
])("retries the exact pending footer after another selection fails to commit %j", async ({ bound, original }) => {
	const { state, calls, view, connect, client, app, first } = await pendingPhotoReply(bound, original);
	await act(async () => calls[1].respond(504, {}));
	await screen.findByText(/Delivery uncertain/);
	fireEvent.click(button("Attach files"));
	const count = original.length + 1;
	const selection = new RegExp("^" + count + " files");
	await screen.findByRole("button", { name: selection });
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls[2]?.op).toBe("stageSessionAttachments"));
	const paths = Array.from({ length: count }, (_, i) => ".ao/attachments/attachment-new-" + i + ".jpg");
	state.full = true;
	await act(async () => calls[2].respond(201, { sessionId: row.id, paths, bound }));
	await screen.findByText(/Your message was not sent/);
	state.full = false;
	fireEvent.click(button(selection));
	fireEvent.click(button(new RegExp("^Remove .* · " + count + " of " + count)));
	fireEvent.click(button("Close Included in reply"));
	await screen.findByRole("button", { name: new RegExp("^" + original.length + " file") });
	app.unmount();
	client.close();
	// The original message is outside the current host page. Only the
	// original ID and byte-for-byte footer can recover its receipt.
	state.chat = { ...snapshot(), messages: [message(3, "Later")], hasMoreBefore: true, oldestSequence: 3, latestSequence: 3 };
	render(view(connect()));
	await screen.findByText("Later");
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	expect(calls).toHaveLength(3);
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls).toHaveLength(4));
	expect(calls[3].op).toBe("sendSessionConversationMessage");
	expect(calls[3].args).toEqual(first);
	await act(async () => calls[3].respond(202, { duplicate: true }));
	expect(calls).toHaveLength(4);
	expect(phone.get("test")).toEqual({});
});

it.each(["draft", "checkpoint"])("retries a bound General Chat image only on another tap after a failed %s", async failure => {
	const { state, calls, view, connect } = fixture(undefined, { ...row, projectId: "" });
	pickReplyFiles();
	const client = connect();
	const app = render(view(client));
	fireEvent.click(await screen.findByRole("button", { name: "Attach files" }));
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	const checkpoint = vi.fn();
	state.checkpoint = checkpoint;
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls[0]?.op).toBe("stageSessionAttachments"));
	expect(calls[0].args).toMatchObject({ scope: { project: "", kind: "chat", draft: "reply" }, body: { prompt: "" } });
	if (failure === "draft") full.add("test");
	else state.full = true;
	await act(async () => calls[0].respond(201, { sessionId: row.id, paths: [photoPath], bound: true }));
	await screen.findByText(/Your message was not sent/);
	expect(checkpoint).toHaveBeenCalledTimes(failure === "draft" ? 0 : 1);
	if (failure === "draft") {
		full.delete("test");
		fireEvent.click(button("Retry save"));
		await waitFor(() => expect(screen.queryByText("Brief not saved")).toBeNull());
	}
	state.full = false;
	const key = Object.keys(phone.get("test")!).find(k => k.endsWith('"files"]'))!;
	const [{ bound }] = JSON.parse(phone.get("test")![key]);
	expect(bound).toBeTruthy();
	expect(calls[0].args).toMatchObject({ body: { clientMessageId: bound } });
	app.unmount();
	client.close();
	render(view(connect()));
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	expect(calls).toHaveLength(1);
	expect(screen.queryByText(/Previous attempt unconfirmed/)).toBeNull();
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls).toHaveLength(2));
	expect(calls[1]).toMatchObject({ op: "sendSessionConversationMessage",
		args: { clientMessageId: bound, text: withAttachmentReferences("", [photoPath]) } });
	expect(checkpoint).toHaveBeenCalledTimes(failure === "draft" ? 1 : 2);
	await act(async () => calls[1].respond(202, { duplicate: false, state: "running" }));
	expect(phone.get("test")).toEqual({});
});

it("saves the entire bound Queue selection before committing and keeps the pinned reply after reconnect", async () => {
	const { state, calls, view, connect } = fixture();
	state.chat.controller = "busy";
	state.chat.turns = [{ ...running, providerTurnId: "provider" }];
	state.chat.capabilities = ["steer"];
	const note = { id: "note", name: "report.md", mimeType: "text/markdown", bytes: 95 };
	const files = [screenshot, note, { ...screenshot, id: "second" }];
	const paths = [photoPath, ".ao/attachments/attachment-02.md", ".ao/attachments/attachment-03.jpg"];
	pickReplyFiles(files);
	const client = connect();
	const app = render(view(client));
	fireEvent.click(await screen.findByRole("button", { name: "Quote" }));
	text("Check these");
	fireEvent.click(button("Attach files"));
	await screen.findByText("Quote · 3 files");
	await waitFor(() => expect(button("Queue message")).toBeEnabled());
	const checkpoint = vi.fn();
	state.checkpoint = checkpoint;
	fireEvent.click(button("Queue message"));
	await waitFor(() => expect(calls[0]?.op).toBe("stageSessionAttachments"));
	expect(calls[0].args).toMatchObject({ ids: files.map(f => f.id), body: { prompt: "Check these" } });
	let release!: () => void;
	delayed.set("test", new Promise(resolve => { release = () => resolve(); }));
	await act(async () => calls[0].respond(201, { sessionId: row.id, paths, bound: true }));
	expect(checkpoint).not.toHaveBeenCalled();
	expect(calls).toHaveLength(1);
	await act(async () => release());
	await waitFor(() => expect(calls[1]?.op).toBe("sendSessionConversationMessage"));
	expect(checkpoint).toHaveBeenCalledTimes(1);
	const { clientMessageId } = calls[1].args;
	expect(calls[0].args).toMatchObject({ body: { clientMessageId } });
	const key = Object.keys(phone.get("test")!).find(k => k.endsWith('"files"]'))!;
	expect(JSON.parse(phone.get("test")![key])).toEqual(files.map((file, i) => ({ ...file, staged: paths[i], bound: clientMessageId })));
	expect(new Map(JSON.parse(state.saved).entries).get(key.replace('"files"]', '"intentId"]'))).toMatchObject({ id: clientMessageId });
	expect(calls[1].args).toMatchObject({ text: withAttachmentReferences("Check these", paths),
		excerpts: [{ messageId: "1", text: "First reply" }] });
	const queued = { ...message(2, calls[1].args.text, clientMessageId), turnId: "next" };
	state.chat.messages.push(queued);
	state.chat.latestSequence = 2;
	state.chat.turns.push({ id: "next", state: "queued", requestedAt: "", queuedPrompt: { messageId: queued.id, sequence: 2, revision: 1 } });
	await act(async () => calls[1].respond(202, { duplicate: false, state: "queued", turnId: "next" }));
	await screen.findByRole("button", { name: /^Show 1 queued message/ });
	client.close();
	app.unmount();
	render(view(connect()));
	expect(await screen.findByRole("button", { name: /^Show 1 queued message/ })).toBeEnabled();
	expect(button("Steer")).toBeEnabled();
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("");
	expect(phone.get("test")).toEqual({});
	expect(calls.map(c => c.op)).toEqual(["stageSessionAttachments", "sendSessionConversationMessage"]);
});

it("checkpoints one attached reply after item browsing and reconciles a lost acknowledgement by ID", async () => {
	const { state, calls, view, connect } = fixture();
	const path = photoPath;
	const prompt = "Check the crossing.";
	const other = JSON.stringify(["park", "two", "two", "chat/reply", "1", "draft"]);
	const untouched = JSON.stringify({ text: "Unrelated draft 🌊" });
	phone.set("test", { [other]: untouched });
	pickReplyFiles();
	// Leave less room for item state than the usual shared cache allows.
	const recovery = JSON.stringify(["park", "earlier", null, "item", "1", "recovery"]);
	const record = "x".repeat(115000);
	state.saved = busyWorkspace("test", [[recovery, record]]);
	const client = connect();
	const app = render(view(client));
	await screen.findByText("First reply");
	text(prompt);
	fireEvent.click(button("Attach files"));
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	let committed = "";
	state.checkpoint = () => { committed = state.saved; };
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls[0]?.op).toBe("stageSessionAttachments"));
	await act(async () => calls[0].respond(200, { sessionId: row.id, paths: [path], bound: true }));
	await waitFor(() => expect(calls[1]?.op).toBe("sendSessionConversationMessage"));
	const { clientMessageId, text: sent } = calls[1].args;
	expect(calls[0].args).toMatchObject({ body: { clientMessageId, prompt } });
	expect(sent).toBe(withAttachmentReferences(prompt, [path]));
	expect(committed.length).toBeLessThanOrEqual(workspaceLimit);
	const entries = new Map<string, unknown>(JSON.parse(committed).entries);
	expect(entries.get(recovery) === record).toBe(true);
	const intent = JSON.stringify(["park", JSON.stringify(["one", "now"]), "one", "chat/reply", JSON.stringify(["main", null]), "intentId"]);
	expect(entries.get(intent)).toMatchObject({ id: clientMessageId });
	const files = intent.replace("intentId", "files");
	expect(JSON.parse(phone.get("test")![files])).toEqual([{ ...screenshot, staged: path, bound: clientMessageId }]);
	expect(screen.queryByRole("alert")).toBeNull();
	act(() => client.close());
	app.unmount();
	const restored = connect();
	const next = render(view(restored));
	expect(await screen.findByLabelText(/^Message Codex/)).toHaveValue(prompt);
	expect(state.saved).toContain(clientMessageId);
	expect(JSON.parse(phone.get("test")![files])).toEqual([{ ...screenshot, staged: path, bound: clientMessageId }]);
	next.rerender(view());
	state.chat.messages.push(message(2, sent, clientMessageId));
	state.chat.latestSequence = 2;
	next.rerender(view(restored));
	await screen.findByText("Message recorded");
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("");
	expect(screen.getAllByText(prompt)).toHaveLength(1);
	expect(calls.map(call => call.op)).toEqual(["stageSessionAttachments", "sendSessionConversationMessage"]);
	expect(phone.get("test")).toEqual({ [other]: untouched });
});

it.each(["restore", "switch"])("reclaims another project's marks before sending directly from Chat on %s", async mode => {
	const { state, calls, view, connect, storage } = fixture();
	const destination = JSON.stringify(["", null, null, null, null, "destination"]);
	const marks = JSON.stringify(["lake", null, null, "inbox", null, "seen"]);
	const seen = Object.fromEntries(Array.from({ length: 32 }, (_, i) => ["notice-" + i, "seen"]));
	state.saved = nearLimit("test", [[destination, { id: mode === "restore" ? "park" : "lake" }], [marks, seen]]);
	function Switch() {
		const [, select] = useView({ project: "" }, "destination", { id: "lake" });
		return <button onClick={() => select({ id: "park" })}>Open Park</button>;
	}
	const chat = view(connect());
	if (mode === "switch") {
		const app = render(<Workspace handle="test" port={storage} initial={state.saved}><Switch /></Workspace>);
		fireEvent.click(button("Open Park"));
		app.rerender(chat);
	} else render(chat);
	await screen.findByText("First reply");
	text("Check the trail");
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls[0]?.op).toBe("sendSessionConversationMessage"));
	const saved = new Map(JSON.parse(state.saved).entries);
	expect(saved.get(destination)).toEqual({ id: "park" });
	expect(saved.has(marks)).toBe(false);
	expect(state.saved.length).toBeLessThanOrEqual(workspaceLimit);
	expect(state.saved).toContain(calls[0].args.clientMessageId);
	await act(async () => calls[0].respond(200, { duplicate: false, state: "accepted" }));
	expect(calls).toHaveLength(1);
});

it.each(["storage", "essential state"])("keeps Chat text when the request ID cannot be committed (%s)", async failure => {
	const { state, calls, view, connect } = fixture();
	const marks = JSON.stringify(["park", null, null, "inbox", null, "seen"]);
	const destination = JSON.stringify(["", null, null, null, null, "destination"]);
	const seen = Object.fromEntries(Array.from({ length: 32 }, (_, i) => ["notice-" + i, "seen"]));
	// The ID would fit only by dropping the active read marks.
	state.saved = failure === "storage" ? busyWorkspace("test") : nearLimit("test", [[destination, { id: "park" }], [marks, seen]]);
	state.checkpoint = vi.fn();
	const client = connect();
	const app = render(view(client));
	await screen.findByLabelText(/^Message Codex · one/);
	text("Still on the phone");
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	state.full = failure === "storage";
	fireEvent.click(button("Send message"));
	await screen.findByText(/Couldn’t save the request ID/);
	expect(state.checkpoint).toHaveBeenCalledTimes(failure === "storage" ? 1 : 0);
	if (failure === "essential state") expect(new Map(JSON.parse(state.saved).entries).get(marks)).toEqual(seen);
	expect(calls).toHaveLength(0);
	expect(state.saved).not.toContain("Still on the phone");
	app.unmount();
	render(view(client));
	expect(await screen.findByLabelText(/^Message Codex · one/)).toHaveValue("Still on the phone");
	expect(calls).toHaveLength(0);
});

it.each(["other project", "streaming", "branch", "gap"])("checks the original Send across a request ID checkpoint (%s)", async change => {
	const { state, calls, view, connect } = fixture();
	const client = connect();
	render(view(client));
	await screen.findByText("First reply");
	text("Keep this draft");
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	state.checkpoint = () => {
		if (change === "gap") {
			client.loseContinuity();
			client.reconciled(client.continuity);
		} else {
			if (change === "branch") state.chat.activeBranchId = "replacement";
			client.invalidate({ type: "session_updated", seq: "2", sessionId: row.id,
				projectId: change === "other project" ? "other" : "park" });
		}
	};
	fireEvent.click(button("Send message"));
	if (change === "branch" || change === "gap") {
		await screen.findByText(change === "gap" ? /verify this chat/ : /branch changed/);
		expect(state.saved).not.toContain("intentId");
		expect(calls).toHaveLength(0);
		expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Keep this draft");
	} else {
		await waitFor(() => expect(calls).toHaveLength(1));
		expect(calls[0]).toMatchObject({ op: "sendSessionConversationMessage", args: { sessionId: row.id, text: "Keep this draft" } });
		expect(state.saved).toContain(calls[0].args.clientMessageId);
		await act(async () => calls[0].respond(202, { duplicate: false }));
		expect(calls).toHaveLength(1);
	}
});

const progress = { type: "session_updated", seq: "1", projectId: "park", sessionId: row.id };

it.each([false, true])("keeps the quoted send across a live page and turn transition (initially busy %s)", async busy => {
	const { state, calls, view, connect } = fixture();
	const client = connect();
	function working(on: boolean) {
		state.chat.turns = on ? [running] : [];
		state.chat.controller = on ? "busy" : "ready";
	}
	working(busy);
	await act(async () => { render(view(client)); });
	fireEvent.click(await screen.findByRole("button", { name: "Quote" }));
	text("Check the crossing");
	const send = button(busy ? "Queue message" : "Send message");
	let release: (() => void) | undefined;
	state.holdPage = done => { release = done; };
	fireEvent.click(send);
	await waitFor(() => expect(release).toBeDefined());
	state.holdPage = undefined;
	working(!busy);
	state.chat.messages.push(message(++state.chat.latestSequence, "From Desktop", "desk"));
	act(() => { client.invalidate(progress); release!(); });
	await waitFor(() => expect(calls).toHaveLength(1));
	const { clientMessageId } = calls[0].args;
	expect(state.saved).toContain(clientMessageId);
	expect(calls[0]).toMatchObject({ op: "sendSessionConversationMessage", args: {
		sessionId: row.id, text: "Check the crossing", excerpts: [{ messageId: "1", revision: 1, text: "First reply" }],
	} });
	text("Newer input");
	const field = screen.getByLabelText<HTMLTextAreaElement>(/^Message Codex/);
	field.setSelectionRange(2, 4);
	await act(async () => calls[0].respond(202, { duplicate: false, state: busy ? "running" : "queued", turnId: "new" }));
	expect(field).toHaveValue("Newer input");
	expect([field.selectionStart, field.selectionEnd]).toEqual([2, 4]);
	expect(button(/^Quote · First reply/)).toBeVisible();
	expect(screen.getByRole("status")).toHaveTextContent(busy ? "Message accepted" : "Queued");
	expect(screen.queryByRole("alert")).toBeNull();
	expect(calls).toHaveLength(1);
});

it.each(["progress", "branch", "recipient", "access", "quote", "cancel", "interrupt", "approval", "steer"])(
	"rechecks the intended action behind four occupied slots (%s)", async change => {
		const { state, calls, view, connect } = pending(true);
		addQueue(state.chat);
		const client = connect();
		await act(async () => { render(view(client)); });
		fireEvent.click(await screen.findByRole("button", { name: "Quote" }));
		text("Stay here");
		let release: (() => void) | undefined;
		state.holdPage = done => { release = done; };
		if (change === "interrupt") {
			fireEvent.click(button("More"));
			fireEvent.click(button("Interrupt response"));
			fireEvent.click(button(/^Interrupt( response)?$/));
		} else if (change === "approval") {
			fireEvent.click(button("Allow once"));
			fireEvent.click(within(screen.getByRole("dialog")).getByText("Allow once"));
		} else if (change === "steer") fireEvent.click(button("Steer"));
		else fireEvent.click(button("Queue message"));
		await waitFor(() => expect(release).toBeDefined());
		state.holdPage = undefined;
		// The fourth read takes the preflight's slot before its continuation
		// can post the write. The real PairedClient owns the wait queue.
		const reads = Array.from({ length: 4 }, () => client.read("listProjects", {}));
		expect(calls).toHaveLength(3);
		await act(async () => release!());
		expect(calls.map(c => c.op)).toEqual(Array(4).fill("listProjects"));
		const slots = calls.splice(0);
		if (change === "branch") state.chat.activeBranchId = "new";
		if (change === "recipient") state.session = { ...row, createdAt: "replacement" };
		if (change === "access") state.session = { ...row, interactionState: "blocked" };
		if (change === "quote") state.chat.messages[0].revision++;
		if (change === "interrupt") state.chat.turns[0].id = "replacement";
		if (change === "approval") state.chat.activities[0].status = "resolved";
		if (change === "steer") state.chat.turns[1].queuedPrompt!.revision++;
		if (change === "cancel") {
			expect(screen.queryByRole("button", { name: "Queue message" })).toBeNull();
			fireEvent.click(button("Cancel submission"));
		}
		await act(async () => {
			client.invalidate(progress);
			for (const slot of slots) slot.respond(200, { projects: [] });
			await Promise.all(reads);
		});
		if (change === "progress") {
			expect(calls).toHaveLength(1);
			expect(calls[0].op).toBe("sendSessionConversationMessage");
			expect(state.saved).toContain(calls[0].args.clientMessageId);
			await act(async () => calls[0].respond(202, { duplicate: false, state: "queued" }));
			expect(screen.getByRole("status")).toHaveTextContent("3 queued");
			expect(screen.queryByRole("alert")).toBeNull();
			return;
		}
		const reasons: Record<string, RegExp> = { branch: /branch changed/, recipient: /recipient changed/, access: /your access/,
			quote: /quoted reply changed/, interrupt: /active turn changed/, approval: /Request changed or refused/,
			steer: /queue or running turn changed/ };
		if (change !== "cancel") expect(screen.getByText(reasons[change])).toBeVisible();
		expect(calls).toHaveLength(0);
		expect(state.saved).not.toMatch(/intentId|interruptPending|Receipt unconfirmed|promotion/);
		expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Stay here");
		expect(button(/^Quote · First reply/)).toBeVisible();
	});

it("coalesces taps and IME submit, preserves edits through a late acknowledgement and reconciles the desktop copy", async () => {
	const { state, calls, view, connect } = fixture();
	const client = connect();
	state.chat.turns = [running];
	state.chat.controller = "busy";
	const app = render(view(client));
	const field = await screen.findByLabelText(/^Message Codex · one/);
	fireEvent.click(button("More"));
	expect(screen.queryByRole("button", { name: "Steer current turn" })).toBeNull();
	fireEvent.click(button("Close More"));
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
	act(() => client.invalidate({ projectId: "park", sessionId: "other", type: "session_updated", seq: "1" }));
	expect(queue).toBeEnabled();
	act(() => { submit(); fireEvent.click(queue); submit(); });
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(calls[0]).toMatchObject({ op: "sendSessionConversationMessage", args: { sessionId: "one" } });
	const { clientMessageId, text: sent } = calls[0].args;
	expect(sent).toBe("First line\nSecond line");
	text("Keep this draft");
	await act(async () => calls[0].respond(202, { duplicate: false, state: "queued", turnId: "queued" }));
	expect(field).toHaveValue("Keep this draft");
	expect(screen.getByRole("status")).toHaveTextContent("Queued");
	expect(screen.getByText("Queued")).toBeVisible();
	expect(screen.queryByText("Steer")).toBeNull();
	state.chat.messages.push(message(2, "From Desktop", "desktop"), message(3, sent, clientMessageId));
	state.chat.latestSequence = 3;
	await screen.findByText("From Desktop");
	expect(screen.getAllByText(/First line/)).toHaveLength(1);
	expect(field).toHaveValue("Keep this draft");
	app.unmount();
});

it("keeps a lost acknowledgement visible after a rejected oversized quote", async () => {
	const { state, calls, view, connect } = fixture();
	state.chat.messages = [message(1, "x".repeat(24577))];
	const client = connect();
	const app = render(view(client));
	fireEvent.click(await screen.findByRole("button", { name: "Quote" }));
	expect(screen.getByText(/Select a shorter quote/)).toBeVisible();
	text("Send without quoting");
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls).toHaveLength(1));
	await act(async () => calls[0].respond(503, {}));
	expect(screen.getByRole("alert")).toHaveTextContent(/Delivery uncertain. Check the conversation before retrying/);
	act(() => client.close());
	app.unmount();
	render(view(connect()));
	fireEvent.click(await screen.findByRole("button", { name: "Quote" }));
	expect(screen.getByText(/Previous attempt unconfirmed. Check the host/)).toBeVisible();
	expect(screen.getByLabelText(/^Message Codex · one/)).toHaveValue("Send without quoting");
	expect(calls).toHaveLength(1);
});

it("reconciles the original ID when a 400 follows a durable enqueue", async () => {
	const { state, calls, view, connect } = fixture();
	const client = connect();
	const app = await act(async () => render(view(client)));
	text("Check the crossing");
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls).toHaveLength(1));
	const { clientMessageId } = calls[0].args;
	await act(async () => calls[0].respond(400, { code: "CHAT_CONFIG_OPTION_INVALID" }));
	expect(state.saved).toContain(clientMessageId);
	expect(screen.getByRole("alert")).toHaveTextContent("Delivery uncertain");
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Check the crossing");
	app.unmount();
	client.close();
	state.chat.messages.push(message(++state.chat.latestSequence, "Check the crossing", clientMessageId));
	render(view(connect()));
	await screen.findByText("Message recorded");
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("");
	expect(screen.getAllByText("Check the crossing")).toHaveLength(1);
	expect(state.saved).not.toContain("intentId");
	expect(calls.map(call => call.op)).toEqual(["sendSessionConversationMessage"]);
});

it.each(["fresh", "retry", "edited"])("keeps the reopened draft after a permission refusal (%s)", async kind => {
	const prior = kind !== "fresh";
	const { state, calls, view, connect } = fixture();
	const client = connect();
	const app = render(view(client));
	await screen.findByText("First reply");
	text("Check the crossing");
	if (prior) {
		await waitFor(() => expect(button("Send message")).toBeEnabled());
		fireEvent.click(button("Send message"));
		await waitFor(() => expect(calls).toHaveLength(1));
		await act(async () => calls[0].respond(504, {}));
	}
	app.unmount();
	client.close();
	render(view(connect()));
	expect(await screen.findByLabelText(/^Message Codex/)).toHaveValue("Check the crossing");
	const prompt = kind === "edited" ? "Check a different crossing" : "Check the crossing";
	if (kind === "edited") text(prompt);
	const send = button("Send message");
	await waitFor(() => expect(send).toBeEnabled());
	fireEvent.click(send);
	await waitFor(() => expect(calls).toHaveLength(prior ? 2 : 1));
	await act(async () => calls.at(-1)!.respond(409, { code: "CHAT_APPROVAL_UNCONFIRMED" }));
	expect(screen.getByRole("alert")).toHaveTextContent("Confirm permissions in Desktop");
	expect(screen.getByRole("alert")).not.toHaveTextContent("Delivery uncertain");
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue(prompt);
	if (prior) {
		if (kind === "edited") expect(state.saved).not.toContain(calls[1].args.clientMessageId);
		else expect(calls[1].args.clientMessageId).toBe(calls[0].args.clientMessageId);
		expect(state.saved).toContain(calls[0].args.clientMessageId);
	} else expect(state.saved).not.toContain("intentId");
});

it("reuses an ambiguous message ID on manual retry but clears a known intake refusal", async () => {
	const { state, calls, view, connect } = fixture();
	await act(async () => { render(view(connect())); });
	text("Send once");
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls).toHaveLength(1));
	await act(async () => calls[0].respond(400, { code: "CHAT_CONFIG_OPTION_INVALID" }));
	fireEvent.click(button("Retry · Send message"));
	await waitFor(() => expect(calls).toHaveLength(2));
	expect(calls[1].args).toEqual(calls[0].args);
	await act(async () => calls[1].respond(202, { duplicate: true }));
	expect(state.saved).not.toContain("intentId");
	text("New reply");
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls).toHaveLength(3));
	await act(async () => calls[2].respond(409, { code: "TASK_AGENT_READ_ONLY" }));
	expect(screen.getByRole("alert")).toHaveTextContent("read-only");
	expect(state.saved).not.toContain("intentId");
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("New reply");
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
	expect(await screen.findByLabelText(/^Message Codex · one/)).toHaveValue("North");
	fireEvent.click(screen.getByRole("button", { name: /^Quote · First reply/ }));
	expect(button("Remove quote")).toBeEnabled();
	fireEvent.click(button("Close Included in reply"));
	expect(calls).toHaveLength(1);
	next.rerender(view());
	expect(button("Send message")).toBeDisabled();
	state.chat.messages.push(message(2, "North", calls[0].args.clientMessageId));
	state.chat.latestSequence = 2;
	next.rerender(view(restored));
	await screen.findByText("Message recorded");
	expect(screen.getByLabelText(/^Message Codex · one/)).toHaveValue("");
	expect(screen.queryByRole("button", { name: "Remove quote" })).toBeNull();
	expect(screen.getAllByText("North")).toHaveLength(1);
	expect(calls).toHaveLength(1);
});

it("sends the rendered excerpt when tapping Quote without selecting text", async () => {
	const { state, calls, view, connect } = fixture();
	state.chat.turns = [{ ...running, state: "completed" }];
	state.chat.messages = [{ ...message(1, "Use **bold** text"), turnId: running.id }];
	render(view(connect()));
	await screen.findByText("bold");
	window.getSelection()?.removeAllRanges();
	fireEvent.click(button("Quote"));
	text("How?");
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(calls[0].args).toMatchObject({
		excerpts: [{ conversationId: "main", messageId: "1", revision: 1, text: "Use bold text" }],
	});
	await act(async () => calls[0].respond(202, { duplicate: false, state: "running" }));
});

async function upgraded(migrated = false, attached = false) {
	const f = fixture();
	const version = JSON.stringify(["main", null]);
	const instance = JSON.stringify(["one", "now"]);
	const scope = { project: "park", owner: "one", instance, kind: "chat", draft: "reply", version };
	const key = (name: string) => JSON.stringify(["park", instance, "one", "chat/reply", version, name]);
	const files = attached ? [{ name: "map.png", path: "map.png", bytes: 52, mimeType: "image/png" }] : [];
	const hash = await digest(JSON.stringify([scope, "Go north", "", "planning", "", files.map(f => f.path)]));
	const draft = { text: "Go north", start: 0, end: 0, top: 0, direction: "none" };
	if (migrated) phone.set("test", { [key("draft")]: JSON.stringify(draft) });
	f.state.saved = JSON.stringify({ v: 1, handle: "test", entries: [
		[key("intentId"), { id: "old", hash, steer: true }],
		...(migrated ? [] : [[key("draft"), draft]]),
		...(attached ? [[key("files"), files]] : []),
	] });
	f.state.chat.turns = [running];
	f.state.chat.capabilities = ["steer"];
	return f;
}

it("keeps guidance recovery out of an active file pick", async () => {
	const { calls, view, connect } = await upgraded();
	const picks = holdPicker();
	render(view(connect()));
	await screen.findByText("First reply");
	fireEvent.click(button("Attach files"));
	const check = button("Check guidance receipt");
	fireEvent.click(check);
	expect(check).toBeDisabled();
	expect(button("Cancel file preparation")).toBeEnabled();
	fireEvent.click(button("Cancel file preparation"));
	await waitFor(() => expect(button("Check guidance receipt")).toBeEnabled());
	expect(picks).toEqual(["pick", "cancel"]);
	expect(calls).toHaveLength(0);
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Go north");
	fireEvent.click(button("Check guidance receipt"));
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(calls[0].args).toMatchObject({ clientMessageId: "old", recoverOnly: true });
	expect(button("Attach files")).toBeDisabled();
	fireEvent.click(button("Cancel submission"));
	await screen.findByText(/Previous attempt unconfirmed/);
});

const guardRefusals = [
	{ status: 409, code: "TASK_AGENT_READ_ONLY" },
	{ status: 503, code: "UPDATE_IN_PROGRESS" },
];

it.each([
	...guardRefusals, { status: 503, code: "CHAT_CONTROLLER_NOT_READY" },
])("keeps uncertain guidance receipt-only when lookup returns $code", async ({ status, code }) => {
	const { calls, view, connect } = await upgraded();
	const client = connect();
	render(view(client));
	await screen.findByText("First reply");
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Go north");
	fireEvent.click(button("More"));
	expect(screen.queryByText("Steer current turn")).toBeNull();
	expect(screen.queryByText("Discard phone copy")).toBeNull();
	fireEvent.click(button("Close More"));
	fireEvent.click(button("Check guidance receipt"));
	await waitFor(() => expect(calls).toHaveLength(1));
	await act(async () => calls[0].respond(409, { code: "CHAT_STEER_UNCERTAIN" }));
	expect(button("Queue message")).toBeDisabled();
	expect(screen.getByRole("alert")).toHaveTextContent(/uncertain/);
	fireEvent.click(button("Check guidance receipt"));
	await waitFor(() => expect(calls).toHaveLength(2));
	expect(calls.map(c => c.op)).toEqual(["steerSessionConversationTurn", "steerSessionConversationTurn"]);
	expect(calls[0].args).toEqual({ sessionId: "one", text: "", clientMessageId: "old", recoverOnly: true });
	expect(calls[1].args).toEqual({ sessionId: row.id, clientMessageId: calls[0].args.clientMessageId, text: "", recoverOnly: true });
	await act(async () => calls[1].respond(status, { code }));
	expect(button("Queue message")).toBeDisabled();
	fireEvent.click(button("Check guidance receipt"));
	await waitFor(() => expect(calls).toHaveLength(3));
	expect(calls[2].args).toEqual(calls[1].args);
	await act(async () => calls[2].respond(202, { providerTurnId: "live" }));
	expect(screen.getByLabelText(/^Message Codex · one/)).toHaveValue("");
});

it("refuses a replaced turn between interrupt confirmation and dispatch", async () => {
	const { state, calls, view, connect } = fixture();
	state.chat.turns = [running];
	render(view(connect()));
	await screen.findByText("First reply");
	fireEvent.click(button("More"));
	fireEvent.click(button("Interrupt response"));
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
	expect(screen.queryByText("One result")).toBeNull();
	fireEvent.click(button(/^1 step/));
	fireEvent.click(button("Check"));
	expect(screen.queryByText("One result")).toBeNull();
	fireEvent.click(button("Read full output"));
	expect(screen.getByText("One result")).toBeVisible();
	expect(document.querySelector("img, a")).toBeNull();
	text("Private");
	app.rerender(view());
	state.chat = snapshot("other");
	app.rerender(view(client));
	await waitFor(() => expect(screen.getByLabelText(/^Message Codex · one/)).toHaveValue(""));
	app.rerender(view());
	state.chat = snapshot();
	app.rerender(view(client));
	await waitFor(() => expect(screen.getByLabelText(/^Message Codex · one/)).toHaveValue("Private"));
});

it("shows queued sources and their guidance once each after a steer batch", async () => {
	const { state, view, connect } = fixture();
	const queued = { ...message(2, "Queued A\n\nAttached files (read these files in the workspace):\n- .ao/attachments/attachment-a.md", "desk"), turnId: "a" };
	state.chat.messages.push(queued, queued);
	state.chat.activities = [{ id: "b", kind: "activity", activityKind: "command", status: "completed",
		sequence: 3, revision: 1, createdAt: "", summary: "Steered", content: [{ type: "image", name: "north.png" }], detail: { event: "steer", text: "Guidance B" } }];
	state.chat.batchedDeliveries = [{ turnId: "a", deliveredWithTurnId: "live", steerActivityId: "b" }];
	render(view(connect()));
	await screen.findByText("Guidance B");
	fireEvent.click(screen.getByText("1 image"));
	expect(screen.getByText("north.png")).toBeVisible();
	expect(screen.getByText(/Preview unavailable/)).toBeVisible();
	expect(screen.getAllByRole("article").map(el => el.dataset.anchor)).toEqual(["1", "2", "b"]);
	expect(screen.getByText(/Queued A/)).toBeVisible();
	expect(screen.getByText(/attachment-a.md/)).toBeVisible();
});

it("warns about queued messages from other clients even when none are visible", async () => {
	const { state, view, connect } = fixture();
	state.chat.turns = [running];
	state.chat.capabilities = ["steer"];
	render(view(connect()));
	await screen.findByText("First reply");
	text("Change direction");
	fireEvent.click(button("More"));
	expect(screen.queryByText("Steer current turn")).toBeNull();
	expect(screen.queryByText("Steer")).toBeNull();
	fireEvent.click(button(/^Interrupt( response)?$/));
	expect(screen.getByRole("dialog")).toHaveTextContent(/cancel.*queued.*Desktop/i);
});

it("only quotes settled responses from completed, retained turns or outside a turn", async () => {
	const { state, view, connect } = fixture();
	state.chat.turns = [running, { ...running, id: "done", state: "completed" },
		{ ...running, id: "stopped", state: "interrupted" }, { ...running, id: "gone", state: "completed", rolledBack: true }];
	for (const turnId of ["live", "done", "stopped", "gone", "missing"])
		state.chat.messages.push({ ...message(state.chat.messages.length + 1, turnId), turnId });
	state.chat.messages.push({ ...message(7, "Partial"), streaming: true });
	render(view(connect()));
	await screen.findByText("Partial");
	expect(screen.getAllByRole("button", { name: "Quote" }).map(el => el.closest("article")?.dataset.anchor)).toEqual(["1", "3"]);
});

it.each(["preflight", "host"])("keeps the draft when %s detects a stale quote", async stage => {
	const { state, calls, view, connect } = fixture();
	const client = connect();
	render(view(client));
	await screen.findByText("First reply");
	fireEvent.click(button("Quote"));
	text("With quote");
	if (stage === "preflight") state.chat.messages[0].revision++;
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	fireEvent.click(button("Send message"));
	if (stage === "host") {
		await waitFor(() => expect(calls).toHaveLength(1));
		await act(async () => calls[0].respond(409, { code: "CHAT_EXCERPT_STALE" }));
	}
	await screen.findByText(/Remove the quote/);
	expect(calls).toHaveLength(stage === "host" ? 1 : 0);
	expect(screen.getByLabelText(/^Message Codex · one/)).toHaveValue("With quote");
	fireEvent.click(screen.getByRole("button", { name: /^Quote · First reply/ }));
	fireEvent.click(button("Remove quote"));
	expect(button("Retry · Send message")).toBeEnabled();
});

it.each(["edited", "closed", "stopped"])("verifies a restored quote on an older page (%s)", async change => {
	const { state, calls, view, connect } = fixture();
	const client = connect();
	const app = await act(async () => render(view(client)));
	fireEvent.click(button("Quote"));
	text("My answer");
	app.unmount();
	state.page = state.chat;
	if (change === "closed") state.page.threadState = { status: "closed" };
	else if (change === "stopped") state.page.controller = "stopped";
	else state.page.messages[0].revision++;
	state.chat = { ...snapshot(), oldestSequence: 13, latestSequence: 13, hasMoreBefore: true,
		messages: [message(13, "New reply")] };
	state.earlier = vi.fn(() => state.page!);
	await act(async () => { render(view(client)); });
	fireEvent.click(button("Send message"));
	await screen.findByText(change === "edited" ? /quoted reply changed/ : /isn’t accepting messages/);
	expect(state.earlier).toHaveBeenCalledWith(2, 12);
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("My answer");
	expect(calls).toHaveLength(0);
	expect(state.saved).not.toContain("intentId");
});

it("retains the edited draft after recovering a pre-upgrade guidance receipt", async () => {
	const { calls, view, connect } = await upgraded();
	const client = connect();
	render(view(client));
	await screen.findByText("First reply");
	text("Go west");
	fireEvent.click(button("Check guidance receipt"));
	await waitFor(() => expect(calls).toHaveLength(1));
	await act(async () => calls[0].respond(202, { providerTurnId: "live" }));
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Go west");
	expect(screen.queryByText("Check guidance receipt")).toBeNull();
	expect(button("Queue message")).toBeEnabled();
});

it.each(["failure", "disconnect", "successor"])("rechecks an interrupt on reconnect without replay after %s", async outcome => {
	const { state, calls, view, connect } = fixture();
	state.chat.turns = [running];
	const client = connect();
	const app = render(view(client));
	await screen.findByText("First reply");
	text("Continue");
	fireEvent.click(button("More"));
	fireEvent.click(button("Interrupt response"));
	fireEvent.click(screen.getAllByText("Interrupt").at(-1)!);
	await waitFor(() => expect(calls).toHaveLength(1));
	if (outcome !== "disconnect") await act(async () => calls[0].respond(500, {}));
	act(() => client.close());
	app.unmount();
	const restored = connect();
	render(view(restored));
	await screen.findByText("First reply");
	expect(calls).toHaveLength(1);
	fireEvent.click(button("More"));
	fireEvent.click(button("Retry interrupt"));
	if (outcome === "successor") state.chat.turns = [{ ...running, id: "replacement" }];
	fireEvent.click(button(/^Interrupt( response)?$/));
	if (outcome === "successor") {
		await screen.findByText(/active turn changed/);
		expect(calls).toHaveLength(1);
		return;
	}
	await waitFor(() => expect(calls).toHaveLength(2));
	expect(calls.map(c => c.op)).toEqual(Array(2).fill("interruptSessionConversationTurn"));
	state.chat.turns = [{ ...running, state: "interrupted" }];
	await act(async () => calls[1].respond(204, {}));
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	expect(screen.getByLabelText(/^Message Codex · one/)).toHaveValue("Continue");
});

it("offers an earlier task draft for manual copying without adopting its delivery or files", async () => {
	const { state, view, connect, calls } = fixture();
	const key = (field: string) => JSON.stringify([row.projectId, JSON.stringify([row.id, row.createdAt]), row.id, "chat/reply", "1", field]);
	state.saved = JSON.stringify({ v: 1, handle: "test", entries: [
		[key("draft"), { text: "Earlier notes" }], [key("files"), [{ name: "survey.txt", id: "file" }]],
		[key("intentId"), { id: "old", hash: "old" }],
	] });
	render(view(connect()));
	await screen.findByText("First reply");
	fireEvent.click(button("View earlier phone draft"));
	expect(screen.getByLabelText("Select to copy")).toHaveValue("Earlier notes");
	expect(screen.getByLabelText("Select to copy")).toHaveAttribute("readonly");
	expect(screen.getByText(/survey.txt/)).toBeVisible();
	expect(screen.getByLabelText(/^Message Codex · one/)).toHaveValue("");
	expect(button("Send message")).toBeDisabled();
	expect(screen.queryByText(/Previous attempt/)).toBeNull();
	expect(calls).toHaveLength(0);
});

const form = {
	inputMode: "form", message: "Which routes?",
	schema: { type: "object", required: ["path", "tracks", "note"], properties: {
		path: { type: "string", title: "Direction", oneOf: [{ const: "N", title: "North" }, { const: "S", title: "South" }] },
		tracks: { type: "array", title: "Routes", items: { anyOf: [{ const: "Coast" }, { const: "Ridge" }] } },
		note: { type: "string", title: "Instructions" },
	} },
};
const permission = { commandScopeComplete: true, method: "item/commandExecution/requestApproval", rawCommand: "sh -c 'make check'", cwd: "/work/trails",
	decisions: [{ id: "decline", kind: "reject_once" }, { id: "acceptForSession", kind: "allow_always" },
		{ id: "accept", kind: "allow_once" }] };
function pending(approval = false) {
	const f = fixture();
	f.state.chat.turns = [running];
	f.state.chat.controller = "busy";
	f.state.chat.activities = [{ id: "first", requestId: "req", revision: 3, turnId: "live", kind: "activity", status: "pending",
		activityKind: approval ? "approval" : "user_input", sequence: 2, summary: "Request", createdAt: "",
		detail: approval ? permission : form }];
	f.state.chat.latestSequence = 2;
	return f;
}
function answer() {
	const show = screen.queryByText("Choose answer");
	if (show) fireEvent.click(show);
	fireEvent.click(screen.getByLabelText("North"));
	fireEvent.click(screen.getByLabelText("Coast"));
	fireEvent.click(screen.getByLabelText("Ridge"));
	fireEvent.change(screen.getByLabelText("Instructions"), { target: { value: "Save both" } });
	fireEvent.click(button("Review answer"));
	expect(screen.getByRole("dialog")).toHaveTextContent("North");
	expect(screen.getByRole("dialog")).toHaveTextContent("Save both");
}

it("validates structured answers, guards duplicate submission and retains lost receipts across recreation", async () => {
	const { view, calls, state, connect } = pending();
	const first = connect();
	const app = render(view(first));
	fireEvent.click(await screen.findByText("Choose answer"));
	fireEvent.click(button("Review answer"));
	expect(screen.getByRole("alert")).toHaveTextContent("Instructions is required");
	answer();
	expect(calls).toHaveLength(0);
	const submit = button("Send answer");
	act(() => { fireEvent.click(submit); fireEvent.click(submit); });
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(calls[0].args).toEqual({ sessionId: "one", requestId: "req", expected: {
		activityId: "first", revision: 3, conversationId: "main" }, content: { path: "N", tracks: ["Coast", "Ridge"], note: "Save both" } });
	act(() => first.close());
	app.unmount();
	const next = connect();
	const restored = render(view(next));
	await screen.findByText(/Receipt unconfirmed/);
	expect(button("Review answer")).toBeDisabled();
	expect(screen.queryByText("Send answer")).toBeNull();
	expect(screen.getByLabelText("Instructions")).toHaveValue("Save both");
	state.chat.activities[0].status = "resolved";
	state.chat.activities[0].detail = { ...form, resolvedBy: "provider" };
	restored.rerender(view());
	restored.rerender(view(next));
	fireEvent.click(await screen.findByText("1 step"));
	fireEvent.click(button(/^Question · Resolved/));
	fireEvent.click(button("Decision source"));
	expect(screen.getByText("provider")).toBeVisible();
	expect((screen.getByLabelText("Select to copy") as HTMLTextAreaElement).value).toContain("Save both");
	expect(calls).toHaveLength(1);
});

it.each(["refresh", "restore"])("retires only settled receipts under collapsed steps on %s", async update => {
	// The step count renders before useAnswers clears settled receipts in its effect.
	const refresh = controlConversationRefresh();
	const { view, calls, state, connect } = pending();
	const request = state.chat.activities[0];
	const approval = { ...request, id: "second", sequence: 3, requestId: "permit", activityKind: "approval" as const, detail: permission };
	state.chat.activities.push(approval);
	state.chat.latestSequence = 3;
	const client = connect();
	const app = render(view(client));
	await act(() => vi.advanceTimersByTimeAsync(0));
	answer();
	await act(async () => { fireEvent.click(button("Send answer")); });
	expect(calls[0]?.op).toBe("resolveSessionConversationInput");
	await act(async () => calls[0].respond(504, {}));
	fireEvent.click(button("Allow once"));
	await act(async () => { fireEvent.click(within(screen.getByRole("dialog")).getByText("Allow once")); });
	expect(calls[1]?.op).toBe("resolveSessionConversationApproval");
	await act(async () => calls[1].respond(504, {}));
	const receipts = () => JSON.parse(state.saved).entries.flatMap(([key]: [string]) => {
		if (!key.startsWith("[")) return [];
		const [, , , form, version] = JSON.parse(key);
		return form === "receipt" ? [version] : [];
	});
	expect(receipts()).toEqual(["first", "second"]);
	request.status = "resolved";
	request.revision++;
	let next = client;
	if (update === "restore") {
		act(() => client.close());
		app.unmount();
		next = connect();
		await act(async () => { render(view(next)); });
	} else {
		act(() => client.invalidate());
		await refresh();
	}
	expect(button(/^1 step.*Question · Resolved/)).toHaveAttribute("aria-expanded", "false");
	expect(receipts()).toEqual(["second"]);
	expect(button("Allow once")).toBeDisabled();
	expect((screen.getByLabelText("Select to copy") as HTMLTextAreaElement).value).toContain("Save both");
	approval.status = "resolved";
	approval.revision++;
	act(() => next.invalidate());
	await refresh();
	expect(button(/^2 steps/)).toHaveAttribute("aria-expanded", "false");
	expect(receipts()).toEqual([]);
	expect(calls).toHaveLength(2);
});

it("bounds restored answer disclosures without losing the open question or its draft", async () => {
	const { view, state, connect } = pending();
	const entries = Array.from({ length: 600 }, (_, i) => [
		JSON.stringify(["park", "lead", "agent", "questions", "earlier-" + i, "answerOpen"]), true,
	]);
	state.saved = JSON.stringify({ v: 1, handle: "test", entries });
	const client = connect();
	const app = render(view(client));
	fireEvent.click(await screen.findByText("Choose answer"));
	fireEvent.change(await screen.findByLabelText("Instructions"), { target: { value: "Keep this draft" } });
	await waitFor(() => expect(JSON.stringify(phone.get("test"))).toContain("Keep this draft"));
	expect(state.saved).not.toContain("earlier-0");
	expect(state.saved.length).toBeLessThan(workspaceLimit / 3);
	app.unmount();
	render(view(client));
	expect(await screen.findByLabelText("Instructions")).toHaveValue("Keep this draft");
});

it.each(["cancel", "decline"])("keeps a resolved question's %s action without answer content", async action => {
	const { state, view, connect } = pending();
	Object.assign(state.chat.activities[0], { status: "resolved", detail: { ...form, action } });
	render(view(connect()));
	fireEvent.click(await screen.findByText("1 step"));
	fireEvent.click(button(/^Question · Resolved/));
	fireEvent.click(button("Decision"));
	expect(screen.getByText(action)).toBeVisible();
	expect(screen.queryByText("Response")).toBeNull();
});

// A refreshed revision remounts the question and clears its transient
// rejection. Observe the preflight and the scheduled refresh separately.
function controlConversationRefresh() {
	vi.useFakeTimers();
	onTestFinished(() => { vi.useRealTimers(); });
	return () => act(() => vi.advanceTimersByTimeAsync(600));
}

it("isolates a replacement request, even when Desktop wins during preflight", async () => {
	const refresh = controlConversationRefresh();
	const { view, calls, state, connect } = pending();
	const client = connect();
	const app = render(view(client));
	await act(() => vi.advanceTimersByTimeAsync(0));
	answer();
	state.chat.activities[0] = { ...state.chat.activities[0], id: "second", requestId: "next" };
	await act(async () => { fireEvent.click(button("Send answer")); });
	expect(screen.getByRole("alert")).toHaveTextContent("Request changed or refused");
	await refresh();
	expect(screen.getByText(/Earlier answer/)).toBeVisible();
	fireEvent.click(button("Choose answer"));
	expect(screen.getByLabelText("Instructions")).toHaveValue("");
	expect(screen.getByLabelText("North")).not.toBeChecked();
	app.rerender(view());
	expect(button("Review answer")).toBeDisabled();
	expect(screen.queryByText("Send answer")).toBeNull();
	expect(calls).toHaveLength(0);
});

it.each([["Allow once", "accept"], ["Deny", "decline"]])("reviews the exact scope before %s and retains capability errors", async (label, decisionId) => {
	const { view, connect, calls } = pending(true);
	render(view(connect()));
	await screen.findByText(permission.rawCommand);
	expect(screen.queryByText("acceptForSession")).toBeNull();
	fireEvent.click(button(label));
	expect(screen.getByRole("dialog")).toHaveTextContent("/work/trails");
	expect(calls).toHaveLength(0);
	fireEvent.click(screen.getAllByRole("button", { name: label }).at(-1)!);
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(calls[0].op).toBe("resolveSessionConversationApproval");
	expect(calls[0].args).toMatchObject({ decisionId, requestId: "req" });
	await act(async () => calls[0].respond(501, {}));
	await screen.findByText(/Host can’t resolve/);
});

it.each([{ commandScopeComplete: undefined }, { cwd: "" }, { cwd: "/work/a\tb" }, { cwd: "/work/a\nb" }, { method: "item/fileChange/requestApproval" }, { truncated: true },
	{ decisions: [{ id: "accept", kind: "allow_always" }] }])("leaves ambiguous approvals pending", async patch => {
	const { view, state, connect, calls } = pending(true);
	state.chat.activities[0].detail = { ...permission, ...patch };
	render(view(connect()));
	await screen.findByText(/incomplete scope/);
	expect(screen.queryByText("Allow once")).toBeNull();
	expect(screen.queryByText("Deny")).toBeNull();
	expect(calls).toHaveLength(0);
});

it("keeps a permission review opened as soon as the request appears", async () => {
	const { view, connect, calls } = pending(true);
	let opened = false;
	// Tap in the commit that first exposes the action, before passive effects run.
	await act(async () => {
		render(<Profiler id="request" onRender={() => {
			if (opened) return;
			const allow = screen.queryByRole("button", { name: "Allow once" });
			if (!allow) return;
			opened = true;
			allow.click();
		}}>{view(connect())}</Profiler>);
	});
	expect(screen.getByRole("dialog")).toHaveTextContent("/work/trails");
	expect(calls).toHaveLength(0);
});

it("cancels permission review on disconnect and does not submit offline", async () => {
	const { view, connect, calls } = pending(true);
	const client = connect();
	const app = render(view(client));
	fireEvent.click(await screen.findByText("Allow once"));
	act(() => client.invalidate());
	expect(screen.getByRole("dialog")).toBeVisible();
	act(() => client.close());
	expect(screen.queryByRole("dialog")).toBeNull();
	app.rerender(view());
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(button("Deny")).toBeDisabled();
	fireEvent.click(button("Deny"));
	expect(calls).toHaveLength(0);
	app.rerender(view(connect()));
	await waitFor(() => expect(button("Deny")).toBeEnabled());
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(calls).toHaveLength(0);
});

it.each([true, false])("rechecks a paged-out question at its sequence and compares the revision (unchanged %s)", async same => {
	const refresh = controlConversationRefresh();
	const { view, calls, state, connect } = pending();
	state.page = structuredClone(state.chat);
	state.chat.messages.push(message(3, "First queued", "q3"));
	state.chat.latestSequence = 3;
	await act(async () => { render(view(connect())); });
	answer();
	if (!same) state.page.activities[0].revision++;
	state.chat = { ...state.chat, activities: [], latestSequence: 15, oldestSequence: 4, hasMoreBefore: true,
		messages: Array.from({ length: 12 }, (_, i) => message(i + 4, "Queued " + i, "q" + i)) };
	await act(async () => { fireEvent.click(button("Send answer")); });
	if (same) {
		expect(calls).toHaveLength(1);
		expect(calls[0].op).toBe("resolveSessionConversationInput");
		state.page.activities[0].status = "resolved";
		state.page.activities[0].revision++;
		await act(async () => calls[0].respond(204, {}));
		await refresh();
		expect(button(/^1 step.*Question · Resolved/)).toBeVisible();
		expect(screen.queryByText("Send answer")).toBeNull();
	} else {
		expect(screen.getByRole("alert")).toHaveTextContent("Request changed or refused");
		await refresh();
		expect(screen.getByText(/Earlier answer/)).toBeVisible();
		expect((screen.getByLabelText("Select to copy") as HTMLTextAreaElement).value).toContain("Save both");
		fireEvent.click(button("Choose answer"));
		expect(screen.getByLabelText("Instructions")).toHaveValue("");
		expect(calls).toHaveLength(0);
	}
});

it("preserves distinct ACP one-time option wording through confirmation", async () => {
	const { view, calls, state, connect } = pending(true);
	state.chat.activities[0].detail = { protocol: "acp", toolKind: "execute", input: { command: "pwd", cwd: "/work" },
		decisions: [{ kind: "allow_once", id: "a", label: "Run isolated" }, { kind: "allow_once", id: "b", label: "Run with network" }] };
	render(view(connect()));
	await screen.findByText(/Allow once · Run isolated/);
	fireEvent.click(button("Allow once · Run with network"));
	expect(screen.getByRole("dialog")).toHaveTextContent("Allow once · Run with network");
	fireEvent.click(screen.getAllByRole("button", { name: "Allow once · Run with network" }).at(-1)!);
	await waitFor(() => expect(calls[0]?.args).toMatchObject({ decisionId: "b" }));
	await act(async () => calls[0].respond(204, {}));
});

it("keeps the same permission review through an unrelated change but drops it on replacement", async () => {
	const { view, calls, state, connect } = pending(true);
	const client = connect();
	render(view(client));
	await waitFor(() => expect(button("Allow once")).toBeEnabled());
	fireEvent.click(button("Allow once"));
	const dialog = screen.getByRole("dialog");
	const confirm = within(dialog).getByRole("button", { name: "Allow once" });
	act(() => client.invalidate({ projectId: "elsewhere", sessionId: "other", type: "session_updated", seq: "1" }));
	expect(screen.getByRole("dialog")).toBe(dialog);
	expect(confirm).toBeEnabled();
	state.chat.activities[0].revision++;
	act(() => client.invalidate());
	await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull(), { timeout: 2500 });
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(calls).toHaveLength(0);
});

it.each([false, true])("blocks a pending request during an unconfirmed interrupt (permission %s)", async approval => {
	const { view, connect, calls, state } = pending(approval);
	const client = connect();
	render(view(client));
	await screen.findByText("First reply");
	text("Keep this reply");
	fireEvent.click(button("More"));
	fireEvent.click(button("Interrupt response"));
	fireEvent.click(button(/^Interrupt( response)?$/));
	await waitFor(() => expect(calls).toHaveLength(1));
	await act(async () => calls[0].respond(500, {}));
	expect(screen.getByText(/Interrupt unconfirmed. Review the turn in More/)).toBeVisible();
	state.sessionStatus = 500;
	fireEvent.click(button("More"));
	fireEvent.click(button("Retry interrupt"));
	await act(async () => { fireEvent.click(button(/^Interrupt( response)?$/)); });
	expect(screen.getByText(/Interrupt unconfirmed. Review the turn in More/)).toBeVisible();
	expect(state.saved).toContain("interruptPending");
	if (!approval) fireEvent.click(button("Choose answer"));
	expect(button(approval ? "Allow once" : "Review answer")).toBeDisabled();
	expect(button("Queue message")).toBeDisabled();
	fireEvent.keyDown(screen.getByLabelText(/^Message Codex/), { key: "Enter", ctrlKey: true });
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Keep this reply");
	expect(calls.map(call => call.op)).toEqual(["interruptSessionConversationTurn"]);
});

it.each(["Steer through message 2", "Interrupt response", "Review answer"])("drops %s review across reconnect without replay", async action => {
	const { view, connect, calls, state } = pending();
	addQueue(state.chat);
	const client = connect();
	// The first reply can paint before the answer fields subscribe to draft changes.
	const app = await act(async () => render(view(client)));
	expect(screen.getByText("First reply")).toBeVisible();
	text("Do not send on resume");
	if (action === "Review answer") answer();
	else if (action.startsWith("Steer")) {
		fireEvent.click(screen.getByRole("button", { name: /^Show 2 queued/ }));
		fireEvent.click(button(action));
	} else {
		fireEvent.click(button("More"));
		fireEvent.click(button(action));
	}
	expect(screen.getByRole("dialog")).toBeVisible();
	act(() => client.close());
	app.rerender(view());
	expect(screen.queryByRole("dialog")).toBeNull();
	app.rerender(view(connect()));
	await waitFor(() => expect(button("Queue message")).toBeEnabled());
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Do not send on resume");
	expect(calls).toHaveLength(0);
});

function addQueue(chat: Conversation) {
	chat.controller = "busy";
	chat.capabilities = ["steer"];
	chat.turns = [{ ...running, providerTurnId: "provider" }];
	for (const id of ["desk", "phone"]) {
		const sequence = ++chat.latestSequence;
		const prompt = { ...message(sequence, "Same text", id), turnId: id };
		chat.messages.push(prompt);
		chat.turns.push({ id, state: "queued", requestedAt: "", queuedPrompt: { messageId: prompt.id, sequence, revision: 1 } });
	}
}

it("keeps the original message time distinct from queue, turn start and failure times", async () => {
	const { state, view, connect } = fixture();
	addQueue(state.chat);
	const createdAt = "2026-01-05T10:00:10Z";
	const requestedAt = "2026-01-05T10:00:11Z";
	const startedAt = "2026-01-05T10:10:12Z";
	const completedAt = "2026-01-05T10:15:13Z";
	state.chat.messages[2].createdAt = createdAt;
	state.chat.turns[2].requestedAt = requestedAt;
	const client = connect();
	render(view(client));
	fireEvent.click(await screen.findByRole("button", { name: /^Show 2 queued/ }));
	expect(screen.getByText(/^Queued \d/)).toHaveAttribute("datetime", createdAt);
	expect(document.querySelector(".thread time")).toBeNull();
	fireEvent.click(button("Close Queued messages"));
	state.chat.turns = [{ id: "phone", state: "failed", requestedAt, startedAt, completedAt }];
	state.chat.messages = [state.chat.messages[2], state.chat.messages[2]];
	act(() => client.invalidate());
	const recorded = await screen.findByRole("button", { name: /^Show time · Recorded/ }, { timeout: 2000 });
	expect(recorded.querySelector("time")).toHaveAttribute("datetime", createdAt);
	expect(screen.queryByRole("button", { name: /^Show time · Turn ended/ })).toBeNull();
	expect(screen.getByText("Turn failed")).toBeVisible();
	fireEvent.click(recorded);
	expect(screen.getByRole("dialog")).toHaveTextContent(/Recorded .*:10 .*Turn started .*:12 .*Turn ended .*:13 /);
});

it("keeps enqueue times with verified messages when Desktop swaps the turn order", async () => {
	const { state, view, connect } = fixture();
	addQueue(state.chat);
	const [active, desk, phone] = state.chat.turns;
	const early = "2026-01-05T10:00:11Z", late = "2026-01-05T10:03:22Z";
	Object.assign(state.chat.messages[1], { text: "From Desktop", createdAt: early });
	Object.assign(state.chat.messages[2], { text: "From phone", createdAt: late });
	desk.requestedAt = early;
	phone.requestedAt = late;
	const client = connect();
	render(view(client));
	fireEvent.click(await screen.findByRole("button", { name: /^Show 2 queued/ }));
	const list = screen.getByRole("dialog");
	const instants = () => Array.from(list.querySelectorAll("time"), el => el.dateTime);
	expect(instants()).toEqual([early, late]);
	expect(list).toHaveTextContent(/From Desktop.*From phone/);
	state.chat.turns = [active, { ...phone, requestedAt: early }, { ...desk, requestedAt: late }];
	act(() => client.invalidate());
	await waitFor(() => expect(instants()).toEqual([late, early]), { timeout: 2500 });
	expect(list).toHaveTextContent(/From phone.*From Desktop/);
	state.chat.turns[1].queuedPrompt!.revision++;
	delete state.chat.turns[2].queuedPrompt;
	act(() => client.invalidate());
	await within(list).findByText(/Queue details unverified/, {}, { timeout: 2500 });
	expect(list.querySelector(".chat-time")).toBeNull();
});

it("keeps the current delivery order through page merges, even with tied or misleading timestamps", () => {
	const head = snapshot();
	addQueue(head);
	const older = structuredClone(head);
	head.oldestSequence = 3;
	head.hasMoreBefore = true;
	head.turns[2].requestedAt = "later";
	head.turns.reverse();
	head.messages = head.messages.slice(2);
	const merged = mergeHistory(older, head);
	expect(merged.turns.map(t => t.id)).toEqual(["phone", "desk", "live"]);
	expect(merged.messages.map(m => m.sequence)).toEqual([1, 2, 3]);
});

it("fetches off-page prompts, keeps approvals and automation visible and reviews them in the prefix", async () => {
	const { state, calls, view, connect } = pending(true);
	addQueue(state.chat);
	const first = state.chat.messages[1];
	first.origin = "automation";
	first.text = "Automated report";
	state.chat.messages[2].content = [{ type: "excerpt", text: "Quoted" }, { type: "image", name: "map.jpg" }];
	state.page = { ...state.chat, messages: [first], activities: [] };
	state.chat.messages = state.chat.messages.slice(2);
	state.chat.hasMoreBefore = true;
	state.chat.oldestSequence = 4;
	render(view(connect()));
	const queue = await screen.findByRole("button", { name: /^Show 2 queued/ });
	expect(screen.getByText("Permission needed")).toBeVisible();
	expect(screen.queryByText("Steer")).toBeNull();
	fireEvent.click(queue);
	fireEvent.click(button("Steer through message 2"));
	const sheet = screen.getByRole("dialog");
	expect(sheet).toHaveTextContent(/Codex.*one.*Automated report.*Quoted.*map.jpg.*Same text/);
	expect(calls).toHaveLength(0);
	const confirm = button("Steer 2 messages");
	act(() => { fireEvent.click(confirm); fireEvent.click(confirm); });
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(calls[0]).toMatchObject({ op: "promoteQueuedSessionConversationTurn", args: { sessionId: "one", turnId: "phone",
		body: { activeTurnId: "live", providerTurnId: "provider", prefix: [
			{ turnId: "desk", messageId: "3", revision: 1 }, { turnId: "phone", messageId: "4", revision: 1 },
		] } } });
	await act(async () => calls[0].respond(202, { sourceTurnId: "phone", activityId: "a", providerTurnId: "provider" }));
});

it.each(["reorder", "cancel", "turn", "edited"])("requires a new choice on desktop %s between review and submit", async change => {
	const { state, calls, view, connect } = fixture();
	addQueue(state.chat);
	render(view(connect()));
	fireEvent.click(await screen.findByRole("button", { name: /^Show 2 queued/ }));
	fireEvent.click(button("Steer through message 2"));
	if (change === "reorder") state.chat.turns.reverse();
	if (change === "cancel") state.chat.turns.splice(1, 1);
	if (change === "turn") state.chat.turns[0].id = "successor";
	if (change === "edited") state.chat.turns[1].queuedPrompt!.revision++;
	fireEvent.click(button("Steer 2 messages"));
	await screen.findByText(/queue or running turn changed/);
	expect(calls).toHaveLength(0);
});

it.each([
	{ status: 202, body: { sourceTurnId: "other", activityId: "a", providerTurnId: "provider" } },
	{ status: 202, body: { sourceTurnId: "desk", activityId: "", providerTurnId: "provider" } },
	{ status: 202, body: { sourceTurnId: "desk", activityId: "a", providerTurnId: "other" } },
	{ status: 409, body: { code: "CHAT_PROMOTION_UNCERTAIN" } }, { status: 0, body: {} },
])("reconciles an uncertain promotion without replay after $status $body", async ({ status, body }) => {
	const { state, calls, view, connect } = fixture();
	addQueue(state.chat);
	const client = connect();
	const app = render(view(client));
	const steer = await screen.findByRole("button", { name: "Steer" });
	text("My next draft");
	act(() => { fireEvent.click(steer); fireEvent.click(steer); });
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(calls[0].op).toBe("promoteQueuedSessionConversationTurn");
	expect(calls[0].args).not.toHaveProperty("text");
	await act(async () => calls[0].respond(status, body));
	await screen.findByText(/Steer unconfirmed/);
	app.unmount();
	client.close();
	render(view(connect()));
	expect(await screen.findByRole("button", { name: "Steer" })).toBeDisabled();
	state.chat.turns.splice(1, 1);
	state.chat.messages.splice(1, 1);
	state.chat.activities.push({ kind: "activity", id: "a", activityKind: "command", sequence: ++state.chat.latestSequence,
		turnId: "live", revision: 1, status: "completed", summary: "Steered", createdAt: "",
		detail: { event: "steer", origin: "human", sourceTurnId: "desk", text: "Accepted guidance" } });
	// QueuedReplies reconciles the receipt in an effect after the activity renders.
	await waitFor(() => {
		expect(screen.getByText("Accepted guidance")).toBeVisible();
		expect(screen.queryByText(/Steer unconfirmed/)).toBeNull();
		expect(button("Steer")).toBeEnabled();
	}, { timeout: 2500 });
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("My next draft");
	expect(calls).toHaveLength(1);
});

it.each([...guardRefusals, { status: 409, code: "CHAT_NO_ACTIVE_TURN" },
	{ status: 400, code: "CHAT_UNSUPPORTED_STEER_CONTENT" }, { status: 409, code: "CHAT_PROMOTION_CHANGED" },
	{ status: 400, code: "CHAT_RESET_COMMAND_BLOCKED" }])("keeps the separate draft after $code", async ({ status, code }) => {
	const { state, calls, view, connect } = fixture();
	addQueue(state.chat);
	render(view(connect()));
	const steer = await screen.findByRole("button", { name: "Steer" });
	text("Keep this draft");
	fireEvent.click(steer);
	await waitFor(() => expect(calls).toHaveLength(1));
	await act(async () => calls[0].respond(status, { code }));
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Keep this draft");
	expect(screen.queryByText("Check guidance receipt")).toBeNull();
	expect(calls).toHaveLength(1);
});

it.each(["unsupported", "older host", "unconfirmed target", "offline"])("keeps queued replies readable without steering on %s", async reason => {
	const { state, view, connect, calls } = fixture();
	addQueue(state.chat);
	if (reason === "unsupported") state.chat.capabilities = [];
	if (reason === "older host") delete state.chat.turns[1].queuedPrompt;
	if (reason === "unconfirmed target") delete state.chat.turns[0].providerTurnId;
	const app = render(view(connect()));
	const list = await screen.findByRole("button", { name: /^Show 2 queued/ });
	if (reason === "offline") app.rerender(view());
	expect(screen.queryByText("Steer")).toBeNull();
	fireEvent.click(list);
	const sheet = within(screen.getByRole("dialog"));
	expect(sheet.getByRole("status")).toHaveTextContent(/Offline|can’t take guidance|unverified|No confirmed/);
	expect(sheet.queryByText(/Steer through/)).toBeNull();
	expect(calls).toHaveLength(0);
});

it("reconciles identical phone echoes by client and source ID, keeping the Desktop copy separate", async () => {
	const { state, view, connect, calls } = fixture();
	state.chat.turns = [{ ...running, providerTurnId: "provider" }];
	state.chat.controller = "busy";
	state.chat.capabilities = ["steer"];
	const client = connect();
	render(view(client));
	await screen.findByText("First reply");
	for (let i = 0; i < 2; i++) {
		text("Same text");
		await waitFor(() => expect(button("Queue message")).toBeEnabled());
		fireEvent.click(button("Queue message"));
		await waitFor(() => expect(calls).toHaveLength(i + 1));
		await act(async () => calls[i].respond(202, { duplicate: false, state: "queued", turnId: "phone" + i }));
	}
	expect(screen.getByRole("button", { name: /^Show 2 queued/ })).toBeVisible();
	expect(screen.queryByText("Steer")).toBeNull();
	addQueue(state.chat);
	state.chat.turns[2].id = "phone0";
	state.chat.messages[2].turnId = "phone0";
	state.chat.messages[2].clientMessageId = calls[0].args.clientMessageId;
	await screen.findByRole("button", { name: /^Show 3 queued/ }, { timeout: 2000 });
	expect(button("Steer")).toBeEnabled();
	expect(screen.getByRole("status")).toHaveTextContent("3 queued");
	expect(screen.getAllByRole("article")).toHaveLength(1);
	expect(calls).toHaveLength(2);
});

it("starts a separate reply after repeated missing guidance receipts across remounts", async () => {
	const { calls, view, connect } = await upgraded(true);
	for (let i = 0; i < 2; i++) {
		const client = connect();
		const app = render(view(client));
		await screen.findByText("First reply");
		fireEvent.click(button("Check guidance receipt"));
		await waitFor(() => expect(calls).toHaveLength(i + 1));
		expect(calls[i].args).toEqual({ sessionId: "one", text: "", clientMessageId: "old", recoverOnly: true });
		await act(async () => calls[i].respond(409, { code: "CHAT_STEER_UNCERTAIN" }));
		if (i === 1) {
			text("New direction");
			fireEvent.click(button("Start separate reply"));
			expect(button("Queue message")).toBeEnabled();
			fireEvent.click(button("Queue message"));
			await waitFor(() => expect(calls).toHaveLength(3));
			expect(calls[2]).toMatchObject({ op: "sendSessionConversationMessage", args: { text: "New direction", clientMessageId: expect.any(String) } });
			expect(calls[2].args.clientMessageId).not.toBe("old");
			await act(async () => calls[2].respond(202, { state: "queued", turnId: "fresh" }));
		}
		app.unmount();
		client.close();
	}
	render(view(connect()));
	await screen.findByText("First reply");
	text("Another draft");
	fireEvent.click(button("More"));
	fireEvent.click(button("Check guidance receipt"));
	await waitFor(() => expect(calls).toHaveLength(4));
	expect(calls[3].args).toEqual(calls[0].args);
	await act(async () => calls[3].respond(202, { providerTurnId: "live" }));
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Another draft");
});

it("never resends unchanged guidance as a separate reply", async () => {
	const { calls, view, connect } = await upgraded();
	render(view(connect()));
	fireEvent.click(await screen.findByRole("button", { name: "Start separate reply" }));
	await waitFor(() => expect(button("Queue message")).toBeEnabled());
	fireEvent.click(button("Queue message"));
	expect(await screen.findByText(/Edit the message to send a separate reply/)).toBeVisible();
	expect(calls).toHaveLength(0);
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Go north");
});

it.each([false, true])("uses one human bubble for steer files and keeps automated guidance distinct (promoted %s)", async promoted => {
	const { state, view, connect } = fixture();
	const createdAt = "2026-01-01T09:10:00Z";
	const text = "Please read /work/report.md";
	if (promoted) state.chat.messages.push({ ...message(2, text, "queued"), turnId: "later", createdAt });
	const steer = { kind: "activity" as const, activityKind: "system" as const, id: "accepted", turnId: "live",
		sequence: 3, revision: 1, createdAt, status: "completed" as const, summary: "Steered",
		content: [{ type: "image", name: "photo.png" }], detail: { event: "steer", text, origin: "human",
			clientMessageId: "queued", sourceTurnId: promoted ? "later" : undefined } };
	state.chat.activities = [steer, { ...steer, id: "automated", sequence: 4,
		detail: { event: "steer", origin: "automation", text: "Automated notice" } }];
	state.chat.latestSequence = 4;
	render(view(connect()));
	const bubble = (await screen.findByText(text)).closest("article")!;
	expect(bubble).toHaveClass("human");
	expect(bubble).toHaveAttribute("data-anchor", "accepted");
	expect(bubble.querySelector("time")).toHaveAttribute("dateTime", createdAt);
	expect(bubble.querySelector("summary")).toHaveTextContent("1 image");
	expect(bubble.querySelector("details")).not.toHaveAttribute("open");
	fireEvent.click(bubble.querySelector("summary")!);
	expect(within(bubble).getByText("photo.png")).toBeVisible();
	const automated = screen.getByText("Automated notice").closest("article")!;
	expect(automated).not.toHaveClass("human");
	expect(automated).toHaveTextContent("Automation");
	expect(automated.querySelector("time")).toBeNull();
	expect(screen.getAllByText(text)).toHaveLength(1);
});

it("identifies Android's summarized steers by their presentation sender before legacy detail fields", async () => {
	const { state, view, connect } = fixture();
	state.chat.activities = ["Survey team", undefined, "Route planner"].map((displayName, i) => {
		const id = "notice-" + i;
		const source = { kind: "conversation_activity" as const, id };
		return { kind: "activity", activityKind: "system", id, sequence: i + 2, revision: 1, createdAt: "", status: "completed",
			summary: "Steered", detail: { event: "steer", origin: "automation", text: "Update " + i,
				...(i === 2 && { senderDisplayName: "Old name" }) },
			presentation: { version: 1, source, text: source, direction: "incoming", delivery: { state: "sent" },
				metadata: { version: 1, sourceKind: "agent_message", intent: "update", emitter: { kind: "daemon" },
					sender: { kind: "session", sessionId: "team-" + i, displayName } } } };
	});
	state.chat.latestSequence = 4;
	render(view(connect()));
	for (const [i, label] of ["Survey team", "team-1", "Route planner"].entries()) {
		const notice = (await screen.findByText("Update " + i)).closest("article")!;
		expect(notice).toHaveTextContent("Guidance");
		expect(notice).toHaveTextContent(label);
		expect(notice).not.toHaveClass("human");
	}
});

it("only compacts file references appended by this send and keeps identical authored paths", () => {
	const file = { path: "/work/map.png", name: "map.png", mimeType: "image/png" };
	const body = withAttachmentReferences("Here is an example", [file.path]);
	const sent = withAttachmentReferences(body, [file.path]);
	const uploads = [{ id: "sent", files: [file], length: body.length }];
	expect(promptParts(sent, undefined, "sent", uploads).body).toBe(body);
	expect(promptParts(sent, undefined, "other", uploads).body).toBe(sent);
	expect(promptParts(body, undefined, "sent", uploads).body).toBe(body);
});

function acceptGuidance(chat: Conversation) {
	chat.activities.push({ id: "receipt", kind: "activity", activityKind: "system", status: "completed",
		sequence: ++chat.latestSequence, revision: 1, createdAt: "", summary: "Steered",
		detail: { event: "steer", clientMessageId: "old", text: "Accepted guidance" } });
}

it.each(["history", "lookup"])("never resends unchanged guidance after late acceptance via %s", async path => {
	const { state, calls, view, connect } = await upgraded(false, path === "history");
	const client = connect();
	render(view(client));
	fireEvent.click(await screen.findByRole("button", { name: "Start separate reply" }));
	let finishDeletion!: () => void;
	const deletion = new Promise<void>(resolve => { finishDeletion = resolve; });
	if (path === "history") {
		delayed.set("test", deletion);
		expect(button("1 file · map.png")).toBeVisible();
		acceptGuidance(state.chat);
		act(() => client.invalidate());
		await screen.findByText("Accepted guidance", {}, { timeout: 2000 });
	} else {
		fireEvent.click(button("More"));
		fireEvent.click(button("Check guidance receipt"));
		await waitFor(() => expect(calls).toHaveLength(1));
		expect(calls[0].args).toMatchObject({ clientMessageId: "old", recoverOnly: true });
		delayed.set("test", deletion);
		await act(async () => calls[0].respond(202, { providerTurnId: "live" }));
	}
	await waitFor(() => expect(screen.getByLabelText(/^Message Codex/)).toHaveValue(""));
	expect(screen.queryByLabelText("1 file · map.png")).toBeNull();
	// A restart during deletion must still recover the original receipt.
	expect(state.saved).toContain("guidanceReceipt");
	await act(async () => finishDeletion());
	await waitFor(() => expect(state.saved).not.toContain("guidanceReceipt"));
	expect(JSON.stringify(phone.get("test"))).not.toMatch(/Go north|map.png/);
	expect(button("Queue message")).toBeDisabled();
	fireEvent.click(button("Queue message"));
	expect(calls.filter(c => c.op === "sendSessionConversationMessage")).toHaveLength(0);
});

it("keeps a separate send and its retry ID when old guidance lands mid-flight", async () => {
	const { state, calls, view, connect } = await upgraded();
	const client = connect();
	render(view(client));
	fireEvent.click(await screen.findByRole("button", { name: "Start separate reply" }));
	text("New direction");
	await waitFor(() => expect(button("Queue message")).toBeEnabled());
	fireEvent.click(button("Queue message"));
	await waitFor(() => expect(calls).toHaveLength(1));
	acceptGuidance(state.chat);
	act(() => client.invalidate());
	await screen.findByText("Accepted guidance", {}, { timeout: 2000 });
	await act(async () => calls[0].respond(500, {}));
	await waitFor(() => expect(state.saved).not.toContain("guidanceReceipt"));
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("New direction");
	fireEvent.click(button("Retry · Queue message"));
	await waitFor(() => expect(calls).toHaveLength(2));
	expect(calls[1].args).toEqual(calls[0].args);
	expect(calls[1].args.clientMessageId).not.toBe("old");
	await act(async () => calls[1].respond(202, { state: "queued", turnId: "fresh" }));
});

it.each([false, true])("leaves a Desktop image-only edit queued for normal delivery (projected %s)", async projected => {
	const { state, view, connect } = fixture();
	addQueue(state.chat);
	state.chat.messages[1].text = "";
	if (projected) state.chat.messages[1].promptFiles = [{ ...promptImage, name: "map.png" }];
	else state.chat.messages[1].content = [{ type: "image", name: "map.png" }];
	render(view(connect()));
	const queue = await screen.findByRole("button", { name: /^Show 2 queued.*map.png/ });
	expect(screen.queryByText("Steer")).toBeNull();
	fireEvent.click(queue);
	expect(screen.getByText(/requires text/)).toBeVisible();
	expect(button("Steer through message 2")).toBeEnabled();
});

it.each(["delivered", "cancelled"])("verifies a %s prompt after a burst exhausts all eight page reads", async outcome => {
	const { state, view, connect } = fixture();
	addQueue(state.chat);
	let client = connect();
	const app = render(view(client));
	await screen.findByRole("button", { name: /^Show 2 queued/ });
	const initial = state.chat;
	const reads: number[] = [];
	const range = (before: number) => ({ ...snapshot(), latestSequence: 111, oldestSequence: before - 12,
		hasMoreBefore: true, messages: Array.from({ length: 12 }, (_, i) => message(before - 12 + i, "Burst " + (before - 12 + i))) });
	state.chat = range(112);
	state.earlier = before => {
		reads.push(before);
		if (before > 4) return range(before);
		return { ...snapshot(), messages: outcome === "delivered" ?
			[message(1, "First reply"), { ...initial.messages[1], text: "Delivered prompt", revision: 2 }] : [message(1, "First reply")] };
	};
	act(() => client.close());
	client = connect();
	app.rerender(view(client));
	await screen.findByText("Burst 4");
	expect(reads).toHaveLength(8);
	expect(screen.queryByText("Same text")).toBeNull();
	act(() => client.close());
	client = connect();
	app.rerender(view(client));
	await waitFor(() => expect(reads.at(-1)).toBe(4));
	if (outcome === "delivered") expect(await screen.findByText("Delivered prompt")).toBeVisible();
	expect(screen.queryByText("Same text")).toBeNull();
	expect(screen.getByText("First reply")).toBeVisible();
});

it.each(["LIMIT", metadataLimit] as const)("keeps the live thread usable with an off-page prompt %s", async failure => {
	const { calls, state, view, connect } = fixture();
	addQueue(state.chat);
	const older = structuredClone(state.chat);
	state.chat.messages = [state.chat.messages[2], message(4, "Live answer")];
	Object.assign(state.chat, { oldestSequence: 3, latestSequence: 4, hasMoreBefore: true });
	const sizes: number[] = [];
	state.earlier = (_, limit) => { sizes.push(limit); return failure; };
	const client = connect();
	render(view(client));
	await screen.findByText("Live answer");
	expect(sizes).toEqual([12, 4, 1]);
	text("Independent draft");
	await waitFor(() => expect(button("Queue message")).toBeEnabled());
	fireEvent.click(screen.getByRole("button", { name: /^Show 2 queued/ }));
	expect(screen.getByText(/Queue details unverified/)).toBeVisible();
	expect(screen.queryByRole("button", { name: /^Steer/ })).toBeNull();
	expect(calls).toHaveLength(0);
	state.earlier = () => older;
	act(() => client.invalidate());
	await screen.findByRole("button", { name: "Steer through message 2" }, { timeout: 2000 });
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Independent draft");
});

it("carries oversized departures into the next successful refresh", async () => {
	const { state, view, connect } = fixture();
	addQueue(state.chat);
	const client = connect();
	render(view(client));
	await screen.findByRole("button", { name: /^Show 2 queued/ });
	const old = state.chat;
	state.chat = { ...snapshot(), hasMoreBefore: true, oldestSequence: 4, latestSequence: 4, messages: [message(4, "New answer")] };
	state.earlier = () => "LIMIT";
	act(() => client.invalidate());
	await screen.findByText("New answer", {}, { timeout: 2000 });
	expect(screen.queryByText("Same text")).toBeNull();
	expect(screen.queryByRole("button", { name: /^Show 2 queued/ })).toBeNull();
	state.earlier = () => ({ ...snapshot(), messages: [old.messages[0], { ...old.messages[1], text: "Delivered" }] });
	act(() => client.invalidate());
	await screen.findByText("Delivered", {}, { timeout: 2000 });
	expect(screen.queryByText("Same text")).toBeNull();
});

const prURL = "https://github.com/example/atlas/pull/84";
const guidance = "Address the entire feedback set, including any feedback received while working. Reproduce required findings, fix them, run the affected checks, push, and reply to and resolve addressed threads with evidence. Before requesting another review, reconcile ALL outstanding actionable feedback on this PR; do not treat completion of one finding as completion of the review. The daemon blocks re-review while feedback remains outstanding. If a finding needs a human decision, report that blocker instead of resolving it without addressing it. Continue the authorized workflow; this message does not authorize merging.";
const envelope = (payload: unknown) => "Orchestrator review feedback (v1):\n" + JSON.stringify(payload) + "\n\n" + guidance;
const feedback = envelope({ pr: prURL, comments: [
	{ path: "mobile/screens.mjs", line: 218, author: "casey", body: "Keep **café**.\n\n`PR: example`", url: prURL + "#discussion_r1", threadId: "hidden-thread" },
	{ author: "river", body: "[unsafe](javascript:alert(1)) <img src=x>\n\n[Guide](https://example.org/guide)", url: "https://github.com.example.org/" },
], reviews: [{ author: "lee", body: "Fix the crossing.\n\nFailed: quoted (failed)", id: "hidden-id" }] });

function automation(sequence: number, text: string): Message {
	return { ...message(sequence, text), role: "user", origin: "automation" };
}

it("translates only authored fields, retains source order and opens the exact comment destination on demand", async () => {
	const { state, view, connect, calls } = fixture();
	state.chat.messages = [automation(1, feedback)];
	render(view(connect()));
	const article = await screen.findByRole("article");
	expect(article).toHaveTextContent(/casey.*screens.mjs:218.*café.*river.*View all 3 findings/);
	fireEvent.click(button("View all 3 findings"));
	expect(screen.getByRole("dialog")).toHaveTextContent(/casey.*river.*Changes requested.*lee.*Fix the crossing/s);
	fireEvent.click(button("Return to conversation"));
	expect(article).not.toHaveTextContent(/feedback \(v1\)|hidden-|Address the entire/);
	expect(article.querySelector("img, a, script")).toBeNull();
	expect(within(article).getByText("café").tagName).toBe("STRONG");
	expect(within(article).getByText("PR: example").tagName).toBe("CODE");
	expect(within(article).queryByRole("button", { name: /unsafe|river|Quote/ })).toBeNull();
	expect(button("Guide")).toBeVisible();
	expect(calls).toHaveLength(0);
	fireEvent.click(button("Comment 1 by casey"));
	expect(screen.getByLabelText("Select to copy")).toHaveValue(prURL + "#discussion_r1");
	expect(state.chat.messages[0].text).toBe(feedback);
});

it("leaves pasted, user-authored, agent and non-steer text outside the PR display", async () => {
	const { state, view, connect } = fixture();
	state.chat.messages = [message(1, feedback), message(2, feedback, "human"),
		{ ...automation(3, feedback), authoredByUser: true }, { ...automation(4, feedback), senderSessionId: "agent" },
		automation(5, "[from agent] " + feedback), automation(6, "Ordinary **notice**"), automation(7, '{"pr":"#84"}')];
	state.chat.activities = [{ origin: "human" }, { senderDisplayName: "agent" }, { senderProjectId: "project" },
		{ authoredByUser: true }, { event: "other" }].map((extra, i) => ({
		kind: "activity", id: "s" + i, sequence: 8 + i, revision: 1, createdAt: "", status: "completed",
		activityKind: "system", summary: "Guidance", detail: { event: "steer", text: feedback, origin: "automation", ...extra },
	}));
	render(view(connect()));
	expect((await screen.findByText("notice")).tagName).toBe("STRONG");
	expect(document.querySelector(".pr-event, .pr-original")).toBeNull();
	expect(button("Quote")).toBeVisible();
});

it.each(["Orchestrator review feedback (v1):\n{broken", envelope({ pr: prURL, comments: [{}], reviews: [] }),
	envelope({ pr: prURL, comments: Array(257).fill({ author: "a", body: "b" }), reviews: [] }),
	"Orchestrator review feedback (v1):\n" + "x".repeat(300000)])("keeps damaged or oversized originals behind a bounded literal disclosure %#", async text => {
	const { state, view, connect } = fixture();
	state.chat.messages = [automation(1, text)];
	render(view(connect()));
	const action = await screen.findByText(/Show original/);
	expect(document.querySelector("pre, .document-link")).toBeNull();
	fireEvent.click(action);
	await waitFor(() => expect(document.querySelector("pre")?.textContent).toBe(text.slice(0, 16384)));
	if (text.length > 16384) {
		fireEvent.click(button("Next"));
		expect(document.querySelector("pre")?.textContent).toBe(text.slice(16384, 32768));
	}
});

it("keeps cancelled and failed jobs visible between closed tools with independent, bounded log tails", async () => {
	const { state, view, connect } = fixture();
	const ci = [
		'CI is failing on PR #84 "Fix crossings" (route → main).', "",
		"Failed: Android (API 36) (failed)", "Failure URL: https://github.com/example/atlas/actions/runs/1/job/2", "",
		"Log tail (last 203 lines):", "````", ...Array(200).fill("test"), "```", "Failed: fake (failed)", "exit 1", "````", "",
		"Cancelled job in a failed workflow: lint", "Job URL: https://github.com/example/atlas/actions/runs/1/job/3", "",
		"Log tail (last 1 line):", "```", "cancelled by workflow", "```", "",
		"Inspect the workflow and job annotations for the cancellation reason. Check whether a rerun is appropriate before changing code.",
		"PR: " + prURL,
	].join("\n");
	state.chat.activities = [2, 3, 4, 5, 6].map(sequence => ({
		kind: "activity", id: "a" + sequence, sequence, revision: 1, createdAt: "", status: "completed",
		activityKind: sequence === 4 ? "system" : "command", summary: "Check",
		detail: sequence === 4 ? { event: "steer", text: ci, origin: "automation" } : {},
	}));
	state.chat.messages.push(automation(7, "There are merge conflicts on PR #84. Rebase onto the base branch and resolve them.\nPR: " + prURL));
	render(view(connect()));
	await screen.findByText("Merge conflicts");
	expect(screen.getAllByText(/2 steps/)).toHaveLength(2);
	expect(button("Android (API 36)")).toBeVisible();
	expect(button("lint")).toBeVisible();
	expect(screen.getByText("cancelled")).toBeVisible();
	expect(document.querySelector("pre")).toBeNull();
	fireEvent.click(screen.getByText(/truncated tail/));
	await waitFor(() => expect(document.querySelector("pre")).toHaveTextContent("exit 1"));
	expect(document.querySelector("pre")?.textContent?.split("\n")).toHaveLength(200);
	expect(document.querySelectorAll("details[open]")).toHaveLength(1);
});

it("shares one Markdown budget across sparse tables in comments and reviews", async () => {
	const { state, view, connect } = fixture();
	const table = ["|cell".repeat(100) + "|", "|---".repeat(100) + "|", ...Array(40).fill("|x|")].join("\n");
	const finding = (author: string) => ({ author, body: author + "\n\n" + table });
	state.chat.messages = [automation(1, envelope({ pr: prURL,
		comments: [finding("first"), finding("second"), finding("third")], reviews: [finding("fourth")],
	}))];
	render(view(connect()));
	const article = await screen.findByRole("article");
	expect(article.querySelectorAll("td")).toHaveLength(0);
	fireEvent.click(button("View all 4 findings"));
	const reader = screen.getByRole("dialog");
	expect(reader.querySelectorAll("td")).toHaveLength(8000);
	expect(reader.querySelector(".literal")?.textContent).toBe(finding("third").body);
	fireEvent.click(button("Next findings"));
	expect(reader).toHaveTextContent(/Changes requested.*fourth/);
	expect(reader.querySelectorAll("td")).toHaveLength(4000);
});

it("keeps the Android summary of promoted user automation as guidance without an authorship flag", async () => {
	const { state, view, connect } = fixture();
	state.chat.activities = [{
		kind: "activity", activityKind: "system", id: "promotion", sequence: 2, revision: 1, createdAt: "",
		status: "completed", summary: "Guidance", detail: {
			event: "steer", text: feedback, origin: "automation", clientMessageId: "queued", sourceTurnId: "source",
		},
	}];
	render(view(connect()));
	await screen.findByText("First reply");
	expect(document.querySelector(".pr-event")).toBeNull();
	expect(screen.getByText("Guidance")).toBeVisible();
});

it("preserves both historical PRs when only the second review has a body", async () => {
	const { state, view, connect } = fixture();
	const legacy = [
		"[AO reviewer] AO's internal code reviewer submitted 2 review(s) requesting changes.", "",
		"Review 1", "PR: " + prURL, "Verdict: changes_requested",
		"Review 2", "PR: " + prURL + "2", "Verdict: changes_requested", "", "Review body:", "Keep the other crossing.",
	].join("\n");
	state.chat.messages = [automation(1, legacy)];
	render(view(connect()));
	const article = await screen.findByRole("article");
	expect(article).toHaveTextContent(/Review 1.*pull\/84.*Review 2.*pull\/842.*Keep the other crossing/);
	expect(article.querySelector(".pr-event")).toBeNull();
});

it("keeps memory, AO operations, faults and visible provider thoughts in sequence", async () => {
	const { state, view, connect } = fixture();
	const add = (activityKind: Conversation["activities"][number]["activityKind"], summary: string,
		detail: Record<string, unknown>, status: "running" | "completed" | "failed" | "cancelled" = "completed") => {
		const sequence = ++state.chat.latestSequence;
		state.chat.activities.push({ kind: "activity", sequence, id: "s" + sequence, createdAt: "", activityKind, status, summary, detail, revision: 1 });
	};
	add("command", "Check A", {});
	add("command", "Check B", {});
	add("command", "Shell", { command: "cat memories/map.md" });
	add("command", "Shell", { command: "ao send --session trail --message ok" });
	add("ao_action", "Saved", { action: "pull_request.created", prNumber: 12, prTitle: "Footbridge" });
	add("command", "Shell", { command: "rm old.txt", exitCode: 2 }, "failed");
	add("mcp_tool", "Read", { providerToolName: "Read", input: { file_path: "/lab/maps/west.json" } }, "cancelled");
	add("system", "Report", { event: "artifact", artifact: { path: "map.html", name: "Map preview", url: "/api/v1/sessions/one/artifact-files/map.html" } });
	add("reasoning", "Reasoning", { text: "Checking **the map**.", raw: "private" });
	add("reasoning", "Reasoning", { text: "Reading notes." }, "running");
	state.chat.turns = [running];
	for (const step of state.chat.activities) step.turnId = running.id;
	state.chat.messages.push(message(12, "Reasoning is part of my own prose."));
	render(view(connect()));
	const work = await screen.findByRole("button", { name: /^6 steps/, expanded: false });
	expect(work.querySelector("svg.attention")).toBeInTheDocument();
	expect(work).toHaveAccessibleDescription(/non-zero exit code/);
	expect(screen.queryByText("Failed · Exit 2")).toBeNull();
	expect(screen.getByText("Cancelled")).toBeVisible();
	fireEvent.click(work);
	await screen.findByText("Read memory map.md");
	expect(screen.queryByText("Completed")).toBeNull();
	fireEvent.click(screen.getByText("2 steps"));
	expect(screen.getByText(/Messaged session trail/)).toBeVisible();
	expect(screen.getAllByText("Created a pull request").at(-1)).toBeVisible();
	expect(screen.queryByText("#12 Footbridge")).toBeNull();
	fireEvent.click(button("Created a pull request"));
	expect(screen.getByText("#12 Footbridge")).toBeVisible();
	expect(screen.getByText("Failed · Exit 2")).toBeVisible();
	expect(button(/^Map preview\s*· Preview HTML$/)).toBeVisible();
	expect(screen.queryByText("Reasoning")).toBeNull();
	expect(screen.getByText("Reasoning is part of my own prose.")).toBeVisible();
	expect(screen.queryByText("the map")).toBeNull();
	fireEvent.click(button("Thought"));
	expect(screen.getByText("the map")).toBeVisible();
	expect(screen.queryByText("private")).toBeNull();
	expect(button(/^Thinking/)).toHaveAttribute("aria-expanded", "false");
	signal("Thinking…");
	expect(Array.from(document.querySelectorAll(".thread [data-anchor]"), e => e.getAttribute("data-sequence")))
		.toEqual(["1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12"]);
});

it("shows a command from a backtick-only summary and prefers structured commands over summaries", async () => {
	const { state, view, connect } = fixture();
	const [first, second, third] = commands(3);
	state.chat.activities = [
		{ ...first, summary: "`docker ps`", detail: undefined },
		{ ...second, summary: "`docker build .`", detail: { rawCommand: "docker build --quiet ." } },
		{ ...third, summary: "Look for `docker`", detail: undefined },
	];
	state.chat.latestSequence = 4;
	render(view(connect()));
	fireEvent.click(await screen.findByText("3 steps"));
	const rows = document.querySelectorAll<HTMLElement>(".step");
	fireEvent.click(within(rows[0]).getByRole("button", { name: "Ran docker" }));
	expect(within(rows[0]).getByLabelText("Command")).toHaveTextContent("docker ps");
	fireEvent.click(within(rows[1]).getByRole("button"));
	expect(within(rows[1]).getByLabelText("Command")).toHaveTextContent("docker build --quiet .");
	expect(within(rows[2]).queryByRole("button")).toBeNull();
});

it("mounts only selected command, console and structured tool bodies and scopes choices by conversation", async () => {
	const { state, view, connect } = fixture();
	state.chat.activities = [
		{ kind: "activity", id: "a", activityKind: "command", revision: 1, createdAt: "", summary: "npm test",
			sequence: 2, status: "completed", detail: { command: "npm test", text: "npm test", output: "partial", outputBytes: 65703, consoleLog: "\u001b[32mlogged\u001b[0m" } },
		{ kind: "activity", id: "b", activityKind: "mcp_tool", revision: 1, createdAt: "", summary: "Called lab/report",
			sequence: 3, status: "pending", detail: { arguments: { day: "Tue" }, result: { state: "open" }, progress: "Busy" } },
	];
	const client = connect();
	const app = await act(async () => render(view(client)));
	fireEvent.click(button(/2 steps/));
	fireEvent.click(button(/^Ran tests/));
	fireEvent.click(button(/report.*Pending/));
	expect(screen.getByLabelText("Command")).toHaveTextContent("npm test");
	expect(screen.queryByRole("button", { name: "Command" })).toBeNull();
	expect(screen.getAllByText("npm test")).toHaveLength(1);
	fireEvent.click(button("Console log"));
	expect(screen.getByText("logged")).toBeVisible();
	expect(screen.queryByText("partial")).toBeNull();
	fireEvent.click(button(/Partial output · 65,703 bytes on host/));
	fireEvent.click(button("Result"));
	expect(screen.getByText(/"state": "open"/)).toBeVisible();
	expect(screen.queryByText(/Tue|Busy/)).toBeNull();
	fireEvent.click(button(/2 steps/));
	expect(document.querySelector("pre")).toBeNull();
	fireEvent.click(button(/2 steps/));
	expect(screen.getByText("partial")).toBeVisible();
	app.unmount();
	client.close();
	state.chat.conversationId = "different";
	await act(async () => { render(view(connect())); });
	expect(screen.getByText("2 steps")).toBeVisible();
	fireEvent.click(button(/2 steps/));
	expect(button(/^Ran tests/)).toHaveAttribute("aria-expanded", "false");
	expect(document.querySelector("pre")).toBeNull();
});

it.each(["retained", "missing", "mismatched"])("honours a %s render revision when v2 is current", async availability => {
	const { state, view, connect, calls } = fixture();
	const fingerprint = "1".repeat(64);
	const path = "trail.html";
	state.session = { ...row, artifactFiles: [{ id: "map", path, registered: true, size: 12, sha256: "2".repeat(64) }] } as Session;
	state.chat.activities = [{ kind: "activity", id: "page", sequence: 2, revision: 1, createdAt: "", status: "completed",
		activityKind: "system", summary: "Map", detail: { event: "render", render: {
			id: "r", title: "Map", height: 400, path: "/api/v1/sessions/one/renders/r",
			artifact: { sessionId: "one", projectId: "park", artifactId: "map", path, version: 1, fingerprint },
		} } }];
	render(view(connect()));
	fireEvent.click(await screen.findByText(path));
	await waitFor(() => expect(calls[0]?.op).toBe("listSessionArtifactVersions"));
	const versions = [{ version: 2, fileFingerprint: "2".repeat(64), size: 12 }];
	if (availability !== "missing") versions.push({ version: 1,
		fileFingerprint: availability === "retained" ? fingerprint : "3".repeat(64), size: 10 });
	await act(async () => calls[0].respond(200, { path, versions }));
	if (calls[1]?.op === "listSessionArtifactVersions") await act(async () => calls[1].respond(200, { path, versions }));
	if (availability === "retained") {
		expect(calls.at(-1)).toMatchObject({ op: "openHtmlArtifact", args: { projectId: "park", sessionId: "one",
			artifactId: "map", createdAt: "now", size: 10, saved: true, version: 1, fingerprint, path } });
		expect(screen.queryByText("Copy")).toBeNull();
		await act(async () => calls.at(-1)!.respond(200, { closed: true }));
		expect(screen.queryByRole("dialog")).toBeNull();
	} else {
		expect(screen.getByText(/Version 1 is unavailable/)).toBeVisible();
		expect(calls).toHaveLength(1);
	}
});

it("keeps a monitor notification folded and renders only the literal paged output", async () => {
	const { state, view, connect } = fixture();
	const link = "[Inspect](https://example.invalid/log)";
	const full = link + "\n" + "private log line\n".repeat(4000) + "**end**";
	const output = link + "\n…\n**end**";
	state.chat.activities = [{ kind: "activity", id: "watch", sequence: 2, revision: 1, createdAt: "", status: "completed",
		activityKind: "system", summary: "Background task", detail: { event: "claude.background_task",
			backgroundTask: { id: "watch" }, text: full, output, outputBytes: full.length } }];
	// Flush the paired snapshot and the disclosure's store subscription before the first tap.
	await act(async () => { render(view(connect())); });
	const pane = screen.getByRole("region", { name: "Conversation" });
	const group = within(pane).getByRole("button", { name: "1 step Background task", expanded: false });
	expect(pane.textContent?.includes("Inspect")).toBe(false);
	fireEvent.click(group);
	const task = await within(pane).findByRole("button", { name: "Background task", expanded: false });
	expect(group).toHaveAttribute("aria-expanded", "true");
	fireEvent.click(task);
	expect(pane.querySelector("pre")).toBeNull();
	expect(screen.queryByText("Details")).toBeNull();
	fireEvent.click(button(new RegExp(full.length.toLocaleString("en-US") + " bytes on host")));
	expect(pane.querySelector("pre")?.textContent).toBe(output);
	expect(pane.querySelector("a")).toBeNull();
});

function commands(count: number): Conversation["activities"] {
	return Array.from({ length: count }, (_, i) => ({ kind: "activity", id: "cmd-" + i, sequence: i + 2,
		revision: 1, createdAt: "", activityKind: "command", status: "completed", summary: "Step " + i,
		detail: { command: "cat file-" + i + ".md", output: "Result " + i } }));
}

it("flags a non-zero exit arriving in the middle of a folded group without splitting or opening it", async () => {
	const { state, view, connect } = fixture();
	const client = connect();
	state.chat.activities = commands(3);
	const middle = state.chat.activities[1];
	middle.status = "running";
	state.chat.latestSequence = 4;
	render(view(client));
	const group = await screen.findByRole("button", { name: "3 steps Read file-2.md" });
	expect(group.querySelector("svg.attention")).toBeNull();
	expect(group).not.toHaveAttribute("aria-description");
	state.chat.activities[1] = { ...middle, revision: 2, status: "failed", detail: { ...middle.detail, exitCode: 1 } };
	act(() => client.invalidate());
	await waitFor(() => expect(group).toHaveAccessibleDescription(/non-zero exit code/));
	expect(group).toHaveAccessibleName("3 steps Read file-2.md");
	expect(group).toHaveAttribute("aria-expanded", "false");
	expect(group.querySelector("svg.attention")).toBeInTheDocument();
	expect(screen.queryByText(/Failed/)).toBeNull();
	fireEvent.click(group);
	fireEvent.click(button(/file-1.md.*Failed · Exit 1/));
	fireEvent.click(button("Read full output"));
	expect(screen.getByText("Result 1")).toBeVisible();
});

it("keeps the open result after an earlier step fails and respects an explicit collapse", async () => {
	const { state, view, connect } = fixture();
	const client = connect();
	state.chat.activities = commands(4);
	state.chat.latestSequence = 5;
	render(view(client));
	fireEvent.click(await screen.findByText("4 steps"));
	fireEvent.click(button(/^Read file-3/));
	fireEvent.click(button("Read full output"));
	state.chat.activities[1] = { ...state.chat.activities[1], status: "failed", revision: 2 };
	act(() => client.invalidate());
	await screen.findByText("Failed");
	expect(button(/2 steps/)).toHaveAttribute("aria-expanded", "true");
	expect(screen.getByText("Result 3")).toBeVisible();
	fireEvent.click(button(/2 steps/));
	expect(screen.queryByText("Result 3")).toBeNull();
	fireEvent.click(button(/2 steps/));
	expect(screen.getByText("Result 3")).toBeVisible();
});

it("keeps a paginated result and its pending read when an earlier step fails", async () => {
	const { state, view, connect, calls } = fixture();
	const client = connect();
	const ref = { ...bodyRef, format: "output" as const };
	state.chat.mobilePage = true;
	state.chat.activities = commands(4);
	state.chat.activities[1].status = "running";
	state.chat.activities[3].bodyRef = ref;
	state.chat.latestSequence = 5;
	render(view(client));
	fireEvent.click(await screen.findByText("4 steps"));
	fireEvent.click(button(/^Read file-3/));
	fireEvent.click(button("Read full output"));
	const dialog = screen.getByRole("dialog", { name: "Command output" });
	const deliver = (index: number, text: string) => act(async () => calls[index].respond(200,
		{ token: ref.token, offset: index * 4, next: index * 4 + 4, text }));
	await deliver(0, "One ");
	fireEvent.click(button("Load more"));
	await deliver(1, "Two ");
	fireEvent.click(button("Load more"));
	state.chat.activities[1] = { ...state.chat.activities[1], status: "failed", revision: 2 };
	act(() => client.invalidate());
	await screen.findByText("Failed");
	expect(screen.getByRole("dialog")).toBe(dialog);
	expect(dialog).toHaveTextContent("One Two");
	await deliver(2, "More");
	expect(dialog).toHaveTextContent("One Two More");
	expect(calls).toHaveLength(3);
	fireEvent.click(button("Return to conversation"));
	expect(button("Read full output")).toHaveFocus();
	fireEvent.click(button("Read full output"));
	fireEvent.click(button(/^2 steps/));
	expect(screen.queryByRole("dialog")).toBeNull();
	fireEvent.click(button(/^2 steps/));
	fireEvent.click(button("Read full output"));
	state.chat.activities = state.chat.activities.slice(0, 3);
	state.chat.messages.push(message(5, "Replaced the call"));
	act(() => client.invalidate());
	await screen.findByText("Replaced the call");
	expect(screen.queryByRole("dialog")).toBeNull();
	client.close();
});

it("identifies a discarded MCP command result without offering full output", async () => {
	const { state, view, connect, calls } = fixture();
	state.chat.activities = [{ ...commands(1)[0], activityKind: "mcp_tool", summary: "Called lab/shell",
		detail: { arguments: { cmd: "npm test" }, result: { truncated: true, bytes: 9216,
			note: "payload exceeded the daemon's tool payload cap and was not stored" } } }];
	state.chat.latestSequence = 2;
	render(view(connect()));
	fireEvent.click(await screen.findByText("1 step"));
	fireEvent.click(within(document.querySelector<HTMLElement>(".step")!).getByRole("button"));
	expect(screen.getByLabelText("Command")).toHaveTextContent("npm test");
	expect(screen.queryByText("Read full output")).toBeNull();
	fireEvent.click(button("Output unavailable"));
	expect(screen.getByText(/9 KB.*not kept/)).toBeVisible();
	expect(calls).toHaveLength(0);
});

it("reclaims old disclosure choices for a send receipt after cycling through steps", async () => {
	const { state, view, connect, calls } = fixture();
	const entries: [string, unknown][] = [];
	const key = (name: string) => JSON.stringify(["park", "earlier", "one", "chat/reply", "old", name]);
	const encode = () => JSON.stringify({ v: 1, handle: "test", entries });
	const ids: string[] = [];
	let size = encode().length;
	while (size < workspaceLimit - 500) {
		const id = "old-" + ids.length;
		ids.push(id);
		const step: [string, boolean] = [key(JSON.stringify(["step", id])), true];
		const part: [string, boolean] = [key(JSON.stringify(["part", id, "output"])), true];
		entries.push(step, part);
		size += JSON.stringify([step, part, id]).length - 1;
	}
	entries.unshift([key("expandedSteps"), ids]);
	state.saved = encode();
	expect(state.saved.length).toBeLessThan(workspaceLimit);
	state.chat.activities = commands(12);
	render(view(connect()));
	const group = await screen.findByText("12 steps");
	fireEvent.click(group);
	for (const step of document.querySelectorAll<HTMLButtonElement>(".step > button")) {
		fireEvent.click(step);
		fireEvent.click(screen.getByText("Read full output"));
		fireEvent.click(step);
	}
	fireEvent.click(group);
	text("Continue");
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls[0]?.op).toBe("sendSessionConversationMessage"));
	expect(state.saved.length).toBeLessThanOrEqual(workspaceLimit);
	expect(state.saved).toContain(calls[0].args.clientMessageId);
	expect(state.saved).not.toContain("old-0");
	expect(JSON.parse(state.saved).entries.some(([name, value]: [string, unknown]) =>
		name.includes("cmd-") && value === false)).toBe(false);
	await act(async () => calls[0].respond(202, { state: "running" }));
});

it.each([true, false])("respects group collapse (%s) when a running command fails into a singleton", async collapse => {
	const { state, view, connect } = fixture();
	const client = connect();
	state.chat.activities = commands(2);
	const last = state.chat.activities[1];
	last.status = "running";
	state.chat.latestSequence = last.sequence;
	render(view(client));
	const group = await screen.findByText("2 steps");
	fireEvent.click(group);
	fireEvent.click(button(/^Reading file-1/));
	fireEvent.click(button("Read full output"));
	expect(screen.getByText("Result 1")).toBeVisible();
	if (collapse) fireEvent.click(group);
	state.chat.activities[1] = { ...last, status: "failed", revision: 2 };
	act(() => client.invalidate());
	await screen.findByText("Failed");
	const failed = button(/file-1.*Failed/);
	expect(failed).toHaveAttribute("aria-expanded", String(!collapse));
	if (collapse) {
		expect(document.querySelector("pre")).toBeNull();
		fireEvent.click(failed);
	}
	expect(screen.getByText("Result 1")).toBeVisible();
	fireEvent.click(failed);
	expect(screen.queryByText("Result 1")).toBeNull();
});

it("opens a group of 900 UUIDs and remembers only the selected result on reopen", async () => {
	const { state, view, connect } = fixture();
	state.chat.activities = commands(900).map(item => ({ ...item, id: crypto.randomUUID() }));
	state.chat.latestSequence = 901;
	render(view(connect()));
	const group = (await screen.findByText("900 steps")).closest("button")!;
	fireEvent.click(group);
	expect(group).toHaveAttribute("aria-expanded", "true");
	expect(document.querySelectorAll(".step")).toHaveLength(900);
	expect(document.querySelector("pre")).toBeNull();
	fireEvent.click(document.querySelectorAll(".step > button")[899]);
	fireEvent.click(within(document.querySelector<HTMLElement>(".step-body")!).getByRole("button", { name: "Read full output" }));
	expect(document.querySelector("pre:not([aria-label])")?.textContent).toBe("Result 899");
	expect(state.saved.length).toBeLessThan(2048);
	fireEvent.click(group);
	expect(document.querySelector(".step")).toBeNull();
	fireEvent.click(group);
	expect(document.querySelectorAll("pre")).toHaveLength(2);
	expect(document.querySelector("pre:not([aria-label])")?.textContent).toBe("Result 899");
}, 15000);

const liveChoices = {
	conversationId: "main", model: "river", reasoningEffort: "high", revision: "a".repeat(64), fixedModel: false,
	models: [{ id: "river", displayName: "River", default: true, defaultEffort: "low", efforts: ["low", "high"] }], options: [],
};

it.each(["recipient", "capability", "generation", "conversation"])("refuses a reviewed effort after a %s change", async change => {
	const { state, calls, view, connect } = fixture();
	state.chat.capabilities = ["models"];
	const client = connect();
	const app = render(view(client));
	await screen.findByText("First reply");
	fireEvent.click(button("More"));
	fireEvent.click(button(/^Model & effort/));
	await act(async () => calls[0].respond(200, liveChoices));
	fireEvent.change(screen.getByRole("combobox", { name: "Effort" }), { target: { value: "low" } });
	if (change === "generation") {
		act(() => client.close());
		app.rerender(view(connect()));
		expect(button("Apply")).toBeDisabled();
		await waitFor(() => expect(calls).toHaveLength(2));
	} else {
		if (change === "recipient") state.session = { ...row, createdAt: "replacement" };
		if (change === "capability") state.chat = { ...state.chat, capabilities: [] };
		if (change === "conversation") state.chat = { ...state.chat, conversationId: "replacement" };
		fireEvent.click(button("Apply"));
		await waitFor(() => expect(calls).toHaveLength(2));
	}
	expect(calls.map(call => call.op)).toEqual(["getSessionConversationModelEffort", "getSessionConversationModelEffort"]);
});

it("applies only the offered effort once and reconciles a lost acknowledgement on a new connection", async () => {
	const { state, calls, view, connect } = fixture();
	state.chat.capabilities = ["config_options"];
	const client = connect();
	const app = render(view(client));
	await screen.findByText("First reply");
	text("Leave my draft here");
	fireEvent.click(button("More"));
	fireEvent.click(button(/^Model & effort/));
	const options = { ...liveChoices, models: [], options: [{ id: "reasoning_effort", type: "select",
		choices: [{ value: "high", name: "Detailed" }, { value: "default", name: "Use automatic" }] }] };
	await act(async () => calls[0].respond(200, options));
	expect(screen.getByRole("combobox", { name: "Model" })).toBeDisabled();
	fireEvent.change(screen.getByRole("combobox", { name: "Effort" }), { target: { value: "default" } });
	const apply = button("Apply");
	fireEvent.click(apply);
	fireEvent.click(apply);
	await waitFor(() => expect(calls).toHaveLength(2));
	expect(calls[1].args).toEqual({ sessionId: "one", body: { revision: options.revision, reasoningEffort: "default" } });
	act(() => client.close());
	app.rerender(view(connect()));
	await waitFor(() => expect(calls).toHaveLength(3));
	await act(async () => calls[2].respond(200, { ...options, reasoningEffort: "default" }));
	expect(await screen.findByText(/Previous change unconfirmed.*Use automatic/)).toBeVisible();
	expect(button("Apply")).toBeDisabled();
	fireEvent.click(button("Cancel"));
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Leave my draft here");
	expect(calls.filter(call => call.op === "changeSessionConversationModelEffort")).toHaveLength(1);
});

it.each([400, 409, 200])("rechecks the standalone conversation after a rejected or partial change (%i)", async status => {
	const { state, calls, view, connect } = fixture(undefined, { ...row, projectId: undefined });
	state.chat.capabilities = ["models"];
	render(view(connect()));
	await screen.findByText("First reply");
	fireEvent.click(button("More"));
	fireEvent.click(button(/^Model & effort/));
	await act(async () => calls[0].respond(200, liveChoices));
	fireEvent.change(screen.getByRole("combobox", { name: "Effort" }), { target: { value: "" } });
	fireEvent.click(button("Apply"));
	await waitFor(() => expect(calls[1]?.op).toBe("changeSessionConversationModelEffort"));
	expect(calls[1].args).toEqual({ sessionId: "one", body: { revision: liveChoices.revision, reasoningEffort: "" } });
	await act(async () => calls[1].respond(status, status === 200 ? liveChoices : {}));
	expect(calls[2].op).toBe("getSessionConversationModelEffort");
	await act(async () => calls[2].respond(200, { ...liveChoices, reasoningEffort: "low" }));
	expect(screen.getByText(/Current settings · River · Low/)).toBeVisible();
	expect(button("Apply")).toBeDisabled();
});

it.each(["team-a", "team-b"])("distinguishes duplicate provider routes and submits the original %s ID", async team => {
	const { state, calls, view, connect } = fixture();
	state.chat.capabilities = ["config_options"];
	render(view(connect()));
	await screen.findByText("First reply");
	fireEvent.click(button("More"));
	const route = (namespace: string) => JSON.stringify(["litellm", namespace + "/flash"]);
	const choices = [
		{ value: route("team-a"), name: "Flash" }, { value: route("team-b"), name: "Flash" },
		{ value: "one", name: "Other" }, { value: "two", name: "Other" },
		...Array.from({ length: 6 }, (_, i) => ({ value: "m" + i, name: "Model " + i })),
	];
	const catalog = { ...liveChoices, model: "m0", reasoningEffort: "", models: [], options: [{ id: "model", type: "select", choices }] };
	await act(async () => calls[0].respond(200, catalog));
	fireEvent.click(button(/^Model & effort/));
	const model = screen.getByRole("combobox", { name: "Model" });
	for (const id of ["one", "two"]) expect(within(model).getByRole("option", { name: "Other (" + id + ")" })).toHaveValue(id);
	expect(screen.queryByRole("searchbox")).toBeNull();
	const label = "Flash (LiteLLM · " + team + ")";
	expect(within(model).getByRole("option", { name: label })).toHaveValue(route(team));
	expect(within(model).getAllByRole("option")).toHaveLength(choices.length);
	fireEvent.change(model, { target: { value: route(team) } });
	fireEvent.click(button("Apply"));
	await waitFor(() => expect(calls[1]?.op).toBe("changeSessionConversationModelEffort"));
	expect(calls[1].args).toEqual({ sessionId: "one", body: { revision: catalog.revision, model: route(team) } });
	await act(async () => calls[1].respond(200, { ...catalog, model: route(team) }));
	fireEvent.click(button("More"));
	await act(async () => calls[2].respond(200, { ...catalog, model: route(team) }));
	expect(button(/^Model & effort/)).toHaveTextContent(label);
});

it.each(["ready", "head", "quote"])("rechecks every send after an oversized history page (%s)", async required => {
	const { state, view, connect, calls } = fixture();
	const client = connect();
	state.chat = { ...snapshot(), mobilePage: true, oldestSequence: 3, latestSequence: 3,
		hasMoreBefore: true, messages: [message(3, "Current reply")] };
	const history = vi.fn((): PageLimit => metadataLimit);
	state.earlier = history;
	render(view(client));
	await screen.findByText("Current reply");
	if (required === "quote") fireEvent.click(button("Quote"));
	text("Add this to the map.");
	fireEvent.click(button("Earlier messages"));
	await screen.findByText("Earlier messages unavailable");
	expect(history.mock.calls).toEqual([[3, 12], [3, 4], [3, 1]]);
	expect(screen.queryByText("Retry conversation")).toBeNull();
	expect(button("Send message")).toBeEnabled();
	if (required === "head") state.over = metadataLimit;
	if (required === "quote") state.chat = { ...state.chat, oldestSequence: 4, latestSequence: 4,
		messages: [message(4, "New reply")] };
	fireEvent.click(button("Send message"));
	if (required === "ready") {
		await waitFor(() => expect(calls).toHaveLength(1));
		expect(calls[0]).toMatchObject({ op: "sendSessionConversationMessage", args: { text: "Add this to the map." } });
		await act(async () => calls[0].respond(202, { duplicate: false, state: "running" }));
		expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("");
		expect(calls).toHaveLength(1);
	} else {
		await screen.findByText(/Refresh and try sending again/);
		expect(calls).toHaveLength(0);
		expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Add this to the map.");
		expect(screen.queryByText(/Message recorded|Message accepted/)).toBeNull();
		if (required === "quote") expect(history.mock.calls.slice(3)).toEqual([[4, 12], [4, 4], [4, 1]]);
	}
	expect(state.limits).toEqual(required === "head" ? [12, 12, 4, 1] : [12, 12]);
	client.close();
});

it("blocks a retained question until its pending revision can be read again", async () => {
	const refresh = controlConversationRefresh();
	const { state, view, connect, calls } = pending();
	const client = connect();
	await act(async () => { render(view(client)); });
	answer();
	const old = state.chat;
	state.chat = { ...old, activities: [], oldestSequence: 3, latestSequence: 3, hasMoreBefore: true,
		messages: [message(3, "Latest reply")] };
	state.earlier = () => metadataLimit;
	await act(async () => fireEvent.click(button("Send answer")));
	expect(screen.getByText(/Couldn’t verify this request/)).toBeVisible();
	await refresh();
	expect(screen.getByText("Latest reply")).toBeVisible();
	expect(screen.getByText("Review the complete request on Desktop.")).toBeVisible();
	expect(screen.queryByText("Review answer")).toBeNull();
	expect(screen.queryByText("Retry conversation")).toBeNull();
	state.earlier = () => old;
	act(() => client.invalidate());
	await refresh();
	expect(screen.getByLabelText("Instructions")).toHaveValue("Save both");
	expect(button("Review answer")).toBeEnabled();
	expect(calls).toHaveLength(0);
	client.close();
});

it("keeps a saved draft through first open and an unverified latest page", async () => {
	const refresh = controlConversationRefresh();
	const { state, view, connect, calls } = fixture();
	const client = connect();
	state.over = metadataLimit;
	await act(async () => { render(view(client)); });
	expect(screen.getByText("Couldn’t load the latest messages")).toBeVisible();
	expect(screen.queryByText(/Update AO/)).toBeNull();
	expect(screen.queryByLabelText(/^Message Codex/)).toBeNull();
	act(() => client.invalidate());
	await act(() => vi.advanceTimersByTimeAsync(30000));
	expect(state.limits).toEqual([12, 4, 1]);
	state.over = undefined;
	await act(async () => fireEvent.click(button("Retry conversation")));
	text("Unsent");
	state.over = metadataLimit;
	act(() => client.invalidate());
	await refresh();
	expect(screen.getByText("First reply")).toBeVisible();
	expect(screen.getByText(/Latest messages unverified/)).toBeVisible();
	expect(button("Send message")).toBeDisabled();
	state.over = undefined;
	await act(async () => fireEvent.click(button("Retry conversation")));
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Unsent");
	expect(button("Send message")).toBeEnabled();
	expect(calls).toHaveLength(0);
	client.close();
});

it("allows a local Earlier messages retry without interrupting a busy composer", async () => {
	const { state, view, connect, calls } = fixture();
	const client = connect();
	state.chat = { ...snapshot(), controller: "busy", turns: [running], oldestSequence: 2, latestSequence: 2,
		hasMoreBefore: true, messages: [message(2, "Current reply")] };
	state.earlier = () => "LIMIT";
	render(view(client));
	await screen.findByText("Current reply");
	text("Keep this draft");
	const history = button("Earlier messages");
	fireEvent.click(history);
	expect(await screen.findByText("Earlier messages unavailable")).toBeVisible();
	expect(button("Queue message")).toBeEnabled();
	expect(screen.queryByText("Earlier messages")).toBeNull();
	state.earlier = () => snapshot();
	fireEvent.click(button("Retry earlier messages"));
	expect(await screen.findByText("First reply")).toBeVisible();
	expect(screen.queryByText("Earlier messages unavailable")).toBeNull();
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Keep this draft");
	expect(calls).toHaveLength(0);
	client.close();
});

it.each(["branch", "offline", "progress"])("binds a double history tap to one cursor across %s", async change => {
	const { state, view, connect, calls } = fixture();
	const client = connect();
	state.chat = { ...snapshot(), oldestSequence: 2, latestSequence: 2, hasMoreBefore: true,
		messages: [message(2, "Current reply")] };
	const app = render(view(client));
	await screen.findByText("Current reply");
	text("Keep this draft");
	const older = vi.fn(() => snapshot());
	state.earlier = older;
	let release!: () => void;
	state.holdPage = done => { release = done; };
	const history = button("Earlier messages");
	fireEvent.click(history);
	fireEvent.click(history);
	expect(older).toHaveBeenCalledExactlyOnceWith(2, 12);
	state.holdPage = undefined;
	if (change === "offline") {
		act(() => client.close());
		app.rerender(view());
	} else {
		state.chat = { ...state.chat, activeBranchId: change === "branch" ? "replacement" : undefined,
			messages: [message(2, "New reply")] };
		act(() => client.invalidate(progress));
		await screen.findByText("New reply");
		if (change === "branch") expect(button("Earlier messages")).toBeEnabled();
	}
	await act(async () => release());
	expect(screen.queryAllByText("First reply")).toHaveLength(change === "progress" ? 1 : 0);
	if (change !== "branch") expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Keep this draft");
	expect(calls).toHaveLength(0);
	client.close();
});

it("coalesces link taps and refuses a child whose lead is missing", async () => {
	const { state, view, connect } = fixture();
	const client = connect();
	state.chat.messages[0].text = "[Open agent](ao://sessions/park/child)";
	state.session = { ...row, id: "child", taskParentId: "missing", updatedAt: "now", kind: "worker" };
	const reads = vi.spyOn(client, "read");
	render(view(client));
	fireEvent.click(await screen.findByText("Open agent"));
	const follow = button("Open conversation");
	fireEvent.click(follow);
	fireEvent.click(follow);
	await screen.findByText(/This conversation isn’t available/);
	expect(reads.mock.calls.filter(([op]) => op === "getSession").map(([, args]) => args))
		.toEqual([{ sessionId: "child" }, { sessionId: "missing" }]);
	expect(screen.queryByRole("dialog")).toBeNull();
	client.close();
});

const livePolicy = {
	sessionId: "one", conversationId: "main", harness: "codex", approvalMode: "auto",
	approvalModes: ["default", "accept-edits", "auto", "bypass-permissions"], revision: "c".repeat(64), providerBusy: false,
};
async function policyFixture(recipient = row) {
	const f = fixture(undefined, recipient);
	f.state.policy = true;
	f.state.chat.harness = recipient.harness;
	const client = f.connect();
	const app = render(f.view(client));
	await screen.findByText("First reply");
	fireEvent.change(screen.getByLabelText(/^Message /), { target: { value: "Preserve this draft" } });
	fireEvent.click(button("More"));
	fireEvent.click(button(/^Approval policy/));
	return { ...f, app, client };
}

it.each([403, 409, 504])("reconciles policy status %i without a second write or message", async status => {
	const { calls } = await policyFixture();
	await act(async () => calls[0].respond(200, { options: [], approvalPolicy: livePolicy }));
	const ask = screen.getByRole("radio", { name: /^Ask for approval/ });
	fireEvent.click(ask);
	fireEvent.click(button("Apply"));
	fireEvent.click(button("Apply"));
	await waitFor(() => expect(calls).toHaveLength(2));
	expect(calls[1]).toMatchObject({ op: "setSessionConversationTurnSettings",
		args: { sessionId: "one", body: { approvalRevision: livePolicy.revision, approvalMode: "accept-edits" } } });
	expect(screen.getByText("Approve for me", { selector: "bdi" })).toBeVisible();
	expect(ask).toBeDisabled();
	await act(async () => calls[1].respond(status, {}));
	await act(async () => calls[2].respond(200, { options: [], approvalPolicy: {
		...livePolicy, approvalMode: status === 504 ? "accept-edits" : "auto",
	} }));
	expect(screen.getByText(status === 504 ? /Change unconfirmed/ : status === 409 ? /recipient changed/ : /declined/)).toBeVisible();
	expect(ask.matches(":checked")).toBe(status === 504);
	expect(button("Apply")).toBeDisabled();
	expect(calls.map(c => c.op)).toEqual(["listSessionConversationConfigOptions", "setSessionConversationTurnSettings",
		"listSessionConversationConfigOptions"]);
	fireEvent.click(button("Cancel"));
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Preserve this draft");
});

it.each([409, 504])("directs a blocked provider change to Desktop through %i readback and refresh", async status => {
	const { calls } = await policyFixture({ ...row, harness: "claude-code" });
	await act(async () => calls[0].respond(200, { approvalPolicy: { ...livePolicy, harness: "claude-code",
		approvalMode: "default", approvalModes: ["default", "bypass-permissions"] },
		options: [{ id: "mode", type: "select", currentValue: "default", choices: [
			{ name: "Default", permissionMode: "default", value: "default" },
			{ name: "Bypass permissions", permissionMode: "bypass-permissions", value: "bypassPermissions" },
		] }] }));
	fireEvent.click(screen.getByRole("radio", { name: /^Bypass permissions/ }));
	fireEvent.click(button("Apply"));
	await waitFor(() => expect(calls).toHaveLength(2));
	const blocked = { code: "CHAT_APPROVAL_UNCONFIRMED" };
	await act(async () => calls[1].respond(409, blocked));
	await act(async () => calls[2].respond(status, status === 409 ? blocked : {}));
	expect(screen.getByText(/Confirm permissions in Desktop/)).toBeVisible();
	expect(button("Apply")).toBeDisabled();
	fireEvent.click(button("Retry"));
	await act(async () => calls[3].respond(409, blocked));
	expect(screen.getByText(/Confirm permissions in Desktop/)).toBeVisible();
	expect(calls.map(c => c.op)).toEqual(["listSessionConversationConfigOptions", "setSessionConversationConfigOption",
		"listSessionConversationConfigOptions", "listSessionConversationConfigOptions"]);
});

it.each([true, false])("requires explicit confirmation of the only remaining policy and checks readback (saved=%s)", async saved => {
	const { calls } = await policyFixture({ ...row, harness: "claude-code" });
	const catalog = (pending: boolean) => ({ approvalPolicy: { ...livePolicy, harness: "claude-code",
		approvalMode: "default", approvalModes: ["default"],
		approvalModeLimits: pending ? { requested: "auto", model: "Haiku", unavailable: ["auto"], confirmationRequired: true } : undefined },
		options: [{ id: "mode", type: "select", currentValue: "default", choices: [
			{ name: "Default", permissionMode: "default", value: "default" },
		] }] });
	await act(async () => calls[0].respond(200, catalog(true)));
	const choice = screen.getByRole("radio", { name: /^Use agent permissions/ });
	expect(choice).toBeEnabled();
	expect(choice).not.toBeChecked();
	expect(screen.queryByText(/Applied ·/)).toBeNull();
	expect(screen.getByText(/Auto-approve is unavailable for Haiku.*Confirm/)).toBeVisible();
	expect(button("Apply")).toBeDisabled();
	fireEvent.click(choice);
	fireEvent.click(button("Apply"));
	await waitFor(() => expect(calls).toHaveLength(2));
	expect(calls[1]).toMatchObject({ op: "setSessionConversationConfigOption",
		args: { sessionId: "one", configId: "mode", body: { approvalRevision: livePolicy.revision, value: "default" } } });
	await act(async () => calls[1].respond(200, catalog(false)));
	await act(async () => calls[2].respond(200, catalog(!saved)));
	if (saved) expect(screen.queryByRole("dialog")).toBeNull();
	else {
		expect(screen.getByText(/Change unconfirmed/)).toBeVisible();
		expect(button("Apply")).toBeDisabled();
		fireEvent.click(button("Cancel"));
	}
	expect(calls).toHaveLength(3);
	expect(screen.getByLabelText(/^Message /)).toHaveValue("Preserve this draft");
});

it("only changes the mapped permission option and explains the provider model restriction", async () => {
	const { calls } = await policyFixture({ ...row, harness: "claude-code" });
	const catalog = (applied: boolean) => ({ approvalPolicy: { ...livePolicy, harness: "claude-code",
		approvalMode: applied ? "accept-edits" : "default", approvalModes: ["default", "accept-edits"],
		approvalModeLimits: { requested: "auto", model: "Haiku", unavailable: ["auto"] } },
		options: [{ id: "mode", type: "select", currentValue: applied ? "acceptEdits" : "manual", choices: [
			{ name: "Manual", permissionMode: "default", value: "manual" },
			{ name: "Accept edits", permissionMode: "accept-edits", value: "acceptEdits" },
		] }] });
	await act(async () => calls[0].respond(200, catalog(false)));
	expect(screen.getByRole("radio", { name: /^Auto-approve.*Unavailable for Haiku/ })).toBeDisabled();
	expect(screen.getByRole("radio", { name: /^Manual/ })).toBeChecked();
	fireEvent.click(screen.getByRole("radio", { name: /^Accept edits/ }));
	fireEvent.click(button("Apply"));
	await waitFor(() => expect(calls).toHaveLength(2));
	expect(calls[1]).toMatchObject({ op: "setSessionConversationConfigOption",
		args: { sessionId: "one", configId: "mode", body: { approvalRevision: livePolicy.revision, value: "acceptEdits" } } });
	await act(async () => calls[1].respond(200, catalog(true)));
	await act(async () => calls[2].respond(200, catalog(true)));
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(calls).toHaveLength(3);
});

it("ignores a late policy response on reconnect and never replays an interrupted write", async () => {
	const { client, app, calls, view, connect } = await policyFixture();
	await act(async () => calls[0].respond(200, { options: [], approvalPolicy: livePolicy }));
	fireEvent.click(screen.getByRole("radio", { name: /^Ask for approval/ }));
	fireEvent.click(button("Apply"));
	await waitFor(() => expect(calls).toHaveLength(2));
	act(() => client.close());
	app.rerender(view(connect()));
	await waitFor(() => expect(calls).toHaveLength(3));
	await act(async () => calls[2].respond(200, { options: [], approvalPolicy: { ...livePolicy, approvalMode: "accept-edits" } }));
	await act(async () => calls[1].respond(200, { approvalMode: "auto" }));
	expect(screen.getByText(/Previous change unconfirmed/)).toBeVisible();
	expect(screen.getByRole("radio", { name: /^Ask for approval/ })).toBeChecked();
	expect(button("Apply")).toBeDisabled();
	expect(calls.filter(c => c.op.startsWith("set"))).toHaveLength(1);
});

it("keeps reviewer policy fixed", async () => {
	const { calls } = await policyFixture({ ...row, taskType: "pr_review" });
	expect(screen.getByText(/Reviewer permissions are fixed/)).toBeVisible();
	expect(button("Apply")).toBeDisabled();
	expect(calls).toHaveLength(0);
});

it("keeps a pending choice through progress and requires review after Desktop changes policy", async () => {
	const { client, calls, state } = await policyFixture();
	await act(async () => calls[0].respond(200, { options: [], approvalPolicy: livePolicy }));
	const ask = screen.getByRole("radio", { name: /^Ask for approval/ });
	fireEvent.click(ask);
	await act(async () => client.invalidate(progress));
	expect(ask).toBeChecked();
	expect(button("Apply")).toBeEnabled();
	state.chat = { ...state.chat, settings: { approvalMode: "default" } };
	act(() => client.invalidate(progress));
	await waitFor(() => expect(calls).toHaveLength(2));
	await act(async () => calls[1].respond(200, { options: [], approvalPolicy: {
		...livePolicy, revision: "b".repeat(64), approvalMode: "default", approvalModes: ["default", "auto"],
	} }));
	expect(screen.getByText(/Settings changed.*Ask for approval/)).toBeVisible();
	expect(screen.getByText("Full access", { selector: "bdi" })).toBeVisible();
	expect(button("Apply")).toBeDisabled();
	expect(calls.every(c => c.op === "listSessionConversationConfigOptions")).toBe(true);
});

it("explains OpenCode Auto and keeps the native policy fixed while a request can replay", async () => {
	const { calls, client, state } = await policyFixture({ ...row, harness: "opencode-v2" });
	const policy = { ...livePolicy, harness: "opencode-v2", approvalMode: "default" };
	await act(async () => calls[0].respond(200, { options: [], approvalPolicy: { ...policy, providerBusy: true } }));
	const auto = screen.getByRole("radio", { name: /Auto-approve.*every request.*Allow once.*commands/ });
	expect(auto).toBeDisabled();
	expect(screen.getByText(/Wait for the current turn to finish/)).toBeVisible();
	state.chat = { ...state.chat, settings: { approvalMode: "default" } };
	act(() => client.invalidate(progress));
	await waitFor(() => expect(calls).toHaveLength(2));
	await act(async () => calls[1].respond(200, { options: [], approvalPolicy: policy }));
	expect(auto).toBeEnabled();
	fireEvent.click(auto);
	expect(button("Apply")).toBeEnabled();
	expect(calls.every(c => c.op === "listSessionConversationConfigOptions")).toBe(true);
});

const projectPolicy = { projectId: "park", name: "Park", revision: "1".repeat(64),
	shared: "auto", worker: "accept-edits", orchestrator: "default" };
const projectCatalog = (project: object, approvalMode = "auto") => ({ options: [], approvalPolicy: { ...livePolicy, approvalMode, project } });
const remember = () => screen.getByRole("switch", { name: "Remember for this project" });

it("warns how an OpenCode orchestrator interprets a Codex worker’s Ask for approval", async () => {
	const { calls } = await policyFixture();
	const before = projectCatalog({ ...projectPolicy, worker: "auto" }, "accept-edits");
	await act(async () => calls[0].respond(200, before));
	fireEvent.click(remember());
	const prompt = screen.getByRole("dialog", { name: "Remember for this project?" });
	expect(prompt).toHaveTextContent("This chat · Ask for approval");
	expect(prompt).toHaveTextContent(/Project default · Auto-approve.*Worker · Auto-approve.*Orchestrator · Use agent permissions/);
	expect(prompt).toHaveTextContent("Future workers and orchestrators default to Accept edits");
	expect(prompt).toHaveTextContent(/Codex asks.*OpenCode and DSH automatically approve edit, delete and move requests.*Allow once/);
	expect(calls).toHaveLength(1);
	fireEvent.click(button("Save"));
	await waitFor(() => expect(calls).toHaveLength(2));
	await act(async () => calls[1].respond(200, before));
	expect(calls[2]).toMatchObject({ op: "setProjectPermissions", args: { permissions: "accept-edits", sourceHarness: "codex" } });
	await act(async () => calls[2].respond(200, {}));
	await act(async () => calls[3].respond(200, projectCatalog({
		projectId: "park", name: "Park", revision: "2".repeat(64), shared: "accept-edits",
	}, "accept-edits")));
	expect(remember()).toBeChecked();
});

it("warns before Forget replaces OpenCode’s stricter agent permissions with Auto", async () => {
	const { calls } = await policyFixture({ ...row, harness: "opencode-v2" });
	await act(async () => calls[0].respond(200, { options: [], approvalPolicy: { ...livePolicy,
		harness: "opencode-v2", approvalMode: "default", project: { ...projectPolicy, worker: "default" } } }));
	expect(remember()).toBeChecked();
	fireEvent.click(remember());
	const prompt = screen.getByRole("dialog", { name: "Forget saved policy?" });
	expect(prompt).toHaveTextContent("This chat · Use agent permissions");
	expect(prompt).toHaveTextContent("Future workers and orchestrators default to Auto-approve");
	expect(prompt).toHaveTextContent(/OpenCode and DSH automatically approve every request.*Allow once.*including commands/);
	expect(prompt).toHaveTextContent("Agents with only native permissions keep their own settings");
	fireEvent.click(within(prompt).getByRole("button", { name: "Cancel" }));
	expect(calls).toHaveLength(1);
});

it.each(["worker", "orchestrator", "task_agent"])("shows the %s override and lets the operator cancel Forget without writing", async kind => {
	const { calls } = await policyFixture({ ...row, kind: kind as Session["kind"] });
	await act(async () => calls[0].respond(200, projectCatalog(projectPolicy)));
	expect(remember()).not.toBeChecked();
	expect(screen.getByText(kind === "orchestrator" ? "Saved · Full access" : "Saved · Ask for approval")).toBeVisible();
	fireEvent.click(button("Forget saved policy"));
	const prompt = screen.getByRole("dialog", { name: "Forget saved policy?" });
	expect(prompt).toHaveTextContent(/Park · Home.*https:\/\/test.invalid/);
	expect(prompt).toHaveTextContent(/Worker · Accept edits.*Orchestrator · Use agent permissions \(Full access in Codex\)/);
	expect(prompt).toHaveTextContent("won’t restore previous overrides");
	fireEvent.click(within(prompt).getByRole("button", { name: "Cancel" }));
	fireEvent.click(screen.getByRole("radio", { name: /^Full access/ }));
	expect(remember()).toBeDisabled();
	expect(screen.getByText("Apply this choice before remembering it")).toBeVisible();
	expect(calls).toHaveLength(1);
});

it.each(["", "__standalone__", "wrong"])("never offers project actions outside the selected project (%s)", async projectId => {
	const { calls } = await policyFixture({ ...row, projectId });
	await act(async () => calls[0].respond(200, projectCatalog(projectPolicy)));
	expect(screen.queryByText("Remember for this project")).toBeNull();
	expect(calls).toHaveLength(1);
});

it("rejects an unmapped provider choice even with project metadata", async () => {
	const { calls } = await policyFixture({ ...row, harness: "claude-code" });
	await act(async () => calls[0].respond(200, { approvalPolicy: { ...livePolicy, harness: "claude-code", project: projectPolicy },
		options: [{ id: "mode", type: "select", currentValue: "build", choices: [{ permissionMode: "auto", value: "auto" }] }] }));
	expect(screen.queryByText("Remember for this project")).toBeNull();
	expect(calls).toHaveLength(1);
});

it("rechecks a Desktop edit to the other role and requires the new scope before saving", async () => {
	const { calls, client } = await policyFixture({ ...row, taskType: "planning" });
	await act(async () => calls[0].respond(200, projectCatalog(projectPolicy)));
	fireEvent.click(remember());
	fireEvent.click(button("Save"));
	await waitFor(() => expect(calls).toHaveLength(2));
	const next = projectCatalog({ ...projectPolicy, revision: "2".repeat(64), orchestrator: "auto" });
	await act(async () => calls[1].respond(200, next));
	await act(async () => calls[2].respond(200, next));
	expect(screen.getByRole("dialog", { name: "Remember for this project?" })).toHaveTextContent("Orchestrator · Auto-approve");
	fireEvent.click(button("Review changes"));
	expect(button("Save")).toBeEnabled();
	expect(calls.every(c => c.op === "listSessionConversationConfigOptions")).toBe(true);
	act(() => client.close());
	expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
});

it.each([403, 504, 401])("reconciles project response %i without replaying a chat choice or saving twice", async status => {
	const { calls, client, app, view, connect } = await policyFixture();
	const before = projectCatalog(projectPolicy, "default");
	const after = projectCatalog({ projectId: "park", name: "Park", revision: "2".repeat(64), shared: "bypass-permissions" }, "default");
	await act(async () => calls[0].respond(200, before));
	fireEvent.click(remember());
	const save = button("Save");
	expect(screen.getByText(/Agents can edit files and run commands without asking/)).toBeVisible();
	fireEvent.click(save);
	fireEvent.click(save);
	await waitFor(() => expect(calls).toHaveLength(2));
	await act(async () => calls[1].respond(200, before));
	expect(calls[2]).toMatchObject({ op: "setProjectPermissions", args: { projectId: "park", sessionId: "one",
		permissions: "default", sourceHarness: "codex", revision: projectPolicy.revision, approvalRevision: livePolicy.revision } });
	await act(async () => calls[2].respond(status, {}));
	if (status === 401) {
		act(() => client.close());
		app.rerender(view(connect()));
		await waitFor(() => expect(calls).toHaveLength(5));
		await act(async () => calls[4].respond(200, after));
		await act(async () => calls[3].respond(200, before));
	} else {
		await act(async () => calls[3].respond(200, status === 504 ? after : before));
	}
	if (status === 403) {
		expect(screen.getByText(/host declined the project change/)).toBeVisible();
		expect(remember()).not.toBeChecked();
	} else expect(remember()).toBeChecked();
	expect(screen.getByRole("radio", { name: /^Full access/ })).toBeChecked();
	expect(screen.getByRole("radio", { name: /^Bypass permissions/ })).not.toBeChecked();
	expect(calls.filter(c => c.op !== "listSessionConversationConfigOptions")).toHaveLength(1);
	fireEvent.click(button("Cancel"));
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Preserve this draft");
});

it("does not write after a stale recipient or retry after an unconfirmed read", async () => {
	const { calls, state } = await policyFixture();
	await act(async () => calls[0].respond(200, projectCatalog(projectPolicy)));
	fireEvent.click(button("Forget saved policy"));
	state.session = { ...row, createdAt: "replacement" };
	fireEvent.click(button("Forget"));
	await waitFor(() => expect(calls).toHaveLength(2));
	await act(async () => calls[1].respond(504, {}));
	expect(screen.queryByRole("switch")).toBeNull();
	fireEvent.click(button("Retry"));
	await act(async () => calls[2].respond(200, projectCatalog(projectPolicy)));
	expect(remember()).toBeEnabled();
	expect(calls.every(c => c.op === "listSessionConversationConfigOptions")).toBe(true);
});

async function commandFixture(patch: Partial<Conversation> = {}, recipient = row, lead = recipient) {
	const f = fixture({ conversationId: "main", messageId: "1" }, recipient, lead);
	Object.assign(f.state.chat, { sessionId: recipient.id, activeBranchId: "main:root", compactionBranchGuard: true, capabilities: ["compaction"],
		usage: { contextUsed: 32010, contextWindow: 128000 } }, patch);
	const client = f.connect();
	const app = render(f.view(client));
	const field = await screen.findByLabelText(/^Message /);
	expect(field).not.toHaveFocus();
	return { ...f, client, app, field };
}

it.each(["lead", "general", "orchestrator"])("dispatches bodyless compaction only once from %s and reads settled usage", async kind => {
	const { calls, state, client, field } = await commandFixture({}, { ...row, projectId: kind === "general" ? undefined : "park",
		kind: kind === "orchestrator" ? "orchestrator" : "worker" });
	expect(screen.getByLabelText("Context · 32,010 of 128,000 tokens used")).toHaveTextContent("32k / 128k");
	fireEvent.change(field, { target: { value: " /compact\n" } });
	const send = button("Compact conversation");
	fireEvent.click(send);
	fireEvent.click(send);
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(calls[0].op).toBe("compactSessionConversation");
	expect(calls[0].args).toEqual({ sessionId: "one", expectedConversationId: "main", expectedActiveBranchId: "main:root" });
	expect(screen.getByRole("region", { name: "Conversation" })).not.toHaveTextContent("/compact");
	expect(screen.getByText("Compacting…")).toBeVisible();
	signal("Compacting…");
	act(() => client.invalidate(progress));
	await act(async () => calls[0].respond(202, { tokensAfter: 5 }));
	expect(field).toHaveValue("");
	expect(screen.getByText("32k / 128k")).toBeVisible();
	Object.assign(state.chat, { compactedAt: "2026-01-01T01:00:00Z", usage: { contextUsed: 0, contextWindow: 128000 } });
	act(() => client.invalidate());
	expect(await screen.findByText("0 / 128k")).toBeVisible();
	signal();
	expect(calls).toHaveLength(1);
});

it("shows positive usage alone for a provider with unknown capacity", async () => {
	await commandFixture({ usage: { contextUsed: 18055, contextWindow: 0 } as Conversation["usage"] });
	expect(screen.getByLabelText("Context · 18,055 tokens used, capacity unknown")).toHaveTextContent(/^18\.1k$/);
});

it.each([{ contextUsed: 0, contextWindow: 0 }, { contextUsed: 1, contextWindow: -1 }, { contextUsed: null, contextWindow: 100 }, { contextWindow: 10 },
	{ contextUsed: -1, contextWindow: 9 }, { contextUsed: 5.5, contextWindow: 9000 }, { contextUsed: 8, contextWindow: "1024" }])
("hides invalid context %j", async usage => {
	await commandFixture({ usage: usage as Conversation["usage"] });
	expect(screen.queryByLabelText(/^Context ·/)).toBeNull();
});

it.each(["running", "busy", "compacting", "unsupported", "unknown branch", "quote"])("blocks a typed compact command before message dispatch (%s)", async reason => {
	const { field, calls } = await commandFixture(reason === "running" ? { turns: [running] } :
		reason === "busy" ? { controller: "busy" } : reason === "unsupported" ? { capabilities: [] } :
		reason === "unknown branch" ? { activeBranchId: undefined } : reason === "compacting" ?
			{ activities: [{ activityKind: "system", kind: "activity", id: "progress", sequence: 2,
				revision: 0, createdAt: "", status: "running", summary: "Summary started", detail: { event: "compaction.started" } }] } : {});
	if (reason === "quote") fireEvent.click(button("Quote"));
	text("/compact");
	fireEvent.keyDown(field, { key: "Enter", ctrlKey: true });
	expect(button("Compact conversation")).toBeDisabled();
	expect(field).toHaveValue("/compact");
	expect(calls.filter(c => c.op !== "listSessionConversationSkills")).toEqual([]);
});

it.each(["progress", "branch", "edit"])("rechecks compact destination across %s during preflight", async change => {
	const { state, field, calls, client } = await commandFixture();
	text("/compact");
	let release: (() => void) | undefined;
	state.holdPage = done => { release = done; };
	fireEvent.click(button("Compact conversation"));
	await waitFor(() => expect(release).toBeDefined());
	state.holdPage = undefined;
	if (change === "branch") state.chat.activeBranchId = "different";
	if (change === "edit") text("Keep my newer draft");
	act(() => { client.invalidate(progress); release!(); });
	if (change === "progress") {
		await waitFor(() => expect(calls).toHaveLength(1));
		expect(calls[0].op).toBe("compactSessionConversation");
		text("New draft");
		text("/compact");
		await act(async () => calls[0].respond(202, {}));
		expect(field).toHaveValue("/compact");
	} else {
		await screen.findByText(change === "branch" ? /branch changed/ : /Draft changed/);
		expect(calls).toEqual([]);
	}
});

it.each([
	[409, "CHAT_PROVIDER_REFUSED", /No history to summarise/],
	[409, "CHAT_COMPACTION_BUSY", /current turn/],
	[409, "CHAT_COMPACTION_TARGET_CHANGED", /branch changed/],
	[409, "CHAT_COMPACTION_UNSUPPORTED", /cannot compact/],
	[404, "ROUTE_NOT_FOUND", /Update AO/],
	[504, "", /unconfirmed/],
] as const)("keeps the compact draft on %s %s", async (status, code, reason) => {
	const { calls, field, app, view, connect, client, state } = await commandFixture();
	text("/compact");
	fireEvent.click(button("Compact conversation"));
	await waitFor(() => expect(calls).toHaveLength(1));
	await act(async () => calls[0].respond(status, { code, message: "No history to summarise" }));
	expect(await screen.findByText(reason)).toBeVisible();
	signal();
	expect(field).toHaveValue("/compact");
	if (status === 504) {
		act(() => client.close());
		app.rerender(view());
		state.chat.compactedAt = "2026-01-01T01:00:00Z";
		app.rerender(view(connect()));
		await waitFor(() => expect(screen.queryByText(reason)).toBeNull());
		expect(field).toHaveValue("/compact");
	}
	expect(calls.map(c => c.op)).toEqual(["compactSessionConversation"]);
});

it.each(["/review-pr north --brief", "please /compact", "/compact with notes", "/usr/bin/git", "https://example.invalid/co",
	"`/compact`", "> /compact"])("keeps ordinary prompt text %s intact", async value => {
	const { calls } = await commandFixture();
	text(value);
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(calls[0]).toMatchObject({ op: "sendSessionConversationMessage", args: { text: value } });
	await act(async () => calls[0].respond(202, { duplicate: false }));
});

it("compacts a team member only after checking its lead", async () => {
	const { calls, field } = await commandFixture({}, { ...row, id: "child", taskParentId: row.id }, row);
	fireEvent.change(field, { target: { value: "/compact" } });
	fireEvent.click(button("Compact conversation"));
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(calls[0]).toMatchObject({ op: "compactSessionConversation", args: {
		sessionId: "child", expectedConversationId: "main", expectedActiveBranchId: "main:root",
	} });
	await act(async () => calls[0].respond(202, {}));
	expect(field).toHaveValue("");
});

it("waits for an IME to commit before interpreting a slash prompt", async () => {
	const { calls, field } = await commandFixture();
	fireEvent.compositionStart(field);
	text("/compact");
	fireEvent.keyDown(field, { key: "Enter", ctrlKey: true });
	expect(button("Compact conversation")).toBeDisabled();
	expect(calls).toEqual([]);
	fireEvent.compositionEnd(field);
	fireEvent.keyDown(field, { key: "Enter" });
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(calls[0].op).toBe("compactSessionConversation");
	await act(async () => calls[0].respond(202, {}));
});

it("refuses compaction on older hosts even if the provider supports it", async () => {
	const { field, calls } = await commandFixture({ compactionBranchGuard: undefined });
	text("/compact");
	fireEvent.keyDown(field, { key: "Enter", ctrlKey: true });
	expect(button("Compact conversation")).toBeDisabled();
	expect(screen.getByText(/Update AO/)).toBeVisible();
	expect(calls).toEqual([]);
});

it("requires the host guard on the final read even when the rendered chat offers compact", async () => {
	const { state, field, calls } = await commandFixture();
	text("/compact");
	state.chat.compactionBranchGuard = false;
	fireEvent.click(button("Compact conversation"));
	expect(await screen.findByText(/Update AO/)).toBeVisible();
	expect(field).toHaveValue("/compact");
	expect(calls).toEqual([]);
});

it("keeps a lost compact unconfirmed through stale snapshots and the preflight compaction", async () => {
	const { state, calls, field, client } = await commandFixture({ latestSequence: 10 });
	text("/compact");
	const prior = "2026-01-01T01:00:00Z";
	Object.assign(state.chat, { latestSequence: 11, compactedAt: prior, usage: { contextUsed: 24000, contextWindow: 128000 } });
	fireEvent.click(button("Compact conversation"));
	await waitFor(() => expect(calls).toHaveLength(1));
	await act(async () => calls[0].respond(504, {}));
	const warning = /Compaction unconfirmed/;
	await screen.findByText("24k / 128k");
	expect(screen.getByText(warning)).toBeVisible();
	Object.assign(state.chat, { latestSequence: 12, compactedAt: "2026-01-01T01:01:00Z" });
	await act(async () => client.invalidate());
	await waitFor(() => expect(screen.queryByText(warning)).toBeNull());
	expect(field).toHaveValue("/compact");
	expect(calls).toHaveLength(1);
});

it.each([403, 504])("keeps a later message failure (%s) visible with an unresolved compact", async status => {
	const { calls, field } = await commandFixture();
	text("/compact");
	fireEvent.click(button("Compact conversation"));
	await waitFor(() => expect(calls).toHaveLength(1));
	await act(async () => calls[0].respond(504, {}));
	await screen.findByText(/Compaction unconfirmed/);
	text("Check the trail");
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls).toHaveLength(2));
	await act(async () => calls[1].respond(status, {}));
	expect(screen.getByText(/Compaction unconfirmed/)).toBeVisible();
	expect(screen.getByRole("alert")).toHaveTextContent(status === 403 ? /Permission denied/ : /Delivery uncertain/);
	expect(field).toHaveValue("Check the trail");
	expect(calls.map(c => c.op)).toEqual(["compactSessionConversation", "sendSessionConversationMessage"]);
});

const bodyRef = { token: "a".repeat(64), format: "markdown" as const, bytes: 600000, partial: false, truncated: false };
// Match mobilePage's UTF-8 cuts, including a section that ends just before
// a four-byte character and a row projected solely due to JSON escaping.
function projected(body: string, steer = false) {
	const fixtureState = fixture();
	const { state, calls } = fixtureState;
	const raw = new TextEncoder().encode(body);
	const decoder = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true });
	function part(offset: number, limit: number) {
		let next = Math.min(offset + limit, raw.length);
		while ((raw[next] & 192) === 128) next--;
		return { offset, next, token: bodyRef.token, text: decoder.decode(raw.slice(offset, next)) };
	}
	const ref = { ...bodyRef, bytes: raw.length };
	const prefix = part(0, 320).text;
	const chat = state.chat;
	chat.mobilePage = true;
	chat.activeBranchId = "export";
	chat.messages = steer ? [] : [{ ...automation(1, prefix), origin: "daemon", bodyRef: ref }];
	if (steer) chat.activities = [{
		kind: "activity", id: "guide", sequence: 1, revision: 1, createdAt: "", status: "completed",
		activityKind: "system", summary: "Guidance", detail: { event: "steer", origin: "automation", text: prefix }, bodyRef: ref,
	}];
	async function deliver(offset = 0, override?: object, status = 200) {
		const call = calls.at(-1)!;
		expect(call).toMatchObject({ op: "getSessionConversationSection", args: { sessionId: row.id, sequence: 1, token: ref.token, offset } });
		const section = part(offset, 16384);
		await act(async () => call.respond(status, { ...section, ...override }));
		return section.next;
	}
	async function complete() {
		let next = 0;
		while (next < ref.bytes) next = await deliver(next);
	}
	return { ...fixtureState, ref, prefix, deliver, complete, part };
}

const largeFinding = envelope({ pr: prURL, comments: [
	{ author: "first", path: "a.ts", line: 47, body: "**Preserve this** " + "界".repeat(12000) + "🧭 End of finding" },
	{ author: "second", body: "Second comment" }, { author: "third", body: "Third comment" },
], reviews: [{ author: "fourth", body: "Last requested change" }] });
const largeFailure = ['CI is failing on PR #84 "Export" (route → main).', "", "Failed: Android (failed)", "",
	"Log tail (last 2 lines):", "```", "x".repeat(35000), "Expected saved route", "```", "", "Failed: Type check (failed)", "",
	"Log tail (last 1 line):", "```", "Error: no result", "```", "",
	"Use the included log tail and failure URL first; fetch full CI logs only if you need additional context. Fix the issues and push again.",
	"PR: " + prURL].join("\n");

it.each([false, true])("reads projected mixed reviews in order and restores cut details, steer=%s", async steer => {
	const { state, view, connect, complete, calls } = projected(largeFinding, steer);
	const client = connect();
	render(view(client));
	await screen.findByText("Loading feedback…");
	expect(document.querySelector(".pr-event, .document-link")).toBeNull();
	await complete();
	const article = screen.getByRole("article");
	expect(article).toHaveTextContent(/PR #84.*Review comments.*first.*a.ts:47.*Preserve this.*….*second.*View all 4 findings/);
	expect(article).not.toHaveTextContent(/Guidance|automation|End of finding|Third|Last requested/);
	fireEvent.click(button("View all 4 findings"));
	const reader = screen.getByRole("dialog");
	expect(reader).toHaveTextContent(/🧭 End of finding.*Second comment.*Third comment.*1–3 of 4/);
	fireEvent.click(button("Next findings"));
	expect(reader).toHaveTextContent(/Changes requested.*fourth.*Last requested change.*4–4 of 4/);
	state.chat.messages.push(message(2, "New response"));
	state.chat.latestSequence++;
	act(() => client.invalidate());
	await screen.findByText("New response", {}, { timeout: 2000 });
	expect(calls).toHaveLength(3);
	expect(reader).toHaveTextContent("Last requested change");
	fireEvent.click(button("Previous findings"));
	fireEvent.click(button("Return to conversation"));
	expect(document.querySelector("dialog")).toBeNull();
});

it.each([false, true])("reads projected CI with only the selected log mounted, steer=%s", async steer => {
	const { view, connect, complete } = projected(largeFailure, steer);
	render(view(connect()));
	await screen.findByText("Loading feedback…");
	await complete();
	const article = screen.getByRole("article");
	expect(article).toHaveTextContent(/CI failed.*Export.*Android.*Expected saved route.*Type check.*Error: no result/);
	expect(article).not.toHaveTextContent(/Guidance|automation|Use the included|xxxxx/);
	fireEvent.click(screen.getByText(/truncated tail/));
	await waitFor(() => expect(article.querySelector("pre")).toHaveTextContent("Expected saved route"));
	expect(article.querySelector("pre")!.textContent.length).toBe(16384);
	fireEvent.click(screen.getByText(/truncated tail/));
	await waitFor(() => expect(article.querySelector("pre")).toBeNull());
});

it("verifies the encoded-only threshold and a UTF-8 section boundary", async () => {
	const make = (value: string) => envelope({ pr: prURL, comments: [{ author: "a", body: value }], reviews: [] });
	const fill = 16383 - make("").indexOf('"body":"') - 8;
	const body = make("x".repeat(fill) + "🧭" + "\\".repeat(6000) + "complete");
	expect(Buffer.byteLength(body)).toBeLessThan(32768);
	expect(Buffer.byteLength(JSON.stringify(body))).toBeGreaterThan(32768);
	const { view, connect, deliver } = projected(body);
	render(view(connect()));
	await screen.findByText("Loading feedback…");
	expect(await deliver()).toBe(16383);
	await deliver(16383);
	fireEvent.click(button("View full feedback"));
	expect(screen.getByRole("dialog")).toHaveTextContent(/🧭.*complete/);
});

it.each(["token", "offset", "length", "empty", "unicode", "failure", "prefix"] as const)("rejects %s errors and keeps the original inert and retryable", async error => {
	const { view, connect, deliver, prefix } = projected(largeFinding);
	render(view(connect()));
	await screen.findByText("Loading feedback…");
	if (error === "prefix") await deliver(0, { text: "X" + prefix.slice(1), next: Buffer.byteLength(prefix) });
	else {
		const offset = await deliver();
		const changes = { token: { token: "b".repeat(64) }, offset: { offset: offset - 1 }, length: { next: offset + 3 },
			empty: { text: "", next: offset }, unicode: { text: "\ud800", next: offset + 3 }, failure: {} };
		await deliver(offset, changes[error], error === "failure" ? 503 : 200);
	}
	expect(document.querySelector(".pr-event, pre, .document-link")).toBeNull();
	fireEvent.click(button("Show original"));
	expect(screen.getByRole("dialog").querySelector("pre")?.textContent).toBe(prefix);
	fireEvent.click(button("Load more"));
	await deliver(0, {}, 503);
	fireEvent.click(button("Retry section"));
	await deliver();
	expect(screen.getByRole("dialog").querySelector(".document-link, a, img")).toBeNull();
	fireEvent.click(button("Return to conversation"));
	text("Still usable");
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Still usable");
});

it.each(["branch", "token"])("drops a late response after a %s change", async change => {
	const { state, view, connect, deliver, calls, part } = projected(largeFinding);
	const client = connect();
	render(view(client));
	await screen.findByText("Loading feedback…");
	const offset = await deliver();
	const pending = calls[1];
	if (change === "branch") state.chat.activeBranchId = "changed";
	else state.chat.messages[0].bodyRef = { ...bodyRef, token: "b".repeat(64) };
	act(() => client.invalidate());
	await waitFor(() => expect(calls).toHaveLength(3), { timeout: 2000 });
	await act(async () => pending.respond(200, part(offset, 16384)));
	expect(calls).toHaveLength(3);
	expect(calls[2].args).toMatchObject({ offset: 0, token: state.chat.messages[0].bodyRef!.token });
	expect(document.querySelector(".pr-event, .document-link")).toBeNull();
});

it("waits for visibility, pins every section to the reviewer and avoids duplicate reads during refresh", async () => {
	const { state, calls, view, connect, part } = projected(largeFinding, true);
	const client = connect();
	const reviewer = { reviewId: "panel", sessionId: row.id, pin: "round1", harness: "codex", name: "Reviewer",
		pr: "#84", role: "Primary", reports: [], status: "completed", readOnly: "Complete" };
	state.chat.reviewId = reviewer.reviewId;
	let reveal: () => void;
	vi.stubGlobal("IntersectionObserver", class {
		constructor(private callback: (entries: { isIntersecting: boolean }[]) => void) {}
		observe(node: HTMLElement) {
			if (node.textContent === "Loading feedback…") reveal = () => this.callback([{ isIntersecting: true }]);
		}
		disconnect() {}
	});
	onTestFinished(() => { vi.unstubAllGlobals(); });
	render(view(client, { reviewer }));
	await screen.findByText("Loading feedback…");
	expect(calls).toHaveLength(0);
	act(() => reveal());
	expect(calls).toHaveLength(1);
	state.chat.messages.push(message(2, "Reviewer response"));
	state.chat.latestSequence++;
	act(() => client.invalidate());
	await screen.findByText("Reviewer response", {}, { timeout: 2000 });
	expect(calls).toHaveLength(1);
	let offset = 0;
	for (let index = 0; index < 3; index++) {
		const section = part(offset, 16384);
		expect(calls[index]).toMatchObject({ op: "getReviewerConversationSection", args: { reviewId: "panel", sequence: 1, offset, token: bodyRef.token } });
		await act(async () => calls[index].respond(200, section));
		offset = section.next;
	}
	expect(button("View all 4 findings")).toBeVisible();
});

it("never treats a valid-looking prefix as complete when a final section is missing", async () => {
	const prefix = "Orchestrator review feedback (v1):\n" +
		JSON.stringify({ pr: prURL, comments: [{ author: "a", body: "premature" }], reviews: [] }) +
		"\n\nAddress the entire feedback set, including any feedback received while working.";
	const { view, connect, deliver } = projected(prefix + " ".repeat(33000));
	render(view(connect()));
	await screen.findByText("Loading feedback…");
	const offset = await deliver(await deliver());
	expect(document.querySelector(".pr-event, .document-link")).toBeNull();
	await deliver(offset, {}, 404);
	expect(button("Show original")).toBeVisible();
	expect(document.querySelector(".pr-event, .document-link")).toBeNull();
});

it("never hydrates projected lookalikes, omitted provenance or ordinary large entries", async () => {
	const { state, view, connect, calls, prefix, ref } = projected(largeFinding, true);
	const steer = state.chat.activities[0];
	state.chat.activities = [{ sourceTurnId: "queued" }, { origin: "human" }, { senderProjectId: "other" },
		{ messageMetadata: {} }, { origin: undefined }].map((extra, i) =>
		({ ...steer, id: "s" + i, sequence: i + 1, detail: { ...steer.detail, ...extra } }));
	state.chat.messages = [message(6, prefix), message(7, prefix, "human"), { ...automation(8, prefix), desktopDetails: true },
		{ ...automation(9, prefix), authoredByUser: true }, { ...automation(10, prefix), senderSessionId: "agent" },
		automation(11, "Ordinary report")].map(item => ({ ...item, bodyRef: ref }));
	state.chat.latestSequence = 11;
	render(view(connect()));
	await screen.findByText(/Ordinary report/);
	expect(calls).toHaveLength(0);
	expect(document.querySelector(".pr-event, .pr-more")).toBeNull();
});

it("keeps incomplete, over-budget, unknown and over-count envelopes behind literal recovery", async () => {
	const over = envelope({ pr: prURL, comments: Array(257).fill({ author: "a", body: "b".repeat(120) }), reviews: [] });
	const { state, view, connect, calls, prefix, ref, complete } = projected(over);
	state.chat.messages.push(...[{ partial: true }, { truncated: true }, { bytes: 800000 }].map((extra, i) =>
		({ ...automation(i + 2, prefix), bodyRef: { ...ref, ...extra } })), automation(5, feedback.replace("(v1)", "(v2)")));
	state.chat.latestSequence = 5;
	render(view(connect()));
	await screen.findByText("Loading feedback…");
	expect(calls).toHaveLength(1);
	await complete();
	expect(screen.getAllByText("Couldn’t format feedback")).toHaveLength(5);
	expect(document.querySelector(".pr-event, pre, .document-link")).toBeNull();
});

function largeMessage(sequence: number) {
	return { ...message(sequence, "Trail report\n\n## Ford\n\nFirst survey"), bodyRef };
}

it("opens a projected first page, quotes only the excerpt, verifies once and follows a new reply", async () => {
	const { calls, state, view, connect } = fixture();
	const client = connect();
	Object.assign(state.chat, { mobilePage: true, activeBranchId: "trail", messages: [largeMessage(1)] });
	render(view(client));
	await screen.findByText("First survey");
	expect(state.limits).toEqual([12]);
	expect(calls).toHaveLength(0);
	fireEvent.click(button("Quote excerpt"));
	text("Check again");
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(state.limits.length).toBeGreaterThan(1);
	expect(calls[0]).toMatchObject({ op: "sendSessionConversationMessage", args: {
		sessionId: row.id, text: "Check again", excerpts: [{ messageId: "1", revision: 1, text: "Trail report\n\nFord\n\nFirst survey" }],
	} });
	state.chat.messages.push(message(2, "Check again", calls[0].args.clientMessageId), message(3, "Bridge open"));
	state.chat.latestSequence = 3;
	await act(async () => { calls[0].respond(202, { duplicate: false }); client.invalidate(); });
	await screen.findByText("Bridge open", {}, { timeout: 2500 });
	expect(calls).toHaveLength(1);
	client.close();
});

it("reads the pinned revision by UTF-8 offset, retries locally and keeps a live decision and draft", async () => {
	const { state, view, calls, connect } = pending(true);
	const client = connect();
	state.chat.mobilePage = true;
	state.chat.messages = [largeMessage(1)];
	render(view(client));
	await screen.findByText("First survey");
	text("Draft on phone");
	expect(button("Allow once")).toBeEnabled();
	fireEvent.click(button("Read full reply"));
	const first = "Trail 🧭\n\n~~~ts\nconst note = ";
	const offset = new TextEncoder().encode(first).length;
	expect(calls[0]).toMatchObject({ op: "getSessionConversationSection", args: { token: bodyRef.token, sessionId: row.id, sequence: 1, offset: 0 } });
	await act(async () => calls[0].respond(200, { token: bodyRef.token, text: first, offset: 0, next: offset }));
	fireEvent.click(button("Load more"));
	expect(calls[1].args).toMatchObject({ offset });
	await act(async () => calls[1].respond(503, {}));
	fireEvent.click(button("Retry section"));
	expect(calls[2].args).toEqual(calls[1].args);
	const second = "1;\n~~~\n\n[Map](https://example.invalid)";
	await act(async () => calls[2].respond(200, { token: bodyRef.token, text: second, offset, next: offset + second.length }));
	expect(screen.getByRole("dialog").querySelector("code")).toHaveTextContent("const note = 1;");
	expect(button("Map")).toBeVisible();
	fireEvent.click(button("Load more"));
	await act(async () => calls[3].respond(200, { token: "changed", text: "Wrong revision", offset: 1, next: 15 }));
	expect(screen.queryByText("Wrong revision")).toBeNull();
	expect(screen.queryByText("Load more")).toBeNull();
	fireEvent.click(button("Return to conversation"));
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Draft on phone");
	expect(button("Allow once")).toBeEnabled();
	client.close();
});

it("keeps partial approvals inert and partial queued prompts readable without promotion", async () => {
	const { state, view, connect } = pending(true);
	const client = connect();
	state.chat.mobilePage = true;
	state.chat.activities[0].desktopDetails = true;
	Object.assign(state.chat.turns[0], { providerTurnId: "provider" });
	state.chat.capabilities = ["steer"];
	state.chat.turns.push({ id: "next", state: "queued", requestedAt: "", queuedPrompt: { messageId: "3", sequence: 3, revision: 1 } });
	state.chat.messages.push({ ...message(3, "Large input", "from-desk"), bodyRef, turnId: "next" });
	state.chat.latestSequence = 3;
	render(view(client));
	await screen.findByText(/complete request on Desktop/);
	expect(screen.queryByText("Allow once")).toBeNull();
	fireEvent.click(button(/^Show 1 queued/));
	expect(within(screen.getByRole("dialog")).getByText("Read full reply")).toBeVisible();
	expect(screen.queryByText("Steer")).toBeNull();
	client.close();
});

it("recovers a legacy one-entry LIMIT on reconnect and refuses an oversized preflight", async () => {
	const { state, view, connect, calls } = fixture();
	state.over = "LIMIT";
	const client = connect();
	const app = render(view(client));
	await screen.findByText(/older version of AO/);
	expect(state.limits).toEqual([12, 4, 1]);
	expect(screen.queryByText(/Reference ·/)).toBeNull();
	act(() => client.close());
	state.over = undefined;
	const next = connect();
	app.rerender(view(next));
	await screen.findByText("First reply");
	text("Unsent");
	state.over = "LIMIT";
	fireEvent.click(button("Send message"));
	await screen.findByText(/Refresh and try sending again/);
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Unsent");
	expect(calls).toHaveLength(0);
	next.close();
});

it("cancels an open section on branch replacement and never carries late content across", async () => {
	const { state, view, connect, calls } = fixture({ messageId: "1" });
	const client = connect();
	state.chat = { ...snapshot(), mobilePage: true, hasMoreBefore: true, oldestSequence: 2, latestSequence: 2, messages: [message(2, "Latest")] };
	state.page = { ...snapshot(), mobilePage: true, messages: [largeMessage(1)] };
	render(view(client));
	fireEvent.click(await screen.findByText("Read full reply"));
	expect(calls).toHaveLength(1);
	state.chat = { ...snapshot(), activeBranchId: "replacement" };
	act(() => client.invalidate());
	await screen.findByText("First reply", {}, { timeout: 2000 });
	await act(async () => calls[0].respond(200, { token: bodyRef.token, offset: 0, next: 4, text: "Late" }));
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(screen.queryByText("Late")).toBeNull();
	client.close();
});

it("bounds retained turns and rows and identifies the exact unloaded range", () => {
	const messages = Array.from({ length: 1500 }, (_, index) => ({ ...largeMessage(index + 1), turnId: String(index) }));
	const turns = messages.map(m => ({ id: m.turnId, state: "completed" as const, requestedAt: "" }));
	const chat = { ...snapshot(), messages, turns, latestSequence: messages.length };
	const recent = retainHistory(chat, false);
	expect(recent.messages).toHaveLength(1200);
	expect(recent.turns).toHaveLength(1200);
	expect(recent.oldestSequence).toBe(301);
	expect(recent.hasMoreBefore).toBe(true);
	const both = retainHistory(chat, true);
	expect(both.messages[599].sequence).toBe(600);
	expect(both.gaps).toEqual([901]);
	const pinned = retainHistory(chat, true, "750");
	expect(pinned.messages).toHaveLength(1200);
	expect(pinned.messages).toContain(messages[749]);
	expect(pinned.turns).toContain(turns[749]);
	expect(pinned.gaps).toEqual([738, 901]);
	expect(retainHistory(chat, true, undefined, "749").messages).toEqual(pinned.messages);
	expect(both.messages[600].sequence).toBe(901);
});

it.each([501, 409, 413])("leaves the conversation usable after a section returns %i", async status => {
	const { state, view, connect, calls } = fixture();
	const client = connect();
	state.chat = { ...snapshot(), mobilePage: true, messages: [largeMessage(1)] };
	render(view(client));
	fireEvent.click(await screen.findByText("Read full reply"));
	await act(async () => calls[0].respond(status, {}));
	expect(within(screen.getByRole("dialog")).getByRole("alert")).toBeVisible();
	expect(screen.queryByText("Load more")).toBeNull();
	fireEvent.click(button("Return to conversation"));
	text("Still writable");
	expect(button("Send message")).toBeEnabled();
	expect(calls).toHaveLength(1);
	client.close();
});

it("bounds the reader across a long code fence, then explains host truncation", async () => {
	const { state, view, calls, connect } = fixture();
	const client = connect();
	const parts = ["~~~\n" + "z".repeat(16380), ...Array(3).fill("y".repeat(16384)), "[not a link](https://example.invalid)\n~~~"];
	const ref = { ...bodyRef, bytes: parts.join("").length, truncated: true };
	state.chat = { ...snapshot(), mobilePage: true, messages: [{ ...largeMessage(1), bodyRef: ref }] };
	render(view(client));
	fireEvent.click(await screen.findByText("Read full reply"));
	let offset = 0;
	for (const [i, text] of parts.entries()) {
		if (i) fireEvent.click(button("Load more"));
		expect(calls[i].args).toMatchObject({ offset });
		await act(async () => calls[i].respond(200, { token: ref.token, offset, text, next: offset + text.length }));
		offset += text.length;
	}
	const dialog = screen.getByRole("dialog");
	expect(dialog.querySelector("code")).toHaveTextContent("not a link");
	expect(dialog.textContent!.length).toBeLessThan(1000);
	expect(within(dialog).queryByRole("button", { name: "not a link" })).toBeNull();
	expect(dialog).toHaveTextContent("The host truncated this entry");
	expect(screen.queryByText("Load more")).toBeNull();
	client.close();
});

it("quotes rendered excerpt words once and keeps complete and cut links inert", async () => {
	const { calls, state, view, connect } = fixture();
	const client = connect();
	state.chat = { ...snapshot(), mobilePage: true, messages: [{ ...largeMessage(1),
		text: "Use **bold** text\n\nOpen [the docs](https://example.com) now. [Next](https://exa" }] };
	render(view(client));
	fireEvent.click(await screen.findByLabelText("Quote excerpt"));
	text("Check");
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(calls[0].args).toMatchObject({ excerpts: [{ text: "Use bold text\n\nOpen the docs now. Next" }] });
	expect(document.querySelector(".message-text button:not(.read-body)")).toBeNull();
	client.close();
});

it("keeps a linked target and composer across a prepend that trims the middle", async () => {
	const { state, view, connect } = fixture({ messageId: "90" });
	const client = connect();
	const messages = Array.from({ length: 180 }, (_, i) => message(i + 1, i === 89 ? "Linked row" : "x".repeat(32000)));
	state.chat = { ...snapshot(), messages: messages.slice(80), hasMoreBefore: true, oldestSequence: 81, latestSequence: 180 };
	state.page = { ...snapshot(), messages: messages.slice(0, 80), latestSequence: 180 };
	render(view(client));
	await screen.findByText("Linked row");
	text("Keep my draft");
	await act(async () => fireEvent.click(screen.getByText("Earlier messages")));
	expect(screen.queryByText("Linked row")).not.toBeNull();
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Keep my draft");
	expect(document.querySelector('[data-sequence="1"]')).not.toBeNull();
	expect(document.querySelector('[data-sequence="180"]')).not.toBeNull();
	expect(screen.getAllByText(/between these entries are unloaded/)).toHaveLength(2);
	client.close();
});

it("owns output, retries and focus per call and ignores late sections across collapse and chat changes", async () => {
	const { state, view, connect, calls } = fixture();
	const client = connect();
	const [first, second] = commands(2);
	const ref = { ...bodyRef, format: "output" as const };
	const other = { ...ref, token: "b".repeat(64) };
	state.chat = { ...snapshot(), latestSequence: 3, mobilePage: true, activities: [
		{ ...first, bodyRef: ref, desktopDetails: true, detail: { ...first.detail, cwd: "/survey", rawCommand: "sh survey" } },
		{ ...second, bodyRef: other },
	] };
	render(view(client));
	const group = await screen.findByRole("button", { name: /^2 steps/ });
	const output = "Read full output";
	const closed = () => {
		expect(screen.queryByRole("button", { name: output })).toBeNull();
		expect(screen.queryByLabelText("Command")).toBeNull();
		expect(screen.queryByText(/Working directory|Original shell|Additional step|Retry section|Late/)).toBeNull();
		expect(screen.queryByRole("dialog")).toBeNull();
	};
	closed();
	fireEvent.click(group);
	closed();
	const a = button("Read file-0.md"), b = button("Read file-1.md");
	expect(within(group.parentElement!).getAllByRole("button")).toEqual([group, a, b]);
	fireEvent.click(a);
	expect(b).toHaveAttribute("aria-expanded", "false");
	const body = screen.getByRole("group", { name: "Read file-0.md" });
	expect(body.firstElementChild).toHaveTextContent("cat file-0.md");
	expect(body.children[1]).toBe(button(output));
	expect(within(body).getByText(/Additional step/)).toBeVisible();
	expect(calls).toHaveLength(0);
	fireEvent.click(button(output));
	expect(calls[0]).toMatchObject({ op: "getSessionConversationSection", args: { sequence: 2, token: ref.token, offset: 0 } });
	await act(async () => calls[0].respond(500, {}));
	fireEvent.click(button("Retry section"));
	expect(calls[1].args).toEqual(calls[0].args);
	fireEvent.click(a);
	closed();
	expect(a).toHaveFocus();
	expect(group).toHaveAttribute("aria-expanded", "true");
	fireEvent.click(b);
	expect(screen.getByLabelText("Command")).toHaveTextContent("cat file-1.md");
	const opener = button(output);
	expect(calls).toHaveLength(2);
	fireEvent.click(opener);
	expect(calls[2]).toMatchObject({ args: { sequence: 3, token: other.token } });
	await act(async () => calls[1].respond(200, { token: ref.token, offset: 0, next: 4, text: "Late" }));
	expect(screen.queryByText("Late")).toBeNull();
	await act(async () => calls[2].respond(200, { token: other.token, offset: 0, next: 4, text: "East" }));
	expect(screen.getByText("East")).toBeVisible();
	fireEvent.click(button("Return to conversation"));
	expect(opener).toHaveFocus();
	expect(a).toHaveAttribute("aria-expanded", "false");
	fireEvent.click(opener);
	state.chat = { ...state.chat, conversationId: "new", messages: [message(1, "Other chat")] };
	act(() => client.invalidate());
	await screen.findByText("Other chat");
	fireEvent.click(button(/^2 steps/));
	await act(async () => calls[3].respond(200, { token: other.token, offset: 0, next: 4, text: "Late" }));
	closed();
	expect(calls).toHaveLength(4);
	client.close();
});

it("folds an inline result with its call while keeping an open sibling and a failed step discoverable", async () => {
	const { state, view, connect, calls } = fixture();
	const [first, second, failed] = commands(3);
	state.chat.activities = [first, second, { ...failed, status: "failed", detail: { error: "Missing data", command: "cat lost" } }];
	state.chat.latestSequence = 4;
	render(view(connect()));
	fireEvent.click(await screen.findByText("2 steps"));
	const a = button("Read file-0.md"), b = button("Read file-1.md");
	fireEvent.click(a);
	fireEvent.click(button("Read full output"));
	fireEvent.click(b);
	fireEvent.click(within(b.parentElement!).getByRole("button", { name: "Read full output" }));
	fireEvent.click(a);
	expect(screen.queryByText("Result 0")).toBeNull();
	expect(screen.getByText("Result 1")).toBeVisible();
	fireEvent.click(a);
	expect(within(a.parentElement!).getByRole("button", { name: "Read full output" })).toHaveAttribute("aria-expanded", "false");
	expect(screen.queryByText("Missing data")).toBeNull();
	fireEvent.click(button(/Failed/));
	expect(screen.getByText("Missing data")).toBeVisible();
	expect(within(screen.getByText("Missing data").parentElement!).queryByRole("button")).toBeNull();
	expect(calls).toHaveLength(0);
});

it.each([false, true])("rechecks only the stale off-page command on its original branch (changed branch %s)", async changed => {
	const { state, view, calls, connect } = fixture({ messageId: "cmd" });
	const client = connect();
	const command = { id: "cmd", sequence: 1, kind: "activity" as const, activityKind: "command" as const,
		createdAt: "", summary: "npm test", detail: { command: "npm test" }, revision: 1, status: "running" as const,
		bodyRef: { ...bodyRef, format: "output" as const } };
	state.chat = { ...snapshot(), mobilePage: true, messages: [message(2, "Latest")], oldestSequence: 2, latestSequence: 2, hasMoreBefore: true };
	state.page = { ...snapshot(), mobilePage: true, messages: [], activities: [command] };
	render(view(client));
	fireEvent.click(await screen.findByRole("button", { name: /^(Ran|Running) tests/ }));
	fireEvent.click(button("Read full output"));
	await act(async () => calls[0].respond(200, { token: bodyRef.token, offset: 0, next: 3, text: "Old" }));
	fireEvent.click(button("Load more"));
	const token = "b".repeat(64);
	const earlier = vi.fn(() => ({ ...state.page!, activeBranchId: changed ? "other" : undefined,
		activities: [{ ...command, revision: 2, status: "completed" as const, bodyRef: { ...command.bodyRef, token } }] }));
	state.earlier = earlier;
	await act(async () => calls[1].respond(409, { code: "CHAT_SECTION_CHANGED" }));
	expect(earlier).toHaveBeenCalledExactlyOnceWith(2, 12);
	fireEvent.click(button("Return to conversation"));
	fireEvent.click(button("Read full output"));
	expect(calls[2].args).toMatchObject({ sequence: 1, token: changed ? bodyRef.token : token, offset: 0 });
	expect(screen.queryByText("Old")).toBeNull();
	client.close();
});

it.each(["**bold**", "__bold__", "~~gone~~", "`coding`", "[link](https://example.com)"])(
	"quotes only safe visible words when byte 320 cuts through %s", async markup => {
		const { calls, state, view, connect } = fixture();
		const client = connect();
		const words = "a".repeat(313);
		const full = words + " " + markup + " " + "x".repeat(40000);
		state.chat = { ...snapshot(), mobilePage: true, messages: [{ ...largeMessage(1), text: full.slice(0, 320) }] };
		render(view(client));
		fireEvent.click(await screen.findByLabelText("Quote excerpt"));
		text("Check");
		await waitFor(() => expect(button("Send message")).toBeEnabled());
		fireEvent.click(button("Send message"));
		await waitFor(() => expect(calls).toHaveLength(1));
		expect(calls[0].args).toMatchObject({ excerpts: [{ text: words }] });
		client.close();
	});

it("returns from a link beyond nine pages to the live tail with the same composer and draft", async () => {
	const { state, view, connect } = fixture({ messageId: "36" });
	const client = connect();
	const messages = Array.from({ length: 156 }, (_, i) => message(i + 1, i === 35 ? "Linked row" : i === 155 ? "Latest" : "x".repeat(31000)));
	const page = (before: number) => ({ ...snapshot(), messages: messages.slice(before - 7, before - 1),
		oldestSequence: before - 6, latestSequence: messages.length, hasMoreBefore: before > 7 });
	state.chat = page(157);
	const older = vi.fn(page);
	state.earlier = older;
	render(view(client));
	await screen.findByText(/linked message isn’t in this page/);
	expect(older).toHaveBeenCalledTimes(8);
	for (let i = 0; i < 12; i++) await act(async () => fireEvent.click(screen.getByText("Earlier messages")));
	expect(screen.getByText("Linked row")).toBeVisible();
	const editor = screen.getByLabelText(/^Message Codex/);
	text("Draft at the link");
	for (let i = 0; i < 3; i++) await act(async () => fireEvent.click(screen.getByText("Earlier messages")));
	const pane = document.querySelector<HTMLElement>('[aria-label="Conversation"]')!;
	Object.defineProperty(pane, "scrollHeight", { value: 3500 });
	pane.scrollTop = 500;
	older.mockClear();
	await act(async () => fireEvent.click(screen.getAllByText("Return to recent history")[0]));
	expect(screen.queryByText(/linked message isn’t in this page/)).toBeNull();
	expect(pane.scrollTop).toBe(3500);
	expect(screen.getByText("Latest")).toBeVisible();
	expect(screen.getByLabelText(/^Message Codex/)).toBe(editor);
	expect(editor).toHaveValue("Draft at the link");
	expect(older).not.toHaveBeenCalled();
	client.close();
});

it("renders terminal controls across output sections while keeping raw offsets", async () => {
	const { state, view, calls, connect } = fixture({ messageId: "cmd" });
	const client = connect();
	const parts = ["\x1b[31", "mWait\rDone\x1b[0m"];
	const ref = { ...bodyRef, format: "output" as const, bytes: parts.join("").length };
	state.chat = { ...snapshot(), mobilePage: true, messages: [], activities: [{ id: "cmd", sequence: 1, kind: "activity",
		activityKind: "command", createdAt: "", summary: "npm test", detail: { command: "npm test" },
		revision: 1, status: "completed", bodyRef: ref }] };
	render(view(client));
	fireEvent.click(await screen.findByRole("button", { name: /^(Ran|Running) tests/ }));
	fireEvent.click(button("Read full output"));
	await act(async () => calls[0].respond(200, { token: ref.token, offset: 0, next: parts[0].length, text: parts[0] }));
	fireEvent.click(button("Load more"));
	expect(calls[1].args).toMatchObject({ offset: parts[0].length });
	await act(async () => calls[1].respond(200, { token: ref.token, offset: parts[0].length, next: ref.bytes, text: parts[1] }));
	expect(screen.getByRole("dialog").querySelector("pre")?.textContent).toBe("Done");
	client.close();
});

it.each(["selection", "pointer-down", "automatic"])("sends the exact projected inline code quote from %s", async mode => {
	const { state, calls, view, connect } = fixture();
	const client = connect();
	const code = "price * count";
	state.chat = { ...snapshot(), mobilePage: true, messages: [{ ...largeMessage(1), text: "Calculate `" + code + "` today." }] };
	render(view(client));
	const quote = await screen.findByLabelText("Quote excerpt");
	if (mode !== "automatic") {
		const selection = window.getSelection()!;
		const range = document.createRange();
		range.selectNodeContents(screen.getByText(code));
		selection.removeAllRanges();
		selection.addRange(range);
		if (mode === "pointer-down") {
			fireEvent.pointerDown(quote);
			selection.removeAllRanges();
		}
	}
	fireEvent.click(quote, { detail: mode === "pointer-down" ? 1 : 0 });
	text("Check");
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(calls[0].args).toMatchObject({ excerpts: [{ text: mode === "automatic" ? "Calculate price * count today." : code }] });
	client.close();
});

it("keeps blank lines and literal headings in a projected code fence and its outgoing quote", async () => {
	const { state, calls, view, connect } = fixture();
	const client = connect();
	const code = "x = 1\n\n# keep\ny = 2";
	const start = "~~~py\n" + code + "\n~~~\n\n";
	const full = start + "x".repeat(40000);
	state.chat = { ...snapshot(), mobilePage: true, messages: [{ ...largeMessage(1), text: full.slice(0, 320) }] };
	render(view(client));
	fireEvent.click(await screen.findByLabelText("Quote excerpt"));
	expect(document.querySelector(".message-text pre code")?.textContent).toBe(code);
	expect(document.querySelector(".message-text h3")).toBeNull();
	text("Check");
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(calls[0].args).toMatchObject({ excerpts: [{ text: code + "\n\n" + full.slice(start.length, 320) }] });
	client.close();
});

it.each(["- Parent\n  - Child\n\n", "- Pa**re**nt\n  - Ch`il`d\n\n"])("separates nested blocks but keeps inline words together in the outgoing quote (%s)", async start => {
	const { state, calls, view, connect } = fixture();
	const client = connect();
	const full = start + "x".repeat(40000);
	state.chat = { ...snapshot(), mobilePage: true, messages: [{ ...largeMessage(1), text: full.slice(0, 320) }] };
	render(view(client));
	fireEvent.click(await screen.findByLabelText("Quote excerpt"));
	text("Check");
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(calls[0].args).toMatchObject({ excerpts: [{ text: "Parent\n\nChild\n\n" + full.slice(start.length, 320) }] });
	client.close();
});

it.each(["Survey agent", undefined])("keeps the automated transcript sender in the full reader (%s)", async senderDisplayName => {
	const { state, calls, view, connect } = fixture();
	const client = connect();
	state.chat = { ...snapshot(), mobilePage: true, messages: [{ ...automation(1, "Report"), senderDisplayName, bodyRef }] };
	render(view(client));
	const read = await screen.findByRole("button", { name: "Read full reply" });
	const author = senderDisplayName ?? "automation";
	expect(read.closest("article")?.querySelector(".byline strong")?.textContent).toBe(author);
	fireEvent.click(read);
	await act(async () => calls[0].respond(200, { token: bodyRef.token, offset: 0, next: 6, text: "Report" }));
	expect(screen.getByRole("dialog", { name: "Full reply" }).querySelector(".byline")?.textContent).toBe(author);
	client.close();
});

it.each(["Survey agent", undefined])("keeps the sender of an off-page projected automated prompt in a mixed queue (%s)", async senderDisplayName => {
	const { state, calls, view, connect } = fixture();
	const client = connect();
	addQueue(state.chat);
	const first = state.chat.messages[1];
	Object.assign(first, { origin: "automation", text: "Automated report", senderDisplayName, bodyRef });
	state.chat.mobilePage = true;
	state.page = { ...state.chat, messages: [first] };
	state.chat.messages = state.chat.messages.slice(2);
	state.chat.hasMoreBefore = true;
	state.chat.oldestSequence = 3;
	render(view(client));
	fireEvent.click(await screen.findByRole("button", { name: /^Show 2 queued/ }));
	const queue = screen.getByRole("dialog");
	const author = senderDisplayName ?? "automation";
	expect(queue).toHaveTextContent("1. " + author);
	expect(queue).toHaveTextContent("2. You");
	fireEvent.click(within(queue).getByText("Read full reply"));
	expect(calls[0]).toMatchObject({ op: "getSessionConversationSection", args: { sequence: 2 } });
	await act(async () => calls[0].respond(200, { token: bodyRef.token, offset: 0, next: 6, text: "Report" }));
	expect(screen.getByRole("dialog", { name: "Full reply" }).querySelector(".byline")?.textContent).toBe(author);
	fireEvent.click(button("Return to conversation"));
	expect(queue).toBeVisible();
	expect(screen.queryByText("Steer through message 2")).toBeNull();
	client.close();
});

const startedCompact: Conversation["activities"][number] = {
	kind: "activity", activityKind: "system", id: "compact", turnId: running.id, sequence: 2, revision: 1,
	createdAt: "", status: "running", summary: "Compacting conversation history", detail: { event: "compaction.started" },
};

function signal(label?: string) {
	const line = document.querySelector(".chat-work");
	expect(line?.textContent).toBe(label);
	expect(document.querySelectorAll(".chat-work .chat-lattice")).toHaveLength(label === "Working…" ? 1 : 0);
	expect(document.querySelectorAll(".chat-work[aria-live=polite]")).toHaveLength(label ? 1 : 0);
	expect(document.querySelector(".thread .chat-work")).toBeNull();
	expect(screen.queryByText("Update · Running")).toBeNull();
}

it("reopens an automatic compact, settles in place and ignores an older start in a continuing turn", async () => {
	const { state, client, app, view, connect } = await commandFixture({ controller: "busy", turns: [running],
		latestSequence: 2, activities: [startedCompact] });
	signal("Compacting…");
	const original = document.querySelector(".chat-work");
	const refresh = async () => {
		const reads = state.limits.length;
		act(() => client.invalidate(progress));
		await waitFor(() => expect(state.limits.length).toBeGreaterThan(reads));
	};
	await refresh();
	expect(document.querySelector(".chat-work")).toBe(original);
	state.chat.activities = [{ ...startedCompact, status: "completed", revision: 2, detail: { event: "compaction" } }];
	await refresh();
	expect(screen.getByText("Conversation compacted")).toBeVisible();
	signal("Working…");
	state.chat.activities = [startedCompact];
	await refresh();
	signal("Working…");
	expect(screen.getAllByText("Conversation compacted")).toHaveLength(1);
	state.chat.turns = [{ ...running, state: "completed" }];
	await refresh();
	signal();
	state.chat.turns = [running];
	await refresh();
	signal();
	state.chat.activeBranchId = "replacement";
	await refresh();
	signal("Compacting…");
	act(() => client.close());
	app.rerender(view());
	signal();
	state.chat.turns = [];
	state.chat.controller = "ready";
	app.rerender(view(connect()));
	await screen.findByRole("button", { name: "Send message" });
	signal();
});

it.each(["failed", "cancelled"] as const)("never reports success for a %s automatic compact", async status => {
	const { state, client } = await commandFixture({ controller: "busy", turns: [running],
		latestSequence: 2, activities: [startedCompact] });
	signal("Compacting…");
	state.chat.activities = [{ ...startedCompact, status, revision: 2 }];
	state.chat.turns = [{ ...running, state: status === "cancelled" ? "interrupted" : "failed" }];
	act(() => client.invalidate());
	expect(await screen.findByText("Compaction " + status)).toBeVisible();
	expect(screen.queryByText("Conversation compacted")).toBeNull();
	signal();
});

it.each([true, false])("gives the pending request priority over live steps (approval %s)", async approval => {
	const { state, connect, view } = pending(approval);
	state.chat.activities.push({ ...startedCompact, sequence: 3 }, goal(4), goal(5, true));
	state.chat.latestSequence = 5;
	render(view(connect()));
	expect(await screen.findByText(approval ? "Permission needed" : "Answer needed")).toBeVisible();
	expect(button(approval ? "Allow once" : "Choose answer")).toBeEnabled();
	signal("Waiting for input");
});

it("keeps quiet work and empty streams visible alongside queue actions and clears them on a gap", async () => {
	const { state, connect, view } = fixture();
	addQueue(state.chat);
	state.chat.messages.push({ ...message(++state.chat.latestSequence, ""), streaming: true, turnId: running.id });
	state.chat.activities = [{ ...startedCompact, turnId: "past" }];
	const client = connect();
	render(view(client));
	await screen.findByText("Working…");
	signal("Working…");
	text("Next survey");
	expect(button("Queue message")).toBeEnabled();
	expect(button("Steer")).toBeEnabled();
	fireEvent.click(button("More"));
	expect(button("Interrupt response")).toBeEnabled();
	act(() => client.loseContinuity());
	signal();
});

it.each(["queued", "rolled back", "recovering", "interrupted", "idle"])("has no activity line for %s evidence", async state => {
	const { state: { chat }, view, connect } = fixture();
	Object.assign(chat, {
		controller: state === "recovering" ? "recovering" : "busy", latestSequence: 2,
		turns: state === "idle" ? [] : [{ ...running, rolledBack: state === "rolled back",
			state: state === "queued" || state === "interrupted" ? state : "running" }],
		threadState: { waitingOn: ["waiting_on_approval"] },
		activities: [startedCompact],
	});
	render(view(connect()));
	expect(await screen.findByText(chat.messages[0].text)).toBeVisible();
	signal();
});

it("shows a workflow child's stream without granting write access and stops on connection loss", async () => {
	const child = { ...row, id: "survey", taskParentId: row.id, interactionState: "workflow" as const };
	const { state, view, connect } = fixture({ turnId: running.id }, child, row);
	Object.assign(state.chat, { sessionId: child.id, turns: [running], controller: "busy",
		messages: [{ ...message(1, "Checking the bridge"), streaming: true, turnId: running.id }] });
	const client = connect();
	render(view(client));
	await screen.findByText("Checking the bridge");
	const pane = within(screen.getByRole("region", { name: "Conversation" }));
	expect(pane.queryByText("Writing…")).toBeNull();
	signal("Writing…");
	expect(screen.getByText(/Workflow assignment/)).toBeVisible();
	expect(screen.queryByRole("textbox")).toBeNull();
	expect(screen.queryByRole("button", { name: "Queue message" })).toBeNull();
	act(() => client.loseContinuity());
	expect(pane.queryByText("Writing…")).toBeNull();
	signal();
});

it("keeps the earlier parallel command live when the later one finishes first", async () => {
	const command = (sequence: number, file: string) => ({ ...startedCompact, activityKind: "command" as const,
		id: file, summary: "Read", sequence, detail: { command: "cat " + file } });
	const first = command(2, "first.md"), second = command(3, "second.md");
	const { state, client } = await commandFixture({ turns: [running], controller: "busy",
		activities: [first, second], latestSequence: 3 });
	signal("Running command…");
	fireEvent.click(screen.getByText("2 steps"));
	const summary = document.querySelector(".step-title")!;
	expect(summary).toHaveTextContent(/^2 steps$/);
	signal("Running command…");
	state.chat.activities = [first, { ...second, revision: 2, status: "completed" }];
	act(() => client.invalidate(progress));
	await waitFor(() => expect(summary).toHaveTextContent("second.md"));
	expect(summary).not.toHaveTextContent("first.md");
	signal("Running command…");
	fireEvent.click(summary);
	signal("Running command…");
});

it.each(["started", "idle", "lost"])("retains the accepted compact across a lagging head until %s", async outcome => {
	const { state, client, calls } = await commandFixture();
	text("/compact");
	fireEvent.click(button("Compact conversation"));
	await waitFor(() => expect(calls).toHaveLength(1));
	const slot = document.querySelector(".chat-work");
	const reads = state.limits.length;
	await act(async () => calls[0].respond(202, {}));
	expect(document.querySelector(".chat-work")).toBe(slot);
	await waitFor(() => expect(state.limits.length).toBeGreaterThan(reads));
	expect(document.querySelector(".chat-work")).toBe(slot);
	if (outcome === "lost") {
		act(() => client.loseContinuity());
		signal();
		return;
	}
	if (outcome === "started") Object.assign(state.chat, { controller: "busy", turns: [running],
		latestSequence: 2, activities: [startedCompact] });
	const count = state.limits.length;
	act(() => client.invalidate(progress));
	await waitFor(() => expect(state.limits.length).toBeGreaterThan(count));
	if (outcome === "started") {
		signal("Compacting…");
		expect(document.querySelector(".chat-work")).toBe(slot);
	} else signal();
	expect(screen.queryByText("Conversation compacted")).toBeNull();
});

function outside(approval = true) {
	const f = pending(approval);
	const { state } = f;
	const page = { ...state.chat, activeBranchId: "root", latestSequence: 14, mobilePage: true,
		threadState: { waitingOn: [approval ? "waiting_on_approval" : "waiting_on_user_input"] } };
	state.chat = { ...page, oldestSequence: 3, hasMoreBefore: true, activities: [],
		messages: Array.from({ length: 12 }, (_, i) => message(3 + i, "Newer " + i)) };
	const reads: number[] = [];
	state.earlier = before => { reads.push(before); return page; };
	return { ...f, page, reads };
}

it.each([true, false])("discovers an off-page decision without a route pin and retires it in place (approval %s)", async approval => {
	const refresh = controlConversationRefresh();
	const { view, connect, state, calls, page, reads } = outside(approval);
	const client = connect();
	render(view(client));
	await act(() => vi.advanceTimersByTimeAsync(0));
	const label = approval ? "Approval needed" : "Answer needed";
	const action = approval ? "Allow once" : "Choose answer";
	expect(reads).toEqual([3]);
	expect(screen.queryByText(action)).toBeNull();
	expect(document.querySelectorAll(".chat-work")).toHaveLength(1);
	text("Keep the old markers.");
	fireEvent.click(button(label));
	expect(button(action)).toBeEnabled();
	expect(screen.queryByRole("button", { name: label })).toBeNull();
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(screen.getByDisplayValue("Keep the old markers.")).not.toHaveFocus();
	if (approval) {
		fireEvent.click(button(action));
		expect(screen.getByRole("dialog")).toBeVisible();
	}
	page.activities[0].status = "resolved";
	page.activities[0].revision++;
	state.chat.threadState = undefined;
	act(() => client.invalidate());
	await refresh();
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(screen.queryByText(action)).toBeNull();
	signal("Working…");
	expect(calls).toHaveLength(0);
	expect(reads).toEqual([3, 3]);
});

it.each(["branch", "session", "turn", "wrong kind", "missing id", "empty", "old revision"])(
	"leaves an unverified wait passive after %s", async reason => {
	const { view, connect, page, calls } = outside();
	const request = page.activities[0];
	if (reason === "branch") page.activeBranchId = "other";
	if (reason === "session") page.sessionId = "other";
	if (reason === "turn") page.turns = [{ ...running, providerTurnId: "next" }];
	if (reason === "wrong kind") request.activityKind = "user_input";
	if (reason === "missing id") delete request.requestId;
	if (reason === "empty") page.activities = [];
	if (reason === "old revision") request.revision = -1;
	render(view(connect()));
	await screen.findByText("Waiting for input");
	await waitFor(() => expect(button("Earlier messages")).toHaveAttribute("aria-busy", "false"));
	expect(screen.queryByText("Approval needed")).toBeNull();
	expect(screen.queryByText("Allow once")).toBeNull();
	expect(screen.getByText("Waiting for input").closest("button")).toBeNull();
	expect(document.querySelectorAll(".chat-work")).toHaveLength(1);
	expect(calls).toHaveLength(0);
});

it.each(["LIMIT", metadataLimit] as const)("keeps a verified head and retries a blocked request page (%s)", async failure => {
	const { view, connect, state, page, calls } = outside();
	const history = vi.fn((): PageLimit => failure);
	state.earlier = history;
	render(view(connect()));
	const retry = await screen.findByRole("button", { name: "Retry earlier messages" });
	expect(history.mock.calls).toEqual([[3, 12], [3, 4], [3, 1]]);
	expect(screen.getByText("Newer 11")).toBeVisible();
	expect(screen.getByText("Waiting for input")).toBeVisible();
	expect(screen.queryByText("Approval needed")).toBeNull();
	expect(screen.queryByText("Allow once")).toBeNull();
	state.earlier = () => page;
	fireEvent.click(retry);
	expect(await screen.findByRole("button", { name: "Allow once" })).toBeEnabled();
	expect(screen.queryByText("Earlier messages unavailable")).toBeNull();
	expect(calls).toHaveLength(0);
});

it("keeps the manual cursor available when only a deeper request page exceeds the limit", async () => {
	const { view, connect, state, calls } = outside();
	const history = vi.fn((before: number): Conversation | PageLimit => before === 3 ?
		{ ...state.chat, oldestSequence: 2, messages: [message(2, "Earlier reply")] } : metadataLimit);
	state.earlier = history;
	render(view(connect()));
	await waitFor(() => expect(history).toHaveBeenCalledTimes(4));
	expect(history.mock.calls).toEqual([[3, 12], [2, 12], [2, 4], [2, 1]]);
	expect(screen.getByText("Waiting for input")).toBeVisible();
	fireEvent.click(button("Earlier messages"));
	expect(await screen.findByText("Earlier reply")).toBeVisible();
	expect(screen.queryByText("Earlier messages unavailable")).toBeNull();
	expect(calls).toHaveLength(0);
});

it("bounds a provider-only lookup across unchanged live reads and keeps manual paging", async () => {
	const refresh = controlConversationRefresh();
	const { view, connect, state } = outside();
	state.chat.oldestSequence = 50;
	state.chat.latestSequence = 61;
	state.chat.messages = Array.from({ length: 12 }, (_, i) => message(50 + i, "Newer " + i));
	const cursors: number[] = [];
	state.earlier = before => {
		cursors.push(before);
		return { ...state.chat, oldestSequence: before - 1, messages: [message(before - 1, "Earlier")] };
	};
	const client = connect();
	render(view(client));
	await act(() => vi.advanceTimersByTimeAsync(2100));
	expect(cursors).toEqual([50, 49, 48, 47]);
	state.chat.messages.shift();
	state.chat.oldestSequence++;
	state.chat.messages.push({ ...message(++state.chat.latestSequence, "Follow up", "desk"), turnId: "next" });
	state.chat.turns.push({ id: "next", requestedAt: "", state: "queued",
		queuedPrompt: { messageId: "62", revision: 1, sequence: 62 } });
	act(() => client.invalidate());
	await refresh();
	expect(button(/^Show 1 queued/)).toBeEnabled();
	expect(cursors).toEqual([50, 49, 48, 47]);
	expect(screen.getByText("Waiting for input")).toBeVisible();
	fireEvent.click(button("Earlier messages"));
	await act(() => vi.advanceTimersByTimeAsync(0));
	expect(cursors[4]).toBe(50);
	expect(screen.getByText("Earlier")).toBeVisible();
	state.chat.threadState = undefined;
	act(() => client.invalidate());
	await refresh();
	signal("Working…");
});

it.each(["poll first", "page first", "withdrawn"])("merges a held request lookup across a poll (%s)", async order => {
	controlConversationRefresh();
	const { state, connect, view, calls, page } = outside();
	let release!: () => void;
	let releasePoll!: () => void;
	let lookups = 0;
	state.earlier = () => {
		lookups++;
		state.holdPage = send => { release = send; };
		return page;
	};
	const client = connect();
	render(view(client));
	await act(() => vi.advanceTimersByTimeAsync(0));
	expect(screen.getByText("Waiting for input")).toBeVisible();
	state.holdPage = send => { releasePoll = send; };
	if (order === "withdrawn") state.chat.threadState = undefined;
	state.chat.messages[0].text = "Revised at same sequence";
	await act(() => vi.advanceTimersByTimeAsync(900));
	state.holdPage = undefined;
	if (order === "page first") await act(async () => release());
	await act(async () => releasePoll());
	expect(screen.getByText("Revised at same sequence")).toBeVisible();
	if (order !== "page first") await act(async () => release());
	expect(lookups).toBe(1);
	if (order !== "withdrawn") {
		fireEvent.click(button("Approval needed"));
		expect(button("Allow once")).toBeEnabled();
		expect(screen.getByText("Revised at same sequence")).toBeVisible();
	} else {
		signal("Working…");
		expect(screen.queryByText("Approval needed")).toBeNull();
	}
	expect(calls).toHaveLength(0);
});

const reference = { project: "park", task: "one", agent: "one", created: "now", agentCreated: "now",
	kind: "approval" as const, chat: true, title: "one", ref: "first", revision: 3 };

it.each([{ project: "other" }, { created: "other" }, { agentCreated: "other" }, { agent: "other" },
	{ status: "unread" }, { kind: "gate" as const }, { kind: "needs_input" as const }])(
	"ignores unrelated Inbox evidence %j", async patch => {
	const { state, connect, view, reads } = outside();
	state.chat.threadState = undefined;
	render(view(connect(), { inbox: { complete: true, currentRows: [{ ...reference, ...patch }] } }));
	await screen.findByText("Working…");
	expect(reads).toEqual([]);
});

it("requires the live Inbox reference and retires its review on withdrawal from a complete window", async () => {
	const { state, connect, view, page, calls } = outside();
	state.chat.threadState = undefined;
	const client = connect();
	const app = render(view(client, { inbox: { complete: true, currentRows: [{ ...reference, ref: "unrelated" }] } }));
	await screen.findByText("Waiting for input");
	expect(screen.queryByText("Approval needed")).toBeNull();
	app.rerender(view(client, { inbox: { complete: true, currentRows: [{ ...reference, revision: 4 }] } }));
	await waitFor(() => expect(button("Earlier messages")).toBeEnabled());
	expect(screen.queryByText("Approval needed")).toBeNull();
	app.rerender(view(client, { inbox: { complete: true, currentRows: [reference] } }));
	fireEvent.click(await screen.findByRole("button", { name: "Approval needed" }));
	fireEvent.click(button("Allow once"));
	app.rerender(view(client, { inbox: { complete: false, currentRows: [] } }));
	expect(screen.getByRole("dialog")).toBeVisible();
	app.rerender(view(client, { inbox: { complete: true, currentRows: [] } }));
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(screen.queryByText("Allow once")).toBeNull();
	expect(page.activities[0].status).toBe("pending");
	signal("Working…");
	expect(calls).toHaveLength(0);
});

it("keeps a stable decision across list reorder and advances on settlement", async () => {
	const refresh = controlConversationRefresh();
	const { state, view, connect } = pending();
	const first = state.chat.activities[0];
	state.chat.activities.push({ ...first, id: "second", requestId: "permit", sequence: 3, detail: permission, activityKind: "approval" });
	state.chat.latestSequence++;
	const client = connect();
	const observed = new Set<Element>();
	vi.stubGlobal("IntersectionObserver", class {
		observe(node: Element) { observed.add(node); }
		disconnect() { observed.clear(); }
	});
	onTestFinished(() => { vi.unstubAllGlobals(); });
	const app = render(view(client));
	await act(() => vi.advanceTimersByTimeAsync(0));
	expect(button("Answer needed")).toBeEnabled();
	expect([...observed][0]).toHaveAttribute("data-anchor", first.id);
	state.chat.activities.reverse();
	act(() => client.invalidate());
	await refresh();
	expect(button("Answer needed")).toBeEnabled();
	first.status = "resolved";
	act(() => client.invalidate());
	await refresh();
	expect(button("Approval needed")).toBeEnabled();
	expect(document.querySelectorAll(".chat-work")).toHaveLength(1);
	app.rerender(view());
	expect(screen.queryByText("Approval needed")).toBeNull();
	expect(button("Allow once")).toBeDisabled();
});

it.each(["revision", "branch", "request", "settled", "desktop"])(
	"revalidates a navigated permission on its original page before posting (%s)", async change => {
	const { view, connect, page, calls } = outside();
	render(view(connect()));
	fireEvent.click(await screen.findByRole("button", { name: "Approval needed" }));
	fireEvent.click(button("Allow once"));
	if (change === "revision") page.activities[0].revision++;
	if (change === "branch") page.activeBranchId = "another";
	if (change === "request") page.activities[0].requestId = "another";
	if (change === "settled") page.activities[0].status = "resolved";
	if (change === "desktop") page.activities[0].desktopDetails = true;
	fireEvent.click(within(screen.getByRole("dialog")).getByText("Allow once"));
	await screen.findByText(/Request changed or refused/);
	expect(calls).toHaveLength(0);
});

it("keeps a live permission when it moves off the head, then drops confirmation if verification fails", async () => {
	const refresh = controlConversationRefresh();
	const { state, connect, view, page, reads, calls } = outside();
	const head = state.chat;
	state.chat = { ...page, latestSequence: 2 };
	const client = connect();
	render(view(client));
	await act(() => vi.advanceTimersByTimeAsync(0));
	fireEvent.click(button("Allow once"));
	state.chat = head;
	act(() => client.invalidate());
	await refresh();
	expect(reads).toEqual([3]);
	expect(screen.getByRole("dialog")).toBeVisible();
	state.earlier = () => "LIMIT";
	act(() => client.invalidate());
	await refresh();
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(screen.queryByText("Allow once")).toBeNull();
	expect(screen.getByText(/complete request on Desktop/)).toBeVisible();
	expect(screen.getByText("Waiting for input")).toBeVisible();
	expect(calls).toHaveLength(0);
});

it("does not surface a request or read ahead in read-only Chat", async () => {
	const { view, connect, state } = fixture(undefined, { ...row, interactionState: "blocked" });
	state.chat = outside().state.chat;
	const read = vi.fn(() => outside().page);
	state.earlier = read;
	render(view(connect()));
	await screen.findByText(/Read-only/);
	expect(document.querySelector(".chat-work")).toBeNull();
	expect(button("Earlier messages")).toBeEnabled();
	expect(read).not.toHaveBeenCalled();
});

it("keeps prompt, steer, clipboard and quote sources intact alongside rendered emoji", async () => {
	const { state, view, connect, calls } = fixture();
	const body = "🤖 **:robot:** passed! ``a  `b` :robot:``\n\n~~~\n:robot:\n~~~";
	state.chat.messages = [message(1, "Check :robot: `:robot:`", "human"), message(3, body)];
	state.chat.activities = [{ kind: "activity", id: "steer", sequence: 2, revision: 1, createdAt: "", status: "completed",
		activityKind: "system", summary: "Steer", detail: { event: "steer", origin: "human", text: "And :white_check_mark:!" } }];
	state.chat.latestSequence = 3;
	render(view(connect()));
	await screen.findByLabelText("Quote");
	expect([...document.querySelectorAll(".human .message-text")].map(el => el.textContent)).toEqual(["Check 🤖 :robot:", "And ✅!"]);
	const reply = document.querySelector<HTMLElement>('[data-anchor="3"] .message-text')!;
	const selection = window.getSelection()!;
	function copy(node: HTMLElement) {
		const range = document.createRange();
		range.selectNodeContents(node);
		selection.removeAllRanges();
		selection.addRange(range);
		const setData = vi.fn();
		fireEvent.copy(node, { clipboardData: { setData } });
		return setData;
	}
	// Preserve the selection’s own block separators (jsdom inserts none).
	expect(copy(reply)).toHaveBeenCalledWith("text/plain", selection.toString().replace("🤖 🤖", "🤖 :robot:"));
	expect(copy(reply.querySelector("p")!)).toHaveBeenCalledWith("text/plain", "🤖 :robot: passed! a  `b` :robot:");
	expect(copy(reply.querySelector("strong span")!)).toHaveBeenCalledWith("text/plain", ":robot:");
	fireEvent.click(button("Quote"));
	selection.removeAllRanges();
	text("Check");
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(calls[0].args).toMatchObject({ excerpts: [{ text: ":robot:" }] });
	expect(state.chat.messages[1].text).toBe(body);
});

function goal(sequence: number, clear = false): Conversation["activities"][number] {
	return { kind: "activity", id: "goal-" + sequence, activityKind: "system", status: "completed", turnId: "live",
		sequence, revision: 1, createdAt: "2026-12-29T08:00:00Z", summary: "Goal updated",
		detail: { event: "goal.updated", goal: clear ? null : { objective: "Check progress" } } };
}

it("omits snapshots and clears before grouping without hiding decisions, real updates or completion", async () => {
	const { state, view, connect } = fixture();
	const thought = (n: number) => ({ ...goal(n), activityKind: "reasoning" as const, summary: "Thought", detail: {} });
	state.chat = { ...snapshot(), latestSequence: 12, messages: [message(1, "Goal updated", "human"), message(12, "Finished")],
		activities: [goal(2), goal(3), goal(4, true), thought(5), goal(6), thought(7),
			{ ...goal(8), summary: "Task completed", detail: { event: "task.completed" } },
			{ ...goal(9), summary: "Unknown event", detail: { event: "goal.updated.extra" } },
			{ ...goal(10), activityKind: "error", status: "failed", summary: "Failed to save" },
			{ ...goal(11), activityKind: "approval", status: "pending", requestId: "confirm", summary: "Allow changes?", detail: {} }] };
	render(view(connect()));
	await screen.findByText("Finished");
	expect(screen.getAllByText("Goal updated")).toHaveLength(1);
	expect(screen.getAllByText("Update · Completed")).toHaveLength(2);
	for (const value of ["Task completed", "Failed to save", "Unknown event", "Allow changes?"]) expect(screen.getByText(value)).toBeVisible();
	expect(button(/^2 steps/)).toHaveTextContent("Thought");
	expect(document.querySelectorAll(".thread .byline")).toHaveLength(1);
	expect(document.querySelector('[data-anchor="goal-4"]')).toBeNull();
});

it("pages past goal-only history using raw cursors and joins visible steps across the boundary", async () => {
	const { state, view, connect } = fixture();
	const thought = (n: number) => ({ ...goal(n), activityKind: "reasoning" as const, summary: "Thought", detail: {} });
	const prompt = { ...message(7, "Next request", "next"), createdAt: "2026-12-30T08:00:00Z" };
	state.chat = { ...snapshot(), oldestSequence: 5, latestSequence: 7, hasMoreBefore: true, messages: [prompt],
		activities: [goal(5, true), thought(6)] };
	const cursors: number[] = [];
	state.earlier = before => {
		cursors.push(before);
		return before === 5 ? { ...snapshot(), oldestSequence: 3, latestSequence: 7, hasMoreBefore: true, messages: [], activities: [goal(3), goal(4)] } :
			{ ...snapshot(), latestSequence: 7, messages: [{ ...message(1, "Original"), createdAt: "2026-12-28T08:00:00Z" }], activities: [thought(2)] };
	};
	render(view(connect()));
	await screen.findByText("Next request");
	for (let i = 0; i < 2; i++) await act(async () => fireEvent.click(button("Earlier messages")));
	expect(cursors).toEqual([5, 3]);
	expect(await screen.findByText("Original")).toBeVisible();
	expect(button(/^2 steps/)).toHaveTextContent("Thought");
	expect(document.querySelectorAll(".thread .day")).toHaveLength(1);
	expect(document.querySelector(".thread .day")).toHaveAttribute("datetime", prompt.createdAt);
	expect(screen.queryByText(/Goal updated|Update · Completed|No messages yet|unloaded/)).toBeNull();
	expect(document.querySelector('[data-anchor="7"]')).toHaveTextContent("Next request");
	expect(state.chat.activities[0].detail?.event).toBe("goal.updated");
});

it("keeps working through a goal-only page and shows the next prompt and streamed answer once", async () => {
	const { state, view, connect } = fixture();
	state.chat = { ...snapshot(), messages: [], activities: [goal(1), goal(2, true)], latestSequence: 2,
		controller: "busy", turns: [running] };
	const client = connect();
	render(view(client));
	await screen.findByText("Working…");
	expect(screen.queryByText(/Completed|Goal updated|No messages yet/)).toBeNull();
	state.chat = { ...state.chat, latestSequence: 5, activities: [...state.chat.activities, goal(5)],
		messages: [message(3, "Continue", "user"), { ...message(4, "Ready :rob"), streaming: true, turnId: running.id }] };
	act(() => client.invalidate());
	await screen.findByText("Ready :rob");
	state.chat.messages[1] = { ...state.chat.messages[1], text: "Ready :robot:", revision: 2 };
	act(() => client.invalidate());
	await waitFor(() => expect(document.querySelector('[data-anchor="4"]')).toHaveTextContent("Ready 🤖"));
	expect(screen.getByText("Continue")).toBeVisible();
	expect(document.querySelectorAll(".thread .byline")).toHaveLength(1);
	expect(screen.queryByText(/Completed|Goal updated|No messages yet/)).toBeNull();
	expect(document.querySelector(".thread .day")).toBeNull();
});

it("copies only the visible word when a hidden link definition follows it", async () => {
	const { state, view, connect } = fixture();
	state.chat.messages = [message(1, "Ready\n\n[internal]: https://example.org/private")];
	render(view(connect()));
	const word = await screen.findByText("Ready");
	const range = document.createRange();
	range.selectNodeContents(word);
	const selection = window.getSelection()!;
	selection.removeAllRanges();
	selection.addRange(range);
	const setData = vi.fn();
	expect(selection.toString()).toBe("Ready");
	expect(fireEvent.copy(word, { clipboardData: { setData } })).toBe(true);
	expect(setData).not.toHaveBeenCalled();
	selection.removeAllRanges();
});

it("renders the same emoji and literals in a long finding preview and full feedback", async () => {
	const { state, view, connect } = fixture();
	const url = "https://example.org/?q=(:robot:)";
	const body = ":white_check_mark: **:robot:** `:robot:` \\:robot: " + url + " " + "Checked. ".repeat(60) + "Done.";
	state.chat.messages = [automation(1, envelope({ pr: prURL, comments: [{ author: "casey", body }], reviews: [] }))];
	render(view(connect()));
	const more = await screen.findByRole("button", { name: "View full feedback" });
	const preview = document.querySelector(".pr-findings p")!;
	const opening = "✅ 🤖 :robot: :robot: " + url;
	expect(preview.textContent).toMatch(/^✅/);
	expect(preview).toHaveTextContent(opening);
	expect(preview.querySelector("code")).toHaveTextContent(":robot:");
	expect(preview.querySelector("button")).toBeNull();
	expect(preview).not.toHaveTextContent("Done.");
	fireEvent.click(more);
	const reader = screen.getByRole("dialog");
	expect(reader).toHaveTextContent(opening);
	expect(reader).toHaveTextContent("Done.");
	expect(reader.querySelector("code")).toHaveTextContent(":robot:");
});

const promptImage = { projectId: "park", createdAt: "now", name: "Shared name.png", bytes: 12, mimeType: "image/png",
	identity: "attachment-" + "a".repeat(64) + ".png", token: "b".repeat(64) };

it.each(["worker", "orchestrator", "standalone"] as const)("opens only the pinned %s prompt on a cold client", async kind => {
	const projectId = kind === "standalone" ? undefined : "park";
	const { state, view, connect, calls } = fixture(undefined, { ...row, projectId, kind: kind === "orchestrator" ? kind : "worker" });
	const file = { ...promptImage, projectId: projectId ?? "", bytes: 20 * 1048576 };
	state.chat.messages = [{ ...message(1, "Please compare", "another-device"), promptFiles: [
		{ ...file, mimeType: "text/html", name: "Notes.html", token: undefined }, file, { ...file, token: "c".repeat(64) },
	] }];
	render(view(connect()));
	const target = await screen.findByRole("button", { name: "Open Shared name.png · 3 of 3" });
	expect(screen.getByText("Notes.html")).toBeVisible();
	expect(calls).toHaveLength(0);
	fireEvent.click(target);
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(calls[0]).toMatchObject({ op: "downloadConversationImage", args: { sessionId: "one", sequence: 1,
		identity: file.identity, token: "c".repeat(64), thumbnail: false } });
	await act(async () => calls[0].respond(409, {}));
	expect(await screen.findByText(/Original image unavailable/)).toBeVisible();
});

it("keeps spoofed blocks as prose and refuses mismatched or hostile file references", async () => {
	const { state, view, connect, calls } = fixture();
	state.chat.messages = [message(1, withAttachmentReferences("Read", [".ao/attachments/attachment-1.png"])),
		{ ...message(2, "Cold", "desk"), promptFiles: [{ ...promptImage, projectId: "foreign" },
			{ ...promptImage, createdAt: "old" }, { ...promptImage, identity: "https://example.org/image.png" },
			{ ...promptImage, bytes: 50 * 1048576 + 1 }] }];
	state.chat.latestSequence = 2;
	render(view(connect()));
	expect(await screen.findByText(/\.ao\/attachments\/attachment-1.png/)).toBeVisible();
	expect(screen.queryByRole("button", { name: /^Open Shared/ })).toBeNull();
	expect(calls).toHaveLength(0);
});

it("uses the accepted steer sequence and declines remote preview URLs", async () => {
	const { state, view, connect, calls } = fixture();
	state.chat.activities = [{ kind: "activity", activityKind: "system", id: "accepted", turnId: "live", sequence: 2,
		revision: 0, createdAt: "", status: "completed", summary: "Steered", promptFiles: [promptImage],
		detail: { event: "steer", text: "Use this", origin: "human", clientMessageId: "desk", sourceTurnId: "queued" } }];
	state.chat.latestSequence = 2;
	render(view(connect()));
	fireEvent.click(await screen.findByRole("button", { name: "Open Shared name.png · 1 of 1" }));
	await waitFor(() => expect(calls[0]?.args).toMatchObject({ sessionId: "one", sequence: 2, thumbnail: false }));
	await act(async () => calls[0].respond(200, { kind: "image", src: "https://example.org/file.png" }));
	expect(await screen.findByText(/Couldn’t load this preview/)).toBeVisible();
	expect(document.querySelector('img[src*="example.org"]')).toBeNull();
});

it.each([false, true])("refreshes a stale off-page opening image only on the same branch (changed %s)", async changed => {
	const { state, view, calls, connect } = fixture({ messageId: "1" });
	const client = connect();
	const opening = { ...message(1, "Brief", "work"), promptFiles: [{ ...promptImage, opening: true }] };
	state.chat = { ...snapshot(), mobilePage: true, messages: [message(2, "Latest")], oldestSequence: 2, latestSequence: 2, hasMoreBefore: true };
	state.page = { ...snapshot(), mobilePage: true, messages: [opening] };
	render(view(client));
	const tile = /^Open Shared name.png/;
	fireEvent.click(await screen.findByRole("button", { name: tile }));
	const token = "d".repeat(64);
	const earlier = vi.fn(() => ({ ...state.page!, activeBranchId: changed ? "other" : undefined,
		messages: [{ ...opening, promptFiles: [{ ...promptImage, opening: true, token }] }] }));
	state.earlier = earlier;
	await act(async () => calls[0].respond(409, { code: "CHAT_IMAGE_CHANGED" }));
	expect(earlier).toHaveBeenCalledExactlyOnceWith(2, 12);
	expect(screen.queryByText("Retry preview")).toBeNull();
	fireEvent.click(button("Close Shared name.png"));
	fireEvent.click(await screen.findByRole("button", { name: tile }));
	expect(calls[1].args).toMatchObject({ sequence: 1, token: changed ? promptImage.token : token });
	client.close();
});

it("keeps a staged attachment-only queued message steerable using its stored footer", async () => {
	const { state, view, connect } = fixture();
	addQueue(state.chat);
	Object.assign(state.chat.messages[1], { text: "", promptFiles: [promptImage], hasStoredText: true });
	render(view(connect()));
	fireEvent.click(await screen.findByRole("button", { name: /^Show 2 queued.*Shared name.png/ }));
	expect(within(screen.getByRole("dialog")).getByRole("button", { name: "Steer" })).toBeEnabled();
	expect(screen.queryByText(/requires text/)).toBeNull();
});

it("refreshes a conflicted thumbnail without opening an original", async () => {
	const { state, view, calls, connect } = fixture({ messageId: "1" });
	const opening = { ...message(1, "Brief", "work"), promptFiles: [promptImage] };
	state.chat = { ...snapshot(), mobilePage: true, messages: [message(2, "Latest")], oldestSequence: 2, latestSequence: 2, hasMoreBefore: true };
	state.page = { ...snapshot(), mobilePage: true, messages: [opening] };
	vi.stubGlobal("IntersectionObserver", class {
		constructor(private notify: (entries: { isIntersecting: boolean }[]) => void) {}
		observe(node: Element) { if (node.matches(".prompt-tile")) this.notify([{ isIntersecting: true }]); }
		disconnect() {}
	});
	onTestFinished(() => { vi.unstubAllGlobals(); });
	render(view(connect()));
	await waitFor(() => expect(calls[0]?.args).toMatchObject({ sequence: 1, token: promptImage.token, thumbnail: true }));
	const token = "e".repeat(64);
	state.page.messages = [{ ...opening, promptFiles: [{ ...promptImage, token }] }];
	await act(async () => calls[0].respond(409, { code: "CHAT_IMAGE_CHANGED" }));
	await waitFor(() => expect(calls[1]?.args).toMatchObject({ sequence: 1, token, thumbnail: true }));
	expect(calls).toHaveLength(2);
});

const brief = { ...promptImage, name: "Brief.md", mimeType: "text/markdown", token: undefined };
const notes = { ...brief, name: "Notes.txt", mimeType: "text/plain" };
const secondImage = { ...promptImage, token: "c".repeat(64), identity: "attachment-" + "d".repeat(64) + ".png" };
const references = [brief, notes].map(({ name }) => ({ type: "file_reference", name, fileReference: { path: name, comment: "Keep " + name } }));

it.each([
	{ kind: "alternating", files: [brief, promptImage, notes, secondImage], order: "BINI", groups: [1, 1] },
	{ kind: "adjacent", files: [brief, promptImage, secondImage, notes], order: "BIIN", groups: [2] },
	{ kind: "no token", files: [brief, promptImage, { ...promptImage, token: undefined }, secondImage], order: "BIXI", groups: [1, 1] },
	{ kind: "inline", files: [{ ...promptImage, ordinal: 2 }, { ...secondImage, ordinal: 4 }], content: references, order: "BINI", groups: [1, 1] },
	{ kind: "old split payload", files: [promptImage, secondImage], content: references, order: "IIBN", groups: [2] },
	{ kind: "old content only", files: [], content: [references[0], { type: "image", name: promptImage.name }, references[1]], order: "BXN", groups: [] },
])("keeps $kind in reading order with independent preview identities", async ({ files, content, order, groups }) => {
	const { state, view, connect, calls } = fixture();
	state.chat.messages = [{ ...message(1, "Check both", "desk"), promptFiles: files,
		content: [{ type: "excerpt", text: "Quoted first" }, ...content ?? [], { type: "excerpt", text: "Quoted last" }] }];
	render(view(connect()));
	await screen.findByText("Quoted last");
	expect(Array.from(document.querySelectorAll("blockquote"), node => node.textContent)).toEqual(["Quoted first", "Quoted last"]);
	const set = document.querySelector(".prompt-set")!;
	if (!files.length) fireEvent.click(set.previousElementSibling!);
	expect(Array.from(set.querySelectorAll(".prompt-gallery"), node => node.childElementCount)).toEqual(groups);
	const items = set.querySelectorAll<HTMLElement>(".prompt-file summary, .prompt-tile, :scope > small");
	expect(items).toHaveLength(order.length);
	for (const [i, code] of [...order].entries()) {
		const name = code === "B" ? brief.name : code === "N" ? notes.name : promptImage.name;
		const position = i + 1 + " of " + order.length;
		expect(items[i]).toHaveTextContent("#" + (i + 1));
		expect(items[i]).toHaveTextContent(name);
		if (code === "I") expect(items[i]).toHaveAccessibleName("Open " + name + " · " + position);
		else expect(items[i]).toHaveTextContent(position);
		if (content && "BN".includes(code)) expect(items[i]).toHaveTextContent("Keep " + name);
	}
	expect(calls).toHaveLength(0);
	if (groups.length) {
		fireEvent.click(items[order.lastIndexOf("I")]);
		await waitFor(() => expect(calls[0]?.args).toMatchObject({ token: secondImage.token, identity: secondImage.identity, sequence: 1, thumbnail: false }));
	}
});

it("keeps a failed thumbnail and retries the tapped original after out-of-order completion", async () => {
	const { state, view, connect, calls } = fixture();
	state.chat.messages = [{ ...message(1, "Compare", "sent"), promptFiles: [brief, promptImage, secondImage, notes] }];
	vi.stubGlobal("IntersectionObserver", class {
		constructor(private notify: (entries: { isIntersecting: boolean }[]) => void) {}
		observe(node: Element) { if (node.matches(".prompt-tile")) this.notify([{ isIntersecting: true }]); }
		disconnect() {}
	});
	onTestFinished(() => { vi.unstubAllGlobals(); });
	const client = connect();
	render(<DownloadProvider client={client}>{view(client)}</DownloadProvider>);
	await waitFor(() => expect(calls).toHaveLength(2));
	expect(calls[1].args).toMatchObject({ token: secondImage.token, thumbnail: true });
	const src = "https://appassets.androidplatform.net/preview/" + "a".repeat(36);
	await act(async () => calls[1].respond(200, { kind: "image", src }));
	await act(async () => calls[0].respond(500, {}));
	expect(button(/3 of 4/).querySelector("img")).toHaveAttribute("src", src);
	fireEvent.click(button(/2 of 4 · Thumbnail unavailable/));
	await waitFor(() => expect(calls[2]?.args).toMatchObject({ token: promptImage.token, thumbnail: false }));
	await act(async () => calls[2].respond(500, {}));
	expect(button("Download Shared name.png")).toBeEnabled();
	fireEvent.click(await screen.findByRole("button", { name: "Retry preview" }));
	await waitFor(() => expect(calls[3]?.args).toEqual(calls[2].args));
	await act(async () => calls[3].respond(404, {}));
	expect(screen.queryByRole("button", { name: "Download Shared name.png" })).toBeNull();
});

it.each([
	{ desktopDetails: false, content: references, count: 3 },
	{ desktopDetails: true, content: [{ type: "file_reference", name: "Brief.md" }], count: 2 },
])("keeps the first queued file and image token with compacted details $desktopDetails", async ({ desktopDetails, content, count }) => {
	const { state, view, connect, calls } = fixture();
	addQueue(state.chat);
	Object.assign(state.chat.messages[1], { text: "", desktopDetails, content, promptFiles: [{ ...promptImage, ordinal: 2 }] });
	render(view(connect()));
	fireEvent.click(await screen.findByRole("button", { name: /^Show 2 queued.*Brief.md/ }));
	const first = document.querySelector(".queued-entry .prompt-set > :first-child")!;
	expect(first).toHaveTextContent("1 of " + count);
	expect(first).toHaveTextContent("#1 Brief.md");
	expect(first.querySelector("button")).toBeNull();
	if (desktopDetails) expect(screen.queryByRole("button", { name: "Steer" })).toBeNull();
	fireEvent.click(button("Open Shared name.png · 2 of " + count));
	await waitFor(() => expect(calls[0]?.args).toMatchObject({ token: promptImage.token, sequence: 2, thumbnail: false }));
});

it("reconciles an ordered phone selection and keeps its tokens through history prepend", async () => {
	const { state, view, connect, calls } = fixture();
	const files = [brief, promptImage, notes, secondImage];
	const batch = files.map(({ name, mimeType, bytes }, i) => ({ id: String(i), name, mimeType, bytes }));
	const port: NativePort = { onmessage: null, postMessage(raw) {
		const msg = JSON.parse(raw);
		const result = msg.op === "pick" ? batch : batch[Number(msg.file)];
		queueMicrotask(() => port.onmessage?.(new MessageEvent("message", { data: JSON.stringify({ ...msg, result }) })));
	} };
	window.aoDocuments = port;
	onTestFinished(() => { delete window.aoDocuments; });
	const client = connect();
	state.chat = { ...snapshot(), messages: [message(2, "Current reply")], oldestSequence: 2, latestSequence: 2, hasMoreBefore: true };
	render(view(client));
	fireEvent.click(await screen.findByRole("button", { name: "Attach files" }));
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	fireEvent.click(button("Send message"));
	await waitFor(() => expect(calls[0]?.op).toBe("stageSessionAttachments"));
	expect(Array.from(document.querySelectorAll(".prompt-set bdi"), n => n.textContent)).toEqual(files.map(f => f.name));
	expect(document.querySelector(".prompt-tile")).toBeNull();
	const paths = files.map((_, i) => ".ao/attachments/attachment-" + i + ".png");
	await act(async () => calls[0].respond(201, { sessionId: row.id, paths, bound: true }));
	await waitFor(() => expect(calls[1]?.op).toBe("sendSessionConversationMessage"));
	expect(calls[1].args.text).toBe(withAttachmentReferences("", paths));
	state.chat.messages.push({ ...message(3, "", calls[1].args.clientMessageId), promptFiles: files, hasStoredText: true });
	state.chat.latestSequence = 3;
	await act(async () => calls[1].respond(202, { state: "accepted", turnId: "sent" }));
	act(() => client.invalidate());
	const target = await screen.findByRole("button", { name: /Open Shared name.png · 4 of 4/ });
	expect(document.querySelectorAll(".prompt-set")).toHaveLength(1);
	state.page = { ...snapshot(), messages: [{ ...message(1, "Older", "earlier"), promptFiles: [promptImage] }] };
	fireEvent.click(button("Earlier messages"));
	await screen.findByText("Older");
	expect(button(/Open Shared name.png · 4 of 4/)).toBe(target);
	fireEvent.click(target);
	await waitFor(() => expect(calls[2]?.args).toMatchObject({ sequence: 3, token: secondImage.token, thumbnail: false }));
	client.close();
});

const metadataRef = { ...bodyRef, token: "c".repeat(64), format: "metadata" as const };
const pageRef = { ...metadataRef, pageLimit: 12 };

it("opens an oversized live request separately, cancels on Back and queues once with the same draft", async () => {
	const { state, view, calls, connect } = pending(true);
	const client = connect();
	Object.assign(state.chat, { activeBranchId: "branch", mobilePage: true, metadataRef: pageRef, desktopDetails: true });
	Object.assign(state.chat.activities[0], { metadataRef, detail: undefined, desktopDetails: true });
	render(view(client));
	await screen.findByText("Read full request");
	text("Save my route");
	expect(screen.queryByText("Allow once")).toBeNull();
	expect(calls).toHaveLength(0);
	fireEvent.click(button("Read full request"));
	expect(calls[0]).toMatchObject({ op: "getSessionConversationSection", args: { sessionId: row.id, sequence: 2, offset: 0, token: metadataRef.token } });
	fireEvent.click(button("Return to conversation"));
	await act(async () => calls[0].respond(200, { token: metadataRef.token, text: "Retired", offset: 0, next: 7 }));
	expect(screen.queryByText("Retired")).toBeNull();
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Save my route");
	let release!: () => void;
	state.holdPage = done => { release = done; };
	fireEvent.click(button("Queue message"));
	await waitFor(() => expect(release).toBeDefined());
	expect(screen.queryByRole("button", { name: "Queue message" })).toBeNull();
	act(() => window.dispatchEvent(new Event("ao-window")));
	state.holdPage = undefined;
	await act(async () => release());
	expect(calls[1]).toMatchObject({ op: "sendSessionConversationMessage", args: { text: "Save my route", clientMessageId: expect.any(String) } });
	await act(async () => calls[1].respond(202, { duplicate: false, turnId: "queued", state: "queued" }));
	expect(calls).toHaveLength(2);
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("");
	client.close();
});

it("reads only requested metadata, preserves order on a concurrent edit and refuses a revoked continuation", async () => {
	const { state, view, calls, connect } = fixture();
	const client = connect();
	state.chat = { ...snapshot(), mobilePage: true, activeBranchId: "main", metadataRef: pageRef,
		messages: [largeMessage(2)], oldestSequence: 2, latestSequence: 2, hasMoreBefore: true };
	state.page = { ...state.chat, oldestSequence: 1, hasMoreBefore: false, metadataRef: { ...pageRef, beforeSequence: 2 },
		messages: [{ ...message(1, "Original", "sent"), metadataRef, desktopDetails: true, content: [
			{ type: "excerpt", text: "Pinned quote", sourceMessageId: "source", sourceRevision: 2 },
			{ type: "file", name: "Brief.md" }], promptFiles: [{ ...promptImage, ordinal: 2 }] }] };
	render(view(client));
	await screen.findByText("First survey");
	text("Still here");
	let release!: () => void;
	state.holdPage = done => { release = done; };
	fireEvent.click(button("Earlier messages"));
	state.holdPage = undefined;
	state.chat.messages = [{ ...largeMessage(2), revision: 2, text: "Updated" }];
	act(() => client.invalidate(progress));
	await screen.findByText("Updated");
	await act(async () => release());
	expect(screen.getAllByText("Updated")).toHaveLength(1);
	expect(screen.getByText("Pinned quote")).toBeVisible();
	expect(document.querySelector(".prompt-set")).toHaveTextContent(/Brief.md.*#2/);
	expect(calls).toHaveLength(0);
	fireEvent.click(button("Message details"));
	expect(calls[0].args).toEqual({ sessionId: row.id, sequence: 1, offset: 0, token: metadataRef.token });
	await act(async () => calls[0].respond(403, {}));
	expect(screen.getByRole("alert")).toHaveTextContent("unavailable");
	expect(screen.queryByText("Load more")).toBeNull();
	fireEvent.click(button("Return to conversation"));
	expect(screen.getByLabelText(/^Message Codex/)).toHaveValue("Still here");
	client.close();
});

it("keeps incomplete authority read-only and never treats a partial stream as the final reply", async () => {
	const { state, view, calls, connect } = fixture();
	const client = connect();
	state.chat = { ...snapshot(), mobilePage: true, metadataRef: pageRef, liveStateIncomplete: true,
		messages: [{ ...largeMessage(1), streaming: true, bodyRef: { ...bodyRef, bytes: 4, partial: true } }] };
	render(view(client));
	fireEvent.click(await screen.findByText("Read full reply"));
	await act(async () => calls[0].respond(200, { token: bodyRef.token, text: "🌊", offset: 0, next: 4 }));
	expect(screen.getByText(/reply may be incomplete/)).toBeVisible();
	expect(screen.queryByText("End of reply")).toBeNull();
	fireEvent.click(button("Return to conversation"));
	expect(screen.queryByText("Quote excerpt")).toBeNull();
	expect(screen.queryByLabelText(/^Message Codex/)).toBeNull();
	expect(calls).toHaveLength(1);
	client.close();
});

it("keeps a phone prompt beyond the deferred queue prefix in Queued messages", async () => {
	const { state, view, connect, calls } = fixture();
	addQueue(state.chat);
	state.chat.turnsDeferred = true;
	state.chat.turns.pop();
	state.chat.messages[2] = { ...state.chat.messages[2], text: "From phone", queued: true };
	const client = connect();
	render(view(client));
	fireEvent.click(await screen.findByRole("button", { name: /^Show queued messages/ }));
	expect(document.querySelector(".thread")).not.toHaveTextContent("From phone");
	expect(screen.getByRole("dialog")).toHaveTextContent("From phone");
	expect(screen.queryByRole("button", { name: /^Steer/ })).toBeNull();
	expect(calls).toHaveLength(0);
	client.close();
});

it("hides a cancelled earlier prompt across deferred queue polls until the range is verified", async () => {
	const { state, view, connect } = fixture();
	addQueue(state.chat);
	state.chat.turnsDeferred = true;
	state.chat.mobilePage = true;
	state.chat.messages[1].text = "Cancelled on Desktop";
	state.page = { ...state.chat, messages: state.chat.messages.slice(0, 2) };
	state.chat = { ...state.chat, hasMoreBefore: true, oldestSequence: 3, messages: state.chat.messages.slice(2) };
	const client = connect();
	render(view(client));
	fireEvent.click(await screen.findByRole("button", { name: "Earlier messages" }));
	await screen.findByText("First reply");
	fireEvent.click(button(/^Show queued messages/));
	expect(screen.getByRole("dialog")).toHaveTextContent("Cancelled on Desktop");
	fireEvent.click(button("Close Queued messages"));
	state.chat.turns.splice(1, 1);
	state.chat.messages[0].text = "Next in queue";
	const reads: number[] = [];
	state.earlier = before => { reads.push(before); return "LIMIT"; };
	act(() => client.invalidate());
	await screen.findByRole("button", { name: /Show queued messages.*Next in queue/ }, { timeout: 2000 });
	expect(screen.queryByText("Cancelled on Desktop")).toBeNull();
	expect(reads).toContain(3);
	state.earlier = before => { reads.push(before); return { ...state.chat, messages: [message(1, "First reply")], oldestSequence: 1, hasMoreBefore: false }; };
	reads.length = 0;
	act(() => client.invalidate());
	await waitFor(() => expect(reads).toContain(3), { timeout: 2000 });
	expect(screen.queryByText("Cancelled on Desktop")).toBeNull();
	expect(screen.getByText("First reply")).toBeVisible();
	client.close();
});

it("opens an earlier oversized turn from a small live head after refresh", async () => {
	const { state, view, calls, connect } = fixture();
	const client = connect();
	state.chat = { ...snapshot(), mobilePage: true, hasMoreBefore: true, oldestSequence: 2, latestSequence: 2, messages: [message(2, "Latest")] };
	const path = "report.html";
	const fingerprint = "a".repeat(64);
	state.session = { ...row, artifactFiles: [{ id: "report", path, registered: true, size: 12, sha256: fingerprint }] } as Session;
	state.page = { ...snapshot(), mobilePage: true, metadataRef: { ...pageRef, beforeSequence: 2, bytes: 9 },
		turns: [{ id: "done", state: "completed", requestedAt: "", artifacts: { files: [{ path: "report.html", status: "added" }] } }],
		messages: [{ ...message(1, "Results"), turnId: "done" }] };
	render(view(client));
	fireEvent.click(await screen.findByRole("button", { name: "Earlier messages" }));
	await screen.findByText("Results");
	state.chat.messages[0].text = "Updated";
	act(() => client.invalidate());
	await screen.findByText("Updated", {}, { timeout: 2000 });
	expect(button(/Preview HTML.*report.html/)).toBeEnabled();
	fireEvent.click(button("More"));
	fireEvent.click(button(/^Earlier conversation details/));
	expect(calls[0].args).toEqual({ sessionId: row.id, sequence: 0, beforeSequence: 2, pageLimit: 12, offset: 0, token: pageRef.token });
	await act(async () => calls[0].respond(200, { token: pageRef.token, offset: 0, text: "full plan", next: 9 }));
	expect(screen.getByText("full plan")).toBeVisible();
	fireEvent.click(button("Return to conversation"));
	fireEvent.click(button(/Preview HTML.*report.html/));
	await waitFor(() => expect(calls[1]?.op).toBe("listSessionArtifactVersions"));
	const versions = [{ version: 1, fileFingerprint: fingerprint, size: 12 }];
	await act(async () => calls[1].respond(200, { path, versions }));
	if (calls[2]?.op === "listSessionArtifactVersions") await act(async () => calls[2].respond(200, { path, versions }));
	expect(calls.at(-1)).toMatchObject({ op: "openHtmlArtifact", args: { sessionId: row.id, artifactId: "report", path, fingerprint } });
	client.close();
});

it("passes the original range to read page-dependent report metadata", async () => {
	const { state, view, calls, connect } = fixture();
	const client = connect();
	state.chat.mobilePage = true;
	state.chat.messages[0].metadataRef = pageRef;
	render(view(client));
	fireEvent.click(await screen.findByText("Message details"));
	expect(calls[0].args).toMatchObject({ sessionId: row.id, sequence: 1, pageLimit: 12, offset: 0, token: pageRef.token });
	client.close();
});

it.each(["paged", "inline", "branch"])("rebinds displaced live details on demand without an Earlier messages tap (%s)", async mode => {
	const { state, view, calls, connect } = fixture();
	const client = connect();
	const rows = Array.from({ length: 13 }, (_, i) => message(i + 1, "Result " + (i + 1)));
	state.chat = { ...snapshot(), mobilePage: true, metadataRef: pageRef, latestSequence: 12, messages: rows.slice(0, 12) };
	const ref = { ...pageRef, beforeSequence: 2, token: "e".repeat(64), bytes: 9 };
	const earlier = vi.fn((): Conversation => ({ ...snapshot(), mobilePage: true, latestSequence: 13, messages: [rows[0]],
		activeBranchId: mode === "branch" ? "changed" : undefined, metadataRef: mode === "inline" ? undefined : ref,
		turns: [{ id: "done", state: "completed", requestedAt: "", plan: { explanation: "Short plan", steps: [] } }] }));
	state.earlier = earlier;
	render(view(client));
	await screen.findByText("Result 12");
	state.chat = { ...snapshot(), mobilePage: true, hasMoreBefore: true, oldestSequence: 2, latestSequence: 13, messages: rows.slice(1) };
	act(() => client.invalidate());
	await screen.findByText("Result 13", {}, { timeout: 2000 });
	expect(screen.getByText("Result 1")).toBeVisible();
	expect(screen.queryByText("Earlier messages")).toBeNull();
	fireEvent.click(button("More"));
	expect(earlier).not.toHaveBeenCalled();
	fireEvent.click(button(/^Earlier conversation details/));
	if (mode === "paged") {
		const args = { sessionId: row.id, sequence: 0, beforeSequence: 2, pageLimit: 12, offset: 0, token: ref.token };
		await waitFor(() => expect(calls[0]?.args).toEqual(args));
		await act(async () => calls[0].respond(200, { token: ref.token, offset: 0, text: "full ", next: 5 }));
		fireEvent.click(button("Load more"));
		expect(calls[1].args).toEqual({ ...args, offset: 5 });
		await act(async () => calls[1].respond(200, { token: ref.token, offset: 5, text: "plan", next: 9 }));
		expect(screen.getByText("full plan")).toBeVisible();
	} else {
		if (mode === "branch") {
			expect(await screen.findByRole("alert")).toHaveTextContent("unavailable");
			expect(screen.queryByText(/Short plan/)).toBeNull();
		} else expect(await screen.findByText(/Short plan/)).toBeVisible();
		expect(calls).toHaveLength(0);
	}
	expect(earlier).toHaveBeenCalledExactlyOnceWith(2, 12);
	if (mode !== "branch") expect(screen.getByText("End of details")).toBeVisible();
	client.close();
});

it("keeps a complete earlier queue prompt under a deferred head through rechecks", async () => {
	const { state, view, connect } = fixture();
	const client = connect();
	addQueue(state.chat);
	const [live, desk, phone] = state.chat.turns;
	const prompt = { ...state.chat.messages[2], text: "Beyond prefix" };
	state.chat = { ...state.chat, mobilePage: true, turnsDeferred: true, turns: [live, desk],
		messages: [message(4, "Head")], latestSequence: 4, oldestSequence: 4, hasMoreBefore: true };
	state.page = { ...state.chat, turnsDeferred: false, turns: [live, desk, phone],
		messages: [message(1, "Earlier"), prompt], oldestSequence: 1, hasMoreBefore: false };
	render(view(client));
	fireEvent.click(await screen.findByRole("button", { name: "Earlier messages" }));
	await screen.findByText("Earlier");
	state.chat.messages[0].text = "Refreshed";
	act(() => client.invalidate());
	await screen.findByText("Refreshed", {}, { timeout: 2000 });
	expect(document.querySelector(".thread")).not.toHaveTextContent("Beyond prefix");
	fireEvent.click(button(/^Show queued messages/));
	expect(screen.getByRole("dialog")).toHaveTextContent("Beyond prefix");
	expect(screen.queryByRole("button", { name: /^Steer/ })).toBeNull();
	client.close();
});

it("keeps nine deferred queue pages stable across polls and rechecks a cancellation in bounded batches", async () => {
	const { state, view, connect } = fixture();
	const client = connect();
	let revision = "a".repeat(64);
	const prompts = Array.from({ length: 108 }, (_, i) => ({
		...message(i + 1, "Queued prompt #" + (i + 1), "local" + i), turnId: "q" + i, queued: true,
	}));
	const reads: number[] = [];
	const head = (n: number) => ({ ...snapshot(), mobilePage: true, turnsDeferred: true, queueRevision: revision,
		messages: [message(109, "Head " + n)], latestSequence: 109, oldestSequence: 109, hasMoreBefore: true });
	state.chat = head(0);
	state.earlier = before => {
		reads.push(before);
		const rows = prompts.filter(m => m.sequence < before).slice(-12);
		return { ...head(0), messages: rows, oldestSequence: rows[0].sequence, hasMoreBefore: rows[0].sequence > 1 };
	};
	render(view(client));
	await screen.findByText("Head 0");
	for (let i = 0; i < 9; i++) await act(async () => fireEvent.click(button("Earlier messages")));
	expect(reads).toHaveLength(9);
	fireEvent.click(button(/^Show queued messages/));
	const sheet = screen.getByRole("dialog");
	const count = () => sheet.querySelectorAll(".queued-entry").length;
	expect(count()).toBe(108);
	async function poll(n: number) {
		reads.length = 0;
		state.chat = head(n);
		act(() => client.invalidate());
		await screen.findByText("Head " + n, {}, { timeout: 2000 });
		expect(reads.length).toBeLessThanOrEqual(8);
	}
	for (const n of [1, 2]) {
		await poll(n);
		expect(count()).toBe(108);
		expect(reads).toHaveLength(0);
	}
	revision = "b".repeat(64);
	prompts.splice(1, 1);
	await poll(3);
	expect(sheet).not.toHaveTextContent(/Queued prompt #2\b/);
	expect(document.querySelector(".thread")).not.toHaveTextContent("Queued prompt");
	await poll(4);
	expect(count()).toBe(107);
	await poll(5);
	expect(count()).toBe(107);
	expect(reads).toHaveLength(0);
	client.close();
}, 15000);

type Projection = NonNullable<Message["presentation"]>;
const sayHi = { kind: "session", projectId: "park", sessionId: "child", displayName: "Say hi" };
const callbackText = `[AO completion] Request hello-id
Agent/session: child
Requested turn outcome: completed. This records the requested turn ending, not completion of the wider task or PR.
Response excerpt:
Hi
Read exact final result: ao work result hello-id
No acknowledgement or status check is needed. This callback queues behind active work. Normal send wakes the model even with --notify none; send only actionable new work.`;
function notice(sequence: number, meta: Partial<NonNullable<Projection["metadata"]>> = {}, activity = false): Projection {
	const source = { id: String(sequence), kind: activity ? "conversation_activity" as const : "conversation_message" as const };
	return { version: 1, source, text: { ...source, field: activity ? "detail.text" : "text" },
		direction: "incoming", delivery: { state: "processed", processedAt: "2026-01-01T10:00:00Z" },
		metadata: { version: 1, emitter: { kind: "daemon" }, sourceKind: "work_result", intent: "response_result", ...meta } };
}
const hello = { subject: sayHi, requestId: "hello-id", requestedTurnOutcome: "completed", result: { text: "Hi" } };

it("shows AO results in order, keeps an identical prompt human and separates explanation from diagnostics", async () => {
	const { state, calls, view, connect } = fixture();
	const presentation = notice(3, hello);
	state.chat.messages = [message(1, callbackText, "typed"), message(2, "Started the agent."),
		{ ...automation(3, callbackText), presentation, messageMetadata: presentation.metadata! }, message(4, "Hi")];
	state.chat.latestSequence = 4;
	render(view(connect()));
	const post = await screen.findByRole("article", { name: "From Say hi · Processed" });
	expect(screen.getByRole("article", { name: "You" })).toHaveTextContent("[AO completion]");
	expect(screen.getAllByText("Hi")).toHaveLength(2);
	expect(screen.getByText("Started the agent.").compareDocumentPosition(post) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
	expect(post.compareDocumentPosition(screen.getAllByText("Hi")[1]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
	expect(post).toHaveTextContent("Response finished");
	expect(post).not.toHaveTextContent(/hello-id|Diagnostics|wider task/);
	expect(screen.queryByRole("button", { name: /Reply actions/ })).toBeNull();
	fireEvent.click(button(/Details · From Say hi/));
	expect(post).toHaveTextContent("the wider task or PR may still need work");
	expect(post).not.toHaveTextContent(/hello-id|AO completion/);
	fireEvent.click(button("Diagnostics"));
	expect(post.querySelector("pre")?.textContent).toBe(callbackText);
	expect(within(post).getByText("ao work result hello-id")).toBeVisible();
	fireEvent.click(button(/Details · From Say hi/));
	fireEvent.click(button(/Details · From Say hi/));
	expect(post).not.toHaveTextContent("hello-id");
	expect(calls.some(c => c.op.includes("Section"))).toBe(false);
});

it("matches only a confirmed single tool to an outgoing AO request and keeps pending delivery distinct", async () => {
	const { state, view, connect } = fixture();
	const send = (n: number, diagnostic?: string): Conversation["activities"][number] => {
		const p = notice(n, { sourceKind: "agent_message", intent: "request", recipient: sayHi, requestId: "send-" + n }, true);
		p.direction = "outgoing";
		p.delivery = n === 3 ? { state: "sent", sentAt: "2026-01-01T10:00:00Z" } : { state: "unconfirmed" };
		return { kind: "activity", activityKind: "ao_action", status: "completed", summary: "Message", sequence: n,
			id: String(n), revision: 1, createdAt: "", presentation: p, detail: { version: 1, action: "message.outgoing",
				state: n === 3 ? "sent" : "pending", diagnostic, text: "Send greeting " + n } };
	};
	const command = "ao send --session child --request-id send-3";
	state.chat.activities = [{ ...send(2), activityKind: "command", presentation: undefined, detail: { command } },
		send(3), send(4), send(5, "No receipt"), { ...send(6), activityKind: "command", presentation: undefined, detail: { command: command + " && echo next" } },
		{ ...send(7), activityKind: "command", presentation: undefined, detail: { command, exitCode: 1 } }];
	state.chat.latestSequence = 7;
	render(view(connect()));
	const post = await screen.findByRole("article", { name: "To Say hi · Sent" });
	expect(post).toHaveTextContent("Request · Sent");
	expect(post).toHaveTextContent("Send greeting 3");
	expect(post).not.toHaveTextContent("send-3");
	expect(button(/2 steps/)).toHaveAccessibleDescription(/non-zero exit code/);
	expect(screen.getByText(/Pending delivery/)).toBeVisible();
	expect(screen.getByText(/Delivery unconfirmed/)).toBeVisible();
	expect(screen.getByText("No receipt")).toBeVisible();
	fireEvent.click(within(post).getByRole("button", { name: /Details/ }));
	fireEvent.click(button("Diagnostics"));
	expect(post).toHaveTextContent(command);
});

it("surfaces missing results, interruptions, failures and unconfirmed combined outcomes without opening details", async () => {
	const { state, view, connect } = fixture();
	state.chat.messages = ["completed", "failed", "interrupted", "delivery_unknown"].map((requestedTurnOutcome, i) =>
		({ ...automation(i + 1, callbackText), presentation: notice(i + 1, { ...hello, requestedTurnOutcome,
			intent: i === 3 ? "combined_result" : "response_result", result: { text: i ? "See notes" : "",
				diagnostic: i === 1 ? "Provider declined" : undefined,
				children: i === 3 ? [{ requestId: "dependent", phase: "finished", outcome: "failed" }] : undefined } }) }));
	state.chat.latestSequence = 4;
	render(view(connect()));
	expect(await screen.findByText("No response text was included in this notice.")).toBeVisible();
	for (const status of ["Response failed", "Provider declined", "Response interrupted", "Combined result · Response delivery unconfirmed", "Contributing request: failed"])
		expect(screen.getByText(status)).toBeVisible();
	expect(document.body).not.toHaveTextContent(/AO completion|dependent/);
});

it("keeps a decision in an accepted steer visible and separates passive pauses, queued notices and ordinary progress", async () => {
	const { state, view, connect } = fixture();
	const steer = { kind: "activity" as const, activityKind: "system" as const, id: "2", sequence: 2, revision: 1, createdAt: "",
		status: "completed" as const, summary: "Steer", detail: { event: "steer", origin: "automation",
			text: "The build is ready.\nWhich track should ship?" }, presentation: notice(2,
			{ sourceKind: "agent_message", intent: "decision_request", summary: "Available builds", sender: sayHi }, true) };
	const queued = notice(1, { sourceKind: "queue_notice", intent: "progress", workflow: { state: "start_requested", title: "Survey" } });
	queued.delivery = { state: "queued" };
	state.chat.messages = [{ ...automation(1, "Original queue notice"), presentation: queued }];
	state.chat.activities = [steer, { ...steer, id: "3", sequence: 3, presentation: undefined,
		detail: { event: "agent.pause", pauseState: "paused", checkpoint: "Before release" } },
		...[4, 5].map(sequence => ({ ...steer, id: String(sequence), sequence, detail: { event: "agent.progress", text: "Step " + sequence },
			presentation: { ...notice(sequence, { sourceKind: "agent_progress", intent: "progress", sender: sayHi }, true),
				delivery: { state: "recorded" as const } } }))];
	state.chat.latestSequence = 5;
	render(view(connect()));
	expect(await screen.findByText(/Which track should ship/)).toBeVisible();
	expect(screen.getByText(/Decision needed/)).toBeVisible();
	expect(screen.getByText("Paused at checkpoint · Recorded")).toBeVisible();
	expect(screen.getByText("Task start requested · Queued")).toBeVisible();
	expect(screen.queryByText("Step 4")).toBeNull();
	fireEvent.click(button(/2 steps/));
	expect(screen.getAllByRole("article", { name: "From Say hi · Recorded" })).toHaveLength(2);
});

it("keeps verified files on the formatted work item before and after expanding Details", async () => {
	const { state, view, connect, calls } = fixture();
	const presentation = notice(1, { sourceKind: "queue_notice", intent: "task_start_request",
		workflow: { state: "start_requested", title: "Review the map" } });
	const document = { ...brief, opening: true, identity: "attachment-" + "d".repeat(64) + ".md", token: "e".repeat(64) };
	state.chat.messages = [{ ...automation(1, "Compare the two routes."), presentation,
		promptFiles: [{ ...promptImage, opening: true }, document] }];
	render(view(connect()));
	const post = await screen.findByRole("article", { name: "From Orchestrator daemon · Processed" });
	const card = within(post);
	expect(card.getByText("Review the map")).toBeVisible();
	expect(post).not.toHaveTextContent("Compare the two routes.");
	const image = card.getByRole("button", { name: "Open Shared name.png · 1 of 2" });
	expect(image).toBeVisible();
	fireEvent.click(card.getByText("Brief.md").closest("summary")!);
	fireEvent.click(card.getByRole("button", { name: /Details/ }));
	expect(post).toHaveTextContent("Compare the two routes.");
	expect(card.getByRole("button", { name: /Open Shared/ })).toBe(image);
	expect(card.getByRole("button", { name: "Download Brief.md" })).toBeVisible();
	expect(calls).toHaveLength(0);
	fireEvent.click(card.getByRole("button", { name: "Open Brief.md · 2 of 2" }));
	await waitFor(() => expect(calls[0]?.args).toMatchObject({ sessionId: "one", sequence: 1, token: document.token, thumbnail: false }));
	await act(async () => calls[0].respond(200, { kind: "text", text: "# North path", size: 12, offset: 0, next: 12, truncated: false }));
	expect(await screen.findByRole("heading", { name: "North path" })).toBeVisible();
	fireEvent.click(button("Close Brief.md"));
	fireEvent.click(card.getByRole("button", { name: /Details/ }));
	fireEvent.click(image);
	await waitFor(() => expect(calls[1]?.args).toMatchObject({ sessionId: "one", sequence: 1, token: promptImage.token, thumbnail: false }));
});

it("attributes a parent opening assignment despite its retry origin and preserves genuine human prompts", async () => {
	const { state, view, connect } = fixture();
	const sender = { kind: "session", sessionId: "parent", projectId: "park", displayName: "Survey lead" };
	const assignment = { id: "spawn:one", sourceKind: "agent_message", intent: "task_start_request",
		sender, emitter: sender, recipient: { kind: "session", sessionId: row.id, projectId: row.projectId } };
	const brief = "Map the northern crossing";
	state.chat.messages = [
		{ ...message(1, brief, assignment.id), senderSessionId: sender.sessionId, senderProjectId: sender.projectId,
			senderDisplayName: sender.displayName, presentation: notice(1, assignment) },
		message(2, brief, "human"),
		{ ...message(3, "User-authored", "typed"), authoredByUser: true, presentation: notice(3, assignment) },
		{ ...message(4, "Unattributed", "unknown"), presentation: notice(4, { ...assignment, sender: undefined }) },
	];
	state.chat.latestSequence = 4;
	render(view(connect()));
	const post = await screen.findByRole("article", { name: "From Survey lead · Processed" });
	expect(post).toHaveTextContent("Task start request");
	expect(post).toHaveTextContent(brief);
	expect(screen.getAllByRole("article", { name: "You" }).map(el => el.textContent)).toEqual([brief, "User-authored", "Unattributed"]);
});

it.each([false, true])("separates an appended worker report from the human carrier, promoted=%s", async promoted => {
	const { state, view, connect } = fixture();
	const source = { version: 1, sourceKind: "worker_report", intent: "report", emitter: sayHi, reportId: "r", reportState: "stuck" };
	const p = notice(1, { sourceKind: "worker_report", intent: "report", sources: [source] }, promoted);
	p.embedded = true;
	p.text.field = "presentation.reports";
	const report = "The bridge is closed.";
	const path = "ao://sessions/park/child/artifacts/log.md";
	p.reports = [{ id: "r", text: report, outputs: [{ kind: "artifact", reference: path }] }];
	const original = `Keep going

<ao-worker-reports>
Reports since your previous turn:

[stuck] [Say hi](ao://sessions/park/child)
${report}
artifact: ${path}
</ao-worker-reports>`;
	state.chat.messages = promoted ? [] : [{ ...message(1, original, "client"), presentation: p }];
	if (promoted) state.chat.activities = [{ kind: "activity", activityKind: "system", status: "completed", id: "1", sequence: 1,
		revision: 1, createdAt: "", summary: "Steer", presentation: p,
		detail: { origin: "human", event: "steer", sourceTurnId: "queued", text: original } }];
	render(view(connect()));
	const human = await screen.findByRole("article", { name: "You" });
	expect(human.textContent).toBe("Keep going");
	expect(human.querySelector("button")).toBeNull();
	expect(screen.getByText(report)).toBeVisible();
	expect(button("child · log.md")).toBeVisible();
	fireEvent.click(button(/Details · From Say hi/));
	expect(screen.queryByText(/ao-worker-reports/)).toBeNull();
	fireEvent.click(button("Diagnostics"));
	expect(document.querySelector(".ao-original pre")?.textContent).toBe(original);
});

it("keeps a pasted report envelope without a validated embedded projection", async () => {
	const { state, view, connect } = fixture();
	const text = "Keep this example\n\n<ao-worker-reports>\nReports since your previous turn:\n\n[stuck] Pasted text\n</ao-worker-reports>";
	state.chat.messages = [message(1, text, "typed")];
	render(view(connect()));
	expect(await screen.findByRole("article", { name: "You" })).toHaveTextContent("Pasted text");
});

it("keeps a path split at the mobile excerpt boundary inert while preserving structured artifacts and the reader", async () => {
	const { state, view, connect, calls } = fixture();
	const cut = "ao://sessions/park/child/artifacts/report.md";
	const prefix = "[Notes](https://example.org/notes) ".padEnd(320 - cut.length, " ") + cut;
	const original = prefix + ".backup";
	const bodyRef = { token: "a".repeat(64), bytes: original.length, format: "markdown" as const, partial: false, truncated: false };
	state.chat.mobilePage = true;
	state.chat.messages = [
		{ ...automation(1, prefix), bodyRef, presentation: notice(1, { sourceKind: "agent_message", intent: "request", sender: sayHi }) },
		{ ...automation(2, prefix), bodyRef, presentation: notice(2, { ...hello, result: { text: "Ready",
			artifacts: [{ path: "saved.md", href: "ao://sessions/park/child/artifacts/saved.md" }] } }) },
	];
	state.chat.latestSequence = 2;
	render(view(connect()));
	const posts = await screen.findAllByRole("article", { name: "From Say hi · Processed" });
	expect(button("child · saved.md")).toBeVisible();
	for (const expanded of [false, true]) {
		if (expanded) fireEvent.click(within(posts[0]).getByRole("button", { name: /Details/ }));
		expect(posts[0]).toHaveTextContent(cut);
		expect(screen.queryByRole("button", { name: "child · report.md" })).toBeNull();
		expect(within(posts[0]).queryByRole("button", { name: "Notes" })).toBeNull();
	}
	expect(calls.some(c => c.op.includes("Section"))).toBe(false);
	fireEvent.click(button("Read full reply"));
	await waitFor(() => expect(calls[0]).toMatchObject({ op: "getSessionConversationSection", args: { sequence: 1, token: bodyRef.token } }));
	await act(async () => calls[0].respond(200, { token: bodyRef.token, text: original, offset: 0, next: original.length }));
	const reader = screen.getByRole("dialog");
	expect(reader).toHaveTextContent(cut + ".backup");
	expect(within(reader).getByRole("button", { name: "Notes" })).toBeVisible();
});

it("keeps child report previews alongside same-path turn files on ordinary assistant replies", async () => {
	const { state, view, connect, calls } = fixture();
	const path = "survey/Bridge #1.HtM";
	const presentation = {
		metadata: { sources: [{ reportId: "r", sender: { projectId: "park", sessionId: "child" } }] },
		reports: [{ id: "other", outputs: [{ kind: "artifact", reference: "other.html" }] },
			{ id: "r", outputs: [{ kind: "artifact", reference: path }] }],
	} as Projection;
	state.chat.turns = [{ id: "done", state: "completed", requestedAt: "", artifacts: { files: [{ path, status: "added" }] } }];
	state.chat.messages = [{ ...message(1, "Compare the routes."), turnId: "done", presentation }];
	render(view(connect()));
	const reply = await screen.findByText("Compare the routes.");
	const files = within(reply.closest("article")!);
	for (const owner of [row.id, "child"]) {
		expect(files.getByRole("button", { name: "Preview HTML · " + owner + " · " + path }))
			.toHaveAttribute("data-destination", "ao://sessions/park/" + owner + "/artifacts/survey/Bridge%20%231.HtM");
	}
	expect(files.queryByRole("button", { name: /other.html/ })).toBeNull();
	expect(calls).toHaveLength(0);
});

it("keeps embedded report owners, blockers, missing report content and result artifacts distinct", async () => {
	const { state, view, connect } = fixture();
	const source = { version: 1, sourceKind: "worker_report", intent: "report", emitter: sayHi, reportId: "r", reportState: "stuck", summary: "Summary" };
	const p = notice(1, { sourceKind: "worker_report", intent: "report", sources: [source] });
	p.embedded = true;
	p.text.field = "presentation.reports";
	p.reports = [{ id: "r", text: "Access denied. Can you help?", outputs: [{ kind: "artifact", reference: "log.md" },
		{ kind: "pr_created", reference: "https://github.com/org/repo/pull/22", label: "Review changes" },
		{ kind: "pr_created", reference: "javascript:unsafe", label: "Bad link" }] }];
	state.chat.messages = [{ ...message(1, "Keep going", "client"), presentation: p },
		{ ...automation(2, "Retained blocker"), presentation: notice(2, source) },
		{ ...automation(3, callbackText), presentation: notice(3, { ...hello, result: { text: "Result",
			artifacts: [{ path: "test.md", href: "ao://sessions/park/child/artifacts/test.md" }] } }) }];
	state.chat.latestSequence = 3;
	render(view(connect()));
	const post = await screen.findByRole("article", { name: "From Say hi · Report batch: Processed" });
	expect(post).toHaveTextContent("Blocked");
	expect(post).toHaveTextContent("Access denied. Can you help?");
	expect(post).not.toHaveTextContent("Keep going");
	expect(screen.getByRole("article", { name: "You" })).toHaveTextContent("Keep going");
	expect(button("child · log.md")).toBeVisible();
	expect(button("child · test.md")).toBeVisible();
	fireEvent.click(within(post).getByRole("button", { name: /Details/ }));
	expect(button("Review changes")).toBeVisible();
	expect(screen.queryByText("Bad link")).toBeNull();
	expect(screen.getByText("Retained blocker")).toBeVisible();
	expect(screen.getByText("Structured report details are unavailable.")).toBeVisible();
});

it("preserves original text for bad or future projections and defers reads to the exact mobile references", async () => {
	const { state, view, connect, calls } = fixture();
	const broken = notice(1, hello);
	broken.metadata!.result = { text: "Hi", artifacts: {} } as never;
	const ref = { token: "a".repeat(64), bytes: 10000, partial: false, truncated: false };
	state.chat.mobilePage = true;
	state.chat.messages = [{ ...automation(1, "Malformed original"), presentation: broken },
		{ ...automation(2, "Future original"), presentation: { ...notice(2, hello), version: 2 } },
		{ ...automation(3, "Mismatched source"), presentation: notice(2, hello) },
		{ ...automation(4, "Deferred original"), metadataRef: { ...ref, format: "metadata" } },
		{ ...automation(5, "Long body ".repeat(32)), bodyRef: { ...ref, format: "markdown" },
			presentation: notice(5, { sourceKind: "agent_message", intent: "request", sender: sayHi }) },
		{ ...automation(6, callbackText), messageMetadata: notice(6, hello).metadata! }];
	state.chat.latestSequence = 6;
	render(view(connect()));
	expect(await screen.findByText("Malformed original")).toBeVisible();
	for (const text of ["Future original", "Mismatched source", "Deferred original", "Hi"]) expect(screen.getByText(text)).toBeVisible();
	expect(screen.getAllByText("Response finished")).toHaveLength(1);
	expect(button("Message details")).toBeVisible();
	fireEvent.click(within(screen.getByRole("article", { name: "From Say hi · Processed" })).getByRole("button", { name: /Details/ }));
	expect(button("Read full reply")).toBeVisible();
	expect(calls.some(c => c.op.includes("Section"))).toBe(false);
	fireEvent.click(button("Read full reply"));
	await waitFor(() => expect(calls.some(c => c.op === "getSessionConversationSection")).toBe(true));
});

it("offers capture only for eligible orchestrator replies, beside direct Quote, and invalidates a revised reply", async () => {
	const { state, view, connect } = fixture(undefined, { ...row, kind: "orchestrator" });
	const ref = { token: "b".repeat(64), bytes: 1000, partial: false, truncated: false };
	state.chat.mobilePage = true;
	state.chat.messages = [message(1, "First reply"), message(2, "Human", "typed"),
		{ ...message(3, "Partial"), streaming: true }, { ...message(4, "Long"), bodyRef: { ...ref, format: "markdown" } },
		{ ...message(5, "More"), metadataRef: { ...ref, format: "metadata" } },
		{ ...automation(6, callbackText), presentation: notice(6, hello) }];
	state.chat.latestSequence = 6;
	const client = connect();
	render(view(client));
	const menu = await screen.findByRole("button", { name: /Reply actions/ });
	fireEvent.click(within(menu.closest("article")!).getByRole("button", { name: "Quote" }));
	expect(button(/^Quote · First reply/)).toBeVisible();
	fireEvent.click(menu);
	expect(button("Create work item")).toBeVisible();
	state.chat.messages[0] = { ...message(1, "Changed reply"), revision: 2 };
	act(() => client.invalidate(progress));
	await screen.findByText("Changed reply", {}, { timeout: 2000 });
	expect(screen.queryByRole("dialog", { name: "Reply actions" })).toBeNull();
});

it("does not carry a reply menu or selection across sessions with the same message ID", async () => {
	const one = fixture(undefined, { ...row, kind: "orchestrator" });
	const two = fixture(undefined, { ...row, kind: "orchestrator", id: "two" });
	two.state.chat.sessionId = "two";
	two.state.chat.messages = [message(1, "Different reply")];
	const app = render(one.view(one.connect()));
	fireEvent.click(await screen.findByRole("button", { name: /Reply actions/ }));
	expect(button("Create work item")).toBeVisible();
	app.rerender(two.view(two.connect()));
	await screen.findByText("Different reply");
	expect(screen.queryByRole("dialog", { name: "Reply actions" })).toBeNull();
	fireEvent.click(button(/Reply actions/));
	expect(screen.getByRole("dialog", { name: "Reply actions" })).toHaveTextContent("Different reply");
});

it("returns an active download to the queued sheet after closing a nested reader", async () => {
	const { state, view, connect, calls } = fixture();
	addQueue(state.chat);
	state.chat.messages[1].promptFiles = [promptImage, { ...brief, identity: "attachment-" + "d".repeat(64) + ".md", token: "e".repeat(64) }];
	const client = connect();
	const postMessage = vi.fn();
	window.aoDownloads = { postMessage, onmessage: null };
	onTestFinished(() => { delete window.aoDownloads; });
	render(<DownloadProvider client={client}>{view(client)}</DownloadProvider>);
	fireEvent.click(await screen.findByRole("button", { name: /^Show 2 queued/ }));
	const queue = screen.getByRole("dialog", { name: "Queued messages" });
	fireEvent.click(screen.getByText("Brief.md").closest("summary")!);
	fireEvent.click(button("Download Brief.md"));
	const cancel = () => button("Cancel download of Brief.md").closest("dialog");
	expect(cancel()).toBe(queue);
	fireEvent.click(button("Open Shared name.png · 1 of 2"));
	const close = await screen.findByRole("button", { name: "Close Shared name.png" });
	expect(cancel()).toBe(close.closest("dialog"));
	fireEvent.click(close);
	expect(cancel()).toBe(queue);
	fireEvent.click(button("Cancel download of Brief.md"));
	expect(postMessage.mock.calls.map(([raw]) => JSON.parse(raw).op)).toEqual(["save", "cancel"]);
	expect(calls.map(call => call.op)).toEqual(["downloadConversationImage"]);
	expect(queue).toBeVisible();
});

it("saves only the chosen projected document without opening a preview or sending the draft", async () => {
	const { state, view, connect, calls } = fixture();
	const client = connect();
	const archive = { ...promptImage, name: "Bundle.zip", mimeType: "application/zip" };
	const token = "d".repeat(64);
	state.chat.messages = [{ ...message(1, "Compare", "desk"), promptFiles: [
		archive, promptImage, { ...archive, token }, { ...archive, token: undefined },
	] }];
	const postMessage = vi.fn();
	window.aoDownloads = { postMessage, onmessage: null };
	onTestFinished(() => { delete window.aoDownloads; });
	render(<DownloadProvider client={client}>{view(client)}</DownloadProvider>);
	const rows = await screen.findAllByText("Bundle.zip");
	const draft = screen.getByRole("textbox", { name: /^Message/ });
	fireEvent.change(draft, { target: { value: "Keep this" } });
	const disclosure = rows[1].closest("summary")!;
	fireEvent.click(disclosure);
	const button = within(disclosure.parentElement!).getByRole("button", { name: "Download Bundle.zip" });
	fireEvent.click(button);
	expect(postMessage).toHaveBeenCalledTimes(1);
	const request = JSON.parse(postMessage.mock.calls[0][0]);
	expect(request.source).toEqual({ kind: "prompt", sessionId: "one", sequence: 1, identity: archive.identity,
		name: archive.name, bytes: archive.bytes, mimeType: archive.mimeType, token });
	act(() => window.aoDownloads!.onmessage?.(new MessageEvent("message", {
		data: JSON.stringify({ ...request, status: "CANCELLED" }),
	})));
	expect(draft).toHaveValue("Keep this");
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(rows[2].closest("details")!.querySelector("button")).toBeNull();
	expect(calls).toHaveLength(0);
});

it.each([404, 409])("identifies an unavailable chat ZIP as an archive (%s)", async status => {
	const { state, view, connect, calls } = fixture();
	const file = { ...promptImage, name: "Bundle.zip", mimeType: "application/zip" };
	state.chat.messages = [{ ...message(1, "Compare", "desk"), promptFiles: [file] }];
	render(view(connect()));
	fireEvent.click((await screen.findByText(file.name)).closest("summary")!);
	fireEvent.click(screen.getByLabelText("Open Bundle.zip · 1 of 1"));
	await waitFor(() => expect(calls).toHaveLength(1));
	await act(async () => calls[0].respond(status, {}));
	expect(await screen.findByText(/Original ZIP unavailable/)).toBeVisible();
});

it("opens a token-authorized chat ZIP only on request and saves its selected entry", async () => {
	const { state, view, connect, calls } = fixture();
	const client = connect();
	const file = { ...promptImage, name: "Bundle.zip", mimeType: "application/zip" };
	state.chat.messages = [{ ...message(1, "Compare", "desk"), promptFiles: [file] }];
	const postMessage = vi.fn();
	window.aoDownloads = { postMessage, onmessage: null };
	onTestFinished(() => { delete window.aoDownloads; });
	render(<DownloadProvider client={client}>{view(client)}</DownloadProvider>);
	fireEvent.click((await screen.findByText(file.name)).closest("summary")!);
	expect(calls).toHaveLength(0);
	fireEvent.click(screen.getByLabelText("Open Bundle.zip · 1 of 1"));
	await waitFor(() => expect(calls).toHaveLength(1));
	expect(calls[0].args).toMatchObject({ sessionId: "one", sequence: 1, token: file.token, thumbnail: false });
	await act(async () => calls[0].respond(200, { kind: "archive", archive: "bundle", entries: [
		{ name: "Site.bin", kind: "unsupported", id: "entry", exportable: true, bytes: 0 },
	] }));
	fireEvent.click(await screen.findByText("Site.bin"));
	fireEvent.click(screen.getByLabelText("Download file · Site.bin"));
	expect(JSON.parse(postMessage.mock.calls[0][0]).source).toMatchObject({ kind: "archive", archive: "bundle",
		entry: "entry", bytes: 0, original: { kind: "prompt", sessionId: "one", sequence: 1, token: file.token } });
	expect(calls).toHaveLength(1);
});

it.each(["child", "reviewer"])("binds the %s image action to its recorded owner through a picker return", async kind => {
	vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
	onTestFinished(() => { vi.unstubAllGlobals(); });
	const reviewer = kind === "reviewer" ? { reviewId: "panel", sessionId: row.id, pin: "round1", harness: "codex",
		name: "Reviewer", pr: "#84", role: "Primary", reports: [], status: "completed", readOnly: "Complete" } : undefined;
	const recipient = reviewer ? row : { ...row, id: "child", taskParentId: row.id };
	const { state, view, connect, calls } = fixture(undefined, recipient, row);
	state.chat.sessionId = recipient.id;
	state.chat.reviewId = reviewer?.reviewId;
	state.chat.messages = [{ ...message(1, "Map", "sent"), promptFiles: [promptImage] }];
	const postMessage = vi.fn();
	window.aoDownloads = { postMessage, onmessage: null };
	onTestFinished(() => { delete window.aoDownloads; });
	const renderChat = (client?: PairedClient) => <DownloadProvider client={client}>{view(client, { reviewer })}</DownloadProvider>;
	const client = connect();
	const app = render(renderChat(client));
	fireEvent.click(await screen.findByRole("button", { name: /^Open Shared name/ }));
	await waitFor(() => expect(calls).toHaveLength(1));
	const src = "https://appassets.androidplatform.net/preview/" + "e".repeat(36);
	await act(async () => calls[0].respond(200, { kind: "image", src }));
	fireEvent.click(await screen.findByRole("button", { name: "Expand image" }));
	const image = document.querySelector(".image-stage img")!;
	fireEvent.click(within(document.querySelector<HTMLElement>(".media.image")!).getByRole("button", { name: "File actions" }));
	fireEvent.click(await screen.findByRole("button", { name: "Download Shared name.png" }));
	const request = JSON.parse(postMessage.mock.calls[0][0]);
	expect(request.source).toEqual({ kind: "prompt", sessionId: recipient.id, reviewId: reviewer?.reviewId, sequence: 1,
		identity: promptImage.identity, token: promptImage.token, name: promptImage.name, bytes: 12, mimeType: "image/png" });
	client.close();
	app.rerender(renderChat());
	act(() => window.aoDownloads!.onmessage?.(new MessageEvent("message", { data: JSON.stringify({ ...request, status: "OFFLINE" }) })));
	expect(await screen.findByText("Check the host connection.")).toBeVisible();
	app.rerender(renderChat(connect()));
	await waitFor(() => expect(screen.getByText("Retry")).toBeEnabled());
	expect(document.querySelector(".image-stage img")).toBe(image);
	expect(calls).toHaveLength(1);
});

it("refreshes an older opening document after a stale download and waits for explicit re-selection", async () => {
	const { state, view, connect } = fixture({ messageId: "1" });
	const client = connect();
	const file = { ...brief, opening: true, token: promptImage.token };
	const opening = { ...message(1, "Check this", "work"), promptFiles: [file] };
	state.chat = { ...snapshot(), mobilePage: true, messages: [message(2, "Latest")], oldestSequence: 2, latestSequence: 2, hasMoreBefore: true };
	state.page = { ...snapshot(), mobilePage: true, messages: [opening] };
	const sent: { id: string; source: { token: string; sequence: number } }[] = [];
	window.aoDownloads = { postMessage: raw => sent.push(JSON.parse(raw)), onmessage: null };
	onTestFinished(() => { delete window.aoDownloads; });
	render(<DownloadProvider client={client}>{view(client)}</DownloadProvider>);
	fireEvent.click(await screen.findByText("Brief.md"));
	fireEvent.click(button("Download Brief.md"));
	expect(sent[0].source).toMatchObject({ sequence: 1, token: file.token });
	const token = "e".repeat(64);
	const earlier = vi.fn(() => ({ ...state.page!, messages: [{ ...opening, promptFiles: [{ ...file, token }] }] }));
	state.earlier = earlier;
	await act(async () => window.aoDownloads!.onmessage?.(new MessageEvent("message", {
		data: JSON.stringify({ ...sent[0], status: "STALE" }),
	})));
	expect(earlier).toHaveBeenCalledExactlyOnceWith(2, 12);
	expect(sent).toHaveLength(1);
	fireEvent.click(button("Download Brief.md"));
	expect(sent[1].source).toMatchObject({ sequence: 1, token });
});

it.each(["RENDER_FAILED", "DENIED"])("offers the original WebP only for local rendering failure (%s)", async failure => {
	const { state, view, connect, calls } = fixture();
	const client = connect();
	const file = { ...promptImage, name: "Map.webp", mimeType: "image/webp", bytes: 1432 };
	state.chat.messages = [{ ...message(1, "Map", "sent"), promptFiles: [file] }];
	render(<DownloadProvider client={client}>{view(client)}</DownloadProvider>);
	fireEvent.click(await screen.findByRole("button", { name: /^Open Map.webp/ }));
	await act(async () => calls[0].respond(0, {}, failure));
	if (failure === "DENIED") expect(screen.queryByRole("button", { name: "Download Map.webp" })).toBeNull();
	else {
		expect(screen.getByText(/couldn’t render/i)).toBeVisible();
		expect(button("Download Map.webp")).toBeEnabled();
	}
});

it("renews detail after a picker return without replacing or moving the zoomed image", async () => {
	vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
	onTestFinished(() => { vi.unstubAllGlobals(); });
	const { state, view, connect, calls } = fixture();
	state.chat.messages = [{ ...message(1, "Map", "sent"), promptFiles: [promptImage] }];
	const client = connect();
	const app = render(view(client));
	fireEvent.click(await screen.findByRole("button", { name: /^Open Shared name/ }));
	const preview = (id: string) => ({ kind: "image", src: "https://appassets.androidplatform.net/preview/" + id.repeat(36),
		detail: { source: id, width: 3600, height: 2400 } });
	await act(async () => calls[0].respond(200, preview("a")));
	fireEvent.click(button("Expand image"));
	const stage = document.querySelector<HTMLElement>(".image-stage")!;
	const image = stage.querySelector("img")!;
	Object.defineProperties(stage, { clientWidth: { value: 720 }, clientHeight: { value: 600 } });
	Object.defineProperty(image, "naturalWidth", { value: 900 });
	const zoom = button("Zoom image");
	fireEvent.click(zoom);
	fireEvent.keyDown(zoom, { key: "ArrowRight" });
	const transform = image.style.transform;
	expect(transform).toContain("scale(2)");
	client.close();
	app.rerender(view());
	const next = connect();
	app.rerender(view(next));
	await waitFor(() => expect(calls[1]?.op).toBe("downloadConversationImage"));
	expect(calls[1].args).toEqual(calls[0].args);
	await act(async () => calls[1].respond(200, preview("b")));
	await waitFor(() => expect(calls[2]).toMatchObject({ op: "imageRegion", args: { source: "b" } }));
	const decode = Object.getOwnPropertyDescriptor(HTMLImageElement.prototype, "decode");
	Object.defineProperty(HTMLImageElement.prototype, "decode", { configurable: true, value() {
		Object.defineProperty(this, "naturalWidth", { value: 720 });
		return Promise.resolve();
	} });
	onTestFinished(() => {
		if (decode) Object.defineProperty(HTMLImageElement.prototype, "decode", decode);
		else Reflect.deleteProperty(HTMLImageElement.prototype, "decode");
	});
	await act(async () => calls[2].respond(200, { src: preview("c").src }));
	expect(stage.querySelector(".image-detail img")).toHaveAttribute("src", preview("c").src);
	expect(stage.firstChild).toBe(image);
	expect(image.style.transform).toBe(transform);
});
