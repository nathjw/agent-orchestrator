import { mkdtemp, readFile, readdir, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { artifactDownloadUrl, saveArtifactDownload } from "./artifact-download";

const base = "http://127.0.0.1:43123/capability";
const request = { sessionId: "agent-1", path: "reports/a #?.bin", version: 3 };
const scratch: string[] = [];
afterEach(async () => { await Promise.all(scratch.splice(0).map(dir => rm(dir, { recursive: true, force: true }))); });
async function destination() {
	const dir = await mkdtemp(path.join(tmpdir(), "ao-artifact-download-test-"));
	scratch.push(dir);
	return path.join(dir, "result.bin");
}

describe("artifact download boundary", () => {
	it("builds an artifact-only route retaining session, nested name and saved version", () => {
		expect(artifactDownloadUrl(base, request)).toBe(`${base}/api/v1/sessions/agent-1/preview/files/reports/a%20%23%3F.bin?source=artifact&raw=true&artifactVersion=3`);
	});
	it.each(["", "/etc/passwd", "../secret", "a/../secret", "a//b", "a/./b", "a\\b", "a\u0000b", "a\nb"])("rejects unsafe paths: %s", value => {
		expect(() => artifactDownloadUrl(base, { ...request, path: value })).toThrow("Invalid artifact path");
	});
	it.each(["", "..", ".", "a/b", "a\\b", "a\nb"])("rejects invalid sessions: %s", sessionId => {
		expect(() => artifactDownloadUrl(base, { ...request, sessionId })).toThrow("Invalid artifact session");
	});
	it.each([0, -1, 1.5, NaN, Infinity, Number.MAX_SAFE_INTEGER + 1])("rejects invalid versions: %s", version => {
		expect(() => artifactDownloadUrl(base, { ...request, version })).toThrow("Invalid artifact version");
	});
	it("preserves literal percent escapes in file names", () => {
		expect(artifactDownloadUrl(base, { ...request, path: "%2e%2e/report.bin" })).toContain("/%252e%252e/report.bin?");
	});
	it("streams exact binary bytes, supplies the trusted Origin and forbids redirects", async () => {
		const file = await destination();
		const bytes = new Uint8Array([0, 255, 128, 13, 10, 65]);
		const fetch = vi.fn().mockResolvedValue(new Response(bytes));
		await saveArtifactDownload(artifactDownloadUrl(base, request), file, "app://renderer", { fetch });
		expect(await readFile(file)).toEqual(Buffer.from(bytes));
		expect(fetch).toHaveBeenCalledWith(artifactDownloadUrl(base, request), expect.objectContaining({ headers: { Origin: "app://renderer" }, redirect: "error", signal: expect.any(AbortSignal) }));
		expect(await readdir(path.dirname(file))).toEqual(["result.bin"]);
	});
	it.each([302, 404, 500, 206])("does not save an HTTP %s error or partial response over an existing file", async status => {
		const file = await destination();
		await writeFile(file, "existing");
		await expect(saveArtifactDownload(base, file, "app://renderer", { fetch: vi.fn().mockResolvedValue(new Response("error", { status })) })).rejects.toThrow(`HTTP ${status}`);
		expect(await readFile(file, "utf8")).toBe("existing");
		expect(await readdir(path.dirname(file))).toEqual(["result.bin"]);
	});
	it.each([true, false])("bounds downloads with or without Content-Length (%s)", async withLength => {
		const file = await destination();
		await writeFile(file, "existing");
		const response = new Response("too big", { headers: withLength ? { "content-length": "7" } : {} });
		await expect(saveArtifactDownload(base, file, "app://renderer", { maxBytes: 3, fetch: vi.fn().mockResolvedValue(response) })).rejects.toThrow("download limit");
		expect(await readFile(file, "utf8")).toBe("existing");
		expect(await readdir(path.dirname(file))).toEqual(["result.bin"]);
	});
	it("cleans up a stream interrupted after receiving bytes", async () => {
		const file = await destination();
		let pulls = 0;
		const body = new ReadableStream<Uint8Array>({ pull(controller) { if (pulls++ === 0) controller.enqueue(new Uint8Array([1, 2])); else controller.error(new Error("Disconnected")); } });
		await expect(saveArtifactDownload(base, file, "app://renderer", { fetch: vi.fn().mockResolvedValue(new Response(body)) })).rejects.toThrow("Disconnected");
		expect(await readdir(path.dirname(file))).toEqual([]);
	});
	it("aborts a stalled transfer and removes its partial file", async () => {
		const file = await destination();
		const body = new ReadableStream<Uint8Array>({ start(controller) { controller.enqueue(new Uint8Array([1])); } });
		await expect(saveArtifactDownload(base, file, "app://renderer", { signal: AbortSignal.timeout(20), fetch: vi.fn().mockResolvedValue(new Response(body)) })).rejects.toThrow();
		expect(await readdir(path.dirname(file))).toEqual([]);
	});
});
