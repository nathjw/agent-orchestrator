import { previewHostForSession } from "../main/remote-proxy";

/** Map only this session's artifact files onto its already authenticated API.
 * The renderer never gains access to preview origins or arbitrary local URLs.
 */
export function thinArtifactUrl(apiBase: string, sessionId: string, source: string): string {
	const url = new URL(source);
	if (url.protocol !== "http:" || url.username || url.password || url.hostname !== previewHostForSession(sessionId, "ao-preview-artifact")) {
		throw new Error("Only this session's artifact files can be opened.");
	}
	// Inspect the original path: URL.pathname already normalizes dot segments.
	const rawPath = /^http:\/\/[^/?#]+\/([^?#]*)/.exec(source)?.[1];
	if (!rawPath) throw new Error("An artifact file path is required.");
	const parts = rawPath.split("/").map(decodeURIComponent);
	if (parts.some((part) => !part || part === "." || part === ".." || /[\\/\u0000-\u001f\u007f]/.test(part))) {
		throw new Error("Invalid artifact path.");
	}
	const query = new URLSearchParams({ source: "artifact", raw: "true" });
	const version = url.searchParams.get("artifactVersion");
	if (version !== null) {
		if (!/^[1-9]\d*$/.test(version)) throw new Error("Invalid artifact version.");
		query.set("artifactVersion", version);
	}
	return `${apiBase}/api/v1/sessions/${encodeURIComponent(sessionId)}/preview/files/${parts.map(encodeURIComponent).join("/")}?${query}`;
}
