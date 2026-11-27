// @vitest-environment node
import { QueryClient } from "@tanstack/react-query";
import { afterEach, expect, it, vi } from "vitest";
import { sessionArtifactFileQueryOptions } from "../renderer/hooks/useSessionWorkspaceFiles";

vi.mock("../renderer/lib/bridge", () => ({ aoBridge: {} }));

afterEach(() => {
	vi.unstubAllGlobals();
	vi.unstubAllEnvs();
});

const content = `<!doctype html><html><body>${"<p>Report data 🐨</p>\n".repeat(60_000)}<p>End of report</p></body></html>`;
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
