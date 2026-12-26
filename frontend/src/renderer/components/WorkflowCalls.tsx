import { inspect as inspectDefinition } from "../lib/workflow-detail";
import { presentationText } from "../lib/workflow-outputs";
import { useQuery } from "@tanstack/react-query";
import { clientForSessionHost } from "../lib/host-clients";
import { apiErrorException } from "../lib/api-error-exception";
import { useWorkflowConnection } from "../hooks/useTaskTypes";
import { WorkflowReviewEvidence } from "./WorkflowReviewEvidence";
import { useState } from "react";
import type { Catalogue, Definition } from "../lib/workflow-definitions";
import { callChoices, callDocument, panelChoices, pinCall, published, reviewSources, signalProblem, suggest } from "../lib/workflow-composition";
import { record, type Graph, type Scope } from "../lib/workflow-graph";
import { conversationPolicy, dataType, port, updateName, versionName } from "../lib/workflow-language";
import { projection, isRecord, type Fields, type Value } from "../lib/workflow-session";
import { WorkflowPicker } from "./WorkflowPicker";
import { button } from "./WorkflowField";
import { Mappings, type ExpressionContext } from "./WorkflowExpression";

type Props = ExpressionContext & {
	catalogue: Catalogue;
	graph: Graph;
	scope: Scope;
	step: Fields;
	change: (step: Fields) => void;
	inspect: (definition: Definition) => void;
};

function signature(fields: Value) {
	return Object.entries(record(fields)).map(([k, type]) => port(k) + " · " + dataType(type)).join(", ") || "None";
}

export function WorkflowCalls({ catalogue, graph, scope, step, change, inspect, ...context }: Props) {
	const { doc, sources, readOnly } = context;
	const [candidate, choose] = useState("");
	const target = published(catalogue, step.call);
	const current = callDocument(target);
	const choices = callChoices(catalogue, doc, scope, step, sources, graph);
	const choice = choices.byRef.get(candidate);
	const selected = choice?.definition;
	const next = callDocument(selected);
	const problem = choice?.blocked || selected?.family?.archived;
	const required = reviewSources(doc, scope, catalogue, graph);
	const proposed = next && suggest(record(next.inputs), sources, doc, next, required);
	const missing = next && Object.entries(record(next.inputs)).filter(([key, type]) =>
		!String(type).endsWith("?") && !Object.hasOwn(record(step.with), key) && !proposed?.[key]).map(([key]) => key);
	const forwarded = Array.isArray(step.forward) ? step.forward.map(String) : [];
	const meta = target && catalogue.calls?.[target.ref];
	const policies = (def: Definition) => scope.event === "ao.reviewTarget" && inspectDefinition(def)?.nodes
		.filter(n => n.kind === "agent").map(n => <p key={n.path}>{n.title} · {conversationPolicy(n.value.session)}</p>);
	const signals = new Set([...Object.keys(record(current?.signals)), ...forwarded]);
	return <>
		{step.call && <section>
			<strong>Use another workflow</strong>
			<span title={String(step.call)}>{versionName(String(step.call), catalogue)}{target?.family?.archived && " · Archived"}</span>
			{target && current && <button className={button} onClick={() => inspect(target)}>Inspect workflow</button>}
		</section>}
		{!readOnly && <section>
			<strong>{step.call ? "Change workflow or version" : "Published workflows"}</strong>
			<WorkflowPicker label="Workflow version" placeholder="Choose a workflow" allowReselect
				value={candidate || String(step.call ?? "")} choices={choices} onChange={choose} />
			{!candidate && <p>This step keeps the version you choose.</p>}
			{selected && next && <>
				<p>Receives {signature(next.inputs)}</p>
				{policies(selected)}
				<p>Returns {signature(next.outputs)}</p>
				{presentationText(selected) && <p>As a Planning task · {presentationText(selected)}. This call returns all outputs.</p>}
				{choice?.manual && <p role="status">{choice.manual}</p>}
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
			<Mappings {...context} doc={current ?? doc} title="What this step receives"
				producers={required} fields={record(step.with)} expected={current && record(current.inputs)}
				change={fields => change({ ...step, with: fields })} />
			{current && <section><strong>What comes back</strong><span>{signature(current.outputs)}</span>
				{target && presentationText(target) && <p>As a Planning task · {presentationText(target)}. This call returns all outputs.</p>}</section>}
			{scope.event === "ao.reviewTarget" && meta?.reviewers && <section>
				<strong>Reviewers in order</strong>
				<span>{meta.reviewers.join(" → ")}</span>
				{target && policies(target)}
				<p>AO can offer these reviewers when you start the task.</p>
			</section>}
			{!!signals.size && <section><strong>Pass updates to the parent workflow</strong>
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
							}} /> {updateName(key, type)} · {dataType(type)}
						{!compatible && <p className="text-error">Declare the same update and type in both workflows.</p>}
					</label>;
				})}
			</section>}
		</>}
	</>;
}

// Implementation convenience. The daemon verifies each candidate with this
// replacement, including ordered local agents and the real AO action contracts.
export function ReviewReplacement({ hostId, projectId, catalogue, doc, edit }: {
 hostId: string; projectId?: string;
	catalogue: Catalogue; doc: Fields; edit: (doc: Fields) => void;
}) {
	const handlers = doc.watch;
	const replacement = projection(catalogue.replacement);
	const call = Array.isArray(replacement?.steps) ? replacement.steps.find(s => isRecord(s) && s.call) : undefined;
	if (!Array.isArray(handlers) || !handlers.some(h => record(h).event === "ao.reviewBatch") ||
		!replacement || !isRecord(call) || !projectId) return null;
	const panels = panelChoices(catalogue, doc, replacement, call);
	if (!panels.families.length) return <p>Publish a compatible review panel in this project first.</p>;
	return <PanelChoice {...{ hostId, projectId, catalogue, doc, edit, panels }} />;
}

function PanelChoice({ hostId, projectId, catalogue, doc, edit, panels }: {
	hostId: string; projectId: string; catalogue: Catalogue; doc: Fields; edit: (doc: Fields) => void;
	panels: ReturnType<typeof panelChoices>;
}) {
	const [panel, choose] = useState("");
	const selected = panels.byRef.get(panel);
	const eligible = selected && !selected.blocked && !selected.definition.family?.archived;
	const source = JSON.stringify(doc);
	const connection = useWorkflowConnection(hostId);
	const check = useQuery({
		queryKey: ["workflow-replacement", hostId, connection, projectId, panel, source],
		enabled: !!eligible, retry: false, gcTime: 0,
		queryFn: async () => {
			const { data, error } = await clientForSessionHost(hostId).POST("/api/v1/projects/{projectId}/workflows", {
				params: { path: { projectId } },
				body: { operation: "replaceReview", base: panel, definition: { ref: String(doc.id), source, revision: 0, published: false } },
			});
			if (!data || error) throw apiErrorException(error);
			if (data.panelWorkflow !== panel || data.definition.ref !== doc.id || !data.definition.document)
				throw new Error("The selection changed. Check the panel again.");
			return data;
		},
	});
	const preview = eligible && !check.isFetching && !check.isError ? check.data : undefined;
	const next = projection(preview?.definition.document);
	const changed = Object.entries(record(next?.inputs)).filter(([name, type]) => record(doc.inputs)[name] === "Artifact?" && type === "Artifact");
	const handler = Array.isArray(next?.watch) && next.watch.find(h => record(h).event === "ao.reviewTarget");
	const steps = record(handler).steps;
	const invocation = Array.isArray(steps) && steps.find(step => record(step).call === panel);
	return <section className="grid min-w-0 gap-2 rounded-lg bg-muted p-3 [overflow-wrap:anywhere]">
		<strong>Your usual reviewers</strong>
		<p>Keep the usual review or choose a published panel for this copy.</p>
		<WorkflowPicker label="Review workflow" placeholder="Choose published panel"
			value={panel} choices={panels} onChange={choose} />
		{check.isFetching && <p role="status">Checking this copy…</p>}
		{check.error && <p role="alert">{check.error.message} Check the connections or wire the call manually.{" "}
			<button type="button" className="underline" onClick={() => void check.refetch()}>Retry</button></p>}
		{preview && next && <>
			<p className="font-medium">{preview.definition.taskType === "implementation" ? "Can start directly from an Implementation task." :
				"Use inside another workflow · This copy cannot start directly from a task."}</p>
			{changed.map(([key]) => <p key={key}>This copy now requires a {key}. A caller such as Design first must supply the approved specification.</p>)}
			<div>{Object.entries(record(record(invocation).with)).map(([key, source]) =>
				<p key={key}>{key} ← {key === "pr" ? "Reserved pull request" : String(source)}</p>)}</div>
			<WorkflowReviewEvidence preview={preview} catalogue={catalogue} />
			{preview.issues?.map(issue => <p role="alert" key={issue}>{issue}</p>)}
			<p>Confirm the GitHub publisher separately at launch.</p>
		</>}
		<button type="button" className={button} disabled={!next} onClick={() => next && edit(next)}>Use this panel</button>
	</section>;
}
