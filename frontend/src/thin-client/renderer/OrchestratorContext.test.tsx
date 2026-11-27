import { act, cleanup, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { OrchestratorResetDialog, useOrchestratorContextEntries, useOrchestratorResetStore } from "./OrchestratorContext";
import { useUiStore } from "../../renderer/stores/ui-store";
import type { WorkspaceSession } from "../../renderer/types/workspace";

const mocks = vi.hoisted(() => ({ post: vi.fn(), open: vi.fn(), navigate: vi.fn() }));
vi.mock("@tanstack/react-router", () => ({ useNavigate: () => mocks.navigate }));
vi.mock("../../renderer/lib/host-clients", () => ({ clientForHost: (hostId: string) => {
	if (hostId !== "asb") throw new Error("Wrong host");
	return { POST: mocks.post };
} }));
vi.mock("../../renderer/lib/remote-orchestrator", () => ({ openRemoteOrchestrator: mocks.open }));
vi.mock("../../renderer/hooks/useWorkspaceQuery", () => ({ workspaceQueryKeyForHost: (hostId: string) => ["workspace", hostId] }));

const session = { id: "orch-old", workspaceId: "project", hostId: "asb", kind: "orchestrator", mode: "chat", isTerminated: false } as WorkspaceSession;
function setup() {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
	return { client, wrapper: ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider> };
}
afterEach(() => {
	cleanup(); vi.clearAllMocks();
	useOrchestratorResetStore.getState().close();
	useUiStore.setState({ restartingProjectIds: new Set() });
});

it("offers reset and reminders only for live remote project orchestrators", () => {
	const { wrapper } = setup();
	const { result, rerender } = renderHook(({ value }) => useOrchestratorContextEntries(value), { initialProps: { value: session }, wrapper });
	expect(result.current.map((entry) => entry.id)).toEqual(["orchestrator-remind", "orchestrator-reset"]);
	for (const value of [{ ...session, kind: "worker" }, { ...session, isTerminated: true }, { ...session, hostId: undefined }]) {
		rerender({ value: value as WorkspaceSession }); expect(result.current).toEqual([]);
	}
});

it("reminds the same orchestrator on its owning host and reports daemon errors", async () => {
	const { wrapper } = setup();
	const toast = vi.spyOn(useUiStore.getState(), "showGlobalToast");
	mocks.post.mockResolvedValueOnce({});
	const { result } = renderHook(() => useOrchestratorContextEntries(session), { wrapper });
	act(() => { const entry = result.current[0]; if (entry.kind === "item") entry.onSelect?.(); });
	await waitFor(() => expect(toast).toHaveBeenCalledWith("Orchestrator reminder sent", expect.any(String)));
	expect(mocks.post).toHaveBeenCalledWith("/api/v1/orchestrators/{id}/remind", { params: { path: { id: "orch-old" } } });
	expect(mocks.open).not.toHaveBeenCalled();
	mocks.post.mockResolvedValueOnce({ error: { message: "Upgrade the daemon", code: "ORCHESTRATOR_REMIND_UNSUPPORTED", requestId: "req-1" } });
	act(() => { const entry = result.current[0]; if (entry.kind === "item") entry.onSelect?.(); });
	await waitFor(() => expect(toast).toHaveBeenCalledWith("Could not remind orchestrator", expect.stringContaining("Upgrade the daemon"), "error"));
	toast.mockRestore();
});

it("keeps reset behind confirmation and cancel leaves the session alone", () => {
	const { wrapper } = setup();
	useOrchestratorResetStore.getState().request({ hostId: "asb", projectId: "project", sessionId: "orch-old" });
	render(<OrchestratorResetDialog />, { wrapper });
	expect(screen.getByText(/Previous conversation history/)).toBeVisible();
	expect(mocks.open).not.toHaveBeenCalled();
	fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
	expect(useOrchestratorResetStore.getState().target).toBeUndefined();
	expect(mocks.open).not.toHaveBeenCalled();
});

it("requests a fresh session with project defaults and navigates to its host-scoped route", async () => {
	const { wrapper, client } = setup();
	const invalidate = vi.spyOn(client, "invalidateQueries");
	mocks.open.mockResolvedValue("orch-new");
	useOrchestratorResetStore.getState().request({ hostId: "asb", projectId: "project", sessionId: "orch-old" });
	render(<OrchestratorResetDialog />, { wrapper });
	fireEvent.click(screen.getByRole("button", { name: "Reset orchestrator" }));
	await waitFor(() => expect(mocks.navigate).toHaveBeenCalledWith({ to: "/host/$hostId/project/$projectId/session/$sessionId", params: { hostId: "asb", projectId: "project", sessionId: "orch-new" } }));
	expect(mocks.open).toHaveBeenCalledWith("asb", "project", undefined, undefined, true, "restart");
	expect(invalidate).toHaveBeenCalledWith({ queryKey: ["workspace", "asb"] });
	expect(useOrchestratorResetStore.getState().target).toBeUndefined();
});

it("keeps a failed reset visible and releases pending state for retry", async () => {
	const { wrapper } = setup();
	mocks.open.mockRejectedValue(new Error("Dirty workspace must be preserved"));
	useOrchestratorResetStore.getState().request({ hostId: "asb", projectId: "project", sessionId: "orch-old" });
	render(<OrchestratorResetDialog />, { wrapper });
	fireEvent.click(screen.getByRole("button", { name: "Reset orchestrator" }));
	await waitFor(() => expect(screen.getByText("Dirty workspace must be preserved")).toBeVisible());
	expect(screen.getByRole("button", { name: "Reset orchestrator" })).toBeEnabled();
	expect(useUiStore.getState().restartingProjectIds.size).toBe(0);
	expect(mocks.navigate).not.toHaveBeenCalled();
});
