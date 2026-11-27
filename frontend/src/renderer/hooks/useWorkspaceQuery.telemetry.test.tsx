import { act, renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { expect, it, vi } from "vitest";

const { getMock, captureMock } = vi.hoisted(() => ({ getMock: vi.fn(), captureMock: vi.fn() }));
vi.mock("../lib/api-client", () => ({ apiClient: { GET: getMock }, hasTrustedApiBaseUrl: () => true }));
vi.mock("../lib/telemetry", () => ({ captureRendererEvent: captureMock }));
vi.mock("./useCloudCp", () => ({ useCloudCp: () => ({ ready: false }) }));
vi.mock("./useCloudOrg", () => ({ useCloudOrg: () => ({ ready: false }) }));

import { useWorkspaceQuery } from "./useWorkspaceQuery";

// Unknown-field warnings are deduplicated for the module's lifetime. Give
// their assertions a fresh module, independent of other mapping fixtures.
it("reports unknown session fields once across repeated workspace reads", async () => {
	getMock.mockImplementation(async (url: string) => {
		if (url === "/api/v1/projects") return { data: { projects: [{ id: "p1", name: "Project" }] } };
		if (url === "/api/v1/sessions") return { data: { sessions: [{
			id: "s1", projectId: "p1", harness: "codex", status: "bogus", isTerminated: false,
		}] } };
		throw new Error(`unexpected GET ${url}`);
	});
	const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
	const wrapper = ({ children }: { children: ReactNode }) =>
		<QueryClientProvider client={queryClient}>{children}</QueryClientProvider>;
	const { result } = renderHook(() => useWorkspaceQuery(), { wrapper });
	await waitFor(() => expect(result.current.isSuccess).toBe(true));
	expect(result.current.data?.[0].sessions[0]).toMatchObject({ status: "unknown" });
	expect(captureMock).toHaveBeenCalledWith("ao.renderer.session_state_unknown", {
		field: "status", reason: "unrecognized",
	});
	expect(captureMock).toHaveBeenCalledWith("ao.renderer.session_state_unknown", {
		field: "activity", reason: "missing",
	});
	expect(captureMock).toHaveBeenCalledTimes(2);
	await act(async () => { await result.current.refetch(); });
	expect(getMock).toHaveBeenCalledTimes(4);
	expect(captureMock).toHaveBeenCalledTimes(2);
});
