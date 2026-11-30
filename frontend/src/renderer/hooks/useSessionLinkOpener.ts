import { useCallback, useLayoutEffect, useRef } from "react";
import { sessionUiKey } from "../lib/hosts";
import { isPotentialWorkspaceFileLink, isWebLink, openLinkInSystemBrowser, workspaceFilePath } from "../lib/external-link-policy";
import { isAbsoluteFileReference, normalizeWorkspaceFileReference, workspaceFileReferenceLine } from "../lib/workspace-file-path";
import { useUiStore } from "../stores/ui-store";
import type { WorkspaceSession } from "../types/workspace";
import { resolveSessionWorkspacePath } from "./useSessionWorkspaceFiles";

/** Open web links externally and workspace files in the session's Files tab. */
export function useSessionLinkOpener(
	session?: WorkspaceSession,
	workspacePaths: string[] = [],
	onUnownedFile?: (reference: string) => void,
): (uri: string, line?: number) => void {
	const openInspectorFile = useUiStore((state) => state.openInspectorFile);
	const hostId = session?.hostId;
	const sessionId = session?.id;
	const resolutionGeneration = useRef(0);
	// Retire pending lookups on navigation, including away and back to the same session.
	useLayoutEffect(() => () => { resolutionGeneration.current++; }, [sessionId, hostId]);
	return useCallback((uri: string, line?: number) => {
		if (isWebLink(uri)) {
			void openLinkInSystemBrowser(uri);
			return;
		}
		if (!sessionId || uri.trim().startsWith("//")) return;
		const reference = normalizeWorkspaceFileReference(uri);
		const openFile = (path: string) => openInspectorFile(
			sessionUiKey(sessionId, hostId), path, line ?? workspaceFileReferenceLine(uri),
		);
		if (isAbsoluteFileReference(reference)) {
			const generation = resolutionGeneration.current;
			void resolveSessionWorkspacePath(sessionId, reference, hostId).then((resolved) => {
				if (resolutionGeneration.current !== generation) return;
				if (resolved?.kind === "workspace") openFile(resolved.path);
				else onUnownedFile?.(reference);
			});
			return;
		}
		const path = workspaceFilePath(uri, workspacePaths);
		if (path || isPotentialWorkspaceFileLink(uri)) openFile(path ?? reference);
	}, [hostId, onUnownedFile, openInspectorFile, sessionId, workspacePaths]);
}
