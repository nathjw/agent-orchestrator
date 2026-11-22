import type { components } from "../../api/schema";
import type { PendingAgentSwitch } from "../../renderer/components/chat/AgentSwitchPicker";
import type { AgentModelCatalog } from "../../renderer/hooks/useAgentModelsQuery";
import { agentModelDisplayLabel, isConcreteModelID, isModelSelectable, offeredCatalogModels } from "../../renderer/lib/agent-model-choices";
import { fallbackEffort } from "../../renderer/lib/effort";
import type { SessionDefaults } from "./session-preferences";

type Config = components["schemas"]["ProjectConfig"];
export function defaultSwitchPick(harness: string, catalog: AgentModelCatalog | undefined, disabled: string[], project?: Config, kind?: string, general?: SessionDefaults): PendingAgentSwitch {
	if (!catalog) return { harness, resolving: true };
	const worker = { harness: project?.worker?.agent, config: project?.worker?.agentConfig };
	const orchestrator = { harness: project?.orchestrator?.agent, config: project?.orchestrator?.agentConfig };
	const roles = [...(kind === "orchestrator" ? [orchestrator, worker] : [worker, orchestrator]), ...(project?.reviewers ?? []).map((role) => ({ harness: role.harness, config: role.agentConfig }))];
	const matching = roles.find((role) => role.harness === harness);
	const preferred = matching ? { ...project?.agentConfig, ...matching.config }
		: general?.harness === harness ? { model: general.model, effort: general.effort } : undefined;
	const models = offeredCatalogModels(catalog, disabled).filter((model) => isConcreteModelID(model.id) && !disabled.includes(model.id) && isModelSelectable(model));
	const model = models.find((entry) => entry.id === preferred?.model) ?? models.find((entry) => entry.isDefault) ?? models[0];
	if (!model) return { harness, ...(catalog.models.some((entry) => isConcreteModelID(entry.id)) ? { unavailableReason: "This harness has no enabled runnable model. Enable a model in Harnesses before switching." } : {}) };
	const levels = (model.efforts ?? []).filter((level) => level && level !== "default");
	const effort = preferred?.model === model.id && preferred.effort && levels.includes(preferred.effort) ? preferred.effort
		: model.defaultEffort && levels.includes(model.defaultEffort) ? model.defaultEffort : fallbackEffort(levels);
	return { harness, model: model.id, modelLabel: agentModelDisplayLabel(harness, model.label), ...(effort ? { effort } : {}) };
}
