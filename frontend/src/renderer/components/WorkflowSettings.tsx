import type { Catalogue, Definition } from "../lib/workflow-definitions";
import { record, type Graph } from "../lib/workflow-graph";
import { primitives, typeName, type Source } from "../lib/workflow-ports";
import type { EditTarget, Fields } from "../lib/workflow-session";
import { ContractFields, RecordTypes } from "./WorkflowContracts";
import { Expression } from "./WorkflowExpression";
import { button, input, WorkflowAgentFields } from "./WorkflowField";
import { WorkflowRoles } from "./WorkflowRoles";

export type InspectorProps = {
	graph: Graph;
	hostId: string;
	catalogue: Catalogue;
	doc: Fields;
	draft: Definition;
	edit: (doc: Fields, target?: EditTarget) => void;
	update: (draft: Definition) => void;
	readOnly: boolean;
	message: string;
	preview?: { issues?: string[] };
	selection: string;
};

export function WorkflowSettings(props: InspectorProps) {
	const { hostId, catalogue, doc, draft, edit, update, readOnly, message, preview, graph } = props;
	const activeRoles = new Set(Array.from(graph.nodes.values(), n => n.value.agent));
	const workflowTypes = [...new Set([...primitives, ...Object.keys(record(doc.types)), "Decision", "Receipt",
		...catalogue.contracts.filter(c => c.kind === "event" && !catalogue.records?.[c.result]).map(c => c.result)])];
	const presets = new Map(catalogue.presets.filter((p) => activeRoles.has(p.role)).map((p) => [p.role, p]));
	for (const saved of draft.presets ?? []) presets.set(saved.role, saved);
	const rules = record(doc.validate);
	function rule(name: string) {
		const sources = new Map<string, Source>();
		for (const [key, type] of Object.entries(record(record(doc.types)[name]))) {
			const ref = "$value." + key;
			sources.set(ref, { ref, title: ref, type: typeName(type) });
		}
		function save(next: Fields) {
			const updated = { ...doc };
			if (Object.keys(next).length) updated.validate = next;
			else delete updated.validate;
			edit(updated);
		}
		return <div key={name} className="wf-agent py-2">
			<strong>{name}</strong>
			{Object.hasOwn(rules, name) ? <>
				<Expression sources={sources} doc={doc} readOnly={readOnly} name={name + " rule"} expected="Bool"
					value={rules[name]} change={value => save({ ...rules, [name]: value })} />
				{!readOnly && <button className={button} onClick={() => {
					const next = { ...rules };
					delete next[name];
					save(next);
				}}>Remove rule</button>}
			</> : !readOnly && <button className={button} onClick={() => save({ ...rules, [name]: true })}>Add rule for {name}</button>}
		</div>;
	}
	return (
		<fieldset className="min-w-0 space-y-3 data-[readonly=true]:[&_button]:hidden" data-readonly={readOnly} disabled={readOnly}>
			{(["inputs", "outputs", "signals", "types", "validate", "roles"] as const).map(k => (
				<details key={k} open={k === "inputs" || message.includes("$." + k) || undefined}>
					<summary className="font-medium">
						{{ inputs: "Inputs", outputs: "Outputs", signals: "Signals", types: "Record types",
							validate: "Validation rules", roles: "Custom fresh roles" }[k]}
					</summary>
					{k === "types" ? <RecordTypes doc={doc} edit={edit} /> :
						k === "roles" ? <WorkflowRoles {...props} /> :
						k === "validate" ? <>
							<p>Check a record before accepting it. Define its fields under Record types.</p>
							{Object.keys({ ...rules, ...(!readOnly && record(doc.types)) }).map(rule)}
						</> : <ContractFields workflowTypes={workflowTypes}
							name={k === "inputs" ? "workflow input" : k === "signals" ? "signal" : "workflow output"} doc={doc}
							fields={record(doc[k])} change={fields => edit({ ...doc, [k]: fields })} />}
				</details>
			))}
			<details>
				<summary>Task agent presets</summary>
				{Array.from(presets, ([name, role]) => {
					const others = draft.presets?.filter(p => p.role !== name) ?? [];
					function configure(patch: Partial<typeof role>) {
						update({ ...draft, presets: [...others, { ...role, ...patch }] });
					}
					return <details className="p-2" key={name}>
						<summary>
							{name} · {role.model}
							{preview?.issues?.some(issue => issue.startsWith(name + ".")) && " · unavailable"}
						</summary>
						<button type="button" className={button}
							onClick={() => update({ ...draft, presets: others })}>Reset preset</button>
						<WorkflowAgentFields hostId={hostId} readOnly={readOnly} name={name}
							harness={role.harness} model={role.model} effort={role.effort} onChange={configure} />
						<label className="block">Role instructions
							<textarea className={input + " w-full"} rows={5} value={role.instructions}
								onChange={e => configure({ instructions: e.target.value })} />
						</label>
					</details>;
				})}
			</details>
		</fieldset>
	);
}
