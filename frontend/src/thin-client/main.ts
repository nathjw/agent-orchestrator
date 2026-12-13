import { app, BrowserWindow, clipboard, dialog, ipcMain, Menu, nativeImage, protocol, safeStorage, session, shell, webContents } from "electron";
import { readFile } from "node:fs/promises";
import { homedir } from "node:os";
import path from "node:path";
import { RemoteRegistry } from "../main/remote-registry";
import { startRemoteProxy } from "../main/remote-proxy";
import { artifactDownloadUrl, saveArtifactDownload, type ArtifactDownloadRequest } from "./artifact-download";
import { thinArtifactUrl } from "./artifact-url";
import { sealSavedPasswords, setPasswordCipher } from "../main/remotes-store";
import { readUiSettings, writeUiSettings } from "../main/ui-settings";
import { ThinClientHosts } from "./hosts";
import { textContextMenu } from "./text-context-menu";
import { externalWebUrl, rendererNavigationAllowed, rendererRequestAllowed } from "./security";

declare const MAIN_WINDOW_VITE_DEV_SERVER_URL: string | undefined;
declare const MAIN_WINDOW_VITE_NAME: string;

for (const flag of ["no-sandbox", "disable-gpu-sandbox", "disable-seccomp-filter-sandbox", "disable-setuid-sandbox"]) {
	if (app.commandLine.hasSwitch(flag)) throw new Error(`AO Remote requires sandboxing; remove --${flag}.`);
}
app.enableSandbox();

const stateDir = path.resolve(process.env.AO_DATA_DIR?.trim() || path.join(homedir(), ".ao", "thin-client"));
app.setPath("userData", path.join(stateDir, "electron"));
app.setPath("sessionData", path.join(stateDir, "electron"));
app.setName("Orchestrator.inc");
app.commandLine.appendSwitch("disable-background-networking");
protocol.registerSchemesAsPrivileged([
	{ scheme: "app", privileges: { standard: true, secure: true, supportFetchAPI: true, corsEnabled: true } },
]);

let window: BrowserWindow | undefined;
const devUrl = typeof MAIN_WINDOW_VITE_DEV_SERVER_URL === "undefined" ? undefined : MAIN_WINDOW_VITE_DEV_SERVER_URL;
const devOrigin = devUrl ? new URL(devUrl).origin : undefined;
const registry = new RemoteRegistry((entry) => startRemoteProxy(entry, devOrigin ?? "app://renderer"));
const hosts = new ThinClientHosts(path.join(stateDir, "remotes.json"), registry);
let downloadingArtifact = false;
const proxyBases = new Map<string, string>();

// Renderer-created frames may never invoke main-process operations. This entry
// point does not register upstream IPC handlers or load the upstream main app.
function handle(channel: string, operation: (...args: any[]) => unknown) {
	ipcMain.handle(channel, (event, ...args: unknown[]) => {
		if (
			!window ||
			event.sender !== window.webContents ||
			event.senderFrame !== window.webContents.mainFrame ||
			!rendererNavigationAllowed(event.senderFrame.url, devOrigin)
		)
			throw new Error("Untrusted IPC sender.");
		return operation(...args);
	});
}

function textArgument(value: unknown): string {
	if (typeof value !== "string" || value.length > 1_000_000) throw new Error("Invalid text argument.");
	return value;
}

// Runtime window/taskbar icon for Linux and Windows. Packaged: shipped via
// extraResource to resources/icon.png. Unpackaged: the source asset.
function windowIconPath(): string {
	return app.isPackaged
		? path.join(process.resourcesPath, "icon.png")
		: path.join(__dirname, "../../assets/icon.png");
}

void app.whenReady().then(async () => {
	setPasswordCipher(() =>
		safeStorage.isEncryptionAvailable() &&
		(process.platform !== "linux" || safeStorage.getSelectedStorageBackend() !== "basic_text")
			? {
					encrypt: (text) => safeStorage.encryptString(text).toString("base64"),
					decrypt: (text) => safeStorage.decryptString(Buffer.from(text, "base64")),
				}
			: null,
	);
	await sealSavedPasswords(path.join(stateDir, "remotes.json"));
	// Terminal fullscreen is an explicit action in our trusted main frame. All
	// other permissions, including programmatic clipboard reads, remain denied.
	session.defaultSession.setPermissionRequestHandler((contents, permission, callback, details) => callback(
		permission === "fullscreen" && contents === window?.webContents && details.isMainFrame && rendererNavigationAllowed(details.requestingUrl, devOrigin),
	));
	session.defaultSession.setPermissionCheckHandler((contents, permission, _origin, details) =>
		permission === "fullscreen" && contents === window?.webContents && details.isMainFrame && Boolean(details.requestingUrl && rendererNavigationAllowed(details.requestingUrl, devOrigin)),
	);
	session.defaultSession.on("will-download", (event) => event.preventDefault());
	session.defaultSession.webRequest.onBeforeRequest((details, callback) => {
		const render = registry.isRenderUrl(details.url);
		callback({cancel: details.resourceType === "subFrame" ? !render : !(render || rendererRequestAllowed(details.url,proxyBases.values(),devOrigin))});
	});
	const assets = path.resolve(__dirname, `../renderer/${MAIN_WINDOW_VITE_NAME}`);
	const contentTypes: Record<string, string> = {
		".html": "text/html",
		".js": "text/javascript",
		".css": "text/css",
		".json": "application/json",
		".svg": "image/svg+xml",
		".png": "image/png",
		".ttf": "font/ttf",
		".woff2": "font/woff2",
		".wasm": "application/wasm",
	};
	protocol.handle("app", async (request) => {
		try {
			const url = new URL(request.url);
			if (url.host !== "renderer") return new Response(null, { status: 404 });
			const file = path.resolve(assets, `.${decodeURIComponent(url.pathname)}`);
			if (!file.startsWith(`${assets}${path.sep}`)) return new Response(null, { status: 403 });
			return new Response(await readFile(file), {
				headers: { "Content-Type": contentTypes[path.extname(file)] ?? "application/octet-stream" },
			});
		} catch {
			return new Response(null, { status: 404 });
		}
	});

	handle("thin:version", () => app.getVersion());
	handle("thin:openExternal", (url: unknown) => shell.openExternal(externalWebUrl(textArgument(url))));
	handle("thin:copy", (text: unknown) => clipboard.writeText(textArgument(text)));
	handle("thin:paste", () => {
		if (!window?.isFocused() || !window.webContents.isFocused()) throw new Error("Paste requires the focused desktop window.");
		window.webContents.paste();
	});
	handle("thin:ui:get", () => readUiSettings(stateDir));
	handle("thin:ui:set", (patch) => writeUiSettings(stateDir, patch));
	handle("thin:hosts:list", () => hosts.list());
	handle("thin:hosts:add", (input) =>
		hosts.add({
			label: textArgument(input?.label),
			url: textArgument(input?.url),
			password: textArgument(input?.password),
		}),
	);
	handle("thin:hosts:update", async (url, changes) => {
		proxyBases.delete(textArgument(url));
		return hosts.update(url, {
			label: changes?.label === undefined ? undefined : textArgument(changes.label),
			url: changes?.url === undefined ? undefined : textArgument(changes.url),
			password: changes?.password === undefined ? undefined : textArgument(changes.password),
		});
	});
	handle("thin:hosts:remove", async (url) => {
		proxyBases.delete(textArgument(url));
		await hosts.remove(url);
	});
	handle("thin:hosts:disconnect", async (url) => {
		proxyBases.delete(textArgument(url));
		await hosts.disconnect(url);
	});
	handle("thin:hosts:connect", async (url, hostId) => {
		try {
			const view = await hosts.connect(textArgument(url), hostId === undefined ? undefined : textArgument(hostId));
			proxyBases.set(url, view.base);
			return view;
		} catch (error) {
			proxyBases.delete(url);
			throw error;
		}
	});
	handle("thin:render", (hostId,sessionId,resource) => {
		// Older engines ignore Connection-Allowlist, leaving WebRTC outside CSP.
		if (Number(process.versions.chrome?.split(".")[0] ?? 0) < 152) throw new Error("Update the thin desktop to view rendered pages safely.");
		return registry.renderUrl(textArgument(hostId),textArgument(sessionId),resource);
	});
	handle("thin:preview", (hostId, sessionId, url) =>
		thinArtifactUrl(registry.apiBase(textArgument(hostId)), textArgument(sessionId), textArgument(url)),
	);
	handle("thin:artifact:download", async (hostId, request: ArtifactDownloadRequest) => {
		if (downloadingArtifact) throw new Error("An artifact download is already in progress.");
		const host = textArgument(hostId);
		const base = registry.apiBase(host);
		const url = artifactDownloadUrl(base, request);
		downloadingArtifact = true;
		try {
			const result = await dialog.showSaveDialog(window!, {
				title: "Download artifact",
				defaultPath: path.join(app.getPath("downloads"), request.path.split("/").at(-1)!.replace(/[<>:"|?*]/g, "_")),
				buttonLabel: "Download",
				properties: ["showOverwriteConfirmation"],
			});
			if (result.canceled || !result.filePath) return { status: "cancelled" };
			if (registry.apiBase(host) !== base) throw new Error("The artifact host connection changed. Try again.");
			await saveArtifactDownload(url, result.filePath, devOrigin ?? "app://renderer");
			return { status: "saved" };
		} finally {
			downloadingArtifact = false;
		}
	});
	handle("thin:externalUrl", (hostId, url) => registry.externalUrl(textArgument(hostId), textArgument(url)));

	window = new BrowserWindow({
		width: 1400,
		height: 940,
		minWidth: 850,
		minHeight: 600,
		title: "Orchestrator.inc",
		icon: windowIconPath(),
		backgroundColor: "#171717",
		webPreferences: {
			preload: path.join(__dirname, "preload.cjs"),
			sandbox: true,
			contextIsolation: true,
			nodeIntegration: false,
			webSecurity: true,
			spellcheck: false,
			webviewTag: false,
			devTools: !app.isPackaged,
		},
	});
	// Wayland compositors can ignore the constructor icon; set it explicitly so
	// the window/taskbar icon is available on Linux and Windows.
	if (process.platform !== "darwin") {
		const icon = nativeImage.createFromPath(windowIconPath());
		if (!icon.isEmpty()) window.setIcon(icon);
	}
	// Electron does not display a browser beforeunload prompt. Honor renderer
	// dirty-state guards for close, reload and quit with a native confirmation.
	window.webContents.on("will-prevent-unload", (event) => {
		if (!window) return;
		const choice = dialog.showMessageBoxSync(window, {
			type: "warning",
			buttons: ["Keep editing", "Discard and leave"],
			defaultId: 0,
			cancelId: 0,
			title: "Unsaved changes",
			message: "Discard unsaved changes?",
			detail: "Changes that have not been saved will be lost.",
		});
		if (choice === 1) event.preventDefault();
	});
	window.webContents.setWindowOpenHandler(() => ({ action: "deny" }));
	// Renderer-owned menus prevent the DOM contextmenu event; this handles the
	// remaining text surfaces using native edit commands, without a new IPC API.
	window.webContents.on("context-menu", (_event, params) => {
		const template = textContextMenu(params);
		if (template.length) Menu.buildFromTemplate(template).popup({ window, frame: params.frame ?? undefined });
	});
	window.webContents.on("will-navigate", (event, url) => {
		if (!rendererNavigationAllowed(url, devOrigin)) event.preventDefault();
	});
	window.webContents.on("will-attach-webview", (event) => event.preventDefault());
	Menu.setApplicationMenu(
		Menu.buildFromTemplate([
			...(process.platform === "darwin" ? [{ role: "appMenu" as const }] : []),
			{ role: "editMenu" },
			{
				role: "viewMenu",
				submenu: [
					{ role: "reload" },
					{ role: "forceReload" },
					{ role: "toggleDevTools" },
					{ type: "separator" },
					{ role: "resetZoom" },
					// Custom actions halve Electron's default 0.5-level zoom step.
					{
						label: "Zoom In", accelerator: "CommandOrControl+Plus",
						click: () => {
							const contents = webContents.getFocusedWebContents();
							if (contents) contents.zoomLevel += 0.25;
						},
					},
					{
						label: "Zoom Out", accelerator: "CommandOrControl+-",
						click: () => {
							const contents = webContents.getFocusedWebContents();
							if (contents) contents.zoomLevel -= 0.25;
						},
					},
					{ type: "separator" },
					{ role: "togglefullscreen" },
				],
			},
			{ role: "windowMenu" },
		]),
	);
	await window.loadURL(devUrl ?? "app://renderer/thin-client.html");
});

app.on("window-all-closed", () => {
	void registry.closeAll().finally(() => app.quit());
});
app.on("will-quit", () => {
	void registry.closeAll();
});
