import { draftOutputs, presentationText } from "./workflow-outputs";
import { fieldFor } from "./workflow-diagnostics";
import { expressionName, missingInput, dataType, mismatch, versionName, operation } from "./workflow-language";
import { workflowChoices } from "./workflow-choices";
import type { Catalogue, Definition } from "./workflow-definitions";
import { record, references, workflowGraph, type Graph, type Scope } from "./workflow-graph";
import { agentFor, availableSources, baseName, consumers, fits, literalType, matchingTypes, typeName, validName, type Source } from "./workflow-ports";
import { isRecord, projection, type Fields, type Value } from "./workflow-session";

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
			return child ? [{ owner: child, fields: record(child.outputs), members: undefined }] : [];
		}
		const result = availableSources({ available: [...available, value] }, doc, catalogue).get("$" + value.id);
		if (!result || inconclusive(result.type)) return [];
		// Calls always return a record, never a scalar, optional or list.
		const fields = result.type === baseName(result.type) ? result.fields : undefined;
		return [{ owner: result.owner ?? doc, fields, members: result.members }];
	});
}

function matchingOutputs(child: Fields, offered: Fields, owner: Fields, fields: Fields, members?: Source["members"]) {
	return Object.keys(offered).length === Object.keys(fields).length &&
		Object.entries(fields).every(([key, type]) => Object.hasOwn(offered, key) &&
			(inconclusive(type) || matchingTypes(child, offered[key], owner, type, undefined, members?.get(key))));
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
	const assigned = otherLead(doc, catalogue, step);
	const required = reviewSources(doc, scope, catalogue, graph);
	const binding = suggestedBinding(sources, doc, required);
	return workflowChoices(catalogue.definitions, def => {
		const blocked = callProblem(def, catalogue, doc, scope, step, assigned) || expansionIssue(catalogue, def.ref, parent, weight);
		if (blocked) return { blocked };
		const child = callDocument(def)!;
		const offered = record(child.outputs);
		if (siblings.some(({ owner, fields, members }) => !fields || !matchingOutputs(child, offered, owner, fields, members)))
			return { manual: "Match the complete result of the other parallel branches before joining." };
		const inputs = record(child.inputs);
		const missing = Object.entries(inputs).filter(([key, type]) => {
			const name = typeName(type);
			const arg = args[key];
			const bound = typeof arg === "string" && sources.get(arg);
			if (required && Object.hasOwn(required, key) && Object.hasOwn(args, key) &&
				(!bound || !producerMatches(bound, required[key]))) return true;
			if (bound) return !inconclusive(bound.type) && !fits(bound, name, doc, child);
			if (Object.hasOwn(args, key)) {
				const literal = literalType(arg);
				return literal !== undefined && literal !== name.replace(/\?$/, "");
			}
			return !name.endsWith("?") && !binding(key, name, child);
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
		if (def.inspectionIssue && record(callDocument(def)?.outputs).report)
			return { blocked: "Could not validate · " + def.inspectionIssue };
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

export function actionOptions(catalogue: Catalogue, scope: Scope) {
	return catalogue.contracts.filter(c => c.kind === "action" &&
		(!c.event || (scope.event === c.event && !repeated(scope))));
}

export function reviewSources(doc: Fields, scope: Scope, catalogue: Catalogue, graph?: Graph): Record<string, string> | undefined {
	if (scope.event !== "ao.reviewTarget") return;
	// The lead and the handler have separate lexical scopes, even for identical step IDs.
	const workflow = graph ?? workflowGraph(doc);
	const leads = workflow && [...workflow.nodes.values()].filter(n => n.value.agent === "task.lead" && !n.scope.event);
	const lead = leads?.[0];
	const sources = lead && availableSources(lead, doc, catalogue);
	const ports = record(lead?.value.with);
	const input = (key: string, fallback: string) => {
		if (!leads || leads.length > 1) return "unverified";
		if (!Object.hasOwn(ports, key)) return "$in." + fallback;
		const value = ports[key];
		return (typeof value === "string" && sources?.get(value)?.inputRef) || "unverified";
	};
	return { pr: "ao.reserveReview", spec: input("plan", "plan"), prompt: input("brief", "prompt"), files: input("files", "files") };
}

export function actionSources(action?: Catalogue["contracts"][number], event?: Catalogue["contracts"][number]) {
	const required = { ...action?.producers };
	for (const [key, type] of Object.entries(action?.inputs ?? {})) {
		if (event && type === event.result) required[key] = "event";
	}
	return required;
}

export function producerMatches(item: Source, required: string) {
	if (required.startsWith("$")) return item.ref === required || item.inputRef === required;
	if (required === "call") return !!item.producer?.call && item.ref === "$" + item.producer.id + ".report";
	if (required === "event") return item.ref === "$event";
	return item.producer?.action === required && item.ref === "$" + item.producer.id;
}

function suggestedBinding(sources: Map<string, Source>, doc: Fields, required?: Record<string, string>) {
	const unique = new Map<string, string | undefined>();
	return (key: string, type: string, target: Fields) => {
		if (required && Object.hasOwn(required, key)) {
			// Prefer the original input when several references forward that same value.
			const direct = sources.get(required[key]);
			if (direct && fits(direct, type, doc, target)) return direct.ref;
			const matches = [...sources.values()].filter(s => producerMatches(s, required[key]) && fits(s, type, doc, target));
			return matches.length === 1 ? matches[0].ref : undefined;
		}
		const named = sources.get("$in." + key);
		if (named && fits(named, type, doc, target)) return named.ref;
		if (type.endsWith("?")) return undefined;
		// Only built-in types have the same meaning across every version.
		const shared = !Object.hasOwn(record(target.types), baseName(type));
		if (shared && unique.has(type)) return unique.get(type);
		let ref: string | undefined;
		for (const source of sources.values()) {
			if (!fits(source, type, doc, target)) continue;
			if (ref !== undefined) {
				ref = undefined;
				break;
			}
			ref = source.ref;
		}
		if (shared) unique.set(type, ref);
		return ref;
	};
}

export function suggest(inputs: Fields, sources: Map<string, Source>, doc: Fields, target = doc, required?: Record<string, string>) {
	const result: Fields = {};
	const binding = suggestedBinding(sources, doc, required);
	for (const [key, type] of Object.entries(inputs)) {
		const ref = binding(key, typeName(type), target);
		if (ref) result[key] = ref;
	}
	return result;
}

export function pinCall(step: Fields, def: Definition, scope: Scope, catalogue: Catalogue, doc: Fields, sources: Map<string, Source>) {
	const target = callDocument(def)!;
	const inputs = record(target.inputs);
	const next: Fields = { ...step, call: def.ref, with: { ...suggest(inputs, sources, doc, target, reviewSources(doc, scope, catalogue)), ...record(step.with) } };
	const reviewers = catalogue.calls?.[def.ref]?.reviewers;
	if (scope.event === "ao.reviewTarget" && reviewers) next.roster = reviewers;
	else delete next.roster;
	return next;
}

export function wireIssues(graph: Graph, catalogue: Catalogue, doc: Fields) {
	const presentation = presentationText(draftOutputs(doc, catalogue, graph));
	for (const n of graph.nodes.values()) {
		const v = n.value;
		if (presentation && n.kind === "end" && isRecord(v.end)) n.detail = presentation;
		const problemAt = (message: string, field?: string) => {
			n.problems.push(message);
			n.repairs.push({ message, field });
		};
		let inputs: Fields | undefined;
		let inputOwner = doc;
		if (n.kind === "unknown" || !n.scope.editable || n.children.some(c => !c.editable)) {
			n.repairs.push({ message: "Check this unsupported step in YAML.", yaml: true });
		}
		if (n.kind === "agent" && v.agent === "task.lead") {
			n.detail = "Use the task lead";
			inputs = catalogue.contracts.find(c => c.kind === "agent" && c.name === "task.lead")?.inputs;
		}
		if (n.kind === "agent" && v.agent !== "task.lead") {
			const name = String(v.agent);
			const role = agentFor(name, doc, catalogue, v.returns);
			const link = record(record(doc.agents)[name]).template;
			if (!role.settings) problemAt(link ? n.title + " needs an available template version." : "Choose an agent for " + n.title + ".", "Agent");
			else {
				if (link) inputOwner = role.settings;
				inputs = link ? record(role.settings.inputs) : role.inputs;
				n.detail = link ? versionName(String(link), catalogue, true) : name + " · Independent agent";
				if (role.result && role.result !== v.returns) problemAt(n.title + " should return " + dataType(role.result) + ".", "Match agent result");
				if (role.missing.length) problemAt("Check the fields and validation rules for " + role.missing.join(", ") + ".", "Agent");
			}
		}
		if (n.kind === "call") {
			const def = published(catalogue, v.call);
			const problem = def ? callProblem(def, catalogue, doc, n.scope, v) :
				(v.call === doc.id ? "Recursive call. Choose a different revision." : "Missing " + v.call + ". Publish it here or replace the call.");
			if (problem) problemAt(problem, "Workflow version");
			if (def) n.detail = versionName(def.ref, catalogue);
			const child = callDocument(def);
			if (!child) continue;
			inputs = record(child.inputs);
			inputOwner = child;
			const meta = catalogue.calls?.[String(v.call)];
			if (Array.isArray(v.forward)) for (const key of v.forward.map(String)) {
				if (signalProblem(doc, child, key, meta?.signals)) n.problems.push("Check the update passed on for " + key);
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
					problemAt("Choose an existing decision outcome.", "Decision choice");
			}
			if (!n.children[0].nodes.length) n.problems.push("Add a step under Then.");
		}
		if (n.kind === "event" && !n.children[0].nodes.length) n.problems.push("Add a response to this trigger.");
		if (n.kind === "emit") {
			const type = record(doc.signals)[String(v.emit)];
			const guarded = catalogue.contracts.find(c => c.kind === "event" && c.barrier && c.result === type);
			if (!type) n.problems.push("Declare this signal in Workflow settings.");
			else if (guarded && (guarded.name !== n.scope.event || v.value !== "$event"))
				n.problems.push("Use the verified event · " + operation(guarded.name) + ".");
		}
		if (n.kind === "action") {
			const action = actionOptions(catalogue, n.scope).find(c => c.name === v.action);
			inputs = action?.inputs;
			if (!action) n.problems.push("Choose an action for this trigger.");
			else if (action.event) {
				if ([...graph.nodes.values()].some(other => other !== n && other.value.action === v.action))
					n.problems.push("This event action is already used. Keep only one response with this action.");
				const trigger = catalogue.contracts.find(c => c.kind === "event" && c.name === action.event);
				for (const [key, type] of Object.entries(action.inputs ?? {})) {
					if (trigger?.result === type && record(v.with)[key] !== "$event")
						problemAt("Connect " + key + " to the current event.", "Bind " + key);
				}
			}
		}
		if (n.kind === "human") {
			const names = Array.isArray(v.choices) ? v.choices : [];
			if (!names.length || names.some(k => !validName(String(k))) || new Set(names).size !== names.length) problemAt("Give each choice a distinct name.", "Choice " +
				(1 + Math.max(0, names.findIndex((k, i) => !validName(String(k)) || names.indexOf(k) !== i))));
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
				const ref = values[name];
				const source = sources.get(String(ref));
				if (!source && typeof ref === "string" && /^\$[a-zA-Z]/.test(ref) &&
					n.available.some(step => step.call && ref.startsWith("$" + step.id + ".")))
					problemAt(expressionName(ref) + " is unavailable. Choose an output for " + name + ".", "Bind " + name);
				if (!Object.hasOwn(values, name) && !String(type).endsWith("?")) {
					const message = missingInput(n, name, typeName(type));
					if (!n.problems.includes(message)) problemAt(message, "Bind " + name);
					else n.repairs.push({ message, field: "Bind " + name });
				}
				if (source && !inconclusive(source.type) && !fits(source, typeName(type), doc, inputOwner))
					problemAt(mismatch(source.type, typeName(type), source.ref === "$in.prompt" ? "The task description" : source.title), "Bind " + name);
			}
		}
		for (const message of n.problems) {
			if (!n.repairs.some(r => r.message === message)) n.repairs.push({ message, field: ["parallel", "unknown", "end", "transform"].includes(n.kind) ? undefined : fieldFor(n.kind) });
		}
	}
	return graph;
}
