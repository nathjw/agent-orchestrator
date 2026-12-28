// ACP can store structured tool results. Prefer the command's own output
// over its metadata, as the provider adapter does for streamed results.
export function commandOutputText(value: unknown): string {
	if (typeof value === "string") return value;
	if (value == null) return "";
	if (typeof value === "object") {
		const result = value as Record<string, unknown>;
		for (const key of ["output", "text", "error", "metadata"]) {
			const text = commandOutputText(result[key]);
			if (text) return text;
		}
	}
	return JSON.stringify(value) ?? "";
}

export function normalizeToolCode(text: string): string {
	const fenced = text.match(/^\s*```[^\n]*\n([\s\S]*?)\n```\s*$/);
	return (fenced?.[1] ?? text).replace(/\r\n?/g, "\n");
}

export function toolContentText(value: unknown): string {
	if (typeof value === "string") return value;
	if (Array.isArray(value)) return value.map(toolContentText).filter(Boolean).join("\n");
	if (!value || typeof value !== "object") return "";
	const record = value as Record<string, unknown>;
	for (const key of ["text", "content", "output", "data"]) {
		const text = toolContentText(record[key]);
		if (text) return text;
	}
	return "";
}

/** The daemon's stand-in for a payload past its cap, or nothing. */
export function truncationNote(value: unknown): string | undefined {
	if (!value || typeof value !== "object" || Array.isArray(value)) return undefined;
	const record = value as { truncated?: unknown; bytes?: unknown; note?: unknown };
	if (record.truncated !== true) return undefined;
	const bytes = typeof record.bytes === "number" ? ` (${formatBytes(record.bytes)})` : "";
	return `This payload${bytes} was larger than Orchestrator stores, so it was not kept.`;
}

function formatBytes(bytes: number): string {
	if (bytes < 1024) return `${bytes} B`;
	if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
	return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export function formatJson(value: unknown): string {
	if (typeof value === "string") return value;
	try {
		return JSON.stringify(value, null, 2) ?? String(value);
	} catch {
		return String(value);
	}
}
