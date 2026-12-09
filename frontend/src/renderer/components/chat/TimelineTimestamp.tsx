import { useTranslation } from "react-i18next";
import { createContext, useContext, type ReactNode } from "react";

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

/** A recorded event clock, independent of delivery receipts and elapsed durations. */
export function TimelineTimestamp({ at, label = "Recorded" }: { at?: string; label?: TimestampLabel }) {
	const { t } = useTranslation();
	const date = at ? new Date(at) : undefined;
	if (!date || Number.isNaN(date.getTime())) {
		return <span className="chat-timestamp text-caption tabular-nums" title={t("chat.messageRow.timeUnavailable")} aria-label={t("chat.messageRow.timeUnavailable")}>—</span>;
	}
	const today = new Date();
	const sameDay = date.toDateString() === today.toDateString();
	const full = `${t(labelKeys[label])} ${date.toLocaleString(undefined, { dateStyle: "full", timeStyle: "long" })}`;
	return <time className="chat-timestamp text-caption tabular-nums" dateTime={at} title={full} aria-label={full}>
		{!sameDay && <span className="text-micro">{date.getFullYear() === today.getFullYear() ? day.format(date) : `${day.format(date)} ${date.getFullYear()}`}</span>}
		<span>{clock.format(date)}</span>
	</time>;
}

/** Group headers get their own row; expanded children stay outside its content column. */
export function TimelineRow({ at, label, id, children, enabled = true }: { at?: string; label?: TimestampLabel; id?: string; children: ReactNode; enabled?: boolean }) {
	const owner = useContext(TimestampOwner);
	const showClock = enabled && !(id && owner === id);
	// A call can become a repeated-call group while its output is open. Keep
	// these nodes mounted when its clock moves to the group's header/children.
	return <div className={showClock ? "chat-timed-row" : "contents"} data-timestamp-row={showClock ? id ?? "" : undefined}>
		{showClock ? <TimelineTimestamp at={at} label={label} /> : null}
		<div className={showClock ? "chat-timed-content min-w-0" : "contents"}>
			<TimestampOwner.Provider value={showClock ? id : owner}>{children}</TimestampOwner.Provider>
		</div>
	</div>;
}
