import { memo } from "react";
import { ArrowRight, Bot, Check, Clock, Code2, GitBranch, RotateCcw, User, Workflow, Zap } from "./app-icons";
import type { Definition } from "../lib/workflow-definitions";

type Step = Record<string, unknown>;
function steps(value: unknown): Step[] {
	return Array.isArray(value) ? value.filter((v) => v && typeof v === "object") : [];
}

function symbol(step: Step) {
	if ("agent" in step) return Bot;
	if ("if" in step) return GitBranch;
	if ("repeat" in step) return RotateCcw;
	if ("wait" in step) return Clock;
	if ("end" in step) return Check;
	if ("human" in step) return User;
	if ("action" in step || "emit" in step) return Zap;
	if ("transform" in step) return Code2;
	return Workflow;
}

// Show the first split or a short sequence. Only read the daemon's JSON
// projection (or locally edited rows), never try to interpret raw YAML.
function summary(definition: Definition) {
	let doc;
	try {
		doc = JSON.parse(definition.document ?? definition.source);
	} catch {
		return;
	}
	if (!Array.isArray(doc?.steps)) return;
	const sequence = steps(doc.steps);
	const split = sequence.findIndex((step) => Array.isArray(step.parallel));
	const branches = steps(sequence[split]?.parallel);
	const events = steps(doc.watch).length;
	const description = [
		sequence.length + (sequence.length === 1 ? " step" : " steps"),
		branches.length && branches.length + " parallel branches",
		events && events + (events === 1 ? " handler" : " handlers"),
	].filter(Boolean).join(" · ");
	const nodes = branches.length
		? [sequence[split - 1], ...branches.slice(0, 4), sequence[split + 1]]
		: sequence.slice(0, 5);
	return { nodes, split: branches.length > 0, description };
}

export const WorkflowThumbnail = memo(function WorkflowThumbnail({ definition }: { definition: Definition }) {
	const diagram = summary(definition);
	const nodes = diagram?.nodes ?? [];
	const parallel = diagram?.split;
	const points = nodes.map((step, i) => {
		const last = i === nodes.length - 1;
		const x = parallel ? (i === 0 ? 26 : last ? 214 : 120) : 120 + (i - (nodes.length - 1) / 2) * Math.min(84, 192 / (nodes.length - 1 || 1));
		const y = parallel && i && !last ? 60 + (i - (nodes.length - 1) / 2) * 29 : 60;
		return { x, y, Icon: step ? symbol(step) : last ? Check : ArrowRight };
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
								<Icon x={5} y={5} width={16} height={16}
									className={i === 0 ? "text-muted-foreground" : i === points.length - 1 ? "text-success" : i % 2 ? "text-status-merged" : "text-status-working"} />
							</g>
						))}
					</svg>
				)}
			</span>
			<span className="block px-4 pt-3 text-xs text-muted-foreground">{diagram?.description ?? "Open YAML to inspect this draft"}</span>
		</span>
	);
});
