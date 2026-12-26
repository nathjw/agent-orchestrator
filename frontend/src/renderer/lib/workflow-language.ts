import { versionOf, workflowName, type Catalogue } from "./workflow-definitions";
import { inputType, isRecord, type Value } from "./workflow-session";

// Display only. Exact identifiers, type expressions and wire values stay in the document.
export function label(value: string) {
	const text = value.replace(/^ao\./, "").replace(/([a-z])([A-Z])/g, "$1 $2").replace(/[-_]+/g, " ");
	if (/^(pr|ci)( |$)/.test(text)) return text.slice(0, 2).toUpperCase() + text.slice(2);
	return text.charAt(0).toUpperCase() + text.slice(1);
}

export function dataType(value?: Value, counted = false): string {
	if (isRecord(value) && Array.isArray(value.enum)) return value.enum.join(" / ");
	const type = value === undefined ? "" : String(inputType(value));
	if (type.endsWith("?")) return dataType(type.slice(0, -1), counted) + " · Optional";
	if (type === "Artifact[]") return "List of files";
	if (type.endsWith("[]")) return "List of " + dataType(type.slice(0, -2));
	switch (type) {
		case "Artifact": return counted ? "One file" : "File";
		case "Bool": return "True or false";
		case "Int": return "Integer";
		case "Unknown": case "Expression": case "": return "Check with Validate";
		default: return type;
	}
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

export function updateName(key: string, type: Value) {
	if (key === "opened" && type === "PullRequest") return "When the pull request opens";
	if (key === "ready" && type === "ReadyProof") return "When ready for human review";
	if (key === "merged" && type === "MergeProof") return "When merged";
	return key;
}

export function versionName(ref: string, catalogue?: Catalogue, template = false) {
	const item = template && catalogue?.templates?.find(t => t.published && t.ref === ref);
	const name = item && item.name || workflowName(ref, catalogue?.definitions.find(d => d.ref === ref));
	return versionOf(ref) ? name + " · v" + versionOf(ref) : ref;
}

export function mismatch(actual: string, expected: string, subject = "This value") {
	if (actual === expected) return "The fields or validation rules for " + dataType(expected) + " differ. Choose a compatible result.";
	const describe = (type: string) => /^(Artifact|Text|Bool|Int)(\[\])?\??$/.test(type)
		? dataType(type, true).toLowerCase() : dataType(type);
	return subject + " is " + describe(actual) + ". This step needs " + describe(expected) + ".";
}

export function expressionName(value: Value): string {
	if (isRecord(value)) {
		if (Array.isArray(value.eq)) return value.eq.map(expressionName).join(" is ");
		if (value.empty) return expressionName(value.empty) + " is empty";
		if (value.concat) return "Combine lists";
		if (value.flatten) return "Flatten lists";
		if (value.all) return "All true";
		return "Custom expression";
	}
	if (typeof value !== "string" || !/^\$[a-zA-Z]/.test(value)) return String(value);
	const [root, ...fields] = value.slice(1).split(".");
	return [root === "in" ? "" : label(root.replace("[]", "")), ...fields.map(port)].filter(Boolean).join(" → ");
}

export function missingInput(node: { kind: string; title: string }, key: string, type: string) {
	if (node.kind === "end") return "Choose a value for the " + key + " result.";
	if (node.kind === "call" && key === "plan" && type === "Artifact")
		return "Choose a specification for " + node.title + ".";
	const name = port(key);
	const subject = name.charAt(0).toLowerCase() + name.slice(1);
	return node.title + (type === "Artifact" ? " needs " + (subject === "file" ? "a file." : "a " + subject + " file.") : " needs " + subject + " · " + dataType(type) + ".");
}

export function conversationPolicy(session: unknown) {
	switch (session) {
		case "fresh": return "Start fresh";
		case "reuse": return "Continue";
		case "lead": return "Task lead";
		default: return "Check conversation setting";
	}
}
