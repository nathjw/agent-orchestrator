import { Clock } from "../../renderer/components/app-icons";
import { SettingsOptionMenu } from "../../renderer/components/settings/SettingsOptionMenu";
import { Button } from "../../renderer/components/ui/button";
import { Input } from "../../renderer/components/ui/input";
import { cn } from "../../renderer/lib/utils";
import { days, offers, plain, preset, repeats, ruleInput, type Draft } from "./automation-draft";
import type { Capabilities, Preview } from "./automation-queries";

const dayNames = ["Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"];
export const field = "grid min-w-0 gap-1.5 text-sm font-medium";
export const control = "h-10 w-full max-w-none justify-between rounded-md border border-border bg-input/50 px-3 text-sm font-normal";
export const multiline = "min-h-28 w-full resize-y rounded-md border bg-input/50 p-3 text-sm leading-relaxed font-normal select-text";
const zones = ["UTC", ...Intl.supportedValuesOf("timeZone")].map(zone => <option key={zone} value={zone} />);

export function ScheduleFields({ draft, change, caps, preview, error }: {
	draft: Draft;
	change: (patch: Partial<Draft>) => void;
	caps: Capabilities;
	preview?: Preview;
	error?: string;
}) {
	const { repeat, selected } = draft;
	const setRepeat = (value: Draft["repeat"]) => {
		if (value === repeat) return;
		change({ repeat: value, ...(value === "RRULE" && !draft.rrule && {
			rrule: preview?.rrule ?? ruleInput(draft).rrule ?? "",
		}) });
	};
	return <>
		<div className="grid gap-3 @sm:grid-cols-2">
			<div className={field}>Repeat
				<SettingsOptionMenu aria-label="Repeat" triggerClassName={control} value={repeat} onChange={setRepeat}
					options={repeats.map(value => ({ value, label: value === "RRULE" ? "Advanced RRULE" : value, disabled: !offers(caps, value) }))} />
			</div>
			{plain(repeat) && <label className={field}>At
				<Input className={control} type="time" value={draft.at} onChange={e => change({ at: e.target.value })} />
			</label>}
			{repeat === "Interval" && <label className={field}>Minutes
				<Input className={control} type="number" min={Math.ceil(caps.minimumIntervalSeconds / 60)} value={draft.minutes}
					onChange={e => change({ minutes: e.target.value })} />
			</label>}
		</div>
		{repeat === "Selected days" && <div role="group" aria-label="Days" className="flex flex-wrap gap-1.5">
			{days.map((day, index) => <Button key={day} aria-label={dayNames[index]} aria-pressed={selected.includes(day)}
				variant="outline" className="w-10 aria-pressed:border-ring aria-pressed:bg-interactive-active"
				onClick={() => change({ selected: days.filter(d => d === day ? !selected.includes(d) : selected.includes(d)) })}>
				{dayNames[index].slice(0, 2)}
			</Button>)}
		</div>}
		{repeat === "Interval" && <p className="text-xs text-muted-foreground">The interval stays anchored between runs.</p>}
		{repeat === "Cron" && <>
			<label className={field}>Five-field cron
				<Input className={control} value={draft.cron} onChange={e => change({ cron: e.target.value })} />
			</label>
			<p className="text-xs text-muted-foreground">Use a fixed minute and hour, then * * and weekdays or *. Choose Interval to repeat every few minutes.</p>
			{error && offers(caps, "Interval") && <Button variant="quiet" onClick={() => setRepeat("Interval")}><Clock />Switch to interval</Button>}
			{preview && <div className="space-y-1 text-xs">
				<Button variant="link" disabled={!offers(caps, "RRULE")} onClick={() => change({ repeat: "RRULE", rrule: preview.rrule })}>Edit equivalent RRULE</Button>
				<p className="select-text whitespace-pre-wrap">{preview.rrule}</p>
			</div>}
		</>}
		{repeat === "RRULE" && <label className={field}>RRULE
			<textarea aria-label="RRULE" className={multiline} spellCheck={false} placeholder="FREQ=DAILY;BYHOUR=8;BYMINUTE=30;BYSECOND=0"
				value={draft.rrule} onChange={e => change({ rrule: e.target.value })} />
			<span className="text-xs font-normal text-muted-foreground">Keep DTSTART to preserve the start time. The host checks the rule and time zone.</span>
		</label>}
		<label className={field}>Time zone
			<Input className={control} list="automation-zones" value={draft.timezone} placeholder="Australia/Brisbane"
				onChange={e => change({ timezone: e.target.value })} />
		</label>
		<datalist id="automation-zones">{zones}</datalist>
		{error && <p role="alert" className="rounded-md bg-destructive/10 p-3 text-destructive">{error}</p>}
		{preview && <WeekStrip preview={preview} />}
	</>;
}

function formatter(zone: string, options: Intl.DateTimeFormatOptions) {
	try {
		return new Intl.DateTimeFormat("en-AU", { timeZone: zone, ...options });
	} catch {
		// An IANA zone newly supported on the host may be unknown to Electron.
		return undefined;
	}
}

export function Upcoming({ preview, skipFirst }: { preview: Preview; skipFirst?: boolean }) {
	const date = formatter(preview.timezone, { weekday: "short", day: "numeric", month: "short", year: "numeric" });
	const clock = formatter(preview.timezone, { hour: "numeric", minute: "2-digit", second: "2-digit", timeZoneName: "shortOffset" });
	return <ol className="space-y-3">
		{preview.nextRuns.slice(skipFirst ? 1 : 0, 3).map(value => <li key={value} className="flex items-center gap-2 text-muted-foreground">
			<Clock className="size-4 shrink-0" />
			<time dateTime={value} title={value} className="flex min-w-0 flex-1 flex-wrap justify-between gap-1">
				{date?.format(new Date(value))}
				<strong className="text-foreground">{clock?.format(new Date(value)) ?? value}</strong>
			</time>
		</li>)}
	</ol>;
}

// Lay out calendar labels only. Every mark and time comes from the host.
// Seven occurrences cover a week for a preset with at most one run a day.
export function WeekStrip({ preview }: { preview: Preview }) {
	const repeat = preset(preview.rrule).repeat;
	const date = formatter(preview.timezone, { year: "numeric", month: "numeric", day: "numeric" });
	const clock = formatter(preview.timezone, { hourCycle: "h23", hour: "2-digit", minute: "2-digit" });
	if (!repeat || !plain(repeat) || preview.nextRuns.length < 7 || !date || !clock) return null;
	const slots = new Map(preview.nextRuns.map(value => {
		const instant = new Date(value);
		const parts = Object.fromEntries(date.formatToParts(instant).map(p => [p.type, Number(p.value)]));
		return [Date.UTC(parts.year, parts.month - 1, parts.day), clock.format(instant)];
	}));
	const first = slots.keys().next().value!;
	return <ol aria-label="Week from next occurrence" className="grid grid-cols-7 text-center text-xs text-muted-foreground">
		{days.map((_, i) => {
			const day = first + i * 86_400_000;
			const slot = slots.get(day);
			return <li key={day} className={cn("flex flex-col items-center gap-1 rounded-md py-2", i === 0 && "bg-interactive-active text-foreground")}>
				{new Date(day).toLocaleDateString("en-AU", { timeZone: "UTC", weekday: "short", day: "numeric" })}
				{!i ? <Clock className="size-4" /> : <span className="h-4">{slot ? "●" : "·"}</span>}
				{slot ?? "—"}
			</li>;
		})}
	</ol>;
}
