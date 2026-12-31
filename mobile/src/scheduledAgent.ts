import { useLayoutEffect, useState } from "react";
import type { AutomationCapabilities, PairedClient, WorkerProfile } from "./client";
import { useLive } from "./discovery";
import { readLaunchModes, scheduledPolicy, useLaunchModes } from "./launchPolicy";
import { chatAgents, chatOptions, chatSelection, checkReadiness, type ChatSettings } from "./standalone";
import { available, newAgent } from "./schedule";
import { known } from "./workSettings";
import { agentName, join } from "./WorkFacts";
import { effortLabel } from "./ModelEffort";

type Options = Awaited<ReturnType<typeof chatOptions>>;
type Agent = AutomationCapabilities["agents"][number];

function selection(p: WorkerProfile, options: Options) {
	const settings: ChatSettings = { worker: known(p.harness) ? p.harness : "", account: p.accountId,
		model: p.model, effort: p.effort, useMemories: p.useMemories };
	const { login, selected, issue } = chatSelection(settings, options);
	const resolved = JSON.stringify([login?.id, selected?.id, p.effort || selected?.defaultEffort]);
	const problem = options.agentError ? "Couldn’t check models or accounts. Check sign-in on the host and refresh." :
		!p.accountId && !login && options.accounts.length ?
		"No default login is available. Choose a signed-in account." : issue;
	return { settings, login, selected, resolved, issue: problem };
}

function memoryFor(agent: Agent | undefined, options?: Options) {
	if (!options) return { note: "Checking host memories…" };
	if (!options.memory.key || agent?.memoryStatus === "available" && agent.memoryScope === "host") return options.memory;
	return { note: "Host memories are unavailable. Check host settings and refresh." };
}

export function useScheduledAgent(client: PairedClient | undefined, c: AutomationCapabilities | undefined,
	p: WorkerProfile, resolved?: string) {
	const { harness, accountId, model, useMemories, approvalMode } = p;
	const roster = useLive(client, "", "schedule-agents", chatAgents, { projectEventsOnly: true });
	const agents = roster.verified ? roster.value ?? [] : [];
	const installed = agents.find(a => a.id === harness);
	const agent = c?.agents.find(a => a.harness === harness);
	const key = JSON.stringify([harness, accountId, model, agent]);
	const config = useLive(installed ? client : undefined, "", key, (api, signal) => chatOptions(api, harness, signal),
		{ projectEventsOnly: true });
	const options = installed && config.verified ? config.value : undefined;
	const current = options && selection(p, options);
	const modes = useLaunchModes(options && agent?.approvalModes.length ? client : undefined, "", harness,
		accountId || current?.login?.id, model || current?.selected?.id);
	const policy = scheduledPolicy(harness, approvalMode, agent && !agent.unavailable ? agent.approvalModes : [], modes.offer);
	const memory = !installed && roster.verified || config.error ? { note: "Check agent availability." } : memoryFor(agent, options);
	// A preview token lives only for this review. A different folder under
	// the same scope needs a new opt-in, even if the toggle is still on.
	const [reviewed, review] = useState<string>();
	useLayoutEffect(() => {
		if (!useMemories) review(undefined);
		else if (!reviewed && memory.key) review(memory.key);
	}, [useMemories, memory.key, reviewed]);
	const changed = !!resolved && !!current && !current.issue && current.resolved !== resolved;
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
		if (useMemories && (!memory.key || p.memoryScope !== "host" || reviewed && memory.key !== reviewed))
			return "AO memories changed. Turn off Use memories and check the source before enabling it again.";
		return policy.issue;
	}
	const issue = problem();
	const valid = !!current && !issue && !!policy.effective && !!c && available(c, p) && !config.loading && !roster.loading;
	const login = current?.login;
	const account = login?.email || login?.orgName || login?.id || accountId;
	const name = installed?.label || (harness ? agentName(harness) : "Choose agent");
	const recipient = harness ? join(name, accountId ? account : join("Default", account)) : name;
	const modelLabel = join(current?.selected?.label || model || "Default model",
		effortLabel(p.effort || current?.selected?.defaultEffort || "") || (current?.selected?.efforts?.length ? "Default effort" : ""));
	function choose(worker: string) {
		const next = newAgent(worker);
		if (worker === "deepseek-harness" && c?.agents.some(a => a.harness === worker && a.approvalModes.includes("auto")))
			next.approvalMode = "auto";
		return next;
	}
	function refresh() {
		roster.refresh();
		config.refresh();
		modes.refresh();
	}
	async function recheck(api: PairedClient, fresh: AutomationCapabilities, signal: AbortSignal) {
		if (!valid || !current || !available(fresh, p)) return false;
		const next = await chatOptions(api, harness, signal);
		const checked = selection(p, next);
		if (checked.issue || checked.resolved !== current.resolved || useMemories && next.memory.key !== memory.key ||
			!await checkReadiness(api, next, checked.settings, signal)) return false;
		const offer = await readLaunchModes(api, harness, signal);
		const row = fresh.agents.find(a => a.harness === harness);
		return scheduledPolicy(harness, approvalMode, row?.approvalModes ?? [], offer).effective === approvalMode;
	}
	return { agents, options, current, recipient, modelLabel, name, policy, memory,
		unconfigured: agent?.memoryStatus === "unconfigured", issue, valid, changed, choose, refresh, recheck };
}

export type ScheduledAgent = ReturnType<typeof useScheduledAgent>;
