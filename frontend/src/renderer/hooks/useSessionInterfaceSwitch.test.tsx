import { act, renderHook, waitFor } from "@testing-library/react";
import type { ReactElement } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { WorkspaceSession } from "../types/workspace";
import type { SessionInterfaceTransition, SessionInterfaceTransitionStatus } from "./useSessionInterfaceTransition";
import { useSessionInterfaceSwitch } from "./useSessionInterfaceSwitch";


const mocks = vi.hoisted(() => ({
	start: vi.fn(),
	resetStartError: vi.fn(),
	context: vi.fn(),
	status: undefined as SessionInterfaceTransitionStatus | undefined,
	settling: false,
}));

vi.mock("./useSettings", () => ({ useSettings: () => ({ settings: { chatHarnesses: ["claude-code", "codex", "opencode-v2"] } }) }));
vi.mock("./useSessionInterfaceTransition", async (importOriginal) => ({
	...await importOriginal<typeof import("./useSessionInterfaceTransition")>(),
	useSessionInterfaceTransition: (sessionId: string, context: unknown) => {
		mocks.context(sessionId, context);
		return {
			status: mocks.status,
			transition: mocks.status?.transition,
			isLoading: false,
			statusError: undefined,
			start: mocks.start,
			starting: false,
			startingPolicy: undefined,
			settling: mocks.settling,
			startError: undefined,
			resetStartError: mocks.resetStartError,
			cancel: vi.fn(),
			cancelling: false,
			cancelError: undefined,
			acknowledgeNotice: vi.fn(),
			acknowledgingNotice: false,
			acknowledgeNoticeError: undefined,
			refreshStatus: vi.fn(),
		};
	},
}));

const localSession: WorkspaceSession = {
	id: "session-1",
	workspaceId: "project-1",
	workspaceName: "Project",
	title: "Agent",
	provider: "claude-code",
	kind: "worker",
	mode: "tui",
	status: "idle",
	updatedAt: "2026-10-01T00:00:00Z",
	prs: [],
};

type SwitchControl = ReactElement<{ children: ReactElement<{ onClick: () => void; transition?: unknown; onCancel?: () => void }> }> | null;

// The control is the switch button inside a hover wrapper.
function requestSwitch(control: SwitchControl) {
	if (!control) throw new Error("Switch action missing");
	act(() => control.props.children.props.onClick());
}

describe("useSessionInterfaceSwitch daemon handoff", () => {
	beforeEach(() => {
		localStorage.clear();
		mocks.start.mockReset();
		mocks.start.mockResolvedValue({});
		mocks.resetStartError.mockReset();
		mocks.context.mockReset();
		mocks.status = { supported: true, targetMode: "chat" };
		mocks.settling = false;
	});

	it("does not treat a handoff that finished before the view opened as a switch in progress", () => {
		mocks.settling = true;
		mocks.status = {
			supported: true,
			targetMode: "tui",
			transition: {
				id: "finished-earlier",
				sessionId: "session-1",
				sourceMode: "tui",
				targetMode: "chat",
				policy: "drain",
				historyPolicy: "strict",
				phase: "completed",
				createdAt: "2026-10-01T00:00:00Z",
				updatedAt: "2026-10-01T00:00:01Z",
			},
		};
		const { result } = renderHook(() => useSessionInterfaceSwitch("session-1", { ...localSession, mode: "chat" }));
		expect(result.current.optimisticTarget).toBeUndefined();
		expect(result.current.controllerTransitioning).toBe(false);
	});

	it.each(["claude-code", "codex", "opencode-v2"] as const)("shows the terminal again when the daemon refuses a %s switch to Chat", async (provider) => {
		mocks.status = { supported: true, targetMode: "chat" };
		mocks.start.mockRejectedValueOnce(new Error("handoff refused"));
		const { result } = renderHook(() => useSessionInterfaceSwitch("session-1", { ...localSession, provider, mode: "tui", status: "idle" }));
		requestSwitch(result.current.switchControl as SwitchControl);
		await waitFor(() => expect(mocks.start).toHaveBeenCalled());
		await waitFor(() => expect(result.current.optimisticTarget).toBeUndefined());
		expect(result.current.renderedMode).toBe("tui");
	});

	const accountMove = (mode: "chat" | "tui", phase: SessionInterfaceTransition["phase"]): SessionInterfaceTransitionStatus => ({
		supported: true,
		targetMode: mode === "chat" ? "tui" : "chat",
		transition: {
			id: "account-move",
			sessionId: "session-1",
			sourceMode: mode,
			targetMode: mode,
			policy: "drain",
			historyPolicy: "strict",
			phase,
			sourceAccountId: "device-claude",
			targetAccountId: "acct-b",
			createdAt: "2026-10-01T00:00:00Z",
			updatedAt: "2026-10-01T00:00:01Z",
		},
	});

	it.each([
		["draining", false],
		["source_stopping", false],
		["source_stopped", true],
		["target_starting", true],
	] as const)("queues chat sends during an account move in %s: %s", (phase, queues) => {
		mocks.status = accountMove("chat", phase);
		const { result } = renderHook(() => useSessionInterfaceSwitch("session-1", { ...localSession, mode: "chat" }));
		expect(result.current.accountMoveQueues).toBe(queues);
	});

	it.each(["chat", "tui"] as const)("keeps the %s surface and its content during an account move", (mode) => {
		mocks.status = accountMove(mode, "target_starting");
		const { result } = renderHook(() => useSessionInterfaceSwitch("session-1", { ...localSession, mode }));
		// Not an arrival: the conversation or terminal on screen stays.
		expect(result.current.optimisticTarget).toBeUndefined();
		expect(result.current.renderedMode).toBe(mode);
		expect(result.current.accountMoveTarget).toBe("acct-b");
		// The stop between the two agents is still not a crash.
		expect(result.current.controllerTransitioning).toBe(mode === "chat");
	});

	it("falls back to the source interface when a switch fails after it was shown", () => {
		mocks.status = {
			supported: true,
			targetMode: "chat",
			transition: {
				id: "failed-handoff",
				sessionId: "session-1",
				sourceMode: "tui",
				targetMode: "chat",
				policy: "drain",
				historyPolicy: "strict",
				phase: "failed",
				errorCode: "TARGET_RESUME_FAILED",
				createdAt: "2026-10-01T00:00:00Z",
				updatedAt: "2026-10-01T00:00:01Z",
			},
		};
		const { result } = renderHook(() => useSessionInterfaceSwitch("session-1", { ...localSession, mode: "tui" }));
		expect(result.current.optimisticTarget).toBeUndefined();
		expect(result.current.renderedMode).toBe("tui");
	});

});
