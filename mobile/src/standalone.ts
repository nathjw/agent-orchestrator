import { HostError, type PairedClient, type Session, type StandaloneBody } from "./client";
import { instance, valid } from "./discovery";
import type { LaunchPolicy } from "./launchPolicy";
import { memoryChoice } from "./LaunchMemories";
import { known, providerOptions, type WorkSettings } from "./workSettings";

export type ChatSettings = Pick<WorkSettings, "approval" | "worker" | "model" | "effort" | "account" | "useMemories">;
export interface Opening {
	body: StandaloneBody;
	policy?: string;
	ids: string[];
	acknowledged?: string;
	conflict?: boolean;
}

export async function chatAgents(api: PairedClient, signal: AbortSignal) {
	const [{ body }, { body: readiness }] = await Promise.all([
		api.read("getStandaloneLaunch", { worker: "" }, signal),
		api.read("getAgentReadiness", {}, signal),
	]);
	if (body.worker !== "" || !Array.isArray(body.chatHarnesses)) throw new HostError("getStandaloneLaunch", 501);
	return readiness.agents.filter(a => known(a.id) && body.chatHarnesses.includes(a.id) && a.installation.state === "installed");
}

export async function chatOptions(api: PairedClient, worker: string, signal: AbortSignal, refreshAccounts = false) {
	const [{ body }, provider] = await Promise.all([
		api.read("getStandaloneLaunch", { worker }, signal), providerOptions(api, worker, signal, refreshAccounts),
	]);
	if (!known(worker) || worker !== body.worker || !body.chatHarnesses.includes(worker))
		throw new HostError("getStandaloneLaunch", 409);
	const memory = memoryChoice(worker, body.memories?.source === "project" ? undefined : body.memories);
	return { ...provider, memory, worker };
}

type Options = Awaited<ReturnType<typeof chatOptions>>;
export function chatSelection(settings: ChatSettings, options: Options) {
	const { model, account, effort } = settings;
	const selected = options.models.find(m => model ? m.id === model : m.isDefault);
	const login = options.accounts.find(a => account ? a.id === account : a.default);
	const device = !account && login?.default && login.device && login.loggedIn;
	let issue = options.agentError;
	if (settings.worker !== options.worker) issue = "Check the selected agent.";
	else if (settings.useMemories && !options.memory.key) issue = options.memory.note + " Turn off Use memories in Settings.";
	else if (account && !login || login && !login.signedIn && !device) issue = "Choose a signed-in account in Settings.";
	else if (model && !selected || selected?.requiresVersion || selected?.unavailableReason) issue = "Choose an available model in Settings.";
	else if (effort && !selected?.efforts?.includes(effort)) issue = "Choose an available effort in Settings.";
	return { selected, login, issue };
}

export function openingBody(id: string, prompt: string, settings: ChatSettings, options: Options, policy: LaunchPolicy): StandaloneBody {
	const { selected, login, issue } = chatSelection(settings, options);
	if (issue || !policy.effective || policy.harness !== settings.worker || !prompt.trim() || typeof settings.useMemories !== "boolean") throw new HostError("getStandaloneLaunch", 409);
	return {
		...policy.fields,
		clientRequestId: id, prompt, displayName: prompt.trim().slice(0, 100).replace(/[\uD800-\uDBFF]$/, ""), harness: options.worker,
		model: selected?.id, effort: settings.effort || undefined,
		...(login && (login.signedIn ? { accountId: login.id } : { expectedDefaultAccountId: login.id })),
		useMemories: settings.useMemories, expectedMemoryKey: settings.useMemories ? options.memory.key : undefined,
	};
}

export async function checkReadiness(api: PairedClient, options: Options, settings: ChatSettings, signal: AbortSignal) {
	const { login } = chatSelection(settings, options);
	const { body } = await api.read("ensureAgentReadiness", { agentIds: [options.worker] }, signal);
	const agent = body.agents.find(a => a.id === options.worker);
	return agent?.installation.state === "installed" && (agent.effectiveReadiness === "ready" ||
		agent.authentication.state === "configured" || !!login?.signedIn && !login.device);
}

export function checkStandalone(row: Session, request: StandaloneBody) {
	if (!valid(row) || row.projectId !== undefined && row.projectId !== "" || row.kind !== "worker" ||
		row.taskParentId || row.mode !== "chat" || row.harness !== request.harness || row.queueOwned)
		throw new HostError("getStandaloneReceipt", 409);
	return instance(row);
}

export async function standaloneReceipt(api: PairedClient, id: string, attempt: Opening | undefined, signal: AbortSignal) {
	const mismatch = new HostError("getStandaloneReceipt", 409);
	if (attempt && (attempt.conflict || attempt.body.clientRequestId !== id)) throw mismatch;
	const { body } = await api.read("getStandaloneReceipt", { clientRequestId: id }, signal);
	if (body.clientRequestId !== id || body.projectId !== "" || typeof body.sessionId !== "string") throw mismatch;
	if (!body.sessionId) {
		if (attempt?.acknowledged) throw mismatch;
		return null;
	}
	// A new ID must be unused. Only a saved request can authorize recovery.
	if (!attempt) throw mismatch;
	const { body: { session } } = await api.read("getSession", { sessionId: body.sessionId }, signal);
	const key = checkStandalone(session, attempt.body);
	if (session.id !== body.sessionId || attempt.acknowledged && attempt.acknowledged !== key) throw mismatch;
	return session;
}
