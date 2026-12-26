import { useId, useRef, useState } from "react";
import { replaceNode, changeRoleResult } from "../lib/workflow-edits";
import { Uses } from "./WorkflowSourceLink";
import { conversationPolicy, dataType, versionName } from "../lib/workflow-language";
import { versionOf } from "../lib/workflow-definitions";
import { record, type FlowNode } from "../lib/workflow-graph";
import { consumers, agentFor, agentNames, safeTypes, usedRoles } from "../lib/workflow-ports";
import type { Fields } from "../lib/workflow-session";
import { button, input, WorkflowAgentFields } from "./WorkflowField";
import { WorkflowBindings } from "./WorkflowBindings";
import { ContractFields, ResultShape, TypeChoice } from "./WorkflowContracts";
import { AgentComparison, WorkflowAgentChoice } from "./WorkflowAgentChoice";
import type { InspectorProps } from "./WorkflowSettings";

type Props = InspectorProps & { node: FlowNode; fresh?: boolean; picker?: object };

function ConversationChoice({ node, panel, readOnly, change }: {
	node: FlowNode; panel: boolean; readOnly?: boolean; change: (session: string) => void;
}) {
	const id = useId();
	const session = node.value.session;
	let repeated = false;
	for (let parent = node.scope.parent; parent; parent = parent.scope.parent)
		if (parent.kind === "repeat") repeated = true;
	const scope = panel ? "Continue with this reviewer for later revisions of the same PR. Each PR starts separately." :
		repeated && node.value.returns === "Artifact" ? "Continue the same conversation for the next draft in this revision cycle." :
		repeated ? "Continue this step’s conversation in the next round of this cycle." :
		"Continue only for this step and the same subject in this run. This step may run just once.";
	return <fieldset className="min-w-0 space-y-1.5" disabled={readOnly} aria-describedby={id + "-scope"}>
		<legend className="font-medium">When this step runs again</legend>
		<div className="flex rounded-lg border border-border bg-muted p-0.5">
			{["fresh", "reuse"].map(value => <label key={value} className="flex-1">
				<input className="peer sr-only" type="radio" name={id} value={value} checked={session === value}
					aria-label={conversationPolicy(value)} onChange={() => change(value)} />
				<span className="block rounded-md px-2 py-1 text-center text-muted-foreground peer-enabled:cursor-pointer peer-checked:bg-background peer-checked:font-medium peer-checked:text-foreground peer-checked:shadow-sm peer-focus-visible:ring-2 peer-focus-visible:ring-ring">
					{conversationPolicy(value)}
				</span>
			</label>)}
		</div>
		<p id={id + "-scope"}>{session === "reuse" ? scope : session === "fresh" ?
			"Start a new conversation for each assignment. The task worktree stays shared." :
			"Choose Start fresh or Continue for this step."}</p>
		{session === "reuse" && <p>Earlier messages may remain visible. Each turn receives current inputs and needs a new answer in the shared task worktree.</p>}
	</fieldset>;
}

export function WorkflowAgentInspector(props: Props) {
	const { node, graph, catalogue, doc, edit, readOnly, hostId, previousLink } = props;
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
		const value: Fields = { agent: next, session: next === "task.lead" ? "lead" : step.session };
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
				<select aria-label="Agent" className={input + " w-full"} value={name} disabled={readOnly || lead}
					onChange={e => assign(e.target.value)}>
					{!names.includes(name) && <option disabled>{name}</option>}
					{names.map(n => <option key={n} value={n} disabled={(n === "task.lead" && !canLead) || (!!record(agents[n]).template && !catalogue.templates?.some(t => t.published && !t.archived && t.ref === record(agents[n]).template))}>
						{n === "task.lead" ? "Task lead" : n}
					</option>)}
				</select>
			</label>
		</div>
		{!group && <Uses nodes={downstream} />}
		{lead ? step.session !== "lead" && <button type="button" className={button} disabled={readOnly}
			onClick={() => assign(name)}>Use the task lead</button> :
			<ConversationChoice node={node} readOnly={readOnly}
				panel={!!group && step.returns === "ReviewResult" && record(step.with).pr === "$in.pr"}
				change={session => change({ session })} />}
		{!lead && <WorkflowAgentChoice {...props} name={name} detached={() => setPorts(true)} />}
		{lead ? <p>The task lead uses its saved harness, model and permissions.</p> : settings ? <section>
			{shared.length > 1 && <p>Agent edits affect {shared.map(n => n.title).join(", ")}.</p>}
			<details open={local || undefined}><summary>Agent settings</summary>
				<WorkflowAgentFields key={name} hostId={hostId} readOnly={readOnly || !local} name={name}
				harness={String(settings.harness ?? "")} model={String(settings.model ?? "")} effort={String(settings.effort ?? "")}
				onChange={configure} />
			</details>

			<details>
				<summary>Agent instructions</summary>
				<p>Fixed for every step using this agent. Each conversation shares the task worktree.</p>
				<textarea rows={5} className={input + " w-full"} aria-label="Agent instructions" readOnly={readOnly || !local}
					value={String(settings.instructions ?? "")} onChange={e => configure({ instructions: e.target.value })} />
			</details>
			{!!role.missing.length && <p className="text-error">Define compatible records for {role.missing.join(", ")} or choose an agent to import its contract.</p>}
		</section> : !declared && <p className="text-error">Agent unavailable. Choose an agent or add one in Workflow settings.</p>}
		<label>What to do here<textarea className={input + " w-full"} aria-label="Step prompt" rows={5}
			readOnly={readOnly} value={String(step.prompt ?? "")} onChange={e => change({ prompt: e.target.value })} /></label>
		<section>
			<div className="flex items-center justify-between">
				<strong>What to send</strong>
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
			{settings || lead ? <WorkflowBindings extra={previousLink && { key: previousLink.added, content: <div className="space-y-2 rounded-lg bg-muted p-2">
				<p>{versionName(previousLink.now, catalogue, true)} added this input. Switching back affects {previousLink.count} {previousLink.count === 1 ? "step" : "steps"}.</p>
				<details><summary>Compare versions</summary><AgentComparison current={previousLink.before} next={previousLink.after} /></details>
				<button type="button" className={button} disabled={previousLink.pending} onClick={previousLink.restore}>Use v{versionOf(previousLink.ref)} again</button>
			</div> }} doc={doc} catalogue={catalogue} node={node} readOnly={readOnly}
				target={local ? doc : settings} inputs={settings && !local ? record(settings.inputs) : inputs}
				change={bindings => change({ with: bindings })} /> :
				<details><summary>Existing connections</summary><pre className="whitespace-pre-wrap break-all">{JSON.stringify(step.with ?? {}, null, 2)}</pre></details>}
		</section>
		<details className="wf-result" open>
			<summary>What comes back · {dataType(resultType) || "Choose result"}</summary>
			{settings && !local && !lead && !readOnly && <p>Fixed by the template. Make an independent agent to change the contract.</p>}
			{local && !readOnly && shared.length > 1 && <p>Changes the result for all {shared.length} steps.</p>}
			{local && !readOnly && <TypeChoice doc={doc} value={resultType} name="Result" result change={next => {
				edit(changeRoleResult(doc, name, next), target);
			}} />}
			{!lead && !safe.includes(resultType.replace(/(\[\])+$/, "")) && <p className="text-error">Choose a required file or data result. Check the record definition.</p>}
			<ResultShape doc={doc} type={resultType} />
			{resultType === "Receipt" && lead && <p>AO records the lead assignment.</p>}
			{group && <p>Result {node.index + 1} in {group.title}. Results stay in the order shown.</p>}
			{group && <Uses nodes={downstream} />}
		</details>
		{outputMismatch && <button data-repair="Match agent result" disabled={readOnly} className={button} onClick={() => change({ returns: result })}>Match agent result · {result}</button>}
	</div>;
}
