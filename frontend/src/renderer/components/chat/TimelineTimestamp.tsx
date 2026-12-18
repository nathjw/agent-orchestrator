import { useCostGutter } from "./ChatCostGutter";
import { useTranslation } from "react-i18next";
import { createContext, useContext, useLayoutEffect, useRef, type ReactNode } from "react";

const TimestampOwner = createContext<string | undefined>(undefined);
const clock = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
const day = new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric" });

const labelKeys = {
	Recorded: "chat.messageRow.recorded",
	Sent: "chat.messageRow.sent",
	Started: "inspector.started",
	Ended: "chat.timestamp.ended",
	"Group started": "chat.timestamp.groupStarted",
	"Turn ended": "chat.timestamp.turnEnded",
} as const;
type TimestampLabel = keyof typeof labelKeys;

/**
 * Cadence follows visible disclosure order, including mounted virtual rows. Keeping
 * this presentation pass outside React avoids remounting output or rerendering a
 * conversation on hover. Closed details and nested transcripts have their own clocks.
 */
export function TimelineClockScope({ children, className = "contents", costs = false }: { children: ReactNode; className?: string; costs?: boolean }) {
	const root = useRef<HTMLDivElement>(null);
	const { refresh: refreshCosts, badges } = useCostGutter(costs);
	useLayoutEffect(() => {
		const node = root.current!;
		const refresh = () => {
			const visible: HTMLElement[] = [];
			let previousDay: string | undefined;
			let lastShown: number | undefined;
			const hidden = new Map<Element, boolean>();
			const isHidden = (element: Element): boolean => {
				if (element === node) return false;
				const cached = hidden.get(element);
				if (cached !== undefined) return cached;
				const parent = element.parentElement;
				const closedDetails = parent?.tagName === "DETAILS" && !parent.hasAttribute("open") && element.tagName !== "SUMMARY";
				const value = Boolean(closedDetails || element.hasAttribute("hidden") || getComputedStyle(element).display === "none" || (parent && isHidden(parent)));
				hidden.set(element, value);
				return value;
			};
			for (const stamp of node.querySelectorAll<HTMLElement>(".chat-timestamp")) {
				if (stamp.closest("[data-chat-clock-scope]") !== node || isHidden(stamp)) continue;
				if (costs) visible.push(stamp);
				const date = new Date(stamp.getAttribute("datetime") ?? "");
				const valid = !Number.isNaN(date.getTime());
				const newDay = valid && date.toDateString() !== previousDay;
				const shown = stamp.dataset.important === "true" || newDay || (valid && (lastShown === undefined || Math.abs(date.getTime() - lastShown) >= 30_000));
				stamp.dataset.clockVisible = String(shown);
				stamp.dataset.dateVisible = String(newDay);
				if (valid) {
					previousDay = date.toDateString();
					if (shown) lastShown = date.getTime();
				}
			}
			if (costs) refreshCosts(visible);
		};
		refresh();
		// Includes prepended history, streaming times, reordering and native details.
		// Our output attributes are deliberately excluded to avoid observer loops.
		const observer = new MutationObserver((records) => {
			// Streaming prose alone cannot change clock order. Avoid walking the
			// transcript for every markdown/text update.
			if (records.some(record => record.type === "attributes" ||
				(record.target instanceof Element && record.target.matches(".chat-timed-content")) ||
				[...record.addedNodes, ...record.removedNodes].some(added => added instanceof Element &&
					(added.matches(".chat-timestamp") || added.querySelector(".chat-timestamp"))))) refresh();
		});
		observer.observe(node, { subtree: true, childList: true, attributes: true, attributeFilter: ["open", "hidden", "datetime", "data-important", "data-state", "aria-expanded", "data-cost-turn"] });
		return () => observer.disconnect();
	}, [costs, refreshCosts]);
	return <div ref={root} data-chat-clock-scope="" className={className}>{children}{badges}</div>;
}

/** A recorded event clock, independent of delivery receipts and elapsed durations. */
export function TimelineTimestamp({ at, label = "Recorded", important = false }: { at?: string; label?: TimestampLabel; important?: boolean }) {
	const { t } = useTranslation();
	const date = at ? new Date(at) : undefined;
	if (!date || Number.isNaN(date.getTime())) {
		return <span className="chat-timestamp text-caption tabular-nums" data-important={important} title={t("chat.messageRow.timeUnavailable")} aria-label={t("chat.messageRow.timeUnavailable")}>—</span>;
	}
	const today = new Date();
	const full = `${t(labelKeys[label])} ${date.toLocaleString(undefined, { dateStyle: "full", timeStyle: "long" })}`;
	return <time className="chat-timestamp text-caption tabular-nums" data-important={important} dateTime={at} title={full} aria-label={full}>
		<span className="chat-timestamp-date text-micro">{day.format(date)}{date.getFullYear() !== today.getFullYear() && <span className="block">{date.getFullYear()}</span>}</span>
		<span>{clock.format(date)}</span>
	</time>;
}

/** Group headers get their own row; expanded children stay outside its content column. */
export function TimelineRow({ at, label, id, children, prompt, enabled = true, important = label === "Sent" || label === "Ended" || label === "Turn ended" }: { at?: string; label?: TimestampLabel; id?: string; children: ReactNode; prompt?: boolean; enabled?: boolean; important?: boolean }) {
	const owner = useContext(TimestampOwner);
	const showClock = enabled && !(id && owner === id);
	// A call can become a repeated-call group while its output is open. Keep
	// these nodes mounted when its clock moves to the group's header/children.
	return <div className={showClock ? "chat-timed-row" : "contents"} data-cost-prompt={prompt ? "" : undefined} data-timestamp-row={showClock ? id ?? "" : undefined}>
		{showClock ? <TimelineTimestamp at={at} label={label} important={important} /> : null}
		<div className={showClock ? "chat-timed-content min-w-0" : "contents"}>
			<TimestampOwner.Provider value={showClock ? id : owner}>{children}</TimestampOwner.Provider>
		</div>
	</div>;
}
