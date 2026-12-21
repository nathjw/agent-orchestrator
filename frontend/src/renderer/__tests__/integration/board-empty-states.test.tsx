import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render as rtlRender, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { type ReactNode } from "react";
import { TooltipProvider } from "../../components/ui/tooltip";

function render(ui: ReactNode) {
	const result = rtlRender(<TooltipProvider>{ui}</TooltipProvider>);
	return {
		...result,
		rerender: (nextUi: ReactNode) => result.rerender(<TooltipProvider>{nextUi}</TooltipProvider>),
	};
}

// Exercises board loading, project empty states and shared task/orchestrator actions.
const { getMock, navigateMock, clipboardWriteMock, spawnOrchestratorMock, paramsMock } = vi.hoisted(() => ({
	getMock: vi.fn(),
	navigateMock: vi.fn(),
	clipboardWriteMock: vi.fn(),
	spawnOrchestratorMock: vi.fn(),
	paramsMock: { projectId: undefined as string | undefined, sessionId: undefined as string | undefined },
}));

vi.mock("../../lib/platform", async (importOriginal) => ({
	...await importOriginal<typeof import("../../lib/platform")>(),
}));

vi.mock("../../lib/spawn-orchestrator", () => ({
	isChatPreflightCode: (code?: string) => code === "CHAT_DRIVER_UNAVAILABLE",
	isChatPreflightError: (error: unknown) =>
		error instanceof Error && (error as Error & { code?: string }).code === "CHAT_DRIVER_UNAVAILABLE",
	spawnOrchestrator: spawnOrchestratorMock,
}));

const fixtureHosts = vi.hoisted(() => ["test-host"]);
vi.mock("../../lib/host-clients", () => ({
	connectionRevisionForHost: () => 1,
	connectedHosts: () => fixtureHosts,
	subscribeConnectedHosts: () => () => {},
	labelForHost: () => "Test host",
	clientForHost: () => ({ GET: getMock }),
	clientForSessionHost: () => ({ GET: getMock }),
}));

vi.mock("../../lib/api-client", () => ({
	apiClient: { GET: getMock },
	apiErrorCode: () => undefined,
	apiErrorMessage: (e: unknown) => (e instanceof Error ? e.message : "error"),
	hasTrustedApiBaseUrl: () => true,
	getApiBaseUrl: () => "http://127.0.0.1:3001",
	subscribeApiBaseUrl: () => () => undefined,
}));

vi.mock("../../lib/bridge", () => ({
	aoBridge: {
		app: {
			openExternal: vi.fn(),
			// The starting orchestrator's chat mounts ChatWorkspace in place of the board.
			onCloseShellTerminalShortcut: () => () => undefined,
			setCloseShellTerminalShortcutEnabled: vi.fn(),
			onPreviousTabShortcut: () => () => undefined,
			onNextTabShortcut: () => () => undefined,
			// The board and session actions subscribe to the open-orchestrator shortcut.
			onShortcut: () => () => undefined,
		},
		clipboard: { writeText: clipboardWriteMock },
	},
}));

vi.mock("@tanstack/react-router", async (importOriginal) => {
	const actual = await importOriginal<typeof import("@tanstack/react-router")>();
	return {
		...actual,
		useNavigate: () => navigateMock,
		useParams: () => paramsMock,
		useLocation: () => ({ pathname: paramsMock.projectId ? `/projects/${paramsMock.projectId}` : "/" }),
	};
});

import { SessionsBoard } from "../../components/SessionsBoard";
import { remoteWorkspaceQueryKey } from "../../hooks/useWorkspaceQuery";
import type { WorkspaceSummary } from "../../types/workspace";
import { ShellProvider, type ShellContextValue } from "../../lib/shell-context";
import { useUiStore } from "../../stores/ui-store";

type Project = { id: string; name: string; path: string; orchestratorAgent?: string };
type Session = Record<string, unknown>;

function respondWith(
	projects: Project[],
	sessions: Session[],
) {
	getMock.mockImplementation(async (url: string) => {
		if (url === "/api/v1/projects") return { data: { projects }, error: undefined };
		if (url === "/api/v1/sessions") return { data: { sessions }, error: undefined };
		if (url === "/api/v1/system/requirements") {
			return {
				data: {
					ready: true,
					requirements: [
						{ id: "git", label: "git", satisfied: true, required: true, detail: "/usr/bin/git" },
						{ id: "tmux", label: "tmux", satisfied: true, required: true, detail: "/usr/bin/tmux" },
						{ id: "harness", label: "agent harness", satisfied: true, required: true, detail: "Claude Code" },
						{ id: "gh", label: "gh", satisfied: true, required: false, detail: "/usr/bin/gh" },
					],
				},
				error: undefined,
			};
		}
		return { data: undefined, error: undefined };
	});
}

const project: Project = {
	id: "proj-1",
	name: "my-app",
	path: "/repo/my-app",
	orchestratorAgent: "claude-code",
};

const workerSession: Session = {
	id: "sess-1",
	projectId: "proj-1",
	displayName: "fix the bug",
	harness: "claude-code",
	kind: "worker",
	status: "working",
	isTerminated: false,
	updatedAt: "2026-07-04T10:00:00Z",
	prs: [],
};

const orchestratorSession: Session = {
	id: "proj-1-orchestrator",
	projectId: "proj-1",
	displayName: "orchestrator",
	harness: "claude-code",
	kind: "orchestrator",
	status: "working",
	isTerminated: false,
	updatedAt: "2026-07-04T10:00:00Z",
	prs: [],
};

// Kept from the latest renderBoard call so tests can rerender with the same
// providers (e.g. simulating a projectId route-param change on a mounted board).
let lastQueryClient: QueryClient | null = null;
let lastShell: ShellContextValue | null = null;

function renderBoard(ui: ReactNode) {
	lastQueryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	lastShell = {
		daemonStatus: { state: "ready" } as ShellContextValue["daemonStatus"],
		workspaceStartupState: "ready",
		openRemoteProjectSettings: vi.fn(),
	};
	return render(
		<QueryClientProvider client={lastQueryClient}>
			<ShellProvider value={lastShell}>{ui}</ShellProvider>
		</QueryClientProvider>,
	);
}

// The kanban columns render as <section> elements; the empty states render none.
const columnCount = () => document.querySelectorAll("section").length;

beforeEach(() => {
	vi.clearAllMocks();
	paramsMock.projectId = undefined;
	paramsMock.sessionId = undefined;
	clipboardWriteMock.mockResolvedValue(undefined);
	useUiStore.setState({
		orchestratorReplacementErrors: {},
		orchestratorStartupErrors: {},
		provisioningProjectIds: new Set(),
		restartingProjectIds: new Set(),
		settingsModal: null,
	});
});

describe("global board first launch", () => {

	it("does not show local daemon startup on a remote board", async () => {
		respondWith([], []);
		lastQueryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
		lastShell = {
			daemonStatus: { state: "starting" } as ShellContextValue["daemonStatus"],
			workspaceStartupState: "loading",
			openRemoteProjectSettings: vi.fn(),
		};
		render(
			<QueryClientProvider client={lastQueryClient}>
				<ShellProvider value={lastShell}>
					<SessionsBoard hostId="test-host" projectId="proj-1" />
				</ShellProvider>
			</QueryClientProvider>,
		);

		expect(await screen.findByTestId("board")).toBeInTheDocument();
		expect(screen.queryByTestId("daemon-startup-loader")).not.toBeInTheDocument();
	});

	it("keeps the columns once a project exists", async () => {
		respondWith([project], [workerSession]);
		renderBoard(<SessionsBoard hostId="test-host" projectId="proj-1" />);

		expect(await screen.findByText("fix the bug")).toBeInTheDocument();
		expect(screen.queryByText("New project")).not.toBeInTheDocument();
		expect(columnCount()).toBe(4);
	});

	it("keeps populated columns visible after the daemon reports a startup failure", async () => {
		respondWith([project], [workerSession]);
		lastQueryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
		lastShell = {
			daemonStatus: { state: "stopped", code: "exited" } as ShellContextValue["daemonStatus"],
			workspaceStartupState: "loading",
			openRemoteProjectSettings: vi.fn(),
		};
		render(
			<QueryClientProvider client={lastQueryClient}>
				<ShellProvider value={lastShell}>
					<SessionsBoard hostId="test-host" projectId="proj-1" />
				</ShellProvider>
			</QueryClientProvider>,
		);

		expect(await screen.findByText("fix the bug")).toBeInTheDocument();
		expect(screen.queryByTestId("daemon-startup-loader")).not.toBeInTheDocument();
		expect(columnCount()).toBe(4);
	});
});

describe("project board with no sessions", () => {
	it("shows the task invitation instead of empty columns", async () => {
		respondWith([project], []);
		renderBoard(<SessionsBoard hostId="test-host" projectId="proj-1" />);

		expect(await screen.findByText("No worker sessions yet")).toBeInTheDocument();
		// Both launchers remain reachable from the empty-state invitation.
		expect(screen.getAllByRole("button", { name: "Spawn orchestrator agent" }).length).toBeGreaterThan(0);
		expect(screen.getAllByRole("button", { name: "New task" }).length).toBeGreaterThan(0);
		expect(screen.queryByText("New project")).not.toBeInTheDocument();
		expect(columnCount()).toBe(0);
	});

	it("surfaces the daemon error when spawning the orchestrator fails", async () => {
		respondWith([project], []);
		spawnOrchestratorMock.mockRejectedValue(new Error("branch is already checked out in another worktree"));
		renderBoard(<SessionsBoard hostId="test-host" projectId="proj-1" />);

		await screen.findByText("No worker sessions yet");
		const [spawnButton] = screen.getAllByRole("button", { name: "Spawn orchestrator agent" });
		await userEvent.click(spawnButton);

		expect(await screen.findByText(/branch is already checked out/)).toBeInTheDocument();
	});

	it("offers an explicit Terminal UI fallback when Chat preflight fails", async () => {
		respondWith([project], []);
		const preflightError = Object.assign(new Error("Claude Code is unavailable"), {
			code: "CHAT_DRIVER_UNAVAILABLE",
		});
		spawnOrchestratorMock.mockRejectedValueOnce(preflightError).mockResolvedValueOnce("proj-1-orchestrator");
		renderBoard(<SessionsBoard hostId="test-host" projectId="proj-1" />);

		await screen.findByText("No worker sessions yet");
		const [spawnButton] = screen.getAllByRole("button", { name: "Spawn orchestrator agent" });
		await userEvent.click(spawnButton);
		await userEvent.click(await screen.findByRole("button", { name: "Create as Terminal UI" }));

		expect(spawnOrchestratorMock).toHaveBeenNthCalledWith(1, "proj-1", false, undefined, undefined, "test-host");
		expect(spawnOrchestratorMock).toHaveBeenNthCalledWith(2, "proj-1", false, "tui", undefined, "test-host");
	});

	it("opens project settings instead of spawning when no orchestrator agent is configured", async () => {
		const unconfiguredProject = { ...project, orchestratorAgent: undefined };
		respondWith([unconfiguredProject], []);
		renderBoard(<SessionsBoard hostId="test-host" projectId="proj-1" />);

		await screen.findByText("No worker sessions yet");
		const [spawnButton] = screen.getAllByRole("button", { name: "Spawn orchestrator agent" });
		await userEvent.click(spawnButton);

		expect(useUiStore.getState().settingsModal).toEqual({ scope: "project", projectId: "proj-1", hostId: "test-host" });
		expect(navigateMock).not.toHaveBeenCalled();
		expect(spawnOrchestratorMock).not.toHaveBeenCalled();
	});

	it("shows the project creation startup error after navigating to the project board", async () => {
		respondWith([project], []);
		useUiStore
			.getState()
			.setOrchestratorStartupError(
				"proj-1",
				"Project added, but orchestrator did not start: branch is already checked out in another worktree",
				"test-host",
			);
		renderBoard(<SessionsBoard hostId="test-host" projectId="proj-1" />);

		// The header copy yields to the center invitation once the empty board resolves.
		await screen.findByTestId("project-board-empty");
		expect(await screen.findByText(/Project added, but orchestrator did not start/)).toBeInTheDocument();
		expect(screen.getByText(/branch is already checked out/)).toBeInTheDocument();
	});

	it("shows the starting orchestrator chat in place of the board while it starts in the background", async () => {
		respondWith([project], []);
		useUiStore.getState().setProjectProvisioning("proj-1", true, "test-host");
		renderBoard(<SessionsBoard hostId="test-host" projectId="proj-1" />);

		expect(await screen.findByLabelText("Message the agent")).toBeInTheDocument();
		expect(screen.getByLabelText("Message the agent").closest("form")).toHaveAttribute("data-starting", "true");
		expect(screen.queryByTestId("board")).not.toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Spawn orchestrator agent" })).not.toBeInTheDocument();
		act(() => useUiStore.getState().setProjectProvisioning("proj-1", false, "test-host"));
		expect(await screen.findByTestId("project-board-empty")).toBeInTheDocument();
		expect(screen.queryByLabelText("Message the agent")).not.toBeInTheDocument();
	});

	it("clears the project creation startup error when retrying orchestrator spawn", async () => {
		respondWith([project], []);
		useUiStore
			.getState()
			.setOrchestratorStartupError(
				"proj-1",
				"Project added, but orchestrator did not start: branch is already checked out in another worktree",
				"test-host",
			);
		spawnOrchestratorMock.mockResolvedValue("proj-1-orchestrator");
		renderBoard(<SessionsBoard hostId="test-host" projectId="proj-1" />);

		await screen.findByText(/Project added, but orchestrator did not start/);
		const [spawnButton] = screen.getAllByRole("button", { name: "Spawn orchestrator agent" });
		await userEvent.click(spawnButton);

		await waitFor(() =>
			expect(screen.queryByText(/Project added, but orchestrator did not start/)).not.toBeInTheDocument(),
		);
		expect(useUiStore.getState().orchestratorStartupErrors["remote:test-host:proj-1"]).toBeUndefined();
	});

	it("clears a project creation startup error when switching projects", async () => {
		const otherProject: Project = { id: "proj-2", name: "other-app", path: "/repo/other-app" };
		respondWith([project, otherProject], []);
		useUiStore
			.getState()
			.setOrchestratorStartupError(
				"proj-1",
				"Project added, but orchestrator did not start: branch is already checked out in another worktree",
				"test-host",
			);
		const { rerender } = renderBoard(<SessionsBoard hostId="test-host" projectId="proj-1" />);

		await screen.findByText(/Project added, but orchestrator did not start/);
		rerender(
			<QueryClientProvider client={lastQueryClient!}>
				<ShellProvider value={lastShell!}>
					<SessionsBoard hostId="test-host" projectId="proj-2" />
				</ShellProvider>
			</QueryClientProvider>,
		);

		await screen.findByText("No worker sessions yet");
		await waitFor(() => expect(useUiStore.getState().orchestratorStartupErrors["remote:test-host:proj-1"]).toBeUndefined());
		expect(screen.queryByText(/Project added, but orchestrator did not start/)).not.toBeInTheDocument();
	});

	it("clears a project creation startup error once an orchestrator exists", async () => {
		respondWith([project], [orchestratorSession]);
		useUiStore
			.getState()
			.setOrchestratorStartupError(
				"proj-1",
				"Project added, but orchestrator did not start: branch is already checked out in another worktree",
				"test-host",
			);
		renderBoard(<SessionsBoard hostId="test-host" projectId="proj-1" />);

		await screen.findByText("No worker sessions yet");
		await waitFor(() => expect(useUiStore.getState().orchestratorStartupErrors["remote:test-host:proj-1"]).toBeUndefined());
		expect(screen.queryByText(/Project added, but orchestrator did not start/)).not.toBeInTheDocument();
	});

	it("clears a stale spawn error when switching projects", async () => {
		const otherProject: Project = { id: "proj-2", name: "other-app", path: "/repo/other-app" };
		respondWith([project, otherProject], []);
		spawnOrchestratorMock.mockRejectedValue(new Error("branch is already checked out in another worktree"));
		const { rerender } = renderBoard(<SessionsBoard hostId="test-host" projectId="proj-1" />);

		await screen.findByText("No worker sessions yet");
		const [spawnButton] = screen.getAllByRole("button", { name: "Spawn orchestrator agent" });
		await userEvent.click(spawnButton);
		await screen.findByText(/branch is already checked out/);

		rerender(
			<QueryClientProvider client={lastQueryClient!}>
				<ShellProvider value={lastShell!}>
					<SessionsBoard hostId="test-host" projectId="proj-2" />
				</ShellProvider>
			</QueryClientProvider>,
		);
		await screen.findByText("No worker sessions yet");
		expect(screen.queryByText(/branch is already checked out/)).not.toBeInTheDocument();
	});

	it("keeps the columns once the project has a session", async () => {
		respondWith([project], [workerSession]);
		renderBoard(<SessionsBoard hostId="test-host" projectId="proj-1" />);

		expect(await screen.findByText("fix the bug")).toBeInTheDocument();
		expect(screen.queryByText("No worker sessions yet")).not.toBeInTheDocument();
		expect(columnCount()).toBe(4);
	});
});

// Mount the actual header and board together. Separate component tests cannot
// catch divergent emptiness decisions or independent in-flight launch state.
describe("shared project board actions", () => {
	function board(projectId = "proj-1") {
		paramsMock.projectId = projectId;
		return <SessionsBoard hostId="test-host" projectId={projectId} />;
	}

	function updateWorkers(sessions: WorkspaceSummary["sessions"]) {
		act(() => lastQueryClient!.setQueryData<WorkspaceSummary[]>(remoteWorkspaceQueryKey("test-host"), (workspaces) => workspaces?.map((workspace) => ({ ...workspace, sessions }))));
	}

	it("keeps header action styling consistent as the center invitation appears and disappears", async () => {
		respondWith([project], []);
		renderBoard(board());
		const empty = await screen.findByTestId("project-board-empty");
		const headerTask = screen.getAllByRole("button", { name: "New task" }).find((button) => !empty.contains(button))!;
		const headerOrchestrator = screen.getAllByRole("button", { name: "Spawn orchestrator agent" }).find((button) => !empty.contains(button))!;
		expect(headerTask).toHaveClass("[--button-color:var(--primary)]");
		expect(headerOrchestrator).toHaveClass("before:bg-interactive-hover");
		expect(headerTask).toHaveAttribute("data-priority", "primary");
		expect(headerTask.querySelector("[data-compact-label]")).not.toBeNull();
		expect(within(empty).getByRole("button", { name: "Spawn orchestrator agent" })).toHaveClass("[--button-color:var(--primary)]");
		expect(within(empty).getByRole("button", { name: "New task" })).toHaveClass("[--button-color:var(--secondary)]");

		for (const button of screen.getAllByRole("button", { name: "New task" })) {
			useUiStore.setState({ newTaskRequest: null });
			await userEvent.click(button);
			expect(useUiStore.getState().newTaskRequest?.projectId).toBe("proj-1");
		}

		const worker: WorkspaceSummary["sessions"][number] = {
			id: "worker-1", workspaceId: "proj-1", workspaceName: "my-app", title: "First task",
			provider: "claude-code", kind: "worker", status: "working", updatedAt: "2026-07-04T10:00:00Z", prs: [],
		};
		for (const session of [worker, { ...worker, status: "terminated" as const, isTerminated: true }]) {
			updateWorkers([session]);
			await waitFor(() => expect(screen.queryByTestId("project-board-empty")).not.toBeInTheDocument());
			expect(screen.getByRole("button", { name: "New task" })).toHaveClass("[--button-color:var(--primary)]");
			expect(screen.getByRole("button", { name: "Spawn orchestrator agent" })).toHaveClass("before:bg-interactive-hover");
		}
		updateWorkers([]);
		await screen.findByTestId("project-board-empty");
		expect(headerTask).toHaveClass("[--button-color:var(--primary)]");
	});

	it("shows the starting chat while a request is pending, then restores the board with Terminal UI recovery", async () => {
		respondWith([project], []);
		let rejectSpawn!: (error: Error) => void;
		spawnOrchestratorMock.mockImplementationOnce(() => new Promise<string>((_resolve, reject) => { rejectSpawn = reject; }));
		spawnOrchestratorMock.mockResolvedValueOnce("orch-retry");
		renderBoard(board());
		await screen.findByTestId("project-board-empty");
		const buttons = screen.getAllByRole("button", { name: "Spawn orchestrator agent" });
		expect(buttons).toHaveLength(2);
		act(() => { buttons[0].click(); buttons[1].click(); });
		await waitFor(() => expect(spawnOrchestratorMock).toHaveBeenCalledTimes(1));
		expect(await screen.findByLabelText("Message the agent")).toBeInTheDocument();
		// The header actions live inside the board, so they leave with it.
		expect(screen.queryByRole("button", { name: "Spawn orchestrator agent" })).not.toBeInTheDocument();
		act(() => rejectSpawn(Object.assign(new Error("Chat driver unavailable"), { code: "CHAT_DRIVER_UNAVAILABLE" })));
		expect(await screen.findByText("Chat driver unavailable")).toBeInTheDocument();
		for (const button of screen.getAllByRole("button", { name: "Spawn orchestrator agent" })) expect(button).toBeEnabled();
		await userEvent.click(await screen.findByRole("button", { name: "Create as Terminal UI" }));
		await waitFor(() => expect(spawnOrchestratorMock).toHaveBeenCalledTimes(2));
		expect(spawnOrchestratorMock).toHaveBeenLastCalledWith("proj-1", false, "tui", undefined, "test-host");
		await waitFor(() => expect(navigateMock).toHaveBeenCalledWith({
			to: "/host/$hostId/project/$projectId/session/$sessionId", params: { hostId: "test-host", projectId: "proj-1", sessionId: "orch-retry" },
		}));
	});

	it.each(["success", "failure"])("keeps a late %s scoped to its original project", async (outcome) => {
		respondWith([project, { ...project, id: "proj-2", name: "other-app" }], []);
		let resolveSpawn!: (id: string) => void;
		let rejectSpawn!: (error: Error) => void;
		spawnOrchestratorMock.mockImplementationOnce(() => new Promise<string>((resolve, reject) => {
			resolveSpawn = resolve; rejectSpawn = reject;
		}));
		const view = renderBoard(board());
		await screen.findByTestId("project-board-empty");
		await userEvent.click(screen.getAllByRole("button", { name: "Spawn orchestrator agent" })[0]);
		await waitFor(() => expect(spawnOrchestratorMock).toHaveBeenCalledTimes(1));
		expect(await screen.findByLabelText("Message the agent")).toBeInTheDocument();
		view.rerender(<QueryClientProvider client={lastQueryClient!}><ShellProvider value={lastShell!}>{board("proj-2")}</ShellProvider></QueryClientProvider>);
		await waitFor(() => {
			for (const button of screen.getAllByRole("button", { name: "Spawn orchestrator agent" })) expect(button).toBeEnabled();
		});
		act(() => outcome === "success" ? resolveSpawn("old-project-orchestrator") : rejectSpawn(new Error("Old project failed")));
		await waitFor(() => expect(lastQueryClient!.isMutating()).toBe(0));
		expect(navigateMock).not.toHaveBeenCalled();
		expect(screen.queryByText("Old project failed")).not.toBeInTheDocument();
	});

	it.each(["loading", "error", "missing"])("does not demote header actions for a %s project", async (state) => {
		if (state === "loading") getMock.mockImplementation(() => new Promise(() => undefined));
		else if (state === "error") getMock.mockResolvedValue({ error: new Error("Offline") });
		else respondWith([], []);
		renderBoard(board());
		if (state === "missing") await waitFor(() => expect(lastQueryClient!.getQueryState(remoteWorkspaceQueryKey("test-host"))?.status).toBe("success"));
		expect(screen.queryByTestId("project-board-empty")).not.toBeInTheDocument();
		expect(screen.getByRole("button", { name: "New task" })).toHaveClass("[--button-color:var(--primary)]");
		expect(screen.getByRole("button", { name: "Spawn orchestrator agent" })).toHaveClass("before:bg-interactive-hover");
	});
});
