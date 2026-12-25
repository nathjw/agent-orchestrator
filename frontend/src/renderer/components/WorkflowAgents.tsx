import { changeRoleResult } from "../lib/workflow-edits";
import { record } from "../lib/workflow-graph";
import { agentNames, agentFor } from "../lib/workflow-ports";
import type { Fields } from "../lib/workflow-session";
import { ContractFields, NamedEntry, TypeChoice } from "./WorkflowContracts";
import { button, input, WorkflowAgentFields } from "./WorkflowField";
import type { InspectorProps } from "./WorkflowSettings";

export function WorkflowAgents({ hostId, catalogue, doc, readOnly, edit }: InspectorProps) {
	const agents = record(doc.agents);
	const save = (name: string, role: Fields) => edit({ ...doc, agents: { ...agents, [name]: role } });
	return (
		<div className="space-y-3 py-2">
			<p>Each agent has a new conversation in the shared worktree. Changes here apply to every step using the same agent.</p>
			<NamedEntry
				name="agent"
				taken={[...agentNames(doc)]}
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
				const { settings, inputs, result, missing } = agentFor(name, doc, catalogue);
				const role = settings ?? {};
				const change = (patch: Fields) => save(name, { ...role, ...patch });
				return (
					<details key={name}>
						<summary>
							{name} · {String(declaration.template ?? role.returns ?? "Choose result")}
						</summary>
						<div className="space-y-2 py-2">
							<TemplateLink
								catalogue={catalogue}
								name={name}
								declaration={declaration}
								readOnly={readOnly}
								change={next => save(name, next)}
							/>
							{role.harness !== undefined && (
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
									readOnly={readOnly || linked}
									className={input + " w-full"}
									rows={5}
									value={String(role.instructions ?? "")}
									onChange={e => change({ instructions: e.target.value })}
								/>
							</label>
							{linked ? (
								<p>
									{Object.entries(inputs)
										.map(([k, v]) => k + " · " + v)
										.join(", ")}{" "}
									→ {String(result ?? "Unavailable")}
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
							{linked && settings && !missing.length && (
								<button
									type="button"
									className={button}
									onClick={() => {
										const { harness, model, effort, instructions } = settings;
										save(name, { harness, model, effort, instructions, inputs, returns: result ?? "" });
									}}
								>
									Make independent
								</button>
							)}
							<button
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

export function TemplateLink({
	catalogue,
	declaration,
	readOnly,
	name,
	change,
}: {
	catalogue: InspectorProps["catalogue"];
	declaration: Fields;
	name: string;
	readOnly: boolean;
	change: (next: Fields) => void;
}) {
	const ref = String(declaration.template ?? "");
	const templates = catalogue.templates?.filter(t => t.published && (!t.archived || t.ref === ref)) ?? [];
	const selected = templates.find(t => t.ref === ref);
	return (
		<div className="min-w-0 space-y-1 [overflow-wrap:anywhere]">
			{readOnly ? (
				<strong>{ref || "Independent agent"}</strong>
			) : (
				<label>
					Template
					<select
						className={input + " w-full"}
						aria-label={"Template for " + name}
						value={ref}
						title={ref}
						onChange={e => change({ template: e.target.value })}
					>
						{!selected && (
							<option disabled value={ref}>
								{ref || "Independent agent"}
							</option>
						)}
						{templates.map(t => (
							<option key={t.ref} value={t.ref}>
								{t.ref}{t.name && " · " + t.name}
								{t.archived ? " (archived)" : ""}
							</option>
						))}
					</select>
				</label>
			)}
			{selected && <p>{selected.description}</p>}
			{ref && !selected && <p className="text-error">Template unavailable · {ref}. Choose an exact published version.</p>}
			{!ref && !readOnly && <p>Linking replaces this definition. Undo restores it.</p>}
		</div>
	);
}
