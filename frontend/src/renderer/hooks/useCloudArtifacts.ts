import { useQuery } from "@tanstack/react-query";
import type { WorkspaceSession } from "../types/workspace";
import { useCloudCp } from "./useCloudCp";

/** How long before an access prefix expires it is replaced. */
const ACCESS_REFRESH_MARGIN_MS = 2 * 60_000;
/** The soonest an access prefix is refreshed again, whatever its expiry says. */
const ACCESS_MIN_REFRESH_MS = 30_000;

export const cloudArtifactAccessQueryKey = (baseUrl: string, orgId: string, sessionId: string) =>
	["cloud-artifact-access", baseUrl, orgId, sessionId] as const;

/**
 * The query key of one cloud session's artifact list at one version (its
 * artifact count and newest commit time), so a cached list is reused until a
 * commit changes the files.
 */
export const cloudArtifactFilesQueryKey = (baseUrl: string, orgId: string, sessionId: string, version: string) =>
	[...cloudArtifactSessionFilesQueryKey(baseUrl, orgId, sessionId), version] as const;

/** The prefix of every version of one cloud session's artifact list, to reread whichever is current. */
export const cloudArtifactSessionFilesQueryKey = (baseUrl: string, orgId: string, sessionId: string) =>
	["cloud-artifact-files", baseUrl, orgId, sessionId] as const;

type CloudArtifactAccess = { root: string; expiresAt: number };

/** Milliseconds until an access prefix should be replaced. */
function accessRefreshIn(access: CloudArtifactAccess | undefined): number {
	if (!access) return 0;
	return Math.max(ACCESS_MIN_REFRESH_MS, access.expiresAt - Date.now() - ACCESS_REFRESH_MARGIN_MS);
}

/**
 * The absolute URL, ending in "/", that serves a cloud session's artifact
 * files. A file's URL is this root plus its escaped path; relative links
 * inside an HTML or Markdown file resolve against it. It is replaced shortly
 * before it expires, and on window focus once it is about to.
 */
export function useCloudArtifactAccess(session: Pick<WorkspaceSession, "id" | "cloud">, enabled = true) {
	// Every artifact card calls this, local ones included; a disabled card
	// keeps no settings poll of its own.
	const { client, ready, baseUrl } = useCloudCp(enabled);
	const orgId = session.cloud?.orgId ?? "";
	return useQuery<CloudArtifactAccess, Error, string, ReturnType<typeof cloudArtifactAccessQueryKey>>({
		queryKey: cloudArtifactAccessQueryKey(baseUrl, orgId, session.id),
		enabled: enabled && ready && orgId !== "",
		staleTime: (query) => accessRefreshIn(query.state.data),
		refetchInterval: (query) => accessRefreshIn(query.state.data),
		refetchOnWindowFocus: true,
		retry: 1,
		queryFn: async ({ signal }): Promise<CloudArtifactAccess> => {
			const access = await client.createSessionArtifactAccess(orgId, session.id, { signal });
			return { root: `${baseUrl.replace(/\/+$/, "")}${access.filesPrefix}`, expiresAt: Date.parse(access.expiresAt) };
		},
		select: (access) => access.root,
	});
}

/** One artifact file's URL under an access root from useCloudArtifactAccess.
 * `version` (the file's updatedAt) becomes a query parameter, so the URL
 * changes when the file does and an open view reloads it. */
export function cloudArtifactFileUrl(root: string, path: string, version?: string): string {
	const url = root + path.split("/").map(encodeURIComponent).join("/");
	return version ? `${url}?v=${encodeURIComponent(version)}` : url;
}
