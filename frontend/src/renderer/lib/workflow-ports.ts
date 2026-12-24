import type { Catalogue, Definition } from "./workflow-definitions";
import { label, record, references, type FlowNode, type Graph } from "./workflow-graph";
import { isRecord, projection, type Fields, type Value } from "./workflow-session";

export const primitives = ["Text", "Bool", "Int", "Artifact"];
export const validName = (name: string) => /^[a-zA-Z][\w-]{0,79}$/.test(name);
export const typeName = (type?: Value) => isRecord(type) && Array.isArray(type.enum)
	? type.enum.join(" | ") : String(type ?? "Unknown");
export const baseName = (type: string) => type.replace(/[?\[\]]+$/, "");

export function safeTypes(doc: Fields) {
	const records = record(doc.types);
	const safe = new Set(primitives);
	// Only closed records made entirely of data or artifact references belong
	// in an agent contract. Cycles and unknown types stay out of the menu.
	for (let i = 0; i < 16; i++) {
		const size = safe.size;
		for (const [key, fields] of Object.entries(records)) {
			if (!["Decision", "Receipt", "Settlement"].includes(key) && isRecord(fields) && Object.values(fields).every(t =>
				typeof t === "string" ? safe.has(baseName(t)) : Array.isArray(record(t).enum))) safe.add(key);
		}
		if (safe.size === size) break;
	}
	return [...safe];
}

export function roleFor(name: string, doc: Fields, draft: Definition, catalogue: Catalogue) {
	const local = record(doc.roles)[name];
	if (isRecord(local)) return { local: true, settings: local, inputs: record(local.inputs), result: String(local.returns ?? "") };
	const settings = draft.presets?.find(p => p.role === name) ?? catalogue.presets.find(p => p.role === name);
	const contract = catalogue.contracts.find(c => c.kind === "agent" && c.name === name);
	return { local: false, settings, inputs: contract?.inputs ?? {}, result: contract?.result };
}

export function roleNames(doc: Fields, catalogue: Catalogue) {
	return new Set(["task.lead", ...catalogue.presets.map(p => p.role), ...Object.keys(record(doc.roles))]);
}

export function usedRoles(graph: Graph, name: string) {
	return [...graph.nodes.values()].filter(n => n.kind === "agent" && n.value.agent === name);
}

export function consumers(graph: Graph, step: Fields) {
	const ref = "$" + step.id;
	const matches = (s: string) => s === ref || s.startsWith(ref + ".") || s.startsWith(ref + "[].");
	return [...graph.nodes.values()].filter(n => {
		if (n.available.includes(step) && n.sources.some(matches)) return true;
		// The repeat's update sees the final environment of its own body.
		return n.kind === "repeat" && references(n.value.next).some(matches) &&
			(n.available.includes(step) || n.children[0].rows.includes(step));
	});
}

export type Source = { ref: string; title: string; type: string; fields?: Fields };
export function fits(source: Source, expected: string, doc: Fields) {
	const wanted = expected.replace(/\?$/, "");
	if (source.type === expected || source.type === wanted) return true;
	if (source.type.endsWith("?") && !expected.endsWith("?")) return false;
	const actual = source.type.replace(/\?$/, "");
	if (actual.slice(baseName(actual).length) !== wanted.slice(baseName(wanted).length)) return false;
	const target = record(doc.types)[baseName(wanted)];
	return isRecord(target) && !!source.fields && Object.keys(target).length === Object.keys(source.fields).length &&
		Object.keys(target).every(k => JSON.stringify(target[k]) === JSON.stringify(source.fields![k]));
}

// Suggestions only. Leave operator expressions, validator equivalence and
// final compatibility to the host compiler.
export function availableSources(node: FlowNode, doc: Fields, catalogue: Catalogue) {
	const items = new Map<string, Source>();
	const schemas = { ...catalogue.records, ...record(doc.types) };
	function add(ref: string, title: string, type: string, types: Fields = schemas,
		fields = types[baseName(type)], projected = false, depth = 0) {
		if (depth > 16 || items.size >= 4096) return;
		const entry = { ref, title, type: type + (projected ? "[]" : ""), fields: isRecord(fields) ? fields : undefined };
		items.set(ref, entry);
		const list = type.endsWith("[]");
		if (!entry.fields || type.endsWith("?") || (list && (projected || /[?\]]\[\]$/.test(type)))) return;
		for (const [key, child] of Object.entries(entry.fields)) {
			if (items.size >= 4096) break;
			add(ref + (list ? "[]." : ".") + key, title + (list ? " · Each " : " · ") + label(key),
				typeName(child), types, undefined, projected || list, depth + 1);
		}
	}
	function hint(v: Value) {
		if (typeof v === "boolean") return "Bool";
		if (typeof v === "number") return "Int";
		if (typeof v === "string") return /^\$[^$]/.test(v) ? items.get(v)?.type ?? "Unknown" : "Text";
		return "Expression";
	}
	const hints = (fields: Fields) => Object.fromEntries(Object.entries(fields).map(([k, v]) => [k, hint(v)]));
	for (const [key, type] of Object.entries(record(doc.inputs))) add("$in." + key, "Workflow · " + label(key), typeName(type));
	for (const step of node.available) {
		if (step.event) {
			add("$event", "Event · " + label(String(step.event)), catalogue.contracts.find(c => c.name === step.event)?.result ?? "Unknown");
		} else if (isRecord(step.initial)) {
			const state = hints(step.initial);
			for (const ref of items.keys()) if (ref.startsWith("$state.")) items.delete(ref);
			for (const [key, type] of Object.entries(state)) add("$state." + key, "Loop state · " + label(key), type);
		} else if (step.id) {
			const ref = "$" + step.id;
			const group = Array.isArray(step.parallel);
			const origin = Array.isArray(step.parallel) ? record(step.parallel[0]) : step;
			const suffix = group ? "[]" : "";
			const title = (group ? "Group" : origin.call ? "Call" : "Step") + " · " + label(String(step.id));
			if (origin.call) {
				const definition = catalogue.definitions.find(d => d.published && d.ref === origin.call);
				const call = projection(definition?.document ?? definition?.source);
				if (call) add(ref, title, "Record" + suffix, record(call.types), call.outputs);
			} else if (isRecord(origin.transform)) add(ref, title, "Record" + suffix, schemas, hints(origin.transform));
			else if (origin.human) add(ref, title, "Decision" + suffix, schemas,
				{ choice: "Text", notes: "Text", actor: "Text", evidence: "Text" });
			else {
				const result = origin.returns ?? catalogue.contracts.find(c => c.name === (origin.action ?? origin.wait))?.result;
				if (result) add(ref, title, typeName(result) + suffix);
			}
		}
	}
	add("$ctx.assign", "Task · Assign work", "Bool");
	return items;
}
