import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { remoteWorkspaceQueryKey } from "../../renderer/hooks/useWorkspaceQuery";
import { useUiStore } from "../../renderer/stores/ui-store";
import type { WorkspaceSession, WorkspaceSummary } from "../../renderer/types/workspace";
import { ArchiveCompletedTasks } from "./ArchiveCompletedTasks";

const mocks = vi.hoisted(() => ({ post: vi.fn() }));
vi.mock("../../renderer/lib/host-clients", () => ({
	clientForHost: (hostId: string) => ({ POST: (...args: unknown[]) => mocks.post(hostId, ...args) }),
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

beforeEach(() => mocks.post.mockReset().mockResolvedValue({ data: { ok: true } }));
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
