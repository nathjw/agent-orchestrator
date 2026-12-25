import type { Catalogue } from "./workflow-definitions";
import { label, record, references, type FlowNode, type Graph } from "./workflow-graph";
import { identityOf, isRecord, projection, type Fields, type Value } from "./workflow-session";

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

export function sameRecord(a: Value | undefined, b: Value | undefined) {
	if (!isRecord(a) || !isRecord(b)) return false;
	const shape = (record: Fields) =>
		JSON.stringify(Object.entries(record).sort(([left], [right]) => left.localeCompare(right)));
	return shape(a) === shape(b);
}

// Linked contracts keep their own type namespace. Prefer a compatible
// local alias, including its validation rules, when editing a step.
export function agentSettings(name: string, doc: Fields, catalogue: Catalogue) {
	const declaration = record(doc.agents)[name];
	if (!isRecord(declaration)) return;
	if (!Object.hasOwn(declaration, "template")) return declaration;
	return projection(catalogue.templates?.find(t => t.published && t.ref === declaration.template)?.source);
}

export function agentFor(name: string, doc: Fields, catalogue: Catalogue, currentResult?: Value) {
	const settings = agentSettings(name, doc, catalogue);
	const local = !!settings && !Object.hasOwn(record(record(doc.agents)[name]), "template");
	const lead = name === "task.lead" ? catalogue.contracts.find(c => c.kind === "agent" && c.name === name) : undefined;
	const missing = new Set<string>();
	function alias(type: Value, preferred?: Value) {
		if (!settings || local || typeof type !== "string") return type;
		const base = baseName(type);
		if (!Object.hasOwn(record(settings.types), base)) return type;
		const current = typeof preferred === "string" ? baseName(preferred) : "";
		const match = [current, base, ...Object.keys(record(doc.types))].find(
			key => Object.hasOwn(record(doc.types), key) && matchingTypes(settings, base, doc, key),
		);
		if (!match) missing.add(base);
		return (match || base) + type.slice(base.length);
	}
	const inputs: Fields = {};
	for (const [port, type] of Object.entries(record(settings?.inputs) ?? {}))
		inputs[port] = alias(type, record(doc.inputs)[port]);
	const result = lead?.result ?? (settings && String(alias(settings.returns, currentResult) ?? ""));
	return { local, settings, inputs: lead?.inputs ?? inputs, result, missing: [...missing] };
}

// Add missing records only by explicit request. Never silently change a
// workflow's own validation rules or replace an incompatible nested type.
export function addTemplateTypes(doc: Fields, name: string, catalogue: Catalogue) {
	const { settings, missing } = agentFor(name, doc, catalogue);
	if (!settings || !missing.length) return;
	const types = { ...record(doc.types) };
	const validate = { ...record(doc.validate) };
	for (const [key, fields] of Object.entries(record(settings.types))) {
		if (Object.hasOwn(types, key) || Object.hasOwn(validate, key)) continue;
		types[key] = fields;
		const predicate = record(settings.validate)[key];
		if (predicate !== undefined) validate[key] = predicate;
	}
	const next = { ...doc, types, ...(Object.keys(validate).length ? { validate } : {}) };
	return agentFor(name, next, catalogue).missing.length ? undefined : next;
}

export function agentNames(doc: Fields) {
	return new Set(["task.lead", ...Object.keys(record(doc.agents))]);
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

export function matchingTypes(child: Fields, from: Value, doc: Fields, to: Value, hints?: Fields) {
	// Ports require the same wrappers in both directions. Record names are
	// local to each document, including those used by nested fields.
	const checked = new Set<string>();
	function matches(from: Value, to: Value, shape?: Fields): boolean {
		if (typeof from !== "string" || typeof to !== "string") return sameRecord(from, to);
		const source = baseName(from), target = baseName(to);
		if (from.slice(source.length) !== to.slice(target.length)) return false;
		const fields = shape ?? record(child.types)[source], expected = record(doc.types)[target];
		if (!isRecord(fields) || !isRecord(expected)) return fields === expected && from === to;
		const pair = source + ":" + target;
		if (checked.has(pair)) return true;
		checked.add(pair);
		return identityOf(record(child.validate)[source]) === identityOf(record(doc.validate)[target]) &&
			Object.keys(fields).length === Object.keys(expected).length &&
			Object.entries(fields).every(([k, type]) => Object.hasOwn(expected, k) &&
				((shape && (type === "Expression" || type === "Unknown")) || matches(type, expected[k])));
	}
	return matches(from, to, hints);
}

// Named records belong to the document that produced the value, including
// outputs projected from earlier calls in the same scope.
export type Source = { ref: string; title: string; type: string; fields?: Fields; owner?: Fields };
export function fits(source: Source, expected: string, doc: Fields, target = doc) {
	if (source.type.endsWith("?") && !expected.endsWith("?")) return false;
	const actual = source.type.replace(/\?$/, "");
	const wanted = expected.replace(/\?$/, "");
	if (!isRecord(record(target.types)[baseName(wanted)])) return actual === wanted;
	return matchingTypes(source.owner ?? doc, actual, target, wanted, source.fields);
}

function sourceTree(document: Fields, validation = false) {
	const items = new Map<string, Source>();
	function add(ref: string, title: string, value: Value, owner: Fields = document,
		fields?: Value, projected = false, depth = 0) {
		if (depth > 16 || items.size >= 4096) return;
		// In a validation expression enum operands compare as Text. Keep
		// the choices visible without treating their label as a type.
		const enumeration = validation && Array.isArray(record(value).enum);
		const type = enumeration ? "Text" : typeName(value);
		const shape = fields ?? record(owner.types)[baseName(type)];
		const entry = {
			ref, owner, title: enumeration ? title + " · " + typeName(value) : title,
			type: type + (projected ? "[]" : ""), fields: isRecord(shape) ? shape : undefined,
		};
		items.set(ref, entry);
		const list = type.endsWith("[]");
		if (!entry.fields || type.endsWith("?") || (list && (projected || /[?\]]\[\]$/.test(type)))) return;
		for (const [key, child] of Object.entries(entry.fields)) {
			if (items.size >= 4096) break;
			const path = ref + (list ? "[]." : ".") + key;
			add(path, validation ? path : title + (list ? " · Each " : " · ") + label(key),
				child, owner, undefined, projected || list, depth + 1);
		}
	}
	return { items, add };
}

export function validationSources(name: string, doc: Fields, catalogue: Catalogue) {
	const types = { ...catalogue.records, ...record(doc.types) };
	const { items, add } = sourceTree({ types, validate: doc.validate }, true);
	add("$value", "$value", name);
	items.delete("$value");
	return items;
}

// Suggestions only. Leave operator expressions, validator equivalence and
// final compatibility to the host compiler.
export function availableSources(node: Pick<FlowNode, "available">, doc: Fields, catalogue: Catalogue) {
	const owner = { types: { ...catalogue.records, ...record(doc.types) }, validate: doc.validate };
	const { items, add } = sourceTree(owner);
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
				if (call) add(ref, title, "Record" + suffix, call, call.outputs);
			} else if (isRecord(origin.transform)) add(ref, title, "Record" + suffix, owner, hints(origin.transform));
			else if (origin.human) add(ref, title, "Decision" + suffix, owner,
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
