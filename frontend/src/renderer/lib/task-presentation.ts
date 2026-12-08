import type { TFunction } from "i18next";
import { appI18n } from "../i18n";
import type { components } from "../../api/schema";
import type { WorkspaceSession } from "../types/workspace";
import { sessionNeedsInput } from "./session-presentation";

export type TaskWorkflow = components["schemas"]["DomainTaskWorkflow"];

/** Purpose/progress comes from saved workflow facts, never an idle/active turn. */
export function taskProgress(session: WorkspaceSession, task?: TaskWorkflow, t: TFunction = appI18n.t): string | undefined {
	const lifecycle = task?.lifecycle ?? session.taskLifecycle;
	if (lifecycle === "on_hold") return "On hold";
	if (!session.taskType || session.taskType === "implementation") return undefined;
	if (lifecycle === "archived" || session.isTerminated) return t("taskPresentation.archived");
	if (task?.operation && !["succeeded", "failed", "cancelled"].includes(task.operation.phase)) {
		return task.operation.phase === "recovery_required" ? t("taskPresentation.lifecycleAttention") : t("taskPresentation.lifecyclePending");
	}
	if (lifecycle === "completed") return t("taskPresentation.completed");
	if (session.taskCostLimitReached) return t("taskPresentation.costReached");
	if (session.taskAgentStopPending) return t("taskPresentation.stopping");
	if (session.taskAgentLocked) return t("taskPresentation.locked");
	if (sessionNeedsInput(session)) return t("taskPresentation.needsInput");
	if (session.provisionState === "failed") return t("taskPresentation.startFailed");
    if (session.status === "no_signal") return t("taskPresentation.noSignal");
	if (session.taskType === "planning") return task?.outputReady ? t("taskPresentation.outputReady") : task ? t("taskPresentation.planning") : t("taskPresentation.planningUnavailable");
	if (!task) return t("taskPresentation.reviewUnavailable");
	const status = task.reviewRequests?.[0]?.status ?? "pending";
	return t(`taskReview.${status}`);
}

export function reviewArchiveStatus(task: TaskWorkflow, t: TFunction = appI18n.t): string {
	if (task.lifecycle === "on_hold") return "On hold · Auto-archive suspended";
	if (task.lifecycle === "archived") return task.completionReason === "review_merged" ? t("taskPresentation.archivedOnMerge") : t("taskPresentation.archived");
	if (!task.reviewAutoArchiveOnMerge) return t("taskPresentation.archiveOff");
	if (task.operation && !["succeeded", "cancelled"].includes(task.operation.phase)) {
		return t("taskPresentation.operation",{command:task.operation.command.replaceAll("_", " "),phase:task.operation.phase.replaceAll("_", " "),error:task.operation.error ? `: ${task.operation.error}` : ""});
	}
	if (task.reviewTarget?.state === "merged") return t("taskPresentation.archiveDeferred");
	if (task.reviewTarget?.state === "closed") return t("taskPresentation.closed");
	return t("taskPresentation.archiveOnMerge");
}
