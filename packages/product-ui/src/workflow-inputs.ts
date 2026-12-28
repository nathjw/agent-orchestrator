type Rule = { type: string; minItems?: number | null; nonBlank?: boolean };
type Entry = { taskType?: string; inspectionIssue?: string; requirements?: Record<string, Rule> };

export function supportsLaunch(catalogue?: { launchChecks?: boolean; launchInputs?: boolean }) {
	return catalogue?.launchChecks === true && catalogue.launchInputs === true;
}

// Match the engine’s task ports by type. A required port takes precedence
// over optional shorthand. Ambiguous or incomplete metadata proves nothing.
export function taskRequirements(def?: Entry) {
	const rules = def?.requirements;
	if (!def?.taskType || def.inspectionIssue || !rules || typeof rules !== "object" || Array.isArray(rules)) return;
	const ports = Object.values(rules);
	for (const rule of ports) {
		if (!rule || typeof rule.type !== "string" || !rule.type ||
			(rule.type !== "Text" && rule.type !== "Artifact[]" && !rule.type.endsWith("?")) ||
			(rule.nonBlank !== undefined && (rule.type !== "Text" || rule.nonBlank !== true)) ||
			(rule.minItems !== undefined && (rule.type !== "Artifact[]" || !validMinimum(rule.minItems)))) return;
	}
	function port(type: string) {
		const required = ports.filter(rule => rule.type === type);
		const matches = required.length ? required : ports.filter(rule => rule.type === type + "?");
		return matches.length === 1 ? matches[0] : undefined;
	}
	const question = port("Text");
	const files = port("Artifact[]");
	if (question && files) return { question, files };
	return undefined;
}

function validMinimum(n: unknown): n is number {
	return typeof n === "number" && Number.isInteger(n) && n >= 0 && n <= 8;
}

export function fileRequirement(n?: number | null) {
	if (!validMinimum(n)) return "List of files";
	if (n === 0) return "Files optional";
	return n === 1 ? "At least one file required" : "At least " + n + " files required";
}

export function taskInputSummary(def: Entry) {
	if (!def.taskType) return;
	const contract = taskRequirements(def);
	if (!contract) return "File requirements unavailable";
	return fileRequirement(contract.files.minItems) + (contract.question.nonBlank ? " · Question required" : "");
}

export function missingFiles(count: number) {
	return "Attach " + count + " more " + (count === 1 ? "file." : "files.");
}
