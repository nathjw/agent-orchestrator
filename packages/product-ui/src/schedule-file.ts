// File and conversation share a generation, but each has its own input.
export interface FilePin {
	name: string; runId: string; sessionId: string; artifactId: string;
	version: number; size: number; sha256: string;
}
type Manifest = {
	name: string; generation: number; status: string; conversationInput?: unknown; inputs?: FilePin[]; outputs?: FilePin[];
};
type Definition = { checkpointName?: string; checkpointGeneration?: number; checkpoint?: Manifest };
type Run = { id: string; status: string; stage?: string; checkpoint?: Manifest };

export function supportsFile(c?: { checkpointMaxBytes?: number }) {
	const limit = c?.checkpointMaxBytes;
	return typeof limit === "number" && Number.isSafeInteger(limit) && limit > 0;
}

export const unsupportedFile = "This host doesn’t support passing a saved file.";

export function fileIssue(name: string | null, caps: { checkpointMaxBytes?: number }) {
	if (name === null) return;
	if (!supportsFile(caps)) return unsupportedFile;
	if (!name) return "Enter a saved file name.";
	if (/[\\/]/.test(name) || name.includes("..")) return "Use a plain file name without folders.";
	if (/^(con|prn|aux|nul|com\d|lpt\d)\./i.test(name)) return "Choose a file name that isn’t reserved.";
	if (!/^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,89}\.(json|txt|md|csv|yaml|yml|jsonl)$/.test(name))
		return "Start with a letter or digit. Use up to 90 letters, digits, dots, underscores or hyphens before .txt, .md, .json, .jsonl, .csv, .yaml or .yml.";
	return undefined;
}

export const reportsPolicy = "Reports stay in run history for you. Choosing a login or project doesn’t pass files to the next agent.";

export function filePolicy(name: string, limit?: number) {
	return `At launch, read the last successful version of ${name} as read-only data. To replace it, register nonempty UTF-8 text${limit ? " up to " + limit.toLocaleString() + " bytes" : ""} once with ao artifact add ${name}. Only successful runs update it. Omitted or identical files keep the previous version.`;
}

export function selectedFile(row: Definition) {
	const m = row.checkpoint;
	if (row.checkpointName && m?.name === row.checkpointName && m.generation === (row.checkpointGeneration ?? 0) &&
		m.status === "ready" && Array.isArray(m.inputs) && m.inputs.length === 1 && m.inputs[0]?.name === m.name && readablePin(m.inputs[0])) return m.inputs[0];
	return undefined;
}

// Current bytes belong to the automation. A later claim can change the
// generation even if it keeps the exact same file.
export function checkpointText(pin: FilePin, generation: number, response: { checkpoint: Manifest; text?: string }) {
	const current = selectedFile({ checkpointName: pin.name, checkpointGeneration: generation, checkpoint: response.checkpoint });
	if (current && current.runId === pin.runId && current.sessionId === pin.sessionId && current.artifactId === pin.artifactId &&
		current.version === pin.version && current.sha256 === pin.sha256 && current.size === pin.size &&
		typeof response.text === "string" && new TextEncoder().encode(response.text).length === pin.size) return response.text;
	return undefined;
}

export const changedSelection = "The selection changed or is unavailable. Close and refresh run context.";

export function pinLabel(pin: FilePin) {
	return `${pin.name} · v${pin.version} · ${pin.size?.toLocaleString()} bytes · Run ${pin.runId}`;
}

const unverifiable = "The host could not verify retained context. Launch is blocked until the context is restored or cleared.";

export function nextFile(row: Definition, name = row.checkpointName, reset = false) {
	const m = row.checkpoint;
	if (!reset && m?.status === "missing" && (m.conversationInput || !m.name)) return unverifiable;
	if (!name && m?.name === "" && m.status === "empty") return "No saved conversation yet. No file passed to the next run.";
	if (!name) return "No file passed to the next run.";
	if (reset || name !== row.checkpointName) return `No checkpoint yet. The first successful run can save ${name}. There is no previous file to load.`;
	const pin = selectedFile(row);
	if (pin) return pinLabel(pin);
	if (m?.status === "missing") return `Missing checkpoint for ${m.inputs?.[0] ? pinLabel(m.inputs[0]) : name}. Launch is blocked until the version is restored or run context is cleared.`;
	if (m && m.name === name && m.generation === (row.checkpointGeneration ?? 0) && !m.inputs?.length && (m.status === "empty" || m.status === "ready"))
		return `${m.status === "empty" ? "No checkpoint yet." : "No saved file."} The next run starts without a file and can save ${name}.`;
	return `Selected version of ${name} unavailable. Refresh to check run context.`;
}

export const saveFailed = (run: { status: string; stage?: string }) =>
	run.status === "failed" && run.stage === "checkpoint-finalize";
export const saveFailureLabel = "Work finished · Save failed";

export function fileResult(run: Run) {
	const m = run.checkpoint;
	if (saveFailed(run)) return "The agent finished its work. The checkpoint save failed and the previous input was preserved.";
	if (m?.status === "missing" && (m.conversationInput || !m.name)) return unverifiable;
	if (!m?.name) return;
	if (m.status === "superseded") return "Run context changed. This run cannot restore the old file.";
	if (m.status === "missing") return "The selected version is missing. No substitute was used.";
	if (run.status === "failed" || run.status === "cancelled" || m.status === "failed") return "No replacement saved. The previous input was preserved.";
	if (m.status === "saved" && m.outputs?.[0] && m.outputs[0].sha256 !== m.inputs?.[0]?.sha256) return "Saved for subsequent runs.";
	if (m.status === "unchanged" || m.status === "saved")
		return m.inputs?.length ? "File unchanged. The previous version was kept." : "No file saved. The file selection stayed empty.";
	return "Only a successful save can replace the selected file.";
}

export function reports<T extends { id: string; path: string }>(files: T[] | undefined, run: Run, name = run.checkpoint?.name) {
	const outputs = run.checkpoint?.outputs;
	return files?.filter(file => file.path !== name && !(Array.isArray(outputs) && outputs.some(out => out?.artifactId === file.id)));
}

// Never let a partial receipt become a request for the live file.
export function readablePin(pin: FilePin) {
	return !!pin && [pin.sessionId, pin.artifactId, pin.runId, pin.name].every(value => typeof value === "string" && !!value) &&
		Number.isSafeInteger(pin.version) && pin.version > 0 &&
		Number.isSafeInteger(pin.size) && pin.size > 0 && /^[a-f0-9]{64}$/.test(pin.sha256);
}
