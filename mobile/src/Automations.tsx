import { useLinearPicker } from "../../packages/product-ui/src/LinearPicker";
import { linearSource } from "../../packages/product-ui/src/linear-source";
import { AutomationSources } from "./AutomationLibrary";
import { checkpointActions } from "../../packages/product-ui/src/automation-control";
import { mergeSource } from "../../packages/product-ui/src/automation-merge";
import { openingFor, workflowSource } from "../../packages/product-ui/src/workflow-source";
import { conversationIssue } from "../../packages/product-ui/src/schedule-conversation";
import { draftPermission } from "../../packages/product-ui/src/schedule-drafts";
import { eventDraft, checksPage, completion, knownEventTrigger, sourceFor, supportedTrigger, timer, triggerLabel } from "./automationEvents";
import { CheckRows, EventStatus } from "./AutomationChecks";
import { conversationSummary, setupFailure, workspaceFields } from "../../packages/product-ui/src/schedule-workspace";
import { useLayoutEffect, useState } from "react";
import { Bot, ChevronDown, ChevronRight, FileText, Folder, GitBranch, History, Layers, ListChecks, PencilLine, Radio, Settings2 } from "lucide-react";
import { compactTime, matchesRun, resultLabel, RunFilter, RunRow, SettingRow, StatusLine, triggerIcon } from "./AutomationRows";
import { policyLabel } from "./AutomationVersions";
import { AutomationControls } from "./AutomationControls";
import { bridgeIdentifier, useConversationSource, historyPage, readAutomation, scheduleClock, scheduleLabel, useAutomationPages, useRunResults, versionPage, terminalRun, type Schedule } from "./automationModel";
import { type Automation, type AutomationRun, type EventEntry, type PairedClient } from "./client";
import { useLive } from "./discovery";
import type { Host } from "./hosts";
import type { Navigation } from "./Shell";
import { ScreenHeader } from "./Header";
import { useEvidence } from "./Evidence";
import { ScheduleContext } from "../../packages/product-ui/src/ScheduleContext";
import { changedSelection, checkpointText, pinLabel, saveFailed, type FilePin } from "../../packages/product-ui/src/schedule-file";
import { ReadStatus, RunInspector, RunLinks, RunSheet, runStatus } from "./AutomationRun";
import { useScheduledAgent, type ScheduledAgent } from "./scheduledAgent";
import { VersionList } from "./AutomationVersions";
import { Sheet } from "./Surface";
import { agentName, join } from "./WorkFacts";
import { ReadingPane, useView } from "./Workspace";
import { AutomationEditor, ScheduleState, useAuthoring, useSchedulePreview } from "./AutomationEditor";
import { AgentBrief } from "./ScheduleSettings";
import { canPauseTaskTrigger, editable, newAgent, selectionOf } from "./schedule";
import "./automations.css";

interface Context {
	host: Host; client?: PairedClient; project: string; nav: Navigation;
}

export { AutomationList } from "./AutomationLibrary";

function SavedBrief({ row, agent, client, source, entries }: { entries?: EventEntry[]; source?: AutomationRun; row: Automation; agent: ScheduledAgent; client?: PairedClient }) {
	const [open, show] = useState(false);
	const timed = timer(row.trigger);
	const preview = useSchedulePreview(timed && (open || row.projectId || row.continueConversation) && agent.canPreview ? client : undefined, row.revision, row.timezone,
		{ ...selectionOf(row), ...workspaceFields(row.projectId), count: 1, automationId: row.id }, row.checkpointGeneration);
	const close = () => show(false);
	return <>
		{(row.projectId || row.continueConversation) && preview.error && <p role="alert">{preview.error.body?.message || "Could not verify repository branches."}</p>}
		<button className="ghost" disabled={!client || !agent.valid} onClick={() => show(true)}><FileText />Preview full brief</button>
		{open && (!agent.issue && (!timed || preview.verified && preview.value) ?
			<AgentBrief trigger={row.trigger} entries={entries} draftGrant={row.draftGrant} source={source} schedule={row} project={row.projectId} profile={selectionOf(row)} agent={agent} enabled={row.enabled} prompt={row.prompt} preview={timed ? preview.value : undefined} close={close} /> :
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
	const [viewSource, showSource] = useState(false);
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
	const versions = target.view === "versions";
	const child = !!target.view || !!target.check;
	const setup = !child && tab === "Setup";
	const activity = !child && (tab === "Runs" || tab === "Checks");
	const checks = !!target.check || activity && showChecks && tab === "Checks";
	const runs = activity && !checks;
	const overview = !child && !activity && !setup;
	const showContext = definition?.kind === "worker" && !definition.mode && (standalone || definition.target === "worktree") && (support?.context || !!definition?.checkpointName || !!definition.continueConversation);
	const context = target.view === "context";
	const checkScope = { ...scope, form: "automation-checks" };
	const decisions = useAutomationPages(!target.run && (checks || overview && showChecks) && query.verified ? client : undefined,
		checkScope, (api, signal, cursor) => checksPage(api, signal, cursor, target.automationId));
	const chatSource = useConversationSource(detailed && (setup || context) && !author.visible && !target.run && query.verified ? client : undefined, definition);
	const contextProblem = author.c && definition && conversationIssue(author.c.agents.find(a => a.harness === definition.harness), definition, definition);
	const controllable = (support?.runControls || support?.context) && author.catalog.verified && definition &&
		(timer(definition.trigger) || knownEventTrigger(event)) &&
		Number.isSafeInteger(definition.revision) && definition.revision > 0 && definition.kind === "worker" && !definition.mode &&
		(standalone && !definition.projectId || definition.target === "worktree" && bridgeIdentifier(definition.projectId));
	const controls = controllable && support.runControls;
	const agent = useScheduledAgent((controls || canEdit && (overview || setup) && !target.run) && !author.visible && query.verified ? client : undefined,
		author.c, definition ? selectionOf(definition) : newAgent(""), undefined, definition?.projectId);
	const latest = definition?.latestRun;
	const active = (row: AutomationRun) => row.status === "running" || row.status === "spawning";
	const queued = (row: AutomationRun) => row.status === "pending" && !row.held;
	const inspect = client && query.verified && author.catalog.verified && detailed ? client : undefined;
	// A new result can replace the Overview links during a read. The selected
	// artifact already carries its original session instance and file ID.
	const evidence = useEvidence(scope, client, true);
	const listWork = overview && detailed && !!latest;
	const checkRecovery = overview && !!latest && controllable && support.context && (definition.checkpointName || definition.continueConversation);
	const checkHeld = !!controls && detailed && !definition?.enabled && !!latest && !child;
	const history = useAutomationPages(!target.run && (checkHeld || runs || listWork || checkRecovery || context) && query.verified ? client : undefined,
		historyScope, (api, signal, cursor) => historyPage(api, signal, cursor, target.automationId));
	const versionScope = { ...scope, form: "automation-versions" };
	const pastRules = checks && support?.versions && decisions.value?.rows.some(r =>
		r.revision !== definition?.revision);
	const saved = useAutomationPages(!target.run && (versions && support?.versions || pastRules) && query.verified && author.catalog.verified ? client : undefined,
		versionScope, (api, signal, cursor) => versionPage(api, signal, cursor, target));
	const loaded = history.value?.rows ?? [];
	const recoverable = checkRecovery && history.verified && loaded.some(run => checkpointActions(definition, run).includes("retry-finalization"));
	const work = (listWork || checkHeld) && loaded.length ? loaded : latest ? [latest] : [];
	const running = work.filter(active);
	const held = work.filter(row => row.held);
	const waiting = work.filter(queued);
	const finished = work.find(terminalRun);
	const highlighted = listWork ? [...running, ...(finished ? [finished] : [])] : work;
	const last = listWork ? finished : latest;
	const canRead = !!inspect && !target.run && (overview || runs && history.verified);
	const { summary, retry } = useRunResults(client, target, runs ? loaded : highlighted, canRead);
	const recent = last && detailed ? summary(last) : undefined;
	const launchIssue = last && setupFailure(last, recent?.projectId);
	const pending = canRead && loaded.some(row => !summary(row));
	const result = (row: AutomationRun) => detailed && !summary(row) && (row.status === "failed" || row.status === "completed")
		? (canRead ? "Checking outcome" : "Outcome unavailable") : resultLabel(row, summary(row)?.outcome);
	const filters = detailed ? ["All", "Succeeded", "Failed", "Cancelled", "Outcome unknown", "Skipped", "Running", "Starting", "Queued", "Held"] :
		["All", "Completed", "Failed", "Cancelled", "Skipped", "Running", "Starting", "Queued", "Held"];
	const filter = filters.includes(chosen) || ["Schedule", "Manual", "Retry", "Event"].includes(chosen) ? chosen : "All";
	const rows = loaded.filter(row => matchesRun(row, detailed ? result(row) : row.status === "completed" ? "Completed" : resultLabel(row), filter));
	const current = runs ? rows.find(row => row.id === selected?.row.id) : latest;
	const ready = query.verified && (!runs || history.verified);
	const matching = current && current.id === selected?.row.id && current.sessionId === selected.row.sessionId &&
		current.scheduledFor === selected.row.scheduledFor ? current : undefined;
	const older = history.value?.cursor && <button className="ghost" disabled={!history.verified || history.loading} onClick={history.more}>
		<ChevronDown />Load older runs</button>;
	const status = <ReadStatus query={query} name="automation" client={client} />;
	const controlProps = controllable && definition && { caps: author.c, regular: support.runControls, detailed, contextSupport: support.context, client, row: definition, target, nav, agent, host: host.label,
		sourceUnavailable: unavailableLinear || !!event && !supportedTrigger(event, author.entries),
		edit: canEdit ? () => author.start(definition, undefined, "Agent") : undefined };
	const editor = author.visible && <AutomationEditor author={author} draft={author.visible} host={host.label} row={definition}
		reset={controlProps && <AutomationControls {...controlProps} context current={query.verified} />}
		current={query.verified} refresh={query.refresh} saved={(saved, memoryKey) => {
			if (saved.projectId !== target.projectId) nav.replace({ ...target, projectId: saved.projectId });
			agent.recordSavedMemory(memoryKey);
			query.refresh();
			nav.confirmed("Automation saved");
		}} />;
	if (target.run) return <><RunInspector {...{ target, nav, host }} current={query.verified ? definition : undefined} draftHostId={author.c?.draftGrantHostId} pin={target.run} name={definition?.displayName} edit={controlProps ? controlProps.edit : undefined}
		controls={controlProps ? (detail, current) => (controlProps.regular || saveFailed(detail.run)) && <>
			<AutomationControls key={detail.run.id} {...controlProps} detail={detail} current={current && query.verified} />
			{agent.issue && detail.run.status === "failed" && <p role="alert">{agent.issue}</p>}
		</> : undefined}
		client={inspect} refresh={() => Promise.all([query.refreshIfIdle(), author.catalog.refreshIfIdle()])}
		status={<>{status}<ReadStatus query={author.catalog} name="automation support" client={client} />
			{author.catalog.verified && !detailed && <p>This host doesn’t offer run details.</p>}</>} />{editor}</>;
	const runTime = compactTime();
	function runRow(row: AutomationRun) {
		const { id, scheduledFor, sessionId, revision } = row;
		const title = detailed && summary(row)?.text?.split("\n")[0] || row.errorMessage?.split("\n")[0];
		return <RunRow key={id} row={row} time={runTime} result={detailed ? result(row) : runStatus(row)} missing={detailed && summary(row)?.missing}
			title={title || (row.held ? "Held before pause" : undefined)} open={source => {
				if (detailed) nav.open({ ...target, run: { id, scheduledFor, sessionId, revision } }, source);
				else select({ row, source });
			}} />;
	}
	const edit = (section?: Parameters<typeof author.start>[2]) => author.start(definition, undefined, section);
	const subpage = (view: Schedule["view"]) => (source: HTMLButtonElement) => nav.open({ ...target, view }, source);
	const openSource = () => showSource(true);
	const display = definition?.displayName ?? "Automation";
	const title = context ? "Run context" : versions ? "Versions" : target.check ? "Event check" : display;
	const activityButtons = activity && showChecks && <div className="automation-segments" role="group" aria-label="Activity type">
		<button aria-pressed={runs} onClick={() => changeTab("Runs")}>Runs</button>
		<button aria-pressed={checks} onClick={() => changeTab("Checks")}>Checks</button>
	</div>;
	const issue = (canEdit || controls && !definition?.archivedAt) && agent.issue;
	const allRuns = () => { choose("All"); changeTab("Runs"); };
	const firstCheck = decisions.value?.rows[0];
	const key = context ? "context" : target.check ? "check" : checks ? "checks" : runs ? filter : versions ? "versions" : setup ? "setup" : "overview";
	return <>
		<ScreenHeader title={title} notice={join(host.label, child ? display : projectLabel)} />
		{!child && <div className="tabs automation-tabs" role="group" aria-label="Automation view">
			<button aria-pressed={overview} onClick={() => changeTab("Overview")}>Overview</button>
			<button aria-pressed={activity} onClick={() => changeTab(activity && checks ? "Checks" : "Runs")}>Activity</button>
			<button aria-pressed={setup} onClick={() => changeTab("Setup")}>Setup</button>
		</div>}
		<ReadingPane key={key}
			scope={context ? { ...scope, form: "automation/context" } : target.check ? { ...checkScope, agent: String(target.check.sequence) } :
				checks ? checkScope : runs ? { ...historyScope, agent: filter } : versions ? versionScope : setup ? { ...scope, form: "automation/setup" } : scope}
			label={child ? title : checks ? "Checks" : runs ? "Run history" : setup ? "Automation setup" : event ? "Trigger" : "Schedule"}
			refresh={() => {
				if ((overview || setup) && canEdit) agent.refresh();
				return Promise.all([retry(), author.sources.refreshIfIdle(), decisions.refreshFromHead(), query.refreshIfIdle(), history.refreshFromHead(), saved.refreshFromHead(), author.catalog.refreshIfIdle()]);
			}}>
			{status}
			{author.catalog.error && !author.catalog.error.unsupported &&
				<ReadStatus query={author.catalog} name="automation support" client={client} />}
			{definition && <section className={"schedule-detail" + (activity ? " schedule-list" : "")}>
				{activityButtons}
				{!child && author.c && (canEdit || canPauseTaskTrigger(definition, author.c)) &&
					<ScheduleState shortcut={overview} unavailableLinear={unavailableLinear} canEdit={!!canEdit} agent={agent} author={author} row={definition}
						current={query.verified} held={!!controls && (!!held.length || checkHeld && !history.verified)} refresh={query.refresh} confirmed={nav.confirmed} />}
				{event && (overview || checks && !target.check) && <EventStatus row={definition} entry={source} client={client} linear={isLinear ? linear : undefined}
					checks={checks} openSource={openSource} review={isLinear && canEdit && query.verified ? () => edit("Trigger") : undefined}
					current={query.verified && author.sources.verified} failed={!!(author.sources.error || query.error)}
					refresh={() => { linear.refresh(); query.refresh(); author.sources.refresh(); }} />}
				{context ? <>
					<ReadStatus query={history} name="run history" client={client} />
					<ScheduleContext recoveryFirst receipt={chatSource} item={definition} rows={loaded} limit={support?.author?.checkpointMaxBytes}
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
					<div className="schedule-rows">
						<SettingRow icon={History} title={conversation.title} note={conversation.detail} />
						<SettingRow icon={Layers} title="AO memories" note={definition.useMemories ? definition.memoryScope === "host" ? "Host memories" : "Project memories" : "Off"} />
						<SettingRow icon={Folder} title="Workspace" note={projectLabel} />
					</div>
					{contextProblem && <p role="alert">{contextProblem}</p>}
					{canEdit && <button className="secondary" onClick={() => edit("Run context")}>Edit context</button>}
				</> : checks ? <>
					<ReadStatus query={decisions} name="checks" client={client} />
					{decisions.verified && !target.check && !decisions.value?.rows.length && <p>{isLinear ? "Only recorded additions appear here. Retained labels don’t create checks." : "No events checked yet."}</p>}
					<CheckRows definition={definition} versions={saved.value?.rows} rows={decisions.value?.rows ?? []} target={target} nav={nav} detailed={detailed}
						client={query.verified && decisions.verified && author.catalog.verified ? client : undefined} />
					{!target.check && event && <details className="automation-expand"><summary>Current rule</summary>
						<p>{triggerLabel(event, client, author.entries)}</p></details>}
					{pastRules && saved.value?.cursor && <button className="ghost" disabled={!saved.verified || saved.loading}
						onClick={saved.more}>Load older filters</button>}
					{decisions.value?.cursor && <button className="ghost" disabled={!decisions.verified || decisions.loading}
						onClick={decisions.more}><ChevronDown />Load older checks</button>}
				</> : versions ? <>
					{support?.versions ? <ReadStatus query={saved} name="version history" client={client} /> : <p>Versions unavailable on this host.</p>}
					{saved.verified && !saved.value?.rows.length && <p>No saved versions available.</p>}
					{!!saved.value?.rows.length && <VersionList entries={author.entries} rows={saved.value.rows} current={definition} host={host.label}
						more={saved.value.cursor ? saved.more : undefined} disabled={!saved.verified || !!saved.loading} />}
				</> : runs ? <>
					<RunFilter value={filter} choose={choose} options={filters} />
					<ReadStatus query={history} name="run history" client={client} />
					{detailed && loaded.some(row => summary(row)?.missing) &&
						<button className="ghost" disabled={!inspect} onClick={retry}>Retry missing evidence</button>}
					{history.verified && pending && <small role="status">Checking run outcomes…</small>}
					{history.verified && (!detailed || canRead) && !pending && !rows.length && <p role="status">{history.value?.cursor ? "No matches on loaded pages." :
						filter === "All" ? "No runs yet." : "No matching runs."}</p>}
					{!!rows.length && <div className="schedule-rows">{rows.map(runRow)}</div>}
					{older}
				</> : setup ? <>
					<div className="automation-line"><strong>Instructions</strong>
						{canEdit && <SavedBrief entries={author.entries} source={chatSource} agent={agent} row={definition} client={query.verified ? client : undefined} />}
					</div>
					<div className="schedule-prompt">{definition.prompt}</div>
					<strong>Run settings</strong>
					<div className="schedule-rows">
						<SettingRow icon={triggerIcon(event?.source)} title="Trigger" action={canEdit ? () => edit("Trigger") : undefined}
							note={event ? triggerLabel(event, client, author.entries) : join(scheduleLabel(definition.rrule), definition.timezone)} />
						<SettingRow icon={Folder} title="Workspace" action={canEdit ? () => edit("Workspace") : undefined}
							note={join(projectLabel, standalone ? "Temporary folder" : definition.target === "worktree" ? "Private checkout" : definition.kind)} />
						<SettingRow icon={Bot} title="Agent & permissions" action={canEdit ? () => edit("Agent") : undefined}
							note={join(definition.harness && agentName(definition.harness), definition.accountId, definition.model, definition.effort, policyLabel(definition),
								definition.useMemories ? (definition.memoryScope || "AO") + " memories" : "Memories off")} />
						{showContext && <SettingRow icon={History} title="Run context" anchor="context" action={subpage("context")}
							note={join(conversation.title, definition.checkpointName)} />}
						{(definition.draftGrant || author.c?.draftGrantHostId) && <SettingRow icon={Layers} title="Work items"
							action={canEdit ? () => edit("Work items") : undefined} note={draftPermission(definition.draftGrant, definition.enabled)} />}
					</div>
					{(support?.versions || event) && <><strong>History</strong>
						<div className="schedule-rows">
							{support?.versions && <SettingRow icon={GitBranch} title="Version history" anchor="versions" action={subpage("versions")} note={"Current version · v" + definition.revision} />}
							{event && <SettingRow icon={Radio} title="Event source" action={openSource} note={source?.source.resource || event.scope} />}
						</div>
					</>}
					{contextProblem && <p role="alert">{contextProblem}</p>}
				</> : <>
					{!event && <section className="automation-heading">
						<div className="automation-line">
							<StatusLine result={definition.archivedAt ? "Archived" : definition.enabled ? "Active" : "Paused"} />
							{!!definition.revision && <small>v{definition.revision}</small>}
						</div>
						<strong>{definition.enabled ? "Next · " + compactTime(definition.timezone)(definition.nextRunAt) : "No upcoming runs"}</strong>
						<small>{join(scheduleLabel(definition.rrule), definition.timezone)}</small>
					</section>}
					{definition.archivedAt && <p>No triggers are active. Restore paused to review this automation.</p>}
					{!event && !controls && standalone && (!definition.enabled || latest?.held) &&
						<p>Earlier held matches stay held on resume. Only future matches can start.</p>}
					{!event && standalone && author.c && !canEdit && <small>Read-only on this phone. The saved settings are unsupported.</small>}
					{(listWork || checkRecovery) && <ReadStatus query={history} name="run history" client={client} />}
					{!!held.length && listWork && <div className="automation-warning">
						<strong>{held.length} held {held.length === 1 ? "run" : "runs"}</strong><p>Release or skip each held run before resuming.</p>
						<div className="schedule-rows">{held.map(runRow)}</div>
					</div>}
					{showChecks && !definition.archivedAt && <div className="schedule-rows">
						<SettingRow icon={ListChecks} title="Latest check" action={() => changeTab("Checks")}
							note={firstCheck ? join(firstCheck.reason === "matched" ? "Matched" : "Skipped", time(firstCheck.checkedAt)) :
								decisions.verified ? "No events checked yet" : "View checks"} />
					</div>}
					{listWork && (!!running.length || !!waiting.length) && <>
						<strong>In progress</strong>
						<div className="schedule-rows">
							{running.slice(0, 1).map(runRow)}
							{running.length > 1 && <SettingRow icon={History} title={running.length - 1 + " more in progress"} action={allRuns} />}
							{!!waiting.length && <SettingRow icon={History} title={waiting.length + (history.value?.cursor ? "+" : "") + " waiting"}
								action={() => { choose("Queued"); changeTab("Runs"); }} />}
						</div>
					</>}
					{recoverable && <div className="automation-warning"><strong>Work finished · Save failed</strong>
						<SettingRow icon={History} title="Review save" action={subpage("context")} note="Recover context without repeating the run." /></div>}
					<div className="automation-line"><strong>{listWork ? "Last finished" : "Latest run"}</strong>
						<button className="ghost" onClick={allRuns}><History />All activity</button></div>
					{last ? <div className="schedule-rows">{runRow(last)}</div> :
						<p>{listWork ? "No finished runs on loaded pages." : "No runs yet."}</p>}
					{launchIssue && <p className="schedule-error">{launchIssue}</p>}
					{last && recent && !!recent.files?.length && <RunLinks row={{ ...last, sessionId: recent.sessionId }} project={recent.projectId ?? project} client={inspect}
						open={nav.open} files={recent.files} openFile={evidence.open} reportsOnly />}
					{listWork && (controls || !finished || !running.length && !!waiting.length) && older}
					{!detailed && latest?.status === "completed" && <small>Completed records only show when the linked session ended.</small>}
					<strong>Instructions</strong>
					<div className="schedule-prompt schedule-excerpt">{definition.prompt}</div>
					<button className="ghost" onClick={() => changeTab("Setup")}><Settings2 />View setup</button>
				</>}
				{(setup || overview) && issue && <p role="alert">{issue}</p>}
			</section>}
		</ReadingPane>
		{viewSource && event && <AutomationSources {...{ host, project, client, nav, author }} only={event} dismiss={() => showSource(false)} />}
		{evidence.viewer}
		{!child && definition && <div className="automation-footer">
			{(setup || overview) && (canEdit || author.draft) && <button className={overview && controls ? "secondary" : undefined}
				disabled={!author.draft && !query.verified} onClick={() => edit()}><PencilLine />{author.draft ? "Continue editing" : setup ? "Edit automation" : "Edit"}</button>}
			{controls && controlProps && <AutomationControls {...controlProps} menuOnly={!overview} current={query.verified} />}
		</div>}
		{editor}
		{selected && definition && <RunSheet source={selected.source} row={matching ?? selected.row} host={host} definition={definition}
			client={ready && matching ? client : undefined} changed={ready && !matching} open={nav.open} close={() => select(undefined)} />}
	</>;
}
