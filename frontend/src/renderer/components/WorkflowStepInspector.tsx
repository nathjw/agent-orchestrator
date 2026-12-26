import { WorkflowEnding } from "./WorkflowEnding";
import type { Definition } from "../lib/workflow-definitions";
import { actionOptions, actionSources, suggest } from "../lib/workflow-composition";
import { replaceNode } from "../lib/workflow-edits";
import { record, type FlowNode } from "../lib/workflow-graph";
import { availableSources, consumers, typeName, validName } from "../lib/workflow-ports";
import { isRecord, type Fields, type Value } from "../lib/workflow-session";
import { ReviewReplacement, WorkflowCalls } from "./WorkflowCalls";
import { Uses } from "./WorkflowSourceLink";
import { dataType, operation } from "../lib/workflow-language";
import { NamedEntry } from "./WorkflowContracts";
import { Expression, Mappings } from "./WorkflowExpression";
import { button, input } from "./WorkflowField";
import type { InspectorProps } from "./WorkflowSettings";

function strings(value: Value) {
	return Array.isArray(value) ? value.map(String) : [];
}

function comparedChoices(reference: string, expression: Value): string[] {
	if (Array.isArray(expression)) return expression.flatMap(item => comparedChoices(reference, item));
	if (!isRecord(expression)) return [];
	const { eq } = expression;
	if (Array.isArray(eq) && eq.length === 2 && eq.includes(reference)) {
		const literal = eq[eq[0] === reference ? 1 : 0];
		if (typeof literal === "string" && !literal.startsWith("$")) return [literal];
	}
	return Object.values(expression).flatMap(item => comparedChoices(reference, item));
}

type Props = InspectorProps & { node: FlowNode; inspect: (definition: Definition) => void; remove: () => void };

export function WorkflowStepInspector({ hostId, projectId, graph, node, doc, catalogue, readOnly, edit, selection, inspect, remove }: Props) {
	const v = node.value;
	const dependents = v.id && node.kind !== "event" ? consumers(graph, v) : [];
	const sources = availableSources(node, doc, catalogue);
	const choices = new Map(node.available.filter(s => Array.isArray(s.choices)).map(s => ["$" + s.id + ".choice", s.choices as Value[]]));
	const context = { doc, sources, readOnly, choices };
	const events = catalogue.contracts.filter(c => c.kind === "event");
	const event = events.find(c => c.name === node.scope.event);
	const actions = actionOptions(catalogue, node.scope);
	const action = actions.find(c => c.name === v.action);
	const bindings = record(v.with);
	const options = strings(v.choices);
	const required = strings(v.requireNotes);
	const initial = record(v.initial);
	const compared = new Set(node.kind === "human" ? dependents.flatMap(n =>
		["with", "transform", "end", "initial", "next", "if", "value"].flatMap(key =>
			comparedChoices("$" + v.id + ".choice", n.value[key]))) : []);
	const nextSources = node.kind === "repeat" ? availableSources({
		available: [...node.available, v, ...node.children[0].nodes.filter(n => n.value.id).map(n => n.value)],
	}, doc, catalogue) : sources;
	function change(value: Fields) {
		if (!readOnly) edit(replaceNode(doc, node, value), { selection, inPlace: true });
	}
	function patch(fields: Fields) { change({ ...v, ...fields }); }
	function endingText(key: string, text: string) {
		const result = { ...v };
		if (text) result[key] = text;
		else delete result[key];
		change(result);
	}
	function decision(names: string[], notes: string[]) {
		const result: Fields = { ...v, choices: names, requireNotes: notes };
		if (!notes.length) delete result.requireNotes;
		change(result);
	}
	function selectField(key: string, title: string, items: string[], changeValue = (name: string) => patch({ [key]: name })) {
		const current = String(v[key] ?? "");
		return <label>{title}
			<select className={input + " w-full"} aria-label={key} disabled={readOnly} value={current} onChange={e => changeValue(e.target.value)}>
				{!items.includes(current) && <option disabled value={current}>{current || "Choose " + key}</option>}
				{items.map(name => <option key={name} value={name}>{operation(name)}</option>)}
			</select>
		</label>;
	}
	return <div className="wf-agent wf-step">
		{(["parallel", "human", "transform", "wait", "event", "call", "action"].includes(node.kind) &&
			(node.kind !== "action" || !!action || !!v.id)) && <label>
			{node.kind === "event" ? "Handler ID" : node.kind === "action" ? "Result ID · Optional" : "Step ID"}
			<input className={input + " w-full"} aria-label="Step ID" value={String(v.id ?? "")} readOnly={readOnly || dependents.length > 0}
				onChange={e => {
					const updated: Fields = { ...v, id: e.target.value };
					if (node.kind === "action" && !updated.id) delete updated.id;
					change(updated);
				}} />

			{v.id && !validName(String(v.id)) && <p className="text-error">Use a letter first, then letters, numbers, underscores or hyphens.</p>}
		</label>}
		<Uses nodes={dependents} call={node.kind === "call" ? String(v.id) : undefined} />
		{node.kind === "call" && <WorkflowCalls {...context} graph={graph} scope={node.scope} catalogue={catalogue} step={v} change={change} inspect={inspect} />}
		{node.kind === "event" && <>
			{selectField("event", "When this happens", events.map(c => c.name))}
			<p>The trigger supplies the current event. Each occurrence can start these steps while the workflow is active.</p>
			{!readOnly && v.event === "ao.reviewBatch" && <ReviewReplacement hostId={hostId} projectId={projectId} catalogue={catalogue} doc={doc} edit={edit} />}
			{!readOnly && <button className={button} onClick={remove}>Remove handler</button>}
		</>}
		{node.kind === "action" && <>
			{actions.length ? selectField("action", "Action", actions.map(c => c.name), name => {
				const contract = actions.find(c => c.name === name)!;
				patch({ action: name, with: suggest(contract.inputs ?? {}, sources, doc, doc, actionSources(contract, event)) });
			}) : <label>Action<input aria-label="action" className={input + " w-full"} disabled={readOnly}
				value={String(v.action)} onChange={e => patch({ action: e.target.value })} /></label>}
			{event && <p>Current event · {operation(event.name)} · {event.result}</p>}
			<Mappings {...context} title="What this step receives" producers={actionSources(action, event)} fields={bindings} expected={action?.inputs} change={fields => patch({ with: fields })} />
			{action && <p>Returns {dataType(action.result)}</p>}
		</>}
		{node.kind === "wait" && <>
			{selectField("wait", "Resume on", events.map(c => c.name))}
			<p>Returns {events.find(c => c.name === v.wait)?.result ?? "an event result"}</p>
		</>}
		{node.kind === "emit" && <>
			{selectField("emit", "Update to send", Object.keys(record(doc.signals)))}
			<p>Declare updates in Workflow settings. For verified updates, pass on the matching event received by this handler.</p>
			<Expression {...context} producers={events.some(e => e.barrier && e.result === record(doc.signals)[String(v.emit)]) ?
				{ "signal value": "event" } : undefined} name="signal value" expected={typeName(record(doc.signals)[String(v.emit)])} value={v.value} change={value => patch({ value })} />
		</>}
		{node.kind === "parallel" && <section>
			<strong>{v.join === "all" ? "Run together · Results stay in the order shown" : "Check join · " + String(v.join ?? "Missing rule")}</strong>
			{node.children[0].nodes.map(branch => <span key={branch.path}>{branch.index + 1}. {branch.title} · {dataType(branch.value.returns ?? branch.detail)}</span>)}
			{v.join !== "all" && !readOnly && <button className={button} onClick={() => patch({ join: "all" })}>Join all branches</button>}
		</section>}
		{node.kind === "transform" && <Mappings {...context} title="Result fields" fields={record(v.transform)} add="field" change={transform => patch({ transform })} />}
		{node.kind === "human" && <>
			<label>Question<textarea className={input + " w-full"} aria-label="human" readOnly={readOnly} value={String(v.human)}
				onChange={e => patch({ human: e.target.value })} /></label>
			<section>
				<strong>Choices</strong>
				{options.map((name, i) => <div key={i} className="grid gap-1">
					<div className="flex gap-1">
						<input aria-label={"Choice " + (i + 1)} className={input + " flex-1"} value={name} readOnly={readOnly || compared.has(name)} onChange={e => {
							const text = e.target.value;
							decision(options.map((s, j) => j === i ? text : s), required.map(s => s === name ? text : s));
						}} />
						{!readOnly && <button aria-label={"Remove choice " + name} disabled={options.length === 1 || compared.has(name)}
							onClick={() => decision(options.filter((_, j) => j !== i), required.filter(k => k !== name))}>Remove</button>}
					</div>
					<label><input type="checkbox" aria-label={"Require notes for " + name} disabled={readOnly}
						checked={required.includes(name)} onChange={e => decision(options, e.target.checked ?
							[...required, name] : required.filter(k => k !== name))} /> Require notes</label>
				</div>)}
				{!readOnly && <NamedEntry name="choice" taken={options} add={name => decision([...options, name], required)} />}
				<p>The decision returns the selected name and notes.</p>
				{!!compared.size && <p>A condition uses this choice. Change that condition before removing the choice.</p>}
			</section>
			<Mappings {...context} title="Evidence" fields={bindings} expected={{ candidate: "Artifact?", previous: "Artifact?" }}
				add="evidence" change={fields => patch({ with: fields })} />
		</>}
		{node.kind === "if" && <section>
			<strong>Continue when</strong>
			<Expression {...context} name="condition" value={v.if} expected="Bool" change={value => patch({ if: value })} />
			<p>True takes Then. False takes Else. An empty Else continues to the next step.</p>
		</section>}
		{node.kind === "repeat" && <>
			<label>Maximum iterations<input className={input + " w-full"} aria-label="Maximum iterations" type="number" min={1} max={10} value={Number(v.repeat) || ""}
				readOnly={readOnly} onChange={e => patch({ repeat: Number(e.target.value) })} /></label>
			<p>An end inside the loop exits the workflow. At the limit, continue to the next step.</p>
			<Mappings {...context} title="Initial state" section="initial" fields={initial} add="state" change={fields => patch({ initial: fields })} />
			<Mappings {...context} title="Next iteration" section="next" fields={record(v.next)} sources={nextSources}
				state={new Map(Object.keys(initial).map(key => [key, nextSources.get("$state." + key)]))}
				change={next => patch({ next })} />
		</>}
		{node.kind === "end" && <>
			<label>Outcome<select className={input + " w-full"} value={isRecord(v.end) ? "success" : String(v.end)} disabled={readOnly}
				onChange={e => e.target.value === "success" ? change({ end: suggest(record(doc.outputs), sources, doc) }) : patch({ end: e.target.value })}>
				<option value="success">Return outputs</option><option value="rejected">Rejected</option>
				<option value="insufficient">Insufficient</option><option value="exhausted">End after the last attempt</option>
			</select></label>
			{isRecord(v.end) ? <Mappings {...context} title="Return values" expected={record(doc.outputs)} fields={v.end}
				change={end => patch({ end })} /> : <>
				<label>What happened?
					<textarea aria-label="What happened?" className={input + " w-full"} rows={3} readOnly={readOnly}
						value={String(v.reason ?? "")} onChange={e => endingText("reason", e.target.value)} />
				</label>
				<label>Suggested next step
					<textarea aria-label="Suggested next step" className={input + " w-full"} rows={3} readOnly={readOnly}
						value={String(v.guidance ?? "")} onChange={e => endingText("guidance", e.target.value)} />
				</label>
				<p>Plain text only. Use up to 500 characters for the reason and 1,000 for the optional suggestion.</p>
				{v.guidance && !String(v.reason ?? "").trim() ? <p role="alert">Add a reason with your suggestion.</p> : null}
				<section aria-label="Run preview" className="space-y-2 rounded-lg border border-border bg-muted/30 p-3">
					<strong>Run preview · {String(v.end)}</strong>
					<WorkflowEnding reason={String(v.reason ?? "")} guidance={String(v.guidance ?? "")} />
				</section>
			</>}
		</>}
	</div>;
}
