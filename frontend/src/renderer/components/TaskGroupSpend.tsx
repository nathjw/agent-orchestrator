import { useQuery, type QueryFunctionContext } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import type { components } from "../../api/schema";
import { useConnectedHosts } from "../hooks/useHostConnection";
import { clientForSessionHost, connectionRevisionForHost } from "../lib/host-clients";
import { useNavigateToSession } from "../lib/navigate-to-session";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogTitle, DialogTrigger } from "./ui/dialog";
import type { Group } from "./TaskGroups";

type Cost = components["schemas"]["TaskGroupCost"];
type Scope = { hostId: string; group: Group };

// One shared project read across sidebar, inspector and board. Only an open
// dialog subscribes to member rows. Late provider imports can be silent.
export function groupCostsQuery(hostId: string, projectId: string, connected: boolean, groupId?: string) {
	const revision = connectionRevisionForHost(hostId);
	return {
		queryKey: ["task-group-costs", hostId, projectId, revision, groupId],
		enabled: connected,
		staleTime: 10_000,
		refetchInterval: connected ? 15_000 : false as const,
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

function usd(value: number, locale: string, compact = false) {
	const currency = new Intl.NumberFormat(locale, {
		style: "currency", currency: "USD", currencyDisplay: "narrowSymbol",
		notation: compact && value >= 10_000 ? "compact" : "standard",
		minimumFractionDigits: compact ? 0 : 2, maximumFractionDigits: 2,
	});
	return value > 0 && value < 0.01 ? `<${currency.format(0.01)}` : currency.format(value);
}

export function GroupSpendLabel({ cost, compact = false, loading = false }: {
	cost?: Cost; compact?: boolean; loading?: boolean;
}) {
	const { t, i18n } = useTranslation();
	const amount = cost?.reportedCostUsd;
	const value = loading ? t("common.loading") : !cost ? t("taskGroup.costFailed")
		: amount == null ? t("taskGroup.noUsd") : usd(amount, i18n.language, compact);
	const label = t("taskGroup.reported", { amount: value });
	return <span className="shrink-0 whitespace-nowrap tabular-nums" title={label}>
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
	const { t, i18n } = useTranslation();
	const open = useNavigateToSession();
	const query = useQuery(groupCostsQuery(hostId, group.projectId, connected, group.id));
	const cost = connected && !query.isError ? query.data?.get(group.id) : undefined;
	return <>
		<DialogDescription>{t("taskGroup.accounting")}</DialogDescription>
		<div className="flex flex-wrap items-center justify-between gap-2 text-sm font-medium" role="status">
			<GroupSpendLabel cost={cost} loading={query.isLoading} />
			{cost && <span className="text-xs font-normal text-muted-foreground">
				{t("taskGroup.coverage", { reporting: cost.reportingTaskCount, total: cost.taskCount })}
			</span>}
			{connected && query.isError && <button type="button" className="underline"
				onClick={() => void query.refetch()}>{t("remote.retry")}</button>}
		</div>
		{cost?.taskCount === 0 && <p className="text-sm">{t("taskGroup.empty")}</p>}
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
					{task.archived && <span className="ml-2 text-xs text-muted-foreground">{t("taskPresentation.archived")}</span>}
					{!!task.excludedHarnesses?.length && <p className="text-xs text-muted-foreground">
						{t("taskGroup.excluded", { harnesses: task.excludedHarnesses.join(", ") })}
					</p>}
				</div>
				<span className="shrink-0 tabular-nums">{task.reportedCostUsd == null ? t("taskGroup.noUsd") : usd(task.reportedCostUsd, i18n.language)}</span>
			</li>)}
		</ul>
	</>;
}
