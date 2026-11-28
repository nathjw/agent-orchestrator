import { useCallback, useEffect, useRef, useState } from "react";
import { aoBridge } from "../../renderer/lib/bridge";
import { connectedHosts, connectHost, disconnectHost } from "../../renderer/lib/host-clients";
import { HOST_CHECK_EVENT, type RemoteHost } from "../../renderer/lib/remote-hosts";

export const HOSTS_CHANGED = "ao:remote-hosts-changed";
export function requestRemoteHostsRefresh() {
	window.dispatchEvent(new Event(HOSTS_CHANGED));
}

/** One owner of the saved list and reconnection lifecycle, independent of Cloud. */
export function useHosts() {
	const [hosts, setHosts] = useState<RemoteHost[]>([]);
	const [listed, setListed] = useState(false);
	const [error, setError] = useState("");
	const generation = useRef(0);
	const refreshing = useRef(false);
	const refresh = useCallback(async () => {
		if (refreshing.current) return;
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
				saved.map((host) => ({
					...host,
					status: previous.find((old) => old.hostId === host.hostId)?.status ?? "connecting",
				})),
			);
			await Promise.all(
				saved.map(async (host) => {
					try {
						await connectHost(host.url, host.hostId, () => current === generation.current);
						if (current === generation.current)
							setHosts((list) =>
								list.map((item) =>
									item.hostId === host.hostId ? { ...item, status: "connected", failureReason: undefined } : item,
								),
							);
					} catch (cause) {
						if (current !== generation.current) return;
						await disconnectHost(host.hostId);
						const message = cause instanceof Error ? cause.message : "";
						setHosts((list) =>
							list.map((item) =>
								item.hostId === host.hostId
									? {
											...item,
											status: "offline",
											failureReason: message.endsWith("unauthorized")
												? "unauthorized"
												: message.endsWith("incompatible")
													? "incompatible"
													: undefined,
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
		window.addEventListener(HOST_CHECK_EVENT, update);
		return () => {
			generation.current++;
			clearInterval(timer);
			window.removeEventListener(HOSTS_CHANGED, update);
			window.removeEventListener("online", update);
			window.removeEventListener(HOST_CHECK_EVENT, update);
		};
	}, [refresh]);
	return { hosts, listed, error, refresh };
}
