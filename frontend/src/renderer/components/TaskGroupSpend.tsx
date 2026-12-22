import { harnessDisplayName } from "../lib/agent-options";
import { useMemo, useState } from "react";
import { TaskCostLimitField } from "./TaskCostLimit";
import { Button } from "./ui/button";
import { workspaceQueryKeyForHost } from "../hooks/useWorkspaceQuery";
import { useMutation, useQueryClient, useQuery, type QueryFunctionContext } from "@tanstack/react-query";
import type { components } from "../../api/schema";
import { useConnectedHosts } from "../hooks/useHostConnection";
import { clientForSessionHost, connectionRevisionForHost } from "../lib/host-clients";
import { useNavigateToSession } from "../lib/navigate-to-session";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogTitle, DialogTrigger } from "./ui/dialog";
import type { Group } from "./TaskGroups";

type Cost = components["schemas"]["TaskGroupCost"];
type Scope = { hostId: string; group: Group };

// One shared project read across sidebar, inspector and board. The dialog and
// optional archive lane share the member rows. Late provider imports can be silent.
export function groupCostsQuery(hostId: string, projectId: string, connected: boolean, groupId?: string) {
	const revision = connectionRevisionForHost(hostId);
	return {
		queryKey: ["task-group-costs", hostId, projectId, revision, groupId],
		enabled: connected,
		staleTime: 10_000,
		refetchInterval: connected ? (groupId ? 2_000 : 15_000) : false as const,
		retry: false,
		queryFn: async ({ signal }: QueryFunctionContext) => {
			const client = clientForSessionHost(hostId);
			const { data, error } = groupId
				? await client.GET("/api/v1/projects/{projectId}/task-groups/{groupId}/costs", {
					params: { path: { projectId, groupId } }, signal,
				})
				: await client.GET("/api/v1/projects/{projectId}/task-groups/costs", {
					params: { path: { projectId } }, signal,
				});
			if (error || revision !== connectionRevisionForHost(hostId) || data?.projectId !== projectId ||
				!Array.isArray(data.groups)) throw new Error("Group costs unavailable");
			if (groupId) {
				const cost = data.groups[0];
				if (cost?.groupId !== groupId || (cost.tasks?.length ?? 0) !== cost.taskCount)
					throw new Error("Group breakdown unavailable");
			}
			return new Map(data.groups.map(cost => [cost.groupId, cost]));
		},
	};
}

function usd(value: number, compact = false) {
	const currency = new Intl.NumberFormat("en", {
		style: "currency", currency: "USD", currencyDisplay: "narrowSymbol",
		notation: compact && value >= 10_000 ? "compact" : "standard",
		minimumFractionDigits: compact ? 0 : 2, maximumFractionDigits: 2,
	});
	return value > 0 && value < 0.01 ? `<${currency.format(0.01)}` : currency.format(value);
}

// The task usage estimate can include charges excluded from group spend.
// Read reported contributions once for the visible group, never per card.
export function useArchivedGroupSpend(hostId: string | undefined, projectId: string | undefined,
	groupId: string | undefined, enabled: boolean) {
	const active = Boolean(enabled && hostId && projectId && groupId);
	const query = useQuery({
		...groupCostsQuery(hostId ?? "", projectId ?? "", active, groupId),
		refetchInterval: active ? 15_000 : false,
	});
	const tasks = active && groupId && !query.isError ? query.data?.get(groupId)?.tasks : undefined;
	const costs = useMemo(() => new Map(tasks?.map(task => [task.taskId, task.reportedCostUsd])), [tasks]);
	return (id: string) => {
		if (!groupId) return null;
		const amount = costs.get(id);
		const value = query.isLoading ? "Loading…" : !costs.has(id) ? "Unavailable"
			: amount == null ? "No reported USD" : usd(amount);
		return <div className="flex items-center justify-between gap-2 border-t border-border/60 px-3.5 py-2 text-[11px] text-muted-foreground">
			<span>In group spend</span>
			<span className="tabular-nums text-foreground">{value}</span>
		</div>;
	};
}

export function GroupSpendLabel({ cost, compact = false, loading = false }: {
	cost?: Cost; compact?: boolean; loading?: boolean;
}) {
	const amount = cost?.reportedCostUsd;
	const value = loading ? "Loading…" : !cost ? "Unavailable"
		: amount == null ? "No reported USD" : usd(amount, compact);
	const progress = cost?.maxCostUsd == null ? value : `${value} / ${usd(cost.maxCostUsd, compact)}`;
	const label = `Group spend · ${progress}`;
	const held = cost?.reached || cost?.resumeRequired;
	return <span className={`shrink-0 whitespace-nowrap tabular-nums ${held && compact ? "text-error" : ""}`} title={label}>
		{held && <span className={compact ? "sr-only" : "mr-1 text-error"}>On hold</span>}
		{compact ? <>
			<span aria-hidden>{amount == null ? "—" : value}</span>
			<span className="sr-only">{label}</span>
		</> : label}
	</span>;
}

export function TaskGroupSpend({ hostId, group }: Scope) {
	const connected = useConnectedHosts().includes(hostId);
	const summary = useQuery(groupCostsQuery(hostId, group.projectId, connected));
	const cost = connected && !summary.isError ? summary.data?.get(group.id) : undefined;
	return <Dialog key={JSON.stringify([hostId, group.projectId, group.id])}>
		<DialogTrigger asChild>
			<button type="button" disabled={!connected}
				className="rounded-md px-1.5 py-1 text-xs text-muted-foreground underline decoration-dotted underline-offset-4 hover:bg-muted hover:text-foreground">
				<GroupSpendLabel cost={cost} loading={summary.isLoading} />
			</button>
		</DialogTrigger>
		<DialogContent className="max-h-[80vh]">
			<DialogTitle className="break-words pr-6">{group.name}</DialogTitle>
			<GroupBreakdown hostId={hostId} group={group} connected={connected} />
		</DialogContent>
	</Dialog>;
}

function GroupBreakdown({ hostId, group, connected }: Scope & { connected: boolean }) {
	const open = useNavigateToSession();
	const query = useQuery(groupCostsQuery(hostId, group.projectId, connected, group.id));
	const cost = connected && !query.isError ? query.data?.get(group.id) : undefined;
	return <>
		<DialogDescription>Only USD reported by included harnesses counts. This includes past and archived work by leads, helpers and reviewers. Estimates are excluded. Reports may be delayed or incomplete.</DialogDescription>
		<div className="flex flex-wrap items-center justify-between gap-2 text-sm font-medium" role="status">
			<GroupSpendLabel cost={cost} loading={query.isLoading} />
			{cost && <span className="text-xs font-normal text-muted-foreground">
				{`Tasks reporting USD · ${cost.reportingTaskCount} of ${cost.taskCount}`}
			</span>}
			{connected && query.isError && <button type="button" className="underline"
				onClick={() => void query.refetch()}>Retry</button>}
		</div>
		{cost?.revision && <GroupBudget hostId={hostId} group={group} cost={cost} revision={cost.revision} />}
		{cost?.taskCount === 0 && <p className="text-sm">No current tasks in this group</p>}
		<ul className="min-h-0 divide-y divide-border overflow-y-auto text-sm">
			{cost?.tasks?.map(task => <li key={task.taskId} className="flex items-start justify-between gap-3 py-2">
				<div className="min-w-0 break-words">
					<DialogClose asChild>
						<button type="button" className="max-w-full text-left text-primary hover:underline"
							onClick={() => open(group.projectId, task.taskId, hostId)}>
							{task.displayName}
							{task.taskId !== task.displayName && <span className="ml-2 text-xs text-muted-foreground">{task.taskId}</span>}
						</button>
					</DialogClose>
					{task.archived && <span className="ml-2 text-xs text-muted-foreground">Archived</span>}
					{!!task.excludedHarnesses?.length && <p className="text-xs text-muted-foreground">
						{`Excluded · ${task.excludedHarnesses.map(harnessDisplayName).join(", ")}`}
					</p>}
				</div>
				<span className="shrink-0 tabular-nums">{task.reportedCostUsd == null ? "No reported USD" : usd(task.reportedCostUsd)}</span>
			</li>)}
		</ul>
	</>;
}

function GroupBudget({ hostId, group, cost, revision }: Scope & { cost: Cost; revision: number }) {
	const cache = useQueryClient();
	const [draft, setDraft] = useState<{ limit: number | null; revision: number }>();
	const [valid, setValid] = useState(true);
	const stale = draft && draft.revision !== revision;
	const save = useMutation({
		mutationFn: async (action: "save" | "resume") => {
			const client = clientForSessionHost(hostId);
			const params = { path: { projectId: group.projectId, groupId: group.id } };
			const response = action === "resume"
				? await client.POST("/api/v1/projects/{projectId}/task-groups/{groupId}/resume", {
					params, body: { revision },
				})
				: await client.PUT("/api/v1/projects/{projectId}/task-groups/{groupId}/cost-limit", {
					params, body: { revision: draft!.revision, maxCostUsd: draft!.limit },
				});
			if (response.error || !response.data?.ok) throw new Error("Couldn’t save this group. Check for changes and try again.");
		},
		onSuccess: () => setDraft(undefined),
		onSettled: async () => {
			await Promise.all([
				["task-group-costs", hostId, group.projectId], ["task-groups", hostId, group.projectId],
				["task-cost-limit", hostId], workspaceQueryKeyForHost(hostId),
			].map(queryKey => cache.invalidateQueries({ queryKey })));
		},
	});
	return <div className="space-y-2 border-y border-border py-3 text-xs">
		<div className="flex flex-wrap items-center gap-2">
			<TaskCostLimitField inline label="Group limit (USD)"
				value={draft ? draft.limit : cost.maxCostUsd}
				onChange={limit => setDraft({ limit, revision: draft?.revision ?? revision })}
				onValidityChange={setValid} disabled={save.isPending} />
			<Button type="button" size="sm" variant="secondary"
				disabled={!valid || !draft || stale || save.isPending} onClick={() => save.mutate("save")}>
				Save cost limit
			</Button>
			{draft && <Button type="button" size="sm" variant="ghost" disabled={save.isPending}
				onClick={() => { setDraft(undefined); save.reset(); }}>Cancel</Button>}
		</div>
		<p className="text-muted-foreground">The daemon stops all teams at the reported limit. Delayed reports and in-flight calls can cause overspending.</p>
		{draft?.limit != null && valid && draft.limit <= (cost.reportedCostUsd ?? 0) &&
			<p role="alert" className="text-error">This would put all teams in the group on hold.</p>}
		{cost.reached ? <p role="alert" className="text-error">
			{cost.pendingStops ? `Group limit reached. Teams still stopping · ${cost.pendingStops}` : "Group limit reached. Raise or remove it in Group spend."}
		</p> : cost.resumeRequired && <>
			<p>In Group spend, allow resumption. Then resume stopped agents individually.</p>
			<Button type="button" size="sm" disabled={!!draft || save.isPending} onClick={() => save.mutate("resume")}>
				Allow resumption
			</Button>
		</>}
		{(stale || save.error) && <p role="alert" className="text-error">Couldn’t save this group. Check for changes and try again.</p>}
	</div>;
}
