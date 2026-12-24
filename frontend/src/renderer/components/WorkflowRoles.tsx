import { changeRoleResult } from "../lib/workflow-edits";
import { record } from "../lib/workflow-graph";
import { roleNames } from "../lib/workflow-ports";
import type { Fields } from "../lib/workflow-session";
import { ContractFields, NamedEntry, TypeChoice } from "./WorkflowContracts";
import { button, input, WorkflowAgentFields } from "./WorkflowField";
import type { InspectorProps } from "./WorkflowSettings";

export function WorkflowRoles({ hostId, catalogue, doc, readOnly, edit }: InspectorProps) {
	const roles = record(doc.roles);
	const save = (name: string, role: Fields) => edit({ ...doc, roles: { ...roles, [name]: role } });
	return <div className="space-y-3 py-2">
		<p>Each agent has a new conversation in the shared worktree. Role edits apply to every step using that role.</p>
		<NamedEntry name="role" taken={[...roleNames(doc, catalogue)]} add={key => save(key, {
			harness: "", model: "default", effort: "default", instructions: "", inputs: { prompt: "Text" }, returns: "Text",
		})} />
		{Object.entries(roles).map(([name, value]) => {
			const role = record(value);
			const change = (patch: Fields) => save(name, { ...role, ...patch });
			return <details key={name}>
				<summary>{name} · {String(role.returns ?? "Choose result")}</summary>
				<div className="space-y-2 py-2">
					<WorkflowAgentFields hostId={hostId} readOnly={readOnly} name={name}
						harness={String(role.harness ?? "")} model={String(role.model ?? "")} effort={String(role.effort ?? "")}
						onChange={change} />
					<label>Role instructions<textarea className={input + " w-full"} rows={5} value={String(role.instructions ?? "")}
						onChange={e => change({ instructions: e.target.value })} /></label>
					<ContractFields doc={doc} fields={record(role.inputs)} change={inputs => change({ inputs })} name="input" />
					<strong>Result for all steps</strong>
					<TypeChoice name={name + " result"} result doc={doc} value={role.returns}
						change={next => edit(changeRoleResult(doc, name, next))} />
					<button type="button" className={button} onClick={() => {
						const next = { ...roles };
						delete next[name];
						edit({ ...doc, roles: next });
					}}>Remove role</button>
				</div>
			</details>;
		})}
	</div>;
}
