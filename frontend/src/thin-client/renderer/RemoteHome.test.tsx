import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { RemoteHost } from "../../renderer/lib/remote-hosts";
import { STANDALONE_WORKSPACE_ID, type WorkspaceSession, type WorkspaceSummary } from "../../renderer/types/workspace";
import { RemoteHome, RemoteHomeContext } from "./RemoteHome";

afterEach(cleanup);

const host: RemoteHost = { hostId: "b", label: "Mini", status: "connected", url: "https://b.test" };
function session(title: string, overrides: Partial<WorkspaceSession> = {}): WorkspaceSession {
	return {
		id: title, title, workspaceId: "code", workspaceName: "Code", provider: "codex",
		prs: [], status: "idle", updatedAt: "2026-11-22T00:00:00Z", ...overrides,
	};
}

function setup(workspaces: WorkspaceSummary[]) {
	const state = {
		host, workspaces, loaded: true, failed: false,
		onProject: vi.fn(), onSession: vi.fn(), onNewSession: vi.fn(),
		onCreateProject: vi.fn(), onWorkflows: vi.fn(), onRetry: vi.fn(), onManage: vi.fn(),
	};
	const page = (overrides: Partial<typeof state>) => (
		<RemoteHomeContext.Provider value={{ ...state, ...overrides }}><RemoteHome /></RemoteHomeContext.Provider>
	);
	const view = render(page({}));
	return { ...state, update: (overrides: Partial<typeof state>) => view.rerender(page(overrides)) };
}

const project = { hostId: "b", id: "code", name: "Code", path: "/code" };

it("opens boards, tasks and standalone sessions only on the selected host", () => {
	const home = setup([
		{ ...project, hostId: "a", name: "Other", sessions: [session("Other task", { id: "shared" })] },
		{ ...project, sessions: [session("Fix tests", { id: "shared" })] },
		{ ...project, id: STANDALONE_WORKSPACE_ID, kind: "standalone", sessions: [session("Notes")] },
	]);
	expect(screen.queryByText(/Other/)).toBeNull();
	expect(screen.getByText("Projects (1)")).toBeVisible();
	fireEvent.click(screen.getByText("Fix tests"));
	expect(home.onSession).toHaveBeenCalledWith("code", "shared", "b");
	fireEvent.click(screen.getByText("Notes"));
	expect(home.onSession).toHaveBeenCalledWith(STANDALONE_WORKSPACE_ID, "Notes", "b");
	fireEvent.click(screen.getByRole("button", { name: "Open board for Code" }));
	expect(home.onProject).toHaveBeenCalledWith("code", "b");
	fireEvent.click(screen.getByRole("button", { name: "New task in Code" }));
	expect(home.onNewSession).toHaveBeenCalledWith("code", "b");
	home.update({ host: { ...host, hostId: "a" } });
	expect(screen.getByText("Other task")).toBeVisible();
	expect(screen.queryByText("Fix tests")).toBeNull();
});

it("offers one workflow library shortcut only when the selected host has projects", () => {
	const home = setup([]);
	const shortcut = () => screen.queryByRole("button", { name: /Explore workflows/ });
	expect(shortcut()).toBeNull();
	const other = { ...project, hostId: "a", sessions: [] };
	const general = { ...project, id: STANDALONE_WORKSPACE_ID, sessions: [session("Notes")] };
	home.update({ workspaces: [other, general] });
	expect(screen.getByText("Notes")).toBeVisible();
	expect(shortcut()).toBeNull();

	const first = { ...project, sessions: [] };
	home.update({ workspaces: [other, general, first] });
	fireEvent.click(screen.getByRole("button", { name: /Explore workflows/ }));
	expect(home.onWorkflows).toHaveBeenCalledWith("b");
	home.update({ workspaces: [other, first, { ...first, id: "docs", name: "Docs" }] });
	expect(shortcut()).toBeVisible();
});

it("separates actionable sessions once, orders the rest by activity and hides archived and child agents", () => {
	setup([{ ...project, sessions: [
		session("Older"), session("Question", { status: "needs_input" }),
		session("Newest", { activity: { state: "active", lastActivityAt: "2026-11-23T00:00:00Z" } }),
		session("Paused", { status: "needs_input", taskLifecycle: "on_hold" }),
		session("Delegating", { status: "needs_input", hasActiveTaskAgent: true }),
		session("Checking", { displayStatus: "CI failing", statusReadiness: "checking" }),
		session("Archived", { kanbanColumn: "archive" }), session("Child", { taskParentId: "Older" }),
	] }]);
	expect(screen.getByText("Needs attention (1)")).toBeVisible();
	expect(screen.getByText("Question")).toBeVisible();
	expect(screen.queryByText(/Archived|Child/)).toBeNull();
	expect(screen.getAllByRole("button", { name: /Newest|Older/ })[0]).toHaveTextContent("Newest");
	expect(screen.getAllByText("Working")).toHaveLength(2);
});

it("offers setup only once the host data loads and keeps recovery actions available", () => {
	const home = setup([]);
	fireEvent.click(screen.getByText("New session"));
	expect(home.onNewSession).toHaveBeenCalledWith(STANDALONE_WORKSPACE_ID, "b");
	fireEvent.click(screen.getByText("Add project"));
	expect(home.onCreateProject).toHaveBeenCalledWith("b");
	home.update({ loaded: false });
	expect(screen.queryByText("Add project")).toBeNull();
	home.update({ failed: true });
	fireEvent.click(screen.getByText("Retry"));
	expect(home.onRetry).toHaveBeenCalledOnce();
	home.update({
		host: { ...host, status: "offline", failureReason: "unauthorized" },
		workspaces: [{ ...project, sessions: [session("Cached task")] }],
	});
	expect(screen.getByText("Password rejected")).toBeVisible();
	expect(screen.queryByText("Cached task")).toBeNull();
	expect(screen.queryByText("New session")).toBeNull();
	fireEvent.click(screen.getByText("Manage hosts"));
	expect(home.onManage).toHaveBeenCalledWith("b");
});

it("keeps the recent list short until expanded and resets it when switching hosts", () => {
	const sessions = Array.from({ length: 10 }, (_, index) => session(`Task ${index}`));
	const home = setup([{ ...project, sessions }, { ...project, hostId: "a", sessions }]);
	expect(screen.queryByText("Task 9")).toBeNull();
	fireEvent.click(screen.getByText("Show more sessions"));
	expect(screen.getByText("Task 9")).toBeVisible();
	home.update({ host: { ...host, hostId: "a" } });
	expect(screen.queryByText("Task 9")).toBeNull();
});
