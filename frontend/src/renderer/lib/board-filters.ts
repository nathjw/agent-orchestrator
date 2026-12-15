import { taskTypeLabels, type TaskType } from "../hooks/useTaskTypes";
import type { WorkspaceSession } from "../types/workspace";

export type BoardFilters = {
	/** Omitted for all groups. The empty string selects ungrouped roots. */
	group?: string;
	taskType?: TaskType;
	lifecycle?: "active" | "on_hold" | "completed";
};

export function boardFilters(search: Record<string, unknown>): BoardFilters {
	const { group, taskType, lifecycle } = search;
	return {
		group: typeof group === "string" ? group : undefined,
		taskType: typeof taskType === "string" && Object.hasOwn(taskTypeLabels, taskType) ? taskType as TaskType : undefined,
		lifecycle: typeof group === "string" && (lifecycle === "active" || lifecycle === "on_hold" || lifecycle === "completed") ? lifecycle : undefined,
	};
}

export function inTaskGroup(session: WorkspaceSession, group?: string) {
	return !session.taskParentId && (group === undefined || (session.taskGroupId ?? "") === group);
}

export function boardLifecycle(session: WorkspaceSession) {
	const state = session.taskLifecycle;
	return state === "on_hold" || state === "completed" ? state : "active";
}
