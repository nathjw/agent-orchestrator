/** Network access granted to the renderer, never an arbitrary localhost service. */
export function rendererRequestAllowed(raw: string, proxyBases: Iterable<string>, devOrigin?: string): boolean {
	let url: URL;
	try {
		url = new URL(raw);
	} catch {
		return false;
	}
	if (url.username || url.password) return false;
	if (url.protocol === "app:" && url.host === "renderer") return true;
	if (url.protocol === "data:" || url.protocol === "blob:") return true;
	if (devOrigin && url.origin === devOrigin) return true;
	for (const base of proxyBases) {
		const normalized = url.href.replace(/^ws/, "http");
		if (normalized.startsWith(`${base.replace(/\/+$/, "")}/`)) return true;
	}
	return false;
}

/** No file:, javascript:, shell protocols, embedded credentials, or OS handlers. */
export function externalWebUrl(raw: string): string {
	const url = new URL(raw);
	if (!["https:", "http:"].includes(url.protocol) || url.username || url.password)
		throw new Error("Only HTTP(S) links can be opened outside Agent Orchestrator.");
	return url.href;
}

export function rendererNavigationAllowed(raw: string, devOrigin?: string): boolean {
	try {
		const url = new URL(raw);
		return (url.protocol === "app:" && url.host === "renderer") || Boolean(devOrigin && url.origin === devOrigin);
	} catch {
		return false;
	}
}
