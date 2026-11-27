import { expect, test } from "@playwright/test";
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
		expect(responses).toEqual(["GET", "POST"].map(() => ({
			status: 404,
			body: { error: { code: "NOT_FOUND", message: "No renderer HTTP fixture registered" } },
		})));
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
