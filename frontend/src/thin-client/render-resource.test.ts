// @vitest-environment node
import { expect, it } from "vitest";
import { remoteRenderPath } from "../main/render-resource";
it("limits render resources to a session render or confined HTML artifact", () => {
	expect(remoteRenderPath("session-1", { renderId: "r1" })).toBe("/api/v1/sessions/session-1/renders/r1");
	expect(remoteRenderPath("session-1", { artifactPath: "pages/my report.html" })).toBe(
		"/api/v1/sessions/session-1/preview/files/pages/my%20report.html?source=artifact&raw=true",
	);
	for (const resource of [
		{ renderId: "../shutdown" },
		{ renderId: "" },
		{ artifactPath: "../secret.html" },
		{ artifactPath: "/private.html" },
		{ artifactPath: "page.txt" },
		{ artifactPath: "x\\page.html" },
		{ artifactPath: "x//page.html" },
	])
		expect(() => remoteRenderPath("session-1", resource)).toThrow();
	expect(() => remoteRenderPath("../session", { renderId: "r1" })).toThrow();
});

it("keeps saved HTML versions on the same confined owner route", () => {
	expect(remoteRenderPath("child", { artifactPath: "report #?.html", savedVersion: 2 })).toBe("/api/v1/sessions/child/preview/files/report%20%23%3F.html?source=artifact&raw=true&artifactVersion=2");
	for (const savedVersion of [0, -1, 1.5, Infinity]) expect(() => remoteRenderPath("child", { artifactPath: "report.html", savedVersion })).toThrow();
});
