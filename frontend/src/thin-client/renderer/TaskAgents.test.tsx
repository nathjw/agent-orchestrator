import {
	act,
	renderHook,
	cleanup,
	fireEvent,
	render,
	screen,
	waitFor,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { WorkspaceSession } from "../../renderer/types/workspace";
import { useTaskAgents } from "./TaskAgents";
import { useUiStore } from "../../renderer/stores/ui-store";
import { sessionUiKey } from "../../renderer/lib/hosts";

const mocks = vi.hoisted(() => ({
	get: vi.fn(),
	post: vi.fn(),
	patch: vi.fn(),
	launch: vi.fn(),
	launchOptions: vi.fn(),
	work: vi.fn(),
	fileActions: vi.fn(),
	historyActions: vi.fn(),
	openSessionLink: vi.fn(),
	previewUrl: vi.fn(async (host: string, id: string, url: string) => `http://proxy/${host}/${id}/${url.split("/").pop()}`),
}));
vi.mock("../../renderer/lib/bridge", () => ({ aoBridge: { remotes: { previewUrl: mocks.previewUrl } } }));
vi.mock("../../renderer/lib/use-session-link-navigation", () => ({ useSessionLinkNavigation: () => mocks.openSessionLink }));
vi.mock("../../renderer/lib/host-clients", () => ({
	clientForSessionHost: () => ({
		GET: mocks.get,
		POST: mocks.post,
		PATCH: mocks.patch,
	}),
	baseUrlForHost: () => "http://127.0.0.1:3012",
}));
vi.mock("../../renderer/hooks/useWorkspaceQuery", () => ({
	toWorkspaceSession: (
		agent: Record<string, unknown>,
		project: { id: string; name: string },
	) => ({
		...agent,
		provider: agent.harness,
		workspaceId: project.id,
		workspaceName: project.name,
		status: "exited",
	}),
}));
vi.mock("../../renderer/hooks/useConversation", () => ({
	conversationQueryKey: (id: string, hostId?: string) => [
		"remote-conversation",
		hostId,
		id,
	],
	useConversation: () => ({
		snapshot: { sessionId: "extra-2", turns: [], messages: [], activities: [] },
		hasOlder: false,
	}),
}));
vi.mock("../../renderer/components/chat/SessionChatSurface", () => ({
	SessionChatSurface: (props: unknown) => { mocks.fileActions(props); return <div>Editable chat</div>; },
}));
vi.mock("../../renderer/components/chat/ChatWorkspace", () => ({
	ChatWorkspace: (props: {
		newWorkDisabled?: boolean;
		hideComposer?: boolean;
	}) => { mocks.historyActions(props); return (
		<div>
			{props.newWorkDisabled && props.hideComposer
				? "Read-only history without a composer"
				: "Writable history"}
		</div>
	); },
}));
vi.mock("../../renderer/components/TerminalPane", () => ({
	TerminalPane: () => <div>Live terminal</div>,
}));
vi.mock("../../renderer/stores/ui-store", async (original) => ({
	...(await original<typeof import("../../renderer/stores/ui-store")>()),
	useResolvedTheme: () => "dark",
}));
vi.mock("../../renderer/components/NewChatPage", () => ({
	NewChatPage: (props: {
		projectId: string;
		hostId?: string;
		taskAgent: { parentId: string; onCreated: (id: string) => void };
	}) => {
		mocks.launchOptions(props);
		return (
			<button onClick={() => props.taskAgent.onCreated("extra-new")}>
				Shared task/session start screen
			</button>
		);
	},
}));
vi.mock("../../renderer/hooks/useSessionInterfaceSwitch", () => ({
	useSessionInterfaceSwitch: (_id: string, session?: { mode?: string }) => ({
		target: session?.mode === "tui" ? "chat" : "tui",
		switchAction: session ? { disabled: false, run: mocks.launch } : undefined,
		onConversationWorkChange: mocks.work,
	}),
}));
vi.mock("../../renderer/components/SessionForkControls", () => ({
	useSessionForkOptions: () => ({ data: { allowed: true } }),
	useForkSessionFromMenu: () => mocks.launch,
}));
async function menuAction(action: string, agent = "Cross-check") {
	const trigger = screen.getByRole("button", { name: `Actions for ${agent}` });
	fireEvent.focus(trigger);
	fireEvent.keyDown(trigger, { key: "Enter" });
	fireEvent.click(
		await screen.findByRole("menuitem", { name: action }),
	);
}

const parent = {
	id: "task-1",
	workspaceId: "project",
	workspaceName: "Project",
	kind: "worker",
	status: "idle",
	provider: "opencode-v2",
} as WorkspaceSession;
let agents: Array<Record<string, unknown>>;
function View({
	session = parent,
	hostId = "asb",
	initialAgentId,
}: {
	session?: WorkspaceSession;
	hostId?: string;
	initialAgentId?: string;
}) {
	const task = useTaskAgents(session, hostId, initialAgentId);
	return (
		<div>
			<button onClick={task.clear}>Lead</button>
			{task.action}
			<div role="tablist">
				{task.tabs.map((tab) => (
					<div key={tab.key}>{tab.content}</div>
				))}
			</div>
			{task.surface}
		</div>
	);
}
function setup(session?: WorkspaceSession, hostId = "asb") {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	return render(
		<QueryClientProvider client={client}>
			<View session={session} hostId={hostId} />
		</QueryClientProvider>,
	);
}
beforeEach(() => {

	agents = [
		{
			id: "extra-2",
			displayName: "Cross-check",
			harness: "opencode-v2",
			taskParentId: "task-1",
			mode: "chat",
			activity: { state: "idle" },
			taskAgentLocked: false,
			taskAgentArchived: false,
			updatedAt: "now",
		},
	];
	mocks.get.mockReset();
	mocks.post.mockReset();
	mocks.patch.mockReset();
	mocks.launch.mockReset();
	mocks.launchOptions.mockReset();
	mocks.fileActions.mockClear();
	useUiStore.setState({ workspaceFileOpenRequest: null, isInspectorOpen: false, inspectorSessions: {} });
	mocks.get.mockImplementation(async (path: string) =>
		path.endsWith("terminal-history")
			? { data: { output: "durable terminal transcript" } }
			: {
					data: {
						agents: agents.map((agent) => ({
							...agent,
							activity: { ...(agent.activity as object) },
						})),
					},
				},
	);
	mocks.patch.mockImplementation(
		async (
			_path: string,
			request: { body: { action: string; name?: string } },
		) => {
			const action = request.body.action;
			if (action === "lock") agents[0].taskAgentLocked = true;
			if (action === "unlock") agents[0].taskAgentLocked = false;
			if (action === "archive") agents[0].taskAgentArchived = true;
			if (action === "restore") agents[0].taskAgentArchived = false;
			if (action === "rename") agents[0].displayName = request.body.name;
			agents[0].activity = { state: "exited" };
			return { data: { session: agents[0] } };
		},
	);
	mocks.post.mockResolvedValue({ data: {} });
	mocks.launch.mockResolvedValue("extra-new");
});
afterEach(() => {
	cleanup();
	vi.unstubAllEnvs();
});

it("opens task-agent files and review in the owning host's shared checkout", async () => {
	setup();
	fireEvent.click(await screen.findByRole("tab", { name: "Cross-check" }));
	const props = mocks.fileActions.mock.lastCall?.[0];
	expect(props.session.id).toBe("extra-2");
	props.onOpenFile("/data/agent-worktree/src/file.ts", 8);
	expect(useUiStore.getState().workspaceFileOpenRequest).toMatchObject({ sessionId: "task-1", hostId: "asb", path: "/data/agent-worktree/src/file.ts", line: 8 });
	props.onOpenFiles("/data/agent-worktree/src/file.ts");
	expect(useUiStore.getState().isInspectorOpen).toBe(true);
	expect(useUiStore.getState().inspectorSessions[sessionUiKey("task-1", "asb")]).toMatchObject({ view: "files" });
});

it("retains the standalone child's attribution while opening files in the parent UI", async () => {
	setup({ ...parent, workspaceId: "__standalone__" });
	fireEvent.click(await screen.findByRole("tab", { name: "Cross-check" }));
	const props = mocks.fileActions.mock.lastCall?.[0];
	props.onOpenFile("/outside/child-owned.ts", 8);
	expect(useUiStore.getState().workspaceFileOpenRequest).toMatchObject({
		sessionId: "task-1", hostId: "asb", sourceSessionId: "extra-2", path: "/outside/child-owned.ts", line: 8,
	});
});

it("honors a parent cost hold before the agent list refreshes", async () => {
	agents[0].activity = { state: "exited" };
	setup({ ...parent, taskCostLimitReached: true });
	fireEvent.click(await screen.findByRole("tab", { name: "Cross-check" }));
	expect(mocks.fileActions.mock.lastCall?.[0].session.taskCostLimitReached).toBe(true);
	const trigger = screen.getByRole("button", { name: "Actions for Cross-check" });
	fireEvent.focus(trigger);
	fireEvent.keyDown(trigger, { key: "Enter" });
	await screen.findByRole("menuitem", { name: "Lock" });
	expect(screen.queryByRole("menuitem", { name: "Resume agent" })).not.toBeInTheDocument();
});

it("locks to readable history, then unlocks without starting the agent", async () => {
	setup();
	fireEvent.click(await screen.findByRole("tab", { name: "Cross-check" }));
	expect(screen.getByText("Editable chat")).toBeInTheDocument();
	await menuAction("Lock");
	expect(
		await screen.findByText("Read-only history without a composer"),
	).toBeInTheDocument();
	await menuAction("Unlock");
	await screen.findByText("Editable chat");
	expect(mocks.post).not.toHaveBeenCalled();
	await menuAction("Resume agent");
	await waitFor(() =>
		expect(mocks.post).toHaveBeenCalledWith(
			"/api/v1/sessions/{sessionId}/resume-agent",
			{ params: { path: { sessionId: "extra-2" } } },
		),
	);
});

it("hides archived tabs and restores them without restarting", async () => {
	setup();
	fireEvent.click(await screen.findByRole("tab", { name: "Cross-check" }));
	await menuAction("Archive");
	const archive = await screen.findByRole("button", { name: "Archived (1)" });
	expect(
		screen.queryByRole("tab", { name: /Cross-check/ }),
	).not.toBeInTheDocument();
	fireEvent.click(archive);
	fireEvent.click(await screen.findByRole("tab", { name: /Cross-check/ }));
	expect(
		screen.getByText("Read-only history without a composer"),
	).toBeInTheDocument();
	await menuAction("Restore");
	await screen.findByText("Editable chat");
	expect(mocks.post).not.toHaveBeenCalled();
});

it("keeps retained terminal output readable in a locked tab", async () => {
	agents[0] = {
		...agents[0],
		mode: "tui",
		taskAgentLocked: true,
		activity: { state: "exited" },
	};
	setup();
	fireEvent.click(await screen.findByRole("tab", { name: /Cross-check/ }));
	expect(
		await screen.findByText("durable terminal transcript"),
	).toBeInTheDocument();
	expect(screen.queryByText("Live terminal")).not.toBeInTheDocument();
	expect(mocks.post).not.toHaveBeenCalled();
});

it("uses the normal task/session start page with a fixed task target", async () => {
	setup();
	fireEvent.click(
		await screen.findByRole("button", { name: "Add task agent" }),
	);
	expect(
		screen.getByRole("button", { name: "Shared task/session start screen" }),
	).toBeInTheDocument();
	expect(mocks.launchOptions).toHaveBeenLastCalledWith(
		expect.objectContaining({
			projectId: "project",
			hostId: "asb",
			taskAgent: expect.objectContaining({ parentId: "task-1" }),
		}),
	);
});

it("opens multiple standalone agent tabs and creates more in the same session", async () => {
	agents.push({ ...agents[0], id: "extra-3", displayName: "Research", mode: "tui", terminalHandleId: "research-terminal" });
	setup({ ...parent, workspaceId: "__standalone__", workspaceName: "Sessions" });
	fireEvent.click(await screen.findByRole("tab", { name: "Cross-check" }));
	expect(screen.getByText("Editable chat")).toBeInTheDocument();
	fireEvent.click(screen.getByRole("tab", { name: "Research" }));
	expect(screen.getByText("Live terminal")).toBeInTheDocument();
	fireEvent.click(screen.getByRole("button", { name: "Add task agent" }));
	expect(mocks.launchOptions).toHaveBeenLastCalledWith(expect.objectContaining({
		projectId: "__standalone__",
		hostId: "asb",
		taskAgent: expect.objectContaining({ parentId: "task-1" }),
	}));
});

it("offers the existing interface switch from the agent tab menu", async () => {
	setup();
	fireEvent.click(await screen.findByRole("tab", { name: "Cross-check" }));
	await menuAction("Switch to Terminal UI");
	expect(mocks.launch).toHaveBeenCalledOnce();
});

it("forks into another tab under the same task", async () => {
	mocks.post.mockImplementation(async () => ({
		data: { sessionId: "extra-fork" },
	}));
	setup();
	fireEvent.click(await screen.findByRole("tab", { name: "Cross-check" }));
	await menuAction("Fork agent");
	await waitFor(() =>
		expect(mocks.post).toHaveBeenCalledWith(
			"/api/v1/sessions/{sessionId}/fork",
			{
				params: { path: { sessionId: "extra-2" } },
				body: { clientRequestId: expect.any(String) },
			},
		),
	);
});

it("skips the task agent roster for the orchestrator", async () => {
	setup({ ...parent, kind: "orchestrator" });
	await Promise.resolve();
	expect(mocks.get).not.toHaveBeenCalled();
});

it("never queries a local daemon in the thin client", async () => {
	setup(parent, "local");
	await Promise.resolve();
	expect(mocks.get).not.toHaveBeenCalled();
	expect(
		screen.queryByRole("button", { name: "Add task agent" }),
	).not.toBeInTheDocument();
});

it.each([false, true])("opens artifacts beside the task agent transcript (locked: %s)", async (locked) => {
	agents[0].taskAgentLocked = locked;
	setup();
	fireEvent.click(await screen.findByRole("tab", { name: locked ? "Cross-check (locked)" : "Cross-check" }));
	await screen.findByText(locked ? "Read-only history without a composer" : "Editable chat");
	const props = (locked ? mocks.historyActions : mocks.fileActions).mock.lastCall![0];
	props.onOpenArtifact({ path: "report.md" });
	expect(useUiStore.getState().workspaceFileOpenRequest).toMatchObject({ sessionId: "extra-2", hostId: "asb", source: "artifact", path: "report.md" });
	if (locked) {
		props.onSessionLinkOpen("ao://sessions/project/extra-2/artifacts/report.md");
		expect(mocks.openSessionLink).toHaveBeenCalledWith("ao://sessions/project/extra-2/artifacts/report.md");
	}
});

it("proxies artifact URLs through the selected agent's remote host", async () => {
	agents[0].artifactFiles = [{ path: "report.md", name: "report.md", kind: "markdown", size: 20, updatedAt: "now", rawUrl: "http://daemon/report.md", inlineUrl: "http://daemon/inline" }];
	setup();
	fireEvent.click(await screen.findByRole("tab", { name: "Cross-check" }));
	expect(mocks.previewUrl).toHaveBeenCalledWith("asb", "extra-2", "http://daemon/report.md");
	expect(mocks.fileActions.mock.lastCall![0].session.artifactFiles[0]).toMatchObject({ rawUrl: "http://proxy/asb/extra-2/report.md", inlineUrl: undefined });
});


it("remembers an agent across remounts without sharing selection between tasks or hosts", async () => {
	let view = setup();
	fireEvent.click(await screen.findByRole("tab", { name: "Cross-check" }));
	expect(screen.getByRole("tab", { name: "Cross-check" })).toHaveAttribute("aria-selected", "true");
	view.unmount();
	view = setup({ ...parent, id: "task-2" });
	expect(await screen.findByRole("tab", { name: "Cross-check" })).toHaveAttribute("aria-selected", "false");
	view.unmount();
	view = setup(parent, "other-host");
	expect(await screen.findByRole("tab", { name: "Cross-check" })).toHaveAttribute("aria-selected", "false");
	view.unmount();
	view = setup();
	expect(await screen.findByRole("tab", { name: "Cross-check" })).toHaveAttribute("aria-selected", "true");
	fireEvent.click(screen.getByRole("button", { name: "Lead" }));
	view.unmount();
	setup();
	expect(await screen.findByRole("tab", { name: "Cross-check" })).toHaveAttribute("aria-selected", "false");
});

it("lets explicit agent links override memory and retains archived history", async () => {
	const view = setup();
	fireEvent.click(await screen.findByRole("tab", { name: "Cross-check" }));
	view.unmount();
	agents.push({ ...agents[0], id: "extra-3", displayName: "Archived check", taskAgentArchived: true });
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	const linked = render(<QueryClientProvider client={client}><View initialAgentId="extra-3" /></QueryClientProvider>);
	expect(await screen.findByRole("tab", { name: "Archived check (archived)" })).toHaveAttribute("aria-selected", "true");
	linked.unmount();
	setup();
	expect(await screen.findByRole("tab", { name: "Archived check (archived)" })).toHaveAttribute("aria-selected", "true");
});

it("falls back to the lead when the remembered agent no longer exists", async () => {
	const view = setup();
	fireEvent.click(await screen.findByRole("tab", { name: "Cross-check" }));
	view.unmount();
	agents = [{ ...agents[0], id: "replacement", displayName: "Replacement" }];
	setup();
	await screen.findByRole("tab", { name: "Replacement" });
	await waitFor(() => expect(screen.queryByTestId("task-agent-surface")).not.toBeInTheDocument());
});

it("keeps the lead view stable during an unchanged roster poll and updates it for a new agent", async () => {
	const client = new QueryClient();
	const session = { ...parent, id: "poll-task" };
	const renderLead = vi.fn();
	agents = [];
	vi.useFakeTimers();
	try {
		const { result, unmount } = renderHook(() => {
			renderLead();
			return useTaskAgents(session, "asb");
		}, { wrapper: ({ children }) => <QueryClientProvider client={client}>{children}</QueryClientProvider> });
		await act(async () => { await vi.advanceTimersByTimeAsync(10); });
		expect(result.current.artifactsUnsettled).toBe(false);
		renderLead.mockClear();
		await act(async () => { await vi.advanceTimersByTimeAsync(2010); });
		expect(mocks.get).toHaveBeenCalledTimes(2);
		expect(renderLead).not.toHaveBeenCalled();
		agents.push({ id: "new-agent", taskParentId: session.id, displayName: "Second", harness: "codex" });
		await act(async () => { await vi.advanceTimersByTimeAsync(2010); });
		expect(result.current.hasAgent("new-agent")).toBe(true);
		unmount();
	} finally {
		vi.useRealTimers();
	}
});
