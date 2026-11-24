import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import type { RemoteRenderResource } from "../../main/render-resource";
import { aoBridge } from "../../renderer/lib/bridge";
import { connectedHost, connectedHosts } from "../../renderer/lib/host-clients";
import { useChatRenderSource } from "../../renderer/components/chat/chat-image-source";
import { Button } from "../../renderer/components/ui/button";

/** An opaque render-only origin contains no API capability or preload bridge. */
export function RemoteRenderFrame({
	resource,
	title,
	height = 420,
}: {
	resource: RemoteRenderResource;
	title: string;
	height?: number;
}) {
	const source = useChatRenderSource();
	const hostId = connectedHosts().find((id) => connectedHost(id)?.base === source?.baseUrl);
	const [expanded, setExpanded] = useState(false);
	const remote = aoBridge.remotes as typeof aoBridge.remotes & {
		renderUrl?: (hostId: string, sessionId: string, resource: RemoteRenderResource) => Promise<string>;
	};
	const page = useQuery({
		queryKey: ["thin-render", hostId, source?.sessionId, resource],
		enabled: Boolean(hostId && source?.sessionId),
		retry: 1,
		queryFn: async () => {
			if (!remote.renderUrl || !hostId || !source) throw new Error("Connect to this host to view the page.");
			return remote.renderUrl(hostId, source.sessionId, resource);
		},
	});
	return (
		<section className="my-3 overflow-hidden rounded-lg border border-border" aria-label={title}>
			<header className="flex items-center justify-between gap-2 border-b px-3 py-1">
				<span className="truncate text-sm font-medium">{title}</span>
				<Button size="xs" variant="quiet" onClick={() => setExpanded((value) => !value)}>
					{expanded ? "Reduce preview" : "Expand preview"}
				</Button>
			</header>
			{page.isError ? (
				<p role="alert" className="p-3 text-sm">
					Unable to load this page.{" "}
					<button className="underline" onClick={() => void page.refetch()}>
						Try again
					</button>
				</p>
			) : !hostId ? (
				<p className="p-3 text-sm text-muted-foreground">Connect to this host to view the page.</p>
			) : page.data ? (
				<div className="bg-white p-2" data-render-padding>
					<iframe
						title={title}
						src={page.data}
						sandbox="allow-scripts"
						referrerPolicy="no-referrer"
						className="block w-full border-0 bg-white"
						style={{ height: expanded ? "80vh" : Math.max(180, Math.min(height, 2000)) }}
					/>
				</div>
			) : (
				<p className="p-3 text-sm text-muted-foreground">Loading page…</p>
			)}
		</section>
	);
}
