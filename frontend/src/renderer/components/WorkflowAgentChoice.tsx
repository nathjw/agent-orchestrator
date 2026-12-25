import { useContext, useLayoutEffect, useRef, useState } from "react";
import { useBackNavigation } from "../lib/back-navigation";
import { assignAgent, materialize, portableAgent, settingsOf, titleOf } from "../lib/agent-templates";
import { reservedAgentNames } from "../lib/workflow-edits";
import { dataType, expressionName, versionName } from "../lib/workflow-language";
import { familyOf, versionOf } from "../lib/workflow-definitions";
import { record, type FlowNode } from "../lib/workflow-graph";
import { agentFor, availableSources, consumers, fits, typeName, usedRoles } from "../lib/workflow-ports";
import { formatSource, projection, type Fields } from "../lib/workflow-session";
import { TemplateNavigation } from "./AgentTemplateLibrary";
import { TemplateList, codeBlock } from "./AgentTemplateSummary";
import { NamedEntry } from "./WorkflowContracts";
import { button, input } from "./WorkflowField";
import type { InspectorProps } from "./WorkflowSettings";

type Props = InspectorProps & { name: string; node?: FlowNode; fresh?: boolean; picker?: object; detached?: () => void };
type Choice = { ref: string } | { reuse: string } | "copy" | "new" | "choose";

export function AgentComparison({ current, next }: { current?: Fields; next: Fields }) {
	const rows = [
		["Instructions", (d: Fields) => String(d.instructions ?? "")],
		["Settings", settingsOf],
		["Inputs", (d: Fields) => Object.entries(record(d.inputs)).map(([key, type]) => key + " · " + dataType(type)).join("\n")],
		["Result", (d: Fields) => dataType(d.returns)],
		["Records and validation", (d: Fields) => formatSource({ types: d.types, validate: d.validate })],
	] as const;
	return <div className="space-y-2">
		{rows.map(([title, render]) => {
			const before = current && render(current), after = render(next);
			const same = before === after;
			return <details key={title} open={!same && title !== "Records and validation"}>
				<summary>{title} · {same ? "Unchanged" : current ? "Changed" : "Proposed"}</summary>
				{!same && current && <><p>Current</p><pre className={codeBlock}>{before}</pre><p>Proposed</p></>}
				<pre className={codeBlock}>{after}</pre>
				{title === "Inputs" && <details><summary>Input schema</summary><pre className={codeBlock}>{formatSource(next.inputs)}</pre></details>}
			</details>;
		})}
	</div>;
}

function Connections({ nodes, props, agent, document }: { nodes: FlowNode[]; props: Props; agent: Fields; document: Fields }) {
	return <div className="space-y-2">
		<strong>Affected steps · {nodes.length}</strong>
		{nodes.map(n => {
			const bindings = record(n.value.with), inputs = record(agent.inputs);
			const sources = availableSources(n, document, props.catalogue);
			const group = n.scope.lane === "parallel" && n.scope.parent;
			const uses = consumers(props.graph, group ? group.value : n.value);
			return <div key={n.path} className="rounded-lg border border-border p-2">
				<strong>{n.title}</strong>
				{[...new Set([...Object.keys(inputs), ...Object.keys(bindings)])].map(key => {
					const source = bindings[key], expected = typeName(inputs[key]);
					const origin = sources.get(String(source));
					const repair = !Object.hasOwn(inputs, key) ? "No matching input" :
						source === undefined ? expected.endsWith("?") ? "" : "Required input" :
						origin && !fits(origin, expected, document) ? "Check type" : "";
					return <p key={key} className={repair ? "text-error" : ""}>{key} ← {source === undefined ? "Unconnected" : expressionName(source)} {repair}</p>;
				})}
				<p>Returns {dataType(n.value.returns)}{uses.length ? " → " + uses.map(u => u.title).join(", ") : ""}</p>
				{n.value.returns !== agent.returns && <p className="text-error">Check result · Agent returns {dataType(agent.returns)}</p>}
			</div>;
		})}
		<p>Prompts, connections and results stay in place. Validate the workflow after applying.</p>
	</div>;
}

export function WorkflowAgentChoice(props: Props) {
	const { doc, node, graph, catalogue, name, readOnly, edit, detached } = props;
	const navigate = useContext(TemplateNavigation)?.open;
	const [choice, choose] = useState<Choice>();
	const [search, setSearch] = useState("");
	const [all, setAll] = useState<boolean>();
	const panel = useRef<HTMLDivElement>(null);
	const [origin, setOrigin] = useState<Fields>();
	const declared = record(doc.agents);
	const ref = String(record(declared[name]).template ?? "");
	const current = agentFor(name, doc, catalogue, node?.value.returns);
	const templates = catalogue.templates ?? [];
	const pinned = templates.find(t => t.ref === ref && t.published);
	const latest = templates.filter(t => t.published && !t.archived && familyOf(t.ref) === familyOf(ref) &&
		versionOf(t.ref) > versionOf(ref)).sort((a, b) => versionOf(b.ref) - versionOf(a.ref))[0];
	const shared = usedRoles(graph, name);
	const many = !!node && shared.length > 1;
	const proposed = typeof choice === "object" && "ref" in choice ? choice.ref : "";
	const reuse = typeof choice === "object" && "reuse" in choice ? choice.reuse : "";
	const template = templates.find(t => t.published && !t.archived && t.ref === proposed);
	const candidate = proposed ? { settings: template && projection(template.source), local: false } :
		reuse ? agentFor(reuse, doc, catalogue, node?.value.returns) : current;
	const selected = choice && choice !== "choose" ? candidate.settings : undefined;
	const portable = selected && portableAgent(selected, candidate.local ? doc : selected);
	const copy = portable && (candidate.local ? {
		document: doc, agent: portable, added: [], conflicts: [],
	} : materialize(doc, portable, node?.value.returns));
	const independent = choice === "copy";
	const split = many && !reuse && !(independent && current.local);
	const affected = node && (!split || all === false) ? [node] : shared;
	function begin(value?: Choice) {
		setOrigin(doc);
		setAll(undefined);
		choose(value);
		setSearch("");
	}
	useLayoutEffect(() => {
		if (props.picker) begin("choose");
	}, [props.picker]);
	useBackNavigation(!!choice, () => begin(), 84);
	useLayoutEffect(() => {
		if (!choice) return;
		const target = panel.current;
		(target?.querySelector<HTMLInputElement>('input[type="search"]') ?? target)?.focus();
		target?.scrollIntoView?.({ block: "nearest" });
	}, [choice]);
	function apply(alias: string, declaration?: Fields, document = doc) {
		if (readOnly || origin !== doc) return;
		edit(assignAgent(document, node, alias, declaration), { selection: node?.path ?? props.selection });
		if (choice === "copy" || choice === "new") detached?.();
		begin();
	}
	const unavailable = reuse && templates.some(t => t.ref === record(declared[reuse]).template && t.archived);
	const link = proposed ? { template: proposed } : undefined;
	const declaration = independent && copy ? {
		harness: copy.agent.harness, model: copy.agent.model, effort: copy.agent.effort,
		instructions: copy.agent.instructions, inputs: copy.agent.inputs, returns: copy.agent.returns,
	} : link;
	return <div className="min-w-0 space-y-2 [overflow-wrap:anywhere]" onKeyDown={event => {
		if (choice && event.key === "Escape") { event.stopPropagation(); begin(); }
	}}>
		{pinned ? <>
			<strong>{titleOf(pinned)} · v{versionOf(ref)}{pinned.archived && " · Archived"}</strong>
			<details><summary>{pinned.included ? "Included with AO" : "Project template"}</summary>{ref}</details>
		</> : ref ? <p className="text-error">Template unavailable · {ref}. Choose an exact published version.</p> :
			current.local && <strong>Independent agent · {name}</strong>}
		<div className="flex flex-wrap gap-2">
			{pinned && navigate && <button className="underline" onClick={() => navigate({ ref })}>View template</button>}
			{!readOnly && <>
				<button data-repair="Choose agent" className={button} onClick={() => begin("choose")}>{current.settings && !props.fresh ? "Choose another" : "Choose agent"}</button>
				{latest && <button className="underline" onClick={() => begin({ ref: latest.ref })}>Compare v{versionOf(latest.ref)}</button>}
				{current.settings && (!current.local || node) && <button className="underline" aria-expanded={independent}
					onClick={() => begin(independent ? undefined : "copy")}>{current.local ? "Copy for this step" : "Make independent"}</button>}
				{current.local && current.settings && navigate && catalogue.management && <button className="underline"
					onClick={() => navigate({ agent: { ...portableAgent(current.settings!, doc), apiVersion: "ao/v1", name, description: "" },
						link: ref => begin({ ref }) })}>Save as template</button>}
			</>}
		</div>
		{choice && !readOnly && <div ref={panel} tabIndex={-1} className="@container space-y-3 rounded-lg border border-border bg-background p-3">
			<div className="flex flex-wrap items-center justify-between gap-1">
				<strong>{choice === "choose" ? "Choose agent" : independent ? "Independent copy" : "Review assignment"}</strong>
				<button className="underline" onClick={() => begin()}>Cancel</button>
			</div>
			{origin !== doc ? <button className={button} onClick={() => begin(choice)}>Workflow changed · Refresh preview</button> :
				choice === "choose" ? <>
					{node && <>
						<strong>In this workflow</strong>
						{Object.keys(declared).filter(k => k !== "task.lead").map(k => {
							const count = usedRoles(graph, k).length;
							const link = record(declared[k]).template;
							const blocked = link && !templates.some(t => t.published && !t.archived && t.ref === link);
							return <button key={k} className={button + " block w-full text-left"} disabled={k === name || !!blocked}
								onClick={() => begin({ reuse: k })}>{k} · {count} {count === 1 ? "step" : "steps"}
								<span className="block text-xs text-muted-foreground">{link ? versionName(String(link), catalogue, true) : "Independent agent"}{blocked && " · Unavailable"}</span></button>;
						})}
						<button className={button} onClick={() => begin("new")}>Define an independent agent</button>
					</>}
					<input className={input + " w-full"} type="search" aria-label="Find a template" placeholder="Find a template"
						value={search} onChange={e => setSearch(e.target.value)} />
					<TemplateList search={search} templates={templates} choose={t => begin({ ref: t.ref })} />
				</> : choice === "new" ? <>
					<p>Use a new name for this step. Set instructions and choose a harness after adding it.</p>
					<NamedEntry name="agent" taken={[...reservedAgentNames(doc)]} add={key => apply(key, { harness: "", model: "default",
						effort: "default", instructions: "", inputs: current.inputs, returns: node?.value.returns ?? "Text" })} />
				</> : unavailable || !copy || !portable ? <p className="text-error">Agent unavailable for new links. Choose another or restore the template.</p> : <>
					{!independent && <>
						<strong>{ref ? versionName(ref, catalogue, true) : name} → {proposed ? versionName(proposed, catalogue, true) : reuse}</strong>
						<AgentComparison current={current.settings && portableAgent(current.settings, current.local ? doc : current.settings)} next={portable} />
					</>}
					{independent && <p>Copy settings, instructions and the data contract. Future releases cannot change this copy.</p>}
					{!!copy.conflicts.length && <p className="text-error">Type conflicts. Keep existing records and add renamed copies · {copy.conflicts.join(", ")}</p>}
					{!!copy.added.length && <p>Add records and validation · {copy.added.join(", ")}</p>}
					{split && <div className="space-y-1">
						<p>{name} is shared. Which steps should change?</p>
						<button className={button + " aria-pressed:bg-primary aria-pressed:text-primary-foreground"} aria-pressed={all === false} onClick={() => setAll(false)}>Only this step</button>{" "}
						<button className={button + " aria-pressed:bg-primary aria-pressed:text-primary-foreground"} aria-pressed={all === true} onClick={() => setAll(true)}>All {shared.length} steps</button>
					</div>}
					<Connections props={props} nodes={affected} agent={copy.agent} document={copy.document} />
					{(!split || all !== undefined) && (split && !all || !name || (independent && current.local && node) ?
						<NamedEntry name="agent" taken={[...reservedAgentNames(doc)]} add={key => apply(key, declaration, copy.document)} /> :
						<button className={button} onClick={() => apply(reuse || name, declaration, copy.document)}>
							{independent ? "Use independent copy" : "Apply assignment"}
						</button>)}
				</>}
		</div>}
	</div>;
}
