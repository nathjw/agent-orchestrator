import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { HTML_SOURCE_PAGE_BYTES } from "../../renderer/lib/artifact-text";
import { HtmlSourcePreview } from "./HtmlSourcePreview";

afterEach(() => vi.unstubAllGlobals());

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
