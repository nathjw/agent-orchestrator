import { HostError, type Budget, type PairedClient, type Session, type Workflow } from "./client";
import { restriction } from "./conversation";
import { archived, instance, valid } from "./discovery";

async function groupCosts(api: PairedClient, projectId: string, signal: AbortSignal) {
	const [costs, groups] = await Promise.all([api.read("listTaskGroupCosts", { projectId }, signal),
		api.read("listTaskGroups", { projectId }, signal)]);
	if (costs.body.projectId !== projectId || !Array.isArray(costs.body.groups)) throw new HostError("listTaskGroupCosts");
	return costs.body.groups.map(value => ({ value, name: groups.body.groups.find(g =>
		g.projectId === projectId && g.id === value.groupId)?.name ?? value.groupId }));
}

interface State { lead: Session; task: Workflow; budget: Budget }
export async function readBudget(api: PairedClient, signal: AbortSignal, sessionId: string) {
	const { body } = await api.read("getTaskCostLimit", { sessionId }, signal);
	// The Android bridge omits null map entries when re-encoding a response.
	const maxCostUsd = body.maxCostUsd ?? null;
	if (body.taskId !== sessionId || !Number.isSafeInteger(body.revision) || body.revision < 0 ||
		maxCostUsd !== null && (!Number.isSafeInteger(maxCostUsd) || maxCostUsd < 0) ||
		typeof body.reached !== "boolean" || typeof body.stopPending !== "boolean")
		throw new HostError("getTaskCostLimit", 409);
	return { ...body, maxCostUsd };
}

export function limits(lead: Session, budget: Budget) {
	return [lead.taskGroupId, lead.taskGroupRevision, budget.maxCostUsd, budget.revision, !!stopped(budget)];
}

export async function readLifecycle(api: PairedClient, signal: AbortSignal, expected: Session) {
	const args = { sessionId: expected.id };
	const [session, workflow] = await Promise.all([api.read("getSession", args, signal),
		api.read("getTaskWorkflow", args, signal)]);
	const lead = session.body.session, task = workflow.body.task;
	if (!valid(lead) || instance(lead) !== instance(expected) || lead.projectId !== expected.projectId || lead.taskParentId || lead.kind !== expected.kind ||
		task.taskId !== lead.id || lead.taskLifecycle !== task.lifecycle ||
		!Number.isSafeInteger(task.revision) || task.revision < 1 || !Number.isSafeInteger(task.epoch) || task.epoch < 1)
		throw new HostError("getTaskWorkflow", 409);
	return { lead, task };
}

export async function readState(api: PairedClient, signal: AbortSignal, expected: Session): Promise<State> {
	const [state, budget] = await Promise.all([readLifecycle(api, signal, expected), readBudget(api, signal, expected.id)]);
	return { ...state, budget };
}

export function stopped(b: Budget) {
	return b.stopPending || b.reached || b.groupReached || b.groupResumeRequired;
}
export function available({ lead, task, budget }: State): "hold" | "release_hold" | "resume" | undefined {
	if (lead.kind !== "worker" || lead.taskParentId || lead.taskLifecycle !== task.lifecycle || archived(lead) || task.operation || lead.taskOperationId || stopped(budget) ||
		lead.taskCostLimitReached || lead.statusReadiness !== "ready" || lead.taskAgentStopPending || lead.taskAgentLocked) return;
	if (task.lifecycle === "on_hold" && lead.interactionState === "blocked") return "release_hold";
	if (task.lifecycle !== "open" || restriction(lead)) return;
	if (lead.needsResume || lead.activity?.state === "exited" || lead.status === "exited")
		return "resume";
	return "hold";
}

export async function readControls(api: PairedClient, signal: AbortSignal, expected: Session) {
	const state = await readState(api, signal, expected);
	const { lead, task, budget } = state;
	const group = lead.taskGroupId && lead.projectId ?
		(await groupCosts(api, lead.projectId, signal)).find(g => g.value.groupId === lead.taskGroupId) : undefined;
	if (lead.taskGroupId && !group) throw new HostError("listTaskGroupCosts", 409);
	const cost = group?.value;
	const budgetKey = JSON.stringify([limits(lead, budget), cost?.revision, cost?.maxCostUsd, cost?.pendingStops, !!cost?.reached, !!cost?.resumeRequired]);
	const action = cost?.reached || cost?.resumeRequired || cost?.pendingStops ? undefined : available(state);
	const key = JSON.stringify([instance(lead), task.lifecycle, task.epoch, task.revision, task.executor, task.workflowRun, lead.interactionState,
		action === "resume" && [lead.harness, lead.model, lead.mode, lead.branch, lead.terminalGeneration, lead.agentRevision],
		lead.queueOwned, lead.taskType, action, budgetKey]);
	return { ...state, group, action, key, budgetKey };
}
