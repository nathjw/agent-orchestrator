import { Fragment, useMemo, useLayoutEffect, useRef, useState } from "react";
import {
	addBranch, addHandler, insertCall, addRoleBranch, performanceBranch, branchRoles, canDuplicate, canMove, insertKinds, insertStep, moveNode, removeNode, type GraphEdit, type StepKind,
} from "../lib/workflow-edits";
import { label, record, visibleScope, workflowGraph, type Graph, type FlowNode, type Scope } from "../lib/workflow-graph";
import { availableSources, roleSettings } from "../lib/workflow-ports";
import { agentLabel } from "../lib/agent-options";
import { formatSource } from "../lib/workflow-session";
import {
	ArrowLeft, ArrowRight, Box, ChevronRight, Copy, Ellipsis, GitFork, GripVertical, Maximize2, Minus,
	PanelRight, Plus, Trash2, X, Zap,
} from "./app-icons";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { WorkflowAgentInspector } from "./WorkflowAgentInspector";
import { WorkflowRows, type RowsProps } from "./WorkflowRows";
import { stepIcon } from "./WorkflowThumbnail";
import { useWorkflowViewport, type Viewports } from "./useWorkflowViewport";
import type { Definition } from "../lib/workflow-definitions";
import { callDocument } from "../lib/workflow-composition";
import { ReviewReplacement, WorkflowCalls } from "./WorkflowCalls";
import { WorkflowStepInspector } from "./WorkflowStepInspector";
import { Dialog, DialogContent, DialogTitle, DialogDescription } from "./ui/dialog";
import "./workflow-canvas.css";

type Props = RowsProps & { views: Viewports; graph: Graph; jump?: { path: string } };
const laneName = (scope: Scope) => scope.lane === "then" ? "Then" : scope.lane === "else" ? "Else" : "Steps";
const name = (node: FlowNode) => node.kind === "if" ? "Condition" : node.kind === "human" ? "Decision" : label(node.kind);
const insertLabels: Partial<Record<StepKind, string>> = {
	Decision: "Human decision", Call: "Call a workflow…",
};
const insertHints: Record<StepKind, string> = {
	Agent: "Give an agent an assignment", Action: "Use a host action", Call: "Pin a published version",
	Parallel: "Start branches and join all results", Transform: "Map or combine values",
	Condition: "Choose between two paths", Wait: "Resume on an event", Decision: "Collect a choice and notes",
	Repeat: "Carry state between iterations", Emit: "Send a declared signal", End: "Return results or exit early",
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
	const { doc, readOnly, selection, select, views, draft, graph } = props;
	const overview = selection === "$.watch";
	const scope = overview ? graph.watch : visibleScope(graph, selection);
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
	const [opened, open] = useState<boolean>();
	const [compact, setCompact] = useState(false);
	const showInspector = opened ?? !compact;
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
	const handled = useRef<Props["jump"]>(undefined);
	const focus = useRef<"inspector" | "node" | "scope" | null>(null);
	const view = useWorkflowViewport(views, scope.path, graph, (a, b) => apply(moveNode(doc, a, b), false));
	const issues = Array.from(graph.nodes.values()).filter(n => n.problems.length);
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
		return Array.from(root.current!.querySelectorAll<HTMLButtonElement>("[data-node]"))
			.find(el => el.dataset.node === selection) ?? root.current!.querySelector<HTMLButtonElement>(".wf-origin");
	}
	useLayoutEffect(() => {
		if (props.jump && handled.current !== props.jump && selection === props.jump.path) {
			handled.current = props.jump;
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
				const fields = Array.from(pane.querySelectorAll<HTMLElement>("textarea:enabled, input:enabled, select:enabled"))
					.filter(el => !el.closest("details:not([open]), [hidden], [inert]") && (el.checkVisibility?.() ?? true));
				const error = selected?.problems.includes(props.message) ? props.message : "";
				const key = error.match(/\.(?:with|next|end|initial|transform)\.([\w-]+)/)?.[1];
				const fieldName = error.match(/\.(action|call|event|emit|wait|if|repeat|human):/)?.[1];
				const preferred = fieldName === "call" || (selected?.kind === "call" && error.includes(String(selected.value.call) + ":")) ? "Workflow version" : fieldName === "if" ? "Bind condition" :
					fieldName === "repeat" ? "Maximum iterations" : fieldName;
				const field = fields.find(el => preferred && el.getAttribute("aria-label") === preferred) ??
					fields.find(el => key && el.getAttribute("aria-label") === "Bind " + key) ??
					fields.find(el => el.getAttribute("aria-label") === "human") ??
					fields.find(el => ["Step ID", "id"].includes(el.getAttribute("aria-label") ?? "")) ?? fields.find(el => el.matches("input, textarea")) ?? fields[0];
				field?.focus();
				if (document.activeElement !== field) pane.focus();
			}
		} else if (pending === "node") target()?.focus();
		else if (pending === "scope") root.current?.querySelector<HTMLButtonElement>(".wf-origin")?.focus({ preventScroll: true });
		else if (changed && document.activeElement instanceof HTMLElement && document.activeElement.matches("[data-node]") &&
			root.current?.contains(document.activeElement) && document.activeElement.dataset.node !== selection &&
			document.activeElement.matches(":focus-visible")) target()?.focus();
		if (pending && menuAction.current && document.activeElement instanceof HTMLElement && root.current?.contains(document.activeElement)) {
			menuDestination.current = document.activeElement;
		}
	});
	function inspect(path: string, keyboard = false) {
		focus.current = compact || keyboard ? "inspector" : null;
		select(path);
		open(true);
	}
	function close() {
		open(false);
		focus.current = "node";
	}
	function enter(path: string) {
		focus.current = "scope";
		select(path);
		open(!compact);
	}
	function apply(edit?: GraphEdit, configure = true) {
		if (!edit || readOnly) return;
		focus.current = configure ? "inspector" : "node";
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
		if (readOnly || !node.scope.nodes.some(target => canMove(node, target))) return null;
		return <span className="wf-grip" data-grip={node.path} title="Drag to reorder within this group"><GripVertical /></span>;
	}
	function connector(index: number) {
		const items = insertKinds(scope, index);
		const previous = scope.nodes[index - 1];
		if (previous?.terminal && !scope.nodes[index]) return null;
		const title = previous ? "Insert after " + previous.title : scope.nodes.length ? "Insert before " + scope.nodes[0].title : "Add first step";
		return (
			<div className="wf-edge" data-active={graph.edges.some(edge => edge.to === scope.nodes[index]?.path &&
				(edge.from === selection || edge.to === selection || edge.from === selection + ".join"))}>
				{!readOnly && items.length > 0 && <DropdownMenu>
					<DropdownMenuTrigger data-connector={index} aria-label={title} title={title}><Plus />{!scope.nodes.length && "Add step"}</DropdownMenuTrigger>
					<DropdownMenuContent onCloseAutoFocus={menuClosed} className="wf-popup wf-insert">
						{items.map(kind => <DropdownMenuItem key={kind} aria-label={insertLabels[kind] ?? kind}
							onSelect={() => {
								if (kind === "Call") {
									menuAction.current = true;
									connection.current = root.current!.querySelector('[data-connector="' + index + '"]');
									insert(index);
								} else apply(insertStep(doc, graph, scope, index, kind));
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
		const Icon = stepIcon(node.kind);
		const branch = node.scope.lane === "parallel";
		const v = node.value;
		const ports = node.bindings.map(({ name: key, source }) =>
			label(typeof source === "string" && source.startsWith("$in.") ? source.slice(4) : key));
		const output = v.returns ? String(v.returns) : "";
		const prior = node.scope.nodes[node.index - 1];
		const combined = node.kind === "transform" && prior?.kind === "parallel" && prior.value.join === "all" &&
			node.sources.some(ref => ref === "$" + prior.value.id || ref.startsWith("$" + prior.value.id + "[]."));
		const settings = node.kind === "agent" && roleSettings(String(v.agent), doc, draft, props.catalogue);
		const detail = settings ? [
			settings.model === "default" ? agentLabel(String(settings.harness)) || "Choose harness" : settings.model,
			settings.effort === "default" ? "Default" : label(String(settings.effort)),
		].join(" · ") : combined ? "Transform · All " + prior.children[0].nodes.length + " results" : node.detail;
		const inputs = ports.join(" · ") || "No bindings";
		const description = [node.title, detail, settings && node.detail, ...node.bindings.map(b => b.name + (b.type ? " · " + b.type : "")), output, ...node.sources].filter(Boolean).join(" · ");
		return (
			<div key={node.path} className={branch ? "wf-card wf-branch" : "wf-card"} {...cardProps(node)}>
				{grip(node)}
				<button aria-label={node.title} aria-pressed={selection === node.path} data-node={node.path}
					className="wf-body" aria-description={description} title={description} onClick={e => inspect(node.path, !e.detail)}>
					<span className="wf-icon"><Icon /></span>
					<span className="wf-copy">
						<strong>{node.title}</strong>
						<span>{node.problems.length ? <em>{node.problems[0]}</em> : detail}</span>
						{node.kind === "agent" && <span className="wf-bindings">{inputs} <span>→ {output || "?"}</span></span>}
					</span>
				</button>
				{actions(node)}
				{branch && node.children.length > 0 && <button className="wf-nested" onClick={() => enter(node.children[0].path)}>
					{node.children[0].nodes.length} branches <ChevronRight />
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
		const stacked = view.width > 0 && (view.width < 610 || view.width < count * 178 + 44);
		const sources = branches.nodes.filter(canDuplicate);
		const roles = Array.from(branchRoles(doc, graph, branches).keys());
		const performance = !readOnly && performanceBranch(doc, graph, branches, draft, props.catalogue);
		const width = stacked ? Math.min(520, Math.max(292, view.width - 24)) : Math.max(460, Math.min(view.width - 52, count * 211 + 24));
		return (
			<div className="wf-group" {...cardProps(node)} data-stack={stacked} style={{ width }}>
				<header>
					{grip(node)}
					<button data-node={node.path} aria-pressed={selection === node.path} title={node.title}
						onClick={e => inspect(node.path, !e.detail)}>
						<GitFork /><strong>{node.title} · Parallel</strong><span>{count}</span>
					</button>
					{!readOnly && (count ? <DropdownMenu>
						<DropdownMenuTrigger disabled={!sources.length && !roles.length} title={count >= 8 ? "Maximum of eight branches" : "Start from a compatible branch"}>
							<Plus />Add branch
						</DropdownMenuTrigger>
						<DropdownMenuContent onCloseAutoFocus={menuClosed} className="wf-popup">
							{performance && <DropdownMenuItem onSelect={() => apply(performance)}>Performance · New local role</DropdownMenuItem>}
							{roles.map(role => <DropdownMenuItem key={role}
								onSelect={() => apply(addRoleBranch(doc, graph, branches, role))}>Use {role}</DropdownMenuItem>)}
							{sources.map(source => <DropdownMenuItem key={source.path}
								onSelect={() => apply(addBranch(doc, graph, branches, source))}>Start from {source.title}</DropdownMenuItem>)}
						</DropdownMenuContent>
					</DropdownMenu> : <button onClick={() => apply(addBranch(doc, graph, branches))}><Plus />Add branch</button>)}
					{actions(node)}
				</header>
				<div className="wf-fork" style={{ gridTemplateColumns: stacked ? "1fr" : "repeat(" + Math.max(count, 1) + ", minmax(0,1fr))" }}>
					<Routes scope={branches} selected={selection} stacked={stacked} />
					{branches.nodes.map(card)}
				</div>
				<span className="wf-join">{node.detail}</span>
			</div>
		);
	}
	const origin = overview ? "$.watch" : parent?.path ?? "$.inputs";
	const title = overview ? "While running" : parent ? parent.kind === "event" ? "On " + parent.title : parent.title + " · " + laneName(scope) : "Workflow inputs";
	const detail = overview ? "Independent triggers · Select a response to edit" : parent ? parent.kind === "event" ? [String(parent.value.event || "Choose a trigger"), trigger?.result].filter(Boolean).join(" · ") : branchSummary(scope)
		: Object.keys(graph.inputs).map(label).join(" · ") || "No inputs declared";
	const siblings = selected?.kind === "agent" && selected.scope.lane === "parallel" ? selected.scope.nodes : undefined;
	const InspectorIcon = selected ? stepIcon(selected.kind) : Box;
	return (
		<div className="wf-canvas" ref={root} onKeyDown={e => {
			if (inserting !== undefined || callee || e.defaultPrevented || e.nativeEvent.isComposing || e.key !== "Escape") return;
			if (view.drag) view.cancel();
			else if (showInspector) close();
			else if (overview) enter("$");
			else if (parent) enter(parent.kind === "event" ? "$" : parent.path);
			else return;
			e.preventDefault();
			e.stopPropagation();
		}}>
			<div className="wf-workspace" inert={compact && showInspector}>
				{(parent || overview || !readOnly || graph.watch.nodes.length > 0 || issues.length > 0) && <nav aria-label="Workflow scopes">
					{parent && <button onClick={() => enter(parent.kind === "event" ? "$" : parent.path)}><ArrowLeft />{parent.kind === "event" ? "Main flow" : "Back"}</button>}
					{overview ? <button onClick={() => enter("$")}><ArrowLeft />Main flow</button> :
						<button onClick={() => enter("$.watch")}><Zap />While running</button>}
					{overview && !readOnly && graph.watch.editable && <DropdownMenu>
						<DropdownMenuTrigger disabled={!catalogue.contracts.some(c => c.kind === "event")}><Plus />Add handler</DropdownMenuTrigger>
						<DropdownMenuContent onCloseAutoFocus={menuClosed} className="wf-popup">
							{catalogue.contracts.filter(c => c.kind === "event").map(c =>
								<DropdownMenuItem key={c.name} onSelect={() => apply(addHandler(doc, graph, c.name))}>{label(c.name)} · {c.result}</DropdownMenuItem>)}
						</DropdownMenuContent>
					</DropdownMenu>}
					{graph.watch.nodes.length > 0 && !overview && <DropdownMenu>
						<DropdownMenuTrigger><Zap />{handler?.title ?? "Event handlers"} ({graph.watch.nodes.length})</DropdownMenuTrigger>
						<DropdownMenuContent onCloseAutoFocus={menuClosed} className="wf-popup">
							{graph.watch.nodes.map(n => <DropdownMenuItem key={n.path} onSelect={() => enter(n.path)}>{n.title}</DropdownMenuItem>)}
						</DropdownMenuContent>
					</DropdownMenu>}
					{issues.length > 0 && <DropdownMenu>
						<DropdownMenuTrigger className="text-error">Check {issues.length} {issues.length === 1 ? "step" : "steps"}</DropdownMenuTrigger>
						<DropdownMenuContent onCloseAutoFocus={menuClosed} className="wf-popup">{issues.map(n => <DropdownMenuItem key={n.path} onSelect={() => inspect(n.path, true)}>
							{n.title} · {n.problems[0]}
						</DropdownMenuItem>)}</DropdownMenuContent>
					</DropdownMenu>}
				</nav>}
				<div {...view.viewportProps} className="wf-viewport" role="region" tabIndex={0} aria-label="Workflow canvas"
					data-drag={view.drag ? !view.drag.source ? "pan" : view.drag.target ? "move" : "invalid" : undefined}>
					<div className="wf-plane">
						<div ref={view.drawing} className="wf-drawing" style={{ zoom: view.zoom, width: Math.max(316, Math.min(overview ? 780 : 460, view.width)) }}>
							<button className="wf-origin wf-card" data-node={origin} aria-pressed={selection === origin}
								onClick={e => inspect(parent ? scope.path : origin, !e.detail)} title={title + " · " + detail}>
								<span className="wf-icon">{parent?.kind === "event" ? <Zap /> : <ArrowRight />}</span>
								<span className="wf-copy"><strong>{title}</strong><span>{detail}</span></span>
							</button>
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
							</div> : scope.lane === "parallel" && parent ? group(parent) : <>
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
				<div className="wf-tools">
					<button aria-label="Zoom out" disabled={view.zoom <= 0.5} onClick={() => view.scale(view.zoom - 0.1)}><Minus /></button>
					<button aria-label="Reset zoom" onClick={() => view.fit(true)}>{Math.round(view.zoom * 100)}%</button>
					<button aria-label="Zoom in" disabled={view.zoom >= 2} onClick={() => view.scale(view.zoom + 0.1)}><Plus /></button>
					<button aria-label="Fit workflow" title="Fit workflow" onClick={() => view.fit()}><Maximize2 /></button>
					<button aria-label="Workflow settings" title="Inputs, outputs, roles and handlers" onClick={() => inspect("$.inputs", true)}><PanelRight /></button>
				</div>
			</div>
			{showInspector && <aside ref={inspector} tabIndex={-1} aria-label="Step inspector" className="wf-inspector">
				<header>
					<InspectorIcon /><strong>{selected?.value.returns === "ReviewResult" && selected.kind === "agent"
						? "Reviewer" : selected ? name(selected) : overview ? "While running" : "Workflow settings"}</strong>
					<button aria-label="Close inspector" onClick={close}><X /></button>
				</header>
				<div key={selection} className="wf-fields">
					{selected && <>
						<h3>{selected.title}</h3>
						<p>{inspectorSummary(selected)}</p>
						{selected.problems.map(problem => <p className="text-error" key={problem}>{problem === props.message ? problem.split(": ").at(-1) : problem}</p>)}
						{selected.kind === "parallel" && <p>All branches must return the same type. The join keeps the order shown.</p>}
					</>}
					{overview ? <div className="wf-agent">
						<h3>{graph.watch.nodes.length} event handlers</h3>
						<p>Each trigger runs its own steps in order and returns to listening. Events can overlap or repeat.</p>
						{!readOnly && <ReviewReplacement catalogue={catalogue} doc={doc} edit={props.edit} />}
					</div> : selected?.kind === "agent" ? <WorkflowAgentInspector {...props} node={selected} /> :
						selected && selected.kind !== "unknown" ? <WorkflowStepInspector {...props} node={selected} inspect={inspectCall}
							remove={() => {
								const edit = removeNode(doc, selected);
								if (edit) apply({ ...edit, selection: "$.watch" }, false);
							}} /> : <WorkflowRows {...props} settings node={selected} />}
				</div>
				{selected && siblings && <footer className="flex items-center justify-between border-t border-border px-3 py-2">
					<button className="flex items-center gap-1 p-1 disabled:opacity-50" disabled={!selected.index}
						onClick={() => inspect(siblings[selected.index - 1].path, true)}><ArrowLeft className="size-4" /> Previous</button>
					<span>{selected.index + 1} / {siblings.length}</span>
					<button className="flex items-center gap-1 p-1 disabled:opacity-50" disabled={selected.index + 1 >= siblings.length}
						onClick={() => inspect(siblings[selected.index + 1].path, true)}>Next <ArrowRight className="size-4" /></button>
				</footer>}
			</aside>}
			<Dialog open={chooseCall} onOpenChange={value => { if (!value) insert(undefined); }}>
				<DialogContent className="workflow-page max-h-[90vh] overflow-auto" onKeyDown={e => e.stopPropagation()}
					onCloseAutoFocus={e => {
						e.preventDefault();
						if (!inspector.current?.contains(document.activeElement)) connection.current?.focus();
					}}>
					<DialogTitle>Call a workflow</DialogTitle>
					<DialogDescription>Choose a published revision from this project.</DialogDescription>
					{inserting !== undefined && <div className="wf-agent text-sm">
						<WorkflowCalls step={{}} scope={scope} catalogue={catalogue} doc={doc} inspect={inspectCall}
							readOnly={readOnly} sources={availableSources({ available: [...scope.inherited, ...scope.rows.slice(0, inserting).map(record)] }, doc, catalogue)}
							change={step => {
								insert(undefined);
								apply(insertCall(doc, graph, scope, inserting, step));
							}} />
					</div>}
				</DialogContent>
			</Dialog>
			{callee && <Callee definition={callee} hostId={props.hostId} catalogue={catalogue} close={() => setCallee(undefined)} restore={() => inspectOrigin.current?.focus()} />}
			{!readOnly && draft.source !== formatSource(doc) && <small className="wf-notice">Edits reformat YAML and remove comments. Undo restores them.</small>}
		</div>
	);
}

function Callee({ definition, catalogue, hostId, close, restore }: Pick<Props, "catalogue" | "hostId"> & {
	definition: Definition; close: () => void; restore: () => void;
}) {
	const doc = useMemo(() => callDocument(definition), [definition]);
	const graph = useMemo(() => doc && workflowGraph(doc, catalogue.contracts), [doc, catalogue]);
	const [selection, select] = useState("$");
	const [views] = useState<Viewports>(() => new Map());
	return <Dialog open onOpenChange={value => { if (!value) close(); }}>
		<DialogContent onCloseAutoFocus={e => { e.preventDefault(); restore(); }} className="workflow-page h-[92vh] max-w-[96vw] p-2 [overflow-wrap:anywhere]" onKeyDown={e => e.stopPropagation()}>
			<DialogTitle className="pr-10">{definition.ref} · Read-only</DialogTitle>
			<DialogDescription>Close to return to the caller.</DialogDescription>
			{graph && doc ? <WorkflowCanvas hostId={hostId} catalogue={catalogue} draft={definition} graph={graph} doc={doc}
				selection={selection} select={select} views={views} message="" readOnly edit={() => {}} update={() => {}} /> :
				<pre className="overflow-auto">{definition.source}</pre>}
		</DialogContent>
	</Dialog>;
}
