import { conversationPolicy } from "../lib/workflow-language";
import { presentationText } from "../lib/workflow-outputs";
import { WorkflowTry } from "./WorkflowTry";
import { skipToken, useMutationState, useQuery } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { taskTypeLabels, useTaskTypes } from "../hooks/useTaskTypes";
import type { WorkflowWrite } from "../hooks/useWorkflowEditor";
import { requirementText } from "./WorkflowBriefing";
import { draftKey, familyOf, nextVersion, versionOf, workflowName, type Catalogue, type Definition, type WorkflowDocument } from "../lib/workflow-definitions";
import { createVersion, history, inspect, title, type Owner } from "../lib/workflow-detail";
import { label, record, type FlowNode } from "../lib/workflow-graph";
import { dirty, projection } from "../lib/workflow-session";
import { titleOf } from "../lib/agent-templates";
import { nodeIcon } from "./WorkflowThumbnail";
import { Button } from "./ui/button";
import { Pressable } from "./ui/pressable";
import { panel, subtle } from "./AgentTemplateSummary";
import { WorkflowConnections, type DetailProps } from "./WorkflowConnections";
import { WorkflowActivity } from "./WorkflowActivity";
import { WorkflowComparison } from "./WorkflowComparison";
import { ArrowRight, Workflow } from "./app-icons";

const tabs = ["Overview", "Versions", "Connections", "Recent runs"] as const;
export function WorkflowDetail({ initial, connections, ...props }: DetailProps & { initial: string; connections?: boolean }) {
	const { scope, actions, active } = props;
	const { catalogue, hostId, projectId } = scope;
	const [ref, choose] = useState(initial);
	const [tab, select] = useState<typeof tabs[number]>(connections ? "Connections" : "Overview");
	const versions = history(catalogue.definitions, ref);
	const def = versions.find(d => d.ref === ref);
	const owner = useMemo(() => def && inspect(def), [def]);
	const key = draftKey(hostId, projectId);
	const { data: local = [] } = useQuery<WorkflowDocument[]>({ queryKey: key, queryFn: skipToken, gcTime: Infinity });
	const pending = useMutationState({ filters: { mutationKey: key, status: "pending" }, select: m => (m.state.variables as WorkflowWrite).snapshot });
	const taken = [...catalogue.definitions.map(d => d.ref), ...local.map(d => d.definition.ref), ...pending.map(s => s.definition.ref),
		...catalogue.retired ?? [], ...catalogue.reserved ?? []];
	const contract = catalogue.calls?.[ref];
	const task = def?.taskType === "planning" || def?.taskType === "implementation" ? def.taskType : undefined;
	const available = !!task && !!contract && !!owner && !def?.family?.archived && !!actions.start;
	const types = useTaskTypes(hostId, available && active);
	const supported = available && !types.isError && types.data?.some(t => t.type === task);
	if (!def) return <p className="p-4" role="alert">Published version unavailable · {ref}. Return to the library and check the project.</p>;
	const project = !ref.startsWith("ao.");
	const older = versions[0] !== def;
	const drafts = catalogue.definitions.filter(d => !d.published && familyOf(d.ref) === familyOf(ref));
	const localDrafts = local.filter(d => familyOf(d.definition.ref) === familyOf(ref) && !d.definition.published &&
		(!("past" in d) || dirty(d) || d.conflict || drafts.some(r => r.ref === d.definition.ref && r.revision === d.definition.revision)));
	const resume = [...localDrafts, ...drafts.filter(d => !localDrafts.some(l => l.definition.ref === d.ref)).map(definition => ({ definition }))];
	const create = () => {
		const draft = createVersion(def, taken);
		if (draft) actions.edit(draft);
	};
	const explanation = def.family?.archived ? "Archived · Restore the family to use it for new work." :
		def.inspectionIssue ? "Could not validate this version · " + def.inspectionIssue :
		!owner || !contract ? "Readiness unavailable. Inspect the map or source and validate a draft." :
		!def.taskType ? "Use in a workflow · A calling step supplies the inputs below." :
		!task || !actions.start || types.isError ? "Task launch unavailable on this host." :
		types.isPending ? "Checking task support…" : !supported ? "This host does not support this task type." : "";
	return <div className="@container min-h-0 flex-1 overflow-auto [overflow-wrap:anywhere]">
		<div className="mx-auto max-w-6xl space-y-4 p-4 @2xl:p-7">
			<div className="flex flex-wrap items-start justify-between gap-3">
				<div className="flex min-w-0 flex-1 basis-72 gap-3">
					<span className="mt-1 self-start rounded-xl bg-status-working/10 p-2 text-status-working"><Workflow className="size-6" /></span>
					<div><h1 className="text-xl font-semibold tracking-tight">{workflowName(ref, def)}</h1>
						{def.family?.description && <p className="my-1">{def.family.description}</p>}
						<p className={subtle}>{project ? "Project" : "Built-in"} · {ref} · {contract && owner ? task ? taskTypeLabels[task] + " task" : def.taskType || "Reusable only" : "Unverified"}</p>
					</div>
				</div>
				<div className="flex max-w-full flex-wrap items-center gap-2">
					<WorkflowTry key={JSON.stringify([hostId, projectId, scope.connection, ref])} scope={scope} definition={def}
						repair={() => actions.edit({ definition: def })} />
					<label>Version <select aria-label="Workflow version" className="rounded-md border border-border bg-background px-2 py-1.5" value={ref} onChange={e => choose(e.target.value)}>
						{versions.map(d => <option value={d.ref} key={d.ref}>v{versionOf(d.ref)}</option>)}
					</select></label>
					{project && owner && !def.family?.archived && nextVersion(ref, taken) &&
						<Button variant="outline" size="sm" onClick={create}>{older ? "Restore as new version" : "Edit workflow"}</Button>}
					{supported && <Button onClick={() => actions.start?.(def)}>Start task</Button>}
				</div>
			</div>
			{explanation && <p className="rounded-lg bg-muted px-3 py-2">{explanation}</p>}
			{resume.length > 0 && <div className="flex flex-wrap gap-2">{resume.map((d,i) => <Button key={i} size="sm" variant="outline"
				disabled={pending.some(s => s.definition.ref === d.definition.ref)} onClick={() => actions.edit(d)}>Resume v{versionOf(d.definition.ref)}</Button>)}</div>}
			<nav aria-label="Workflow details" className="flex flex-wrap gap-x-3 border-b border-border @lg:gap-x-6">
				{tabs.map(t => <Pressable key={t} className="border-b-2 border-transparent py-2 text-xs font-medium text-muted-foreground aria-pressed:border-foreground aria-pressed:text-foreground @lg:text-sm"
					aria-pressed={tab === t} onClick={() => select(t)}>{t}</Pressable>)}
			</nav>
			<div key={ref} className="space-y-4">
				{tab === "Overview" && <Overview owner={owner} catalogue={catalogue} def={def} map={() => actions.edit({ definition: def })} />}
				{tab === "Versions" && <Versions catalogue={catalogue} versions={versions} def={def} choose={choose} />}
				{tab === "Connections" && (owner ? <WorkflowConnections {...props} owner={owner} taken={taken} /> : <p>Connections unavailable for this source.</p>)}
				{tab === "Recent runs" && <div className={panel}><WorkflowActivity active={active} scope={scope} target={ref} runs open={actions.activity} /></div>}
			</div>
		</div>
	</div>;
}

function Versions({ catalogue, versions, def, choose }: { catalogue: Catalogue; versions: Definition[]; def: Definition; choose: (ref: string) => void }) {
	const choices = versions.filter(d => d !== def);
	const [base, select] = useState(choices.find(d => versionOf(d.ref) < versionOf(def.ref))?.ref ?? choices[0]?.ref);
	const from = choices.find(d => d.ref === base);
	return <div className="grid items-start gap-4 @2xl:grid-cols-[190px_1fr]">
		<div className={panel}>
			<h2 className="font-semibold">Published versions</h2>
			<div className="flex flex-wrap gap-1 @2xl:flex-col">{versions.map(d => <Button size="sm" variant={d === def ? "outline" : "quiet"}
				key={d.ref} aria-pressed={d === def} onClick={() => choose(d.ref)}>Version {versionOf(d.ref)}</Button>)}</div>
			<p className={subtle}>Showing versions available on this host.</p>
		</div>
		<section className={panel}>
			<h2 className="font-semibold">Compare versions</h2>
			{!choices.length ? <p>Only one published version is available.</p> : <>
				<label>Compare from <select className="rounded border border-border bg-background px-2 py-1" value={base} onChange={e => select(e.target.value)}>
					{choices.map(d => <option key={d.ref} value={d.ref}>v{versionOf(d.ref)}</option>)}
				</select></label> → v{versionOf(def.ref)}
				<WorkflowComparison catalogue={catalogue} before={projection(from?.document)} after={projection(def.document)} />
			</>}
		</section>
	</div>;
}

function Overview({ catalogue, owner, def, map }: { catalogue: Catalogue; owner?: Owner; def: Definition; map: () => void }) {
	const contract = catalogue.calls?.[def.ref];
	const published = new Map(catalogue.definitions.filter(d => d.published).map(d => [d.ref, d]));
	const children = new Map<string, Owner>();
	function expand(current: Owner) {
		for (const call of current.calls) {
			const target = published.get(String(call.value.call));
			if (!target || children.has(target.ref) || children.size >= 128) continue;
			const child = inspect(target);
			if (child) { children.set(target.ref, child); expand(child); }
		}
	}
	if (owner) expand(owner);
	const describe = (n: FlowNode) => {
		if (n.kind === "call") {
			const child = children.get(String(n.value.call));
			return child ? title(child.def) + (catalogue.calls?.[child.def.ref]?.lead ? " · Task lead" : "") : n.detail + " · Unavailable";
		}
		if (n.kind === "agent") {
			const a = owner?.agents.find(a => a.alias === n.value.agent);
			const t = catalogue.templates?.find(t => t.published && t.ref === a?.template);
			return n.value.agent === "task.lead" ? "Task lead" : (t ? titleOf(t) + " v" + versionOf(t.ref) :
				a?.template ? String(a.template) : a ? "Independent agent · " + a.alias : n.detail) + " · " + conversationPolicy(n.value.session);
		}
		if (n.kind === "transform" && n.sources.length && Object.values(record(n.value.transform)).every(v => Array.isArray(record(v).concat))) return "Combine " + n.sources.map(s => label(s.replace(/^\$(in\.)?/, ""))).join(" and ");
		return n.detail;
	};
	const flow = owner?.graph.main.nodes ?? [];
	const lead = flow.findIndex(n => n.value.agent === "task.lead" ||
		n.kind === "call" && catalogue.calls?.[String(n.value.call)]?.lead);
	const precedesLead = (o: Owner) => lead > 0 && flow.slice(0, lead).some(n => n.value.call === o.def.ref);
	return <>
		<section className={panel}>
			<div className="flex flex-wrap items-center justify-between gap-2">
				<h2 className="font-semibold">How it works</h2>
				<Button variant="outline" size="sm" onClick={map}>Open full map</Button>
			</div>
			{!owner ? <p>Map unavailable. Inspect the original source in the editor.</p> :
				<ol className="flex flex-col gap-2 rounded-lg bg-muted/50 p-3 @3xl:flex-row @3xl:flex-wrap">
					{flow.slice(0, 10).map((n, i) => {
						const Icon = nodeIcon(n);
						return <li key={n.path} className="flex min-w-0 flex-col items-center gap-2 @3xl:min-w-32 @3xl:flex-1 @3xl:flex-row">
							{i > 0 && <ArrowRight className="size-4 shrink-0 text-muted-foreground @max-3xl:rotate-90" />}
							<div className="w-full min-w-0 space-y-1 rounded-lg border border-border bg-surface p-3">
								<Icon className="size-4 text-status-working" />
								<strong className="block">{n.title}</strong>
								<p className={subtle}>{n.kind === "parallel" ? "In parallel · " + n.detail : describe(n)}</p>
								{n.children.flatMap(c => c.nodes.slice(0,4).map(child => <p key={child.path} className="border-t border-border pt-1 text-xs">
									{n.kind === "if" && label(c.lane) + " · "}{child.title} · {describe(child)}</p>))}
							</div>
						</li>;
					})}
					{flow.length > 10 && <li>+ {flow.length - 10} more steps on the map</li>}
				</ol>}
			{owner && [owner, ...children.values()].map(o => {
				const important = o.nodes.filter(n => n.kind === "human" || n.kind === "repeat" || n.kind === "end" && typeof n.value.end === "string");
				if (!important.length && !o.graph.watch.nodes.length) return null;
				const stops = important.filter(n => n.kind === "end");
				return <div key={o.def.ref} className="space-y-1">
					<strong>{title(o.def)}</strong>
					{!!o.graph.watch.nodes.length && <details className={subtle}><summary>While running · {o.graph.watch.nodes.length} event handlers</summary>
						{o.graph.watch.nodes.map(n => <p key={n.path}>{n.title} → {n.children[0]?.nodes.map(node => node.kind === "call" ? describe(node) : node.title).join(" → ")}</p>)}
					</details>}
					{important.filter(n => n.kind !== "end").map(n => <p key={n.path}>{n.kind === "human" ? "You decide · " + n.title + " · " + [n.value.choices].flat().join(" / ") : n.title}</p>)}
					{!!stops.length && <p>Can stop here ({stops.map(n => String(n.value.end)).join(", ")}). {precedesLead(o) && stops.some(n => n.value.end === "rejected") && stops.some(n => n.value.end === "exhausted") ? "Rejection or reaching the limit can stop the workflow before the task lead starts." : "Later steps may never start."}</p>}
				</div>;
			})}
		</section>
		{owner && <div className="grid items-start gap-4 @2xl:grid-cols-2">
			<section className={panel}><h2 className="font-semibold">{def.taskType ? "What you supply" : "What the caller supplies"}</h2>
				{!Object.keys(owner.graph.inputs).length && <p>No declared inputs.</p>}
				{Object.entries(owner.graph.inputs).map(([k,v]) => <p key={k}>{label(k)} · {def.requirements?.[k] ? requirementText(def.requirements[k]) : String(v)}</p>)}
				{owner.agents.filter(a => !a.template && a.steps.length).map(a => <p key={a.alias}>Independent agent · {a.alias} · {a.steps.map(n => n.title).join(", ")}</p>)}
			</section>
			<section className={panel}><h2 className="font-semibold">Can return on success</h2>
				{presentationText(def) && <p>{presentationText(def)}</p>}
				{Object.entries(owner.graph.outputs).map(([k,v]) => <p key={k}>{label(k)} · {v === "Artifact" ? "File" : v === "Settlement" ? "Task completion result" : String(v)}</p>)}
				{!Object.keys(owner.graph.outputs).length && <p>No declared outputs.</p>}
				{contract && def.taskType && <><strong className="block">Queue delivery</strong>
					<p>{contract.queueIssue || (def.taskType === "planning" ? "After explicit plan acceptance" : "When ready for human review")}</p>
					{def.taskType === "implementation" && <p>Auto Merge · {contract.mergeIssue || "After confirmed merge"}</p>}</>}
				{!!contract?.signals?.length && <p>Events · {contract.signals.map(label).join(", ")}</p>}
			</section>
		</div>}
	</>;
}
