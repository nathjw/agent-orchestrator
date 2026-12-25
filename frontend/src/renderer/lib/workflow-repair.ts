import { assignAgent } from "./agent-templates";
import { familyOf, versionOf, type Catalogue, type Definition } from "./workflow-definitions";
import { record, workflowGraph, type FlowNode, type Graph } from "./workflow-graph";
import { agentFor, availableSources, fits, literalType, usedRoles } from "./workflow-ports";
import { identityOf, isRecord, projection, recoverSelection, type Fields } from "./workflow-session";

// Require evidence of a previous pin on the same occurrence. Never infer
// history from version ordering, an alias alone, or a similarly named step.
export function previousLink(node: FlowNode, doc: Fields, graph: Graph, previous: Definition | undefined, catalogue: Catalogue) {
	const before = projection(previous?.document);
	if (!before || node.kind !== "agent" || !node.value.id) return;
	const path = recoverSelection(node.path, doc, before);
	const prior = workflowGraph(before)?.nodes.get(path);
	if (!prior || prior.kind !== "agent" || prior.value.id !== node.value.id) return;
	const alias = String(node.value.agent);
	const oldAlias = String(prior.value.agent);
	const current = agentFor(alias, doc, catalogue);
	const ref = record(record(before.agents)[oldAlias]).template;
	const now = record(record(doc.agents)[alias]).template;
	if (typeof ref !== "string" || typeof now !== "string" || familyOf(ref) !== familyOf(now) ||
		versionOf(ref) >= versionOf(now) || !current.settings) return;
	const template = catalogue.templates?.find(t => t.published && !t.archived && t.ref === ref);
	if (!template) return;
	// A split link can reuse its original local declaration only if untouched.
	const reuse = alias !== oldAlias && identityOf(record(doc.agents)[oldAlias]) === identityOf({ template: ref });
	const proposed = reuse ? assignAgent(doc, node, oldAlias) : assignAgent(doc, node, alias, { template: ref });
	const affected = reuse ? [node] : usedRoles(graph, alias);
	const old = agentFor(reuse ? oldAlias : alias, proposed, catalogue, node.value.returns);
	if (!old.settings || old.missing.length) return;
	const added = Object.keys(current.inputs).find(key => !Object.hasOwn(old.inputs, key) &&
		!String(current.inputs[key]).endsWith("?") && !Object.hasOwn(record(node.value.with), key));
	if (!added) return;
	for (const step of affected) {
		const args = record(step.value.with);
		const sources = availableSources(step, doc, catalogue);
		if (step.value.returns !== old.result || Object.keys(args).some(k => !Object.hasOwn(old.inputs, k))) return;
		for (const [key, type] of Object.entries(old.inputs)) {
			const value = args[key];
			const expected = String(type);
			if (value === undefined && expected.endsWith("?")) continue;
			// Only the host can type-check an operator against the proposed document.
			if (isRecord(value)) continue;
			const literal = literalType(value);
			if (literal) {
				if (literal !== expected.replace(/\?$/, "")) return;
				continue;
			}
			const source = typeof value === "string" && sources.get(value);
			if (!source || !fits(source, expected, doc)) return;
		}
	}
	return { proposed, ref, now, count: affected.length, added, before: current.settings, after: old.settings };
}
