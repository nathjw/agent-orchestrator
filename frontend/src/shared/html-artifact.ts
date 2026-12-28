/** Only call for artifact resources. Workspace files and attachments keep their own semantics. */
export function isHtmlArtifact({ path, kind }: { path: string; kind?: string }): boolean {
	return kind === "html" || /\.html?$/i.test(path);
}

export const MAX_HTML_ARTIFACT_BYTES = 50 * 1024 * 1024;
