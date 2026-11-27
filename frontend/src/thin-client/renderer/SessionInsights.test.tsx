import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, expect, it, vi } from "vitest";
import { SessionInsights } from "./SessionInsights";
import { useSessionInsightsStore } from "../../renderer/stores/session-insights-store";
const get = vi.hoisted(() => vi.fn());
vi.mock("../../renderer/lib/host-clients", () => ({
	clientForHost: (id: string) => {
		if (id !== "asb") throw new Error("Wrong host");
		return { GET: get };
	},
}));
afterEach(() => {
	cleanup();
	useSessionInsightsStore.getState().close();
	get.mockReset();
});
function open(view: "context" | "timeline") {
	useSessionInsightsStore.getState().open({ hostId: "asb", sessionId: "child", title: "Review", view });
	render(
		<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
			<SessionInsights />
		</QueryClientProvider>,
	);
}
it("separates measured allocation from searchable request text and never sends work", async () => {
	get.mockResolvedValue({
		data: {
			sessionId: "child",
			live: false,
			warnings: ["Last reported allocation"],
			usage: { contextUsed: 20, contextWindow: 100 },
			allocation: { categories: [{ name: "Messages", tokens: 20 }] },
			text: {
				source: "claude-native-request",
				complete: true,
				observedAt: "2026-11-25T00:00:00Z",
				sources: [
					{
						id: "sys",
						title: "System",
						kind: "system_prompt",
						raw: "Native rules",
						rawSource: "native",
						text: "Native rules",
						bytes: 12,
						truncated: false,
					},
					{
						id: "tool",
						title: "Read",
						kind: "tool_definition",
						raw: { name: "Read", input_schema: { type: "object" } },
						rawSource: "native",
						text: '{"name":"Read","description":"Read a file","input_schema":{"type":"object"}}',
						bytes: 80,
						truncated: false,
					},
					{
						id: "user",
						title: "User",
						kind: "user_request",
						role: "user",
						raw: { role: "user", content: "Review change" },
						rawSource: "native",
						text: "Review change",
						bytes: 13,
						truncated: false,
					},
				],
			},
		},
	});
	open("context");
	expect(await screen.findByRole("button", { name: "Raw JSON" })).toHaveAttribute("aria-pressed", "true");
	fireEvent.click(screen.getByRole("button", { name: "Parsed text" }));
	expect(await screen.findByText("Native rules")).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: "Tool definitions (1)" }));
	expect(await screen.findByRole("heading", { name: "Input schema" })).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: "System & context (1)" }));
	expect(await screen.findByText("Native rules")).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: "All (3)" }));
	fireEvent.change(screen.getByRole("textbox", { name: "Search context text" }), { target: { value: "Review change" } });
	expect(await screen.findByText("Review change")).toBeVisible();
	expect(screen.queryByText("Native rules")).not.toBeInTheDocument();
	expect(get).toHaveBeenCalledWith("/api/v1/sessions/{sessionId}/context", { params: { path: { sessionId: "child" } } });
	fireEvent.keyDown(document, { key: "Escape" });
	await waitFor(() => expect(useSessionInsightsStore.getState().target).toBeUndefined());
});
it("starts compact, expands requests and shows tool details", async () => {
	const base = { status: "completed", startedAt: "2026-11-25T00:00:00Z", endedAt: "2026-11-25T00:00:10Z", truncated: false };
	get.mockResolvedValue({
		data: {
			sessionId: "child",
			items: [
				{ ...base, id: "r", kind: "request", title: "Review code" },
				{ ...base, id: "tool", parentId: "r", kind: "command", title: "git status", detail: { command: "git status", output: "clean" } },
			],
			usage: [],
			hasMore: false,
			oldestSequence: 1,
			warnings: [],
		},
	});
	open("timeline");
	expect(await screen.findByRole("button", { name: /^Review code$/ })).toBeVisible();
	expect(screen.queryByRole("button", { name: /^git status$/ })).not.toBeInTheDocument();
	fireEvent.click(screen.getByRole("button", { name: "Expand Review code" }));
	fireEvent.click(await screen.findByRole("button", { name: /^git status$/ }));
	expect(await screen.findByText("clean", { exact: true })).toBeVisible();
});
it("closes inspection when router or sidebar-panel location changes without a hashchange", async () => {
	get.mockResolvedValue({ data: { sessionId: "child", items: [], usage: [], warnings: [], hasMore: false, oldestSequence: 0 } });
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	useSessionInsightsStore.getState().open({ hostId: "asb", sessionId: "child", view: "timeline" });
	const element = (navigationKey: string) => (
		<QueryClientProvider client={client}>
			<SessionInsights navigationKey={navigationKey} />
		</QueryClientProvider>
	);
	const view = render(element("session|"));
	expect(screen.getByRole("region", { name: "Session inspection" })).toBeVisible();
	view.rerender(element("session|appearance"));
	await waitFor(() => expect(useSessionInsightsStore.getState().target).toBeUndefined());
	expect(screen.queryByRole("region", { name: "Session inspection" })).not.toBeInTheDocument();
});

it("reads each reviewer's context and timeline with separate cache entries from its lead", async () => {
	get.mockImplementation(async (path, options) => {
		const id = options.params.path.reviewId;
		if (path.endsWith("/context")) return { data: {
			sessionId: id, live: false, warnings: [],
			text: { source: "recorded-conversation", sources: [{
				id: "message", title: `${id} request`, kind: "user_request",
				text: `Review instructions for ${id}`, raw: { text: `Review instructions for ${id}` },
				bytes: 30, truncated: false,
			}], warnings: [] },
		} };
		return { data: {
			sessionId: id, items: [{ id: "turn", kind: "request", title: `${id} review turn`, status: "completed",
				startedAt: "2026-11-27T00:00:00Z", endedAt: "2026-11-27T00:00:05Z" }],
			usage: [], warnings: [], hasMore: false, oldestSequence: 1,
		} };
	});
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	useSessionInsightsStore.getState().open({ hostId: "asb", sessionId: "lead", reviewId: "primary", title: "Reviewer", view: "context" });
	render(<QueryClientProvider client={client}><SessionInsights /></QueryClientProvider>);
	expect(await screen.findByText('"Review instructions for primary"', { exact: false })).toBeVisible();
	expect(get).toHaveBeenCalledWith("/api/v1/reviews/{reviewId}/context", { params: { path: { reviewId: "primary" } } });
	fireEvent.click(screen.getByRole("button", { name: "Timeline" }));
	expect(await screen.findByRole("button", { name: "primary review turn" })).toBeVisible();
	expect(get).toHaveBeenCalledWith("/api/v1/reviews/{reviewId}/timeline", { params: { path: { reviewId: "primary" }, query: {} } });
	act(() => useSessionInsightsStore.getState().open({ hostId: "asb", sessionId: "lead", reviewId: "supporting", title: "Reviewer 2", view: "context" }));
	expect(await screen.findByText('"Review instructions for supporting"', { exact: false })).toBeVisible();
	expect(screen.queryByText('"Review instructions for primary"', { exact: false })).not.toBeInTheDocument();
	fireEvent.click(screen.getByRole("button", { name: "Timeline" }));
	expect(await screen.findByRole("button", { name: "supporting review turn" })).toBeVisible();
	expect(get.mock.calls.every(([path]) => path.startsWith("/api/v1/reviews/"))).toBe(true);
});
