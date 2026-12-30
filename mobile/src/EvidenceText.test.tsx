import { DownloadProvider } from "./Download";
import "@testing-library/jest-dom/vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import type { PairedClient, Session } from "./client";
import { EvidenceText } from "./EvidenceText";
import { ReviewerRow } from "./ReviewerRows";
import type { Reviewer } from "./reviewers";
import type { Navigation } from "./Shell";
import { ReadingPane, Workspace } from "./Workspace";

const port = { onmessage: null, postMessage: vi.fn() };
const lead = { projectId: "lab", id: "task", createdAt: "2026-12-01" } as Session;
const body = "**One.** _Two?_ `a.b` · 三！\n\nAnother paragraph.";
const view = (text: string, pin = "report", host = "home", task = lead) =>
	<Workspace port={port} handle={host}>
		<EvidenceText lead={task} text={text} kind="response" pin={pin} description="Evidence" />
	</Workspace>;
const read = () => screen.getByRole("button", { name: "Read full response", expanded: false });

it("omits missing and redundant disclosures and keeps only the visible version mounted", () => {
	const { container, rerender } = render(view("  "));
	expect(container.textContent).toBe("");
	rerender(view("**Short** response."));
	expect(container.textContent).toBe("Short response.");
	expect(screen.queryByRole("button")).toBeNull();
	rerender(view(body));
	expect(container.textContent).toBe("One. Two? a.b · 三！Read full response");
	fireEvent.click(read());
	expect(screen.getAllByText("One.")).toHaveLength(1);
	expect(screen.getByRole("article")).toHaveTextContent("Another paragraph.");
	fireEvent.click(screen.getByRole("button", { name: "Collapse response", expanded: true }));
	expect(screen.queryByRole("article")).toBeNull();
});

it("retains the choice only for that task instance, record and pairing", () => {
	const { rerender } = render(view(body));
	fireEvent.click(read());
	rerender(view(body, "other"));
	expect(read()).toBeVisible();
	rerender(view(body, "report", "home", { ...lead, createdAt: "2026-12-02" }));
	expect(read()).toBeVisible();
	rerender(view(body));
	expect(screen.getByRole("article")).toBeVisible();
	rerender(view(body, "report", "office"));
	expect(read()).toBeVisible();
});

it.each([
	["- **One**\n- Two", "One", "li"],
	["```ts\nconst value = 2;\n```", "const value = 2;", "pre code"],
	["A | B\n--|--\nC | D", "A", "table"],
	["[Map](https://example.org)\n\n![Trail](https://example.org/trail.png)", "Map", "button.document-link"],
	["# Heading\n\nMore", "Heading", "h3"],
])("keeps structured content and links out of the clipped preview (%s)", (text, excerpt, selector) => {
	const { container } = render(view(text));
	expect(container.querySelector(".excerpt")?.textContent).toBe(excerpt);
	expect(container.querySelector(selector)).toBeNull();
	fireEvent.click(read());
	expect(container.querySelector(selector)).toBeVisible();
	expect(container.querySelector("a, img, script")).toBeNull();
});

it("reads oversized evidence in a bounded window and resets on a changed pin", async () => {
	const text = "x".repeat(102401) + "\n\n## Distinctive conclusion";
	const { container, rerender } = render(view(text));
	expect(container.textContent).toBe("Read full response");
	fireEvent.click(read());
	for (let i = 0; i < 10 && screen.queryByText("Load more"); i++) {
		expect(screen.queryByText("End of response")).toBeNull();
		expect(container.textContent!.length).toBeLessThan(66000);
		await act(async () => fireEvent.click(screen.getByText("Load more")));
	}
	expect(screen.getByText("Distinctive conclusion").tagName).toBe("H3");
	expect(screen.getByText("End of response")).toBeVisible();
	await act(async () => fireEvent.click(screen.getByText("Load previous section")));
	expect(screen.queryByText("End of response")).toBeNull();
	rerender(view("Another record", "other"));
	expect(screen.queryByText("Load previous section")).toBeNull();
});

it("restores only the expanded review whose pin owns the enclosing pane's section anchor", async () => {
	const text = "x".repeat(130000);
	let checkpoint = "";
	const device = { onmessage: null, postMessage: (raw: string) => { checkpoint = JSON.parse(raw).workspace; } };
	const reviews = () => <Workspace port={device} handle="home" initial={checkpoint}>
		<ReadingPane scope={{ project: "lab", form: "Reviews" }} label="Task details">
			{["first", "second"].map(pin => <EvidenceText key={pin} lead={lead} pin={pin} text={text} kind="review" description={pin} />)}
		</ReadingPane>
	</Workspace>;
	const app = render(reviews());
	for (const toggle of screen.getAllByText("Read full review")) fireEvent.click(toggle);
	for (let i = 0; i < 7; i++) {
		await act(async () => fireEvent.click(screen.getAllByText("Load more")[1]));
	}
	const pane = screen.getByRole("region", { name: "Task details" });
	Object.defineProperty(pane, "clientHeight", { value: 600 });
	const row = pane.querySelector<HTMLElement>('[data-anchor="second-4-256"]')!;
	vi.spyOn(row, "getBoundingClientRect").mockReturnValue({ top: -10, bottom: 50 } as DOMRect);
	fireEvent.scroll(pane, { target: { scrollTop: 150 } });
	expect(checkpoint).toContain("second-4-256");
	app.unmount();
	const { container } = render(reviews());
	await screen.findByText("Load previous section");
	expect(container.querySelector('[data-anchor="second-4-256"]')).toBeInTheDocument();
	expect(container.querySelector('[data-anchor="second-0-0"]')).toBeNull();
	expect(container.querySelector('[data-anchor="first-0-0"]')).toBeInTheDocument();
});

it("retries the same pinned response and cancels on collapse without marking truncated evidence complete", async () => {
	const ref = { token: "a".repeat(64), format: "markdown" as const, bytes: 7, partial: false, truncated: true };
	const sections = { owner: lead.id, handle: "home", sequence: 3, ref };
	const request = vi.fn().mockRejectedValueOnce(new Error()).mockResolvedValueOnce({ body: {
		text: "# Final", token: ref.token, offset: 0, next: 7,
	} }).mockImplementation(() => new Promise(() => {}));
	const client = { scope: { handle: "home" }, read: request } as unknown as PairedClient;
	render(<Workspace port={port} handle="home"><EvidenceText {...{ lead, client, sections }} text="" pin="first"
		description="Pinned" kind="response" /></Workspace>);
	fireEvent.click(read());
	fireEvent.click(await screen.findByText("Retry section"));
	expect(await screen.findByText("Final")).toBeVisible();
	expect(screen.getByText(/Truncated by host/)).toBeVisible();
	expect(screen.queryByText("End of response")).toBeNull();
	expect(request.mock.calls[0][1]).toEqual(request.mock.calls[1][1]);
	fireEvent.click(screen.getByText("Collapse response"));
	fireEvent.click(read());
	fireEvent.click(screen.getByText("Collapse response"));
	expect(request.mock.calls[2][2].aborted).toBe(true);
});

it.each(["Terminal only · Use Desktop", "Cancelled", "No recorded conversation"])(
	"keeps %s findings readable without a chat action", unavailable => {
		const open = vi.fn();
		const member = { pin: "pass", name: "Codex", role: "Primary", round: 1, unavailable, reviewId: "primary",
			run: { body, status: unavailable === "Cancelled" ? "cancelled" : "complete" } } as Reviewer;
		const { container } = render(<Workspace port={port} handle="phone">
			<ReviewerRow lead={lead} member={member} findings nav={{ open } as unknown as Navigation} />
		</Workspace>);
		container.querySelector("summary")?.click();
		expect(screen.queryByRole("button", { name: /Codex/ })).toBeNull();
		fireEvent.click(screen.getByRole("button", { name: "Read full review" }));
		expect(screen.getByRole("article")).toHaveTextContent("Another paragraph.");
		expect(open).not.toHaveBeenCalled();
	});

it("saves a child-owned file from a review link without closing the review", async () => {
	const path = "notes.ts";
	const read = vi.fn(async (op: string) => ({ body: op === "getSession" ? { session: {
		id: "child", projectId: "lab", createdAt: "2026-01-01T00:00:00Z",
		artifactFiles: [{ path, registered: true, id: "code", sha256: "a".repeat(64) }] } } :
		op === "listSessionArtifactVersions" ? { path, versions: [{ version: 4, size: 0, fileFingerprint: "a".repeat(64) }] } :
		{ kind: "text", text: "", truncated: false } }));
	const client = { scope: { handle: "home", generation: "one" }, signal: new AbortController().signal, subscribe: () => () => {}, read } as unknown as PairedClient;
	const postMessage = vi.fn();
	window.aoDownloads = { onmessage: null, postMessage };
	try {
		render(<Workspace port={port} handle="home"><DownloadProvider client={client}>
			<EvidenceText lead={lead} client={client} pin="report" kind="review" description="Review"
				text={"[Source](ao://sessions/lab/child/artifacts/notes.ts)\n\nSecond paragraph"} />
		</DownloadProvider></Workspace>);
		fireEvent.click(screen.getByText("Read full review"));
		fireEvent.click(screen.getByText("Source"));
		await screen.findByText("Empty file");
		fireEvent.click(screen.getByLabelText("File actions"));
		expect(screen.getByText("0 B")).toBeVisible();
		fireEvent.click(screen.getByText("Download"));
		expect(JSON.parse(postMessage.mock.calls[0][0]).source).toMatchObject({ kind: "artifact", sessionId: "child",
			path, version: 4, size: 0, artifactId: "code" });
		expect(screen.getByText("Empty file")).toBeVisible();
		expect(screen.getByText("Collapse review")).toBeInTheDocument();
	} finally { delete window.aoDownloads; }
});
