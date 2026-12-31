import { useLayoutEffect, useState } from "react";
import type { Turn } from "./conversation";
import { Sheet } from "./Surface";

// Conversation timestamps are RFC 3339 instants. Date.parse alone accepts
// local dates, rolls invalid days forward and treats short numbers as years.
const goZeroTime = Date.parse("0001-01-01T00:00:00Z");
export function instant(at?: string | null) {
	if (typeof at !== "string" || !/^\d{4}-\d\d-\d\dT(?:[01]\d|2[0-3]):[0-5]\d:[0-5]\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d)$/.test(at)) return;
	const day = at.slice(0, 10);
	const ms = Date.parse(at);
	if (!Number.isFinite(ms) || ms === goZeroTime || new Date(day).toISOString().slice(0, 10) !== day) return;
	return ms;
}

export function localClock(locale?: string, timeZone?: string, hour24?: boolean) {
	const hourCycle = hour24 === undefined ? undefined : hour24 ? "h23" : "h12";
	const clock = new Intl.DateTimeFormat(locale, { timeZone, hourCycle, hour: "2-digit", minute: "2-digit" });
	const date = new Intl.DateTimeFormat(locale, { timeZone, dateStyle: "medium" });
	const full = new Intl.DateTimeFormat(locale, { timeZone, hourCycle, year: "numeric", month: "long", day: "numeric",
		hour: "numeric", minute: "2-digit", second: "2-digit", timeZoneName: "longOffset" });
	return {
		clock, date, full,
		exact(at?: string | null) {
			const ms = instant(at);
			return ms === undefined ? undefined : full.format(ms);
		},
	};
}

export type Clock = ReturnType<typeof localClock>;
function deviceClock() {
	return localClock(undefined, undefined, window.aoWindow?.hour24);
}

export function useLocalClock() {
	const [clock, set] = useState(deviceClock);
	useLayoutEffect(() => {
		const hour24 = window.aoWindow?.hour24;
		const zone = clock.clock.resolvedOptions().timeZone;
		function refresh() { set(deviceClock()); }
		function resize() {
			// Split-screen resume can publish only ao-window. Cached formatters
			// retain their old zone even when the system default has changed.
			if (hour24 !== window.aoWindow?.hour24 || zone !== new Intl.DateTimeFormat().resolvedOptions().timeZone)
				refresh();
		}
		function visibility() { if (!document.hidden) refresh(); }
		window.addEventListener("ao-window", resize);
		window.addEventListener("languagechange", refresh);
		window.addEventListener("ao-network", refresh);
		document.addEventListener("visibilitychange", visibility);
		return () => {
			window.removeEventListener("ao-window", resize);
			window.removeEventListener("languagechange", refresh);
			window.removeEventListener("ao-network", refresh);
			document.removeEventListener("visibilitychange", visibility);
		};
	}, [clock]);
	return clock;
}

export interface Stamp {
	at: string;
	day?: string;
	short?: string;
	exact: string;
}

// Only conversational messages advance the displayed day. A disclosure or
// a stream revision must never create a second day heading.
export function cadence({ clock, date, full }: Clock) {
	let previousDay: string | undefined;
	return (at: string | null | undefined, label: string): Stamp | undefined => {
		const ms = instant(at);
		if (ms === undefined || !at) return;
		const day = date.format(ms);
		const boundary = previousDay !== undefined && day !== previousDay;
		previousDay = day;
		return { at, day: boundary ? day : undefined, short: clock.format(ms),
			exact: label + " " + full.format(ms) };
	};
}

export function Day({ stamp }: { stamp?: Stamp }) {
	return stamp?.day ? <time className="chat-time day" dateTime={stamp.at}>{stamp.day}</time> : null;
}

export function ShortTime({ stamp }: { stamp?: Stamp }) {
	return stamp?.short ? <time className="chat-time" aria-hidden="true" dateTime={stamp.at}>{stamp.short}</time> : null;
}

export function TimeButton({ stamp, clock, turn }: { stamp?: Stamp; clock: Clock; turn?: Turn }) {
	const [open, show] = useState(false);
	if (!stamp) return null;
	const started = open && clock.exact(turn?.startedAt);
	const ended = open && clock.exact(turn?.completedAt);
	return <>
		<button className="time-button" aria-label={"Show time · " + stamp.exact} aria-haspopup="dialog" onClick={() => show(true)}>
			<ShortTime stamp={stamp} />
		</button>
		{open && <Sheet small title="Local time" close={() => show(false)}>
			<p><time dateTime={stamp.at}>{stamp.exact}</time></p>
			{started && <p>Turn started {started}</p>}
			{ended && <p>Turn ended {ended}</p>}
		</Sheet>}
	</>;
}
