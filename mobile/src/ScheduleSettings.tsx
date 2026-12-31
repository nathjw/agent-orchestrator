import { useMemo } from "react";
import { CalendarClock, Clock, ShieldCheck } from "lucide-react";
import type { AutomationCapabilities, AutomationPreview, WorkerProfile } from "./client";
import { Choice } from "./Choice";
import { effortLabel } from "./ModelEffort";
import { modelLabels } from "./modelLabels";
import { agentName, join } from "./WorkFacts";
import { scheduleClock, scheduleLabel } from "./automationModel";
import { days, modes, ruleText, type Repeat, type ScheduleDraft, type Timing } from "./schedule";
import type { SettingSection } from "./BriefEditor";
import { Sheet } from "./Surface";
import { ReadState } from "./Status";

const unique = (values: string[]) => [...new Set(values)];
const dayNames = ["Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"];

function AgentSettings({ c, profile: p, change }: {
	c: AutomationCapabilities; profile: WorkerProfile; change: (p: WorkerProfile) => void;
}) {
	const rows = c.standaloneProfiles;
	const harnesses = rows.filter(r => r.harness === p.harness);
	const accounts = harnesses.filter(r => r.accountId === p.accountId);
	const models = modelLabels(unique(accounts.map(r => r.model)).map(value => ({ value, name: value })));
	const efforts = unique(accounts.filter(r => r.model === p.model).flatMap(r => r.efforts));
	function select(r: typeof rows[number]) {
		change({ harness: r.harness, accountId: r.accountId, model: r.model,
			effort: r.efforts.includes(p.effort) ? p.effort : r.efforts[0] });
	}
	return <>
		<Choice label="Harness" value={p.harness} rows={unique(rows.map(r => r.harness)).map(v => [v, agentName(v)])}
			change={v => select(rows.find(r => r.harness === v)!)} />
		<Choice label="Account" value={p.accountId} rows={unique(harnesses.map(r => r.accountId)).map(v => [v, v])}
			change={v => select(harnesses.find(r => r.accountId === v)!)} />
		<Choice label="Model" value={p.model} rows={models.map(m => [m.value, m.name])}
			change={v => select(accounts.find(r => r.model === v)!)} />
		<Choice label="Reasoning effort" value={p.effort} rows={efforts.map(e => [e, effortLabel(e)])}
			change={effort => change({ ...p, effort })} />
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
	c: AutomationCapabilities;
	draft: ScheduleDraft;
	change: (draft: ScheduleDraft) => void;
	preview?: AutomationPreview;
	issue?: string;
	retry?: () => void;
}

export function scheduleSections(settings: Settings): SettingSection[] {
	const { c, draft, change } = settings;
	const { model, effort } = draft.profile;
	return [
		{ name: "Agent", summary: "Agent", detail: join(model, effortLabel(effort)),
			fields: <AgentSettings c={c} profile={draft.profile} change={profile => change({ ...draft, profile })} /> },
		{ name: "Schedule", summary: "Schedule", detail: join(timingLabel(draft.timing), !draft.enabled && "Paused"),
			fields: <ScheduleSettings {...settings} /> },
		{ name: "Workspace", summary: "Workspace", detail: "Standalone · No repository", fields: <>
			<p>Each run starts a fresh conversation in an empty temporary folder. No shared history, memories, repository or queue.</p>
			<small><ShieldCheck /> Auto Review and Auto Merge off</small>
		</> },
	];
}

export function AgentBrief({ prompt, preview, enabled, close }: { prompt: string; enabled: boolean; preview: AutomationPreview; close: () => void }) {
	return <Sheet title="Agent brief" close={close} actions={<button onClick={close}>Done</button>}>
		<span className="automation-instant"><CalendarClock />{join(!enabled && "Paused · Schedule while active", scheduleClock(preview.timezone)(preview.nextRuns[0]), preview.timezone)}</span>
		<strong>Your instructions</strong>
		<div className="schedule-prompt">{prompt.trim()}</div>
		<strong>Added by AO</strong>
		<div className="schedule-prompt">{preview.workerInstructions || "This host doesn’t provide the full worker instructions."}</div>
		<small>The host sends your task with the run ID, automation ID, revision, scheduled instant and time zone. Auto Review and Auto Merge are off.</small>
	</Sheet>;
}
