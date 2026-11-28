import { createContext, useContext } from "react";
import type { components } from "../../api/schema";
import type { DaemonStatus } from "../../shared/daemon-status";
import type { RemoteHost } from "./remote-hosts";

// The thin shell owns connection state and supplies it to shared route views.
export type ShellContextValue = {
	daemonStatus: DaemonStatus;
	workspaceStartupState: "loading" | "ready" | "error";
	createProject: (input: {
		path: string;
		workerAgent: string;
		orchestratorAgent: string;
		reviewerAgent?: string;
		trackerIntake?: components["schemas"]["TrackerIntakeConfig"];
		asWorkspace?: boolean;
	}) => Promise<void>;
	cloneProject: (input: {
		remoteUrl: string;
		destinationParent: string;
		workerAgent: string;
		orchestratorAgent: string;
		reviewerAgent?: string;
		trackerIntake?: components["schemas"]["TrackerIntakeConfig"];
	}) => Promise<void>;
	initializeProjectRepository: (path: string) => Promise<void>;
	openRemoteProjectSettings: (hostId: string, projectId: string) => void;
	remoteHosts?: RemoteHost[];
	retryRemoteHosts?: () => void;
	/** Removes a project the way the sidebar's Remove project does, after its confirm. */
	removeProject?: (projectId: string, cloud: boolean) => void;
	/** Navigate to a project's board, e.g. a cloud project just created. */
	openProject?: (projectId: string) => void;
	validateImport?: (input: {
		path: string;
		importKind: "project" | "workspace";
	}) => Promise<components["schemas"]["ImportValidationResult"]>;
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
