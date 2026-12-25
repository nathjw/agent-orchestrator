import { useState } from "react";
import type { Catalogue, Definition } from "../lib/workflow-definitions";
import { callDocument, callProblem, pinCall, published, signalProblem, suggest } from "../lib/workflow-composition";
import { record, type Scope } from "../lib/workflow-graph";
import { fits, typeName } from "../lib/workflow-ports";
import { projection, isRecord, type Fields, type Value } from "../lib/workflow-session";
import { button, input } from "./WorkflowField";
import { Mappings, type ExpressionContext } from "./WorkflowExpression";

type Props = ExpressionContext & {
	catalogue: Catalogue;
	scope: Scope;
	step: Fields;
	change: (step: Fields) => void;
	inspect: (definition: Definition) => void;
};

function signature(fields: Value) {
	return Object.entries(record(fields)).map(([k, type]) => k + " · " + typeName(type)).join(", ") || "None";
}

export function WorkflowCalls({ catalogue, scope, step, change, inspect, ...context }: Props) {
	const { doc, sources, readOnly } = context;
	const [candidate, choose] = useState("");
	const target = published(catalogue, step.call);
	const current = callDocument(target);
	const selected = catalogue.definitions.find(d => d.published && !d.family?.archived && d.ref === candidate);
	const next = callDocument(selected);
	const alternatives = catalogue.definitions.filter(d => !d.family?.archived && d.published).map(def => {
		const inputs = record(callDocument(def)?.inputs);
		const needs = Object.values(inputs).some(type => {
			const name = typeName(type);
			return !name.endsWith("?") && !["Text", "Int", "Bool"].includes(name) &&
				![...sources.values()].some(source => fits(source, name, doc));
		});
		return { def, problem: callProblem(def, catalogue, doc, scope, step), needs };
	}).sort((a, b) => Number(!!a.problem) - Number(!!b.problem) || Number(a.needs) - Number(b.needs));
	const problem = selected && callProblem(selected, catalogue, doc, scope, step);
	const proposed = next && suggest(record(next.inputs), sources, doc);
	const missing = next && Object.entries(record(next.inputs)).filter(([key, type]) =>
		!String(type).endsWith("?") && !Object.hasOwn(record(step.with), key) && !proposed?.[key]).map(([key]) => key);
	const forwarded = Array.isArray(step.forward) ? step.forward.map(String) : [];
	const meta = target && catalogue.calls?.[target.ref];
	const signals = new Set([...Object.keys(record(current?.signals)), ...forwarded]);
	return <>
		{step.call && <section>
			<strong>Pinned version</strong>
			<span>{String(step.call)}{target?.family?.archived && " · Archived"}</span>
			{target && current && <button className={button} onClick={() => inspect(target)}>Inspect workflow</button>}
		</section>}
		{!readOnly && <section>
			<strong>{step.call ? "Replace pinned version" : "Published workflows"}</strong>
			<select className={input} aria-label="Workflow version" value={candidate} onChange={e => choose(e.target.value)}>
				<option value="">Choose a version</option>
				{alternatives.map(({ def, problem, needs }) => <option key={def.ref} value={def.ref} disabled={!!problem}>
					{def.family?.name && def.family.name + " · "}{def.ref}{problem ? " · Unavailable" : needs ? " · Check inputs" : ""}
				</option>)}
			</select>
			{alternatives.some(a => a.problem) && <details>
				<summary>Why are some unavailable?</summary>
				{alternatives.map(({ def, problem }) => problem && <p key={def.ref}>{def.ref} · {problem}</p>)}
			</details>}
			{!candidate && <p>Publish missing versions in this project. A new version never updates existing calls.</p>}
			{selected && next && <>
				<p>Receives {signature(next.inputs)}</p>
				<p>Returns {signature(next.outputs)}</p>
				{!!missing?.length && <p>Connect after pinning · {missing.join(", ")}</p>}
				{next.signals && <p>Signals · {signature(next.signals)}</p>}
				<button className={button} onClick={() => inspect(selected)}>Inspect {candidate}</button>
				<button className={button} disabled={!!problem} onClick={() => {
					change(pinCall(step, selected, scope, catalogue, doc, sources));
					choose("");
				}}>{step.call ? "Replace with " : "Insert "}{candidate}</button>
			</>}
		</section>}
		{step.call && <>
			<Mappings {...context} title="Arguments" fields={record(step.with)} expected={current && record(current.inputs)}
				change={fields => change({ ...step, with: fields })} />
			{current && <section><strong>Returns</strong><span>{signature(current.outputs)}</span></section>}
			{scope.event === "ao.reviewTarget" && meta?.reviewers && <section>
				<strong>Reviewer order</strong>
				<span>{meta.reviewers.join(" → ")}</span>
				<p>Match the enabled roster in this order when selecting the task.</p>
			</section>}
			{!!signals.size && <section><strong>Forward signals</strong>
				{[...signals].map(key => {
					const type = record(current?.signals)[key];
					const checked = forwarded.includes(key);
					const compatible = !!current && !signalProblem(doc, current, key, meta?.signals);
					return <label key={key}>
						<input type="checkbox" disabled={readOnly || !checked && !compatible} checked={checked}
							onChange={() => {
								const forward = checked ? forwarded.filter(k => k !== key) : [...forwarded, key];
								const next = { ...step, forward } as Fields;
								if (!forward.length) delete next.forward;
								change(next);
							}} /> {key} · {typeName(type)}
						{!compatible && <p className="text-error">Check the caller’s signals and the callee’s emitted values.</p>}
					</label>;
				})}
			</section>}
		</>}
	</>;
}

// Implementation convenience. The daemon verifies each candidate with this
// replacement, including ordered custom roles and the real AO action contracts.
export function ReviewReplacement({ catalogue, doc, edit }: {
	catalogue: Catalogue; doc: Fields; edit: (doc: Fields) => void;
}) {
	const [panel, choose] = useState("");
	const handlers = doc.watch;
	const replacement = projection(catalogue.replacement);
	const call = Array.isArray(replacement?.steps) ? replacement.steps.find(s => isRecord(s) && s.call) : undefined;
	if (!Array.isArray(handlers) || handlers.filter(h => record(h).event === "ao.reviewBatch").length !== 1 ||
		!handlers.some(h => {
			const { event, steps } = record(h);
			return event === "ao.reviewBatch" && Array.isArray(steps) && steps.length === 1 &&
				record(steps[0]).action === "ao.requestNativeReview";
		}) ||
		!replacement || !isRecord(call)) return null;
	const panels = catalogue.definitions.filter(d => !d.family?.archived && d.published && catalogue.calls?.[d.ref]?.reviewers?.length &&
		!catalogue.calls[d.ref].panelIssue && !catalogue.calls[d.ref].dependencies?.includes(String(doc.id)));
	const reviewers = panels.find(d => d.ref === panel) && catalogue.calls?.[panel]?.reviewers;
	return <section className="grid min-w-0 gap-2 rounded-lg bg-muted p-3">
		<strong>Native review</strong>
		<p>Keep the current handler or require a plan and replace it on this copy.</p>
		{panels.length ? <>
			<select aria-label="Review workflow" className={input} value={panel} onChange={e => choose(e.target.value)}>
				<option value="">Choose published panel</option>
				{panels.map(d => <option key={d.ref} value={d.ref}>{d.family?.name && d.family.name + " · "}{d.ref}</option>)}
			</select>
			{reviewers && <>
				<span>{reviewers.join(" → ")}</span>
				<p>Reserve the target → call the panel → submit one combined review. Match the roster and confirm publication when selecting the task.</p>
			</>}
			<button className={button} disabled={!reviewers} onClick={() => {
				if (!reviewers) return;
				call.call = panel;
				call.roster = reviewers;
				edit({ ...doc, inputs: { ...record(doc.inputs), plan: "Artifact" },
					watch: handlers.map(h => record(h).event === "ao.reviewBatch" ? replacement : h) });
			}}>Replace native review with panel</button>
		</> : <p>Publish a compatible review panel in this project first.</p>}
		{Object.entries(catalogue.calls ?? {}).map(([ref, meta]) => !published(catalogue, ref)?.family?.archived && meta.panelIssue &&
			<details key={ref}><summary>Check {ref}</summary>
				{meta.reviewers?.length && <p>Wire this panel manually. It cannot use the replacement handler.</p>}
				{meta.panelIssue}</details>)}
	</section>;
}
