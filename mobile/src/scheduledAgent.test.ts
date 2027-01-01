import { act, renderHook, waitFor } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { PairedClient, type AutomationCapabilities, type ScheduleSelection } from "./client";
import type { NativePort } from "./bridge";
import { newAgent } from "./schedule";
import { useScheduledAgent } from "./scheduledAgent";

const agent = { harness: "codex", approvalModes: ["default"], memoryStatus: "available", memoryScope: "host" };
const capabilities = { agents: [agent] } as AutomationCapabilities;
const profile = { ...newAgent("codex"), approvalMode: "default" };

function host(handle: string) {
	const state = { probe: {} as { problem?: string; problemKind?: string; problemSource?: string },
		modes: ["accept-edits", "auto", "default"], key: "a".repeat(64), login: "device-codex", email: handle, orgId: "", orgName: "",
		workerModel: "project", workerEffort: "low", model: "large", work: true, ready: true, hold: false, release: () => {} };
	const port: NativePort = { onmessage: null, postMessage(raw) {
		const request = JSON.parse(raw);
		const { op, args } = request;
		const roster = { agents: [{ id: "codex", label: handle + " agent", effectiveReadiness: state.ready ? "ready" : "not_ready",
			installation: { state: "installed" }, authentication: { state: "unknown" } }] };
		const body = ({
			getTaskLaunch: { defaults: { projectId: args.projectId, worker: args.worker, config: {
				model: state.workerModel, effort: state.workerEffort, permissions: "bypass-permissions" } } },
			getAgentReadiness: roster, ensureAgentReadiness: roster,
			getStandaloneLaunch: { worker: args.worker, chatHarnesses: ["codex"],
				memories: { status: "available", source: "host", key: state.key } },
			getAgentModels: { agentId: "codex", models: [{ id: state.model, label: "Provider model", isDefault: true, efforts: ["high"] },
				{ id: "project", label: "Project model", efforts: ["low", "high"] }] },
			listAgentAccounts: { accounts: [
				{ provider: "codex", id: state.login, email: state.email, orgId: state.orgId, orgName: state.orgName, device: true, loggedIn: true, default: true, signedIn: false, ...(args.refresh && state.probe) },
				...(state.work ? [{ provider: "codex", id: "work", signedIn: true }] : []),
			] },
			listChatPermissionModes: { launchApprovalCheck: true, agents: [{ agent: "codex", modes: state.modes }] },
		} as Record<string, object>)[op];
		if (!body) return;
		const deliver = () => port.onmessage?.(new MessageEvent("message", { data: JSON.stringify({ ...request, body, status: 200 }) }));
		if (state.hold && op === "listAgentAccounts") state.release = deliver;
		else queueMicrotask(deliver);
	} };
	const client = new PairedClient(port, { handle, generation: "1" }, vi.fn());
	client.reconciled(0);
	return { client, state };
}

function launch(client: PairedClient, p: ScheduleSelection) {
	return renderHook(({ api, settings }) =>
		useScheduledAgent(api, capabilities, settings), { initialProps: { api: client, settings: p } });
}

it("uses the signed-in host default and ignores a response from a different pairing", async () => {
	const a = host("First"), b = host("Second");
	a.state.hold = true;
	const read = vi.spyOn(a.client, "read");
	const hook = launch(a.client, profile);
	await waitFor(() => expect(read).toHaveBeenCalledWith("listAgentAccounts", {}, expect.any(AbortSignal)));
	hook.rerender({ api: b.client, settings: profile });
	await waitFor(() => expect(hook.result.current.valid).toBe(true));
	await act(async () => a.state.release());
	const result = hook.result.current;
	expect(result.recipient).toBe("Second agent · Default · Second");
	expect(result.modelLabel).toBe("Provider model · Default effort");
	expect(result.choose("codex")).toEqual({ ...profile, approvalMode: "" });
	expect(await result.recheck(b.client, capabilities, b.client.signal)).toBe(true);
	b.state.login = "replacement";
	expect(await result.recheck(b.client, capabilities, b.client.signal)).toBe(false);
});

it.each(["model", "work", "modes", "key"] as const)("refuses a changed %s before saving or resuming", async key => {
	const { client, state } = host("Lab");
	const selected = { ...profile, accountId: "work", model: "large", effort: "high", useMemories: true, memoryScope: "host" };
	const hook = launch(client, selected);
	await waitFor(() => expect(hook.result.current.valid).toBe(true));
	const original = hook.result.current;
	if (key === "model") state.model = "replacement";
	if (key === "work") state.work = false;
	if (key === "modes") state.modes = ["auto"];
	if (key === "key") state.key = "b".repeat(64);
	expect(await original.recheck(client, capabilities, client.signal)).toBe(false);
	act(() => original.refresh());
	await waitFor(() => expect(hook.result.current.issue).toMatch(/model|account|policy|memories/i));
	expect(hook.result.current.valid).toBe(false);
	expect(selected.accountId).toBe("work");
});

it.each([["email", ""], ["orgId", "lab"], ["orgName", ""]] as const)("checks device identity when only %s changes in the same slot (project %s)", async (field, project) => {
	const { client, state } = host("Lab");
	const hook = renderHook(() => useScheduledAgent(client, capabilities, profile, undefined, project));
	await waitFor(() => expect(hook.result.current.valid).toBe(true));
	const reviewed = hook.result.current;
	expect(reviewed.current?.resolved).not.toContain(state.email);
	const read = vi.spyOn(client, "read");
	state[field] = "Replacement";
	expect(await reviewed.recheck(client, capabilities, client.signal)).toBe(false);
	expect(read).toHaveBeenCalledWith("listAgentAccounts", { refresh: true }, expect.any(AbortSignal));
});

it("rechecks the selected project memory folder, including host fallback and loss of access", async () => {
	const { client, state } = host("Lab");
	const selected = { ...profile, accountId: "work", model: "large", effort: "high", useMemories: true, memoryScope: "host" };
	const fallback = { ...capabilities, agents: [{ ...agent, memoryKey: state.key }] };
	const project = { ...capabilities, agents: [{ ...agent, memoryScope: "project", memoryKey: "b".repeat(64) }] };
	const hook = renderHook(({ c, p, key }) => useScheduledAgent(client, c, p, { memory: key }, "lab"),
		{ initialProps: { c: fallback, p: selected, key: state.key } });
	await waitFor(() => expect(hook.result.current.valid).toBe(true));
	expect(hook.result.current.memory.note).toBe("Host memories (fallback)");
	hook.rerender({ c: project, p: selected, key: state.key });
	expect(hook.result.current.valid).toBe(false);
	await waitFor(() => expect(hook.result.current.confirmMemory).toBe(true));
	const confirmed = { c: project, p: { ...selected, memoryScope: "project" }, key: project.agents[0].memoryKey };
	hook.rerender(confirmed);
	await waitFor(() => expect(hook.result.current.valid).toBe(true));
	expect(await hook.result.current.recheck(client, fallback, client.signal)).toBe(false);
	const lost = { ...project, agents: [{ ...project.agents[0], memoryStatus: "unavailable" }] };
	hook.rerender({ ...confirmed, c: lost });
	await waitFor(() => expect(hook.result.current.issue).toMatch(/turn off Use memories/i));
	expect(hook.result.current.valid).toBe(false);
	hook.rerender({ ...confirmed, c: lost, p: { ...selected, useMemories: false, memoryScope: "" } });
	await waitFor(() => expect(hook.result.current.valid).toBe(true));
	expect(hook.result.current.current?.login?.id).toBe("work");
});

it("shows and rechecks project worker defaults independently of the login and policy", async () => {
	const { client, state } = host("Lab");
	const settings = { ...profile, accountId: "work" };
	const hook = renderHook(p => useScheduledAgent(client, capabilities, p, {}, "lab"), { initialProps: settings });
	await waitFor(() => expect(hook.result.current.valid).toBe(true));
	const reviewed = hook.result.current;
	expect(reviewed.modelLabel).toBe("Project model · Low");
	expect(reviewed.policy.effective).toBe("default");
	expect(reviewed.current?.login?.id).toBe("work");
	expect(await reviewed.recheck(client, capabilities, client.signal)).toBe(true);
	state.workerEffort = "high";
	expect(await reviewed.recheck(client, capabilities, client.signal)).toBe(false);
	state.workerEffort = "low";
	state.workerModel = "large";
	expect(await reviewed.recheck(client, capabilities, client.signal)).toBe(false);
	hook.rerender({ ...settings, model: "large" });
	await waitFor(() => expect(hook.result.current.valid).toBe(true));
	expect(hook.result.current.modelLabel).toBe("Provider model · Default effort");
});

it("requires a verified default device identity even when a failed refresh retains the previous login", async () => {
	const { client, state } = host("Lab");
	const hook = launch(client, profile);
	await waitFor(() => expect(hook.result.current.valid).toBe(true));
	const reviewed = hook.result.current;
	for (const problemSource of ["identity", undefined, "limits"]) {
		state.probe = { problem: "context deadline exceeded", problemKind: "slow", problemSource };
		expect(await reviewed.recheck(client, capabilities, client.signal)).toBe(problemSource === "limits");
	}
});
