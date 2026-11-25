import { memo, useEffect, useState, type ComponentProps, type KeyboardEvent, type MouseEvent } from "react";
import { createPortal } from "react-dom";
import { ArrowLeft, ArrowRight, RotateCw, Maximize2, Minimize2 } from "../../renderer/components/app-icons";
import { Button } from "../../renderer/components/ui/button";
import { Input } from "../../renderer/components/ui/input";
import { useBrowserView, type RemoteBrowserModel } from "./useRemoteBrowser";
import { baseUrlForHost } from "../../renderer/lib/host-clients";
import type * as Upstream from "../../renderer/components/BrowserPanel";
export type { BrowserAnnotationQueueModel } from "../../renderer/components/BrowserPanel";

const unavailable = () => undefined;
export const useBrowserAnnotationQueue: typeof Upstream.useBrowserAnnotationQueue = () => ({
	status: "idle",
	error: "",
	queuedCount: 0,
	beginPicking: unavailable,
	cancelPicking: unavailable,
	enqueue: unavailable,
	failPicking: unavailable,
	retryQueued: unavailable,
});
export const BrowserPanelView = memo(function RemoteBrowserPanel({
	browserView,
	topbarHost,
	poppedOut,
	onTogglePopOut,
}: ComponentProps<typeof Upstream.BrowserPanelView>) {
	const view = browserView as RemoteBrowserModel;
	const [address, setAddress] = useState(view.navState.url);
	useEffect(() => setAddress(view.navState.url === "about:blank" ? "" : view.navState.url), [view.navState.url]);
	const pointer = (event: MouseEvent<HTMLImageElement>, type: string, deltaX?: number, deltaY?: number) => {
		const rect = event.currentTarget.getBoundingClientRect();
		view.remote.send({
			type,
			x: Math.min(1280, Math.max(0, ((event.clientX - rect.left) * 1280) / rect.width)),
			y: Math.min(800, Math.max(0, ((event.clientY - rect.top) * 800) / rect.height)),
			button: type === "mouseMoved" || type === "mouseWheel" ? "none" : ["left", "middle", "right"][event.button],
			buttons: event.buttons,
			deltaX,
			deltaY,
		});
	};
	const key = (event: KeyboardEvent<HTMLImageElement>, type: "keyDown" | "keyUp") => {
		if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "v") return;
		event.preventDefault();
		view.remote.send({
			type,
			key: event.key,
			code: event.code,
			modifiers: Number(event.altKey) + Number(event.ctrlKey) * 2 + Number(event.metaKey) * 4 + Number(event.shiftKey) * 8,
		});
		if (type === "keyDown" && event.key.length === 1 && !event.ctrlKey && !event.metaKey && !event.altKey)
			view.remote.send({ type: "text", text: event.key });
	};
	const toolbar = (
		<form
			className="flex min-w-0 flex-1 items-center gap-1 p-1"
			onSubmit={(event) => {
				event.preventDefault();
				void view.navigate(address.includes("://") ? address : `https://${address}`);
			}}
		>
			<Button
				type="button"
				variant="quiet"
				size="icon-xs"
				aria-label="Back"
				disabled={!view.navState.canGoBack || !view.remote?.connected}
				onClick={() => void view.goBack()}
			>
				<ArrowLeft />
			</Button>
			<Button
				type="button"
				variant="quiet"
				size="icon-xs"
				aria-label="Forward"
				disabled={!view.navState.canGoForward || !view.remote?.connected}
				onClick={() => void view.goForward()}
			>
				<ArrowRight />
			</Button>
			<Button
				type="button"
				variant="quiet"
				size="icon-xs"
				aria-label="Reload"
				disabled={!view.remote?.connected}
				onClick={() => void view.reload()}
			>
				<RotateCw />
			</Button>
			<Input
				aria-label="Remote browser address"
				className="h-7 min-w-0 text-xs"
				placeholder="Address on the remote host"
				value={address}
				onFocus={(event) => event.currentTarget.select()}
				onChange={(event) => setAddress(event.target.value)}
			/>
			<Button
				type="button"
				variant="quiet"
				size="icon-xs"
				aria-label={poppedOut ? "Dock browser" : "Expand browser"}
				onClick={() => onTogglePopOut(!poppedOut)}
			>
				{poppedOut ? <Minimize2 /> : <Maximize2 />}
			</Button>
		</form>
	);
	return (
		<div className="flex h-full min-h-0 flex-col bg-background">
			{topbarHost ? createPortal(toolbar, topbarHost) : toolbar}
			<div className="flex min-h-0 flex-1 items-center justify-center overflow-hidden bg-muted/20">
				{view.remote?.error ? (
					<div className="flex max-w-md flex-col items-center gap-3 p-5 text-center text-sm">
						<p role="alert">{view.remote.error}</p>
						<Button variant="outline" onClick={view.remote.retry}>
							Reconnect
						</Button>
					</div>
				) : view.remote?.frame ? (
					<img
						src={view.remote.frame}
						alt="Remote browser viewport"
						role="application"
						tabIndex={0}
						draggable={false}
						className="max-h-full max-w-full outline-none focus-visible:ring-1 focus-visible:ring-ring"
						onMouseDown={(event) => {
							event.preventDefault();
							event.currentTarget.focus();
							pointer(event, "mousePressed");
						}}
						onMouseUp={(event) => pointer(event, "mouseReleased")}
						onMouseMove={(event) => {
							if (event.buttons) pointer(event, "mouseMoved");
						}}
						onContextMenu={(event) => event.preventDefault()}
						onWheel={(event) => {
							event.preventDefault();
							pointer(event, "mouseWheel", event.deltaX, event.deltaY);
						}}
						onKeyDown={(event) => key(event, "keyDown")}
						onKeyUp={(event) => key(event, "keyUp")}
						onPaste={(event) => {
							event.preventDefault();
							view.remote.send({ type: "text", text: event.clipboardData.getData("text/plain") });
						}}
					/>
				) : (
					<p className="p-5 text-sm text-muted-foreground">
						{view.remote?.connected ? "Loading remote browser…" : "Connecting to the host browser…"}
					</p>
				)}
			</div>
			<div className="border-t border-border/50 px-3 py-1 text-[11px] text-muted-foreground">
				Browser runs on the remote host · Click the page to type
			</div>
		</div>
	);
});
export const BrowserPanel: typeof Upstream.BrowserPanel = (props) => {
	const { session, active, poppedOut } = props;
	const proxyBase = session.hostId ? baseUrlForHost(session.hostId) : undefined;
	const browserView = useBrowserView({
		sessionId: session.id,
		origin: session.hostId && proxyBase ? { hostId: session.hostId, sessionId: session.id, proxyBase } : undefined,
		active,
		poppedOut,
		terminated: session.isTerminated,
		previewUrl: session.previewUrl,
		previewRevision: session.previewRevision,
	});
	return <BrowserPanelView {...props} browserView={browserView} annotationQueue={useBrowserAnnotationQueue({ sessionId: session.id })} />;
};
