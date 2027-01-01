import { AGENT_OPTIONS } from "../../packages/product-ui/src/agents";
import { effectiveWorkflow } from "../../packages/product-ui/src/workflow-default";
import { missingFiles, supportsLaunch, taskInputSummary, taskRequirements } from "../../packages/product-ui/src/workflow-inputs";
import type { components } from "../../frontend/src/api/schema";
import { HostError, type Group, type LaunchBody, type PairedClient } from "./client";
import type { ApprovalPick } from "./launchPolicy";
import { memoryChoice } from "./LaunchMemories";
import { tooLong, type FileEntry } from "./files";

type Schema = components["schemas"];
export type TaskType = LaunchBody["taskType"];
export type Definition = Schema["WorkflowDefinition"] & { taskType: TaskType };
export type Preview = Schema["WorkflowPreview"];
type Output = NonNullable<LaunchBody["requestedOutput"]>;
type Agent = LaunchBody["harness"];
// Fails to compile when the daemon and the shared agent list differ.
const agents: readonly Agent[] = AGENT_OPTIONS satisfies readonly NonNullable<Agent>[];
export const outputs: Record<Output, string> = {
	plan: "Plan", exploration: "Exploration", artifact: "Artifact", work_proposals: "Work proposals",
};

export interface WorkSettings {
	// Direct launches only. Queue policy belongs to the queue form.
	approval?: ApprovalPick;
	autoReview?: boolean;
	autoMerge?: boolean;
	reviewers?: LaunchBody["reviewers"];
	// Only newly seeded direct drafts can request the initial host default.
	useMemories?: boolean | "fresh";
	taskType: TaskType;
	workflowRef: string;
	output: Output | "";
	group: string;
	worker: Agent | "";
	account: string;
	model: string;
	effort: string;
	budget: string;
}
export const initialSettings: WorkSettings = {
	taskType: "implementation", workflowRef: "", output: "", group: "", worker: "", account: "", model: "", effort: "", budget: "",
};
export interface Brief {
	settings: WorkSettings; title: string; prompt: string; files: FileEntry[];
}
export interface WorkOptions {
	project: string;
	types: TaskType[];
	workflows: Definition[];
	defaults: Schema["SessionManagerTaskLaunchDefaults"];
	automation?: Schema["ControllersTaskLaunchAutomation"][];
	eligibility?: Schema["TaskEligibility"];
	outputs: Output[];
	groups: Group[];
	agents: Schema["AgentReadinessSnapshot"][];
	reviewerAgents?: Schema["AgentReadinessSnapshot"][];
	accounts: Schema["AgentAccountResponse"][];
	models: Schema["AgentModelInfo"][];
	customModelEntry: Schema["AgentModelsResponse"]["customModelEntry"];
	agentError?: string;
}

export const supported = (type?: string): type is TaskType => type === "planning" || type === "implementation";
export const known = (agent: string): agent is Agent => agents.some(a => a === agent);
export function workflowName(d: Definition) {
	const name = d.ref.split("@")[0].replace(/^(ao|team)\./, "").replace(/[-_.]+/g, " ");
	return d.initialDetails?.name || d.family?.name || name.charAt(0).toUpperCase() + name.slice(1);
}
export const purpose = (d: Definition) => d.family?.description || d.initialDetails?.description ||
	(d.taskType === "planning" ? "Prepare a Planning result." : "Implement changes and track pull requests.");
export function requirements(d: Definition) {
	return [taskInputSummary(d), d.deliverable && "Delivers " + d.deliverable].filter(Boolean).join(" · ");
}

function fileGuidance(workflow: Definition | undefined, count: number) {
	const minimum = taskRequirements(workflow)?.files.minItems;
	if (minimum != null && minimum > count) return missingFiles(minimum - count);
	return undefined;
}

export function draftGuidance(brief: Brief, options: WorkOptions) {
	const { workflow } = selection(brief.settings, options);
	if (!workflow) return;
	const missing = fileGuidance(workflow, brief.files.length);
	const question = !brief.prompt.trim() && "Enter a question or task prompt.";
	if (missing || question) return ["Before approval", question, missing].filter(Boolean).join(" · ");
	return undefined;
}

export async function catalogue(api: PairedClient, projectId: string, signal: AbortSignal) {
	const [{ body: taskTypes }, { body }] = await Promise.all([
		api.read("getTaskTypes", {}, signal), api.read("getWorkflowCatalogue", { projectId }, signal),
	]);
	if (!supportsLaunch(body) || !Array.isArray(body.definitions) || !Array.isArray(taskTypes.types))
		throw new HostError("getWorkflowCatalogue", 501);
	const types = taskTypes.types.map(t => t.type).filter(supported);
	const workflows = body.definitions.filter((d): d is Definition =>
		d.published && !d.family?.archived && !d.inspectionIssue && !d.needsDeliverable && supported(d.taskType) &&
		types.includes(d.taskType) && typeof d.ref === "string" && d.ref.length <= 256 && /^[^\s@]+@[1-9]\d*$/.test(d.ref))
		.sort((a, b) => workflowName(a).localeCompare(workflowName(b)) || b.ref.localeCompare(a.ref, "en", { numeric: true }));
	const eligibility = taskTypes.types.find(t => t.type === "implementation")?.eligibility;
	return { types, workflows, eligibility };
}

export async function workOptions(api: PairedClient, projectId: string, worker: string, signal: AbortSignal): Promise<WorkOptions> {
	const [{ body }, { body: ready }, { body: groups }, library] = await Promise.all([
		api.read("getTaskLaunch", { projectId, worker }, signal), api.read("getAgentReadiness", {}, signal),
		api.read("listTaskGroups", { projectId }, signal), catalogue(api, projectId, signal),
	]);
	const { defaults } = body;
	if (!defaults?.key || defaults.projectId !== projectId || (worker && defaults.worker !== worker) ||
		typeof defaults.autoReview !== "boolean" || !Array.isArray(body.chatHarnesses) || !Array.isArray(body.outputs) || !Array.isArray(defaults.reviewers))
		throw new HostError("getTaskLaunch", 501);
	const agents = ready.agents.filter(a => known(a.id) && body.chatHarnesses.includes(a.id));
	const agent = defaults.worker;
	const options: WorkOptions = {
		...library, project: projectId, defaults, agents,
		reviewerAgents: Array.isArray(body.reviewerHarnesses) ?
			ready.agents.filter(a => known(a.id) && body.reviewerHarnesses!.includes(a.id)) : undefined,
		automation: Array.isArray(body.automation) ? body.automation : undefined,
		outputs: body.outputs.filter((o): o is Output => Object.hasOwn(outputs, o)),
		groups: groups.groups.filter(g => g.projectId === projectId),
		accounts: [], models: [], customModelEntry: "none",
	};
	if (agents.some(a => a.id === agent && a.installation.state !== "not_installed"))
		Object.assign(options, await providerOptions(api, agent, signal));
	return options;
}

export async function providerOptions(api: PairedClient, agent: string, signal: AbortSignal, refreshAccounts = false) {
	const provider = agent === "codex" ? "codex" : agent === "claude-code" ? "claude" : undefined;
	const options: Pick<WorkOptions, "accounts" | "models" | "customModelEntry" | "agentError"> = {
		accounts: [], models: [], customModelEntry: "none",
	};
	try {
		const [models, accounts] = await Promise.all([
			api.read("getAgentModels", { agent }, signal),
			provider ? api.read("listAgentAccounts", refreshAccounts ? { refresh: true } : {}, signal) : undefined,
		]);
		if (models.body.agentId !== agent) throw new HostError("getAgentModels");
		options.accounts = accounts?.body.accounts.filter(a => a.provider === provider) ?? [];
		options.models = models.body.models;
		options.customModelEntry = models.body.customModelEntry ?? (models.body.allowCustom ? "direct" : "none");
	} catch (error) {
		if (!(error instanceof HostError) || error.unsupported) throw error;
		// Keep the lead picker available when one provider cannot answer.
		options.agentError = "Cannot check this lead’s models or accounts. Check sign-in on Desktop and refresh, or choose another lead.";
	}
	return options;
}

// The host distinguishes inheritance from both explicit values, even
// when an override currently agrees with the project.
export function automationKey(options: WorkOptions, review: boolean | undefined, merge: boolean) {
	const choice = options.automation?.find(row => row?.autoReview === review && row?.autoMerge === merge);
	if (choice && choice.key !== options.defaults.key && typeof choice.key === "string" && /^[a-f0-9]{64}$/.test(choice.key))
		return choice.key;
	return undefined;
}

export function launchAutomation(s: WorkSettings, options: WorkOptions) {
	const implementation = s.taskType === "implementation";
	const autoReview = implementation && (s.autoReview ?? options.defaults.autoReview);
	const autoMerge = implementation && s.autoMerge === true;
	const key = implementation ? automationKey(options, s.autoReview, autoMerge) : undefined;
	return { autoReview, autoMerge, choiceKey: key };
}

export function taskMemories(options: WorkOptions) {
	const { worker, memories } = options.defaults;
	if (!options.agents.some(a => a.id === worker && a.installation.state === "installed"))
		return { note: "Choose an installed Chat lead." };
	return memoryChoice(worker, memories);
}

export function selectedWorkflow(s: WorkSettings, options: WorkOptions) {
	return options.workflows.find(d => d.ref === effectiveWorkflow(s) && d.taskType === s.taskType);
}

export function selection(s: WorkSettings, options: WorkOptions) {
	const { defaults, models, accounts } = options;
	const workflow = selectedWorkflow(s, options);
	const agent = options.agents.find(a => a.id === defaults.worker);
	const group = options.groups.find(g => g.id === s.group);
	const account = accounts.find(a => s.account ? a.id === s.account : a.default);
	const modelId = s.model || defaults.config.model;
	const model = models.find(m => modelId ? m.id === modelId : m.isDefault);
	const inherited = defaults.config.effort;
	const effort = s.effort || (s.model && model && !model.efforts?.includes(inherited ?? "") ? "" : inherited) || "";
	return { agent, account, workflow, group, model, modelId, effort };
}

export function validateWork(brief: Brief, options: WorkOptions, mode: "direct" | "queue" | "draft") {
	return workIssue(brief, options, mode)?.message;
}

export interface FieldIssue {
	message: string;
	section?: "Work items" | "Run context" | "Trigger" | "Schedule" | "Workspace" | "Lane" | "Task" | "Prerequisites" | "Agent" | "Reviewers";
	field?: string;
}

export function workIssue(brief: Brief, options: WorkOptions, mode: "direct" | "queue" | "draft"): FieldIssue | undefined {
	const { settings: s, title, prompt, files } = brief;
	const { agent, workflow, group, account, model, modelId, effort } = selection(s, options);
	if (mode !== "direct" && !title.trim()) return { message: "Enter a title." };
	if (title.length > (mode === "direct" ? 100 : 120)) return { message: "Shorten the title." };
	if (tooLong(prompt, false, files)) return { message: "Shorten the brief to 100 KiB or less." };
	let costIssue: FieldIssue | undefined;
	if (s.budget && !(mode !== "direct" && s.budget === "0") && (!/^[1-9]\d*$/.test(s.budget) || Number(s.budget) > 1e9)) {
		costIssue = { section: "Agent", field: "Max cost · USD",
			message: "Use a whole USD limit from " + (mode === "direct" ? 1 : 0) + " to 1,000,000,000 or leave it blank." };
		// Only direct launch prioritises the workflow and required inputs over cost.
		if (mode !== "direct") return costIssue;
	}
	if (!options.types.includes(s.taskType)) return { section: "Task", field: "Task type", message: "Choose a supported task type." };
	if (effectiveWorkflow(s) && !workflow) return { section: "Task", field: "Workflow", message: "This version is unavailable. Update AO on the host or choose a published version." };
	if (mode === "direct" && s.taskType === "implementation") {
		const { choiceKey, autoReview, autoMerge } = launchAutomation(s, options);
		if (s.reviewers && (!choiceKey || !options.reviewerAgents || options.eligibility?.implementationReview === false))
			return { section: "Reviewers", field: "Review", message: "Update AO on the host or use project reviewers for this task." };
		if (s.reviewers && (!s.reviewers.length || s.reviewers.length > 9 || s.reviewers.some(r =>
			!options.reviewerAgents?.some(a => a.id === r.harness))))
			return { section: "Reviewers", field: "Review", message: "Choose available reviewers or use project reviewers." };
		if (!choiceKey && (s.autoReview !== undefined || autoMerge))
			return { section: "Reviewers", field: "Review", message: "Update AO on the host or reset the unsupported PR choices." };
		if (autoReview && options.eligibility?.implementationReview === false || autoMerge && options.eligibility?.autoMerge === false)
			return { section: "Reviewers", field: "Review", message: "This task doesn’t support the selected PR automation. Turn it off before starting." };
	}
	const missing = fileGuidance(workflow, files.length);
	const fileIssue = missing ? { message: missing, field: "Attachments" } : undefined;
	if (mode === "direct" && fileIssue) return fileIssue;
	if (costIssue) return costIssue;
	if (s.output && (s.taskType !== "planning" || !options.outputs.includes(s.output))) return { section: "Task", field: "Expected output", message: "Choose an available Planning output." };
	if (s.group && !group) return { section: "Task", field: "Task group", message: "Choose an available group." };
	if (mode === "draft") return !prompt.trim() && !workflow ? { message: "Enter a brief." } : undefined;
	if (!agent || agent.installation.state === "not_installed") return { section: "Agent", field: "Lead agent", message: "Choose an installed Chat lead or configure one in Desktop → Host settings → Harnesses." };
	if (mode === "direct" && s.useMemories === true) {
		const memory = taskMemories(options);
		if (!memory.key) return { section: "Agent", field: "Use memories", message: memory.note + " Turn off Use memories or change the lead." };
	}
	if (options.agentError) return { section: "Agent", field: "Lead agent", message: options.agentError };
	const cliDefault = !s.account && account?.default && account.device && account.loggedIn;
	if ((s.account && !account) || (account && !account.signedIn && !cliDefault)) return { section: "Agent", field: mode === "direct" ? "Account" : "Lead agent", message: "Select a signed-in account or sign in on Desktop under Host settings → Harnesses." };
	// The harness can resolve a project alias. A saved picker selection must
	// still be present in the current catalog.
	const inheritedAlias = !s.model && options.customModelEntry === "direct";
	if ((modelId && !model && !inheritedAlias) || model?.unavailableReason || model?.requiresVersion)
		return { section: "Agent", field: "Model", message: "Model unavailable. Choose another model or update this harness on Desktop." };
	if (effort && model && !model.efforts?.includes(effort)) return { section: "Agent", field: "Effort", message: "Choose an available effort for this model." };
	if (!prompt.trim()) return { message: workflow ? "Enter a question or task prompt." : "Enter a brief." };
	return fileIssue;
}

export function previewIssues(preview?: Preview, draft = false) {
	if (!preview) return [];
	const issues = [...preview.issues ?? [], ...(draft ? [] : preview.inputIssues?.map(i => i.message) ?? [])];
	const { panel, workflowPublisher: publisher } = preview;
	if (preview.panelRoles?.length && !panel) issues.push("Update AO on the host to verify the review panel.");
	if (panel?.active) {
		if (!panel.matches || !panel.key || !panel.reviewers?.length || panel.blocker || panel.currentIssue || panel.rows?.some(r => r.blocker))
			issues.push("Check the ordered reviewers and their accounts. Only a matching panel can start here.");
		if (!draft && (!publisher?.login || !Number.isSafeInteger(publisher.id) || publisher.id <= 0))
			issues.push("Sign in to GitHub on the host, then retry the preview.");
	}
	return issues;
}
