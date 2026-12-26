import { record, type Graph } from "./workflow-graph";
import { dataType, label, mismatch, missingInput, versionName } from "./workflow-language";
import { type Fields } from "./workflow-session";
import type { Catalogue } from "./workflow-definitions";

export type Diagnostic = {
	document: string; path: string; line?: number; reason?: string; code?: string;
	agent?: string; step?: string; expected?: string; actual?: string;
};
export type Repair = {
	message: string; path?: string; field?: string; agent?: string; section?: string; yaml?: boolean;
};

export function diagnostic(error: unknown): Diagnostic | undefined {
	const cause = error instanceof Error ? error.cause : error;
	if (!cause || typeof cause !== "object") return;
	const body = "error" in cause && cause.error && typeof cause.error === "object" ? cause.error : cause;
	if (!("code" in body) || body.code !== "WORKFLOW_DIAGNOSTIC" || !("details" in body)) return;
	const d = body.details as Diagnostic | undefined;
	if (!d || typeof d.path !== "string" || typeof d.document !== "string" ||
		[d.reason, d.agent, d.step, d.expected, d.actual, d.code].some(v => v !== undefined && typeof v !== "string")) return;
	const { document, path, code, reason, agent, step, expected, actual, line } = d;
	return { document, path, code, reason, agent, step, expected, actual, line };
}

// Never render an exception object, request headers or a response body.
export function technical(message: string) {
	return message.replace(/\b(Bearer|Basic)\s+\S+|\b(?:github_pat_|gh[pousr]_|sk-)[\w-]+|(?:password|token|api[_-]?key|secret)\s*[:=]\s*\S+|https?:\/\/[^\s/]+@/gi, "[redacted]");
}

export function fieldFor(section: string, key?: string) {
	if (key && ["with", "end", "initial", "next", "transform"].includes(section)) return "Bind " + key;
	switch (section) {
		case "call": case "roster": return "Workflow version";
		case "if": return "Bind condition";
		case "agent": case "session": return "Agent";
		case "repeat": return "Maximum iterations";
		case "reason": return "What happened?";
		case "guidance": return "Suggested next step";
		case "id": return "Step ID";
		case "prompt": return "Step prompt";
		case "choices": case "requireNotes": return "Choice 1";
		case "returns": return "Match agent result";
		case "value": return "Bind signal value";
		default: return section;
	}
}

export function setupRepair(graph: Graph, catalogue: Catalogue, root: string, owner: string, agent: string): Repair {
	if (owner !== root) return childRepair(graph, catalogue, owner);
	return { path: "$.agents", agent, field: "settings", message: "Check host access, model and account settings for " + agent + "." };
}

function childRepair(graph: Graph, catalogue: Catalogue, owner: string): Repair {
	const calls = [...graph.nodes.values()].filter(n => n.kind === "call" && (n.value.call === owner ||
		catalogue.calls?.[String(n.value.call)]?.dependencies?.includes(owner)));
	const target = calls.length === 1 ? calls[0] : undefined;
	const known = catalogue.definitions.find(d => d.published && d.ref === owner);
	return { path: target?.path, field: "Workflow version", message: "Check " +
		(known ? versionName(owner, catalogue) : "the referenced workflow") +
		". Publish any changes there, then select the new version here." };
}

export function definitionProblem(d: Diagnostic) {
	const parts = d.path.split(".");
	const key = parts.at(-1) ?? "";
	if (d.reason === "deliverable") return "Choose the exact name of a required file output.";
	if (d.reason === "delivery_contract") return "Clear the presentation choice. This task has its own delivery rules.";
	if (d.reason === "yaml") return "Check the YAML syntax and indentation. Your text is still here.";
	if (d.reason === "duplicate") return "Use a different name. " + key + " appears twice.";
	if (d.reason === "unsupported") return "Check the unsupported field “" + key + "” in YAML.";
	if (d.reason === "recursive_type") return "Remove the circular reference to " + d.actual + " in this type.";
	if (d.reason === "unknown_type") return "Define " + d.actual + " or choose an available type.";
	if (d.reason === "validator" || parts[1] === "validate") return "Check the validation rule for " + parts[2] + ". It must return true or false.";
	if (d.reason === "missing_template" || d.code === "agent_template") return "This template version is unavailable. Choose an accessible published version.";
	if (d.reason === "agent_field" || d.code === "agent_definition") {
		if (key === "instructions") return "Add reusable instructions.";
		if (["model", "harness", "effort"].includes(key)) return "Choose a supported " + key + " in agent settings.";
		if (key === "returns") return "Choose a required file or data result.";
		if (parts.includes("inputs")) return "Use a file or data value for " + key + ".";
		if (parts[1] !== "agents") return "Check this template’s inputs, instructions and result.";
		return "Check the independent agent’s inputs, instructions and result.";
	}
	return "The host couldn't validate this document. Review the details.";
}

// Paths are matched only against the projection submitted with this validation.
// A child owns a separate namespace even when its local IDs and paths coincide.
export function explain(d: Diagnostic, doc: Fields, graph: Graph, catalogue: Catalogue): Repair {
	if (d.document && d.document !== doc.id) return childRepair(graph, catalogue, d.document);
	const fallback = { message: definitionProblem(d), yaml: true };
	if (!d.document || d.reason === "unsupported" || d.reason === "duplicate") return fallback;
	if (d.agent && (d.path.startsWith("$.agents." + d.agent + ".") || d.path === "$.agents." + d.agent)) {
		const agent = d.agent;
		if (!Object.hasOwn(record(doc.agents), agent)) return fallback;
		const key = d.path.split(".").at(-1)!;
		if (d.path === "$.agents." + agent) return fallback;
		if (d.path.startsWith("$.agents." + agent + ".inputs.")) return { path: "$.agents", agent, field: key + " type", message: agent + " · " + fallback.message };
		const field = key === "instructions" ? "Agent instructions" : key === "template" ? "Choose agent" :
			key === "returns" ? agent + " result type" : "settings";
		return { path: "$.agents", agent, field, message: agent + " · " + fallback.message };
	}
	const [, area, item] = d.path.split(".");
	if (area === "deliverable") return { path: "$.inputs", field: "Present for acceptance", section: "outputs", message: fallback.message };
	if (area === "validate" && item && Object.hasOwn(record(doc.validate), item))
		return { path: "$.inputs", field: "Bind " + item + " rule", message: fallback.message };
	if (["inputs", "outputs", "signals"].includes(area) && item && Object.hasOwn(record(doc[area]), item))
		return { path: "$.inputs", field: item + " type", section: area, message: fallback.message };
	const node = [...graph.nodes.values()].reverse().find(n => d.path === n.path || d.path.startsWith(n.path + "."));
	if (!node || d.step && node.value.id !== d.step || d.agent && d.agent !== node.value.agent) return fallback;
	const [section, key] = d.path.slice(node.path.length + 1).split(".");
	const fix = (message: string, field = fieldFor(section, key)) => ({
		message, path: node.path, field, section: section === "initial" || section === "next" ? section : undefined,
	});
	const title = node.title;
	if (!key && ["required", "incompatible"].includes(d.reason ?? "")) return fallback;
	switch (d.reason) {
		case "ending_reason": return fix("Add a reason with your suggestion.");
		case "ending_text": return fix("Enter nonblank plain text up to " + d.expected + " characters.");
		case "required": return fix(missingInput(node, key, d.expected ?? ""));
		case "incompatible": {
			const value = record(node.value[section])[key];
			return fix(title + " · " + (d.expected && d.actual ? mismatch(d.actual, d.expected,
				value === "$in.prompt" ? "The task description" : label(key)) : "Remove the undeclared input “" + key + "”."));
		}
		case "source": return fix(title + " needs a value available before this step.");
		case "unknown_agent": return fix("Choose an agent for " + title + ".");
		case "result":
			if (d.expected && d.expected === d.actual)
				return fix(title + " and its agent use different fields or validation rules for " + d.expected + ". Compare the template or import a compatible type.", "Agent");
			return fix(title + " must return " + dataType(d.expected) + ". Check its result and validation rules.");
		case "prompt": return fix("Describe what to do at " + title + ".", "Step prompt");
		case "session": return node.value.agent === "task.lead" ? fix("Use the task lead for " + title + ".", "Agent") :
			fix("Choose Start fresh or Continue for " + title + ".", "Start fresh");
		case "missing_call": return fix("Choose an available published workflow for " + title + ".");
		case "recursive_call": return fix(title + " calls this workflow again. Choose a different workflow.");
		case "call_depth": return fix(title + " nests too many workflows. Choose a shorter sequence.");
		case "condition": return fix("Choose a true or false condition for " + title + ".");
		case "choice": return fix("Choose an existing outcome for " + title + ".");
		case "review": return fix("Choose a compatible review panel and use its reviewers in order.", "Workflow version");
		case "review_evidence": return fix("Send the reviewers the same " + (d.expected || "evidence") + " as the task lead.");
		case "event": case "producer": return fix("Connect " + title + " to the verified event or its required result.");
		default: return node.kind === "unknown" ? { message: "Check this unsupported step in YAML.", yaml: true } : fallback;
	}
}

export function lineOf(d: Diagnostic | undefined, ref: string) {
	return d && (!d.document || d.document === ref) && Number.isSafeInteger(d.line) ? d.line ?? 0 : 0;
}
