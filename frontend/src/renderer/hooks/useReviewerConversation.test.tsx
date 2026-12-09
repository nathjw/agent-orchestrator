import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { expect, it, vi } from "vitest";
import { reviewerConversationQueryKey, useReviewerConversationCommands } from "./useReviewerConversation";

const mocks = vi.hoisted(() => ({ patch: vi.fn(), post: vi.fn(), client: vi.fn() }));
vi.mock("../lib/host-clients", () => ({ clientForSessionHost: mocks.client }));

it("keeps a settings response scoped to the review host that submitted it", async () => {
	let finish!: (value: { data: object }) => void;
	mocks.patch.mockReturnValue(new Promise((resolve) => { finish = resolve; }));
	mocks.client.mockReturnValue({ PATCH: mocks.patch });
	const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
	const invalidate = vi.spyOn(client, "invalidateQueries");
	const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
	const { result, rerender } = renderHook(({ hostId }) => useReviewerConversationCommands("same-review", hostId), {
		initialProps: { hostId: "host-a" }, wrapper,
	});
	act(() => result.current.chooseSettings({ model: "review-model", reasoningEffort: "high", approvalMode: "auto" }));
	await waitFor(() => expect(mocks.patch).toHaveBeenCalled());
	expect(mocks.client).toHaveBeenCalledWith("host-a");
	expect(mocks.patch).toHaveBeenCalledWith("/api/v1/reviews/{reviewId}/conversation/settings", {
		params: { path: { reviewId: "same-review" } },
		body: { model: "review-model", reasoningEffort: "high", approvalMode: "auto" },
	});
	rerender({ hostId: "host-b" });
	await act(async () => finish({ data: {} }));
	await waitFor(() => expect(invalidate).toHaveBeenCalledWith({ queryKey: reviewerConversationQueryKey("same-review", "host-a") }));
	expect(invalidate).not.toHaveBeenCalledWith({ queryKey: reviewerConversationQueryKey("same-review", "host-b") });
	client.clear();
});

it("restores the reviewer on its initiating host without resuming the worker", async () => {
	let finish!: (value: { data: object }) => void;
	mocks.post.mockReturnValue(new Promise((resolve) => { finish = resolve; }));
	mocks.client.mockReturnValue({ POST: mocks.post });
	const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
	const invalidate = vi.spyOn(client, "invalidateQueries");
	const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
	const { result, rerender } = renderHook(({ hostId }) => useReviewerConversationCommands("same-review", hostId), { initialProps: { hostId: "host-a" }, wrapper });
	act(() => result.current.resumeAgent("worker-1"));
	await waitFor(() => expect(result.current.resumingAgent).toBe(true));
	expect(mocks.post).toHaveBeenCalledWith("/api/v1/sessions/{sessionId}/reviews/restore", { params: { path: { sessionId: "worker-1" } } });
	rerender({ hostId: "host-b" });
	expect(result.current.resumingAgent).toBe(false);
	await act(async () => finish({ data: {} }));
	await waitFor(() => expect(invalidate).toHaveBeenCalledWith({ queryKey: ["session-reviews", "host-a", "worker-1"] }));
	expect(invalidate).toHaveBeenCalledWith({ queryKey: reviewerConversationQueryKey("same-review", "host-a") });
	expect(invalidate).not.toHaveBeenCalledWith({ queryKey: reviewerConversationQueryKey("same-review", "host-b") });
	client.clear();
});

it("surfaces a failed reviewer restore and permits retry", async () => {
	mocks.post.mockReset().mockResolvedValueOnce({ error: { error: { message: "Reviewer restore failed" } } }).mockResolvedValueOnce({ data: {} });
	mocks.client.mockReturnValue({ POST: mocks.post });
	const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
	const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
	const { result } = renderHook(() => useReviewerConversationCommands("review-1"), { wrapper });
	act(() => result.current.resumeAgent("worker-1"));
	await waitFor(() => expect(result.current.resumeError).toBeDefined());
	expect(result.current.resumingAgent).toBe(false);
	act(() => result.current.resumeAgent("worker-1"));
	await waitFor(() => expect(mocks.post).toHaveBeenCalledTimes(2));
	await waitFor(() => expect(result.current.resumeError).toBeUndefined());
	client.clear();
});

it.each(["host", "review"])("keeps compaction scoped to its initiating reviewer when switching %s", async (switchTarget) => {
	let finish!: (value: { data: object }) => void;
	mocks.post.mockReset().mockReturnValue(new Promise((resolve) => { finish = resolve; }));
	mocks.client.mockReturnValue({ POST: mocks.post });
	const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
	const invalidate = vi.spyOn(client, "invalidateQueries");
	const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
	const { result, rerender } = renderHook(({ reviewId, hostId }) => useReviewerConversationCommands(reviewId, hostId), {
		initialProps: { reviewId: "review-a", hostId: "host-a" }, wrapper,
	});
	act(() => result.current.compact());
	await waitFor(() => expect(result.current.compacting).toBe(true));
	expect(mocks.client).toHaveBeenCalledWith("host-a");
	expect(mocks.post).toHaveBeenCalledWith("/api/v1/reviews/{reviewId}/conversation/compact", { params: { path: { reviewId: "review-a" } } });
	expect(result.current.busy).toBe(false);
	rerender(switchTarget === "host" ? { reviewId: "review-a", hostId: "host-b" } : { reviewId: "review-b", hostId: "host-a" });
	expect(result.current.compacting).toBe(false);
	await act(async () => finish({ data: { tokensBefore: 15650 } }));
	await waitFor(() => expect(invalidate).toHaveBeenCalledWith({ queryKey: reviewerConversationQueryKey("review-a", "host-a") }));
	expect(invalidate).toHaveBeenCalledTimes(1);
	client.clear();
});

it.each([
	["CHAT_COMPACTION_UNSUPPORTED", "This agent cannot compact its history"],
	["CHAT_COMPACTION_BUSY", undefined],
	["INTERNAL_ERROR", undefined],
])("surfaces %s only for the affected reviewer and allows retry", async (code, unavailable) => {
	mocks.post.mockReset().mockResolvedValueOnce({ error: { code, message: "Compaction refused" } }).mockResolvedValueOnce({ data: {} });
	mocks.client.mockReturnValue({ POST: mocks.post });
	const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
	const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
	const { result, rerender } = renderHook(({ reviewId }) => useReviewerConversationCommands(reviewId, "host-a"), { initialProps: { reviewId: "review-a" }, wrapper });
	act(() => result.current.compact());
	await waitFor(() => expect(result.current.error).toBe("Compaction refused"));
	expect(result.current.compactUnavailable).toBe(unavailable);
	expect(result.current.compacting).toBe(false);
	rerender({ reviewId: "review-b" });
	expect(result.current.error).toBeUndefined();
	expect(result.current.compactUnavailable).toBeUndefined();
	rerender({ reviewId: "review-a" });
	act(() => result.current.compact());
	await waitFor(() => expect(mocks.post).toHaveBeenCalledTimes(2));
	await waitFor(() => expect(result.current.error).toBeUndefined());
	client.clear();
});
