import { isHtmlArtifact } from "../shared/html-artifact";

export type RemoteRenderResource = { renderId: string } | { artifactPath: string; savedVersion?: number; savedFingerprint?: string; entityTag?: string };

/** A render-only origin can serve one GET/HEAD document, never an API prefix. */
export function remoteRenderPath(sessionId: string, resource: RemoteRenderResource): string {
	if (!sessionId || sessionId === "." || sessionId === ".." || /[\\/\u0000-\u001f]/.test(sessionId))
		throw new Error("Invalid render session.");
	const root = `/api/v1/sessions/${encodeURIComponent(sessionId)}`;
	if (
		resource &&
		"renderId" in resource &&
		typeof resource.renderId === "string" &&
		/^[a-zA-Z0-9_-]{1,200}$/.test(resource.renderId)
	)
		return `${root}/renders/${encodeURIComponent(resource.renderId)}`;
	if (resource && "artifactPath" in resource && typeof resource.artifactPath === "string") {
		const parts = resource.artifactPath.split("/");
		const version = resource.savedVersion;
		if (version !== undefined && (!Number.isSafeInteger(version) || version < 1)) throw new Error("Invalid artifact version.");
		if (
			!parts.some((part) => !part || part === "." || part === ".." || /[\\\u0000-\u001f]/.test(part)) &&
			isHtmlArtifact({ path: resource.artifactPath })
		)
			return `${root}/preview/files/${parts.map(encodeURIComponent).join("/")}?source=artifact&raw=true${version === undefined ? "" : `&artifactVersion=${version}`}`;
	}
	throw new Error("Choose a render or an HTML artifact.");
}

export const REMOTE_RENDER_CSP =
	"sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; connect-src 'none'; frame-src 'none'; worker-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'";
