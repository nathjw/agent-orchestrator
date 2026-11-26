import { useQuery } from "@tanstack/react-query";
import { Coins, Layers3 } from "lucide-react";
import { clientForHost } from "../../renderer/lib/host-clients";
import { apiErrorException } from "../../renderer/lib/api-error-exception";
import { formatTokenCount } from "../../renderer/lib/format-token-count";

export function TaskUsageBadge({ hostId, projectId, sessionId }: { hostId?: string; projectId?: string; sessionId: string }) {
	const enabled = import.meta.env.VITE_AO_THIN_CLIENT === "1" && Boolean(hostId);
	const query = useQuery({
		queryKey: ["task-usage", hostId, projectId ?? "all"],
		enabled,
		refetchInterval: 15_000,
		staleTime: 10_000,
		retry: 1,
		queryFn: async () => {
			const { data, error } = await clientForHost(hostId!).GET("/api/v1/usage/tasks", {
				params: { query: projectId ? { projectId } : {} },
			});
			if (error || !data) throw apiErrorException(error, "Could not load task usage.");
			return data.tasks;
		},
	});
	const usage = query.data?.find((row) => row.sessionId === sessionId);
	if (!enabled || !usage || (usage.tokens == null && usage.cost == null && usage.subscriptionValue == null)) return null;
	const notes = [
		`Task total across ${usage.agents} agents, including archived tabs and reviewers.`,
		usage.incomplete ? "Token coverage is incomplete." : "Tokens include native harness children once.",
		usage.costIncomplete
			? "Claude USD is a recorded subtotal; older native query history may be missing. This is not a billing statement."
			: "Claude USD estimate.",
	];
	return (
		<div
			className="flex flex-wrap items-start gap-x-3 gap-y-1.5 border-t border-border/60 bg-muted/20 px-3.5 py-2 text-[11px] leading-4 text-muted-foreground"
			title={notes.join(" ")}
			aria-label={notes.join(" ")}
		>
			<span className="shrink-0 text-[10px] font-medium uppercase tracking-wide">Task total</span>
			<span className="flex min-w-0 flex-1 flex-wrap items-center justify-end gap-x-3 gap-y-1.5">
				{usage.tokens != null ? (
					<span className="inline-flex items-center gap-1 whitespace-nowrap font-medium tabular-nums text-foreground/80">
						<Layers3 aria-hidden="true" className="size-3 shrink-0 text-muted-foreground" />
						<span>
							{formatTokenCount(usage.tokens)}
							{usage.incomplete ? "+" : ""}
						</span>
					</span>
				) : null}
				{usage.cost != null ? (
					<span className="inline-flex items-center gap-1 whitespace-nowrap font-medium tabular-nums text-foreground/80">
						<Coins aria-hidden="true" className="size-3 shrink-0 text-muted-foreground" />
						<span>
							≈
							{new Intl.NumberFormat(undefined, {
								style: "currency",
								currency: "USD",
								minimumFractionDigits: 2,
								maximumFractionDigits: 3,
							}).format(usage.cost)}
							{usage.costIncomplete ? "+" : ""}
						</span>
					</span>
				) : null}
			</span>
			{usage.subscriptionValue != null ? (
				<span className="inline-flex w-full items-center justify-end gap-1 whitespace-nowrap tabular-nums">
					<Coins aria-hidden="true" className="size-3 shrink-0" />
					Subscription value ≈${usage.subscriptionValue.toFixed(2)}
				</span>
			) : null}
		</div>
	);
}
