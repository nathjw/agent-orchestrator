import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";
import { chatFixtureEmpty } from "../lib/chat-fixture";

const { patch } = vi.hoisted(() => ({ patch: vi.fn() }));
vi.mock("../lib/api-client", () => ({
	apiClient: { PATCH: patch },
	apiErrorMessage: () => "Failed", apiErrorCode: () => undefined,
}));
import { conversationQueryKey, useConversationCommands } from "./useConversation";

describe("confirmed conversation permissions", () => {
	it("preserves a newer phone policy when toggling Fast from a stale snapshot", async () => {
		const client = new QueryClient();
		const settings = { approvalMode: "default" as const };
		const key = conversationQueryKey("session-a");
		client.setQueryData(key, { pages: [{ ...chatFixtureEmpty, settings }], pageParams: [undefined] });
		patch.mockResolvedValueOnce({ data: { approvalMode: "accept-edits", fastMode: true } });
		const wrapper = ({ children }: { children: ReactNode }) =>
			<QueryClientProvider client={client}>{children}</QueryClientProvider>;
		const { result } = renderHook(() => useConversationCommands("session-a"), { wrapper });
		act(() => result.current.chooseSettings({ ...settings, fastMode: true }));
		await waitFor(() => expect(patch).toHaveBeenCalledWith(expect.anything(), expect.objectContaining({
			body: { approvalMode: "default", fastMode: true, preserveApprovalMode: true },
		})));
		await waitFor(() => expect(client.getQueryData(key)).toMatchObject({
			pages: [{ settings: { approvalMode: "accept-edits", fastMode: true } }],
		}));
	});

	it("updates the confirmed policy before enabling controls, without waiting on a slow snapshot refresh", async () => {
		let finish!: (value: unknown) => void;
		patch.mockReturnValue(new Promise((resolve) => { finish = resolve; }));
		const client = new QueryClient();
		const snapshot = { ...chatFixtureEmpty, sessionId: "session-a", settings: { approvalMode: "default" } };
		client.setQueryData(conversationQueryKey("session-a"), { pages: [snapshot], pageParams: [undefined] });
		vi.spyOn(client, "invalidateQueries").mockReturnValue(new Promise(() => {}));
		const wrapper = ({ children }: { children: ReactNode }) =>
			<QueryClientProvider client={client}>{children}</QueryClientProvider>;
		const { result, rerender } = renderHook(({ id }) => useConversationCommands(id), { wrapper, initialProps: { id: "session-a" } });
		act(() => result.current.chooseSettings({ approvalMode: "auto" }, "approvalMode"));
		await waitFor(() => expect(patch).toHaveBeenCalledWith(expect.anything(), expect.objectContaining({ body: { approvalMode: "auto" } })));
		await waitFor(() => expect(result.current.choosingSettings).toBe(true));
		// Navigation during the write must not update the newly opened session.
		rerender({ id: "session-b" });
		expect(result.current.choosingSettings).toBe(false);
		rerender({ id: "session-a" });
		expect(result.current.choosingSettings).toBe(true);
		rerender({ id: "session-b" });
		await act(async () => { finish({ data: { approvalMode: "auto" } }); });
		await waitFor(() => expect(result.current.choosingSettings).toBe(false));
		expect(client.getQueryData(conversationQueryKey("session-a"))).toMatchObject({
			pages: [{ settings: { approvalMode: "auto" } }],
		});
		expect(client.getQueryData(conversationQueryKey("session-b"))).toBeUndefined();
	});
});
