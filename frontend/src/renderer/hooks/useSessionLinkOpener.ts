import { useCallback, useLayoutEffect, useRef } from "react";
import { sessionUiKey } from "../lib/hosts";
import { isPotentialWorkspaceFileLink, isWebLink, openLinkInSystemBrowser, workspaceFilePath } from "../lib/external-link-policy";
import { isAbsoluteFileReference, normalizeWorkspaceFileReference, workspaceFileReferenceLine } from "../lib/workspace-file-path";
import { useUiStore } from "../stores/ui-store";
import type { WorkspaceSession } from "../types/workspace";
import { resolveSessionWorkspacePath } from "./useSessionWorkspaceFiles";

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
		const revealFile = (path: string) => openInspectorFile(
			sessionUiKey(inspectorSessionId, hostId), path, line ?? workspaceFileReferenceLine(uri),
		);
		if (isAbsoluteFileReference(reference)) {
			const generation = resolutionGeneration.current;
			void resolveSessionWorkspacePath(sessionId, reference, hostId).then((resolved) => {
				if (resolutionGeneration.current !== generation) return;
				if (resolved?.kind === "workspace") revealFile(resolved.path);
				else onUnownedFile?.(reference, line ?? workspaceFileReferenceLine(uri));
			});
			return;
		}
		// Explicit file actions (diff rows, attachments) already identify a file.
		// They must work for extensionless paths and without a loaded catalog.
		revealFile(reference);
	}, [hostId, inspectorSessionId, onUnownedFile, openInspectorFile, sessionId]);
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
