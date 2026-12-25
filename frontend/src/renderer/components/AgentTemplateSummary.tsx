import { useTemplateUses, type TemplateScope } from "../hooks/useAgentTemplates";
import { provenance, sampleData, settingsOf, signature, templateDocument, templateFamilies, titleOf, type Template } from "../lib/agent-templates";
import { versionOf, workflowName, type Definition } from "../lib/workflow-definitions";
import { indexWorkflows, routeName, routes } from "../lib/workflow-detail";
import { agentLabel } from "../lib/agent-options";
import { record } from "../lib/workflow-graph";
import { dataType } from "../lib/workflow-language";
import { formatSource, type Fields } from "../lib/workflow-session";
import { Bot, ArrowUpRight } from "./app-icons";
import { Pressable } from "./ui/pressable";
import { ResultShape } from "./WorkflowContracts";

export const panel = "min-w-0 space-y-3 rounded-xl border border-border bg-surface p-4 shadow-sm";
export const subtle = "text-xs text-muted-foreground";
export const codeBlock = "whitespace-pre-wrap rounded-lg bg-muted/60 p-3 text-xs [overflow-wrap:anywhere]";

export function TemplateList({ templates, search, archived, choose }: {
	templates: Template[]; search: string; archived?: boolean; choose: (template: Template) => void;
}) {
	const groups = templateFamilies(templates, search, archived);
	return <div className="grid divide-y divide-border @3xl:grid-cols-2 @3xl:gap-x-5">
		{groups.map(({ best, versions }) => {
			const d = templateDocument(best);
			return <div key={best.ref} className="min-w-0 py-1">
				<Pressable className="flex w-full items-start gap-3 rounded-lg p-2 text-left hover:bg-muted" onClick={() => choose(best)}>
					<span className="rounded-lg bg-status-working/10 p-2 text-status-working"><Bot className="size-4" /></span>
					<span className="min-w-0 flex-1 space-y-1 [overflow-wrap:anywhere]">
						<span className="block font-semibold">{titleOf(best)} · v{versionOf(best.ref)}</span>
						<span className="block">{best.description || "No description"}</span>
						<span className={"block " + subtle}>{provenance(best)} · {best.ref}{d && " · " + settingsOf({ ...d, harness: agentLabel(String(d.harness)) || d.harness })}</span>
						{d && <span className={"block " + subtle}>{signature(d)}</span>}
					</span>
					<ArrowUpRight className="mt-1 size-4 shrink-0 text-muted-foreground" />
				</Pressable>
				{versions.length > 1 && <details className="ml-13 pb-2 text-xs">
					<summary className="cursor-pointer">All versions ({versions.length})</summary>
					{versions.map(t => <Pressable key={t.ref} className="block py-1 text-left underline" onClick={() => choose(t)}>
						{titleOf(t)} · {t.ref}
					</Pressable>)}
				</details>}
			</div>;
		})}
		{!groups.length && <p className="p-4">No matching templates.</p>}
	</div>;
}

export function TemplateSummary({ doc }: { doc: Fields }) {
	return <div className="min-w-0 space-y-3 [overflow-wrap:anywhere]">
		<p>{String(doc.description ?? "")}</p>
		<p>{settingsOf(doc)}</p>
		<div><strong>Instructions</strong><p className="mt-1 whitespace-pre-wrap leading-relaxed">{String(doc.instructions ?? "")}</p></div>
		<div><strong>What it receives</strong>
			{Object.entries(record(doc.inputs)).map(([key, type]) => <div key={key}>
				{key} · {dataType(type)}<ResultShape doc={doc} type={String(type)} />
			</div>)}
			{!Object.keys(record(doc.inputs)).length && <p>No inputs</p>}
		</div>
		<div><strong>Returns · {dataType(doc.returns)}</strong><ResultShape doc={doc} type={String(doc.returns)} /></div>
		<details><summary>Complete YAML</summary><pre className={codeBlock}>{formatSource(doc)}</pre></details>
	</div>;
}

export function DataExample({ doc }: { doc: Fields }) {
	return <div className="space-y-2"><strong>Example data</strong>
		<pre className={codeBlock}>{formatSource(sampleData(doc))}</pre>
		<p className={subtle}>Illustrative values only. The host checks your contract before publication.</p>
	</div>;
}

export function TemplateUses({ scope, target, open }: {
	scope: TemplateScope; target: string; open?: (d: Definition) => void;
}) {
	const { data, isError, isFetching, refetch } = useTemplateUses(scope, target);
	if (isFetching) return <p role="status">Checking uses…</p>;
	if (isError || !data || data.template?.ref !== target) return <p>Usage unavailable. <button className="underline" onClick={() => refetch()}>Retry</button></p>;
	const index = indexWorkflows(scope.catalogue);
	const groups = new Map<string, NonNullable<typeof data.uses>>();
	for (const use of data.uses ?? []) {
		const list = groups.get(use.workflow) ?? [];
		list.push(use);
		groups.set(use.workflow, list);
	}
	return <div className="space-y-3">
		<strong>Used by · {target}</strong>
		{!!data.uncertain?.length ? <p>Usage is incomplete. Could not check {data.uncertain.join(", ")}.</p> :
			!groups.size && <p>No direct uses in saved workflows.</p>}
		{[...groups].map(([ref, uses]) => {
			const def = scope.catalogue.definitions.find(d => d.ref === ref && d.published === uses[0].published);
			const text = workflowName(ref, def) + " · " + ref + (uses[0].published ? "" : " draft") + (def?.family?.archived ? " · Archived" : "");
			const incoming = uses[0].published ? routes(index, ref, true) : undefined;
			return <div key={ref} className="space-y-1 border-t border-border pt-2">
				<p className={subtle}>Direct owner</p>
				{open && def ? <Pressable className="block text-left font-semibold underline" onClick={() => open(def)}>{text}</Pressable> : <p>{text}{!def && " · Unavailable"}</p>}
				{[...new Set(uses.map(u => u.agent))].map(alias => {
					const steps = uses.filter(u => u.agent === alias && (u.step || u.path));
					return <div key={alias}>Agent {alias} · {steps.length ? steps.length + (steps.length === 1 ? " step" : " steps") : "Declaration only"}
						{steps.map((u,i) => <p key={i} className={subtle}>{u.step} {u.path}</p>)}
					</div>;
				})}
				{!!incoming?.routes.length && <>
					<p>Indirect callers keep this version until they update their call.</p>
					{incoming.routes.map((path,i) => {
						const caller = path[0].owner.def;
						const name = routeName(index, path) + (caller.published ? "" : " · Saved draft") + (caller.family?.archived ? " · Archived" : "");
						return open ? <Pressable key={i} className="block text-left underline" onClick={() => open(caller)}>{name}</Pressable> : <p key={i}>{name}</p>;
					})}
				</>}
				{incoming?.partial && <p>Showing partial paths.</p>}
			</div>;
		})}
	</div>;
}
