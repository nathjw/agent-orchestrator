import { useState } from "react";
import { render, screen, waitFor, cleanup } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, expect, it, vi } from "vitest";
import { AgentModelField } from "./ProjectAgentRoleControls";

const mocks = vi.hoisted(() => ({ selectionMode: "model" }));
const model = '["litellm","deepseek-v4.1-flash"]';
vi.mock("../../hooks/useAgentModelsQuery", () => ({
	agentModelsQueryOptions: () => ({
		queryKey: ["fixture-models"],
		queryFn: async () => ({
			selectionMode: mocks.selectionMode,
			models: [{ id: '["litellm","deepseek-v4.1-flash"]', label: "Deepseek", isDefault: true }],
			customModelEntry: "none",
		}),
	}),
	agentModelsQueryKey: () => ["fixture-models"],
	refreshAgentModels: vi.fn(),
	revalidateAgentModels: vi.fn(),
}));
vi.mock("../../hooks/useOfferedModels", () => ({
	useOfferedModels: (_agent: unknown, models: unknown) => ({ models: models ?? [] }),
}));
vi.mock("../../hooks/useCloudModelCatalog", () => ({
	useCloudModelCatalog: () => ({}),
	cloudCatalogAsAgentCatalog: vi.fn(),
}));
vi.mock("./AgentModelCombobox", () => ({ AgentModelCombobox: ({ value }: { value: string }) => <span>{value}</span> }));
vi.mock("./SettingsOptionMenu", () => ({ SettingsOptionMenu: () => null }));
afterEach(() => {
	cleanup();
	mocks.selectionMode = "model";
});

it.each([true, false])("persists the displayed default only for explicit presets: %s", async (keep) => {
	const changed = vi.fn();
	function Field() {
		const [value, setValue] = useState("");
		return (
			<>
				<AgentModelField
					role="worker"
					agentId="deepseek-harness"
					projectId=""
					hostId="sandbox"
					model={value}
					mode=""
					effort=""
					keepDefaultSelection={keep}
					onModelChange={(value) => {
						changed(value);
						setValue(value);
					}}
					onModeChange={() => undefined}
					onEffortChange={() => undefined}
					onValidityChange={() => undefined}
				/>
				<output aria-label="Saved model">{value}</output>
			</>
		);
	}
	render(
		<QueryClientProvider client={new QueryClient()}>
			<Field />
		</QueryClientProvider>,
	);
	if (keep) await waitFor(() => expect(screen.getByLabelText("Saved model")).toHaveTextContent(model));
	else {
		await waitFor(() => expect(changed).not.toHaveBeenCalled());
		expect(screen.getByLabelText("Saved model")).toBeEmptyDOMElement();
	}
});
