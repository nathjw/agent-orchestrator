import { missingInput, dataType, expressionName, label, operation, versionName } from "./workflow-language";
export { label } from "./workflow-language";
import type { Catalogue } from "./workflow-definitions";
import { inputType, projection, isRecord, type Fields, type Value } from "./workflow-session";

// Paths are opaque selection keys shared with the source editor. Navigation,
// scope and ordering come from walking the projection, never from decoding a key.
export const operations = ["agent", "action", "call", "parallel", "transform", "if", "wait", "human", "repeat", "emit", "end", "event"] as const;
export type Kind = typeof operations[number] | "unknown";
export type Lane = "steps" | "parallel" | "then" | "else" | "watch";
export type Scope = {
	path: string;
	lane: Lane;
	parent?: FlowNode;
	rows: Value[];
	inherited: Fields[];
	nodes: FlowNode[];
	event?: string;
	editable: boolean;
};
export type FlowNode = {
	path: string;
	index: number;
	scope: Scope;
	value: Fields;
	kind: Kind;
	title: string;
	detail: string;
	sources: string[];
	bindings: { name: string; source: Value; type?: Value }[];
	available: Fields[];
	children: Scope[];
	terminal: boolean;
	problems: string[];
	repairs: { message: string; section?: string; field?: string; agent?: string; yaml?: boolean }[];
};
export type Edge = {
	from: string;
	to: string;
	meaning: "next" | "split" | "join" | "then" | "else" | "body" | "handler";
};

export function record(value?: Value): Fields {
	return isRecord(value) ? value : {};
}
function describe(v: Fields, kind: Kind, doc: Fields) {
	const id = typeof v.id === "string" ? label(v.id) : "";
	const outputs = Object.keys(record(v.end));
	const types = outputs.map(k => record(doc.outputs)[k] || record(v.end)[k]);
	const expression = (v: Value) => isRecord(v) && Array.isArray(v.eq) &&
		typeof v.eq[0] === "string" && v.eq[0].endsWith(".choice")
		? label(v.eq[0].slice(1, -7)) + " is " + String(v.eq[1]) : expressionName(v);
	switch (kind) {
		case "agent": return [id || label(String(v.agent)), String(v.agent)];
		case "call": return [id || "Use another workflow", versionName(String(v.call))];
		case "parallel": return [id || "Branches", v.join === "all" ? "Results stay in the order shown" : "Check join"];
		case "if": return ["Condition", expression(v.if)];
		case "repeat": return ["Repeat up to " + v.repeat + " times", "Continue after the last attempt"];
		case "end": return [typeof v.end === "string" ? v.end === "exhausted" ? "End after the last attempt" : "End · " + v.end : "Finish with these results", types.map(t => dataType(t)).join(" · ") || "End workflow"];
		case "human": return [String(v.human) || "Human decision", "Human decision · " + [v.choices].flat().join(" / ")];
		case "wait": return ["Wait for " + operation(String(v.wait)), id || "Event"];
		case "emit": return ["Send update · " + v.emit, expression(v.value)];
		case "action": return [operation(String(v.action)) || "Choose action", Object.entries(record(v.with)).map(([k, source]) => label(k) + " ← " + expression(source)).join(" · ") || "Action"];
		case "event": return v.event ? [operation(String(v.event)), "When this happens"] : ["Incomplete handler · " + id, "Choose a trigger"];
		case "transform": return [id || "Prepare values", Object.values(record(v.transform)).map(expressionName).join(" · ") || "Prepare values"];
		default: return [id || "Incomplete step", "Check fields in YAML"];
	}
}

export function references(value?: Value): string[] {
	if (Array.isArray(value)) return value.flatMap(references);
	if (isRecord(value)) return Object.values(value).flatMap(references);
	return typeof value === "string" && /^\$[a-zA-Z]/.test(value) ? [value] : [];
}
function check(source: string, doc: Fields, available: Fields[], event?: string) {
	const [root, field] = source.slice(1).replaceAll("[]", "").split(".");
	if (root === "in") return !field || Object.hasOwn(record(doc.inputs), field);
	if (root === "ctx") return true;
	if (root === "event") return !!event;
	if (root === "state") {
		const enclosing = available.findLast(step => isRecord(step.initial));
		return !!enclosing && (!field || Object.hasOwn(record(enclosing.initial), field));
	}
	const step = available.find(item => !item.event && item.id === root);
	return !!step && (!field || !isRecord(step.transform) || Object.hasOwn(step.transform, field));
}

// Draft imports can be much larger than compiled workflows. Reserve space
// for each complete list before building nodes, binding snapshots or edges.
// Allow a handler per step on top of the engine's 128-step work limit.
export const visualNodeLimit = 256;

export function workflowGraph(doc: Fields, contracts: Catalogue["contracts"] = [], templates?: Catalogue["templates"]) {
	const ports = new Map<string, Fields>(contracts.filter(c => c.kind !== "agent" || c.name === "task.lead")
		.map(c => [c.name, c.inputs ?? {}]));
	for (const [key, raw] of Object.entries(record(doc.agents))) {
		const agent = record(raw);
		const linked = templates?.find(t => t.published && t.ref === agent.template);
		ports.set(key, record(linked ? projection(linked.source)?.inputs : agent.inputs));
	}
	let remaining = visualNodeLimit;
	const nodes = new Map<string, FlowNode>();
	const scopes = new Map<string, Scope>();
	const edges: Edge[] = [];
	function visit(lane: Lane, inherited: Fields[], parent?: FlowNode): Scope {
		const owner = parent?.value ?? doc;
		const list = owner[lane];
		const path = (parent?.path ?? "$") + "." + lane;
		const scope: Scope = {
			path, lane, parent, inherited: inherited.slice(), rows: Array.isArray(list) ? list : [], nodes: [],
			event: parent?.kind === "event" ? String(owner.event ?? "") : parent?.scope.event,
			editable: list === undefined || Array.isArray(list),
		};
		remaining -= scope.rows.length;
		if (remaining < 0) return scope;
		scopes.set(path, scope);
		const available = inherited.slice();
		for (const [index, row] of scope.rows.entries()) {
			const value = record(row);
			// A draft handler can lose its trigger while its response is still editable.
			const kind = lane === "watch" ? "event" : operations.find(key => Object.hasOwn(value, key)) ?? "unknown";
			const [title, detail] = describe(value, kind, doc);
			const sources = [...new Set(["with", "transform", "end", "initial", "if", "value"].flatMap(k => references(value[k])))];
			const problems: string[] = [];
			const repairs: FlowNode["repairs"] = [];
			for (const source of sources.filter(s => !check(s, doc, available, scope.event))) {
				const section = ["with", "transform", "end", "initial"].find(k => references(value[k]).includes(source));
				const name = section && Object.keys(record(value[section])).find(k => references(record(value[section])[k]).includes(source));
				const message = expressionName(source) + " is unavailable. Choose an earlier value.";
				problems.push(message);
				repairs.push({ message, section: section === "initial" ? section : undefined, field: name ? "Bind " + name : kind === "if" ? "Bind condition" : undefined });
			}
			if (lane === "watch" && !value.event) problems.push("Choose a trigger for this handler.");
			if (lane === "parallel" && value.returns === "ReviewResult" && scope.nodes.some(other => other.value.agent === value.agent))
				problems.push("Choose a distinct agent before using this panel for automatic review");
			const expected = ports.get(String(value.agent ?? value.action)) ?? {};
			const supplied = record(value.with);
			const bindings = Object.entries(supplied).map(([name, source]) => ({ name, source, type: expected[name] }));
			for (const [key, type] of Object.entries(expected)) {
				if (!Object.hasOwn(supplied, key) && !String(type).endsWith("?")) problems.push(missingInput({ kind, title }, key, String(type)));
			}
			const node: FlowNode = {
				path: path + "." + index, index, scope, value, kind, title, detail, sources, bindings,
				children: [], available: available.slice(), terminal: kind === "end", problems, repairs,
			};
			nodes.set(node.path, node);
			const prev = scope.nodes.at(-1);
			if (lane === "parallel") {
				edges.push({ from: parent!.path, to: node.path, meaning: "split" },
					{ from: node.path, to: parent!.path + ".join", meaning: "join" });
			} else if (lane !== "watch") {
				if (prev?.terminal) problems.push("Unreachable after " + prev.title);
				else edges.push({
					from: prev ? prev.path + (prev.kind === "parallel" ? ".join" : "") : parent?.path ?? "$.inputs",
					to: node.path,
					meaning: prev || !parent ? "next" : lane === "then" || lane === "else" ? lane : parent.kind === "event" ? "handler" : "body",
				});
			}
			scope.nodes.push(node);
			if (kind === "parallel") {
				node.children.push(visit("parallel", available, node));
				if (value.join !== "all") problems.push("Wait for every branch before continuing.");
				if (!node.children[0].rows.length) problems.push("Add a branch");
			} else if (kind === "if") {
				node.children.push(visit("then", available, node), visit("else", available, node));
				node.terminal = node.children.every(child => child.nodes.at(-1)?.terminal);
			} else if (kind === "repeat" || kind === "event") {
				const body = visit("steps", [...available, value], node);
				node.children.push(body);
				const local = [...available, value, ...body.nodes.map(n => n.value)];
				for (const [key, update] of Object.entries(record(value.next))) {
					for (const ref of references(update)) {
						if (check(ref, doc, local, scope.event)) continue;
						const message = "Choose an available value for the next iteration · " + expressionName(ref);
						problems.push(message);
						repairs.push({ message, section: "next", field: "Bind " + key });
					}
				}
			}
			if (lane !== "parallel" && lane !== "watch" && value.id) available.push(value);
		}
		return scope;
	}
	const main = visit("steps", []);
	const watch = visit("watch", []);
	if (remaining < 0) return undefined;
	return { inputs: Object.fromEntries(Object.entries(record(doc.inputs)).map(([key, value]) => [key, inputType(value)])), outputs: record(doc.outputs), main, watch, nodes, scopes, edges };
}
export type Graph = NonNullable<ReturnType<typeof workflowGraph>>;

export function visibleScope(graph: Graph, selection: string): Scope {
	const selected = graph.nodes.get(selection);
	let scope = selected?.kind === "event" ? selected.children[0] : selected?.scope ?? graph.scopes.get(selection);
	if (scope?.lane === "parallel" && scope.parent?.scope.lane !== "parallel") scope = scope.parent?.scope;
	return scope && scope !== graph.watch ? scope : graph.main;
}
