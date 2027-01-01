import { conversationSummary, setupFailure, workspaceFields } from "../../packages/product-ui/src/schedule-workspace";
import { Fragment, useLayoutEffect, useState } from "react";
import { CalendarClock, ChevronDown, CirclePause, FileText, Folder, History, MessageSquare, Plus, Search } from "lucide-react";
import { bridgeIdentifier, definitions, historyPage, readAutomation, scheduleClock, scheduleLabel, useAutomationPages, useRunResults, versionPage, runResult, terminalRun, type Schedule } from "./automationModel";
import { type Automation, type AutomationRun, type PairedClient } from "./client";
import { useLive } from "./discovery";
import type { Host } from "./hosts";
import type { Navigation } from "./Shell";
import { ScreenHeader } from "./Header";
import { useEvidence } from "./Evidence";
import { Choice } from "./Choice";
import { elapsed, ReadStatus, ResultIcon, RunInspector, RunLinks, RunSheet, runStatus } from "./AutomationRun";
import { useScheduledAgent, type ScheduledAgent } from "./scheduledAgent";
import { LaunchFacts, VersionList } from "./AutomationVersions";
import { Sheet } from "./Surface";
import { capitalise, Fact, join } from "./WorkFacts";
import { ReadingPane, useView } from "./Workspace";
import { AutomationEditor, ScheduleState, useAuthoring, useSchedulePreview } from "./AutomationEditor";
import { AgentBrief, Checkouts } from "./ScheduleSettings";
import { editable, modes, newAgent, selectionOf } from "./schedule";
import "./automations.css";

interface Context {
	host: Host; client?: PairedClient; project: string; nav: Navigation;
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
	const projects = Array.from(names, ([id, name]): [string, string] => [id, id ? name : "No repository"]);
	const create = author.c && modes(author.c).length > 0;
	const term = search.trim().toLowerCase();
	const rows = query.value?.rows.filter(row => (filter === "*" || row.projectId === filter) &&
		row.displayName.toLowerCase().includes(term)) ?? [];
	const filtered = filter !== "*" || !!term;
	const clear = () => { choose("*"); find(""); };
	return <>
		<ScreenHeader title="Automations" notice={host.label}
			action={create || author.draft ? { label: author.draft ? "Continue automation draft" : "New automation",
				icon: <Plus />, run: () => author.start(undefined, filter) } : undefined}
			search={{ scope, label: "Find automations", exclusive: true, value: search, change: find }} />
		{term && <button className="ghost clear" aria-label="Clear search filter" onClick={() => find("")}><Search /><span>{search}</span> ×</button>}
		<ReadingPane key={JSON.stringify([filter, search])} scope={{ ...list, agent: search }} label="Automation list" refresh={query.refreshFromHead}>
			<section className="schedules">
				<Choice label="Project" value={filter} change={choose} rows={[["*", "All projects"], ...projects]} />
				{author.c && !create && <p className="hint">This host has no supported schedule options.</p>}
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
									<small>{join(filter === "*" && (row.target === "standalone" ? "No repository" : names.get(row.projectId) ?? row.projectId), label === row.rrule ? "Custom schedule" : label)}</small>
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
				nav.open({ kind: "automation", automationId: row.id, projectId: row.projectId, createdAt: row.createdAt });
				nav.confirmed("Automation saved");
			}} />}
	</>;
}

function SavedBrief({ row, agent, client }: { row: Automation; agent: ScheduledAgent; client?: PairedClient }) {
	const [open, show] = useState(false);
	const preview = useSchedulePreview((open || row.projectId) && agent.canPreview ? client : undefined, row.revision, row.timezone,
		{ ...selectionOf(row), ...workspaceFields(row.projectId), count: 1, automationId: row.id });
	const close = () => show(false);
	return <>
		{preview.verified && <Checkouts project={row.projectId} rows={preview.value?.repositories} />}
		{row.projectId && preview.error && <p role="alert">{preview.error.body?.message || "Could not verify repository branches."}</p>}
		<button className="ghost" disabled={!client || !agent.valid} onClick={() => show(true)}><FileText />Preview full brief</button>
		{open && (!agent.issue && preview.verified && preview.value ?
			<AgentBrief schedule={row} project={row.projectId} profile={selectionOf(row)} agent={agent} enabled={row.enabled} prompt={row.prompt} preview={preview.value} close={close} /> :
			<Sheet title="Agent brief" close={close}>
				{agent.issue ? <p role="alert">{agent.issue}</p> : <ReadStatus query={preview} name="brief" client={client} />}
			</Sheet>)}
	</>;
}

export function AutomationDetail({ target, project, projectLabel, host, client, nav }: Context & {
	target: Schedule; projectLabel?: string;
}) {
	const scope = { project, form: "automation", instance: target.automationId, version: target.createdAt };
	const [tab, changeTab] = useView(scope, "tab", "Overview");
	const [chosen, choose] = useView(scope, "status", "All");
	const [selected, select] = useState<{ row: AutomationRun; source: HTMLButtonElement }>();
	const query = useLive(client, project, JSON.stringify(target), (api, signal) => readAutomation(api, signal, target));
	const definition = query.value;
	const conversation = conversationSummary(definition);
	// The editor and its retry ID are scoped to the instance, independent
	// of the workspace. Replace the route without adding a Back entry.
	useLayoutEffect(() => {
		if (query.verified && definition && definition.projectId !== target.projectId)
			nav.replace({ ...target, projectId: definition.projectId });
	}, [query.verified, definition, target, nav]);
	const author = useAuthoring(client, target);
	const standalone = definition?.target === "standalone";
	const canEdit = definition && author.c && !!editable(definition, author.c);
	if (standalone) projectLabel = "No repository";
	const time = scheduleClock(definition?.timezone ?? "UTC");
	const historyScope = { ...scope, form: "automation-runs" };
	const support = author.catalog.value;
	const detailed = !!support?.runDetail;
	const runs = tab === "Runs";
	const versions = tab === "Versions" && support?.versions;
	const overview = !runs && !versions;
	const agent = useScheduledAgent(canEdit && overview && !target.run && !author.visible && query.verified ? client : undefined,
		author.c, definition ? selectionOf(definition) : newAgent(""), undefined, definition?.projectId);
	const latest = definition?.latestRun;
	const active = (row: AutomationRun) => row.status === "running" || row.status === "spawning";
	const queued = (row: AutomationRun) => row.status === "pending" && !row.held;
	const inspect = client && query.verified && author.catalog.verified && detailed ? client : undefined;
	// A new result can replace the Overview links during a read. The selected
	// artifact already carries its original session instance and file ID.
	const evidence = useEvidence(scope, client, true);
	const listWork = overview && detailed && !!latest;
	const history = useAutomationPages(!target.run && (runs || listWork) && query.verified ? client : undefined,
		historyScope, (api, signal, cursor) => historyPage(api, signal, cursor, target.automationId));
	const versionScope = { ...scope, form: "automation-versions" };
	const saved = useAutomationPages(!target.run && versions && query.verified && author.catalog.verified ? client : undefined,
		versionScope, (api, signal, cursor) => versionPage(api, signal, cursor, target));
	const loaded = history.value?.rows ?? [];
	const work = listWork && loaded.length ? loaded : latest ? [latest] : [];
	const running = work.filter(active);
	const waiting = work.filter(queued);
	const finished = work.find(terminalRun);
	const highlighted = listWork ? [...running, ...(finished ? [finished] : [])] : work;
	const last = listWork ? finished : latest;
	const canRead = !!inspect && !target.run && !versions && (!runs || history.verified);
	const { summary, retry } = useRunResults(client, target, runs ? loaded : highlighted, canRead);
	const recent = last && detailed ? summary(last) : undefined;
	const setup = last && setupFailure(last, recent?.projectId);
	const pending = canRead && loaded.some(row => !summary(row));
	const result = (row: AutomationRun) => detailed && !summary(row) && (row.status === "failed" || row.status === "completed")
		? (canRead ? "Checking outcome" : "Outcome unavailable") : runResult(row, summary(row)?.outcome);
	const filters = detailed ? ["All", "Succeeded", "Failed", "Cancelled", ...["Completed", "Skipped", "Running", "Starting", "Queued", "Held"]
		.filter(value => chosen === value || loaded.some(row => result(row) === value))] : ["All", "Completed", "Failed"];
	const filter = filters.includes(chosen) ? chosen : "All";
	const rows = loaded.filter(row => filter === "All" || (detailed ? result(row) : capitalise(row.status)) === filter);
	const current = runs ? rows.find(row => row.id === selected?.row.id) : latest;
	const ready = query.verified && (!runs || history.verified);
	const matching = current && current.id === selected?.row.id && current.sessionId === selected.row.sessionId &&
		current.scheduledFor === selected.row.scheduledFor ? current : undefined;
	const older = history.value?.cursor && <button className="ghost" disabled={!history.verified || history.loading} onClick={history.more}>
		<ChevronDown />Load older runs</button>;
	const status = <ReadStatus query={query} name="automation" client={client} />;
	if (target.run) return <RunInspector {...{ target, nav, host }} pin={target.run} name={definition?.displayName}
		client={inspect} refresh={() => Promise.all([query.refreshIfIdle(), author.catalog.refreshIfIdle()])}
		status={<>{status}<ReadStatus query={author.catalog} name="automation support" client={client} />
			{author.catalog.verified && !detailed && <p>This host doesn’t offer run details.</p>}</>} />;
	function runRow(row: AutomationRun) {
		const info = detailed ? summary(row) : undefined;
		const zone = info?.zone || "UTC";
		const label = detailed ? result(row) : runStatus(row);
		const title = info?.text?.split("\n")[0] || row.errorMessage?.split("\n")[0];
		return <button key={row.id} className="task-row" data-anchor={row.id} data-created={row.scheduledFor}
			data-destination={row.sessionId} onClick={event => {
				const { id, scheduledFor, sessionId, revision } = row;
				if (detailed) nav.open({ ...target, run: { id, scheduledFor, sessionId, revision } }, event.currentTarget);
				else select({ row, source: event.currentTarget });
			}}>
			<ResultIcon result={label} />
			<span><strong>{title || label}</strong>
				<small>{join(title && label, scheduleClock(zone)(row.scheduledFor), zone, detailed && !!row.revision && "v" + row.revision)}</small>
				{info?.missing && <small>Evidence unavailable</small>}
				{detailed && label === "Completed" && info && <small>Original outcome unknown</small>}</span>
			<small>{elapsed(row)}</small>
		</button>;
	}
	return <>
		<ScreenHeader title={definition?.displayName ?? "Automation"} notice={join(host.label, projectLabel)} />
		<div className="tabs" role="group" aria-label="Automation view">
			<button aria-pressed={overview} onClick={() => changeTab("Overview")}>Overview</button>
			<button aria-pressed={runs} onClick={() => changeTab("Runs")}>Runs</button>
			{support?.versions && <button aria-pressed={versions} onClick={() => changeTab("Versions")}>Versions</button>}
		</div>
		<ReadingPane key={runs ? filter : versions ? "versions" : "overview"}
			scope={runs ? { ...historyScope, agent: filter } : versions ? versionScope : scope}
			label={runs ? "Run history" : versions ? "Version history" : "Schedule"}
			refresh={() => {
				if (overview && canEdit) agent.refresh();
				return Promise.all([retry(), query.refreshIfIdle(), history.refreshFromHead(), saved.refreshFromHead(), author.catalog.refreshIfIdle()]);
			}}>
			{status}
			{author.catalog.error && !author.catalog.error.unsupported &&
				<ReadStatus query={author.catalog} name="automation support" client={client} />}
			{definition && <section className="schedule-detail">
				{versions ? <>
					<ReadStatus query={saved} name="version history" client={client} />
					{saved.verified && !saved.value?.rows.length && <p>No saved versions available.</p>}
					{!!saved.value?.rows.length && <VersionList rows={saved.value.rows} current={definition} host={host.label}
						more={saved.value.cursor ? saved.more : undefined} disabled={!saved.verified || !!saved.loading} />}
				</> : runs ? <>
					<div className="review-tabs" role="group" aria-label="Run status">
						{filters.map(value => <button key={value} className="ghost"
							aria-pressed={filter === value} onClick={() => choose(value)}>{value}</button>)}
					</div>
					<ReadStatus query={history} name="run history" client={client} />
					{detailed && loaded.some(row => summary(row)?.missing) &&
						<button className="ghost" disabled={!inspect} onClick={retry}>Retry missing evidence</button>}
					{history.verified && pending && <small role="status">Checking run outcomes…</small>}
					{history.verified && (!detailed || canRead) && !pending && !rows.length && <p role="status">{history.value?.cursor ? "No matches on loaded pages." :
						filter === "All" ? "No runs yet." : "No matching runs."}</p>}
					{!!rows.length && <div className="schedule-rows">{rows.map(runRow)}</div>}
					{older}
				</> : <>
					<section className="next-schedule">
						<span>{definition.enabled ? <><CalendarClock />Next run</> : <><CirclePause />Paused</>}</span>
						<strong>{definition.enabled ? time(definition.nextRunAt) : "No upcoming runs"}</strong>
						<small>{join(scheduleLabel(definition.rrule), definition.timezone)}</small>
					</section>
					{standalone && (!definition.enabled || latest?.held) &&
						<p>Earlier held matches stay held on resume. Only future matches can start.</p>}
					{canEdit && agent.issue && <p role="alert">{agent.issue}</p>}
					{standalone && author.c && !canEdit && <small>Read-only on this phone. The saved settings are unsupported.</small>}
					{listWork && <>
						<ReadStatus query={history} name="run history" client={client} />
						{!!running.length && <div className="schedule-rows">{running.map(runRow)}</div>}
						{!!waiting.length && <button className="task-row secondary schedule-waiting" onClick={() => { choose("Queued"); changeTab("Runs"); }}>
							<History /><span>{waiting.length}{history.value?.cursor ? "+" : ""} waiting</span></button>}
						{latest.held && <div className="schedule-rows">{runRow(latest)}</div>}
					</>}
					<strong>{listWork && (waiting.length || running.length || latest.held) ? "Last finished" : "Latest run"}</strong>
					{last ? <div className="schedule-rows">{runRow(last)}</div> :
						<p>{listWork ? "No finished runs on loaded pages." : "No runs yet."}</p>}
					{recent?.text?.includes("\n") && <p className="schedule-excerpt">{recent.text.slice(recent.text.indexOf("\n")).trim()}</p>}
					{setup && <p className="schedule-error">{setup}</p>}
					{recent && <Checkouts project={recent.projectId ?? project} rows={recent.repositories} pinned />}
					{last && recent && (!!recent.files?.length || !!recent.sessionId) && <RunLinks row={{ ...last, sessionId: recent.sessionId }} project={recent.projectId ?? project} client={inspect}
						open={nav.open} files={recent.files} openFile={evidence.open} />}
					{listWork && (!finished || !running.length && !!waiting.length) && older}
					{!detailed && latest?.status === "completed" && <small>Completed records only show when the linked session ended.</small>}
					<button className="ghost" onClick={() => changeTab("Runs")}><History />View run history</button>
				</>}
				<strong className="schedule-instructions">Agent instructions</strong>
				<div className="schedule-prompt">{definition.prompt}</div>
				{canEdit && overview &&
					<SavedBrief agent={agent} row={definition} client={query.verified ? client : undefined} />}
				<dl className="review-facts">
					<LaunchFacts row={definition} agent={canEdit ? agent : undefined} />
					{standalone || definition.target === "worktree" ? <>
						<Fact icon={Folder} name={standalone ? "No repository" : "Project"}>{standalone ? "New temporary folder" : projectLabel}</Fact>
						<Fact icon={MessageSquare} name={conversation.title} note="Auto Review and Auto Merge off">
							{conversation.detail}
						</Fact>
						{definition.checkpointName && <Fact icon={FileText} name="Checkpoint file">{definition.checkpointName}</Fact>}
						<Fact icon={FileText} name="Tools and artifacts">Available</Fact>
					</> : <Fact icon={Folder} name="Project" note={capitalise(definition.kind)}>{projectLabel}</Fact>}
					<Fact icon={CalendarClock} name="Schedule" note={definition.timezone}><span className="schedule-prompt">{scheduleLabel(definition.rrule)}</span></Fact>
				</dl>
			</section>}
		</ReadingPane>
		{evidence.viewer}
		{overview && definition && canEdit && <ScheduleState agent={agent} author={author} row={definition} current={query.verified}
			refresh={query.refresh} confirmed={nav.confirmed} />}
		{overview && author.draft && !canEdit && <button className="secondary" onClick={() => author.start()}>Continue editing</button>}
		{author.visible && <AutomationEditor author={author} draft={author.visible} host={host.label} row={definition}
			current={query.verified} refresh={query.refresh} saved={(saved, memoryKey) => {
				if (saved.projectId !== target.projectId) nav.replace({ ...target, projectId: saved.projectId });
				agent.recordSavedMemory(memoryKey);
				query.refresh();
				nav.confirmed("Automation saved");
			}} />}
		{selected && definition && <RunSheet source={selected.source} row={matching ?? selected.row} host={host} definition={definition}
			client={ready && matching ? client : undefined} changed={ready && !matching} open={nav.open} close={() => select(undefined)} />}
	</>;
}
