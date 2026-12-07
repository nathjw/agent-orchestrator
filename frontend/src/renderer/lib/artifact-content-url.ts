import { getApiBaseUrl } from "./api-client";

/** Artifact-directory root, retaining the remote API capability and source query. */
export function artifactContentRoot(rawUrl: string | undefined, path: string): string | undefined {
	if (!rawUrl || !path) return undefined;
	try {
		const url = new URL(rawUrl);
		const parts = url.pathname.split("/");
		const fileParts = path.split("/");
		if (parts.slice(-fileParts.length).map(decodeURIComponent).join("/") !== path) return undefined;
		url.pathname = `${parts.slice(0, -fileParts.length).join("/")}/`;
		if (url.hostname.startsWith("ao-preview-artifact.") && url.hostname.endsWith(".localhost")) return url.origin;
		url.searchParams.delete("artifactVersion");
		url.searchParams.delete("v");
		url.hash = "";
		return url.toString();
	} catch {
		return undefined;
	}
}

/** `savedVersion` reads that kept version of the file instead of its current content. */
export function artifactContentUrl(sessionId: string, path: string, rawUrl?: string, savedVersion?: number): string | undefined {
	if (!rawUrl) return undefined;
	const versioned = (url: string) => {
		if (savedVersion === undefined) return url;
		const parsed = new URL(url);
		parsed.searchParams.set("artifactVersion", String(savedVersion));
		return parsed.toString();
	};
	try {
		const { hostname } = new URL(rawUrl);
		if (!hostname.startsWith("ao-preview-artifact.") || !hostname.endsWith(".localhost")) return versioned(rawUrl);
		const baseUrl = getApiBaseUrl();
		// Reject dot segments before URL normalization can leave the artifact route.
		if (!baseUrl || !path || path.startsWith("/") || path.includes("\\") || path.split("/").some((part) => part === "." || part === "..")) return undefined;
		const escapedPath = path.split("/").map(encodeURIComponent).join("/");
		return versioned(`${baseUrl}/api/v1/sessions/${encodeURIComponent(sessionId)}/preview/files/${escapedPath}?source=artifact&raw=true`);
	} catch {
		return undefined;
	}
}
