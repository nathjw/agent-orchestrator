import { Fragment, useLayoutEffect, useRef, useState } from "react";
import { Bot, CalendarClock, ChevronDown, ChevronRight, CircleAlert, CirclePause, Clock, FileText, Folder, History, Info, MessageSquare, Plus, Search } from "lucide-react";
import { bridgeIdentifier, definitions, historyPage, readAutomation, scheduleClock, scheduleLabel, useAutomationPages, type Schedule } from "./automationModel";
import { HostError, type Automation, type AutomationRun, type PairedClient } from "./client";
import { taskRoute, useLive, valid, type Query } from "./discovery";
import type { Host } from "./hosts";
import type { Navigation } from "./Shell";
import { ScreenHeader } from "./Header";
import { Choice } from "./Choice";
import { QueryState } from "./TaskList";
import { Sheet } from "./Surface";
import { agentName, capitalise, Fact, join } from "./WorkFacts";
import { ReadingPane, useView } from "./Workspace";
import { AutomationEditor, ScheduleState, useAuthoring } from "./AutomationEditor";
import { AgentBrief } from "./ScheduleSettings";
import { available, editable, modes, previewSchedule, profileOf } from "./schedule";
import "./automations.css";

interface Context {
	host: Host; client?: PairedClient; project: string; nav: Navigation;
}

function ReadStatus({ query, name, client, reconnect }: {
	query: Query<unknown> & { verified: boolean; refresh: () => void }; name: string; client?: PairedClient;
	reconnect?: () => void;
}) {
	if (query.error?.unsupported) return <div className="schedule-empty" role="alert">
		<strong>{capitalise(name)} unavailable</strong>
		<p>This host doesn’t support this read. Reconnect after updating the daemon.</p>
		{client && reconnect && <button onClick={reconnect}>Reconnect</button>}
	</div>;
	if (!client && !query.value) return <p role="status">Reconnect to load {name}.</p>;
	return <>
		<QueryState query={query} name={name} pane={!query.value} />
		{query.error && client && <button className="secondary" onClick={query.refresh}>Retry {name}</button>}
		{!query.verified && !!query.value && <p className="hint" role="status">Last known {name}. Times may have changed.</p>}
	</>;
}

export function AutomationList({ project, host, client, names, nav, reconnect }: Context & { names: Map<string, string>; reconnect: () => void }) {
	const scope = { project, form: "Automations" };
	const [filter, choose] = useView(scope, "project", "*");
	const [search, find] = useView(scope, "search", "");
	const list = { ...scope, version: filter };
	// General Chat (empty ID) and IDs beyond the bridge limit both need
	// local filtering over the host's unfiltered pages.
	const query = useAutomationPages(client, list, (api, signal, cursor) =>
		definitions(api, signal, cursor, bridgeIdentifier(filter) ? filter : undefined));
	const author = useAuthoring(client);
	const create = author.c && modes(author.c).length > 0 && author.c.standaloneProfiles.length > 0;
	const term = search.trim().toLowerCase();
	const rows = query.value?.rows.filter(row => (filter === "*" || row.projectId === filter) &&
		row.displayName.toLowerCase().includes(term)) ?? [];
	const filtered = filter !== "*" || !!term;
	const clear = () => { choose("*"); find(""); };
	return <>
		<ScreenHeader title="Automations" notice={host.label}
			action={create || author.draft ? { label: author.draft ? "Continue automation draft" : "New automation",
				icon: <Plus />, run: () => author.start() } : undefined}
			search={{ scope, label: "Find automations", exclusive: true, value: search, change: find }} />
		{term && <button className="ghost clear" aria-label="Clear search filter" onClick={() => find("")}><Search /><span>{search}</span> ×</button>}
		<ReadingPane key={JSON.stringify([filter, search])} scope={{ ...list, agent: search }} label="Automation list" refresh={query.refreshFromHead}>
			<section className="schedules">
				<Choice label="Project" value={filter} change={choose} rows={[["*", "All projects"], ...names]} />
				{author.c && !create && <p className="hint">This host has no available standalone profile or schedule.</p>}
				<ReadStatus query={query} name="automations" client={client} reconnect={reconnect} />
				{query.verified && !rows.length && <div className="schedule-empty" role="status">
					{filtered ? <Search /> : <CalendarClock />}
					<strong>{query.value?.cursor ? "No matches on loaded pages" : filtered ? "No matches" : "No automations yet"}</strong>
					{filtered ? <button onClick={clear}>Clear filters</button> : <p>Schedules created on this host will appear here.</p>}
				</div>}
				{[true, false].map(enabled => {
					const group = rows.filter(row => row.enabled === enabled);
					return !!group.length && <Fragment key={String(enabled)}>
						<h3>{enabled ? "Active" : "Paused"}</h3>
						<div className="schedule-rows">{group.map(row => {
							const label = scheduleLabel(row.rrule);
							const selected = nav.automation;
							return <button className="task-row" key={row.id} data-anchor={row.id} data-created={row.createdAt}
								aria-pressed={selected?.automationId === row.id && selected.createdAt === row.createdAt}
								onClick={e => nav.select({ kind: "automation", automationId: row.id, projectId: row.projectId, createdAt: row.createdAt }, e.currentTarget)}>
								{enabled ? <CalendarClock /> : <CirclePause />}
								<span><strong>{row.displayName}</strong>
									<small>{join(filter === "*" && (row.target === "standalone" ? "Standalone" : names.get(row.projectId) ?? row.projectId), label === row.rrule ? "Custom schedule" : label)}</small>
								</span>
							</button>;
						})}</div>
					</Fragment>;
				})}
				{query.value?.cursor && <button className="ghost" disabled={!query.verified || query.loading} onClick={query.more}>
					<ChevronDown />Load more automations</button>}
			</section>
		</ReadingPane>
		{author.visible && <AutomationEditor author={author} draft={author.visible} host={host.label} current={query.verified}
			refresh={query.refresh} saved={row => {
				query.refresh();
				nav.open({ kind: "automation", automationId: row.id, projectId: "", createdAt: row.createdAt });
				nav.confirmed("Automation saved");
			}} />}
	</>;
}

function runStatus(row: AutomationRun) {
	if (row.held) return join("Held", row.revision ? "v" + row.revision : undefined);
	return row.status === "completed" ? "Completed · Session ended" : capitalise(row.status);
}

function elapsed(row: AutomationRun) {
	if (!row.finishedAt || !row.startedAt) return;
	const seconds = Math.floor((Date.parse(row.finishedAt) - Date.parse(row.startedAt)) / 1000);
	return seconds < 0 ? undefined : (seconds >= 60 ? Math.floor(seconds / 60) + "m " : "") + seconds % 60 + "s";
}

function RunSheet({ row, definition, host, client, changed, close, open, source }: {
	row: AutomationRun; definition: Automation; host: Host; client?: PairedClient; close: () => void;
	source: HTMLButtonElement; open: Navigation["open"]; changed: boolean;
}) {
	const { sessionId } = row;
	const supported = sessionId && bridgeIdentifier(sessionId);
	const project = definition.projectId;
	const time = scheduleClock(definition.timezone);
	// The legacy run only has an ID. Once resolved, never let a live
	// refresh redirect this open sheet to a replacement with the same ID.
	const pinned = useRef<string>(undefined);
	const linked = useLive(supported ? client : undefined, project, JSON.stringify([row.id, sessionId]), async (api, signal) => {
		const { body: { session } } = await api.read("getSession", { sessionId: sessionId! }, signal);
		if (!valid(session) || session.id !== sessionId || (session.projectId ?? "") !== project || session.taskParentId ||
			!["worker", "orchestrator"].includes(session.kind) || (!project && (session.kind !== "worker" || session.mode !== "chat")))
			throw new HostError("getSession", 404);
		const task = taskRoute(session);
		if (pinned.current && pinned.current !== task.instance) throw new HostError("getSession", 410);
		return task;
	});
	useLayoutEffect(() => {
		if (linked.verified) pinned.current ??= linked.value?.instance;
	}, [linked.verified, linked.value]);
	return <Sheet title="Automation run" subtitle={host.label} close={close} returnFocus={source}
		actions={<button onClick={close}>Done</button>}>
		<strong>{definition.displayName}</strong>
		<div>{runStatus(row)}<p>{join(time(row.scheduledFor), definition.timezone, elapsed(row))}</p></div>
		{row.held && <p>This match was held when paused. Resuming only schedules future runs.</p>}
		{row.errorMessage && <p role="alert">{row.errorMessage}</p>}
		{row.status === "completed" && <div className="hint"><Info />This host recorded the session ending. The task outcome and original settings are unavailable.</div>}
		{changed ? <p role="alert">The run changed. Close this record and choose the run again.</p> :
			!sessionId ? <p>No session link is available for this run.</p> :
			!supported ? <p>Android can’t open this session ID. Check the linked session on Desktop.</p> :
			!client ? <p>Reconnect to verify the linked session.</p> :
			linked.error?.status === 404 || linked.error?.status === 410 ?
				<p role="alert">The linked session is unavailable on this host. The run record is still here.</p> :
				<ReadStatus query={linked} client={client} name="linked session" />}
		{linked.verified && linked.value && <button className="task-row secondary" onClick={() => {
			if (linked.value && client && !client.signal.aborted && linked.continuity === client.continuity) open(linked.value, source);
		}}><MessageSquare /><span>Open linked session<small>{sessionId}</small></span><ChevronRight /></button>}
		<dl className="review-facts">
			{row.startedAt && <Fact icon={Clock} name="Started">{time(row.startedAt)}</Fact>}
			{row.finishedAt && <Fact icon={Clock} name="Finished">{time(row.finishedAt)}</Fact>}
			<Fact icon={History} name="Run ID">{row.id}</Fact>
		</dl>
	</Sheet>;
}

function SavedBrief({ row, client }: { row: Automation; client?: PairedClient }) {
	const [open, show] = useState(false);
	const preview = useLive(open ? client : undefined, "", JSON.stringify([row.id, row.revision]), (api, signal) =>
		previewSchedule(api, signal, { ...profileOf(row), target: "standalone", count: 1, automationId: row.id }, row.timezone),
		{ watch: false });
	const close = () => show(false);
	return <>
		<button className="ghost" disabled={!client} onClick={() => show(true)}><FileText />Preview full brief</button>
		{open && (preview.verified && preview.value ?
			<AgentBrief enabled={row.enabled} prompt={row.prompt} preview={preview.value} close={close} /> :
			<Sheet title="Agent brief" close={close}>
				<ReadStatus query={preview} name="brief" client={client} />
			</Sheet>)}
	</>;
}

export function AutomationDetail({ target, project, projectLabel, host, client, nav }: Context & {
	target: Schedule; projectLabel?: string;
}) {
	const scope = { project, form: "automation", instance: target.automationId, version: target.createdAt };
	const [runs, showRuns] = useView(scope, "runs", false);
	const [filter, choose] = useView(scope, "status", "All");
	const [selected, select] = useState<{ row: AutomationRun; source: HTMLButtonElement }>();
	const query = useLive(client, project, JSON.stringify(target), (api, signal) => readAutomation(api, signal, target));
	const definition = query.value;
	const author = useAuthoring(client, target);
	const standalone = definition?.target === "standalone";
	const canEdit = definition && author.c && !!editable(definition, author.c);
	if (standalone) projectLabel = "Standalone";
	const time = scheduleClock(definition?.timezone ?? "UTC");
	const historyScope = { ...scope, form: "automation-runs" };
	const history = useAutomationPages(runs && query.verified ? client : undefined, historyScope, (api, signal, cursor) =>
		historyPage(api, signal, cursor, target.automationId));
	const rows = history.value?.rows.filter(row => filter === "All" || capitalise(row.status) === filter) ?? [];
	const latest = definition?.latestRun;
	const current = runs ? rows.find(row => row.id === selected?.row.id) : latest;
	const ready = query.verified && (!runs || history.verified);
	const matching = current && current.id === selected?.row.id && current.sessionId === selected.row.sessionId &&
		current.scheduledFor === selected.row.scheduledFor ? current : undefined;
	function runRow(row: AutomationRun) {
		return <button key={row.id} className="task-row" data-anchor={row.id} data-created={row.scheduledFor}
			data-destination={row.sessionId} onClick={event => select({ row, source: event.currentTarget })}>
			{row.status === "failed" ? <CircleAlert className="danger" /> : <Clock />}
			<span><strong>{time(row.scheduledFor)}</strong><small>{runStatus(row)}</small></span>
			<small>{elapsed(row)}</small>
		</button>;
	}
	return <>
		<ScreenHeader title={definition?.displayName ?? "Automation"} notice={join(host.label, projectLabel)} />
		<div className="tabs" role="group" aria-label="Automation view">
			<button aria-pressed={!runs} onClick={() => showRuns(false)}>Overview</button>
			<button aria-pressed={runs} onClick={() => showRuns(true)}>Runs</button>
		</div>
		<ReadingPane key={runs ? filter : "overview"} scope={runs ? { ...historyScope, agent: filter } : scope}
			label={runs ? "Run history" : "Schedule"} refresh={() => Promise.all([query.refreshIfIdle(), history.refreshFromHead()])}>
			<ReadStatus query={query} name="automation" client={client} />
			{definition && <section className="schedule-detail">
				{runs ? <>
					<div className="review-tabs" role="group" aria-label="Run status">
						{["All", "Completed", "Failed"].map(value => <button key={value} className="ghost"
							aria-pressed={filter === value} onClick={() => choose(value)}>{value}</button>)}
					</div>
					<ReadStatus query={history} name="run history" client={client} />
					{history.verified && !rows.length && <p role="status">{history.value?.cursor ? "No matches on loaded pages." :
						filter === "All" ? "No runs yet." : "No matching runs."}</p>}
					{!!rows.length && <div className="schedule-rows">{rows.map(runRow)}</div>}
					{history.value?.cursor && <button className="ghost" disabled={!history.verified || history.loading} onClick={history.more}>
						<ChevronDown />Load older runs</button>}
				</> : <>
					<section className="next-schedule">
						<span>{definition.enabled ? <><CalendarClock />Next run</> : <><CirclePause />Paused</>}</span>
						<strong>{definition.enabled ? time(definition.nextRunAt) : "No upcoming runs"}</strong>
						<small>{join(scheduleLabel(definition.rrule), definition.timezone)}</small>
					</section>
					{standalone && (!definition.enabled || latest?.held) &&
						<p>Earlier held matches stay held on resume. Only future matches can start.</p>}
					{canEdit && !available(author.c!, profileOf(definition)) &&
						<p role="alert">The saved agent is unavailable. Edit to choose an available account and model.</p>}
					{standalone && author.c && !canEdit && <small>Read-only on this phone. The saved settings are unsupported.</small>}
					<strong>Latest run</strong>
					{latest ? <div className="schedule-rows">{runRow(latest)}</div> : <p>No runs yet.</p>}
					{latest?.status === "completed" && <small>Completed records only show when the linked session ended.</small>}
					<button className="ghost" onClick={() => showRuns(true)}><History />View run history</button>
				</>}
				<strong className="schedule-instructions">Agent instructions</strong>
				<div className="schedule-prompt">{definition.prompt}</div>
				{canEdit && !runs && available(author.c!, profileOf(definition)) &&
					<SavedBrief row={definition} client={query.verified ? client : undefined} />}
				<dl className="review-facts">
					<Fact icon={Bot} name="Model" note={join(definition.harness && agentName(definition.harness), definition.accountId, definition.mode)}>
						{join(definition.model || "Default model", definition.effort && capitalise(definition.effort))}</Fact>
					{standalone ? <>
						<Fact icon={Folder} name="Standalone" note="No repository or queue">Temporary folder</Fact>
						<Fact icon={MessageSquare} name="New conversation" note="Auto Review and Auto Merge off">No shared history or memories</Fact>
					</> : <Fact icon={Folder} name="Project" note={capitalise(definition.kind)}>{projectLabel}</Fact>}
					<Fact icon={CalendarClock} name="Schedule" note={definition.timezone}><span className="schedule-prompt">{scheduleLabel(definition.rrule)}</span></Fact>
				</dl>
			</section>}
		</ReadingPane>
		{!runs && definition && canEdit && <ScheduleState author={author} row={definition} current={query.verified}
			refresh={query.refresh} confirmed={nav.confirmed} />}
		{!runs && author.draft && !canEdit && <button className="secondary" onClick={() => author.start()}>Continue editing</button>}
		{author.visible && <AutomationEditor author={author} draft={author.visible} host={host.label} row={definition}
			current={query.verified} refresh={query.refresh} saved={() => { query.refresh(); nav.confirmed("Automation saved"); }} />}
		{selected && definition && <RunSheet source={selected.source} row={matching ?? selected.row} host={host} definition={definition}
			client={ready && matching ? client : undefined} changed={ready && !matching} open={nav.open} close={() => select(undefined)} />}
	</>;
}
