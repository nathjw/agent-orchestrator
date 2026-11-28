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
