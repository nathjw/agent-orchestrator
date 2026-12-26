import { versionOf, workflowName, type Catalogue } from "./workflow-definitions";
import { inputType, isRecord, type Value } from "./workflow-session";

import { label, port } from "./workflow-run-labels";
export { label, operation, port } from "./workflow-run-labels";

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
