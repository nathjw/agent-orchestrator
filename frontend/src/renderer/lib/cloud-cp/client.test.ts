import { describe, expect, it, vi } from "vitest";
import { createCloudCpClient, retryAfterMs } from "./client";




describe("cloud control-plane session lifecycle", () => {

	it("posts explicit resume intent for one encoded session", async () => {
		const fetchMock = vi.fn(async () =>
			new Response(
				JSON.stringify({
					session: {
						id: "session/1",
						sandboxProvider: "coder",
						desiredState: "running",
						observedState: "stopped",
					},
				}),
				{ status: 202, headers: { "Content-Type": "application/json" } },
			),
		);
		const client = createCloudCpClient({
			baseUrl: "https://cloud.example.test/",
			getToken: async () => "token",
			fetchImpl: fetchMock as typeof fetch,
		});

		const response = await client.resumeSession("org/1", "session/1");

		expect(response.session.desiredState).toBe("running");
		expect(fetchMock).toHaveBeenCalledWith(
			"https://cloud.example.test/api/cloud/v1/orgs/org%2F1/sessions/session%2F1/resume",
			expect.objectContaining({ method: "POST" }),
		);
	});


});

describe("Cloud control-plane rate limits", () => {

	it("reads Retry-After as seconds or as a date", () => {
		const now = Date.parse("2026-11-01T00:00:00Z");
		expect(retryAfterMs("60", now)).toBe(60_000);
		expect(retryAfterMs("Sun, 01 Nov 2026 00:00:30 GMT", now)).toBe(30_000);
		expect(retryAfterMs("Sat, 31 Oct 2026 00:00:00 GMT", now)).toBe(0);
		expect(retryAfterMs(null, now)).toBeUndefined();
		expect(retryAfterMs("soon", now)).toBeUndefined();
	});
});
