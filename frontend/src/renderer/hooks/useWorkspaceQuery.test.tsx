import { renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import { appI18n } from "../i18n";

const { captureRendererEventMock, getMock, hasTrustedApiBaseUrlMock, remoteGetMock } = vi.hoisted(
	() => ({
		captureRendererEventMock: vi.fn().mockResolvedValue(undefined),
		getMock: vi.fn(),
		hasTrustedApiBaseUrlMock: vi.fn(() => true),
		remoteGetMock: vi.fn(),
	}),
);

vi.mock("../lib/api-client", () => ({
	apiClient: { GET: getMock },
	hasTrustedApiBaseUrl: hasTrustedApiBaseUrlMock,
}));
vi.mock("../lib/host-clients", () => ({ clientForHost: () => ({ GET: (path: string) => remoteGetMock(path) }), connectedHosts: () => [], subscribeConnectedHosts: () => () => undefined }));

import { useWorkspacePolling, useWorkspaceQuery as useUnscopedWorkspaceQuery, useRemoteHostWorkspacesQuery, useWorkspaceScope, useWorkspaceSession, workspaceQueryKey, workspaceQueryKeyForHost } from "./useWorkspaceQuery";

it("preserves the existing local and remote workspace cache keys", () => {
	expect(workspaceQueryKeyForHost()).toBe(workspaceQueryKey);
	expect(workspaceQueryKeyForHost("box-a")).toEqual(["remote-workspaces", "box-a"]);
});

function wrapper({ children }: { children: ReactNode }) {
	// The hook pins its own retry policy; retryDelay 0 keeps the error tests fast.
	const queryClient = new QueryClient({ defaultOptions: { queries: { retryDelay: 0 } } });
	return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>;
}

function respondWith(payload: {
	projects?: { data?: unknown; error?: unknown };
	sessions?: { data?: unknown; error?: unknown };
}) {
	getMock.mockImplementation(async (url: string) => {
		if (url === "/api/v1/projects") return payload.projects ?? { data: { projects: [] }, error: undefined };
		if (url === "/api/v1/sessions") return payload.sessions ?? { data: { sessions: [] }, error: undefined };
		throw new Error(`unexpected GET ${url}`);
	});
}

beforeEach(() => {
	captureRendererEventMock.mockClear();
	getMock.mockReset();
	hasTrustedApiBaseUrlMock.mockReset().mockReturnValue(true);
	remoteGetMock.mockReset().mockImplementation(async (path: string) => ({ ...await getMock(path), response: { status: 500 } }));
});

describe("useWorkspaceQuery", () => {
	it("keeps task-agent activity separate from an idle lead", async () => {
		respondWith({
			projects: { data: { projects: [{ id: "p1", name: "Project", path: "/tmp/project" }] } },
			sessions: { data: { sessions: [{ id: "lead", projectId: "p1", harness: "codex", status: "idle", hasActiveTaskAgent: true,
				activity: { state: "idle", lastActivityAt: "2026-01-01T00:00:00Z" }, prs: [] }] } },
		});
		const { result } = renderHook(() => useRemoteHostWorkspacesQuery("test-host"), { wrapper });
		await waitFor(() => expect(result.current.isSuccess).toBe(true));
		expect(result.current.data?.[0].sessions[0]).toMatchObject({ hostId: "test-host", hasActiveTaskAgent: true, status: "idle", activity: { state: "idle" } });
	});

	it("keeps fork ancestry separate from task-agent ownership", async () => {
		respondWith({
			projects: { data: { projects: [{ id: "p1", name: "Project", path: "/tmp/project" }] } },
			sessions: { data: { sessions: [{ id: "fork", projectId: "p1", harness: "codex", status: "idle", forkSourceSessionId: "original", prs: [] }] } },
		});
		const { result } = renderHook(() => useRemoteHostWorkspacesQuery("test-host"), { wrapper });
		await waitFor(() => expect(result.current.isSuccess).toBe(true));
		expect(result.current.data?.[0].sessions[0].forkSourceSessionId).toBe("original");
		expect(result.current.data?.[0].sessions[0].taskParentId).toBeUndefined();
	});

	it.each(["pending", "failed", "removed"])("keeps host workspace cleanup state %s", async (workspaceCleanup) => {
		respondWith({
			projects: { data: { projects: [{ id: "p1", name: "Project", path: "/tmp/project" }] } },
			sessions: { data: { sessions: [{ id: "s1", projectId: "p1", harness: "codex", status: "working", statusReadiness: "ready",
				activity: { state: "idle", lastActivityAt: "2026-01-01T00:00:00Z" }, isTerminated: true, workspaceCleanup, prs: [] }] } },
		});
		const { result } = renderHook(() => useRemoteHostWorkspacesQuery("test-host"), { wrapper });
		await waitFor(() => expect(result.current.isSuccess).toBe(true));
		expect(result.current.data?.[0].sessions[0].workspaceCleanup).toBe(workspaceCleanup);
	});

	it.each(["checking", "unavailable"] as const)("does not expose unverified activity while %s", async (statusReadiness) => {
		respondWith({
			projects: { data: { projects: [{ id: "p1", name: "Project", path: "/tmp/project" }] } },
			sessions: { data: { sessions: [{ id: "s1", projectId: "p1", harness: "codex", status: "working", statusReadiness,
				activity: { state: "active", lastActivityAt: "2026-01-01T00:00:00Z" }, updatedAt: "2026-01-01T00:00:00Z", prs: [] }] } },
		});
		const { result } = renderHook(() => useRemoteHostWorkspacesQuery("test-host"), { wrapper });
		await waitFor(() => expect(result.current.isSuccess).toBe(true));
		expect(result.current.data?.[0].sessions[0]).toMatchObject({ status: "unknown", statusReadiness });
		expect(result.current.data?.[0].sessions[0].activity).toBeUndefined();
		expect(captureRendererEventMock).not.toHaveBeenCalled();
	});

	it("drops host-local inline URLs when projecting remote artifacts", async () => {
		const inlineUrl = "http://ao-inline-artifact.x.localhost:3001/q3/report.html";
		respondWith({
			projects: { data: { projects: [{ id: "p1", name: "Project", path: "/tmp/project" }] } },
			sessions: { data: { sessions: [{ id: "s1", projectId: "p1", harness: "codex", status: "working", statusReadiness: "ready",
				activity: { state: "active", lastActivityAt: "2026-01-01T00:00:00Z" }, updatedAt: "2026-01-01T00:00:00Z", prs: [],
				artifactFiles: [{ path: "q3/report.html", name: "report.html", kind: "html", size: 12, updatedAt: "2026-01-01T00:00:00Z", inlineUrl }] }] } },
		});
		const { result } = renderHook(() => useRemoteHostWorkspacesQuery("test-host"), { wrapper });
		await waitFor(() => expect(result.current.isSuccess).toBe(true));
		expect(result.current.data?.[0].sessions[0].artifactFiles?.[0]).toMatchObject({ path: "q3/report.html", inlineUrl: undefined });
	});

	it("keeps an unscoped workspace empty without requesting a local daemon", async () => {
		const { result } = renderHook(() => useUnscopedWorkspaceQuery(), { wrapper });
		await waitFor(() => expect(result.current.isSuccess).toBe(true));
		expect(result.current.data).toEqual([]);
		expect(getMock).not.toHaveBeenCalled();
	});

	it("maps projects and their sessions, applying provider/status/title fallbacks", async () => {
		respondWith({
			projects: {
				data: {
					projects: [
						{
							id: "proj-1",
							name: "my-app",
							path: "/home/me/my-app",
							orchestratorAgent: "codex",
						},
					],
				},
				error: undefined,
			},
			sessions: {
				data: {
					sessions: [
						{
							id: "sess-1",
							projectId: "proj-1",
							terminalHandleId: "term-1",
							terminalGeneration: "launch-2",
							displayName: "fix-bug",
							issueId: "github:acme/project-one#42",
							harness: "claude-code",
							reviewerHarness: "codex",
							branch: "qa/modal-worker",
							status: "mergeable",
							scmStatus: "review_pending",
							kanbanColumn: "ready",
							displayStatus: "Mergeable",
							isTerminated: false,
							autoInjectReview: false,
							autoInjectCI: false,
							activity: { state: "idle", lastActivityAt: "2026-06-10T15:30:00Z" },
							lastUserMessageAt: "2026-06-10T16:10:00Z",
							updatedAt: "2026-06-10T16:15:04Z",
						},
						{
							// Unknown harness/status and no displayName/issueId: falls back
							// to codex / unknown / the session id.
							id: "sess-2",
							projectId: "proj-1",
							harness: "mystery-agent",
							reviewerHarness: "mystery-reviewer",
							status: "bogus",
							isTerminated: false,
							updatedAt: "2026-06-10T16:15:04Z",
						},
						// Belongs to another project; must not leak into proj-1.
						{ id: "sess-3", projectId: "proj-2", isTerminated: false, updatedAt: "2026-06-10T16:15:04Z" },
					],
				},
				error: undefined,
			},
		});

		const { result } = renderHook(() => useRemoteHostWorkspacesQuery("test-host"), { wrapper });
		await waitFor(() => expect(result.current.isSuccess).toBe(true));

		const [workspace] = result.current.data ?? [];
		expect(workspace).toMatchObject({
			id: "proj-1",
			name: "my-app",
			path: "/home/me/my-app",
			orchestratorAgent: "codex",
		});
		expect(workspace.sessions).toHaveLength(2);
		expect(workspace.sessions[0]).toMatchObject({
			id: "sess-1",
			terminalHandleId: "term-1",
			terminalGeneration: "launch-2",
			title: "fix-bug",
			issueId: "github:acme/project-one#42",
			provider: "claude-code",
			reviewerHarness: "codex",
			branch: "qa/modal-worker",
			status: "mergeable",
			scmStatus: "review_pending",
			kanbanColumn: "ready",
			displayStatus: "Mergeable",
			activity: { state: "idle", lastActivityAt: "2026-06-10T15:30:00Z" },
			lastUserMessageAt: "2026-06-10T16:10:00Z",
			autoInjectReview: false,
			autoInjectCI: false,
		});
		expect(workspace.sessions[1]).toMatchObject({
			id: "sess-2",
			title: "sess-2",
			provider: "codex",
			reviewerHarness: undefined,
			status: "unknown",
			branch: undefined,
			autoInjectReview: undefined,
			autoInjectCI: true,
		});
	});

	it("preserves scratch projects and leaves branchless scratch sessions branchless", async () => {
		respondWith({
			projects: {
				data: {
					projects: [
						{
							id: "scratch",
							name: "Scratch",
							kind: "scratch",
							path: "/home/me/.ao/scratch/default",
						},
					],
				},
				error: undefined,
			},
			sessions: {
				data: {
					sessions: [
						{
							id: "scratch-worker-1",
							projectId: "scratch",
							harness: "codex",
							status: "working",
							isTerminated: false,
							updatedAt: "2026-06-10T16:15:04Z",
						},
					],
				},
				error: undefined,
			},
		});

		const { result } = renderHook(() => useRemoteHostWorkspacesQuery("test-host"), { wrapper });
		await waitFor(() => expect(result.current.isSuccess).toBe(true));

		expect(result.current.data?.[0]).toMatchObject({
			id: "scratch",
			kind: "scratch",
		});
		expect(result.current.data?.[0].sessions[0]).toMatchObject({
			id: "scratch-worker-1",
			branch: undefined,
		});
	});

	it("groups projectless sessions in Scratchpad after projects", async () => {
		respondWith({
			projects: { data: { projects: [{ id: "proj-1", name: "my-app", path: "/p" }] }, error: undefined },
			sessions: {
				data: {
					sessions: [
						{
							id: "standalone-1",
							displayName: "Research",
							provisionState: "failed",
							provisionError: "Agent failed to start",
							provisionSteps: [{ id: "agent", status: "running", startedAt: "2026-06-10T16:15:00Z" }],
							harness: "codex",
							status: "working",
							isTerminated: false,
							updatedAt: "2026-06-10T16:15:04Z",
						},
					],
				},
				error: undefined,
			},
		});

		const { result } = renderHook(() => useRemoteHostWorkspacesQuery("test-host"), { wrapper });
		await waitFor(() => expect(result.current.isSuccess).toBe(true));

		expect(result.current.data?.map((workspace) => workspace.id)).toEqual(["proj-1", "__standalone__"]);
		expect(result.current.data?.[1]).toMatchObject({
			id: "__standalone__",
			name: "Sessions",
			kind: "standalone",
		});
		expect(result.current.data?.[1].sessions[0]).toMatchObject({
			id: "standalone-1",
			workspaceId: "__standalone__",
			workspaceName: "Sessions",
			title: "Research",
			branch: undefined,
			provisionState: "failed",
			provisionError: "Agent failed to start",
			provisionSteps: [{ id: "agent", status: "running", startedAt: "2026-06-10T16:15:00Z" }],
		});
	});

	// Imported chats that were never opened have no workspace; the session
	// surfaces rely on this flag to skip workspace requests.
	it("keeps needsResume on imported chats in projects and in Scratchpad", async () => {
		respondWith({
			projects: { data: { projects: [{ id: "proj-1", name: "my-app", path: "/p" }] }, error: undefined },
			sessions: {
				data: {
					sessions: [
						{ id: "imported-1", projectId: "proj-1", harness: "codex", status: "idle", isTerminated: false, needsResume: true, updatedAt: "2026-10-18T10:00:00Z" },
						{ id: "standalone-1", harness: "claude-code", status: "idle", isTerminated: false, needsResume: true, updatedAt: "2026-10-18T10:00:00Z" },
					],
				},
				error: undefined,
			},
		});

		const { result } = renderHook(() => useRemoteHostWorkspacesQuery("test-host"), { wrapper });
		await waitFor(() => expect(result.current.isSuccess).toBe(true));

		const sessions = result.current.data?.flatMap((workspace) => workspace.sessions) ?? [];
		expect(sessions.map((session) => [session.id, session.needsResume])).toEqual([
			["imported-1", true],
			["standalone-1", true],
		]);
	});

	it("localizes the standalone workspace name", async () => {
		await appI18n.changeLanguage("zh-CN");
		respondWith({
			sessions: {
				data: {
					sessions: [
						{
							id: "standalone-1",
							harness: "codex",
							status: "working",
							isTerminated: false,
							updatedAt: "2026-06-10T16:15:04Z",
						},
					],
				},
				error: undefined,
			},
		});

		try {
			const { result } = renderHook(() => useRemoteHostWorkspacesQuery("test-host"), { wrapper });
			await waitFor(() => expect(result.current.isSuccess).toBe(true));

			expect(result.current.data?.[0]).toMatchObject({ name: "会话" });
			expect(result.current.data?.[0].sessions[0]).toMatchObject({ workspaceName: "会话" });
		} finally {
			await appI18n.changeLanguage("en");
		}
	});

	it("maps each session's prs straight from the session list", async () => {
		respondWith({
			projects: { data: { projects: [{ id: "proj-1", name: "my-app", path: "/p" }] }, error: undefined },
			sessions: {
				data: {
					sessions: [
						{
							id: "sess-1",
							projectId: "proj-1",
							status: "pr_open",
							isTerminated: false,
							updatedAt: "2026-06-10T16:15:04Z",
							prs: [
								{
									number: 278,
									state: "open",
									url: "u",
									ci: "passing",
									review: "approved",
									mergeability: "clean",
									reviewComments: false,
									updatedAt: "2026-06-10T16:15:04Z",
								},
							],
						},
						{
							id: "sess-2",
							projectId: "proj-1",
							status: "working",
							isTerminated: false,
							updatedAt: "2026-06-10T16:15:04Z",
						},
					],
				},
				error: undefined,
			},
		});

		const { result } = renderHook(() => useRemoteHostWorkspacesQuery("test-host"), { wrapper });
		await waitFor(() => expect(result.current.isSuccess).toBe(true));

		const sessions = result.current.data?.[0].sessions ?? [];
		expect(sessions[0].prs).toEqual([
			{
				number: 278,
				state: "open",
				url: "u",
				ci: "passing",
				review: "approved",
				mergeability: "clean",
				reviewComments: false,
				updatedAt: "2026-06-10T16:15:04Z",
			},
		]);
		// A session with no PRs maps to an empty stack, so the empty states render.
		expect(sessions[1].prs).toEqual([]);
	});

	it("preserves backend merged status for terminated merged sessions", async () => {
		respondWith({
			projects: { data: { projects: [{ id: "proj-1", name: "my-app", path: "/p" }] }, error: undefined },
			sessions: {
				data: {
					sessions: [
						{
							id: "sess-1",
							projectId: "proj-1",
							status: "merged",
							isTerminated: true,
							updatedAt: "2026-06-10T16:15:04Z",
						},
					],
				},
				error: undefined,
			},
		});

		const { result } = renderHook(() => useRemoteHostWorkspacesQuery("test-host"), { wrapper });
		await waitFor(() => expect(result.current.isSuccess).toBe(true));

		expect(result.current.data?.[0].sessions[0].status).toBe("merged");
		expect(result.current.data?.[0].sessions[0].isTerminated).toBe(true);
	});

	it("falls back to terminated for terminated sessions without a known backend status", async () => {
		respondWith({
			projects: { data: { projects: [{ id: "proj-1", name: "my-app", path: "/p" }] }, error: undefined },
			sessions: {
				data: {
					sessions: [
						{
							id: "sess-1",
							projectId: "proj-1",
							status: "bogus",
							isTerminated: true,
							updatedAt: "2026-06-10T16:15:04Z",
						},
					],
				},
				error: undefined,
			},
		});

		const { result } = renderHook(() => useRemoteHostWorkspacesQuery("test-host"), { wrapper });
		await waitFor(() => expect(result.current.isSuccess).toBe(true));

		expect(result.current.data?.[0].sessions[0].status).toBe("terminated");
		expect(result.current.data?.[0].sessions[0].isTerminated).toBe(true);
	});

	it("surfaces a projects fetch error", async () => {
		const failure = new TypeError("Failed to fetch");
		respondWith({ projects: { data: undefined, error: failure } });

		const { result } = renderHook(() => useRemoteHostWorkspacesQuery("test-host"), { wrapper });

		await waitFor(() => expect(result.current.isError).toBe(true), { timeout: 3_000 });
		expect(result.current.error).toBe(failure);
	});

	it("surfaces a sessions fetch error even when projects load", async () => {
		const failure = new Error("sessions backend down");
		respondWith({
			projects: { data: { projects: [{ id: "proj-1", name: "my-app", path: "/p" }] }, error: undefined },
			sessions: { data: undefined, error: failure },
		});

		const { result } = renderHook(() => useRemoteHostWorkspacesQuery("test-host"), { wrapper });

		await waitFor(() => expect(result.current.isError).toBe(true), { timeout: 3_000 });
		expect(result.current.error).toBe(failure);
	});

	it("reads a hosted session without contacting the laptop or AO Cloud", async () => {
		remoteGetMock.mockImplementation(async (path: string) => path.endsWith("/projects")
			? { data: { projects: [{ id: "p", name: "Hosted", path: "/host/repo" }] } }
			: { data: { sessions: [{ id: "s", projectId: "p", kind: "worker", status: "working" }] } });
		const { result } = renderHook(() => useWorkspaceSession("s", "box-a"), { wrapper });
		await waitFor(() => expect(result.current.data?.id).toBe("s"));
		expect(result.current.data?.hostId).toBe("box-a");
		expect(getMock).not.toHaveBeenCalled();
	});

	it("reads a hosted project from its selected daemon without querying local or cloud", async () => {
		remoteGetMock.mockImplementation(async (path: string) => path.endsWith("/projects")
			? { data: { projects: [{ id: "p", name: "Hosted", path: "/host/repo" }] } }
			: { data: { sessions: [{ id: "s", projectId: "p", kind: "worker", status: "working" }] } });
		const { result } = renderHook(() => useWorkspaceScope("p", "s", "box-a"), { wrapper });
		await waitFor(() => expect(result.current.data?.session?.id).toBe("s"));
		expect(result.current.data?.project?.name).toBe("Hosted");
		expect(remoteGetMock).toHaveBeenCalledTimes(2);
		expect(getMock).not.toHaveBeenCalled();
	});

	it.each([
		{ kind: "orchestrator", isTerminated: false, expected: false },
		{ kind: "orchestrator", isTerminated: true, expected: false },
		{ kind: "worker", isTerminated: false, expected: true },
		{ kind: "worker", isTerminated: true, expected: true },
		{ kind: undefined, isTerminated: false, expected: true },
	])("projects worker presence for $kind, terminated=$isTerminated", async ({ kind, isTerminated, expected }) => {
		respondWith({
			projects: { data: { projects: [{ id: "p", name: "project", path: "/repo" }] } },
			sessions: { data: { sessions: [{ id: "s", projectId: "p", kind, isTerminated, status: "working" }] } },
		});
		const { result } = renderHook(() => useWorkspaceScope("p", undefined, "test-host"), { wrapper });
		await waitFor(() => expect(result.current.isSuccess).toBe(true));
		expect(result.current.data?.hasWorkerSessions).toBe(expected);
		expect(result.current.data?.project).not.toHaveProperty("sessions");
	});
});

describe("useWorkspacePolling", () => {
	it("never polls a local daemon regardless of subscriber count", async () => {
		vi.useFakeTimers();
		try {
			respondWith({});
			const queryClient = new QueryClient({ defaultOptions: { queries: { retryDelay: 0 } } });
			const shared = ({ children }: { children: ReactNode }) => (
				<QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
			);
			renderHook(
				() => {
					useWorkspacePolling();
					useUnscopedWorkspaceQuery();
					useUnscopedWorkspaceQuery();
				},
				{ wrapper: shared },
			);
			await vi.advanceTimersByTimeAsync(0);
			const sessionFetches = () => getMock.mock.calls.filter(([url]) => url === "/api/v1/sessions").length;
			expect(sessionFetches()).toBe(0);
			await vi.advanceTimersByTimeAsync(15_000);
			expect(sessionFetches()).toBe(0);
			await vi.advanceTimersByTimeAsync(15_000);
			expect(sessionFetches()).toBe(0);
		} finally {
			vi.useRealTimers();
		}
	});
});
