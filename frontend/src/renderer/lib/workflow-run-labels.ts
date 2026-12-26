import type { components } from "../../api/schema";

// Display only. Exact identifiers, type expressions and wire values stay in the document.
export function label(value: string) {
	const text = value.replace(/^ao\./, "").replace(/([a-z])([A-Z])/g, "$1 $2").replace(/[-_]+/g, " ");
	if (/^(pr|ci)( |$)/.test(text)) return text.slice(0, 2).toUpperCase() + text.slice(2);
	return text.charAt(0).toUpperCase() + text.slice(1);
}

export function port(name: string) {
	switch (name) {
		case "prompt": return "Task description";
		case "pr": return "Pull request";
		case "files": return "Supporting files";
		case "spec": return "Specification";
		default: return label(name);
	}
}

const operations = new Map(Object.entries({
	"ao.prOpened": "A pull request opens", "ao.ciFailure": "A check fails",
	"ao.reviewBatch": "A review is due", "ao.reviewTarget": "A pull request is ready for review",
	"ao.mergeEligible": "A pull request can merge", "ao.allMerged": "All pull requests have merged",
	"ao.feedbackReady": "Feedback is ready", "ao.stackConflict": "Stack conflict",
	"ao.queueAttention": "The queue needs help", "ao.taskCompleted": "Task completion",
	"ao.readyForHuman": "Ready for human review", "ao.planAccepted": "The plan is accepted",
	"ao.completionCandidate": "The task may be complete",
	"ao.requestNativeReview": "Ask your usual reviewers", "ao.submitReview": "Post one combined GitHub comment",
	"ao.reserveReview": "Reserve the pull request for review", "ao.sendCI": "Send failed checks to the lead",
	"ao.sendFeedback": "Send feedback to the lead", "ao.merge": "Request a merge",
	"ao.present": "Present the file", "ao.requestCompletion": "Request completion",
	"ao.notifySupervisor": "Notify the supervisor", "ao.sendConflict": "Send the conflict to the lead",
}));
export const operation = (key: string) => operations.get(key) ?? label(key);

export function workflowName(ref: string, definition?: components["schemas"]["WorkflowDefinition"]) {
	const label = definition?.initialDetails?.name || definition?.family?.name;
	if (label?.trim()) return label;
	const name = ref.replace(/@\d+$/, "").replace(/^(ao|team)\./, "").replace(/[-_.]+/g, " ");
	return name.charAt(0).toUpperCase() + name.slice(1) || "Untitled workflow";
}
