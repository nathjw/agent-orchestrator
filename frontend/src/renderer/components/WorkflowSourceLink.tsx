import { createContext, useContext } from "react";
import type { Graph } from "../lib/workflow-graph";
import type { Source } from "../lib/workflow-ports";

export const SourceNavigation = createContext<{ graph: Graph; visit: (path: string) => void } | undefined>(undefined);

export function SourceLink({ source }: { source: Source }) {
	const nav = useContext(SourceNavigation);
	if (!nav) return null;
	const node = source.producer && [...nav.graph.nodes.values()].find(n => n.value === source.producer);
	const path = node?.path ?? (source.ref.startsWith("$in.") ? "$.inputs" : undefined);
	return path ? <button type="button" className="text-left text-xs underline" onClick={() => nav.visit(path)}>
		Show {node?.title ?? "workflow inputs"}
	</button> : null;
}

export function Uses({ nodes }: { nodes: { path: string; title: string }[] }) {
	const nav = useContext(SourceNavigation);
	return nodes.length ? <div>Used by {nodes.map(n =>
		<button type="button" className="mr-2 underline" key={n.path} onClick={() => nav?.visit(n.path)}>{n.title}</button>)}
		<p>Change the connection before renaming this step.</p></div> : null;
}
