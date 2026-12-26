import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useLayoutEffect, useMemo, useRef, useState } from "react";
import type { TemplateScope } from "../hooks/useAgentTemplates";
import { useCatalogue } from "../hooks/useTaskTypes";
import { apiErrorException } from "../lib/api-error-exception";
import { clientForSessionHost } from "../lib/host-clients";
import { provenance, templateDocument, titleOf } from "../lib/agent-templates";
import { draftKey, versionOf, workflowName, type WorkflowDocument } from "../lib/workflow-definitions";
import { history, propose, title, type Change, type Owner } from "../lib/workflow-detail";
import { conversationPolicy, dataType, expressionName, label } from "../lib/workflow-language";
import { diagnostic, explain, technical } from "../lib/workflow-diagnostics";
import { workflowGraph, type FlowNode } from "../lib/workflow-graph";
import { callChoices } from "../lib/workflow-composition";
import { availableSources, consumers } from "../lib/workflow-ports";
import { record } from "../lib/workflow-graph";
import { projection } from "../lib/workflow-session";
import { panel, subtle } from "./AgentTemplateSummary";
import { AgentComparison } from "./WorkflowAgentChoice";
import { WorkflowComparison } from "./WorkflowComparison";
import { Button } from "./ui/button";

function occurrence(node: FlowNode): string {
	const { lane, parent } = node.scope;
	const position = node.index + 1;
	const segment = lane === "watch" ? "Handler " + position : lane === "parallel" ? "Branch " + position :
		(lane === "then" || lane === "else" ? label(lane) + " · " : "") + "Step " + position;
	return parent ? occurrence(parent) + " · " + parent.title + " → " + segment : segment;
}

export function WorkflowUpdate({ scope, owner, change, taken, edit, close }: {
	scope: TemplateScope; owner: Owner; change: Change; taken: string[];
	edit: (doc: WorkflowDocument) => void; close: () => void;
}) {
	const { catalogue, hostId, projectId, connection } = scope;
	const base = owner.def;
	const linked = change.kind === "template";
	const ref = String(linked ? record(record(owner.doc.agents)[change.alias]).template : change.node.value.call);
	const templates = history(catalogue.templates ?? [], ref);
	const workflows = history(catalogue.definitions, ref);
	const versions = (linked ? templates.filter(t => !t.archived) : workflows.filter(d => !d.family?.archived))
		.filter(d => versionOf(d.ref) > versionOf(ref));
	const [target, choose] = useState(versions.at(-1)?.ref);
	const current = templates.find(t => t.ref === ref);
	const next = templates.find(t => t.ref === target);
	const from = workflows.find(d => d.ref === ref);
	const to = workflows.find(d => d.ref === target);
	const before = linked ? current && templateDocument(current) : projection(from?.document);
	const after = linked ? next && templateDocument(next) : projection(to?.document);
	const nodes = linked ? change.steps : [change.node];
	const shared = linked && nodes.length > 1;
	const call = !linked && target ? callChoices(catalogue, owner.doc, change.node.scope, change.node.value,
		availableSources(change.node, owner.doc, catalogue), owner.graph).byRef.get(target) : undefined;
	const source = !linked && (change.node.scope.lane === "parallel" ? change.node.scope.parent?.value : change.node.value);
	const uses = source ? consumers(owner.graph, source) : [];
	const siblings = linked ? owner.agents.filter(a => a.template === ref && a.alias !== change.alias) : [];
	const [choice, select] = useState("");
	const affected = shared && choice && choice !== "all" ? nodes.filter(n => n.path === choice) : nodes;
	const draft = useMemo(() => target && (!shared || choice)
		? propose(owner, taken, change, target, choice === "all" ? undefined : choice) : undefined,
		[owner, taken, change, target, shared, choice]);
	const proposed = draft?.definition;
	const key = ["workflow-catalogue", hostId, projectId, connection, "update", base.ref, base.revision, proposed?.source];
	const check = useQuery({
		queryKey: key, enabled: !!proposed && !!after, retry: false, refetchOnMount: "always",
		queryFn: async ({ signal }) => {
			const { data, error, response } = await clientForSessionHost(hostId).POST("/api/v1/projects/{projectId}/workflows", {
				signal, params: { path: { projectId } }, body: { operation: "validate", base: base.ref, definition: { ...proposed!, document: undefined } },
			});
			if (error && response?.status === 409) {
				const doc = projection(proposed?.document);
				const graph = doc && workflowGraph(doc);
				const d = diagnostic(error);
				return { problem: technical(apiErrorException(error).message), repair: d && graph && doc && explain(d, doc, graph, catalogue) };
			}
			if (!data || data.definition.ref !== proposed?.ref) throw apiErrorException(error, "Validation unavailable. Reconnect and retry.");
			return { preview: data };
		},
	});
	const cache = useQueryClient();
	const query = useCatalogue(hostId, projectId, false, connection);
	const [busy, setBusy] = useState(false);
	const [failure, fail] = useState("");
	const area = useRef<HTMLDivElement>(null);
	const initial = useRef(catalogue);
	const stale = initial.current !== catalogue || !versions.some(v => v.ref === target);
	useLayoutEffect(() => {
		area.current?.focus({ preventScroll: true });
		area.current?.scrollIntoView?.({ block: "start" });
	}, []);
	async function create() {
		if (!draft || busy || stale) return;
		setBusy(true);
		const refreshed = await query.refetch();
		if (!area.current) return;
		setBusy(false);
		if (area.current.closest("[hidden]")) return;
		const local = cache.getQueryData<WorkflowDocument[]>(draftKey(hostId, projectId));
		if (refreshed.isError || refreshed.data !== catalogue || local?.some(d => d.definition.ref === draft.definition.ref)) {
			fail("Could not confirm the same source and a free draft version. Close this comparison and check the library again.");
			return;
		}
		const path = check.data?.repair?.path;
		edit(path ? { ...draft, selection: path } : draft);
	}
	const preview = check.data?.preview;
	const problem = check.data?.problem;
	const repair = call?.blocked || call?.manual || problem || preview?.issues?.length || (preview && preview.definition.taskType !== base.taskType);
	return <div ref={area} tabIndex={-1} className={panel + " scroll-mt-3 border-status-working/60"}>
		<div className="flex flex-wrap items-center justify-between gap-2">
			<h2 className="font-semibold">{linked && current ? titleOf(current) : workflowName(ref, from)} · v{versionOf(ref)} →{" "}
				<select aria-label="Proposed version" className="rounded border border-border bg-background p-1" value={target} disabled={busy}
					onChange={e => choose(e.target.value)}>{versions.map(v => <option key={v.ref} value={v.ref}>v{versionOf(v.ref)}</option>)}</select>
			</h2>
			<Button size="sm" variant="quiet" onClick={close}>Close comparison</Button>
		</div>
		<p className={subtle}>{ref} → {target} {linked && current && next && " · " + provenance(current) + " → " + provenance(next)}</p>
		{linked && before && after ? <AgentComparison current={before} next={after} /> : <WorkflowComparison catalogue={catalogue} before={before} after={after} />}
		<p><strong>{title(base)}</strong> · {linked ? "Workflow agent " + change.alias : "Call " + change.node.title}</p>
		{siblings.map(a => <p key={a.alias} className={subtle}>{a.alias} stays on v{versionOf(ref)} · {a.steps.map(n => n.title).join(", ") || "Declaration only"}</p>)}
		{(call?.blocked || call?.manual) && <p className="text-error">{call.blocked || call.manual}</p>}
		{!!uses.length && <p>Check the result in {uses.map(n => n.title).join(", ")}</p>}
		{shared && <label>Update{" "}<select className="max-w-full rounded border border-border bg-background p-1" value={choice} disabled={busy} onChange={e => select(e.target.value)}>
			<option value="">Choose affected steps…</option><option value="all">All {nodes.length} steps using {change.alias}</option>
			{nodes.map(n => <option value={n.path} key={n.path}>Only {n.title} · {occurrence(n)}</option>)}
		</select></label>}
		{shared && choice && choice !== "all" && <p>This step gets a separate workflow agent. Other steps keep {change.alias}.</p>}
		{affected.map(n => <div key={n.path}>
			<strong title={n.path}>{n.title}</strong>{linked && " · " + conversationPolicy(n.value.session)}
			{Object.entries(record(after?.inputs)).map(([k, type]) => {
				const value = record(n.value.with)[k];
				return <p key={k}>{k} · {dataType(type)} ← {value !== undefined ? expressionName(value) :
					String(type).endsWith("?") ? "Optional" : <span className="text-error">Required · Connect {k} at {n.title}</span>}</p>;
			})}
			{Object.keys(record(n.value.with)).filter(k => !Object.hasOwn(record(after?.inputs), k)).map(k => <p key={k}>No matching input for {k}</p>)}
		</div>)}
		<p>Other agents, prompts and bindings stay in place. Published versions and existing tasks keep their pins.</p>
		{stale || failure ? <p role="alert">{failure || "The library changed. Reopen the comparison to review the current sources."}</p> :
			!after || !before ? <p>Cannot verify both sources. Check the original binding in the editor.</p> :
			!draft ? <p>{shared && !choice ? "Choose which steps to update." : "No higher draft version available."}</p> :
			check.isFetching ? <p role="status">Checking the proposed workflow…</p> :
			check.isError ? <p role="alert">Validation unavailable. <details><summary>Technical details</summary>{technical(check.error.message)}</details> <button className="underline" onClick={() => check.refetch()}>Retry</button></p> :
			check.data && <>
				{problem && <><p role="alert" className="text-error">{check.data.repair?.message || "Review this draft before publishing."}</p><details><summary>Technical details</summary>{problem}</details></>}
				{preview && <div><strong>Compiles · {preview.definition.taskType ? label(preview.definition.taskType) : "Use inside another workflow"}</strong>
					{preview.issues?.map(issue => <details key={issue}><summary>Check the host setup before publishing</summary>{technical(issue)}</details>)}
					{preview.delivery?.map(d => <p key={d}>Queue · {d}</p>)}
				</div>}
				{base.family?.archived ? <p>Restore this archived workflow before updating it.</p> : <>
					<p>{base.ref.startsWith("ao.") ? "New project copy" : "New local draft"} · {draft.definition.ref}</p>
					<Button disabled={busy} onClick={create}>{busy ? "Checking source…" : repair ? "Open draft for repair" : "Create updated draft"}</Button>
				</>}
			</>}
	</div>;
}
