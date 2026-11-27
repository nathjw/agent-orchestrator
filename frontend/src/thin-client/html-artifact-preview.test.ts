// @vitest-environment node
import { QueryClient } from "@tanstack/react-query";
import { afterEach, expect, it, vi } from "vitest";
import { sessionArtifactFileQueryOptions } from "../renderer/hooks/useSessionWorkspaceFiles";
import { ARTIFACT_EXCERPT_BYTES, HTML_INLINE_BYTES, HTML_INLINE_LINES } from "../renderer/lib/artifact-text";

vi.mock("../renderer/lib/bridge", () => ({ aoBridge: {} }));

afterEach(() => {
	vi.unstubAllGlobals();
	vi.unstubAllEnvs();
});

const content = `<!doctype html><html><body>${"<p>Report data 🐨 and embedded report details</p>\n".repeat(12_000)}<p>End of report</p></body></html>`;
const bytes = new TextEncoder().encode(content);

async function readArtifact(path: string) {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	try {
		return await client.fetchQuery(sessionArtifactFileQueryOptions("worker", path, `http://ao-api-token.localhost:4000/api/v1/sessions/worker/preview/files/${path}?source=artifact&raw=true`));
	} finally {
		client.clear();
	}
}

it.each([
	["report.html", true],
	["report.HTM", true],
	["report.html", false],
])("reads all of large HTML artifact %s (streaming: %s)", async (path, streaming) => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	const cancel = vi.fn();
	const response = streaming ? new Response(new ReadableStream({
		start(controller) {
			// Split a multibyte character across chunks at the old size limit.
			const split = bytes.indexOf(0xf0, 256 * 1024) + 1;
			controller.enqueue(bytes.slice(0, split));
			controller.enqueue(bytes.slice(split));
			controller.close();
		},
		cancel,
	})) : {
		ok: true, body: null,
		headers: new Headers({ "content-length": String(bytes.byteLength) }),
		arrayBuffer: async () => bytes.buffer,
	};
	vi.stubGlobal("fetch", vi.fn().mockResolvedValue(response));

	const detail = await readArtifact(path);

	expect(detail).toMatchObject({ content, size: bytes.byteLength, binary: false, contentTruncated: false, editable: false });
	expect(detail.fileFingerprint).toMatch(/^[a-f0-9]{64}$/);
	expect(cancel).not.toHaveBeenCalled();
});

it.each([
	["report.html", "0"],
	["report.txt", "1"],
	["report.html.txt", "1"],
])("keeps the existing text limit for %s (thin: %s)", async (path, thin) => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", thin);
	vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(content)));

	expect(await readArtifact(path)).toMatchObject({ contentTruncated: true, editable: false });
});

it.each(["<html>\0</html>", new Uint8Array([0xff, 0xfe])])("keeps binary detection for HTML-named artifacts: %s", async (body) => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(body)));

	expect(await readArtifact("report.html")).toMatchObject({ binary: true, content: "", editable: false });
});

it("keeps small HTML editable with its complete fingerprint", async () => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response("<h1>Hello</h1>")));

	const detail = await readArtifact("report.html");
	expect(detail).toMatchObject({ content: "<h1>Hello</h1>", contentTruncated: false, editable: true });
	expect(detail.fileFingerprint).toMatch(/^[a-f0-9]{64}$/);
});

it.each(["full", "excerpt"] as const)("bounds a chunked arbitrarily large HTML %s response", async (preview) => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	const chunk = new Uint8Array(16 * 1024).fill(97);
	const cancel = vi.fn();
	let pulls = 0;
	const budget = preview === "full" ? HTML_INLINE_BYTES : ARTIFACT_EXCERPT_BYTES;
	vi.stubGlobal("fetch", vi.fn(async () => new Response(new ReadableStream({
		pull(controller) { if (++pulls > budget / chunk.length + 8) controller.error(new Error("Exceeded controlled test stream")); else controller.enqueue(chunk); }, cancel,
	}), { headers: { "content-length": String(2 ** 40) } })));
	const client = new QueryClient();
	try {
		const detail = await client.fetchQuery(sessionArtifactFileQueryOptions("worker", "huge.html", "http://ao-api-token.localhost:4000/huge.html", undefined, false, preview));
		expect(detail).toMatchObject({ contentTruncated: true, editable: false, fileFingerprint: "", size: 2 ** 40 });
		expect(detail.content).toHaveLength(budget);
		expect(cancel).toHaveBeenCalledOnce();
		expect(pulls).toBeLessThanOrEqual(budget / chunk.length + 2);
	} finally { client.clear(); }
});

it("keeps excerpt and complete-view cache entries separate", async () => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	vi.stubGlobal("fetch", vi.fn(async () => new Response(content)));
	const client = new QueryClient();
	try {
		const full = sessionArtifactFileQueryOptions("worker", "report.html", "http://ao-api-token.localhost:4000/report.html");
		const excerpt = sessionArtifactFileQueryOptions("worker", "report.html", "http://ao-api-token.localhost:4000/report.html", undefined, false, "excerpt");
		expect(full.queryKey).not.toEqual(excerpt.queryKey);
		const prefix = await client.fetchQuery(excerpt);
		expect(new TextEncoder().encode(prefix.content).byteLength).toBeLessThanOrEqual(ARTIFACT_EXCERPT_BYTES);
		expect(prefix.contentTruncated).toBe(true);
		expect(await client.fetchQuery(full)).toMatchObject({ content, contentTruncated: false });
	} finally { client.clear(); }
});

it.each(["\n", "\r", "\r\n", "\u2028", "\u2029"])("routes dense HTML to sections before creating a large source DOM (%j)", async (newline) => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	vi.stubGlobal("fetch", vi.fn(async () => new Response(newline.repeat(HTML_INLINE_LINES))));
	expect(await readArtifact("dense.html")).toMatchObject({ contentTruncated: true, editable: false, binary: false });
});
