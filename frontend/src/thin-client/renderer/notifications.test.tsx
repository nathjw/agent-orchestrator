import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { useNotificationsQuery } from "../../renderer/hooks/useNotificationsQuery";
import { toWorkspaceSession } from "../../renderer/hooks/useWorkspaceQuery";
import { fetchNotificationsPage, type NotificationListStatus } from "../../renderer/lib/notifications";

vi.mock("../../renderer/lib/notifications", async (original) => ({
	...await original<typeof import("../../renderer/lib/notifications")>(),
	fetchNotificationsPage: vi.fn().mockResolvedValue({ notifications: [], unreadCount: 0, unresolvedCount: 0 }),
}));

afterEach(() => { cleanup(); vi.unstubAllEnvs(); vi.clearAllMocks(); });

function setup(status: NotificationListStatus) {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
	const view = renderHook(() => useNotificationsQuery(status), {
		wrapper: ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>,
	});
	return { ...view, client };
}

it("does not assume automatic review handling when an older thin host omits its policy", () => {
	const wire: Parameters<typeof toWorkspaceSession>[0] = {
		id: "worker", kind: "worker", mode: "chat", status: "idle", statusReadiness: "ready",
		activity: { state: "idle", lastActivityAt: "2026-11-27T00:00:00Z" }, prs: [],
		autoInjectReview: true, taskType: "implementation",
		taskEligibility: { implementationReview: true, autoMerge: true, autoFixCI: true, autoFixConflicts: true, autoFixReviewComments: true, requestedPrReview: false, requiresPr: true },
		autoInjectCI: true, autoReviewEnabled: false,
		chatProviderPreserved: false, isPinned: false, isTerminated: false, needsResume: false,
		kanbanColumn: "building", displayStatus: "Idle", outputType: "none",
		terminateOnPrMerge: false, workspacePublished: true,
		createdAt: "2026-11-27T00:00:00Z", updatedAt: "2026-11-27T00:00:00Z", lastEventAt: "2026-11-27T00:00:00Z",
	};
	delete (wire as Partial<typeof wire>).autoInjectReview;
	const project = { id: "project", name: "Project" };
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	expect(toWorkspaceSession(wire, project).autoInjectReview).toBeUndefined();
	vi.stubEnv("VITE_AO_THIN_CLIENT", "0");
	expect(toWorkspaceSession(wire, project).autoInjectReview).toBe(true);
});

it.each(["unread", "all"] as const)("keeps the thin local %s inbox empty without contacting a local daemon", async (status) => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	const { result, client } = setup(status);
	expect(result.current.isSuccess).toBe(true);
	expect(result.current.isLoading).toBe(false);
	expect(result.current.data?.pages).toEqual([{ notifications: [], unreadCount: 0, unresolvedCount: 0 }]);
	await act(async () => { await client.invalidateQueries(); });
	expect(fetchNotificationsPage).not.toHaveBeenCalled();
	client.clear();
});

it("retains the upstream local inbox query in the full desktop", async () => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "0");
	const { result, client } = setup("unread");
	await waitFor(() => expect(result.current.isSuccess).toBe(true));
	expect(fetchNotificationsPage).toHaveBeenCalledWith("unread", "", expect.any(AbortSignal));
	client.clear();
});
