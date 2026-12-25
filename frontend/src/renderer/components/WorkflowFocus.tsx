import { Fragment, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { port, dataType, expressionName } from "../lib/workflow-language";
import { record, type FlowNode, type Scope } from "../lib/workflow-graph";
import type { Fields } from "../lib/workflow-session";
import { LogIn, ChevronLeft, ChevronRight } from "./app-icons";
import { nodeIcon } from "./WorkflowThumbnail";

export function activeStage(scope: Scope, selected?: FlowNode) {
	if (scope.lane === "parallel") return scope.parent;
	if (selected?.scope === scope) return selected;
	if (selected?.scope.parent?.scope === scope) return selected.scope.parent;
	return undefined;
}

type StripProps = {
	scope: Scope;
	active?: FlowNode;
	title: string;
	select: (path: string) => void;
	connector: (index: number) => ReactNode;
};

export function WorkflowStages({ scope, active, title, select, connector }: StripProps) {
	const strip = useRef<HTMLDivElement>(null);
	const [overflow, setOverflow] = useState(false);
	const index = active ? active.index + 1 : 0;
	const count = scope.nodes.length + 1;
	const origin = scope.parent ? scope.path : "$.inputs";
	useLayoutEffect(() => {
		const el = strip.current!;
		function resize() {
			setOverflow(el.scrollWidth > el.parentElement!.clientWidth + 1);
			el.querySelector('[aria-current="step"]')?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
		}
		resize();
		if (typeof ResizeObserver === "undefined") return;
		const observer = new ResizeObserver(resize);
		observer.observe(el);
		return () => observer.disconnect();
	}, [scope.path, index, count]);
	function go(to: number) {
		if (to < 0 || to >= count) return;
		select(to ? scope.nodes[to - 1].path : origin);
		strip.current?.querySelectorAll<HTMLButtonElement>("[data-stage]")[to]?.focus();
	}
	function stage(i: number, node?: FlowNode) {
		const Icon = node ? nodeIcon(node) : LogIn;
		const text = node?.kind === "if" && node.detail.includes(" is ") ? node.detail : node?.title ?? title;
		return <button data-stage={i} data-kind={node?.kind} className="wf-stage"
			aria-current={i === index ? "step" : undefined} tabIndex={i === index ? 0 : -1}
			aria-label={`Stage ${i + 1} of ${count} · ${text}`} title={text}
			aria-description={node?.problems[0] ?? node?.detail}
			onClick={() => go(i)}
			onKeyDown={e => {
				const to = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: count - 1 }[e.key];
				if (to === undefined || e.altKey || e.ctrlKey || e.metaKey) return;
				e.preventDefault();
				go(to);
			}}>
			<span className="wf-icon"><Icon /></span>
			<span className="wf-copy"><small>{String(i + 1).padStart(2, "0")}</small><strong>{text}</strong></span>
			{!!node?.problems.length && <span className="text-error">!</span>}
		</button>;
	}
	return <div className="wf-strip">
		{overflow && <button aria-label="Previous stage" disabled={!index} onClick={() => go(index - 1)}><ChevronLeft /></button>}
		<div ref={strip} className="wf-stages" data-long={count > 4} role="group" aria-label="Workflow stages" aria-description="Use Left and Right arrows, Home or End to select a stage.">
			{stage(0)}
			{scope.nodes.map(n => <Fragment key={n.path}>
				{connector(n.index)}
				{stage(n.index + 1, n)}
			</Fragment>)}
			{connector(scope.rows.length)}
		</div>
		{overflow && <button aria-label="Next stage" disabled={index === count - 1} onClick={() => go(index + 1)}><ChevronRight /></button>}
	</div>;
}

export function FocusRoutes({ scope, selection }: { scope: Scope; selection: string }) {
	// Use the same tracks as the cards so each side meets its port,
	// including when the input summary wraps in a small pane.
	return <>
		{["split", "join"].map(side => <div key={side} className={"wf-stem wf-" + side + "-stem"} aria-hidden="true">
			{scope.nodes.map(n => {
				const y = (n.index + 0.5) / scope.nodes.length * 100;
				return <svg key={n.path} className="wf-routes" viewBox="0 0 100 100" preserveAspectRatio="none">
					<path fill="none" vectorEffect="non-scaling-stroke" d={`M0 50 C55 50 34 ${y} 100 ${y}`}
						data-active={selection === n.path || selection === scope.parent?.path} />
				</svg>;
			})}
		</div>)}
	</>;
}

export function FocusSummary({ stage, inputs }: { stage?: FlowNode; inputs: Fields }) {
	const fields = !stage ? inputs : record(stage.value.transform ?? stage.value.end ?? stage.value.with ?? stage.value.initial);
	if (!Object.keys(fields).length) return null;
	return <dl className="wf-summary">
		{Object.entries(fields).map(([name, value]) => <div key={name}>
			<dt>{port(name)}</dt>
			<dd title={JSON.stringify(value)}>{stage ? expressionName(value) : dataType(value)}</dd>
		</div>)}
	</dl>;
}
