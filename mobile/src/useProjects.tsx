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
	const [data, setData] = useState<SnapshotData>();
	const [failure, setFailure] = useState<HostError>();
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
		setData(undefined);
	}, [handle, status === "REVOKED"]);

	useEffect(() => {
		if (!window.aoData || !handle || busy || background || document.hidden || status === "REVOKED") return;
		if (status === "OFFLINE" || status === "ONLINE" && !generation) {
			if (failure?.unsupported || failure?.failure === "LIMIT" || failure?.failure === "IDENTITY" || failure?.status === 421) return;
			const timer = setTimeout(() => {
				if (!document.hidden) callbacks.current.reconnect();
			}, computeSseRetryDelayMs(++retries.current));
			return () => clearTimeout(timer);
		}
		if (status !== "ONLINE" || !generation) return;
		const connection = foreground(window.aoData, { handle, generation }, snapshot => {
			setData(snapshot);
			retries.current = 0;
		}, error => {
			pause();
			setFailure(error);
			if (error.status === 401 || error.status === 403 || error.status === 421 || error.failure === "IDENTITY") setData(undefined);
			if (error.body?.code === "DEVICE_REVOKED" || error.failure === "STORAGE") {
				setData(undefined);
				callbacks.current.revoked(error.failure === "STORAGE");
			}
		});
		current.current = connection;
		setClient(connection);
		return () => connection.close();
	}, [generation, status, handle, busy, failure, background]);

	useEffect(() => {
		function hide() { setBackground(true); pause(); }
		function resume() {
			setBackground(false);
			if (!document.hidden) callbacks.current.reconnect();
		}
		function visibility() { if (document.hidden) hide(); else resume(); }
		document.addEventListener("visibilitychange", visibility);
		window.addEventListener("ao-background", hide);
		window.addEventListener("ao-network", resume);
		return () => {
			document.removeEventListener("visibilitychange", visibility);
			window.removeEventListener("ao-background", hide);
			window.removeEventListener("ao-network", resume);
		};
	}, []);

	return {
		pause, client: active, writable, failure: connectionFailure(failure),
		data: data?.handle === handle && (status === "ONLINE" || status === "OFFLINE") ? data : undefined,
		bind(value?: string) {
			setFailure(undefined);
			if (!document.hidden) bind(value);
		},
	};
}

function connectionFailure(failure?: HostError): { status: Host["status"]; reason: string } | undefined {
	if (!failure) return;
	if (failure.failure === "IDENTITY" || failure.status === 421) {
		return { status: "IDENTITY", reason: "Host identity changed. Verify the address." };
	}
	const reason = failure.unsupported ? `This host doesn’t support ${failure.operation}. Update AO on the host.` :
		failure.failure === "LIMIT" ? "The host response is too large for this phone." :
		failure.status === 401 || failure.status === 403 ? "Access denied. Check this phone’s pairing." :
		"Live updates unavailable.";
	return { status: "OFFLINE", reason };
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
