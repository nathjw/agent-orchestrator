import { useMemo } from "react";
import { CalendarClock, Clock, Layers, ShieldCheck } from "lucide-react";
import type { AutomationCapabilities, AutomationPreview, ScheduleSelection } from "./client";
import { Choice, ProviderFields } from "./WorkFields";
import { LaunchApproval } from "./LaunchApproval";
import { MemorySwitch } from "./LaunchMemories";
import type { ScheduledAgent } from "./scheduledAgent";
import { LaunchFacts } from "./AutomationVersions";
import { agentName, join } from "./WorkFacts";
import { scheduleClock, scheduleLabel } from "./automationModel";
import { days, modes, ruleText, type Repeat, type ScheduleDraft, type Timing } from "./schedule";
import type { SettingSection } from "./BriefEditor";
import { Sheet } from "./Surface";
import { ReadState } from "./Status";

const unique = (values: string[]) => [...new Set(values)];
const dayNames = ["Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"];

function AgentSettings({ draft, agent, change, refresh }: Settings) {
	const p = draft.profile;
	const { harness, accountId, model, effort } = p;
	const { agents, options, current, policy, memory, issue } = agent;
	const update = (profile: ScheduleSelection, resolved = draft.resolved) => change({ ...draft, profile, resolved });
	const rows = agents.map(a => [a.id, a.label || agentName(a.id)] as [string, string, boolean?]);
	const installed = agents.some(a => a.id === harness);
	if (!installed) rows.unshift([harness, harness ? agent.name + " · Unavailable" : "Choose an agent", true]);
	return <>
		<Choice label="Agent" value={harness} rows={rows}
			change={worker => change({ ...draft, profile: agent.choose(worker), resolved: undefined })} />
		{installed && <>
			<ProviderFields settings={{ account: accountId, model, effort }} options={options} supportedEffortOnly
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
				change={enabled => update({ ...p, useMemories: enabled, memoryScope: enabled ? "host" : "" })} />
			{memory.key ? <small>A fresh conversation can use AO memories from the host folder. In a project, AO can use project memories instead.</small> :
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
		</>}
		{retry && <button className="secondary" onClick={retry}>Refresh preview</button>}
	</>;
}

interface Settings {
	agent: ScheduledAgent;
	refresh: () => void;
	c: AutomationCapabilities;
	draft: ScheduleDraft;
	change: (draft: ScheduleDraft) => void;
	preview?: AutomationPreview;
	issue?: string;
	retry?: () => void;
}

export function scheduleSections(settings: Settings): SettingSection[] {
	const { draft, agent } = settings;
	return [
		{ name: "Agent", summary: agent.recipient, detail: agent.modelLabel, fields: <AgentSettings {...settings} />,
			shortcuts: [
				{ field: "Approval policy", detail: agent.policy.summary, icon: ShieldCheck },
				{ field: "Use memories", detail: join(draft.profile.useMemories ? "On" : "Off", agent.memory.note), icon: Layers },
			] },
		{ name: "Schedule", summary: timingLabel(draft.timing), detail: join(draft.timing.timezone, !draft.enabled && "Paused"),
			fields: <ScheduleSettings {...settings} /> },
		{ name: "Workspace", summary: "No repository", detail: "Temporary folder · Fresh conversation", fields: <>
			<p>Each run starts a new conversation in a temporary folder. No previous messages or working files are shared.</p>
			<small>Normal tools and artifacts available. Auto Review and Auto Merge off.</small>
		</> },
	];
}

export function AgentBrief({ prompt, preview, enabled, close, profile, agent }: {
	prompt: string; enabled: boolean; preview: AutomationPreview; close: () => void; profile: ScheduleSelection; agent: ScheduledAgent;
}) {
	return <Sheet title="Agent brief" close={close} actions={<button onClick={close}>Done</button>}>
		<span className="automation-instant"><CalendarClock />{join(!enabled && "Paused · Schedule while active", scheduleClock(preview.timezone)(preview.nextRuns[0]), preview.timezone)}</span>
		<dl className="review-facts"><LaunchFacts row={profile} agent={agent} /></dl>
		<strong>Your instructions</strong>
		<div className="schedule-prompt">{prompt.trim()}</div>
		<strong>Added by AO</strong>
		<div className="schedule-prompt">{preview.workerInstructions || "This host doesn’t provide the full worker instructions."}</div>
		<small>Each run starts a new conversation in a temporary folder with no repository or previous messages.
			Normal tools and artifacts are available. Auto Review and Auto Merge are off. Work-item permissions are separate.</small>
	</Sheet>;
}
