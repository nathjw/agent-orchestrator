import { useMemo, useRef, useState } from "react";
import type { TemplateScope } from "../hooks/useAgentTemplates";
import { useBackNavigation } from "../lib/back-navigation";
import { titleOf, provenance } from "../lib/agent-templates";
import { versionOf, type Definition, type WorkflowDocument } from "../lib/workflow-definitions";
import { createVersion, history, indexWorkflows, routeName, routes, title, type Change, type Owner } from "../lib/workflow-detail";
import { WorkflowActivity, type ActivityItem } from "./WorkflowActivity";
import { WorkflowUpdate } from "./WorkflowUpdate";
import { panel, subtle } from "./AgentTemplateSummary";
import { Button } from "./ui/button";
import { Bot, Workflow } from "./app-icons";

export type DetailActions = {
	open: (d: Definition, connections?: boolean) => void;
	template: (ref: string) => void;
	edit: (doc: WorkflowDocument, trigger?: HTMLElement) => void;
	activity: (item: ActivityItem) => void;
	start?: (d: Definition) => void;
};
export type DetailProps = { scope: TemplateScope; actions: DetailActions; active: boolean };
export function WorkflowConnections({ scope, actions, active, owner, taken }: DetailProps & { owner: Owner; taken: string[] }) {
	const { catalogue } = scope;
	const index = useMemo(() => indexWorkflows(catalogue), [catalogue]);
	const ref = owner.def.ref;
	const incoming = routes(index, ref, true), outgoing = routes(index, ref);
	const [change, setChange] = useState<Change>();
	const trigger = useRef<HTMLButtonElement>(null);
	const close = () => {
		setChange(undefined);
		requestAnimationFrame(() => trigger.current?.focus());
	};
	useBackNavigation(active && !!change, close, 84);
	const compare = (site: Change, version: number) => <Button variant="outline" size="sm" onClick={e => {
		trigger.current = e.currentTarget;
		setChange(site);
	}}>Compare v{version}</Button>;
	const repair = (path: string) => !owner.def.family?.archived && <Button size="sm" variant="outline" onClick={() => {
		const draft = createVersion(owner.def, taken);
		if (draft) actions.edit({ ...draft, selection: path });
	}}>Repair in a draft</Button>;
	const owners = new Map([[ref, owner]]);
	for (const path of outgoing.routes) {
		const child = index.published.get(String(path.at(-1)?.node.value.call));
		if (child) owners.set(child.def.ref, child);
	}
	const links = [...owners.values()].flatMap(o => o.agents.flatMap(a => typeof a.template === "string" ? [{ ...a, ref: a.template, owner: o }] : []));
	const row = "flex flex-wrap items-center gap-2 border-t border-border py-2";
	return <div className={change ? "grid items-start gap-4 @4xl:grid-cols-[minmax(0,1fr)_minmax(340px,40%)]" : ""}>
		<div className="min-w-0 space-y-4">
			{(incoming.partial || outgoing.partial || !!index.incomplete.length) && <p role="status">Some connections may be incomplete. Check {index.incomplete.slice(0, 5).join(", ") || "the call depth"}.</p>}
			<section className={panel}>
				<h2 className="flex items-center gap-2 font-semibold"><Bot className="size-4 text-status-working" />Agent templates</h2>
				{!links.length && <p>No linked workflow agents found.</p>}
				{links.map(link => {
					const versions = history(catalogue.templates ?? [], link.ref);
					const t = versions.find(t => t.ref === link.ref);
					const newer = versions.filter(t => !t.archived && versionOf(t.ref) > versionOf(link.ref)).at(-1);
					const direct = link.owner.def.ref === ref;
					return <div key={JSON.stringify([link.owner.def.ref, link.alias])} className={row}>
						<div className="min-w-44 flex-1">
							{t ? <button className="text-left font-semibold hover:underline" onClick={() => actions.template(link.ref)}>
								{titleOf(t)} · v{versionOf(link.ref)}</button> : <strong>Template unavailable · {link.ref}</strong>}
							<p>{link.steps.length ? "Used by " + link.steps.map(s => s.title).join(", ") : "Declaration only"} · {link.steps.length} {link.steps.length === 1 ? "step" : "steps"}</p>
							<p className={subtle}>{direct ? "Owner" : "Through"} · {title(link.owner.def)} · Agent {link.alias}</p>
							{t && <p className={subtle}>{provenance(t)} · {link.ref}{t.archived && " · Archived"}{newer && " · v" + versionOf(newer.ref) + " available"}</p>}
						</div>
						{!direct ? <Button size="sm" variant="outline" onClick={() => actions.open(link.owner.def, true)}>View owner</Button> :
							!t ? repair(link.steps[0]?.path ?? "$") : newer && compare({ kind: "template", alias: link.alias, steps: link.steps }, versionOf(newer.ref))}
					</div>;
				})}
				{owners.size > 1 && <p className={subtle}>Only the owner can change a link. After publishing that change, update the caller separately.</p>}
			</section>
			<section className={panel}>
				<h2 className="flex items-center gap-2 font-semibold"><Workflow className="size-4 text-status-working" />Uses these workflows</h2>
				{!outgoing.routes.length && <p>No workflow calls found.</p>}
				{outgoing.routes.map((path, i) => {
					const { owner: caller, node } = path.at(-1)!;
					const target = String(node.value.call);
					const def = catalogue.definitions.find(d => d.ref === target && d.published);
					const newer = history(catalogue.definitions, target).filter(d => !d.family?.archived && versionOf(d.ref) > versionOf(target)).at(-1);
					return <div key={i} className={row}>
						<div className="min-w-44 flex-1">
							{def ? <button className="font-semibold hover:underline" onClick={() => actions.open(def)}>{title(def)}</button> : <strong>Unavailable · {target}</strong>}
							<p>{path.length === 1 ? "Direct · " + node.title : "Indirect · " + routeName(index, path)}</p>
							<p className={subtle}>{target} · {node.path}{def?.family?.archived && " · Archived"}{newer && " · v" + versionOf(newer.ref) + " available"}</p>
						</div>
						{path.length > 1 ? <Button size="sm" variant="outline" onClick={() => actions.open(caller.def, true)}>View owner</Button> :
							!def ? repair(node.path) : newer && compare({ kind: "call", node }, versionOf(newer.ref))}
					</div>;
				})}
			</section>
			<section className={panel}>
				<h2 className="font-semibold">Used by</h2>
				{!incoming.routes.length && <p>No saved callers found.</p>}
				{incoming.routes.map((path, i) => {
					const d = path[0].owner.def;
					return <div className={row} key={i}>
						<div className="min-w-44 flex-1"><strong>{path.length === 1 ? "Direct" : "Indirect"} · {d.published ? "Published" : "Saved draft"}{d.family?.archived && " · Archived"}</strong>
							<p>{routeName(index, path)}</p><p className={subtle}>{d.ref} · {path[0].node.path}</p></div>
						<Button size="sm" variant="outline" onClick={() => actions.open(d, true)}>{d.published ? "Open caller" : "Open draft"}</Button>
					</div>;
				})}
				<WorkflowActivity active={active} scope={scope} target={ref} runs={false} open={actions.activity} />
			</section>
		</div>
		{change && <div className="min-w-0 @max-4xl:row-start-1">
			<WorkflowUpdate key={change.kind === "call" ? change.node.path : change.alias} {...{ scope, change, owner, taken, close }} edit={doc => {
				actions.edit(doc, trigger.current ?? undefined);
				setChange(undefined);
			}} />
		</div>}
	</div>;
}
