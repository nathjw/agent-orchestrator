import { settingsOf, templateDocument } from "../lib/agent-templates";
import type { Catalogue, Definition } from "../lib/workflow-definitions";
import { inspect } from "../lib/workflow-detail";
import { record } from "../lib/workflow-graph";
import { label } from "../lib/workflow-language";
import { projection } from "../lib/workflow-session";

// A display hint for document-producing tasks. Eligibility, file gates and
// setup checks still come from the host for the chosen exact version.
export function briefingDocument(def: Definition) {
	const doc = projection(def.document ?? def.source);
	if (doc?.id === def.ref && record(doc.outputs).briefing === "Artifact" &&
		record(doc.inputs).prompt === "Text" && record(doc.inputs).files === "Artifact[]") return doc;
	return undefined;
}

export function questionFirstExample(catalogue?: Catalogue) {
	if (!catalogue?.launchChecks) return undefined;
	return catalogue.examples?.find(d => d.taskType === "planning" && !d.requiresSourceFiles && briefingDocument(d));
}

export function briefingRequirement(def: Definition, catalogue?: Catalogue) {
	if (def.requiresSourceFiles) return "At least one file required";
	if (catalogue?.launchChecks && def.taskType === "planning" && briefingDocument(def)) return "Files optional";
	return undefined;
}

export function BriefingSettings({ definition, catalogue }: { definition: Definition; catalogue: Catalogue }) {
	if (definition.taskType !== "planning" || !briefingDocument(definition)) return null;
	const owner = inspect(definition);
	if (!owner) return null;
	const agents = owner.agents.filter(a => a.steps.length);
	return <details className="px-2 py-1.5 text-xs [overflow-wrap:anywhere]">
		<summary className="cursor-pointer font-medium">Briefing for acceptance · Agent settings</summary>
		<div className="mt-2 space-y-1.5">
			{agents.map(a => {
				const linked = catalogue.templates?.find(t => t.published && t.ref === a.template);
				const settings = a.template ? linked && templateDocument(linked) : record(record(owner.doc.agents)[a.alias]);
				return <div key={a.alias}>
					<strong>{label(a.alias)}</strong> · {String(a.template || "Independent")}
					<p className="text-muted-foreground">{settings ? settingsOf(settings) : "Settings unavailable"}</p>
				</div>;
			})}
			<p>Web access depends on the host and agent setup. Check citations before accepting.</p>
		</div>
	</details>;
}
