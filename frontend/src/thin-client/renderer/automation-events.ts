import { knownLinear, linearSource, selectedLinear } from "../../../../packages/product-ui/src/linear-source";
import { openingFor, openingLabels, openingReason, workflowSource, workflowFields, savedWorkflow, selectedWorkflow, type WorkflowSelection } from "../../../../packages/product-ui/src/workflow-source";
import { mergeFields, mergeReason, mergeSource } from "../../../../packages/product-ui/src/automation-merge";
import type { components } from "../../api/schema";
import { STANDALONE_WORKSPACE_ID } from "../../renderer/types/workspace";

export type Trigger = components["schemas"]["AutomationTrigger"];
export type Entry = components["schemas"]["EventCatalogEntry"];
export type Source = Entry["source"];
export type Sample = components["schemas"]["SourceEvent"];
export type Check = components["schemas"]["EventCheck"];
type Predicate = components["schemas"]["EventPredicate"];
type Field = components["schemas"]["EventField"];

export const taskCompletion = "ao.task.completed";
export const conditions = { equals: "Is", differs: "Is not", contains: "Contains" };
export const fieldLabel = (name: string) => openingLabels[name] ?? mergeFields[name] ?? name.replace(/([a-z])([A-Z])/g, "$1 $2").toLowerCase().replace(/^./, c => c.toUpperCase()).replace(/ id$/, " ID");
export const scopeLabel = (scope?: string) => scope === STANDALONE_WORKSPACE_ID ? "Standalone tasks" : scope;
export const eventTrigger = (trigger?: Trigger) => trigger?.kind === "event" && (trigger.source === linearSource || trigger.source === taskCompletion || trigger.source === mergeSource || trigger.source === workflowSource || !!openingFor(trigger.source));
export const timerTrigger = (trigger?: Trigger) => !trigger || trigger.kind === "timer";

export function operators(field: Field) {
	return field.operators.filter((op): op is Predicate["operator"] =>
		op === "equals" || op === "differs" || op === "contains" && field.type === "text");
}

export function fields(source: Source) {
	const opening = openingFor(source.id);
	if (opening) return source.fields.filter(f => opening.fields.some(name => name === f.name) && f.type === (f.name === "draft" ? "boolean" : "text") && operators(f).length);
	return source.fields.filter(field => (source.id !== workflowSource || workflowFields.includes(field.name) && field.type === "text") && ["text", "boolean", "integer"].includes(field.type) && operators(field).length);
}

// Keep partial integer input as text. Never send a rounded ID or coerce a
// missing boolean to false. A saved rule must round-trip before we offer Edit.
type Rule = Pick<Predicate, "field" | "operator"> & { input: string };
export type Subscription = { source: string; linear?: string; github?: WorkflowSelection; scope: string; permission: string; match: "all" | "any"; rules: Rule[] };

export function subscription(trigger: Trigger): Subscription {
	return {
		...(trigger.source === linearSource && trigger.scope && { linear: trigger.scope.split(".")[0] }),
		...((trigger.source === workflowSource || openingFor(trigger.source)) && trigger.scope && { github: savedWorkflow(trigger.scope, openingFor(trigger.source)?.source) }),
		source: trigger.source ?? "", scope: trigger.scope ?? "", permission: trigger.permission ?? "", match: trigger.match ?? "all",
		rules: trigger.filters?.map(({ field, operator, value }) => ({
			field, operator, input: String(value.text ?? value.integer ?? value.boolean ?? ""),
		})) ?? [],
	};
}

export function predicate(rule: Rule, source: Source): Predicate | undefined {
	const { field, input, operator } = rule;
	const spec = fields(source).find(f => f.name === field);
	if (!spec || !operators(spec).includes(operator) || !input.trim()) return;
	if (spec.type === "integer") {
		if (!/^-?\d+$/.test(input) || !Number.isSafeInteger(Number(input))) return;
		return { field, operator, value: { integer: Number(input) } };
	}
	if (spec.type === "boolean") {
		if (input !== "true" && input !== "false") return;
		return { field, operator, value: { boolean: input === "true" } };
	}
	if (new TextEncoder().encode(input).length > 4096) return;
	return { field, operator, value: { text: input } };
}

export function triggerFor(draft?: Subscription, source?: Source): Trigger | undefined {
	if (!draft || !source || draft.source !== source.id || draft.scope !== source.scope || draft.permission !== source.permission ||
		draft.rules.length > 32 || draft.match === "any" && !draft.rules.length) return;
	const filters: Predicate[] = [];
	for (const rule of draft.rules) {
		const p = predicate(rule, source);
		if (!p) return;
		filters.push(p);
	}
	const trigger: Trigger = { kind: "event", source: source.id, scope: source.scope, permission: source.permission, match: draft.match, filters };
	if (source.id === linearSource && (!knownLinear(trigger) || source.scope.split(".")[0] !== draft.linear)) return;
	return trigger;
}

export function sameTrigger(a?: Trigger, b?: Trigger) {
	if (timerTrigger(a) || timerTrigger(b)) return timerTrigger(a) && timerTrigger(b);
	const normalize = (t?: Trigger) => t && [t.kind, t.source, t.scope, t.permission, t.match,
		t.filters?.map(p => [p.field, p.operator, p.value.text, p.value.boolean, p.value.integer]) ?? []];
	return JSON.stringify(normalize(a)) === JSON.stringify(normalize(b));
}

export function supportedSource(trigger?: Trigger, entries?: Entry[]) {
	if (!trigger || !eventTrigger(trigger)) return;
	const entry = trigger.source === linearSource ? selectedLinear(entries ?? [], trigger.scope ?? "") : trigger.source === workflowSource ? selectedWorkflow(entries ?? [], trigger.scope ?? "")
		: entries?.find(row => row.source.id === trigger.source && row.source.scope === trigger.scope);
	if (!entry || !sameTrigger(trigger, triggerFor(subscription(trigger), entry.source))) return;
	return entry;
}

export function reasonText(reason: string, sample?: Sample) {
	const merge = mergeReason(sample);
	if (merge) return merge;
	const opening = openingReason(reason, sample);
	if (opening) return opening;
	switch (reason) {
		case "matched": return "Conditions met";
		case "required": return ["cancelled", "canceled"].includes(sample?.fields?.outcome?.text ?? "") ? "Task was cancelled" : "Required conditions failed";
		case "origin": return "Automation origin excluded";
		case "filter": return "Filters did not match";
		case "baseline": return "Before activation";
		case "paused": return "Polling paused";
		case "edited": return "Definition changed";
		case "invalid": return "Invalid event";
		case "queue_limit": return "Queue full";
		default: return reason;
	}
}
