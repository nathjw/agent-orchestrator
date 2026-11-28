// The `service` field every genuine AO daemon stamps on its health payloads.
export const DAEMON_SERVICE_NAME = "agent-orchestrator-daemon";

export type DaemonProbe = {
	status: string;
	service: string;
	pid: number;
	executablePath?: string;
	workingDirectory?: string;
	startupWorkingDirectory?: string;
	/** Stable outer .AppImage path (AO_APPIMAGE), present only when the daemon's launcher runs under AppImage. */
	appImagePath?: string;
	/** The daemon also serves [::1] at its port; absent from an older daemon. */
	ipv6Loopback?: boolean;
};

/**
 * Validate a /healthz or /readyz JSON body against the daemon contract. Returns
 * the typed probe, or null when the body is the wrong shape, status, or service
 * (e.g. some unrelated server happens to occupy the port).
 */
export function parseDaemonProbe(endpoint: "healthz" | "readyz", body: unknown): DaemonProbe | null {
	if (typeof body !== "object" || body === null) return null;
	const candidate = body as Partial<DaemonProbe>;
	if (candidate.status !== (endpoint === "healthz" ? "ok" : "ready")) return null;
	if (candidate.service !== DAEMON_SERVICE_NAME) return null;
	if (typeof candidate.pid !== "number" || !Number.isInteger(candidate.pid)) return null;
	return {
		status: candidate.status,
		service: candidate.service,
		pid: candidate.pid,
		executablePath: typeof candidate.executablePath === "string" ? candidate.executablePath : undefined,
		workingDirectory: typeof candidate.workingDirectory === "string" ? candidate.workingDirectory : undefined,
		startupWorkingDirectory:
			typeof candidate.startupWorkingDirectory === "string" ? candidate.startupWorkingDirectory : undefined,
		appImagePath: typeof candidate.appImagePath === "string" ? candidate.appImagePath : undefined,
		...(candidate.ipv6Loopback === true ? { ipv6Loopback: true } : {}),
	};
}

