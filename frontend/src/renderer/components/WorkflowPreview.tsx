import { presentationText } from "../lib/workflow-outputs";
import type { components } from "../../api/schema";
import { requirementText } from "./WorkflowBriefing";
import { type Catalogue, type Definition } from "../lib/workflow-definitions";
import { modelIdLabel } from "../lib/model-labels";
import { label, workflowGraph, type FlowNode, type Graph, type Scope } from "../lib/workflow-graph";
import { setupRepair, technical } from "../lib/workflow-diagnostics";
import { conversationPolicy, dataType, operation, versionName } from "../lib/workflow-language";
import { formatSource, identityOf, projection } from "../lib/workflow-session";

// Paths locate the current selection, but indices shift after an edit.
// Match only among siblings of the same parent and branch.
export function compareSteps(before: Graph, after: Graph, strict = false) {
	const previous = new Map<FlowNode, FlowNode>();
	const removed: FlowNode[] = [];
	const moved = new Set<FlowNode>();
	function remove(node: FlowNode) {
		removed.push(node);
		for (const child of node.children) child.nodes.forEach(remove);
	}
	function compare(old: Scope, current: Scope) {
		const key = (n: FlowNode) => n.value.id ? "id:" + n.value.id : identityOf(n.value);
		const unmatched = new Set(old.nodes);
		const byKey = new Map<string, FlowNode[]>();
		for (const node of old.nodes) {
			const id = key(node);
			const group = byKey.get(id) ?? [];
			group.push(node);
			byKey.set(id, group);
		}
		const counts = new Map<string, number>();
		for (const node of current.nodes) counts.set(key(node), (counts.get(key(node)) ?? 0) + 1);
		for (const node of current.nodes) {
			if (strict && (counts.get(key(node)) !== 1 || byKey.get(key(node))?.length !== 1)) continue;
			const match = byKey.get(key(node))?.shift();
			if (!match) continue;
			unmatched.delete(match);
			previous.set(node, match);
			for (const child of node.children) {
				const prior = match.children.find(c => c.lane === child.lane);
				if (prior) compare(prior, child);
			}
		}
		// A modified anonymous step has no reliable identity. Leave its
		// removal ambiguous and show the field comparison instead.
		const unknown = current.nodes.some(n => !n.value.id && !previous.has(n));
		for (const node of unmatched) if (strict || node.value.id || !unknown) remove(node);
		const retained = old.nodes.filter(n => !unmatched.has(n));
		current.nodes.filter(n => previous.has(n)).forEach((node, i) => {
			if (previous.get(node) !== retained[i]) moved.add(node);
		});
	}
	compare(before.main, after.main);
	compare(before.watch, after.watch);
	return { previous, removed, moved };
}

export function WorkflowPreview({ preview, original, draft, graph, locate, catalogue }: {
	catalogue: Catalogue;
	preview: components["schemas"]["WorkflowPreview"];
	original?: Definition;
	draft: Definition;
	graph?: Graph;
	locate?: (path: string, field?: string, agent?: string) => void;
}) {
	const defaults = projection(original?.document ?? original?.source);
	const before = defaults && preview.changes?.length ? workflowGraph(defaults) : undefined;
	const doc = projection(draft.document);
	const calls = preview.calls?.filter(ref => ref !== draft.ref) ?? [];
	const task = preview.definition.taskType;
	const comparison = before && graph && compareSteps(before, graph);
	const changes = graph && [...graph.nodes.values()].flatMap(n => {
		const old = comparison?.previous.get(n);
		const moved = comparison?.moved.has(n);
		if (old && !moved && identityOf(old.value) === identityOf(n.value)) return [];
		if (!old && !before && !["call", "event", "human", "parallel", "repeat"].includes(n.kind)) return [];
		return <button className="block text-left hover:underline" key={n.path} onClick={() => locate?.(n.path)}>
			{moved && "Moved · "}{old && old.title !== n.title && old.title + " → "}{n.title} · {n.detail}
			{n.kind === "agent" && <> · {old && old.value.session !== n.value.session && conversationPolicy(old.value.session) + " → "}{conversationPolicy(n.value.session)}</>}
		</button>;
	});
	return <div className="wf-agent mt-2 text-[13px]">
		{preview.issues?.map((issue, i) => {
			const owner = preview.issueOwners?.find(o => o.index === i);
			const repair = graph && owner && setupRepair(graph, catalogue, draft.ref, owner.workflow, owner.agent);
			return <section key={i}>
				<p role="alert" className="text-error">{repair?.message ?? "Check the host setup before publishing."}</p>
				{repair?.path && <button className="underline" onClick={() => locate?.(repair.path!, repair.field, repair.agent)}>Fix here</button>}
				<details><summary>Technical details</summary>{technical(issue)}</details>
			</section>;
		})}
		<section>
			<strong>{task ? label(task) + " task" : "Use inside another workflow"}</strong>
			{presentationText(preview.definition) && <p>{presentationText(preview.definition)}</p>}
			{Object.entries(preview.definition.requirements ?? {}).map(([key, r]) => <p key={key}>{label(key)} · {requirementText(r)}</p>)}
			{!task && <p>This version cannot start a task directly.</p>}
			{preview.maxTurns > 0 && <p>Up to {preview.maxTurns} initial agent assignments. This does not predict total turns, time or cost.</p>}
			{preview.width > 1 && <p>Up to {preview.width} branches run together.</p>}
			{preview.reactive && <p>Events can repeat. Later events and retries are outside the initial count.</p>}
			{preview.delivery?.map(rule => <div key={rule}>Queue release · {rule}</div>)}
		</section>
		<section>
			<strong>{original && preview.changes?.length ? "Changes from " + original.ref : "Version · " + draft.ref}</strong>
			{original && !preview.changes?.length && <p>No changes since the saved version.</p>}
			{changes}
			{comparison?.removed.map(n =>
				<span key={n.path}>Removed · {n.title}</span>)}
			{preview.changes?.map(k => <details key={k}>
				<summary>{label(k)} · Compare fields</summary>
				<pre className="whitespace-pre-wrap">Before{"\n"}{formatSource(defaults?.[k]) || "—"}
					{"\n"}After{"\n"}{formatSource(doc?.[k]) || "—"}</pre>
			</details>)}
		</section>
		{!!calls.length && <section><strong>Pinned workflows</strong>{calls.map(ref => <span key={ref}>{versionName(ref, catalogue)}{catalogue.archived?.some(d => d.ref === ref) && " · Archived"}</span>)}</section>}
		{(task || preview.panelRoles || preview.usesLead) && <section>
			<strong>Checked at selection</strong>
			{preview.usesLead && <p>The task supplies the lead and its permissions.</p>}
			{preview.actions?.includes("ao.requestNativeReview") && <span>Your usual reviewers</span>}
			{preview.panelRoles && <p>Reviewers in order · {preview.panelRoles.join(" → ")}. AO can offer this panel for the task.</p>}
			{preview.actions?.includes("ao.submitReview") && <p>Automatic passes can start {preview.panelRoles?.length} reviewers plus corrections. Confirm the GitHub publisher separately to post one combined comment.</p>}
			{preview.workflowPublisher && <p>GitHub publisher · @{preview.workflowPublisher.login}</p>}
			{(task === "implementation" || preview.panelRoles) && <p>Auto Review and Auto Merge stay separate on the task or queue item. Publishing grants no provider access.</p>}
		</section>}
		<section>
			{!!preview.readers?.length && <strong>Agents on this host</strong>}
			{preview.readers?.map(r => <details key={JSON.stringify([r.workflow,r.role])}>
				<summary>{r.workflow && versionName(r.workflow, catalogue)} · {r.role} · {r.template ? versionName(r.template, catalogue, true) : "Independent agent"} · {r.harness} · {modelIdLabel(r.model)} · {r.effort}</summary>
				{preview.assignments?.filter(a => a.workflow === r.workflow && a.agent === r.role).map(a =>
					<p key={a.path}>{label(a.step)} · {conversationPolicy(a.session)}</p>)}
				<p className="whitespace-pre-wrap">{r.instructions}</p>
				{preview.readerContracts?.filter(c => c.workflow === r.workflow && c.role === r.role).map(c => <div key={c.role}>
					<p>{Object.entries(c.inputs ?? {}).map(([k, t]) => k + " · " + dataType(t)).join(", ")} → {dataType(c.returns)}</p>
					<p className="font-mono text-xs">{c.output}</p>
				</div>)}
			</details>)}
			{(!!preview.bindings?.length || !!preview.actions?.length) && <details><summary>Technical details · Connections and actions</summary>
				{preview.bindings?.map((b, i) => <p key={i}>{technical(b)}</p>)}
				{preview.actions?.map((a, i) => <p key={i}>{operation(a)}</p>)}
			</details>}
		</section>
	</div>;
}
