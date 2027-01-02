import { knownLinear, linearEntry, linearPermission, linearRule, linearSource, linearTitle, selectedLinear } from "../../packages/product-ui/src/linear-source";
import { workflowLabel } from "../../packages/product-ui/src/WorkflowPicker";
import { openingRepository, openingEntry, openingFor, openingLabels, openingReason, openingValue, repositoryScope, savedWorkflow, selectedWorkflow, workflowEntry, workflowFields, workflowPermission, workflowScope, workflowSource, workflowTitle, type WorkflowSelection } from "../../packages/product-ui/src/workflow-source";
import { mergeFields, mergeSource, mergePermission, mergeReason, repositoryScope as mergeScope } from "../../packages/product-ui/src/automation-merge";
import { bridgeIdentifier } from "./automationModel";
import { instant } from "./ChatTime";
import { HostError, type Automation, type EventEntry, type EventRule, type EventSample, type PairedClient, type EventTrigger } from "./client";

export const completion = "ao.task.completed";
const permission = "automation.task-completions.read";
const taskFields: Record<string, string> = {
	taskType: "Task type", taskId: "Task ID", completionReason: "Completion reason", outcome: "Outcome",
	epoch: "Epoch", automationOrigin: "Automation origin", projectId: "Project ID", taskLink: "Task link",
};
const workflowLabels: Record<string, string> = { conclusion: "Conclusion", branch: "Branch", event: "Event" };
export const fieldLabels = { ...taskFields, ...mergeFields, ...workflowLabels, ...openingLabels };
function supported(source?: string, scope?: string, grant?: string) {
	if (!scope) return false;
	const opening = openingFor(source);
	if (opening) return grant === opening.permission && repositoryScope.test(scope);
	return source === workflowSource && grant === workflowPermission && workflowScope.test(scope) ||
		source === completion && grant === permission && bridgeIdentifier(scope) ||
		source === mergeSource && grant === mergePermission && mergeScope(scope);
}
export const eventName = (source?: string) => source === mergeSource ? "PR merged by AO" : "Task completed";
export const scopeName = (scope: string) => scope === "__standalone__" ? "Standalone tasks" : scope;
const fieldType = (field: string) => ["epoch", "priority", "prNumber", "stackLayer"].includes(field) ? "integer" : field === "automationOrigin" || field === "draft" ? "boolean" : "text";
export type Filter = { field: string; operator: EventRule["operator"]; input: string };
export interface EventDraft { linear?: string; github?: WorkflowSelection; source?: EventTrigger["source"]; scope: string; match: "all" | "any"; rules: Filter[] }

export function eventDraft(t: EventTrigger): EventDraft {
	return { source: t.source, ...(t.source === linearSource && { linear: t.scope.split(".")[0] }), ...((t.source === workflowSource || openingFor(t.source)) && { github: savedWorkflow(t.scope, openingFor(t.source)?.source) }), scope: t.scope, match: t.match, rules: (t.filters ?? []).map(({ field, operator, value }) =>
		({ field, operator, input: String(value[fieldType(field)]) })) };
}

export function removeRule(draft: EventDraft, index: number): EventDraft {
	const rules = draft.rules.filter((_, i) => i !== index);
	return { ...draft, rules, match: rules.length ? draft.match : "all" };
}

export function sourceFor(entries: EventEntry[] | undefined, scope?: string, source: string = completion) {
	if (source === linearSource) return selectedLinear(entries ?? [], scope ?? "");
	return source === workflowSource ? selectedWorkflow(entries ?? [], scope ?? "") : entries?.find(e => e.source.id === source && e.source.scope === scope);
}

// All selected project catalogs must still be current when the bridge dequeues the write.
export function triggerGuard(client: PairedClient, project: string, trigger?: Trigger, destination?: string) {
	const workspace = client.guard(project, []);
	const guards = [workspace];
	const scope = trigger?.source === completion ? trigger.scope : undefined;
	for (const id of new Set([scope, destination])) {
		if (id && id !== project && id !== "__standalone__") guards.push(client.guard(id, []));
	}
	return { ...workspace, current: () => guards.every(g => g.current()), dispose: () => guards.forEach(g => g.dispose()) };
}

function supportedField(source: string | undefined, field: string) {
	const opening = openingFor(source);
	if (opening) return opening.fields.some(name => name === field);
	if (source === workflowSource) return workflowFields.includes(field);
	return source === mergeSource ? Object.hasOwn(mergeFields, field) : source === completion && Object.hasOwn(taskFields, field);
}

export async function eventSources(api: PairedClient, signal: AbortSignal) {
	const { body } = await api.read("listAutomationSources", {}, signal);
	if (!Array.isArray(body.sources)) throw new HostError("listAutomationSources");
	const rows: EventEntry[] = [];
	for (const entry of body.sources) {
		const { source: s, health } = entry;
		if (!s || !Array.isArray(s.fields) || !health ||
			health.failure !== undefined && typeof health.failure !== "string" ||
			![health.checkedAt, health.succeededAt, health.nextPollAt].every(d => d == null || instant(d) !== undefined)) continue;
		if (linearEntry(entry)) { rows.push(entry); continue; }
		const github = workflowEntry(entry) || openingEntry(entry);
		if (s.id === workflowSource || openingFor(s.id) ? !github || !bridgeIdentifier(s.scope) : !supported(s.id, s.scope, s.permission)) continue;
		const fields = s.fields.filter(f => !github || supportedField(s.id, f.name));
		if (!fields.length || new Set(fields.map(f => f.name)).size !== fields.length ||
			!fields.every(f => supportedField(s.id, f.name) &&
				f.type === fieldType(f.name) && Array.isArray(f.operators) && f.operators.length &&
				f.operators.every(op => op === "equals" || op === "differs"))) continue;
		rows.push({ source: { ...s, fields }, health });
	}
	return rows;
}

export function buildTrigger(draft: EventDraft, entry?: EventEntry): EventTrigger | undefined {
	const kind = openingFor(draft.github?.opening);
	const linear = draft.linear !== undefined;
	const source = linear ? { source: linearSource, permission: linearPermission } as const : kind ? { source: kind.source, permission: kind.permission } : draft.github ? { source: workflowSource, permission: workflowPermission } as const :
		draft.source === mergeSource ? { source: mergeSource, permission: mergePermission } as const : { source: completion, permission } as const;
	if (!entry || entry.source.id !== source.source || entry.source.permission !== source.permission ||
		(linear ? entry.health.resyncRequired || draft.linear !== draft.scope.split(".")[0] :
			!supported(source.source, draft.scope, source.permission) || draft.github && entry.health.resyncRequired) ||
		draft.scope !== entry.source.scope || draft.rules.length > 32 ||
		draft.match !== "all" && !(draft.match === "any" && draft.rules.length)) return;
	const filters: EventRule[] = [];
	for (const { field, operator, input } of draft.rules) {
		const f = entry.source.fields.find(f => f.name === field);
		if (!linear && !supportedField(source.source, field) || !f?.operators.includes(operator) || !input.trim() || new TextEncoder().encode(input).length > 4096) return;
		if (f.type === "integer" && (!/^-?\d+$/.test(input) || !Number.isSafeInteger(Number(input)))) return;
		if (f.type === "boolean" && input !== "false" && input !== "true") return;
		const value = f.type === "integer" ? { integer: Number(input) } : f.type === "boolean" ? { boolean: input === "true" } : { text: input };
		filters.push({ field, operator, value });
	}
	const trigger = { kind: "event" as const, ...source, scope: draft.scope, match: draft.match, ...(filters.length && { filters }) };
	return !linear || knownLinear(trigger) ? trigger : undefined;
}

type Trigger = Automation["trigger"];

function knownRule(rule: EventRule, source?: string) {
	if (!rule || Object.keys(rule).length !== 3 || !supportedField(source, rule.field) ||
		!["equals", "differs"].includes(rule.operator) || !rule.value || Object.keys(rule.value).length !== 1) return false;
	const type = fieldType(rule.field);
	return typeof rule.value[type] === (type === "integer" ? "number" : type === "boolean" ? "boolean" : "string");
}

// Stopping work only needs to recognize the saved trigger. Authoring and
// launching also require the live source and its current field catalog.
export function knownEventTrigger(t: Trigger): t is EventTrigger {
	if (t?.kind === "event" && t.source === linearSource) return knownLinear(t) &&
		Object.keys(t).every(k => ["kind", "source", "scope", "permission", "match", "filters"].includes(k));
	if (t?.kind !== "event" || !supported(t.source, t.scope, t.permission) ||
		Object.keys(t).some(k => !["kind", "source", "scope", "permission", "match", "filters"].includes(k))) return false;
	const { filters = [] } = t;
	return Array.isArray(filters) && filters.length <= 32 && filters.every(rule => knownRule(rule, t.source)) &&
		(t.match === "all" || t.match === "any" && filters.length > 0);
}

export function supportedTrigger(t: Trigger, entries?: EventEntry[]): t is EventTrigger {
	return knownEventTrigger(t) && !!buildTrigger(eventDraft(t), sourceFor(entries, t.scope, t.source));
}

export function timer(t: Trigger) {
	return t === undefined || t?.kind === "timer" && Object.keys(t).length === 1;
}

// Keep rules searchable, but leave the full filter expression to Setup and Checks.
export function triggerSummary(t: Trigger, projects: Map<string, string>, client?: PairedClient, entries?: EventEntry[]) {
	if (!knownEventTrigger(t)) return triggerLabel(t, client, entries);
	if (t.source === completion) return "Task completed · " + (projects.get(t.scope) || scopeName(t.scope));
	if (t.source === mergeSource) return "PR merged by AO · " + t.scope;
	const source = sourceFor(entries, t.scope, t.source)?.source;
	if (t.source === linearSource) return ["Label added", source?.resource, source?.labelId].filter(Boolean).join(" · ");
	if (t.source === workflowSource) return ["Workflow completed", source?.resource,
		workflowLabel(client, t.scope) || source?.workflowId].filter(Boolean).join(" · ");
	const opening = openingFor(t.source);
	return opening ? opening.title + " · " + openingRepository(opening.source, t.scope, entries) : triggerLabel(t, client, entries);
}

export function triggerLabel(t: Trigger, client?: PairedClient, entries?: EventEntry[], includeTitle = true) {
	if (!t || timer(t)) return "Schedule";
	if (t.source === linearSource) return linearTitle + " · " + linearRule(t);
	const opening = openingFor(t.source);
	if (!opening && t.source !== completion && t.source !== mergeSource && t.source !== workflowSource || !t.scope || t.kind !== "event") return [t.kind || "Unknown trigger", t.source, t.scope].filter(Boolean).join(" · ");
	const rules = Array.isArray(t.filters) ? t.filters.map(r => r?.value &&
		[fieldLabels[r.field] ?? r.field, r.operator === "equals" ? "is" : r.operator === "differs" ? "is not" : r.operator,
			openingValue(r.field, String(Object.values(r.value)[0]))].join(" ")) : [];
	const match = t.match === "any" ? "Match any" : "Match all";
	if (opening) return [includeTitle && opening.title, openingRepository(opening.source, t.scope, entries),
		rules.length ? match + " · " + rules.join(", ") : "All openings"].filter(Boolean).join(" · ");
	const github = t.source === workflowSource;
	return [github ? workflowTitle : eventName(t.source), github ? workflowLabel(client, t.scope) ?? "Workflow " + t.scope.split(".")[1] : scopeName(t.scope),
		rules.length ? match + " · " + rules.join(", ") : github ? "All completed attempts" : t.source === mergeSource ? "All eligible merges" : "All eligible tasks"].join(" · ");
}

export async function testSamples(api: PairedClient, signal: AbortSignal, trigger: EventTrigger, samples: EventSample[], automationId?: string) {
	if (trigger.source === workflowSource || openingFor(trigger.source)) samples = samples.map(sample => {
		const fields = { ...sample.fields };
		delete fields.runLink;
		delete fields.link;
		return { ...sample, fields };
	});
	const { body } = await api.read("previewAutomationEvents", { body: { trigger, samples, automationId } }, signal);
	if (!Array.isArray(body.decisions) || body.decisions.length !== samples.length ||
		body.decisions.some(d => !d || typeof d.reason !== "string" || d.matched !== (d.reason === "matched")))
		throw new HostError("previewAutomationEvents");
	return body.decisions;
}

export function reasonLabel(reason: string, event?: EventSample, trigger?: EventTrigger) {
	const fields = event?.fields;
	const merge = mergeReason(event);
	if (merge) return merge;
	const opening = openingReason(reason, event);
	if (opening) return opening;
	if (reason === "origin") return "Automation descendant";
	if (reason === "matched") return "Matched";
	if (fields?.outcome?.text === "cancelled") return "Task cancelled";
	if (reason === "required") return "Required condition missing or unmet";
	if (reason === "filter") {
		const missing = trigger?.filters?.find(rule => !fields?.[rule.field]);
		if (missing) return fieldLabels[missing.field] + " missing";
		return "Filter didn’t match";
	}
	switch (reason) {
		case "baseline": return "Before activation";
		case "paused": return "Paused";
		case "edited": return "Automation changed";
		case "queue_limit": return "Queue full";
		case "invalid": return "Invalid event";
		default: return reason;
	}
}

export async function checksPage(api: PairedClient, signal: AbortSignal, cursor: string, automationId: string) {
	const { body } = await api.read("listAutomationChecks", { automationId, limit: 25, cursor }, signal);
	if (!Array.isArray(body.checks) || body.checks.some(c => !c || !Number.isSafeInteger(c.sequence) || c.sequence < 1 ||
		!Number.isSafeInteger(c.revision) || c.revision < 1 || instant(c.checkedAt) === undefined ||
		typeof c.stream !== "string" || typeof c.eventId !== "string" || typeof c.reason !== "string" ||
		c.runId !== undefined && !bridgeIdentifier(c.runId) || c.event && (c.event.id !== c.eventId || instant(c.event.occurredAt) === undefined ||
			["taskType", "taskId", "projectId", "headSha", "branch", "conclusion", "event", "runId", "runLink"].some(key => c.event?.fields?.[key] && typeof c.event.fields[key].text !== "string"))))
		throw new HostError("listAutomationChecks");
	return { rows: body.checks.map(c => ({ ...c, id: String(c.sequence) })), cursor: body.nextCursor };
}
