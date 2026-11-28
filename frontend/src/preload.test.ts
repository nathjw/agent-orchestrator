import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { CLOSE_SHELL_TERMINAL_SHORTCUT_CHANNEL, APP_MENU_ACTION_CHANNEL, APP_SHORTCUT_CHANNEL, KEYBOARD_SHORTCUTS_HELP_CHANNEL, NEXT_SESSION_SHORTCUT_CHANNEL, NEXT_TAB_SHORTCUT_CHANNEL, NEW_SESSION_SHORTCUT_CHANNEL, NEW_SHELL_TERMINAL_SHORTCUT_CHANNEL, OPEN_SETTINGS_SHORTCUT_CHANNEL, PREVIOUS_SESSION_SHORTCUT_CHANNEL, PREVIOUS_TAB_SHORTCUT_CHANNEL, SET_CLOSE_SHELL_TERMINAL_SHORTCUT_ENABLED_CHANNEL } from "./shared/shortcuts";
import { SET_CHAT_DRAFT_RISK_CHANNEL } from "./shared/chat-draft-risk";
import { OPEN_SESSION_DEEP_LINK_CHANNEL } from "./shared/deep-links";
import type { AoBridge } from "./preload";

const electronMocks = vi.hoisted(() => {
	const listeners = new Map<string, (...args: unknown[]) => void>();
	return {
		exposeInMainWorld: vi.fn(),
		getPathForFile: vi.fn(),
		invoke: vi.fn(),
		executeInMainWorld: vi.fn(),
		listeners,
		off: vi.fn(),
		on: vi.fn((channel: string, listener: (...args: unknown[]) => void) => {
			listeners.set(channel, listener);
		}),
		send: vi.fn(),
	};
});

vi.mock("electron", () => ({
	contextBridge: { exposeInMainWorld: electronMocks.exposeInMainWorld, executeInMainWorld: electronMocks.executeInMainWorld },
	ipcRenderer: {
		invoke: (...args: unknown[]) => Promise.resolve(electronMocks.invoke(...args)),
		off: electronMocks.off,
		on: electronMocks.on,
		send: electronMocks.send,
	},
	webUtils: { getPathForFile: electronMocks.getPathForFile },
}));

await import("./preload");

// Captured once, before any test's beforeEach clears the listeners map: this
// is the always-on buffering listener preload.ts registers at module load,
// not the per-call listener onOpenFolderPath registers when invoked.
const openFolderPathBufferListener = electronMocks.listeners.get("app:openFolderPath");
const sessionDeepLinkBufferListener = electronMocks.listeners.get(OPEN_SESSION_DEEP_LINK_CHANNEL);
const openSettingsBufferListener = electronMocks.listeners.get(OPEN_SETTINGS_SHORTCUT_CHANNEL);

function exposedBridge(): AoBridge {
	const call = electronMocks.exposeInMainWorld.mock.calls.find(([key]) => key === "ao");
	if (!call) throw new Error("preload bridge was not exposed");
	return call[1] as AoBridge;
}

beforeEach(() => {
	electronMocks.listeners.clear();
	electronMocks.getPathForFile.mockClear();
	electronMocks.invoke.mockClear();
	electronMocks.off.mockClear();
	electronMocks.on.mockClear();
	electronMocks.send.mockClear();
});

describe("preload getPathForFile bridge", () => {
	it("forwards the File to webUtils.getPathForFile without going through IPC", () => {
		electronMocks.getPathForFile.mockReturnValue("/Users/x/dropped-folder");
		const file = new File([], "dropped-folder");

		const path = exposedBridge().app.getPathForFile(file);

		expect(path).toBe("/Users/x/dropped-folder");
		expect(electronMocks.getPathForFile).toHaveBeenCalledWith(file);
		expect(electronMocks.invoke).not.toHaveBeenCalled();
	});
});

describe("preload repository branch bridge", () => {
	it("invokes the main-process branch probe over IPC", async () => {
		electronMocks.invoke.mockResolvedValueOnce("main");

		await expect(exposedBridge().app.getRepositoryBranch("/repo/project")).resolves.toBe("main");

		expect(electronMocks.invoke).toHaveBeenCalledWith("app:getRepositoryBranch", "/repo/project");
	});
});

describe("preload session deep link bridge", () => {
	it("delivers a deep link sent after subscription", () => {
		const listener = vi.fn();
		const dispose = exposedBridge().app.onOpenSessionDeepLink(listener);

		sessionDeepLinkBufferListener?.({}, "ao-app://sessions/proj-1/sess-9");

		expect(listener).toHaveBeenCalledWith("ao-app://sessions/proj-1/sess-9");
		dispose();
	});

	it("buffers a deep link that arrives before ShellLayout subscribes", () => {
		// Mirrors the cold-start race: main flushes on renderer ready (a child
		// effect) before ShellLayout's parent effect has subscribed.
		sessionDeepLinkBufferListener?.({}, "ao-app://sessions/proj-1/sess-9");

		const listener = vi.fn();
		const dispose = exposedBridge().app.onOpenSessionDeepLink(listener);

		expect(listener).toHaveBeenCalledTimes(1);
		expect(listener).toHaveBeenCalledWith("ao-app://sessions/proj-1/sess-9");

		// The buffer is drained, not replayed on later resubscription.
		const lateListener = vi.fn();
		const lateDispose = exposedBridge().app.onOpenSessionDeepLink(lateListener);
		expect(lateListener).not.toHaveBeenCalled();
		lateDispose();
		dispose();
	});

	it("ignores malformed deep-link payloads", () => {
		const listener = vi.fn();
		const dispose = exposedBridge().app.onOpenSessionDeepLink(listener);

		sessionDeepLinkBufferListener?.({}, { url: "ao-app://sessions/proj-1/sess-9" });
		sessionDeepLinkBufferListener?.({}, 42);
		sessionDeepLinkBufferListener?.({}, "");

		expect(listener).not.toHaveBeenCalled();
		dispose();
	});

	it("buffers a deep link that arrives between disposal and resubscription", () => {
		// Same semantics as onOpenFolderPath: disposal is a temporary
		// unsubscribe (effect cleanup/re-subscribe), so nothing is lost.
		const listener = vi.fn();
		const dispose = exposedBridge().app.onOpenSessionDeepLink(listener);
		dispose();

		sessionDeepLinkBufferListener?.({}, "ao-app://sessions/proj-1/sess-9");
		expect(listener).not.toHaveBeenCalled();

		const reListener = vi.fn();
		const reDispose = exposedBridge().app.onOpenSessionDeepLink(reListener);
		expect(reListener).toHaveBeenCalledWith("ao-app://sessions/proj-1/sess-9");
		reDispose();
	});
});

describe("preload openFolderPath bridge", () => {
	// The dispatcher's "active listener" is module-level state that outlives a
	// single test, exactly like the real renderer's mounted subscription — so
	// every test below disposes its own subscription before finishing, the same
	// way a real unmount would, to avoid leaking into the next test.
	let dispose: (() => void) | undefined;

	afterEach(() => {
		dispose?.();
		dispose = undefined;
	});

	it("replays a folder path that arrived before onOpenFolderPath was called", () => {
		// Regression: cold start / an early second-instance can flush
		// app:openFolderPath before ShellLayout's own effect has run to call
		// onOpenFolderPath and register its listener (React mounts TrayRuntime's
		// child effect, whose ready-ping triggers the main-process flush, before
		// ShellLayout's own parent effect). Without buffering, that path was lost.
		openFolderPathBufferListener?.({}, "/dropped/via-icon");

		const listener = vi.fn();
		dispose = exposedBridge().app.onOpenFolderPath(listener);

		expect(listener).toHaveBeenCalledWith("/dropped/via-icon");
	});

	it("does not replay an already-consumed buffered path a second time", () => {
		openFolderPathBufferListener?.({}, "/dropped/first");
		const firstListener = vi.fn();
		exposedBridge().app.onOpenFolderPath(firstListener)();
		expect(firstListener).toHaveBeenCalledTimes(1);

		const secondListener = vi.fn();
		dispose = exposedBridge().app.onOpenFolderPath(secondListener);
		expect(secondListener).not.toHaveBeenCalled();
	});

	it("delivers a path that arrives normally, after the listener is already registered", () => {
		const listener = vi.fn();
		dispose = exposedBridge().app.onOpenFolderPath(listener);

		openFolderPathBufferListener?.({}, "/dropped/normal");

		expect(listener).toHaveBeenCalledWith("/dropped/normal");
	});

	it("does not replay a normally delivered path to a later resubscription", () => {
		// Regression: a single dispatcher forwards straight to the active
		// listener without ever touching the buffer, so unsubscribing and
		// resubscribing afterward must not hand the new listener a path that
		// was already delivered while the first listener was active.
		const firstListener = vi.fn();
		const disposeFirst = exposedBridge().app.onOpenFolderPath(firstListener);

		openFolderPathBufferListener?.({}, "/dropped/already-delivered");
		expect(firstListener).toHaveBeenCalledWith("/dropped/already-delivered");
		disposeFirst();

		const secondListener = vi.fn();
		dispose = exposedBridge().app.onOpenFolderPath(secondListener);

		expect(secondListener).not.toHaveBeenCalled();
	});
});

describe("preload cloud sign-in bridge", () => {
	it("delivers each session notification's account and removes the exact wrapped listener", () => {
		const listener = vi.fn();
		const dispose = exposedBridge().cloud.onSessionChanged(listener);
		const wrapped = electronMocks.listeners.get("cloud:sessionChanged");
		const account = { authProvider: "workos", user: { id: "user_1", email: "a@example.com", displayName: "A" }, storedAt: "2026-11-04T00:00:00Z" };

		wrapped?.({}, account);
		wrapped?.({}, null);
		expect(listener.mock.calls).toEqual([[account], [null]]);

		dispose();
		expect(electronMocks.off).toHaveBeenCalledWith("cloud:sessionChanged", wrapped);
	});

	it("takes the pending sign-in's context from main and hands back what main returns", async () => {
		const pending = { account: { authProvider: "workos", user: { id: "user_1", email: "a@example.com", displayName: "A" }, storedAt: "2026-11-04T00:00:00Z" }, signIn: { webDistinctId: "019a3f5e-8c2b" } };
		electronMocks.invoke.mockResolvedValueOnce(pending).mockResolvedValueOnce(null);

		await expect(exposedBridge().cloud.takePendingSignIn()).resolves.toEqual(pending);
		await expect(exposedBridge().cloud.takePendingSignIn()).resolves.toBeNull();
		expect(electronMocks.invoke.mock.calls).toEqual([["cloud:takePendingSignIn"], ["cloud:takePendingSignIn"]]);
	});
});

describe("preload new-session shortcut bridge", () => {
	it("delivers the IPC event and removes the exact wrapped listener", () => {
		const listener = vi.fn();
		const dispose = exposedBridge().app.onNewSessionShortcut(listener);
		const wrapped = electronMocks.listeners.get(NEW_SESSION_SHORTCUT_CHANNEL);
		expect(wrapped).toBeTypeOf("function");

		wrapped?.({});
		expect(listener).toHaveBeenCalledTimes(1);

		dispose();
		expect(electronMocks.off).toHaveBeenCalledWith(NEW_SESSION_SHORTCUT_CHANNEL, wrapped);
	});
});

describe("preload keyboard-shortcuts help bridge", () => {
	it("delivers the IPC event and removes the exact wrapped listener", () => {
		const listener = vi.fn();
		const dispose = exposedBridge().app.onKeyboardShortcutsHelp(listener);
		const wrapped = electronMocks.listeners.get(KEYBOARD_SHORTCUTS_HELP_CHANNEL);
		expect(wrapped).toBeTypeOf("function");

		wrapped?.({});
		expect(listener).toHaveBeenCalledTimes(1);

		dispose();
		expect(electronMocks.off).toHaveBeenCalledWith(KEYBOARD_SHORTCUTS_HELP_CHANNEL, wrapped);
	});
});

describe("preload application shortcut bridges", () => {
	it("reports whether the active view has a closeable shell terminal", () => {
		exposedBridge().app.setCloseShellTerminalShortcutEnabled(true);

		expect(electronMocks.send).toHaveBeenCalledWith(SET_CLOSE_SHELL_TERMINAL_SHORTCUT_ENABLED_CHANNEL, true);
	});

	it("reports whether the active Chat draft has an unsafe unload boundary", () => {
		const copy = { title: "Brouillon", message: "Non enregistré", detail: "Copiez le brouillon", stay: "Rester", leave: "Quitter" };
		exposedBridge().app.setChatDraftRisk(["persistence-failed", "pending-attachments"], copy);

		expect(electronMocks.send).toHaveBeenCalledWith(SET_CHAT_DRAFT_RISK_CHANNEL, [
			"persistence-failed",
			"pending-attachments",
		], copy);
	});

	it.each([
		[NEW_SHELL_TERMINAL_SHORTCUT_CHANNEL, (listener: () => void) => exposedBridge().app.onNewShellTerminalShortcut(listener)],
		[CLOSE_SHELL_TERMINAL_SHORTCUT_CHANNEL, (listener: () => void) => exposedBridge().app.onCloseShellTerminalShortcut(listener)],
		[
			PREVIOUS_SESSION_SHORTCUT_CHANNEL,
			(listener: () => void) => exposedBridge().app.onPreviousSessionShortcut(listener),
		],
		[NEXT_SESSION_SHORTCUT_CHANNEL, (listener: () => void) => exposedBridge().app.onNextSessionShortcut(listener)],
		[PREVIOUS_TAB_SHORTCUT_CHANNEL, (listener: () => void) => exposedBridge().app.onPreviousTabShortcut(listener)],
		[NEXT_TAB_SHORTCUT_CHANNEL, (listener: () => void) => exposedBridge().app.onNextTabShortcut(listener)],
		[APP_SHORTCUT_CHANNEL, (listener: () => void) => exposedBridge().app.onShortcut(listener)],
		[APP_MENU_ACTION_CHANNEL, (listener: () => void) => exposedBridge().app.onMenuAction(listener)],
	] as const)("delivers and disposes %s", (channel, subscribe) => {
		const listener = vi.fn();
		const dispose = subscribe(listener);
		const wrapped = electronMocks.listeners.get(channel);

		wrapped?.({});
		expect(listener).toHaveBeenCalledTimes(1);

		dispose();
		expect(electronMocks.off).toHaveBeenCalledWith(channel, wrapped);
	});

	// The settings channel uses the module-load dispatcher-and-buffer instead
	// of a per-subscription listener: a billing return flushed on the shell's
	// readiness ping races ShellLayout's subscription (CodeRabbit round 5).
	it("delivers an open-settings event sent after subscription", () => {
		const listener = vi.fn();
		const dispose = exposedBridge().app.onOpenSettingsShortcut(listener);

		openSettingsBufferListener?.({}, "billing");
		expect(listener).toHaveBeenCalledWith("billing");
		dispose();
	});

	it("buffers an open-settings event that arrives before subscription", () => {
		openSettingsBufferListener?.({}, "billing");

		const listener = vi.fn();
		const dispose = exposedBridge().app.onOpenSettingsShortcut(listener);
		expect(listener).toHaveBeenCalledTimes(1);
		expect(listener).toHaveBeenCalledWith("billing");

		// The buffer drains: a later subscription gets nothing replayed.
		const lateListener = vi.fn();
		const lateDispose = exposedBridge().app.onOpenSettingsShortcut(lateListener);
		expect(lateListener).not.toHaveBeenCalled();
		lateDispose();
		dispose();
	});

	it("replays an open-settings event that arrives after disposal, on resubscription", () => {
		// Disposal is a temporary unsubscribe (effect cleanup/re-subscribe), so
		// an event in that window waits for the next listener, like the folder
		// and deep-link channels.
		const listener = vi.fn();
		const dispose = exposedBridge().app.onOpenSettingsShortcut(listener);
		dispose();

		openSettingsBufferListener?.({}, "billing");
		expect(listener).not.toHaveBeenCalled();

		const reListener = vi.fn();
		const reDispose = exposedBridge().app.onOpenSettingsShortcut(reListener);
		expect(reListener).toHaveBeenCalledWith("billing");
		reDispose();
	});
});

describe("preload keybinding recording bridge", () => {
	it("tells the main process when shortcut capture starts and stops", async () => {
		await exposedBridge().keybindings.setRecording(true);
		await exposedBridge().keybindings.setRecording(false);

		expect(electronMocks.invoke).toHaveBeenNthCalledWith(1, "keybindings:setRecording", true);
		expect(electronMocks.invoke).toHaveBeenNthCalledWith(2, "keybindings:setRecording", false);
	});
});

describe("preload uiSettings bridge", () => {
	it("invokes get and set over IPC", async () => {
		electronMocks.invoke.mockResolvedValueOnce({ locale: "en" });
		electronMocks.invoke.mockResolvedValueOnce({ locale: "zh-CN" });

		await expect(exposedBridge().uiSettings.get()).resolves.toEqual({ locale: "en" });
		await expect(exposedBridge().uiSettings.set({ locale: "zh-CN" })).resolves.toEqual({ locale: "zh-CN" });

		expect(electronMocks.invoke).toHaveBeenNthCalledWith(1, "uiSettings:get");
		expect(electronMocks.invoke).toHaveBeenNthCalledWith(2, "uiSettings:set", { locale: "zh-CN" });
	});
});

describe("preload cloud binary requests", () => {
	const init = { baseUrl: "https://cp.example.com", path: "/api/cloud/v1/orgs/o/sessions/s/attachments", method: "POST" };

	it("cancels a request by its id, and every one still running when the page goes away", async () => {
		let finish!: (value: unknown) => void;
		electronMocks.invoke.mockReturnValueOnce(new Promise(() => undefined)).mockReturnValueOnce(new Promise((resolve) => (finish = resolve)));
		const bridge = exposedBridge().cloudCp;
		void bridge.requestBinary({ ...init, requestId: "running" });
		const done = bridge.requestBinary({ ...init, requestId: "done" });
		expect(electronMocks.invoke).toHaveBeenCalledWith("cloudCp:requestBinary", expect.objectContaining({ requestId: "running" }));
		finish({ status: 201, headers: {}, body: new Uint8Array() });
		await done;

		bridge.cancelBinary("other");
		expect(electronMocks.send).toHaveBeenCalledWith("cloudCp:cancelBinary", "other");
		electronMocks.send.mockClear();
		// A reload: what still runs is cancelled, not what already finished.
		window.dispatchEvent(new Event("pagehide"));
		expect(electronMocks.send.mock.calls).toEqual([["cloudCp:cancelBinary", "running"]]);
		electronMocks.send.mockClear();
		window.dispatchEvent(new Event("pagehide"));
		expect(electronMocks.send).not.toHaveBeenCalled();
	});
});
