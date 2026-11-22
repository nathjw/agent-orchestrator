import { expect, it } from "vitest";
import type { AgentModelCatalog } from "../../renderer/hooks/useAgentModelsQuery";
import { defaultSwitchPick } from "./switch-defaults";

const catalog = { models: [
	{ id: "local/disabled", label: "Disabled default", isDefault: true, efforts: ["high"] },
	{ id: "local/deepseek", label: "DeepSeek", efforts: ["tiny", "80"], defaultEffort: "tiny" },
	{ id: "local/other", label: "Other", efforts: ["low", "high"] },
] } as AgentModelCatalog;

it("uses the matching project role's literal model and effort instead of another harness's tuning", () => {
	const project = { worker: { agent: "opencode-v2" as const, agentConfig: { model: "local/deepseek", effort: "80" } }, orchestrator: { agent: "codex" as const, agentConfig: { model: "codex-model", effort: "max" } } };
	expect(defaultSwitchPick("opencode-v2", catalog, ["local/disabled"], project)).toMatchObject({ model: "local/deepseek", effort: "80" });
	expect(defaultSwitchPick("opencode-v2", catalog, ["local/disabled"], { orchestrator: project.orchestrator })).toMatchObject({ model: "local/deepseek", effort: "tiny" });
});

it("respects the session's role when the same harness has different role defaults", () => {
	const project = { worker: { agent: "opencode-v2" as const, agentConfig: { model: "local/deepseek", effort: "80" } }, orchestrator: { agent: "opencode-v2" as const, agentConfig: { model: "local/other", effort: "high" } } };
	expect(defaultSwitchPick("opencode-v2", catalog, [], project, "orchestrator")).toMatchObject({ model: "local/other", effort: "high" });
});

it("replaces disabled models and unsupported effort with an actual available combination", () => {
	expect(defaultSwitchPick("opencode-v2", catalog, ["local/disabled"], { worker: { agent: "opencode-v2", agentConfig: { model: "local/disabled", effort: "max" } } })).toMatchObject({ model: "local/deepseek", effort: "tiny" });
	expect(defaultSwitchPick("opencode-v2", catalog, [], { worker: { agent: "opencode-v2", agentConfig: { model: "local/deepseek", effort: "invented" } } })).toMatchObject({ model: "local/deepseek", effort: "tiny" });
});

it("waits for a catalog and uses host session defaults for general sessions", () => {
	expect(defaultSwitchPick("opencode-v2", undefined, [])).toEqual({ harness: "opencode-v2", resolving: true });
	expect(defaultSwitchPick("opencode-v2", catalog, [], undefined, undefined, { harness: "opencode-v2", model: "local/deepseek", mode: "", effort: "80", approvalMode: "auto" })).toMatchObject({ model: "local/deepseek", effort: "80" });
});

it("blocks implicit CLI defaults when every concrete model is disabled, but allows harnesses without catalog models", () => {
	expect(defaultSwitchPick("opencode-v2", catalog, catalog.models.map((model) => model.id))).toMatchObject({ harness: "opencode-v2", unavailableReason: expect.stringContaining("no enabled runnable model") });
	expect(defaultSwitchPick("claude-code", { ...catalog, models: [] }, [])).toEqual({ harness: "claude-code" });
});
