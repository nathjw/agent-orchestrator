import type { components } from "../../api/schema";
import { familyOf, versionOf, workflowName } from "./workflow-definitions";
import { dataType } from "./workflow-language";
import { baseName, matchingTypes, validName } from "./workflow-ports";
import { record, type FlowNode } from "./workflow-graph";
import { formatSource, isRecord, projection, type Fields, type Value } from "./workflow-session";
import { replaceNode, reservedAgentNames } from "./workflow-edits";

export type Template = components["schemas"]["WorkflowTemplate"];
export type TemplateRequest = components["schemas"]["WorkflowTemplateRequest"];
export type TemplateResponse = components["schemas"]["WorkflowTemplateResponse"];
export type TemplateDraft = {
	key: string;
	ref: string;
	source: string;
	doc?: Fields;
	saved?: Template;
	base?: string;
	initial?: string;
	rows?: [string, Value][];
};

export const titleOf = (t: Template) => t.name?.trim() || workflowName(t.ref);
export const provenance = (t: Template) => t.included ? "Included with AO" : "Project";
export const settingsOf = (d: Fields) => [d.harness, d.model, d.effort].join(" · ");
export const signature = (d: Fields) => (Object.entries(record(d.inputs)).map(([k, v]) =>
	k + " · " + dataType(v)).join(", ") || "No inputs") + " → " + dataType(d.returns);

export function templateFamilies(templates: Template[], search: string, archived = false) {
	const query = search.toLowerCase().trim();
	const groups = new Map<string, Template[]>();
	for (const t of templates) {
		if (!t.published || t.archived !== archived || !versionOf(t.ref)) continue;
		const id = familyOf(t.ref);
		const versions = groups.get(id) ?? [];
		versions.push(t);
		groups.set(id, versions);
	}
	return [...groups.values()].flatMap(items => {
		const versions = items.sort((a, b) => versionOf(b.ref) - versionOf(a.ref));
		const best = versions.find(t => /@\d+$/.test(query) ? t.ref.toLowerCase().endsWith(query) :
			[titleOf(t), t.ref, t.description].join(" ").toLowerCase().includes(query));
		return best ? [{ best, versions }] : [];
	}).sort((a, b) => Number(!!a.best.included) - Number(!!b.best.included) ||
		titleOf(a.best).localeCompare(titleOf(b.best)) || a.best.ref.localeCompare(b.best.ref));
}

export function templateDraft(ref: string, original?: Fields, base?: string): TemplateDraft {
	const doc = { ...(original ?? {
		apiVersion: "ao/v1", name: "", description: "", instructions: "", harness: "",
		model: "default", effort: "default", inputs: {}, returns: "Text",
	}), id: ref };
	const source = formatSource(doc);
	return { ref, key: crypto.randomUUID(), source, initial: source, doc, base };
}

// Keep invalid row labels separate until they can be represented by a mapping.
// No change to another field can collapse two rows into the same input.
export function inputError(rows: [string, Value][], key: string) {
	return !validName(key) ? "Start with a letter. Use letters, numbers, underscores or hyphens." :
		rows.filter(([k]) => k === key).length > 1 ? "Two inputs named " + key + ". Choose a unique name." : "";
}

export function updateTemplate(draft: TemplateDraft, patch: Fields, rows = draft.rows): TemplateDraft {
	const invalid = rows?.some(([k]) => inputError(rows, k));
	const doc = { ...draft.doc, ...patch, ...(rows && !invalid ? { inputs: Object.fromEntries(rows) } : {}) };
	return { ...draft, doc, source: formatSource(doc), rows: invalid ? rows : undefined };
}

export function sampleData(d: Fields) {
	let remaining = 120;
	function example(value: Value, depth = 0): Value {
		if (--remaining < 0 || depth > 8) return "…";
		if (isRecord(value) && Array.isArray(value.enum)) return value.enum[0];
		const type = String(value).replace(/\?$/, "");
		if (type.endsWith("[]")) return [example(type.slice(0, -2), depth + 1)];
		const fields = record(d.types)[type];
		if (isRecord(fields)) return values(fields, depth + 1);
		return type === "Bool" ? false : type === "Int" ? 1 : type === "Artifact" ? "file ID" : "text";
	}
	function values(fields: Fields, depth: number) {
		const out: Fields = {};
		for (const [k, v] of Object.entries(fields)) {
			if (remaining <= 0) break;
			out[k] = example(v, depth);
		}
		return out;
	}
	return { inputs: values(record(d.inputs), 0), result: example(d.returns) };
}

// Whitelist reusable fields and follow type references only, never step data.
export function portableAgent(settings: Fields, owner: Fields) {
	const { harness, model, effort, instructions, inputs, returns } = settings;
	const types: Fields = {}, validate: Fields = {};
	const pending = [returns, ...Object.values(record(inputs))];
	while (pending.length) {
		const type = pending.pop();
		if (typeof type !== "string") continue;
		const key = baseName(type);
		const fields = record(owner.types)[key];
		if (Object.hasOwn(types, key) || !isRecord(fields)) continue;
		types[key] = fields;
		pending.push(...Object.values(fields));
		if (Object.hasOwn(record(owner.validate), key)) validate[key] = record(owner.validate)[key];
	}
	return { harness, model, effort, instructions, inputs, returns,
		...(Object.keys(types).length ? { types } : {}), ...(Object.keys(validate).length ? { validate } : {}) };
}

// Resolve names for the whole closure before writing any field, so even
// nested records can be safely renamed without touching surrounding types.
export function materialize(doc: Fields, settings: Fields, preferred?: Value) {
	const portable = portableAgent(settings, settings);
	const types = { ...record(doc.types) }, validate = { ...record(doc.validate) };
	const aliases = new Map<string, string>(), added: string[] = [], conflicts: string[] = [];
	const taken = new Set([...Object.keys(types), ...Object.keys(validate), ...Object.keys(portable.types ?? {})]);
	for (const key of Object.keys(portable.types ?? {})) {
		const hint = preferred && baseName(String(settings.returns)) === key ? baseName(String(preferred)) : key;
		const equivalent = [hint, key, ...Object.keys(types)].find(k => Object.hasOwn(types, k) && matchingTypes(settings, key, doc, k));
		if (equivalent) { aliases.set(key, equivalent); continue; }
		let name = key;
		if (Object.hasOwn(types, key) || Object.hasOwn(validate, key)) {
			const prefix = key.slice(0, 65) + "Agent";
			name = prefix;
			for (let i = 2; taken.has(name); i++) name = prefix + i;
			conflicts.push(key + " → " + name);
		}
		taken.add(name);
		added.push(name);
		aliases.set(key, name);
	}
	function rename(value: Value) {
		if (typeof value !== "string") return value;
		const base = baseName(value);
		return (aliases.get(base) ?? base) + value.slice(base.length);
	}
	const fields = (value: Value) => Object.fromEntries(Object.entries(record(value)).map(([k, v]) => [k, rename(v)]));
	for (const [key, name] of aliases) {
		if (!added.includes(name)) continue;
		types[name] = fields(record(settings.types)[key]);
		if (Object.hasOwn(record(settings.validate), key)) validate[name] = record(settings.validate)[key];
	}
	const { harness, model, effort, instructions } = settings;
	const agent = { harness, model, effort, instructions, inputs: fields(settings.inputs), returns: rename(settings.returns) };
	const document = added.length ? { ...doc, types, ...(Object.keys(validate).length ? { validate } : {}) } : doc;
	return { document, agent, added, conflicts };
}

export function assignAgent(doc: Fields, node: FlowNode | undefined, name: string, declaration?: Fields) {
	if (declaration && node && node.value.agent !== name && reservedAgentNames(doc).has(name)) return doc;
	const next = declaration ? { ...doc, agents: { ...record(doc.agents), [name]: declaration } } : doc;
	if (!node) return next;
	if (node.value.agent === "task.lead" || name === "task.lead") return doc;
	return replaceNode(next, node, { ...node.value, agent: name, session: node.value.session === "reuse" ? "reuse" : "fresh" });
}

export function templateDocument(t: Template): Fields | undefined {
	const d = projection(t.source);
	return d && { ...d, name: t.name ?? d.name ?? "", description: t.description ?? d.description ?? "" };
}
