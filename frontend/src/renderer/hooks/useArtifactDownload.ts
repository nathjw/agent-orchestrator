import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { artifactAtPath } from "../../../../packages/shared/artifacts/deliverables";
import { STANDALONE_WORKSPACE_ID } from "../types/workspace";
import { clientForSessionHost } from "../lib/host-clients";
import { appI18n } from "../i18n";
import { useUiStore } from "../stores/ui-store";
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
	const feedbackGeneration = useRef(0);
	const reset = useCallback(() => {
		feedbackGeneration.current += 1;
		setError("");
		setSaved(false);
	}, []);
	useLayoutEffect(() => {
		reset();
		// An earlier target's in-flight result must not restore cleared feedback.
		return () => { feedbackGeneration.current += 1; };
	}, [reset, target?.hostId, target?.projectId, target?.sessionId, target?.path, target?.version]);
	useEffect(() => {
		if (!error) return;
		// Every surface, including standalone buttons and chat links, clears
		// failures without requiring another transfer or a component remount.
		const timer = setTimeout(reset, 5_000);
		return () => clearTimeout(timer);
	}, [error, reset]);
	const available = Boolean(target?.hostId);
	const download = async () => {
		if (!target?.hostId || busy.current) return;
		busy.current = true;
		setPending(true);
		reset();
		const generation = feedbackGeneration.current;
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
			if (generation === feedbackGeneration.current) setSaved(result.status === "saved");
		} catch (cause) {
			const message = cause instanceof Error ? cause.message : String(cause);
			if (generation === feedbackGeneration.current) setError(message);
			// Main owns the transfer after the Save dialog; navigation must not
			// hide its outcome. Identify the initiating artifact, not today's view.
			const name = target.version === undefined ? target.path : `${target.path} · v${target.version}`;
			useUiStore.getState().showGlobalToast(appI18n.t("artifacts.downloadFailed", { name }), `${target.hostId} · ${target.sessionId}\n${message}`, {
				tone: "error", placement: "top-center", dismissible: true, durationMs: 0,
				dedupeKey: JSON.stringify(["artifact-download", target.hostId, target.sessionId, target.path, target.version]),
			});
		} finally {
			busy.current = false;
			setPending(false);
		}
	};
	return { available, pending, error, saved, download, reset };
}
