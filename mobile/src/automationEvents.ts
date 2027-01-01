import { bridgeIdentifier } from "./automationModel";
import { instant } from "./ChatTime";
import { HostError, type Automation, type EventEntry, type EventRule, type EventSample, type PairedClient, type TaskTrigger } from "./client";

export const completion = "ao.task.completed";
const permission = "automation.task-completions.read";
export const fieldLabels: Record<string, string> = {
	taskType: "Task type", taskId: "Task ID", completionReason: "Completion reason", outcome: "Outcome",
	epoch: "Epoch", automationOrigin: "Automation origin", projectId: "Project ID", taskLink: "Task link",
};
export const scopeName = (scope: string) => scope === "__standalone__" ? "Standalone tasks" : scope;
const fieldType = (field: string) => field === "epoch" ? "integer" : field === "automationOrigin" ? "boolean" : "text";
export type Filter = { field: string; operator: EventRule["operator"]; input: string };
export interface EventDraft { scope: string; match: "all" | "any"; rules: Filter[] }

export function eventDraft(t: TaskTrigger): EventDraft {
	return { scope: t.scope, match: t.match, rules: (t.filters ?? []).map(({ field, operator, value }) =>
		({ field, operator, input: String(value[fieldType(field)]) })) };
}

export function removeRule(draft: EventDraft, index: number): EventDraft {
	const rules = draft.rules.filter((_, i) => i !== index);
	return { ...draft, rules, match: rules.length ? draft.match : "all" };
}

export function sourceFor(entries: EventEntry[] | undefined, scope?: string) {
	return entries?.find(e => e.source.scope === scope);
}

// All selected project catalogs must still be current when the bridge dequeues the write.
export function triggerGuard(client: PairedClient, project: string, scope?: string, destination?: string) {
	const workspace = client.guard(project, []);
	const guards = [workspace];
	for (const id of new Set([scope, destination])) {
		if (id && id !== project && id !== "__standalone__") guards.push(client.guard(id, []));
	}
	return { ...workspace, current: () => guards.every(g => g.current()), dispose: () => guards.forEach(g => g.dispose()) };
}

export async function taskSources(api: PairedClient, signal: AbortSignal) {
	const { body } = await api.read("listAutomationSources", {}, signal);
	if (!Array.isArray(body.sources)) throw new HostError("listAutomationSources");
	return body.sources.filter(({ source: s, health }) => s?.id === completion && s.permission === permission && bridgeIdentifier(s.scope) &&
		Array.isArray(s.fields) && s.fields.length > 0 && new Set(s.fields.map(f => f.name)).size === s.fields.length &&
		s.fields.every(f => Object.hasOwn(fieldLabels, f.name) && f.type === fieldType(f.name) && Array.isArray(f.operators) &&
			f.operators.length && f.operators.every(op => op === "equals" || op === "differs")) &&
		health && (health.failure === undefined || typeof health.failure === "string") && [health.checkedAt, health.succeededAt, health.nextPollAt].every(d => d == null || instant(d) !== undefined));
}

export function buildTrigger(draft: EventDraft, entry?: EventEntry): TaskTrigger | undefined {
	if (!entry || entry.source.id !== completion || entry.source.permission !== permission || draft.scope !== entry.source.scope || draft.rules.length > 32 ||
		draft.match !== "all" && !(draft.match === "any" && draft.rules.length)) return;
	const filters: EventRule[] = [];
	for (const { field, operator, input } of draft.rules) {
		const f = entry.source.fields.find(f => f.name === field);
		if (!f?.operators.includes(operator) || !input.trim() || new TextEncoder().encode(input).length > 4096) return;
		if (f.type === "integer" && (!/^-?\d+$/.test(input) || !Number.isSafeInteger(Number(input)))) return;
		if (f.type === "boolean" && input !== "false" && input !== "true") return;
		const value = f.type === "integer" ? { integer: Number(input) } : f.type === "boolean" ? { boolean: input === "true" } : { text: input };
		filters.push({ field, operator, value });
	}
	return { kind: "event", source: completion, scope: draft.scope, permission, match: draft.match, ...(filters.length && { filters }) };
}

type Trigger = Automation["trigger"];

function knownRule(rule: EventRule) {
	if (!rule || Object.keys(rule).length !== 3 || !Object.hasOwn(fieldLabels, rule.field) ||
		!["equals", "differs"].includes(rule.operator) || !rule.value || Object.keys(rule.value).length !== 1) return false;
	const type = fieldType(rule.field);
	return typeof rule.value[type] === (type === "integer" ? "number" : type === "boolean" ? "boolean" : "string");
}

// Stopping work only needs to recognize the saved trigger. Authoring and
// launching also require the live source and its current field catalog.
export function knownTaskTrigger(t: Trigger): t is TaskTrigger {
	if (t?.kind !== "event" || t.source !== completion || !t.scope || !bridgeIdentifier(t.scope) || t.permission !== permission ||
		Object.keys(t).some(k => !["kind", "source", "scope", "permission", "match", "filters"].includes(k))) return false;
	const { filters = [] } = t;
	return Array.isArray(filters) && filters.length <= 32 && filters.every(knownRule) &&
		(t.match === "all" || t.match === "any" && filters.length > 0);
}

export function taskTrigger(t: Trigger, entries?: EventEntry[]): t is TaskTrigger {
	return knownTaskTrigger(t) && !!buildTrigger(eventDraft(t), sourceFor(entries, t.scope));
}

export function timer(t: Trigger) {
	return t === undefined || t?.kind === "timer" && Object.keys(t).length === 1;
}

export function triggerLabel(t: Trigger) {
	if (!t || timer(t)) return "Schedule";
	if (t.source !== completion || !t.scope || t.kind !== "event") return [t.kind || "Unknown trigger", t.source, t.scope].filter(Boolean).join(" · ");
	const rules = Array.isArray(t.filters) ? t.filters.map(r => r?.value &&
		[fieldLabels[r.field] ?? r.field, r.operator === "equals" ? "is" : r.operator === "differs" ? "is not" : r.operator,
			Object.values(r.value)[0]].join(" ")) : [];
	const match = t.match === "any" ? "Match any" : "Match all";
	return ["Task completed", scopeName(t.scope), rules.length ? match + " · " + rules.join(", ") : "All eligible tasks"].join(" · ");
}

export async function testSamples(api: PairedClient, signal: AbortSignal, trigger: TaskTrigger, samples: EventSample[], automationId?: string) {
	const { body } = await api.read("previewAutomationEvents", { body: { trigger, samples, automationId } }, signal);
	if (!Array.isArray(body.decisions) || body.decisions.length !== samples.length ||
		body.decisions.some(d => !d || typeof d.reason !== "string" || d.matched !== (d.reason === "matched")))
		throw new HostError("previewAutomationEvents");
	return body.decisions;
}

export function reasonLabel(reason: string, event?: EventSample, trigger?: TaskTrigger) {
	const fields = event?.fields;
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
			["taskType", "taskId", "projectId"].some(key => c.event?.fields?.[key] && typeof c.event.fields[key].text !== "string"))))
		throw new HostError("listAutomationChecks");
	return { rows: body.checks.map(c => ({ ...c, id: String(c.sequence) })), cursor: body.nextCursor };
}
