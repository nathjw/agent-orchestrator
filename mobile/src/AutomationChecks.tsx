import { healthLabel, attemptReference, attemptTitle, guidance, workflowFacts, workflowSource } from "../../packages/product-ui/src/workflow-source";
import { mergeEvidence, mergeSource } from "../../packages/product-ui/src/automation-merge";
import { providerPage } from "./changeModel";
import { useLayoutEffect, useRef, useState } from "react";
import { CircleCheck, CirclePause, Minus, Radio } from "lucide-react";
import { completion, reasonLabel, scopeName, supportedTrigger, triggerLabel } from "./automationEvents";
import { bridgeIdentifier, scheduleClock, validRun, type Schedule } from "./automationModel";
import { type Automation, type EventCheck, type EventEntry, type PairedClient } from "./client";
import { taskRoute, valid } from "./discovery";
import { type Navigation } from "./Shell";
import { TestFilters } from "./TriggerSettings";
import { capitalise, join } from "./WorkFacts";

const clock = () => scheduleClock(Intl.DateTimeFormat().resolvedOptions().timeZone);

export function EventStatus({ row, entry, current, failed, client, refresh }: {
	row: Automation; entry?: EventEntry; current: boolean; failed: boolean; client?: PairedClient; refresh: () => void;
}) {
	const t = row.trigger;
	const health = entry?.health;
	const supported = current && entry && supportedTrigger(t, [entry]);
	const time = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "medium", hour12: window.aoWindow?.hour24 === undefined ? undefined : !window.aoWindow.hour24 });
	const pollTime = (value: string) => time.format(Date.parse(value));
	const status = row.archivedAt ? "Archived" : !client ? "Offline" : failed ? "Source unavailable" : !current ? "Checking source…" :
		health?.resyncRequired ? "Coverage gap" : !supported ? "Source unavailable" : !row.enabled ? "Polling paused" : entry.source.workflowId ? healthLabel(entry.health) :
			health?.failure ? "Poll failed" : "Listening";
	return <>
		<section className="next-schedule">
			<span>{row.enabled ? <Radio /> : <CirclePause />}{status}</span>
			<strong>{t?.source === workflowSource ? "When a workflow finishes" : t?.kind === "event" && t.source === completion ? "When a task completes" : t?.source === mergeSource ? "When AO merges a PR" : "Event trigger"}</strong>
			<small>{join(entry?.source.resource, triggerLabel(t, client))}</small>
			{supported && <small>Read-only source · Polled by the host</small>}
			{health && <>
				<small>Last poll · {health.checkedAt ? pollTime(health.checkedAt) : "Pending"}</small>
				<small>Next poll · {!row.enabled ? "Paused" : !supported ? "Unknown" : health.nextPollAt ? pollTime(health.nextPollAt) : "Host hasn’t supplied a time"}</small>
				{t?.source === workflowSource && health.gaps > 0 && <small>Recorded coverage gaps · {health.gaps}</small>}
				{t?.source === workflowSource ? guidance(health) && <p role="alert">{guidance(health)}</p> : health.failure && <p role="alert">{health.failure}</p>}
				{(t?.source === workflowSource || !supported || health.failure) && health.succeededAt && <small>Last successful poll · {pollTime(health.succeededAt)}</small>}
			</>}
		</section>
		{!supported && (current || failed || !client) && <><p className="hint">Saved rules are read-only until this host verifies the source.</p>
			{client && <button className="ghost" onClick={refresh}>Check connection</button>}</>}
		{supported && <TestFilters client={client} entry={entry} trigger={t} automationId={row.id} />}
	</>;
}

export function CheckRows({ rows, client, target, nav, detailed }: {
	rows: EventCheck[]; client?: PairedClient; target: Schedule; nav: Navigation; detailed: boolean;
}) {
	const [error, report] = useState<number>();
	const active = useRef<AbortController | null>(null);
	useLayoutEffect(() => () => active.current?.abort(), [client, target.automationId, target.createdAt]);
	const time = clock();
	async function open(row: EventCheck, source: HTMLButtonElement, task?: string) {
		if (!client) return;
		active.current?.abort();
		const control = new AbortController();
		active.current = control;
		const epoch = client.continuity;
		const current = () => !control.signal.aborted && !client.signal.aborted && client.continuity === epoch && source.isConnected;
		report(undefined);
		try {
			if (task) {
				const { body: { session } } = await client.read("getSession", { sessionId: task }, control.signal);
				const project = row.event?.fields?.projectId?.text;
				if (!valid(session) || session.id !== task || session.taskParentId || (session.projectId || "__standalone__") !== project ||
					!row.event || !(Date.parse(session.createdAt) <= Date.parse(row.event.occurredAt))) throw new Error();
				if (current()) nav.open(taskRoute(session), source, session.projectId || "");
			} else if (row.runId) {
				const { body: { run } } = await client.read("getAutomationRun", { automationId: target.automationId, runId: row.runId }, control.signal);
				if (!validRun(run) || run.source !== "event" || run.id !== row.runId || run.automationId !== target.automationId ||
					(run.releasedFrom ?? run.revision) !== row.revision) throw new Error();
				const { id, scheduledFor, sessionId, revision } = run;
				if (current()) nav.open({ ...target, run: { id, scheduledFor, sessionId, revision } }, source);
			}
		} catch {
			if (current()) report(row.sequence);
		}
	}
	return <div className="schedule-rows">{rows.map(row => {
		const fields = row.event?.fields;
		const task = fields?.taskId?.text;
		const github = row.stream.startsWith(workflowSource + "@");
		const reference = github && attemptReference(row.event);
		const epoch = fields?.epoch?.integer;
		const project = fields?.projectId?.text;
		const merge = mergeEvidence(row.stream, row.event);
		const url = merge?.url && providerPage({ url: merge.url, number: merge.number, provider: merge.url.startsWith("https://github.com/") ? "github" : "gitlab" });
		const matched = row.reason === "matched";
		if (merge?.warning) return <div key={row.sequence} className="event-check" data-anchor={row.sequence} data-created={row.checkedAt}>
			<span className="merge-warning">{merge.label} · {merge.warning}</span>
			<small>{join(fields?.repository?.text, "Filter v" + row.revision, time(row.checkedAt))}</small>
		</div>;
		return <div key={row.sequence} className="event-check" data-anchor={row.sequence} data-created={row.checkedAt}>
			<span className="automation-instant">{matched ? <CircleCheck className="schedule-success" /> : <Minus />}
				{merge?.commit && <strong className="merged">Merged</strong>}
				<strong>{merge?.label ?? (github && attemptTitle(row.event) || task || row.eventId)}</strong></span>
			{merge?.commit && <><strong>{merge.title}</strong><span className="merged">AO merge confirmed</span><small>{merge.detail}</small></>}
			<small>{join(merge ? fields?.repository?.text : github ? "GitHub" : project ? scopeName(project) : row.stream,
				Number.isSafeInteger(epoch) && "Epoch " + epoch, "Filter v" + row.revision, time(row.checkedAt))}</small>
			<span>{join(!matched && "Skipped", reasonLabel(row.reason, row.event), fields?.taskType?.text && capitalise(fields.taskType.text))}</span>
			{url && <button className="ghost" disabled={!client} onClick={() => client?.openPullRequest(url).catch(() => report(row.sequence))}>View merged PR</button>}
			{github && <>
				<small>{workflowFacts(row.event)}</small>
				{fields?.headSha?.text && <small>Commit {fields.headSha.text}</small>}
				{row.event && <small>Completed around {time(row.event.occurredAt)}</small>}
				{reference && <span className="attempt-reference">{reference}</span>}
			</>}
			{task && project && bridgeIdentifier(task) && bridgeIdentifier(project) && row.stream === completion + "@" + project &&
				<button className="ghost" disabled={!client} onClick={e => open(row, e.currentTarget, task)}>View source task</button>}
			{row.runId && (detailed ? <button className="ghost" disabled={!client}
				onClick={e => open(row, e.currentTarget)}>View run · {row.runId}</button> : <small>Run · {row.runId}</small>)}
			{error === row.sequence && <p role="alert">Couldn’t verify this link. Refresh and try again.</p>}
		</div>;
	})}</div>;
}
