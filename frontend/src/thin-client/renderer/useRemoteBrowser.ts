import type { BrowserViewModel } from "../../renderer/hooks/useBrowserView";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
export type {
	BrowserNavState,
	BrowserViewModel,
	ClosedBrowserTab,
	ObservedBrowserAgentActivity,
} from "../../renderer/hooks/useBrowserView";

const idle = async () => undefined;
const model: BrowserViewModel = {
	viewId: "",
	navState: { viewId: "", url: "", title: "", canGoBack: false, canGoForward: false, isLoading: false },
	slotRef: () => undefined,
	navigate: idle,
	goBack: idle,
	goForward: idle,
	reload: idle,
	stop: idle,
	findState: { viewId: "", tabId: "", query: "", activeMatchOrdinal: 0, matches: 0, finalUpdate: true },
	findOpenRequest: 0,
	findInPage: idle,
	stopFindInPage: idle,
	tabs: [],
	activeTabId: "",
	tabNotice: "",
	selectTab: idle,
	closeTab: idle,
	openTab: idle,
	openLink: idle,
	reorderTabs: () => undefined,
	closedTabs: [],
	reopenClosedTab: idle,
	devtoolsState: { viewId: "", open: false, activeTabId: "", placement: "undocked" },
	profileState: { viewId: "", profileId: null, temporary: true },
	openDevTools: idle,
	closeDevTools: idle,
	setDevToolsPlacement: idle,
	agentBrowserActive: false,
	agentBrowserActivity: null,
	destroy: () => undefined,
	annotationMode: false,
	setAnnotationMode: idle,
};
export type RemoteBrowserCommand = {
	type: string;
	url?: string;
	x?: number;
	y?: number;
	deltaX?: number;
	deltaY?: number;
	key?: string;
	code?: string;
	button?: string;
	buttons?: number;
	text?: string;
	modifiers?: number;
};
export type RemoteBrowserModel = BrowserViewModel & {
	remote: { frame?: string; connected: boolean; error: string; send: (command: RemoteBrowserCommand) => void; retry: () => void };
};

// Only a token-bearing connection to the owning daemon is used. Web content
// executes there; this renderer receives JPEG frames and navigation metadata.
export function useBrowserView(
	options: Parameters<typeof import("../../renderer/hooks/useBrowserView").useBrowserView>[0],
): RemoteBrowserModel {
	const origin = options.origin;
	const [frame, setFrame] = useState<string>();
	const [nav, setNav] = useState(model.navState);
	const [connected, setConnected] = useState(false);
	const [error, setError] = useState("");
	const [revision, setRevision] = useState(0);
	const socket = useRef<WebSocket | undefined>(undefined);
	const pendingURL = useRef(options.previewUrl ?? "");
	useEffect(() => {
		pendingURL.current = options.previewUrl ?? "";
		setNav(model.navState);
		setFrame(undefined);
		// Preview changes within a session are handled separately below.
	}, [origin?.hostId, origin?.sessionId, options.sessionId]);
	const send = useCallback((command: RemoteBrowserCommand) => {
		if (command.type === "navigate" && command.url) pendingURL.current = command.url;
		if (socket.current?.readyState === WebSocket.OPEN) socket.current.send(JSON.stringify(command));
	}, []);
	useEffect(() => {
		if (!origin?.proxyBase || !origin.hostId || !options.active || options.terminated || options.sessionEnded) return;
		let disposed = false;
		setConnected(false);
		setError("");
		setFrame(undefined);
		const url = `${origin.proxyBase.replace(/\/$/, "")}/api/v1/sessions/${encodeURIComponent(origin.sessionId)}/remote-browser`.replace(
			/^http/,
			"ws",
		);
		const ws = new WebSocket(url);
		socket.current = ws;
		ws.onopen = () => {
			if (!disposed) {
				setConnected(true);
				if (pendingURL.current) ws.send(JSON.stringify({ type: "navigate", url: pendingURL.current }));
			}
		};
		ws.onmessage = ({ data }) => {
			if (disposed || typeof data !== "string" || data.length > 4 * 1024 * 1024) return;
			try {
				const event = JSON.parse(data);
				if (event.type === "frame" && typeof event.data === "string" && /^[A-Za-z0-9+/=]+$/.test(event.data))
					setFrame(`data:image/jpeg;base64,${event.data}`);
				if (event.type === "state" && typeof event.url === "string") {
					pendingURL.current = event.url;
					setNav((old) => ({
						...old,
						url: event.url,
						title: event.title ?? "",
						canGoBack: Boolean(event.canGoBack),
						canGoForward: Boolean(event.canGoForward),
					}));
				}
				if (event.type === "error") setError(typeof event.error === "string" ? event.error : "Remote browser error.");
			} catch {
				/* Ignore malformed stream frames. */
			}
		};
		ws.onerror = () => {
			if (!disposed) setError("Could not connect to the host browser. Update the private daemon and install its ASB browser runtime.");
		};
		ws.onclose = () => {
			if (!disposed) {
				setConnected(false);
				setError((old) => old || "Remote browser disconnected.");
			}
		};
		const state = window.setInterval(() => {
			if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: "state" }));
		}, 1500);
		return () => {
			disposed = true;
			window.clearInterval(state);
			ws.close();
			if (socket.current === ws) socket.current = undefined;
		};
	}, [origin?.proxyBase, origin?.hostId, origin?.sessionId, options.active, options.terminated, options.sessionEnded, revision]);
	useEffect(() => {
		if (options.previewUrl) send({ type: "navigate", url: options.previewUrl });
	}, [options.previewUrl, options.previewRevision, send]);
	return useMemo(
		() => ({
			...model,
			viewId: options.sessionId,
			navState: nav,
			navigate: async (url: string) => send({ type: "navigate", url }),
			openLink: async (url: string) => send({ type: "navigate", url }),
			goBack: async () => send({ type: "back" }),
			goForward: async () => send({ type: "forward" }),
			reload: async () => send({ type: "reload" }),
			stop: async () => send({ type: "stop" }),
			destroy: () => socket.current?.close(),
			remote: { frame, connected, error, send, retry: () => setRevision((value) => value + 1) },
		}),
		[options.sessionId, nav, frame, connected, error, send],
	);
}
