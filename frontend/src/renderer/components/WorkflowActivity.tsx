import { useInfiniteQuery } from "@tanstack/react-query";
import { useState } from "react";
import type { components } from "../../api/schema";
import type { TemplateScope } from "../hooks/useAgentTemplates";
import { clientForSessionHost } from "../lib/host-clients";
import { versionOf, workflowName } from "../lib/workflow-definitions";
import { Button } from "./ui/button";
import { subtle } from "./AgentTemplateSummary";

export type ActivityItem = components["schemas"]["StoreWorkflowActivityItem"];

export function WorkflowActivity({ scope, target, runs, open, active }: {
	active: boolean; scope: TemplateScope; target: string; runs: boolean; open: (item: ActivityItem) => void;
}) {
	const { hostId, projectId, connection, catalogue } = scope;
	const [all, setAll] = useState(false);
	const query = useInfiniteQuery({
		queryKey: ["workflow-catalogue", hostId, projectId, connection, "activity", target, runs, all],
		initialPageParam: "", enabled: active, staleTime: 0, retry: false, refetchOnMount: "always",
		queryFn: async ({ pageParam, signal }) => {
			const { data, error } = await clientForSessionHost(hostId).POST("/api/v1/projects/{projectId}/workflows/activity", {
				signal, params: { path: { projectId } }, body: { ref: target, runs, allVersions: all, cursor: pageParam },
			});
			if (error || !data?.items) throw new Error("Activity unavailable. Check access and the host connection.");
			return data;
		},
		getNextPageParam: page => page.next || undefined,
	});
	const pages = query.data?.pages ?? [];
	const items = new Map(pages.flatMap(page => page.items.map(row => [row.kind + "/" + (runs ? row.run : row.id), row] as const)));
	const partial = pages.some(p => p.incomplete);
	return <section className="space-y-2">
		<div className="flex flex-wrap items-center justify-between gap-2">
			<h2 className="font-semibold">{runs ? "Recent runs" : "Saved tasks and queue selections"}</h2>
			{runs && <Button size="sm" variant="outline" aria-pressed={all} onClick={() => setAll(!all)}>{all ? "Only v" + versionOf(target) : "All versions"}</Button>}
		</div>
		{runs && <p className={subtle}>{all ? "All versions" : "Only v" + versionOf(target)} · One entry per recorded run</p>}
		{partial && <p>Some earlier records could not be verified. Results are incomplete.</p>}
		{[...items].map(([key, item]) => {
			const root = catalogue.definitions.find(d => d.ref === item.root && d.published);
			const queue = item.kind === "Queue item";
			return <div key={key} className="flex flex-wrap items-center gap-2 border-t border-border py-2">
				<div className="min-w-44 flex-1">
					<strong>{item.title || item.kind + " · " + item.id}</strong>
					<p>{item.kind} · {item.status || "Saved"}{item.started ? " · " + new Date(item.started).toLocaleString() : ""}</p>
					<p className={subtle}>{item.calls?.length ? "Through " : "Root · "}{workflowName(item.root, root)} · {item.root}</p>
					{item.calls?.map((path, i) => <p key={i} className={subtle}>{path}</p>)}
				</div>
				{queue || item.run && !item.historical ? <Button size="sm" variant="outline" onClick={() => open(item)}>{queue ? "Open queue item" : "View run"}</Button> :
					item.historical && <p>Earlier execution · No longer the task’s current Run</p>}
			</div>;
		})}
		{query.isFetching ? <p role="status">Loading activity…</p> : query.isError ? <p role="alert">{query.error.message} <button className="underline" onClick={() => query.refetch()}>Retry</button></p> :
			!items.size && !partial && <p>{query.hasNextPage ? "No matches on these pages." : runs ? "No recorded runs for this selection." : "No saved selections found."}</p>}
		{query.hasNextPage && <Button size="sm" disabled={query.isFetching} variant="outline" onClick={() => query.fetchNextPage()}>Load more</Button>}
	</section>;
}
