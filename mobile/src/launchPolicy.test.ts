import { act, renderHook, waitFor } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { HostError, PairedClient } from "./client";
import { approvalOrder } from "../../packages/product-ui/src/approval";
import { launchPolicy, scheduledPolicy, readLaunchModes, useLaunchModes } from "./launchPolicy";

function host(handle: string) {
	const client = new PairedClient({ onmessage: null, postMessage() {} }, { handle, generation: "1" }, vi.fn());
	client.reconciled(0);
	return { client, read: vi.spyOn(client, "read") };
}
const reply = (modes: string[], agent = "codex") => ({ status: 200, requestId: "test",
	body: { agents: modes.length ? [{ agent, modes }] : [] } });

it("bounds rediscovery when readiness omits the selected harness", async () => {
	vi.useFakeTimers();
	try {
		const { client, read } = host("lab");
		read.mockResolvedValue(reply([]));
		const hook = renderHook(() => useLaunchModes(client, "", "codex"));
		for (let i = 0; i < 12; i++) await act(() => vi.advanceTimersByTimeAsync(3000));
		expect(read).toHaveBeenCalledTimes(10);
		expect(launchPolicy("codex", undefined, hook.result.current.offer).issue).toMatch(/still unconfirmed/);
		read.mockResolvedValue(reply(["auto"]));
		await act(async () => hook.result.current.refresh());
		expect(hook.result.current.offer?.modes).toEqual(["auto"]);
	} finally { vi.useRealTimers(); }
});

it("isolates late catalogs across pairings, account changes, models and agents", async () => {
	const a = host("a"), b = host("b");
	let release!: (value: ReturnType<typeof reply>) => void;
	a.read.mockReturnValueOnce(new Promise(resolve => { release = resolve; }));
	b.read.mockResolvedValue(reply(["accept-edits"]));
	const initialProps = { api: a.client, account: "one", agent: "codex", model: "atlas" };
	const hook = renderHook(({ api, agent, account, model }) => useLaunchModes(api, "lab", agent, account, model), { initialProps });
	const next = { ...initialProps, api: b.client };
	hook.rerender(next);
	await waitFor(() => expect(hook.result.current.offer?.modes).toEqual(["accept-edits"]));
	await act(async () => release(reply(["default"])));
	expect(hook.result.current.offer?.modes).toEqual(["accept-edits"]);
	hook.rerender({ ...next, account: "two" });
	hook.rerender({ ...next, account: "two", model: "stream" });
	b.read.mockResolvedValue(reply(["default"], "deepseek-harness"));
	hook.rerender({ ...next, agent: "deepseek-harness" });
	await waitFor(() => expect(hook.result.current.offer?.modes).toEqual(["default"]));
	expect(b.read).toHaveBeenCalledTimes(4);
	expect(b.read).toHaveBeenLastCalledWith("listChatPermissionModes", { agents: "deepseek-harness" }, expect.any(AbortSignal));
	const native = launchPolicy("deepseek-harness", undefined, hook.result.current.offer, "bypass-permissions");
	expect(native.fields).toEqual({ approvalMode: "default" });
	expect(native.summary).toBe("Use agent permissions");
	expect(launchPolicy("deepseek-harness", { harness: "codex", mode: "default" }, hook.result.current.offer).effective).toBeUndefined();
	expect(launchPolicy("codex", undefined, hook.result.current.offer).effective).toBeUndefined();
	await act(async () => b.client.close());
	expect(hook.result.current.offer).toBeUndefined();
});

it("does not treat malformed, denied or timed-out catalogs as a legacy host", async () => {
	const { client, read } = host("home");
	read.mockResolvedValueOnce(reply(["auto"], "claude-code")).mockResolvedValueOnce(reply(["plan"]))
		.mockRejectedValueOnce(new HostError("listChatPermissionModes", 403))
		.mockRejectedValueOnce(new HostError("listChatPermissionModes", 504));
	for (let n = 0; n < 4; n++) {
		const offer = await readLaunchModes(client, "codex", client.signal);
		expect(launchPolicy("codex", undefined, offer).effective).toBeUndefined();
		expect(offer.error).toBeTruthy();
	}
});

it.each([
	["codex", ["default"]],
	["deepseek-harness", ["auto", "bypass-permissions"]],
	["claude-code", ["bypass-permissions"]],
	["opencode-v2", []],
] as const)("restricts %s to explicitly supported unattended policies without inheritance", (harness, allowed) => {
	const offer = { harness, modes: approvalOrder, guarded: true };
	const policy = scheduledPolicy(harness, "", approvalOrder, offer);
	expect(policy.modes).toEqual(allowed);
	expect(policy.inherited).toBeUndefined();
	expect(policy.effective).toBeUndefined();
	for (const mode of approvalOrder) {
		const picked = scheduledPolicy(harness, mode, approvalOrder, offer);
		expect(picked.effective).toBe(allowed.some(m => m === mode) ? mode : undefined);
		expect(scheduledPolicy(harness, mode, approvalOrder, { ...offer, harness: "stale" }).effective).toBeUndefined();
		expect(scheduledPolicy(harness, mode, [], offer).effective).toBeUndefined();
		expect(scheduledPolicy(harness, mode, approvalOrder, { ...offer, modes: [] }).effective).toBeUndefined();
		expect(scheduledPolicy(harness, mode, approvalOrder, { ...offer, guarded: false }).effective).toBeUndefined();
	}
});
