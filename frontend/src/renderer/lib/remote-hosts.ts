export type RemoteHost = {
	hostId: string;
	label: string;
	url: string;
	status: "connecting" | "connected" | "offline";
	failureReason?: "unauthorized" | "incompatible" | "identity" | "restart";
};

export const HOST_CHECK_EVENT = "ao:remote-host-check";

export function requestRemoteHostCheck(hostId: string): void {
	window.dispatchEvent(new CustomEvent<string>(HOST_CHECK_EVENT, { detail: hostId }));
}
