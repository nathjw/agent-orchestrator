import { chooseFile, draftOutputs, outputName } from "../lib/workflow-outputs";
import type { previousLink } from "../lib/workflow-repair";
import type { Catalogue, Definition } from "../lib/workflow-definitions";
import { record, type Graph } from "../lib/workflow-graph";
import { primitives, validationSources } from "../lib/workflow-ports";
import type { EditTarget, Fields } from "../lib/workflow-session";
import { ContractFields, RecordTypes } from "./WorkflowContracts";
import { Expression } from "./WorkflowExpression";
import { button, input } from "./WorkflowField";
import { WorkflowAgents } from "./WorkflowAgents";

export type InspectorProps = {
	graph: Graph;
	hostId: string;
 projectId?: string;
	catalogue: Catalogue;
	doc: Fields;
	draft: Definition;
	edit: (doc: Fields, target?: EditTarget) => void;
	update: (draft: Definition) => void;
	readOnly: boolean;
	previousLink?: NonNullable<ReturnType<typeof previousLink>> & { restore: () => void; pending: boolean };
	selection: string;
};

export function WorkflowSettings(props: InspectorProps) {
	const { catalogue, doc, edit, readOnly } = props;
	const workflowTypes = [...new Set([...primitives, ...Object.keys(record(doc.types)), "Decision", "Receipt",
		...catalogue.contracts.filter(c => c.kind === "event" && !catalogue.records?.[c.result]).map(c => c.result)])];
	return (
		<fieldset className="min-w-0 space-y-3 data-[readonly=true]:[&_button]:hidden" data-readonly={readOnly} disabled={readOnly}>
			{(["inputs", "outputs", "signals", "types", "validate", "agents"] as const).map(k => (
				<details key={k} data-section={k} open={k === "inputs" || undefined}>
					<summary className="font-medium">
						{{ inputs: "Inputs", outputs: "Outputs", signals: "Updates to pass on", types: "Record types",
							validate: "Validation rules", agents: "Workflow agents" }[k]}
					</summary>
					{k === "outputs" && <Presentation {...props} />}
					{k === "types" ? <RecordTypes doc={doc} edit={edit} /> :
						k === "agents" ? <WorkflowAgents {...props} /> :
						k === "validate" ? <ValidationRules {...props} /> : <ContractFields workflowInput={k === "inputs"} workflowTypes={workflowTypes}
							name={k === "inputs" ? "workflow input" : k === "signals" ? "signal" : "workflow output"} doc={doc}
							fields={record(doc[k])} change={fields => edit({ ...doc, [k]: fields })} />}
				</details>
			))}
		</fieldset>
	);
}

function Presentation({ doc, catalogue, edit, graph }: InspectorProps) {
	const { files, native, explicit, invalid, deliverable, needsDeliverable } = draftOutputs(doc, catalogue, graph);
	if (native && !explicit) return null;
	if (!files.length && !explicit) return <p className="py-2 text-muted-foreground">Planning needs a required, single file output.</p>;
	return <div className="my-2 grid gap-2 rounded-lg bg-muted/60 p-3">
		<label className="grid gap-1 font-medium">Present for acceptance
			<select aria-label="Present for acceptance" className={input + " w-full"} aria-invalid={invalid}
				value={invalid ? "#missing" : explicit ? deliverable : ""} onChange={e => {
					const next = { ...doc };
					if (e.target.value) next.deliverable = e.target.value;
					else delete next.deliverable;
					edit(next);
				}}>
				{invalid && <option value="#missing" disabled>{String(doc.deliverable)} · Unavailable</option>}
				<option value="">{native || !files.length ? "Clear choice" : files.length === 1 ? outputName(files[0]) + " · Automatic" : chooseFile}</option>
				{!native && files.map(key => <option key={key} value={key}>{files.some(other => other !== key && outputName(other) === outputName(key)) ? key : outputName(key)}</option>)}
			</select>
		</label>
		{invalid ? <p role="alert" className="text-error">{native ? "Clear the choice for this task workflow." : "Choose a required file output or clear this choice."}</p> :
			needsDeliverable ? <p role="status">Choose the file to present before starting a Planning task.</p> :
			<p>Planning presents {deliverable && outputName(deliverable)} after success.</p>}
		<p className="text-xs text-muted-foreground">Callers receive all outputs. This choice keeps existing connections.</p>
	</div>;
}

export function ValidationRules({ doc, catalogue, readOnly, edit }: Pick<InspectorProps, "doc" | "catalogue" | "readOnly" | "edit">) {
	const rules = record(doc.validate);
	function rule(name: string) {
		function save(next: Fields) {
			const updated = { ...doc };
			if (Object.keys(next).length) updated.validate = next;
			else delete updated.validate;
			edit(updated);
		}
		return <div key={name} className="wf-agent py-2">
			<strong>{name}</strong>
			{Object.hasOwn(rules, name) ? <>
				<Expression sources={validationSources(name, doc, catalogue)} doc={doc} readOnly={readOnly} name={name + " rule"} expected="Bool"
					value={rules[name]} change={value => save({ ...rules, [name]: value })} />
				{!readOnly && <button className={button} onClick={() => {
					const next = { ...rules };
					delete next[name];
					save(next);
				}}>Remove rule</button>}
			</> : !readOnly && <button className={button} onClick={() => save({ ...rules, [name]: true })}>Add rule for {name}</button>}
		</div>;
	}
	return <>
		<p>Check a record before accepting it. Define its fields under Record types.</p>
		{Object.keys({ ...rules, ...(!readOnly && record(doc.types)) }).map(rule)}
	</>;
}
