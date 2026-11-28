import { expect, it, vi } from "vitest";
import { withNormalizedApiErrors } from "./api-client-errors";

it("keeps plain-text API error messages throwable without altering response metadata", async () => {
	const response = new Response("gateway unavailable", { status: 502 });
	const client = withNormalizedApiErrors({ GET: vi.fn(async () => ({ error: "gateway unavailable", response })) });
	const result = await client.GET();
	expect(result.error).toBeInstanceOf(Error);
	expect(result.error).toMatchObject({ message: "gateway unavailable" });
	expect(result.response).toBe(response);
});

it("preserves structured errors, successful results and network rejections", async () => {
	const failure = { error: { code: "BAD_REQUEST", message: "Invalid input" } };
	const success = { data: { id: "session-1" } };
	const networkError = new TypeError("Failed to fetch");
	const client = withNormalizedApiErrors({
		GET: vi.fn().mockResolvedValueOnce(failure).mockResolvedValueOnce(success).mockRejectedValueOnce(networkError),
	});
	await expect(client.GET()).resolves.toBe(failure);
	await expect(client.GET()).resolves.toBe(success);
	await expect(client.GET()).rejects.toBe(networkError);
});
