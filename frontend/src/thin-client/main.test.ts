// @vitest-environment node
import { mkdir, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

// main.ts resolves the unpackaged icon from its own directory, which is this
// test file's directory. Build the expected path with the platform separator.
const devIcon = join(__dirname, "../../assets/icon.png");

const mocks = vi.hoisted(() => {
	const frame = { url: "app://renderer/thin-client.html" };
	const webContents = { send: vi.fn(), mainFrame: frame, setWindowOpenHandler: vi.fn(), on: vi.fn(), isFocused: vi.fn(() => true), paste: vi.fn() };
	return {
		frame,
		webContents,
		handlers: new Map<string, (...args: any[]) => unknown>(),
		external: vi.fn(),
		saveDialog: vi.fn(),
confirmLeave: vi.fn(),
		saveArtifact: vi.fn(),
		requestFilter: vi.fn(),
		permissions: vi.fn(),
		permissionCheck: vi.fn(),
		downloads: vi.fn(),
		preferences: vi.fn(),
		menuTemplate: vi.fn(),
		popup: vi.fn(),
		hasSwitch: vi.fn((_flag: string) => false),
		enableSandbox: vi.fn(),
		flushStorageData: vi.fn(),
		whenReady: vi.fn(async () => undefined),
		lock: vi.fn(() => true),
		quit: vi.fn(),
		appOn: vi.fn(),
		exit: vi.fn(),
		show: vi.fn(),
		focus: vi.fn(),
		visible: vi.fn(() => true),
		keyring: vi.fn(() => false),
		windows: [0, 1].map(() => ({ setEnabled: vi.fn(), webContents: { send: vi.fn() } })),
		createIcon: vi.fn(),
		setIcon: vi.fn(),
		desktopName: vi.fn(),
		appId: vi.fn(),
		appDetails: vi.fn(),
		readShortcut: vi.fn(),
		writeShortcut: vi.fn(),
		getPath: vi.fn(() => "/tmp/downloads"),
		appState: { isPackaged: false },
	};
});
vi.mock("electron", () => ({
	app: {
		get isPackaged() { return mocks.appState.isPackaged; },
		setPath: vi.fn(),
		setName: vi.fn(),
		setAppUserModelId: mocks.appId,
		setDesktopName: mocks.desktopName,
		commandLine: { appendSwitch: vi.fn(), hasSwitch: mocks.hasSwitch },
		enableSandbox: mocks.enableSandbox,
		whenReady: mocks.whenReady,
		on: mocks.appOn,
		requestSingleInstanceLock: mocks.lock,
		getVersion: () => "test",
		getPath: mocks.getPath,
		quit: mocks.quit,
		exit: mocks.exit,
	},
	BrowserWindow: class {
		static getAllWindows = () => mocks.windows;
		on = vi.fn();
		webContents = mocks.webContents;
		constructor(options: unknown) {
			mocks.preferences(options);
		}
		loadURL = vi.fn(async () => undefined);
		isFocused = () => true;
		setIcon = mocks.setIcon;
		setAppDetails = mocks.appDetails;
		show = mocks.show;
		isVisible = mocks.visible;
		isDestroyed = () => false;
		isMinimized = () => false;
		focus = mocks.focus;
	},
	nativeImage: { createFromPath: mocks.createIcon },
	clipboard: { writeText: vi.fn() },
	dialog: { showSaveDialog: mocks.saveDialog, showMessageBoxSync: mocks.confirmLeave },
	ipcMain: { handle: (channel: string, handler: (...args: any[]) => unknown) => mocks.handlers.set(channel, handler) },
	Menu: { buildFromTemplate: (items: unknown) => { mocks.menuTemplate(items); return { popup: mocks.popup }; }, setApplicationMenu: vi.fn() },
	protocol: { registerSchemesAsPrivileged: vi.fn(), handle: vi.fn() },
	safeStorage: {
		isEncryptionAvailable: mocks.keyring,
		getSelectedStorageBackend: () => "gnome_libsecret",
		encryptString: () => Buffer.from("protected"),
		decryptString: () => "restored",
	},
	session: {
		defaultSession: {
			flushStorageData: mocks.flushStorageData,
			setPermissionRequestHandler: mocks.permissions,
			setPermissionCheckHandler: mocks.permissionCheck,
			on: mocks.downloads,
			webRequest: { onBeforeRequest: mocks.requestFilter },
		},
	},
	shell: { openExternal: mocks.external, readShortcutLink: mocks.readShortcut, writeShortcutLink: mocks.writeShortcut },
}));

vi.mock("./artifact-download", async (original) => ({
	...await original<typeof import("./artifact-download")>(),
	saveArtifactDownload: mocks.saveArtifact,
}));

let directory: string | undefined;
beforeEach(() => {
	// Startup and refusal cases must also work when their order is shuffled.
	vi.resetModules();
	vi.resetAllMocks();
	mocks.createIcon.mockReturnValue({ isEmpty: () => false });
	mocks.appState.isPackaged = false;
	mocks.handlers.clear();
	directory = undefined;
});
afterEach(async () => {
	vi.unstubAllEnvs();
	vi.unstubAllGlobals();
	if (directory) await rm(directory, { recursive: true, force: true });
});

it("starts a sandboxed remote shell with a closed IPC, permission and network surface", async () => {
	directory = await mkdtemp(join(tmpdir(), "ao-thin-main-"));
	vi.stubEnv("AO_DATA_DIR", directory);
	vi.stubGlobal("MAIN_WINDOW_VITE_NAME", "main_window");
	await import("./main");
	await vi.waitFor(() => expect(mocks.preferences).toHaveBeenCalledOnce());
	expect(mocks.enableSandbox).toHaveBeenCalledOnce();
	expect(mocks.preferences).toHaveBeenCalledWith(
		expect.objectContaining({
			icon: devIcon,
			webPreferences: expect.objectContaining({
				sandbox: true,
				contextIsolation: true,
				nodeIntegration: false,
				webSecurity: true,
				webviewTag: false,
			}),
		}),
	);
	if (process.platform === "darwin") {
		expect(mocks.createIcon).not.toHaveBeenCalled();
		expect(mocks.setIcon).not.toHaveBeenCalled();
	} else {
		expect(mocks.createIcon).toHaveBeenCalledWith(devIcon);
		expect(mocks.setIcon).toHaveBeenCalledOnce();
	}
	expect([...mocks.handlers.keys()]).toEqual([
		"thin:update:restore",
		"thin:update:ready",
		"thin:update:status",
		"thin:update:check",
		"thin:update:later",
		"thin:update:apply",
		"thin:version",
		"thin:openExternal",
		"thin:copy",
		"thin:paste",
		"thin:ui:get",
		"thin:ui:set",
		"thin:hosts:list",
		"thin:hosts:add",
		"thin:hosts:update",
		"thin:hosts:remove",
		"thin:hosts:disconnect",
		"thin:hosts:connect",
		"thin:render",
		"thin:preview",
		"thin:artifact:download",
		"thin:externalUrl",
	]);
	const untrusted = { sender: mocks.webContents, senderFrame: { url: "http://render.localhost/" } };
	expect(() => mocks.handlers.get("thin:artifact:download")!(untrusted, "host", { sessionId: "agent", path: "report.md" })).toThrow("Untrusted IPC");
	for (const channel of ["ready", "restore", "later", "apply", "status", "check"]) {
		expect(() => mocks.handlers.get("thin:update:" + channel)!(untrusted)).toThrow("Untrusted IPC");
	}
	expect(mocks.saveDialog).not.toHaveBeenCalled();
	const sender = { sender: mocks.webContents, senderFrame: mocks.frame };
	expect(() => mocks.handlers.get("thin:render")!(sender, "host", "session", { renderId: "page" }))
		.toThrow("Update the thin desktop"); // Node fixture has no supported Chromium engine.
	expect(() =>
		mocks.handlers.get("thin:version")!({ ...sender, senderFrame: { url: "https://untrusted.invalid" } }),
	).toThrow("Untrusted IPC");
	expect(() => mocks.handlers.get("thin:openExternal")!(sender, "file:///tmp/run")).toThrow("Only HTTP(S)");
	expect(mocks.external).not.toHaveBeenCalled();
	const contextMenu = mocks.webContents.on.mock.calls.find(([name]) => name === "context-menu")![1];
	const textContext = {
		frame: mocks.frame, isEditable: false, selectionText: "Selected message",
		editFlags: { canCopy: true, canSelectAll: true },
	};
	contextMenu({}, textContext);
	expect(mocks.menuTemplate).toHaveBeenLastCalledWith([
		{ role: "copy", enabled: true }, { type: "separator" }, { role: "selectAll", enabled: true },
	]);
	expect(mocks.popup).toHaveBeenCalledWith({ window: expect.objectContaining({ webContents: mocks.webContents }), frame: mocks.frame });
	contextMenu({}, { ...textContext, selectionText: "" });
	expect(mocks.popup).toHaveBeenCalledOnce();
	const permission = vi.fn();
	mocks.permissions.mock.calls[0][0]({}, "media", permission);
	expect(permission).toHaveBeenCalledWith(false);
	expect(mocks.permissionCheck.mock.calls[0][0]()).toBe(false);
	const fullscreen = mocks.permissionCheck.mock.calls[0][0];
	expect(fullscreen(mocks.webContents, "fullscreen", "app://renderer", { isMainFrame: true, requestingUrl: mocks.frame.url })).toBe(true);
	expect(fullscreen(mocks.webContents, "fullscreen", "app://renderer", { isMainFrame: false, requestingUrl: mocks.frame.url })).toBe(false);
	expect(fullscreen({}, "fullscreen", "app://renderer", { isMainFrame: true, requestingUrl: mocks.frame.url })).toBe(false);
	expect(fullscreen(mocks.webContents, "clipboard-read", "app://renderer", { isMainFrame: true, requestingUrl: mocks.frame.url })).toBe(false);
	expect(fullscreen(mocks.webContents, "fullscreen", "https://untrusted.invalid", { isMainFrame: true, requestingUrl: "https://untrusted.invalid" })).toBe(false);
	mocks.permissions.mock.calls[0][0](mocks.webContents, "fullscreen", permission, { isMainFrame: true, requestingUrl: mocks.frame.url });
	expect(permission).toHaveBeenLastCalledWith(true);
	mocks.handlers.get("thin:paste")!(sender);
	expect(mocks.webContents.paste).toHaveBeenCalledOnce();
	mocks.webContents.isFocused.mockReturnValue(false);
	expect(() => mocks.handlers.get("thin:paste")!(sender)).toThrow("focused desktop");
	expect(mocks.webContents.paste).toHaveBeenCalledOnce();
	mocks.webContents.isFocused.mockReturnValue(true);
	const request = vi.fn();
	mocks.requestFilter.mock.calls[0][0]({ url: "http://127.0.0.1:3001/api/v1/sessions" }, request);
	expect(request).toHaveBeenCalledWith({ cancel: true });
	const preventDefault = vi.fn();
	mocks.downloads.mock.calls[0][1]({ preventDefault });
	expect(preventDefault).toHaveBeenCalledOnce();
});

it("uses the packaged resources icon and skips an empty image", async () => {
	const resources = Object.getOwnPropertyDescriptor(process, "resourcesPath");
	Object.defineProperty(process, "resourcesPath", { value: "/tmp/ao-resources", configurable: true });
	try {
		const packagedIcon = join("/tmp/ao-resources", "icon.png");
		mocks.appState.isPackaged = true;
		mocks.createIcon.mockReturnValue({ isEmpty: () => true });
		directory = await mkdtemp(join(tmpdir(), "ao-thin-main-"));
		vi.stubEnv("AO_DATA_DIR", directory);
		vi.stubGlobal("MAIN_WINDOW_VITE_NAME", "main_window");
		await import("./main");
		await vi.waitFor(() => expect(mocks.preferences).toHaveBeenCalledOnce());
		expect(mocks.preferences).toHaveBeenCalledWith(expect.objectContaining({
			title: "Agent Orchestrator",
			icon: packagedIcon,
		}));
		if (process.platform === "darwin") expect(mocks.createIcon).not.toHaveBeenCalled();
		else expect(mocks.createIcon).toHaveBeenCalledWith(packagedIcon);
		expect(mocks.setIcon).not.toHaveBeenCalled();
	} finally {
		if (resources) Object.defineProperty(process, "resourcesPath", resources);
		else delete (process as { resourcesPath?: string }).resourcesPath;
	}
});

it("skips the runtime icon calls on macOS", async () => {
	const platform = Object.getOwnPropertyDescriptor(process, "platform");
	Object.defineProperty(process, "platform", { value: "darwin", configurable: true });
	try {
		directory = await mkdtemp(join(tmpdir(), "ao-thin-main-"));
		vi.stubEnv("AO_DATA_DIR", directory);
		vi.stubGlobal("MAIN_WINDOW_VITE_NAME", "main_window");
		await import("./main");
		await vi.waitFor(() => expect(mocks.preferences).toHaveBeenCalledOnce());
		expect(mocks.preferences).toHaveBeenCalledWith(expect.objectContaining({ icon: devIcon }));
		expect(mocks.createIcon).not.toHaveBeenCalled();
		expect(mocks.setIcon).not.toHaveBeenCalled();
	} finally {
		if (platform) Object.defineProperty(process, "platform", platform);
	}
});

it.each(["no-sandbox", "disable-gpu-sandbox", "disable-seccomp-filter-sandbox", "disable-setuid-sandbox"])(
	"refuses startup with --%s before creating a window",
	async (flag) => {
		mocks.hasSwitch.mockImplementation((value) => value === flag);
		await expect(import("./main")).rejects.toThrow(`remove --${flag}`);
		expect(mocks.preferences).not.toHaveBeenCalled();
		expect(mocks.enableSandbox).not.toHaveBeenCalled();
	},
);


async function downloadHandler() {
	directory = await mkdtemp(join(tmpdir(), "ao-thin-main-download-"));
	vi.stubEnv("AO_DATA_DIR", directory);
	vi.stubGlobal("MAIN_WINDOW_VITE_NAME", "main_window");
	const { RemoteRegistry } = await import("../main/remote-registry");
	const base = vi.spyOn(RemoteRegistry.prototype, "apiBase").mockReturnValue("http://127.0.0.1:43123/host-token");
	await import("./main");
	await vi.waitFor(() => expect(mocks.preferences).toHaveBeenCalledOnce());
	const sender = { sender: mocks.webContents, senderFrame: mocks.frame };
	return { base, run: (request = { sessionId: "child", path: "reports/chart.svg" }) => mocks.handlers.get("thin:artifact:download")!(sender, "host-b", request) };
}
it("cancels without fetching or writing and retains the owning host", async () => {
	const { base, run } = await downloadHandler();
	mocks.saveDialog.mockResolvedValue({ canceled: true });
	await expect(run()).resolves.toEqual({ status: "cancelled" });
	expect(base).toHaveBeenCalledWith("host-b");
	expect(mocks.saveArtifact).not.toHaveBeenCalled();
});
it("saves only to the native dialog's selected destination", async () => {
	const { run } = await downloadHandler();
	mocks.saveDialog.mockResolvedValue({ canceled: false, filePath: "/tmp/chosen.svg" });
	await expect(run()).resolves.toEqual({ status: "saved" });
	expect(mocks.saveArtifact).toHaveBeenCalledExactlyOnceWith("http://127.0.0.1:43123/host-token/api/v1/sessions/child/preview/files/reports/chart.svg?source=artifact&raw=true", "/tmp/chosen.svg", "app://renderer");
});
it("rejects a host connection changed while the native dialog was open", async () => {
	const { base, run } = await downloadHandler();
	mocks.saveDialog.mockImplementation(async () => { base.mockReturnValue("http://127.0.0.1:43123/replaced-token"); return { canceled: false, filePath: "/tmp/chosen.svg" }; });
	await expect(run()).rejects.toThrow("host connection changed");
	expect(mocks.saveArtifact).not.toHaveBeenCalled();
});
it("rejects unsafe paths before opening a dialog and serializes native save operations", async () => {
	const { run } = await downloadHandler();
	await expect(run({ sessionId: "child", path: "../secret" })).rejects.toThrow("Invalid artifact path");
	expect(mocks.saveDialog).not.toHaveBeenCalled();
	let finish!: (result: { canceled: true }) => void;
	mocks.saveDialog.mockImplementation(() => new Promise(resolve => { finish = resolve; }));
	const first = run();
	await expect(run()).rejects.toThrow("already in progress");
	finish({ canceled: true });
	await expect(first).resolves.toEqual({ status: "cancelled" });
});


it("honors the renderer unsaved-change guard before closing or reloading", async () => {
 directory = await mkdtemp(join(tmpdir(), "ao-thin-main-"));
 vi.stubEnv("AO_DATA_DIR", directory);
 vi.stubGlobal("MAIN_WINDOW_VITE_NAME", "main_window");
 await import("./main");
 await vi.waitFor(() => expect(mocks.preferences).toHaveBeenCalledOnce());
 const listener = mocks.webContents.on.mock.calls.find(([name]) => name === "will-prevent-unload")?.[1];
 expect(listener).toBeTypeOf("function");
 const event = { preventDefault: vi.fn() };
 mocks.confirmLeave.mockReturnValue(0);
 listener(event);
 expect(event.preventDefault).not.toHaveBeenCalled();
 mocks.confirmLeave.mockReturnValue(1);
 listener(event);
 expect(event.preventDefault).toHaveBeenCalledOnce();
});

it("blocks every client window, flushes drafts and restores interaction on a failed update", async () => {
	directory = await mkdtemp(join(tmpdir(), "ao-managed-"));
	vi.stubEnv("AO_DATA_DIR", directory);
	vi.stubEnv("AO_MANAGED_CLIENT_ROOT", directory);
	vi.stubGlobal("MAIN_WINDOW_VITE_NAME", "main_window");
	mocks.appState.isPackaged = true;
	const resources = Object.getOwnPropertyDescriptor(process, "resourcesPath");
	Object.defineProperty(process, "resourcesPath", { value: directory, configurable: true });
	try {
		const install = await import("./update/install");
		const releases = await import("./update/releases");
		vi.spyOn(install, "installation").mockResolvedValue({
			current: "v1.0.0", versions: "v1.0.0\n", root: directory, access: "gh", target: "client-linux-x64",
		});
		vi.spyOn(releases, "resolveRelease").mockResolvedValue({ identity: { tag: "v1.1.0" } } as import("./update/releases").Release);
		const snapshot = join(directory, "update-drafts");
		let saved: string | undefined;
		vi.spyOn(install, "stage").mockImplementation(async () => {
			saved = await readFile(snapshot, "utf8");
			throw new Error("private diagnostic");
		});
		await import("./main");
		await vi.waitFor(() => expect(mocks.preferences).toHaveBeenCalledOnce());
		const sender = { sender: mocks.webContents, senderFrame: mocks.frame };
		await mocks.handlers.get("thin:update:ready")!(sender);
		await vi.waitFor(() => expect(mocks.windows[0].webContents.send).toHaveBeenCalled());
		await mocks.handlers.get("thin:update:apply")!(sender, "v1.1.0", "unsent draft");
		expect(install.stage).not.toHaveBeenCalled();
		mocks.keyring.mockReturnValue(true);
		await mocks.handlers.get("thin:update:apply")!(sender, "v1.1.0", "unsent draft");
		expect(saved).toBe("protected");
		expect(mocks.flushStorageData).toHaveBeenCalledOnce();
		await expect(readFile(snapshot)).rejects.toMatchObject({ code: "ENOENT" });
		for (const client of mocks.windows) {
			expect(client.setEnabled).toHaveBeenCalledWith(false);
			expect(client.setEnabled).toHaveBeenLastCalledWith(true);
			expect(client.webContents.send).toHaveBeenCalledWith("thin:update:change",
				{ phase: "failed", tag: "v1.1.0", reason: "install" });
			expect(client.webContents.send).toHaveBeenLastCalledWith("thin:update:statusChanged",
				expect.objectContaining({ installedTag: "v1.0.0", offeredTag: "v1.1.0", checking: false }));
			expect(JSON.stringify(client.webContents.send.mock.calls)).not.toMatch(/private|unsent/);
			client.setEnabled.mockClear();
		}
		// Each repeated disable stacks another modal sheet on macOS.
		vi.mocked(install.stage).mockImplementation(async (_, __, folder, progress) => {
			for (let i = 0; i <= 100; i++) progress(i);
			progress();
			return folder;
		});
		const activation = await import("./update/activation");
		vi.spyOn(activation, "activate").mockResolvedValue();
		mocks.quit.mockImplementation(() => {
			for (const client of mocks.windows) expect(client.setEnabled.mock.calls).toEqual([[false], [true]]);
		});
		await mocks.handlers.get("thin:update:apply")!(sender, "v1.1.0", "unsent draft");
		expect(mocks.quit).toHaveBeenCalledOnce();
		expect(activation.activate).toHaveBeenCalledOnce();
		expect(await readFile(snapshot, "utf8")).toBe("protected");
	} finally {
		vi.restoreAllMocks();
		if (resources) Object.defineProperty(process, "resourcesPath", resources);
		else delete (process as { resourcesPath?: string }).resourcesPath;
	}
});

it.each([true, false])("associates the packaged Linux window with its own desktop file (managed %s)", async managed => {
	directory = await mkdtemp(join(tmpdir(), "ao linux desktop "));
	vi.stubEnv("AO_DATA_DIR", directory);
	vi.stubEnv("AO_MANAGED_CLIENT_ROOT", managed ? directory : "");
	vi.stubGlobal("process", { ...process, platform: "linux", resourcesPath: directory });
	vi.stubGlobal("MAIN_WINDOW_VITE_NAME", "main_window");
	mocks.appState.isPackaged = true;
	await import("./main");
	await vi.waitFor(() => expect(mocks.preferences).toHaveBeenCalledOnce());
	expect(mocks.desktopName).toHaveBeenCalledExactlyOnceWith(managed ? "ao-managed-client.desktop" : "ao-remote.desktop");
	expect(mocks.desktopName).toHaveBeenCalledBefore(mocks.whenReady);
	const icon = join(directory, "icon.png");
	expect(mocks.preferences).toHaveBeenCalledWith(expect.objectContaining({ icon }));
	expect(mocks.createIcon).toHaveBeenCalledWith(icon);
	expect(mocks.setIcon).toHaveBeenCalledOnce();
});

it("quits a duplicate managed desktop before Electron initializes the shared profile", async () => {
	directory = await mkdtemp(join(tmpdir(), "ao-duplicate-"));
	vi.stubEnv("AO_DATA_DIR", directory);
	vi.stubEnv("AO_MANAGED_CLIENT_ROOT", directory);
	mocks.appState.isPackaged = true;
	mocks.lock.mockReturnValue(false);
	const link = "ao://sandbox/12345/" + "a".repeat(64);
	vi.stubEnv("AO_SANDBOX_LINK", link);
	await import("./main");
	expect(mocks.lock).toHaveBeenCalledWith({ sandboxLink: link });
	expect(process.env.AO_SANDBOX_LINK).toBeUndefined();
	expect(mocks.quit).toHaveBeenCalledOnce();
	expect(mocks.whenReady).not.toHaveBeenCalled();
	expect(mocks.preferences).not.toHaveBeenCalled();
});

it("lets the update monitor start while the desktop owns the single-instance lock", async () => {
	directory = await mkdtemp(join(tmpdir(), "ao-monitor-"));
	vi.stubEnv("AO_DATA_DIR", directory);
	vi.stubEnv("AO_MANAGED_CLIENT_ROOT", directory);
	vi.stubEnv("AO_CLIENT_MONITOR", "a".repeat(36));
	mocks.appState.isPackaged = true;
	mocks.lock.mockReturnValue(false);
	try {
		const install = await import("./update/install");
		vi.spyOn(install, "installation").mockResolvedValue({
			current: "v1.0.0", versions: "v1.0.0\n", root: directory, access: "gh", target: "client-windows-x64",
		});
		const monitor = vi.spyOn(await import("./update/activation"), "monitor").mockResolvedValue();
		await import("./main");
		await vi.waitFor(() => expect(mocks.exit).toHaveBeenCalledOnce());
		expect(monitor).toHaveBeenCalledOnce();
		expect(mocks.lock).not.toHaveBeenCalled();
		expect(mocks.preferences).not.toHaveBeenCalled();
	} finally {
		vi.restoreAllMocks();
	}
});

it("registers a stable Windows pin before showing the desktop and configures the managed shortcut in redirected Programs", async () => {
	directory = await mkdtemp(join(tmpdir(), "ao managed desktop "));
	vi.stubGlobal("MAIN_WINDOW_VITE_NAME", "main_window");
	vi.stubEnv("AO_DATA_DIR", directory);
	vi.stubEnv("AO_MANAGED_CLIENT_ROOT", directory);
	vi.stubGlobal("process", { ...process, platform: "win32", resourcesPath: directory });
	mocks.appState.isPackaged = true;
	mocks.getPath.mockReturnValue(join(directory, "AppData"));
	const scripts = join(directory, "releases/v1.1.0/scripts");
	const programs = join(directory, "Redirected Start Menu/Programs");
	const launcher = join(directory, "launch.exe");
	await mkdir(scripts, { recursive: true });
	await writeFile(join(scripts, "launch.exe"), "new");
	await writeFile(launcher, "old");
	await mkdir(programs, { recursive: true });
	const shortcut = join(programs, "Agent Orchestrator.lnk");
	await writeFile(shortcut, "owned");
	mocks.readShortcut.mockReturnValue({ target: launcher });
	try {
		const lookup = vi.spyOn(await import("./update/native"), "windowsPrograms").mockResolvedValue(programs);
		vi.spyOn(await import("./update/install"), "installation").mockResolvedValue({
			current: "v1.1.0", versions: "v1.1.0\n", root: directory, access: "gh", target: "client-windows-x64",
		});
		await import("./main");
		await vi.waitFor(() => expect(mocks.show).toHaveBeenCalledOnce());
		expect(mocks.preferences).toHaveBeenCalledWith(expect.objectContaining({ show: false }));
		expect(await readFile(launcher, "utf8")).toBe("new");
		const appId = "io.nathanw.AgentOrchestrator";
		expect(mocks.appId).toHaveBeenCalledWith(appId);
		expect(lookup).toHaveBeenCalledExactlyOnceWith(join(scripts, "launch.exe"));
		await vi.waitFor(() => expect(mocks.writeShortcut).toHaveBeenCalledOnce());
		expect(mocks.writeShortcut).toHaveBeenCalledExactlyOnceWith(shortcut, "update", {
			target: launcher, cwd: directory, icon: launcher, iconIndex: 0, appUserModelId: appId,
		});
		expect(mocks.appDetails).toHaveBeenCalledWith({
			appId, appIconPath: launcher, appIconIndex: 0, relaunchCommand: `"${launcher}"`, relaunchDisplayName: "Agent Orchestrator",
		});
		expect(mocks.appDetails).toHaveBeenCalledBefore(mocks.show);
	} finally {
		vi.restoreAllMocks();
	}
});

it("reveals the Windows trial only after activation and recovers on relaunch", async () => {
	directory = await mkdtemp(join(tmpdir(), "ao-trial-"));
	vi.stubEnv("AO_DATA_DIR", directory);
	vi.stubEnv("AO_MANAGED_CLIENT_ROOT", directory);
	vi.stubEnv("AO_CLIENT_ATTEMPT", "a".repeat(36));
	vi.stubGlobal("MAIN_WINDOW_VITE_NAME", "main_window");
	vi.stubGlobal("process", { ...process, platform: "win32", resourcesPath: directory });
	mocks.appState.isPackaged = true;
	mocks.getPath.mockReturnValue(join(directory, "AppData"));
	const scripts = join(directory, "releases/v1.1.0/scripts");
	await mkdir(scripts, { recursive: true });
	await writeFile(join(scripts, "launch.exe"), "new");
	const launcher = join(directory, "launch.exe");
	try {
		const lookup = vi.spyOn(await import("./update/native"), "windowsPrograms").mockRejectedValue(new Error("Programs unavailable"));
		const install = await import("./update/install");
		vi.spyOn(install, "installation").mockResolvedValue({
			current: "v1.1.0", versions: "v1.1.0\nv1.0.0\n", root: directory, access: "gh", target: "client-windows-x64",
		});
		vi.spyOn(await import("./update/activation"), "acknowledge").mockResolvedValue(false);
		vi.spyOn(await import("./update/releases"), "resolveRelease").mockResolvedValue(undefined);
		await import("./main");
		await vi.waitFor(() => expect(mocks.preferences).toHaveBeenCalledOnce());
		const relaunch = mocks.appOn.mock.calls.find(([name]) => name === "second-instance")![1];
		expect(mocks.preferences).toHaveBeenCalledWith(expect.objectContaining({ show: false }));
		relaunch();
		expect(mocks.show).not.toHaveBeenCalled();
		expect(mocks.focus).not.toHaveBeenCalled();
		expect(mocks.appDetails).not.toHaveBeenCalled();
		expect(lookup).not.toHaveBeenCalled();
		await expect(readFile(launcher)).rejects.toMatchObject({ code: "ENOENT" });

		await mocks.handlers.get("thin:update:ready")!({ sender: mocks.webContents, senderFrame: mocks.frame });
		expect(mocks.show).toHaveBeenCalledOnce();
		expect(lookup).toHaveBeenCalledOnce();
		expect(mocks.writeShortcut).not.toHaveBeenCalled();
		expect(await readFile(launcher, "utf8")).toBe("new");
		expect(mocks.appDetails).toHaveBeenCalledBefore(mocks.show);
		mocks.show.mockClear();
		mocks.visible.mockReturnValueOnce(false);
		relaunch();
		expect(mocks.show).toHaveBeenCalledOnce();
		expect(mocks.focus).toHaveBeenCalledOnce();
	} finally {
		vi.restoreAllMocks();
	}
});

it("never exposes a trial whose protected drafts could not be restored, even if Later is invoked", async () => {
	directory = await mkdtemp(join(tmpdir(), "ao-trial-"));
	const snapshot = join(directory, "update-drafts");
	await writeFile(snapshot, "protected");
	vi.stubEnv("AO_DATA_DIR", directory);
	vi.stubEnv("AO_MANAGED_CLIENT_ROOT", directory);
	vi.stubEnv("AO_CLIENT_ATTEMPT", "a".repeat(36));
	vi.stubGlobal("MAIN_WINDOW_VITE_NAME", "main_window");
	mocks.appState.isPackaged = true;
	const resources = Object.getOwnPropertyDescriptor(process, "resourcesPath");
	Object.defineProperty(process, "resourcesPath", { value: directory, configurable: true });
	vi.useFakeTimers();
	try {
		const install = await import("./update/install");
		vi.spyOn(install, "installation").mockResolvedValue({
			current: "v1.1.0", versions: "v1.1.0\nv1.0.0\n", root: directory, access: "gh", target: "client-linux-x64",
		});
		await import("./main");
		await vi.waitFor(() => expect(mocks.preferences).toHaveBeenCalledOnce());
		const sender = { sender: mocks.webContents, senderFrame: mocks.frame };
		await expect(mocks.handlers.get("thin:update:restore")!(sender)).rejects.toThrow();
		await mocks.handlers.get("thin:update:later")!(sender);
		expect(mocks.preferences).toHaveBeenCalledWith(expect.objectContaining({ show: false }));
		expect(mocks.show).not.toHaveBeenCalled();
		expect(mocks.exit).toHaveBeenCalledWith(1);
		await vi.advanceTimersByTimeAsync(45_000);
		expect(mocks.exit).toHaveBeenCalledOnce();
		expect(await readFile(snapshot, "utf8")).toBe("protected");
	} finally {
		vi.useRealTimers();
		vi.restoreAllMocks();
		if (resources) Object.defineProperty(process, "resourcesPath", resources);
		else delete (process as { resourcesPath?: string }).resourcesPath;
	}
});

it("opens startup and second-instance links after renderer readiness without forwarding credentials", async () => {
	directory = await mkdtemp(join(tmpdir(), "ao-sandbox-"));
	vi.stubGlobal("MAIN_WINDOW_VITE_NAME", "main_window");
	vi.stubEnv("AO_DATA_DIR", directory);
	vi.stubEnv("AO_MANAGED_CLIENT_ROOT", directory);
	mocks.appState.isPackaged = true;
	const link = "ao://sandbox/12345/" + "b".repeat(64);
	vi.stubEnv("AO_SANDBOX_LINK", link);
	const open = vi.spyOn(await import("./sandbox-link"), "openSandboxLink").mockResolvedValue({hostId:"demo"});
	const resources = Object.getOwnPropertyDescriptor(process, "resourcesPath");
	Object.defineProperty(process, "resourcesPath", { configurable: true, value: directory });
	try {
		await import("./main");
		await vi.waitFor(() => expect(mocks.preferences).toHaveBeenCalledOnce());
		const relaunch = mocks.appOn.mock.calls.find(([name]) => name === "second-instance")![1];
		expect(open).not.toHaveBeenCalled();
		await mocks.handlers.get("thin:update:ready")!({ sender: mocks.webContents, senderFrame: mocks.frame });
		await vi.waitFor(() => expect(mocks.webContents.send).toHaveBeenCalledWith("thin:hosts:opened", {hostId:"demo"}));
		relaunch(null, [link], "", {sandboxLink:"https://example.org"});
		expect(open).toHaveBeenCalledOnce();
		relaunch(null, [], "", {sandboxLink:link});
		await vi.waitFor(() => expect(open).toHaveBeenCalledTimes(2));
		expect(mocks.focus).toHaveBeenCalled();
	} finally {
		if (resources) Object.defineProperty(process, "resourcesPath", resources);
		else delete (process as { resourcesPath?: string }).resourcesPath;
		open.mockRestore();
	}
});
