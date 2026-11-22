import { apiErrorMessage } from "./api-client";

/** Preserve the API's diagnostic fields across Error/cause and switch wrappers;
 * never serialize request objects, headers or response/transport internals. */
export function errorDetails(error: unknown): string | undefined {
	const seen = new Set<unknown>();
	let value = error;
	for (let i = 0; i < 8 && value && typeof value === "object" && !seen.has(value); i++) {
		seen.add(value);
		const item = value as Record<string, unknown>;
		if (item.code || item.requestId || item.details) {
			const report = { message: apiErrorMessage(error), ...(typeof item.code === "string" ? { code: item.code } : {}), ...(typeof item.requestId === "string" ? { requestId: item.requestId } : {}), ...(item.details ? { details: item.details } : {}) };
			try {
				const objects = new WeakSet<object>();
				return JSON.stringify(report, (key, entry) => {
					if (/password|secret|authorization|credential|cookie|api[_-]?key|access[_-]?token|refresh[_-]?token/i.test(key)) return "[redacted]";
					if (entry && typeof entry === "object") { if (objects.has(entry)) return "[circular]"; objects.add(entry); }
					return typeof entry === "string" && entry.length > 16000 ? `${entry.slice(0, 16000)}…` : entry;
				}, 2).slice(0, 64000);
			} catch { return undefined; }
		}
		value = item.reason ?? item.cause ?? item.error;
	}
	return undefined;
}
