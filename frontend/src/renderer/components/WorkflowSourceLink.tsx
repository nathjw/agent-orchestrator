import { dataType, expressionName } from "../lib/workflow-language";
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

export function Uses({ nodes, call }: { nodes: { path: string; title: string; sources?: string[] }[]; call?: string }) {
	const nav = useContext(SourceNavigation);
	return nodes.length ? <div>Used by {nodes.map(n => {
		const outputs = call && n.sources?.filter(ref => ref.startsWith("$" + call + ".")).map(expressionName);
		return <button type="button" className="mr-2 underline" key={n.path} onClick={() => nav?.visit(n.path)}>
			{n.title}{outputs && outputs.length > 0 && " · " + outputs.join(", ")}
		</button>;
	})}
		<p>Change the connection before renaming this step.</p></div> : null;
}

// Keep the exact path available when two step or port names format alike.
// Disabled options explain why a sibling cannot replace this connection.
export function CallOptions({ sources, available, expected, current }: {
	sources: Map<string, Source>; available: Source[]; expected: string; current?: Source;
}) {
	const valid = new Set(available);
	const excluded = [...sources.values()].filter(item => item.producer?.call && item.ref.includes(".") &&
		item !== current && !valid.has(item));
	if (!excluded.length) return null;
	return <optgroup label="Incompatible outputs">
		{excluded.map(item => <option key={item.ref} value={item.ref} disabled>
			{item.title} · {dataType(item.type, true)} · {item.type === expected ? "Check required source, fields or validation" :
				item.type.endsWith("?") && !expected.endsWith("?") ? "Optional value" : "Needs " + dataType(expected, true)}
		</option>)}
	</optgroup>;
}
