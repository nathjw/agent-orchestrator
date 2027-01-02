import "@testing-library/jest-dom/vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { NativePort } from "./bridge";
import { PairedClient } from "./client";
import { CodexLoginEntry, CodexLoginProvider } from "./CodexLogin";

const handle = "a".repeat(36);
const pending = { id: "login-1", agentId: "codex", method: "device_code", status: "running", expiresAt: "2026-01-01T10:15:00Z" };
const coded = { ...pending, loginUrl: "https://auth.openai.com/codex/device", deviceCode: "ABCD-12345" };
const ok = (body: object) => ({ status: 200, body });
const refused = (code: string, details?: object) => ({ status: 409, body: { error: "conflict", code, message: "private detail", details } });
type Result = { status?: number; failure?: string; body?: object };

const click = async (name: string | RegExp) => act(async () => { fireEvent.click(screen.getByRole("button", { name })); });
const advance = async (ms: number) => act(async () => vi.advanceTimersByTimeAsync(ms));

beforeEach(() => { vi.useFakeTimers(); });
afterEach(() => { vi.useRealTimers(); });

async function setup(overrides: Record<string, () => Result> = {}) {
	const requests: { op: string; args: object }[] = [];
	const replies: Record<string, () => Result> = {
		startAgentUILogin: () => ok(pending), getAgentUILogin: () => ok(coded), cancelAgentUILogin: () => ok({ ...pending, status: "cancelled" }),
		probeAgent: () => ok({ installed: true, supported: true, agent: { id: "codex", label: "Codex", authStatus: "authorized" } }),
		listAgentAccounts: () => ok({ accounts: [] }), openCodexDevicePage: () => ok({}), ...overrides,
	};
	const port: NativePort = { onmessage: null, postMessage(raw) {
		const request = JSON.parse(raw);
		if (request.op === "cancel") return;
		requests.push({ op: request.op, args: request.args });
		const reply = replies[request.op]!();
		queueMicrotask(() => port.onmessage?.(new MessageEvent("message", { data: JSON.stringify({ ...request, ...reply }) })));
	} };
	let generation = 0;
	const connect = () => {
		const client: PairedClient = new PairedClient(port, { handle, generation: String(++generation) }, () => client.close());
		client.reconciled(0);
		return client;
	};
	const view = (client?: PairedClient) => <CodexLoginProvider host="Linux lab" client={client}><CodexLoginEntry /></CodexLoginProvider>;
	let client = connect();
	const app = render(view(client));
	await click(/^Codex sign-in/);
	return {
		replies, requests, count: (op: string) => requests.filter(r => r.op === op).length,
		background: async () => act(async () => { client.close(); app.rerender(view()); }),
		foreground: async () => act(async () => { client = connect(); app.rerender(view(client)); }),
	};
}

it("keeps the code through the browser trip and confirms with the host", async () => {
	const f = await setup();
	expect(screen.getByText(/replaces the default Codex login on Linux lab/)).toBeVisible();
	expect(f.requests).toEqual([]);
	await click("Get a code");
	await advance(0);
	expect(f.requests[0]).toEqual({ op: "startAgentUILogin", args: { agent: "codex", method: "device_code" } });
	expect(screen.getByLabelText("Device code")).toHaveTextContent("ABCD-12345");
	await click("Copy and open");
	expect(f.requests.at(-1)).toEqual({ op: "openCodexDevicePage", args: { code: "ABCD-12345" } });
	await f.background();
	const before = f.requests.length;
	await advance(60_000);
	expect(f.requests).toHaveLength(before);
	expect(screen.getByLabelText("Device code")).toBeVisible();
	expect(screen.getByText(/Waiting for Linux lab to reconnect/)).toBeVisible();

	f.replies.getAgentUILogin = () => ok({ ...pending, status: "succeeded" });
	await f.foreground();
	await advance(0);
	expect(screen.getByRole("status")).toHaveTextContent("Codex is signed in on Linux lab.");
	expect(f.count("startAgentUILogin")).toBe(1);
	expect(f.requests.at(-1)).toEqual({ op: "listAgentAccounts", args: { refresh: true } });
	await click("Done");
	expect(screen.getByRole("button", { name: /^Codex sign-in/ })).toHaveTextContent("Signed in");
});

it("recovers a login the host still holds and keeps it when the sheet closes", async () => {
	const f = await setup({ startAgentUILogin: () => refused("AGENT_AUTH_IN_PROGRESS", { operationId: "login-1" }) });
	await click("Get a code");
	await advance(0);
	expect(screen.getByLabelText("Device code")).toHaveTextContent("ABCD-12345");
	await click("Close Codex sign-in");
	expect(f.count("cancelAgentUILogin")).toBe(0);
	await click(/^Codex sign-in.*Waiting for approval/);
	await click("Cancel sign-in");
	await advance(0);
	expect(f.requests.at(-1)).toEqual({ op: "cancelAgentUILogin", args: { agent: "codex", operationId: "login-1" } });
	expect(screen.getByRole("button", { name: "Get a code" })).toBeEnabled();
});

it("stops a sign-in of another kind only on request", async () => {
	const f = await setup({ startAgentUILogin: () => refused("AGENT_AUTH_IN_PROGRESS", { operationId: "login-1" }),
		getAgentUILogin: () => ok({ ...pending, method: "browser" }) });
	await click("Get a code");
	await advance(0);
	expect(screen.getByText(/Another Codex sign-in is already open/)).toBeVisible();
	expect(f.count("cancelAgentUILogin")).toBe(0);
	await click("Stop the other sign-in");
	expect(f.count("cancelAgentUILogin")).toBe(1);
});

it.each([
	["timed_out", () => ok({ ...pending, status: "timed_out" }), /code expired/],
	["failed", () => ok({ ...pending, status: "failed" }), /didn’t finish/],
	["lost", () => ({ status: 404, body: { error: "not_found", code: "AGENT_AUTH_OPERATION_NOT_FOUND", message: "private detail" } }), /code expired/],
])("offers a new code after a login that is %s", async (_name, read, message) => {
	const f = await setup({ getAgentUILogin: read });
	await click("Get a code");
	await advance(0);
	expect(screen.getByRole("alert")).toHaveTextContent(message);
	expect(document.body).not.toHaveTextContent("private detail");
	const polls = f.count("getAgentUILogin");
	await advance(10_000);
	expect(f.count("getAgentUILogin")).toBe(polls);
	expect(f.count("probeAgent")).toBe(0);
	expect(screen.getByRole("button", { name: "Get a new code" })).toBeEnabled();
});

it("does not claim success the host cannot confirm", async () => {
	const f = await setup({ getAgentUILogin: () => ok({ ...pending, status: "succeeded" }),
		probeAgent: () => ok({ installed: true, supported: true, agent: { id: "codex", label: "Codex", authStatus: "unauthorized" } }) });
	await click("Get a code");
	await advance(10_000);
	expect(f.count("probeAgent")).toBe(4);
	expect(screen.getByRole("alert")).toHaveTextContent("couldn’t confirm");
	f.replies.probeAgent = () => ok({ installed: true, supported: true, agent: { id: "codex", label: "Codex", authStatus: "authorized" } });
	await click("Check again");
	await advance(0);
	expect(screen.getByRole("status")).toHaveTextContent("Codex is signed in");
});
