import { useLayoutEffect, useState } from "react";
import { identityCheckFailed } from "../../packages/product-ui/src/automation-control";
import { HostError, type AutomationCapabilities, type PairedClient, type ScheduleSelection } from "./client";
import { useLive } from "./discovery";
import { readLaunchModes, scheduledPolicy, useLaunchModes } from "./launchPolicy";
import { chatAgents, chatOptions, chatSelection, checkReadiness, type ChatSettings } from "./standalone";
import { available, newAgent } from "./schedule";
import { memoryChoice } from "./LaunchMemories";
import { known, providerOptions } from "./workSettings";
import { agentName, join } from "./WorkFacts";
import { effortLabel } from "./ModelEffort";

type Options = Awaited<ReturnType<typeof chatOptions>> & { defaultModel?: string; defaultEffort?: string };
type Agent = AutomationCapabilities["agents"][number];

function selection(p: ScheduleSelection, options: Options) {
	const settings: ChatSettings = { worker: known(p.harness) ? p.harness : "", account: p.accountId,
		// WorkerConfig overrides inherited effort even when only model is explicit.
		model: p.model || options.defaultModel || "", effort: p.effort || (!p.model && options.defaultEffort) || "",
		useMemories: p.useMemories };
	const { login, selected, issue } = chatSelection(settings, options);
	const resolved = JSON.stringify([login?.id, selected?.id, settings.effort || selected?.defaultEffort]);
	// A device ID identifies the CLI slot even after the user or organization changes.
	const device = login?.device ? JSON.stringify([login.email, login.orgId, login.orgName]) : undefined;
	const problem = options.agentError ? "Couldn’t check models or accounts. Check sign-in on the host and refresh." :
		!p.accountId && !login && options.accounts.length ?
		"No default login is available. Choose a signed-in account." : issue;
	return { settings, login, selected, resolved, device, issue: problem };
}

async function scheduledOptions(api: PairedClient, harness: string, signal: AbortSignal, project: string, agent?: Agent, refreshAccounts = false): Promise<Options> {
	if (!project || !known(harness)) return chatOptions(api, harness, signal, refreshAccounts);
	const memory = memoryChoice(harness, { status: agent?.memoryStatus === "available" ? "available" : "unavailable",
		source: agent?.memoryScope === "project" ? "project" : agent?.memoryScope === "host" ? "host" : undefined,
		key: agent?.memoryKey });
	const [provider, { body: { defaults } }] = await Promise.all([
		providerOptions(api, harness, signal, refreshAccounts), api.read("getTaskLaunch", { projectId: project, worker: harness }, signal),
	]);
	if (defaults?.projectId !== project || defaults.worker !== harness || !defaults.config ||
		![defaults.config.model, defaults.config.effort].every(v => v === undefined || typeof v === "string"))
		throw new HostError("getTaskLaunch", 409);
	return { ...provider, worker: harness, defaultModel: defaults.config.model, defaultEffort: defaults.config.effort,
		memory: agent?.memoryScope === "host" && memory.key ? { ...memory, note: "Host memories (fallback)" } : memory };
}

function memoryFor(agent: Agent | undefined, options?: Options) {
	if (!options) return { note: "Checking host memories…" };
	if (!options.memory.key || agent?.memoryStatus === "available" && agent.memoryScope === "host") return options.memory;
	return { note: "Host memories are unavailable. Check host settings and refresh." };
}

export type DraftReview = { memory?: string; device?: string };

export function useScheduledAgent(client: PairedClient | undefined, c: AutomationCapabilities | undefined,
	p: ScheduleSelection, review?: DraftReview & { resolved?: string }, project = "") {
	const { harness, accountId, model, useMemories, approvalMode } = p;
	const roster = useLive(client, "", "schedule-agents", chatAgents, { projectEventsOnly: true });
	const agents = roster.verified ? roster.value ?? [] : [];
	const installed = agents.find(a => a.id === harness);
	const agent = c?.agents.find(a => a.harness === harness);
	const key = JSON.stringify([harness, accountId, model, agent]);
	const config = useLive(installed ? client : undefined, project, key, (api, signal) => scheduledOptions(api, harness, signal, project, agent),
		{ projectEventsOnly: true });
	const options = installed && config.verified ? config.value : undefined;
	const current = options && selection(p, options);
	const modes = useLaunchModes(options && agent?.approvalModes.length ? client : undefined, project, harness,
		accountId || current?.login?.id, model || current?.selected?.id);
	const policy = scheduledPolicy(harness, approvalMode, agent && !agent.unavailable ? agent.approvalModes : [], modes.offer);
	const memory = !installed && roster.verified || config.error ? { note: "Check agent availability." } : project && options ? options.memory : memoryFor(agent, options);
	// Observe changes on the saved overview. Only explicit draft consent
	// can authorize a new or interrupted write.
	const observing = useMemories && !review;
	const [observed, observe] = useState<string>();
	useLayoutEffect(() => {
		if (!observing) observe(undefined);
		else if (memory.key) observe(previous => previous ?? memory.key);
	}, [observing, memory.key]);
	const changed = !!review?.resolved && !!current && !current.issue && current.resolved !== review.resolved;
	const memoryChanged = useMemories && (p.memoryScope !== agent?.memoryScope || (review ? memory.key !== review.memory : !!observed && memory.key !== observed));
	const deviceChanged = !!review?.resolved && !!current && current.device !== review.device;
	function problem() {
		if (roster.error) return "Couldn’t check Chat agents. Refresh settings.";
		if (!roster.verified) return "";
		if (!agents.length) return "No Chat agents are installed. Set up an agent on the host and refresh.";
		if (!installed) return "Choose an installed agent.";
		if (config.error) return "Couldn’t check the account or models. Refresh settings.";
		if (!current) return "";
		if (current.issue) return current.issue;
		if (installed.authentication?.state === "unauthorized" && !current.login?.signedIn)
			return "Sign in on the host or choose a different account.";
		if (changed) return "The default login, model or effort changed. Review the new defaults.";
		if (deviceChanged) return "Check the current host login before saving.";
		if (useMemories && !memory.key) return memory.note + " Check settings or turn off Use memories.";
		if (memoryChanged) return review ? "Confirm the current " + agent?.memoryScope + " memory folder or turn off Use memories." :
			"AO memories changed. Edit the automation to confirm the new source.";
		return policy.issue;
	}
	const issue = problem();
	// Passive reads retain the verified selection. Keep the saved brief
	// readable, but wait for both refreshes before authorizing a write.
	const canPreview = !!current && !issue && !!policy.effective && !!c && available(c, p);
	const valid = canPreview && !config.loading && !roster.loading;
	const login = current?.login;
	const account = join(login?.email, login?.orgName || login?.orgId) || login?.id || accountId;
	const name = installed?.label || (harness ? agentName(harness) : "Choose agent");
	const recipient = harness ? join(name, accountId ? account : join("Default", account)) : name;
	const modelLabel = join(current?.selected?.label || current?.settings.model || model || "Default model",
		effortLabel(p.effort || current?.settings.effort || current?.selected?.defaultEffort || "") || (current?.selected?.efforts?.length ? "Default effort" : ""));
	function choose(worker: string) {
		const next = newAgent(worker);
		if (worker === "deepseek-harness" && c?.agents.some(a => a.harness === worker && a.approvalModes.includes("auto")))
			next.approvalMode = "auto";
		return next;
	}
	// A model or effort edit can update a verified selection, but cannot
	// reset the login or silently accept an unrelated change to defaults.
	function resolveModel(next: ScheduleSelection) {
		if (!options || !review?.resolved || current?.resolved !== review.resolved) return review?.resolved;
		return selection(next, options).resolved;
	}
	function refresh() {
		roster.refresh();
		config.refresh();
		modes.refresh();
	}
	async function recheck(api: PairedClient, fresh: AutomationCapabilities, signal: AbortSignal) {
		if (!valid || !current || !available(fresh, p)) return false;
		const next = await scheduledOptions(api, harness, signal, project, fresh.agents.find(a => a.harness === harness), true);
		const checked = selection(p, next);
		if (checked.issue || identityCheckFailed(checked.login) || checked.resolved !== current.resolved || checked.device !== current.device ||
			useMemories && next.memory.key !== memory.key ||
			!await checkReadiness(api, next, checked.settings, signal)) return false;
		const offer = await readLaunchModes(api, harness, signal);
		const row = fresh.agents.find(a => a.harness === harness);
		return scheduledPolicy(harness, approvalMode, row?.approvalModes ?? [], offer).effective === approvalMode;
	}
	const canConfirm = !!review && !!current && !current.issue && !changed && !config.loading && !roster.loading;
	return { agents, options, current, recipient, modelLabel, name, policy, memory, project, memoryScope: agent?.memoryScope, resolveModel, recordSavedMemory: observe,
		confirmDevice: canConfirm && deviceChanged, confirmMemory: canConfirm && memoryChanged && !!memory.key,
		unconfigured: agent?.memoryStatus === "unconfigured", issue, canPreview, valid, changed, choose, refresh, recheck };
}

export type ScheduledAgent = ReturnType<typeof useScheduledAgent>;
