import { useCallback, useEffect, useRef, useState } from "react";
import { aoBridge } from "../../renderer/lib/bridge";
import { connectedHosts, connectHost, connectionRevisionForHost, disconnectHost } from "../../renderer/lib/host-clients";
import { HOST_CHECK_EVENT } from "../../renderer/lib/remote-hosts";
import { DaemonUpdates, type DaemonHost } from "./daemon-updates";

export const HOSTS_CHANGED = "ao:remote-hosts-changed";
export function requestRemoteHostsRefresh() {
	window.dispatchEvent(new Event(HOSTS_CHANGED));
}

function failureReason(cause: unknown, host: DaemonHost): DaemonHost["failureReason"] {
	// A later timeout cannot reauthorize access to the rejected host's cached data.
	// A successful connect clears this reason and establishes a new revision.
	if (host.failureReason === "unauthorized") return "unauthorized";
	const message = cause instanceof Error ? cause.message : "";
	if (message.includes("identity changed")) return "identity";
	if (message.endsWith("unauthorized")) return "unauthorized";
	if (message.endsWith("incompatible")) return "incompatible";
	if (host.updates?.snapshot().status?.phase === "switching") return "restart";
	return undefined;
}

/** One owner of the saved list and reconnection lifecycle, independent of Cloud. */
export function useHosts() {
	const [hosts, setHosts] = useState<DaemonHost[]>([]);
	const [listed, setListed] = useState(false);
	const [error, setError] = useState("");
	const generation = useRef(0);
	const refreshing = useRef(false);
	const queued = useRef(false);
	const refresh = useCallback(async function runRefresh(): Promise<void> {
		// A handoff can arrive after the saved-list read of an in-flight refresh.
		if (refreshing.current) {
			queued.current = true;
			return;
		}
		refreshing.current = true;
		const current = ++generation.current;
		try {
			const saved = await aoBridge.remotes.list();
			if (current !== generation.current) return;
			setError("");
			setListed(true);
			await Promise.all(
				connectedHosts()
					.filter((id) => !saved.some((host) => host.hostId === id))
					.map(disconnectHost),
			);
			setHosts((previous) =>
				saved.map((host) => {
					const existing = previous.find(old => old.hostId === host.hostId && old.url === host.url);
					return existing ? { ...existing, ...host } : {
						...host, status: "connecting", updates: new DaemonUpdates(host.hostId, host.url),
					};
				}),
			);
			await Promise.all(
				saved.map(async (host) => {
					try {
						await connectHost(host.url, host.hostId, () => current === generation.current);
						if (current === generation.current) {
							const revision = connectionRevisionForHost(host.hostId);
							setHosts((list) =>
								list.map((item) =>
									item.hostId === host.hostId ? { ...item, status: "connected", revision, failureReason: undefined } : item,
								),
							);
						}
					} catch (cause) {
						if (current !== generation.current) return;
						await disconnectHost(host.hostId);
						setHosts((list) =>
							list.map((item) =>
								item.hostId === host.hostId
									? {
											...item,
											status: "offline",
											failureReason: failureReason(cause, item),
										}
									: item,
							),
						);
					}
				}),
			);
		} catch (cause) {
			if (current === generation.current) {
				setListed(true);
				setError(cause instanceof Error ? cause.message : "Could not read saved hosts.");
			}
		} finally {
			refreshing.current = false;
			if (queued.current) {
				queued.current = false;
				void runRefresh();
			}
		}
	}, []);
	useEffect(() => {
		void refresh();
		const update = () => {
			if (!document.hidden) void refresh();
		};
		const timer = window.setInterval(update, 15_000);
		window.addEventListener(HOSTS_CHANGED, update);
		window.addEventListener("online", update);
		document.addEventListener("visibilitychange", update);
		window.addEventListener(HOST_CHECK_EVENT, update);
		return () => {
			queued.current = false;
			generation.current++;
			clearInterval(timer);
			window.removeEventListener(HOSTS_CHANGED, update);
			window.removeEventListener("online", update);
			document.removeEventListener("visibilitychange", update);
			window.removeEventListener(HOST_CHECK_EVENT, update);
		};
	}, [refresh]);
	return { hosts, listed, error, refresh };
}
