import type { components } from "../../api/schema";
import type { ProjectSettingsDraft } from "../../renderer/components/ProjectSettingsEditor";
import type { AgentModelCatalog } from "../../renderer/hooks/useAgentModelsQuery";
import { clientForHost } from "../../renderer/lib/host-clients";
import { apiErrorException } from "../../renderer/lib/api-error-exception";
import { isConcreteModelID, isModelSelectable, offeredCatalogModels } from "../../renderer/lib/agent-model-choices";
import { queryClient } from "../../renderer/lib/query-client";

type ProjectConfig = components["schemas"]["ProjectConfig"];
type AgentConfig = components["schemas"]["AgentConfig"];
export const emptyProjectDefaults: ProjectSettingsDraft = {
	displayName: "New projects",
 additionalReviewers: [],
	defaultBranch: "auto",
	sessionPrefix: "",
	workerAgent: "",
	orchestratorAgent: "",
	reviewerHarness: "",
	workerModel: "",
	orchestratorModel: "",
	reviewerModel: "",
	workerMode: "",
	orchestratorMode: "",
	reviewerMode: "",
	workerEffort: "",
	orchestratorEffort: "",
	reviewerEffort: "",
	workerPermissions: "",
	orchestratorPermissions: "",
	reviewerPermissions: "",
 reviewerUseMemories: false,
	autoReview: false,
	workersRequestReview: false,
	intakeEnabled: false,
	intakeRepo: "",
	intakeAssignee: "",
};
const storageKey = (hostId: string) => `ao.thin.project-defaults.${hostId}`;

export function readProjectDefaults(hostId: string): ProjectSettingsDraft | undefined {
	try {
		const raw = localStorage.getItem(storageKey(hostId));
		if (!raw) return undefined;
		const values = JSON.parse(raw);
		const next = { ...emptyProjectDefaults };
		for (const key of Object.keys(next) as Array<keyof ProjectSettingsDraft>) {
			const value = values[key];
 if (key === "additionalReviewers") {
 if (Array.isArray(value) && value.length <= 8 && value.every(r => r && typeof r.harness === "string" && (!r.agentConfig || (typeof r.agentConfig === "object" && !Array.isArray(r.agentConfig))))) next.additionalReviewers = value;
 continue;
 }
			if (typeof value === typeof next[key] && (typeof value !== "string" || value.length <= 512))
				Object.assign(next, { [key]: value });
		}
		return next;
	} catch {
		return undefined;
	}
}

export function saveProjectDefaults(hostId: string, draft: ProjectSettingsDraft): void {
	localStorage.setItem(storageKey(hostId), JSON.stringify(draft));
}

export function defaultsConfig(draft: ProjectSettingsDraft): ProjectConfig {
	const tuning = (role: "worker" | "orchestrator" | "reviewer"): AgentConfig => ({
 ...(role === "reviewer" && draft.reviewerUseMemories !== undefined ? {useMemories: draft.reviewerUseMemories} : {}),
		...(draft[`${role}Model`] ? { model: draft[`${role}Model`] } : {}),
		...(draft[`${role}Mode`] ? { mode: draft[`${role}Mode`] } : {}),
		...(draft[`${role}Effort`] ? { effort: draft[`${role}Effort`] } : {}),
		...(draft[`${role}Permissions`] ? { permissions: draft[`${role}Permissions`] as AgentConfig["permissions"] } : {}),
	});
	return {
		worker: { agent: draft.workerAgent, agentConfig: tuning("worker") },
		orchestrator: { agent: draft.orchestratorAgent, agentConfig: tuning("orchestrator") },
		reviewers: draft.reviewerHarness ? [{ harness: draft.reviewerHarness, agentConfig: tuning("reviewer") }] : [],
		...(draft.additionalReviewers?.length ? { additionalReviewers: draft.additionalReviewers } : {}),
 autoReview: draft.autoReview,
		workersRequestReview: draft.workersRequestReview,
	};
}

/** Automatic starts must never reintroduce a model disabled on the owning host. */
export function enabledRoleConfig(
	config: AgentConfig | undefined,
	catalog: AgentModelCatalog,
	disabled: string[],
): AgentConfig | undefined {
	if (!disabled.length || (config?.model && !disabled.includes(config.model))) return config;
	const hidden = new Set(disabled);
	const models = offeredCatalogModels(catalog, disabled).filter(
		(model) => isConcreteModelID(model.id) && !hidden.has(model.id) && isModelSelectable(model),
	);
	const selected = models.find((model) => model.isDefault) ?? models[0];
	if (!selected)
		throw new Error(
			"This harness has no enabled runnable model. Enable a model in Harnesses before starting an agent.",
		);
	const next = { ...config, model: selected.id };
	if (next.effort && selected.efforts && !selected.efforts.includes(next.effort)) delete next.effort;
	return next;
}

export async function resolveRemoteModels(
	hostId: string,
	config: ProjectConfig,
	orchestratorOnly = false,
): Promise<ProjectConfig> {
	const client = clientForHost(hostId);
	const { data: settings, error } = await client.GET("/api/v1/settings");
	if (error) throw apiErrorException(error);
	if (config.workQueueDefaults && !settings?.workQueueDefaultsSupported)
		throw new Error("Update this host’s daemon to save work item defaults.");
	const catalogs = new Map<string, Promise<AgentModelCatalog>>();
	const role = async (agent: string | undefined, tuning: AgentConfig | undefined) => {
		const disabled = agent ? (settings?.harnessDefaults?.[agent]?.disabledModels ?? []) : [];
		if (!agent || !disabled.length || (tuning?.model && !disabled.includes(tuning.model))) return tuning;
		if (!catalogs.has(agent))
			catalogs.set(
				agent,
				client
					.GET("/api/v1/agents/{agent}/models", {
						params: { path: { agent }, query: { catalogOnly: true } },
					})
					.then(({ data, error }) => {
						if (error || !data) throw apiErrorException(error, "Could not read the host's model catalog.");
						return data;
					}),
			);
		return enabledRoleConfig(tuning, await catalogs.get(agent)!, disabled);
	};
	const orchestrator = config.orchestrator;
	const next = {
		...config,
		...(orchestrator
			? {
					orchestrator: {
						...orchestrator,
						agentConfig: await role(orchestrator.agent, orchestrator.agentConfig ?? config.agentConfig),
					},
				}
			: {}),
	};
	if (!orchestratorOnly) {
		if (config.worker)
			next.worker = {
				...config.worker,
				agentConfig: await role(config.worker.agent, config.worker.agentConfig ?? config.agentConfig),
			};
		if (config.additionalReviewers) next.additionalReviewers = await Promise.all(config.additionalReviewers.map(async reviewer => ({...reviewer, agentConfig: await role(reviewer.harness, reviewer.agentConfig)})));

		if (config.workQueueDefaults) {
			const defaults = config.workQueueDefaults;
			next.workQueueDefaults = {
				...defaults,
				lead: { ...defaults.lead, agentConfig: await role(defaults.lead.agent, defaults.lead.agentConfig) },
				reviewer: { ...defaults.reviewer, agentConfig: await role(defaults.reviewer.harness, defaults.reviewer.agentConfig) },
 ...(defaults.additionalReviewers ? {additionalReviewers: await Promise.all(defaults.additionalReviewers.map(async reviewer => ({...reviewer,agentConfig: await role(reviewer.harness,reviewer.agentConfig)})))} : {}),
				taskAgents: await Promise.all(defaults.taskAgents.map(async (preset) => ({ ...preset, agentConfig: (await role(preset.harness, preset.agentConfig)) ?? preset.agentConfig }))),
			};
		}
		if (config.reviewers)
			next.reviewers = await Promise.all(
				config.reviewers.map(async (reviewer) => ({
					...reviewer,
					agentConfig: await role(reviewer.harness, reviewer.agentConfig ?? config.agentConfig),
				})),
			);
	}
	return next;
}

export async function prepareRemoteProjectModels(
	hostId: string,
	projectId: string,
	orchestratorOnly = false,
): Promise<void> {
	const client = clientForHost(hostId);
	const { data, error } = await client.GET("/api/v1/projects/{id}", { params: { path: { id: projectId } } });
	if (error || !data) throw apiErrorException(error, "Could not read the remote project.");
	if ("resolveError" in data.project) throw new Error(data.project.resolveError);
	const current = data.project.config ?? {};
	const config = await resolveRemoteModels(hostId, current, orchestratorOnly);
	if (JSON.stringify(config) === JSON.stringify(current)) return;
	const saved = await client.PUT("/api/v1/projects/{id}/config", {
		params: { path: { id: projectId } },
		body: { config },
	});
	if (saved.error) throw apiErrorException(saved.error);
	await queryClient.invalidateQueries({ queryKey: ["project", hostId, projectId] });
	await queryClient.invalidateQueries({ queryKey: ["project-config", hostId, projectId] });
}

export function prepareRemoteOrchestrator(hostId: string, projectId: string): Promise<void> {
	return prepareRemoteProjectModels(hostId, projectId, true);
}
