import { useState } from "react";
import { Bot, CalendarClock, ChevronDown, GitBranch, History } from "lucide-react";
import type { Automation, AutomationVersion } from "./client";
import { scheduleClock, scheduleLabel } from "./automationModel";
import { Choice } from "./Choice";
import { Sheet } from "./Surface";
import { agentName, capitalise, Fact, join } from "./WorkFacts";

const settings = {
	displayName: "Title", enabled: "Schedule state", timezone: "Time zone", rrule: "Schedule rule",
	target: "Target", projectId: "Project", kind: "Agent type", harness: "Harness", accountId: "Account",
	model: "Model", effort: "Reasoning effort", mode: "Mode", templateId: "Template", useCase: "Use case", prompt: "Instructions",
};

type Field = keyof typeof settings;
const fields = Object.keys(settings) as Field[];
function display(key: Field, row: AutomationVersion) {
	const value = row[key];
	if (typeof value === "boolean") return value ? "Active" : "Paused";
	if (key === "projectId" && row.target === "standalone") return "No project";
	return value || "Not recorded";
}

export function VersionFacts({ row }: { row: AutomationVersion }) {
	return <dl className="review-facts">
		<Fact icon={Bot} name="Model" note={join(row.harness && agentName(row.harness), row.accountId, row.mode)}>
			{join(row.model || "Model unknown", row.effort ? capitalise(row.effort) : "Effort unknown")}
		</Fact>
		<Fact icon={CalendarClock} name={"Version " + row.revision} note={row.timezone}>
			<span className="schedule-prompt">{scheduleLabel(row.rrule)}</span>
		</Fact>
	</dl>;
}

function Compare({ versions, first, close, host }: {
	versions: AutomationVersion[]; first: AutomationVersion; close: () => void; host: string;
}) {
	const previous = versions.find(row => row.revision === first.revision - 1);
	const [other, choose] = useState(String((previous ?? versions.find(row => row !== first))?.revision ?? ""));
	const second = versions.find(row => String(row.revision) === other);
	const [from, to] = second && second.revision < first.revision ? [second, first] : [first, second];
	const changed = fields.filter(key => !to || from[key] !== to[key]);
	return <Sheet title={"Version " + from.revision + (to ? " → " + to.revision : "")} subtitle={host} close={close}
		actions={<button onClick={close}>Done</button>}>
		{versions.length > 1 && <Choice label={"Compare version " + first.revision + " with"} value={other} change={choose}
			rows={[["", "Show saved settings"], ...versions.filter(row => row !== first)
				.map((row): [string, string] => [String(row.revision), "Version " + row.revision])]} />}
		{!changed.length && <p>No settings changed.</p>}
		{changed.map(key => key === "prompt" ? <div className="schedule-change" key={key}>
			<strong>{to ? "Previous instructions" : "Instructions"}</strong>
			<div className="schedule-prompt">{from.prompt}</div>
			{to && <><strong>New instructions</strong><div className="schedule-prompt">{to.prompt}</div></>}
		</div> : <div className="schedule-change" key={key}>
			<strong>{settings[key]}</strong>
			<div className="schedule-prompt">{display(key, from)}{to && <> → {display(key, to)}</>}</div>
		</div>)}
		<small>Past runs keep their original settings.</small>
	</Sheet>;
}

export function VersionList({ rows, current, more, disabled, host }: {
	rows: AutomationVersion[]; current: Automation; more?: () => void; disabled: boolean; host: string;
}) {
	// Keep both sides frozen while the host publishes newer versions.
	const [comparison, compare] = useState<{ first: AutomationVersion; versions: AutomationVersion[] }>();
	return <>
		<p>Each run keeps its original settings. Choose a version to inspect or compare.</p>
		<div className="schedule-rows">{rows.map((row, i) => {
			const previous = rows[i + 1];
			const summary = previous && previous.revision === row.revision - 1 ?
				fields.filter(key => previous[key] !== row[key]).map(key => settings[key]).join(", ") : undefined;
			return <button className="task-row" data-anchor={"version-" + row.revision} data-created={row.savedAt}
				key={row.revision} onClick={() => compare({ first: row, versions: rows })}>
				{row.revision === current.revision ? <GitBranch /> : <History />}
				<span><strong>Version {row.revision}</strong>
					<small>{join(row.revision === 1 ? "Created" : summary, scheduleClock(row.timezone)(row.savedAt), row.timezone)}</small></span>
				{current.revision === row.revision && <small>Current</small>}
			</button>;
		})}</div>
		{more && <button className="ghost" disabled={disabled} onClick={more}><ChevronDown />Load older versions</button>}
		{comparison && <Compare {...comparison} host={host} close={() => compare(undefined)} />}
	</>;
}
