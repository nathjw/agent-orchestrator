import "@testing-library/jest-dom/vitest";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { it, expect, onTestFinished, vi } from "vitest";
import type { NativePort } from "./bridge";
import { PairedClient, type StandaloneBody } from "./client";
import { ProjectHome } from "./ProjectHome";
import { Workspace } from "./Workspace";
import { header, menu, more } from "./test/navigation";
import { full, phone } from "./test/setup";

const button = (name: string) => screen.getByRole("button", { name });
const field = () => screen.getByLabelText("First message");
const write = (value: string) => fireEvent.change(field(), { target: { value } });
const row = { id: "one", harness: "codex", kind: "worker", mode: "chat", prs: [], createdAt: "1", updatedAt: "1",
	statusReadiness: "ready", status: "idle", displayName: "Same title" };
const back = async () => act(async () => { expect(window.aoBack?.()).toBe(true); });

function paired(handle = "north") {
	const host = { handle, label: handle, status: "ONLINE" as const, address: "https://example.invalid" };
	const scope = { handle, generation: "1" };
	const state = { modes: ["default", "accept-edits", "auto", "bypass-permissions"], writes: [] as StandaloneBody[], operations: [] as string[], opened: false, legacy: false,
		committed: "", reserved: "", failDelivery: "", defaultModel: "",
		empty: false, hold: false, incomplete: false, wrongId: false, ready: true, source: "host", session: { ...row },
		release: () => {}, pause: "", resume: () => {}, receiptSupport: true, login: false, saved: false };
	const port: NativePort = { onmessage: null, postMessage(raw) {
		const request = JSON.parse(raw);
		const { op, args } = request;
		if (op === "cancel" || op === "checkpoint") return;
		state.operations.push(op);
		const reply = (body: object, status = 200) => {
			const deliver = () => port.onmessage?.(new MessageEvent("message", { data: JSON.stringify({ ...request, body, status }) }));
			if (state.pause === op) state.resume = deliver;
			else queueMicrotask(deliver);
		};
		switch (op) {
			case "getInbox": return reply({ entries: [], hasMore: false });
			case "listSessions": return reply({ sessions: state.empty ? [] : [{ ...row, id: "unrelated" }] });
			case "getStandaloneLaunch": return state.legacy ? reply({}, 501) :
				reply({ worker: args.worker, chatHarnesses: ["codex"], memories: { source: state.source, status: "available", key: "a".repeat(64) } });
			case "getAgentReadiness":
			case "ensureAgentReadiness": return reply({ agents: [{ id: "codex", installation: { state: "installed" },
				authentication: { state: "unknown" }, effectiveReadiness: state.ready ? "ready" : "not_ready" }] });
			case "listChatPermissionModes": return reply({ launchApprovalCheck: true, agents: state.modes.length ? [{ agent: args.agents, modes: state.modes }] : [] });
			case "getAgentModels": return reply({ agentId: "codex", models: state.defaultModel ? [
				{ id: state.defaultModel, label: state.defaultModel, isDefault: true, efforts: ["high"] }] : [] });
			case "listAgentAccounts": return reply({ accounts: state.login ? [
				{ id: "device", provider: "codex", device: true, default: true, loggedIn: true, signedIn: false }] : [] });
			case "getStandaloneReceipt": {
				if (!state.receiptSupport) return reply({}, 501);
				if (state.incomplete || state.reserved === args.clientRequestId) return reply({ code: "CLIENT_REQUEST_INCOMPLETE" }, 409);
				return reply({ clientRequestId: state.wrongId ? "other" : args.clientRequestId, projectId: "",
					sessionId: state.committed === args.clientRequestId ? row.id : "" });
			}
			case "spawnStandalone":
				state.writes.push(args.body);
				if (state.failDelivery) {
					if (state.failDelivery === "CHAT_PERMISSION_MODE_UNSUPPORTED") return reply({ code: state.failDelivery }, 400);
					if (state.failDelivery !== "ACCOUNT_CHANGED") state.reserved = args.body.clientRequestId;
					return reply({ code: state.failDelivery }, 409);
				}
				state.saved = Object.values(phone.get(handle) ?? {}).some(value => JSON.parse(value)?.body?.clientRequestId === args.body.clientRequestId);
				state.release = () => { state.committed = args.body.clientRequestId; reply({ session: row }, 201); };
				if (state.hold) return;
				return reply({}, 504);
			case "getSession": return reply({ session: { ...state.session, id: args.sessionId } });
			case "listTaskAgents": return reply({ agents: [] });
			case "getSessionConversation":
				state.opened = true;
				return reply({ sessionId: args.sessionId, conversationId: "id", controller: "ready", mode: "chat",
					messages: [], activities: [], turns: [] });
			default: throw new Error(op);
		}
	} };
	const lost = vi.fn();
	const client = new PairedClient(port, scope, lost);
	client.reconciled(0);
	const view = <Workspace handle={handle} port={{ postMessage() {}, onmessage: null }}>
		<ProjectHome host={host} client={client} data={{ ...scope, projects: [], synced: 0 }}
			warning="" reconnect={vi.fn()} manage={vi.fn()} />
	</Workspace>;
	return { view, state, client, lost };
}

async function compose(text = "Same title") {
	fireEvent.click(button("General Chat"));
	await screen.findByText("Same title");
	header("New chat");
	expect(field()).toHaveFocus();
	write(text);
}

async function send(label = "Send message") {
	await waitFor(() => expect(button(label)).toBeEnabled());
	fireEvent.click(button(label));
}

it("keeps a single delayed header status through chat setup, typing and policy discovery", async () => {
	const { view, state } = paired();
	render(view);
	fireEvent.click(button("General Chat"));
	await screen.findByText("Same title");
	vi.useFakeTimers();
	onTestFinished(() => { vi.useRealTimers(); });
	state.pause = "getAgentReadiness";
	header("New chat");
	const tick = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
	write("Compare routes");
	await tick(150);
	expect(screen.queryByRole("status")).toBeNull();
	expect(button("Send message")).toBeDisabled();
	await tick(50);
	const status = within(screen.getByRole("banner")).getByRole("status");
	expect(status).toHaveTextContent("Loading settings…");
	for (const next of ["getAgentModels", "listChatPermissionModes"]) {
		state.pause = next;
		await act(async () => state.resume());
		expect(state.operations).toContain(next);
		write("Compare both routes");
		await tick(300);
		expect(screen.getByRole("status")).toBe(status);
		expect(status).toHaveTextContent("Loading settings…");
		expect(screen.queryByRole("button", { name: "Retry settings" })).toBeNull();
		expect(button("Send message")).toBeDisabled();
		expect(field()).toHaveFocus();
	}
	await act(async () => state.resume());
	expect(screen.queryByRole("status")).toBeNull();
	expect(button("Send message")).toBeEnabled();
	expect(field()).toHaveValue("Compare both routes");
	expect(state.writes).toEqual([]);
});

it("offers recovery only after automatic policy checks are exhausted", async () => {
	const { state, view } = paired();
	state.modes = [];
	render(view);
	fireEvent.click(button("General Chat"));
	await screen.findByText("Same title");
	vi.useFakeTimers();
	onTestFinished(() => { vi.useRealTimers(); });
	await act(async () => header("New chat"));
	write("Compare routes");
	header("Chat settings");
	fireEvent.click(screen.getByRole("button", { name: /^Approval policy/ }));
	expect(screen.queryByRole("button", { name: /^Retry/ })).toBeNull();
	await act(() => vi.advanceTimersByTimeAsync(300));
	expect(screen.getByText("Loading policies…")).toBeVisible();
	await back();
	await back();
	for (let n = 0; n < 9; n++) {
		expect(screen.queryByRole("button", { name: "Retry settings" })).toBeNull();
		expect(button("Send message")).toBeDisabled();
		await act(() => vi.advanceTimersByTimeAsync(3000));
	}
	expect(screen.getByRole("status")).toHaveTextContent(/still unconfirmed/);
	state.modes = ["auto"];
	await act(async () => { fireEvent.click(button("Retry settings")); });
	expect(button("Send message")).toBeEnabled();
	expect(screen.queryByRole("status")).toBeNull();
	expect(state.writes).toEqual([]);
});

it("keeps the draft when the host cannot confirm the policy during Send", async () => {
	const { state, view } = paired();
	render(view);
	await compose("Compare routes");
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	state.modes = [];
	fireEvent.click(button("Send message"));
	await screen.findByText(/Couldn’t confirm approval policy/);
	expect(button("Send message")).toBeDisabled();
	expect(screen.queryByRole("button", { name: "Retry settings" })).toBeNull();
	expect(field()).toHaveValue("Compare routes");
	expect(state.writes).toEqual([]);
});

it("opens the same unsent first message from the empty pill and header plus", async () => {
	const { view, state } = paired();
	state.empty = true;
	render(view);
	fireEvent.click(button("General Chat"));
	await screen.findByText("Start a conversation");
	expect(screen.getAllByRole("button", { name: "New chat" })).toHaveLength(2);
	fireEvent.click(document.querySelector(".empty-chats button")!);
	expect(field()).toHaveFocus();
	write("Keep this draft");
	await back();
	header("New chat");
	expect(field()).toHaveValue("Keep this draft");
	expect(state.writes).toHaveLength(0);
});

it("checks exact receipts, retries only an identical upload and never creates a follow-up", async () => {
	const { state, view } = paired();
	state.login = true;
	render(view);
	await compose();
	await send();
	expect(await screen.findByRole("button", { name: "Retry first message" })).toBeVisible();
	expect(state.saved).toBe(true);
	expect(state.writes[0]).toMatchObject({ prompt: "Same title", expectedDefaultAccountId: "device", useMemories: true });
	expect(state.writes[0]).not.toHaveProperty("projectId");
	expect(state.writes[0]).not.toHaveProperty("model");
	write("Changed");
	expect(button("Retry first message")).toBeDisabled();
	write("Same title");
	state.hold = true;
	await send("Retry first message");
	await waitFor(() => expect(state.writes).toHaveLength(2));
	expect(state.writes[1]).toEqual(state.writes[0]);
	fireEvent.keyDown(field(), { key: "Enter", ctrlKey: true });
	await act(async () => state.release());
	await waitFor(() => expect(state.opened).toBe(true));
	expect(state.writes).toHaveLength(2);
	expect(state.operations.filter(op => /^(send|create|spawnSession|stage|getTask|listTaskGroups)/.test(op))).toEqual([]);
});

it.each(["SPAWN_DELIVER_PROMPT_FAILED", "CHAT_CONTROLLER_NOT_READY"])("recovers a reserved ID after %s", async code => {
	const { state, view } = paired();
	state.failDelivery = code;
	const first = render(view);
	await compose("Keep this message");
	await send();
	await screen.findByText(/hasn’t finished/);
	expect(button("Retry first message")).toBeDisabled();
	first.unmount();
	state.failDelivery = "";
	render(view);
	fireEvent.click(button("General Chat"));
	header("New chat");
	fireEvent.click(await screen.findByRole("button", { name: "Prepare separate draft" }));
	fireEvent.click(button("Prepare draft"));
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	expect(field()).toHaveValue("Keep this message");
	expect(state.writes).toHaveLength(1);
	await send();
	await waitFor(() => expect(state.writes).toHaveLength(2));
	expect(state.writes[1].clientRequestId).not.toBe(state.reserved);
	expect(state.writes[1].prompt).toBe("Keep this message");
});

it("allows separation when preflight finds an incomplete ID without a saved request", async () => {
	const { state, view } = paired();
	state.incomplete = true;
	render(view);
	await compose("Orphaned draft");
	await send();
	fireEvent.click(await screen.findByRole("button", { name: "Prepare separate draft" }));
	fireEvent.click(button("Prepare draft"));
	expect(field()).toHaveValue("Orphaned draft");
	expect(state.writes).toHaveLength(0);
	expect(state.opened).toBe(false);
});

it.each([
	["ACCOUNT_CHANGED", /Check the account/],
	["CHAT_PERMISSION_MODE_UNSUPPORTED", /Agent default · Approve for me is unavailable/],
] as const)("unlocks settings after %s without reserving the ID", async (code, message) => {
	const { state, view } = paired();
	state.failDelivery = code;
	render(view);
	await compose();
	await send();
	await screen.findByText(message);
	expect(state.operations.filter(op => op === "getStandaloneReceipt")).toHaveLength(2);
	expect(button("Chat settings")).toBeEnabled();
	expect(field()).toHaveValue("Same title");
	expect(state.writes).toHaveLength(1);
});

it("sends the concrete default model without touching the picker", async () => {
	const { state, view } = paired();
	state.defaultModel = "atlas";
	render(view);
	await compose();
	await send();
	await waitFor(() => expect(state.writes).toHaveLength(1));
	expect(state.writes[0].model).toBe("atlas");
});

it("stops before launch if the displayed default model changes, even with compatible effort", async () => {
	const { state, view } = paired();
	state.defaultModel = "atlas";
	render(view);
	await compose();
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	header("Chat settings");
	expect(screen.getByLabelText("Model")).toHaveDisplayValue("Default · atlas");
	fireEvent.change(screen.getByLabelText("Effort"), { target: { value: "high" } });
	await back();
	state.defaultModel = "stream";
	await send();
	await screen.findByText(/Launch settings changed/);
	expect(state.writes).toHaveLength(0);
	expect(field()).toHaveValue("Same title");
	header("Chat settings");
	await waitFor(() => expect(screen.getByLabelText("Model")).toHaveDisplayValue("Default · stream"));
	expect(screen.getByLabelText("Effort")).toHaveValue("high");
	await back();
	await send();
	await waitFor(() => expect(state.writes).toHaveLength(1));
	expect(state.writes[0]).toMatchObject({ model: "stream", effort: "high" });
});

it("exposes readiness feedback and the intact draft after sending from the expanded editor", async () => {
	const { state, view } = paired();
	state.ready = false;
	render(view);
	await compose("Keep writing");
	more("Expand reply");
	expect(screen.getByRole("dialog", { name: /^Write reply/ })).toBeVisible();
	await send();
	expect(await screen.findByText(/Check installation/)).toBeVisible();
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(field()).toHaveValue("Keep writing");
	expect(button("Retry settings")).toBeVisible();
	expect(state.writes).toHaveLength(0);
});

it("keeps two hosts and edited drafts apart across navigation and a late acknowledgement", async () => {
	const a = paired(), b = paired("south");
	a.state.hold = true;
	const first = render(a.view);
	await compose("North");
	await send();
	await waitFor(() => expect(a.state.writes).toHaveLength(1));
	write("North later");
	await back();
	expect(button("New chat")).toBeVisible();
	first.unmount();
	const other = render(b.view);
	await compose("South");
	await act(async () => a.state.release());
	expect(field()).toHaveValue("South");
	expect(b.state.operations).not.toContain("getSession");
	expect(a.state.opened).toBe(false);
	other.unmount();
	render(a.view);
	fireEvent.click(button("General Chat"));
	header("New chat");
	await waitFor(() => expect(a.state.opened).toBe(true));
	await back();
	header("New chat");
	expect(field()).toHaveValue("North later");
	expect(a.state.writes).toHaveLength(1);
});

it.each(["legacy", "receipt", "readiness", "storage"])("keeps the first message when blocked by %s", async reason => {
	const { state, view } = paired();
	state.legacy = reason === "legacy";
	state.ready = reason !== "readiness";
	state.receiptSupport = reason !== "receipt";
	render(view);
	await compose();
	if (reason === "storage") full.add("north");
	if (!state.legacy) await send();
	await screen.findByText(reason === "storage" ? /Couldn’t save the first message/ :
		reason === "readiness" ? /Check installation/ : /Update AO on the host/);
	expect(field()).toHaveValue("Same title");
	expect(state.writes).toHaveLength(0);
	if (state.legacy) {
		await back();
		fireEvent.click(screen.getByText("Same title"));
		await waitFor(() => expect(state.opened).toBe(true));
	}
});

it.each(["incomplete", "wrongId", "project", "child", "terminal", "wrongAgent", "replaced"])("blocks %s receipts", async reason => {
	const { state, view } = paired();
	state.hold = true;
	state.source = "project";
	render(view);
	await compose();
	await send();
	await waitFor(() => expect(state.writes).toHaveLength(1));
	expect(state.writes[0].useMemories).toBe(false);
	state.incomplete = reason === "incomplete";
	state.wrongId = reason === "wrongId";
	if (reason === "project") Object.assign(state.session, { projectId: "lab" });
	if (reason === "child") Object.assign(state.session, { taskParentId: "lead" });
	if (reason === "terminal") state.session.mode = "tui";
	if (reason === "wrongAgent") state.session.harness = "claude-code";
	if (reason === "replaced") state.session.createdAt = "2";
	await act(async () => state.release());
	await screen.findByText(/Couldn’t verify this chat|hasn’t finished/);
	expect(field()).toHaveValue("Same title");
	expect(state.opened).toBe(false);
	expect(button("Retry first message")).toBeDisabled();
});

it("leaves no pending creation when Back closes a draft in the drawer flow", async () => {
	const { state, view } = paired();
	render(view);
	await compose("Keep");
	menu("General Chat");
	await screen.findByRole("button", { name: "New chat" });
	header("New chat");
	expect(field()).toHaveValue("Keep");
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	expect(state.writes).toHaveLength(0);
});

it("resolves a timed-out upload on a fresh connection without submitting again", async () => {
	const original = paired();
	original.state.hold = true;
	const first = render(original.view);
	await compose();
	await waitFor(() => expect(button("Send message")).toBeEnabled());
	vi.useFakeTimers();
	try {
		original.lost.mockImplementation(() => original.client.close());
		await act(async () => { fireEvent.click(button("Send message")); });
		expect(original.state.writes).toHaveLength(1);
		await act(async () => vi.advanceTimersByTimeAsync(140001));
		expect(original.lost).toHaveBeenCalledOnce();
		expect(field()).toHaveValue("Same title");
	} finally { vi.useRealTimers(); }
	first.unmount();
	const restored = paired();
	restored.state.committed = original.state.writes[0].clientRequestId;
	render(restored.view);
	fireEvent.click(button("General Chat"));
	header("New chat");
	await waitFor(() => expect(restored.state.opened).toBe(true));
	expect(restored.state.writes).toHaveLength(0);
});

it("requires an informed bypass-only choice and never retries under another policy", async () => {
	const { view, state } = paired();
	state.modes = ["bypass-permissions"];
	render(view);
	await compose("Look at the map");
	await screen.findByText(/only offers Bypass permissions/);
	expect(button("Send message")).toBeDisabled();
	header("Chat settings");
	fireEvent.click(screen.getByRole("button", { name: /^Approval policy/ }));
	const bypass = screen.getByRole("radio", { name: /Bypass permissions.*Never asks before acting/ });
	expect(bypass).not.toBeChecked();
	expect(screen.getAllByRole("radio")).toHaveLength(1);
	fireEvent.click(bypass);
	await back();
	expect(state.writes).toHaveLength(0);
	await send();
	await screen.findByRole("button", { name: "Retry first message" });
	expect(state.writes[0]).toMatchObject({ approvalMode: "bypass-permissions", expectedApprovalMode: "bypass-permissions" });
	state.modes = ["auto"];
	await send("Retry first message");
	await screen.findByText(/Bypass permissions is unavailable/);
	expect(field()).toHaveValue("Look at the map");
	expect(state.writes).toHaveLength(1);
	expect(state.operations.filter(op => /^(send|set|create|getTask|listTaskGroups)/.test(op))).toEqual([]);
});
