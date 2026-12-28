import { control, projectRun, type Run, type Step } from "../../frontend/src/renderer/lib/workflow-run";
import { HostError, type GateInput, type PairedClient, type Session, type Workflow } from "./client";
import { archived, instance } from "./discovery";
import { readRun, workflow } from "./planning";
import { readState, stopped } from "./TaskControls";

export type Inspection = { task: Workflow; run: Run };
const positive = (n: number) => Number.isSafeInteger(n) && n > 0;
const pin = (value?: string) => !!value && /^[a-f0-9]{64}$/.test(value);
export const sameRun = (a: Run, b: Run) => a.run === b.run && a.epoch === b.epoch &&
	a.snapshot === b.snapshot && a.workflowRef === b.workflowRef;

export async function inspect(api: PairedClient, lead: Session, signal: AbortSignal) {
	const task = await workflow(api, lead, signal);
	if (!task.workflowRun) return { task };
	const { body: run } = await api.read("getWorkflowRun", { sessionId: lead.id }, signal);
	if (run.run !== task.workflowRun || !Array.isArray(run.steps) || run.workflowRef !== lead.workflowRef ||
		task.workflowRef !== lead.workflowRef) throw new HostError("getWorkflowRun", 409);
	return { task, run };
}

export function decisionReady(lead: Session) {
	return lead.kind === "worker" && !lead.taskParentId && !archived(lead) && lead.taskLifecycle === "open" &&
		!lead.taskOperationId && !lead.taskAgentStopPending && !lead.taskAgentLocked && !lead.taskCostLimitReached &&
		lead.statusReadiness === "ready";
}

// Inspection only grants a control to a single command. Never infer one
// from a task status, an old page, the choice vocabulary or a path.
export function permitted(lead: Session, task: Workflow, run: Run, step: Step) {
	if (!step.control || control(run, step) !== step.control || !run.steps.includes(step) ||
		!run.currentEpoch || !run.active || run.exit || run.outcome || run.hold || run.lifecycle !== "open" ||
		!run.graphAvailable || !Array.isArray(run.topology?.nodes) || !run.snapshot || run.topology.root !== run.workflowRef || !run.workflowRef ||
		!positive(run.epoch) || !positive(run.revision) || !positive(step.revision) || step.revision > run.revision ||
		!positive(step.attempt) || !step.path || !pin(step.evidence) || !pin(step.key) || step.effectKey !== step.key ||
		!positive(task.revision) || task.epoch !== run.epoch || task.workflowRun !== run.run ||
		task.lifecycle !== "open" || task.operation || task.taskId !== lead.id || lead.workflowRef !== run.workflowRef ||
		task.workflowRef !== run.workflowRef || !decisionReady(lead) || run.taskType !== lead.taskType) return false;
	const node = run.topology.nodes.find(n => n.id === step.location?.node);
	if (!node || step.decision || step.received || step.failed) return false;
	if (step.control === "recheck") return step.status === "inspection";
	const choices = step.choices;
	if (step.kind !== "human" || node.kind !== "human" || !choices?.length ||
		JSON.stringify(node.choices) !== JSON.stringify(choices) || new Set(choices).size !== choices.length ||
		choices.some(c => !c.trim() || c.length > 1024) || step.requireNotes?.some(c => !choices.includes(c))) return false;
	return [step.candidate, step.previous].every(d => !d || !!d.version && typeof d.content === "string" && !!d.content.trim());
}

// Persist identifiers only. The evidence digest binds custom inputs as well as files.
export function gateId(run: Run, step: Step) {
	return JSON.stringify([run.run, run.epoch, run.snapshot, step.key, step.revision, step.path, step.attempt,
		step.control, step.evidence, step.candidate?.version, step.previous?.version, ...(step.target ? [step.target] : [])]);
}

export function reviewId(lead: Session, { task, run }: Inspection, step: Step) {
	return JSON.stringify([lead.projectId, instance(lead), lead.interactionState, task.revision, task.executor,
		run.workflowRef, run.item, run.autoReview, run.autoMerge, gateId(run, step), step.effectKey, step.status, step.plan, step.presented,
		run.topology, step.name, step.location, step.choices, step.requireNotes, step.guidance, step.target, step.subjects, step.candidate,
		step.previous, step.detail, step.inputVersions, step.sourceEvidence, step.request, step.receipt, step.receiptId]);
}

export function validation(step: Step, choice: string, notes: string) {
	if (step.control === "recheck") return;
	if (!step.choices?.includes(choice)) return "Choose an answer.";
	if (step.requireNotes?.includes(choice) && !notes.trim()) return "Add decision notes to continue.";
	if (new TextEncoder().encode(notes).length > 16384) return "Shorten your notes to 16 KiB or less.";
	return undefined;
}

export class DecisionChanged extends Error {}

export async function verify(api: PairedClient, lead: Session, reviewed: string, step: Step,
	choice: string, notes: string, requestId: string, signal: AbortSignal): Promise<GateInput> {
	const state = await readState(api, signal, lead);
	const run = await readRun(api, state.task, signal);
	const fresh = run.steps.find(s => s.effectKey === step.effectKey && s.revision === step.revision);
	if (fresh?.decision) throw new DecisionChanged("Already answered · " + fresh.decision.choice + ". Check Activity.");
	if (fresh && (fresh.evidence !== step.evidence || fresh.candidate?.version !== step.candidate?.version))
		throw new DecisionChanged("The decision evidence changed. Review the current version.");
	if (fresh && fresh.target !== step.target) throw new DecisionChanged("The decision target changed. Review the latest run.");
	if (stopped(state.budget) || !fresh || projectRun(run).partial || !permitted(state.lead, state.task, run, fresh) ||
		reviewId(state.lead, { run, task: state.task }, fresh) !== reviewed || validation(fresh, choice, notes))
		throw new HostError("getWorkflowRun", 409);
	const pins = { run: run.run, revision: fresh.revision, key: fresh.key!, evidence: fresh.evidence!, requestId };
	return fresh.control === "recheck" ? { ...pins, operation: "recheck" } : { ...pins, choice, notes };
}
