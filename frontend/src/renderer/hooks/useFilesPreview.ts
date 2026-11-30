import { useRef, useState } from "react";
import type { FileOpenOptions } from "../components/FileContentPane";

/** Active selection shared by the docked and maximized Files viewers. */
export function useFilesPreview(sessionKey: string) {
	const [selectedPath, setSelectedPath] = useState<string | null>(null);
	const [previewRequest, setPreviewRequest] = useState<(FileOpenOptions & { key: number }) | null>(null);
	const previewSequence = useRef(0);
	const [selectionSessionKey, setSelectionSessionKey] = useState(sessionKey);
	// Reset before children commit, so their new-session navigation is not
	// cleared afterward by an owner layout effect.
	if (selectionSessionKey !== sessionKey) {
		setSelectionSessionKey(sessionKey);
		setSelectedPath(null);
		setPreviewRequest(null);
	}
	return { selectedPath, setSelectedPath, previewRequest, setPreviewRequest, previewSequence };
}
