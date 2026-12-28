import { afterEach, describe, expect, it } from "vitest";
import {
	clampRenderHeight,
	readArtifactRef,
	readRenderContentHeight,
	readRenderImageRequest,
	readRenderLinkRequest,
	readRenderRef,
	readRenderTheme,
	renderFileName,
	renderThemeFragment,
	renderThemeMessage,
} from "./render-frame";

describe("render-frame helpers", () => {
	afterEach(() => {
		document.documentElement.removeAttribute("data-theme");
		document.documentElement.style.cssText = "";
	});

	it("accepts only a well-formed render reference with a render route path", () => {
		const ok = { event: "render" as const, render: { id: "r1", title: "Chart", height: 5000, path: "/api/v1/sessions/p-1/renders/r1" } };
		expect(readRenderRef(ok)).toEqual({ id: "r1", title: "Chart", height: 2000, path: "/api/v1/sessions/p-1/renders/r1" });
		expect(readRenderRef({ event: "render" as const, render: { ...ok.render, path: "https://evil.example/x" } })).toBeUndefined();
		expect(readRenderRef({ event: "steer" as const })).toBeUndefined();
		expect(clampRenderHeight(3)).toBe(80);
	});

	it("accepts only a relative artifact path with an artifact-files URL", () => {
		const artifact = { path: "q3/Q3 (final).html", name: "Q3 (final).html", url: "/api/v1/sessions/p-1/artifact-files/q3/Q3%20%28final%29.html" };
		const read = (fields: Record<string, unknown>) => readArtifactRef({ event: "artifact" as const, artifact: { ...artifact, ...fields } as never });
		expect(read({})).toEqual(artifact);
		for (const bad of [
			{ savedVersion: 0 },
			{ savedVersion: -1 },
			{ savedVersion: 1.5 },
			{ path: "" },
			{ path: "/etc/report.html" },
			{ path: "\\share\\report.html" },
			{ path: "C:/report.html" },
			{ path: "../report.html" },
			{ path: "q3/../../report.html" },
			{ path: "q3\\..\\report.html" },
			{ path: 7 },
			{ name: undefined },
			{ url: "/api/v1/sessions/p-1/renders/r1" },
			{ url: "/api/v1/sessions/p-1/artifact-files/" },
			{ url: "https://evil.example/api/v1/sessions/p-1/artifact-files/x.html" },
			{ url: "/api/v1/sessions/p-1/artifact-files/../../../config" },
			{ url: "/api/v1/sessions/p-1/artifact-files/%2e%2e/renders/r1" },
			{ url: "/api/v1/sessions/../artifact-files/x.html" },
		]) {
			expect(read(bad), JSON.stringify(bad)).toBeUndefined();
		}
		expect(readArtifactRef({ event: "render" as const, artifact } as never)).toBeUndefined();
		expect(readArtifactRef(undefined)).toBeUndefined();
	});

	it("names a saved page after its title, without characters a file system refuses", () => {
		expect(renderFileName("Turns by day")).toBe("Turns by day.html");
		expect(renderFileName('Q3: a/b\\c *?"<>| \u0007 report\n')).toBe("Q3 a b c report.html");
		expect(renderFileName("")).toBe("Page.html");
		expect(renderFileName(' /:*?"<>| ')).toBe("Page.html");
		expect(renderFileName(`${"x".repeat(119)} tail`)).toBe(`${"x".repeat(119)}.html`);
		expect(renderFileName("y".repeat(300))).toBe(`${"y".repeat(120)}.html`);
	});

	it("reads only the bootstrap's own protocol messages", () => {
		expect(readRenderContentHeight({ jsonrpc: "2.0", method: "ui/notifications/size-changed", params: { height: 412.4 } })).toBe(412.4);
		expect(readRenderContentHeight({ method: "ui/notifications/size-changed", params: { height: 412 } })).toBeUndefined();
		expect(readRenderLinkRequest({ jsonrpc: "2.0", id: 1, method: "ui/open-link", params: { url: "https://x.dev/a" } })).toBe("https://x.dev/a");
		expect(readRenderLinkRequest({ jsonrpc: "2.0", id: 1, method: "ui/open-link", params: { url: "javascript:alert(1)" } })).toBeUndefined();
		const image = (params: unknown) => readRenderImageRequest({ jsonrpc: "2.0", method: "ao/open-image", params });
		expect(image({ src: "data:image/png;base64,AA==", alt: "Before" })).toEqual({ src: "data:image/png;base64,AA==", alt: "Before" });
		expect(image({ src: "DATA:IMAGE/svg+xml,<svg/>" })).toEqual({ src: "DATA:IMAGE/svg+xml,<svg/>", alt: "" });
		for (const src of [
			"https://evil.example/?d=secret",
			"https://192.168.1.1/x.png",
			"http://127.0.0.1:3001/api/v1/sessions",
			"//evil.example/x.png",
			"blob:null/1",
			"data:text/html,<b>x</b>",
			"javascript:alert(1)",
			7,
		]) {
			expect(image({ src })).toBeUndefined();
		}
	});

	it("maps AO tokens to the agent-facing variables and follows data-theme", () => {
		document.documentElement.style.setProperty("--color-bg-primary", "rgb(1, 2, 3)");
		document.documentElement.setAttribute("data-theme", "light");
		const theme = readRenderTheme();
		expect(theme.appearance).toBe("light");
		expect(theme.variables["--background"]).toBe("rgb(1, 2, 3)");
		expect(theme.variables["--chart-6"]).toBeDefined();
	});

	it("hands the page its display mode in the fragment and in every context message", () => {
		const theme = { appearance: "light" as const, variables: { "--background": "#fff" } };
		const fragment = renderThemeFragment(theme, "fullscreen");
		expect(fragment.startsWith("#ao-theme=")).toBe(true);
		expect(JSON.parse(decodeURIComponent(fragment.slice("#ao-theme=".length)))).toEqual({
			appearance: "light",
			variables: { "--background": "#fff" },
			displayMode: "fullscreen",
			wrapContent: false,
			openImages: true,
		});
		expect(renderThemeMessage(theme, "inline")).toEqual({
			jsonrpc: "2.0",
			method: "ui/notifications/host-context-changed",
			params: { theme: "light", styles: { variables: { "--background": "#fff" } }, displayMode: "inline", wrapContent: false, openImages: true },
		});
	});

	it("carries the wrapping choice in initial and live context for renders and artifacts", () => {
		const theme = { appearance: "dark" as const, variables: {} };
		for (const scrollable of [false, true]) {
			const fragment = renderThemeFragment(theme, "inline", scrollable, true);
			expect(JSON.parse(decodeURIComponent(fragment.slice("#ao-theme=".length)))).toMatchObject({ wrapContent: true });
			expect(renderThemeMessage(theme, "fullscreen", scrollable, true).params.wrapContent).toBe(true);
			expect(renderThemeMessage(theme, "inline", scrollable, false).params.wrapContent).toBe(false);
		}
	});
});

it.each(["%", "%2Fchild", "%2e%2e", "%00"])("rejects malformed resource owners without throwing: %s", owner => {
	expect(readRenderRef({ event: "render", render: { id: "page", title: "Page", height: 400, path: `/api/v1/sessions/${owner}/renders/page` } })).toBeUndefined();
	expect(readArtifactRef({ event: "artifact", artifact: { name: "Page", path: "page.html", url: `/api/v1/sessions/${owner}/artifact-files/page.html` } })).toBeUndefined();
});
