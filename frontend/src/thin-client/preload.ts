import { contextBridge, ipcRenderer } from "electron";

const invoke = (channel: string, ...args: unknown[]) => ipcRenderer.invoke(channel, ...args);
const on = (channel: string, handler: (...args: unknown[]) => void) => {
	const listener = (_event: Electron.IpcRendererEvent, ...args: unknown[]) => handler(...args);
	ipcRenderer.on(channel, listener);
	return () => ipcRenderer.removeListener(channel, listener);
};

// Only these capabilities cross into the sandboxed renderer. No generic invoke,
// process spawning, filesystem, cloud credentials, or daemon-control bridge.
contextBridge.exposeInMainWorld("ao", {
	// Inert compatibility events used directly by shared session components;
	// there are no native browser targets or browser IPC operations behind them.
	browser: { nativeCompositionEnabled: false, onClosePanel: () => () => undefined, setOverlayOpen: () => undefined },
	app: {
		getVersion: () => invoke("thin:version"),
		clientUpdate: {
			restoreDrafts: () => invoke("thin:update:restore"),
			status: () => invoke("thin:update:status"),
			onStatus: (handler: (...args: unknown[]) => void) => on("thin:update:statusChanged", handler),
			checkNow: () => invoke("thin:update:check"),
			ready: () => invoke("thin:update:ready"),
			onChange: (handler: (...args: unknown[]) => void) => on("thin:update:change", handler),
			later: () => invoke("thin:update:later"),
			apply: (offeredTag?: string, drafts?: string) => invoke("thin:update:apply", offeredTag, drafts),
		},
		openExternal: (url: string) => invoke("thin:openExternal", url),
		onShortcut: (handler: (...args: unknown[]) => void) => on("thin:shortcut", handler),
	},
	clipboard: {
		writeText: (text: string) => invoke("thin:copy", text),
		paste: () => invoke("thin:paste"),
	},
	uiSettings: {
		get: () => invoke("thin:ui:get"),
		set: (patch: unknown) => invoke("thin:ui:set", patch),
	},
	remotes: {
		onSandboxHost: (handler: (...args: unknown[]) => void) => on("thin:hosts:opened", handler),
		list: () => invoke("thin:hosts:list"),
		add: (input: unknown) => invoke("thin:hosts:add", input),
		update: (url: string, changes: unknown) => invoke("thin:hosts:update", url, changes),
		remove: (url: string) => invoke("thin:hosts:remove", url),
		connect: (url: string, hostId?: string) => invoke("thin:hosts:connect", url, hostId),
		disconnect: (url: string) => invoke("thin:hosts:disconnect", url),
		renderUrl: (hostId: string, sessionId: string, resource: unknown) => invoke("thin:render",hostId,sessionId,resource),
		downloadArtifact: (hostId: string, request: unknown) => invoke("thin:artifact:download", hostId, request),
		previewUrl: (hostId: string, sessionId: string, url: string) => invoke("thin:preview", hostId, sessionId, url),
		externalUrl: (hostId: string, url: string) => invoke("thin:externalUrl", hostId, url),
	},
});
