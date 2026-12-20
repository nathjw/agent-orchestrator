import type { DaemonStatus } from "../../shared/daemon-status";

export function daemonFailureMessage(status: DaemonStatus): string {
	// Prefer the daemon-provided English diagnostic when present.
	if (status.message) return status.message;
	if (status.state === "starting") return "Orchestrator daemon is starting.";
	return "Daemon is not ready.";
}
