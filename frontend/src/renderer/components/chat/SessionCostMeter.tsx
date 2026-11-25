import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import type { components } from "../../../api/schema";
import { AlertTriangle } from "@/components/app-icons";
import { hasTrustedApiBaseUrl } from "../../lib/api-client";
import { clientForSessionHost } from "../../lib/host-clients";
import { LOCAL_HOST } from "../../lib/hosts";
import type { ConversationUsage } from "../../types/conversation";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "../ui/tooltip";

type SessionCost = components["schemas"]["SessionCostResponse"];
type Props = {
	sessionId: string;
	hostId?: string;
	harness: string;
	cloud?: boolean;
	usage?: ConversationUsage;
	running?: boolean;
};

/** Pricing and credentials stay on the owning daemon; other harnesses do no IO. */
export function SessionCostMeter(props: Props) {
	if (props.harness !== "claude-code" || props.cloud) return null;
	if (import.meta.env.VITE_AO_THIN_CLIENT === "1" && (!props.hostId || props.hostId === LOCAL_HOST)) return null;
	return <ClaudeSessionCostMeter {...props} />;
}

function ClaudeSessionCostMeter({ sessionId, hostId, usage, running }: Props) {
	const canRead = Boolean(sessionId && ((hostId && hostId !== LOCAL_HOST) || hasTrustedApiBaseUrl()));
	const fallback = usage?.currency === "USD" && validAmount(usage.cost) ? usage.cost : undefined;
	const native = useRef({ amount: fallback, revision: 0 });
	if (native.current.amount !== fallback) native.current = { amount: fallback, revision: native.current.revision + 1 };
	const query = useQuery({
		queryKey: ["session-cost", hostId ?? "local", sessionId],
		enabled: canRead,
		queryFn: async () => {
			const nativeRevision = native.current.revision;
			const { data, error, response } = await clientForSessionHost(hostId).GET(
				"/api/v1/sessions/{sessionId}/cost", { params: { path: { sessionId } } },
			);
			// Older daemon: retain the already-supported provider cost projection.
			if (response.status === 404 || response.status === 501) return null;
			if (error) throw error;
			if (!data) throw new Error("Empty session cost response");
			return { ...data, nativeRevision };
		},
		staleTime: 3_000,
		// A cost-only update need not coincide with chat/activity invalidation
		// (for example, while a shell waits), so keep its running fallback prompt.
		refetchInterval: (q) => q.state.data?.supported === false || q.state.data === null ? false : running ? 1_000 : 30_000,
		retry: false,
	});
	const previous = useRef({ running, cost: usage?.cost, tokens: usage?.totalTokens });
	useEffect(() => {
		const before = previous.current;
		previous.current = { running, cost: usage?.cost, tokens: usage?.totalTokens };
		// Turn transitions and measured usage must not wait for the next poll.
		// Claude's final USD reading can arrive just after completion.
		if (canRead && query.data !== null && query.data?.supported !== false && (before.running !== running || before.cost !== usage?.cost || before.tokens !== usage?.totalTokens)) {
			void query.refetch({ cancelRefetch: false });
		}
	}, [canRead, running, usage?.cost, usage?.totalTokens, query.data, query.refetch]);
	if (query.data?.supported === false) return null;
	const cost: SessionCost | undefined = query.data ?? (fallback !== undefined ? {
		supported: true, incomplete: false, subscriptionMetered: false,
		amount: fallback, currency: "USD", source: "claude",
	} : undefined);
	// SSE can deliver Claude's result just before its database write is visible
	// to the cost read. Keep that measured estimate while the read catches up.
	// Don't let an in-flight read replace a newer streamed native total. A read
	// started afterward can know more than the chat snapshot during a quiet tool;
	// it wins even if the amount decreased (for example, after a provider reset).
	// Proxy/helper prices remain authoritative when they supply their own total.
	const newerNative = native.current.revision > (query.data?.nativeRevision ?? -1);
	const amount = cost?.source === "claude" && fallback !== undefined && (newerNative || !validAmount(cost.amount)) ? fallback : validAmount(cost?.amount) ? cost.amount : undefined;
	const subscription = validAmount(cost?.subscriptionAmount) ? cost.subscriptionAmount : undefined;
	const label = cost?.source === "claude" && cost.subscriptionMetered ? "Plan value" : "Session cost";
	const partial = Boolean(cost?.incomplete);
	const unavailable = query.isError || Boolean(cost?.warnings?.length);
	return (
		<TooltipProvider>
			<Tooltip>
				<TooltipTrigger asChild>
					<span tabIndex={0} data-session-cost="" className="inline-flex shrink-0 items-center gap-1 whitespace-nowrap rounded text-xs tabular-nums text-muted-foreground focus-visible:outline-2 focus-visible:outline-ring"
						aria-label={`${partial ? "Partial " : ""}${label}: ${amount === undefined ? "unavailable" : `${money(amount)} USD estimated`}`}>
						{partial ? "Partial " : ""}{amount === undefined ? (unavailable ? "Cost unavailable" : "Cost pending") : `${label === "Plan value" ? "Plan " : ""}≈ ${money(amount)}`}
						{subscription !== undefined && subscription > 0 ? <span>+ {money(subscription)} plan</span> : null}
						{partial || unavailable ? <AlertTriangle aria-hidden="true" className="size-3 text-status-needs-you" /> : null}
					</span>
					</TooltipTrigger>
				<TooltipContent className="max-w-sm space-y-1 border border-(--color-border-overlay) shadow-none">
					<p className="font-medium">{label} estimate (USD)</p>
					<p>{cost?.source === "status-line" || cost?.source === "transcript" ? "Uses your Claude status-line pricing helper and this native session's transcript, including its subagents." : "Claude Code's reported estimate. Proxy prices and actual charges can differ."}</p>
					{cost?.subscriptionMetered ? <p>Subscription usage consumes plan limits; its value is separate from API spend.</p> : null}
					{cost?.warnings?.map((warning) => <p key={warning}>{warning}</p>)}
					{query.isError ? <p>Could not refresh pricing from this session's host.</p> : null}
					{amount === undefined ? <p>No cost has been reported yet. An unknown amount is not shown as zero.</p> : null}
				</TooltipContent>
			</Tooltip>
		</TooltipProvider>
	);
}

function validAmount(value: number | null | undefined): value is number {
	return typeof value === "number" && Number.isFinite(value) && value >= 0;
}

function money(amount: number): string {
	if (amount > 0 && amount < 0.0001) return "<$0.0001";
	return new Intl.NumberFormat("en-US", { style: "currency", currency: "USD", minimumFractionDigits: 2, maximumFractionDigits: amount < 0.01 ? 4 : 2 }).format(amount);
}
