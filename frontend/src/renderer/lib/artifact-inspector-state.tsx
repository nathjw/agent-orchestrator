import { createContext, useContext, useState, type ReactNode } from "react";
import { sessionUiKey } from "./hosts";

export type ArtifactEditDraft = { content: string; fileFingerprint?: string };
export type ArtifactSelection = {
	path: string;
	artifactId?: string;
	projectId?: string;
	savedVersion?: number;
	savedFingerprint?: string;
};
/** The library owns its viewer independently of the active session inspector. */
export const OpenLibraryArtifact = createContext<((sessionId: string, artifact: ArtifactSelection) => void) | undefined>(undefined);

type OwnerState = {
	selection: ArtifactSelection | null;
	requestKey?: number;
	drafts: Map<string, ArtifactEditDraft>;
};
const ArtifactInspectorState = createContext<Map<string, OwnerState> | undefined>(undefined);

/** Drafts live for this mounted task inspector, never in persistent storage. */
export function ArtifactInspectorStateProvider({ children }: { children: ReactNode }) {
	const [owners] = useState(() => new Map<string, OwnerState>());
	return <ArtifactInspectorState.Provider value={owners}>{children}</ArtifactInspectorState.Provider>;
}

export function useArtifactInspectorState(sessionId: string, hostId?: string) {
	const owners = useContext(ArtifactInspectorState);
	if (!owners) return undefined;
	const key = sessionUiKey(sessionId, hostId);
	let state = owners.get(key);
	if (!state) {
		state = { selection: null, drafts: new Map() };
		owners.set(key, state);
	}
	return state;
}
