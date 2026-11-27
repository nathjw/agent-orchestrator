// @vitest-environment node
import { expect, it, vi } from "vitest";
import { HTML_SOURCE_PAGE_BYTES, readBoundedResponseBytes } from "../renderer/lib/artifact-text";
import { readHtmlSourcePage } from "./html-source";

it("reads only one bounded section when a huge host ignores Range", async () => {
	const chunk = new Uint8Array(16 * 1024).fill(97), cancel = vi.fn();
	let pulls = 0;
	const response = new Response(new ReadableStream({ pull(controller) { if (++pulls > 12) controller.error(new Error("Exceeded controlled test stream")); else controller.enqueue(chunk); }, cancel }), { headers: { "content-length": String(2 ** 40) } });
	const page = await readHtmlSourcePage(response, 0);
	expect(page).toMatchObject({ binary: false, hasNext: true });
	expect(page.content).toHaveLength(HTML_SOURCE_PAGE_BYTES);
	expect(pulls).toBeLessThanOrEqual(HTML_SOURCE_PAGE_BYTES / chunk.length + 2);
	expect(cancel).toHaveBeenCalledOnce();
});

it("discards prior sections without retaining them when Range is ignored", async () => {
	const chunk = new Uint8Array(HTML_SOURCE_PAGE_BYTES).fill(97), cancel = vi.fn();
	let pulls = 0;
	const response = new Response(new ReadableStream({
		pull(controller) { if (pulls > 8) controller.error(new Error("Exceeded controlled test stream")); else controller.enqueue(pulls++ === 0 ? chunk : chunk.map(() => 98)); }, cancel,
	}));
	const page = await readHtmlSourcePage(response, 1);
	expect(page.content).toBe("b".repeat(HTML_SOURCE_PAGE_BYTES));
	expect(page.hasNext).toBe(true);
	expect(pulls).toBeLessThanOrEqual(4);
	expect(cancel).toHaveBeenCalledOnce();
});

it("preserves a UTF-8 character spanning sections without replacement or duplication", async () => {
	const content = `${"a".repeat(HTML_SOURCE_PAGE_BYTES - 1)}🐨tail`;
	const bytes = new TextEncoder().encode(content);
	const response = (page: number) => {
		const start = page * HTML_SOURCE_PAGE_BYTES, end = Math.min(bytes.length - 1, start + HTML_SOURCE_PAGE_BYTES + 2);
		return new Response(bytes.slice(start, end + 1), { status: 206, headers: { "content-range": `bytes ${start}-${end}/${bytes.length}` } });
	};
	const first = await readHtmlSourcePage(response(0), 0), second = await readHtmlSourcePage(response(1), 1);
	expect(first.content + second.content).toBe(content);
	expect(first.hasNext).toBe(true);
	expect(second.hasNext).toBe(false);
});

it("does not offer an empty final section for an overlapping UTF-8 tail", async () => {
	const bytes = new TextEncoder().encode(`${"a".repeat(HTML_SOURCE_PAGE_BYTES - 1)}🐨`);
	const page = await readHtmlSourcePage(new Response(bytes, { status: 206, headers: { "content-range": `bytes 0-${bytes.length - 1}/${bytes.length}` } }), 0);
	expect(page.hasNext).toBe(false);
});

it("cancels a mismatched range rather than displaying the wrong section", async () => {
	const cancel = vi.fn();
	await expect(readHtmlSourcePage(new Response(new ReadableStream({ cancel }), { status: 206, headers: { "content-range": "bytes 0-10/999" } }), 1)).rejects.toThrow("Unable to load this section");
	expect(cancel).toHaveBeenCalledOnce();
});

it("rejects an unlimited byte budget before reading a response", async () => {
	await expect(readBoundedResponseBytes(new Response("data"), Infinity)).rejects.toThrow("Invalid response byte budget");
});
