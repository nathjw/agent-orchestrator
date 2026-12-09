import { QueryClient, QueryClientProvider, QueryObserver } from "@tanstack/react-query";
import { useState, useSyncExternalStore } from "react";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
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
	taskLifecycle: "completed", provider: "codex", status: "merged", statusReadiness: "ready", activity: { state: "idle", lastActivityAt: "" },
	updatedAt: "2026-11-29T00:00:00Z", prs: [], ...extra,
});
const workspace: WorkspaceSummary = {
	id: "project", name: "Project", hostId: "host-b", path: "/project", sessions: [
		task("a-completed"), task("b-completed", { status: "exited", scmStatus: "merged", activity: { state: "exited", lastActivityAt: "" } }),
		task("c-completed"), task("active", { status: "working", taskLifecycle:"open" }),
        task("merged-open",{taskLifecycle:"open"}),task("orchestrator",{kind:"orchestrator"}),task("archived",{isTerminated:true,taskLifecycle:"archived"}),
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


it("confirms durable completed tasks and allows cancellation", async () => {
 const {close}=setup();
 expect(screen.getByText(/Archive 3 completed tasks in/)).toHaveTextContent("Project on Host B");
 await userEvent.click(screen.getByRole("button",{name:"Cancel"}));
 expect(close).toHaveBeenCalledOnce();expect(mocks.post).not.toHaveBeenCalled();
});
it("archives only completed root tasks on the selected project and host",async()=>{
 const {close}=setup(true,[task("one"),task("two"),task("open",{taskLifecycle:"open"}),task("child",{taskParentId:"one"}),task("other",{hostId:"host-a"}),task("project",{workspaceId:"other"})]);
 await confirmArchive();await waitFor(()=>expect(close).toHaveBeenCalledOnce());
 expect(mocks.post.mock.calls.map(([host,path,opts])=>[host,path,opts.params.path.sessionId])).toEqual(["one","two"].map(id=>["host-b","/api/v1/sessions/{sessionId}/archive-completed",id]));
 expect(mocks.get).not.toHaveBeenCalled();
});
it("trusts lifecycle even if display activity is unavailable",async()=>{
 const {close}=setup(true,[task("complete",{statusReadiness:"unavailable",activity:undefined})]);
 await confirmArchive();await waitFor(()=>expect(close).toHaveBeenCalledOnce());expect(mocks.post).toHaveBeenCalledOnce();
});
it("does not infer completion from a merged PR",()=>{
 setup(true,[task("merged",{taskLifecycle:"open"})]);expect(screen.getByRole("button",{name:"Archive all completed tasks"})).toBeDisabled();
});
it("reports a server conflict for reopened work and retries only the failed task",async()=>{
 mocks.post.mockImplementation(async(_host,_path,options)=>options.params.path.sessionId==="two" ? {error:{message:"Task was reopened",code:"TASK_NOT_COMPLETED"}}:{data:{ok:true}});
 const {close}=setup(true,[task("one"),task("two")]);await confirmArchive();
 expect(await screen.findByText(/Task was reopened/)).toBeVisible();expect(close).not.toHaveBeenCalled();
 mocks.post.mockResolvedValue({data:{ok:true}});await userEvent.click(screen.getByRole("button",{name:"Retry remaining tasks"}));
 await waitFor(()=>expect(close).toHaveBeenCalledOnce());expect(mocks.post.mock.calls.map(([, ,options])=>options.params.path.sessionId)).toEqual(["one","two","two"]);
});
it("disables archive while disconnected",()=>{
 setup(false);expect(screen.getByRole("button",{name:"Archive all completed tasks"})).toBeDisabled();expect(mocks.post).not.toHaveBeenCalled();
});
it("prevents duplicate submissions while a batch runs",async()=>{
 let finish!:()=>void;mocks.post.mockImplementation(()=>new Promise(resolve=>{finish=()=>resolve({data:{ok:true}});}));
 const {close}=setup(true,[task("one")]);await confirmArchive();
 expect(screen.getByRole("button",{name:/Archiving 0 of 1/})).toBeDisabled();expect(mocks.post).toHaveBeenCalledOnce();
 await act(async()=>finish());await waitFor(()=>expect(close).toHaveBeenCalledOnce());
});


it("finishes 25 archive requests before one final refresh and keeps optimistic successes", async () => {
	const tasks = Array.from({ length: 25 }, (_, i) => task(`batch-${i}`));
	const { cache, key, close } = setup(true, tasks);
	cache.setQueryData(remoteSessionsQueryKey("host-b"), tasks);
	cache.setQueryData(remoteWorkspaceQueryKey("host-a"), [{ ...workspace, hostId: "host-a", sessions: tasks.map((row) => ({ ...row, hostId: "host-a" })) }]);
	let finishRefresh!: () => void;
	const read = vi.fn(() => new Promise<WorkspaceSummary[]>((resolve) => {
		finishRefresh = () => resolve([{ ...workspace, sessions: tasks.map((row) => ({ ...row, isTerminated: true })) }]);
	}));
	const observer = new QueryObserver(cache, { queryKey: key, queryFn: read, staleTime: Infinity });
	const unsubscribe = observer.subscribe(() => {});
	const invalidate = vi.spyOn(cache, "invalidateQueries");
	mocks.post.mockImplementation(async () => {
		expect(read).not.toHaveBeenCalled();
		// A regular poll can land an old raw list during a longer batch.
		if (mocks.post.mock.calls.length === 25) cache.setQueryData(remoteSessionsQueryKey("host-b"), tasks);
		return { data: { ok: true } };
	});
	await confirmArchive();
	await waitFor(() => expect(mocks.post).toHaveBeenCalledTimes(25));
	await waitFor(() => expect(read).toHaveBeenCalledOnce());
	expect(close).not.toHaveBeenCalled();
	expect(invalidate).toHaveBeenCalledExactlyOnceWith({ queryKey: key });
	expect(cache.getQueryData<WorkspaceSession[]>(remoteSessionsQueryKey("host-b"))?.every((row) => row.isTerminated)).toBe(true);
	expect(cache.getQueryData<WorkspaceSummary[]>(remoteWorkspaceQueryKey("host-a"))?.[0].sessions.some((row) => row.isTerminated)).toBe(false);
	await act(async () => finishRefresh());
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	unsubscribe();
});

it("reconciles failed and reopened tasks and retries only still-completed failures", async () => {
	const tasks = [task("success"), task("retry"), task("reopened")];
	const { cache, key, close } = setup(true, tasks);
	let attempt = 0;
	mocks.post.mockImplementation(async (_host, _path, options) => {
		const id = options.params.path.sessionId;
		return id === "success" || attempt > 0 ? { data: { ok: true } } : { error: { message: "Conflict" } };
	});
	const read = vi.fn(async () => [{ ...workspace, sessions: [
		task("success", { isTerminated: true }), task("retry", { isTerminated: attempt > 0 }),
		task("reopened", { taskLifecycle: "open" }), task("new-completed"),
	] }]);
	const observer = new QueryObserver(cache, { queryKey: key, queryFn: read, staleTime: Infinity });
	const unsubscribe = observer.subscribe(() => {});
	await confirmArchive();
	await screen.findByText(/1 of 3 tasks archived/);
	expect(read).toHaveBeenCalledOnce();
	expect(cache.getQueryData<WorkspaceSummary[]>(key)?.[0].sessions.find((row) => row.id === "reopened")?.taskLifecycle).toBe("open");
	attempt++;
	await userEvent.click(screen.getByRole("button", { name: "Retry remaining tasks" }));
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(mocks.post.mock.calls.map(([, , options]) => options.params.path.sessionId)).toEqual(["reopened", "retry", "success", "retry"]);
	expect(read).toHaveBeenCalledTimes(2);
	unsubscribe();
});

it("does not archive a workspace belonging to another host", () => {
	setup(true, [task("one")], { sidebar: [{ ...workspace, hostId: "host-a" }] });
	expect(screen.getByRole("button", { name: "Archive all completed tasks" })).toBeDisabled();
	expect(mocks.post).not.toHaveBeenCalled();
});


it("retains confirmed archives when final refresh fails and releases the batch for future attempts", async () => {
	const { cache, key, close } = setup(true, [task("one")]);
	cache.setQueryData(remoteSessionsQueryKey("host-b"), [task("one")]);
	const read = vi.fn().mockRejectedValue(new Error("Disconnected"));
	const observer = new QueryObserver(cache, { queryKey: key, queryFn: read, staleTime: Infinity });
	const unsubscribe = observer.subscribe(() => {});
	await confirmArchive();
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(read).toHaveBeenCalledOnce();
	expect(cache.getQueryData<WorkspaceSummary[]>(key)?.[0].sessions[0].isTerminated).toBe(true);
	expect(cache.getQueryData<WorkspaceSession[]>(remoteSessionsQueryKey("host-b"))?.[0].isTerminated).toBe(true);
	const { workspaceRefreshDeferred } = await import("../../renderer/lib/workspace-refresh-batch");
	expect(workspaceRefreshDeferred(cache, key)).toBe(false);
	const { applyOptimisticSessionKills } = await import("../../renderer/hooks/optimistic-session-kills");
	expect(applyOptimisticSessionKills([{ ...workspace, sessions: [task("one")] }])?.[0].sessions[0].isTerminated).toBeUndefined();
	unsubscribe();
});


it("accepts a concurrent restore from the final authoritative refresh", async () => {
	const { cache, key, close } = setup(true, [task("one")]);
	const { applyOptimisticSessionKills } = await import("../../renderer/hooks/optimistic-session-kills");
	const read = vi.fn(async () => applyOptimisticSessionKills([{ ...workspace, sessions: [task("one", { taskLifecycle: "open", isTerminated: false })] }])!);
	const observer = new QueryObserver(cache, { queryKey: key, queryFn: read, staleTime: Infinity });
	const unsubscribe = observer.subscribe(() => {});
	await confirmArchive();
	await waitFor(() => expect(close).toHaveBeenCalledOnce());
	expect(cache.getQueryData<WorkspaceSummary[]>(key)?.[0].sessions[0]).toMatchObject({ taskLifecycle: "open", isTerminated: false });
	unsubscribe();
});
