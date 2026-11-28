import type { AddressInfo, Server } from "node:net";

// Shared helpers for the authenticated remote daemon and app-preview proxy.

/** Connection-specific headers: meaningless past one hop, and an HTTP/2 response refuses them. */
export const HOP_BY_HOP_HEADERS = ["connection", "keep-alive", "proxy-connection", "transfer-encoding", "upgrade", "te", "http2-settings"];

/**
 * Listens on loopback at the port a key picks while it is free, else on any
 * port, and returns the port. The port is part of a preview's origin: the
 * same one keeps the preview's storage across restarts.
 */
export async function listenOnStablePort(server: Server, mac: Buffer): Promise<number> {
	const listened = (port: number) => new Promise<boolean>((resolve) => {
		const busy = () => resolve(false);
		server.once("error", busy);
		server.listen(port, "127.0.0.1", () => {
			server.off("error", busy);
			resolve(true);
		});
	});
	if (!(await listened(41000 + (mac.readUInt16BE(0) % 8000))) && !(await listened(0))) {
		throw new Error("could not listen on loopback");
	}
	return (server.address() as AddressInfo).port;
}
