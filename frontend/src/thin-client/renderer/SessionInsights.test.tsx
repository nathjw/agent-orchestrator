import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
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
					{ id: "sys", title: "System", kind: "system", text: "Native rules", bytes: 12, truncated: false },
					{
						id: "tool",
						title: "Read",
						kind: "tool",
						text: '{"name":"Read","description":"Read a file","input_schema":{"type":"object"}}',
						bytes: 80,
						truncated: false,
					},
					{ id: "user", title: "User", kind: "message", text: "Review change", bytes: 13, truncated: false },
				],
			},
		},
	});
	open("context");
	expect(await screen.findByText("Native rules")).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: "Tool definitions (1)" }));
	expect(await screen.findByText(/"input_schema"/)).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: "System prompts (1)" }));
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
	expect(await screen.findByText(/"output": "clean"/)).toBeVisible();
});
