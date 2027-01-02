import { disconnected, linearBaseline, linearCadence, linearCoverage, linearEvidence, linearReadds, linearGuidance, linearPollStatus, linearRule, linearSource, priorities } from "../../packages/product-ui/src/linear-source";
import { LinearEvidence, type LinearPickerState } from "../../packages/product-ui/src/LinearPicker";
import { openingFor, openingFacts, openingReference, openingTitle, healthLabel, attemptReference, attemptTitle, guidance, workflowFacts, workflowSource } from "../../packages/product-ui/src/workflow-source";
import { mergeEvidence, mergeSource } from "../../packages/product-ui/src/automation-merge";
import { providerPage } from "./changeModel";
import { useLayoutEffect, useRef, useState } from "react";
import { ChevronRight, Radio } from "lucide-react";
import { completion, reasonLabel, scopeName, supportedTrigger, triggerLabel } from "./automationEvents";
import { bridgeIdentifier, scheduleClock, validRun, type Schedule } from "./automationModel";
import { type Automation, type AutomationVersion, type EventCheck, type EventEntry, type PairedClient } from "./client";
import { taskRoute, valid } from "./discovery";
import { type Navigation } from "./Shell";
import { StatusLine, SettingRow } from "./AutomationRows";
import { TestFilters } from "./TriggerSettings";
import { capitalise, join } from "./WorkFacts";

const clock = () => scheduleClock(Intl.DateTimeFormat().resolvedOptions().timeZone);

export function EventStatus({ row, entry, current, failed, client, refresh, linear, review, checks, openSource }: {
	checks: boolean; openSource: () => void;
	linear?: LinearPickerState; review?: () => void;
	row: Automation; entry?: EventEntry; current: boolean; failed: boolean; client?: PairedClient; refresh: () => void;
}) {
	const t = row.trigger;
	const health = entry?.health;
	const opening = openingFor(t?.source);
	const github = !!opening || t?.source === workflowSource;
	const supported = current && (!linear || linear.ready && (!row.enabled || !health?.failure)) && entry && supportedTrigger(t, [entry]);
	const time = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "medium", hour12: window.aoWindow?.hour24 === undefined ? undefined : !window.aoWindow.hour24 });
	const pollTime = (value: string) => time.format(Date.parse(value));
	const status = row.archivedAt ? "Archived" : !client ? "Offline" : failed ? "Source unavailable" : !current || linear?.loading ? "Checking source…" :
		health?.resyncRequired ? "Coverage gap" : !supported ? "Source unavailable" : !row.enabled ? "Polling paused" :
		linear ? linearPollStatus(entry.health) : github ? healthLabel(entry.health, t?.source) :
			health?.failure ? "Poll failed" : "Listening";
	const description = linear && t ? linear.summary : join(!opening && entry?.source.resource, triggerLabel(t, client, entry && [entry], false));
	const advice = health && (linear ? linearGuidance(health) : github ? guidance(health, t?.source) : health.failure);
	return <>
		{checks ? <div className="schedule-rows">
			<SettingRow title="Event source" icon={Radio} action={openSource}
				note={<StatusLine result={status} note={join(health?.checkedAt && "Checked " + pollTime(health.checkedAt), linear?.summary || entry?.source.resource || t?.scope)} />} />
		</div> : <section className="automation-heading">
			<div className="automation-line"><StatusLine result={status} />{!!row.revision && <small>v{row.revision}</small>}</div>
			<strong>{opening?.title ?? (linear ? "When a label is added" : t?.source === workflowSource ? "When a workflow finishes" : t?.kind === "event" && t.source === completion ? "When a task completes" : t?.source === mergeSource ? "When AO merges a PR" : "Event trigger")}</strong>
			<small>{description}</small>
		</section>}
		{checks && linear && <details className="automation-expand">
			<summary>How label checks work</summary>
			<p>{linearCadence} {linearBaseline} {entry?.source.coverage || linearCoverage}</p>
			{client && supported && <button className="ghost" onClick={refresh}>Check connection</button>}
		</details>}
		{(health?.resyncRequired || advice) && <div className="automation-warning">
			{advice && <p role="alert">{advice}</p>}
			<button className="ghost" onClick={openSource}><Radio />Review source</button>
		</div>}
		{linear && current && !linear.loading && (linear.error || !entry) && <p role="alert">{linear.error || disconnected}</p>}
		{linear?.continueSearch && <button className="ghost" onClick={linear.continueSearch}>Continue checking Linear</button>}
		{review && !supported && <button className="ghost" onClick={review}>Review team and label</button>}
		{!review && !supported && !linear?.loading && (current || failed || !client) && <p className="hint">Saved rules are read-only until this host verifies the source.</p>}
		{client && !supported && !linear?.loading && <button className="ghost" onClick={refresh}>Check connection</button>}
		{checks && <>
			<div className="automation-line"><strong>Recent checks</strong>
				{supported && <TestFilters client={client} entry={entry} trigger={t} automationId={row.id} />}
			</div>
		</>}

	</>;
}

export function CheckRows({ definition, versions, rows, client, target, nav, detailed }: {
	definition: Automation; versions?: AutomationVersion[]; rows: EventCheck[]; client?: PairedClient; target: Schedule; nav: Navigation; detailed: boolean;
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
	const readded = linearReadds(rows);
	const triggers = new Map(versions?.map(v => [v.revision, v.trigger]));
	triggers.set(definition.revision, definition.trigger);
	const selected = target.check;
	const shown = selected ? rows.filter(row => row.sequence === selected.sequence && row.checkedAt === selected.checkedAt) : rows;
	if (selected && !shown.length) return client ? <p>This check isn’t on the loaded pages. Return to Checks or load earlier events.</p> : null;
	return <div className={selected ? "schedule-detail" : "schedule-rows"}>{shown.map(row => {
		const trigger = triggers.get(row.revision);
		const fields = row.event?.fields;
		const issue = linearEvidence(row.stream, row.event);
		const task = fields?.taskId?.text;
		const github = row.stream.startsWith(workflowSource + "@");
		const opening = openingFor(row.stream.split("@")[0]);
		const reference = opening ? openingReference(row.event) : github && attemptReference(row.event);
		const epoch = fields?.epoch?.integer;
		const project = fields?.projectId?.text;
		const merge = mergeEvidence(row.stream, row.event);
		const url = merge?.url && providerPage({ url: merge.url, number: merge.number, provider: merge.url.startsWith("https://github.com/") ? "github" : "gitlab" });
		const matched = row.reason === "matched";
		const name = merge?.label ?? (issue ? issue.key + (readded.has(row.sequence) ? " · Re-added" : " · Label added") : opening && openingTitle(row.event) || github && attemptTitle(row.event) || task || row.eventId);
		const reason = merge?.warning || reasonLabel(row.reason, row.event);
		const result = matched ? "Matched" : "Skipped";
		const note = join(reason !== result && reason, opening && openingFacts(row.event),
			issue && priorities[issue.fields.priority.integer!], fields?.taskType?.text && capitalise(fields.taskType.text));
		if (!selected) return <button key={row.sequence} className="task-row" data-anchor={row.sequence} data-created={row.checkedAt}
			onClick={e => nav.open({ ...target, check: { sequence: row.sequence, checkedAt: row.checkedAt } }, e.currentTarget)}>
			<span><strong>{merge?.commit && <span className="merged">Merged · </span>}{name}</strong>
				<StatusLine result={result} note={note} />
				<small>{join(time(row.checkedAt), Number.isSafeInteger(epoch) && "Epoch " + epoch, "Filter v" + row.revision)}</small>
			</span><ChevronRight />
		</button>;
		if (merge?.warning) return <div key={row.sequence} className="automation-warning">
			<span className="merge-warning">{merge.label} · {merge.warning}</span>
			<small>{join(fields?.repository?.text, "Filter v" + row.revision, time(row.checkedAt))}</small>
		</div>;
		return <section key={row.sequence}>
			<section className="automation-heading"><StatusLine result={result} />
				<strong>{name}</strong><small>{note}</small></section>
			{row.runId ? detailed ? <button className="task-row secondary" disabled={!client} data-anchor="check-run"
				onClick={e => open(row, e.currentTarget)}>View run · {row.runId}<ChevronRight /></button> : <small>Run · {row.runId}</small> :
				<p>{matched ? "No linked run available." : "No run created."}</p>}
			<strong>Event</strong>
			{merge?.commit && <><strong>{merge.title}</strong><span className="merged">AO merge confirmed</span><small>{merge.detail}</small></>}
			<small>{join(merge ? fields?.repository?.text : issue ? "Linear · " + priorities[issue.fields.priority.integer!] : github || opening ? "GitHub" : project ? scopeName(project) : row.stream,
				Number.isSafeInteger(epoch) && "Epoch " + epoch, "Filter v" + row.revision, time(row.checkedAt))}</small>
			{!issue && <><strong>Rule used</strong>
				<p>{trigger && trigger.source + "@" + trigger.scope === row.stream ? triggerLabel(trigger) : "Original rule unavailable."}</p></>}
			<details className="automation-expand"><summary>Event evidence</summary>
				<span className="schedule-prompt">{row.stream} · {row.eventId}</span>
				{Object.entries(fields ?? {}).map(([key, value]) => <p key={key}>{key} · {String(value?.text ?? value?.integer ?? value?.boolean ?? "—")}</p>)}
			</details>
			{url && <button className="ghost" disabled={!client} onClick={() => client?.openPullRequest(url).catch(() => report(row.sequence))}>View merged PR</button>}
			{issue && <>
				<LinearEvidence evidence={issue} />
				{trigger?.source === linearSource && trigger.scope === issue.scope ?
					<details className="attempt-reference"><summary>Exact rule · v{row.revision}</summary>{linearRule(trigger)}</details> :
					<small>Original rule unavailable.</small>}
			</>}
			{github && <>
				<small>{workflowFacts(row.event)}</small>
				{fields?.headSha?.text && <small>Commit {fields.headSha.text}</small>}
				{row.event && <small>Completed around {time(row.event.occurredAt)}</small>}
			</>}
			{opening && row.event && <small>Opened {time(row.event.occurredAt)}</small>}
			{reference && <span className="attempt-reference">{reference}</span>}
			{task && project && bridgeIdentifier(task) && bridgeIdentifier(project) && row.stream === completion + "@" + project &&
				<button className="ghost" disabled={!client} onClick={e => open(row, e.currentTarget, task)}>View source task</button>}
			{error === row.sequence && <p role="alert">Couldn’t verify this link. Refresh and try again.</p>}
		</section>;
	})}</div>;
}
