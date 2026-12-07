import { afterEach, describe, expect, it, vi } from "vitest";
import {
	eventStreamBaseUrl,
	apiClient,
	apiErrorDetails,
	apiErrorMessage,
	CLIENT_TIME_ZONE_HEADER,
	getApiBaseUrl,
	daemonFetch,
	setApiDaemonStatus,
	setApiBaseUrl,
	subscribeApiBaseUrl,
} from "./api-client";
describe("remote daemon fetch", () => {
	afterEach(() => { vi.restoreAllMocks(); vi.clearAllMocks(); });

	it("preserves a failed response body", async () => {
		const body = { code: "INTERNAL_ERROR", message: "private details" };
		vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify(body), { status: 500 }));
		const response = await daemonFetch(new Request("http://127.0.0.1:4123/api/v1/projects"));
		expect(await response.json()).toEqual(body);
	});

	it.each(["UPSTREAM_UNAVAILABLE", "HOST_IDENTITY_UNVERIFIED"])("preserves remote proxy state %s without consuming the response", async (code) => {
		const body = { code, message: "private remote" };
		vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify(body), { status: 502 }));
		const response = await daemonFetch(new Request("http://127.0.0.1:4123/api/v1/projects"));
		expect(await response.json()).toEqual(body);
	});

	it("preserves cancellation", async () => {
		const error = new DOMException("cancelled", "AbortError");
		vi.spyOn(globalThis, "fetch").mockRejectedValue(error);
		await expect(daemonFetch(new Request("http://127.0.0.1:4123/api/v1/projects"))).rejects.toBe(error);
	});
});

describe("client time zone header", () => {
	afterEach(() => { vi.restoreAllMocks(); vi.clearAllMocks(); });
	const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;

	it("tags writes to a remote daemon with the app's time zone", async () => {
		const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("{}", { status: 200 }));
		await daemonFetch(new Request("http://127.0.0.1:4123/api/v1/sessions", { method: "POST", body: "{}" }));
		const sent = fetchSpy.mock.calls[0]?.[0] as Request;
		expect(sent.headers.get(CLIENT_TIME_ZONE_HEADER)).toBe(zone);
	});

	it("leaves reads untagged so polling GETs need no CORS preflight", async () => {
		const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("{}", { status: 200 }));
		await daemonFetch(new Request("http://127.0.0.1:4123/api/v1/sessions"));
		const sent = fetchSpy.mock.calls[0]?.[0] as Request;
		expect(sent.headers.has(CLIENT_TIME_ZONE_HEADER)).toBe(false);
	});

});

describe("unscoped API requests", () => {
	afterEach(() => { vi.restoreAllMocks(); setApiBaseUrl(null); });

	it("rejects reads and writes without opening a network connection", async () => {
		const fetchSpy = vi.spyOn(globalThis, "fetch");
		setApiBaseUrl("http://127.0.0.1:3037");
		for (const result of [
			await apiClient.GET("/api/v1/projects"),
			await apiClient.POST("/api/v1/sessions", { body: { projectId: "p1", prompt: "hello" } }),
			await apiClient.request("post", "/api/v1/sessions", { baseUrl: "http://127.0.0.1:3001", body: { prompt: "hello" } }),
		]) {
			expect(result.response.status).toBe(503);
			expect(result.error).toMatchObject({ code: "LOCAL_EXECUTION_DISABLED" });
		}
		expect(fetchSpy).not.toHaveBeenCalled();
	});
});

// Event streams hold their connection for life, so they open on a separate
// loopback host and leave the daemon's six connections to ordinary requests.
describe("eventStreamBaseUrl", () => {
	afterEach(() => setApiDaemonStatus({ state: "stopped" }));

	it("moves the loopback daemon to the event-stream host on the same port while it serves [::1]", () => {
		expect(eventStreamBaseUrl("http://127.0.0.1:3001", true)).toBe("http://ao-events.localhost:3001");
		expect(eventStreamBaseUrl("http://127.0.0.1:3002/", true)).toBe("http://ao-events.localhost:3002");
	});

	it("keeps streams on 127.0.0.1 unless the daemon serves [::1] too", () => {
		// The name resolves to ::1 first: without the daemon there, another process would get the streams.
		expect(eventStreamBaseUrl("http://127.0.0.1:3001", false)).toBe("http://127.0.0.1:3001");
		expect(eventStreamBaseUrl("http://127.0.0.1:3001/")).toBe("http://127.0.0.1:3001");
	});

	it("follows the daemon status", () => {
		setApiDaemonStatus({ state: "ready", port: 3001, pid: 1, ipv6Loopback: true });
		expect(eventStreamBaseUrl("http://127.0.0.1:3001")).toBe("http://ao-events.localhost:3001");
		setApiDaemonStatus({ state: "ready", port: 3001, pid: 2 });
		expect(eventStreamBaseUrl("http://127.0.0.1:3001")).toBe("http://127.0.0.1:3001");
		setApiDaemonStatus({ state: "ready", port: 3001, pid: 3, ipv6Loopback: false });
		expect(eventStreamBaseUrl("http://127.0.0.1:3001")).toBe("http://127.0.0.1:3001");
		// A stopped daemon's last flag does not carry over.
		setApiDaemonStatus({ state: "ready", port: 3001, pid: 4, ipv6Loopback: true });
		setApiDaemonStatus({ state: "stopped", ipv6Loopback: true });
		expect(eventStreamBaseUrl("http://127.0.0.1:3001")).toBe("http://127.0.0.1:3001");
	});

	it("leaves other bases alone", () => {
		expect(eventStreamBaseUrl("https://box-a.example.ts.net:8443/", true)).toBe("https://box-a.example.ts.net:8443");
		expect(eventStreamBaseUrl("", true)).toBe("");
	});
});

describe("subscribeApiBaseUrl", () => {
	afterEach(() => {
		setApiBaseUrl("http://127.0.0.1:3001");
	});

	it("notifies subscribers when the base URL actually changes", () => {
		const listener = vi.fn();
		const unsubscribe = subscribeApiBaseUrl(listener);
		try {
			setApiBaseUrl("http://127.0.0.1:4555");
			expect(listener).toHaveBeenCalledTimes(1);
			expect(getApiBaseUrl()).toBe("http://127.0.0.1:4555");
		} finally {
			unsubscribe();
		}
	});

	it("does not notify for a no-op set (same URL, trailing slash included)", () => {
		setApiBaseUrl("http://127.0.0.1:4555");
		const listener = vi.fn();
		const unsubscribe = subscribeApiBaseUrl(listener);
		try {
			setApiBaseUrl("http://127.0.0.1:4555");
			setApiBaseUrl("http://127.0.0.1:4555/");
			expect(listener).not.toHaveBeenCalled();
		} finally {
			unsubscribe();
		}
	});

	it("stops notifying after unsubscribe", () => {
		const listener = vi.fn();
		subscribeApiBaseUrl(listener)();

		setApiBaseUrl("http://127.0.0.1:4555");

		expect(listener).not.toHaveBeenCalled();
	});
});

describe("apiErrorMessage", () => {
	it("shows the human daemon message without technical error codes", () => {
		expect(apiErrorMessage({ code: "AGENT_BINARY_NOT_FOUND", message: "agent binary not found on PATH" })).toBe(
			"agent binary not found on PATH",
		);
	});

	it("preserves the message when it contains parenthetical detail", () => {
		expect(
			apiErrorMessage({
				code: "RUNTIME_PREREQUISITE_MISSING",
				message: "tmux required (RUNTIME_PREREQUISITE_MISSING)",
			}),
		).toBe("tmux required (RUNTIME_PREREQUISITE_MISSING)");
	});

	it("reads the nested daemon error envelope", () => {
		expect(
			apiErrorMessage({
				error: { code: "REVIEWER_NOT_FOUND", message: "reviewer has not reviewed this PR" },
			}),
		).toBe("reviewer has not reviewed this PR");
	});
});

describe("apiErrorDetails", () => {
	it("preserves structured daemon recovery metadata", () => {
		const details = { existingProjectId: "registered-project", suggestedProjectId: "another-project" };
		expect(apiErrorDetails({ code: "PATH_ALREADY_REGISTERED", details })).toEqual(details);
	});

	it.each([undefined, null, "error", {}, { details: null }, { details: "project" }, { details: ["project"] }])(
		"ignores malformed metadata: %j", (error) => {
			expect(apiErrorDetails(error)).toBeUndefined();
		},
	);
});
