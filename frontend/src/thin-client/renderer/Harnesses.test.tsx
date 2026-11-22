import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { TooltipProvider } from "../../renderer/components/ui/tooltip";
import { appI18n } from "../../renderer/i18n";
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
vi.mock("../../renderer/hooks/useCloudHarnessVersions", () => ({
	CLOUD_VERSIONED_HARNESSES: new Set(),
	useCloudHarnessVersions: () => ({ expected: false }),
}));

const readiness = {
	agents: [
		agentReadiness("codex", "Codex", { authentication: "unauthorized" }),
		agentReadiness("aider", "Aider", { installation: "not_installed" }),
		agentReadiness("cursor", "Cursor", { installation: "unknown" }),
		agentReadiness("unreal-agent", "Unreal Agent", { authentication: "unauthorized" }),
	],
};
let jobs: Array<{ target: string; status: string }>;
const clients: QueryClient[] = [];
beforeEach(async () => {
	await appI18n.changeLanguage("en");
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
						{ agentId: "unreal-agent", action: "setup", launchMode: "documentation", available: true },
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
	expect(row("aider")).toBeNull();
	expect(row("cursor")).toBeNull();
	expect(row("unreal-agent")).toBeNull();
});

it("reveals the full catalogue with Unreal neutral and last, and remembers the opt-in", async () => {
	const view = setup();
	await waitFor(() => expect(row("codex")).toBeInTheDocument());
	await userEvent.click(screen.getByRole("checkbox", { name: "Show all harnesses" }));
	expect(row("aider")).toBeInTheDocument();
	expect(row("cursor")).toBeInTheDocument();
	const unreal = row("unreal-agent")!;
	expect(unreal).toHaveAccessibleDescription("Built into host");
	expect(within(unreal).getByText("Built into host", { selector: "span:not(.sr-only)" })).toBeVisible();
	expect(unreal.querySelector(".bg-error")).toBeNull();
	expect(
		document.querySelectorAll("button[data-agent]").item(document.querySelectorAll("button[data-agent]").length - 1),
	).toBe(unreal);
	view.unmount();
	setup();
	expect(screen.getByRole("checkbox", { name: "Show all harnesses" })).toBeChecked();
	await userEvent.click(screen.getByRole("checkbox", { name: "Show all harnesses" }));
	await waitFor(() => expect(row("aider")).toBeNull());
});

it("keeps an explicit setup link to an uninstalled harness accessible", async () => {
	setup("aider");
	await waitFor(() => expect(document.getElementById("harness-agent-aider")).toBeInTheDocument());
	expect(screen.getByRole("checkbox", { name: "Show all harnesses" })).not.toBeChecked();
	expect(screen.getByRole("tab", { name: "Health" })).toBeInTheDocument();
});

it("keeps an active remote installation visible through the default filter", async () => {
	jobs = [{ target: "aider", status: "installing" }];
	setup();
	await waitFor(() => expect(row("aider")).toBeInTheDocument());
	expect(within(row("aider")!).getByRole("status")).toBeInTheDocument();
	expect(screen.getByRole("checkbox", { name: "Show all harnesses" })).not.toBeChecked();
});
