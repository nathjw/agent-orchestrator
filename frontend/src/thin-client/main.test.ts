// @vitest-environment node
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => {
	const frame = { url: "app://renderer/thin-client.html" };
	const webContents = { mainFrame: frame, setWindowOpenHandler: vi.fn(), on: vi.fn(), isFocused: vi.fn(() => true), paste: vi.fn() };
	return {
		frame,
		webContents,
		handlers: new Map<string, (...args: any[]) => unknown>(),
		external: vi.fn(),
		requestFilter: vi.fn(),
		permissions: vi.fn(),
		permissionCheck: vi.fn(),
		downloads: vi.fn(),
		preferences: vi.fn(),
		menuTemplate: vi.fn(),
		popup: vi.fn(),
		hasSwitch: vi.fn((_flag: string) => false),
		enableSandbox: vi.fn(),
	};
});
vi.mock("electron", () => ({
	app: {
		setPath: vi.fn(),
		setName: vi.fn(),
		commandLine: { appendSwitch: vi.fn(), hasSwitch: mocks.hasSwitch },
		enableSandbox: mocks.enableSandbox,
		whenReady: async () => undefined,
		on: vi.fn(),
		getVersion: () => "test",
		quit: vi.fn(),
	},
	BrowserWindow: class {
		webContents = mocks.webContents;
		constructor(options: unknown) {
			mocks.preferences(options);
		}
		loadURL = vi.fn(async () => undefined);
		isFocused = () => true;
	},
	clipboard: { writeText: vi.fn() },
	ipcMain: { handle: (channel: string, handler: (...args: any[]) => unknown) => mocks.handlers.set(channel, handler) },
	Menu: { buildFromTemplate: (items: unknown) => { mocks.menuTemplate(items); return { popup: mocks.popup }; }, setApplicationMenu: vi.fn() },
	protocol: { registerSchemesAsPrivileged: vi.fn(), handle: vi.fn() },
	safeStorage: { isEncryptionAvailable: () => false },
	session: {
		defaultSession: {
			setPermissionRequestHandler: mocks.permissions,
			setPermissionCheckHandler: mocks.permissionCheck,
			on: mocks.downloads,
			webRequest: { onBeforeRequest: mocks.requestFilter },
		},
	},
	shell: { openExternal: mocks.external },
}));

let directory: string | undefined;
beforeEach(() => {
	// Startup and refusal cases must also work when their order is shuffled.
	vi.resetModules();
	vi.resetAllMocks();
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
			webPreferences: expect.objectContaining({
				sandbox: true,
				contextIsolation: true,
				nodeIntegration: false,
				webSecurity: true,
				webviewTag: false,
			}),
		}),
	);
	expect([...mocks.handlers.keys()]).toEqual([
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
		"thin:externalUrl",
	]);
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

it.each(["no-sandbox", "disable-gpu-sandbox", "disable-seccomp-filter-sandbox", "disable-setuid-sandbox"])(
	"refuses startup with --%s before creating a window",
	async (flag) => {
		mocks.hasSwitch.mockImplementation((value) => value === flag);
		await expect(import("./main")).rejects.toThrow(`remove --${flag}`);
		expect(mocks.preferences).not.toHaveBeenCalled();
		expect(mocks.enableSandbox).not.toHaveBeenCalled();
	},
);
