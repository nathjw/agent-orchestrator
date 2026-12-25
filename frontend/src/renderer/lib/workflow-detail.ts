import { assignAgent } from "./agent-templates";
import { familyOf, newWorkflow, nextVersion, projectRef, versionOf, workflowName, type Catalogue, type Definition } from "./workflow-definitions";
import { replaceNode, reservedAgentNames } from "./workflow-edits";
import { record, workflowGraph, type FlowNode } from "./workflow-graph";
import { editFields, openSession, projection, type Fields } from "./workflow-session";

export function history<T extends { ref: string; published: boolean }>(items: T[], ref: string) {
	return items.filter(item => item.published && versionOf(item.ref) && familyOf(item.ref) === familyOf(ref))
		.sort((a, b) => versionOf(b.ref) - versionOf(a.ref));
}

export function inspect(def: Definition) {
	const doc = projection(def.document ?? def.source);
	if (doc?.id !== def.ref || !Array.isArray(doc.steps)) return;
	const graph = workflowGraph(doc);
	if (!graph) return;
	const nodes = [...graph.nodes.values()];
	const calls = nodes.filter(n => n.kind === "call" && typeof n.value.call === "string");
	const agents = Object.entries(record(doc.agents)).map(([alias, value]) => ({
		alias, template: record(value).template,
		steps: nodes.filter(n => n.kind === "agent" && n.value.agent === alias),
	}));
	return { def, doc, graph, nodes, calls, agents };
}
export type Owner = NonNullable<ReturnType<typeof inspect>>;
export type Site = { owner: Owner; node: FlowNode };
export const title = (def: Definition) => workflowName(def.ref, def) + " v" + versionOf(def.ref);

// Index each saved owner once. Keep distinct call sites even when two
// bindings point at the same revision. Never resolve a call to a draft.
export function indexWorkflows(catalogue: Catalogue) {
	const published = new Map<string, Owner>();
	const parents = new Map<string, Site[]>();
	const incomplete: string[] = [];
	for (const def of catalogue.definitions) {
		const owner = inspect(def);
		if (!owner || owner.nodes.some(n => n.kind === "unknown") || (def.published && !catalogue.calls?.[def.ref]))
			incomplete.push(def.ref);
		if (!owner) continue;
		if (def.published) published.set(def.ref, owner);
		for (const node of owner.calls) {
			const ref = String(node.value.call);
			const list = parents.get(ref) ?? [];
			list.push({ owner, node });
			parents.set(ref, list);
		}
	}
	return { published, parents, incomplete };
}
export type Index = ReturnType<typeof indexWorkflows>;

// Limit expansion for broken drafts, cycles and unusually wide reverse graphs.
export function routes(index: Index, root: string, reverse = false) {
	const routes: Site[][] = [];
	let partial = false;
	function visit(ref: string, path: Site[], seen: string[]) {
		if (seen.includes(ref) || path.length > 32) { partial = true; return; }
		const owner = index.published.get(ref);
		const sites = reverse ? index.parents.get(ref) : owner?.calls.map(node => ({ owner, node }));
		for (const site of sites ?? []) {
			if (routes.length >= 512) { partial = true; return; }
			const next = reverse ? [site, ...path] : [...path, site];
			routes.push(next);
			if (reverse && !site.owner.def.published) continue;
			visit(reverse ? site.owner.def.ref : String(site.node.value.call), next, [...seen, ref]);
		}
	}
	visit(root, [], []);
	return { routes, partial };
}
export function routeName(index: Index, path: Site[]) {
	const ref = String(path.at(-1)?.node.value.call);
	const target = index.published.get(ref);
	return [...path.map(({ owner, node }) => title(owner.def) + " · " + node.title), target ? title(target.def) : ref].join(" → ");
}

export type Change = { kind: "call"; node: FlowNode } | { kind: "template"; alias: string; steps: FlowNode[] };

export function createVersion(def: Definition, taken: string[]) {
	const copy = def.ref.startsWith("ao.");
	const name = workflowName(def.ref, def);
	const destination = copy ? projectRef(name, taken) : nextVersion(def.ref, taken);
	if (!destination || !inspect(def)) return;
	return openSession(newWorkflow(destination, def, copy ? name : undefined));
}

// One editor transaction, with the unchanged new version as the undo frame.
export function propose(owner: Owner, taken: string[], change: Change, target: string, step?: string) {
	const base = createVersion(owner.def, taken);
	if (!base) return;
	let doc: Fields = { ...owner.doc, id: base.definition.ref };
	let path: string;
	if (change.kind === "call") {
		path = change.node.path;
		doc = replaceNode(doc, change.node, { ...change.node.value, call: target });
	} else {
		const node = step ? change.steps.find(n => n.path === step) : change.steps[0];
		if (step && !node) return;
		let name = change.alias;
		if (step && change.steps.length > 1) {
			const reserved = reservedAgentNames(doc);
			for (let i = 2; reserved.has(name); i++) name = change.alias.slice(0, 70) + "-" + i;
		}
		path = node?.path ?? "$";
		doc = assignAgent(doc, step ? node : undefined, name, { template: target });
	}
	return editFields({ ...base, selection: path }, doc, false, path);
}
