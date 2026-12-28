import { IsolatedPage } from "./IsolatedPage";
import { useHtmlFrameAdmission } from "../lib/html-frame-budget";
import { useEffect, useRef } from "react";
import { useArtifactZoomTarget, wheelZoomFactor, ZOOM_CONTROLS_REVEAL_PX } from "../lib/artifact-zoom";

type ZoomRequest = { action?: unknown; deltaMode?: unknown; deltaY?: unknown; reveal?: unknown; x?: unknown; y?: unknown };

function readZoomRequest(data: unknown): ZoomRequest | undefined {
	if (typeof data !== "object" || data === null) return undefined;
	const message = data as Record<string, unknown>;
	if (message.jsonrpc !== "2.0" || message.method !== "ao/zoom") return undefined;
	return typeof message.params === "object" && message.params !== null ? message.params as ZoomRequest : undefined;
}

export function ArtifactPage({ hostId, sessionId, path, title, savedVersion, savedFingerprint, identity, inlineUrl }: {
	hostId?: string;
	sessionId: string;
	path: string;
	title: string;
	savedVersion?: number;
	savedFingerprint?: string;
	identity?: string;
	inlineUrl?: string;
}) {
	const { admitted } = useHtmlFrameAdmission(true);
	if (!admitted) return <p role="status" className="p-3 text-sm">Preview limit reached. Close another page to view this one.</p>;
	return <div className="relative h-full min-h-0 flex-1 overflow-hidden">
		<IsolatedPage hostId={hostId} sessionId={sessionId} resource={{ artifactPath: path, savedVersion, savedFingerprint }} identity={identity} inlineUrl={inlineUrl}>
			{src => <ArtifactPageFrame key={JSON.stringify([src, identity, savedVersion, savedFingerprint])} src={src} title={title} />}
		</IsolatedPage>
	</div>;
}

/**
 * An HTML artifact on its isolated inline origin. The page is cross-origin, so
 * its pinch and zoom keys reach the viewer through the render bootstrap
 * (render_bootstrap.js), and the viewer's zoom goes back to it to apply as
 * browser zoom, around the pinch point. The page also reports the pointer
 * nearing its bottom edge, where the zoom controls float, to bring them back.
 */
export function ArtifactPageFrame({ src, title }: { src: string; title: string }) {
	const frameRef = useRef<HTMLIFrameElement>(null);
	const { controller, zoom } = useArtifactZoomTarget();
	// Raw render-only documents have no zoom bootstrap. Scale their viewport here.
	const scaleViewport = new URL(src).hostname.startsWith("ao-render-");

	useEffect(() => {
		const frame = frameRef.current;
		if (!frame || !controller || scaleViewport) return;
		const send = (anchor?: { clientX: number; clientY: number }) => {
			const rect = frame.getBoundingClientRect();
			frame.contentWindow?.postMessage({
				jsonrpc: "2.0",
				method: "ui/notifications/host-context-changed",
				params: {
					zoomable: true,
					zoomRevealPx: ZOOM_CONTROLS_REVEAL_PX,
					zoom: controller.getZoom(),
					...(anchor ? { zoomAnchor: { x: anchor.clientX - rect.left, y: anchor.clientY - rect.top } } : {}),
				},
			}, "*");
		};
		const onLoad = () => send();
		const onMessage = (event: MessageEvent) => {
			if (event.source !== frame.contentWindow) return;
			const request = readZoomRequest(event.data);
			if (!request) return;
			if (request.reveal === true) controller.reveal();
			else if (request.action === "in") controller.step(1);
			else if (request.action === "out") controller.step(-1);
			else if (request.action === "reset") controller.reset();
			else if (typeof request.deltaY === "number" && typeof request.x === "number" && typeof request.y === "number") {
				const rect = frame.getBoundingClientRect();
				controller.zoomBy(
					wheelZoomFactor({ deltaY: request.deltaY, deltaMode: request.deltaMode === 1 ? 1 : 0 }),
					{ clientX: rect.left + request.x, clientY: rect.top + request.y },
				);
			}
		};
		const unsubscribe = controller.subscribe(() => send(controller.takeAnchor()));
		frame.addEventListener("load", onLoad);
		window.addEventListener("message", onMessage);
		send();
		return () => {
			unsubscribe();
			frame.removeEventListener("load", onLoad);
			window.removeEventListener("message", onMessage);
		};
	}, [controller, scaleViewport]);

	return (
		<iframe
			className="absolute inset-0 h-full w-full border-0 bg-background"
			ref={frameRef}
			sandbox="allow-scripts"
			referrerPolicy="no-referrer"
			style={scaleViewport ? { transformOrigin: "top left", transform: `scale(${zoom})`, width: `${100 / zoom}%`, height: `${100 / zoom}%` } : undefined}
			src={src}
			title={title}
		/>
	);
}
