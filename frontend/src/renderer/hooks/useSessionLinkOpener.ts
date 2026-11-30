import { useCallback, useLayoutEffect, useRef } from "react";
import { sessionUiKey } from "../lib/hosts";
import { isPotentialWorkspaceFileLink, isWebLink, openLinkInSystemBrowser, workspaceFilePath } from "../lib/external-link-policy";
import { findWorkspaceFilePath, isAbsoluteFileReference, normalizeWorkspaceFileReference, workspaceFileReferenceLine } from "../lib/workspace-file-path";
import { useUiStore } from "../stores/ui-store";
import type { WorkspaceSession } from "../types/workspace";
import { fetchSessionWorkspaceFiles, resolveSessionWorkspacePath } from "./useSessionWorkspaceFiles";

/** Resolve files against their source session and open them in the owning inspector. */
export function useSessionLinkOpener(
	session?: WorkspaceSession,
	workspacePaths: string[] = [],
	onUnownedFile?: (reference: string, line?: number) => void,
	inspectorSessionId = session?.id,
): {
	openLink: (uri: string, line?: number) => void;
	openFile: (reference: string, line?: number) => void;
} {
	const openInspectorFile = useUiStore((state) => state.openInspectorFile);
	const hostId = session?.hostId;
	const sessionId = session?.id;
	const resolutionGeneration = useRef(0);
	// Retire pending lookups on navigation, including away and back to the same session.
	useLayoutEffect(() => () => { resolutionGeneration.current++; }, [sessionId, hostId, inspectorSessionId]);
	const openFile = useCallback((uri: string, line?: number) => {
		if (!sessionId || !inspectorSessionId || uri.trim().startsWith("//")) return;
		const reference = normalizeWorkspaceFileReference(uri);
		if (!reference) return;
		const generation = ++resolutionGeneration.current;
		const revealFile = (path: string) => {
			if (resolutionGeneration.current !== generation) return;
			openInspectorFile(sessionUiKey(inspectorSessionId, hostId), path, line ?? workspaceFileReferenceLine(uri));
		};
		if (isAbsoluteFileReference(reference)) {
			void resolveSessionWorkspacePath(sessionId, reference, hostId).then((resolved) => {
				if (resolutionGeneration.current !== generation) return;
				if (resolved?.kind === "workspace") revealFile(resolved.path);
				else onUnownedFile?.(reference, line ?? workspaceFileReferenceLine(uri));
			});
			return;
		}
		const matched = findWorkspaceFilePath(reference, workspacePaths);
		if (matched) {
			revealFile(matched);
			return;
		}
		// Turn rows can contain just a basename, even before Chat has loaded its
		// catalog. Refresh the manifest before falling back to the supplied path.
		void fetchSessionWorkspaceFiles(sessionId, "Unable to load workspace files", hostId).then(
			(data) => revealFile(findWorkspaceFilePath(reference, (data.files ?? []).map((file) => file.path)) ?? reference),
			() => revealFile(reference),
		);
	}, [hostId, inspectorSessionId, onUnownedFile, openInspectorFile, sessionId, workspacePaths]);
	const openLink = useCallback((uri: string, line?: number) => {
		if (isWebLink(uri)) {
			void openLinkInSystemBrowser(uri);
			return;
		}
		if (isAbsoluteFileReference(normalizeWorkspaceFileReference(uri))) {
			openFile(uri, line);
			return;
		}
		const path = workspaceFilePath(uri, workspacePaths);
		if (path || isPotentialWorkspaceFileLink(uri)) {
			openFile(path ?? uri, line ?? workspaceFileReferenceLine(uri));
		}
	}, [openFile, workspacePaths]);
	return { openLink, openFile };
}
