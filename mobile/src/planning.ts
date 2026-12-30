import type { components } from "../../frontend/src/api/schema";
import { isHtmlArtifact } from "../../packages/shared/artifacts/deliverables";
import { HostError, type PairedClient, type Session, type Workflow } from "./client";
import { responseSource, validBodyRef, type ResponsePin } from "./ReplyReader";
import { fileSource, type TextSource } from "./textWindows";
import { canQuote, readPage } from "./conversation";
import { archived, instance, valid } from "./discovery";
import { versions, type Artifact } from "./Evidence";
import { commandOrder, type Step } from "../../frontend/src/renderer/lib/workflow-run";
import { confirmed } from "../../frontend/src/renderer/lib/workflow-activity";
import { attention, itemTitle, type Queue } from "./queue";

export type Delivery = components["schemas"]["DomainPlanningResult"];
export type Reference = components["schemas"]["DomainPlanningReference"];
export const references = (result: Delivery) => result.references.flatMap(r => [r, ...r.supporting ?? []]);

// The daemon completes a revision of the whole task. Several declarations
// can share its current delivery boundary. Presentations never count.
export const current = (task: Workflow) => task.planningResults?.filter(r => r.current === true && !r.presentationOnly && r.epoch === task.epoch) ?? [];
export function ready(task: Workflow) {
	const results = current(task);
	return task.lifecycle === "open" && !task.operation && task.outputReady === true &&
		Number.isSafeInteger(task.revision) && task.revision > 0 && Number.isSafeInteger(task.epoch) && task.epoch > 0 &&
		!task.planningResults?.some(r => r.current && !r.presentationOnly && r.epoch !== task.epoch) &&
		results.length > 0 && results.every(r => r.taskId === task.taskId && r.epoch === task.epoch && r.id &&
			r.summary?.trim() && r.references?.length);
}

export async function workflow(api: PairedClient, lead: Session, signal: AbortSignal) {
	const { body: { task } } = await api.read("getTaskWorkflow", { sessionId: lead.id }, signal);
	return checkedWorkflow(task, lead.id);
}

export function checkedWorkflow(task: Workflow, sessionId: string) {
	if (task?.taskId !== sessionId || task.planningResults && (!Array.isArray(task.planningResults) ||
		task.planningResults.some(r => !r || r.taskId !== sessionId || !r.id || typeof r.summary !== "string" ||
			!Array.isArray(r.references) || r.references.some(ref => !ref || ref.supporting && !Array.isArray(ref.supporting)))))
		throw new HostError("getTaskWorkflow", 409);
	return task;
}

export async function readRun(api: PairedClient, task: Workflow, signal: AbortSignal) {
	const { body } = await api.read("getWorkflowRun", { sessionId: task.taskId }, signal);
	if (body.run !== task.workflowRun || body.epoch !== task.epoch || !Array.isArray(body.steps))
		throw new HostError("getWorkflowRun", 409);
	return body;
}

// A refused delivery can be settled without being superseded. Only its
// replacement on the same execution path can satisfy that submission.
export function currentAgents(steps: Step[]) {
	const latest = new Map<string, Step>();
	for (const step of steps) {
		if (step.kind !== "agent" || step.superseded || !step.path) continue;
		const previous = latest.get(step.path);
		if (!previous || commandOrder(step, previous) > 0) latest.set(step.path, step);
	}
	return steps.filter(s => s.kind === "agent" && !s.superseded && (!s.path || latest.get(s.path) === s));
}

export function runBlocked(run?: components["schemas"]["WorkflowInspection"]) {
	return !run?.currentEpoch || !!run.exit || !!run.hold || !!run.blockers?.length ||
		run.steps.some(s => !s.superseded && (s.control || s.status === "gate" || s.status === "missing evidence")) ||
		currentAgents(run.steps).some(s => !confirmed(s));
}

export function acceptanceBlock(lead: Session, task: Workflow, queue?: Queue) {
	if (!ready(task)) return "No eligible delivery for this task revision.";
	if (lead.taskType !== "planning" || lead.taskParentId || task.taskId !== lead.id || lead.kind !== "worker" ||
		lead.taskLifecycle !== "open" || archived(lead) || lead.taskAgentLocked || lead.taskOperationId ||
		lead.taskAgentStopPending || lead.taskCostLimitReached || lead.statusReadiness !== "ready" ||
		lead.interactionState !== "available") return "Check the task state and any holds in Details.";
	if (lead.queueOwned && !queue?.items.some(i => i.leadSessionId === lead.id))
		return "Queue origin unavailable. Check the item on Desktop.";
	const item = queue?.items.find(i => i.leadSessionId === lead.id);
	if (item && (item.cancelRequested || item.state === "in_progress" &&
		(!queue?.queue.running || item.phase === "paused" || item.phase === "stopping")))
		return "Queue work is stopped or cancelling. Check Queue.";
	return undefined;
}

// Capture only the facts presented to the reviewer. A lane can also have
// eligible neighbours without an explicit dependency on this task.
export function impact(task: Workflow, queue?: Queue) {
	const item = queue?.items.find(i => i.leadSessionId === task.taskId && i.state === "in_progress");
	if (!queue || !item) return;
	const lane = queue.lanes.find(l => l.id === item.laneId);
	const waiting = queue.items.filter(i => i.state === "pending" && !i.draft &&
		(i.laneId === item.laneId || i.dependencies?.some(d => d.id === item.id)));
	return { id: item.id, createdAt: item.createdAt, title: itemTitle(item), revision: item.revision,
		laneId: item.laneId, laneCreated: lane?.createdAt, concurrency: lane?.maxConcurrency, lane: lane?.name, paused: lane?.paused,
		partial: queue.hasMore, waiting: waiting.map(i => {
			const target = queue.lanes.find(l => l.id === i.laneId);
			const outstanding = i.dependencies?.some(d => d.id !== item.id && (d.state !== "completed" || d.outcome !== "completed"));
			const reason = attention(i) ? "Needs attention" : !target ? "Lane unavailable" : target.paused ? "Lane paused" :
				outstanding ? "Other prerequisites remain" : undefined;
			return { id: i.id, createdAt: i.createdAt, title: itemTitle(i), revision: i.revision, lane: target?.name, reason,
				laneId: i.laneId, laneCreated: target?.createdAt, concurrency: target?.maxConcurrency, position: i.position };
		}) };
}

export interface EvidenceCheck {
	error?: string;
	file?: Artifact & { version: number; fingerprint: string; size: number };
	owner?: Session;
	response?: string;
	proposal?: ReturnType<typeof proposalFacts>;
	responseRevision?: number;
	sections?: ResponsePin;
}

export function fileTarget(ref: Reference, handle: string): Artifact | undefined {
	if (ref.kind !== "artifact" || !ref.sessionId || !ref.artifactId || !Number.isSafeInteger(ref.version) ||
		!ref.version || ref.version < 1 || !ref.fingerprint?.match(/^[0-9a-f]{64}$/)) return;
	return { handle, pinned: true, sessionId: ref.sessionId, project: ref.projectId ?? "", artifactId: ref.artifactId,
		path: ref.reference, version: ref.version, fingerprint: ref.fingerprint };
}

function belongs(owner: Session, lead: Session) {
	return valid(owner) && (owner.projectId ?? "") === (lead.projectId ?? "") &&
		(owner.id === lead.id ? instance(owner) === instance(lead) : owner.taskParentId === lead.id);
}

export function linkedProposal(ref: Reference, queue?: Queue) {
	return queue?.items.find(item => item.id === ref.reference && item.raisedByAgent?.sessionId === ref.sessionId);
}

export function proposalFacts(ref: Reference, queue?: Queue) {
	const item = linkedProposal(ref, queue);
	if (!item) return;
	const { id, createdAt, revision, state, draft } = item;
	return { id, createdAt, revision, state, title: itemTitle(item), draft };
}

export function teamKey(lead: Session, agents: Session[]) {
	if (!Array.isArray(agents) || agents.some(a => !valid(a) || a.taskParentId !== lead.id || a.projectId !== lead.projectId ||
		a.taskAgentLocked || a.taskAgentStopPending)) return;
	return JSON.stringify(agents.map(a => [instance(a), !!a.taskAgentArchived]).sort());
}

async function inspect(api: PairedClient, lead: Session, ref: Reference, queue: Queue | undefined,
	signal: AbortSignal): Promise<EvidenceCheck> {
	const sessionId = ref.sessionId;
	if (!sessionId || !ref.reference || (ref.projectId ?? "") !== (lead.projectId ?? ""))
		return { error: "Missing or mismatched source." };
	if (ref.kind === "proposal") {
		const proposal = proposalFacts(ref, queue);
		return proposal ? { proposal } :
			{ error: "Proposal unavailable in this queue snapshot." };
	}
	if (ref.kind === "artifact") {
		const target = fileTarget(ref, api.scope.handle);
		if (!target) return { error: "No saved version pinned. Ask for a versioned delivery or review on Desktop." };
		const history = await versions(api, target, signal);
		const version = history.versions.find(v => v.version === ref.version && v.fileFingerprint === ref.fingerprint);
		if (!version || !belongs(history.session, lead) || history.html && !history.registered) return { error: "Original file or saved version unavailable." };
		const error = !history.html && version.size > 50 * 1048576 ? "File too large. Review on Desktop." : undefined;
		if (error && !history.registered) return { error };
		return { file: { ...target, html: history.html, instance: history.owner, path: history.path, version: version.version,
			fingerprint: version.fileFingerprint, size: version.size }, owner: history.session, error };
	}
	if (ref.kind === "response" && ref.turnId && ref.conversationId) {
		const { body: { session } } = await api.read("getSession", { sessionId }, signal);
		if (session?.id !== sessionId || !belongs(session, lead)) return { error: "Response owner unavailable." };
		let before: number | undefined;
		for (let i = 0; i < 9; i++) {
			const page = await readPage(api, sessionId, signal, before);
			if (page.conversationId !== ref.conversationId) break;
			const reply = page.messages.find(m => m.id === ref.reference && m.turnId === ref.turnId);
			if (reply && canQuote(reply, page.turns.find(t => t.id === ref.turnId))) {
				if (reply.bodyRef) {
					const { bodyRef, sequence } = reply;
					const facts = { owner: session, responseRevision: reply.revision };
					if (!validBodyRef(bodyRef) || bodyRef.format !== "markdown" || !Number.isSafeInteger(sequence) || sequence < 1 ||
						typeof bodyRef.partial !== "boolean" || typeof bodyRef.truncated !== "boolean")
						return { ...facts, error: "Response evidence is incomplete. Refresh or check the original on Desktop." };
					const sections = { handle: api.scope.handle, owner: sessionId, sequence, ref: bodyRef };
					return { ...facts, sections, error: bodyRef.truncated ? "The host truncated this response. Request the missing evidence." :
						bodyRef.partial ? "The host received only partial evidence. Request a complete response." : undefined };
				}
				if (reply.text.trim()) return { owner: session, response: reply.text, responseRevision: reply.revision };
			}
			if (!page.hasMoreBefore) break;
			before = page.oldestSequence;
		}
		return { error: "Returned response unavailable in recent history. Review on Desktop." };
	}
	return { error: "Unsupported evidence. Review on Desktop." };
}

function evidenceError(error: unknown) {
	if (error instanceof HostError && error.failure === "FILE_STORAGE") return "Free space on this device and retry verification.";
	return error instanceof HostError && error.unsupported ? "Evidence unsupported. Update the host or review on Desktop." :
		"Original evidence unavailable. Refresh or review on Desktop.";
}

// Verification never depends on a visible excerpt or a previous reader.
// Each frame validates its pin, exact byte count and forward progress.
async function verifyText(source: TextSource, signal: AbortSignal) {
	let offset = source.first?.next ?? 0;
	let nonblank = !!source.first?.text.trim();
	while (offset < source.size) {
		signal.throwIfAborted();
		const frame = await source.read(offset, signal);
		offset = frame.next;
		nonblank ||= !!frame.text.trim();
	}
	signal.throwIfAborted();
	return nonblank;
}

// Version metadata can outlive the archived bytes. Kotlin checks length
// and SHA-256. Keep these slow reads outside the final live state check.
export async function verifyFiles(api: PairedClient, checks: EvidenceCheck[], signal: AbortSignal) {
	for (const { file, owner, sections, error } of checks) {
		if (error) return error;
		if (sections) {
			try {
				if (owner?.id !== sections.owner || sections.ref.partial !== false || sections.ref.truncated !== false ||
					!await verifyText(responseSource(api, sections), signal)) return "Incomplete response evidence.";
			} catch (error) {
				signal.throwIfAborted();
				return evidenceError(error);
			}
		}
		if (!file) continue;
		signal.throwIfAborted();
		if (file.handle !== api.scope.handle) return "Reconnect to the original host to verify this file.";
		const { sessionId, path, version, fingerprint, size } = file;
		try {
			if (file.html || isHtmlArtifact(file)) {
				if (!file.artifactId || !owner || instance(owner) !== file.instance)
					return "Original report unavailable.";
				const { body } = await api.read("openHtmlArtifact", { sessionId, projectId: file.project, createdAt: owner.createdAt,
					artifactId: file.artifactId, path, version, fingerprint, size, light: false, saved: true, verifyOnly: true }, signal);
				if (!("verified" in body && body.verified)) return "Report verification failed.";
				continue;
			}
			if (size > 50 * 1048576) return "File too large. Review on Desktop.";
			// Verification has no reader to own a delivered archive or raster.
			// Release each preview before checking the next file or returning.
			const preview = new AbortController();
			signal.addEventListener("abort", () => preview.abort(), { signal: preview.signal });
			try {
				const { body } = await api.read("previewVersion", { sessionId, path, page: 1, version, fingerprint, size }, preview.signal);
				signal.throwIfAborted();
				if (body.kind === "text") {
					if (body.size === undefined) return "Only partial evidence is available. Reopen the saved version.";
					await verifyText(fileSource(api, body, size), preview.signal);
				} else if (!["pdf", "image"].includes(body.kind))
					return "Only partial evidence is available. Review on Desktop.";
			} finally {
				preview.abort();
			}
		} catch (error) {
			signal.throwIfAborted();
			return evidenceError(error);
		}
	}
	return undefined;
}

export async function inspectResults(api: PairedClient, lead: Session, results: Delivery[], queue: Queue | undefined,
	signal: AbortSignal) {
	const checks: EvidenceCheck[] = [];
	for (const ref of results.flatMap(references)) {
		signal.throwIfAborted();
		try {
			checks.push(await inspect(api, lead, ref, queue, signal));
		} catch (error) {
			signal.throwIfAborted();
			checks.push({ error: evidenceError(error) });
		}
	}
	return checks;
}

export function reviewKey(lead: Session, task: Workflow, queue: Queue | undefined, checks: EvidenceCheck[]) {
	return JSON.stringify([lead.projectId, instance(lead), !!lead.queueOwned, task.executor, task.revision, task.epoch, task.workflowRun, current(task),
		impact(task, queue), checks.map(c => [c.error, c.file, c.owner && instance(c.owner), c.response, c.sections, c.responseRevision, c.proposal])]);
}
