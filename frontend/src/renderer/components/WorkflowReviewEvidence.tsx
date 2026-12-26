import type { components } from "../../api/schema";
import { agentLabel } from "../lib/agent-options";
import { modelIdLabel } from "../lib/model-labels";
import { workflowName, type Catalogue } from "../lib/workflow-definitions";
import { conversationPolicy, versionName } from "../lib/workflow-language";

type Preview = components["schemas"]["WorkflowPreview"];

const label: Record<string, string> = { "$in.pr": "PR", "$in.prompt": "Brief", "$in.files": "Files", "$in.spec": "Plan" };
const evidence: Record<string, string> = {
	"$in.pr": "Reserved pull request at the exact revision",
	"$in.prompt": "Lead’s task description",
	"$in.files": "Lead’s files",
	"$in.spec": "Lead’s plan",
};

// The review group is identified by the compiler. A local agent name can
// occur elsewhere in the same graph, including in an unrelated analysis.
export function WorkflowReviewEvidence({ preview, catalogue }: { preview: Preview; catalogue: Catalogue }) {
	const owner = preview.panelWorkflow;
	if (!owner || !preview.assignments?.length || preview.panel?.active === false) return null;
	return <div className="grid min-w-0 gap-1 text-[13px] [overflow-wrap:anywhere]">
		<strong>{versionName(owner, catalogue)} · One combined review</strong>
		{preview.panelRoles?.map((role, i) => {
			const step = preview.assignments?.find(a => a.workflow === owner && a.agent === role);
			const agent = preview.readers?.find(r => r.workflow === owner && r.role === role);
			if (!step || !agent) return null;
			const ports = Object.entries(step.with ?? {});
			return <details key={step.path} className="rounded-md border border-border bg-background p-2">
				<summary className="cursor-pointer font-medium">{i + 1}. {workflowName(step.step)} · {conversationPolicy(step.session)} · {ports.map(([name, source]) => label[String(source)] ?? name).join(", ")}</summary>
				<p className="mt-1">Workflow agent · {role}</p>
				<p className="mt-1">{step.template ? versionName(step.template, catalogue, true) + " · " + step.template : "Independent agent"}</p>
				<p>{agentLabel(agent.harness)} · {modelIdLabel(agent.model)} · {agent.effort}{agent.account && " · " + agent.account}</p>
				{ports.map(([name, source]) => <p key={name} className="text-muted-foreground">{name} ← {evidence[String(source)] ?? String(source)}</p>)}
				<p className="mt-1">{step.prompt}</p>
			</details>;
		})}
	</div>;
}
