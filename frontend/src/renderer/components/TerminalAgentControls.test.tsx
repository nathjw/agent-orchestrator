import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { WorkspaceSession } from "../types/workspace";
import type { AgentSwitchProps } from "./chat/AgentSwitchPicker";
import { TerminalAgentPickerRow } from "./TerminalAgentControls";
import { useUiStore } from "../stores/ui-store";

const mocks = vi.hoisted(() => ({
	picker: undefined as undefined | { agentSwitch: AgentSwitchProps; pendingFooter?: ReactNode; terminal?: boolean; confirmSwitch?: boolean },
	localSwitch: vi.fn(),
	closeMenu: vi.fn(),
}));

vi.mock("./chat/AgentSwitchPicker", async (original) => ({
	...await original<typeof import("./chat/AgentSwitchPicker")>(),
	AgentModelPicker: (props: { agentSwitch: AgentSwitchProps; pendingFooter?: ReactNode }) => {
		mocks.picker = props;
		return <div>{props.pendingFooter}</div>;
	},
}));
vi.mock("../hooks/useConversation", () => ({
	useProviderSwitchCommand: () => ({ mutateAsync: mocks.localSwitch, isPending: false }),
}));
vi.mock("./menu-model", () => ({ useCloseMenu: () => mocks.closeMenu }));

const session: WorkspaceSession = {
	id: "session-1", workspaceId: "project-1", workspaceName: "Project", title: "Agent", provider: "codex",
	kind: "worker", mode: "tui", status: "idle", updatedAt: "2026-10-01T00:00:00Z", prs: [],
};

describe("TerminalAgentPickerRow", () => {
	afterEach(() => { vi.unstubAllEnvs(); useUiStore.setState({ globalToasts: [], globalToast: null }); });
	beforeEach(() => {
		mocks.localSwitch.mockReset().mockResolvedValue({});
		mocks.closeMenu.mockReset();
	});

	it("keeps a local terminal on the daemon's provider switch", async () => {
		render(<TerminalAgentPickerRow session={session} blocked={false} />);
		expect(mocks.picker?.agentSwitch.agents).toBeUndefined();
		act(() => mocks.picker?.agentSwitch.onPendingChange({ harness: "claude-code" }));
		fireEvent.click(await screen.findByRole("button", { name: "Switch" }));
		await waitFor(() => expect(mocks.localSwitch).toHaveBeenCalledWith(expect.objectContaining({ targetHarness: "claude-code" })));
	});

	it("offers an explicit Chat switch, waits for valid settings and preserves a failed switch's diagnostics", async () => {
		vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
		mocks.localSwitch.mockRejectedValue({ reason: { code: "PROVIDER_SWITCH_failed", message: "The source agent was restored", requestId: "request-42", details: { phase: "preflight" } } });
		render(<TerminalAgentPickerRow session={{ ...session, mode: "chat" }} hostId="box-a" blocked={false} />);
		expect(mocks.picker).toMatchObject({ terminal: false, confirmSwitch: true, agentSwitch: { hostId: "box-a", sessionKind: "worker" } });
		act(() => mocks.picker?.agentSwitch.onPendingChange({ harness: "opencode-v2", resolving: true }));
		expect(await screen.findByRole("button", { name: "Switch" })).toBeDisabled();
		act(() => mocks.picker?.agentSwitch.onPendingChange({ harness: "opencode-v2", unavailableReason: "No enabled models" }));
		expect(screen.getByRole("button", { name: "Switch" })).toBeDisabled();
		act(() => mocks.picker?.agentSwitch.onPendingChange({ harness: "opencode-v2", model: "local/deepseek", effort: "80" }));
		fireEvent.click(screen.getByRole("button", { name: "Switch" }));
		await waitFor(() => expect(useUiStore.getState().globalToast?.details).toContain("request-42"));
		expect(useUiStore.getState().globalToast).toMatchObject({ tone: "error", durationMs: 0, placement: "top-center", dismissible: true });
		expect(mocks.localSwitch).toHaveBeenCalledWith(expect.objectContaining({ targetHarness: "opencode-v2", model: "local/deepseek", effort: "80" }));
		expect(mocks.closeMenu).not.toHaveBeenCalled();
		expect(screen.getByRole("button", { name: "Switch" })).toBeEnabled();
	});
});
