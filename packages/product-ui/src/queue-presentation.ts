interface PhaseFacts {
	state: string;
	phase: string;
	cancelRequested: boolean;
	outcome?: string;
	error?: string;
	workflowRef?: string;
	taskType?: string;
	autoMerge?: boolean;
	draft?: boolean;
	dependencies?: readonly { state: string; outcome?: string }[];
}

interface OrderFacts {
	id: string;
	laneId: string;
	state: string;
	position: number;
}

export function workQueuePhase(item: PhaseFacts, running: boolean) {
	if (item.cancelRequested && item.state !== "completed") return "Cancelling";
	if (item.outcome === "cancelled") return "Cancelled";
	if (item.error) return "Needs attention";
	if (item.state === "completed") {
		if (item.workflowRef) return "Queue received the result";
		if (item.taskType === "planning") return "Plan accepted";
		if (item.taskType === "pr_review") return "Review completed";
		return item.autoMerge ? "Merged" : "Ready to merge";
	}
	if (item.state === "pending") {
		if (item.draft) return "Draft";
		return item.dependencies?.some(d => d.state !== "completed" || d.outcome !== "completed")
			? "Waiting for dependencies" : "Pending";
	}
	if (!running && item.phase !== "paused") return "Stopping";
	const labels: Record<string, string> = {
		starting: "Starting", running: "Working", paused: "Paused", stopping: "Stopping", blocked: "Needs attention",
	};
	return labels[item.phase] ?? item.phase;
}

export function orderedQueueItems<T extends OrderFacts>(items: readonly T[], lane: string) {
	return items.filter(item => item.laneId === lane).sort((a, b) =>
		Number(b.state === "in_progress") - Number(a.state === "in_progress") ||
		a.position - b.position || a.id.localeCompare(b.id));
}
