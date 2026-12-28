export function implementationTask(type?: string) {
	return !type || type === "implementation";
}

export const mergeLabels = {
	off: "Off", pending: "Waiting", blocked: "Blocked", merged: "Merged",
} as const;

interface SwitchCandidate {
	kind?: string;
	taskParentId?: string;
	taskType?: string;
	taskLifecycle?: string;
	isTerminated?: boolean;
	taskOperationId?: string;
}

export function planningLead(row: SwitchCandidate) {
	return row.kind === "worker" && !row.taskParentId && row.taskType === "planning" &&
		row.taskLifecycle === "open" && !row.isTerminated && !row.taskOperationId;
}

export function switchWait(row: {
	taskCostLimitReached?: boolean;
	provisionState?: string;
	hasActiveTaskAgent?: boolean;
	activity?: { state: string };
}) {
	if (row.taskCostLimitReached) return "Cost limit reached. Check task limits.";
	if (row.provisionState === "provisioning") return "Wait for setup to finish.";
	if (row.hasActiveTaskAgent) return "Wait for all task agents to be idle.";
	if (row.activity?.state === "active") return "Wait for the agent to be idle.";
	if (row.activity?.state === "blocked") return "Resolve the blocked agent before switching.";
	return undefined;
}
