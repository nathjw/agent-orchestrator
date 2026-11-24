import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { LinkedWorktreeReview } from "./LinkedWorktreeReview";

const { get, client } = vi.hoisted(() => ({ get: vi.fn(), client: vi.fn() }));
vi.mock("../../renderer/lib/host-clients", () => ({ clientForSessionHost: client }));
vi.mock("../../renderer/hooks/useFileAnnotation", () => ({ useFileAnnotation: () => ({}) }));
vi.mock("../../renderer/components/FileContentPane", () => ({
	FileContentPane: ({ path, hostId, sessionId, source }: { path: string; hostId: string; sessionId: string; source: { linkedWorktree?: boolean } }) =>
		<div data-testid="file-pane">{hostId} / {sessionId} / {path} / {source.linkedWorktree ? "linked" : "ordinary"}</div>,
}));
const clients: QueryClient[] = [];
beforeEach(() => {
	client.mockReturnValue({ GET: get });
	get.mockReset().mockResolvedValue({ data: { branch: "agent-fix", manifest: { files: [
		{ path: "/data/agent-fix/src/file.ts", additions: 2, deletions: 1 },
		{ path: "/data/agent-fix/src/other.ts", additions: 3, deletions: 0 },
	] } } });
});
afterEach(() => { cleanup(); clients.splice(0).forEach(query => query.clear()); });

function show(onBack = vi.fn()) {
	const query = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	clients.push(query);
	render(<QueryClientProvider client={query}><LinkedWorktreeReview hostId="asb-2" sessionId="lead-1" path="/data/agent-fix/src/file.ts" onBack={onBack} /></QueryClientProvider>);
	return onBack;
}

it("reviews the selected linked checkout on its owning host and preserves absolute file identities", async () => {
	const back = show();
	expect(await screen.findByText("Worktree · agent-fix")).toBeInTheDocument();
	expect(screen.getByText("Read only")).toBeInTheDocument();
	expect(client).toHaveBeenCalledWith("asb-2");
	expect(get).toHaveBeenCalledWith("/api/v1/sessions/{sessionId}/workspace/linked-worktree", { params: { path: { sessionId: "lead-1" }, query: { path: "/data/agent-fix/src/file.ts" } } });
	expect(screen.getByTestId("file-pane")).toHaveTextContent("asb-2 / lead-1 / /data/agent-fix/src/file.ts / linked");
	fireEvent.click(screen.getByRole("button", { name: /other.ts/ }));
	expect(screen.getByTestId("file-pane")).toHaveTextContent("/data/agent-fix/src/other.ts / linked");
	fireEvent.click(screen.getByRole("button", { name: "Session checkout" }));
	expect(back).toHaveBeenCalledOnce();
});

it("shows a failed worktree read with Retry rather than opening the main checkout's matching file", async () => {
	get.mockRejectedValue(new Error("This worktree was removed."));
	show();
	expect(await screen.findByRole("alert")).toHaveTextContent("This worktree was removed.");
	expect(screen.queryByTestId("file-pane")).toBeNull();
	expect(screen.getByRole("button", { name: "Retry" })).toBeInTheDocument();
});
