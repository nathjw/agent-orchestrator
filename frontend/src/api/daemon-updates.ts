import type { components } from "./schema";

export type UpdateBlocker = components["schemas"]["DaemonUpdateBlocker"];
export type UpdateStatus = components["schemas"]["DaemonUpdateStatus"];

function validBlocker(row: UpdateBlocker) {
	return row && typeof row.kind === "string" && Number.isFinite(row.evaluatedAt) &&
		(row.terminated === undefined || typeof row.terminated === "boolean") &&
		(row.omitted === undefined || Number.isSafeInteger(row.omitted) && row.omitted >= 0) &&
		[row.id, row.state, row.probe, row.projectId, row.sessionId, row.sessionState, row.lifecycle, row.reviewId,
			row.reviewerState, row.harness, row.turnId, row.turnState, row.itemId, row.itemState]
			.every(value => value === undefined || typeof value === "string");
}

export function canForce(status: UpdateStatus) {
	return Boolean(status.forceToken && status.offeredTag && !status.forced && status.mode !== "pinned" &&
		["idle", "pending", "deferred", "preparing"].includes(status.phase));
}

export function waitingForIdle(status: UpdateStatus) {
	return !status.forced && (status.phase === "pending" || status.phase === "deferred");
}

export function validUpdate(status: UpdateStatus) {
	return ["systemd", "launchd", "windows", "pinned"].includes(status.mode) &&
		["idle", "pending", "deferred", "preparing", "switching"].includes(status.phase) &&
		typeof status.installedTag === "string" && typeof status.offeredTag === "string" &&
		(status.forced === undefined || typeof status.forced === "boolean") &&
		(status.canCancel === undefined || typeof status.canCancel === "boolean") &&
		typeof status.autoUpdateWhenIdle === "boolean" && typeof status.automatic === "boolean" &&
		["idle", "checking"].includes(status.checkState) &&
		[status.nextCheckAt, status.waitingSince, status.decisionAt, status.hostTime, status.idleCheckedAt, status.nextIdleRetryAt]
			.every(value => value === undefined || Number.isFinite(value)) &&
		(status.blockers === undefined || Array.isArray(status.blockers) && status.blockers.every(validBlocker)) &&
		Number.isFinite(status.checkedAt) && Number.isFinite(status.finishedAt) &&
		[status.reason, status.checkError, status.forceToken, status.lastFailure, status.requestId, status.lastTag, status.lastResult]
			.every(value => value === undefined || typeof value === "string");
}

export function matchesTarget({ installedTag, lastTag }: UpdateStatus, expected?: string) {
	return !!expected && installedTag === expected && lastTag === expected;
}

export function interruptedInstalled(status: UpdateStatus, expected?: string) {
	return status.phase === "idle" && status.lastResult === "interrupted" &&
		status.installedTag.trim() !== "" && status.installedTag === status.lastTag &&
		(!expected || expected === status.installedTag);
}

export const blockerLabels: Record<UpdateBlocker["kind"], string> = {
	startup: "Startup reconciliation", "task-agent": "Task agent", session: "Agent session", turn: "Chat turn",
	launch: "Session launch", "terminal-missing": "Terminal handle missing", "terminal-input": "Unfinished terminal input",
	"review-run": "Review run", reviewer: "Reviewer", install: "Agent installation", automation: "Automation run",
	"task-operation": "Task operation", interface: "Interface change", account: "Account switch",
	coordination: "Coordination request", "queue-attention": "Queue attention", queue: "Queue item",
	"runtime-install": "Host installation", login: "Sign-in", "terminal-live": "Live terminal",
	"terminal-unknown": "Terminal activity unknown", provider: "Chat provider", "side-chat": "Side chat",
	dispatch: "Dispatch in progress", unknown: "Activity unknown",
};
