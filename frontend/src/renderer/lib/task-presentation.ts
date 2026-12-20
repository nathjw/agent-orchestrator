import type { components } from "../../api/schema";
import type { WorkspaceSession } from "../types/workspace";
import { sessionNeedsInput } from "./session-presentation";

export type TaskWorkflow = components["schemas"]["DomainTaskWorkflow"];

/** Purpose/progress comes from saved workflow facts, never an idle/active turn. */
export function taskProgress(session: WorkspaceSession, task?: TaskWorkflow): string | undefined {
	const lifecycle = task?.lifecycle ?? session.taskLifecycle;
	if (lifecycle === "on_hold") return "On hold";
	if (!session.taskType || session.taskType === "implementation") return undefined;
	if (lifecycle === "archived" || session.isTerminated) return "Archived";
	if (task?.operation && !["succeeded", "failed", "cancelled"].includes(task.operation.phase)) {
		return task.operation.phase === "recovery_required" ? "Lifecycle needs attention" : "Lifecycle change pending";
	}
	if (lifecycle === "completed") return "Completed";
	if (session.taskCostLimitReached) return "Cost limit reached";
	if (session.taskAgentStopPending) return "Stopping";
	if (session.taskAgentLocked) return "Locked";
	if (sessionNeedsInput(session)) return "Needs input";
	if (session.provisionState === "failed") return "Start failed";
    if (session.status === "no_signal") return "No signal";
	if (session.taskType === "planning") return task?.outputReady ? "Output ready" : task ? "Planning" : "Planning status unavailable";
	if (!task) return "Review status unavailable";
	const status = task.reviewRequests?.[0]?.status ?? "pending";
	return reviewStatuses[status];
}

export function reviewArchiveStatus(task: TaskWorkflow): string {
	if (task.lifecycle === "on_hold") return "On hold · Auto-archive suspended";
	if (task.lifecycle === "archived") return task.completionReason === "review_merged" ? "Archived after confirmed merge" : "Archived";
	if (!task.reviewAutoArchiveOnMerge) return "Auto-archive on merge: off";
	if (task.operation && !["succeeded", "cancelled"].includes(task.operation.phase)) {
		return `Task ${task.operation.command.replaceAll("_", " ")}: ${task.operation.phase.replaceAll("_", " ")}${task.operation.error ? `: ${task.operation.error}` : ""}`;
	}
	if (task.reviewTarget?.state === "merged") return "Merge confirmed · archive pending or deferred by task guards";
	if (task.reviewTarget?.state === "closed") return "Closed without merge · auto-archive waits for confirmed merge";
	return "Auto-archive on confirmed merge";
}

const reviewStatuses = {
	pending: "Review pending",
	running: "Review running",
	completed: "Review completed",
	failed: "Review failed",
	cancelled: "Review cancelled",
};
