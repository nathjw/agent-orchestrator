import { openingFor, workflowSource } from "../../packages/product-ui/src/workflow-source";
import { cleanRun, compactHelp, conversationPolicy, conversationSupport, type ConversationProblem, memoryHistory, nextConversation, type Conversation } from "../../packages/product-ui/src/schedule-conversation";
import { DraftSettings, type useDraftAccess } from "./AutomationDrafts";
import { draftMode, draftPermission } from "../../packages/product-ui/src/schedule-drafts";
import { fileIssue, filePolicy, nextFile, reportsPolicy, supportsFile, unsupportedFile } from "../../packages/product-ui/src/schedule-file";
import { SettingSwitch } from "./SettingSwitch";
import { triggerIcon } from "./AutomationRows";
import { TriggerSettings, type TriggerOptions } from "./TriggerSettings";
import { completion, eventName, scopeName, triggerLabel } from "./automationEvents";
import { conversationSummary, disposable, projectChoices, repositoryLabel, validRepositories, type Repository } from "../../packages/product-ui/src/schedule-workspace";
import { useMemo } from "react";
import { CalendarClock, Clock, FolderGit2, History } from "lucide-react";
import type { EventEntry, Automation, AutomationRun, AutomationCapabilities, AutomationPreview, ScheduleSelection } from "./client";
import { Choice, ProviderFields } from "./WorkFields";
import { LaunchApproval } from "./LaunchApproval";
import { MemorySwitch } from "./LaunchMemories";
import type { ScheduledAgent } from "./scheduledAgent";
import { LaunchFacts } from "./AutomationVersions";
import { agentName, join } from "./WorkFacts";
import { scheduleClock, scheduleLabel } from "./automationModel";
import { activeEvent, days, modes, ruleText, unknownPendingGrant, type Repeat, type ScheduleDraft, type Timing } from "./schedule";
import type { SettingSection } from "./BriefEditor";
import { Sheet } from "./Surface";
import { ReadState } from "./Status";

const unique = (values: string[]) => [...new Set(values)];
const dayNames = ["Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"];

function AgentSettings({ draft, agent, change, refresh, schedule }: Settings) {
	const p = draft.profile;
	const { harness, accountId, model, effort } = p;
	const { agents, options, current, policy, memory, issue } = agent;
	const update = (profile: ScheduleSelection, resolved = draft.resolved) => change({ ...draft, profile, resolved });
	const rows = agents.map(a => [a.id, a.label || agentName(a.id)] as [string, string, boolean?]);
	const installed = agents.some(a => a.id === harness);
	if (!installed) rows.unshift([harness, harness ? agent.name + " · Unavailable" : "Choose an agent", true]);
	return <>
		<Choice label="Agent" value={harness} rows={rows}
			change={worker => {
				const profile = agent.choose(worker);
				if (worker === schedule?.harness) profile.accountId = schedule.accountId ?? "";
				change({ ...draft, profile, resolved: undefined });
			}} />
		{installed && <>
			<ProviderFields settings={{ account: accountId, model, effort }} options={options} supportedEffortOnly
				defaultModel={options?.models.find(m => m.id === options.defaultModel)?.label || options?.defaultModel}
				defaultEffort={!model ? options?.defaultEffort : undefined}
				showAccount={harness === "codex" || harness === "claude-code" || !!accountId} model={current?.selected}
				patch={patch => {
					const profile = { ...p, accountId: patch.account ?? accountId, model: patch.model ?? model, effort: patch.effort ?? effort };
					const resolved = profile.accountId === accountId ? agent.resolveModel(profile) : undefined;
					change({ ...draft, profile, resolved });
				}} />
			{!accountId && <small>Use the signed-in {agent.name} account on this host.</small>}
			<LaunchApproval scheduled policy={policy} recipient="Future runs" model={join(current?.login?.email || accountId, agent.modelLabel)}
				available={!!options} refresh={refresh} change={pick => update({ ...p, approvalMode: pick?.mode ?? "" })} />
			<MemorySwitch choice={memory} enabled={p.useMemories}
				change={enabled => update({ ...p, useMemories: enabled, memoryScope: enabled ? agent.memoryScope! : "" })} />
			{memory.key ? <small>Runs can use {memory.note}.</small> :
				agent.unconfigured && <small>Set a memory folder in host settings or run with memories off.</small>}
		</>}
		{issue && <p role="alert">{issue}</p>}
		{agent.changed && current && <button className="secondary" onClick={() => update(p, current.resolved)}>Use these defaults</button>}
		<button className="ghost" onClick={refresh}>Refresh settings</button>
	</>;
}

export function timingLabel(t: Timing) {
	if (t.repeat === "Interval") return "Every " + t.minutes + " min";
	if (t.repeat === "Cron") return "Cron · " + t.cron;
	const text = ruleText(t);
	const label = scheduleLabel(text);
	if (label !== text) return label;
	return t.repeat === "Selected days" ? join(t.days.join(", ") || "Select days", t.time) : t.repeat;
}

function ScheduleSettings({ c, draft, change, preview, issue, retry }: Settings) {
	const t = draft.timing;
	const zones = useMemo(() => unique(["UTC", Intl.DateTimeFormat().resolvedOptions().timeZone,
		...(Intl.supportedValuesOf?.("timeZone") ?? [])]), []);
	const update = (values: Partial<Timing>) => change({ ...draft, timing: { ...t, ...values } });
	const time = scheduleClock(t.timezone);
	const every = /^\*\/(\d+)\s+\*\s+\*\s+\*\s+\*$/.exec(t.cron.trim());
	return <>
		<Choice label="Repeat" value={t.repeat} rows={modes(c).map(key => [key, key === "Interval" ? "Every … minutes" : key])}
			change={value => update({ repeat: value as Repeat,
				...(value === "RRULE" && { rule: preview?.rrule ?? (t.repeat === "Cron" ? t.rule : ruleText(t)) }) })} />
		{t.repeat === "Selected days" && <div className="automation-days" role="group" aria-label="Days">
			{days.map((day, i) => <button key={day} className="ghost" aria-label={dayNames[i]} aria-pressed={t.days.includes(day)}
				onClick={() => update({ days: days.filter(d => d === day ? !t.days.includes(d) : t.days.includes(d)) })}>
				{dayNames[i].slice(0, 2)}</button>)}
		</div>}
		{t.repeat === "Interval" ? <>
			<label>Minutes<input inputMode="numeric" maxLength={10} value={t.minutes} onChange={e => update({ minutes: e.target.value })} /></label>
			<small>The interval stays anchored between runs.</small>
		</> : t.repeat === "Cron" ? <>
			<label>Five fields<input value={t.cron} maxLength={256} onChange={e => update({ cron: e.target.value })} /></label>
			<small>Fixed minute and hour, then * * and a weekday number, list, range or *.</small>
			{every && modes(c).includes("Interval") && <button className="ghost" onClick={() => update({ repeat: "Interval", minutes: every[1] })}>
				<Clock />Switch to interval</button>}
		</> : t.repeat === "RRULE" ?
			<label>Advanced RRULE<textarea rows={4} maxLength={8192} spellCheck={false} value={t.rule} onChange={e => update({ rule: e.target.value })} /></label> :
			<label>Time<input type="time" value={t.time} onChange={e => update({ time: e.target.value })} /></label>}
		<label>Time zone<input list="automation-zones" value={t.timezone} maxLength={128} autoComplete="off"
			onChange={e => update({ timezone: e.target.value })} /></label>
		<datalist id="automation-zones">{zones.map(zone => <option key={zone} value={zone} />)}</datalist>
		{issue ? <p role="alert">{issue}</p> : !preview ? <ReadState label="Checking schedule…" /> : <>
			{t.repeat === "Cron" && <small className="schedule-prompt">Equivalent RRULE{"\n"}{preview.rrule}</small>}
			<strong>{draft.enabled ? "Upcoming runs" : "Schedule while active"}</strong>
			{preview.nextRuns.map(run => <span key={run} className="automation-instant"><Clock />{time(run)}</span>)}
			<small>{t.timezone}</small>
			<Checkouts project={draft.projectId || ""} rows={preview.repositories} />
		</>}
		{retry && <button className="secondary" onClick={retry}>Refresh preview</button>}
	</>;
}

export function Checkouts({ project, rows, pinned }: { project: string; rows?: Repository[]; pinned?: boolean }) {
	if (!validRepositories(rows)) return null;
	return <div className="schedule-checkouts">
		{!pinned && <strong>Fresh checkouts · Fetched at launch</strong>}
		{rows.map(r => <div key={r.relativePath}>
			<strong>{repositoryLabel(r, project)}</strong>
			<small>{r.remote}/{r.branch}</small>
			{pinned && <code>{r.sha || "Commit unavailable"}</code>}
		</div>)}
		{!pinned && rows.length > 1 && <small>All repositories must be ready before the agent starts.</small>}
	</div>;
}

function WorkspaceSettings({ draft, c, change, preview, workspaceError, agent, issue, schedule }: Settings) {
	const { projectId = "" } = draft;
	const switched = projectId !== null && projectId !== (schedule?.projectId ?? "");
	const conversation = conversationSummary(conversationPolicy(draft, schedule), switched);
	const choices = projectChoices(c);
	return <>
		{c.worktree && (!draft.base || c.workspaceUpdates) && (choices.length > 0 || projectId !== "") && <>
			<div className="schedule-target" role="group" aria-label="Workspace">
				{c.standalone && <button className="ghost" aria-pressed={projectId === ""} onClick={() => change({ ...draft, projectId: "" })}>No repository</button>}
				<button className="ghost" aria-pressed={projectId !== ""} onClick={() => change({ ...draft, projectId: projectId || null })}>Project</button>
			</div>
			{projectId !== "" && <Choice label="Project" value={projectId ?? ""} change={projectId => change({ ...draft, projectId })}
				rows={[["", "Choose a project", true], ...choices.map(({ value, label }): [string, string] => [value, label])]} />}
		</>}
		{conversationPolicy(draft, schedule).continueConversation ? <p>{conversation.detail}</p> : draft.savedFile || draft.savedFile === undefined && schedule?.checkpointName ?
			<p>New conversation · The selected file and any enabled AO memories are available.</p> : projectId === "" ?
			<p>Each run starts a new conversation in a temporary folder. No previous messages or working files are shared.</p> :
			<p>New conversation · Private checkout for each run</p>}
		{projectId && <Checkouts project={projectId} rows={preview?.repositories} />}
		{(workspaceError || issue) && <p role="alert">{workspaceError || issue}</p>}
		<small>{disposable}</small>
		<small>{agent.recipient} · {agent.policy.summary} · {draft.profile.useMemories ? agent.memory.note : "AO memories off"}</small>
		<small>Normal tools and artifacts available. Auto Review and Auto Merge off.</small>
	</>;
}

interface Settings {
	contextProblem?: ConversationProblem;
	reset?: React.ReactNode;
	source?: AutomationRun;
	draftGrant?: Automation["draftGrant"];
	access: ReturnType<typeof useDraftAccess>;
	triggers?: TriggerOptions;
	schedule?: Automation;
	workspaceError?: string;
	agent: ScheduledAgent;
	refresh: () => void;
	c: AutomationCapabilities;
	draft: ScheduleDraft;
	change: (draft: ScheduleDraft) => void;
	preview?: AutomationPreview;
	issue?: string;
	retry?: () => void;
}

function ContextSettings({ draft, schedule, change, c, agent, contextProblem, reset, source, choose }: Settings & { choose: () => void }) {
	const file = draft.savedFile === undefined ? schedule?.checkpointName || null : draft.savedFile;
	const issue = fileIssue(file, c);
	const switched = !!schedule && draft.projectId !== schedule.projectId;
	const policy = conversationPolicy(draft, schedule);
	const support = conversationSupport(c.agents.find(a => a.harness === draft.profile.harness));
	const clean = file === null && cleanRun({ ...policy, useMemories: draft.profile.useMemories });
	return <>
		<div className="schedule-target" role="group" aria-label="Conversation">
			{[false, true].map(on => <button key={String(on)} className="ghost" aria-pressed={policy.continueConversation === on}
				disabled={on && !!support.continuation} onClick={() => change({ ...draft, continueConversation: on, compactAfterSuccess: on && policy.compactAfterSuccess })}>
				{on ? "Continue" : "New conversation"}</button>)}
		</div>
		{policy.continueConversation ? <>
			<p>Resume the last successful conversation in a new workspace.</p>
			<small>{nextConversation({ ...schedule, ...policy }, source, switched || !schedule?.continueConversation)}</small>
			{contextProblem && <>
				<p role="alert">{contextProblem.message} {contextProblem.advice}</p>
				<button className="ghost" onClick={choose}>Choose compatible agent</button>
				{contextProblem.canReset && schedule?.continueConversation && reset}
			</>}
			<SettingSwitch label="Compact after each run" enabled={policy.compactAfterSuccess}
				disabled={!policy.compactAfterSuccess && !!support.compaction} help={support.compaction || compactHelp}
				change={compactAfterSuccess => change({ ...draft, continueConversation: true, compactAfterSuccess })} />
		</> : <small>{support.continuation || "Start a new chat every time."}</small>}
		<SettingSwitch label="Pass a saved file" enabled={file !== null} disabled={!supportsFile(c)}
			help={supportsFile(c) ? "Only successful runs can update this file." : unsupportedFile}
			change={on => change({ ...draft, savedFile: on ? schedule?.checkpointName || "" : null })} />
		{supportsFile(c) && file !== null && <>
			<label>Saved file name<input placeholder="triage.json" autoCapitalize="none" spellCheck={false} value={file}
				aria-invalid={!!issue} onChange={e => change({ ...draft, savedFile: e.target.value })} /></label>
			{issue ? <p role="alert">{issue}</p> : <>
				<div className="hint">{filePolicy(file, c.checkpointMaxBytes)}</div>
				<p>{nextFile(schedule ?? {}, file, switched)}</p>
			</>}
		</>}
		<small>{reportsPolicy}</small>
		<small>Use memories · {draft.profile.useMemories ? agent.memory.note : "Off"} · Manage under Agent</small>
		{policy.continueConversation && <small>{memoryHistory}</small>}
		{clean && <p className="hint">{clean}</p>}
		<small>{disposable}</small>
	</>;
}

export function scheduleSections(settings: Settings): SettingSection[] {
	const { draft, agent, schedule, triggers, c, access, draftGrant } = settings;
	const timing = <ScheduleSettings {...settings} />;
	const event = activeEvent(draft);
	const file = draft.savedFile === undefined ? schedule?.checkpointName : draft.savedFile;
	const conversation = conversationSummary(conversationPolicy(draft, schedule), draft.projectId !== (schedule?.projectId ?? ""));
	const label = event?.linear !== undefined ? "Linear · Label added" : event?.github ?
		openingFor(event.github.opening)?.title ?? "Workflow completed" : event ? eventName(event.source) : timingLabel(draft.timing);
	const scope = event?.linear !== undefined ? triggers?.linear.summary || "Choose label" : event?.github ?
		triggers?.picker.selected?.label || (event.github.opening ? "Choose repository" : "Choose workflow") :
		event ? scopeName(event.scope) || (event.source === "ao.pr.merged" ? "Choose a repository" : "Choose source project") : draft.timing.timezone;
	return [
		{ name: triggers ? "Trigger" : "Schedule", summary: "Trigger", icon: triggerIcon(event?.github ? event.github.opening ?? workflowSource : event ? event.source ?? completion : undefined),
			detail: join(label, scope, !draft.enabled && "Paused"),
			fields: timing, page: triggers ? close => <TriggerSettings {...triggers} close={close} draft={draft}
				issue={settings.issue} change={settings.change}>{timing}</TriggerSettings> : undefined },
		{ name: "Workspace", summary: "Workspace", icon: FolderGit2,
			detail: draft.projectId === null ? "Choose project" : join(draft.projectId || "No repository", draft.projectId ? "Private checkout" : "Temporary folder"),
			fields: <WorkspaceSettings {...settings} /> },
		{ name: "Agent", summary: "Agent & permissions", detail: join(agent.recipient, agent.modelLabel, agent.policy.summary),
			fields: <AgentSettings {...settings} /> },
		{ name: "Run context", summary: "Run context", icon: History, detail: join(conversation.title, file), fields: open => <ContextSettings {...settings} choose={() => open("Agent")} /> },
		...(!unknownPendingGrant(draft) && (c.draftGrantHostId || draft.draftGrant) ? [{ name: "Work items" as const, summary: "Work items",
			detail: draftGrant ? join(draftMode(draftGrant), draftGrant.projectId, draftGrant.laneId) : "Off",
			fields: <DraftSettings c={c} owner={draft.projectId === undefined ? "" : draft.projectId} agent={agent} access={access}
				refresh={settings.refresh} grant={draftGrant} change={draftGrant => settings.change({ ...draft, draftGrant })} /> }] : []),

	];
}

export function AgentBrief({ entries, draftGrant, policy, source, savedFile, prompt, trigger, preview, enabled, close, profile, agent, project, schedule }: {
	schedule?: Automation;
	entries?: EventEntry[];
	draftGrant?: Automation["draftGrant"];
	source?: AutomationRun; policy?: Conversation; savedFile?: string | null;
	project: string;
	prompt: string; enabled: boolean; trigger?: Automation["trigger"]; preview?: AutomationPreview; close: () => void; profile: ScheduleSelection; agent: ScheduledAgent;
}) {
	const selected = conversationPolicy(policy ?? {}, schedule);
	const switched = !!schedule && schedule.projectId !== project;
	const conversation = conversationSummary(selected, switched);
	const file = savedFile === undefined ? schedule?.checkpointName : savedFile;
	return <Sheet back title="Agent brief" close={close} actions={<button onClick={close}>Done</button>}>
		{preview ? <span className="automation-instant"><CalendarClock />{join(!enabled && "Paused · Schedule while active", scheduleClock(preview.timezone)(preview.nextRuns[0]), preview.timezone)}</span> : <strong>{triggerLabel(trigger, undefined, entries)}</strong>}
		<dl className="review-facts"><LaunchFacts row={profile} agent={agent} /></dl>
		<strong>{project || "No repository"}</strong>
		<Checkouts project={project} rows={preview?.repositories} />
		<strong>Run context</strong>
		<p>{conversation.title} · {selected.continueConversation ? conversation.detail :
			cleanRun({ ...selected, useMemories: profile.useMemories, checkpointName: file || undefined }) || "No earlier messages."}</p>
		{selected.continueConversation && <p>{nextConversation({ ...schedule, ...selected }, source, switched || !schedule?.continueConversation)}</p>}
		<p>{nextFile(schedule ?? {}, file || "", !!schedule && schedule.projectId !== project)}</p>
		<small>{reportsPolicy}</small>
		<p>{draftPermission(draftGrant, enabled)}</p>
		<strong>Your instructions</strong>
		<div className="schedule-prompt">{prompt.trim()}</div>
		{preview && <><strong>Added by AO</strong>
		<div className="schedule-prompt">{preview.workerInstructions || "This host doesn’t provide the full worker instructions."}</div></>}
		<small>{disposable}
			Normal tools and artifacts are available. Auto Review and Auto Merge are off. Work-item permissions are separate.</small>
	</Sheet>;
}
