import { useLinearPicker } from "../../packages/product-ui/src/LinearPicker";
import { linearSource } from "../../packages/product-ui/src/linear-source";
import { EventSources } from "../../packages/product-ui/src/EventSources";
import { mergeSource } from "../../packages/product-ui/src/automation-merge";
import { openingFor, workflowSource } from "../../packages/product-ui/src/workflow-source";
import { cleanRun, conversationIssue, nextConversation } from "../../packages/product-ui/src/schedule-conversation";
import { draftPermission } from "../../packages/product-ui/src/schedule-drafts";
import { eventDraft, checksPage, completion, knownEventTrigger, sourceFor, supportedTrigger, timer, triggerLabel } from "./automationEvents";
import { CheckRows, EventStatus } from "./AutomationChecks";
import { conversationSummary, disposable, setupFailure, workspaceFields } from "../../packages/product-ui/src/schedule-workspace";
import { Fragment, useLayoutEffect, useRef, useState } from "react";
import { CalendarClock, ChevronDown, ChevronRight, CirclePause, FileText, Folder, History, Layers, MessageSquare, Plus, Search } from "lucide-react";
import { AutomationControls } from "./AutomationControls";
import { bridgeIdentifier, useConversationSource, definitions, hostHistory, validDefinition, historyPage, readAutomation, scheduleClock, scheduleLabel, useAutomationPages, useRunResults, versionPage, runResult, terminalRun, type Schedule } from "./automationModel";
import { type Automation, type AutomationRun, type PairedClient } from "./client";
import { useLive } from "./discovery";
import type { Host } from "./hosts";
import type { Navigation } from "./Shell";
import { ScreenHeader } from "./Header";
import { useEvidence } from "./Evidence";
import { Choice } from "./Choice";
import { ScheduleContext } from "../../packages/product-ui/src/ScheduleContext";
import { changedSelection, checkpointText, pinLabel, saveFailed, type FilePin } from "../../packages/product-ui/src/schedule-file";
import { elapsed, ReadStatus, ResultIcon, RunInspector, RunLinks, RunSheet, runStatus } from "./AutomationRun";
import { useScheduledAgent, type ScheduledAgent } from "./scheduledAgent";
import { LaunchFacts, VersionList } from "./AutomationVersions";
import { Sheet } from "./Surface";
import { capitalise, Fact, join } from "./WorkFacts";
import { ReadingPane, useView } from "./Workspace";
import { AutomationEditor, ScheduleState, useAuthoring, useSchedulePreview } from "./AutomationEditor";
import { AgentBrief, Checkouts } from "./ScheduleSettings";
import { canPauseTaskTrigger, editable, modes, newAgent, selectionOf } from "./schedule";
import "./automations.css";

interface Context {
	host: Host; client?: PairedClient; project: string; nav: Navigation;
}

export function AutomationList({ project, host, client, names, nav, reconnect }: Context & { names: Map<string, string>; reconnect: () => void }) {
	const scope = { project, form: "Automations" };
	const [filter, choose] = useView(scope, "project", "*");
	const [search, find] = useView(scope, "search", "");
	const author = useAuthoring(client, undefined, true);
	const [section, switchTo] = useView(scope, "section", "Schedules");
	const controls = author.catalog.value?.runControls && author.catalog.verified;
	const archived = controls && section === "Archive";
	const feed = controls && section === "All runs";
	const sources = section === "Event sources";
	const list = { ...scope, version: sources ? "sources/list" : archived ? "archive/list" : filter };
	// General Chat (empty ID) and IDs beyond the bridge limit both need
	// local filtering over the host's unfiltered pages.
	const query = useAutomationPages(feed ? undefined : client, list, (api, signal, cursor) =>
		definitions(api, signal, cursor, !archived && !sources && bridgeIdentifier(filter) ? filter : undefined, archived));
	const projects = Array.from(names, ([id, name]): [string, string] => [id, id ? name : "No repository"]);
	const create = author.c && modes(author.c).length > 0;
	const term = search.trim().toLowerCase();
	const rows = query.value?.rows.filter(row => (archived || filter === "*" || row.projectId === filter) &&
		row.displayName.toLowerCase().includes(term)) ?? [];
	const filtered = !archived && filter !== "*" || !!term;
	const clear = () => { choose("*"); find(""); };
	const sections = ["Schedules"];
	if (controls) sections.push("All runs", "Archive");
	if (author.sources.value || sources) sections.push("Event sources");
	const tabs = sections.length > 1 && <div className="tabs" role="group" aria-label="Automation library">
		{sections.map(value => <button key={value} aria-pressed={section === value}
			onClick={() => { switchTo(value); find(""); }}>{value}</button>)}
	</div>;
	if (sources) {
		const refresh = () => { author.sources.refresh(); query.refreshFromHead(); };
		return <>
			<ScreenHeader title="Event sources" notice={host.label} />
			{tabs}
			<ReadingPane scope={list} label="Event sources" refresh={refresh}>
				<section className="schedules event-sources">
					<button className="ghost" disabled={!client} onClick={refresh}>Refresh connections</button>
					<ReadStatus query={author.sources} client={client} name="event sources" reconnect={reconnect} />
					<ReadStatus query={query} client={client} name="automations" />
					{query.value?.cursor && <button className="ghost" disabled={!query.verified || query.loading} onClick={query.more}>Load more consumers</button>}
					{author.sources.value && <EventSources owner={client} key={JSON.stringify([client?.scope, client?.continuity])}
						entries={author.sources.value} items={query.value?.rows ?? []} refresh={refresh}
						current={author.sources.verified && query.verified && !query.value?.cursor && author.ready}
						check={async (source, scope, expectedGaps) => {
							if (!client) throw new Error();
							const body = { source, scope };
							if (expectedGaps === undefined) return (await client.read("testAutomationSource", { body })).body;
							const guard = client.guard("", []);
							try {
								return (await client.write("resyncAutomationSource", { body: { ...body, expectedGaps } }, guard)).body;
							} finally { guard.dispose(); }
						}}
						consumer={item => <button className="task-row" key={item.id} data-anchor={item.id} data-created={item.createdAt}
							onClick={e => nav.select({ kind: "automation", automationId: item.id, projectId: item.projectId, createdAt: item.createdAt }, e.currentTarget)}>
							<span>{item.displayName}<small>{item.enabled ? "Active" : "Paused"}</small></span><ChevronRight /></button>}
						button={(label, click, disabled) => <button className="ghost" disabled={disabled} onClick={click}>{label}</button>}
						confirm={(description, cancel, proceed, disabled) => <Sheet title="Resume from now?" subtitle={host.label} close={cancel}
							actions={<><button className="secondary" onClick={cancel}>Cancel</button><button disabled={disabled} onClick={proceed}>Resume from now</button></>}>
							<p>{description}</p></Sheet>} />}
				</section>
			</ReadingPane>
		</>;
	}
	if (feed) return <>
		<ScreenHeader title="All runs" notice={host.label} />
		{tabs}
		<HostRuns client={client} project={project} nav={nav} definitions={query.value?.rows} />
	</>;
	return <>
		<ScreenHeader title={archived ? "Archive" : "Automations"} notice={host.label}
			action={create || author.draft ? { label: author.draft ? "Continue automation draft" : "New automation",
				icon: <Plus />, run: () => author.start(undefined, filter) } : undefined}
			search={{ scope, label: "Find automations", exclusive: true, value: search, change: find }} />
		{tabs}
		{term && <button className="ghost clear" aria-label="Clear search filter" onClick={() => find("")}><Search /><span>{search}</span> ×</button>}
		<ReadingPane key={JSON.stringify([list.version, search])} scope={{ ...list, agent: search }} label="Automation list" refresh={query.refreshFromHead}>
			<section className="schedules">
				{!archived && <Choice label="Project" value={filter} change={choose} rows={[["*", "All projects"], ...projects]} />}
				{author.c && !create && <p className="hint">This host has no supported schedule options.</p>}
				<ReadStatus query={query} name="automations" client={client} reconnect={reconnect} />
				{query.verified && !rows.length && <div className="schedule-empty" role="status">
					{filtered ? <Search /> : <CalendarClock />}
					<strong>{query.value?.cursor ? "No matches on loaded pages" : filtered ? "No matches" : archived ? "No archived automations" : "No automations yet"}</strong>
					{filtered ? <button onClick={clear}>Clear filters</button> : <p>Schedules created on this host will appear here.</p>}
				</div>}
				{[true, false].map(enabled => {
					const group = rows.filter(row => row.enabled === enabled);
					return !!group.length && <Fragment key={String(enabled)}>
						<h3>{archived ? "Archived" : enabled ? "Active" : "Paused"}</h3>
						<div className="schedule-rows">{group.map(row => {
							const label = timer(row.trigger) ? scheduleLabel(row.rrule) : triggerLabel(row.trigger, client, author.entries);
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

function SavedBrief({ row, agent, client, source }: { source?: AutomationRun; row: Automation; agent: ScheduledAgent; client?: PairedClient }) {
	const [open, show] = useState(false);
	const preview = useSchedulePreview((open || row.projectId || row.continueConversation) && agent.canPreview ? client : undefined, row.revision, row.timezone,
		{ ...selectionOf(row), ...workspaceFields(row.projectId), count: 1, automationId: row.id }, row.checkpointGeneration);
	const close = () => show(false);
	return <>
		{preview.verified && <Checkouts project={row.projectId} rows={preview.value?.repositories} />}
		{(row.projectId || row.continueConversation) && preview.error && <p role="alert">{preview.error.body?.message || "Could not verify repository branches."}</p>}
		<button className="ghost" disabled={!client || !agent.valid} onClick={() => show(true)}><FileText />Preview full brief</button>
		{open && (!agent.issue && preview.verified && preview.value ?
			<AgentBrief draftGrant={row.draftGrant} source={source} schedule={row} project={row.projectId} profile={selectionOf(row)} agent={agent} enabled={row.enabled} prompt={row.prompt} preview={preview.value} close={close} /> :
			<Sheet title="Agent brief" close={close}>
				{agent.issue ? <p role="alert">{agent.issue}</p> : <ReadStatus query={preview} name="brief" client={client} />}
			</Sheet>)}
	</>;
}

type CurrentFileProps = { client?: PairedClient; row: Automation; pin: FilePin };

function CurrentPreview({ client, row, pin }: CurrentFileProps) {
	const generation = row.checkpointGeneration ?? 0;
	const preview = useLive(client, row.projectId, JSON.stringify([row.id, generation, pin]),
		async (api, signal) => {
			const { body } = await api.read("previewAutomationCheckpoint", { automationId: row.id, name: pin.name }, signal);
			return checkpointText(pin, generation, body) ?? null;
		}, { watch: false });
	if (!client || preview.error) return <ReadStatus query={preview} name="saved file" client={client} />;
	if (!preview.verified || preview.loading) return <p role="status">Checking saved version…</p>;
	return preview.value ? <div className="schedule-prompt">{preview.value}</div> : <p role="alert">{changedSelection}</p>;
}

function CurrentFile({ client, row, pin, host }: CurrentFileProps & { host: string }) {
	const [source, show] = useState<HTMLButtonElement>();
	const close = () => show(undefined);
	return <>
		<button className="task-row secondary" disabled={!client} data-anchor={"file-" + pin.runId}
			onClick={event => show(event.currentTarget)}><FileText /><span>{pinLabel(pin)}</span><ChevronRight /></button>
		{source && <Sheet title={pin.name} subtitle={host + " · Read only · Run " + pin.runId + " · v" + pin.version}
			returnFocus={source} close={close} actions={<button onClick={close}>Done</button>}>
			<CurrentPreview client={client} row={row} pin={pin} />
		</Sheet>}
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
	const event = definition && !timer(definition.trigger) ? definition.trigger : undefined;
	const author = useAuthoring(client, target, !!event);
	const showChecks = event?.kind === "event" && (event.source === linearSource || event.source === completion || event.source === mergeSource || event.source === workflowSource || !!openingFor(event.source));
	const source = showChecks ? sourceFor(author.sources.value, event.scope, event.source) : undefined;
	const isLinear = event?.source === linearSource;
	const linear = useLinearPicker(client && query.verified ? JSON.stringify([client.scope, client.continuity, definition?.revision]) : "",
		author.entries ?? [], isLinear && knownEventTrigger(event) && !author.visible ? eventDraft(event) : undefined,
		async (body, signal) => (await client!.read("discoverAutomationLinear", { body }, signal)).body);
	const unavailableLinear = isLinear && (!linear.ready || !!definition?.enabled && !!source?.health.failure);
	const standalone = definition?.target === "standalone";
	const canEdit = definition && author.c && !!editable(definition, author.c, author.entries);
	if (standalone) projectLabel = "No repository";
	const time = scheduleClock(definition?.timezone || "UTC");
	const historyScope = { ...scope, form: "automation-runs" };
	const support = author.catalog.value;
	const detailed = !!support?.runDetail;
	const runs = tab === "Runs";
	const versions = tab === "Versions" && support?.versions;
	const showContext = definition?.kind === "worker" && !definition.mode && (standalone || definition.target === "worktree") && (support?.context || !!definition?.checkpointName || !!definition.continueConversation);
	const context = tab === "Run context" && showContext;
	const checks = showChecks && tab === "Checks";
	const checkScope = { ...scope, form: "automation-checks" };
	const decisions = useAutomationPages(!target.run && checks && query.verified ? client : undefined,
		checkScope, (api, signal, cursor) => checksPage(api, signal, cursor, target.automationId));
	const overview = !runs && !versions && !checks && !context;
	const chatSource = useConversationSource(detailed && (overview || context) && !author.visible && !target.run && query.verified ? client : undefined, definition);
	const contextProblem = author.c && definition && conversationIssue(author.c.agents.find(a => a.harness === definition.harness), definition, definition);
	const controllable = (support?.runControls || support?.context) && author.catalog.verified && definition &&
		(timer(definition.trigger) || knownEventTrigger(event)) &&
		Number.isSafeInteger(definition.revision) && definition.revision > 0 && definition.kind === "worker" && !definition.mode &&
		(standalone && !definition.projectId || definition.target === "worktree" && bridgeIdentifier(definition.projectId));
	const controls = controllable && support.runControls;
	const agent = useScheduledAgent((controls || canEdit && overview && !target.run) && !author.visible && query.verified ? client : undefined,
		author.c, definition ? selectionOf(definition) : newAgent(""), undefined, definition?.projectId);
	const latest = definition?.latestRun;
	const active = (row: AutomationRun) => row.status === "running" || row.status === "spawning";
	const queued = (row: AutomationRun) => row.status === "pending" && !row.held;
	const inspect = client && query.verified && author.catalog.verified && detailed ? client : undefined;
	// A new result can replace the Overview links during a read. The selected
	// artifact already carries its original session instance and file ID.
	const evidence = useEvidence(scope, client, true);
	const listWork = overview && detailed && !!latest;
	const history = useAutomationPages(!target.run && (runs || listWork || context) && query.verified ? client : undefined,
		historyScope, (api, signal, cursor) => historyPage(api, signal, cursor, target.automationId));
	const versionScope = { ...scope, form: "automation-versions" };
	const pastRules = checks && support?.versions && decisions.value?.rows.some(r =>
		r.stream.startsWith(linearSource + "@") && r.revision !== definition?.revision);
	const saved = useAutomationPages(!target.run && (versions || pastRules) && query.verified && author.catalog.verified ? client : undefined,
		versionScope, (api, signal, cursor) => versionPage(api, signal, cursor, target));
	const loaded = history.value?.rows ?? [];
	const work = listWork && loaded.length ? loaded : latest ? [latest] : [];
	const running = work.filter(active);
	const held = work.filter(row => row.held);
	const waiting = work.filter(queued);
	const finished = work.find(terminalRun);
	const highlighted = listWork ? [...running, ...(finished ? [finished] : [])] : work;
	const last = listWork ? finished : latest;
	const canRead = !!inspect && !target.run && !context && !checks && !versions && (!runs || history.verified);
	const { summary, retry } = useRunResults(client, target, runs ? loaded : highlighted, canRead);
	const recent = last && detailed ? summary(last) : undefined;
	const setup = last && setupFailure(last, recent?.projectId);
	const pending = canRead && loaded.some(row => !summary(row));
	const result = (row: AutomationRun) => detailed && !summary(row) && (row.status === "failed" || row.status === "completed")
		? (canRead ? "Checking outcome" : "Outcome unavailable") : runResult(row, summary(row)?.outcome);
	const filters = detailed ? ["All", "Succeeded", "Failed", "Cancelled", ...["Completed", "Skipped", "Running", "Starting", "Queued", "Held"]
		.filter(value => chosen === value || loaded.some(row => result(row) === value))] : ["All", "Completed", "Failed"];
	const filter = filters.includes(chosen) ? chosen : "All";
	const rows = loaded.filter(row => filter === "All" || filter === "Failed" && saveFailed(row) || (detailed ? result(row) : capitalise(row.status)) === filter);
	const current = runs ? rows.find(row => row.id === selected?.row.id) : latest;
	const ready = query.verified && (!runs || history.verified);
	const matching = current && current.id === selected?.row.id && current.sessionId === selected.row.sessionId &&
		current.scheduledFor === selected.row.scheduledFor ? current : undefined;
	const older = history.value?.cursor && <button className="ghost" disabled={!history.verified || history.loading} onClick={history.more}>
		<ChevronDown />Load older runs</button>;
	const status = <ReadStatus query={query} name="automation" client={client} />;
	const controlProps = controllable && definition && { caps: author.c, regular: support.runControls, detailed, contextSupport: support.context, client, row: definition, target, nav, agent, host: host.label,
		sourceUnavailable: unavailableLinear || !!event && !supportedTrigger(event, author.entries),
		edit: canEdit ? () => author.start(definition) : undefined };
	const editor = author.visible && <AutomationEditor author={author} draft={author.visible} host={host.label} row={definition}
		reset={controlProps && <AutomationControls {...controlProps} context current={query.verified} />}
		current={query.verified} refresh={query.refresh} saved={(saved, memoryKey) => {
			if (saved.projectId !== target.projectId) nav.replace({ ...target, projectId: saved.projectId });
			agent.recordSavedMemory(memoryKey);
			query.refresh();
			nav.confirmed("Automation saved");
		}} />;
	if (target.run) return <><RunInspector {...{ target, nav, host }} current={query.verified ? definition : undefined} draftHostId={author.c?.draftGrantHostId} pin={target.run} name={definition?.displayName}
		controls={controlProps ? (detail, current) => (controlProps.regular || saveFailed(detail.run)) && <>
			<AutomationControls key={detail.run.id} {...controlProps} detail={detail} current={current && query.verified} />
			{agent.issue && <p role="alert">{agent.issue}</p>}
			{controlProps.edit && <button className="ghost" onClick={controlProps.edit}>Review automation settings</button>}
		</> : undefined}
		client={inspect} refresh={() => Promise.all([query.refreshIfIdle(), author.catalog.refreshIfIdle()])}
		status={<>{status}<ReadStatus query={author.catalog} name="automation support" client={client} />
			{author.catalog.verified && !detailed && <p>This host doesn’t offer run details.</p>}</>} />{editor}</>;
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
				<small>{join(title && label, row.source && capitalise(row.source), scheduleClock(zone)(row.scheduledFor), zone, detailed && !!row.revision && "v" + row.revision)}</small>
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
			{showContext && <button aria-pressed={!!context} onClick={() => changeTab("Run context")}>Run context</button>}
			{showChecks && <button aria-pressed={!!checks} onClick={() => changeTab("Checks")}>Checks</button>}
			{support?.versions && <button aria-pressed={versions} onClick={() => changeTab("Versions")}>Versions</button>}
		</div>
		<ReadingPane key={context ? "context" : checks ? "checks" : runs ? filter : versions ? "versions" : "overview"}
			scope={context ? { ...scope, form: "automation/context" } : checks ? checkScope : runs ? { ...historyScope, agent: filter } : versions ? versionScope : scope}
			label={context ? "Run context" : checks ? "Checks" : runs ? "Run history" : versions ? "Version history" : event ? "Trigger" : "Schedule"}
			refresh={() => {
				if (overview && canEdit) agent.refresh();
				return Promise.all([retry(), author.sources.refreshIfIdle(), decisions.refreshFromHead(), query.refreshIfIdle(), history.refreshFromHead(), saved.refreshFromHead(), author.catalog.refreshIfIdle()]);
			}}>
			{status}
			{author.catalog.error && !author.catalog.error.unsupported &&
				<ReadStatus query={author.catalog} name="automation support" client={client} />}
			{definition && <section className="schedule-detail">
				{event && (overview || checks) && <EventStatus row={definition} entry={source} client={client} linear={isLinear ? linear : undefined}
					review={isLinear && canEdit && query.verified ? () => author.start(definition) : undefined}
					current={query.verified && author.sources.verified} failed={!!(author.sources.error || query.error)}
					refresh={() => { linear.refresh(); query.refresh(); author.sources.refresh(); }} />}
				{context ? <>
					<ReadStatus query={history} name="run history" client={client} />
					<ScheduleContext receipt={chatSource} item={definition} rows={loaded} limit={support?.author?.checkpointMaxBytes}
						reader={pin => <CurrentFile key={JSON.stringify([client?.scope, definition.id, definition.checkpointGeneration, pin])}
							client={query.verified && author.catalog.verified && support?.files ? client : undefined}
							host={host.label} row={definition} pin={pin} />}
						view={row => detailed && <button className="task-row secondary" disabled={!inspect || !history.verified}
							data-anchor={row.id} onClick={event => {
								const { id, scheduledFor, sessionId, revision } = row;
								nav.open({ ...target, run: { id, scheduledFor, sessionId, revision } }, event.currentTarget);
							}}><History /><span>View run {row.id}<small>{time(row.scheduledFor)}</small></span></button>}
						retry={run => controlProps && <AutomationControls {...controlProps} context checkpointRun={run}
							current={query.verified && history.verified && !history.loading} />}
						reset={controlProps && <AutomationControls {...controlProps} context current={query.verified} />} />
					{older}
					<strong className="schedule-instructions">Next run</strong>
				</> : checks ? <>
					<strong>Recent checks</strong>
					<ReadStatus query={decisions} name="checks" client={client} />
					{decisions.verified && !decisions.value?.rows.length && <p>{isLinear ? "Only recorded additions appear here. Retained labels don’t create checks." : "No events checked yet."}</p>}
					<CheckRows definition={definition} versions={saved.value?.rows} rows={decisions.value?.rows ?? []} target={target} nav={nav} detailed={detailed}
						client={query.verified && decisions.verified && author.catalog.verified ? client : undefined} />
					{pastRules && saved.value?.cursor && <button className="ghost" disabled={!saved.verified || saved.loading}
						onClick={saved.more}>Load older filters</button>}
					{decisions.value?.cursor && <button className="ghost" disabled={!decisions.verified || decisions.loading}
						onClick={decisions.more}><ChevronDown />Load older checks</button>}
				</> : versions ? <>
					<ReadStatus query={saved} name="version history" client={client} />
					{saved.verified && !saved.value?.rows.length && <p>No saved versions available.</p>}
					{!!saved.value?.rows.length && <VersionList entries={author.entries} rows={saved.value.rows} current={definition} host={host.label}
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
					{!event && <section className="next-schedule">
						<span>{definition.archivedAt ? "Archived" : definition.enabled ? <><CalendarClock />Next run</> : <><CirclePause />Paused</>}</span>
						<strong>{definition.enabled ? time(definition.nextRunAt) : "No upcoming runs"}</strong>
						<small>{join(scheduleLabel(definition.rrule), definition.timezone)}</small>
					</section>}
					{definition.archivedAt && <p>No triggers are active. Restore paused to review this automation.</p>}
					{controls && controlProps && <AutomationControls {...controlProps} current={query.verified} />}
					{!event && !controls && standalone && (!definition.enabled || latest?.held) &&
						<p>Earlier held matches stay held on resume. Only future matches can start.</p>}
					{(canEdit || controls && !definition.archivedAt) && agent.issue && <p role="alert">{agent.issue}
						{controlProps && controlProps.edit && <button className="ghost" onClick={controlProps.edit}>Edit definition</button>}</p>}
					{!event && standalone && author.c && !canEdit && <small>Read-only on this phone. The saved settings are unsupported.</small>}
					{listWork && <>
						<ReadStatus query={history} name="run history" client={client} />
						{!!running.length && <div className="schedule-rows">{running.map(runRow)}</div>}
						{!!waiting.length && <button className="task-row secondary schedule-waiting" onClick={() => { choose("Queued"); changeTab("Runs"); }}>
							<History /><span>{waiting.length}{history.value?.cursor ? "+" : ""} waiting</span></button>}
						{!!held.length && <>
							<strong>Held before pause</strong>
							<p>Open each held run to skip or release it before resuming.</p>
							<div className="schedule-rows">{held.map(runRow)}</div>
						</>}
					</>}
					<strong>{listWork && (waiting.length || running.length || latest.held) ? "Last finished" : "Latest run"}</strong>
					{last ? <div className="schedule-rows">{runRow(last)}</div> :
						<p>{listWork ? "No finished runs on loaded pages." : "No runs yet."}</p>}
					{recent?.text?.includes("\n") && <p className="schedule-excerpt">{recent.text.slice(recent.text.indexOf("\n")).trim()}</p>}
					{setup && <p className="schedule-error">{setup}</p>}
					{recent && <Checkouts project={recent.projectId ?? project} rows={recent.repositories} pinned />}
					{last && recent && (!!recent.files?.length || !!recent.sessionId) && <RunLinks row={{ ...last, sessionId: recent.sessionId }} project={recent.projectId ?? project} client={inspect}
						open={nav.open} files={recent.files} openFile={evidence.open} />}
					{listWork && (controls || !finished || !running.length && !!waiting.length) && older}
					{!detailed && latest?.status === "completed" && <small>Completed records only show when the linked session ended.</small>}
					<button className="ghost" onClick={() => changeTab("Runs")}><History />View run history</button>
				</>}
				{!context && <><strong className="schedule-instructions">Agent instructions</strong>
					<div className="schedule-prompt">{definition.prompt}</div></>}
				{canEdit && overview && !event &&
					<SavedBrief source={chatSource} agent={agent} row={definition} client={query.verified ? client : undefined} />}
				{contextProblem && <p role="alert">{contextProblem}</p>}
				{(standalone || definition.target === "worktree") && <small>{disposable}</small>}
				<dl className="review-facts">
					<LaunchFacts row={definition} agent={canEdit ? agent : undefined} />
					{definition.draftGrant && <Fact icon={Layers} name="Work items">{draftPermission(definition.draftGrant, definition.enabled)}</Fact>}
					{standalone || definition.target === "worktree" ? <>
						<Fact icon={Folder} name={standalone ? "No repository" : "Project"}>{standalone ? "New temporary folder" : projectLabel}</Fact>
						<Fact icon={MessageSquare} name={conversation.title} note="Auto Review and Auto Merge off">
							{conversation.detail} {overview && nextConversation(definition, chatSource ?? definition.latestRun)}
							{cleanRun(definition)}
						</Fact>
						{definition.checkpointName && <Fact icon={FileText} name="Saved file">{definition.checkpointName}</Fact>}
						<Fact icon={FileText} name="Tools and artifacts">Available</Fact>
					</> : <Fact icon={Folder} name="Project" note={capitalise(definition.kind)}>{projectLabel}</Fact>}
					{!event && <Fact icon={CalendarClock} name="Schedule" note={definition.timezone}><span className="schedule-prompt">{scheduleLabel(definition.rrule)}</span></Fact>}
				</dl>
			</section>}
		</ReadingPane>
		{evidence.viewer}
		{overview && definition && author.c && (canEdit || canPauseTaskTrigger(definition, author.c)) &&
			<ScheduleState unavailableLinear={unavailableLinear} canEdit={!!canEdit} agent={agent} author={author} row={definition} current={query.verified} held={!!controls && !!held.length}
				refresh={query.refresh} confirmed={nav.confirmed} />}
		{overview && author.draft && !canEdit && <button className="secondary" onClick={() => author.start()}>Continue editing</button>}
		{editor}
		{selected && definition && <RunSheet source={selected.source} row={matching ?? selected.row} host={host} definition={definition}
			client={ready && matching ? client : undefined} changed={ready && !matching} open={nav.open} close={() => select(undefined)} />}
	</>;
}

function HostRuns({ client, project, nav, definitions }: Pick<Context, "client" | "project" | "nav"> & { definitions?: Automation[] }) {
	const scope = { project, form: "automation/feed" };
	const [filter, choose] = useView(scope, "status", "All");
	const query = useAutomationPages(client, scope, hostHistory);
	const rows = query.value?.rows.filter(run => filter === "All" || filter === "Failed" && saveFailed(run) || runResult(run) === filter ||
		filter === "Manual" && run.source === "manual") ?? [];
	const pending = useRef<AbortController | null>(null);
	const [error, report] = useState("");
	useLayoutEffect(() => () => pending.current?.abort(), [client]);
	async function open(automationId: string, source: HTMLButtonElement, run?: AutomationRun) {
		if (!client || !query.verified) return;
		pending.current?.abort();
		const controller = new AbortController();
		pending.current = controller;
		const epoch = client.continuity;
		report("");
		try {
			const { body: { automation } } = await client.read("getAutomation", { automationId }, controller.signal);
			if (client.signal.aborted || controller.signal.aborted || client.continuity !== epoch || !source.isConnected) return;
			if (automation.id !== automationId || !validDefinition(automation)) throw new Error();
			nav.open({ kind: "automation", automationId, projectId: automation.projectId, createdAt: automation.createdAt,
				run: run && { id: run.id, scheduledFor: run.scheduledFor, sessionId: run.sessionId, revision: run.revision } }, source);
		} catch {
			if (!controller.signal.aborted) report("Couldn’t verify the original definition. Refresh and try again.");
		}
	}
	return <ReadingPane key={filter} label="All runs" scope={{ ...scope, agent: filter }} refresh={query.refreshFromHead}>
		<section className="schedule-detail">
			<div className="review-tabs" role="group" aria-label="Run status">
				{["All", "Completed", "Failed", "Manual", "Running", "Starting", "Queued", "Held", "Cancelled", "Skipped"].map(value =>
					<button className="ghost" key={value} aria-pressed={filter === value} onClick={() => choose(value)}>{value}</button>)}
			</div>
			<ReadStatus query={query} name="all runs" client={client} />
			{error && <p role="alert">{error}</p>}
			{query.verified && !rows.length && <p>No matches in loaded runs.</p>}
			<div className="schedule-rows">{rows.map(run => <div key={run.id}>
				<button className="ghost" data-anchor={"owner-" + run.id} onClick={e => open(run.automationId, e.currentTarget)}>{definitions?.find(a => a.id === run.automationId)?.displayName || run.automationId}</button>
				<button className="task-row" data-anchor={run.id} data-created={run.scheduledFor}
					onClick={e => open(run.automationId, e.currentTarget, run)}>
					<ResultIcon result={runResult(run)} /><span><strong>{runResult(run)} · {run.source || "Scheduled"}</strong>
						<small>{run.id} · {scheduleClock("UTC")(run.scheduledFor)} UTC</small></span>{elapsed(run)}
				</button>
			</div>)}</div>
			{query.value?.cursor && <button className="ghost" disabled={!query.verified || query.loading} onClick={query.more}>Load older runs</button>}
		</section>
	</ReadingPane>;
}
