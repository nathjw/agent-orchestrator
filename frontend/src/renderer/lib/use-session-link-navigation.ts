import { referenceOwnerQuery } from "./use-artifact-reference";
import { artifactSelection, artifactReference, resolveResourceReference } from "./artifact-reference";
import { useQueryClient } from "@tanstack/react-query";
import { useRouter, type RouterHistory } from "@tanstack/react-router";
import { useCallback, useSyncExternalStore } from "react";
import { remoteWorkspaceQueryKey, useWorkspaceQuery } from "../hooks/useWorkspaceQuery";
import { useUiStore } from "../stores/ui-store";
import { STANDALONE_WORKSPACE_ID, type WorkspaceSummary } from "../types/workspace";
import { baseUrlForHost, connectionRevisionForHost, clientForSessionHost } from "./host-clients";
import { LOCAL_HOST } from "./hosts";
import { useNavigateToSession } from "./navigate-to-session";
import { parseArtifactLink, parseSessionLink, resolveSessionLink } from "./session-links";

// Route straight to the parent so an already-open agent keeps its transcript
// and does not consume an artifact request before an intermediate route unmounts.
function openTaskAgentArtifact(history: RouterHistory, hostId: string, projectId: string | undefined, parentId: string, agentId: string) {
	const project = projectId && projectId !== STANDALONE_WORKSPACE_ID ? `/project/${encodeURIComponent(projectId)}` : "";
	const search = new URLSearchParams({ agent: agentId });
	const href = `/host/${encodeURIComponent(hostId)}${project}/session/${encodeURIComponent(parentId)}?${search}`;
	if (history.location.href !== href) history.push(href);
}

export type SessionLinkSource = {
	ready: boolean;
	isLoading: boolean;
	isError: boolean;
	workspaces: WorkspaceSummary[];
};

function useLocalLinkSource(_hostId: string): SessionLinkSource {
	const query = useWorkspaceQuery();
	return { ready: query.isSuccess, isLoading: query.isLoading, isError: query.isError, workspaces: query.data ?? [] };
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

export function useSessionLinkSource(sourceHostId?: string): SessionLinkSource {
	const remoteHostId = sourceHostId && sourceHostId !== LOCAL_HOST ? sourceHostId : undefined;
	const useSource = remoteHostId ? useRemoteLinkSource : useLocalLinkSource;
	return useSource(remoteHostId ?? "");
}

export function useSessionLinkNavigation(sourceHostId?: string): (url: string) => boolean {
	const router = useRouter();
	const queryClient = useQueryClient();
	const remoteHostId = sourceHostId && sourceHostId !== LOCAL_HOST ? sourceHostId : undefined;
	const source = useSessionLinkSource(sourceHostId);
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
			showGlobalToast(`Orchestrator could not verify that session. Check the ${remoteHostId ? "host" : "daemon"} connection and try again.`, undefined, {
				tone: "error",
				placement: "top-center",
				dismissible: true,
				dedupeKey: "session-link:error",
			});
			return false;
		}
		if (artifact && remoteHostId) {
			const connection = baseUrlForHost(remoteHostId);
			const revision = connectionRevisionForHost(remoteHostId);
			const sourceRoute = router.history.location.href;
			void (async () => {
				try {
					const reference = artifactReference(url, remoteHostId)!;
					const session = await queryClient.fetchQuery(referenceOwnerQuery(reference, connection));
					// Navigation can outlive its source connection. Never apply an old response.
					if (router.history.location.href !== sourceRoute || !connection || baseUrlForHost(remoteHostId) !== connection || connectionRevisionForHost(remoteHostId) !== revision) return;
					if (!session) throw new Error("Unverified session");
					const result = resolveResourceReference(reference, session.artifactFiles);
					const path = result.status === "resolved" ? result.resource.path : artifact.path;
					requestWorkspaceFileOpen(session.id, path, remoteHostId, result.status === "resolved" ? artifactSelection(result.resource) : "artifact");
					if (session.taskParentId) openTaskAgentArtifact(router.history, remoteHostId, session.projectId, session.taskParentId, session.id);
					else navigateToSession(target.projectId, session.id, remoteHostId);
				} catch {
					showGlobalToast("That session is missing or is not accessible on this host.", undefined, { tone: "error", placement: "top-center", dismissible: true, dedupeKey: "session-link:error" });
				}
			})();
			return true;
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
						if (artifact) requestWorkspaceFileOpen(session.id, artifact.path, remoteHostId, "artifact");
						if (artifact && session.taskParentId) {
							openTaskAgentArtifact(router.history, remoteHostId, session.projectId, session.taskParentId, session.id);
						} else navigateToSession(target.projectId, session.id, remoteHostId);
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
		if (artifact) requestWorkspaceFileOpen(resolved.sessionId, artifact.path, remoteHostId, "artifact");
		if (artifact && resolved.taskParentId && remoteHostId) {
			openTaskAgentArtifact(router.history, remoteHostId, resolved.projectId, resolved.taskParentId, resolved.sessionId);
		} else if (remoteHostId) navigateToSession(resolved.projectId, resolved.sessionId, remoteHostId);
		else navigateToSession(resolved.projectId, resolved.sessionId);
		return true;
	}, [queryClient, navigateToSession, remoteHostId, requestWorkspaceFileOpen, showGlobalToast, source, router]);
}
