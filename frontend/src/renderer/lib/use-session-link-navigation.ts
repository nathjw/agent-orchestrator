import { useQueryClient } from "@tanstack/react-query";
import { useRouter, type RouterHistory } from "@tanstack/react-router";
import { useCallback, useMemo, useSyncExternalStore } from "react";
import { useCloudProjectsQuery, useCloudSessionsQuery, remoteWorkspaceQueryKey, toCloudWorkspace, useWorkspaceQuery } from "../hooks/useWorkspaceQuery";
import { useCloudOrg } from "../hooks/useCloudOrg";
import { useUiStore } from "../stores/ui-store";
import { STANDALONE_WORKSPACE_ID, type WorkspaceSummary } from "../types/workspace";
import { clientForSessionHost } from "./host-clients";
import { LOCAL_HOST } from "./hosts";
import { useNavigateToSession } from "./navigate-to-session";
import { parseArtifactLink, parseSessionLink, resolveSessionLink } from "./session-links";

function openAgentArtifactLibrary(history: RouterHistory, hostId: string, projectId: string | undefined, sessionId: string, path: string) {
	const project = projectId && projectId !== STANDALONE_WORKSPACE_ID ? `/project/${encodeURIComponent(projectId)}` : "";
	const search = new URLSearchParams({ owner: sessionId, path });
	history.push(`/host/${encodeURIComponent(hostId)}${project}/artifacts?${search}`);
}

export type SessionLinkSource = {
	ready: boolean;
	isLoading: boolean;
	isError: boolean;
	workspaces: WorkspaceSummary[];
};

function useLocalLinkSource(_hostId: string): SessionLinkSource {
	const query = useWorkspaceQuery({ includeCloud: false });
	return { ready: query.isSuccess, isLoading: query.isLoading, isError: query.isError, workspaces: query.data ?? [] };
}

function useCloudLinkSource(_hostId: string): SessionLinkSource {
	const projects = useCloudProjectsQuery();
	const sessions = useCloudSessionsQuery();
	const { org, ready: orgReady } = useCloudOrg();
	const workspaces = useMemo(() => {
		if (!org?.id) return [];
		return (projects.data ?? []).map((project) => toCloudWorkspace(project, sessions.data ?? [], org.id));
	}, [org?.id, projects.data, sessions.data]);
	return {
		ready: orgReady && Boolean(org?.id) && projects.isSuccess && sessions.isSuccess,
		// Signed out means the source is absent, not that it is on its way.
		isLoading: orgReady && (projects.isLoading || sessions.isLoading),
		isError: projects.isError || sessions.isError,
		workspaces,
	};
}

function useRemoteLinkSource(hostId: string): SessionLinkSource {
	const queryClient = useQueryClient();
	const subscribe = useCallback((notify: () => void) => queryClient.getQueryCache().subscribe(notify), [queryClient]);
	const state = useSyncExternalStore(
		subscribe,
		() => queryClient.getQueryState<WorkspaceSummary[]>(remoteWorkspaceQueryKey(hostId)),
	);
	return {
		ready: state?.status === "success",
		// A host with no running query never settles on its own, so only a live fetch counts as loading.
		isLoading: state?.status === "pending" && state.fetchStatus !== "idle",
		isError: state?.status === "error",
		workspaces: state?.data ?? [],
	};
}

export function useSessionLinkSource(sourceHostId?: string, sourceKind?: "cloud"): SessionLinkSource {
	const remoteHostId = sourceHostId && sourceHostId !== LOCAL_HOST ? sourceHostId : undefined;
	const useSource = remoteHostId ? useRemoteLinkSource : sourceKind === "cloud" ? useCloudLinkSource : useLocalLinkSource;
	return useSource(remoteHostId ?? "");
}

export function useSessionLinkNavigation(sourceHostId?: string, sourceKind?: "cloud"): (url: string) => boolean {
	const router = useRouter();
	const remoteHostId = sourceHostId && sourceHostId !== LOCAL_HOST ? sourceHostId : undefined;
	const source = useSessionLinkSource(sourceHostId, sourceKind);
	const navigateToSession = useNavigateToSession();
	const showGlobalToast = useUiStore((state) => state.showGlobalToast);
	const requestWorkspaceFileOpen = useUiStore((state) => state.requestWorkspaceFileOpen);
	return useCallback((url: string) => {
		const artifact = parseArtifactLink(url);
		const target = parseSessionLink(url) ?? artifact;
		if (!target) {
			showGlobalToast("This Orchestrator-managed session link is malformed or unsupported.", undefined, {
				tone: "error",
				placement: "top-center",
				dismissible: true,
				dedupeKey: "session-link:error",
			});
			return false;
		}
		if (!source.ready) {
			showGlobalToast(`Orchestrator could not verify that session. Check the ${remoteHostId ? "host" : sourceKind === "cloud" ? "Cloud" : "daemon"} connection and try again.`, undefined, {
				tone: "error",
				placement: "top-center",
				dismissible: true,
				dedupeKey: "session-link:error",
			});
			return false;
		}
		const resolved = resolveSessionLink(url, source.workspaces);
		if (!resolved) {
			// Navigation intentionally omits task agents and archived sessions.
			// An explicit link is verified by its owning daemon, not that list.
			if (remoteHostId) {
				void (async () => {
					try {
						const { data, error } = await clientForSessionHost(remoteHostId).GET("/api/v1/sessions/{sessionId}", { params: { path: { sessionId: target.sessionId } } });
						const session = data?.session;
						if (error || !session || session.id !== target.sessionId || (session.projectId || STANDALONE_WORKSPACE_ID) !== target.projectId) throw new Error("Unverified session");
						if (session.isTerminated && !artifact && !session.taskParentId) throw new Error("Archived session");
						if (artifact && session.taskParentId && import.meta.env.VITE_AO_THIN_CLIENT === "1") {
							// The lead inspector owns its own artifacts; open the verified
							// child's library directly, including retained archived output.
							openAgentArtifactLibrary(router.history, remoteHostId, session.projectId, session.id, artifact.path);
						} else {
							if (artifact) requestWorkspaceFileOpen(session.id, artifact.path, remoteHostId, "artifact");
							navigateToSession(target.projectId, session.id, remoteHostId);
						}
					} catch {
						showGlobalToast("That session is missing or is not accessible on this host.", undefined, { tone: "error", placement: "top-center", dismissible: true, dedupeKey: "session-link:error" });
					}
				})();
				return true;
			}
			showGlobalToast("That session is missing or is not accessible in this Orchestrator workspace.", undefined, {
				tone: "error",
				placement: "top-center",
				dismissible: true,
				dedupeKey: "session-link:error",
			});
			return false;
		}
		// A terminated session's artifacts are still served, so its artifact links still open.
		if (resolved.isTerminated && !artifact && !resolved.taskParentId) {
			showGlobalToast(`Session ${resolved.sessionId} is terminated`, undefined, {
				placement: "top-center",
				dismissible: true,
				durationMs: 5_000,
				dedupeKey: `session-link:${remoteHostId ? `${remoteHostId}:` : ""}${resolved.projectId}:${resolved.sessionId}`,
			});
			return false;
		}
		if (artifact && resolved.taskParentId && remoteHostId && import.meta.env.VITE_AO_THIN_CLIENT === "1") {
			openAgentArtifactLibrary(router.history, remoteHostId, resolved.projectId, resolved.sessionId, artifact.path);
			return true;
		}
		if (artifact) requestWorkspaceFileOpen(resolved.sessionId, artifact.path, remoteHostId, "artifact");
		if (remoteHostId) navigateToSession(resolved.projectId, resolved.sessionId, remoteHostId);
		else navigateToSession(resolved.projectId, resolved.sessionId);
		return true;
	}, [navigateToSession, remoteHostId, requestWorkspaceFileOpen, showGlobalToast, source, sourceKind, router]);
}
