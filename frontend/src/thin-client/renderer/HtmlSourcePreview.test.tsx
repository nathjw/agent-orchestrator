import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { HTML_SOURCE_PAGE_BYTES } from "../../renderer/lib/artifact-text";
import { HtmlSourcePreview } from "./HtmlSourcePreview";

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

it("keeps a scrolled source and text selection mounted during an unchanged background refresh", async () => {
	const content = "Unchanged report source\n".repeat(2000);
	let release!: () => void;
	const pending = new Promise<void>(resolve => { release = resolve; });
	let reads = 0;
	const fetch = vi.fn(async () => {
		if (++reads > 1) await pending;
		return new Response(content);
	});
	vi.stubGlobal("fetch", fetch);
	const view = render(<div style={{ height: 300, overflow: "auto" }}><HtmlSourcePreview path="report.html" rawUrl="http://ao-api-token.localhost:4000/report.html" sessionId="worker" version={1} /></div>);
	const source = await screen.findByLabelText("report.html");
	const scroller = view.container.firstElementChild!;
	scroller.scrollTop = 1200;
	const selection = window.getSelection()!;
	const range = document.createRange();
	range.setStart(source.firstChild!, 10); range.setEnd(source.firstChild!, 16);
	selection.removeAllRanges(); selection.addRange(range);
	const selected = selection.toString();
	view.rerender(<div style={{ height: 300, overflow: "auto" }}><HtmlSourcePreview path="report.html" rawUrl="http://ao-api-token.localhost:4000/report.html" sessionId="worker" version={2} /></div>);
	await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
	expect(screen.getByLabelText("report.html")).toBe(source);
	expect(scroller.scrollTop).toBe(1200);
	expect(selection.toString()).toBe(selected);
	await act(async () => { release(); await pending; });
	await waitFor(() => expect(screen.queryByRole("status")).not.toBeInTheDocument());
	expect(screen.getByLabelText("report.html")).toBe(source);
	expect(scroller.scrollTop).toBe(1200);
	expect(selection.toString()).toBe(selected);
	view.unmount();
});

it("recovers to the first section when a shorter still-paged rewrite invalidates the current range", async () => {
	let total = 2 * 1024 * 1024, shorter = false;
	const cancel = vi.fn(), offsets: number[] = [];
	vi.stubGlobal("fetch", vi.fn(async (_url: string, init?: RequestInit) => {
		const start = Number(/^bytes=(\d+)-/.exec(new Headers(init?.headers).get("Range")!)![1]);
		offsets.push(start);
		if (start >= total) return new Response(new ReadableStream({ cancel }), { status: 416, headers: { "content-range": `bytes */${total}` } });
		const end = Math.min(start + HTML_SOURCE_PAGE_BYTES + 2, total - 1);
		return new Response(`${shorter ? "Shorter" : "Original"} section ${start / HTML_SOURCE_PAGE_BYTES + 1}`.padEnd(end - start + 1, "."), { status: 206, headers: { "content-range": `bytes ${start}-${end}/${total}` } });
	}));
	const view = render(<HtmlSourcePreview path="report.html" rawUrl="http://ao-api-token.localhost:4000/report.html" sessionId="worker" version={1} />);
	for (let section = 1; section < 30; section++) {
		await waitFor(() => expect(screen.getByLabelText("report.html")).toHaveTextContent(`Original section ${section}`));
		fireEvent.click(screen.getByRole("button", { name: "Next section" }));
	}
	await waitFor(() => expect(screen.getByLabelText("report.html")).toHaveTextContent("Original section 30"));
	total = 1_200_000; shorter = true;
	view.rerender(<HtmlSourcePreview path="report.html" rawUrl="http://ao-api-token.localhost:4000/report.html" sessionId="worker" version={2} />);
	await waitFor(() => expect(screen.getByLabelText("report.html")).toHaveTextContent("Shorter section 1"));
	expect(offsets.slice(-2)).toEqual([29 * HTML_SOURCE_PAGE_BYTES, 0]);
	expect(cancel).toHaveBeenCalledOnce();
	expect(screen.getByRole("button", { name: "Previous section" })).toBeDisabled();
	expect(screen.getByRole("button", { name: "Next section" })).toBeEnabled();
	expect(screen.queryByRole("alert")).not.toBeInTheDocument();
	view.unmount();
});

it("browses a huge HTML file with bounded ranges and refetches the current section", async () => {
	let revision = "Original";
	const requests: { start: number; end: number; signal?: AbortSignal | null }[] = [];
	const rawUrl = "http://ao-api-token.localhost:4000/api/v1/sessions/worker/preview/files/report.html?source=artifact&raw=true";
	const fetch = vi.fn(async (url: string, init?: RequestInit) => {
		expect(url).toBe(rawUrl);
		const range = /^bytes=(\d+)-(\d+)$/.exec(new Headers(init?.headers).get("Range") ?? "")!;
		const start = Number(range[1]), end = Number(range[2]);
		requests.push({ start, end, signal: init?.signal });
		const content = `${revision} section ${start / HTML_SOURCE_PAGE_BYTES + 1}\n`.padEnd(end - start + 1, ".");
		return new Response(content, { status: 206, headers: { "content-range": `bytes ${start}-${end}/${2 ** 40}` } });
	});
	vi.stubGlobal("fetch", fetch);
	const view = render(<HtmlSourcePreview path="report.html" rawUrl={rawUrl} sessionId="worker" version={1} />);
	await waitFor(() => expect(screen.getByLabelText("report.html").textContent).toContain("Original section 1"));
	expect(screen.getByRole("button", { name: "Previous section" })).toBeDisabled();
	fireEvent.click(screen.getByRole("button", { name: "Next section" }));
	await waitFor(() => expect(screen.getByLabelText("report.html").textContent).toContain("Original section 2"));
	expect(requests[1].start).toBe(HTML_SOURCE_PAGE_BYTES);
	expect(requests[0].signal?.aborted).toBe(true);
	revision = "Updated";
	view.rerender(<HtmlSourcePreview path="report.html" rawUrl={rawUrl} sessionId="worker" version={2} />);
	await waitFor(() => expect(screen.getByLabelText("report.html").textContent).toContain("Updated section 2"));
	fireEvent.click(screen.getByRole("button", { name: "Previous section" }));
	await waitFor(() => expect(screen.getByLabelText("report.html").textContent).toContain("Updated section 1"));
	expect(requests.every(({ start, end }) => end - start + 1 === HTML_SOURCE_PAGE_BYTES + 3)).toBe(true);
	expect(screen.getByLabelText("report.html").textContent!.length).toBeLessThanOrEqual(HTML_SOURCE_PAGE_BYTES + 3);
	expect(screen.queryByRole("button", { name: "Edit file" })).not.toBeInTheDocument();
	expect(view.container.querySelectorAll("iframe, diffs-container")).toHaveLength(0);
	view.unmount();
});
