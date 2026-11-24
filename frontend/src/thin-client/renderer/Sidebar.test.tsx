import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { ComponentProps } from "react";
import { SidebarProvider } from "../../renderer/components/ui/sidebar";
import { TooltipProvider } from "../../renderer/components/ui/tooltip";
import type { WorkspaceSession } from "../../renderer/types/workspace";
import { ThinSidebar } from "./Sidebar";

afterEach(cleanup);
function setup(overrides: Partial<ComponentProps<typeof ThinSidebar>> = {}) {
	const hosts = [
		{ hostId: "a", label: "Host A", url: "https://a.test", status: "connected" as const },
		{ hostId: "b", label: "Host B", url: "https://b.test", status: "connected" as const },
	];
	const props: ComponentProps<typeof ThinSidebar> = {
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
		onProject: vi.fn(),
		onSession: vi.fn(),
		onNewSession: vi.fn(),
		onProjectSettings: vi.fn(),
		onArchiveProject: vi.fn(),
		onSessionArchive: vi.fn(),
		onRetry: vi.fn(),
		createProjectAction: null,
		...overrides,
	};
	render(
		<TooltipProvider>
			<SidebarProvider>
				<ThinSidebar {...props} />
			</SidebarProvider>
		</TooltipProvider>,
	);
	return props;
}

it("keeps duplicate project/session ids scoped to the selected remote host", () => {
	const props = setup();
	expect(screen.getByRole("button", { name: "Agent B" })).toHaveAttribute("aria-current", "page");
	expect(screen.getByRole("button", { name: "Agent A" })).not.toHaveAttribute("aria-current");
	fireEvent.click(screen.getByRole("button", { name: "Project B" }));
	expect(props.onProject).toHaveBeenCalledWith("shared-id", "b");
	fireEvent.click(screen.getByRole("button", { name: "Agent B" }));
	expect(props.onSession).toHaveBeenCalledWith("shared-id", "shared-session", "b");
	fireEvent.click(screen.getByRole("button", { name: "New session in Project B on Host B" }));
	expect(props.onNewSession).toHaveBeenCalledWith("shared-id", "b");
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
	expect(screen.getByRole("button", { name: "New session" })).toBeDisabled();
	fireEvent.click(screen.getByRole("button", { name: "Retry Host B" }));
	expect(props.onRetry).toHaveBeenCalledOnce();
});

it("offers only the retained settings and excludes unscoped local projects", () => {
	const props = setup({ workspaces: [{ id: "local", name: "Local project", path: "/local", sessions: [] }] });
	expect(screen.queryByText("Local project")).toBeNull();
	for (const [label, panel] of [
		["Remote hosts", "hosts"],
		["Harnesses", "harnesses"],
		["Project defaults", "defaults"],
		["Appearance", "appearance"],
	]) {
		fireEvent.click(screen.getByRole("button", { name: label }));
		expect(props.onPanel).toHaveBeenLastCalledWith(panel);
	}
	for (const label of [/sign in/i, /cloud/i, /updates/i, /local session/i])
		expect(screen.queryByRole("button", { name: label })).toBeNull();
});

it("puts artifacts, the orchestrator and pinned tasks first and reveals completed tasks on demand or search", () => {
	const task = (id: string, extra: Partial<WorkspaceSession> = {}): WorkspaceSession => ({ id, title: id, workspaceId: "p", workspaceName: "P", provider: "codex", status: "working", kanbanColumn: "building", updatedAt: "2026-11-22T00:00:00Z", prs: [], ...extra });
	setup({ workspaces: [{ id: "p", name: "P", hostId: "b", path: "/p", sessions: [task("Completed task", { status: "exited", scmStatus: "merged", kanbanColumn: "ready" }), task("Ready to merge", { status: "mergeable", kanbanColumn: "ready" }), task("Active task"), task("Pinned task", { isPinned: true }), task("Orchestrator", { kind: "orchestrator", activity: { state: "active", lastActivityAt: "2026-11-24T00:00:00Z" } })] }] });
	expect(screen.queryByRole("button", { name: "Completed task" })).not.toBeInTheDocument();
	expect(screen.getByRole("button", { name: "Ready to merge" })).toBeVisible();
	const rows = screen.getAllByRole("button").map((button) => button.textContent);
	const artifacts = screen.getByRole("button", { name: "Artifacts in P on Host B" });
	expect(Array.from(artifacts.closest("ul")!.querySelectorAll("button")).slice(0, 2).map(row => row.textContent)).toEqual(["Artifacts", "Orchestrator"]);
	const orchestrator = within(artifacts.closest("ul")!).getByRole("button", { name: "Orchestrator" });
	expect(orchestrator.querySelector("[data-orchestrator-icon] img")).toBeInTheDocument();
	expect(orchestrator.querySelector("[data-session-spinner]")).toBeInTheDocument();
	expect(rows.indexOf("Orchestrator")).toBeLessThan(rows.indexOf("Pinned task"));
	expect(rows.indexOf("Pinned task")).toBeLessThan(rows.indexOf("Active task"));
	fireEvent.click(screen.getByRole("button", { name: "Completed (1)" }));
	expect(screen.getByRole("button", { name: "Completed task" })).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: "Completed (1)" }));
	fireEvent.click(screen.getByRole("button", { name: "Search" }));
	fireEvent.change(screen.getByRole("textbox", { name: "Search projects and sessions" }), { target: { value: "Completed task" } });
	expect(screen.getByRole("button", { name: "Completed task" })).toBeVisible();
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
