import { afterEach, expect, it, vi } from "vitest";
vi.mock("../renderer/lib/telemetry", () => ({ captureRendererEvent: vi.fn() }));
vi.mock("../renderer/lib/sentry", () => ({ captureApiErrorToSentry: vi.fn() }));
afterEach(() => {
	vi.unstubAllEnvs();
	vi.unstubAllGlobals();
	vi.resetModules();
});

it("rejects unscoped API calls even when a localhost API URL was explicitly supplied", async () => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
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
