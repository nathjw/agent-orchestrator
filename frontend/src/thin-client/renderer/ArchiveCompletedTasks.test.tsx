import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useState, useSyncExternalStore } from "react";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { remoteSessionsQueryKey, remoteWorkspaceQueryKey } from "../../renderer/hooks/useWorkspaceQuery";
import { useUiStore } from "../../renderer/stores/ui-store";
import type { WorkspaceSession, WorkspaceSummary } from "../../renderer/types/workspace";
import { ArchiveCompletedTasks } from "./ArchiveCompletedTasks";

const mocks = vi.hoisted(() => ({ post: vi.fn(), get: vi.fn(), detailGet: vi.fn() }));
vi.mock("../../renderer/lib/host-clients", () => ({
	clientForHost: (hostId: string) => ({ POST: (...args: unknown[]) => mocks.post(hostId, ...args),
		GET: (path: string, ...args: unknown[]) => (path.endsWith("/task-agents") ? mocks.get : mocks.detailGet)(hostId, path, ...args) }),
}));

const task = (id: string, extra: Partial<WorkspaceSession> = {}): WorkspaceSession => ({
	id, title: id, workspaceId: "project", workspaceName: "Project", hostId: "host-b",
	provider: "codex", status: "merged", statusReadiness: "ready", activity: { state: "idle", lastActivityAt: "" },
	updatedAt: "2026-11-29T00:00:00Z", prs: [], ...extra,
});
const workspace: WorkspaceSummary = {
	id: "project", name: "Project", hostId: "host-b", path: "/project", sessions: [
		task("a-completed"), task("b-completed", { status: "exited", scmStatus: "merged", activity: { state: "exited", lastActivityAt: "" } }),
		task("c-completed"), task("active", { status: "working" }),
		task("merged-but-working", { activity: { state: "active", lastActivityAt: "" } }),
		task("merged-needs-input", { activity: { state: "waiting_input", lastActivityAt: "" } }),
		task("merged-blocked", { activity: { state: "blocked", lastActivityAt: "" } }),
		task("merged-unknown", { status: "unknown", scmStatus: "merged", activity: { state: "unknown", lastActivityAt: "" } }),
		task("merged-checking", { status: "unknown", scmStatus: "merged", statusReadiness: "checking", activity: undefined }),
		task("merged-unavailable", { status: "unknown", scmStatus: "merged", statusReadiness: "unavailable", activity: undefined }),
		task("orchestrator", { kind: "orchestrator" }), task("archived", { isTerminated: true }),
	],
};

beforeEach(() => {
	mocks.post.mockReset().mockResolvedValue({ data: { ok: true } });
	mocks.get.mockReset().mockResolvedValue({ data: { agents: [] } });
	mocks.detailGet.mockReset();
});
afterEach(() => { cleanup(); useUiStore.getState().clearGlobalToast(); });

function setup(connected = true, sessions = workspace.sessions, options: { cached?: WorkspaceSummary[]; sidebar?: WorkspaceSummary[]; server?: WorkspaceSummary[] } = {}) {
	const cache = new QueryClient({ defaultOptions: { mutations: { retry: false }, queries: { retry: false } } });
	const key = remoteWorkspaceQueryKey("host-b");
	const otherProject = { ...workspace, id: "other-project", sessions: [task("other-project-task", { workspaceId: "other-project" })] };
	cache.setQueryData(key, options.cached ?? [{ ...workspace, sessions }, otherProject]);
	cache.setQueryData(remoteWorkspaceQueryKey("host-a"), [{ ...workspace, hostId: "host-a", sessions: workspace.sessions.map((session) => ({ ...session, hostId: "host-a" })) }]);
	const close = vi.fn();
	mocks.detailGet.mockImplementation(async (hostId, path) => {
		const items = options.server ?? cache.getQueryData<WorkspaceSummary[]>(remoteWorkspaceQueryKey(hostId)) ?? [];
		if (path === "/api/v1/projects") return { data: { projects: items.map((item) => ({ id: item.id, name: item.name, path: item.path, kind: "single_repo" })) } };
		return { data: { sessions: items.flatMap((item) => item.sessions.filter((session) => session.hostId === hostId && !session.taskParentId).map((session) => ({
			...session, projectId: session.workspaceId, displayName: session.title, harness: session.provider, kind: session.kind ?? "worker",
		}))) } };
	});
	function Harness({ connected }: { connected: boolean }) {
		const data = useSyncExternalStore((notify) => cache.getQueryCache().subscribe(notify), () => cache.getQueryData<WorkspaceSummary[]>(key));
		const [open, setOpen] = useState(true);
		return open ? <ArchiveCompletedTasks workspace={(options.sidebar ?? data)?.find((item) => item.id === "project")}
			hostId="host-b" hostLabel="Host B" connected={connected} onClose={() => { close(); setOpen(false); }} /> : null;
	}
	const view = render(<QueryClientProvider client={cache}><Harness connected={connected} /></QueryClientProvider>);
	return { cache, key, close, rerender: (connected: boolean) => view.rerender(<QueryClientProvider client={cache}><Harness connected={connected} /></QueryClientProvider>) };
}

async function confirmArchive() {
	const button = screen.getByRole("button", { name: "Archive all completed tasks" });
	await waitFor(() => expect(button).toBeEnabled());
	await userEvent.click(button);
}

async function verified() {
	await waitFor(() => expect(screen.queryByText("Checking task activity and additional agents…")).not.toBeInTheDocument());
}

it("confirms the eligible project count and allows cancellation without archiving", async () => {
	const { close } = setup();
	expect(await screen.findByText(/Archive 3 completed tasks in/)).toHaveTextContent("Project on Host B");
	expect(screen.getByText(/Task history and artifacts are kept/)).toBeVisible();
	expect(screen.getByText("Tasks that are active or cannot be verified as completed are kept.")).toBeVisible();
	await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
	expect(close).toHaveBeenCalledOnce();
	expect(mocks.post).not.toHaveBeenCalled();
});

it("archives only completed workers in the selected project and host, keeping artifacts", async () => {
	const { cache, key, close } = setup();
	await confirmArchive();
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(mocks.post.mock.calls).toEqual(["a-completed", "b-completed", "c-completed"].map((sessionId) => [
		"host-b", "/api/v1/sessions/{sessionId}/archive-completed", { params: { path: { sessionId } }, body: { projectId: "project" } },
	]));
	const [project, other] = cache.getQueryData<WorkspaceSummary[]>(key)!;
	expect(project.sessions.filter((session) => session.isTerminated).map((session) => session.id)).toEqual(["a-completed", "b-completed", "c-completed", "archived"]);
	expect(other.sessions[0].isTerminated).toBeUndefined();
	expect(cache.getQueryData<WorkspaceSummary[]>(remoteWorkspaceQueryKey("host-a"))?.[0].sessions[0].isTerminated).toBeUndefined();
	expect(useUiStore.getState().globalToast?.title).toBe("Archived 3 completed tasks");
	expect(mocks.get.mock.calls.map(([host, path, options]) => [host, path, options.params.path.sessionId])).toEqual(["a-completed", "b-completed", "c-completed", "a-completed", "b-completed", "c-completed"].map((sessionId) => [
		"host-b", "/api/v1/sessions/{sessionId}/task-agents", sessionId,
	]));
});

it("continues after a failure and retries only the remaining task", async () => {
	mocks.post.mockImplementation(async (_host, _path, options) => options.params.path.sessionId === "b-completed"
		? { error: { message: "Archive refused" }, response: { status: 409 } }
		: { data: { ok: true } });
	const { close } = setup();
	await confirmArchive();
	expect(await screen.findByRole("alert")).toHaveTextContent("2 of 3 tasks archived. Could not archive 1: b-completed");
	expect(close).not.toHaveBeenCalled();
	expect(mocks.post).toHaveBeenCalledTimes(3);
	expect(await screen.findByText(/Archive 1 completed task in/)).toBeVisible();
	mocks.post.mockResolvedValue({ data: { ok: true } });
	await userEvent.click(screen.getByRole("button", { name: "Retry remaining tasks" }));
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(mocks.post).toHaveBeenCalledTimes(4);
	expect(mocks.post.mock.lastCall?.[2].params.path.sessionId).toBe("b-completed");
});

it("keeps one batch running and displays progress until the sequential requests finish", async () => {
	let finishFirst!: () => void;
	mocks.post.mockImplementationOnce(() => new Promise((resolve) => { finishFirst = () => resolve({ data: { ok: true } }); }));
	const { close } = setup();
	const confirm = screen.getByRole("button", { name: "Archive all completed tasks" });
	await waitFor(() => expect(confirm).toBeEnabled());
	fireEvent.click(confirm);
	fireEvent.click(confirm);
	await waitFor(() => expect(mocks.post).toHaveBeenCalledTimes(1));
	expect(screen.getByRole("button", { name: "Archiving 0 of 3…" })).toBeDisabled();
	expect(screen.getByRole("button", { name: "Cancel" })).toBeDisabled();
	fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
	expect(close).not.toHaveBeenCalled();
	await act(async () => finishFirst());
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(mocks.post).toHaveBeenCalledTimes(3);
});

it("requires a connected owning host and completed tasks at confirmation time", async () => {
	const { cache, key, rerender } = setup(false);
	expect(screen.getByRole("button", { name: "Archive all completed tasks" })).toBeDisabled();
	expect(screen.getByRole("alert")).toHaveTextContent("Connect to this host");
	rerender(true);
	await waitFor(() => expect(screen.getByRole("button", { name: "Archive all completed tasks" })).toBeEnabled());
	act(() => cache.setQueryData(key, [{ ...workspace, sessions: [task("working", { status: "working" })] }]));
	await waitFor(() => expect(screen.getByRole("button", { name: "Archive all completed tasks" })).toBeDisabled());
	expect(mocks.post).not.toHaveBeenCalled();
});

it.each([
	["checking", { statusReadiness: "checking", activity: undefined }],
	["unavailable", { statusReadiness: "unavailable", activity: undefined }],
	["unknown activity", { activity: { state: "unknown", lastActivityAt: "" } }],
	["missing activity", { activity: undefined }],
	["checking with stale idle activity", { statusReadiness: "checking" }],
	["unavailable with stale exited activity", { statusReadiness: "unavailable", activity: { state: "exited", lastActivityAt: "" } }],
	["missing readiness", { statusReadiness: undefined }],
] satisfies [string, Partial<WorkspaceSession>][])("keeps merged tasks with %s out of bulk archive", async (_label, extra) => {
	const sessions = [task("uncertain", { status: "unknown", scmStatus: "merged", ...extra })];
	setup(true, sessions, { sidebar: [{ ...workspace, sessions }] });
	await verified();
	expect(screen.getByText(/Archive 0 completed tasks in/)).toBeVisible();
	expect(screen.getByText("Tasks that are active or cannot be verified as completed are kept.")).toBeVisible();
	const confirm = screen.getByRole("button", { name: "Archive all completed tasks" });
	expect(confirm).toBeDisabled();
	await userEvent.click(confirm);
	expect(mocks.post).not.toHaveBeenCalled();
});

async function startDelayedBatch() {
	let finishFirst!: () => void;
	mocks.post.mockImplementationOnce(() => new Promise((resolve) => { finishFirst = () => resolve({ data: { ok: true } }); }));
	const view = setup(true, [task("a-completed"), task("b-completed")]);
	await waitFor(() => expect(screen.getByRole("button", { name: "Archive all completed tasks" })).toBeEnabled());
	fireEvent.click(screen.getByRole("button", { name: "Archive all completed tasks" }));
	await waitFor(() => expect(mocks.post).toHaveBeenCalledTimes(1));
	return { ...view, finishFirst };
}

it.each([
	["active", { activity: { state: "active", lastActivityAt: "" } }],
	["waiting for input", { activity: { state: "waiting_input", lastActivityAt: "" } }],
	["blocked", { activity: { state: "blocked", lastActivityAt: "" } }],
	["unknown", { activity: { state: "unknown", lastActivityAt: "" } }],
	["checking", { statusReadiness: "checking", activity: undefined }],
	["unavailable", { statusReadiness: "unavailable", activity: undefined }],
	["moved to another project", { workspaceId: "other-project" }],
	["moved to another host", { hostId: "host-a" }],
	["already archived", { isTerminated: true }],
	["an orchestrator", { kind: "orchestrator" }],
	["a child agent", { taskParentId: "parent" }],
	["removed", null],
] satisfies [string, Partial<WorkspaceSession> | null][])("skips a queued task that becomes %s while the first archive is pending", async (_label, extra) => {
	const { cache, key, close, finishFirst } = await startDelayedBatch();
	act(() => cache.setQueryData<WorkspaceSummary[]>(key, (items) => items?.map((item) => item.id !== "project" ? item : {
		...item, name: "Updated project", sessions: item.sessions.flatMap((session) =>
			session.id !== "b-completed" ? [session] : extra ? [{ ...session, ...extra }] : []),
	})));
	// The dialog uses the actual refreshed workspace props before the first request finishes.
	await waitFor(() => expect(screen.getByText(/Archive 2 completed tasks in/)).toHaveTextContent("Updated project"));
	await act(async () => finishFirst());
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(mocks.post.mock.calls.map((call) => call[2].params.path.sessionId)).toEqual(["a-completed"]);
	expect(useUiStore.getState().globalToast).toMatchObject({ title: "Archived 1 completed task", body: expect.stringContaining("Kept 1 task whose state changed.") });
});

it.each(["active", "checking", "unavailable"] as const)("checks the host session cache for a queued task becoming %s before props refresh", async (state) => {
	const { cache, close, finishFirst } = await startDelayedBatch();
	cache.setQueryData(remoteSessionsQueryKey("host-b"), [{
		id: "b-completed", projectId: "project", kind: "worker", harness: "codex", status: "working", scmStatus: "merged",
		statusReadiness: state === "active" ? "ready" : state, activity: { state: "active" }, updatedAt: "2026-11-29T00:00:00Z",
	}]);
	await act(async () => finishFirst());
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(mocks.post.mock.calls.map((call) => call[2].params.path.sessionId)).toEqual(["a-completed"]);
});

it.each(["disconnected", "removed project"])("keeps queued tasks when the owning host/project becomes %s", async (change) => {
	const { cache, key, close, finishFirst, rerender } = await startDelayedBatch();
	if (change === "disconnected") rerender(false);
	else await act(async () => { cache.setQueryData(key, []); });
	await act(async () => finishFirst());
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(mocks.post.mock.calls.map((call) => call[2].params.path.sessionId)).toEqual(["a-completed"]);
});

it("does not add newly completed tasks to the confirmed batch or its partial-failure retry", async () => {
	mocks.post.mockImplementation(async (_host, _path, options) => options.params.path.sessionId === "b-completed"
		? { error: { message: "Archive refused" }, response: { status: 409 } }
		: { data: { ok: true } });
	const { cache, key, close, finishFirst } = await startDelayedBatch();
	act(() => cache.setQueryData<WorkspaceSummary[]>(key, (items) => items?.map((item) => item.id !== "project" ? item : {
		...item, name: "Updated project", sessions: [...item.sessions, task("newly-completed")],
	})));
	await waitFor(() => expect(screen.getByText(/Archive 2 completed tasks in/)).toHaveTextContent("Updated project"));
	await act(async () => finishFirst());
	expect(await screen.findByRole("alert")).toHaveTextContent("1 of 2 tasks archived. Could not archive 1");
	expect(await screen.findByText(/Archive 1 completed task in/)).toBeVisible();
	expect(screen.getByText("Only failed tasks from this batch will be retried.")).toBeVisible();
	mocks.post.mockResolvedValue({ data: { ok: true } });
	await userEvent.click(screen.getByRole("button", { name: "Retry remaining tasks" }));
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(mocks.post.mock.calls.map((call) => call[2].params.path.sessionId)).toEqual(["a-completed", "b-completed", "b-completed"]);
	expect(cache.getQueryData<WorkspaceSummary[]>(key)?.[0].sessions.find((session) => session.id === "newly-completed")?.isTerminated).toBeUndefined();
});

const additionalAgent = (extra: Record<string, unknown> = {}) => ({
	id: "child", taskParentId: "parent", projectId: "project", kind: "task_agent", harness: "codex",
	statusReadiness: "ready", activity: { state: "idle" }, ...extra,
});

it.each([
	["active", { activity: { state: "active" } }],
	["waiting for input", { activity: { state: "waiting_input" } }],
	["blocked", { activity: { state: "blocked" } }],
	["unknown activity", { activity: { state: "unknown" } }],
	["no signal despite ready idle activity", { status: "no_signal", statusReadiness: "ready", activity: { state: "idle" } }],
	["missing activity", { activity: undefined }],
	["checking", { statusReadiness: "checking" }],
	["unavailable", { statusReadiness: "unavailable" }],
	["missing readiness", { statusReadiness: undefined }],
	["stopping", { taskAgentStopPending: true }],
	["archived but active", { taskAgentArchived: true, activity: { state: "active" } }],
	["locked but unverified", { taskAgentLocked: true, activity: undefined }],
	["an unexpected parent", { taskParentId: "other-task" }],
	["an unexpected project", { projectId: "other-project" }],
] as const)("keeps an idle merged lead whose additional agent has %s", async (_label, extra) => {
	mocks.get.mockResolvedValue({ data: { agents: [additionalAgent(extra)] } });
	const { close } = setup(true, [task("parent")]);
	await verified();
	expect(screen.getByText(/Archive 0 completed tasks in/)).toBeVisible();
	expect(screen.getByRole("button", { name: "Archive all completed tasks" })).toBeDisabled();
	expect(mocks.post).not.toHaveBeenCalled();
	expect(close).not.toHaveBeenCalled();
});

it("allows verified idle/exited additional agents and durably terminated history", async () => {
	mocks.get.mockResolvedValue({ data: { agents: [
		additionalAgent(), additionalAgent({ id: "exited", activity: { state: "exited" } }),
		additionalAgent({ id: "archived", taskAgentArchived: true, activity: { state: "exited" } }),
		additionalAgent({ id: "terminated", isTerminated: true, status: "no_signal", statusReadiness: "unavailable", activity: undefined }),
	] } });
	const { close } = setup(true, [task("parent")]);
	await confirmArchive();
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(mocks.post).toHaveBeenCalledExactlyOnceWith("host-b", "/api/v1/sessions/{sessionId}/archive-completed", { params: { path: { sessionId: "parent" } }, body: { projectId: "project" } });
});

it.each([404, 501, 503])("keeps the parent when the additional-agent roster returns HTTP %s", async (status) => {
	mocks.get.mockResolvedValue({ error: { message: "Roster could not be verified" }, response: { status } });
	const { close } = setup(true, [task("parent")]);
	await verified();
	expect(await screen.findByRole("alert")).toHaveTextContent("Could not verify additional agents for 1 task");
	expect(screen.getByRole("button", { name: "Archive all completed tasks" })).toBeDisabled();
	expect(mocks.post).not.toHaveBeenCalled();
	expect(close).not.toHaveBeenCalled();
});

it.each(["missing data", "network failure"])("requires a verified roster on %s and allows an explicit retry", async (failure) => {
	if (failure === "missing data") mocks.get.mockResolvedValue({ data: {} });
	else mocks.get.mockRejectedValue(new Error("Roster connection failed"));
	const { close } = setup(true, [task("parent")]);
	await verified();
	expect(await screen.findByRole("alert")).toHaveTextContent("Could not verify additional agents for 1 task");
	expect(mocks.post).not.toHaveBeenCalled();
	mocks.get.mockResolvedValue({ data: { agents: [] } });
	await userEvent.click(screen.getByRole("button", { name: "Retry verification" }));
	await confirmArchive();
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(mocks.post).toHaveBeenCalledOnce();
});

it("rechecks the lead after a pending roster read before sending its archive request", async () => {
	let finishRoster!: () => void;
	mocks.get.mockResolvedValueOnce({ data: { agents: [] } }).mockImplementationOnce(() => new Promise((resolve) => { finishRoster = () => resolve({ data: { agents: [] } }); }));
	const { cache, key, close } = setup(true, [task("parent")]);
	await waitFor(() => expect(screen.getByRole("button", { name: "Archive all completed tasks" })).toBeEnabled());
	fireEvent.click(screen.getByRole("button", { name: "Archive all completed tasks" }));
	await waitFor(() => expect(mocks.get).toHaveBeenCalledTimes(2));
	act(() => cache.setQueryData<WorkspaceSummary[]>(key, (items) => items?.map((item) => item.id !== "project" ? item : {
		...item, name: "Updated project", sessions: [task("parent", { activity: { state: "active", lastActivityAt: "" } })],
	})));
	await waitFor(() => expect(screen.getByText(/Archive 1 completed task in/)).toHaveTextContent("Updated project"));
	await act(async () => finishRoster());
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(mocks.post).not.toHaveBeenCalled();
});

it("checks the roster again on retry and keeps a parent whose additional agent resumed", async () => {
	mocks.post.mockResolvedValue({ error: { message: "Archive refused" }, response: { status: 409 } });
	mocks.get.mockResolvedValueOnce({ data: { agents: [] } }).mockResolvedValueOnce({ data: { agents: [] } })
		.mockResolvedValue({ data: { agents: [additionalAgent({ activity: { state: "active" } })] } });
	const { close } = setup(true, [task("parent")]);
	await confirmArchive();
	await screen.findByRole("alert");
	await verified();
	expect(screen.getByRole("button", { name: "Retry remaining tasks" })).toBeDisabled();
	expect(mocks.post).toHaveBeenCalledOnce();
	expect(close).not.toHaveBeenCalled();
});

it("does not admit a lead while its additional-agent verification is pending", async () => {
	let finish!: () => void;
	mocks.get.mockImplementationOnce(() => new Promise((resolve) => { finish = () => resolve({ data: { agents: [] } }); }));
	setup(true, [task("parent")]);
	await waitFor(() => expect(mocks.get).toHaveBeenCalledOnce());
	expect(screen.getByRole("button", { name: "Archive all completed tasks" })).toBeDisabled();
	expect(screen.getByText(/Archive 0 completed tasks in/)).toBeVisible();
	expect(mocks.post).not.toHaveBeenCalled();
	await act(async () => finish());
	await confirmArchive();
	await waitFor(() => expect(mocks.post).toHaveBeenCalledOnce());
	expect(mocks.get).toHaveBeenCalledTimes(2);
});

it.each([
	["active", { activity: { state: "active" } }],
	["no signal despite ready idle activity", { status: "no_signal", statusReadiness: "ready", activity: { state: "idle" } }],
])("keeps a queued parent when its additional agent becomes %s while the first archive is pending", async (_label, extra) => {
	let childStarted = false;
	mocks.get.mockImplementation(async (_host, _path, options) => ({ data: { agents: childStarted && options.params.path.sessionId === "b-completed"
		? [additionalAgent({ taskParentId: "b-completed", ...extra })] : [] } }));
	const { close, finishFirst } = await startDelayedBatch();
	childStarted = true;
	await act(async () => finishFirst());
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(mocks.post.mock.calls.map((call) => call[2].params.path.sessionId)).toEqual(["a-completed"]);
	expect(mocks.get.mock.calls.filter((call) => call[2].params.path.sessionId === "b-completed")).toHaveLength(2);
	expect(useUiStore.getState().globalToast?.body).toContain("Kept 1 task with active or unverified additional agents.");
});

it.each(["active record", "missing record"])("refreshes an older inactive detail cache with %s before archiving current eligible data", async (old) => {
	const fresh: WorkspaceSummary[] = [{ ...workspace, sessions: [task("parent")] }];
	const stale: WorkspaceSummary[] = [{ ...workspace, sessions: old === "active record" ? [task("parent", { activity: { state: "active", lastActivityAt: "" } })] : [] }];
	const { cache, close } = setup(true, fresh[0].sessions, { cached: stale, sidebar: fresh, server: fresh });
	cache.setQueryData(remoteSessionsQueryKey("host-b"), [{ id: "parent", projectId: "project", kind: "worker", harness: "codex", status: "merged", statusReadiness: "ready", activity: { state: "idle" } }]);
	await confirmArchive();
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(mocks.post).toHaveBeenCalledExactlyOnceWith("host-b", "/api/v1/sessions/{sessionId}/archive-completed", { params: { path: { sessionId: "parent" } }, body: { projectId: "project" } });
	expect(mocks.detailGet.mock.calls.some((call) => call[1] === "/api/v1/sessions")).toBe(true);
});

it("does not admit a sidebar-eligible task when the refreshed detail snapshot verifies active work", async () => {
	const sidebar: WorkspaceSummary[] = [{ ...workspace, sessions: [task("parent")] }];
	setup(true, sidebar[0].sessions, { sidebar, server: [{ ...workspace, sessions: [task("parent", { activity: { state: "active", lastActivityAt: "" } })] }] });
	await verified();
	expect(screen.getByRole("button", { name: "Archive all completed tasks" })).toBeDisabled();
	expect(screen.getByText(/Archive 0 completed tasks in/)).toBeVisible();
	expect(mocks.post).not.toHaveBeenCalled();
});


it("uses the daemon's conditional archive when an idle cached lead has resumed without a roster change", async () => {
	mocks.post.mockImplementation(async (_host, path) => {
		if (path !== "/api/v1/sessions/{sessionId}/archive-completed") throw new Error("Unconditional kill must never be sent");
		return { error: { message: "Task kept because its lead is now active", code: "TASK_NOT_SAFELY_COMPLETED" }, response: { status: 409 } };
	});
	const { cache, key, close } = setup(true, [task("parent")]);
	await confirmArchive();
	expect(await screen.findByRole("alert")).toHaveTextContent("Task kept because its lead is now active");
	expect(mocks.get.mock.calls.length).toBeGreaterThanOrEqual(2); // Empty roster does not establish lead inactivity.
	expect(mocks.post).toHaveBeenCalledExactlyOnceWith("host-b", "/api/v1/sessions/{sessionId}/archive-completed", { params: { path: { sessionId: "parent" } }, body: { projectId: "project" } });
	expect(cache.getQueryData<WorkspaceSummary[]>(key)?.[0].sessions[0].isTerminated).toBeUndefined();
	expect(close).not.toHaveBeenCalled();
});

it("keeps tasks when the host does not support conditional archival", async () => {
	mocks.post.mockResolvedValue({ error: { message: "Route not found" }, response: { status: 404 } });
	setup(true, [task("parent")]);
	await confirmArchive();
	expect(await screen.findByRole("alert")).toHaveTextContent("Route not found");
	expect(mocks.post).toHaveBeenCalledOnce();
	expect(mocks.post.mock.calls[0][1]).toBe("/api/v1/sessions/{sessionId}/archive-completed");
});
