import { useCallback, useContext, useLayoutEffect, useState } from "react";
import { createPortal } from "react-dom";
import { Popover, PopoverContent, PopoverTrigger } from "../ui/popover";
import { ChatCosts, money, type TurnCost } from "./ChatCosts";

type Interval = TurnCost["intervals"][number];
type Mark = {
	target: HTMLElement;
	rows: HTMLElement[];
	cost: TurnCost;
	interval?: Interval;
	inline?: boolean;
};

// Cumulative subtraction can put an exact half dollar a fraction below 0.50.
function high(amount: number) {
	return amount >= 0.5 - 1e-10;
}

function time(at: string) {
	return new Date(at).toLocaleTimeString("en", { hourCycle: "h23" });
}

// Work from visible clocks, so a folded tool run consumes all its readings
// once. Opening a child transcript gives it a separate clock scope.
function costMarks(cost: TurnCost, stamps: HTMLElement[]): Mark[] {
	const summaries = stamps.filter(stamp => stamp.closest("[data-turn-worked]"));
	const summary = summaries[0];
	const anchor = summary ?? stamps[0];
	if (!anchor || !cost.intervals.length) return [];
	const total: Mark = { cost, target: anchor, rows: stamps };
	const label = summary?.closest(".chat-timed-row")?.querySelector<HTMLElement>(".chat-worked-trigger[aria-expanded=true] + [data-cost-subtotal]");
	// Steering can split one provider turn into multiple visual turns. The
	// hidden parts of another segment must not be attached to a visible tool.
	if (summaries.length > 1 || (summary && !label) || cost.intervals.length === 1) return [total];

	const work = stamps.filter(stamp => stamp !== summary && !stamp.parentElement?.hasAttribute("data-cost-prompt"));
	const marks: Mark[] = [];
	let next = 0;
	let pending: Interval | undefined;
	for (const interval of cost.intervals) {
		const at = Date.parse(interval.at);
		const start = next;
		while (next < work.length && Date.parse(work[next].getAttribute("datetime") ?? "") <= at) next++;
		if (next === start) {
			// No new clock between reports. Merge with the visible group.
			// Early readings may arrive before the first activity is recorded.
			const previous = marks.at(-1)?.interval;
			if (!previous) {
				pending ??= interval;
				continue;
			}
			previous.at = interval.at;
			previous.after = interval.after;
			previous.amount = interval.after - previous.before;
		} else {
			const merged = pending
				? { ...interval, from: pending.from, before: pending.before, amount: interval.after - pending.before }
				: { ...interval };
			marks.push({ cost, interval: merged, target: work[next - 1], rows: work.slice(start, next) });
			pending = undefined;
		}
	}
	if (marks.length < 2) return [total];
	if (label) {
		const prompts = stamps.filter(s => s === summary || s.parentElement?.hasAttribute("data-cost-prompt"));
		marks.push({ cost, target: label, rows: prompts, inline: true });
	}
	return marks;
}

function CostMark({ mark, visible }: { mark: Mark; visible: boolean }) {
	const { cost, interval, inline } = mark;
	const amount = interval?.amount ?? cost.amount;
	const first = interval ?? cost.intervals[0];
	const last = interval ?? cost.intervals[cost.intervals.length - 1];
	const title = interval ? "Reported increase" : "Turn";
	const value = (interval ? "+" : "") + money(amount);
	return <Popover>
		<PopoverTrigger asChild>
			<button type="button" className={inline ? "chat-cost-inline" : "chat-cost"} data-visible={visible} data-high={high(amount)}
				aria-label={title + " " + value} title={title + " " + value}
				onClick={event => event.stopPropagation()}>
				{inline ? "· " + title + " " + value : value}
			</button>
		</PopoverTrigger>
		<PopoverContent side="bottom" align="start" className="w-72 space-y-2 p-3 text-xs tabular-nums" aria-label={title}>
			<div className="flex justify-between font-medium"><span>{title}</span><span className="text-status-merged">{value}</span></div>
			<p className="text-muted-foreground">{time(first.from)} – {time(last.at)} · {"Claude Code"}</p>
			<p>{interval ? "The line groups activity between readings. An increase can include earlier context and several tools." : "Claude’s reported USD estimate. The session meter may use different proxy or plan pricing."}</p>
			<div className="flex justify-between border-t border-border pt-2"><span>{"USD"}</span>{money(first.before)} → {money(last.after)}</div>
			{interval && <div className="flex justify-between"><span>Turn</span>{money(cost.amount)}</div>}
		</PopoverContent>
	</Popover>;
}

// The existing clock observer already knows which timestamps are visible.
// Reuse that pass instead of observing streaming messages or rerendering the
// transcript on pointer movement. Render into the existing clock slots.
export function useCostGutter(enabled: boolean) {
	const context = useContext(ChatCosts);
	const costs = enabled ? context?.turns : undefined;
	const display = context?.display;
	const [marks, setMarks] = useState<Mark[]>([]);
	const refresh = useCallback((stamps: HTMLElement[]) => {
		if (!costs?.size) {
			setMarks(previous => previous.length ? [] : previous);
			return;
		}
		const groups = new Map<TurnCost, HTMLElement[]>();
		for (const stamp of stamps) {
			const id = stamp.closest<HTMLElement>("[data-cost-turn]")?.dataset.costTurn;
			const cost = id && costs.get(id);
			if (!cost) continue;
			const group = groups.get(cost);
			if (group) group.push(stamp);
			else groups.set(cost, [stamp]);
		}
		setMarks([...groups].flatMap(([cost, stamps]) => costMarks(cost, stamps)));
	}, [costs]);

	useLayoutEffect(() => {
		const cleanup: (() => void)[] = [];
		for (const { rows, target, interval } of marks) {
			const anchor = target.closest<HTMLElement>(".chat-timed-row");
			if (!anchor) continue;
			const persistent = interval && (display === "all" || (display === "high" && high(interval.amount)));
			const reveal = (active: boolean) => {
				anchor.toggleAttribute("data-cost-reveal", active);
				if (interval && !persistent) {
					for (const stamp of rows) stamp.parentElement?.toggleAttribute("data-cost-range", active);
				}
			};
			const show = () => reveal(true);
			const hide = () => reveal(false);
			for (const stamp of rows) {
				const row = stamp.parentElement;
				if (!row) continue;
				if (persistent) row.setAttribute("data-cost-range", "");
				if (row.matches(":hover, :focus-within")) show();
				row.addEventListener("pointerenter", show);
				row.addEventListener("pointerleave", hide);
				row.addEventListener("focusin", show);
				row.addEventListener("focusout", hide);
				cleanup.push(() => {
					anchor.removeAttribute("data-cost-reveal");
					row.removeAttribute("data-cost-range");
					row.removeEventListener("pointerenter", show);
					row.removeEventListener("pointerleave", hide);
					row.removeEventListener("focusin", show);
					row.removeEventListener("focusout", hide);
				});
			}
		}
		return () => cleanup.forEach(remove => remove());
	}, [marks, display]);

	const badges = marks.map(mark => {
		const visible = display === "all" || (display === "high" && high(mark.interval?.amount ?? mark.cost.amount));
		return createPortal(<CostMark mark={mark} visible={visible} />, mark.target, mark.cost.turnId + (mark.interval?.at ?? "total"));
	});
	return { refresh, badges };
}
