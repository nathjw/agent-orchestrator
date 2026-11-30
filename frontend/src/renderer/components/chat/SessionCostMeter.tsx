import { useTranslation } from "react-i18next";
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
	reviewId?: string;
	hostId?: string;
	harness: string;
	usage?: ConversationUsage;
	running?: boolean;
};

/** Pricing and credentials stay on the owning daemon; other harnesses do no IO. */
export function SessionCostMeter(props: Props) {
	if (props.harness !== "claude-code") return null;
	if (import.meta.env.VITE_AO_THIN_CLIENT === "1" && (!props.hostId || props.hostId === LOCAL_HOST)) return null;
	return <ClaudeSessionCostMeter key={JSON.stringify([props.hostId, props.sessionId, props.reviewId])} {...props} />;
}

function ClaudeSessionCostMeter({ sessionId, reviewId, hostId, usage, running }: Props) {
	const { t } = useTranslation();
	// Reviewer snapshots carry the lead's sessionId. Their own reported usage is
	// authoritative here; the session cost endpoint prices only the lead.
	const canRead = Boolean(!reviewId && sessionId && ((hostId && hostId !== LOCAL_HOST) || hasTrustedApiBaseUrl()));
	const fallback = usage?.currency === "USD" && validAmount(usage.cost) ? usage.cost : undefined;
	const native = useRef({ amount: fallback, revision: 0 });
	if (native.current.amount !== fallback) native.current = { amount: fallback, revision: native.current.revision + 1 };
	const query = useQuery({
		queryKey: reviewId ? ["review-cost", hostId ?? "local", reviewId] : ["session-cost", hostId ?? "local", sessionId],
		enabled: canRead,
		queryFn: async () => {
			if (reviewId) return null;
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
	const planValue = cost?.source === "claude" && cost.subscriptionMetered;
	const label = t(planValue ? "sessionCost.planLabel" : "sessionCost.label");
	const partial = Boolean(cost?.incomplete);
	const unavailable = query.isError || Boolean(cost?.warnings?.length);
	const accessibleValue = `${label}: ${amount === undefined ? t("sessionCost.unavailableAmount") : t("sessionCost.estimatedAmount", { amount: money(amount) })}`;
	const displayValue = amount === undefined ? t(unavailable ? "sessionCost.unavailable" : "sessionCost.pending") : planValue ? t("sessionCost.planAmount", { amount: money(amount) }) : `≈ ${money(amount)}`;
	return (
		<TooltipProvider>
			<Tooltip>
				<TooltipTrigger asChild>
					<span tabIndex={0} data-session-cost="" className="inline-flex shrink-0 items-center gap-1 whitespace-nowrap rounded text-xs tabular-nums text-muted-foreground focus-visible:outline-2 focus-visible:outline-ring"
						aria-label={partial ? t("sessionCost.partialValue", { value: accessibleValue }) : accessibleValue}>
						{partial ? t("sessionCost.partialValue", { value: displayValue }) : displayValue}
						{subscription !== undefined && subscription > 0 ? <span>{t("sessionCost.subscriptionAmount", { amount: money(subscription) })}</span> : null}
						{partial || unavailable ? <AlertTriangle aria-hidden="true" className="size-3 text-status-needs-you" /> : null}
					</span>
					</TooltipTrigger>
				<TooltipContent className="max-w-sm space-y-1 border border-(--color-border-overlay) shadow-none">
					<p className="font-medium">{t("sessionCost.heading", { label })}</p>
					<p>{t(cost?.source === "status-line" || cost?.source === "transcript" ? "sessionCost.helperEstimate" : "sessionCost.nativeEstimate")}</p>
					{cost?.subscriptionMetered ? <p>{t("sessionCost.subscriptionHint")}</p> : null}
					{cost?.warnings?.map((warning) => <p key={warning}>{warning}</p>)}
					{query.isError ? <p>{t("sessionCost.refreshFailed")}</p> : null}
					{amount === undefined ? <p>{t("sessionCost.notReported")}</p> : null}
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
