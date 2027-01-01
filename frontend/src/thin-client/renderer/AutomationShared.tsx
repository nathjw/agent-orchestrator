import { linearRule, linearSource } from "../../../../packages/product-ui/src/linear-source";
import type { Entry } from "./automation-events";
import { openingRepository, openingFor, workflowSource, workflowTitle } from "../../../../packages/product-ui/src/workflow-source";
import { AlertTriangle, LoaderCircle, Server } from "../../renderer/components/app-icons";
import { Button } from "../../renderer/components/ui/button";
import { Skeleton } from "../../renderer/components/ui/skeleton";
import { type Automation, UnsupportedRead } from "./automation-queries";

export const rowClass = "flex w-full min-w-0 items-center gap-2.5 rounded-md p-2.5 hover:bg-interactive-hover focus-visible:bg-interactive-hover";
export const emptyClass = "flex min-h-64 flex-col items-center justify-center gap-3 text-center text-muted-foreground";
export function timestamp(value?: string | null) {
	return value && !value.startsWith("0001-") ? Date.parse(value) : NaN;
}

export function time(value: string, zone: string, exact = false) {
	if (!Number.isFinite(timestamp(value))) return "Time unavailable";
	try {
		if (!zone) return value;
		return new Date(value).toLocaleString("en-AU", { timeZone: zone, dateStyle: "medium", timeStyle: exact ? "long" : "short" });
	} catch {
		return value;
	}
}

export function eventSummary(trigger: NonNullable<Automation["trigger"]>, entries?: Entry[]) {
	if (trigger.source === linearSource) return "Linear · " + linearRule(trigger);
	const opening = openingFor(trigger.source);
	if (opening) return opening.title + " · " + openingRepository(opening.source, trigger.scope, entries);
	if (trigger.source === workflowSource) return workflowTitle + " · " + trigger.scope?.split(".")[1];
	return [trigger.source, trigger.scope].filter(Boolean).join(" · ");
}

export function eventFilters(trigger: NonNullable<Automation["trigger"]>) {
	return trigger.filters?.map(({ field, operator, value }) =>
		`${field} ${operator} ${value.text ?? value.integer ?? value.boolean}`) ?? [];
}

// Only abbreviate the exact daily/weekly forms saved by the daemon's cron converter.
export function schedule(rule: string) {
	const days: Record<string, string> = {
		MO: "Mondays", TU: "Tuesdays", WE: "Wednesdays", TH: "Thursdays", FR: "Fridays",
		SA: "Saturdays", SU: "Sundays", "MO,TU,WE,TH,FR": "Weekdays",
	};
	const match = /^(?:DTSTART[^\n]*\n)?(?:RRULE:)?FREQ=(?:DAILY|WEEKLY;BYDAY=([A-Z,]+));BYHOUR=(\d+);BYMINUTE=(\d+);BYSECOND=0$/.exec(rule);
	if (!match || (match[1] && !days[match[1]])) return rule;
	return `${match[1] ? days[match[1]] : "Daily"} · ${match[2].padStart(2, "0")}:${match[3].padStart(2, "0")}`;
}

export function Loading({ label }: { label: string }) {
	return <div role="status" className="space-y-3">
		<span className="flex items-center gap-2 text-muted-foreground"><LoaderCircle className="size-4 animate-spin" />Loading {label}…</span>
		{[1, 2, 3].map(i => <Skeleton key={i} className="h-14 motion-reduce:animate-none" />)}
	</div>;
}

export function ReadError({ error, retry, cached }: { error: Error; retry: () => void; cached?: boolean }) {
	const unsupported = error instanceof UnsupportedRead;
	return <div role="alert" className={cached ? "mb-4 flex flex-wrap items-center gap-2 rounded-lg bg-warning/10 p-3 text-warning" : emptyClass}>
		{unsupported ? <Server /> : <AlertTriangle />}
		{unsupported && <strong>Automations unavailable</strong>}
		<span>{error.message} {cached && "Showing last known data."}</span>
		<Button variant="secondary" onClick={retry}>Try again</Button>
	</div>;
}

export function Filters<T extends string>({ choices, value, change }: { choices: T[]; value: T; change: (v: T) => void }) {
	return <div className="flex flex-wrap gap-1.5">
		{choices.map(choice => <Button key={choice} variant="outline" aria-pressed={choice === value}
			className="aria-pressed:border-ring aria-pressed:bg-interactive-active" onClick={() => change(choice)}>{choice}</Button>)}
	</div>;
}
