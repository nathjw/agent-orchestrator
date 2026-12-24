export type RemoteHost = {
	hostId: string;
	label: string;
	url: string;
	status: "connecting" | "connected" | "offline";
	revision?: number;
	failureReason?: "unauthorized" | "incompatible" | "identity" | "restart";
};

export function remoteHostStatus(host: RemoteHost): string {
	return host.status === "connected" ? "Connected"
		: host.status === "connecting" ? "Connecting…"
		: host.failureReason === "restart" ? "Reconnecting after update"
		: host.failureReason === "identity" ? "Host identity changed"
		: host.failureReason === "unauthorized" ? "Password rejected"
		: host.failureReason === "incompatible" ? "Update AO" : "Offline";
}

export const HOST_CHECK_EVENT = "ao:remote-host-check";

export function requestRemoteHostCheck(hostId: string): void {
	window.dispatchEvent(new CustomEvent<string>(HOST_CHECK_EVENT, { detail: hostId }));
}
