import { useState, type ReactNode } from "react";
import { Activity, Archive, CalendarClock, Check, ChevronDown, ChevronRight, CircleAlert, CircleCheck, CirclePause, CircleStop, Clock, GitMerge, GitPullRequest, ListFilter, ListChecks, Minus, Radio, Tag, TriangleAlert, Workflow, type LucideIcon } from "lucide-react";
import { mergeSource } from "../../packages/product-ui/src/automation-merge";
import { linearSource } from "../../packages/product-ui/src/linear-source";
import { openingFor, workflowSource } from "../../packages/product-ui/src/workflow-source";
import { saveFailed, saveFailureLabel } from "../../packages/product-ui/src/schedule-file";
import { completion } from "./automationEvents";
import { runResult, scheduleClock, type Outcome } from "./automationModel";
import type { AutomationRun } from "./client";
import { Sheet } from "./Surface";
import { capitalise, join } from "./WorkFacts";

export function triggerIcon(source?: string) {
	if (source === mergeSource) return GitMerge;
	if (source === completion) return ListChecks;
	if (source === workflowSource) return Workflow;
	if (source === linearSource) return Tag;
	if (openingFor(source)) return source?.includes("pull") ? GitPullRequest : CircleAlert;
	return source ? Radio : CalendarClock;
}

function tone(result: string): [LucideIcon, string?] {
	switch (result) {
		case "Active": case "Matched": case "Succeeded": case "Healthy": case "Listening": return [CircleCheck, "green"];
		case "Failed": case saveFailureLabel: return [CircleAlert, "red"];
		case "Paused": return [CirclePause];
		case "Cancelled": return [CircleStop];
		case "Archived": return [Archive];
		case "Skipped": return [Minus];
		case "Running": case "Starting": return [Activity, "blue"];
		case "Held": case "Coverage gap": case "Source unavailable": case "Delayed": case "Poll failed": return [TriangleAlert, "amber"];
		default: return [Clock];
	}
}

export function StatusLine({ result, children, note }: { result: string; children?: ReactNode; note?: string }) {
	const [Icon, color] = tone(result);
	return <span className="automation-status">
		<span style={color ? { color: "var(--" + color + ")" } : undefined}><Icon />{children ?? result}</span>
		{note && <span> · {note}</span>}
	</span>;
}

export function SettingRow({ icon: Icon, title, note, action, disabled, anchor, selected }: {
	selected?: boolean;
	icon: LucideIcon; title: string; note?: ReactNode; action?: (source: HTMLButtonElement) => void; disabled?: boolean; anchor?: string;
}) {
	const content = <><Icon /><span><strong>{title}</strong>{note && <small>{note}</small>}</span></>;
	return action ? <button className="task-row" data-anchor={anchor} aria-pressed={selected} disabled={disabled} onClick={e => action(e.currentTarget)}>
		{content}{selected ? <Check /> : <ChevronRight />}</button> : <div className="task-row">{content}</div>;
}

export function elapsed(row: AutomationRun) {
	if (!row.finishedAt || !row.startedAt) return;
	const seconds = Math.floor((Date.parse(row.finishedAt) - Date.parse(row.startedAt)) / 1000);
	return seconds < 0 ? undefined : (seconds >= 60 ? Math.floor(seconds / 60) + "m " : "") + seconds % 60 + "s";
}

export function runOrigin(row: AutomationRun) {
	return !row.source || row.source === "scheduled" ? "Schedule" : capitalise(row.source);
}

export function resultLabel(row: AutomationRun, outcome?: Outcome) {
	const result = runResult(row, outcome);
	return result === "Completed" ? "Outcome unknown" : result;
}

const origins = ["Manual", "Retry", "Event", "Schedule"];

export function resolveRunFilter(saved: string, options: string[]) {
	return options.includes(saved) || origins.includes(saved) ? saved : "All";
}

export function matchesRun(row: AutomationRun, result: string, filter: string) {
	return filter === "All" || filter === "Failed" && saveFailed(row) || result === filter || runOrigin(row) === filter;
}

export function RunFilter({ value, options, choose }: { value: string; options: string[]; choose: (value: string) => void }) {
	const [open, show] = useState(false);
	const choices = (group: string[]) => group.map(item => <button key={item} className="ghost" aria-pressed={value === item}
		onClick={() => { choose(item); show(false); }}>{item}{item === value && <Check />}</button>);
	return <div className="automation-filters">
		<button className="ghost" aria-haspopup="dialog" onClick={() => show(true)}>
			<ListFilter />{value === "All" ? "All runs" : value}<ChevronDown />
		</button>
		<small>{Intl.DateTimeFormat().resolvedOptions().timeZone}</small>
		{open && <Sheet panel="options" title="Filter runs" close={() => show(false)}>
			<div className="panel-list"><strong>Run status</strong>{choices(options)}
				<strong>Started by</strong>{choices(origins)}</div>
		</Sheet>}
	</div>;
}

export function compactTime(timeZone?: string) {
	try {
		const hour24 = window.aoWindow?.hour24;
		const date = new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric", timeZone });
		const clock = new Intl.DateTimeFormat(undefined, { hour: "numeric", minute: "2-digit", timeZone,
			hourCycle: hour24 === undefined ? undefined : hour24 ? "h23" : "h12" });
		const today = date.format(Date.now());
		const full = scheduleClock(date.resolvedOptions().timeZone);
		return (at: string) => {
			const ms = Date.parse(at);
			if (Math.abs(ms - Date.now()) > 180 * 86400000) return full(at);
			const day = date.format(ms);
			return join(day !== today && day, clock.format(ms));
		};
	} catch {
		return (at: string) => at;
	}
}

export function RunRow({ row, time, title, result, missing, open }: {
	time: (value: string) => string;
	row: AutomationRun; title?: string; result: string; missing?: boolean; open: (source: HTMLButtonElement) => void;
}) {
	const duration = elapsed(row);
	const origin = runOrigin(row);
	return <button className="task-row" data-anchor={row.id} data-created={row.scheduledFor}
		data-destination={row.sessionId} onClick={e => open(e.currentTarget)}>
		<span>
			<span className="automation-line"><strong>{title || (origin === "Schedule" ? "Scheduled run" : origin === "Event" ? "Event run" : origin === "Manual" ? "Manual run" : origin)}</strong>{duration && <small>{duration}</small>}</span>
			<StatusLine result={result} note={join(!!title && origin, !!row.revision && "v" + row.revision)} />
			<small>{time(row.scheduledFor)}{missing && " · Evidence unavailable"}</small>
		</span>
		<ChevronRight />
	</button>;
}
