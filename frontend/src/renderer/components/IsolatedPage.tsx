import { useSyncExternalStore, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { remoteRenderPath, type RemoteRenderResource } from "../../main/render-resource";
import { isInlineArtifactUrl } from "../../shared/agent-page-url";
import { MAX_HTML_ARTIFACT_BYTES } from "../../shared/html-artifact";
import { aoBridge } from "../lib/bridge";
import { connectionRevisionForHost, subscribeConnectedHosts } from "../lib/host-clients";
import { LOCAL_HOST } from "../lib/hosts";
import { useReferenceConnection } from "../lib/use-artifact-reference";

function isLivePage(url: string, path: string) {
	if (!isInlineArtifactUrl(url)) return false;
	const parsed = new URL(url);
	try {
		return !parsed.username && !parsed.password && !parsed.search && !parsed.hash
			&& decodeURIComponent(parsed.pathname) === "/" + path;
	} catch {
		return false;
	}
}

class MissingPageError extends Error {}

// Raw file responses normally include a length. Bound the read even when
// an intermediary switches to chunked transfer. Never decode the contents.
async function checkPage(response: Response, fingerprint?: string) {
	const tag = response.headers.get("etag");
	const length = response.headers.get("content-length");
	if (response.status !== 200 || Number(length) > MAX_HTML_ARTIFACT_BYTES || (fingerprint && tag !== `"${fingerprint}"`)) {
		await response.body?.cancel();
		if (response.status === 404 || response.status === 410) throw new MissingPageError();
		throw new Error("Page unavailable");
	}
	if (length !== null) await response.body?.cancel();
	else if (response.body) {
		const reader = response.body.getReader();
		let size = 0;
		for (;;) {
			const chunk = await reader.read();
			if (chunk.done) break;
			size += chunk.value.byteLength;
			if (size > MAX_HTML_ARTIFACT_BYTES) {
				await reader.cancel();
				throw new Error("Page too large");
			}
		}
	}
	return tag;
}

/** The API capability stays in this reader. Only a render-only URL reaches a frame. */
export function IsolatedPage({ hostId = LOCAL_HOST, sessionId, resource, identity, inlineUrl, originalRender, children }: {
	hostId?: string;
	sessionId: string;
	resource: RemoteRenderResource;
	identity?: string;
	inlineUrl?: string;
	originalRender?: { sessionId: string; renderId: string };
	children: (src: string) => ReactNode;
}) {
	const connection = useReferenceConnection(hostId);
	const revision = useSyncExternalStore(subscribeConnectedHosts, () => connectionRevisionForHost(hostId));
	const local = hostId === LOCAL_HOST;
	// An inline origin serves the live file only. A paired loopback daemon,
	// like any other thin-client host, always goes through the render proxy.
	const inline = local && "artifactPath" in resource && resource.savedVersion === undefined
		&& inlineUrl && isLivePage(inlineUrl, resource.artifactPath) ? inlineUrl : undefined;
	const page = useQuery({
		queryKey: ["thin-render", hostId, connection, revision, sessionId, resource, identity],
		enabled: Boolean(!inline && connection && sessionId),
		retry: false,
		gcTime: 0,
		staleTime: Infinity,
		queryFn: async ({ signal }) => {
			const remote = aoBridge.remotes as typeof aoBridge.remotes & {
				renderUrl?: (hostId: string, sessionId: string, resource: RemoteRenderResource) => Promise<string>;
			};
			if (!remote.renderUrl || !connection || !sessionId) throw new Error("Page unavailable");
			let target = resource;
			if ("artifactPath" in resource) {
				// A cross-origin iframe fires load even for an error response.
				const response = await fetch(connection + remoteRenderPath(sessionId, resource), { signal, cache: "no-store", redirect: "error" });
				const tag = await checkPage(response, resource.savedFingerprint);
				if (resource.savedVersion !== undefined && !tag) throw new Error("Version unavailable");
				if (tag) target = { ...resource, entityTag: tag };
			}
			signal.throwIfAborted();
			const url = await remote.renderUrl(hostId, sessionId, target);
			signal.throwIfAborted();
			const origin = new URL(url);
			if (origin.protocol !== "http:" || !/^ao-render-[a-z0-9-]+\.localhost$/.test(origin.hostname)
				|| origin.port !== new URL(connection).port || origin.href !== origin.origin + "/") throw new Error("Invalid page origin");
			return url;
		},
	});
	if (inline) return children(inline);
	if (!connection || !sessionId) return <p role="status" className="p-3 text-sm">Connect to this host to view the page.</p>;
	// A retained snapshot can disappear after the version list resolved.
	// Reuse this one admission for the stored render, never the current file.
	if (originalRender && page.error instanceof MissingPageError) return (
		<IsolatedPage hostId={hostId} sessionId={originalRender.sessionId} resource={{ renderId: originalRender.renderId }}>
			{children}
		</IsolatedPage>
	);
	if (page.isError) return <p role="alert" className="p-3 text-sm">
		Page unavailable. <button type="button" className="underline" onClick={() => void page.refetch()}>Try again</button>
	</p>;
	return page.data ? children(page.data) : <p role="status" className="p-3 text-sm">Loading page…</p>;
}
