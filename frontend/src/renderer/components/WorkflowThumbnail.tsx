import { workflowGraph, type FlowNode, type Kind } from "../lib/workflow-graph";
import { projection } from "../lib/workflow-session";
import { memo } from "react";
import { ArrowRight, Bot, FileSearch, GitFork, ShieldCheck, SearchCheck, Check, Clock, Code2, GitBranch, RotateCcw, User, Workflow, Zap } from "./app-icons";
import type { Definition } from "../lib/workflow-definitions";

export function nodeIcon(node: FlowNode) {
	return workflowIcon(node.kind, node.value.agent);
}

export function workflowIcon(kind: Kind, agent?: unknown) {
	if (kind === "agent") {
		switch (agent) {
			case "security-reviewer": return ShieldCheck;
			case "context-reviewer": return FileSearch;
			case "spec-reviewer": return SearchCheck;
			case "general-reviewer": return Code2;
			case "task.lead": return User;
		}
	}
	return stepIcon(kind);
}

export function stepIcon(kind: Kind) {
	switch (kind) {
		case "agent": return Bot;
		case "if": return GitBranch;
		case "parallel": return GitFork;
		case "repeat": return RotateCcw;
		case "wait": return Clock;
		case "end": return Check;
		case "human": return User;
		case "action": case "emit": case "event": return Zap;
		case "transform": return Code2;
		default: return Workflow;
	}
}

// Show the first split or a short sequence. Only read the daemon's JSON
// projection (or a local edit), never try to interpret raw YAML.
function summary(definition: Definition) {
	const doc = projection(definition.document ?? definition.source);
	if (!doc || !Array.isArray(doc.steps)) return;
	const graph = workflowGraph(doc);
	if (!graph) return;
	const sequence = graph.main.nodes;
	const split = sequence.findIndex(step => step.kind === "parallel");
	const branches = sequence[split]?.children[0]?.nodes ?? [];
	const events = graph.watch.nodes.length;
	const description = [
		sequence.length + (sequence.length === 1 ? " step" : " steps"),
		branches.length && branches.length + " parallel branches",
		events && events + (events === 1 ? " handler" : " handlers"),
	].filter(Boolean).join(" · ");
	const nodes = branches.length
		? [sequence[split - 1], ...branches.slice(0, 4), sequence[split + 1]]
		: sequence.slice(0, 5);
	return { nodes, split: branches.length > 0, description, extra: branches.length > 4 ? branches.length - 3 : 0 };
}

export const WorkflowThumbnail = memo(function WorkflowThumbnail({ definition }: { definition: Definition }) {
	const diagram = summary(definition);
	const nodes = diagram?.nodes ?? [];
	const parallel = diagram?.split;
	const points = nodes.map((step, i) => {
		const last = i === nodes.length - 1;
		const x = parallel ? (i === 0 ? 26 : last ? 214 : 120) : 120 + (i - (nodes.length - 1) / 2) * Math.min(84, 192 / (nodes.length - 1 || 1));
		const y = parallel && i && !last ? 60 + (i - (nodes.length - 1) / 2) * 29 : 60;
		return { x, y, Icon: step ? nodeIcon(step) : last ? Check : ArrowRight };
	});
	return (
		<span className="block">
			<span className="flex h-30 items-center justify-center border-b border-border bg-muted/40"
				style={{ backgroundImage: "radial-gradient(var(--border) 1px, transparent 1px)", backgroundSize: "15px 15px" }}>
				{!points.length ? <Code2 className="size-6 text-muted-foreground" /> : (
					<svg aria-hidden="true" viewBox="0 0 240 120" className="h-full max-w-full">
						{parallel ? points.slice(1, -1).map(({ y }) => (
							<path key={y} d={`M26 60 C78 60 60 ${y} 120 ${y} S162 60 214 60`}
								fill="none" stroke="currentColor" className="text-muted-foreground/60" strokeWidth="1.5" />
						)) : <path d={`M${points[0].x} 60 H${points.at(-1)!.x}`} stroke="currentColor" className="text-muted-foreground/60" strokeWidth="1.5" />}
						{points.map(({ x, y, Icon }, i) => (
							<g key={i} transform={`translate(${x - 13},${y - 13})`}>
								<rect width="26" height="26" rx="7" className="fill-background stroke-border" />
								{diagram && i === 4 && diagram.extra > 0 ?
									<text x="13" y="17" textAnchor="middle" className="fill-foreground text-xs">+{diagram.extra}</text> :
									<Icon x={5} y={5} width={16} height={16}
										className={i === 0 ? "text-muted-foreground" : i === points.length - 1 ? "text-success" : i % 2 ? "text-status-merged" : "text-status-working"} />}
							</g>
						))}
					</svg>
				)}
			</span>
			<span className="block px-4 pt-3 text-xs text-muted-foreground">{diagram?.description ?? "Open YAML to inspect this draft"}</span>
		</span>
	);
});
