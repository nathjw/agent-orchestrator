import { fileRequirement, supportsLaunch, taskRequirements } from "../../../../packages/product-ui/src/workflow-inputs";
export { supportsLaunch, taskInputSummary, taskRequirements, missingFiles } from "../../../../packages/product-ui/src/workflow-inputs";
import { settingsOf, templateDocument } from "../lib/agent-templates";
import type { Catalogue, Definition } from "../lib/workflow-definitions";
import { inspect } from "../lib/workflow-detail";
import { record } from "../lib/workflow-graph";
import { label, dataType } from "../lib/workflow-language";

export function acceptsAssignment(def: Definition, promptProvided: boolean, fileCount: number) {
	const contract = taskRequirements(def);
	return promptProvided && def.taskType === "planning" && contract?.files.minItems != null && fileCount >= contract.files.minItems;
}

export function questionFirstExample(catalogue?: Catalogue, promptProvided = false) {
	if (!supportsLaunch(catalogue)) return;
	return catalogue?.examples?.find(d => acceptsAssignment(d, promptProvided, 0));
}

export function requirementText(rule: NonNullable<Definition["requirements"]>[string]) {
	if (rule.nonBlank) return "Text · Can’t be blank";
	const n = rule.minItems;
	if (rule.type === "Artifact[]") return fileRequirement(n);
	return dataType(rule.type) + (n == null ? "" : " · Minimum " + n);
}

export function PlanningAgentSettings({ definition, catalogue }: { definition: Definition; catalogue: Catalogue }) {
	if (definition.taskType !== "planning") return null;
	const owner = inspect(definition);
	if (!owner) return null;
	const agents = owner.agents.filter(a => a.steps.length);
	if (!agents.length) return null;
	return <details className="px-2 py-1.5 text-xs [overflow-wrap:anywhere]">
		<summary className="cursor-pointer font-medium">Agent settings</summary>
		<div className="mt-2 space-y-1.5">
			{agents.map(a => {
				const linked = catalogue.templates?.find(t => t.published && t.ref === a.template);
				const settings = a.template ? linked && templateDocument(linked) : record(record(owner.doc.agents)[a.alias]);
				return <div key={a.alias}>
					<strong>{label(a.alias)}</strong> · {String(a.template || "Independent")}
					<p className="text-muted-foreground">{settings ? settingsOf(settings) : "Settings unavailable"}</p>
				</div>;
			})}
		</div>
	</details>;
}
