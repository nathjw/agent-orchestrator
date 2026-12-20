import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { TooltipProvider } from "../../renderer/components/ui/tooltip";
import { agentReadiness } from "../../renderer/test/agent-readiness-fixtures";
import { RemoteHarnesses } from "./Harnesses";

const remote = vi.hoisted(() => ({ GET: vi.fn(), POST: vi.fn() }));
vi.mock("../../renderer/lib/host-clients", async (importOriginal) => ({
	...(await importOriginal<typeof import("../../renderer/lib/host-clients")>()),
	clientForHost: (hostId: string) => {
		expect(hostId).toBe("asb");
		return remote;
	},
	clientForSessionHost: (hostId: string) => {
		expect(hostId).toBe("asb");
		return remote;
	},
}));

const readiness = {
	agents: [
		agentReadiness("codex", "Codex", { authentication: "unauthorized" }),
		agentReadiness("opencode", "OpenCode", { installation: "not_installed" }),
		agentReadiness("opencode-v2", "OpenCode 2", { installation: "unknown" }),
	],
};
let jobs: Array<{ target: string; status: string }>;
const clients: QueryClient[] = [];
beforeEach(async () => {
	localStorage.clear();
	jobs = [];
	remote.GET.mockImplementation(async (path) => {
		if (path === "/api/v1/agents/readiness") return { data: readiness };
		if (path === "/api/v1/agents/installers") return { data: { agents: [] } };
		if (path === "/api/v1/agents/install-jobs") return { data: { jobs } };
		if (path === "/api/v1/agents/auth-plans")
			return {
				data: {
					plans: [
						{ agentId: "codex", action: "login", launchMode: "terminal", available: true },
					],
				},
			};
		return { data: {} };
	});
	remote.POST.mockResolvedValue({ data: readiness });
});
afterEach(() => {
	cleanup();
	for (const client of clients.splice(0)) client.clear();
	vi.restoreAllMocks();
});

function setup(focusAgentId?: string) {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	clients.push(client);
	return render(
		<QueryClientProvider client={client}>
			<TooltipProvider>
				<RemoteHarnesses hostId="asb" focusAgentId={focusAgentId} />
			</TooltipProvider>
		</QueryClientProvider>,
	);
}
const row = (id: string) => document.querySelector<HTMLButtonElement>(`button[data-agent="${id}"]`);

it("defaults to installed external harnesses, retaining ones that need login", async () => {
	setup();
	await waitFor(() => expect(row("codex")).toBeInTheDocument());
	expect(screen.getByRole("checkbox", { name: "Show all harnesses" })).not.toBeChecked();
	expect(row("opencode")).toBeNull();
	expect(row("opencode-v2")).toBeNull();
});

it("reveals uninstalled harnesses and remembers the opt-in", async () => {
	const view = setup();
	await waitFor(() => expect(row("codex")).toBeInTheDocument());
	await userEvent.click(screen.getByRole("checkbox", { name: "Show all harnesses" }));
	expect(row("opencode")).toBeInTheDocument();
	expect(row("opencode-v2")).toBeInTheDocument();
	view.unmount();
	setup();
	expect(screen.getByRole("checkbox", { name: "Show all harnesses" })).toBeChecked();
	await userEvent.click(screen.getByRole("checkbox", { name: "Show all harnesses" }));
	await waitFor(() => expect(row("opencode")).toBeNull());
});

it("keeps an explicit setup link to an uninstalled harness accessible", async () => {
	setup("opencode");
	await waitFor(() => expect(document.getElementById("harness-agent-opencode")).toBeInTheDocument());
	expect(screen.getByRole("checkbox", { name: "Show all harnesses" })).not.toBeChecked();
	expect(screen.getByRole("tab", { name: "Health" })).toBeInTheDocument();
});

it("keeps an active remote installation visible through the default filter", async () => {
	jobs = [{ target: "opencode", status: "installing" }];
	setup();
	await waitFor(() => expect(row("opencode")).toBeInTheDocument());
	expect(within(row("opencode")!).getByRole("status")).toBeInTheDocument();
	expect(screen.getByRole("checkbox", { name: "Show all harnesses" })).not.toBeChecked();
});
