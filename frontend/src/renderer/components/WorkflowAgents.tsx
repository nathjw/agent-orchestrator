import { WorkflowAgentChoice } from "./WorkflowAgentChoice";
import { changeRoleResult, renameAgent, reservedAgentNames } from "../lib/workflow-edits";
import { record } from "../lib/workflow-graph";
import { dataType, versionName } from "../lib/workflow-language";
import { agentFor, usedRoles } from "../lib/workflow-ports";
import type { Fields } from "../lib/workflow-session";
import { ContractFields, NamedEntry, TypeChoice } from "./WorkflowContracts";
import { button, input, WorkflowAgentFields } from "./WorkflowField";
import type { InspectorProps } from "./WorkflowSettings";

export function WorkflowAgents(props: InspectorProps) {
	const { hostId, catalogue, doc, readOnly, edit, graph } = props;
	const agents = record(doc.agents);
	const taken = [...reservedAgentNames(doc)];
	const save = (name: string, role: Fields) => edit({ ...doc, agents: { ...agents, [name]: role } });
	return (
		<div className="space-y-3 py-2">
			<p>Agents share the task worktree. Each step controls its conversation. Changes here apply to every step using the same agent.</p>
			<NamedEntry
				name="agent"
				taken={taken}
				add={key =>
					save(key, {
						harness: "",
						model: "default",
						effort: "default",
						instructions: "",
						inputs: { prompt: "Text" },
						returns: "Text",
					})
				}
			/>
			{Object.entries(agents).map(([name, value]) => {
				const declaration = record(value);
				const linked = Object.hasOwn(declaration, "template");
				const { settings, inputs, result } = agentFor(name, doc, catalogue);
				const role = settings ?? {};
				const uses = usedRoles(graph, name);
				const change = (patch: Fields) => save(name, { ...role, ...patch });
				return (
					<details key={name} data-agent-owner={name}>
						<summary>
							{name} · {linked ? versionName(String(declaration.template), catalogue, true) : "Independent agent · " + dataType(role.returns)}
						</summary>
						<div className="space-y-2 py-2">
							<p>Used by {uses.map(n => n.title).join(", ") || "no steps"}</p>
							<WorkflowAgentChoice {...props} name={name} />
							{!readOnly && <details>
								<summary>Rename across {uses.length} {uses.length === 1 ? "step" : "steps"}</summary>
								<NamedEntry name="local agent" taken={taken} action="Rename agent"
									add={next => edit(renameAgent(doc, name, next))} />
							</details>}
							{(!linked || settings) && (
								<WorkflowAgentFields
									hostId={hostId}
									readOnly={readOnly || linked}
									name={name}
									harness={String(role.harness ?? "")}
									model={String(role.model ?? "")}
									effort={String(role.effort ?? "")}
									onChange={change}
								/>
							)}
							<label>
								Agent instructions
								<textarea
									aria-label="Agent instructions" readOnly={readOnly || linked}
									className={input + " w-full"}
									rows={5}
									value={String(role.instructions ?? "")}
									onChange={e => change({ instructions: e.target.value })}
								/>
							</label>
							{linked ? (
								<p>
									{Object.entries(inputs)
										.map(([k, v]) => k + " · " + dataType(v))
										.join(", ")}{" "}
									→ {dataType(result ?? "Unavailable")}
								</p>
							) : (
								<>
									<ContractFields
										doc={doc}
										fields={record(role.inputs)}
										change={inputs => change({ inputs })}
										name="input"
									/>
									<strong>Result for all steps</strong>
									<TypeChoice
										name={name + " result"}
										result
										doc={doc}
										value={role.returns}
										change={next => edit(changeRoleResult(doc, name, next))}
									/>
								</>
							)}
							<button disabled={uses.length > 0}
								type="button"
								className={button}
								onClick={() => {
									const next = { ...agents };
									delete next[name];
									edit({ ...doc, agents: next });
								}}
							>
								Remove agent
							</button>
						</div>
					</details>
				);
			})}
		</div>
	);
}
