import { mergeLabel, mergeSource } from "../../../../packages/product-ui/src/automation-merge";
import { linearTitle } from "../../../../packages/product-ui/src/linear-source";
import { openingFor, openingRepository, workflowTitle } from "../../../../packages/product-ui/src/workflow-source";
import { subscription, eventTrigger, timerTrigger, type Entry, type Subscription, type Trigger } from "./automation-events";
import { conversationChanges, conversationPolicy, type Conversation } from "../../../../packages/product-ui/src/schedule-conversation";
import { draftPermission, grantFields, pendingSupported, sameGrant } from "../../../../packages/product-ui/src/schedule-drafts";
import { projectChoices, workspaceFields, type Workspace } from "../../../../packages/product-ui/src/schedule-workspace";
import { approvalCopyFor, approvalOrder, unattendedPolicy } from "../../../../packages/product-ui/src/approval";
import { agentLabel } from "../../renderer/lib/agent-options";
import type { Automation, Capabilities, Preview, PreviewInput, Write } from "./automation-queries";

export type ScheduledAgent = Capabilities["agents"][number];
export type Agent = Required<Pick<Automation, "accountId" | "harness" | "model" | "effort" | "approvalMode" | "useMemories" | "memoryScope">>;
export const repeats = ["Daily", "Weekdays", "Selected days", "Interval", "Cron", "RRULE"] as const;
type Repeat = typeof repeats[number];
export const days = ["MO", "TU", "WE", "TH", "FR", "SA", "SU"];
const weekdays = days.slice(0, 5);

export type Draft = Agent & Required<Conversation> & {
	projectId: Workspace;
	event: boolean;
	subscription?: Subscription;
	savedFile: string | null;
	draftGrant?: Automation["draftGrant"];
	displayName: string;
	prompt: string;
	enabled: boolean;
	timezone: string;
	repeat: Repeat;
	at: string;
	selected: string[];
	minutes: string;
	cron: string;
	rrule: string;
};

export type Editing = {
	capabilities: Capabilities;
	base?: Automation;
	initial: Draft;
	draft: Draft;
	toggle?: boolean;
	pending?: { write: Write; loginKey: string };
	memoryKey?: string;
	// Resolve defaults once for a new selection. Never repair a saved choice on refresh.
	selecting?: boolean;
	logins?: Record<string, string>;
};

export function supported(caps?: Capabilities) {
	return !!(caps && (caps.standalone || projectChoices(caps).length) && caps.preview && caps.conditionalUpdates && caps.kinds?.includes("worker") &&
		caps.maxPreviewCount >= 3 && Array.isArray(caps.agents));
}

export function editable(item: Automation) {
	return canToggle(item) && (timerTrigger(item.trigger) || eventTrigger(item.trigger));
}

export function canToggle(item: Automation) {
	return ((item.target === "standalone" && !item.projectId) || (item.target === "worktree" && !!item.projectId)) &&
		item.kind === "worker" && !item.mode && !item.archivedAt &&
		Number.isSafeInteger(item.revision) && item.revision > 0;
}

export function offers(caps: Capabilities, repeat: Repeat) {
	const frequencies = caps.rruleFrequencies ?? [];
	switch (repeat) {
		case "Cron": return caps.cron?.minute === "fixed" && caps.cron.hour === "fixed";
		case "Interval": return caps.rruleInterval && frequencies.includes("MINUTELY");
		case "RRULE": return !!frequencies.length;
		case "Daily": return frequencies.includes("DAILY");
		default: return frequencies.includes("WEEKLY");
	}
}

// The daemon decides availability. Never interpret an inherited or hybrid
// Chat policy as unattended, even if it appears in an agent's list.
export function policies(agent?: ScheduledAgent) {
	return approvalOrder.filter(mode => agent?.approvalModes.includes(mode) && unattendedPolicy(agent.harness, mode));
}

export function policyLabel(harness?: string, mode?: string) {
	const known = approvalOrder.find(m => m === mode);
	return known ? approvalCopyFor(harness)[known].label : mode || "Choose a policy";
}

export function memoryLabel(agent: Partial<Agent>) {
	if (!agent.useMemories) return "AO memories off";
	return agent.memoryScope === "host" ? "Host memories" : agent.memoryScope === "project" ? "Project memories" : "Memory source unavailable";
}

export function policyError(choice: ScheduledAgent | undefined, agent: Partial<Agent>) {
	if (!choice) return "This Chat agent is unavailable. Choose another agent or refresh settings.";
	const modes = policies(choice);
	if (!modes.length) return "No approval policy can run without asking a person. Choose another agent.";
	if (choice.unavailable) return choice.unavailable;
	if (!agent.approvalMode) return undefined;
	if (!modes.some(mode => mode === agent.approvalMode)) return "The saved approval policy is unavailable. Choose a supported policy.";
	if (agent.useMemories && (choice.memoryStatus !== "available" || !["host", "project"].includes(choice.memoryScope ?? "") ||
		agent.memoryScope !== choice.memoryScope)) return "The memory source changed or is unavailable. Turn memories off or select the new source.";
	return undefined;
}

// Recognize only the exact presets we can edit losslessly. DTSTART and all
// other forms stay on the host unless the person explicitly changes the rule.
export function preset(rule: string): Partial<Draft> {
	const bare = rule.replace(/^(?:DTSTART[^\n]*\n)?(?:RRULE:)?/, "");
	const interval = /^FREQ=MINUTELY;INTERVAL=(\d+)$/.exec(bare);
	if (interval) return { repeat: "Interval", minutes: interval[1] };
	const match = /^FREQ=(?:DAILY|WEEKLY;BYDAY=([A-Z,]+));BYHOUR=(\d+);BYMINUTE=(\d+);BYSECOND=0$/.exec(bare);
	if (!match) return { repeat: "RRULE" };
	const selected = match[1]?.split(",") ?? weekdays;
	if (selected.some(day => !days.includes(day))) return { repeat: "RRULE" };
	return {
		repeat: !match[1] ? "Daily" : match[1] === weekdays.join(",") ? "Weekdays" : "Selected days",
		at: match[2].padStart(2, "0") + ":" + match[3].padStart(2, "0"), selected,
	};
}

export function startEditing(caps: Capabilities, base?: Automation, toggle = false, projectId = ""): Editing {
	const timer = timerTrigger(base?.trigger);
	const draft: Draft = {
		event: !timer, subscription: !timer && base?.trigger ? subscription(base.trigger) : undefined,
		...conversationPolicy({}, base),
		draftGrant: base?.draftGrant, savedFile: base?.checkpointName || null,
		projectId: base?.projectId ?? (projectId || (caps.standalone ? "" : null)), displayName: "", prompt: "", enabled: true, timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC",
		repeat: offers(caps, "Weekdays") ? "Weekdays" : repeats.find(value => offers(caps, value)) ?? "RRULE",
		at: "08:30", selected: weekdays, minutes: "60", cron: "30 8 * * 1-5", rrule: "",
		harness: "", accountId: "", model: "", effort: "", approvalMode: "", useMemories: false, memoryScope: "",
		...(base && {
			displayName: base.displayName, prompt: base.prompt, enabled: base.enabled,
			useMemories: !!base.useMemories, memoryScope: base.memoryScope ?? "",
			approvalMode: base.approvalMode ?? "", harness: base.harness ?? "", accountId: base.accountId ?? "", model: base.model ?? "", effort: base.effort ?? "",
			...(timer && { timezone: base.timezone, rrule: base.rrule, ...preset(base.rrule) }),
		}),
	};
	return { base, memoryKey: base?.useMemories ? caps.agents.find(a => a.harness === base.harness)?.memoryKey : undefined, selecting: !base, capabilities: caps, initial: draft, draft: toggle ? { ...draft, enabled: !draft.enabled } : draft, toggle };
}

export function plain(repeat: Repeat) {
	return repeat === "Daily" || repeat === "Weekdays" || repeat === "Selected days";
}

export function ruleInput(draft: Draft, original?: string) {
	const { repeat, at, minutes, selected, cron, rrule } = draft;
	if (repeat === "Cron") return { cron: cron.trim() };
	if (repeat === "RRULE") return { rrule: rrule.trim() };
	// A preset edits the recurrence, not its start constraint. Keep the host's
	// exact prefix so viewing the same rule in Advanced is also a no-op.
	const prefix = original?.match(/^(?:DTSTART[^\n]*\n)?RRULE:/)?.[0] ?? "";
	if (repeat === "Interval") return { rrule: prefix + "FREQ=MINUTELY;INTERVAL=" + minutes };
	const [hour, minute] = at.split(":");
	const frequency = repeat === "Daily" ? "DAILY" : "WEEKLY;BYDAY=" + (repeat === "Weekdays" ? weekdays : selected).join(",");
	return { rrule: `${prefix}FREQ=${frequency};BYHOUR=${Number(hour)};BYMINUTE=${Number(minute)};BYSECOND=0` };
}

export function ruleChanged({ draft, initial, base }: Editing) {
	if (draft.event) return false;
	if (initial.event) return true;
	if (draft.repeat === "RRULE" && base && draft.rrule === base.rrule) return false;
	const before = ruleInput(initial, base?.rrule);
	const after = ruleInput(draft, base?.rrule);
	return before.rrule !== after.rrule || before.cron !== after.cron;
}

function eventChanged({ draft, initial }: Editing) {
	return draft.event && (!initial.event || JSON.stringify(draft.subscription) !== JSON.stringify(initial.subscription));
}

function selectionChanged({ draft, initial }: Editing) {
	return draft.approvalMode !== initial.approvalMode || draft.accountId !== initial.accountId || draft.harness !== initial.harness ||
		draft.model !== initial.model || draft.effort !== initial.effort;
}

function agentChanged(edit: Editing) {
	const { draft, initial } = edit;
	return selectionChanged(edit) || draft.useMemories !== initial.useMemories || draft.memoryScope !== initial.memoryScope;
}

export function scheduleError(draft: Draft, caps: Capabilities) {
	if (!offers(caps, draft.repeat)) return "This host does not support that schedule.";
	if (!draft.timezone.trim()) return "Enter an IANA time zone.";
	if (plain(draft.repeat) && !draft.at) return "Choose a time.";
	if (draft.repeat === "Selected days" && !draft.selected.length) return "Choose at least one day.";
	if (draft.repeat === "Interval" && (!/^\d+$/.test(draft.minutes) || Number(draft.minutes) * 60 < caps.minimumIntervalSeconds))
		return `Enter a whole number of minutes (minimum ${Math.ceil(caps.minimumIntervalSeconds / 60)}).`;
	if (draft.repeat === "Cron" && !draft.cron.trim()) return "Enter a five-field cron schedule.";
	if (draft.repeat === "RRULE" && !draft.rrule.trim()) return "Enter a recurrence rule.";
	return undefined;
}

function agentFields({ harness, accountId, model, effort, approvalMode, useMemories, memoryScope }: Agent) {
	return { harness, accountId, model, effort, approvalMode, useMemories, memoryScope };
}

export function previewInput(edit: Editing, caps: Capabilities): PreviewInput {
	const { draft, base } = edit;
	return {
		...conversationChanges(draft, base),
		...grantFields(draft.draftGrant, base?.draftGrant, draft.projectId !== base?.projectId, !edit.toggle && pendingSupported(caps, draft.draftGrant)),
		...workspaceFields(draft.projectId), automationId: base?.id, ...agentFields(draft),
		...(caps.checkpointMaxBytes && (draft.savedFile || base?.checkpointName) ? { checkpointName: draft.savedFile ?? "" } : {}),
		count: draft.repeat !== "Interval" && caps.maxPreviewCount >= 7 ? 7 : 3,
		...(!base || ruleChanged(edit) ? ruleInput(draft, base?.rrule) : {}),
		...(!base || draft.timezone !== base.timezone ? { timezone: draft.timezone.trim() } : {}),
	};
}

const fields = { displayName: "Name", prompt: "Instructions", timezone: "Time zone", enabled: "Status" };
export function changes(edit: Editing, grant = edit.draft.draftGrant, entries?: Entry[]) {
	const { draft, initial } = edit;
	const show = (value: string | boolean) => typeof value === "boolean" ? value ? "Active" : "Paused" : value;
	const lines: string[] = [];
	if (draft.projectId !== initial.projectId) lines.push(`Workspace · ${initial.projectId || "No repository"} → ${(draft.projectId ?? "Choose project") || "No repository"}`);
	for (const key of Object.keys(fields) as (keyof typeof fields)[]) {
		if (key === "timezone" && draft.event || draft[key] === initial[key]) continue;
		lines.push(key === "prompt" ? "Instructions updated" : `${fields[key]} · ${show(initial[key])} → ${show(draft[key])}`);
	}
	if (draft.continueConversation !== initial.continueConversation) lines.push("Conversation · " + (draft.continueConversation ? "New → Continue" : "Continue → New"));
	if (draft.compactAfterSuccess !== initial.compactAfterSuccess) lines.push("Compact after each run · " + (draft.compactAfterSuccess ? "On" : "Off"));
	if (!sameGrant(grant, initial.draftGrant)) lines.push("Work items · " + draftPermission(grant));
	if (draft.savedFile !== initial.savedFile) lines.push("Saved file · " + (initial.savedFile || "Off") + " → " + (draft.savedFile ?? "Off"));
	if (draft.harness !== initial.harness) lines.push(`Agent · ${agentLabel(initial.harness)} → ${agentLabel(draft.harness)}`);
	for (const [key, label] of [["accountId", "Account"], ["model", "Model"], ["effort", "Effort"]] as const) {
		if (draft[key] !== initial[key]) lines.push(`${label} · ${initial[key] || "Default"} → ${draft[key] || "Default"}`);
	}
	if (draft.approvalMode !== initial.approvalMode || draft.harness !== initial.harness)
		lines.push(`Approval policy · ${policyLabel(initial.harness, initial.approvalMode)} → ${policyLabel(draft.harness, draft.approvalMode)}`);
	if (memoryLabel(draft) !== memoryLabel(initial)) lines.push(`Memories · ${memoryLabel(initial)} → ${memoryLabel(draft)}`);
	if (eventChanged(edit) || draft.event !== initial.event) lines.push(`Trigger · ${describe(initial, entries)} → ${describe(draft, entries)}`);
	else if (ruleChanged(edit)) lines.push(`Schedule · ${describe(initial)} → ${describe(draft)}`);
	return lines;
}

export function describe(draft: Draft, entries?: Entry[]) {
	if (draft.event) {
		const sub = draft.subscription;
		const opening = openingFor(sub?.github?.opening);
		const scope = opening ? openingRepository(opening.source, sub?.scope, entries)
			: sub?.github ? sub.scope.split(".")[1] : sub?.scope || "Choose source";
		return [opening?.title ?? (sub?.linear !== undefined ? linearTitle : sub?.github ? workflowTitle : sub?.source === mergeSource ? mergeLabel : "AO · Task completed"), scope, sub?.rules.length && "Match " + sub.match,
			...sub?.rules.map(r => [r.field, r.operator, r.input].join(" ")) ?? []].filter(Boolean).join(" · ");
	}
	if (draft.repeat === "Interval") return `Every ${draft.minutes} minutes`;
	if (!plain(draft.repeat)) return draft.repeat === "Cron" ? draft.cron : draft.rrule;
	return (draft.repeat === "Selected days" ? draft.selected.join(", ") : draft.repeat) + " · " + draft.at;
}

// Apply only the fields explicitly changed in the draft after comparison.
// Agent choices and schedule controls each form one coherent selection.
export function rebase(edit: Editing, current: Automation, caps: Capabilities) {
	const next = startEditing(caps, current);
	next.draft = { ...next.initial };
	const { draft, initial } = edit;
	for (const key of ["displayName", "prompt", "enabled", "savedFile"] as const) {
		if (draft[key] !== initial[key]) Object.assign(next.draft, { [key]: draft[key] });
	}
	if (draft.continueConversation !== initial.continueConversation || draft.compactAfterSuccess !== initial.compactAfterSuccess)
		Object.assign(next.draft, conversationPolicy(draft));
	if (draft.projectId !== initial.projectId) next.draft.projectId = draft.projectId;
	// A concurrent move brings its own grant. Only replay local permission
	// edits in their original workspace, and require reselection on a new move.
	if (next.draft.projectId !== current.projectId) next.draft.draftGrant = undefined;
	else if (current.projectId === initial.projectId && !sameGrant(draft.draftGrant, initial.draftGrant))
		next.draft.draftGrant = draft.draftGrant;
	if (selectionChanged(edit)) next.draft = { ...next.draft, ...agentFields(draft) };
	else if (draft.useMemories !== initial.useMemories || draft.memoryScope !== initial.memoryScope && next.draft.useMemories) {
		next.draft.useMemories = draft.useMemories;
		next.draft.memoryScope = draft.memoryScope;
	}
	// The destination catalog does not imply consent on the latest revision.
	if (next.draft.useMemories) next.memoryKey = edit.memoryKey;
	if (eventChanged(edit)) {
		next.draft.event = true;
		next.draft.subscription = draft.subscription;
	}
	if (!draft.event) {
		const changedZone = draft.timezone !== initial.timezone;
		const changedRule = ruleChanged(edit);
		// Replacing a newer event definition requires a complete timer.
		if (initial.event || changedZone || next.initial.event && changedRule) next.draft.timezone = draft.timezone;
		if (changedRule || next.initial.event && changedZone) {
			const { repeat, at, selected, minutes, cron, rrule } = draft;
			next.draft = { ...next.draft, event: false, repeat, at, selected, minutes, cron, rrule };
		}
	}
	return next;
}

export function onlyRevoking({ base, draft, initial, toggle }: Editing) {
	return !!base?.draftGrant && !draft.draftGrant && !toggle &&
		JSON.stringify({ ...initial, draftGrant: undefined }) === JSON.stringify(draft);
}

export function mutation(edit: Editing, preview?: Preview, confirmCheckpointGeneration?: number, trigger?: Trigger, renewPending = false): Write {
	const { draft, base, initial } = edit;
	const requestId = crypto.randomUUID();
	const { displayName, prompt, enabled, timezone } = draft;
	if (base && edit.toggle) return { id: base.id, body: { requestId, expectedRevision: base.revision, enabled } };
	if (base && onlyRevoking(edit)) return { id: base.id, body: { requestId, expectedRevision: base.revision, revokeDraftGrant: true } };
	if (draft.event ? !trigger : !preview) throw new Error("Missing trigger preview");
	if (!base) {
		return { body: {
			requestId, ...grantFields(draft.draftGrant, undefined, false, renewPending), ...conversationChanges(draft), ...workspaceFields(draft.projectId), kind: "worker", displayName, prompt, enabled, ...agentFields(draft),
			...(draft.event ? { trigger } : { rrule: preview?.rrule, timezone: preview?.timezone }),
			...(draft.savedFile && { checkpointName: draft.savedFile }),
		} };
	}
	return { id: base.id, body: {
		requestId, expectedRevision: base.revision, ...grantFields(draft.draftGrant, base.draftGrant, draft.projectId !== base.projectId, renewPending),
		...conversationChanges(draft, base),
		...(draft.savedFile !== initial.savedFile && { checkpointName: draft.savedFile ?? "" }),
		...(enabled !== initial.enabled && { enabled }),
		...(displayName !== initial.displayName && { displayName }),
		...(prompt !== initial.prompt && { prompt }),
		...(initial.projectId !== draft.projectId && workspaceFields(draft.projectId)),
		...(confirmCheckpointGeneration !== undefined && { confirmCheckpointGeneration }),
		...((agentChanged(edit) || initial.projectId !== draft.projectId) && agentFields(draft)),
		...(eventChanged(edit) && { trigger }),
		...(initial.event && !draft.event && { trigger: { kind: "timer" as const } }),
		...(!draft.event && (initial.event || timezone !== initial.timezone) && { timezone: timezone.trim() }),
		...(ruleChanged(edit) && { rrule: preview?.rrule }),
	} };
}
