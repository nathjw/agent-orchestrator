import type { Catalogue } from "./workflow-definitions";
import { agentSettings, agentNames, agentFor } from "./workflow-ports";
import { isRecord, type Fields, type Value } from "./workflow-session";
import { record, type Graph, type Scope, type FlowNode } from "./workflow-graph";

export const templates = {
	Agent: {
		id: "reader",
		agent: "specification-writer",
		session: "fresh",
		prompt: "Write the plan.",
		with: { brief: "$in.prompt", files: "$in.files", changes: "" },
		returns: "Artifact",
	},
	Action: { action: "ao.sendCI", with: { failure: "$event" } },
	Call: { id: "build", call: "ao.implementation@1", with: { prompt: "$in.prompt", files: "$in.files" } },
	Parallel: { id: "reports", parallel: [], join: "all" },
	Transform: { id: "data", transform: {} },
	Condition: { if: "$ctx.assign", then: [], else: [] },
	Wait: { id: "closed", wait: "ao.taskCompleted" },
	Decision: {
		id: "decision",
		human: "Approve this version?",
		with: { candidate: "" },
		choices: ["approve", "revise", "reject"],
		requireNotes: ["revise"],
	},
	Repeat: { repeat: 3, initial: {}, steps: [], next: {} },
	Emit: { emit: "ready", value: "$event" },
	End: { end: {} },
} satisfies Record<string, Fields>;

export type StepKind = keyof typeof templates;
export type GraphEdit = { doc: Fields; selection: string };

function rewrite(doc: Fields, scope: Scope, rows: Value[]): Fields {
	const parent = scope.parent;
	const owner = { ...(parent?.value ?? doc), [scope.lane]: rows };
	if (!rows.length && (scope.lane === "else" || scope.lane === "watch")) delete owner[scope.lane];
	if (!parent) return owner;
	return replaceNode(doc, parent, owner);
}
export function replaceNode(doc: Fields, node: FlowNode, value: Fields): Fields {
	const rows = node.scope.rows.slice();
	rows[node.index] = value;
	return rewrite(doc, node.scope, rows);
}

// Use one allocator across the whole document, including nested branches.
// Anonymous operations stay anonymous, even in the history stack.
function allocator(graph: Graph) {
	const used = new Set([...Array.from(graph.nodes.values(), n => n.value.id), "in", "ctx", "event", "state", "value"]);
	return (base: string) => {
		const prefix = /^[a-zA-Z][\w-]*$/.test(base) ? base.slice(0, 70) : "step";
		let id = prefix;
		for (let i = 2; used.has(id); i++) id = prefix + i;
		used.add(id);
		return id;
	};
}

function mayEnd(scope: Scope): boolean {
	if (scope.event !== undefined) return false;
	const parent = scope.parent;
	if (parent?.kind !== "if") return true;
	// Closing the second arm must not strand an existing continuation.
	return !parent.children.some(child => child !== scope && child.nodes.at(-1)?.terminal) ||
		(parent.index === parent.scope.nodes.length - 1 && mayEnd(parent.scope));
}

export function insertKinds(scope: Scope, index: number) {
	if (!scope.editable || scope.lane === "parallel" || scope.lane === "watch" ||
		index < 0 || index > scope.rows.length || scope.nodes.slice(0, index).some(n => n.terminal)) return [];
	return (Object.keys(templates) as StepKind[]).filter(kind =>
		(kind !== "End" || (index === scope.rows.length && mayEnd(scope))));
}

function insert(doc: Fields, scope: Scope, index: number, value: Fields): GraphEdit {
	const rows = scope.rows.slice();
	rows.splice(index, 0, value);
	return { doc: rewrite(doc, scope, rows), selection: scope.path + "." + index };
}

export function addHandler(doc: Fields, graph: Graph, event: string) {
	if (!graph.watch.editable) return;
	return insert(doc, graph.watch, graph.watch.rows.length, {
		id: allocator(graph)(event.replace(/^ao\./, "")), event, steps: [],
	});
}

export function insertCall(doc: Fields, graph: Graph, scope: Scope, index: number, value: Fields) {
	if (!insertKinds(scope, index).includes("Call")) return;
	return insert(doc, scope, index, { ...value, id: allocator(graph)("call") });
}

// Declare a new starter explicitly. An existing local name can have an unrelated contract.
function starter(doc: Fields) {
	const agents = record(doc.agents);
	let agent: string = templates.Agent.agent;
	for (let i = 2; Object.hasOwn(agents, agent); i++) agent = templates.Agent.agent + i;
	return { doc: { ...doc, agents: { ...agents, [agent]: { template: "ao.specification-writer@1" } } }, agent };
}

export function insertStep(doc: Fields, graph: Graph, scope: Scope, index: number, kind: StepKind) {
	if (!insertKinds(scope, index).includes(kind)) return;
	const allocate = allocator(graph);
	const value: Fields = structuredClone(templates[kind]);
	if (typeof value.id === "string") value.id = allocate(value.id);
	if (kind === "Agent" || kind === "Parallel") {
		const start = starter(doc);
		doc = start.doc;
		if (kind === "Agent") value.agent = start.agent;
		else value.parallel = [1, 2].map(() => ({ ...templates.Agent, agent: start.agent, id: allocate("reader") }));
	}
	if (kind === "Condition") {
		delete value.else;
		const human = scope.nodes.slice(0, index).findLast(n => n.kind === "human")?.value;
		if (human && Array.isArray(human.choices) && human.choices.length)
			value.if = { eq: ["$" + human.id + ".choice", human.choices[0]] };
	}
	if (kind === "Decision") {
		const candidates = Object.keys(graph.inputs).filter(key => graph.inputs[key] === "Artifact");
		const [candidate] = candidates;
		const prior = scope.nodes.slice(0, index).findLast(n => n.value.returns === "Artifact");
		if (prior) value.with = { candidate: "$" + prior.value.id };
		else if (candidates.length === 1) value.with = { candidate: "$in." + candidate };
	}
	if (kind === "Emit" && !scope.event) value.value = "";
	if (kind === "Action") return insert(doc, scope, index, { action: "", with: {} });
	return insert(doc, scope, index, value);
}

export function canDuplicate(node: FlowNode) {
	return node.scope.lane === "parallel" && node.scope.rows.length < 8 && typeof node.value.id === "string" &&
		["agent", "call", "transform", "wait", "human", "parallel"].includes(node.kind) && node.value.session !== "lead";
}

export function addBranch(doc: Fields, graph: Graph, scope: Scope, source?: FlowNode, index = scope.rows.length) {
	if (!scope.editable || scope.lane !== "parallel" || scope.rows.length >= 8 ||
		(source ? source.scope !== scope || !canDuplicate(source) : scope.rows.length > 0)) return;
	const allocate = allocator(graph);
	function clone(value: Fields): Fields {
		const copy: Fields = { ...value, id: allocate(String(value.id)) };
		if (Array.isArray(value.parallel)) copy.parallel = value.parallel.map(v => isRecord(v) ? clone(v) : v);
		return copy;
	}
	if (source) return insert(doc, scope, index, clone(source.value));
	const start = starter(doc);
	return insert(start.doc, scope, index, clone({ ...templates.Agent, agent: start.agent }));
}

// Offer unused local agents when their declared inputs can be wired
// directly. Other contracts can be configured from a duplicate.
export function branchRoles(doc: Fields, graph: Graph, scope: Scope, catalogue?: Catalogue) {
	const roles = new Map<string, Fields>();
	const result = scope.nodes[0]?.value.returns;
	if (!scope.editable || scope.lane !== "parallel" || scope.nodes.length >= 8 || typeof result !== "string") return roles;
	for (const [name, declaration] of Object.entries(record(doc.agents))) {
		const resolved: ReturnType<typeof agentFor> | undefined = catalogue && agentFor(name, doc, catalogue, result);
		const value: Value = resolved ? { inputs: resolved.inputs, returns: resolved.result ?? "" } : declaration;
		if (!isRecord(value) || !isRecord(value.inputs) || value.returns !== result ||
			scope.nodes.some(n => n.value.agent === name)) continue;
		const bindings: Fields = {};
		let complete = true;
		for (const [key, type] of Object.entries(value.inputs)) {
			const port = key === "brief" ? "prompt" : key;
			if (graph.inputs[port] === type) bindings[key] = "$in." + port;
			else if (!String(type).endsWith("?")) complete = false;
		}
		if (!complete) continue;
		roles.set(name, {
			id: allocator(graph)(name), agent: name, session: "fresh",
			prompt: "Follow the assigned agent instructions and return the declared result.", with: bindings, returns: result,
		});
	}
	return roles;
}

export function addRoleBranch(doc: Fields, graph: Graph, scope: Scope, name: string, catalogue?: Catalogue) {
	const value = branchRoles(doc, graph, scope, catalogue).get(name);
	return value ? insert(doc, scope, scope.rows.length, value) : undefined;
}

export function canMove(node: FlowNode, target?: FlowNode) {
	if (!target || node.scope !== target.scope || node === target || node.terminal) return false;
	const { nodes } = node.scope;
	return !nodes.slice(Math.min(node.index, target.index), Math.max(node.index, target.index) + 1).some(n => n.terminal);
}
export function moveNode(doc: Fields, node: FlowNode, target: FlowNode): GraphEdit | undefined {
	if (!canMove(node, target)) return;
	const rows = node.scope.rows.slice();
	rows.splice(target.index, 0, ...rows.splice(node.index, 1));
	return { doc: rewrite(doc, node.scope, rows), selection: target.path };
}

export function removeNode(doc: Fields, node: FlowNode): GraphEdit | undefined {
	const { scope, index } = node;
	if (scope.lane === "parallel" && scope.rows.length === 1) return;
	const rows = scope.rows.filter((_, i) => i !== index);
	return {
		doc: rewrite(doc, scope, rows),
		selection: rows.length ? scope.path + "." + Math.min(index, rows.length - 1) : scope.parent?.path ?? "$",
	};
}

// A reviewer shortcut is available only on a panel with a declared PR
// comparison and review result. Reuse its assignment and ordered join.
export function performanceBranch(doc: Fields, graph: Graph, scope: Scope, catalogue: Catalogue) {
	const source = scope.nodes.find(n => (n.value.session === "fresh" || n.value.session === "reuse") && n.value.returns === "ReviewResult" &&
		record(n.value.with).pr === "$in.pr");
	const role = "performance-reviewer";
	if (!source || !canDuplicate(source) || !isRecord(record(doc.types).ReviewResult) ||
		!graph.inputs.pr || reservedAgentNames(doc).has(role)) return;
	const settings = agentSettings(String(source.value.agent), doc, catalogue);
	if (!settings || !settings.harness || !settings.model || !settings.effort) return;
	const { harness, model, effort } = settings;
	const declaration = {
		harness, model, effort, instructions: "Inspect the assigned commits for performance regressions.",
		inputs: { pr: graph.inputs.pr }, returns: source.value.returns,
	};
	return insert({ ...doc, agents: { ...record(doc.agents), [role]: declaration } }, scope, scope.rows.length, {
		id: allocator(graph)("performance"), agent: role, session: "fresh", with: { pr: "$in.pr" },
		prompt: "Identify avoidable work and cite the affected lines.", returns: declaration.returns,
	});
}

const stepLists = ["steps", "watch", "parallel", "then", "else"];

// A new declaration must not silently bind another step in an incomplete draft.
// Keep unresolved references out of the list of selectable agents.
export function reservedAgentNames(doc: Fields) {
	const names = agentNames(doc);
	function visit(step: Fields) {
		if (typeof step.agent === "string") names.add(step.agent);
		for (const key of stepLists) {
			const rows = step[key];
			if (Array.isArray(rows)) for (const row of rows) if (isRecord(row)) visit(row);
		}
	}
	visit(doc);
	return names;
}

function updateAgentSteps(doc: Fields, name: string, patch: Fields) {
	function visit(step: Fields) {
		const next = { ...step };
		if (step.agent === name) Object.assign(next, patch);
		for (const key of stepLists) {
			const rows = step[key];
			if (Array.isArray(rows)) next[key] = rows.map(v => isRecord(v) ? visit(v) : v);
		}
		return next;
	}
	return visit(doc);
}

export function renameAgent(doc: Fields, name: string, next: string) {
	const agents = { ...record(doc.agents) };
	if (!Object.hasOwn(agents, name) || reservedAgentNames(doc).has(next) || name === "task.lead") return doc;
	agents[next] = agents[name];
	delete agents[name];
	return { ...updateAgentSteps(doc, name, { agent: next }), agents };
}

export function changeRoleResult(doc: Fields, name: string, returns: Value) {
	const roles = record(doc.agents);
	return { ...updateAgentSteps(doc, name, { returns }), agents: { ...roles, [name]: { ...record(roles[name]), returns } } };
}
