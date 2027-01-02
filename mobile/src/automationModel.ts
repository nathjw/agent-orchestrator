import { conversationSource } from "../../packages/product-ui/src/schedule-conversation";
import { useEffect, useState } from "react";
import { reports, saveFailed, saveFailureLabel } from "../../packages/product-ui/src/schedule-file";
import { validRepositories } from "../../packages/product-ui/src/schedule-workspace";
import { HostError, type Automation, type AutomationRun, type AutomationVersion, type AutomationDetailRecord, type PairedClient } from "./client";
import { instant, localClock } from "./ChatTime";
import { useLive } from "./discovery";
import type { Detail } from "./Shell";
import { useView, type Scope } from "./Workspace";

export type Schedule = Extract<Detail, { kind: "automation" }>;

export const bridgeIdentifier = (value: string) => typeof value === "string" && /^[A-Za-z0-9_-][A-Za-z0-9_.-]{0,127}$/.test(value);
// Match the daemon's validateProjectID rules independently of native path limits.
const validOwner = (value: string) => value === "" ||
	typeof value === "string" && /^[A-Za-z0-9][A-Za-z0-9._-]*$/.test(value) && !value.includes("..");
const date = (value: string) => instant(value) !== undefined;
const optional = (value?: string) => value === undefined || typeof value === "string";

export function validRun(run: AutomationRun) {
	// The daemon appends a sequence to the project ID, so a session can
	// outgrow the bridge's path segment limit without invalidating its run.
	return run && bridgeIdentifier(run.id) && date(run.scheduledFor) &&
		["pending", "spawning", "running", "completed", "failed", "cancelled", "skipped"].includes(run.status) &&
		(run.stopRequested === undefined || typeof run.stopRequested === "boolean") && optional(run.source) &&
		optional(run.sessionId) && optional(run.errorMessage) && optional(run.stage) && optional(run.checkpoint?.name) && (run.held === undefined || typeof run.held === "boolean") &&
		(run.revision == null || Number.isSafeInteger(run.revision) && run.revision > 0) &&
		(run.startedAt == null || date(run.startedAt)) && (run.finishedAt == null || date(run.finishedAt));
}

function validSettings(row: Automation | AutomationVersion) {
	return validOwner(row.projectId) && typeof row.enabled === "boolean" &&
		(row.trigger === undefined || !!row.trigger && typeof row.trigger.kind === "string" &&
			optional(row.trigger.source) && optional(row.trigger.scope)) &&
		[row.displayName, row.prompt, ...(row.trigger && row.trigger.kind !== "timer" ? [] : [row.timezone, row.rrule])].every(value => typeof value === "string" && value.trim()) &&
		(row.kind === "worker" || row.kind === "orchestrator") &&
		[row.target, row.model, row.mode, row.effort, row.harness, row.accountId, row.templateId, row.useCase, row.approvalMode, row.memoryScope, row.checkpointName].every(optional) &&
		[row.continueConversation, row.compactAfterSuccess].every(v => v === undefined || typeof v === "boolean") &&
		(row.useMemories === undefined || typeof row.useMemories === "boolean");
}

export function validDefinition(row: Automation) {
	return row && bridgeIdentifier(row.id) && date(row.createdAt) && (row.trigger && row.trigger.kind !== "timer" || date(row.nextRunAt)) && validSettings(row) &&
		(row.latestRun === undefined || validRun(row.latestRun));
}

function validVersion(row: AutomationVersion, target: { automationId: string; projectId?: string }) {
	if (!row || row.automationId !== target.automationId || !Number.isSafeInteger(row.revision) ||
		row.revision <= 0 || !date(row.savedAt) || !validSettings(row)) return false;
	// Scheduled workers can change workspaces. Project and legacy versions stay bound to their owner.
	if (row.target === "worktree") return !!row.projectId && row.kind === "worker";
	if (row.target === "standalone") return row.projectId === "" && row.kind === "worker";
	return (!row.target || row.target === "project" && !!row.projectId) &&
		(target.projectId === undefined || row.projectId === target.projectId);
}

const malformed = (operation: string) => new HostError(operation, 0, undefined, undefined, "MALFORMED");

export async function readAutomation(api: PairedClient, signal: AbortSignal, target: Schedule) {
	const { body: { automation } } = await api.read("getAutomation", { automationId: target.automationId }, signal);
	if (!validDefinition(automation) || automation.id !== target.automationId || automation.createdAt !== target.createdAt)
		throw malformed("getAutomation");
	// A committed PATCH (including one with a lost receipt) can change the
	// owner of this instance. Only scheduled Chat workers can move.
	if (automation.projectId !== target.projectId && (automation.kind !== "worker" || automation.mode ||
		!Number.isSafeInteger(automation.revision) || automation.revision < 1 ||
		automation.target !== (automation.projectId ? "worktree" : "standalone"))) throw malformed("getAutomation");
	return automation;
}

const limit = 25;
export async function definitions(api: PairedClient, signal: AbortSignal, cursor: string, projectId?: string, archived = false) {
	const { body } = await api.read("listAutomations", archived ? { limit, cursor, archived: true } : { limit, cursor, ...(projectId && { projectId }) }, signal);
	if (!Array.isArray(body.automations) || !body.automations.every(row => validDefinition(row) &&
		!!row.archivedAt === archived && (!projectId || row.projectId === projectId))) throw malformed("listAutomations");
	return { rows: body.automations, cursor: body.nextCursor };
}

export async function hostHistory(api: PairedClient, signal: AbortSignal, cursor: string) {
	const { body } = await api.read("listHostAutomationRuns", { limit, cursor }, signal);
	if (!Array.isArray(body.runs) || !body.runs.every(run => validRun(run) && bridgeIdentifier(run.automationId)))
		throw malformed("listHostAutomationRuns");
	return { rows: body.runs, cursor: body.nextCursor };
}

export async function historyPage(api: PairedClient, signal: AbortSignal, cursor: string, automationId: string) {
	const { body } = await api.read("listAutomationRuns", { automationId, limit, cursor }, signal);
	if (!Array.isArray(body.runs) || !body.runs.every(run => validRun(run) && run.automationId === automationId))
		throw malformed("listAutomationRuns");
	return { rows: body.runs, cursor: body.nextCursor };
}

export async function versionPage(api: PairedClient, signal: AbortSignal, cursor: string, target: Schedule) {
	const { body } = await api.read("listAutomationVersions", { automationId: target.automationId, limit, cursor }, signal);
	if (!Array.isArray(body.versions) || !body.versions.every(row => validVersion(row, target)))
		throw malformed("listAutomationVersions");
	return { rows: body.versions.map(row => ({ ...row, id: String(row.revision) })), cursor: body.nextCursor };
}

export function useConversationSource(client?: PairedClient, row?: Automation) {
	const ref = row?.checkpoint?.conversationInput;
	const enabled = row && ref && row.checkpoint?.status === "ready" && bridgeIdentifier(ref.runId);
	const result = useLive(enabled ? client : undefined, row?.projectId ?? "",
		JSON.stringify(["conversation-source", row?.id, row?.checkpointGeneration, ref]), async (api, signal) => {
			if (!row || !ref) return null;
			const { body: { run } } = await api.read("getAutomationRun", { automationId: row.id, runId: ref.runId }, signal);
			return validRun(run) && run.automationId === row.id ? conversationSource(ref, run) ?? null : null;
		}, { watch: false });
	return result.verified ? result.value ?? undefined : undefined;
}

export type RunPin = NonNullable<Schedule["run"]>;

export async function readRun(api: PairedClient, signal: AbortSignal, target: { automationId: string; projectId?: string }, pin: RunPin) {
	const { automationId } = target;
	const { body } = await api.read("getAutomationRun", { automationId, runId: pin.id }, signal);
	const { run, turn, settings, brief } = body;
	// Deleting a session clears the foreign key but leaves the terminal
	// receipt intact. Its owner is evidence only, never a navigation link.
	const cleared = run && !run.sessionId && terminalRun(run);
	const owner = run?.sessionId || pin.sessionId;
	if (!validRun(run) || run.automationId !== automationId || run.id !== pin.id || run.scheduledFor !== pin.scheduledFor ||
		(run.revision ?? null) !== (pin.revision ?? null) ||
		!cleared && pin.sessionId && run.sessionId !== pin.sessionId ||
		!Number.isSafeInteger(run.attemptCount) || run.attemptCount < 0 || run.claimedAt != null && !date(run.claimedAt) ||
		run.repositories !== undefined && (!validRepositories(run.repositories) || settings?.target !== "worktree") ||
		run.retryContext !== undefined && (!run.retryContext || !bridgeIdentifier(run.retryContext.originalRunId) ||
			!date(run.retryContext.originalScheduledFor) || !Number.isSafeInteger(run.retryContext.originalRevision) ||
			!Array.isArray(run.retryContext.changedFields) || !run.retryContext.changedFields.every(optional) ||
			!optional(run.retryContext.priorEffects) || !optional(run.retryOf)) ||
		!optional(brief) || settings !== undefined && (!validVersion(settings, target) || settings.revision !== run.revision) ||
		turn !== undefined && (!turn || turn.id !== run.id || typeof turn.sessionId !== "string" || !turn.sessionId.trim() ||
			!cleared && !run.sessionId || owner && turn.sessionId !== owner ||
			!date(turn.startedAt) || !date(turn.finishedAt) || !optional(turn.answer) || !optional(turn.error) || !optional(turn.effectiveApprovalMode) ||
			typeof turn.truncated !== "boolean" || !["completed", "failed", "cancelled"].includes(turn.outcome) ||
			!Array.isArray(turn.artifacts) || !turn.artifacts.every(file => file && typeof file.id === "string" && file.id &&
				typeof file.path === "string" && file.path))) throw malformed("getAutomationRun");
	return body;
}

export type Outcome = NonNullable<AutomationDetailRecord["turn"]>["outcome"];
export function terminalRun(row: AutomationRun) {
	return ["completed", "failed", "cancelled", "skipped"].includes(row.status);
}

// History is ordered by schedule. A released occurrence can finish after a newer manual run.
export function lastFinishedRun(rows: AutomationRun[]) {
	let last: AutomationRun | undefined;
	let latest = -Infinity;
	for (const row of rows) {
		if (!terminalRun(row)) continue;
		const time = Date.parse(row.finishedAt ?? row.scheduledFor);
		if (time > latest) {
			latest = time;
			last = row;
		}
	}
	return last;
}

export function runResult(row: AutomationRun, outcome?: Outcome) {
	if (saveFailed(row)) return saveFailureLabel;
	if (row.status === "skipped") return "Skipped";
	if (row.status === "cancelled") return "Cancelled";
	if (row.held) return "Held";
	if (row.status === "pending") return "Queued";
	if (row.status === "spawning") return "Starting";
	if (row.status === "running") return "Running";
	if (outcome === "cancelled") return "Cancelled";
	if (row.status === "failed" || outcome === "failed") return "Failed";
	return outcome === "completed" ? "Succeeded" : "Completed";
}

interface Page<T> {
	rows: T[]; cursor: string; cursors: Set<string>; pages: number;
	signal: AbortSignal; version: number; continuity: number; generation: string;
}

// Save the requested depth, never the daemon cursor. Only an explicit extension
// of the same verified snapshot may skip the first page.
export function useAutomationPages<T extends { id: string }>(client: PairedClient | undefined, scope: Scope,
	read: (api: PairedClient, signal: AbortSignal, cursor: string) => Promise<{ rows: T[]; cursor?: string }>) {
	const [, save, depth] = useView(scope, "pages", 1);
	const query = useLive<Page<T>>(client, scope.project, JSON.stringify(scope), async (api, signal, prior) => {
		const version = api.cacheVersion, continuity = api.continuity, generation = api.scope.generation;
		const append = prior?.signal === api.signal && prior.generation === generation && prior.continuity === continuity &&
			prior.version === version && prior.cursor && prior.pages < depth() ? prior : undefined;
		const rows = new Map(append?.rows.map(row => [row.id, row]));
		const cursors = new Set(append?.cursors);
		let cursor = append?.cursor ?? "", pages = append?.pages ?? 0;
		do {
			const result = await read(api, signal, cursor);
			cursor = result.cursor ?? "";
			if (result.rows.length > limit || typeof cursor !== "string" || !/^[A-Za-z0-9_-]{0,1024}$/.test(cursor) ||
				cursor && (!result.rows.length || cursors.has(cursor))) throw malformed("automations");
			cursors.add(cursor);
			for (const row of result.rows) rows.set(row.id, row);
			pages++;
		} while (cursor && pages < depth() && !signal.aborted);
		return { rows: [...rows.values()], cursor, cursors, pages, version, continuity, generation, signal: api.signal };
	}, { hostWide: true });
	return { ...query, more() {
		if (!query.verified || query.loading || !query.value?.cursor) return;
		save(query.value.pages + 1);
		query.refreshIfIdle();
	} };
}

const days = { MO: "Mondays", TU: "Tuesdays", WE: "Wednesdays", TH: "Thursdays", FR: "Fridays", SA: "Saturdays", SU: "Sundays" };

// Only abbreviate rules we understand completely. The daemon calculates
// future occurrences, including DST changes and the persisted DTSTART.
export function scheduleLabel(rule: string) {
	const match = /^(?:DTSTART(?:;TZID=[^:\n]+)?:\d{8}T\d{4}00Z?\r?\n)?(?:RRULE:)?(FREQ=[^\r\n]+)$/.exec(rule);
	if (!match) return rule;
	const parts = match[1].split(";");
	const fields = new Map(parts.map(part => part.split("=") as [string, string]));
	if (fields.size !== parts.length || !parts.every(part => /^(FREQ=(DAILY|WEEKLY)|INTERVAL=1|BYDAY=([A-Z]{2},)*[A-Z]{2}|BYHOUR=([01]?\d|2[0-3])|BYMINUTE=[0-5]?\d|BYSECOND=0)$/.test(part))) return rule;
	const day = fields.get("BYDAY");
	const when = day === "MO,TU,WE,TH,FR" ? "Weekdays" : day ? days[day as keyof typeof days] :
		fields.get("FREQ") === "DAILY" ? "Daily" : undefined;
	if (!when || !fields.has("BYHOUR") || !fields.has("BYMINUTE")) return rule;
	const hour = Number(fields.get("BYHOUR"));
	const minute = fields.get("BYMINUTE")!.padStart(2, "0");
	if (window.aoWindow?.hour24) return when + " · " + String(hour).padStart(2, "0") + ":" + minute;
	return when + " · " + (hour % 12 || 12) + ":" + minute + (hour < 12 ? " am" : " pm");
}

export function scheduleClock(timeZone: string, seconds = false) {
	try {
		const { date, clock, full } = localClock(undefined, timeZone, window.aoWindow?.hour24);
		if (seconds) return (value: string) => full.format(Date.parse(value));
		return (value: string) => date.format(Date.parse(value)) + ", " + clock.format(Date.parse(value));
	} catch {
		// The host may have a newer time zone database than the phone.
		return (value: string) => value;
	}
}

// History only supplies lifecycle status. Resolve turn outcomes two at a
// time, leaving two native slots free for navigation.
// Retain excerpts only for the loaded occurrences on this connection.
type Summary = { name?: string; projectId?: string; sessionId?: string; outcome?: Outcome; text?: string; missing?: boolean;
	files?: NonNullable<AutomationDetailRecord["turn"]>["artifacts"] };
type SummaryRow = AutomationRun & { automationId?: string };
const summaryKey = (row: SummaryRow) => JSON.stringify([row.automationId, row.id, row.scheduledFor, row.revision, row.sessionId,
	row.status, row.finishedAt, row.errorMessage, row.stage, row.held, row.startedAt]);
export function useRunResults(client: PairedClient | undefined, target: Schedule | undefined, rows: SummaryRow[], enabled: boolean) {
	const [snapshot, save] = useState<{ signal: AbortSignal; continuity: number; values: Map<string, Summary> }>();
	const continuity = client?.continuity;
	const values = snapshot && snapshot.signal === client?.signal && snapshot.continuity === continuity ? snapshot.values : undefined;
	const keys = JSON.stringify(rows.map(summaryKey));
	const [attempt, retry] = useState(0);
	useEffect(() => {
		if (!enabled || !client || continuity === undefined || !rows.length) return;
		const controller = new AbortController();
		const { signal } = controller;
		const results = new Map<string, Summary>();
		const queue = rows.filter(row => {
			const key = summaryKey(row);
			const known = values?.get(key);
			if (!known || known.missing) return true;
			results.set(key, known);
			return false;
		});
		async function read(api: PairedClient, row: SummaryRow) {
			const key = summaryKey(row);
			try {
				const owner = target ?? (row.automationId && { automationId: row.automationId });
				if (!owner) throw malformed("getAutomationRun");
				const { run, turn, settings } = await readRun(api, signal, owner, row);
				const text = turn?.error || row.errorMessage || turn?.answer;
				results.set(key, { name: settings?.displayName, outcome: turn?.outcome,
					...(target && { projectId: settings?.projectId, sessionId: run.sessionId,
						files: reports(turn?.artifacts, run, settings?.checkpointName), text: text?.trim().slice(0, 240) }) });
			} catch {
				results.set(key, { missing: true });
			}
		}
		async function resolve(api: PairedClient, epoch: number) {
			// Publish each pair so a slow older run cannot hide recent results.
			for (let index = 0; index < queue.length; index += 2) {
				if (signal.aborted || api.signal.aborted || api.continuity !== epoch) return;
				await Promise.all(queue.slice(index, index + 2).map(row => read(api, row)));
				if (!signal.aborted && !api.signal.aborted && api.continuity === epoch)
					save({ signal: api.signal, continuity: epoch, values: new Map(results) });
			}
		}
		void resolve(client, continuity);
		return () => controller.abort();
	}, [client, continuity, keys, attempt, enabled]);
	return { summary: (row: SummaryRow) => values?.get(summaryKey(row)), retry: () => retry(n => n + 1) };
}
