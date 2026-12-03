import { useRef, useState } from "react";
import { artifactAtPath } from "../../../../packages/shared/artifacts/deliverables";
import { STANDALONE_WORKSPACE_ID } from "../types/workspace";
import { clientForSessionHost } from "../lib/host-clients";
import { aoBridge } from "../lib/bridge";

export type ArtifactDownloadTarget = {
	hostId?: string;
	sessionId: string;
	path: string;
	version?: number;
	/** Chat links carry their project identity and resolve renames at download time. */
	projectId?: string;
};

export function useArtifactDownload(target?: ArtifactDownloadTarget) {
	const busy = useRef(false);
	const [pending, setPending] = useState(false);
	const [error, setError] = useState("");
	const [saved, setSaved] = useState(false);
	const available = Boolean(target?.hostId);
	const download = async () => {
		if (!target?.hostId || busy.current) return;
		busy.current = true;
		setPending(true);
		setError("");
		setSaved(false);
		try {
			const { hostId, projectId, ...request } = target;
			if (projectId !== undefined) {
				// Read the owning session directly: archived and additional task
				// agents may be absent from the navigation workspace cache.
				const { data, error } = await clientForSessionHost(hostId).GET("/api/v1/sessions/{sessionId}", {
					params: { path: { sessionId: request.sessionId } },
				});
				if (error) throw new Error(error.message ?? "Unable to load the artifact's session.");
				const session = data?.session;
				if (!session || session.id !== request.sessionId || (session.projectId || STANDALONE_WORKSPACE_ID) !== projectId) {
					throw new Error("The artifact's session is unavailable on this host.");
				}
				request.path = artifactAtPath(session.artifactFiles, request.path)?.path ?? request.path;
			}
			const result = await aoBridge.remotes.downloadArtifact(hostId, request);
			setSaved(result.status === "saved");
		} catch (cause) {
			setError(cause instanceof Error ? cause.message : String(cause));
		} finally {
			busy.current = false;
			setPending(false);
		}
	};
	return { available, pending, error, saved, download };
}
