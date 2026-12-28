import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createHashHistory } from "@tanstack/react-router";
import { act, renderHook as testRenderHook } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useUiStore } from "../stores/ui-store";
import { useSessionLinkNavigation } from "./use-session-link-navigation";

function renderHook<T>(hook: () => T, options?: Parameters<typeof testRenderHook>[1]) {
	const client = new QueryClient();
	return testRenderHook(hook, { wrapper: ({ children }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>, ...options });
}

const mocks = vi.hoisted(() => ({ navigate: vi.fn(), workspace: vi.fn(), get: vi.fn(), history: undefined as unknown as ReturnType<typeof createHashHistory> }));
vi.mock("@tanstack/react-router", async (original) => ({ ...await original<typeof import("@tanstack/react-router")>(), useRouter: () => ({ history: mocks.history }) }));
vi.mock("./host-clients", () => ({ connectionRevisionForHost: () => 1, baseUrlForHost: () => "http://proxy", clientForSessionHost: () => ({ GET: mocks.get }) }));
vi.mock("./navigate-to-session", () => ({ useNavigateToSession: () => mocks.navigate }));
vi.mock("../hooks/useWorkspaceQuery", () => ({
	useWorkspaceQuery: () => mocks.workspace(),
	remoteWorkspaceQueryKey: (hostId: string) => ["remote-workspaces", hostId],
}));

describe("useSessionLinkNavigation", () => {
	beforeEach(() => {
		window.history.replaceState(null, "", "#/start");
		mocks.history = createHashHistory();
		mocks.get.mockReset();
		mocks.navigate.mockReset();
		mocks.workspace.mockClear();
		useUiStore.setState({ globalToast: null, globalToasts: [], globalToastSequence: 0, workspaceFileOpenRequest: null });
		mocks.workspace.mockReturnValue({
			isSuccess: true,
			data: [
				{ id: "other-project", sessions: [{ id: "other-session", isTerminated: false }] },
				{ id: "project", sessions: [{ id: "session", title: "renamed", isTerminated: false }, { id: "terminated", isTerminated: true }] },
			],
		});
	});
	afterEach(() => { mocks.history.destroy(); vi.unstubAllEnvs(); });

	function remoteLink() {
		const client = new QueryClient();
		client.setQueryData(["remote-workspaces", "box-a"], [{ id: "project", sessions: [] }]);
		const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
		return renderHook(() => useSessionLinkNavigation("box-a"), { wrapper });
	}

	it("routes a bare encoded HTML link to its verified artifact owner", async () => {
		const path = "nested/Bridge report.HTM";
		mocks.get.mockResolvedValue({ data: { session: { id: "owner", projectId: "project", artifactFiles: [{ id: "bridge", path }] } } });
		const { result } = remoteLink();
		await act(async () => expect(result.current("ao://sessions/project/owner/artifacts/nested/Bridge%20report.HTM")).toBe(true));
		expect(mocks.navigate).toHaveBeenCalledWith("project", "owner", "box-a");
		expect(useUiStore.getState().workspaceFileOpenRequest).toMatchObject({ sessionId: "owner", hostId: "box-a", source: "artifact",
			artifact: { artifactId: "bridge", projectId: "project", path } });
	});

	it("verifies an omitted task agent and opens its retained artifact with the right owner", async () => {

		mocks.get.mockResolvedValue({ data: { session: { id: "agent", projectId: "project", taskParentId: "lead", isTerminated: true, taskAgentArchived: true } } });
		const { result } = remoteLink();
		await act(async () => expect(result.current("ao://sessions/project/agent/artifacts/my%20report.md")).toBe(true));
		expect(mocks.get).toHaveBeenCalledWith("/api/v1/sessions/{sessionId}", expect.objectContaining({ params: { path: { sessionId: "agent" } } }));
		mocks.history.flush();
		expect(window.location.hash).toBe("#/host/box-a/project/project/session/lead?agent=agent");
		expect(mocks.navigate).not.toHaveBeenCalled();
		expect(useUiStore.getState().workspaceFileOpenRequest).toMatchObject({ sessionId: "agent", hostId: "box-a", source: "artifact", path: "my report.md" });
		expect(useUiStore.getState().globalToasts).toEqual([]);
	});

	it("opens a verified task-agent transcript omitted from navigation", async () => {
		mocks.get.mockResolvedValue({ data: { session: { id: "agent", projectId: "project", taskParentId: "lead" } } });
		const { result } = remoteLink();
		await act(async () => result.current("ao://sessions/project/agent"));
		expect(mocks.navigate).toHaveBeenCalledWith("project", "agent", "box-a");
	});
	it("also verifies the agent's artifact owner when the task agent is already cached", async () => {
		mocks.get.mockResolvedValue({ data: { session: { id: "agent", projectId: "project", taskParentId: "lead" } } });

		const client = new QueryClient();
		client.setQueryData(["remote-workspaces", "box-a"], [{ id: "project", sessions: [{ id: "agent", taskParentId: "lead" }] }]);
		const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
		const { result } = renderHook(() => useSessionLinkNavigation("box-a"), { wrapper });
		await act(async () => expect(result.current("ao://sessions/project/agent/artifacts/report.md")).toBe(true));
		mocks.history.flush();
		expect(window.location.hash).toBe("#/host/box-a/project/project/session/lead?agent=agent");
		expect(mocks.navigate).not.toHaveBeenCalled();
		expect(useUiStore.getState().workspaceFileOpenRequest).toMatchObject({ sessionId: "agent", hostId: "box-a", source: "artifact", path: "report.md" });
		expect(mocks.get).toHaveBeenCalledOnce();
	});

	it("keeps repeated artifact clicks on the selected agent route", async () => {

		mocks.history.push("/host/box-a/project/project/session/lead?agent=agent");
		mocks.history.flush();
		const index = mocks.history.location.state.__TSR_index;
		mocks.get.mockResolvedValue({ data: { session: { id: "agent", projectId: "project", taskParentId: "lead" } } });
		const { result } = remoteLink();
		await act(async () => result.current("ao://sessions/project/agent/artifacts/report.md"));
		mocks.history.flush();
		expect(mocks.history.location.state.__TSR_index).toBe(index);
		expect(useUiStore.getState().workspaceFileOpenRequest).toMatchObject({ sessionId: "agent", hostId: "box-a", source: "artifact", path: "report.md" });
	});

	it("opens a standalone task agent's artifact beside its transcript", async () => {

		mocks.get.mockResolvedValue({ data: { session: { id: "agent", taskParentId: "scratch" } } });
		const { result } = remoteLink();
		await act(async () => result.current("ao://sessions/__standalone__/agent/artifacts/report.md"));
		mocks.history.flush();
		expect(window.location.hash).toBe("#/host/box-a/session/scratch?agent=agent");
		expect(useUiStore.getState().workspaceFileOpenRequest).toMatchObject({ sessionId: "agent", hostId: "box-a", source: "artifact", path: "report.md" });
	});

	it.each([
		{ data: { session: { id: "agent", projectId: "different-project" } } },
		{ data: { session: { id: "other", projectId: "project" } } },
		{ error: { code: "NOT_FOUND" } },
		{ error: { code: "UNAUTHORIZED" } },
	])("does not open an unverified remote owner: %j", async response => {
		mocks.get.mockResolvedValue(response);
		const { result } = remoteLink();
		await act(async () => result.current("ao://sessions/project/agent/artifacts/report.md"));
		expect(mocks.navigate).not.toHaveBeenCalled();
		expect(window.location.hash).toBe("#/start");
		expect(useUiStore.getState().globalToasts.at(-1)?.tone).toBe("error");
	});

	it("selects the exact cross-project session by stable ID", () => {
		const { result } = renderHook(() => useSessionLinkNavigation());
		act(() => expect(result.current("ao://sessions/other-project/other-session")).toBe(true));
		expect(mocks.navigate).toHaveBeenCalledWith("other-project", "other-session");
		expect(useUiStore.getState().globalToasts).toEqual([]);
	});

	it("resolves a remote chat link on its source host without querying local or Cloud", () => {
		mocks.workspace.mockReturnValue({ isSuccess: true, data: [{ id: "project", sessions: [{ id: "session", isTerminated: true }] }] });
		const queryClient = new QueryClient();
		queryClient.setQueryData(["remote-workspaces", "box-a"], [{ id: "project", sessions: [{ id: "session", isTerminated: false }] }]);
		queryClient.setQueryData(["remote-workspaces", "box-b"], [{ id: "project", sessions: [{ id: "session", isTerminated: true }] }]);
		const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>;
		const { result } = renderHook(() => useSessionLinkNavigation("box-a"), { wrapper });
		act(() => expect(result.current("ao://sessions/project/session")).toBe(true));
		expect(mocks.navigate).toHaveBeenCalledWith("project", "session", "box-a");
		expect(mocks.workspace).not.toHaveBeenCalled();
	});

	it("shows feedback instead of navigating to a terminated session", () => {
		const { result } = renderHook(() => useSessionLinkNavigation());
		act(() => expect(result.current("ao://sessions/project/terminated")).toBe(false));
		act(() => expect(result.current("ao://sessions/project/terminated")).toBe(false));
		expect(mocks.navigate).not.toHaveBeenCalled();
		expect(useUiStore.getState().globalToasts).toEqual([
			expect.objectContaining({
				title: "Session terminated is terminated",
				nonce: 2,
				placement: "top-center",
				dismissible: true,
				durationMs: 5_000,
				dedupeKey: "session-link:project:terminated",
			}),
		]);
	});

	it("navigates to the session and requests the artifact open, even after termination", () => {
		useUiStore.setState({ workspaceFileOpenRequest: null });
		const { result } = renderHook(() => useSessionLinkNavigation());
		act(() => expect(result.current("ao://sessions/project/terminated/artifacts/plans/my%20plan.md")).toBe(true));
		expect(mocks.navigate).toHaveBeenCalledWith("project", "terminated");
		expect(useUiStore.getState().workspaceFileOpenRequest).toEqual(expect.objectContaining({
			sessionId: "terminated",
			path: "plans/my plan.md",
			source: "artifact",
		}));
		expect(useUiStore.getState().globalToasts).toEqual([]);
	});

	it.each([
		["ao://sessions/project/missing", "missing or is not accessible"],
		["ao://sessions/project/session/kill", "malformed or unsupported"],
	])("rejects %s with actionable feedback", (url, message) => {
		const { result } = renderHook(() => useSessionLinkNavigation());
		act(() => expect(result.current(url)).toBe(false));
		expect(mocks.navigate).not.toHaveBeenCalled();
		expect(useUiStore.getState().globalToasts.at(-1)).toEqual(expect.objectContaining({
			title: expect.stringContaining(message),
			tone: "error",
			placement: "top-center",
			dismissible: true,
			dedupeKey: "session-link:error",
		}));
	});

	it("does not navigate when the workspace cannot be verified", () => {
		mocks.workspace.mockReturnValue({ isSuccess: false, data: undefined });
		const { result } = renderHook(() => useSessionLinkNavigation());
		act(() => expect(result.current("ao://sessions/project/session")).toBe(false));
		expect(useUiStore.getState().globalToasts.at(-1)?.title).toContain("daemon connection");
	});
});

it("does not apply artifact navigation after the reader leaves the source route", async () => {
	const history = createHashHistory();
	mocks.history = history;
	let finish!: (response: unknown) => void;
	mocks.get.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
	const client = new QueryClient();
	client.setQueryData(["remote-workspaces", "box-a"], [{ id: "project", sessions: [] }]);
	const { result } = renderHook(() => useSessionLinkNavigation("box-a"), { wrapper: ({ children }) => <QueryClientProvider client={client}>{children}</QueryClientProvider> });
	useUiStore.setState({ workspaceFileOpenRequest: null });
	act(() => { result.current("ao://sessions/project/agent/artifacts/report.md"); });
	history.push("/elsewhere");
	await act(async () => { finish({ data: { session: { id: "agent", projectId: "project" } } }); });
	expect(useUiStore.getState().workspaceFileOpenRequest).toBeNull();
	history.destroy();
});
