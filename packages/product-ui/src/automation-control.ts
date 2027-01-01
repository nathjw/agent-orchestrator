import { draftMode, grantSummary, type DraftGrant } from "./schedule-drafts";
import { saveFailed } from "./schedule-file";
import { approvalCopyFor, approvalOrder } from "./approval";

// A failed identity probe can return the previous signed-in login. Older
// hosts combine both failures, so only a known limits error is safe to ignore.
export function identityCheckFailed(account?: { problem?: string; problemKind?: string; problemSource?: string }) {
	if (account?.problemSource !== undefined) return account.problemSource !== "limits";
	return !!(account?.problem || account?.problemKind);
}

export const actionLabels = {
	"reset-checkpoint": "Clear run context", "retry-finalization": "Retry save only",
	"run-now": "Run now", retry: "Retry run", stop: "Stop run", release: "Release run",
	skip: "Skip run", archive: "Archive", restore: "Restore paused",
};
export type Action = keyof typeof actionLabels;
export const launches = (action: Action) => action === "run-now" || action === "retry" || action === "release";
export const newRun = (action: Action) => action === "run-now" || action === "retry";
export const pauseEffects = "Pausing stops new triggers and holds waiting scheduled runs. Current work can finish. Queued manual runs and retries can still start.";
export const resumeEffects = "Release or skip held runs first. Released scheduled runs can start immediately when you resume. Future matches will run again.";
// The host checks for a saved receipt before rejecting a stale command.
// A proxy rejection or a failed preflight says nothing about an earlier POST.
export function controlConflict(code?: string) {
	return code === "AUTOMATION_REVISION_CONFLICT" || code === "AUTOMATION_STATE_CONFLICT";
}
export const unknownResult = "The host hasn’t confirmed this request. Check status before trying again.";
export const changed = "The automation or attempt changed. Close and review the current settings.";
export const denied = "The agent requested human approval or input. AO denied the request and ended this run. No approval is pending. Earlier actions may have completed.";
export function unexpectedApproval(run: { errorMessage?: string }, turn?: { error?: string }) {
	return [run.errorMessage, turn?.error].some(message => message?.includes("unexpectedly requested human approval or input"));
}

type Run = {
	markPendingOverride?: boolean | null;
	checkpoint?: { generation: number; status: string; name: string };
	id: string; automationId: string; scheduledFor: string; revision?: number | null; attemptCount: number;
	sessionId?: string; status: string; stage?: string; source?: string; held?: boolean; requestId?: string; retryOf?: string;
	stopRequested?: boolean; releasedFrom?: number | null;
};
type Definition = { continueConversation?: boolean; checkpointGeneration?: number; checkpointName?: string; checkpoint?: { status: string }; id: string; createdAt: string; revision: number; enabled: boolean; archivedAt?: string | null };

export function checkpointActions(item: Definition, run?: Run): Action[] {
	if (item.archivedAt || !item.checkpointName && !item.continueConversation) return [];
	if (!run) return ["reset-checkpoint"];
	return saveFailed(run) && run.checkpoint?.status === "failed" && run.checkpoint.name === (item.checkpointName ?? "") &&
		run.checkpoint.generation === (item.checkpointGeneration ?? 0) && Number.isSafeInteger(run.attemptCount) && run.attemptCount >= 0 ? ["retry-finalization"] : [];
}

export function runActions(run: Run, archived: boolean, evidence: boolean, turnCaptured: boolean): Action[] {
	if (!Number.isSafeInteger(run.attemptCount) || run.attemptCount < 0) return [];
	if (saveFailed(run)) return [];
	if (run.held) return archived || run.status !== "pending" ? [] : ["skip", "release"];
	if (run.status === "failed" || run.status === "cancelled")
		return !archived && evidence && run.revision ? ["retry"] : [];
	// A captured answer remains stoppable until compaction finishes.
	if (turnCaptured && !(run.status === "running" && run.stage === "compacting")) return [];
	return !run.stopRequested && ["running", "spawning", "pending"].includes(run.status) ? ["stop"] : [];
}

export function effects(action: Action, definition: Definition) {
	switch (action) {
		case "reset-checkpoint": return "The next run starts without a saved conversation or file. Active runs cannot restore cleared state. Earlier reports and pinned files remain available. AO memories and the Use memories setting stay unchanged. Approval policy stays unchanged.";
		case "retry-finalization": return "Save the captured checkpoint without repeating the agent’s work or compaction. A newer save or reset prevents this retry.";
		case "archive": return "Stops new triggers and holds waiting runs. Current work can finish. History and saved outputs remain available. Restoring leaves the automation paused.";
		case "restore": return "Restore this automation paused. Review its settings and held runs before resuming.";
		case "stop": return "Stop only this attempt and its linked turn. Existing outputs and previous work remain. The next waiting run can still start.";
		case "release": return "Release this held run under the current settings. The timer stays unchanged. Scheduled runs wait for Resume. Manual runs and retries can start while paused.";
		case "skip": return "Skip this held run permanently. Its record stays in history. The schedule stays unchanged.";
		default: return (definition.enabled ? "The schedule stays active." : "Stays paused.") +
			" This runs once without moving the schedule. If another run is busy, this one waits.";
	}
}

export function decision(action: Action, item: Definition, run?: Run) {
	return { action, automationId: item.id, createdAt: item.createdAt, runId: run?.id, scheduledFor: run?.scheduledFor,
		body: { requestId: crypto.randomUUID(), expectedRevision: item.revision,
			...((action === "reset-checkpoint" || action === "retry-finalization") && { expectedGeneration: item.checkpointGeneration ?? 0 }),
			...(run && { expectedAttempt: run.attemptCount }),
			...(action === "skip" && { reason: "Skipped by operator before release" }) } };
}
export type Decision = ReturnType<typeof decision> & { body: { markPendingOverride?: boolean } };

// Check both POST receipts and subsequent read-only reconciliation. The
// automation's latest run alone cannot identify a lost manual request.
export function matches(d: Decision, receipt: { automation?: Definition; run?: Run }) {
	const { action, automationId, body, runId, scheduledFor } = d;
	const { automation: item, run } = receipt;
	if (action === "reset-checkpoint")
		return item?.id === automationId && item.createdAt === d.createdAt && item.revision === body.expectedRevision &&
			item.checkpointGeneration === body.expectedGeneration! + 1 && item.checkpoint?.status === "empty";
	if (action === "archive" || action === "restore")
		return item?.id === automationId && item.createdAt === d.createdAt && item.revision === body.expectedRevision + 1 &&
			item.enabled === false && !!item.archivedAt === (action === "archive");
	if (!run?.id || run.automationId !== automationId || !Number.isSafeInteger(run.attemptCount) || run.attemptCount < 0 ||
		!Number.isFinite(Date.parse(run.scheduledFor)) || !["pending", "spawning", "running", "failed", "completed", "cancelled", "skipped"].includes(run.status)) return false;
	if (newRun(action)) return (run.markPendingOverride ?? undefined) === body.markPendingOverride && run.requestId === body.requestId && (run.revision === body.expectedRevision || run.releasedFrom === body.expectedRevision) &&
		(action === "retry" ? run.source === "retry" && run.retryOf === runId && run.id !== runId : run.source === "manual");
	if (run.id !== runId || run.scheduledFor !== scheduledFor) return false;
	if (action === "release") return !run.held && run.revision === body.expectedRevision && run.releasedFrom != null;
	if (run.attemptCount !== body.expectedAttempt) return false;
	if (action === "retry-finalization") return run.status === "completed" && run.checkpoint?.generation === body.expectedGeneration &&
		(run.checkpoint?.status === "saved" || run.checkpoint?.status === "unchanged");
	return action === "skip" ? run.status === "skipped" : !!run.stopRequested || run.status === "cancelled";
}

// A concurrent trigger may have displaced the acknowledged request. Bound
// the read and leave a missing receipt uncertain instead of inferring failure.
export async function findReceipt<T extends Run>(d: Decision, page: (cursor: string) => Promise<{ rows: T[]; cursor?: string }>) {
	const seen = new Set<string>();
	let cursor = "";
	while (!seen.has(cursor) && seen.size < 5) {
		seen.add(cursor);
		const result = await page(cursor);
		const run = result.rows.find(row => matches(d, { run: row }));
		if (run || !result.cursor) return run;
		cursor = result.cursor;
	}
	return undefined;
}

type Settings = {
	draftGrant?: DraftGrant;
	projectId: string; target?: string; harness?: string; accountId?: string; model?: string; effort?: string;
	approvalMode?: string; useMemories?: boolean; memoryScope?: string; prompt: string; checkpointName?: string;
	continueConversation?: boolean; compactAfterSuccess?: boolean;
	enabled: boolean; rrule: string; timezone: string; displayName: string; trigger?: unknown;
};

function facts(row: Settings, effective = row.approvalMode) {
	const mode = approvalOrder.find(value => value === effective);
	return {
		Workspace: row.projectId || "No repository", Agent: row.harness, Login: row.accountId || "Default login",
		Model: row.model || "Default", Effort: row.effort || "Default",
		"Approval policy": mode ? approvalCopyFor(row.harness)[mode].label : effective || "Unknown",
		"Work items": row.draftGrant ? draftMode(row.draftGrant) + " · " + grantSummary(row.draftGrant) : "Off",
		"AO memories": row.useMemories ? row.memoryScope === "project" ? "Project" : row.memoryScope === "host" ? "Host" : "Unknown" : "Off",
		Conversation: row.continueConversation ? "Continue" : "New", "Compact after success": row.compactAfterSuccess ? "On" : "Off",
		Instructions: row.prompt, Checkpoint: row.checkpointName || "Off", Name: row.displayName,
		Schedule: row.rrule, "Time zone": row.timezone, Status: row.enabled ? "Active" : "Paused", Trigger: JSON.stringify(row.trigger),
	};
}

export function differences(previous: Settings, current: Settings, effective?: string) {
	const before = facts(previous, effective), after = facts(current);
	return (Object.keys(after) as (keyof typeof after)[]).filter(field => before[field] !== after[field])
		.map(field => field + " · " + (before[field] || "None") + " → " + (after[field] || "None"));
}

export function priorEffects(run: Run, turn?: { sessionId: string; outcome: string; artifacts: { path: string }[] }) {
	return [run.status, turn && "Turn " + turn.outcome, run.sessionId || turn?.sessionId || "No linked session",
		turn ? turn.artifacts.length + " registered artifacts" : "Turn evidence unavailable"].filter(Boolean).join(" · ") +
		". Previous effects may persist. Retrying creates a new run and keeps the earlier record.";
}
