import { useRef, useState } from "react";
import { replaceNode, changeRoleResult } from "../lib/workflow-edits";
import { label, record, type FlowNode } from "../lib/workflow-graph";
import { consumers, agentFor, agentNames, safeTypes, usedRoles } from "../lib/workflow-ports";
import type { Fields } from "../lib/workflow-session";
import { button, input, WorkflowAgentFields } from "./WorkflowField";
import { WorkflowBindings } from "./WorkflowBindings";
import { ContractFields, ResultShape, TypeChoice } from "./WorkflowContracts";
import { WorkflowAgentChoice } from "./WorkflowAgentChoice";
import type { InspectorProps } from "./WorkflowSettings";

type Props = InspectorProps & { node: FlowNode; fresh?: boolean; picker?: object };

export function WorkflowAgentInspector(props: Props) {
	const { node, graph, catalogue, doc, edit, readOnly, hostId, preview } = props;
	const step = node.value;
	const name = String(step.agent);
	const role = agentFor(name, doc, catalogue, step.returns);
	const { settings, local, inputs, result } = role;
	const lead = name === "task.lead";
	const agents = record(doc.agents);
	const declared = Object.hasOwn(agents, name);
	const shared = usedRoles(graph, name);
	const names = [...agentNames(doc)];
	const group = node.scope.lane === "parallel" ? node.scope.parent : undefined;
	const downstream = consumers(graph, group?.value ?? step);
	const destinations = [...new Set(downstream.map(n => n.title))].join(" · ");

	const editInputs = useRef<HTMLButtonElement>(null);
	const [ports, setPorts] = useState(false);

	const target = { selection: node.path, inPlace: true };
	const change = (fields: Fields) => edit(replaceNode(doc, node, { ...step, ...fields }), target);
	const resultType = String(step.returns ?? "");
	let allowed = true;
	for (let parent = node.scope.parent; parent; parent = parent.scope.parent)
		if (parent.kind !== "if") allowed = false;
	const canLead = allowed && !usedRoles(graph, "task.lead").some(n => n !== node);
	function configure(fields: Fields) {
		if (local && settings) edit({ ...doc, agents: { ...agents, [name]: { ...settings, ...fields } } }, target);
	}
	function assign(next: string) {
		const value: Fields = { agent: next, session: next === "task.lead" ? "lead" : "fresh" };
		if (lead || next === "task.lead") value.returns = agentFor(next, doc, catalogue, step.returns).result ?? resultType;
		change(value);
		setPorts(false);
	}
	const safe = safeTypes(doc);
	const evidence = Object.entries({ brief: "prompt", files: "files", spec: "spec" }).filter(([key, port]) =>
		!Object.hasOwn(inputs, key) && Object.hasOwn(graph.inputs, port) && !Object.hasOwn(record(step.with), key));
	function connectEvidence(key: string, port: string) {
		const updated = replaceNode(doc, node, { ...step, with: { ...record(step.with), [key]: "$in." + port } });
		edit({ ...updated, agents: { ...agents, [name]: { ...record(agents[name]), inputs: { ...inputs, [key]: graph.inputs[port] } } } }, target);
	}
	const outputMismatch = result && result !== resultType;
	return <div className="wf-agent">
		<div className="flex items-center gap-2">
			<label className="min-w-0 flex-1">Step ID
				<input aria-label="Step ID" className={input + " w-full"} value={String(step.id ?? "")}
					readOnly={readOnly || (!group && downstream.length > 0)} onChange={e => change({ id: e.target.value })} />
			</label>
			<label className="min-w-0 flex-[1.45]">Agent
				<select aria-label="Agent" className={input + " w-full"} value={name} disabled={readOnly}
					onChange={e => assign(e.target.value)}>
					{!names.includes(name) && <option disabled>{name}</option>}
					{names.map(n => <option key={n} value={n} disabled={(n === "task.lead" && !canLead) || catalogue.templates?.some(t => t.archived && t.ref === record(agents[n]).template)}>
						{n === "task.lead" ? "Task lead" : n}
					</option>)}
				</select>
			</label>
		</div>
		{!group && downstream.length > 0 && <p>Other steps use this ID. See Returns for connections.</p>}
		{step.session !== (lead ? "lead" : "fresh") && <button className={button} disabled={readOnly}
			onClick={() => assign(name)}>Use {lead ? "task lead" : "fresh"} session</button>}
		{!lead && <WorkflowAgentChoice {...props} name={name} detached={() => setPorts(true)} />}
		{lead ? <p>The task lead uses its saved harness, model and permissions.</p> : settings ? <section>
			{shared.length > 1 && <p>Agent edits affect {shared.map(n => n.title).join(", ")}.</p>}
			<details open={local || undefined}><summary>Agent settings</summary>
				<WorkflowAgentFields key={name} hostId={hostId} readOnly={readOnly || !local} name={name}
				harness={String(settings.harness ?? "")} model={String(settings.model ?? "")} effort={String(settings.effort ?? "")}
				onChange={configure} />
			</details>
			{preview?.issues?.filter(issue => issue.includes(name)).map(issue => <p key={issue} className="text-error">{issue}</p>)}
			<details>
				<summary>Agent instructions</summary>
				<p>Fixed for every step using this agent. Each conversation shares the task worktree.</p>
				<textarea rows={5} className={input + " w-full"} aria-label="Agent instructions" readOnly={readOnly || !local}
					value={String(settings.instructions ?? "")} onChange={e => configure({ instructions: e.target.value })} />
			</details>
			{!!role.missing.length && <p className="text-error">Define compatible records for {role.missing.join(", ")} or choose an agent to import its contract.</p>}
		</section> : !declared && <p className="text-error">Agent unavailable. Choose an agent or add one in Workflow settings.</p>}
		<label>Step prompt<textarea className={input + " w-full"} aria-label="Step prompt" rows={5}
			readOnly={readOnly} value={String(step.prompt ?? "")} onChange={e => change({ prompt: e.target.value })} /></label>
		<section>
			<div className="flex items-center justify-between">
				<strong>Receives</strong>
				{!readOnly && local && <button ref={editInputs} aria-expanded={ports}
					onClick={() => setPorts(!ports)}>Edit inputs</button>}
			</div>
			{local && ports && !readOnly && <>
				{group && result === "ReviewResult" && <>
					<p>Automatic panels use the same PR and direct workflow evidence. Add a brief, files or specification.</p>
					<div className="flex flex-wrap gap-1">
						{evidence.map(([key, port]) => <button key={key} className={button}
							onClick={() => { editInputs.current?.focus(); connectEvidence(key, port); }}>Connect {key}</button>)}
					</div>
				</>}
				<ContractFields name="input" fields={inputs} doc={doc} change={next => configure({ inputs: next })} />
			</>}
			{settings || lead ? <WorkflowBindings doc={doc} catalogue={catalogue} node={node} readOnly={readOnly} inputs={inputs}
				change={bindings => change({ with: bindings })} /> :
				<pre className="whitespace-pre-wrap break-all">{JSON.stringify(step.with ?? {}, null, 2)}</pre>}
		</section>
		<details className="wf-result" open>
			<summary>Returns · {label(resultType) || "Choose result"}</summary>
			{settings && !local && !lead && !readOnly && <p>Fixed by the template. Make an independent agent to change the contract.</p>}
			{local && !readOnly && shared.length > 1 && <p>Changes the result for all {shared.length} steps.</p>}
			{local && !readOnly && <TypeChoice doc={doc} value={resultType} name="Result" result change={next => {
				edit(changeRoleResult(doc, name, next), target);
			}} />}
			{!lead && !safe.includes(resultType.replace(/(\[\])+$/, "")) && <p className="text-error">Use a required data or artifact result. Check the record definition.</p>}
			<ResultShape doc={doc} type={resultType} />
			{resultType === "Receipt" && lead && <p>AO records the lead assignment.</p>}
			{group && <p>Result {node.index + 1} in {group.title}. The join keeps branch order.</p>}
			<p>{downstream.length ? "Used by " + destinations : "No downstream binding."}</p>
		</details>
		{outputMismatch && <button disabled={readOnly} className={button} onClick={() => change({ returns: result })}>Match agent result · {result}</button>}
	</div>;
}
