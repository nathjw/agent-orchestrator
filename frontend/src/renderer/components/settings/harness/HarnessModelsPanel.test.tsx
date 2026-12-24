import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { HarnessModelsPanel } from "./HarnessModelsPanel";

const update = vi.fn(async () => undefined);
vi.mock("../../../hooks/useSettings", () => ({
	useSettings: () => ({ settings: { harnessDefaults: {} } }),
	useUpdateHarnessDefault: () => ({ update, error: undefined }),
}));
vi.mock("../../../hooks/useAgentModelsQuery", () => ({
	agentModelsQueryOptions: (agentId: string) => ({
		queryKey: ["agent-models", agentId],
		queryFn: async () => ({
			models: agentId === "deepseek-harness" ? [
				{ id: '["litellm","team-a/flash"]', label: "Flash" },
				...Array.from({ length: 9 }, (_, i) => ({ id: JSON.stringify(["litellm", "model-" + i]), label: "Model " + i })),
				{ id: '["litellm","team-b/flash"]', label: "Flash" },
			] : [
				{ id: "claude-opus-4-8-high", label: "Claude Opus 4.8 High", isDefault: true },
				{ id: "claude-opus-4-8-thinking-high", label: "Claude Opus 4.8 High Thinking" },
				{ id: "gpt-5.5-high", label: "GPT-5.5 High" },
			],
		}),
	}),
}));

describe("HarnessModelsPanel", () => {
	it("distinguishes routes across pages, searches their labels and disables only the chosen ID", async () => {
		render(
			<QueryClientProvider client={new QueryClient()}>
				<HarnessModelsPanel agentId="deepseek-harness" installed needsLogin={false} onOpenAccount={() => {}} />
			</QueryClientProvider>,
		);
		await screen.findByRole("list", { name: "Available models" });
		expect(screen.getByText("Flash (LiteLLM · team-a)")).toBeVisible();
		expect(screen.getByRole("switch", { name: "Show Flash (LiteLLM · team-a) in model pickers" })).toBeChecked();
		expect(screen.queryByText(/team-b/)).toBeNull();
		await userEvent.type(screen.getByRole("searchbox"), "LiteLLM · team-b");
		expect(screen.getByText("Flash (LiteLLM · team-b)")).toBeVisible();
		expect(screen.getAllByRole("switch")).toHaveLength(1);
		await userEvent.click(screen.getByRole("switch", { name: "Show Flash (LiteLLM · team-b) in model pickers" }));
		expect(update).toHaveBeenCalledWith({ agentId: "deepseek-harness", disabledModels: ['["litellm","team-b/flash"]'] });
	});

	it("disables an individual OpenCode model", async () => {
		render(
			<QueryClientProvider client={new QueryClient()}>
				<HarnessModelsPanel agentId="opencode-v2" installed needsLogin={false} onOpenAccount={() => {}} />
			</QueryClientProvider>,
		);
		const opus = await screen.findByRole("switch", { name: /Claude Opus 4.8 High(?! Thinking)/ });
		expect(screen.getAllByRole("switch")).toHaveLength(3);
		await userEvent.click(opus);
		expect(update).toHaveBeenCalledWith({ agentId: "opencode-v2", disabledModels: ["claude-opus-4-8-high"] });
	});
});
