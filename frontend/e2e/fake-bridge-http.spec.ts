import { expect, test } from "@playwright/test";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { installFakeAgent, installFakeBridge } from "./support/fake-bridge";

for (const install of [installFakeBridge, installFakeAgent]) {
	test(`${install.name} keeps unmatched API reads and writes inside the fixture @T0`, async ({ page }) => {
		await install(page, {});
		// The reserved .invalid domain has no server. These must be synthetic responses even
		// when a new background caller has not been mocked by the spec.
		const responses = await page.evaluate(async () => Promise.all(["GET", "POST"].map(async (method) => {
			const response = await fetch("http://renderer-fixture.invalid/api/v1/unregistered", { method });
			return { status: response.status, body: await response.json() };
		})));
		expect(responses).toEqual(["GET", "POST"].map((method) => ({
			status: 404,
			body: { error: { code: "NOT_FOUND", message: `No renderer HTTP fixture registered for ${method} /api/v1/unregistered` } },
		})));
	});

	test(`${install.name} supplies deliberate background settings and notification fixtures @T0`, async ({ page }) => {
		await install(page, {});
		const [settings, notifications] = await page.evaluate(async () => Promise.all(
			["settings", "notifications"].map(async (path) => (await fetch(`http://renderer-fixture.invalid/api/v1/${path}`)).json()),
		));
		expect(settings).toMatchObject({
			defaultSessionMode: "tui", localEnabled: true, cloudEnabled: false,
			chatHarnesses: ["codex", "claude-code", "gemini", "cursor", "hermes"],
		});
		expect(notifications).toEqual({ notifications: [], unreadCount: 0, unresolvedCount: 0 });
	});

	test(`${install.name} leaves source module URLs outside the API fallback @T0`, async ({ page }) => {
		const requests: string[] = [];
		const server = createServer((request, response) => {
			if (request.url?.startsWith("/src/api/")) requests.push(request.url);
			response.setHeader("Content-Type", "text/javascript");
			response.end("export const fixture = true;");
		});
		await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
		try {
			await install(page, {});
			const origin = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
			await page.goto(origin);
			const value = await page.evaluate(async (url) => (await import(url)).fixture, `${origin}/src/api/fixture.ts`);
			expect(value).toBe(true);
			expect(requests).toEqual(["/src/api/fixture.ts"]);
		} finally {
			await new Promise<void>((resolve, reject) => server.close((error) => error ? reject(error) : resolve()));
		}
	});

	test(`${install.name} preserves explicit page HTTP fixtures installed earlier @T0`, async ({ page }) => {
		await page.route("**/api/v1/settings", (route) => route.fulfill({ json: { fixture: "settings" } }));
		await install(page, {});
		const settings = await page.evaluate(async () => {
			const response = await fetch("http://renderer-fixture.invalid/api/v1/settings");
			return { status: response.status, body: await response.json() };
		});
		expect(settings).toEqual({ status: 200, body: { fixture: "settings" } });
	});
}
