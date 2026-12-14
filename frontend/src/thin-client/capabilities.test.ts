import { afterEach, expect, it, vi } from "vitest";
afterEach(() => {
	vi.unstubAllEnvs();
	vi.unstubAllGlobals();
	vi.resetModules();
});

it("rejects unscoped API calls even when a localhost API URL was explicitly supplied", async () => {

	vi.stubEnv("VITE_AO_API_BASE_URL", "http://127.0.0.1:3001");
	const network = vi.fn();
	vi.stubGlobal("fetch", network);
	const { apiClient, setApiBaseUrl } = await import("../renderer/lib/api-client");
	setApiBaseUrl("http://127.0.0.1:3001");
	const result = await apiClient.POST("/api/v1/sessions", {
		body: { task: "Do not execute", harness: "codex", mode: "chat" } as never,
	});
	expect(result.response.status).toBe(503);
	expect(result.error).toMatchObject({ code: "LOCAL_EXECUTION_DISABLED" });
	expect(network).not.toHaveBeenCalled();
});

it("limits client update IPC to state, drafts and fixed actions without a release source or execution bridge", async () => {
	const invoke = vi.fn();
	const expose = vi.fn();
	vi.doMock("electron", () => ({
		contextBridge: { exposeInMainWorld: expose },
		ipcRenderer: { invoke, on: vi.fn(), removeListener: vi.fn() },
	}));
	try {
		await import("./preload");
		const bridge = expose.mock.calls[0][1];
		expect(Object.keys(bridge)).toEqual(["browser", "app", "clipboard", "uiSettings", "remotes"]);
		const updater = bridge.app.clientUpdate;
		expect(Object.keys(updater).sort()).toEqual(["apply", "checkNow", "later", "onChange", "onStatus", "ready", "restoreDrafts", "status"]);
		updater.status("ignored");
		updater.checkNow("https://example.invalid");
		updater.ready("https://example.invalid");
		updater.apply("v1.2.3", "drafts", "arbitrary path");
		updater.later("command");
		updater.restoreDrafts("path");
		expect(invoke.mock.calls).toEqual([
			["thin:update:status"], ["thin:update:check"], ["thin:update:ready"], ["thin:update:apply", "v1.2.3", "drafts"], ["thin:update:later"], ["thin:update:restore"],
		]);
	} finally {
		vi.doUnmock("electron");
	}
});
