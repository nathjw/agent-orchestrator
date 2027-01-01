import { conversationChanges, conversationPolicy, supportsContext, type Conversation } from "../../packages/product-ui/src/schedule-conversation";
import { eventDraft, knownEventTrigger, supportedTrigger, timer, type EventDraft } from "./automationEvents";
import { HostError, type Automation, type AutomationCapabilities, type EventEntry, type PairedClient, type PreviewFields,
	type GrantChange, type ScheduleFields, type ScheduleSelection } from "./client";
import { sameGrant } from "../../packages/product-ui/src/schedule-drafts";
import { supportsFile } from "../../packages/product-ui/src/schedule-file";
import { projectChoices, validRepositories, type Workspace } from "../../packages/product-ui/src/schedule-workspace";
import { bridgeIdentifier, validDefinition } from "./automationModel";
import { instant } from "./ChatTime";
import { known } from "./workSettings";

export const days = ["MO", "TU", "WE", "TH", "FR", "SA", "SU"];
const weekdays = days.slice(0, 5);
export type Repeat = "Daily" | "Weekdays" | "Selected days" | "Interval" | "Cron" | "RRULE";
export interface Timing {
	repeat: Repeat; time: string; days: string[]; minutes: string; cron: string; rule: string; timezone: string;
}

export interface ScheduleDraft extends Conversation {
	draftGrant?: Automation["draftGrant"];
	// Undefined follows the saved definition, null explicitly disables handoff.
	savedFile?: string | null;
	projectId?: Workspace;
	profile: ScheduleSelection;
	timing: Timing;
	triggerKind?: "timer" | "event";
	event?: EventDraft;
	enabled: boolean;
	// Null records Off. Older encrypted drafts did not record this field.
	base?: { grant?: Automation["draftGrant"] | null; event?: boolean; projectId?: string; revision: number; rrule: string; timezone: string };
	// IDs only. Login details and memory preview keys never enter the draft.
	resolved?: string;
	// Bind an interrupted save to the locked draft and the exact previewed
	// anchor. Reopening this copy never authorizes dispatch.
	pending?: Conversation & { revokeOnly?: boolean; grantChange?: GrantChange; policy?: Required<Conversation>; requestId: string; rrule?: string; confirmCheckpointGeneration?: number; checkpointName?: string };
}

const bounded = (value: string | undefined, limit: number) => typeof value === "string" && !!value.trim() && value.length <= limit && !/[\x00-\x1f\x7f-\x9f]/.test(value);
export async function capabilities(api: PairedClient, signal: AbortSignal, projectId?: string) {
	const { body: c } = await api.read("getAutomationCapabilities", projectId ? { projectId } : {}, signal);
	return { context: supportsContext(c), files: supportsFile(c), runControls: c.runControls === true && c.runDetail === true, runDetail: c.runDetail === true, versions: c.versions === true, author: authoring(c) };
}

function authoring(c: AutomationCapabilities) {
	if (c.standalone !== true && !projectChoices(c).some(p => bridgeIdentifier(p.value)) || c.preview !== true || !Array.isArray(c.kinds) || !c.kinds.includes("worker") ||
		c.timezoneFormat !== "IANA" || !Number.isInteger(c.maxPreviewCount) || c.maxPreviewCount < 1 ||
		!Number.isInteger(c.minimumIntervalSeconds) || c.minimumIntervalSeconds < 1 ||
		!Array.isArray(c.rruleFrequencies) || !Array.isArray(c.agents)) return;
	const workspaceProjects = c.worktree === true && typeof c.workspaceProjects === "object" && c.workspaceProjects && !Array.isArray(c.workspaceProjects) ?
		Object.fromEntries(Object.entries(c.workspaceProjects).filter(([id]) => bridgeIdentifier(id))) : undefined;
	return { ...c, workspaceProjects, agents: c.agents.filter(p => p && known(p.harness) && Array.isArray(p.approvalModes) && p.approvalModes.every(m => typeof m === "string")) };
}

export function modes(c: AutomationCapabilities): Repeat[] {
	const choices: Repeat[] = [];
	if (c.rruleFrequencies.includes("DAILY")) choices.push("Daily");
	if (c.rruleFrequencies.includes("WEEKLY")) choices.push("Weekdays", "Selected days");
	if (c.rruleFrequencies.includes("MINUTELY") && c.rruleInterval) choices.push("Interval");
	if (c.cron?.minute === "fixed" && c.cron.hour === "fixed" && c.cron.month === "*" && c.cron.dayOfMonth === "*") choices.push("Cron");
	if (c.rruleFrequencies.length) choices.push("RRULE");
	return choices;
}

export function available(c: AutomationCapabilities, profile: ScheduleSelection) {
	return c.agents.some(p => p.harness === profile.harness && !p.unavailable && p.approvalModes.includes(profile.approvalMode) &&
		(profile.useMemories ? p.memoryStatus === "available" && (p.memoryScope === "host" || p.memoryScope === "project") && p.memoryScope === profile.memoryScope : profile.memoryScope === ""));
}

function supportedRule(c: AutomationCapabilities, rule: string) {
	const lines = rule.split(/\r?\n/);
	if (lines.length > 2 || lines.length === 2 && !/^DTSTART(?:;TZID=[^:]+)?:\d{8}T\d{6}Z?$/.test(lines[0])) return false;
	const freq = /(?:^|;)FREQ=([A-Z]+)(?:;|$)/.exec(lines.at(-1)!.replace(/^RRULE:/, ""))?.[1];
	return rule.length <= 8192 && !!freq && c.rruleFrequencies.includes(freq) &&
		(c.finiteRules || !/;(COUNT|UNTIL)=/.test(rule)) && (c.rruleInterval || !/;INTERVAL=/.test(rule));
}

function conditionalWorker(row: Automation, c: AutomationCapabilities) {
	return c.conditionalUpdates === true && (c.standalone === true && row.target === "standalone" && row.projectId === "" ||
		c.worktree === true && c.workspaceUpdates === true && row.target === "worktree" && bridgeIdentifier(row.projectId)) &&
		row.kind === "worker" && !row.mode && !row.archivedAt && row.templateId === "custom" &&
		Number.isSafeInteger(row.revision) && row.revision > 0 && known(row.harness ?? "") &&
		bounded(row.approvalMode, 32);
}

export function canPauseTaskTrigger(row: Automation, c: AutomationCapabilities) {
	return row.enabled && conditionalWorker(row, c) && knownEventTrigger(row.trigger);
}

export function editable(row: Automation, c: AutomationCapabilities, sources?: EventEntry[]) {
	return conditionalWorker(row, c) && (timer(row.trigger) ? bounded(row.timezone, 128) && supportedRule(c, row.rrule) : supportedTrigger(row.trigger, sources));
}

export function selectionOf({ harness, model, accountId, effort, approvalMode, useMemories, memoryScope }: Automation | ScheduleSelection): ScheduleSelection {
	return { harness: harness ?? "", model: model ?? "", accountId: accountId ?? "", effort: effort ?? "", approvalMode: approvalMode ?? "",
		useMemories: useMemories ?? false, memoryScope: memoryScope ?? "" };
}

export function timingFor(rule: string, timezone: string): Timing {
	const timing: Timing = { repeat: rule ? "RRULE" : "Weekdays", time: "08:30", days: weekdays,
		minutes: "60", cron: "30 8 * * 1-5", rule, timezone };
	// Convert only lossless presets. Keep the original text (including
	// DTSTART) for advanced rules and for detecting unchanged schedules.
	const bare = rule.split("\n").at(-1)!.replace(/^RRULE:/, "");
	const interval = /^FREQ=MINUTELY(?:;INTERVAL=(\d+))?$/.exec(bare);
	if (interval) return { ...timing, repeat: "Interval", minutes: interval[1] ?? "1" };
	const simple = /^FREQ=(DAILY|WEEKLY);((?:BYDAY=[A-Z,]+;)?BYHOUR=\d+;BYMINUTE=\d+(?:;BYSECOND=0)?(?:;BYDAY=[A-Z,]+)?)$/.exec(bare);
	if (!simple) return timing;
	const fields = new Map(simple[2].split(";").map(pair => pair.split("=") as [string, string]));
	const selected = fields.get("BYDAY")?.split(",");
	if ((simple[1] === "WEEKLY") !== !!selected || selected?.some(day => !days.includes(day))) return timing;
	return { ...timing, repeat: !selected ? "Daily" : selected.join() === weekdays.join() ? "Weekdays" : "Selected days",
		days: selected ?? weekdays, time: fields.get("BYHOUR")!.padStart(2, "0") + ":" + fields.get("BYMINUTE")!.padStart(2, "0") };
}

export function newAgent(harness: string): ScheduleSelection {
	return { harness, accountId: "", model: "", effort: "", approvalMode: "", useMemories: false, memoryScope: "" };
}

export function initialDraft(c: AutomationCapabilities, row?: Automation, sources?: EventEntry[]): ScheduleDraft {
	const event = supportedTrigger(row?.trigger, sources) ? eventDraft(row.trigger) : undefined;
	const timing = timingFor(row?.rrule ?? "", row?.timezone || Intl.DateTimeFormat().resolvedOptions().timeZone);
	const choices = modes(c);
	if ((!row || event) && !choices.includes(timing.repeat)) timing.repeat = choices[0];
	return { draftGrant: row?.draftGrant, projectId: row?.projectId ?? (c.standalone ? "" : null), timing, enabled: row?.enabled ?? true,
		triggerKind: event ? "event" : "timer", event, profile: row ? selectionOf(row) : newAgent(""),
		base: row && { grant: row.draftGrant ?? null, event: !!event, projectId: row.projectId, revision: row.revision, rrule: row.rrule, timezone: row.timezone } };
}

// A pre-grant phone update left permissions untouched in the same
// workspace. Its replay can predate a later grant or revocation.
export function unknownPendingGrant({ base, pending, projectId = "", draftGrant }: ScheduleDraft) {
	return !!base && !!pending && base.grant === undefined && pending.grantChange === undefined &&
		draftGrant === undefined && projectId === (base.projectId ?? "");
}

export function restoreGrant(draft: ScheduleDraft, row?: Automation): ScheduleDraft {
	if (!row || !draft.base || draft.base.grant !== undefined || unknownPendingGrant(draft)) return draft;
	const sameScope = (draft.projectId ?? "") === row.projectId && (draft.base.projectId ?? "") === row.projectId;
	return { ...draft, base: { ...draft.base, grant: row.draftGrant ?? null },
		draftGrant: sameScope ? draft.draftGrant ?? row.draftGrant : undefined };
}

export function rebaseSchedule(draft: ScheduleDraft, current: ScheduleDraft): ScheduleDraft {
	const switched = draft.projectId !== current.projectId || draft.base?.projectId !== current.projectId;
	const untouched = sameGrant(draft.base?.grant ?? undefined, draft.draftGrant);
	return { ...draft, enabled: current.enabled, base: current.base,
		draftGrant: switched ? undefined : untouched ? current.draftGrant : draft.draftGrant };
}

export function onlyRevoking(draft: ScheduleDraft, row: Automation, title: string, prompt: string) {
	if (draft.pending) return draft.pending.revokeOnly === true;
	return !!row.draftGrant && !draft.draftGrant && draft.base?.revision === row.revision &&
		draft.projectId === row.projectId && draft.enabled === row.enabled && title === row.displayName && prompt === row.prompt &&
		!Object.keys(conversationChanges(conversationPolicy(draft, row), row)).length &&
		(draft.savedFile === undefined || (draft.savedFile || "") === (row.checkpointName || "")) &&
		JSON.stringify(selectionOf(draft.profile)) === JSON.stringify(selectionOf(row)) &&
		(knownEventTrigger(row.trigger) ? JSON.stringify(activeEvent(draft)) === JSON.stringify(eventDraft(row.trigger)) :
			timer(row.trigger) && !activeEvent(draft) && !Object.keys(changes(draft)).length);
}

export function ruleText(t: Timing) {
	if (t.repeat === "Cron") return t.cron.trim();
	if (t.repeat === "RRULE") return t.rule.trim();
	if (t.repeat === "Interval") return "FREQ=MINUTELY;INTERVAL=" + t.minutes;
	const [hour, minute] = t.time.split(":");
	const freq = t.repeat === "Daily" ? "DAILY" : "WEEKLY;BYDAY=" + (t.repeat === "Weekdays" ? weekdays : t.days).join();
	return "FREQ=" + freq + ";BYHOUR=" + Number(hour) + ";BYMINUTE=" + Number(minute) + ";BYSECOND=0";
}

export function activeEvent(draft: ScheduleDraft) {
	// Older encrypted drafts only carried an event when it was active.
	return draft.triggerKind === "timer" ? undefined : draft.event;
}

export function changes(draft: ScheduleDraft): ScheduleFields {
	if (activeEvent(draft)) return {};
	const { timing: t, base } = draft;
	const text = ruleText(t);
	const fields: ScheduleFields = {};
	if (t.timezone !== base?.timezone) fields.timezone = t.timezone;
	if (!base || base.event || text !== base.rrule && text !== ruleText(timingFor(base.rrule, base.timezone))) {
		if (t.repeat === "Cron") fields.cron = text;
		else fields.rrule = text;
	}
	return fields;
}

export function scheduleIssue(c: AutomationCapabilities, t: Timing) {
	if (!modes(c).includes(t.repeat)) return "Choose a schedule supported by this host.";
	if (!bounded(t.timezone, 128)) return "Enter an IANA time zone.";
	if (t.repeat === "Selected days" && !t.days.length) return "Select at least one day.";
	if (t.repeat === "Interval") {
		const min = Math.ceil(c.minimumIntervalSeconds / 60);
		if (!/^\d+$/.test(t.minutes) || Number(t.minutes) < min || Number(t.minutes) > 2147483647)
			return "Enter a whole number of minutes of at least " + min + ".";
	} else if (t.repeat === "Cron") {
		if (!/^\d+\s+\d+\s+\*\s+\*\s+\S+$/.test(t.cron.trim())) return "Choose a fixed minute and hour. Use Interval for repeated minutes.";
	} else if (t.repeat === "RRULE") {
		if (!supportedRule(c, ruleText(t))) return "Enter a supported recurring RRULE. Check FREQ, INTERVAL and any end date.";
	} else if (!t.time) return "Choose a time.";
	return undefined;
}

export function writingIssue(title: string, prompt: string) {
	if ([...title.trim()].length > 120) return "Use up to 120 characters for the name.";
	if (new TextEncoder().encode(prompt.trim()).length > 4096) return "Shorten instructions to 4,096 bytes or less.";
	return undefined;
}

export async function previewSchedule(api: PairedClient, signal: AbortSignal, fields: PreviewFields, zone: string) {
	const { body } = await api.read("previewAutomation", { body: fields }, signal);
	if (fields.target === "worktree" && !validRepositories(body.repositories) || body.timezone !== zone || instant(body.anchor) === undefined || typeof body.rrule !== "string" || !body.rrule.trim() ||
		body.rrule.length > 8192 || !Array.isArray(body.nextRuns) || !body.nextRuns.length || body.nextRuns.length > fields.count ||
		body.nextRuns.some((run, i, rows) => instant(run) === undefined || i > 0 && Date.parse(run) <= Date.parse(rows[i - 1])) ||
		body.workerInstructions !== undefined && typeof body.workerInstructions !== "string")
		throw new HostError("previewAutomation", 0);
	return body;
}

export function checkReceipt(row: Automation, prior?: Automation, projectId = prior?.projectId ?? "") {
	if (!validDefinition(row) || row.target !== (projectId ? "worktree" : "standalone") || row.projectId !== projectId || row.kind !== "worker" ||
		!Number.isSafeInteger(row.revision) || row.revision < 1 || prior &&
		(row.id !== prior.id || row.createdAt !== prior.createdAt)) throw new Error("Unexpected automation receipt");
	return row;
}
