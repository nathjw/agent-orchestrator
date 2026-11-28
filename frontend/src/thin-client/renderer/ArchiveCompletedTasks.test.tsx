import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { remoteSessionsQueryKey, remoteWorkspaceQueryKey } from "../../renderer/hooks/useWorkspaceQuery";
import { useUiStore } from "../../renderer/stores/ui-store";
import type { WorkspaceSession, WorkspaceSummary } from "../../renderer/types/workspace";
import { ArchiveCompletedTasks } from "./ArchiveCompletedTasks";

const mocks = vi.hoisted(() => ({ post: vi.fn(), get: vi.fn() }));
vi.mock("../../renderer/lib/host-clients", () => ({
	clientForHost: (hostId: string) => ({ POST: (...args: unknown[]) => mocks.post(hostId, ...args), GET: (...args: unknown[]) => mocks.get(hostId, ...args) }),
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
});
afterEach(() => { cleanup(); useUiStore.getState().clearGlobalToast(); });

function setup(connected = true, sessions = workspace.sessions) {
	const cache = new QueryClient({ defaultOptions: { mutations: { retry: false }, queries: { retry: false } } });
	const key = remoteWorkspaceQueryKey("host-b");
	const otherProject = { ...workspace, id: "other-project", sessions: [task("other-project-task", { workspaceId: "other-project" })] };
	cache.setQueryData(key, [{ ...workspace, sessions }, otherProject]);
	cache.setQueryData(remoteWorkspaceQueryKey("host-a"), [{ ...workspace, hostId: "host-a", sessions: workspace.sessions.map((session) => ({ ...session, hostId: "host-a" })) }]);
	const close = vi.fn();
	function Harness({ connected }: { connected: boolean }) {
		const { data } = useQuery<WorkspaceSummary[]>({ queryKey: key, queryFn: () => cache.getQueryData<WorkspaceSummary[]>(key)!, enabled: false });
		return <ArchiveCompletedTasks workspace={data?.find((item) => item.id === "project")}
			hostId="host-b" hostLabel="Host B" connected={connected} onClose={close} />;
	}
	const view = render(<QueryClientProvider client={cache}><Harness connected={connected} /></QueryClientProvider>);
	return { cache, key, close, rerender: (connected: boolean) => view.rerender(<QueryClientProvider client={cache}><Harness connected={connected} /></QueryClientProvider>) };
}

it("confirms the eligible project count and allows cancellation without archiving", async () => {
	const { close } = setup();
	expect(screen.getByText(/Archive 3 completed tasks in/)).toHaveTextContent("Project on Host B");
	expect(screen.getByText(/Task history and artifacts are kept/)).toBeVisible();
	expect(screen.getByText("Tasks whose activity cannot be verified are kept.")).toBeVisible();
	await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
	expect(close).toHaveBeenCalledOnce();
	expect(mocks.post).not.toHaveBeenCalled();
});

it("archives only completed workers in the selected project and host, keeping artifacts", async () => {
	const { cache, key, close } = setup();
	await userEvent.click(screen.getByRole("button", { name: "Archive all completed tasks" }));
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(mocks.post.mock.calls).toEqual(["a-completed", "b-completed", "c-completed"].map((sessionId) => [
		"host-b", "/api/v1/sessions/{sessionId}/kill", { params: { path: { sessionId } }, body: undefined },
	]));
	const [project, other] = cache.getQueryData<WorkspaceSummary[]>(key)!;
	expect(project.sessions.filter((session) => session.isTerminated).map((session) => session.id)).toEqual(["a-completed", "b-completed", "c-completed", "archived"]);
	expect(other.sessions[0].isTerminated).toBeUndefined();
	expect(cache.getQueryData<WorkspaceSummary[]>(remoteWorkspaceQueryKey("host-a"))?.[0].sessions[0].isTerminated).toBeUndefined();
	expect(useUiStore.getState().globalToast?.title).toBe("Archived 3 completed tasks");
	expect(mocks.get.mock.calls).toEqual(["a-completed", "b-completed", "c-completed"].map((sessionId) => [
		"host-b", "/api/v1/sessions/{sessionId}/task-agents", { params: { path: { sessionId } } },
	]));
});

it("continues after a failure and retries only the remaining task", async () => {
	mocks.post.mockImplementation(async (_host, _path, options) => options.params.path.sessionId === "b-completed"
		? { error: { message: "Archive refused" }, response: { status: 409 } }
		: { data: { ok: true } });
	const { close } = setup();
	await userEvent.click(screen.getByRole("button", { name: "Archive all completed tasks" }));
	expect(await screen.findByRole("alert")).toHaveTextContent("2 of 3 tasks archived. Could not archive 1: b-completed");
	expect(close).not.toHaveBeenCalled();
	expect(mocks.post).toHaveBeenCalledTimes(3);
	expect(screen.getByText(/Archive 1 completed task in/)).toBeVisible();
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
	expect(screen.getByRole("button", { name: "Archive all completed tasks" })).toBeEnabled();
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
	setup(true, [task("uncertain", { status: "unknown", scmStatus: "merged", ...extra })]);
	expect(screen.getByText(/Archive 0 completed tasks in/)).toBeVisible();
	expect(screen.getByText("Tasks whose activity cannot be verified are kept.")).toBeVisible();
	const confirm = screen.getByRole("button", { name: "Archive all completed tasks" });
	expect(confirm).toBeDisabled();
	await userEvent.click(confirm);
	expect(mocks.post).not.toHaveBeenCalled();
});

async function startDelayedBatch() {
	let finishFirst!: () => void;
	mocks.post.mockImplementationOnce(() => new Promise((resolve) => { finishFirst = () => resolve({ data: { ok: true } }); }));
	const view = setup(true, [task("a-completed"), task("b-completed")]);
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
	expect(screen.getByText(/Archive 1 completed task in/)).toBeVisible();
	expect(screen.getByText("Only failed tasks from this batch will be retried.")).toBeVisible();
	mocks.post.mockResolvedValue({ data: { ok: true } });
	await userEvent.click(screen.getByRole("button", { name: "Retry remaining tasks" }));
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(mocks.post.mock.calls.map((call) => call[2].params.path.sessionId)).toEqual(["a-completed", "b-completed", "b-completed"]);
	expect(cache.getQueryData<WorkspaceSummary[]>(key)?.[0].sessions.find((session) => session.id === "newly-completed")?.isTerminated).toBeUndefined();
});

const additionalAgent = (extra: Record<string, unknown> = {}) => ({
	id: "child", taskParentId: "parent", projectId: "project", kind: "worker", harness: "codex",
	statusReadiness: "ready", activity: { state: "idle" }, ...extra,
});

it.each([
	["active", { activity: { state: "active" } }],
	["waiting for input", { activity: { state: "waiting_input" } }],
	["blocked", { activity: { state: "blocked" } }],
	["unknown activity", { activity: { state: "unknown" } }],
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
	await userEvent.click(screen.getByRole("button", { name: "Archive all completed tasks" }));
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(mocks.post).not.toHaveBeenCalled();
	expect(useUiStore.getState().globalToast).toMatchObject({ title: "Archived 0 completed tasks", body: expect.stringContaining("Kept 1 task with active or unverified additional agents.") });
});

it("allows verified idle/exited additional agents and durably terminated history", async () => {
	mocks.get.mockResolvedValue({ data: { agents: [
		additionalAgent(), additionalAgent({ id: "exited", activity: { state: "exited" } }),
		additionalAgent({ id: "archived", taskAgentArchived: true, activity: { state: "exited" } }),
		additionalAgent({ id: "terminated", isTerminated: true, statusReadiness: "unavailable", activity: undefined }),
	] } });
	const { close } = setup(true, [task("parent")]);
	await userEvent.click(screen.getByRole("button", { name: "Archive all completed tasks" }));
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(mocks.post).toHaveBeenCalledExactlyOnceWith("host-b", "/api/v1/sessions/{sessionId}/kill", { params: { path: { sessionId: "parent" } }, body: undefined });
});

it.each([404, 501, 503])("keeps the parent when the additional-agent roster returns HTTP %s", async (status) => {
	mocks.get.mockResolvedValue({ error: { message: "Roster could not be verified" }, response: { status } });
	const { close } = setup(true, [task("parent")]);
	await userEvent.click(screen.getByRole("button", { name: "Archive all completed tasks" }));
	expect(await screen.findByRole("alert")).toHaveTextContent("0 of 1 tasks archived. Could not archive 1");
	expect(mocks.post).not.toHaveBeenCalled();
	expect(close).not.toHaveBeenCalled();
});

it.each(["missing data", "network failure"])("requires a verified roster on %s and allows an explicit retry", async (failure) => {
	if (failure === "missing data") mocks.get.mockResolvedValue({ data: {} });
	else mocks.get.mockRejectedValue(new Error("Roster connection failed"));
	const { close } = setup(true, [task("parent")]);
	await userEvent.click(screen.getByRole("button", { name: "Archive all completed tasks" }));
	expect(await screen.findByRole("alert")).toHaveTextContent("0 of 1 tasks archived. Could not archive 1");
	expect(mocks.post).not.toHaveBeenCalled();
	mocks.get.mockResolvedValue({ data: { agents: [] } });
	await userEvent.click(screen.getByRole("button", { name: "Retry remaining tasks" }));
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(mocks.post).toHaveBeenCalledOnce();
});

it("rechecks the lead after a pending roster read before sending its archive request", async () => {
	let finishRoster!: () => void;
	mocks.get.mockImplementationOnce(() => new Promise((resolve) => { finishRoster = () => resolve({ data: { agents: [] } }); }));
	const { cache, key, close } = setup(true, [task("parent")]);
	fireEvent.click(screen.getByRole("button", { name: "Archive all completed tasks" }));
	await waitFor(() => expect(mocks.get).toHaveBeenCalledOnce());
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
	const { close } = setup(true, [task("parent")]);
	await userEvent.click(screen.getByRole("button", { name: "Archive all completed tasks" }));
	await screen.findByRole("alert");
	mocks.get.mockResolvedValue({ data: { agents: [additionalAgent({ activity: { state: "active" } })] } });
	await userEvent.click(screen.getByRole("button", { name: "Retry remaining tasks" }));
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(mocks.post).toHaveBeenCalledOnce();
	expect(mocks.get).toHaveBeenCalledTimes(2);
});
