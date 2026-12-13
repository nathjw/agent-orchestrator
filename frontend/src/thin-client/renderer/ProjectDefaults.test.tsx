import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { TooltipProvider } from "../../renderer/components/ui/tooltip";
import { ProjectDefaults } from "./ProjectDefaults";
import { emptyProjectDefaults, readProjectDefaults, saveProjectDefaults } from "./project-defaults";

const mocks = vi.hoisted(() => ({
	get: vi.fn(),
	put: vi.fn(),
	updateInterface: vi.fn(),
}));

vi.mock("../../renderer/hooks/useSettings", () => ({
	useSettings: () => ({ settings: { defaultSessionMode: "chat", harnessDefaults: {} } }),
	useUpdateSessionInterface: () => ({ update: mocks.updateInterface, saving: false, error: undefined }),
}));

vi.mock("../../renderer/hooks/useAgentReadinessQuery", () => {
	const codex = {
		id: "codex",
		label: "Codex",
		installation: { state: "installed", freshness: "fresh" },
		authentication: { state: "authorized", freshness: "fresh" },
		effectiveReadiness: "ready",
		usageCount: 0,
		lastUsedAt: null,
	};
	return {
		useAgentReadinessQuery: () => ({ data: { agents: [codex] }, isFetching: false }),
		useEnsureAgentReadiness: () => true,
		loadProjectAgentDefaults: async () => ({ workerAgent: "codex", orchestratorAgent: "codex", reviewerAgent: "codex" }),
	};
});

vi.mock("../../renderer/lib/host-clients", () => ({
	clientForHost: () => ({ GET: mocks.get, PUT: mocks.put }),
	clientForSessionHost: () => ({ GET: mocks.get, PUT: mocks.put }),
}));

beforeEach(() => {
	localStorage.clear();
	vi.clearAllMocks();
	mocks.get.mockImplementation(async (path: string) => {
		if (path === "/api/v1/agents/{agent}/models") {
			return {
				data: {
					agentId: "codex",
					selectionMode: "catalog",
					models: [
						{ id: "gpt-5", label: "GPT-5", isDefault: true },
						{ id: "gpt-5-mini", label: "GPT-5 Mini" },
					],
				},
				error: undefined,
			};
		}
		return { data: undefined, error: undefined };
	});
	mocks.put.mockResolvedValue({ data: {}, error: undefined });
	saveProjectDefaults("host-a", {
		...emptyProjectDefaults,
		workerAgent: "codex",
		orchestratorAgent: "codex",
		workerModel: "worker-model",
	});
});

afterEach(cleanup);

function renderDefaults() {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
	render(
		<QueryClientProvider client={client}>
			<TooltipProvider>
				<ProjectDefaults hostId="host-a" hostLabel="Local-Mini" connected onSaveState={vi.fn()} />
			</TooltipProvider>
		</QueryClientProvider>,
	);
}

it("enables the reviewer model picker for the inherited default reviewer", async () => {
	renderDefaults();

	expect(await screen.findByRole("button", { name: "Reviewer agent" })).toHaveTextContent("Codex");
	const reviewerModel = await screen.findByRole("button", { name: "Reviewer model" });
	expect(reviewerModel).toBeEnabled();
	expect(reviewerModel).toHaveTextContent("worker-model");
});

it("pins the default reviewer when a model is chosen", async () => {
	renderDefaults();

	const reviewerModel = await screen.findByRole("button", { name: "Reviewer model" });
	await userEvent.click(reviewerModel);
	await userEvent.click(await screen.findByRole("menuitem", { name: "GPT-5 Mini" }));

	await waitFor(() => expect(readProjectDefaults("host-a")).toMatchObject({
		reviewerHarness: "codex",
		reviewerModel: "gpt-5-mini",
	}));
});
