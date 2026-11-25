import { useQuery } from "@tanstack/react-query";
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
		<span
			className="mt-1 flex flex-wrap items-center gap-x-2 text-[11px] tabular-nums text-muted-foreground"
			title={notes.join(" ")}
			aria-label={notes.join(" ")}
		>
			<span>Task total</span>
			{usage.tokens != null ? (
				<span>
					{formatTokenCount(usage.tokens)}
					{usage.incomplete ? "+" : ""}
				</span>
			) : null}
			{usage.cost != null ? (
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
			) : null}
			{usage.subscriptionValue != null ? <span>Subscription value ≈${usage.subscriptionValue.toFixed(2)}</span> : null}
		</span>
	);
}
