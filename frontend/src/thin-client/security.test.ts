import { describe, expect, it } from "vitest";
import { externalWebUrl, rendererNavigationAllowed, rendererRequestAllowed } from "./security";

describe("thin renderer boundaries", () => {
	const base = "http://127.0.0.1:41000/secret-capability";
	it("allows app assets and the authenticated API/terminal proxy", () => {
		expect(rendererRequestAllowed("app://renderer/assets/app.js", [])).toBe(true);
		expect(rendererRequestAllowed(`${base}/api/v1/sessions`, [base])).toBe(true);
		expect(rendererRequestAllowed("ws://127.0.0.1:41000/secret-capability/mux", [base])).toBe(true);
	});
	it.each([
		"https://api.aoagents.dev/api/cloud/v1/me",
		"https://us.i.posthog.com/capture",
		"https://sentry.io/api",
		"https://avatars.githubusercontent.com/tracking",
		"http://127.0.0.1:3001/api/v1/sessions",
		"http://127.0.0.1:41000/api/v1/sessions",
		"http://127.0.0.1:41000/secret-capability-other/api",
		"file:///etc/passwd",
		"app://other/index.html",
		"http://127.0.0.1:41000/secret-capability/../api",
	])("blocks direct cloud/tracking/local requests: %s", (url) => {
		expect(rendererRequestAllowed(url, [base])).toBe(false);
	});
	it.each([
		"file:///tmp/run",
		"javascript:alert(1)",
		"vscode://file/tmp/run",
		"ssh://host",
		"https://user:pass@example.com",
	])("rejects external protocol %s", (url) => {
		expect(() => externalWebUrl(url)).toThrow();
	});
	it("allows web links only through the explicit external-link operation", () => {
		expect(externalWebUrl("https://example.com/docs")).toBe("https://example.com/docs");
		expect(rendererNavigationAllowed("https://example.com/docs")).toBe(false);
		expect(rendererNavigationAllowed("app://renderer/index.html")).toBe(true);
	});
});
