import { approvalOrder } from "../../packages/product-ui/src/approval";
import { HostError, type PairedClient, type ReviewerConfig, type TaskReviewer } from "./client";
import { memoryChoice } from "./LaunchMemories";
import { readLaunchModes } from "./launchPolicy";
import { reviewerName } from "./queuePolicy";
import { known } from "./workSettings";

// PUT replaces the complete list. Never round-trip a partial, unknown or
// ambiguous response, including two slots with the same ID.
export function checkedReviewers(rows: TaskReviewer[]) {
	const ids = new Set<string>();
	if (!Array.isArray(rows) || !rows.length || rows.length > 9 || rows.some((r, i) => {
		if (!r || !known(r.harness) || typeof r.disabled !== "boolean" || typeof r.id !== "string" ||
			!/^[-\w][.\w-]{0,127}$/.test(r.id) || ids.has(r.id) || !i && (r.id !== "primary" || r.disabled) ||
			Object.keys(r).some(k => !["harness", "agentConfig", "id", "disabled"].includes(k))) return true;
		ids.add(r.id);
		const config = r.agentConfig;
		return !config || typeof config !== "object" || Array.isArray(config) || Object.entries(config).some(([key, value]) => {
			if (key === "useMemories") return typeof value !== "boolean";
			if (key === "permissions") return !approvalOrder.some(mode => mode === value);
			if (key === "mode") return typeof value !== "string" || !["", "low", "medium", "high", "ultra"].includes(value);
			return !["model", "effort"].includes(key) || typeof value !== "string" || value.length > 512;
		});
	})) throw new HostError("getTaskReviewerSettings");
	return rows;
}

// Ignore JSON field order and omitted empty strings, but preserve slot
// identity, explicit memory choices and the distinction between skip and remove.
export function rosterKey(rows: (ReviewerConfig & { id?: string; disabled?: boolean })[]) {
	return JSON.stringify(rows.map(({ id, disabled, harness, agentConfig: c = {} }) =>
		[id, disabled, harness, c.model || "", c.mode || "", c.effort || "", c.permissions || "", c.useMemories]));
}

// Workflow task agents only take the reviewer's model and effort. Keep
// native-only choices in the draft if the user switches back before launch.
export function panelReviewer({ harness, agentConfig }: ReviewerConfig): ReviewerConfig {
	if (!agentConfig) return { harness };
	return { harness, agentConfig: { model: agentConfig.model, effort: agentConfig.effort } };
}

// Supporting reviewers may share an agent. Read each catalogue at most
// once per check and discard it before a subsequent launch or save.
function perAgent<T>(read: (agent: string) => Promise<T>) {
	const results = new Map<string, Promise<T>>();
	return (agent: string) => {
		const result = results.get(agent) ?? read(agent);
		results.set(agent, result);
		return result;
	};
}

// Check new choices against the host immediately before committing. An
// unchanged alias or unavailable account must stay editable.
export async function verifyReviewerChoices(api: PairedClient, projectId: string, rows: ReviewerConfig[],
	original: ReviewerConfig[], signal: AbortSignal) {
	const catalogue = perAgent(agent => api.read("getAgentModels", { agent }, signal));
	const permissions = perAgent(agent => readLaunchModes(api, agent, signal));
	const memories = perAgent(worker => api.read("getTaskLaunch", { projectId, worker }, signal));
	for (const [index, { harness, agentConfig: config = {} }] of rows.entries()) {
		const prior = original[index]?.harness === harness ? original[index].agentConfig : undefined;
		const label = reviewerName(index);
		if ((config.model || config.effort) && (config.model !== prior?.model || config.effort !== prior?.effort)) {
			const { body } = await catalogue(harness);
			const model = body.models.find(m => config.model && config.model !== "default" ? m.id === config.model : m.isDefault);
			if (body.agentId !== harness || !model || model.unavailableReason || model.requiresVersion ||
				config.effort && config.effort !== "default" && !model.efforts?.includes(config.effort))
				return label + " · Choose an available model and effort.";
		}
		if (config.permissions && config.permissions !== prior?.permissions && harness !== "claude-code") {
			const offer = await permissions(harness);
			if (!offer.modes.some(mode => mode === config.permissions)) return label + " · Check the approval policy again.";
		}
		if (config.useMemories && !prior?.useMemories && harness !== "claude-code") {
			const { body: { defaults } } = await memories(harness);
			if (defaults.projectId !== projectId || defaults.worker !== harness || !memoryChoice(harness, defaults.memories).key)
				return label + " · Check memories or turn them off.";
		}
	}
	return undefined;
}
