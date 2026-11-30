import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { components } from "../../../api/schema";
import { SessionCostMeter } from "./SessionCostMeter";

const { get, clientForSessionHost } = vi.hoisted(() => ({ get: vi.fn(), clientForSessionHost: vi.fn() }));
vi.mock("../../lib/host-clients", () => ({ clientForSessionHost }));
vi.mock("../../lib/api-client", () => ({ hasTrustedApiBaseUrl: () => false }));

type Cost = components["schemas"]["SessionCostResponse"];
const clients: QueryClient[] = [];
const estimate = (over: Partial<Cost> = {}): Cost => ({ supported: true, amount: 12.34, currency: "USD", source: "status-line", incomplete: false, subscriptionMetered: false, ...over });

function show(over: Partial<Parameters<typeof SessionCostMeter>[0]> = {}) {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
	clients.push(client);
	return render(<QueryClientProvider client={client}><SessionCostMeter sessionId="task-1" hostId="asb-host" harness="claude-code" {...over} /></QueryClientProvider>);
}

beforeEach(() => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	get.mockReset().mockResolvedValue({ data: estimate(), response: { status: 200 } });
	clientForSessionHost.mockReset().mockReturnValue({ GET: get });
});
afterEach(() => {
	for (const client of clients.splice(0)) client.clear();
	vi.unstubAllEnvs();
	vi.useRealTimers();
});

describe("Claude session cost", () => {
	it.each(["general-session", "project-task", "project-orchestrator"])("reads %s from its owning host", async (sessionId) => {
		show({ sessionId });
		expect(await screen.findByLabelText("Session cost: $12.34 USD estimated")).toBeInTheDocument();
		expect(clientForSessionHost).toHaveBeenCalledWith("asb-host");
		expect(get).toHaveBeenCalledWith("/api/v1/sessions/{sessionId}/cost", { params: { path: { sessionId } } });
	});
	it("keeps subscription value separate and explains partial coverage", async () => {
		get.mockResolvedValue({ data: estimate({ incomplete: true, subscriptionAmount: 5, subscriptionMetered: true, warnings: ["Some models have no published price; their cost is excluded."] }), response: { status: 200 } });
		show();
		const meter = await screen.findByLabelText("Partial Session cost: $12.34 USD estimated");
		expect(screen.getByText("+ $5.00 plan")).toBeInTheDocument();
		await userEvent.hover(meter);
		expect(await screen.findByRole("tooltip")).toHaveTextContent("Some models have no published price");
		expect(screen.getByRole("tooltip")).toHaveTextContent("including its subagents");
	});
	it("distinguishes unknown from a measured zero", async () => {
		get.mockResolvedValue({ data: estimate({ amount: undefined }), response: { status: 200 } });
		const view = show();
		await waitFor(() => expect(get).toHaveBeenCalledOnce());
		expect(screen.getByText("Cost pending")).toBeInTheDocument();
		expect(screen.queryByText(/\$0\.00/)).not.toBeInTheDocument();
		view.unmount();
		get.mockResolvedValue({ data: estimate({ amount: 0 }), response: { status: 200 } });
		show({ sessionId: "free-session" });
		expect(await screen.findByLabelText("Session cost: $0.00 USD estimated")).toBeInTheDocument();
	});
	it("retains native reported cost with an older daemon", async () => {
		get.mockResolvedValue({ response: { status: 404 } });
		show({ usage: { contextUsed: 1, contextWindow: 10, inputTokens: 1, outputTokens: 1, cachedTokens: 0, totalTokens: 2, cost: 1.75, currency: "USD" } });
		expect(await screen.findByLabelText("Session cost: $1.75 USD estimated")).toBeInTheDocument();
	});
	it("keeps reviewer cost separate from cached and in-flight lead pricing", async () => {
		const view = show();
		await screen.findByLabelText("Session cost: $12.34 USD estimated");
		const client = clients.at(-1)!;
		const request = Promise.withResolvers<{ data: Cost; response: { status: number } }>();
		get.mockReturnValueOnce(request.promise);
		let pending = Promise.resolve();
		await act(async () => { pending = client.refetchQueries({ queryKey: ["session-cost", "asb-host", "task-1"] }); });
		const usage = { contextUsed: 1, contextWindow: 10, inputTokens: 1, outputTokens: 1, cachedTokens: 0, totalTokens: 2, cost: 1.75, currency: "USD" };
		const reviewer = (reviewId: string, cost?: number, running = false) => (
			<QueryClientProvider client={client}><SessionCostMeter sessionId="task-1" reviewId={reviewId} hostId="asb-host" harness="claude-code" usage={{ ...usage, cost }} running={running} /></QueryClientProvider>
		);
		view.rerender(reviewer("primary", 1.75, true));
		expect(screen.getByLabelText("Session cost: $1.75 USD estimated")).toBeInTheDocument();
		await act(async () => { request.resolve({ data: estimate({ amount: 15 }), response: { status: 200 } }); await pending; });
		expect(screen.getByLabelText("Session cost: $1.75 USD estimated")).toBeInTheDocument();
		view.rerender(reviewer("primary", 2));
		expect(screen.getByLabelText("Session cost: $2.00 USD estimated")).toBeInTheDocument();
		view.rerender(reviewer("supporting", 0));
		expect(screen.getByLabelText("Session cost: $0.00 USD estimated")).toBeInTheDocument();
		view.rerender(reviewer("new-review"));
		expect(screen.getByText("Cost pending")).toBeInTheDocument();
		expect(get).toHaveBeenCalledTimes(2);
		view.rerender(<QueryClientProvider client={client}><SessionCostMeter sessionId="task-1" hostId="asb-host" harness="claude-code" /></QueryClientProvider>);
		expect(screen.getByLabelText("Session cost: $15.00 USD estimated")).toBeInTheDocument();
	});
	it("never polls lead pricing while a reviewer is running", async () => {
		vi.useFakeTimers();
		await act(async () => {
			show({ reviewId: "review-1", running: true });
			await vi.advanceTimersByTimeAsync(31_000);
		});
		expect(screen.getByText("Cost pending")).toBeInTheDocument();
		expect(get).not.toHaveBeenCalled();
	});
	it("labels native subscription estimates as plan value", async () => {
		get.mockResolvedValue({ data: estimate({ source: "claude", subscriptionMetered: true }), response: { status: 200 } });
		show();
		expect(await screen.findByLabelText("Plan value: $12.34 USD estimated")).toBeInTheDocument();
	});
	it("keeps a native SSE estimate while the daemon cost read catches up", async () => {
		get.mockResolvedValue({ data: estimate({ amount: undefined, source: "claude" }), response: { status: 200 } });
		show({ usage: { contextUsed: 1, contextWindow: 10, inputTokens: 1, outputTokens: 1, cachedTokens: 0, totalTokens: 2, cost: 1.75, currency: "USD" } });
		await waitFor(() => expect(get).toHaveBeenCalledOnce());
		expect(await screen.findByLabelText("Session cost: $1.75 USD estimated")).toBeInTheDocument();
	});
	it("shows a host pricing failure without inventing a price", async () => {
		get.mockRejectedValue(new Error("fixture host unavailable"));
		show();
		expect(await screen.findByText("Cost unavailable")).toBeInTheDocument();
		expect(screen.queryByText(/\$0\.00/)).not.toBeInTheDocument();
	});
	it.each([0.09, 0.01])("keeps newer streamed native cost ahead of an in-flight read, then accepts a fresh API total of %s", async (nextAmount) => {
		get.mockResolvedValue({ data: estimate({ amount: 0.03, source: "claude" }), response: { status: 200 } });
		const usage = { contextUsed: 1, contextWindow: 10, inputTokens: 1, outputTokens: 1, cachedTokens: 0, totalTokens: 2, cost: 0.03, currency: "USD" };
		const view = show({ usage, running: true });
		await screen.findByLabelText("Session cost: $0.03 USD estimated");
		const request = Promise.withResolvers<{ data: Cost; response: { status: number } }>();
		get.mockReturnValueOnce(request.promise);
		const client = clients.at(-1)!;
		let pending = Promise.resolve();
		await act(async () => { pending = client.refetchQueries({ queryKey: ["session-cost", "asb-host", "task-1"] }); });
		view.rerender(<QueryClientProvider client={clients.at(-1)!}><SessionCostMeter sessionId="task-1" hostId="asb-host" harness="claude-code" running usage={{ ...usage, cost: 0.07 }} /></QueryClientProvider>);
		expect(screen.getByLabelText("Session cost: $0.07 USD estimated")).toBeInTheDocument();
		await act(async () => { request.resolve({ data: estimate({ amount: 0.03, source: "claude" }), response: { status: 200 } }); await pending; });
		expect(screen.getByLabelText("Session cost: $0.07 USD estimated")).toBeInTheDocument();
		get.mockResolvedValue({ data: estimate({ amount: nextAmount, source: "claude" }), response: { status: 200 } });
		await act(async () => { await client.refetchQueries({ queryKey: ["session-cost", "asb-host", "task-1"] }); });
		expect(await screen.findByLabelText(`Session cost: $${nextAmount.toFixed(2)} USD estimated`)).toBeInTheDocument();
	});
	it("keeps proxy-specific helper pricing ahead of Claude's native estimate", async () => {
		get.mockResolvedValue({ data: estimate({ amount: 0.02 }), response: { status: 200 } });
		show({ running: true, usage: { contextUsed: 1, contextWindow: 10, inputTokens: 1, outputTokens: 1, cachedTokens: 0, totalTokens: 2, cost: 0.07, currency: "USD" } });
		expect(await screen.findByLabelText("Session cost: $0.02 USD estimated")).toBeInTheDocument();
	});
	it("refreshes as a turn completes without waiting for the idle poll", async () => {
		const view = show({ running: true });
		await screen.findByLabelText("Session cost: $12.34 USD estimated");
		get.mockResolvedValue({ data: estimate({ amount: 15 }), response: { status: 200 } });
		view.rerender(<QueryClientProvider client={clients.at(-1)!}><SessionCostMeter sessionId="task-1" hostId="asb-host" harness="claude-code" running={false} /></QueryClientProvider>);
		expect(await screen.findByLabelText("Session cost: $15.00 USD estimated")).toBeInTheDocument();
	});
	it("shows and refreshes measured cost within one second while a quiet first turn is still running", async () => {
		vi.useFakeTimers();
		get.mockResolvedValue({ data: estimate({ source: "claude", amount: undefined }), response: { status: 200 } });
		await act(async () => { show({ running: true }); await vi.advanceTimersByTimeAsync(1); });
		expect(screen.getByText("Cost pending")).toBeInTheDocument();
		get.mockResolvedValue({ data: estimate({ source: "transcript", amount: 0.03, incomplete: true, warnings: ["Current output may be missing."] }), response: { status: 200 } });
		await act(async () => { await vi.advanceTimersByTimeAsync(1_000); });
		await vi.waitFor(() => expect(screen.getByLabelText("Partial Session cost: $0.03 USD estimated")).toBeInTheDocument());
		get.mockResolvedValue({ data: estimate({ source: "transcript", amount: 0.07, incomplete: true }), response: { status: 200 } });
		await act(async () => { await vi.advanceTimersByTimeAsync(1_000); });
		await vi.waitFor(() => expect(screen.getByLabelText("Partial Session cost: $0.07 USD estimated")).toBeInTheDocument());
	});
	it.each([
		{ harness: "opencode-v2" }, { harness: "deepseek-harness" },
		{ hostId: undefined }, { hostId: "local" },
	])("does not query unsupported/unscoped thin views: %j", (props) => {
		const { container } = show(props);
		expect(container).toBeEmptyDOMElement();
		expect(get).not.toHaveBeenCalled();
	});
});
