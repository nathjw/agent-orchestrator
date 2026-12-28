import { apiErrorException } from "../lib/api-error-exception";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { components } from "../../api/schema";
import { useSyncExternalStore } from "react";
import { clientForSessionHost, connectionRevisionForHost, subscribeConnectedHosts } from "../lib/host-clients";
import { sessionArtifactFileQueryOptions } from "./useSessionWorkspaceFiles";
import { workspaceQueryKeyForHost } from "./useWorkspaceQuery";

export type ArtifactVersionSummary = components["schemas"]["ArtifactVersionSummary"];
export type ArtifactVersion = components["schemas"]["ArtifactVersionResponse"];

function useVersionsKey(sessionId: string, path: string, hostId?: string) {
	const revision = useSyncExternalStore(subscribeConnectedHosts, () => connectionRevisionForHost(hostId ?? ""));
	return ["session-artifact-versions", hostId ?? "", revision, sessionId, path] as const;
}

/** The kept versions of one artifact file, newest first; the first is current. */
export function useArtifactVersions({ enabled, hostId, path, sessionId }: { enabled: boolean; hostId?: string; path: string; sessionId: string }) {
	const versionsKey = useVersionsKey(sessionId, path, hostId);
	return useQuery({
		enabled,
		queryKey: versionsKey,
		retry: 1,
		queryFn: async ({ signal }): Promise<ArtifactVersionSummary[]> => {
			const { data, error } = await clientForSessionHost(hostId).GET("/api/v1/sessions/{sessionId}/artifact-versions", {
				params: { path: { sessionId }, query: { path } }, signal,
			});
			if (error) throw apiErrorException(error, "Unable to load version history");
			return data?.versions ?? [];
		},
	});
}

/**
 * Records an edit of the file the observer has not noticed yet, then refreshes
 * the cached list with the result. The history menu runs it when it opens.
 */
export function useSyncArtifactVersions({ hostId, path, sessionId }: { hostId?: string; path: string; sessionId: string }) {
	const versionsKey = useVersionsKey(sessionId, path, hostId);
	const queryClient = useQueryClient();
	return useMutation({
		mutationFn: async (): Promise<ArtifactVersionSummary[]> => {
			const { data, error } = await clientForSessionHost(hostId).POST("/api/v1/sessions/{sessionId}/artifact-versions/sync", {
				params: { path: { sessionId } },
				body: { path },
			});
			if (error) throw apiErrorException(error, "Unable to load version history");
			return data?.versions ?? [];
		},
		onSuccess: (versions) => queryClient.setQueryData(versionsKey, versions),
	});
}

/** One version's text content. A saved version never changes, so it is cached for good. */
export function useArtifactVersion({ hostId, path, sessionId, version }: { hostId?: string; path: string; sessionId: string; version: number | null }) {
	const versionsKey = useVersionsKey(sessionId, path, hostId);
	return useQuery({
		enabled: version !== null,
		queryKey: [...versionsKey, version] as const,
		queryFn: async (): Promise<ArtifactVersion> => {
			const { data, error } = await clientForSessionHost(hostId).GET("/api/v1/sessions/{sessionId}/artifact-versions/{version}", {
				params: { path: { sessionId, version: version! }, query: { path } },
			});
			if (error) throw apiErrorException(error, "Unable to load this version");
			if (!data) throw new Error("Unable to load this version");
			return data;
		},
		staleTime: Infinity,
	});
}

/** Rewrites the file with an earlier version; the restore becomes the newest version. */
export function useRestoreArtifactVersion({ hostId, path, rawUrl, sessionId }: { hostId?: string; path: string; rawUrl?: string; sessionId: string }) {
	const versionsKey = useVersionsKey(sessionId, path, hostId);
	const queryClient = useQueryClient();
	return useMutation({
		mutationFn: async ({ version }: { version: number }) => {
			const { data, error } = await clientForSessionHost(hostId).POST("/api/v1/sessions/{sessionId}/artifact-versions/restore", {
				params: { path: { sessionId } },
				body: { path, version },
			});
			if (error) throw apiErrorException(error, "Unable to restore this version");
			if (!data) throw new Error("Unable to restore this version");
			return data;
		},
		onSuccess: async () => {
			await Promise.all([
				queryClient.invalidateQueries({ queryKey: sessionArtifactFileQueryOptions(sessionId, path, rawUrl).queryKey }),
				queryClient.invalidateQueries({ queryKey: versionsKey }),
				// The session's artifact list carries each file's modified time
				queryClient.invalidateQueries({ queryKey: workspaceQueryKeyForHost(hostId) }),
			]);
		},
	});
}
