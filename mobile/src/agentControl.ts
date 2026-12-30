import { HostError, type PairedClient, type Session, type StopSelection, type StoppedAgent, type WriteGuard } from "./client";
import { acceptsMessages, identity, readPage, restriction } from "./conversation";
import { agent, archived, instance, title, valid } from "./discovery";
import { inspectFinish, lifecycleLead, teamBlock, teamFacts } from "./finishReview";
import { projectNames } from "./Projects";
import { readControls } from "./taskState";
import { known } from "./workSettings";

export type Action = "restart" | "resume" | "stop" | "all" | "reset";
export interface Target {
	lead: Session;
	row: Session;
	project: string;
	projectLabel?: string;
}

function eligibleRuntime(row: Session) {
	return valid(row) && /^[a-f0-9]{64}$/.test(row.agentRevision ?? "") && known(row.harness ?? "") &&
		!archived(row) && !row.queueBlockerId && !row.queueRequestResolved &&
		row.statusReadiness === "ready" && !row.hibernatedAt && !!row.status && row.status !== "no_signal" &&
		(!row.provisionState || row.provisionState === "ready") && ["chat", "tui"].includes(row.mode);
}

export function eligible(row: Session) {
	return eligibleRuntime(row) && !restriction(row);
}

export const agentName = (row: Session) => row.taskParentId ? title(row) :
	row.kind === "orchestrator" ? "the orchestrator" : agent(row);

function binding(row: Session) {
	return [instance(row), row.projectId, row.kind, row.taskParentId, row.taskLifecycle, row.taskType, row.queueOwned,
		row.mode, row.harness, row.model, row.branch, row.agentRevision, row.terminalGeneration, row.workflowRef, title(row)];
}

function same(row: Session, expected: Session) {
	return eligible(row) && JSON.stringify(binding(row)) === JSON.stringify(binding(expected));
}

async function currentOrchestrator(api: PairedClient, signal: AbortSignal, project: string, id: string) {
	const [{ body: { session } }, { body }] = await Promise.all([
		api.read("getSession", { sessionId: id }, signal),
		api.read("listSessions", { project, active: true, kind: "orchestrator", limit: 2, cursor: "" }, signal),
	]);
	if (!valid(session) || session.id !== id || session.projectId !== project || session.taskParentId ||
		session.kind !== "orchestrator" || archived(session) || session.provisionState === "failed" ||
		body.nextCursor || body.sessions.length !== 1 || !valid(body.sessions[0]) || archived(body.sessions[0]) ||
		instance(body.sessions[0]) !== instance(session) || body.sessions[0].kind !== "orchestrator" ||
		body.sessions[0].projectId !== project) throw new HostError("getSession", 409);
	return { session, listed: body.sessions[0] };
}

function runningOrchestrator(row: Session) {
	return !row.taskParentId && !row.needsResume &&
		["working", "idle", "needs_input"].includes(row.status) &&
		["idle", "active", "waiting_input", "blocked"].includes(row.activity?.state);
}

export async function inspectAgent(api: PairedClient, signal: AbortSignal, target: Target) {
	const { project, projectLabel, lead: expected } = target;
	const orchestrator = expected.kind === "orchestrator";
	let lead: Session, members: Session[] = [], revision = 0, workflow;
	let canStopOrchestrator = false;
	if (orchestrator) {
		if (!project || project === "__standalone__" || !projectLabel || target.row.id !== expected.id) return;
		const [{ session, listed }, { body }] = await Promise.all([currentOrchestrator(api, signal, project, expected.id),
			api.read("listProjects", {}, signal)]);
		const projects = body.projects.filter(p => !p.archivedAt);
		const matching = projects.filter(p => p.id === project);
		if (matching.length !== 1 || projectNames(projects)(matching[0]) !== projectLabel) return;
		lead = session;
		// listSessions confirms the current runtime. Only getSession supplies
		// interactionState, checked on the displayed and fresh detail rows.
		canStopOrchestrator = !api.stopAgentsUnavailable && eligible(expected) && eligibleRuntime(listed) &&
			(listed.interactionState === undefined || !restriction(listed)) && listed.agentRevision === session.agentRevision &&
			[expected, listed, session].every(runningOrchestrator);
	} else if (expected.queueOwned) {
		// Reuse the reopen checks for the remaining start only. A settled
		// queue item continues to own the lead after its task reopens.
		if (target.row.id !== expected.id || expected.activity?.state !== "exited") return;
		const start = await inspectFinish(api, signal, expected, "start", project);
		if (!start.data || start.data.action !== "resume" || start.data.lead.activity?.state !== "exited" ||
			start.owner?.outcome !== "completed" || start.owner.phase !== "completed") return;
		lead = start.data.lead;
		members = start.agents;
		revision = start.data.task.revision;
		workflow = start.key;
	} else {
		if (!lifecycleLead(expected, project)) return;
		const [data, roster] = await Promise.all([readControls(api, signal, expected),
			api.read("listTaskAgents", { sessionId: expected.id }, signal)]);
		lead = data.lead;
		if (!lifecycleLead(lead, project) || !data.action || data.task.lifecycle !== "open" || lead.queueOwned) return;
		members = roster.body.agents;
		if (!Array.isArray(members) || members.some(m => !valid(m) || m.kind !== "task_agent" ||
			m.taskParentId !== lead.id || m.projectId !== lead.projectId) ||
			new Set([lead, ...members].map(r => r.id)).size !== members.length + 1) return;
		revision = data.task.revision;
		workflow = [data.task.epoch, data.task.executor, data.task.workflowRun, data.budgetKey];
	}
	if (!same(lead, expected)) return;
	const row = [lead, ...members].find(r => r.id === target.row.id);
	if (!row || !same(row, target.row) || row !== lead && row.taskLifecycle !== "open") return;
	const exited = row.activity?.state === "exited";
	if (exited && row.status === "working" || !exited && (row.needsResume || row.status === "exited" ||
		!["idle", "active", "waiting_input", "blocked"].includes(row.activity?.state))) return;
	const chat = row.mode === "chat" ? await readPage(api, row.id, signal) : undefined;
	if (chat && (!chat.conversationId || chat.harness && chat.harness !== row.harness || chat.threadState?.status === "closed" || chat.threadState?.archivedAt ||
		chat.threadState?.closedAt || (exited ? chat.controller !== "stopped" : !["busy", "ready"].includes(chat.controller)))) return;
	const key = JSON.stringify([projectLabel, binding(lead), binding(row), workflow, chat && identity(chat)]);
	const team = !orchestrator && !lead.queueOwned && !teamBlock(lead, members, true) ?
		JSON.stringify([teamFacts(lead, members), members.map(m => [m.id, m.agentRevision, title(m)]).sort()]) : undefined;
	const canStop = orchestrator ? canStopOrchestrator && (!chat || acceptsMessages(chat)) : !!row.taskParentId;
	return { lead, row, members, project, orchestrator, key, team, revision, exited, canStop };
}

export type Review = NonNullable<Awaited<ReturnType<typeof inspectAgent>>>;
export function permits(review: Review, action: Action) {
	if (action === "all") return review.orchestrator || !!review.team;
	if (action === "reset") return review.orchestrator;
	if (action === "stop" && !review.canStop) return false;
	return review.exited === (action === "resume");
}

export function selection(review: Review, all: boolean): StopSelection {
	if (!all) return { scope: "agent", sessionId: review.row.id };
	return review.orchestrator ? { scope: "project", projectId: review.project } :
		{ scope: "task", sessionId: review.lead.id };
}

export interface Outcome { name: string; state: StoppedAgent["state"] | "unknown" }
export function outcomes(review: Review, all: boolean, agents: StoppedAgent[]): Outcome[] {
	const expected = all ? [review.lead, ...review.members] : [review.row];
	const results = new Map<string, StoppedAgent>();
	let invalid = !Array.isArray(agents);
	if (!invalid) for (const value of agents) {
		if (!value || typeof value.sessionId !== "string" || !value.sessionId || results.has(value.sessionId)) {
			invalid = true;
			break;
		}
		results.set(value.sessionId, value);
	}
	if (!all && results.size !== 1) invalid = true;
	const rows = new Map(expected.map(r => [r.id, agentName(r)]));
	if (all) for (const id of results.keys()) if (!rows.has(id)) rows.set(id, id);
	const names = [...rows.values()];
	return [...rows].flatMap<Outcome>(([id, label]) => {
		const value = results.get(id);
		const name = names.indexOf(label) !== names.lastIndexOf(label) ? label + " · " + id : label;
		if (invalid || !value) return { name, state: "unknown" };
		const success = value.state === "stopped" || value.state === "already_stopped";
		const error = value.error || value.errorCode || value.reviewerFailed;
		if (!all && review.orchestrator && (value.agentState !== undefined && value.agentState !== value.state || success && error))
			return { name, state: "unknown" };
		if (all && value.reviewerFailed) {
			// Older servers only report the aggregate failure.
			const state = value.agentState;
			return [{ name, state: state === "stopped" || state === "already_stopped" || state === "failed" ? state : "unknown" },
				{ name: name + " · reviewer", state: "failed" }];
		}
		const state = error || value.state === "failed" ? "failed" : success ? value.state : "unknown";
		return { name, state };
	});
}

// A stop advances the aggregate task revision. Re-read it under a new
// guard, retaining the controller, open epoch, provider and budget binding.
export async function dispatchAgent(api: PairedClient, signal: AbortSignal, guard: WriteGuard, sent: () => void,
	target: Target, reviewed: Review, action: Action, afterStop = false) {
	const fresh = await inspectAgent(api, signal, target);
	if (!fresh || fresh.key !== reviewed.key || !permits(fresh, action) ||
		(afterStop ? fresh.revision < reviewed.revision : fresh.revision !== reviewed.revision || fresh.exited !== reviewed.exited) ||
		action === "all" && fresh.team !== reviewed.team) return { changed: true } as const;
	const { row, lead, project } = fresh;
	const args = { sessionId: row.id, expectedAgentRevision: row.agentRevision! };
	if (action === "reset") {
		const { body: { orchestrator } } = await api.write("spawnOrchestrator",
			{ projectId: project, clean: true, expectedAgentRevision: args.expectedAgentRevision }, guard, signal, sent);
		if (signal.aborted || !orchestrator?.id || typeof orchestrator.id !== "string" || orchestrator.id === row.id ||
			orchestrator.projectId !== project) throw new Error();
		// A failed verification read cannot establish that the write was refused.
		try {
			const { session: next } = await currentOrchestrator(api, signal, project, orchestrator.id);
			return { next } as const;
		} catch {
			throw new Error("Replacement unconfirmed");
		}
	}
	if (action === "resume") {
		const { body } = row.kind === "worker" ?
			await api.write("resumeAgent", { ...args, expectedOpenRevision: fresh.revision }, guard, signal, sent) :
			await api.write(row.kind === "task_agent" ? "resumeMember" : "resumeOrchestrator", args, guard, signal, sent);
		const session = body.session;
		if (body.ok !== true || body.sessionId !== row.id || !valid(session) || instance(session) !== instance(row) ||
			session.projectId !== row.projectId || session.taskParentId !== row.taskParentId || session.kind !== row.kind ||
			archived(session)) throw new Error();
		return { started: true } as const;
	}
	const all = action === "all";
	const { body } = await api.write("stopAgents", { ...selection(fresh, all),
		expectedAgentRevision: all ? lead.agentRevision! : args.expectedAgentRevision }, guard, signal, sent);
	return { results: outcomes(fresh, all, body.agents) } as const;
}
