import { SourceNavigation } from "./WorkflowSourceLink";
import { dataType, operation, port, versionName } from "../lib/workflow-language";
import { Fragment, useContext, useMemo, useLayoutEffect, useRef, useState } from "react";
import {
	addBranch, addHandler, insertCall, addRoleBranch, performanceBranch, branchRoles, canDuplicate, canMove, insertKinds, insertStep, moveNode, removeNode, type GraphEdit, type StepKind,
} from "../lib/workflow-edits";
import { isBackShortcut, useBackNavigation } from "../lib/back-navigation";
import { label, record, visibleScope, workflowGraph, type FlowNode, type Scope } from "../lib/workflow-graph";
import { availableSources, agentSettings } from "../lib/workflow-ports";
import { agentLabel } from "../lib/agent-options";
import { modelIdLabel } from "../lib/model-labels";
import { formatSource } from "../lib/workflow-session";
import {
	ArrowLeft, ArrowRight, Bot, Box, ChevronRight, Copy, Ellipsis, GitFork, GripVertical, Maximize2, Minus,
	PanelRight, Plus, Trash2, X, Zap, ChevronUp, ChevronDown,
} from "./app-icons";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { AgentTemplateLibrary, TemplateNavigation, type TemplateIntent } from "./AgentTemplateLibrary";
import { WorkflowAgents } from "./WorkflowAgents";
import { WorkflowAgentInspector } from "./WorkflowAgentInspector";
import { WorkflowSettings, type InspectorProps } from "./WorkflowSettings";
import { nodeIcon, stepIcon } from "./WorkflowThumbnail";
import { newViewports, useWorkflowViewport, type Viewports } from "./useWorkflowViewport";
import type { Definition } from "../lib/workflow-definitions";
import { callDocument, wireIssues } from "../lib/workflow-composition";
import { ReviewReplacement, WorkflowCalls } from "./WorkflowCalls";
import { WorkflowStepInspector } from "./WorkflowStepInspector";
import { Dialog, DialogContent, DialogTitle, DialogDescription } from "./ui/dialog";
import { activeStage, FocusRoutes, FocusSummary, WorkflowStages } from "./WorkflowFocus";
import "./workflow-canvas.css";

type Props = InspectorProps & { select: (path: string) => void; views: Viewports; focusMode: boolean; inCallee?: boolean; jump?: { path: string; field?: string; agent?: string; section?: string } };
const laneName = (scope: Scope) => scope.lane === "then" ? "Then" : scope.lane === "else" ? "Else" : "Steps";
const name = (node: FlowNode) => node.kind === "if" ? "Condition" : node.kind === "human" ? "Decision" : label(node.kind);
const insertLabels: Partial<Record<StepKind, string>> = {
	Decision: "Human decision", Call: "Use another workflow…", Parallel: "Run together",
	Transform: "Prepare values", End: "Finish", Emit: "Send an update",
};
const insertHints: Record<StepKind, string> = {
	Agent: "Give an agent an assignment", Action: "Use a host action", Call: "Pin a published version",
	Parallel: "Wait for every result in the order shown", Transform: "Map or combine values",
	Condition: "Choose between two paths", Wait: "Resume on an event", Decision: "Collect a choice and notes",
	Repeat: "Carry state between iterations", Emit: "Pass an update to the parent workflow", End: "Return results or exit early",
};
function insertion(kind: StepKind) {
	const Icon = stepIcon(kind === "Decision" ? "human" : kind === "Condition" ? "if" :
		kind.toLowerCase() as FlowNode["kind"]);
	return <><Icon /><span className="grid">{insertLabels[kind] ?? kind}
		<span className="text-xs text-muted-foreground">{insertHints[kind]}</span>
	</span></>;
}

function inspectorSummary(node: FlowNode) {
	const lane = node.scope.lane === "parallel" ? "Branch" : node.scope.lane === "watch" ? "Handler" : "Step";
	const session = node.value.session === "fresh" ? "New conversation · Shared worktree" :
		node.value.session === "reuse" ? "Continue conversation · Shared worktree" :
		node.value.session === "lead" ? "Task lead" : "Check session";
	return lane + " " + (node.index + 1) + " of " + node.scope.rows.length + " · " +
		(node.kind === "agent" ? session : node.detail);
}
const branchSummary = (scope: Scope) => scope.nodes.length
	? scope.nodes.length + (scope.nodes.length === 1 ? " step" : " steps") + " · " + scope.nodes.at(-1)!.title
	: "Continue";

function Routes({ scope, selected, stacked }: { scope: Scope; selected: string; stacked: boolean }) {
	const count = scope.nodes.length;
	if (!count) return null;
	// Coordinates match the centres of equal grid tracks. Stacked cards
	// have separate incoming and outgoing rails, so they never read as a list
	// of sequential dependencies.
	const height = count * 74 - 10;
	return (
		<svg className="wf-routes" viewBox={stacked ? "0 0 400 " + height : "0 0 800 220"}
			preserveAspectRatio="none" aria-hidden="true">
			{scope.nodes.toSorted((a, b) => Number(a.path === selected) - Number(b.path === selected)).map(node => {
				const x = (node.index + 0.5) * 800 / count;
				const y = node.index * 74 + 32;
				const d = stacked
					? `M200 -56 V-12 H25 Q10 -12 10 3 V${y - 14} Q10 ${y} 26 ${y} H32 M368 ${y} H374 Q390 ${y} 390 ${y + 14} V${height} Q390 ${height + 12} 375 ${height + 12} H200 V${height + 22}`
					: `M400 -42 V-5 C400 15 ${x} -5 ${x} 35 M${x} 185 C${x} 223 400 195 400 225`;
				return <path key={node.path} data-active={selected === node.path || selected === scope.parent?.path}
					d={d} fill="none" vectorEffect="non-scaling-stroke" />;
			})}
		</svg>
	);
}

export function WorkflowCanvas(props: Props) {
	const { doc, readOnly, selection, select, views, draft, graph, focusMode } = props;
	const overview = selection === "$.watch";
	const scope = overview ? graph.watch : visibleScope(graph, selection);
	const [fresh, setFresh] = useState<string>();
	const [picker, setPicker] = useState<{ path: string }>();
	const [inserting, insert] = useState<number>();
	const [callee, setCallee] = useState<Definition>();
	const inspectOrigin = useRef<HTMLElement | null>(null);
	function inspectCall(definition: Definition) {
		inspectOrigin.current = document.activeElement as HTMLElement;
		setCallee(definition);
	}
	const connection = useRef<HTMLElement | null>(null);
	const chooseCall = inserting !== undefined && !readOnly;
	const catalogue = props.catalogue;
	const parent = scope.parent;
	const selected = graph.nodes.get(selection) ?? parent;
	const root = useRef<HTMLDivElement>(null);
	const inspector = useRef<HTMLElement>(null);
	const [opened, setOpened] = useState(views.inspector);
	function open(value: boolean) {
		views.inspector = value;
		setOpened(value);
	}
	const [compact, setCompact] = useState(false);
	const showInspector = opened ?? !compact;
	// Consume the menu request once. A split or rename remounts the inspector.
	useLayoutEffect(() => {
		if (picker && showInspector && picker.path === selection) setPicker(undefined);
	}, [picker, selection, showInspector]);
	// Dialog depth adds one per level. Place this inspector between its
	// enclosing dialog (100 at the parent depth) and dialogs opened here.
	useBackNavigation(compact && showInspector, close, props.inCallee ? 99.5 : 82);
	const menuAction = useRef(false);
	const menuDestination = useRef<HTMLElement | null>(null);
	function menuClosed(event: Event) {
		if (menuAction.current) event.preventDefault();
		menuAction.current = false;
		// Pointer leave can focus the closing menu after an insertion focused its new field.
		const destination = menuDestination.current;
		menuDestination.current = null;
		if (destination?.isConnected && (document.activeElement === document.body || document.activeElement?.closest('[role="menu"]'))) {
			destination.focus({ preventScroll: true });
		}
	}
	const lastSelection = useRef(selection);
	const [returnTo, setReturn] = useState<{ path: string; doc: typeof doc; top: number; field?: string; section?: string }>();
	const pendingField = useRef<Props["jump"]>(undefined);
	const handled = useRef<Props["jump"]>(undefined);
	const focus = useRef<"inspector" | "node" | null>(null);
	const stage = activeStage(scope, selected);
	const viewKey = focusMode ? "focus:" + scope.path + ":" + (stage?.path ?? "") : scope.path;
	const view = useWorkflowViewport(views, viewKey, graph, focusMode, (a, b) => apply(moveNode(doc, a, b), false));

	const handler = graph.watch.nodes.find(n => scope.path.startsWith(n.path + "."));
	const trigger = catalogue.contracts.find(c => c.name === scope.event);
	useLayoutEffect(() => {
		const el = root.current!;
		if (typeof ResizeObserver === "undefined") return;
		const observer = new ResizeObserver(() => setCompact(el.clientWidth < 950));
		observer.observe(el);
		return () => observer.disconnect();
	}, []);
	function target() {
		const path = scope.lane === "parallel" && selection === scope.path ? parent?.path : selection;
		return Array.from(root.current!.querySelectorAll<HTMLButtonElement>("[data-node]"))
			.find(el => el.dataset.node === path) ?? root.current!.querySelector<HTMLButtonElement>(".wf-origin, [aria-current=step]");
	}
	const main = views.main && (graph.nodes.has(views.main) || graph.scopes.has(views.main)) ? views.main : "$";
	useLayoutEffect(() => {
		if (!overview && !handler && !scope.event) views.main = selection;
		// A row of branches can become a stack while another view is open.
		const layout = selection + ":" + view.width + "x" + view.height;
		if (views.selections.get(viewKey) === layout) return;
		if (!graph.nodes.has(selection) || view.reveal(target())) views.selections.set(viewKey, layout);
	}, [viewKey, selection, view.width, view.height, view.zoom]);
	useLayoutEffect(() => {
		const fields = inspector.current?.querySelector<HTMLElement>(".wf-fields");
		if (fields && views.fields?.path === selection) fields.scrollTop = views.fields.top;
	}, [views, selection, showInspector]);
	useLayoutEffect(() => {
		if (props.jump && handled.current !== props.jump && selection === props.jump.path) {
			handled.current = props.jump;
			pendingField.current = props.jump;
			open(true);
			focus.current = "inspector";
			if (!showInspector) return;
		}
		const pending = focus.current;
		const changed = lastSelection.current !== selection;
		lastSelection.current = selection;
		if (pending && document.activeElement?.closest('[role="menu"]')) menuAction.current = true;
		focus.current = null;
		if (pending === "inspector") {
			target()?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
			const pane = inspector.current;
			if (pane) {
				const fields = Array.from(pane.querySelectorAll<HTMLElement>("textarea:enabled, input:enabled, select:enabled, button[data-workflow-picker]:enabled"))
					.filter(el => !el.closest("details:not([open]), [hidden], [inert]") && (el.checkVisibility?.() ?? true));
				const destination = pendingField.current;
				pendingField.current = undefined;
				const owner = destination?.agent ? Array.from(pane.querySelectorAll<HTMLDetailsElement>("[data-agent-owner]"))
					.find(el => el.dataset.agentOwner === destination.agent) :
					destination?.section ? Array.from(pane.querySelectorAll<HTMLElement>("[data-section]"))
						.find(el => el.dataset.section === destination.section) : pane;
				if (owner instanceof HTMLDetailsElement) owner.open = true;
				const preferred = destination?.field ?? (destination && selected?.repairs[0]?.field);
				const specific = preferred && owner ? Array.from(owner.querySelectorAll<HTMLElement>("[aria-label], [data-repair]"))
					.find(el => el.getAttribute("aria-label") === preferred || el.dataset.repair === preferred) : undefined;
				if (specific) {
					for (let el = specific.parentElement; el && el !== pane; el = el.parentElement)
						if (el instanceof HTMLDetailsElement) el.open = true;
				}
				const field = specific ?? (destination?.field ? owner : undefined) ??
					fields.find(el => el.getAttribute("aria-label") === "human") ??
					fields.find(el => ["Step ID", "id"].includes(el.getAttribute("aria-label") ?? "")) ?? fields.find(el => el.matches("input, textarea")) ?? fields[0];
				field?.focus();
				if (specific) specific.scrollIntoView?.({ block: "center" });
				if (document.activeElement !== field) pane.focus();
			}
		} else if (pending === "node") target()?.focus();
		else if (changed && document.activeElement instanceof HTMLElement && document.activeElement.matches("[data-node]") &&
			root.current?.contains(document.activeElement) && document.activeElement.dataset.node !== selection &&
			document.activeElement.matches(":focus-visible")) target()?.focus();
		if (pending && menuAction.current && document.activeElement instanceof HTMLElement && root.current?.contains(document.activeElement)) {
			menuDestination.current = document.activeElement;
		}
	});
	function inspect(path: string, keyboard = false) {
		setFresh(undefined);
		setPicker(undefined);
		focus.current = compact || keyboard ? "inspector" : null;
		select(path);
		open(true);
	}
	function close() {
		setPicker(undefined);
		open(false);
		focus.current = "node";
	}
	function enter(path: string) {
		focus.current = "node";
		select(path);
		open(!compact);
	}
	function apply(edit?: GraphEdit, configure = true, freshAgent = false) {
		if (!edit || readOnly) return;
		focus.current = configure ? "inspector" : "node";
		setPicker(undefined);
		setFresh(freshAgent ? edit.selection : undefined);
		if (configure) open(true);
		props.edit(edit.doc, { selection: edit.selection });
	}
	function actions(node: FlowNode) {
		const { index, scope } = node;
		const prev = scope.nodes[index - 1], next = scope.nodes[index + 1];
		return (
			<DropdownMenu>
				<DropdownMenuTrigger className="wf-menu" aria-label={"Actions for " + node.title}><Ellipsis /></DropdownMenuTrigger>
				<DropdownMenuContent onCloseAutoFocus={menuClosed} className="wf-popup">
					<DropdownMenuItem onSelect={() => inspect(node.path, true)}>Inspect {name(node).toLowerCase()}</DropdownMenuItem>
					{!readOnly && <>
						{node.kind === "agent" && node.value.agent !== "task.lead" && <DropdownMenuItem onSelect={() => {
							inspect(node.path, true);
							setPicker({ path: node.path });
						}}><Bot />Choose agent</DropdownMenuItem>}
						<DropdownMenuItem disabled={!canMove(node, prev)} onSelect={() => apply(moveNode(doc, node, prev), false)}>
							Move earlier
						</DropdownMenuItem>
						<DropdownMenuItem disabled={!canMove(node, next)} onSelect={() => apply(moveNode(doc, node, next), false)}>
							Move later
						</DropdownMenuItem>
						{scope.lane === "parallel" && <DropdownMenuItem disabled={!canDuplicate(node)}
							onSelect={() => apply(addBranch(doc, graph, scope, node, index + 1))}><Copy />Duplicate branch</DropdownMenuItem>}
						<DropdownMenuItem variant="destructive" disabled={scope.lane === "parallel" && scope.rows.length === 1}
							onSelect={() => apply(removeNode(doc, node), false)}><Trash2 />Remove {scope.lane === "parallel" ? "branch" : "step"}</DropdownMenuItem>
					</>}
				</DropdownMenuContent>
			</DropdownMenu>
		);
	}
	function grip(node: FlowNode) {
		if (readOnly || (focusMode && node.scope.lane !== "parallel") || !node.scope.nodes.some(target => canMove(node, target))) return null;
		return <span className="wf-grip" data-grip={node.path} title="Drag to reorder within this group"><GripVertical /></span>;
	}
	function connector(index: number) {
		const items = insertKinds(scope, index);
		const previous = scope.nodes[index - 1];
		if (previous?.terminal || (focusMode && readOnly && !scope.nodes[index])) return null;
		const title = previous ? "Insert after " + previous.title : scope.nodes.length ? "Insert before " + scope.nodes[0].title : "Add first step";
		return (
			<div className="wf-edge" data-active={graph.edges.some(edge => edge.to === scope.nodes[index]?.path &&
				(edge.from === selection || edge.to === selection || edge.from === selection + ".join"))}>
				{!readOnly && items.length > 0 && <DropdownMenu>
					<DropdownMenuTrigger data-connector={index}
						tabIndex={focusMode && index !== (stage?.index ?? -1) + 1 && index !== stage?.index ? -1 : 0}
						aria-label={title} title={title}><Plus />{!scope.nodes.length && "Add step"}</DropdownMenuTrigger>
					<DropdownMenuContent onCloseAutoFocus={menuClosed} className="wf-popup wf-insert">
						{items.map(kind => <DropdownMenuItem key={kind} aria-label={insertLabels[kind] ?? kind}
							onSelect={() => {
								if (kind === "Call") {
									menuAction.current = true;
									connection.current = root.current!.querySelector('[data-connector="' + index + '"]');
									insert(index);
								} else apply(insertStep(doc, graph, scope, index, kind), true, kind === "Agent");
							}}>
							{insertion(kind)}
						</DropdownMenuItem>)}
					</DropdownMenuContent>
				</DropdownMenu>}
			</div>
		);
	}
	function cardProps(node: FlowNode) {
		return {
			"data-card": node.path, "data-kind": node.kind, "data-selected": selection === node.path,
			"data-dragging": view.drag?.source === node.path, "data-drop": view.drag?.target === node.path,
		};
	}
	function card(node: FlowNode) {
		const Icon = nodeIcon(node);
		const branch = node.scope.lane === "parallel";
		const v = node.value;
		const ports = node.bindings.map(({ name: key, source }) =>
			port(typeof source === "string" && source.startsWith("$in.") ? source.slice(4) : key));
		const output = v.returns ? dataType(v.returns) : "";
		const prior = node.scope.nodes[node.index - 1];
		const combined = node.kind === "transform" && prior?.kind === "parallel" && prior.value.join === "all" &&
			node.sources.some(ref => ref === "$" + prior.value.id || ref.startsWith("$" + prior.value.id + "[]."));
		const settings = node.kind === "agent" && agentSettings(String(v.agent), doc, props.catalogue);
		const detail = settings ? [
			node.detail, settings.model === "default" ? agentLabel(String(settings.harness)) || "Choose harness" : modelIdLabel(String(settings.model ?? "")),
			settings.effort === "default" ? "Default" : label(String(settings.effort)),
		].join(" · ") : combined ? "Combine all " + prior.children[0].nodes.length + " results" : node.detail;
		const inputs = ports.join(" · ");
		const moves = focusMode && branch && !readOnly && node.scope.nodes.length > 1;
		const description = [node.title, detail, settings && v.agent, ...node.bindings.map(b => b.name + (b.type ? " · " + b.type : "")), output, ...node.sources].filter(Boolean).join(" · ");
		return (
			<div key={node.path} data-agent={typeof node.value.agent === "string" ? node.value.agent : undefined} className={branch ? "wf-card wf-branch" : "wf-card"} {...cardProps(node)}>
				{grip(node)}
				<button aria-label={node.title} aria-pressed={selection === node.path} data-node={node.path}
					className="wf-body" aria-description={description} title={description} onClick={e => inspect(node.path, !e.detail)}>
					<span className="wf-icon"><Icon /></span>
					<span className="wf-copy">
						<strong>{node.title}</strong>
						<span>{node.problems.length ? <em>{node.problems[0]}</em> : detail}</span>
						{node.kind === "agent" && !focusMode && <span className="wf-bindings">{inputs} <span>→ {output || "?"}</span></span>}
					</span>
					{focusMode && node.kind === "agent" && !!inputs && <span className="wf-ports">{inputs}</span>}
				</button>
				{moves && <div className="wf-moves">
					{[-1, 1].map(delta => {
						const to = node.scope.nodes[node.index + delta];
						const title = "Move " + node.title + (delta < 0 ? " earlier" : " later");
						return <button key={delta} title={title} aria-label={title} disabled={!canMove(node, to)}
							onClick={() => apply(moveNode(doc, node, to), false)}>{delta < 0 ? <ChevronUp /> : <ChevronDown />}</button>;
					})}
				</div>}
				{actions(node)}
				{branch && node.children.length > 0 && <button className="wf-nested" onClick={() => enter(node.children[0].path)}>
					{node.children[0].nodes.length === 1 ? "1 branch" : node.children[0].nodes.length + " branches"} <ChevronRight />
				</button>}
				{!branch && !!node.children.length && <div className="wf-exits">
					{node.children.map(child => <button key={child.path} onClick={() => enter(child.path)}
						title={branchSummary(child)}>
						<strong>{laneName(child)}</strong><span>{branchSummary(child)}</span><ChevronRight />
					</button>)}
				</div>}
			</div>
		);
	}
	function group(node: FlowNode) {
		const branches = node.children[0];
		const count = branches.nodes.length;
		const stacked = focusMode || view.width > 0 && (view.width < 610 || view.width < count * 178 + 44);
		const sources = branches.nodes.filter(canDuplicate);
		const roles = Array.from(branchRoles(doc, graph, branches, props.catalogue).keys());
		const performance = !readOnly && performanceBranch(doc, graph, branches, props.catalogue);
		const width = stacked ? Math.min(520, Math.max(292, view.width - 24)) : Math.max(460, Math.min(view.width - 52, count * 211 + 24));
		return (
			<div className="wf-group" {...cardProps(node)} data-stack={stacked} style={focusMode ? undefined : { width }}>
				<header>
					{grip(node)}
					<button data-node={node.path} aria-pressed={selected === node} title={node.title}
						onClick={e => inspect(scope.lane === "parallel" ? scope.path : node.path, !e.detail)}>
						<GitFork /><strong>{focusMode ? "Group settings" : node.title + " · Run together"}</strong><span>{count}</span>
					</button>
					{!readOnly && branches.editable && (count ? <DropdownMenu>
						<DropdownMenuTrigger disabled={!sources.length && !roles.length} title={count >= 8 ? "Maximum of eight branches" : "Start from a compatible branch"}>
							<Plus />Add branch
						</DropdownMenuTrigger>
						<DropdownMenuContent onCloseAutoFocus={menuClosed} className="wf-popup">
							{performance && <DropdownMenuItem onSelect={() => apply(performance)}>Performance · New independent agent</DropdownMenuItem>}
							{roles.map(role => <DropdownMenuItem key={role}
								onSelect={() => apply(addRoleBranch(doc, graph, branches, role, props.catalogue))}>Use {role}</DropdownMenuItem>)}
							{sources.map(source => <DropdownMenuItem key={source.path}
								onSelect={() => apply(addBranch(doc, graph, branches, source))}>Start from {source.title}</DropdownMenuItem>)}
						</DropdownMenuContent>
					</DropdownMenu> : <button onClick={() => apply(addBranch(doc, graph, branches))}><Plus />Add branch</button>)}
					{actions(node)}
				</header>
				<div className="wf-fork" style={{ gridTemplateColumns: stacked ? "1fr" : "repeat(" + Math.max(count, 1) + ", minmax(0,1fr))" }}>
					{focusMode ? <FocusRoutes scope={branches} selection={selected?.path ?? selection} /> :
						<Routes scope={branches} selected={selection} stacked={stacked} />}
					{branches.nodes.map(card)}
				</div>
				{!branches.editable && <p role="alert">Fix the parallel list in YAML to add branches.</p>}
				<span className="wf-join">{node.value.join === "all" && count > 0
					? `Wait for all ${count} · Results stay in the order shown` : node.detail}</span>
			</div>
		);
	}
	const origin = overview ? "$.watch" : parent?.path ?? "$.inputs";
	const title = overview ? "While running" : parent ? parent.kind === "event" ? "On " + parent.title : parent.title + " · " + laneName(scope) : "Workflow inputs";
	const detail = overview ? "Independent triggers · Select a response to edit" : parent ? parent.kind === "event" ? [String(parent.value.event || "Choose a trigger"), trigger?.result].filter(Boolean).join(" · ") : branchSummary(scope)
		: Object.keys(graph.inputs).map(port).join(" · ") || "No inputs declared";
	const siblings = selected?.kind === "agent" && selected.scope.lane === "parallel" ? selected.scope.nodes : undefined;
	const InspectorIcon = selected ? nodeIcon(selected) : Box;
	return (
		<div className="wf-canvas" data-focus={focusMode} ref={root} onKeyDown={e => {
			if (inserting !== undefined || callee || e.defaultPrevented || e.nativeEvent.isComposing || e.key !== "Escape") return;
			if (view.drag) view.cancel();
			else if (showInspector) close();
			else if (overview) enter(main);
			else if (parent) enter(parent.kind === "event" ? main : parent.path);
			else return;
			e.preventDefault();
			e.stopPropagation();
		}}>
			<div className="wf-workspace" inert={compact && showInspector}>
				{(parent || overview || !readOnly || Object.keys(record(doc.agents)).length > 0 || graph.watch.nodes.length > 0) && <nav aria-label="Workflow scopes">
					{parent && <button onClick={() => enter(parent.kind === "event" ? main : parent.path)}><ArrowLeft />{parent.kind === "event" ? "Main flow" : "Back"}</button>}
					{overview ? <button onClick={() => enter(main)}><ArrowLeft />Main flow</button> :
						(!readOnly || graph.watch.nodes.length > 0) && <button onClick={() => enter("$.watch")}><Zap />While running</button>}
					<button onClick={() => inspect("$.agents", true)}><Bot />Agents</button>
					{overview && !readOnly && graph.watch.editable && <DropdownMenu>
						<DropdownMenuTrigger disabled={!catalogue.contracts.some(c => c.kind === "event")}><Plus />Add handler</DropdownMenuTrigger>
						<DropdownMenuContent onCloseAutoFocus={menuClosed} className="wf-popup">
							{catalogue.contracts.filter(c => c.kind === "event").map(c =>
								<DropdownMenuItem key={c.name} onSelect={() => apply(addHandler(doc, graph, c.name))}>{operation(c.name)} · {c.result}</DropdownMenuItem>)}
						</DropdownMenuContent>
					</DropdownMenu>}
					{graph.watch.nodes.length > 0 && !overview && <DropdownMenu>
						<DropdownMenuTrigger><Zap />{handler?.title ?? "Event handlers"} ({graph.watch.nodes.length})</DropdownMenuTrigger>
						<DropdownMenuContent onCloseAutoFocus={menuClosed} className="wf-popup">
							{graph.watch.nodes.map(n => <DropdownMenuItem key={n.path} onSelect={() => enter(n.path)}>{n.title}</DropdownMenuItem>)}
						</DropdownMenuContent>
					</DropdownMenu>}
					{focusMode && parent && <span className="min-w-0 flex-1 truncate" title={title}>{title}</span>}
					{focusMode && <button className="ml-auto" aria-label="Workflow settings" title="Inputs, outputs and agents"
						onClick={() => inspect("$.inputs", true)}><PanelRight /></button>}
				</nav>}
				{focusMode && !overview && scope.lane !== "parallel" && <WorkflowStages scope={scope} active={stage}
					title={title} select={path => { select(path); open(!compact); }} connector={connector} />}
				<div {...view.viewportProps} className="wf-viewport" role="region" tabIndex={0} aria-label={focusMode ? "Workflow focus" : "Workflow canvas"}
					data-drag={view.drag ? !view.drag.source ? "pan" : view.drag.target ? "move" : "invalid" : undefined}>
					<div className="wf-plane">
						<div ref={view.drawing} className="wf-drawing" style={focusMode ? undefined : { zoom: view.zoom, width: Math.max(316, Math.min(overview ? 780 : 460, view.width)) }}>
							{focusMode && !overview && <div className="wf-heading">
								<small>{scope.lane === "parallel" ? "Parallel group" : `Stage ${stage ? stage.index + 2 : 1} of ${scope.nodes.length + 1}`}</small>
								<h2>{stage?.kind === "parallel" ? stage.title + " in parallel" :
									stage?.kind === "if" ? "Choose a path" :
									stage ? name(stage) : parent ? laneName(scope) : "Start"}</h2>
								{stage?.kind === "parallel" && <p>Select a branch to inspect its inputs and instructions.</p>}
							</div>}
							{(!focusMode || overview || !stage) && <button className="wf-origin wf-card" data-node={origin} aria-pressed={selection === origin}
								onClick={e => inspect(parent ? scope.path : origin, !e.detail)} title={title + " · " + detail}>
								<span className="wf-icon">{parent?.kind === "event" ? <Zap /> : <ArrowRight />}</span>
								<span className="wf-copy"><strong>{title}</strong><span>{detail}</span></span>
							</button>}
							{overview ? <div className="wf-events">
								{scope.nodes.map(n => {
									const responses = n.children[0]?.nodes ?? [];
									return <div key={n.path} className="wf-event">
										<button data-node={n.path} onClick={() => n.value.event ? enter(n.path) : inspect(n.path, true)}><Zap /><strong>{n.title}</strong></button>
										<ArrowRight />
										<div>
											{responses.map(step => <button key={step.path} onClick={() => inspect(step.path, true)}
												aria-label={step.title + (step.kind === "call" ? " · " + step.detail : "")} aria-description={step.problems[0]}>
												{step.title}{step.kind === "call" && " · " + step.detail}
												{step.problems.length > 0 && <span className="text-error">Check</span>}
											</button>)}
											{!responses.length && <button onClick={() => enter(n.path)}>Open empty handler</button>}
										</div>
									</div>;
								})}
								{!scope.nodes.length && <p>No handlers. Add a trigger to build a response.</p>}
							</div> : focusMode ? <>
								{stage && (stage.kind === "parallel" ? group(stage) : card(stage))}
								{(stage || !parent) && <FocusSummary stage={stage} inputs={graph.inputs} />}
							</> : scope.lane === "parallel" && parent ? group(parent) : <>
								{scope.nodes.map(n => <Fragment key={n.path}>
									{connector(n.index)}
									{n.kind === "parallel" ? group(n) : card(n)}
								</Fragment>)}
								{connector(scope.rows.length)}
							</>}
							{!scope.editable && <p role="alert">Fix this list in YAML to insert steps.</p>}
							{!scope.nodes.at(-1)?.terminal && parent && <small>{parent.kind === "event" ? "Return to listening" : parent.kind === "repeat" ? "Update state and repeat within limit" : "Continue in parent flow"}</small>}
						</div>
					</div>
				</div>
				{!readOnly && draft.source !== formatSource(doc) && <small className="wf-notice">Edits reformat YAML and remove comments. Undo restores them.</small>}
				{!focusMode && <div className="wf-tools" role="group" aria-label="Canvas controls">
					<button aria-label="Zoom out" title="Zoom out" disabled={view.zoom <= 0.5} onClick={() => view.scale(view.zoom - 0.1)}><Minus /></button>
					<button aria-label="Reset zoom" title="Reset zoom" onClick={() => view.fit(true)}>{Math.round(view.zoom * 100)}%</button>
					<button aria-label="Zoom in" title="Zoom in" disabled={view.zoom >= 2} onClick={() => view.scale(view.zoom + 0.1)}><Plus /></button>
					<button aria-label="Fit workflow" title="Fit workflow" onClick={() => view.fit()}><Maximize2 /></button>
					<button aria-label="Workflow settings" title="Inputs, outputs, agents and handlers" onClick={() => inspect("$.inputs", true)}><PanelRight /></button>
				</div>}
			</div>
			{showInspector && <aside ref={inspector} tabIndex={-1} aria-label="Step inspector" className="wf-inspector">
				<header>
					<InspectorIcon /><strong>{selected ? selected.title : overview ? "While running" : selection === "$.agents" ? "Agents" : "Workflow settings"}</strong>
					<button aria-label="Close inspector" onClick={close}><X /></button>
				</header>
				<SourceNavigation.Provider value={{ graph, visit: path => {
					const fields = inspector.current?.querySelector(".wf-fields");
					const field = document.activeElement?.closest(".wf-port")?.querySelector("select")?.getAttribute("aria-label") ?? undefined;
					const section = document.activeElement?.closest<HTMLElement>("[data-section]")?.dataset.section;
					setReturn({ path: selection, doc, top: fields?.scrollTop ?? 0, field, section });
					inspect(path, true);
				} }}>
				<div key={selection} className="wf-fields"
					onScroll={e => { views.fields = { path: selection, top: e.currentTarget.scrollTop }; }}>
					{returnTo?.doc === doc && returnTo.path !== selection && <button className="underline" onClick={() => {
						pendingField.current = returnTo;
						views.fields = returnTo;
						inspect(returnTo.path, true);
						setReturn(undefined);
					}}>Back to {graph.nodes.get(returnTo.path)?.title ?? "workflow settings"}</button>}
					{selected && <>
						<p>{inspectorSummary(selected)}</p>
						{selected.repairs.filter(r => !r.field?.startsWith("Bind ")).map((r, i) => <p className="text-error" key={i}>{r.message}</p>)}
						{selected.kind === "parallel" && <p>All branches must return the same type.</p>}
					</>}
					{selection === "$.agents" ? <fieldset disabled={readOnly} className="min-w-0"><WorkflowAgents {...props} /></fieldset> :
					overview ? <div className="wf-agent">
						<h3>{graph.watch.nodes.length} event handlers</h3>
						<p>Each trigger runs its own steps in order and returns to listening. Events can overlap or repeat.</p>
						{!readOnly && <ReviewReplacement hostId={props.hostId} projectId={props.projectId} catalogue={catalogue} doc={doc} edit={props.edit} />}
					</div> : selected?.kind === "agent" ? <WorkflowAgentInspector key={String(selected.value.agent)} {...props}
						picker={picker?.path === selected.path ? picker : undefined} fresh={fresh === selected.path} node={selected} /> :
						selected && selected.kind !== "unknown" ? <WorkflowStepInspector {...props} node={selected} inspect={inspectCall}
							remove={() => {
								const edit = removeNode(doc, selected);
								if (edit) apply({ ...edit, selection: "$.watch" }, false);
							}} /> : selected ? <p>Incomplete step. Open YAML to check its fields.</p> : <WorkflowSettings {...props} />}
				</div>
				</SourceNavigation.Provider>
				{selected && siblings && <footer className="flex items-center justify-between border-t border-border px-3 py-2">
					<button className="flex items-center gap-1 p-1 disabled:opacity-50" disabled={!selected.index}
						onClick={() => inspect(siblings[selected.index - 1].path, true)}><ArrowLeft className="size-4" /> Previous</button>
					<span>{selected.index + 1} / {siblings.length}</span>
					<button className="flex items-center gap-1 p-1 disabled:opacity-50" disabled={selected.index + 1 >= siblings.length}
						onClick={() => inspect(siblings[selected.index + 1].path, true)}>Next <ArrowRight className="size-4" /></button>
				</footer>}
			</aside>}
			<Dialog open={chooseCall} onOpenChange={value => { if (!value) insert(undefined); }}>
				<DialogContent className="workflow-page max-h-[90vh] overflow-auto" onKeyDown={e => { if (!isBackShortcut(e.nativeEvent)) e.stopPropagation(); }}
					onCloseAutoFocus={e => {
						e.preventDefault();
						if (!inspector.current?.contains(document.activeElement)) connection.current?.focus();
					}}>
					<DialogTitle>Call a workflow</DialogTitle>
					<DialogDescription>Choose a published revision from this project.</DialogDescription>
					{inserting !== undefined && <div className="wf-agent text-sm">
						<WorkflowCalls step={{}} graph={graph} scope={scope} catalogue={catalogue} doc={doc} inspect={inspectCall}
							readOnly={readOnly} sources={availableSources({ available: [...scope.inherited, ...scope.rows.slice(0, inserting).map(record)] }, doc, catalogue)}
							change={step => {
								insert(undefined);
								apply(insertCall(doc, graph, scope, inserting, step));
							}} />
					</div>}
				</DialogContent>
			</Dialog>
			{callee && <Callee focusMode={focusMode} definition={callee} hostId={props.hostId} catalogue={catalogue} close={() => setCallee(undefined)} restore={() => inspectOrigin.current?.focus()} />}
		</div>
	);
}

function Callee({ definition, focusMode, catalogue, hostId, close, restore }: Pick<Props, "catalogue" | "hostId" | "focusMode"> & {
	definition: Definition; close: () => void; restore: () => void;
}) {
	const doc = useMemo(() => callDocument(definition), [definition]);
	const graph = useMemo(() => {
		if (!doc) return undefined;
		const parsed = workflowGraph(doc, catalogue.contracts, catalogue.templates);
		return parsed && wireIssues(parsed, catalogue, doc);
	}, [doc, catalogue]);
	const [selection, select] = useState("$");
	const [views] = useState(newViewports);
	// Keep detail inside the Radix focus boundary and preserve the callee viewport.
	const navigation = useContext(TemplateNavigation);
	const [template, setTemplate] = useState<TemplateIntent>();
	const origin = useRef<HTMLElement | null>(null);
	function backToStep() {
		setTemplate(undefined);
		requestAnimationFrame(() => origin.current?.focus({ preventScroll: true }));
	}
	useBackNavigation(!!template, backToStep, 101);
	return <Dialog open onOpenChange={value => { if (!value) close(); }}>
		<DialogContent className="workflow-page h-[92vh] max-w-[96vw] p-2 [overflow-wrap:anywhere]"
			onCloseAutoFocus={e => { e.preventDefault(); restore(); }}
			onEscapeKeyDown={e => { if (template) { e.preventDefault(); backToStep(); } }}
			onKeyDown={e => { if (!isBackShortcut(e.nativeEvent)) e.stopPropagation(); }}>
			<DialogTitle className="pr-10">{versionName(definition.ref, catalogue)} · Read-only</DialogTitle>
			<DialogDescription>Close to return to this workflow.</DialogDescription>
			{template && navigation && <AgentTemplateLibrary scope={navigation.scope} active intent={template} close={backToStep} />}
			<TemplateNavigation.Provider value={navigation && { scope: navigation.scope, open: intent => {
				origin.current = document.activeElement as HTMLElement;
				setTemplate(intent);
			} }}>
				<div hidden={!!template} className="flex min-h-0 flex-1">
					{graph && doc ? <WorkflowCanvas inCallee focusMode={focusMode} hostId={hostId} catalogue={catalogue} draft={definition} graph={graph} doc={doc}
						selection={selection} select={select} views={views} readOnly edit={() => {}} update={() => {}} /> :
						<pre className="overflow-auto">{definition.source}</pre>}
				</div>
			</TemplateNavigation.Provider>
		</DialogContent>
	</Dialog>;
}
