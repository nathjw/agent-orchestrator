import { QueryClientContext, useQuery } from "@tanstack/react-query";
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { components } from "../../../api/schema";
import { ChevronRight } from "@/components/app-icons";
import { TooltipTrigger } from "../ui/tooltip";
import { clientForSessionHost } from "../../lib/host-clients";
import { LOCAL_HOST } from "../../lib/hosts";
import type { ConversationSnapshot } from "../../types/conversation";
import { Popover, PopoverContent, PopoverTrigger } from "../ui/popover";

export type TurnCost = components["schemas"]["ChatTurnCost"];
type Display = "high" | "all" | "hover";
const preference = "ao.chat.costDisplay";
function initialDisplay(): Display {
	try {
		const value = localStorage.getItem(preference);
		if (value === "all" || value === "hover") return value;
	} catch { /* Storage can be unavailable. */ }
	return "high";
}

const dollars = new Intl.NumberFormat("en-US", { style: "currency", currency: "USD" });
const subcent = new Intl.NumberFormat("en-US", { style: "currency", currency: "USD", maximumFractionDigits: 4 });

export function money(amount: number): string {
	if (amount > 0 && amount < 0.0001) return "<$0.0001";
	return (amount < 0.01 ? subcent : dollars).format(amount);
}

type Costs = {
	turns: Map<string, TurnCost>;
	display: Display;
	setDisplay: (display: Display) => void;
	truncated: boolean;
	target?: string;
	jump: (id?: string) => void;
	/** Undefined until the host answers; false when it does not support chat costs. */
	supported?: boolean;
};
export const ChatCosts = createContext<Costs | undefined>(undefined);

type Props = { hostId?: string; reviewId?: string; snapshot: ConversationSnapshot; running: boolean; children: ReactNode };
export function ChatCostProvider({ children, ...props }: Props) {
	const client = useContext(QueryClientContext);
	if (!client) return children;
	return <ClaudeChatCosts {...props}>{children}</ClaudeChatCosts>;
}

function ClaudeChatCosts({ snapshot, reviewId, hostId, running, children }: Props) {
	const { sessionId, conversationId, activeBranchId } = snapshot;
	const enabled = !!hostId && hostId !== LOCAL_HOST && snapshot.harness === "claude-code" && !!sessionId && !!conversationId;
	const [display, setDisplayState] = useState(initialDisplay);
	const setDisplay = useCallback((next: Display) => {
		setDisplayState(next);
		try { localStorage.setItem(preference, next); } catch { /* Keep the in-memory choice. */ }
	}, []);
	const [target, jump] = useState<string>();
	const { data, refetch } = useQuery({
		queryKey: ["chat-costs", hostId, sessionId, reviewId, conversationId, activeBranchId],
		queryFn: async ({ signal }) => {
			if (!enabled) return null;
			const api = clientForSessionHost(hostId);
			const result = reviewId
				? await api.GET("/api/v1/reviews/{reviewId}/chat-costs", { params: { path: { reviewId } }, signal })
				: await api.GET("/api/v1/sessions/{sessionId}/chat-costs", { params: { path: { sessionId } }, signal });
			if (result.response.status === 404 || result.response.status === 501) return null;
			if (result.error || !result.data) throw new Error("Cannot read chat costs");
			return result.data;
		},
		enabled,
		retry: false,
		staleTime: 3000,
	});
	// Coalesce streamed readings and allow the durable write to catch up with SSE.
	const reported = snapshot.usage?.cost;
	const previous = useRef({ reported, running });
	useEffect(() => {
		const before = previous.current;
		previous.current = { reported, running };
		if (!enabled || data === null || (before.reported === reported && before.running === running)) return;
		const timer = window.setTimeout(() => void refetch(), running ? 600 : 200);
		return () => clearTimeout(timer);
	}, [enabled, conversationId, reported, running, refetch, data === null]);
	useEffect(() => jump(undefined), [hostId, sessionId, reviewId, conversationId, activeBranchId]);
	const turns = useMemo(() => new Map(data?.turns?.map(turn => [turn.turnId, turn])), [data]);
	const value = useMemo(() => ({ turns, display, setDisplay, truncated: !!data?.truncated, target, jump, supported: data === undefined ? undefined : data !== null }), [turns, display, data, target]);
	const ranks = useMemo(() => {
		const visible = new Map<string, Rank>();
		if (!turns.size) return [];
		for (const item of snapshot.items) {
			if (!item.turnId || visible.has(item.turnId)) continue;
			const cost = turns.get(item.turnId);
			if (!cost) continue;
			const title = item.kind === "message" && item.role === "user" ? item.text.trim().slice(0, 120) : "";
			visible.set(item.turnId, { title: title || new Date(item.createdAt).toLocaleString(), turnId: item.turnId, amount: cost.amount });
		}
		return [...visible.values()].sort((a, b) => b.amount - a.amount);
	}, [snapshot.items, turns]);
	return <ChatCosts.Provider value={enabled ? value : undefined}><ChatCostRanks.Provider value={ranks}>{children}</ChatCostRanks.Provider></ChatCosts.Provider>;
}

/** One desktop preference, shown only after the host confirms chat cost support. */
export function CostDisplayToggle() {
	const costs = useContext(ChatCosts);
	const { t } = useTranslation();
	if (!costs?.supported) return null;
	return (
		<label
			className="mx-2 inline-flex cursor-pointer items-center gap-1.5 whitespace-nowrap text-caption text-muted-foreground"
			title={t("chatCost.showAllHint")}
		>
			<input
				type="checkbox"
				checked={costs.display === "all"}
				onChange={(event) => costs.setDisplay(event.target.checked ? "all" : "high")}
				className="size-3 accent-primary"
			/>
			{t("chatCost.showAll")}
		</label>
	);
}

export function ChatCostMenu({ children, label }: { children: ReactNode; label: string }) {
	const costs = useContext(ChatCosts);
	const ranks = useContext(ChatCostRanks);
	const { t } = useTranslation();
	const [open, setOpen] = useState(false);
	const className = "inline-flex shrink-0 items-center gap-1 whitespace-nowrap rounded text-xs tabular-nums text-muted-foreground focus-visible:outline-2 focus-visible:outline-ring";
	if (!costs || !ranks.length) return <TooltipTrigger asChild>
		<span tabIndex={0} data-session-cost="" className={className} aria-label={label}>{children}</span>
	</TooltipTrigger>;
	return <Popover open={open} onOpenChange={setOpen}>
		<PopoverTrigger asChild>
			<TooltipTrigger asChild>
				<button type="button" data-session-cost="" className={className + " hover:text-foreground"} aria-label={label}>
					{children}
					<ChevronRight aria-hidden="true" className="size-3 -rotate-90" />
				</button>
			</TooltipTrigger>
		</PopoverTrigger>
		<PopoverContent side="top" align="start" className="max-h-[var(--radix-popover-content-available-height)] w-72 max-w-[calc(100vw-1rem)] space-y-3 overflow-auto p-3 text-xs" aria-label={t("chatCost.title")}>
			<div className="flex flex-wrap items-center justify-between gap-1">
				<span>{t("chatCost.title")}</span>
				<div className="flex rounded-md bg-background p-0.5">
					{(["high", "all", "hover"] as const).map(mode =>
						<button type="button" key={mode} aria-pressed={costs.display === mode}
							className="rounded px-2 py-1 text-muted-foreground hover:text-foreground aria-pressed:bg-raised aria-pressed:text-foreground"
							onClick={() => costs.setDisplay(mode)}>{mode === "high" ? "$0.50+" : t(mode === "all" ? "chatCost.all" : "chatCost.hover")}</button>)}
				</div>
			</div>
			<p className="text-muted-foreground">{t("chatCost.source")}</p>
			<div>
				<p className="mb-1 font-medium">{t("chatCost.ranking")}</p>
				<div className="max-h-48 overflow-y-auto">
					{ranks.map(({ turnId, title, amount }) => <button key={turnId} type="button"
						className="grid w-full grid-cols-[1fr_auto] items-center gap-x-3 gap-y-1 rounded p-1.5 text-left hover:bg-raised"
						onClick={() => { setOpen(false); costs.jump(turnId); }}>
						<span className="truncate">{title}</span><span className="tabular-nums">{money(amount)}</span>
						<span className="col-span-2 h-1 rounded bg-raised"><span className="block h-full rounded bg-status-merged" style={{ width: (ranks[0].amount ? amount / ranks[0].amount * 100 : 0) + "%" }} /></span>
					</button>)}
				</div>
			</div>
			{costs.truncated && <p className="text-muted-foreground">{t("chatCost.truncated")}</p>}
		</PopoverContent>
	</Popover>;
}

type Rank = { title: string; turnId: string; amount: number };
const ChatCostRanks = createContext<Rank[]>([]);
