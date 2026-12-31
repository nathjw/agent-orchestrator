import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { computeSseRetryDelayMs } from "../../frontend/src/renderer/lib/sse-backoff";
import type { Host } from "./hosts";
import { HostError, type PairedClient } from "./client";
import { foreground, type SnapshotData } from "./foreground";

const disconnected = () => () => {};

export function useProjects(host: Host | undefined, busy: string, reconnect: () => void, revoked: (storageFailed: boolean) => void) {
	const [generation, bind] = useState<string>();
	const [client, setClient] = useState<PairedClient>();
	const current = useRef<PairedClient | undefined>(undefined);
	// A successful host probe alone cannot retire a loss. Keep it with the
	// cached snapshot until the replacement feed actually reconciles.
	const [cached, cache] = useState<{ data: SnapshotData; signal: AbortSignal; loss?: HostError | "OFFLINE" }>();
	const [failure, setFailure] = useState<HostError>();
	const malformed = failure?.failure === "MALFORMED";
	const retryBlocked = malformed || failure?.unsupported || failure?.failure === "LIMIT" || failure?.failure === "IDENTITY" || failure?.status === 421;
	const retries = useRef(0);
	const handle = host?.handle;
	const status = host?.status;
	const callbacks = useRef({ reconnect, revoked });
	callbacks.current = { reconnect, revoked };
	const [background, setBackground] = useState(document.hidden);
	const active = client?.scope.handle === handle && client?.scope.generation === generation &&
		status === "ONLINE" && !busy && !background ? client : undefined;
	const writable = useSyncExternalStore(active?.observeReadiness ?? disconnected, () => active?.writable ?? false);
	function pause() {
		current.current?.close();
		current.current = undefined;
		setClient(undefined);
		bind(undefined);
	}

	useEffect(() => {
		retries.current = 0;
		setFailure(undefined);
		cache(undefined);
	}, [handle, status === "REVOKED"]);

	useEffect(() => {
		if (!window.aoData || !handle || busy || background || document.hidden || status === "REVOKED") return;
		if (status === "OFFLINE" || status === "ONLINE" && !generation) {
			if (retryBlocked) return;
			const timer = setTimeout(() => {
				if (!document.hidden) callbacks.current.reconnect();
			}, computeSseRetryDelayMs(++retries.current));
			return () => clearTimeout(timer);
		}
		if (status !== "ONLINE" || !generation) return;
		const connection = foreground(window.aoData, { handle, generation }, snapshot => {
			cache({ data: snapshot, signal: connection.signal });
			retries.current = 0;
		}, error => {
			pause();
			setFailure(error);
			if (error.status === 401 || error.status === 403 || error.status === 421 || error.failure === "IDENTITY") cache(undefined);
			else cache(old => old && { ...old, loss: error });
			if (error.body?.code === "DEVICE_REVOKED" || error.failure === "STORAGE") {
				cache(undefined);
				callbacks.current.revoked(error.failure === "STORAGE");
			}
		});
		current.current = connection;
		setClient(connection);
		return () => connection.close();
	}, [generation, status, handle, busy, failure, retryBlocked, background]);

	useEffect(() => {
		function hide() { setBackground(true); pause(); }
		function resume() {
			if (document.hidden) return;
			setBackground(false);
			if (!malformed) callbacks.current.reconnect();
		}
		function revocationFailed() {
			pause();
			cache(undefined);
			callbacks.current.revoked(true);
		}
		function visibility() { if (document.hidden) hide(); else resume(); }
		document.addEventListener("visibilitychange", visibility);
		window.addEventListener("ao-background", hide);
		window.addEventListener("ao-network", resume);
		window.addEventListener("ao-revocation-storage-failure", revocationFailed);
		return () => {
			document.removeEventListener("visibilitychange", visibility);
			window.removeEventListener("ao-background", hide);
			window.removeEventListener("ao-network", resume);
			window.removeEventListener("ao-revocation-storage-failure", revocationFailed);
		};
	}, [malformed]);

	const snapshot = cached?.data.handle === handle && (status === "ONLINE" || status === "OFFLINE") ? cached : undefined;
	const checking = background || !!busy || status === "ONLINE" && !!generation &&
		(!writable || active?.signal !== snapshot?.signal);
	return {
		pause, client: snapshot && snapshot.signal !== active?.signal ? undefined : active,
		writable, background, checking, retryBlocked, failure: connectionFailure(failure),
		accessLost: failure?.status === 401 || failure?.status === 403 || failure?.failure === "STORAGE",
		data: snapshot?.data, offline: status === "OFFLINE" || !!snapshot?.loss,
		warning: snapshot?.loss instanceof HostError ? connectionFailure(snapshot.loss)?.warning : undefined,
		bind(value?: string, next?: Host) {
			if (next?.handle !== handle || next?.status !== "ONLINE" && next?.status !== "OFFLINE") cache(undefined);
			else if (next.status === "OFFLINE") cache(old => old && { ...old, loss: old.loss ?? "OFFLINE" });
			setFailure(undefined);
			if (!document.hidden) bind(value);
		},
	};
}

function connectionFailure(failure?: HostError): { status: Host["status"]; reason: string; warning?: string } | undefined {
	if (!failure) return;
	if (failure.failure === "IDENTITY" || failure.status === 421) {
		return { status: "IDENTITY", reason: "Host identity changed. Verify the address." };
	}
	const warning = failure.unsupported ? `This host doesn’t support ${failure.operation}. Update AO on the host.` :
		failure.failure === "MALFORMED" ? "The host returned invalid data." :
		failure.failure === "LIMIT" ? "The host response is too large for this phone." :
		failure.status === 401 || failure.status === 403 ? "Access denied. Check this phone’s pairing." :
		undefined;
	return { status: "OFFLINE", warning, reason: warning ?? "Live updates unavailable." };
}

export function ProjectStatus({ feed }: { feed: ReturnType<typeof useProjects> }) {
	const { data, client, writable, failure } = feed;
	const reason = failure?.reason;
	if (!data && !client && !reason) return null;
	return <div role="status">
		{reason && <p>{reason}</p>}
		{data ? <small>{!writable && "Last known data · Drafts only · "}
			Last synced {new Date(data.synced).toLocaleString()}</small> : client && "Loading projects…"}
	</div>;
}
