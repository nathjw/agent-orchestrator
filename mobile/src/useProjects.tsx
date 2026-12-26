import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { computeSseRetryDelayMs } from "../../frontend/src/renderer/lib/sse-backoff";
import type { Host } from "./hosts";
import { HostError, type PairedClient } from "./client";
import { foreground, type SnapshotData } from "./foreground";

const disconnected = () => () => {};

export function useProjects(host: Host | undefined, busy: string, reconnect: () => void, revoked: (storageFailed: boolean) => void) {
	const [generation, bind] = useState<string>();
	const [client, setClient] = useState<PairedClient>();
	const writable = useSyncExternalStore(client?.observeReadiness ?? disconnected, () => client?.writable ?? false);
	const current = useRef<PairedClient | undefined>(undefined);
	const [data, setData] = useState<SnapshotData>();
	const [failure, setFailure] = useState<HostError>();
	const retries = useRef(0);
	const handle = host?.handle;
	const status = host?.status;
	const callbacks = useRef({ reconnect, revoked });
	callbacks.current = { reconnect, revoked };
	const [background, setBackground] = useState(document.hidden);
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
		pause, client, writable, failure, data: data?.handle === handle && status !== "REVOKED" ? data : undefined,
		bind(value?: string) {
			setFailure(undefined);
			if (!document.hidden) bind(value);
		},
	};
}

export function ProjectList({ feed }: { feed: ReturnType<typeof useProjects> }) {
	const { data, client, writable, failure } = feed;
	const reason = failure?.unsupported ? `This host doesn’t support ${failure.operation}. Update AO on the host.` :
		failure?.failure === "LIMIT" ? "The host response is too large for this phone." :
		failure?.failure === "IDENTITY" || failure?.status === 421 ? "Host identity changed. Verify the address." :
		failure ? "Live updates unavailable." : "";
	if (!data && !client && !reason) return null;
	return <div className="projects" role="region" aria-label="Projects">
		<h2>Projects</h2>
		<div role="status">
			{reason && <p>{reason}</p>}
			{data ? <small>{!writable && "Last known data · Drafts only · "}
				Last synced {new Date(data.synced).toLocaleString()}</small> : client && "Loading projects…"}
		</div>
		{data?.projects.length === 0 && <p>No projects on this host.</p>}
		{data?.projects.map(project => <div className="hint" key={project.id}>
			<span><strong>{project.name}</strong><small>{project.id}{project.archivedAt ? " · Archived" : ""}</small></span>
		</div>)}
	</div>;
}
