import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, expect, it, vi } from "vitest";
import { AgentStopDialog } from "./AgentStopDialog";
import { useAgentStopStore } from "../../renderer/stores/agent-stop-store";

const post = vi.hoisted(() => vi.fn());
vi.mock("../../renderer/lib/host-clients", () => ({
	clientForHost: (hostId: string) => {
		if (hostId !== "asb") throw new Error("Wrong host");
		return { POST: post };
	},
}));
vi.mock("../../renderer/hooks/useWorkspaceQuery", () => ({ workspaceQueryKeyForHost: (id: string) => ["workspace", id] }));
afterEach(() => {
	cleanup();
	useAgentStopStore.getState().close();
	post.mockReset();
});
function open() {
	useAgentStopStore.getState().request({ hostId: "asb", scope: "task", sessionId: "lead", label: "Review" });
	render(
		<QueryClientProvider client={new QueryClient()}>
			<AgentStopDialog />
		</QueryClientProvider>,
	);
}
it("stops the owning task and keeps the dialog available after its menu closes", async () => {
	post.mockResolvedValue({
		data: {
			agents: [
				{ sessionId: "lead", state: "stopped" },
				{ sessionId: "child", state: "already_stopped" },
			],
		},
		response: new Response(),
	});
	open();
	fireEvent.click(screen.getByRole("button", { name: "Stop all agents" }));
	await waitFor(() => expect(post).toHaveBeenCalledWith("/api/v1/sessions/stop-agents", { body: { scope: "task", sessionId: "lead" } }));
	await waitFor(() => expect(useAgentStopStore.getState().target).toBeUndefined());
});
it("keeps partial failures visible with a request id and supports retry", async () => {
	post.mockResolvedValueOnce({
		data: {
			agents: [
				{ sessionId: "lead", state: "stopped" },
				{ sessionId: "child", state: "failed", error: "Shutdown unconfirmed", errorCode: "STOP_TIMEOUT" },
			],
		},
		response: new Response(null, { headers: { "x-request-id": "req-42" } }),
	});
	open();
	fireEvent.click(screen.getByRole("button", { name: "Stop all agents" }));
	expect(await screen.findByText(/child: Shutdown unconfirmed/)).toHaveTextContent("req-42");
	expect(useAgentStopStore.getState().target?.scope).toBe("task");
	post.mockResolvedValueOnce({ data: { agents: [{ sessionId: "child", state: "stopped" }] }, response: new Response() });
	fireEvent.click(screen.getByRole("button", { name: "Stop all agents" }));
	await waitFor(() => expect(useAgentStopStore.getState().target).toBeUndefined());
});
it("does not send a stop when cancelled", () => {
	open();
	fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
	expect(post).not.toHaveBeenCalled();
});
