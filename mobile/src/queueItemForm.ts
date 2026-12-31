import { effectiveWorkflow } from "../../packages/product-ui/src/workflow-default";
import { HostError, StaleWrite, type PairedClient, type WriteGuard, type QueueBody } from "./client";
import { local, validateSelection, type Address } from "./files";
import { eligibility, laneState, readItem, readQueue, type Item, type Queue } from "./queue";
import { itemContent, sameItem, sameRequest } from "./queueActions";
import { checkedPolicies, checkOffers, policyIssue, reviewerName, type ReviewerSource } from "./queuePolicy";
import { panelReviewer } from "./reviewerSettings";
import { reviewLaunch, type LaunchReview } from "./taskLaunch";
import { initialSettings, known, selectedWorkflow, supported, type Brief, type FieldIssue, type WorkOptions, type WorkSettings } from "./workSettings";

type Settings = Item["settings"];
export interface QueueForm {
	laneId: string;
	category: NonNullable<Item["category"]>;
	dependencyIds: string[];
	parallelisable: boolean;
	settings: Settings;
	group: string;
	budget: string;
	draft: boolean;
	copy?: boolean;
	// Editor-only provenance. A mode can confer different access after a switch.
	leadPolicyFor?: string;
	reviewerSources?: ReviewerSource[];
}

const settingsKeys = new Set<keyof Settings>(["lead", "mode", "taskType", "workflowRef", "taskAgents", "maxCostUsd",
	"autoReview", "autoMerge", "reviewer", "additionalReviewers", "requestedOutput", "useMemories",
	"workflowSnapshot", "workflowPublisher", "workflowPanelKey"]);

export function formFor(view: Queue, lane: string, item?: Item): QueueForm | undefined {
	const source = item ? item.settings : view.defaults;
	if (!source || Object.keys(source).some(k => !settingsKeys.has(k as keyof Settings)) ||
		source.mode !== "chat" || !supported(source.taskType ?? "implementation") || source.review ||
		!known(source.lead?.agent ?? "") || !source.lead.agentConfig || !source.reviewer ||
		source.taskAgents != null && !Array.isArray(source.taskAgents) ||
		source.additionalReviewers != null && !Array.isArray(source.additionalReviewers) ||
		item?.category && !["feature", "bug", "chore", "other"].includes(item.category) ||
		typeof source.autoReview !== "boolean" || !("taskAgents" in source)) return;
	// The daemon derives the graph and binds a new panel on every edit.
	// Never put prior publisher consent in the encrypted workspace.
	const { workflowPublisher, workflowPanelKey, workflowSnapshot, ...settings } = source;
	return {
		laneId: item?.laneId ?? (lane || view.lanes[0]?.id || ""), category: item?.category ?? "other",
		parallelisable: !!item?.parallelisable, group: item?.taskGroupId ?? "", draft: !item || !!item.draft,
		dependencyIds: item?.dependencyIds ?? item?.dependencies?.map(d => d.id) ?? [],
		settings: { ...settings, taskAgents: settings.taskAgents ?? [] }, budget: String(settings.maxCostUsd ?? ""),
	};
}

export function workFields(form: QueueForm): WorkSettings {
	const { settings: q, budget, group } = form;
	const config = q.lead.agentConfig;
	const worker = q.lead.agent ?? "";
	return { ...initialSettings, taskType: supported(q.taskType) ? q.taskType : "implementation",
		worker: known(worker) ? worker : "",
		model: config?.model ?? "", effort: config?.effort ?? "", workflowRef: q.workflowRef ?? "",
		output: q.requestedOutput ?? "", budget, group };
}

// A harness switch invalidates model choices, but keeps the role’s policy.
export function rolePreferences(config: Settings["lead"]["agentConfig"]) {
	if (!config) return;
	const { model, effort, mode, ...preferences } = config;
	return preferences;
}

export function updateFields(form: QueueForm, next: WorkSettings): QueueForm {
	const q = form.settings;
	const previous = workFields(form);
	let lead = q.lead;
	if (previous.worker !== next.worker)
		lead = { agent: next.worker, agentConfig: rolePreferences(q.lead.agentConfig) };
	else if (previous.model !== next.model || previous.effort !== next.effort)
		lead = { ...q.lead, agentConfig: { ...q.lead.agentConfig, model: next.model || undefined, effort: next.effort || undefined } };
	const leadPolicyFor = previous.worker !== next.worker && q.lead.agentConfig?.permissions !== undefined ?
		form.leadPolicyFor ?? previous.worker : form.leadPolicyFor;
	return { ...form, leadPolicyFor, group: next.group, budget: next.budget, settings: {
		...q, lead, taskType: next.taskType, workflowRef: next.workflowRef || undefined,
		requestedOutput: next.output || undefined, maxCostUsd: next.budget ? Number(next.budget) : undefined,
		...(next.taskType === "planning" && { autoReview: false, autoMerge: false }),
	} };
}

// Walk the reverse edges once for all choices, including across lanes.
export function cycleTargets(view: Queue, self?: string) {
	const blocked = new Set<string>();
	if (!self) return blocked;
	const reverse = new Map<string, string[]>();
	for (const item of view.items) {
		for (const d of item.dependencies ?? []) {
			if (!reverse.has(d.id)) reverse.set(d.id, []);
			reverse.get(d.id)!.push(item.id);
		}
	}
	blocked.add(self);
	for (const id of blocked) for (const next of reverse.get(id) ?? []) blocked.add(next);
	return blocked;
}

export function dependencyLabel(view: Queue, id: string, item?: Item) {
	const row = view.items.find(i => i.id === id) ?? item?.dependencies?.find(i => i.id === id);
	const lane = view.lanes.find(l => l.id === row?.laneId);
	return row ? [row.title || id, lane?.name ?? "History", row.draft ? "Draft" : row.outcome ?? row.state.replace("_", " ")].join(" · ") :
		id + (view.hasMore ? " · Outside loaded queue" : " · Missing");
}

export function reviewerSources(form: QueueForm): ReviewerSource[] {
	const { reviewer, additionalReviewers } = form.settings;
	return form.reviewerSources ?? [reviewer, ...additionalReviewers ?? []].map((r, original) => ({
		original, policyFor: r.agentConfig?.permissions ? r.harness : undefined,
	}));
}

// Validate and submit the same roles. Keep native policies and their original
// harnesses in the editor in case the user switches back before saving.
function forSubmission(form: QueueForm, options: WorkOptions): QueueForm {
	const q = form.settings;
	if (!q.autoReview || !selectedWorkflow(workFields(form), options)?.reviewPanel) return form;
	return { ...form, reviewerSources: undefined, settings: {
		...q, reviewer: panelReviewer(q.reviewer), additionalReviewers: q.additionalReviewers?.map(panelReviewer),
	} };
}

export function approvalIssue(form: QueueForm, options: WorkOptions): FieldIssue | undefined {
	return checkApprovals(forSubmission(form, options), options);
}

function checkApprovals(form: QueueForm, options: WorkOptions): FieldIssue | undefined {
	const q = form.settings;
	if (form.leadPolicyFor !== undefined && form.leadPolicyFor !== (q.lead.agent || options.defaults.worker))
		return { section: "Agent", field: "Lead approval policy", message: "Choose the lead approval policy again for this agent." };
	const index = [q.reviewer, ...q.additionalReviewers ?? []].findIndex((r, i) => {
		const source = form.reviewerSources?.[i]?.policyFor;
		return source && source !== r.harness && r.harness !== "claude-code";
	});
	if (index >= 0) return { section: "Reviewers", field: reviewerName(index) + " approval policy",
		message: reviewerName(index) + " · Choose the approval policy again for this agent." };
	return policyIssue(q, options.defaults.config.permissions);
}

export function queueFieldIssue(form: QueueForm, view: Queue, item?: Item): FieldIssue | undefined {
	if (!view.lanes.some(l => l.id === form.laneId)) return { section: "Lane", field: "Lane", message: "Choose an available lane." };
	const blocked = cycleTargets(view, item?.id);
	const ids = form.dependencyIds;
	if (ids.length > 1000 || new Set(ids).size !== ids.length) return { section: "Prerequisites", message: "Choose up to 1,000 distinct prerequisites." };
	if (ids.some(id => blocked.has(id))) return { section: "Prerequisites", message: "This would create a dependency cycle. Remove the linked item." };
	if (!view.hasMore && ids.some(id => !view.items.some(i => i.id === id))) return { section: "Prerequisites", message: "Remove missing prerequisites before saving." };
	if (form.settings.autoReview && !form.settings.reviewer.harness) return { section: "Reviewers", field: "Primary reviewer", message: "Choose a primary reviewer." };
	const invalid = form.settings.additionalReviewers?.findIndex(row => !known(row.harness)) ?? -1;
	if (invalid >= 0)
		return { section: "Reviewers", field: "Supporting reviewer " + (invalid + 1), message: "Choose a supporting reviewer or remove the empty slot." };
	return undefined;
}

export function consequence(view: Queue, form: Pick<QueueForm, "laneId" | "dependencyIds" | "parallelisable">, item?: Item, review = false) {
	const lane = view.lanes.find(l => l.id === form.laneId);
	const waiting = form.dependencyIds.filter(id => {
		const row = view.items.find(i => i.id === id) ?? item?.dependencies?.find(i => i.id === id);
		return row?.outcome !== "completed";
	});
	const active = lane && laneState(view, lane).active;
	const reasons = [
		!view.queue.running && "queue stopped", lane?.paused && "lane paused",
		lane && active && active.length >= lane.maxConcurrency && "lane full",
		active && !form.parallelisable && active.some(i => !i.parallelisable) && "serial work active",
		review && view.queue.error,
		waiting.length && (review ? "unfinished prerequisites" : waiting.map(id => dependencyLabel(view, id, item)).join(", ")),
	].filter(Boolean);
	if (reasons.length) return "Pending work will wait · " + reasons.join(" · ");
	return review ? "Can start as soon as it’s eligible" : "Pending work may start immediately.";
}

export function bodyFor(form: QueueForm, brief: Brief, options: WorkOptions, item?: Item): QueueBody {
	const { laneId, category, parallelisable, draft, dependencyIds } = form;
	const submitted = forSubmission(form, options);
	if (checkApprovals(submitted, options)) throw new Error("POLICY");
	const settings = structuredClone(submitted.settings);
	const selected = options.groups.find(g => g.id === form.group);
	const group = selected ? { id: selected.id, revision: selected.revision } : { id: "", revision: 0 };
	if (form.group && !selected) throw new HostError("listTaskGroups", 409);
	const config = settings.lead.agentConfig ?? {};
	const defaults = options.defaults;
	if (settings.lead.agent && settings.lead.agent !== defaults.worker) throw new HostError("getTaskLaunch", 409);
	const model = config.model || defaults.config.model || options.models.find(m => m.isDefault)?.id;
	settings.lead = { ...settings.lead, agent: settings.lead.agent || defaults.worker, agentConfig: {
		...config, model: config.mode ? config.model : model, permissions: config.permissions === undefined ? defaults.config.permissions : config.permissions,
	} };
	if (!settings.lead.agentConfig?.model && !config.mode) throw new Error("CONFIG");
	if (!checkedPolicies(settings)) throw new Error("POLICY");
	return { laneId, category, parallelisable, draft, dependencyIds, settings, title: brief.title.trim(), prompt: brief.prompt,
		taskGroup: form.group === (item?.taskGroupId ?? "") ? undefined : group };
}

export interface QueueReview extends LaunchReview {
	body: QueueBody;
	brief: Brief;
	lane: string;
	dependencies: string[];
	prerequisites: string[];
	source?: Pick<Item, "id" | "revision" | "draft" | "raisedByAgent" | "error">;
	inheritedPolicy: boolean;
	effect: string;
}

class ItemChanged extends HostError {
	constructor(readonly detail: string) { super("getWorkQueueItem", 409); }
}

export function checkReviewedItem(view: Queue, item: Item, current: Item | null, brief: Brief) {
	if (!current) throw new ItemChanged("This item was deleted on the host.");
	if (!item.createdAt || current.createdAt !== item.createdAt) throw new ItemChanged("The host replaced this item.");
	if (current.state === "in_progress") throw new ItemChanged("This work has already started.");
	if (current.state === "completed") throw new ItemChanged("This work has finished.");
	if (item.draft && !current.draft) throw new ItemChanged("This item is already pending.");
	const row = view.items.find(row => row.id === item.id);
	if (!eligibility(current).editable || !sameRequest(item, current) ||
		(row ? !sameItem(current, row) : !view.hasMore) ||
		brief.files.some(f => !local(f) && !current.attachments?.some(a => a.path === f.path && a.bytes === f.bytes)))
		throw new ItemChanged("The brief or its links changed. Check the host copy before saving.");
}

// Draft launch checks omit executable consent, but the saved payload
// still includes the active panel key. Bind rechecks to that same key.
function panelKey({ preview }: LaunchReview) {
	return preview?.panel?.active ? preview.panel.key : undefined;
}

export function reviewDifference(previous: QueueReview, next: QueueReview) {
	if (previous.lane !== next.lane || previous.effect !== next.effect) return "The lane or start conditions changed.";
	if (JSON.stringify(previous.dependencies) !== JSON.stringify(next.dependencies)) return "The prerequisites changed.";
	if (panelKey(previous) !== panelKey(next)) return "The workflow review panel changed.";
	if (previous.preview?.readerKey !== next.preview?.readerKey) return "Workflow readers changed.";
	if (previous.preview?.workflowPublisher?.login !== next.preview?.workflowPublisher?.login) return "The workflow publisher changed.";
	return "Work settings or links changed.";
}

// Also used for reviewing a new pending intent or a promotion. Only callers
// holding a current, explicit confirmation may request an executable payload.
export async function reviewQueue(api: PairedClient, address: Address, form: QueueForm, brief: Brief,
	options: WorkOptions, signal: AbortSignal, item?: Item, displayed?: Queue): Promise<QueueReview> {
	const { project } = address.scope;
	const body = bodyFor(form, brief, options, item);
	const inheritedPolicy = form.settings.lead.agentConfig?.permissions === undefined;
	const [view, current, review, unavailable] = await Promise.all([
		readQueue(api, project, signal),
		item && readItem(api, project, item.id, signal),
		reviewLaunch(api, address, brief, signal, { ...body, inheritedPolicy }),
		checkOffers(api, body.settings, signal, item?.settings ?? displayed?.defaults, body.draft, form.reviewerSources),
	]);
	if (item) checkReviewedItem(view, item, current ?? null, brief);
	const group = review.options.groups.find(g => g.id === form.group);
	if (group && group.revision !== options.groups.find(g => g.id === form.group)?.revision)
		throw new HostError("listTaskGroups", 409);
	// Save draft has no second confirmation. Compare the selected lane
	// and links with the editor the user actually submitted.
	if (form.draft && displayed) {
		const selection = (queue: Queue) => JSON.stringify([queue.lanes.find(l => l.id === form.laneId),
			form.dependencyIds.map(id => {
				const row = queue.items.find(i => i.id === id);
				return [row?.createdAt, row?.revision, dependencyLabel(queue, id, item)];
			})]);
		if (selection(displayed) !== selection(view)) throw new ItemChanged("The lane or prerequisites changed. Check the draft before saving.");
	}
	const invalid = queueFieldIssue(form, view, current ?? undefined) ?? unavailable;
	if (invalid) {
		review.issues.push(invalid.message);
		review.fieldIssue ??= invalid;
	}
	const lane = view.lanes.find(l => l.id === form.laneId);
	const prerequisites = form.dependencyIds.map(id => dependencyLabel(view, id, current ?? undefined));
	const dependencies = form.dependencyIds.map((id, index) => {
		const revision = view.items.find(row => row.id === id)?.revision;
		return prerequisites[index] + " · " + id + (revision ? " · Revision " + revision : "");
	});
	const effect = consequence(view, form, current ?? undefined, true);
	// An executable edit can clear an admission error. Keep the old diagnostic
	// bound to this review without predicting that it will still block the edit.
	const source = current && [current.createdAt, current.revision, itemContent(current), current.dependencies, current.dependents, current.error];
	const links = form.dependencyIds.map(id => view.items.find(row => row.id === id)?.createdAt);
	const identity = JSON.stringify([review.identity, body, panelKey(review), source, group?.revision, lane, dependencies, links, effect, !!review.groupCost?.pendingStops]);
	return { ...review, body, brief, identity, dependencies, prerequisites, lane: lane?.name ?? "", effect,
		inheritedPolicy, source: current ?? undefined };
}

export function reviewedBody(review: QueueReview, consent: string) {
	const { body, issues, preview, identity } = review;
	const workflowRef = effectiveWorkflow(body.settings) || undefined;
	const executableWorkflow = !body.draft && !!workflowRef;
	if (issues.length || !identity || executableWorkflow && !preview?.readerKey ||
		!body.draft && preview?.panel?.active && consent !== identity)
		throw new HostError("previewWorkflow", 409);
	return { ...body, ...(executableWorkflow && { workflowReaderKey: preview?.readerKey }),
		settings: { ...body.settings, workflowRef, ...(preview?.panel?.active && {
			workflowPanelKey: panelKey(review), workflowPublisher: body.draft ? undefined : preview.workflowPublisher,
		}) } };
}

interface QueueSubmission {
	review: QueueReview;
	confirmedIdentity?: string;
	consent: string;
	item?: Item;
	requestId?: string;
	dispatched?: () => void;
}

export async function writeQueueItem(api: PairedClient, address: Address, submission: QueueSubmission,
	guard: WriteGuard, signal: AbortSignal) {
	const { scope } = address;
	const { review, item, requestId, consent, confirmedIdentity, dispatched } = submission;
	const { files } = review.brief;
	const stale = new HostError("editWorkQueueItem", 409);
	if (!review.body.draft && confirmedIdentity !== review.identity) throw stale;
	const body = reviewedBody(review, consent);
	if (scope.kind !== "queue" || api.scope.handle !== address.handle || (item ?
		scope.owner !== item.id || scope.instance !== JSON.stringify([item.id, item.createdAt]) ||
		String(item.revision) !== scope.version || item.projectId !== scope.project || !eligibility(item).editable ||
		body.draft && !item.draft : !requestId || files.some(f => !local(f)) || !body.draft && scope.owner !== scope.project)) throw stale;
	await validateSelection(address, files);
	const upload = { scope, ids: files.filter(local).map(f => f.id),
		retained: files.flatMap(f => local(f) ? [] : [{ path: f.path, bytes: f.bytes }]) };
	const response = item ? await api.write("editWorkQueueItem", { ...upload, body: { ...body, revision: item.revision } }, guard, signal, dispatched) :
		!body.draft ? await api.write("createPendingItem", { ...upload, body: { ...body, draft: false, clientRequestId: requestId! } }, guard, signal, dispatched) :
		await api.write("createFileDraft", { ...upload, body: { ...body, draft: true, clientRequestId: requestId! } }, guard, signal, dispatched);
	const saved = response.body.item;
	if (saved?.id !== (item?.id ?? "wq-" + requestId) || saved.projectId !== scope.project ||
		!Number.isSafeInteger(saved.revision) || saved.revision <= (item?.revision ?? 0) ||
		!!saved.draft !== body.draft || item && saved.createdAt !== item.createdAt) throw new Error("RECEIPT");
	return saved;
}

export function queueProblem(error: unknown, sent = true) {
	if (error instanceof ItemChanged) return error.detail;
	if (error instanceof StaleWrite) return "Couldn’t verify this work. Nothing sent. Refresh and review again.";
	if (error instanceof HostError) {
		if (error.unsupported) return "Update AO on the host to support " + error.operation + ".";
		if (error.status === 403) return "Access denied. Check this device’s pairing.";
		if (error.failure === "CANCELLED") return "Check the saved agent settings and attachments on Desktop. This phone couldn’t submit them.";
		if (error.body?.code === "WORKFLOW_READERS_CHANGED") return "Workflow readers changed. Review the current settings before saving.";
		if (error.operation === "listTaskGroups" && error.status === 409 || error.body?.code === "TASK_GROUP_CHANGED") return "The task group changed. Check the group and try again.";
		if (error.body?.code === "TASK_GROUP_BUDGET") return "Check the group cost limit and release any stop on Desktop.";
		if (error.status === 400 && error.body?.message) return error.body.message;
		if (error.operation === "editWorkQueueItem" && error.status === 409)
			return "The host rejected this revision. Review the current work item.";
		if (error.status === 409 || error.failure === "STALE") return "The host or item changed. Refresh and review again.";
		if (error.status === 413 || error.failure === "LIMIT") return "Reduce the brief or attachments before saving.";
	}
	if (error instanceof Error && error.message === "CONFIG") return "Choose a lead model in Agent settings.";
	if (error instanceof Error && error.message === "POLICY") return "Choose a supported approval policy in Settings.";
	if (error instanceof Error && error.message === "STALE") return "Select unavailable files again.";
	if (!sent) return "Couldn’t check the work item. Nothing sent. Refresh to try again.";
	return "Couldn’t confirm the save. Check the host before retrying. Your phone copy is here.";
}
