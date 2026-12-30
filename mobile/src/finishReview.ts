import type { PairedClient, Session } from "./client";
import { acceptsMessages, activeTurn, identity, readPage, waitingTurns } from "./conversation";
import { archived, instance, title, valid } from "./discovery";
import { readRun, runBlocked } from "./planning";
import { readQueue, type Summary } from "./queue";
import { readControls, stopped } from "./taskState";

export type Finish = "complete" | "archive" | "stop" | "restore" | "reopen";
export type Step = Finish | "start";
export const returning = (action: Step) => action === "restore" || action === "reopen" || action === "start";

// projectId is omitted on the wire for standalone sessions. Require the
// General Chat destination and the matching root detail, never a fallback
// for a project whose identity or queue could not be verified.
export function lifecycleLead(lead: Session, project: string) {
	if (lead.kind !== "worker" || lead.taskParentId || lead.taskAgentArchived || lead.projectId === "__standalone__") return false;
	if (project === "") return (lead.projectId === undefined || lead.projectId === "") && lead.mode === "chat" &&
		lead.taskType === "implementation" && !lead.queueOwned && !lead.taskGroupId && !lead.queueBlockerId;
	return !!project && lead.projectId === project && ["planning", "implementation", "pr_review"].includes(lead.taskType);
}

export type Controls = Awaited<ReturnType<typeof readControls>>;

export function teamBlock(lead: Session, agents: Session[], stop = false) {
	if (!Array.isArray(agents) || new Set([lead, ...agents].map(a => a?.id)).size !== agents.length + 1 ||
		agents.some(a => !valid(a) || a.taskParentId !== lead.id || a.projectId !== lead.projectId || a.kind !== "task_agent"))
		return "Refresh Team to verify every task agent.";
	for (const row of [lead, ...agents]) {
		if (row.taskAgentStopPending || row.taskOperationId || row.interactionState === "transition")
			return "Wait for the task operation to finish. Check Details.";
		if (row !== lead && (row.isTerminated || row.taskAgentArchived)) continue;
		if (row.taskAgentLocked || row.interactionState === "checkpoint") return "Check the lock or checkpoint in Team.";
		if (row.interactionState === "queue_hold") return "Stopped by the queue. Check the work item.";
		if (row.taskCostLimitReached) return "Review the cost limit on Desktop.";
		if (row.statusReadiness !== "ready" || !["chat", "tui"].includes(row.mode) || row.provisionState && row.provisionState !== "ready" ||
			!(row.interactionState === "available" || row.interactionState === "blocked" && lead.taskLifecycle !== "open" ||
				row !== lead && row.interactionState === "workflow"))
			return "Wait for the host to verify the team and any holds.";
		if (stop && lead.projectId) continue;
		if (row.status === "needs_input" || ["waiting_input", "blocked"].includes(row.activity?.state))
			return "Resolve pending questions or approvals in " + (row === lead ? "Chat." : "Team.");
		if (stop) continue;
		if (row.status === "working" || row.activity?.state === "active" || row.hasActiveTaskAgent)
			return row === lead ? "Wait for the current turn to finish." : "Wait for the task agent to finish. Check Team.";
		if (!["idle", "exited"].includes(row.activity?.state) || row.status === "no_signal")
			return "Wait for the host to confirm agent activity.";
	}
	return undefined;
}

export function teamFacts(lead: Session, agents: Session[]) {
	return JSON.stringify([lead, ...agents].map(row => [instance(row), row.kind, row.mode, row.terminalGeneration,
		row.statusReadiness, row.activity?.state, row.status, row.interactionState, row.taskOperationId,
		row.lastUserMessageAt, row.needsResume, row.taskLifecycle, row.taskType, row.harness, row.workflowRef,
		!!row.isTerminated, !!row.taskAgentArchived, !!row.taskAgentLocked, !!row.taskAgentStopPending]).sort());
}

// The list and roster do not include queued turns or parked approvals.
export async function chatFacts(api: PairedClient, signal: AbortSignal, members: Session[], stopping = false) {
	const chats = await Promise.all(members.filter((r, i) => r.mode === "chat" && (!i || !r.isTerminated && !r.taskAgentArchived))
		.map(r => readPage(api, r.id, signal)));
	for (const chat of chats) {
		if (chat.liveStateIncomplete || chat.turnsDeferred) return { block: "Check the full conversation state on Desktop." };
		if (chat.activities.some(a => ["user_input", "approval"].includes(a.activityKind) && a.status === "pending"))
			return { block: "Resolve the pending question or approval in Chat or Team." };
		if (stopping) continue;
		if (activeTurn(chat) || waitingTurns(chat).length || chat.controller === "busy" || chat.messages.some(m => m.streaming))
			return { block: "Wait for the current turn to finish." };
		if (!["ready", "hibernated", "stopped"].includes(chat.controller))
			return { block: "Wait for the host to verify Chat activity." };
	}
	const lead = chats.find(c => c.sessionId === members[0].id);
	return { usable: lead && acceptsMessages(lead), stopped: lead?.controller === "stopped",
		key: JSON.stringify(chats.map(c => [c.sessionId, identity(c), c.controller, c.latestSequence, c.turns.at(-1)?.id]).sort()) };
}

export function finishBlock(action: Step, data: Controls, agents: Session[], project: string, owner?: Summary) {
	const { lead, task, budget, group } = data;
	const source = { complete: "open", archive: "completed", restore: "archived", reopen: "completed", start: "open" };
	if (!lifecycleLead(lead, project) || !!archived(lead) !== (action === "restore") ||
		(action === "stop" ? !["open", "on_hold"].includes(task.lifecycle) : task.lifecycle !== source[action]) ||
		action === "complete" && lead.taskType === "planning")
		return "Task type or state changed. Reopen More to review it.";
	if (task.operation) return task.operation.phase === "recovery_required" ?
		"Retry the interrupted task operation on Desktop." : "Wait for the task operation to finish. Check Details.";
	if (stopped(budget) || group?.value.reached || group?.value.resumeRequired || group?.value.pendingStops)
		return "Review task and group cost limits on Desktop.";
	if (owner && (owner.state !== "completed" || owner.canCancelFollowup ||
		returning(action) && (owner.outcome === "cancelled" || owner.cancelRequested || owner.followupFailed)) ||
		returning(action) && (lead.queueRequestResolved || lead.queueBlockerId) || lead.interactionState === "queue_hold")
		return "Open the queue item to manage this work.";
	if (action === "complete" && (task.executor === "engine" && !task.workflowRun ||
		task.waitReason === "Implementation workflow pending")) return "Wait for the host to attach the workflow.";
	return teamBlock(lead, agents, action === "stop");
}

export function finishKey(data: Controls, agents: Session[]) {
	const { lead, task } = data;
	return JSON.stringify([data.key, title(lead), task.lifecycle, task.operation?.id, task.workflowRef,
		task.completionReason, teamFacts(lead, agents)]);
}

function operationBlock({ lead, task }: Controls, action: Step, owner?: Summary, run?: Awaited<ReturnType<typeof readRun>>) {
	if (!run) return;
	if (!run.currentEpoch || run.lifecycle !== task.lifecycle || !Number.isSafeInteger(run.revision) || run.revision < 1 ||
		run.workflowRef !== task.workflowRef || run.workflowRef !== lead.workflowRef || run.taskType && run.taskType !== lead.taskType ||
		run.item && run.item !== owner?.id) return "The workflow or work item changed. Check Run and Queue.";
	// An ended run belongs to the old epoch. Its outcome remains history.
	const blocked = returning(action) && task.lifecycle !== "open" ?
		run.hold || run.blockers?.length || run.steps.some(s => !s.superseded && (s.control || s.status === "gate")) : runBlocked(run);
	if (action !== "stop" && (blocked || run.steps.some(s => !s.superseded &&
		["pending", "claimed", "checking", "inspection"].includes(s.status))))
		return "Check Run for pending steps, decisions or holds.";
	return undefined;
}

export async function inspectFinish(api: PairedClient, signal: AbortSignal, expected: Session, action: Step, project: string) {
	if (!lifecycleLead(expected, project)) return { block: "Open the worker in its original workspace." };
	const [data, roster, queue] = await Promise.all([readControls(api, signal, expected),
		api.read("listTaskAgents", { sessionId: expected.id }, signal), project ? readQueue(api, project, signal) : undefined]);
	const { lead, task } = data;
	const agents = roster.body.agents;
	const owners = queue?.items.filter(i => i.leadSessionId === lead.id) ?? [];
	const [owner] = owners;
	if (owners.length > 1 || lead.queueOwned && !owner || owner && (owner.draft || !(Date.parse(owner.createdAt) <= Date.parse(lead.createdAt)) ||
		owner.completedAt && !(Date.parse(owner.completedAt) >= Date.parse(lead.createdAt))))
		return { block: "Couldn’t verify the owning work item. Check Queue." };
	const block = finishBlock(action, data, agents, project, owner);
	if (block) return { block };
	const [run, chat] = await Promise.all([task.workflowRun ? readRun(api, task, signal) : undefined,
		action !== "stop" || !project ? chatFacts(api, signal, [lead, ...agents], action === "stop") : undefined]);
	const problem = operationBlock(data, action, owner, run) || chat?.block;
	if (problem) return { block: problem };
	const base = finishKey(data, agents);
	// Lifecycle, run and controller generation can change across epochs.
	// Keep the reviewed team, work item and spending limits pinned.
	const binding = JSON.stringify([title(lead), data.budgetKey, lead.queueOwned, lead.branch,
		[lead, ...agents].map(r => [instance(r), r.kind, r.mode, r.harness, r.model, r.taskType, r.workflowRef,
			r.lastUserMessageAt, r.taskAgentLocked, r.taskAgentArchived]).sort(),
		owner && [owner.id, owner.createdAt, owner.revision, owner.outcome]]);
	const start = data.action === "resume" || chat?.stopped;
	if (action === "start" && (!data.action || !start && lead.mode === "chat" && !chat?.usable))
		return { block: "Check the agent and conversation on Desktop." };
	return { base, binding, data, start, agents, owner, key: JSON.stringify([base, binding, chat?.key,
		run && [run.run, run.snapshot, run.revision, run.item, run.hold, run.active, run.blockers, run.outcome]]) };
}
