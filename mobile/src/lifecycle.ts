import type { PairedClient, Session, Workflow, WriteGuard } from "./client";
import { acceptsMessages, canReply, readPage } from "./conversation";
import { instance, valid } from "./discovery";
import { inspectFinish, returning, type Step } from "./finishReview";
import { readLifecycle } from "./taskState";

export interface Receipt {
	action: Step;
	epoch: number;
	revision: number;
	requestId: string;
	fromArchive?: boolean;
	retryOnly?: boolean;
}

// Each call owns exactly one bridge dispatch. A local stale guard can
// repeat its reads, never the preceding restore or reopen.
export async function transition(api: PairedClient, signal: AbortSignal, guard: WriteGuard, dispatched: () => void,
	lead: Session, project: string, attempt: Receipt, binding: string, key?: string) {
	const { action, epoch, revision, requestId } = attempt;
	const fresh = await inspectFinish(api, signal, lead, action, project);
	if (!fresh.data || fresh.binding !== binding || key !== undefined && fresh.key !== key ||
		fresh.data.task.epoch !== epoch || fresh.data.task.revision !== revision)
		return { block: fresh.block || "Task revision, team or limits changed. Reopen More to review the latest state." };
	const sessionId = lead.id;
	if (action === "start") {
		if (!fresh.start) return {};
		const expectedAgentRevision = fresh.data.lead.agentRevision;
		const { body } = await api.write("resumeAgent", { sessionId, expectedOpenRevision: revision,
			...(expectedAgentRevision && { expectedAgentRevision }) }, guard, signal, dispatched);
		if (body.ok !== true || body.sessionId !== sessionId || body.session &&
			(!valid(body.session) || instance(body.session) !== instance(lead) || body.session.projectId !== lead.projectId))
			throw new Error();
		return {};
	}
	if (project && (action === "archive" || action === "stop")) {
		const { body } = action === "archive" ?
			await api.write("archiveCompletedSession", { sessionId, projectId: project }, guard, signal, dispatched) :
			await api.write("killSession", { sessionId }, guard, signal, dispatched);
		if (body.ok !== true || body.sessionId !== sessionId) throw new Error();
		return {};
	}
	const command = action === "complete" ? { command: action, reason: "accepted" } as const :
		{ command: action === "stop" ? "stop_and_archive" : action } as const;
	const { body: { task } } = await api.write("applyTaskCommand", {
		sessionId, ...command, expectedRevision: revision, requestId,
	}, guard, signal, dispatched);
	if (!confirmed(attempt, task, sessionId)) throw new Error();
	return { task };
}

export function confirmed(attempt: Receipt, task: Workflow, sessionId: string) {
	if (task?.taskId !== sessionId || task.operation || !Number.isSafeInteger(task.revision) || !Number.isSafeInteger(task.epoch)) return false;
	// Starting the controller can advance the session and task revisions
	// within the open epoch. Usability is checked separately by readOutcome.
	if (attempt.action === "start")
		return task.lifecycle === "open" && task.epoch === attempt.epoch && task.revision >= attempt.revision;
	if (task.revision <= attempt.revision || task.epoch !== attempt.epoch + (returning(attempt.action) ? 1 : 0)) return false;
	switch (attempt.action) {
		case "restore": return ["completed", "open", "on_hold"].includes(task.lifecycle);
		case "reopen": return task.lifecycle === "open";
		case "complete": return task.lifecycle === "completed" && task.completionReason === "accepted";
		case "archive": case "stop": return task.lifecycle === "archived";
		default: return false;
	}
}

export async function readOutcome(api: PairedClient, signal: AbortSignal, expected: Session, attempt: Receipt) {
	const { lead, task } = await readLifecycle(api, signal, expected);
	let usable = false;
	if (returning(attempt.action) && task.lifecycle === "open" && !task.operation && !lead.taskOperationId) {
		usable = lead.mode === "chat" ? canReply(lead) && acceptsMessages(await readPage(api, lead.id, signal)) :
			lead.mode === "tui" && lead.interactionState === "available" && lead.statusReadiness === "ready" &&
			!lead.needsResume && ["active", "idle"].includes(lead.activity?.state);
	}
	return { lead, task, usable };
}
