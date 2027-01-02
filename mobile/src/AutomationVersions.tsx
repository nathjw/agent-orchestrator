import { conversationLabel } from "../../packages/product-ui/src/schedule-conversation";
import { draftPermission, runDraftPermission, sameGrant, type DraftRun } from "../../packages/product-ui/src/schedule-drafts";
import { timer, triggerLabel } from "./automationEvents";
import { useState } from "react";
import { Folder, Bot, CalendarClock, ChevronDown, GitBranch, History, Layers, ShieldCheck } from "lucide-react";
import { approvalCopyFor, approvalOrder } from "../../packages/product-ui/src/approval";
import type { ScheduledAgent } from "./scheduledAgent";
import type { EventEntry, Automation, AutomationVersion, ScheduleSelection } from "./client";
import { scheduleClock, scheduleLabel } from "./automationModel";
import { Choice } from "./Choice";
import { Sheet } from "./Surface";
import { agentName, capitalise, Fact, join } from "./WorkFacts";

const settings = {
	displayName: "Title", trigger: "Trigger", enabled: "Schedule state", timezone: "Time zone", rrule: "Schedule rule",
	target: "Target", projectId: "Project", kind: "Agent type", harness: "Harness", accountId: "Account",
	continueConversation: "Conversation", compactAfterSuccess: "Compact after each run",
	draftGrant: "Draft creation", checkpointName: "Saved file", approvalMode: "Approval policy", useMemories: "Use memories", memoryScope: "Memory source",
	model: "Model", effort: "Reasoning effort", mode: "Mode", templateId: "Template", useCase: "Use case", prompt: "Instructions",
};

type Field = keyof typeof settings;
const fields = Object.keys(settings) as Field[];
type Launch = AutomationVersion | Automation | ScheduleSelection;
export function policyLabel(row: Launch, value = row.approvalMode) {
	const mode = approvalOrder.find(m => m === value);
	return mode ? approvalCopyFor(row.harness)[mode].label : value || "Not recorded";
}

function memoryLabel(row: Launch, project?: string) {
	if (!row.useMemories) return "Off";
	if (row.memoryScope === "project") return "Project memories";
	if (row.memoryScope !== "host") return "Source unknown";
	return ("projectId" in row ? row.projectId : project) ? "Host memories (fallback)" : "Host memories";
}

export function LaunchFacts({ row, effective, agent }: { row: Launch; effective?: string; agent?: ScheduledAgent }) {
	if ("kind" in row && !row.approvalMode && !effective) {
		return <Fact icon={Bot} name="Model" note={join(row.harness && agentName(row.harness), row.accountId, row.mode)}>
			{join(row.model || "Model unknown", row.effort && capitalise(row.effort))}
		</Fact>;
	}
	return <>
		<Fact icon={Bot} name="Agent" note={agent?.modelLabel || join(row.model || "Default model", row.effort && capitalise(row.effort))}>
			{agent?.recipient || join(row.harness && agentName(row.harness), row.accountId || "Default login")}
		</Fact>
		{(row.approvalMode || effective || !("kind" in row)) && <>
			<Fact icon={ShieldCheck} name="Approval policy" note={effective && effective !== row.approvalMode && "Saved · " + policyLabel(row)}>
				{policyLabel(row, effective)}</Fact>
			<Fact icon={Layers} name="AO memories">{memoryLabel(row, agent?.project)}</Fact>
		</>}
	</>;
}

function display(key: Field, row: AutomationVersion, entries?: EventEntry[]) {
	if (key === "draftGrant") return draftPermission(row.draftGrant);
	if (key === "trigger") return triggerLabel(row.trigger, undefined, entries);
	const value = row[key];
	if (key === "approvalMode") return policyLabel(row);
	if (key === "continueConversation") return row.continueConversation ? "Continue" : "New conversation";
	if (key === "compactAfterSuccess" || key === "useMemories") return value ? "On" : "Off";
	if (key === "checkpointName") return row.checkpointName || "Off";
	if (key === "memoryScope" && !row.useMemories) return "Off";
	if (key === "target" && value === "worktree") return "Project";
	if (key === "target" && value === "standalone") return "No repository";
	if (typeof value === "boolean") return value ? "Active" : "Paused";
	if (key === "projectId" && row.target === "standalone") return "No repository";
	return value || "Not recorded";
}

export function VersionFacts({ row, run, effective }: { row: AutomationVersion; run: DraftRun; effective?: string }) {
	return <dl className="review-facts">
		<LaunchFacts row={row} effective={effective} />
		{(row.target === "standalone" || row.target === "worktree") && <Fact icon={Layers} name="Work items">{runDraftPermission(row, run)}</Fact>}
		{(row.target === "worktree" || row.target === "standalone") &&
			<Fact icon={Folder} name="Workspace" note={conversationLabel(row)}>{row.projectId || "No repository"}</Fact>}
		{row.checkpointName && <Fact icon={Layers} name="Saved file">{row.checkpointName}</Fact>}
		<Fact icon={CalendarClock} name={"Version " + row.revision} note={row.timezone}>
			<span className="schedule-prompt">{timer(row.trigger) ? scheduleLabel(row.rrule) : triggerLabel(row.trigger)}</span>
		</Fact>
	</dl>;
}

function changedField(key: Field, from: AutomationVersion, to: AutomationVersion) {
	return key === "draftGrant" ? !sameGrant(from.draftGrant, to.draftGrant) : JSON.stringify(from[key]) !== JSON.stringify(to[key]);
}

function Compare({ versions, first, close, host, entries }: {
	entries?: EventEntry[];
	versions: AutomationVersion[]; first: AutomationVersion; close: () => void; host: string;
}) {
	const previous = versions.find(row => row.revision === first.revision - 1);
	const [other, choose] = useState(String((previous ?? versions.find(row => row !== first))?.revision ?? ""));
	const [settingsOnly, setSettingsOnly] = useState(false);
	const second = !settingsOnly && other ? versions.find(row => String(row.revision) === other) : undefined;
	const [from, to] = second && second.revision < first.revision ? [second, first] : [first, second];
	const changed = fields.filter(key => !to || changedField(key, from, to));
	return <Sheet back title={"Version " + from.revision + (to ? " → " + to.revision : "")} subtitle={host} close={close}
		actions={<button onClick={close}>Done</button>}>
		{versions.length > 1 && <div className="automation-segments">
			<button aria-pressed={!settingsOnly && !!other} onClick={() => { setSettingsOnly(false); if (!other) choose(String(versions.find(v => v !== first)?.revision)); }}>Changes</button>
			<button aria-pressed={settingsOnly || !other} onClick={() => setSettingsOnly(true)}>Saved settings</button>
		</div>}
		{versions.length > 1 && !settingsOnly && <Choice label={"Compare version " + first.revision + " with"} value={other} change={choose}
			rows={[["", "Show saved settings"], ...versions.filter(row => row !== first)
				.map((row): [string, string] => [String(row.revision), "Version " + row.revision])]} />}
		{!changed.length && <p>No settings changed.</p>}
		{changed.map(key => key === "prompt" ? <div className="schedule-change" key={key}>
			<strong>{to ? "Previous instructions" : "Instructions"}</strong>
			<div className="schedule-prompt">{from.prompt}</div>
			{to && <><strong>New instructions</strong><div className="schedule-prompt">{to.prompt}</div></>}
		</div> : <div className="schedule-change" key={key}>
			<strong>{settings[key]}</strong>
			<div className="schedule-prompt">{display(key, from, entries)}{to && <> → {display(key, to, entries)}</>}</div>
		</div>)}
		<small>Past runs keep their original settings.</small>
	</Sheet>;
}

export function VersionList({ rows, current, more, disabled, host, entries }: {
	entries?: EventEntry[];
	rows: AutomationVersion[]; current: Automation; more?: () => void; disabled: boolean; host: string;
}) {
	// Keep both sides frozen while the host publishes newer versions.
	const [comparison, compare] = useState<{ first: AutomationVersion; versions: AutomationVersion[]; entries?: EventEntry[] }>();
	return <>
		<p>Each run keeps its original settings. Choose a version to inspect or compare.</p>
		<div className="schedule-rows">{rows.map((row, i) => {
			const previous = rows[i + 1];
			const summary = previous && previous.revision === row.revision - 1 ?
				fields.filter(key => changedField(key, previous, row)).map(key => settings[key]).join(", ") : undefined;
			return <button className="task-row" data-anchor={"version-" + row.revision} data-created={row.savedAt}
				key={row.revision} onClick={() => compare({ first: row, versions: rows, entries })}>
				{row.revision === current.revision ? <GitBranch /> : <History />}
				<span><strong>Version {row.revision}</strong>
					<small>{join(row.revision === 1 ? "Created" : summary, row.approvalMode && policyLabel(row),
						row.approvalMode && (row.useMemories ? capitalise(row.memoryScope || "AO") + " memories" : "Memories off"), scheduleClock(row.timezone || "UTC")(row.savedAt), row.timezone || "UTC")}</small></span>
				{current.revision === row.revision && <small>Current</small>}
			</button>;
		})}</div>
		{more && <button className="ghost" disabled={disabled} onClick={more}><ChevronDown />Load older versions</button>}
		{comparison && <Compare {...comparison} host={host} close={() => compare(undefined)} />}
	</>;
}
