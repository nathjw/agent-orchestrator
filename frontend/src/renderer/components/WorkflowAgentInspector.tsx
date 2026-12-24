import { useRef, useState } from "react";
import { replaceNode, changeRoleResult } from "../lib/workflow-edits";
import { label, record, type FlowNode, type Graph } from "../lib/workflow-graph";
import { consumers, roleFor, roleNames, safeTypes, usedRoles } from "../lib/workflow-ports";
import type { Fields } from "../lib/workflow-session";
import { button, input, WorkflowAgentFields } from "./WorkflowField";
import { WorkflowBindings } from "./WorkflowBindings";
import { ContractFields, NamedEntry, ResultShape, TypeChoice } from "./WorkflowContracts";
import type { RowsProps } from "./WorkflowRows";

type Props = RowsProps & { graph: Graph; node: FlowNode };

export function WorkflowAgentInspector(props: Props) {
	const { node, graph, catalogue, doc, draft, edit, update, readOnly, hostId, preview } = props;
	const step = node.value;
	const name = String(step.agent);
	const role = roleFor(name, doc, draft, catalogue, step.returns);
	const { settings, local, inputs, result } = role;
	const lead = name === "task.lead";
	const roles = record(doc.roles);
	const shared = usedRoles(graph, name);
	const names = [...roleNames(doc, catalogue)];
	const group = node.scope.lane === "parallel" ? node.scope.parent : undefined;
	const downstream = consumers(graph, group?.value ?? step);
	const destinations = [...new Set(downstream.map(n => n.title))].join(" · ");
	const independent = useRef<HTMLButtonElement>(null);
	const editInputs = useRef<HTMLButtonElement>(null);
	const [ports, setPorts] = useState(false);
	const [copy, setCopy] = useState(false);
	const target = { selection: node.path, inPlace: true };
	const change = (fields: Fields) => edit(replaceNode(doc, node, { ...step, ...fields }), target);
	const resultType = String(step.returns ?? "");
	let allowed = true;
	for (let parent = node.scope.parent; parent; parent = parent.scope.parent)
		if (parent.kind !== "if") allowed = false;
	const canLead = allowed && !usedRoles(graph, "task.lead").some(n => n !== node);
	const conflict = local && catalogue.presets.some(p => p.role === name);
	const overridden = draft.presets?.some(p => p.role === name);
	function configure(fields: Fields) {
		if (!settings) return;
		if (local) edit({ ...doc, roles: { ...roles, [name]: { ...settings, ...fields } } }, target);
		else {
			const preset = catalogue.presets.find(p => p.role === name) ?? draft.presets?.find(p => p.role === name);
			if (preset) update({ ...draft, presets: [...(draft.presets ?? []).filter(p => p.role !== name),
				{ ...preset, ...settings, ...fields, role: name }] });
		}
	}
	function assign(next: string, declaration?: Fields) {
		const nextDoc = declaration ? { ...doc, roles: { ...roles, [next]: declaration } } : doc;
		const value: Fields = { ...step, agent: next, session: next === "task.lead" ? "lead" : "fresh" };
		// Detaching changes who owns the settings. It must never expand
		// the data sent to this step, even for a matching optional input.
		if (!declaration) {
			const nextRole = roleFor(next, doc, draft, catalogue, step.returns);
			const bindings = { ...record(step.with) };
			for (const [key, t] of Object.entries(nextRole.inputs)) {
				if (Object.hasOwn(bindings, key)) continue;
				const port = key === "brief" ? "prompt" : key;
				if (graph.inputs[port] === t) bindings[key] = "$in." + port;
			}
			value.with = bindings;
			value.returns = nextRole.result ?? resultType;
		}
		const presets = shared.length === 1 && next !== name ? draft.presets?.filter(p => p.role !== name) : draft.presets;
		edit(replaceNode(nextDoc, node, value), { ...target, presets });
		if (declaration) editInputs.current?.focus();
		setPorts(!!declaration);
		setCopy(false);
	}
	const safe = safeTypes(doc);
	const evidence = Object.entries({ brief: "prompt", files: "files", spec: "spec" }).filter(([key, port]) =>
		!Object.hasOwn(inputs, key) && Object.hasOwn(graph.inputs, port) && !Object.hasOwn(record(step.with), key));
	function connectEvidence(key: string, port: string) {
		const updated = replaceNode(doc, node, { ...step, with: { ...record(step.with), [key]: "$in." + port } });
		edit({ ...updated, roles: { ...roles, [name]: { ...record(roles[name]), inputs: { ...inputs, [key]: graph.inputs[port] } } } }, target);
	}
	const outputMismatch = result && result !== resultType;
	return <div className="wf-agent">
		<div className="flex items-center gap-2">
			<label className="min-w-0 flex-1">Step ID
				<input aria-label="Step ID" className={input + " w-full"} value={String(step.id ?? "")}
					readOnly={readOnly || (!group && downstream.length > 0)} onChange={e => change({ id: e.target.value })} />
			</label>
			<label className="min-w-0 flex-[1.45]">Role
				<select aria-label="Role" className={input + " w-full"} value={name} disabled={readOnly}
					onChange={e => assign(e.target.value)}>
					{!names.includes(name) && <option disabled>{name}</option>}
					{names.map(n => <option key={n} value={n} disabled={n === "task.lead" && !canLead}>
						{n === "task.lead" ? "Task lead" : n}
					</option>)}
				</select>
			</label>
		</div>
		{!group && downstream.length > 0 && <p>Other steps use this ID. See Returns for connections.</p>}
		{step.session !== (lead ? "lead" : "fresh") && <button className={button} disabled={readOnly}
			onClick={() => assign(name)}>Use {lead ? "task lead" : "fresh"} session</button>}
		<label>Step prompt<textarea className={input + " w-full"} aria-label="Step prompt" rows={5}
			readOnly={readOnly} value={String(step.prompt ?? "")} onChange={e => change({ prompt: e.target.value })} /></label>
		{lead ? <p>The task lead uses its saved harness, model and permissions.</p> : settings ? <section>
			<div className="flex flex-wrap items-center justify-between gap-2"><strong>Agent</strong>
				<span>{local ? "Local role" : "Preset"} · {shared.length} {shared.length === 1 ? "step" : "steps"}</span></div>
			{conflict && <p className="text-error">Role name conflicts with a preset. Choose a unique local role.</p>}
			{overridden && !local && shared.length === 1 && !readOnly && <p>Changing roles removes this preset override. Undo restores it.</p>}
			{shared.length > 1 && <p>Role edits affect {shared.map(n => n.title).join(", ")}.</p>}
			<WorkflowAgentFields key={name} hostId={hostId} readOnly={readOnly} name={name}
				harness={String(settings.harness ?? "")} model={String(settings.model ?? "")} effort={String(settings.effort ?? "")}
				onChange={configure} />
			{preview?.issues?.filter(issue => issue.includes(name)).map(issue => <p key={issue} className="text-error">{issue}</p>)}
			<details>
				<summary>Role instructions</summary>
				<p>Fixed for every step using this role. Each conversation shares the task worktree.</p>
				<textarea rows={5} className={input + " w-full"} aria-label="Role instructions" readOnly={readOnly}
					value={String(settings.instructions ?? "")} onChange={e => configure({ instructions: e.target.value })} />
				{overridden && !readOnly && <button className={button} onClick={() =>
					update({ ...draft, presets: draft.presets?.filter(p => p.role !== name) })}>Reset preset</button>}
			</details>
			{!readOnly && <>
				<button ref={independent} className="text-left underline" aria-expanded={copy} onClick={() => setCopy(!copy)}>Make role independent</button>
				{!!role.missing?.length && <p className="text-error">
					Define compatible records in Workflow settings for {role.missing.join(", ")} before copying this role.
				</p>}
				{copy && !local && role.presetResult !== "ReviewResult" && <p>
					The local role loses the preset’s instruction to leave the checkout unchanged.
					Add that instruction to the role if needed.
				</p>}
				{copy && !role.missing?.length && <NamedEntry name="role" taken={names} add={key => {
					const { harness, model, effort, instructions } = settings;
					assign(key, { harness, model, effort, instructions, inputs, returns: resultType });
				}} />}
			</>}
		</section> : <p className="text-error">Role unavailable. Choose a role or add one in Workflow settings.</p>}
		<section>
			<div className="flex items-center justify-between">
				<strong>Receives</strong>
				{!readOnly && settings && !lead && <button ref={editInputs} aria-expanded={local ? ports : copy}
					onClick={() => {
						if (local) setPorts(!ports);
						else { setCopy(true); independent.current?.focus(); }
					}}>{local ? "Edit inputs" : "Add input"}</button>}
			</div>
			{!local && copy && <p>Make an independent role above to change preset inputs.</p>}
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
			<WorkflowBindings doc={doc} catalogue={catalogue} node={node} readOnly={readOnly} inputs={inputs}
				change={bindings => change({ with: bindings })} />
		</section>
		<details className="wf-result">
			<summary>Returns · {label(resultType) || "Choose result"}</summary>
			{!local && !lead && !readOnly && <p>Fixed by the role. Make an independent role to change the contract.</p>}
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
		{outputMismatch && <button disabled={readOnly} className={button} onClick={() => change({ returns: result })}>Match role result · {result}</button>}
	</div>;
}
