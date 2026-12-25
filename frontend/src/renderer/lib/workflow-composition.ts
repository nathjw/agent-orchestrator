import { workflowChoices } from "./workflow-choices";
import type { Catalogue, Definition } from "./workflow-definitions";
import { record, references, workflowGraph, type Graph, type Scope } from "./workflow-graph";
import { availableSources, baseName, consumers, fits, sameRecord, typeName, validName, type Source } from "./workflow-ports";
import { identityOf, isRecord, projection, type Fields, type Value } from "./workflow-session";

export function published(catalogue: Catalogue, ref: Value) {
	return catalogue.definitions.find(d => d.published && d.ref === ref);
}

// Published projections are immutable. Reuse them when the inspector
// re-renders or a different step needs the same set of contracts.
const documents = new WeakMap<Definition, Fields>();
export function callDocument(def?: Definition) {
	if (!def) return undefined;
	const cached = documents.get(def);
	if (cached) return cached;
	const doc = projection(def.document ?? def.source);
	if (doc && def.published) documents.set(def, doc);
	return doc;
}

function repeated(scope: Scope): boolean {
	const parent = scope.parent;
	return !!parent && (parent.kind === "repeat" && Number(parent.value.repeat) > 1 || repeated(parent.scope));
}

// A lead in another branch or another expanded call is still a second writer.
function otherLead(owner: Fields, catalogue: Catalogue, replacing?: Fields): boolean {
	if (owner === replacing) return false;
	if (owner.session === "lead" || (typeof owner.call === "string" && catalogue.calls?.[owner.call]?.lead)) return true;
	return ["steps", "watch", "parallel", "then", "else"].some(key => {
		const rows = owner[key];
		return Array.isArray(rows) && rows.some(row => isRecord(row) && otherLead(row, catalogue, replacing));
	});
}

// The compiler supplies the full expanded cost and depth of each published
// child. Count just the unsaved parent once, excluding the replaced subtree.
function expandedSteps(owner: Fields, catalogue: Catalogue, replacing?: Fields): number {
	if (owner === replacing) return 0;
	let total = typeof owner.call === "string" ? catalogue.calls?.[owner.call]?.expanded ?? 0 : 0;
	for (const key of ["steps", "watch", "parallel", "then", "else"]) {
		const rows = owner[key];
		if (!Array.isArray(rows)) continue;
		const factor = key === "steps" && typeof owner.repeat === "number" ? owner.repeat : 1;
		for (const row of rows) {
			if (isRecord(row) && row !== replacing)
				total += factor * ((key === "watch" ? 0 : 1) + expandedSteps(row, catalogue, replacing));
		}
	}
	return total;
}

function expansionIssue(catalogue: Catalogue, ref: string, parent: number, weight = 1) {
	const meta = catalogue.calls?.[ref];
	if (catalogue.maxDepth && meta?.depth && meta.depth >= catalogue.maxDepth)
		return "This call would exceed the nesting limit.";
	if (catalogue.maxExpanded && meta?.expanded && parent + weight * (1 + meta.expanded) > catalogue.maxExpanded)
		return "This call would exceed the expanded work limit.";
	return undefined;
}

function usedOutputs(graph: Graph, producer: Fields) {
	const root = "$" + producer.id;
	const ports = new Set<string>();
	for (const node of consumers(graph, producer)) {
		const sources = node.available.includes(producer) ? node.sources : [];
		const next = node.kind === "repeat" ? references(node.value.next) : [];
		for (const ref of [...sources, ...next]) {
			const [name, port] = ref.replaceAll("[]", "").split(".");
			if (name === root) ports.add(port ?? "");
		}
	}
	return [...ports];
}

function literalType(value: Value) {
	if (typeof value === "boolean") return "Bool";
	if (typeof value === "number") return "Int";
	if (typeof value === "string" && (!value.startsWith("$") || value.startsWith("$$"))) return "Text";
	return undefined;
}

function inconclusive(type: Value) {
	return type === "Unknown" || type === "Expression";
}

// A join compares the full result of every branch, even when the caller
// projects just one field. Resolve the unchanged branches once per picker.
function parallelResults(scope: Scope, step: Fields, doc: Fields, catalogue: Catalogue) {
	if (scope.lane !== "parallel") return [];
	return scope.nodes.flatMap(({ value, available }) => {
		if (value === step) return [];
		if (value.call) {
			const child = callDocument(published(catalogue, value.call));
			return child ? [{ owner: child, fields: record(child.outputs) }] : [];
		}
		const result = availableSources({ available: [...available, value] }, doc, catalogue).get("$" + value.id);
		if (!result || inconclusive(result.type)) return [];
		// Calls always return a record, never a scalar, optional or list.
		const fields = result.type === baseName(result.type) ? result.fields : undefined;
		return [{ owner: doc, fields }];
	});
}

function matchingOutputs(child: Fields, offered: Fields, owner: Fields, fields: Fields) {
	return Object.keys(offered).length === Object.keys(fields).length &&
		Object.entries(fields).every(([key, type]) => Object.hasOwn(offered, key) &&
			(inconclusive(type) || matchingTypes(child, offered[key], owner, type)));
}

export function callChoices(catalogue: Catalogue, doc: Fields, scope: Scope, step: Fields, sources: Map<string, Source>, graph = step.call ? workflowGraph(doc) : undefined) {
	const parent = expandedSteps(doc, catalogue, step);
	const siblings = parallelResults(scope, step, doc, catalogue);
	const producer = scope.lane === "parallel" ? scope.parent?.value : step;
	const used = step.call && producer?.id && graph ? usedOutputs(graph, producer) : [];
	const previous = callDocument(published(catalogue, step.call));
	const outputs = record(previous?.outputs);
	const args = record(step.with);
	let weight = 1;
	for (let node = scope.parent; node; node = node.scope.parent)
		if (node.kind === "repeat") weight *= Number(node.value.repeat);
	const available = [...sources.values()];
	const assigned = otherLead(doc, catalogue, step);
	const ports = new Map<string, boolean>();
	function canConnect(type: string) {
		if (!ports.has(type)) ports.set(type, available.some(source => fits(source, type, doc)));
		return ports.get(type);
	}
	return workflowChoices(catalogue.definitions, def => {
		const blocked = callProblem(def, catalogue, doc, scope, step, assigned) || expansionIssue(catalogue, def.ref, parent, weight);
		if (blocked) return { blocked };
		const child = callDocument(def)!;
		const offered = record(child.outputs);
		if (siblings.some(({ owner, fields }) => !fields || !matchingOutputs(child, offered, owner, fields)))
			return { manual: "Match the complete result of the other parallel branches before joining." };
		const inputs = record(child.inputs);
		const missing = Object.entries(inputs).filter(([key, type]) => {
			const name = typeName(type);
			const arg = args[key];
			const bound = typeof arg === "string" && sources.get(arg);
			if (bound) return !inconclusive(bound.type) && !fits(bound, name, doc);
			if (Object.hasOwn(args, key)) {
				const literal = literalType(arg);
				return literal !== undefined && literal !== name.replace(/\?$/, "");
			}
			return !name.endsWith("?") && !canConnect(name);
		}).map(([key]) => key);
		if (missing.length) return { manual: "Connect inputs manually · " + missing.join(", ") };
		if (Object.keys(args).some(key => !Object.hasOwn(inputs, key)))
			return { manual: "Remove unused arguments after replacing." };
		for (const key of used) {
			if (!key) {
				if (previous && !matchingOutputs(child, offered, previous, outputs)) return { manual: "Reconnect the returned record after replacing." };
			} else if (!Object.hasOwn(offered, key) || (previous && Object.hasOwn(outputs, key) &&
				!matchingTypes(child, offered[key], previous, outputs[key]))) {
				return { manual: "Reconnect downstream output · " + key };
			}
		}
		if (Array.isArray(step.forward) && step.forward.some(key => signalProblem(doc, child, String(key), catalogue.calls?.[def.ref]?.signals)))
			return { manual: "Check forwarded signals after replacing." };
		return {};
	});
}

export function panelChoices(catalogue: Catalogue, doc: Fields, replacement: Fields, call: Fields) {
	const handlers = Array.isArray(doc.watch) ? doc.watch : [];
	const parent = expandedSteps(doc, catalogue, record(handlers.find(h => record(h).event === "ao.reviewBatch")))
		+ expandedSteps(replacement, catalogue, call);
	return workflowChoices(catalogue.definitions, def => {
		const meta = catalogue.calls?.[def.ref];
		if (!meta?.reviewers?.length && !meta?.panelIssue) return;
		if (def.ref === doc.id || meta.dependencies?.includes(String(doc.id))) return { blocked: "Recursive call. Choose another version." };
		if (meta.panelIssue) return { blocked: (meta.reviewers?.length ? "Wire this panel manually. " : "") + meta.panelIssue };
		return { blocked: expansionIssue(catalogue, def.ref, parent) };
	});
}

export function callProblem(def: Definition, catalogue: Catalogue, doc: Fields, scope: Scope, replacing?: Fields, assigned?: boolean) {
	const meta = catalogue.calls?.[def.ref];
	const child = callDocument(def);
	if (doc.id === def.ref || meta?.dependencies?.includes(String(doc.id))) return "Recursive call. Choose a different revision.";
	if (!child || (catalogue.calls && !meta)) return "This version could not compile. Publish a corrected revision.";
	if (scope.event && (meta?.reactive || child.watch)) return "A handler cannot start another watch. Call from the main flow.";
	if (meta?.lead && (scope.event || scope.lane === "parallel" || repeated(scope)))
		return "The lead needs a single main-flow assignment.";
	if (meta?.lead && (assigned ?? otherLead(doc, catalogue, replacing))) return "A lead is already assigned. Replace the existing assignment instead.";
	if (scope.event === "ao.reviewTarget" && !meta?.reviewers?.length)
		return meta?.panelIssue ?? "Choose a validated review panel.";
	return undefined;
}

export function signalProblem(doc: Fields, child: Fields, key: string, emitted?: string[]) {
	const signal = record(child.signals)[key];
	const declared = record(doc.signals)[key];
	if (!signal || !declared || (emitted && !emitted.includes(key))) return true;
	return !matchingTypes(child, signal, doc, declared);
}

function matchingTypes(child: Fields, from: Value, doc: Fields, to: Value) {
	// Ports require the same wrappers in both directions. Record names are
	// local to each document, including those used by nested fields.
	const checked = new Set<string>();
	function matches(from: Value, to: Value): boolean {
		if (typeof from !== "string" || typeof to !== "string") return sameRecord(from, to);
		const source = baseName(from), target = baseName(to);
		if (from.slice(source.length) !== to.slice(target.length)) return false;
		const fields = record(child.types)[source], expected = record(doc.types)[target];
		if (!isRecord(fields) || !isRecord(expected)) return from === to;
		const pair = source + ":" + target;
		if (checked.has(pair)) return true;
		checked.add(pair);
		return identityOf(record(child.validate)[source]) === identityOf(record(doc.validate)[target]) &&
			Object.keys(fields).length === Object.keys(expected).length &&
			Object.entries(fields).every(([k, type]) => Object.hasOwn(expected, k) && matches(type, expected[k]));
	}
	return matches(from, to);
}

export function actionOptions(catalogue: Catalogue, scope: Scope) {
	return catalogue.contracts.filter(c => c.kind === "action" &&
		(!c.event || (scope.event === c.event && !repeated(scope))));
}

// Suggest direct, unambiguous wires. Never substitute an optional input for
// required evidence or pick among competing results.
export function suggest(inputs: Fields, sources: Map<string, Source>, doc: Fields) {
	const result: Fields = {};
	for (const [key, type] of Object.entries(inputs)) {
		const matches = [...sources.values()].filter(s => fits(s, typeName(type), doc));
		const same = matches.find(s => s.ref === "$in." + key);
		if (same) result[key] = same.ref;
		else if (matches.length === 1 && !String(type).endsWith("?")) result[key] = matches[0].ref;
	}
	return result;
}

export function pinCall(step: Fields, def: Definition, scope: Scope, catalogue: Catalogue, doc: Fields, sources: Map<string, Source>) {
	const target = callDocument(def)!;
	const inputs = record(target.inputs);
	const next: Fields = { ...step, call: def.ref, with: { ...suggest(inputs, sources, doc), ...record(step.with) } };
	const reviewers = catalogue.calls?.[def.ref]?.reviewers;
	if (scope.event === "ao.reviewTarget" && reviewers) next.roster = reviewers;
	else delete next.roster;
	return next;
}

export function messageNode(graph: Graph, message: string, catalogue: Catalogue) {
	if (!message) return;
	const nodes = [...graph.nodes.values()];
	const calls = nodes.filter(n => n.kind === "call");
	const dependencies = (ref: string) => catalogue.calls?.[ref]?.dependencies ?? [];
	// Compiler paths are local to the named revision. A nested error can
	// otherwise point to an unrelated step at the same index in the caller.
	const ref = message.match(/([\w.-]+@\d+):/)?.[1];
	if (ref) {
		const call = calls.find(n => n.value.call === ref) ?? calls.find(n => dependencies(String(n.value.call)).includes(ref));
		if (call) return call;
	}
	const path = message.match(/\$[.\w-]+/)?.[0];
	if (path) return nodes.reverse().find(n => path === n.path || path.startsWith(n.path + "."));
	const role = message.match(/^([\w-]+):/)?.[1];
	if (!role) return;
	const local = nodes.find(n => n.kind === "agent" && n.value.agent === role);
	return local ?? calls.find(n => {
		const target = String(n.value.call);
		return [...new Set([target, ...dependencies(target)])].some(id => {
			const doc = callDocument(published(catalogue, id));
			const child = doc && workflowGraph(doc);
			return child && [...child.nodes.values()].some(step => step.value.agent === role);
		});
	});
}

export function wireIssues(graph: Graph, catalogue: Catalogue, doc: Fields, message: string) {
	for (const n of graph.nodes.values()) {
		const v = n.value;
		let inputs: Fields | undefined;
		if (n.kind === "call") {
			const def = published(catalogue, v.call);
			const problem = def ? callProblem(def, catalogue, doc, n.scope, v) :
				(v.call === doc.id ? "Recursive call. Choose a different revision." : "Missing " + v.call + ". Publish it here or replace the call.");
			if (problem) n.problems.push(problem);
			const child = callDocument(def);
			if (!child) continue;
			inputs = record(child.inputs);
			const meta = catalogue.calls?.[String(v.call)];
			if (Array.isArray(v.forward)) for (const key of v.forward.map(String)) {
				if (signalProblem(doc, child, key, meta?.signals)) n.problems.push("Check forwarded signal " + key);
			}
			const roster = catalogue.calls?.[String(v.call)]?.reviewers;
			if (v.roster && (n.scope.event !== "ao.reviewTarget" || JSON.stringify(v.roster) !== JSON.stringify(roster)))
				n.problems.push("Check reviewer order. Pin the panel again to use its declared order.");
		}
		if (n.kind === "if") {
			const eq = record(v.if).eq;
			if (Array.isArray(eq)) {
				const decision = n.available.find(step => step.human && "$" + step.id + ".choice" === eq[0]);
				if (Array.isArray(decision?.choices) && typeof eq[1] === "string" && !eq[1].startsWith("$") && !decision.choices.includes(eq[1]))
					n.problems.push("Choose an existing decision outcome.");
			}
			if (!n.children[0].nodes.length) n.problems.push("Add a step under Then.");
		}
		if (n.kind === "event" && !n.children[0].nodes.length) n.problems.push("Add a response to this trigger.");
		if (n.kind === "emit") {
			const type = record(doc.signals)[String(v.emit)];
			const guarded = catalogue.contracts.find(c => c.kind === "event" && c.barrier && c.result === type);
			if (!type) n.problems.push("Declare this signal in Workflow settings.");
			else if (guarded && (guarded.name !== n.scope.event || v.value !== "$event"))
				n.problems.push("Use the current event inside " + guarded.name + ".");
		}
		if (n.kind === "action") {
			const action = actionOptions(catalogue, n.scope).find(c => c.name === v.action);
			if (!action) n.problems.push("Choose an action for this trigger.");
			else if (action.event) {
				if ([...graph.nodes.values()].some(other => other !== n && other.value.action === v.action))
					n.problems.push("This event action is already used. Keep only one response with this action.");
				const trigger = catalogue.contracts.find(c => c.kind === "event" && c.name === action.event);
				for (const [key, type] of Object.entries(action.inputs ?? {})) {
					if (trigger?.result === type && record(v.with)[key] !== "$event")
						n.problems.push("Connect " + key + " to the current event.");
				}
			}
		}
		if (n.kind === "human") {
			const names = Array.isArray(v.choices) ? v.choices : [];
			if (!names.length || names.some(k => !validName(String(k))) || new Set(names).size !== names.length) n.problems.push("Give each choice a distinct name.");
			if (Array.isArray(v.requireNotes) && v.requireNotes.some(k => !names.includes(k))) n.problems.push("Required notes refer to a missing choice.");
		}
		if (n.kind === "repeat" && !(Number.isInteger(v.repeat) && Number(v.repeat) >= 1 && Number(v.repeat) <= 10)) n.problems.push("Use a limit from 1 to 10.");
		if (n.kind === "end" && isRecord(v.end)) inputs = record(doc.outputs);
		if (inputs) {
			const values = record(n.kind === "end" ? v.end : v.with);
			for (const key of Object.keys(values)) {
				if (!Object.hasOwn(inputs, key)) n.problems.push("Undeclared field " + key);
			}
			const sources = availableSources(n, doc, catalogue);
			for (const [name, type] of Object.entries(inputs)) {
				const source = sources.get(String(values[name]));
				if (!Object.hasOwn(values, name) && !String(type).endsWith("?")) n.problems.push("Missing " + name + " · " + type);
				if (source && !inconclusive(source.type) && !fits(source, typeName(type), doc))
					n.problems.push("Check " + name + " · " + source.type + " → " + type);
			}
		}
	}
	if (message) messageNode(graph, message, catalogue)?.problems.push(message);
	return graph;
}
