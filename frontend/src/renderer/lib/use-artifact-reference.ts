import { remoteRenderPath } from "../../main/render-resource";
import { useEffect, useRef, useSyncExternalStore } from "react";
import { queryOptions, useQuery } from "@tanstack/react-query";
import { artifactAtPath } from "../../../../packages/shared/artifacts/deliverables";
import { STANDALONE_WORKSPACE_ID, type SessionArtifact } from "../types/workspace";
import { attachmentURL } from "../components/chat/messageAttachments";
import { getApiBaseUrl, subscribeApiBaseUrl } from "./api-client";
import { artifactContentUrl } from "./artifact-content-url";
import { resolveResourceReference, type ReferenceOwner, type ReferenceResolution, type ResourceReference } from "./artifact-reference";
import { aoBridge } from "./bridge";
import { baseUrlForHost, clientForSessionHost, connectionRevisionForHost, subscribeConnectedHosts } from "./host-clients";
import { LOCAL_HOST } from "./hosts";

/** The connection is part of every key: revoked proxy access must never be reused. */
export function useReferenceConnection(hostId: string): string | undefined {
	const remote = useSyncExternalStore(subscribeConnectedHosts, () => baseUrlForHost(hostId));
	const local = useSyncExternalStore(subscribeApiBaseUrl, getApiBaseUrl);
	return hostId === LOCAL_HOST ? local : remote;
}

/** One cancellable metadata read per host/connection/owner, shared by links and media. */
export function referenceOwnerQuery(owner: ReferenceOwner, connection: string | undefined, revision = connectionRevisionForHost(owner.hostId)) {
	return queryOptions({
		queryKey: ["artifact-reference-owner", owner.hostId, connection, revision, owner.projectId ?? STANDALONE_WORKSPACE_ID, owner.sessionId],
		staleTime: 5_000,
		retry: false,
		queryFn: async ({ signal }) => {
			if (!connection || !owner.hostId) throw new Error("Artifact host is disconnected");
			const { data, error, response } = await clientForSessionHost(owner.hostId).GET("/api/v1/sessions/{sessionId}", {
				params: { path: { sessionId: owner.sessionId } }, signal,
			});
			if (response?.status === 404) return null;
			if (error) throw new Error("Unable to resolve artifact owner");
			const session = data?.session;
			if (!session || session.id !== owner.sessionId || (session.projectId || STANDALONE_WORKSPACE_ID) !== (owner.projectId || STANDALONE_WORKSPACE_ID)) return null;
			return session;
		},
	});
}

/** Content URLs stay here in trusted plumbing, separate from copyable identity. */
export function useArtifactReference(reference: ResourceReference | undefined): {
	resolution: ReferenceResolution;
	contentUrl?: string;
	/** Identity-verified current metadata, independent of saved-content availability. */
	artifact?: SessionArtifact;
	ownerTitle?: string;
	ownerKind?: string;
	retry: () => void;
} {
	const owner = reference ?? { hostId: LOCAL_HOST, sessionId: "" };
	const connection = useReferenceConnection(owner.hostId);
	const revision = useSyncExternalStore(subscribeConnectedHosts, () => connectionRevisionForHost(owner.hostId));
	const metadata = useQuery({
		...referenceOwnerQuery(owner, connection, revision),
		enabled: Boolean(reference?.kind === "artifact" && connection),
		// Also refresh archived owners, which have no open workspace watcher.
		refetchInterval: reference?.kind === "artifact" && connection ? 15_000 : false,
	});
	let resolution: ReferenceResolution = !reference ? { status: "unavailable", reason: "invalid" }
		: !connection ? { status: "unavailable", reason: "disconnected" }
		: reference.kind === "attachment" ? resolveResourceReference(reference)
		: metadata.isError ? { status: "error" }
		: metadata.isPending ? { status: "loading" }
		: !metadata.data ? { status: "unavailable", reason: "missing" }
		: resolveResourceReference(reference, metadata.data.artifactFiles);
	const resource = resolution.status === "resolved" ? resolution.resource : undefined;
	const artifact = resource?.kind === "artifact" ? artifactAtPath(metadata.data?.artifactFiles, resource.path) : undefined;
	// Identity already scopes the owner, artifact and saved version number.
	// Live edits can trigger a check for pruning without replacing a pinned page.
	const saved = resource?.version.kind === "saved" ? resource.version : undefined;
	const liveSource = JSON.stringify([resource?.version.currentFingerprint, artifact?.rawUrl]);
	const content = useQuery({
		queryKey: ["artifact-reference-content", owner.hostId, connection, revision, resource?.identity, resource?.path, saved ? saved.fingerprint : liveSource],
		enabled: Boolean(resource && connection),
		retry: false,
		staleTime: Infinity,
		refetchOnMount: saved ? "always" : true,
		queryFn: async ({ signal }) => {
			if (!resource || !connection) return null;
			if (resource.kind === "attachment") return attachmentURL(connection, resource.sessionId, resource.path);
			if (!artifact) return null;
			const savedVersion = saved?.number;
			if (saved) {
				const { data, error, response } = await clientForSessionHost(owner.hostId).GET("/api/v1/sessions/{sessionId}/artifact-versions", {
					params: { path: { sessionId: owner.sessionId }, query: { path: resource.path } }, signal,
				});
				if (response && [401, 403, 404, 410].includes(response.status)) return null;
				if (error) throw new Error("Unable to resolve saved version");
				const version = data?.versions.find(version => version.version === savedVersion);
				if (!version || (saved.fingerprint && saved.fingerprint !== version.fileFingerprint)) return null;
			}
			if (resource.mediaType === "html" && !artifact.rawUrl) return connection + remoteRenderPath(owner.sessionId, { artifactPath: resource.path, savedVersion });
			if (!artifact.rawUrl) return null;
			const raw = owner.hostId === LOCAL_HOST ? artifact.rawUrl : await aoBridge.remotes.previewUrl(owner.hostId, owner.sessionId, artifact.rawUrl);
			signal.throwIfAborted();
			const url = artifactContentUrl(owner.sessionId, resource.path, raw, savedVersion);
			if (!url) return null;
			const contentUrl = new URL(url);
			if (resource.version.kind === "live" && resource.version.currentFingerprint) contentUrl.searchParams.set("v", resource.version.currentFingerprint);
			return contentUrl.toString();
		},
	});
	const sourceToWatch = saved && liveSource;
	const previousSource = useRef(sourceToWatch);
	const { refetch } = content;
	useEffect(() => {
		if (sourceToWatch && previousSource.current && previousSource.current !== sourceToWatch) {
			void refetch({ cancelRefetch: false });
		}
		previousSource.current = sourceToWatch;
	}, [sourceToWatch, refetch]);
	if (resource && content.isError && !(saved && content.data)) resolution = { status: "error" };
	else if (resource && content.isPending) resolution = { status: "loading" };
	else if (resource && !content.data) resolution = { status: "unavailable", reason: resource.version.kind === "saved" ? "unsupported-version" : "missing" };
	return {
		resolution,
		artifact: artifact ? { ...artifact, rawUrl: content.data ?? undefined, inlineUrl: owner.hostId === LOCAL_HOST ? artifact.inlineUrl : undefined } : undefined,
		ownerTitle: metadata.data?.displayName ?? owner.sessionId,
		ownerKind: metadata.data?.kind,
		contentUrl: resolution.status === "resolved" ? content.data ?? undefined : undefined,
		retry: () => {
			if (!connection) return;
			if (reference?.kind === "artifact") void metadata.refetch();
			if (resource) void content.refetch();
		},
	};
}
