import { Fragment, useLayoutEffect, useRef, useState } from "react";
import { Archive, CalendarClock, ChevronDown, ChevronRight, CirclePause, Folder, ListFilter, PencilLine, Plus, RefreshCw, Search } from "lucide-react";
import { EventSources } from "../../packages/product-ui/src/EventSources";
import { AutomationEditor, useAuthoring } from "./AutomationEditor";
import { sourceFor, supportedTrigger, timer, triggerLabel, triggerSummary } from "./automationEvents";
import { bridgeIdentifier, definitions, hostHistory, validDefinition, scheduleLabel, useAutomationPages, useRunResults } from "./automationModel";
import { compactTime, matchesRun, resolveRunFilter, resultLabel, RunFilter, RunRow, SettingRow, StatusLine, triggerIcon } from "./AutomationRows";
import { ReadStatus } from "./AutomationRun";
import type { Automation, AutomationRun, PairedClient } from "./client";
import type { Navigation } from "./Shell";
import type { Host } from "./hosts";
import { ScreenHeader } from "./Header";
import { Choice } from "./Choice";
import { modes } from "./schedule";
import { Sheet } from "./Surface";
import { join } from "./WorkFacts";
import { ReadingPane, useView } from "./Workspace";

interface Context {
	host: Host; client?: PairedClient; project: string; nav: Navigation;
}

export function AutomationSources({ host, client, project, nav, author, only, dismiss, reconnect }: Context & {
	author: ReturnType<typeof useAuthoring>; only?: Automation["trigger"]; dismiss?: () => void; reconnect?: () => void;
}) {
	const scope = { project, form: "Automations", version: "sources/list" };
	const [selected, select] = useState("");
	const selectedKey = only ? only.source + "@" + only.scope : selected;
	const close = () => { select(""); dismiss?.(); };
	const query = useAutomationPages(client, scope, definitions);
	const { ready, sources } = author;
	const { value: entries, verified } = sources;
	const refresh = () => { sources.refresh(); query.refreshFromHead(); };
	const page = <>
		<ReadStatus query={sources} client={client} name="event sources" reconnect={reconnect} />
		<ReadStatus query={query} client={client} name="automations" />
		{query.value?.cursor && <button className="ghost" disabled={!query.verified || query.loading} onClick={query.more}>Load more consumers</button>}
	</>;
	const chosen = only?.source && sourceFor(entries, only.scope, only.source);
	if (only && !chosen) return <Sheet title="Event source" close={close}>{page}
		<p>Source unavailable. Check the connection on the host.</p><button onClick={refresh}>Refresh</button></Sheet>;
	const content = <div className="schedule-rows">{entries && <EventSources owner={client} key={JSON.stringify([client?.scope, client?.continuity])}
		entries={chosen ? [chosen] : entries} single={!!only} items={query.value?.rows ?? []} refresh={refresh}
		current={verified && query.verified && !query.value?.cursor && ready}
		present={(source, name, status, detail) => {
			const key = source.id + "@" + source.scope;
			const selected = selectedKey === key;
			return <>
				{!only && <SettingRow anchor={key} icon={triggerIcon(source.id)} title={name}
					note={<StatusLine result={status} />} action={() => select(key)} />}
				{selected && <Sheet back title={name} subtitle={host.label} close={close}
					actions={<button className="secondary" disabled={!client} onClick={refresh}><RefreshCw />Refresh</button>}>
					{page}
					{detail}
					<details className="automation-expand"><summary>Source details</summary>{source.id} · {source.scope}</details>
				</Sheet>}
			</>;
		}}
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
			onClick={e => { close(); nav.open({ kind: "automation", automationId: item.id, projectId: item.projectId, createdAt: item.createdAt }, e.currentTarget); }}>
			<span>{item.displayName}<small>{item.enabled ? "Active" : "Paused"}</small></span><ChevronRight /></button>}
		button={(label, click, disabled) => <button className="ghost" disabled={disabled} onClick={click}>{label}</button>}
		confirm={(description, cancel, proceed, disabled) => <Sheet title="Resume from now?" subtitle={host.label} close={cancel}
			actions={<><button className="secondary" onClick={cancel}>Cancel</button><button disabled={disabled} onClick={proceed}>Resume from now</button></>}>
			<p>{description}</p></Sheet>} />}</div>;
	if (only) return content;
	return <>
		<ScreenHeader title="Automations" notice={host.label} action={{ label: "Refresh connections", icon: <RefreshCw />, run: refresh, disabled: !client }} />
		<ReadingPane scope={scope} label="Event sources" refresh={refresh}>
			<section className="schedules event-sources">
				<h3>Event sources</h3>
				{page}
				{content}
				<p>Open a connection to see which automations use it. The host checks these read-only sources periodically.</p>
				<details className="automation-expand"><summary>How checks work</summary>
					A delayed check can recover on its own. A coverage gap means earlier events may be missing. Resuming from now won’t replay them.
				</details>
			</section>
		</ReadingPane>
	</>;
}

export function AutomationList({ project, host, client, names, nav, reconnect }: Context & { names: Map<string, string>; reconnect: () => void }) {
	const scope = { project, form: "Automations" };
	const [filter, choose] = useView(scope, "project", "*");
	const [search, find] = useView(scope, "search", "");
	const [state, setState] = useView(scope, "state", "All states");
	const [section, switchTo] = useView(scope, "libraryTab", "Library");
	const author = useAuthoring(client, undefined, true);
	const support = author.catalog.value;
	const feed = support?.runControls && section === "Runs";
	const sources = section === "Sources";
	const archived = !!support?.runControls && state === "Archived";
	const activeState = state === "Archived" && !archived ? "All states" : state;
	const list = { ...scope, version: feed ? "*" : archived ? "archive/list" : filter };
	// General Chat and long project IDs are filtered over host-wide pages.
	const query = useAutomationPages(sources ? undefined : client, list, (api, signal, cursor) =>
		definitions(api, signal, cursor, !feed && !archived && bridgeIdentifier(filter) ? filter : undefined, !feed && archived));
	const projects = Array.from(names, ([id, name]): [string, string] => [id, id ? name : "No repository"]);
	const create = author.c && modes(author.c).length > 0;
	const term = search.trim().toLowerCase();
	const projectName = (row: Automation) => row.target === "standalone" ? "No repository" : names.get(row.projectId) ?? row.projectId;
	const label = (row: Automation) => timer(row.trigger) ? scheduleLabel(row.rrule) : triggerSummary(row.trigger, names, client, author.entries);
	const rows = query.value?.rows.filter(row => (filter === "*" || row.projectId === filter) &&
		(activeState === "All states" || archived || row.enabled === (activeState === "Active")) &&
		(!term || [row.displayName, label(row), projectName(row), row.trigger?.scope, triggerLabel(row.trigger, client, author.entries)].some(v => v?.toLowerCase().includes(term)))) ?? [];
	const filtered = filter !== "*" || !!term || activeState === "Paused" || activeState === "Active";
	const clear = () => { choose("*"); find(""); setState("All states"); };
	const sections = ["Library"];
	if (support?.runControls) sections.push("Runs");
	if (author.sources.value || sources) sections.push("Sources");
	const tabs = sections.length > 1 && <div className="tabs automation-tabs" role="group" aria-label="Automation library">
		{sections.map(value => <button key={value} aria-pressed={(feed || sources ? section : "Library") === value}
			onClick={() => switchTo(value)}>{value}</button>)}
	</div>;
	const { summary, retry } = useRunResults(client, undefined, rows.flatMap(({ latestRun: r, id }) =>
		r && (r.status === "completed" || r.status === "failed") ? [{ ...r, automationId: id }] : []),
		!!support?.runDetail && !feed && !sources && !archived && nav.listVisible && !author.visible && query.verified && author.catalog.verified);
	if (sources) return <>{tabs}<AutomationSources {...{ host, client, project, nav, author, reconnect }} /></>;
	if (feed) return <>{tabs}<HostRuns {...{ host, client, project, nav }} detailed={!!support?.runDetail} definitions={query.value?.rows} /></>;
	const start = () => author.start(undefined, filter);
	const shortTime = compactTime();
	function render(row: Automation) {
		const event = !timer(row.trigger);
		const description = label(row);
		const Icon = archived ? Archive : !row.enabled ? CirclePause : triggerIcon(row.trigger?.source);
		const selected = nav.automation;
		const run = row.latestRun;
		const source = event ? sourceFor(author.entries, row.trigger?.scope, row.trigger?.source) : undefined;
		const issue = event && row.enabled && author.entries && (source?.health.resyncRequired ? "Coverage gap" :
			!supportedTrigger(row.trigger, author.entries) ? "Source unavailable" : source?.health.failure ? "Poll failed" : undefined);
		const result = archived ? "Archived" : issue || (run ? resultLabel(run, summary({ ...run, automationId: row.id })?.outcome) : row.enabled ? "No runs yet" : "Paused");
		const note = archived ? undefined : issue ? "Review source" : run?.held ? "Review to resume" : run && shortTime(run.scheduledFor);
		return <button className="task-row" key={row.id} data-anchor={row.id} data-created={row.createdAt}
			aria-pressed={selected?.automationId === row.id && selected.createdAt === row.createdAt}
			onClick={e => nav.select({ kind: "automation", automationId: row.id, projectId: row.projectId, createdAt: row.createdAt }, e.currentTarget)}>
			<Icon className={row.enabled ? "automation-icon active" : "automation-icon"} />
			<span><strong>{row.displayName}</strong>
				<small className="automation-description">{join(description === row.rrule ? "Custom schedule" : description, !event && filter === "*" && projectName(row))}</small>
				<StatusLine result={result} note={note} />
			</span><ChevronRight />
		</button>;
	}
	return <>
		<ScreenHeader title="Automations" notice={host.label}
			action={create || author.draft ? { label: author.draft ? "Continue automation draft" : "New automation", icon: <Plus />, run: start } : undefined}
			search={{ scope, label: "Find automations", exclusive: true, value: search, change: find }} />
		{tabs}
		{term && <button className="ghost clear" aria-label="Clear search filter" onClick={() => find("")}><Search /><span>{search}</span> ×</button>}
		<ReadingPane key={JSON.stringify([list.version, search, activeState, filter])} scope={{ ...list, agent: JSON.stringify([search, activeState, filter]) }}
			label="Automation list" refresh={() => { retry(); author.sources.refreshIfIdle(); return query.refreshFromHead(); }}>
			<section className="schedules">
				{author.draft && <div className="schedule-rows"><SettingRow icon={PencilLine} title="Continue draft"
					note={author.title || "New automation"} action={start} /></div>}
				<div className="automation-filters">
					<div><Folder /><Choice label="Project" caption="" value={filter} change={choose} rows={[["*", "All projects"], ...projects]} /><ChevronDown /></div>
					<div><ListFilter /><Choice label="State" caption="" value={activeState} change={setState}
						rows={["All states", "Active", "Paused", ...(support?.runControls ? ["Archived"] : [])].map(key => [key, key])} /><ChevronDown /></div>
				</div>
				{author.c && !create && <p className="hint">This host has no supported schedule options.</p>}
				<ReadStatus query={query} name="automations" client={client} reconnect={reconnect} />
				{query.verified && !rows.length && <div className="schedule-empty" role="status">
					{filtered ? <Search /> : <CalendarClock />}
					<strong>{query.value?.cursor ? "No matches on loaded pages" : filtered ? "No matches" : archived ? "No archived automations" : "No automations yet"}</strong>
					{filtered || archived ? <button onClick={clear}>Clear filters</button> : <>
						<p>Give an agent instructions to follow on a schedule or when an event occurs.</p>
						{create && <button onClick={start}><Plus />{author.draft ? "Continue draft" : "Create an automation"}</button>}
					</>}
				</div>}
				{[true, false].map(enabled => {
					const group = rows.filter(row => row.enabled === enabled);
					return !!group.length && <Fragment key={String(enabled)}>
						<h3>{archived ? "Archived" : enabled ? "Active" : "Paused"} <small>{group.length}</small></h3>
						<div className="schedule-rows">{group.map(render)}</div>
					</Fragment>;
				})}
				{query.value?.cursor && <button className="ghost" disabled={!query.verified || query.loading} onClick={query.more}>
					<ChevronDown />Load more automations</button>}
			</section>
		</ReadingPane>
		{author.visible && <AutomationEditor author={author} draft={author.visible} host={host.label} current={query.verified}
			refresh={query.refresh} saved={row => {
				clear();
				query.refresh();
				nav.open({ kind: "automation", automationId: row.id, projectId: row.projectId, createdAt: row.createdAt });
				nav.confirmed("Automation saved");
			}} />}
	</>;
}

function HostRuns({ host, client, project, nav, definitions, detailed }: Context & { detailed: boolean; definitions?: Automation[] }) {
	const scope = { project, form: "automation/feed" };
	const [chosen, choose] = useView(scope, "status", "All");
	const filters = ["All", ...(detailed ? ["Succeeded"] : []), "Failed", "Running", "Starting", "Queued", "Held", "Cancelled", "Skipped", "Outcome unknown"];
	const filter = resolveRunFilter(chosen, filters);
	const query = useAutomationPages(client, scope, hostHistory);
	const loaded = query.value?.rows ?? [];
	const readOutcomes = !!client && detailed && query.verified && nav.listVisible;
	const { summary, retry } = useRunResults(client, undefined, loaded, readOutcomes);
	const result = (run: AutomationRun) => resultLabel(run, summary(run)?.outcome);
	const rows = loaded.filter(run => matchesRun(run, result(run), filter));
	const checking = readOutcomes && loaded.some(run => !summary(run));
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
	const refresh = () => { retry(); return query.refreshFromHead(); };
	const names = new Map(definitions?.map(a => [a.id, a.displayName]));
	const time = compactTime();
	return <>
		<ScreenHeader title="Automations" notice={host.label} action={{ label: "Refresh runs", icon: <RefreshCw />, run: refresh, disabled: !client }} />
		<ReadingPane key={filter} label="All runs" scope={{ ...scope, agent: filter }} refresh={refresh}>
			<section className="schedules">
				<RunFilter value={filter} choose={choose} options={filters} />
				<ReadStatus query={query} name="all runs" client={client} />
				{error && <p role="alert">{error}</p>}
				{checking && <small role="status">Checking run outcomes…</small>}
				{query.verified && !checking && !rows.length && <p>No matches in loaded runs.</p>}
				<div className="schedule-rows">{rows.map(run => <RunRow key={run.id} row={run} time={time} result={result(run)}
					missing={summary(run)?.missing} title={summary(run)?.name || names.get(run.automationId) || run.automationId}
					open={source => open(run.automationId, source, detailed ? run : undefined)} />)}</div>
				{query.value?.cursor && <button className="ghost" disabled={!query.verified || query.loading} onClick={query.more}>Load older runs</button>}
			</section>
		</ReadingPane>
	</>;
}
