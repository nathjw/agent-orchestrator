import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useUiStore } from "../stores/ui-store";
import { useBoardViewStore } from "../stores/board-view-store";
import { ArchiveModalHost } from "./ArchiveModalHost";
import { SessionsBoard } from "./SessionsBoard";
import { TooltipProvider } from "./ui/tooltip";

const mocks = vi.hoisted(() => ({
	navigate: vi.fn(),
	localGet: vi.fn(),
	localPost: vi.fn(),
	remoteGet: vi.fn(),
	remotePost: vi.fn(),
	requestNewTask: vi.fn(),
	openRemoteProjectSettings: vi.fn(),
	retryRemoteHosts: vi.fn(),
	remoteHosts: [] as Array<{ hostId: string; label: string; url: string; status: string; failureReason?: string }>,
	connected: ["box-a", "box-b"],
	workspaces: {} as Record<string, {
		hostId: string; id: string; name: string; path: string; orchestratorAgent: string;
		sessions: Array<Record<string, unknown>>;
	}>,
}));

vi.mock("@tanstack/react-router", async (importOriginal) => ({
	...await importOriginal<typeof import("@tanstack/react-router")>(),
	useNavigate: () => mocks.navigate,
}));
vi.mock("../hooks/useWorkspaceQuery", () => ({
	workspaceQueryKey: ["workspaces"],
	remoteWorkspaceQueryKey: (hostId: string) => ["remote-workspaces", hostId],
	remoteSessionsQueryKey: (hostId: string) => ["remote-workspaces", hostId, "sessions"],
	workspaceQueryKeyForHost: (hostId?: string) => hostId ? ["remote-workspaces", hostId] : ["workspaces"],
	useWorkspaceQuery: () => ({
		data: [{ id: "shared", name: "Local", sessions: [worker("local", "Local worker")] }],
		isError: false, isSuccess: false,
	}),
	useRemoteProjectQuery: (hostId: string) => ({
		data: mocks.workspaces[hostId], isError: false, isSuccess: Boolean(mocks.workspaces[hostId]),
		dataUpdatedAt: mocks.workspaces[hostId] ? Date.now() - 12 * 60_000 : 0,
	}),
	useRemoteHostWorkspacesQuery: (hostId: string) => ({
		data: mocks.workspaces[hostId] ? [mocks.workspaces[hostId]] : undefined, isError: false,
	}),
}));
vi.mock("../hooks/useBoardPresentation", () => ({
	useBoardPresentation: () => ({ showStartup: true, showProjectEmpty: false, workspaceStartupState: "error" }),
}));
vi.mock("../hooks/useProjectOrchestratorAction", () => ({
	useProjectOrchestratorAction: () => ({
		isProjectRestarting: false, isProvisioning: false, openNewTask: vi.fn(), openOrchestrator: vi.fn(),
	}),
}));
vi.mock("../lib/api-client", () => ({
	apiClient: { GET: mocks.localGet, POST: mocks.localPost },
	apiErrorCode: (error: { code?: string }) => error?.code,
	apiErrorMessage: (error: { message?: string }, fallback: string) => error?.message ?? fallback,
}));
vi.mock("../lib/host-clients", () => ({
	connectionRevisionForHost: () => 1,
	clientForSessionHost: (hostId: string) => ({ GET: (...args: unknown[]) => mocks.remoteGet(hostId, ...args) }),
	clientForHost: (hostId: string) => ({
		GET: (...args: unknown[]) => mocks.remoteGet(hostId, ...args),
		POST: (...args: unknown[]) => mocks.remotePost(hostId, ...args),
	}),
	connectedHosts: () => mocks.connected,
	labelForHost: (hostId: string) => mocks.connected.includes(hostId) ? `Host ${hostId}` : undefined,
	subscribeConnectedHosts: () => () => undefined,
}));
vi.mock("../lib/shell-context", () => ({
	useShellMaybe: () => ({
		openRemoteProjectSettings: mocks.openRemoteProjectSettings,
		remoteHosts: mocks.remoteHosts,
		retryRemoteHosts: mocks.retryRemoteHosts,
	}),
}));
// A real store, so the shell's archive host follows openArchive/closeArchive.
vi.mock("../stores/ui-store", async () => {
	const { create } = await import("zustand");
	let nonce = 0;
	const state = {
		developerMode: true,
		diagnostics: true,
		remoteHosts: true,
		requestNewTask: mocks.requestNewTask,
		showGlobalToast: vi.fn(),
		restartingProjectIds: new Set<string>(),
		provisioningProjectIds: new Set<string>(),
		orchestratorStartupErrors: {} as Record<string, string>,
		setProjectRestarting: vi.fn(),
		setOrchestratorStartupError: vi.fn(),
		archiveModal: null as Record<string, unknown> | null,
	};
	const useUiStore = create<typeof state & {
		openArchive: (request: Record<string, unknown>) => void;
		closeArchive: () => void;
	}>()((set) => ({
		...state,
		openArchive: (request) => set({ archiveModal: { ...request, nonce: ++nonce } }),
		closeArchive: () => set({ archiveModal: null }),
	}));
	return { sidebarOccupiesLayout: () => true, useUiStore };
});
vi.mock("./NotificationCenter", () => ({ NotificationCenter: () => null }));

function worker(hostId: string, title = "Fix login", status = "working") {
	return {
		hostId, id: "worker-1", workspaceId: "shared", workspaceName: "Todo App",
		title, provider: "opencode-v2", kind: "worker", status,
		updatedAt: "2026-09-28T00:00:00Z", prs: [],
	};
}

/** Every client a test renders with, so afterEach can empty it. */
const clients: QueryClient[] = [];

function renderBoard(hostId: string, client = new QueryClient({ defaultOptions: { queries: { retry: false } } })) {
	clients.push(client);
	const view = (host: string) => <QueryClientProvider client={client}>
		<TooltipProvider><SessionsBoard key={host} hostId={host} projectId="shared" /><ArchiveModalHost /></TooltipProvider>
	</QueryClientProvider>;
	const rendered = render(view(hostId));
	return { ...rendered, client, showHost: (host: string) => rendered.rerender(view(host)) };
}

beforeEach(() => {
	window.localStorage.removeItem("ao.board.hidden-on-hold-scopes");
	useBoardViewStore.setState({ hiddenOnHoldScopes: [], showArchivedScopes: [] });
	for (const mock of [mocks.navigate, mocks.localGet, mocks.localPost, mocks.remoteGet, mocks.remotePost,
		mocks.requestNewTask, mocks.openRemoteProjectSettings, mocks.retryRemoteHosts]) mock.mockReset();
	mocks.connected = ["box-a", "box-b"];
	mocks.remoteHosts = [];
	useUiStore.setState({ archiveModal: null });
	mocks.workspaces = {
		"box-a": { hostId: "box-a", id: "shared", name: "Todo App", path: "/todo", orchestratorAgent: "opencode-v2", sessions: [worker("box-a")] },
		"box-b": { hostId: "box-b", id: "shared", name: "Todo App", path: "/todo", orchestratorAgent: "opencode-v2", sessions: [worker("box-b", "Fix billing")] },
	};
	mocks.remoteGet.mockResolvedValue({ data: { prs: [] } });
	mocks.remotePost.mockResolvedValue({ data: {}, error: undefined });
});

// React Query hands updates to React on a 0ms timer. One queued as a test's
// last fetch settles could fire after this file's DOM was torn down, and React
// then threw "window is not defined" as an unhandled error that failed the
// whole run. Unmount, empty the clients, then wait one tick so anything
// already queued lands while the DOM still exists.
afterEach(async () => {
	cleanup();
	for (const client of clients.splice(0)) client.clear();
	await new Promise((resolve) => setTimeout(resolve, 0));
});

it("renders the shared board with host-scoped data, PRs, actions, and navigation", async () => {
	const { showHost } = renderBoard("box-a");
	expect(screen.getByTestId("board")).toHaveAttribute("data-host-id", "box-a");
	expect(screen.getByText("Fix login")).toBeVisible();
	expect(screen.queryByText("Local worker")).toBeNull();
	expect(screen.queryByTestId("daemon-startup-loader")).toBeNull();
	await waitFor(() => expect(mocks.remoteGet).toHaveBeenCalledWith("box-a", "/api/v1/sessions/{sessionId}/pr", expect.anything()));
	fireEvent.click(screen.getByRole("button", { name: "Fix login" }));
	expect(mocks.navigate).toHaveBeenCalledWith({
		to: "/host/$hostId/project/$projectId/session/$sessionId",
		params: { hostId: "box-a", projectId: "shared", sessionId: "worker-1" },
	});
	showHost("box-b");
	expect(screen.getByText("Fix billing")).toBeVisible();
	expect(screen.queryByText("Fix login")).toBeNull();
	await waitFor(() => expect(mocks.remoteGet).toHaveBeenCalledWith("box-b", "/api/v1/sessions/{sessionId}/pr", expect.anything()));
	expect(mocks.localGet).not.toHaveBeenCalled();
});

it("archives and restores through the selected host with host-scoped navigation", async () => {
	const { showHost } = renderBoard("box-b");
	fireEvent.click(screen.getByRole("button", { name: "Archive Fix billing" }));
	fireEvent.click(screen.getByRole("button", { name: "Confirm, archive session" }));
	await waitFor(() => expect(mocks.remotePost).toHaveBeenCalledWith("box-b", "/api/v1/sessions/{sessionId}/kill", {
		params: { path: { sessionId: "worker-1" } },
	}));
	mocks.workspaces["box-b"].sessions = [worker("box-b", "Fix billing", "terminated")];
	showHost("box-a");
	showHost("box-b");
	fireEvent.click(screen.getByRole("button", { name: "Archived sessions, 1" }));
	fireEvent.click(await screen.findByRole("button", { name: "Restore Fix billing" }));
	await waitFor(() => expect(mocks.remotePost).toHaveBeenCalledWith("box-b", "/api/v1/sessions/{sessionId}/restore", {
		params: { path: { sessionId: "worker-1" } },
	}));
	await waitFor(() => expect(mocks.navigate).toHaveBeenCalledWith({
		to: "/host/$hostId/project/$projectId/session/$sessionId",
		params: { hostId: "box-b", projectId: "shared", sessionId: "worker-1" },
	}));
	expect(mocks.localPost).not.toHaveBeenCalled();
});

it("keeps actions unavailable while the host is offline", () => {
	mocks.connected = [];
	renderBoard("box-a");
	expect(screen.getByTestId("host-offline")).toHaveTextContent("Offline");
	expect(screen.queryByRole("button", { name: "Archive Fix login" })).toBeNull();
	expect(screen.queryByRole("button", { name: "New task" })).toBeNull();
	expect(mocks.remotePost).not.toHaveBeenCalled();
});

it("names the offline host and retries it from the board", () => {
	mocks.connected = [];
	mocks.remoteHosts = [{ hostId: "box-a", label: "Azure box", url: "http://box-a", status: "offline" }];
	renderBoard("box-a");
	expect(screen.getByTestId("board-topbar-label")).toHaveTextContent("Azure box");
	expect(screen.getByTestId("host-offline")).toHaveTextContent("Updated 12m ago");
	expect(screen.queryByRole("alert")).toBeNull();
	expect(screen.getByText("Fix login")).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: "Retry Azure box" }));
	expect(mocks.retryRemoteHosts).toHaveBeenCalledOnce();
});

it("shows the offline host in place of an empty board when nothing was saved", () => {
	mocks.connected = [];
	mocks.remoteHosts = [{ hostId: "box-a", label: "Azure box", url: "http://box-a", status: "connecting" }];
	delete mocks.workspaces["box-a"];
	renderBoard("box-a");
	expect(screen.getByRole("heading", { name: "Azure box" })).toBeVisible();
	expect(screen.getByRole("button", { name: "Connecting" })).toBeDisabled();
});

it("sends a refused device to the host settings instead of retrying", () => {
	mocks.connected = [];
	mocks.remoteHosts = [{ hostId: "box-a", label: "Azure box", url: "http://box-a", status: "offline", failureReason: "unauthorized" }];
	delete mocks.workspaces["box-a"];
	const openGlobalSettings = vi.fn();
	useUiStore.setState({ openGlobalSettings } as never);
	renderBoard("box-a");
	expect(screen.getByTestId("board-host-offline-empty")).toHaveTextContent("Pair again");
	expect(screen.queryByText(/Updated/)).toBeNull();
	fireEvent.click(screen.getByRole("button", { name: "Edit Azure box" }));
	expect(openGlobalSettings).toHaveBeenCalledWith("remoteHosts", { preserveProject: true });
	expect(mocks.retryRemoteHosts).not.toHaveBeenCalled();
});


it("filters saved task types without changing columns or leaking the selection to another host", async () => {
 mocks.workspaces["box-a"].sessions = [worker("box-a", "Implement"), {...worker("box-a", "Plan"),id:"planner",taskType:"planning"}, {...worker("box-a", "Review"),id:"reviewer",taskType:"pr_review"}];
 mocks.remoteGet.mockImplementation((_host:string,path:string)=>Promise.resolve({data:path.endsWith("workflow")?{task:{taskId:"task",lifecycle:"open",epoch:1,revision:1,outputReady:false,reviewAutoArchiveOnMerge:true,updatedAt:"2026-12-07"}}:{prs:[]}}));
 const {showHost} = renderBoard("box-a");
 const columnLabels=Array.from(document.querySelectorAll("[aria-label]")).map(node=>node.getAttribute("aria-label")).filter(label=>label?.endsWith("sessions"));
 fireEvent.change(screen.getByRole("combobox",{name:"Filter by task type"}),{target:{value:"pr_review"}});
 expect(screen.getByRole("button",{name:"Review"})).toBeVisible();
 expect(screen.queryByRole("button",{name:"Implement"})).toBeNull();
 expect(screen.queryByRole("button",{name:"Plan"})).toBeNull();
 expect(Array.from(document.querySelectorAll("[aria-label]")).map(node=>node.getAttribute("aria-label")).filter(label=>label?.endsWith("sessions"))).toEqual(columnLabels);
 showHost("box-b");
 expect(screen.getByRole("combobox",{name:"Filter by task type"})).toHaveValue("all");
 expect(screen.getByRole("button",{name:"Fix billing"})).toBeVisible();
});


it("hides held tasks across lanes, combines with task type, and restores them when unchecked", () => {
	mocks.workspaces["box-a"].sessions = [
		{ ...worker("box-a", "Active task"), taskLifecycle: "open" },
		{ ...worker("box-a", "Held implementation"), id: "held", taskLifecycle: "on_hold", kanbanColumn: "building" },
		{ ...worker("box-a", "Held review"), id: "held-review", taskType: "pr_review", taskLifecycle: "on_hold", kanbanColumn: "ready" },
	];
	renderBoard("box-a");
	const checkbox = screen.getByRole("checkbox", { name: "Hide on-hold tasks" });
	expect(checkbox).not.toBeChecked();
	expect(screen.getByRole("button", { name: "Held implementation" })).toBeVisible();
	expect(screen.getByRole("button", { name: "Held review" })).toBeVisible();
	fireEvent.click(checkbox);
	expect(checkbox).toBeChecked();
	expect(screen.queryByRole("button", { name: "Held implementation" })).toBeNull();
	expect(screen.queryByRole("button", { name: "Held review" })).toBeNull();
	expect(screen.getByRole("button", { name: "Active task" })).toBeVisible();
	fireEvent.change(screen.getByRole("combobox", { name: "Filter by task type" }), { target: { value: "pr_review" } });
	expect(screen.queryByRole("button", { name: "Active task" })).toBeNull();
	expect(screen.queryByRole("button", { name: "Held review" })).toBeNull();
	fireEvent.click(checkbox);
	expect(screen.getByRole("button", { name: "Held review" })).toBeVisible();
	expect(screen.queryByRole("button", { name: "Held implementation" })).toBeNull();
	expect(mocks.remotePost).not.toHaveBeenCalled();
});

it.each(["host", "project"])("does not apply the hold filter to a different %s without remounting", (scope) => {
	mocks.workspaces["box-a"].sessions = [{ ...worker("box-a", "Held task"), taskLifecycle: "on_hold" }];
	mocks.workspaces["box-b"].sessions = [{ ...worker("box-b", "Held task"), taskLifecycle: "on_hold" }];
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	clients.push(client);
	const view = (hostId: string, projectId: string) => <QueryClientProvider client={client}>
		<TooltipProvider><SessionsBoard hostId={hostId} projectId={projectId} /></TooltipProvider>
	</QueryClientProvider>;
	const rendered = render(view("box-a", "shared"));
	fireEvent.click(screen.getByRole("checkbox", { name: "Hide on-hold tasks" }));
	expect(screen.queryByRole("button", { name: "Held task" })).toBeNull();
	rendered.rerender(view(scope === "host" ? "box-b" : "box-a", scope === "project" ? "other" : "shared"));
	expect(screen.getByRole("checkbox", { name: "Hide on-hold tasks" })).not.toBeChecked();
	expect(screen.getByRole("button", { name: "Held task" })).toBeVisible();
	rendered.rerender(view("box-a", "shared"));
	expect(screen.getByRole("checkbox", { name: "Hide on-hold tasks" })).toBeChecked();
	expect(screen.queryByRole("button", { name: "Held task" })).toBeNull();
});

it("remembers both hold-filter choices after reopening the board", () => {
	mocks.workspaces["box-a"].sessions = [{ ...worker("box-a", "Held task"), taskLifecycle: "on_hold" }];
	const first = renderBoard("box-a");
	fireEvent.click(screen.getByRole("checkbox", { name: "Hide on-hold tasks" }));
	first.unmount();
	const second = renderBoard("box-a");
	expect(screen.getByRole("checkbox", { name: "Hide on-hold tasks" })).toBeChecked();
	expect(screen.queryByRole("button", { name: "Held task" })).toBeNull();
	fireEvent.click(screen.getByRole("checkbox", { name: "Hide on-hold tasks" }));
	second.unmount();
	renderBoard("box-a");
	expect(screen.getByRole("checkbox", { name: "Hide on-hold tasks" })).not.toBeChecked();
	expect(screen.getByRole("button", { name: "Held task" })).toBeVisible();
});

function groupedBoard() {
	const api = { ...worker("box-a", "API", "changes_requested"), taskGroupId: "csv", kanbanColumn: "validating", displayStatus: "Changes requested" };
	mocks.workspaces["box-a"].sessions = [
		api, { ...api, id: "desktop", title: "Desktop", status: "pr_open", kanbanColumn: "needs_review", displayStatus: "In review" },
		{ ...api, id: "help", title: "Help text", taskType: "planning", taskLifecycle: "on_hold", kanbanColumn: "building" },
		{ ...api, id: "old", title: "Format", taskLifecycle: "completed", kanbanColumn: "ready" },
		{ ...api, id: "history", title: "CSV history", isTerminated: true },
		{ ...api, id: "child", title: "Helper", taskParentId: "worker-1" },
		{ ...worker("box-a", "Login fix"), id: "login" },
		{ ...worker("box-a", "Other history", "terminated"), id: "other" },
	];
	const other = { ...worker("box-b", "Remote"), taskGroupId: "csv" };
	mocks.workspaces["box-b"].sessions = [other];
	const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
	for (const host of ["box-a", "box-b"]) {
		client.setQueryData(["task-groups", host, "shared"], [
			{ id: "csv", name: host === "box-a" ? "Export CSV" : "Import", projectId: "shared", revision: 1 },
			{ id: "empty", name: "Later", projectId: "shared", revision: 3 },
		]);
	}
	return renderBoard("box-a", client);
}

it("composes group, type and hold filters in the real lanes and opens only the group's archive", async () => {
	groupedBoard();
	const group = screen.getByRole("combobox", { name: "Filter by task group" });
	const type = screen.getByRole("combobox", { name: "Filter by task type" });
	const button = (name: string) => screen.getByRole("button", { name });
	const select = (node: HTMLElement, value: string) => fireEvent.change(node, { target: { value } });
	expect(screen.getAllByTestId("board-session-tag").filter(tag => tag.textContent?.includes("Export CSV"))).toHaveLength(4);
	expect(screen.queryByText("Helper")).toBeNull();
	select(group, "id:csv");
	expect(screen.queryByText("Login fix")).toBeNull();
	expect(button("API").closest("[data-column]")).toHaveAttribute("data-column", "validating");
	expect(button("Desktop").closest("[data-column]")).toHaveAttribute("data-column", "needs_review");
	expect(button("Active (2)")).toBeVisible();
	fireEvent.click(button("Completed (1)"));
	expect(button("Format")).toBeVisible();
	expect(screen.queryByText("Desktop")).toBeNull();
	fireEvent.click(button("Completed (1)"));
	select(type, "planning");
	expect(button("Help text")).toBeVisible();
	expect(screen.queryByText("API")).toBeNull();
	fireEvent.click(screen.getByRole("checkbox", { name: "Hide on-hold tasks" }));
	expect(screen.getByText("No tasks match these filters")).toBeVisible();
	fireEvent.click(button("On hold (1)"));
	expect(button("Help text")).toBeVisible();
	select(group, "none");
	expect(screen.queryByText("Login fix")).toBeNull();
	select(type, "all");
	expect(button("Login fix")).toBeVisible();
	expect(screen.queryByText("API")).toBeNull();
	select(group, "all");
	expect(button("Login fix")).toBeVisible();
	expect(button("API")).toBeVisible();
	select(group, "id:csv");
	fireEvent.click(button("Archived sessions, 1"));
	expect(await screen.findByRole("button", { name: "Restore CSV history" })).toBeVisible();
	expect(screen.queryByText("Other history")).toBeNull();
	expect(mocks.remotePost).not.toHaveBeenCalled();
});

it("restores group reading positions, scopes equal IDs and handles renamed, empty and deleted groups", async () => {
	const { client, showHost } = groupedBoard();
	const group = () => screen.getByRole("combobox", { name: "Filter by task group" });
	const scroll = () => screen.getByTestId("board-horizontal-scroll");
	const column = () => document.querySelector<HTMLElement>('[data-column="validating"] .board-scrollbar')!;
	scroll().scrollLeft = 90;
	fireEvent.change(group(), { target: { value: "id:csv" } });
	expect(scroll().scrollLeft).toBe(0);
	scroll().scrollLeft = 44;
	column().scrollTop = 72;
	fireEvent.change(group(), { target: { value: "all" } });
	expect(scroll().scrollLeft).toBe(90);
	fireEvent.change(group(), { target: { value: "id:csv" } });
	expect(scroll().scrollLeft).toBe(44);
	expect(column().scrollTop).toBe(72);
	const key = ["task-groups", "box-a", "shared"];
	const later = { id: "empty", projectId: "shared", revision: 3, name: "Later" };
	client.setQueryData(key, [later, { ...later, id: "csv", name: "Renamed" }]);
	expect(await screen.findByRole("option", { name: "Renamed" })).toBeVisible();
	expect(group()).toHaveValue("id:csv");
	fireEvent.change(group(), { target: { value: "id:empty" } });
	expect(screen.getByText("No current tasks in this group")).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: "New task" }));
	expect(mocks.requestNewTask).toHaveBeenCalledWith("shared", "box-a", {
		groupDraft: { draftId: expect.any(String), group: { id: "empty", revision: 3 } },
	});
	expect(mocks.navigate).not.toHaveBeenCalled();
	client.setQueryData(key, []);
	await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("Group unavailable"));
	expect(screen.getByRole("button", { name: "New task" })).toBeDisabled();
	showHost("box-b");
	expect(group()).toHaveValue("all");
	expect(screen.getByRole("option", { name: "Import" })).toBeVisible();
	expect(screen.getByText("Remote")).toBeVisible();
	fireEvent.change(group(), { target: { value: "id:csv" } });
	expect(scroll().scrollLeft).toBe(0);
	expect(column().scrollTop).toBe(0);
	expect(mocks.remotePost).not.toHaveBeenCalled();
});

it("refreshes the selected group after reconnection without treating a failed lookup as ungrouped", async () => {
	const { client, showHost } = groupedBoard();
	const group = () => screen.getByRole("combobox", { name: "Filter by task group" });
	fireEvent.change(group(), { target: { value: "id:csv" } });
	mocks.connected = [];
	showHost("box-a");
	expect(screen.getByTestId("host-offline")).toBeVisible();
	expect(group()).toHaveValue("id:csv");
	await client.invalidateQueries({ queryKey: ["task-groups", "box-a"] });
	let failed = true;
	mocks.remoteGet.mockImplementation(async (_host, path: string) => {
		if (!path.endsWith("task-groups")) return { data: { prs: [] } };
		if (failed) throw new Error("Unavailable");
		return { data: { groups: [
			{ id: "csv", projectId: "shared", name: "Renamed elsewhere", revision: 2 },
			{ id: "wrong", projectId: "elsewhere", name: "Wrong project", revision: 1 },
		] } };
	});
	mocks.connected = ["box-a"];
	showHost("box-a");
	const retry = await screen.findByRole("button", { name: "Retry loading groups" });
	expect(screen.queryByText("Login fix")).toBeNull();
	failed = false;
	fireEvent.click(retry);
	expect(await screen.findByRole("option", { name: "Renamed elsewhere" })).toBeVisible();
	expect(screen.queryByText("Wrong project")).toBeNull();
	expect(group()).toHaveValue("id:csv");
	expect(screen.getByText("Desktop")).toBeVisible();
	expect(mocks.remoteGet.mock.calls.filter(([, path]) => path.endsWith("task-groups"))).toHaveLength(2);
});

it("keeps New task disabled for a named filter until its catalog recovers", async () => {
	mocks.workspaces["box-a"].sessions = [{ ...worker("box-a", "API"), taskGroupId: "csv" }];
	let failed = true;
	mocks.remoteGet.mockImplementation(async (_host, path: string) => {
		if (!path.endsWith("task-groups")) return { data: { prs: [] } };
		if (failed) throw new Error("Catalog unavailable");
		return { data: { groups: [{ id: "csv", name: "Export CSV", projectId: "shared", revision: 7 }] } };
	});
	const client = new QueryClient();
	clients.push(client);
	render(<QueryClientProvider client={client}><TooltipProvider>
		<SessionsBoard hostId="box-a" projectId="shared" filters={{ group: "csv" }} />
	</TooltipProvider></QueryClientProvider>);
	const launch = screen.getByRole("button", { name: "New task" });
	expect(launch).toBeDisabled();
	const retry = await screen.findByRole("button", { name: "Retry loading groups" });
	expect(screen.getByText("API")).toBeVisible();
	expect(launch).toBeDisabled();
	fireEvent.click(launch);
	expect(mocks.requestNewTask).not.toHaveBeenCalled();
	failed = false;
	fireEvent.click(retry);
	await waitFor(() => expect(launch).toBeEnabled());
	fireEvent.click(launch);
	expect(mocks.requestNewTask).toHaveBeenCalledWith("shared", "box-a", {
		groupDraft: { draftId: expect.any(String), group: { id: "csv", revision: 7 } },
	});
});

it("keeps total spend across filters and loads archived history only on demand", async () => {
	const summary = { groupId: "csv", taskCount: 2, reportingTaskCount: 1, reportedCostUsd: 17 };
	const tasks = [
		{ taskId: "history", displayName: "Prototype", archived: true, reportedCostUsd: 17 },
		{ taskId: "worker-1", displayName: "API", archived: false, excludedHarnesses: ["opencode-v2"] },
	];
	const costs = vi.fn((host: string, path: string) => {
		const group = host === "box-b" ? { ...summary, reportedCostUsd: 7 } : summary;
		return { data: { projectId: "shared", groups: [path.includes("{groupId}") ? { ...group, tasks } : group] } };
	});
	mocks.remoteGet.mockImplementation(async (host, path) =>
		path.endsWith("/costs") ? costs(host, path) : { data: { prs: [] } });
	const { showHost } = groupedBoard();
	const select = () => fireEvent.change(screen.getByRole("combobox", { name: "Filter by task group" }), { target: { value: "id:csv" } });
	select();
	const spend = await screen.findByRole("button", { name: "Group spend · $17.00" });
	fireEvent.click(screen.getByRole("button", { name: "Completed (1)" }));
	expect(spend).toBeVisible();
	expect(costs).toHaveBeenCalledTimes(1);
	fireEvent.click(spend);
	expect(await screen.findByText("Tasks reporting USD · 1 of 2")).toBeVisible();
	expect(screen.getByText("No reported USD")).toBeVisible();
	expect(screen.getByText("Excluded · OpenCode")).toBeVisible();
	expect(costs).toHaveBeenCalledTimes(2);
	fireEvent.click(screen.getByRole("button", { name: /Prototype/ }));
	expect(mocks.navigate).toHaveBeenCalledWith(expect.objectContaining({
		params: { hostId: "box-a", projectId: "shared", sessionId: "history" },
	}));
	showHost("box-b");
	select();
	expect(await screen.findByRole("button", { name: "Group spend · $7.00" })).toBeVisible();
	expect(screen.queryByText(/\$17/)).toBeNull();
});

it("distinguishes missing reports, delayed usage, failures and empty groups", async () => {
	const { client } = groupedBoard();
	let amount: number | undefined;
	let failed = false;
	mocks.remoteGet.mockImplementation(async (_host, path) => {
		if (!path.endsWith("/costs")) return { data: { prs: [] } };
		if (failed) return { error: {} };
		return { data: { projectId: "shared", groups: [
			{ groupId: "empty", taskCount: 0, reportingTaskCount: 0, reportedCostUsd: 0 },
			{ groupId: "csv", taskCount: 2, reportingTaskCount: amount ? 1 : 0, reportedCostUsd: amount },
		] } };
	});
	const filter = screen.getByRole("combobox", { name: "Filter by task group" });
	fireEvent.change(filter, { target: { value: "id:csv" } });
	expect(await screen.findByText("Group spend · No reported USD")).toBeVisible();
	amount = 0.008;
	await client.invalidateQueries({ queryKey: ["task-group-costs", "box-a"] });
	expect(await screen.findByText("Group spend · <$0.01")).toBeVisible();
	fireEvent.change(filter, { target: { value: "id:empty" } });
	expect(await screen.findByText("Group spend · $0.00")).toBeVisible();
	failed = true;
	await client.invalidateQueries({ queryKey: ["task-group-costs", "box-a"] });
	expect(await screen.findByText("Group spend · Unavailable")).toBeVisible();
	expect(screen.queryByText(/\$0.00/)).toBeNull();
});

it("opts in to a rightmost archive lane scoped to the project, group and task type", async () => {
	mocks.remoteGet.mockImplementation(async (_host, path) => {
		if (path === "/api/v1/usage/tasks") return { data: { tasks: [{ sessionId: "history", agents: 2, cost: 8 }] } };
		if (path.endsWith("/costs")) return { data: { projectId: "shared", groups: [{
			groupId: "csv", taskCount: 1, reportedCostUsd: 5, tasks: [{ taskId: "history", archived: true, reportedCostUsd: 5 }],
		}] } };
		return { data: { prs: [] } };
	});
	const { showHost } = groupedBoard();
	const toggle = () => screen.getByRole("checkbox", { name: "Show archived tasks" });
	const lane = () => screen.getByRole("region", { name: "Archived sessions" });
	const select = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
	expect(toggle()).not.toBeChecked();
	expect(screen.getAllByTestId("board-column")).toHaveLength(4);
	expect(screen.queryByText("CSV history")).toBeNull();
	fireEvent.click(toggle());
	expect(screen.getAllByTestId("board-column").at(-1)).toBe(lane());
	expect(within(lane()).getByText("Export CSV")).toBeVisible();
	expect(within(lane()).getByText("Other history")).toBeVisible();
	expect(await within(lane()).findByText("≈$8.00")).toBeVisible();
	expect(screen.queryByRole("button", { name: "Archive Other history" })).toBeNull();
	expect(mocks.remoteGet.mock.calls.some(([, , args]) => args?.params?.path?.sessionId === "history")).toBe(false);
	select("Filter by task group", "id:csv");
	expect(screen.getByRole("button", { name: "Active (2)" })).toBeVisible();
	expect(screen.queryByText("Other history")).toBeNull();
	expect(await within(lane()).findByText("$5.00")).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: "Active (2)" }));
	expect(screen.queryByText("CSV history")).toBeNull();
	fireEvent.click(toggle());
	fireEvent.click(toggle());
	expect(screen.getByRole("button", { name: "Active (2)" })).toHaveAttribute("aria-pressed", "false");
	fireEvent.click(within(lane()).getByRole("button", { name: "CSV history" }));
	expect(mocks.navigate).toHaveBeenCalledWith(expect.objectContaining({
		params: { hostId: "box-a", projectId: "shared", sessionId: "history" },
	}));
	select("Filter by task type", "planning");
	expect(within(lane()).queryByText("CSV history")).toBeNull();
	select("Filter by task type", "all");
	select("Filter by task group", "none");
	expect(within(lane()).getByText("Other history")).toBeVisible();
	expect(screen.queryByText("CSV history")).toBeNull();
	showHost("box-b");
	expect(toggle()).not.toBeChecked();
	showHost("box-a");
	expect(toggle()).toBeChecked();
	fireEvent.click(toggle());
	expect(screen.getAllByTestId("board-column")).toHaveLength(4);
	expect(screen.queryByText("Other history")).toBeNull();
	expect(mocks.remotePost).not.toHaveBeenCalled();
});

it("shows an archive-only group without counting helpers or treating missing reports as zero", async () => {
	mocks.workspaces["box-a"].sessions = [
		{ ...worker("box-a", "Prototype"), taskGroupId: "csv", kanbanColumn: "archive" },
		{ ...worker("box-a", "Helper", "terminated"), id: "child", taskParentId: "worker-1", taskGroupId: "csv" },
	];
	mocks.remoteGet.mockResolvedValue({ data: { projectId: "shared", groups: [{
		id: "csv", groupId: "csv", projectId: "shared", name: "Export CSV", taskCount: 1, tasks: [{ taskId: "worker-1", archived: true }],
	}] } });
	renderBoard("box-a");
	await screen.findByRole("option", { name: "Export CSV" });
	fireEvent.change(screen.getByLabelText("Filter by task group"), { target: { value: "id:csv" } });
	expect(screen.getByText("No current tasks in this group")).toBeVisible();
	fireEvent.click(screen.getByRole("checkbox", { name: "Show archived tasks" }));
	expect(screen.queryByText("No current tasks in this group")).toBeNull();
	expect(screen.getByText("Prototype")).toBeVisible();
	expect(screen.queryByText("Helper")).toBeNull();
	expect(await screen.findByText("No reported USD")).toBeVisible();
});

it.each(["local", "routed"])("reveals the populated archive after restoring the %s group grid", (mode) => {
	const { client, rerender } = groupedBoard();
	const onFiltersChange = vi.fn();
	const routed = (lifecycle?: "active") => <QueryClientProvider client={client}>
		<TooltipProvider>
			<SessionsBoard hostId="box-a" projectId="shared" filters={{ group: "csv", lifecycle }} onFiltersChange={onFiltersChange} />
		</TooltipProvider>
	</QueryClientProvider>;
	if (mode === "routed") rerender(routed("active"));
	else {
		fireEvent.change(screen.getByLabelText("Filter by task group"), { target: { value: "id:csv" } });
		fireEvent.click(screen.getByRole("button", { name: "Active (2)" }));
	}
	const viewport = () => screen.getByTestId("board-horizontal-scroll");
	expect(viewport().scrollLeft).toBe(0);
	// Emulate a narrow viewport so later scroll restoration can undo the reveal.
	const reveal = vi.spyOn(Element.prototype, "scrollIntoView").mockImplementation(function (this: Element) {
		const board = this.closest<HTMLElement>('[data-testid="board-horizontal-scroll"]');
		if (board && this.closest('[data-column="archive"]')) board.scrollLeft = 420;
	});
	try {
		fireEvent.click(screen.getByRole("checkbox", { name: "Show archived tasks" }));
		if (mode === "routed") {
			expect(onFiltersChange).toHaveBeenCalledWith({ group: "csv", lifecycle: undefined });
			expect(viewport().scrollLeft).toBe(0);
			rerender(routed());
		}
		expect(screen.getByText("CSV history")).toBeVisible();
		expect(viewport().scrollLeft).toBe(420);
	} finally {
		reveal.mockRestore();
	}
});
