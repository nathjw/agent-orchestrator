import { familyOf, versionOf, workflowName, type Definition } from "./workflow-definitions";

// Evaluate each immutable version in the caller's scope before choosing a
// representative. Manual wiring is possible but never outranks a direct fit.
export type Compatibility = { blocked?: string; manual?: string };
type Choice = Compatibility & {
	definition: Definition;
	ref: string;
	id: string;
	version: number;
	origin: string;
	name: string;
	description: string;
};
const rank = (item: Choice) => item.blocked ? 2 : item.manual ? 1 : 0;

export function workflowChoices(definitions: Definition[], evaluate: (d: Definition) => Compatibility | undefined) {
	const byRef = new Map<string, Choice>();
	const groups = new Map<string, Choice[]>();
	for (const definition of definitions) {
		const { ref, family, taskType } = definition;
		const version = versionOf(ref);
		if (!definition.published || !version || byRef.has(ref)) continue;
		const compatibility = evaluate(definition);
		if (!compatibility) continue;
		const id = familyOf(ref);
		const choice: Choice = {
			...compatibility, definition, ref, id, version,
			name: workflowName(ref, definition),
			origin: id.startsWith("ao.") ? "Built-in" : "Project",
			description: definition.inspectionIssue ? "Could not validate this version." : family?.description || (taskType === "implementation" ? "Implement changes and review pull requests."
				: definition.requiresSourceFiles ? "Analyses files you provide." : taskType === "planning" ? "Prepare a plan or research a question." : "Use inside another workflow."),
		};
		byRef.set(ref, choice);
		if (family?.archived) continue;
		const versions = groups.get(id) ?? [];
		versions.push(choice);
		groups.set(id, versions);
	}
	const names = new Map<string, number>();
	const families = [...groups.values()].map(versions => {
		versions.sort((a, b) => b.version - a.version);
		const best = versions.reduce((a, b) => rank(b) < rank(a) ? b : a);
		const key = best.name.toLowerCase();
		names.set(key, (names.get(key) ?? 0) + 1);
		return { best, versions };
	}).sort(({ best: a }, { best: b }) => rank(a) - rank(b) || a.name.localeCompare(b.name) || a.id.localeCompare(b.id));
	return { byRef, families, names };
}

export type WorkflowChoices = ReturnType<typeof workflowChoices>;
