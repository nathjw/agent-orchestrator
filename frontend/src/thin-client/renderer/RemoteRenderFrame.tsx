import { connectionRevisionForHost, subscribeConnectedHosts } from "../../renderer/lib/host-clients";
import { useRef, useState, useSyncExternalStore } from "react";
import { useQuery } from "@tanstack/react-query";
import type { RemoteRenderResource } from "../../main/render-resource";
import { aoBridge } from "../../renderer/lib/bridge";
import { useReferenceConnection } from "../../renderer/lib/use-artifact-reference";
import { ArtifactDownloadButton } from "../../renderer/components/ArtifactDownloadButton";
import { Button } from "../../renderer/components/ui/button";
import { useBackNavigation } from "../../renderer/lib/back-navigation";

/** An opaque render-only origin contains no API capability or preload bridge. */
export function RemoteRenderFrame({
	hostId,
	sessionId,
	resource,
	title,
	height = 420,
}: {
	hostId: string;
	sessionId: string;
	resource: RemoteRenderResource;
	title: string;
	height?: number;
}) {
	const connection = useReferenceConnection(hostId);
	const revision = useSyncExternalStore(subscribeConnectedHosts, () => connectionRevisionForHost(hostId));
	const [expanded, setExpanded] = useState(false);
	const frame = useRef<HTMLDialogElement>(null);
	const resize = (expand: boolean) => {
		const dialog = frame.current;
		if (!dialog) return;
		// Keep the iframe mounted so interactive pages retain their state. The
		// native modal handles focus and Escape even in the opaque iframe.
		dialog.close();
		if (expand) dialog.showModal();
		else dialog.show();
		setExpanded(expand);
	};
	useBackNavigation(expanded, () => resize(false), 200);
	const remote = aoBridge.remotes as typeof aoBridge.remotes & {
		renderUrl?: (hostId: string, sessionId: string, resource: RemoteRenderResource) => Promise<string>;
	};
	const page = useQuery({
		queryKey: ["thin-render", hostId, connection, revision, sessionId, resource],
		enabled: Boolean(connection && sessionId),
		retry: 1,
		queryFn: async ({ signal }) => {
			if (!remote.renderUrl || !connection || !sessionId) throw new Error("Connect to this host to view the page.");
			const url = await remote.renderUrl(hostId, sessionId, resource);
			signal.throwIfAborted();
			return url;
		},
	});
	return (
		<dialog
			ref={frame}
			open
			role={expanded ? "dialog" : "region"}
			data-state={expanded ? "open" : undefined}
			aria-modal={expanded || undefined}
			aria-label={title}
			className={`m-0 max-w-none overflow-hidden border border-border bg-background p-0 text-foreground ${expanded ? "fixed inset-0 flex h-svh max-h-none w-screen flex-col" : "relative my-3 w-full rounded-lg"}`}
			onCancel={(event) => {
				event.preventDefault();
				event.stopPropagation();
				resize(false);
			}}
		>
			<header className="flex shrink-0 items-center justify-between gap-2 border-b px-3 py-1">
				<span className="truncate text-sm font-medium">{title}</span>
				<div className="flex items-center gap-1">
				{connection && "artifactPath" in resource && <ArtifactDownloadButton hostId={hostId} sessionId={sessionId} path={resource.artifactPath} version={resource.savedVersion} name={title} />}
				<Button size="xs" variant="quiet" aria-expanded={expanded} onClick={() => resize(!expanded)}>
					{expanded ? "Reduce preview" : "Expand preview"}
				</Button>
				</div>
			</header>
			{page.isError ? (
				<p role="alert" className="p-3 text-sm">
					Unable to load this page.{" "}
					<button className="underline" onClick={() => void page.refetch()}>
						Try again
					</button>
				</p>
			) : !connection ? (
				<p className="p-3 text-sm text-muted-foreground">Connect to this host to view the page.</p>
			) : page.data ? (
				<div className={`bg-white p-2 ${expanded ? "min-h-0 flex-1" : ""}`} data-render-padding>
					<iframe
						title={title}
						src={page.data}
						sandbox="allow-scripts"
						referrerPolicy="no-referrer"
						className="block size-full border-0 bg-white"
						style={{ height: expanded ? "100%" : Math.max(180, Math.min(height, 2000)) }}
					/>
				</div>
			) : (
				<p className="p-3 text-sm text-muted-foreground">Loading page…</p>
			)}
		</dialog>
	);
}
