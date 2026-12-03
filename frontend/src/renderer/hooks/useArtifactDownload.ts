import { useRef, useState } from "react";
import { aoBridge } from "../lib/bridge";

export type ArtifactDownloadTarget = { hostId?: string; sessionId: string; path: string; version?: number };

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
			const { hostId, ...request } = target;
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
