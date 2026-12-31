import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ComponentProps } from "react";
import { SidebarProvider } from "../../renderer/components/ui/sidebar";
import { TooltipProvider } from "../../renderer/components/ui/tooltip";
import { STANDALONE_WORKSPACE_ID, type WorkspaceSession } from "../../renderer/types/workspace";
import { ThinSidebar } from "./Sidebar";
import { useUiStore } from "../../renderer/stores/ui-store";
import userEvent from "@testing-library/user-event";

beforeEach(() => localStorage.clear());
afterEach(() => { cleanup(); vi.restoreAllMocks(); localStorage.clear(); useUiStore.setState({ projectCreationPending: false }); });
function setup(overrides: Partial<ComponentProps<typeof ThinSidebar>> = {}) {
	const hosts = [
		{ hostId: "a", label: "Host A", url: "https://a.test", status: "connected" as const },
		{ hostId: "b", label: "Host B", url: "https://b.test", status: "connected" as const },
	];
	const props: ComponentProps<typeof ThinSidebar> = {
		notifications: <button>Notifications</button>,
		hosts,
		workspaces: hosts.map((host) => ({
			id: "shared-id",
			hostId: host.hostId,
			name: `Project ${host.hostId.toUpperCase()}`,
			path: "/remote/project",
			sessions: [
				{
					id: "shared-session",
					workspaceId: "shared-id",
					workspaceName: `Project ${host.hostId.toUpperCase()}`,
					provider: "codex",
					prs: [],
					hostId: host.hostId,
					title: `Agent ${host.hostId.toUpperCase()}`,
					status: "idle",
					activity: { state: "idle", lastActivityAt: "2026-11-22T00:00:00Z" },
					updatedAt: "2026-11-22T00:00:00Z",
				} satisfies WorkspaceSession,
			],
		})),
		failedHostIds: [],
		hostId: "b",
		activeHostId: "b",
		activeSessionId: "shared-session",
		panel: null,
		error: "",
		onHome: vi.fn(),
		onSelectHost: vi.fn(),
		onPanel: vi.fn(),
		onAutomations: vi.fn(),
		settingsOpen: false,
		onSettings: vi.fn(),
		onProject: vi.fn(),
		onSession: vi.fn(),
		onNewSession: vi.fn(),
		onProjectSettings: vi.fn(),
		onMemories: vi.fn(),
		onArchiveProject: vi.fn(),
		onSessionArchive: vi.fn(),
		onArchiveCompleted: vi.fn(),
		onRetry: vi.fn(),
		onCreateProject: vi.fn(),
		...overrides,
	};
	const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
	const sidebar = (next: Partial<ComponentProps<typeof ThinSidebar>>) => (
		<QueryClientProvider client={client}>
			<TooltipProvider><SidebarProvider><ThinSidebar {...props} {...next} /></SidebarProvider></TooltipProvider>
		</QueryClientProvider>
	);
	const view = render(sidebar({}));
	return { ...props, client, rerender: (next: Partial<ComponentProps<typeof ThinSidebar>>) => view.rerender(sidebar(next)) };
}

it("keeps duplicate project/session ids scoped to the selected remote host", () => {
	const props = setup();
	expect(screen.getByRole("button", { name: "Agent B" })).toHaveAttribute("aria-current", "page");
	expect(screen.getByRole("button", { name: "Agent A" })).not.toHaveAttribute("aria-current");
	fireEvent.click(screen.getByRole("button", { name: "Project B" }));
	expect(props.onProject).not.toHaveBeenCalled();
	fireEvent.click(screen.getByRole("button", { name: "Board in Project B on Host B" }));
	expect(props.onProject).toHaveBeenCalledWith("shared-id", "b");
	fireEvent.click(screen.getByRole("button", { name: "Agent B" }));
	expect(props.onSession).toHaveBeenCalledWith("shared-id", "shared-session", "b");
	fireEvent.click(screen.getByRole("button", { name: "New session in Project B on Host B" }));
	expect(props.onNewSession).toHaveBeenCalledWith("shared-id", "b");
});

it("selects Board only for the active host's board and leaves the project label inactive", () => {
	const props = setup({ activeProjectId: "shared-id", activeSessionId: undefined });
	const board = screen.getByRole("button", { name: "Board in Project B on Host B" });
	expect(board).toHaveAttribute("aria-current", "page");
	expect(screen.getByRole("button", { name: "Board in Project A on Host A" })).not.toHaveAttribute("aria-current");
	expect(screen.getByRole("button", { name: "Project B" })).not.toHaveAttribute("aria-current");
	for (const route of [{ activeQueue: "shared-id" }, { activeArtifacts: "shared-id" }, { activeSessionId: "shared-session" }, { panel: "hostSettings" as const }]) {
		props.rerender(route);
		expect(board).not.toHaveAttribute("aria-current");
	}
	props.rerender({ settingsOpen: true });
	expect(board).toHaveAttribute("aria-current", "page");
});

it("disables Board for an offline host and keeps project expansion independent", () => {
	const props = setup({ hosts: [{ hostId: "b", label: "Host B", url: "https://b.test", status: "offline" }] });
	const boardName = "Board in Project B on Host B";
	expect(screen.getByRole("button", { name: boardName })).toBeDisabled();
	fireEvent.click(screen.getByRole("button", { name: boardName }));
	expect(props.onProject).not.toHaveBeenCalled();
	fireEvent.click(screen.getByRole("button", { name: "Project B" }));
	expect(screen.getByRole("button", { name: boardName })).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: "Toggle Project B on Host B" }));
	expect(screen.queryByRole("button", { name: boardName })).not.toBeInTheDocument();
	fireEvent.click(screen.getByRole("button", { name: "Project B" }));
	expect(screen.queryByRole("button", { name: boardName })).not.toBeInTheDocument();
	expect(props.onProject).not.toHaveBeenCalled();
});

it("searches remote sessions with their parent project and restores the tree on Escape", () => {
	setup();
	fireEvent.click(screen.getByRole("button", { name: "Search" }));
	const search = screen.getByRole("textbox", { name: "Search projects and sessions" });
	fireEvent.change(search, { target: { value: "agent b" } });
	expect(screen.queryByRole("button", { name: "Project A" })).toBeNull();
	expect(screen.getByRole("button", { name: "Project B" })).toBeVisible();
	fireEvent.keyDown(search, { key: "Escape" });
	expect(screen.getByRole("button", { name: "Project A" })).toBeVisible();
});

it("starts a general session on the selected host even without existing general sessions", () => {
	const props = setup();
	fireEvent.click(screen.getByRole("button", { name: "New general session on Host B" }));
	expect(props.onNewSession).toHaveBeenCalledWith("__standalone__", "b");
});

it("collapses only the requested host's project", () => {
	setup();
	fireEvent.click(screen.getByRole("button", { name: "Toggle Project A on Host A" }));
	expect(screen.queryByRole("button", { name: "Agent A" })).toBeNull();
	expect(screen.getByRole("button", { name: "Agent B" })).toBeVisible();
});

it("uses upstream rejected-host behavior and disables creation for that host", () => {
	const props = setup({
		hosts: [{ hostId: "b", label: "Host B", url: "https://b.test", status: "offline", failureReason: "unauthorized" }],
	});
	expect(screen.queryByRole("button", { name: "Project B" })).toBeNull();
	expect(screen.queryByRole("button", { name: "New session" })).toBeNull();
	expect(screen.getByRole("button", { name: "Notifications" })).toBeEnabled();
	fireEvent.click(screen.getByRole("button", { name: "Retry Host B" }));
	expect(props.onRetry).toHaveBeenCalledOnce();
});

it("places notifications before search and host navigation", () => {
	setup();
	const buttons = within(screen.getByRole("complementary", { name: "Navigation" })).getAllByRole("button");
	const notifications = buttons.indexOf(screen.getByRole("button", { name: "Notifications" }));
	expect(notifications).toBeLessThan(buttons.indexOf(screen.getByRole("button", { name: "Search" })));
	expect(notifications).toBeLessThan(buttons.indexOf(screen.getByRole("button", { name: "Host A" })));
	expect(screen.queryByRole("button", { name: "New session" })).toBeNull();
});

it("offers only the retained settings and excludes unscoped local projects", () => {
	const props = setup({ workspaces: [{ id: "local", name: "Local project", path: "/local", sessions: [] }] });
	expect(screen.queryByText("Local project")).toBeNull();
	fireEvent.click(screen.getByRole("button", { name: "Settings" }));
	expect(props.onSettings).toHaveBeenCalledOnce();
	expect(props.onPanel).not.toHaveBeenCalled();
	for (const label of ["Project defaults", "Session defaults", "Archive", "Remote hosts", "Harnesses"])
		expect(screen.queryByRole("button", { name: label })).toBeNull();
	for (const label of [/sign in/i, /cloud/i, /updates/i, /local session/i])
		expect(screen.queryByRole("button", { name: label })).toBeNull();
});

it.each([
	["Host settings", "hostSettings"],
	["Workflows", "workflows"],
	["Archive", "archive"],
])("opens %s for the menu's host instead of the selected host", async (label, panel) => {
	const props = setup();
	fireEvent.keyDown(screen.getByRole("button", { name: "Host settings for Host A" }), { key: "Enter" });
	const menu = await screen.findByRole("menu");
	expect(within(menu).getAllByRole("menuitem").map((item) => item.textContent)).toEqual([
		"New project", "Host settings", "Manage memories", "Workflows", "Automations", "Archive",
	]);
	fireEvent.click(within(menu).getByRole("menuitem", { name: label }));
	expect(props.onPanel).toHaveBeenCalledWith(panel, "a");
	expect(props.onSelectHost).not.toHaveBeenCalled();
});

it("opens cached automations for the menu's offline host", async () => {
	const props = setup({ hosts: [{ hostId: "a", label: "Host A", url: "https://a.test", status: "offline" }] });
	fireEvent.keyDown(screen.getByRole("button", { name: "Host settings for Host A" }), { key: "Enter" });
	fireEvent.click(await screen.findByRole("menuitem", { name: "Automations" }));
	expect(props.onAutomations).toHaveBeenCalledWith("a");
});

it("keeps a collapsed offline host's settings menu available", async () => {
	const props = setup({ hosts: [{ hostId: "b", label: "Host B", url: "https://b.test", status: "offline" }] });
	fireEvent.click(screen.getByRole("button", { name: "Toggle Host B" }));
	fireEvent.keyDown(screen.getByRole("button", { name: "Host settings for Host B" }), { key: "Enter" });
	fireEvent.click(await screen.findByRole("menuitem", { name: "Host settings" }));
	expect(props.onPanel).toHaveBeenCalledWith("hostSettings", "b");
	expect(screen.getByRole("button", { name: "Toggle Host B" })).toHaveAttribute("aria-expanded", "false");
});

it.each([
	["Host settings for Host A", undefined],
	["Actions for Project A on Host A", "shared-id"],
])("opens memories from %s on that host", async (trigger, projectId) => {
	const props = setup();
	fireEvent.keyDown(screen.getByRole("button", { name: trigger }), { key: "Enter" });
	fireEvent.click(await screen.findByRole("menuitem", { name: "Manage memories" }));
	if (projectId) expect(props.onMemories).toHaveBeenCalledWith("a", projectId);
	else expect(props.onMemories).toHaveBeenCalledWith("a");
});

it.each(["Host settings for Host B", "Actions for Project B on Host B"])("disables memory management for offline %s", async trigger => {
	const props = setup({ hosts: [{ hostId: "b", label: "Host B", url: "https://b.test", status: "offline" }] });
	fireEvent.keyDown(screen.getByRole("button", { name: trigger }), { key: "Enter" });
	const action = await screen.findByRole("menuitem", { name: "Manage memories" });
	expect(action).toHaveAttribute("aria-disabled", "true");
	fireEvent.click(action);
	expect(props.onMemories).not.toHaveBeenCalled();
});

it("puts board, work queue, artifacts and the orchestrator before status-ordered tasks and collapses completed work", () => {
	const task = (id: string, extra: Partial<WorkspaceSession> = {}): WorkspaceSession => ({ id, title: id, workspaceId: "p", workspaceName: "P", provider: "codex", status: "working", kanbanColumn: "building", updatedAt: "2026-11-22T00:00:00Z", prs: [], ...extra });
	setup({ workspaces: [{ id: "p", name: "P", hostId: "b", path: "/p", sessions: [task("Held task", { taskLifecycle: "on_hold" }), task("Completed task", { taskLifecycle: "completed", status: "exited", scmStatus: "merged", kanbanColumn: "ready" }), task("Ready to merge", { status: "mergeable", kanbanColumn: "ready" }), task("Active task"), task("Pinned task", { isPinned: true }), task("Orchestrator", { kind: "orchestrator", activity: { state: "active", lastActivityAt: "2026-11-24T00:00:00Z" } })] }] });
	expect(screen.queryByRole("button", { name: "Completed task" })).not.toBeInTheDocument();
	expect(screen.queryByRole("button", { name: "Held task" })).not.toBeInTheDocument();
	fireEvent.click(screen.getByRole("button", { name: "On hold (1)" }));
	expect(screen.getByRole("button", { name: "Held task" })).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: "On hold (1)" }));
	expect(screen.getByRole("button", { name: "Ready to merge" })).toBeVisible();
	const rows = screen.getAllByRole("button").map((button) => button.textContent);
	const artifacts = screen.getByRole("button", { name: "Artifacts in P on Host B" });
	expect(Array.from(artifacts.closest("ul")!.querySelectorAll("button")).map(row => row.textContent)).toEqual([
		"Board", "Work queue", "Artifacts", "Orchestrator", "Active taskI", "Pinned taskI", "Ready to mergeI", "On hold (1)", "Completed (1)", "",
	]);
	const orchestrator = within(artifacts.closest("ul")!).getByRole("button", { name: "Orchestrator" });
	expect(orchestrator.querySelector("[data-orchestrator-icon] img")).toBeInTheDocument();
	expect(orchestrator.querySelector("[data-session-spinner]")).toBeInTheDocument();
	expect(rows.indexOf("Orchestrator")).toBeLessThan(rows.indexOf("Pinned taskI"));
	expect(rows.indexOf("Active taskI")).toBeLessThan(rows.indexOf("Pinned taskI"));
	fireEvent.click(screen.getByRole("button", { name: "Completed (1)" }));
	expect(screen.getByRole("button", { name: "Completed task" })).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: "Completed (1)" }));
	fireEvent.click(screen.getByRole("button", { name: "Search" }));
	fireEvent.change(screen.getByRole("textbox", { name: "Search projects and sessions" }), { target: { value: "Completed task" } });
	expect(screen.getByRole("button", { name: "Completed task" })).toBeVisible();
});

it.each([
	["Building", { kanbanColumn: "building" }, "bg-status-working"],
	["Validating", { kanbanColumn: "validating" }, "bg-status-validating"],
	["In review", { kanbanColumn: "needs_review", scmStatus: "pr_open" }, "bg-status-in-review"],
	["Ready", { kanbanColumn: "ready", scmStatus: "mergeable" }, "bg-status-ready"],
	["Needs input", { status: "needs_input" }, "bg-status-needs-you"],
	["CI failing", { displayStatus: "CI failing", kanbanColumn: "validating" }, "bg-status-needs-you"],
	["Merged", { displayStatus: "Merged", scmStatus: "merged", kanbanColumn: "ready" }, "bg-status-merged"],
	["Closed", { displayStatus: "Closed without merge", kanbanColumn: "ready" }, "bg-status-exited"],
] satisfies [string, Partial<WorkspaceSession>, string][])("matches the Board color for %s task circles", (title, extra, color) => {
	const task: WorkspaceSession = { id: "color-task", title, workspaceId: "p", workspaceName: "P", provider: "codex", status: "working", updatedAt: "2026-11-22T00:00:00Z", prs: [], ...extra };
	setup({ workspaces: [{ id: "p", name: "P", hostId: "b", path: "/p", sessions: [task] }], activeSessionId: task.id });
	const dot = screen.getByRole("button", { name: title }).querySelector("[data-session-status]");
	expect(dot).toHaveClass("rounded-full", color);
});

it.each(["completed", "on_hold"] as const)("reveals the selected %s task", (taskLifecycle) => {
	const task: WorkspaceSession = { id: "done", title: "Finished task", workspaceId: "p", workspaceName: "P", provider: "codex", status: "merged", taskLifecycle, updatedAt: "2026-11-22T00:00:00Z", prs: [] };
	setup({ activeSessionId: task.id, workspaces: [{ id: "p", name: "P", hostId: "b", path: "/p", sessions: [task] }] });
	expect(screen.getByRole("button", { name: `${taskLifecycle === "on_hold" ? "On hold" : "Completed"} (1)` })).toHaveAttribute("aria-expanded", "true");
	expect(screen.getByRole("button", { name: task.title })).toBeVisible();
});

it("keeps artifact navigation quiet unless its exact host and scope are active",()=>{
 setup();
 for(const row of screen.getAllByRole("button",{name:/artifacts (in|on)/i})) {
  expect(row).not.toHaveAttribute("aria-current");
  expect(row).toHaveClass("text-muted-foreground");
 }
 cleanup();
 setup({activeArtifacts:"shared-id",activeHostId:"b",activeSessionId:undefined});
 const selected=screen.getByRole("button",{name:"Artifacts in Project B on Host B"});
 expect(selected).toHaveAttribute("aria-current","page");
 expect(selected).toHaveClass("text-foreground");
 expect(screen.getByRole("button",{name:"Artifacts in Project A on Host A"})).not.toHaveAttribute("aria-current");
 fireEvent.click(selected);
});

const generalWorkspaces = ["a", "b"].map((hostId) => ({
	id: STANDALONE_WORKSPACE_ID, hostId, name: "Sessions", path: "", kind: "standalone" as const,
	sessions: [{ id: "general", hostId, title: `General ${hostId.toUpperCase()}`, workspaceId: STANDALONE_WORKSPACE_ID,
		workspaceName: "Sessions", provider: "codex", status: "idle", updatedAt: "2026-11-22T00:00:00Z", prs: [] } satisfies WorkspaceSession],
}));

it("shows every host with only its own projects, general sessions and creation actions", () => {
	const props = setup();
	props.rerender({ workspaces: [...props.workspaces, ...generalWorkspaces] });
	for (const id of ["A", "B"]) {
		const host = within(screen.getByRole("region", { name: `Host ${id}` }));
		expect(host.getByRole("button", { name: `Project ${id}` })).toBeVisible();
		expect(host.getByRole("button", { name: `General ${id}` })).toBeVisible();
		expect(host.queryByRole("button", { name: `Add project on Host ${id}` })).toBeNull();
		expect(host.queryByRole("button", { name: "Projects" })).toBeNull();
		expect(host.queryByRole("button", { name: `Project ${id === "A" ? "B" : "A"}` })).toBeNull();
		fireEvent.click(host.getByRole("button", { name: `General ${id}` }));
		expect(props.onSession).toHaveBeenLastCalledWith(STANDALONE_WORKSPACE_ID, "general", id.toLowerCase());
		fireEvent.click(host.getByRole("button", { name: `New general session on Host ${id}` }));
		expect(props.onNewSession).toHaveBeenLastCalledWith(STANDALONE_WORKSPACE_ID, id.toLowerCase());
	}
	expect(screen.queryByRole("button", { name: "Choose remote host" })).toBeNull();
});

it("collapses all of a host's children without navigating or changing another host", () => {
	const props = setup();
	props.rerender({ workspaces: [...props.workspaces, ...generalWorkspaces] });
	fireEvent.click(screen.getByRole("button", { name: "Toggle Project B on Host B" }));
	fireEvent.click(screen.getByRole("button", { name: "Toggle Host B" }));
	expect(screen.getByRole("button", { name: "Toggle Host B" })).toHaveAttribute("aria-expanded", "false");
	for (const name of ["Project B", "General B", "New general session on Host B", "Standalone artifacts on Host B"]) {
		expect(screen.queryByRole("button", { name })).toBeNull();
	}
	expect(screen.getByRole("button", { name: "Host B" })).toBeVisible();
	expect(screen.getByRole("button", { name: "Agent A" })).toBeVisible();
	expect(screen.getByRole("button", { name: "General A" })).toBeVisible();
	expect(props.onSelectHost).not.toHaveBeenCalled();
	fireEvent.click(screen.getByRole("button", { name: "Toggle Host B" }));
	expect(screen.getByRole("button", { name: "Project B" })).toBeVisible();
	expect(screen.getByRole("button", { name: "General B" })).toBeVisible();
	expect(screen.queryByRole("button", { name: "Agent B" })).toBeNull();
});

it("keeps projects directly under the host when Sessions is collapsed", () => {
	setup();
	const host = within(screen.getByRole("region", { name: "Host B" }));
	const sessions = host.getByRole("region", { name: "Sessions on Host B" });
	const project = host.getByRole("button", { name: "Project B" });
	expect(project.closest('[data-sidebar="menu"]')?.parentElement).toBe(sessions.parentElement);
	fireEvent.click(within(sessions).getByRole("button", { name: "Sessions" }));
	expect(project).toBeVisible();
	expect(host.getByRole("button", { name: "Agent B" })).toBeVisible();
	expect(host.queryByRole("button", { name: "Standalone artifacts on Host B" })).toBeNull();
	expect(screen.getByRole("button", { name: "Standalone artifacts on Host A" })).toBeVisible();
});

it("nests standalone artifacts with general sessions under the Sessions disclosure", () => {
	const props = setup({ onArtifacts: vi.fn() });
	props.rerender({ workspaces: [...props.workspaces, ...generalWorkspaces] });
	const sessions = within(screen.getByRole("region", { name: "Sessions on Host B" }));
	const artifacts = sessions.getByRole("button", { name: "Standalone artifacts on Host B" });
	expect(sessions.getByRole("button", { name: "General B" }).closest('[data-sidebar="menu"]')).toBe(artifacts.closest('[data-sidebar="menu"]'));
	fireEvent.click(artifacts);
	expect(props.onArtifacts).toHaveBeenCalledWith(STANDALONE_WORKSPACE_ID, "b");
	fireEvent.click(sessions.getByRole("button", { name: "Sessions" }));
	expect(artifacts).not.toBeVisible();
	expect(sessions.queryByRole("button", { name: "General B" })).toBeNull();
	expect(screen.getByRole("button", { name: "Artifacts in Project B on Host B" })).toBeVisible();
	fireEvent.click(sessions.getByRole("button", { name: "Sessions" }));
	expect(artifacts).toBeVisible();
});

it("restores collapsed hosts and nested menus after remounting on the same route", () => {
	setup();
	fireEvent.click(within(screen.getByRole("region", { name: "Sessions on Host A" })).getByRole("button", { name: "Sessions" }));
	fireEvent.click(screen.getByRole("button", { name: "Toggle Project B on Host B" }));
	fireEvent.click(screen.getByRole("button", { name: "Toggle Host B" }));
	cleanup();
	setup();
	expect(screen.getByRole("button", { name: "Toggle Host B" })).toHaveAttribute("aria-expanded", "false");
	expect(screen.queryByRole("button", { name: "Standalone artifacts on Host A" })).toBeNull();
	expect(screen.getByRole("button", { name: "Project A" })).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: "Toggle Host B" }));
	expect(screen.getByRole("button", { name: "Project B" })).toBeVisible();
	expect(screen.queryByRole("button", { name: "Agent B" })).toBeNull();
	fireEvent.click(screen.getByRole("button", { name: "Toggle Project B on Host B" }));
	cleanup();
	setup();
	expect(screen.getByRole("button", { name: "Agent B" })).toBeVisible();
});

it("preserves saved collapse when the initial route's workspace loads later", () => {
	const props = setup();
	fireEvent.click(screen.getByRole("button", { name: "Toggle Host B" }));
	const workspaces = props.workspaces;
	cleanup();
	const loading = setup({ workspaces: [] });
	loading.rerender({ workspaces });
	expect(screen.getByRole("button", { name: "Toggle Host B" })).toHaveAttribute("aria-expanded", "false");
	expect(screen.queryByRole("button", { name: "Agent B" })).toBeNull();
});

it.each(["not JSON", "{}", "null", '[false,42]'])("ignores invalid saved collapse preferences: %s", (saved) => {
	localStorage.setItem("ao.thin.sidebar.collapsed.v1", saved);
	setup();
	expect(screen.getByRole("button", { name: "Agent B" })).toBeVisible();
});

it("keeps collapse usable when preference storage is unavailable", () => {
	vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => { throw new Error("Storage unavailable"); });
	vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("Storage unavailable"); });
	setup();
	fireEvent.click(screen.getByRole("button", { name: "Toggle Host B" }));
	expect(screen.queryByRole("button", { name: "Project B" })).toBeNull();
	fireEvent.click(screen.getByRole("button", { name: "Toggle Host B" }));
	expect(screen.getByRole("button", { name: "Project B" })).toBeVisible();
});

it("temporarily reveals search matches in collapsed hosts and restores their expansion choices", () => {
	setup();
	fireEvent.click(screen.getByRole("button", { name: "Toggle Project A on Host A" }));
	fireEvent.click(screen.getByRole("button", { name: "Toggle Host A" }));
	fireEvent.click(screen.getByRole("button", { name: "Search" }));
	const search = screen.getByRole("textbox", { name: "Search projects and sessions" });
	fireEvent.change(search, { target: { value: "agent a" } });
	expect(screen.getByRole("button", { name: "Agent A" })).toBeVisible();
	expect(screen.getByRole("button", { name: "Host B" })).toBeVisible();
	fireEvent.keyDown(search, { key: "Escape" });
	expect(screen.queryByRole("button", { name: "Project A" })).toBeNull();
	fireEvent.click(screen.getByRole("button", { name: "Toggle Host A" }));
	expect(screen.getByRole("button", { name: "Project A" })).toBeVisible();
	expect(screen.queryByRole("button", { name: "Agent A" })).toBeNull();
});

it("reveals a newly navigated session's host and project, but respects collapse during refresh", () => {
	const props = setup();
	fireEvent.click(screen.getByRole("button", { name: "Toggle Project A on Host A" }));
	fireEvent.click(screen.getByRole("button", { name: "Toggle Host A" }));
	props.rerender({ activeHostId: "a", activeProjectId: "shared-id" });
	expect(screen.getByRole("button", { name: "Agent A" })).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: "Toggle Host A" }));
	props.rerender({ activeHostId: "a", activeProjectId: "shared-id", workspaces: structuredClone(props.workspaces) });
	expect(screen.queryByRole("button", { name: "Agent A" })).toBeNull();
});

it("retains offline cached rows and shows retry while hiding rejected-host rows", () => {
	const props = setup({ hosts: [
		{ hostId: "a", label: "Host A", url: "https://a.test", status: "offline" },
		{ hostId: "b", label: "Host B", url: "https://b.test", status: "offline", failureReason: "unauthorized" },
	] });
	expect(screen.getByRole("button", { name: "Project A" })).toBeVisible();
	expect(screen.queryByRole("button", { name: "Project B" })).toBeNull();
	expect(screen.getByText("Password rejected · Retry")).toBeVisible();
	expect(screen.getByRole("button", { name: "New general session on Host A" })).toBeDisabled();
	fireEvent.click(screen.getByRole("button", { name: "Retry Host A" }));
	expect(props.onRetry).toHaveBeenCalledOnce();
	fireEvent.click(screen.getByRole("button", { name: "Host B" }));
	expect(props.onSelectHost).toHaveBeenCalledWith("b");
});

it("keeps Settings available without saved hosts", () => {
	const props = setup({ hosts: [], workspaces: [], settingsOpen: true });
	const settings = screen.getByRole("button", { name: "Settings" });
	expect(settings).toHaveAttribute("data-active", "true");
	fireEvent.click(settings);
	expect(props.onSettings).toHaveBeenCalledOnce();
	expect(screen.queryByRole("button", { name: "Appearance" })).toBeNull();
});

it("ignores the removed Projects disclosure's saved collapsed state", () => {
	localStorage.setItem("ao.thin.sidebar.collapsed.v1", JSON.stringify(["projects:a", "projects:b"]));
	setup();
	expect(screen.getByRole("button", { name: "Project A" })).toBeVisible();
	expect(screen.getByRole("button", { name: "Project B" })).toBeVisible();
});

it("opens New project on the menu's host even when it is collapsed and another host is selected", async () => {
	const props = setup();
	fireEvent.click(screen.getByRole("button", { name: "Toggle Host A" }));
	fireEvent.keyDown(screen.getByRole("button", { name: "Host settings for Host A" }), { key: "Enter" });
	fireEvent.click(await screen.findByRole("menuitem", { name: "New project" }));
	expect(props.onCreateProject).toHaveBeenCalledExactlyOnceWith("a");
	expect(props.onSelectHost).not.toHaveBeenCalled();
});

it("offers Add project after Sessions only for hosts with no projects", () => {
	const props = setup({ workspaces: generalWorkspaces });
	for (const id of ["A", "B"]) {
		const host = within(screen.getByRole("region", { name: `Host ${id}` }));
		const add = host.getByRole("button", { name: `Add project on Host ${id}` });
		expect(add).toHaveTextContent("Add project");
		expect(host.getByRole("region", { name: `Sessions on Host ${id}` }).compareDocumentPosition(add) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
		fireEvent.click(add);
		expect(props.onCreateProject).toHaveBeenLastCalledWith(id.toLowerCase());
	}
	fireEvent.click(screen.getByRole("button", { name: "Toggle Host A" }));
	expect(screen.queryByRole("button", { name: "Add project on Host A" })).toBeNull();
	props.rerender({ workspaces: [...generalWorkspaces, { id: "new", hostId: "b", name: "New project", path: "/new", sessions: [] }] });
	expect(screen.queryByRole("button", { name: "Add project on Host B" })).toBeNull();
});

it("does not show Add project when search hides a host's existing projects", () => {
	setup();
	fireEvent.click(screen.getByRole("button", { name: "Search" }));
	fireEvent.change(screen.getByRole("textbox", { name: "Search projects and sessions" }), { target: { value: "no match" } });
	expect(screen.queryByRole("button", { name: /Add project on/ })).toBeNull();
	expect(screen.getAllByText("No matching projects or sessions")).toHaveLength(2);
});

it.each(["offline", "connecting"] as const)("disables both project creation entry points on a %s host", async (status) => {
	const props = setup({ workspaces: [], hosts: [{ hostId: "a", label: "Host A", url: "https://a.test", status }] });
	const add = screen.getByRole("button", { name: "Add project on Host A" });
	expect(add).toBeDisabled();
	fireEvent.click(add);
	fireEvent.keyDown(screen.getByRole("button", { name: "Host settings for Host A" }), { key: "Enter" });
	const menuitem = await screen.findByRole("menuitem", { name: "New project" });
	expect(menuitem).toHaveAttribute("aria-disabled", "true");
	fireEvent.click(menuitem);
	expect(props.onCreateProject).not.toHaveBeenCalled();
});

it("disables both creation entry points while project setup is pending and restores them after settling", async () => {
	const props = setup({ workspaces: [] });
	const add = screen.getByRole("button", { name: "Add project on Host B" });
	expect(add).toBeEnabled();
	act(() => useUiStore.getState().setProjectCreationPending(true));
	expect(add).toBeDisabled();
	fireEvent.click(add);
	fireEvent.keyDown(screen.getByRole("button", { name: "Host settings for Host B" }), { key: "Enter" });
	const create = await screen.findByRole("menuitem", { name: "New project" });
	expect(create).toHaveAttribute("aria-disabled", "true");
	fireEvent.click(create);
	expect(props.onCreateProject).not.toHaveBeenCalled();
	act(() => useUiStore.getState().setProjectCreationPending(false));
	expect(add).toBeEnabled();
	expect(create).not.toHaveAttribute("aria-disabled");
	fireEvent.click(create);
	expect(props.onCreateProject).toHaveBeenCalledExactlyOnceWith("b");
});

it("opens a host-scoped completed task menu without expanding the group, including during search", async () => {
	const done = (hostId: string): WorkspaceSession => ({ id: "done", title: "Finished task", workspaceId: "shared-id", workspaceName: "Project", hostId, provider: "codex", status: "merged", taskLifecycle: "completed", updatedAt: "2026-11-29T00:00:00Z", prs: [] });
	const props = setup({ workspaces: ["a", "b"].map((hostId) => ({ id: "shared-id", name: "Project", hostId, path: "/p", sessions: [done(hostId)] })) });
	const user = userEvent.setup();
	await user.click(screen.getByRole("button", { name: "Completed task actions in Project on Host B" }));
	expect(screen.queryByRole("button", { name: "Finished task" })).not.toBeInTheDocument();
	await user.click(screen.getByRole("menuitem", { name: "Archive all completed tasks" }));
	expect(props.onArchiveCompleted).toHaveBeenCalledExactlyOnceWith("shared-id", "b");
	await user.click(screen.getByRole("button", { name: "Search" }));
	await user.type(screen.getByRole("textbox", { name: "Search projects and sessions" }), "Finished task");
	await user.click(screen.getByRole("button", { name: "Completed task actions in Project on Host A" }));
	await user.click(screen.getByRole("menuitem", { name: "Archive all completed tasks" }));
	expect(props.onArchiveCompleted).toHaveBeenLastCalledWith("shared-id", "a");
});

it("disables archiving completed tasks on an offline host", async () => {
	setup({ hosts: [{ hostId: "b", label: "Host B", url: "https://b.test", status: "offline" }], workspaces: [{ id: "p", name: "P", hostId: "b", path: "/p", sessions: [{ id: "done", title: "Done", workspaceId: "p", workspaceName: "P", provider: "codex", status: "merged", taskLifecycle: "completed", updatedAt: "", prs: [] }] }] });
	await userEvent.click(screen.getByRole("button", { name: "Completed task actions in P on Host B" }));
	expect(screen.getByRole("menuitem", { name: "Archive all completed tasks" })).toHaveAttribute("aria-disabled", "true");
});

it("keeps held general sessions in their own collapsed section", () => {
 const workspace = generalWorkspaces[1]!;
 const held = { ...workspace.sessions[0]!, taskLifecycle: "on_hold" as const };
 setup({ activeSessionId: undefined, workspaces: [{ ...workspace, sessions: [held] }] });
 expect(screen.getByRole("button", { name: "On hold (1)" })).toHaveAttribute("aria-expanded", "false");
 expect(screen.queryByRole("button", { name: held.title })).toBeNull();
 fireEvent.click(screen.getByRole("button", { name: "Search" }));
 fireEvent.change(screen.getByRole("textbox", { name: "Search projects and sessions" }), { target: { value: held.title } });
 expect(screen.getByRole("button", { name: held.title })).toBeVisible();
});

function forkSession(id: string, source?: string, lifecycle: WorkspaceSession["taskLifecycle"] = "open"): WorkspaceSession {
	return { id, title: id, forkSourceSessionId: source, taskLifecycle: lifecycle,
		workspaceId: "p", workspaceName: "Project", provider: "codex", prs: [], status: "idle", updatedAt: "2026-12-01T00:00:00Z" };
}

it.each(["p", STANDALONE_WORKSPACE_ID])("visually nests fork chains in %s and preserves independent navigation", (projectId) => {
	const props = setup({ workspaces: [{ id: projectId, hostId: "a", name: "Project", path: "", sessions: [
		forkSession("nested", "fork"), forkSession("fork", "original"), forkSession("original"), forkSession("unrelated"),
	] }], activeHostId: "a", activeSessionId: "nested" });
	const original = screen.getByRole("button", { name: "original" });
	const fork = screen.getByRole("button", { name: "fork" });
	const nested = screen.getByRole("button", { name: "nested" });
	expect(original.closest("li")).toContainElement(fork);
	expect(fork.closest("li")).toContainElement(nested);
	expect(original.closest("li")).not.toContainElement(screen.getByRole("button", { name: "unrelated" }));
	expect(nested).toHaveAttribute("aria-current", "page");
	expect(original).not.toHaveAttribute("aria-current");
	fireEvent.click(fork);
	expect(props.onSession).toHaveBeenLastCalledWith(projectId, "fork", "a");
});

it("keeps forks visible when originals are missing, archived, or in another lifecycle section", () => {
	setup({ workspaces: [{ id: "p", hostId: "a", name: "Project", path: "", sessions: [
		forkSession("orphan", "missing"), { ...forkSession("archived"), isTerminated: true }, forkSession("live fork", "archived"),
		forkSession("completed original", undefined, "completed"), forkSession("active fork", "completed original"),
		forkSession("held fork", "active fork", "on_hold"), forkSession("completed fork", "completed original", "completed"),
	] }] });
	for (const name of ["orphan", "live fork", "active fork"]) expect(screen.getByRole("button", { name })).toBeVisible();
	expect(screen.queryByRole("button", { name: "archived" })).not.toBeInTheDocument();
	fireEvent.click(screen.getByRole("button", { name: "Completed (2)" }));
	expect(screen.getByRole("button", { name: "completed original" }).closest("li")).toContainElement(screen.getByRole("button", { name: "completed fork" }));
	fireEvent.click(screen.getByRole("button", { name: "On hold (1)" }));
	expect(screen.getByRole("button", { name: "held fork" })).toBeVisible();
});

it("keeps matching forks visible during search and never attaches to another host's original", () => {
	setup({ workspaces: [
		{ id: "p", hostId: "a", name: "Project", path: "", sessions: [forkSession("original"), forkSession("fork result", "original")] },
		{ id: "p", hostId: "b", name: "Project", path: "", sessions: [forkSession("remote fork", "original")] },
	] });
	const original = screen.getByRole("button", { name: "original" });
	expect(original.closest("li")).not.toContainElement(screen.getByRole("button", { name: "remote fork" }));
	fireEvent.click(screen.getByRole("button", { name: /search/i }));
	fireEvent.change(screen.getByRole("textbox"), { target: { value: "fork result" } });
	expect(screen.getByRole("button", { name: "fork result" })).toBeVisible();
	expect(screen.queryByRole("button", { name: "original" })).not.toBeInTheDocument();
});

it("does not lose sessions with cyclic or self-referencing ancestry", () => {
	setup({ workspaces: [{ id: "p", hostId: "a", name: "Project", path: "", sessions: [
		forkSession("a", "b"), forkSession("b", "a"), forkSession("self", "self"),
	] }] });
	for (const name of ["a", "b", "self"]) expect(screen.getAllByRole("button", { name })).toHaveLength(1);
});

// The summary belongs to the host-qualified task, not the selected agent tab.
it.each([false, true])("spins for a task agent with standalone=%s and stops when it idles", (standalone) => {
	const props = setup();
	const workspaces = props.workspaces.map((workspace) => ({
		...workspace,
		...(standalone ? { id: STANDALONE_WORKSPACE_ID, kind: "standalone" as const } : {}),
		sessions: workspace.sessions.map((session) => ({ ...session, hasActiveTaskAgent: workspace.hostId === "a" })),
	}));
	props.rerender({ workspaces });
	const spinner = (name: string) => screen.getByRole("button", { name }).querySelector("[data-session-spinner]");
	expect(spinner("Agent A")).toBeInTheDocument();
	expect(spinner("Agent B")).not.toBeInTheDocument();
	fireEvent.click(screen.getByRole("button", { name: "Search" }));
	fireEvent.change(screen.getByRole("textbox", { name: "Search projects and sessions" }), { target: { value: "Agent A" } });
	expect(spinner("Agent A")).toBeInTheDocument();
	props.rerender({ workspaces: workspaces.map((workspace) => ({ ...workspace, sessions: workspace.sessions.map((session) => ({ ...session, hasActiveTaskAgent: false })) })) });
	expect(spinner("Agent A")).not.toBeInTheDocument();
	expect(screen.getByRole("button", { name: "Agent A" }).querySelector("[data-session-status]")).toHaveClass("rounded-full");
});

it.each([
	{ activity: { state: "active", lastActivityAt: "" } },
	{ provisionState: "provisioning" },
] satisfies Partial<WorkspaceSession>[])("spins for the lead’s own activity: %j", (extra) => {
	const props = setup();
	props.rerender({ workspaces: props.workspaces.map((workspace) => ({ ...workspace, sessions: workspace.sessions.map((session) => ({ ...session, ...extra })) })) });
	expect(screen.getByRole("button", { name: "Agent A" }).querySelector("[data-session-spinner]")).toBeInTheDocument();
});

const csv = (id: string, extra: Partial<WorkspaceSession> = {}): WorkspaceSession => ({
	...forkSession(id), taskGroupId: "csv", ...extra,
});
const groupProject = (hostId: string, sessions: WorkspaceSession[]) => ({
	id: "p", hostId, name: "Project", path: "", sessions,
});
const groupList = (name: string) => [
	{ id: "csv", name, projectId: "p", revision: 1 },
	{ id: "other", name: "Other feature", projectId: "p", revision: 1 },
];

it("keeps group disclosure, section counts, human attention and board navigation independent", async () => {
	const user = userEvent.setup();
	const props = setup({ workspaces: [], activeSessionId: undefined });
	props.client.setQueryData(["task-groups", "a", "p"], groupList("Export CSV"));
	props.client.setQueryData(["task-group-costs", "a", "p", 0, undefined], new Map([
		["csv", { groupId: "csv", taskCount: 5, reportingTaskCount: 2, reportedCostUsd: 17 }],
	]));
	const workspaces = [groupProject("a", [
		csv("Desktop", { displayStatus: "In review", kanbanColumn: "needs_review" }),
		csv("API", { displayStatus: "Changes requested", kanbanColumn: "validating" }),
		csv("Help text", { taskLifecycle: "on_hold", status: "needs_input" }),
		csv("Format", { taskLifecycle: "completed" }),
		csv("Child", { taskParentId: "API" }), csv("History", { isTerminated: true }),
		forkSession("Login fix"),
	])];
	props.rerender({ workspaces });
	const toggle = screen.getByRole("button", { name: "Toggle Export CSV · Active" });
	const open = screen.getByRole("button", { name: "Open on board · Export CSV · Active (2) · Needs attention (1)" });
	const rows = within(toggle.closest("li")!).getAllByRole("button");
	expect(rows.slice(2).map(node => node.getAttribute("aria-label"))).toEqual(["API", "Desktop"]);
	toggle.focus();
	await user.keyboard(" ");
	expect(toggle).toHaveAttribute("aria-expanded", "false");
	expect(open).toBeVisible();
	expect(screen.queryByRole("button", { name: "API" })).toBeNull();
	expect(screen.getByRole("button", { name: "Login fix" })).toBeVisible();
	expect(props.onProject).not.toHaveBeenCalled();
	await user.tab();
	expect(open).toHaveFocus();
	await user.keyboard("{Enter}");
	expect(props.onProject).toHaveBeenCalledWith("p", "a", "csv");
	for (const section of ["On hold", "Completed"]) {
		await user.click(screen.getByRole("button", { name: section + " (1)" }));
		expect(screen.getByRole("button", { name: "Open on board · Export CSV · " + section + " (1)" })).toBeVisible();
	}
	expect(open).toHaveAccessibleDescription("Group spend · $17");
	expect(screen.getAllByText("$17")).toHaveLength(1);
	expect(screen.getByRole("button", { name: "Help text" })).toBeVisible();
	expect(toggle).toHaveAttribute("aria-expanded", "false");
	expect(screen.queryByRole("button", { name: /^(Child|History)$/ })).toBeNull();
});

it("temporarily reveals group and task matches, then follows the selected task across groups and sections", async () => {
	const props = setup({ workspaces: [], activeSessionId: undefined, activeHostId: "a", activeProjectId: "p" });
	props.client.setQueryData(["task-groups", "a", "p"], groupList("Export CSV"));
	props.client.setQueryData(["task-groups", "b", "p"], groupList("Another host"));
	const projects = (changes: Partial<WorkspaceSession> = {}) => [
		groupProject("a", [
			csv("API", changes), csv("Desktop", { forkSourceSessionId: "API" }),
			csv("Other task", { taskGroupId: "other", forkSourceSessionId: "API" }),
			csv("Held fork", { taskLifecycle: "on_hold", forkSourceSessionId: "API" }),
			forkSession("Ungrouped fork", "API"),
		]),
		groupProject("b", [csv("Remote")]),
	];
	const workspaces = projects();
	props.rerender({ workspaces });
	const row = (name: string) => screen.getByRole("button", { name });
	expect(row("API").closest("li")).toContainElement(row("Desktop"));
	expect(row("API").closest("li")).not.toContainElement(row("Other task"));
	for (const name of ["Export CSV", "Other feature"]) fireEvent.click(row(`Toggle ${name} · Active`));
	expect(row("Remote")).toBeVisible();
	expect(row("Ungrouped fork")).toBeVisible();
	const saved = localStorage.getItem("ao.thin.sidebar.collapsed.v1");
	const sidebar = document.querySelector<HTMLElement>('[data-sidebar="content"]')!;
	sidebar.scrollTop = 135;
	fireEvent.click(row("Search"));
	const input = screen.getByRole("textbox");
	fireEvent.change(input, { target: { value: "export csv" } });
	for (const name of ["API", "Desktop", "Held fork"]) expect(row(name)).toBeVisible();
	expect(screen.queryByRole("button", { name: "Remote" })).toBeNull();
	fireEvent.change(input, { target: { value: "desktop" } });
	expect(row("Desktop")).toBeVisible();
	expect(screen.queryByRole("button", { name: "API" })).toBeNull();
	fireEvent.keyDown(input, { key: "Escape" });
	expect(sidebar.scrollTop).toBe(135);
	expect(screen.queryByRole("button", { name: "Desktop" })).toBeNull();
	props.rerender({ workspaces, activeSessionId: "API" });
	expect(row("API")).toHaveAttribute("aria-current", "page");
	const moved = projects({ taskGroupId: "other" });
	props.rerender({ workspaces: moved, activeSessionId: "API" });
	expect(row("Toggle Export CSV · Active")).toHaveAttribute("aria-expanded", "false");
	expect(row("Toggle Other feature · Active").closest("li")).toContainElement(row("API"));
	expect(row("API").closest("li")).toContainElement(row("Other task"));
	props.rerender({ workspaces: projects({ taskLifecycle: "on_hold" }), activeSessionId: "API" });
	expect(row("Toggle Export CSV · On hold").closest("li")).toContainElement(row("API"));
	props.rerender({ workspaces });
	expect(screen.queryByRole("button", { name: "API" })).toBeNull();
	act(() => { props.client.setQueryData(["task-groups", "a", "p"], groupList("Renamed")); });
	expect(await screen.findByRole("button", { name: "Toggle Renamed · Active" })).toHaveAttribute("aria-expanded", "false");
	expect(localStorage.getItem("ao.thin.sidebar.collapsed.v1")).toBe(saved);
});

it("moves the one visible total between Completed and On hold as sections open and close", async () => {
	const user = userEvent.setup();
	const props = setup({ workspaces: [], activeSessionId: undefined });
	props.client.setQueryData(["task-groups", "a", "p"], groupList("Export CSV"));
	props.client.setQueryData(["task-group-costs", "a", "p", 0, undefined], new Map([
		["csv", { groupId: "csv", taskCount: 2, reportingTaskCount: 2, reportedCostUsd: 17 }],
	]));
	props.rerender({ workspaces: [groupProject("a", [
		csv("Help text", { taskLifecycle: "on_hold" }), csv("Format", { taskLifecycle: "completed" }),
	])] });
	const expectTotal = (section: string) => {
		expect(screen.getAllByText("$17")).toHaveLength(1);
		expect(screen.getByRole("button", { name: `Open on board · Export CSV · ${section} (1)` }))
			.toHaveAccessibleDescription("Group spend · $17");
	};
	const held = screen.getByRole("button", { name: "On hold (1)" });
	await user.click(screen.getByRole("button", { name: "Completed (1)" }));
	expectTotal("Completed");
	await user.click(held);
	expectTotal("On hold");
	await user.click(held);
	expectTotal("Completed");
});

it("reveals a linked sandbox without rewriting the user's collapsed hosts", () => {
	localStorage.setItem("ao.thin.sidebar.collapsed.v1", JSON.stringify(["host:b"]));
	setup({activeHostId: undefined, activeSessionId: undefined, revealHost: { id: "b" }});
	expect(screen.getByRole("button", {name: "Toggle Host B"})).toHaveAttribute("aria-expanded", "true");
	expect(screen.getByRole("button", {name: "Project B"})).toBeVisible();
	expect(JSON.parse(localStorage.getItem("ao.thin.sidebar.collapsed.v1")!)).toContain("host:b");
});
