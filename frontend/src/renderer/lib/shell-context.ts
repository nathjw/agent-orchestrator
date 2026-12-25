import { createContext, useContext } from "react";
import type { DaemonStatus } from "../../shared/daemon-status";
import type { RemoteHost } from "./remote-hosts";

// The thin shell owns connection state and supplies it to shared route views.
export type ShellContextValue = {
	daemonStatus: DaemonStatus;
	workspaceStartupState: "loading" | "ready" | "error";
	openRemoteProjectSettings: (hostId: string, projectId: string) => void;
	remoteHosts?: RemoteHost[];
	openWorkflowExamples?: (hostId: string, projectId: string) => void;
	retryRemoteHosts?: () => void;
};

const ShellContext = createContext<ShellContextValue | null>(null);

export const ShellProvider = ShellContext.Provider;

export function useShell(): ShellContextValue {
	const ctx = useContext(ShellContext);
	if (!ctx) throw new Error("useShell must be used within the _shell layout route");
	return ctx;
}

// Non-throwing variant for components that also render outside the shell
// (e.g. Sidebar in unit tests): returns null instead of throwing.
export function useShellMaybe(): ShellContextValue | null {
	return useContext(ShellContext);
}
