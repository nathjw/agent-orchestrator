import { captureExcerptSnapshot, renderedExcerptRange } from "../../lib/chat-excerpt-snapshot";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as hosts from "../../lib/host-clients";
import { ChatMarkdown, ChatLinkProvider } from "./ChatMarkdown";
import { ChatImageSourceProvider } from "./chat-image-source";
import { ArtifactMessage, TurnArtifactPresentations } from "./ArtifactPresentation";
import { TurnResults, ActivityRow } from "./ChatTimelineItems";
import type { ConversationItem, ConversationMessage } from "../../types/conversation";
import { renderedFindBlocks } from "../../lib/chat-find";

const bridge = vi.hoisted(() => ({ connect: vi.fn(), disconnect: vi.fn(), previewUrl: vi.fn(), renderUrl: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ aoBridge: { remotes: bridge } }));
vi.mock("../SessionLinkPreviewCard", () => ({ ArtifactLinkPreviewCard: () => null, SessionLinkPreviewCard: () => null }));
vi.mock("../../lib/use-session-link-navigation", () => ({ useSessionLinkSource: () => ({ workspaces: [] }) }));
vi.mock("../ArtifactThumbnail", () => ({ ArtifactThumbnail: () => <img alt="" data-testid="thumbnail" /> }));
const href = (path: string, owner = "owner") => `ao://sessions/project/${owner}/artifacts/${path}`;
const file = (path: string) => ({ id: path, path, name: path, size: 10, kind: path.endsWith("html") ? "html" as const : "file" as const, updatedAt: "now", registered: true, rawUrl: `http://daemon/api/v1/sessions/owner/preview/files/${path}?source=artifact&raw=true` });
let files = [file("before.png"), file("after.png"), file("page.html")];
const get = vi.fn();
const message = (text: string, id = "answer"): ConversationMessage => ({ kind: "message", id, role: "assistant", origin: "provider", text, sequence: 1, revision: 0, streaming: false, createdAt: "now" });
let client: QueryClient;
beforeEach(async () => {
	files = [file("before.png"), file("after.png"), file("page.html")];
	vi.stubGlobal("fetch", vi.fn(async () => new Response("")));
	client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
	get.mockReset().mockImplementation(async (_path, options) => ({ data: { session: { id: options.params.path.sessionId, projectId: "project", artifactFiles: files } } }));
	vi.spyOn(hosts, "clientForSessionHost").mockReturnValue({ GET: get } as never);
	bridge.connect.mockResolvedValue({ hostId: "host", base: "http://127.0.0.1:4000/host", url: "http://host" });
	bridge.previewUrl.mockImplementation(async (_host, _owner, url) => url);
	bridge.renderUrl.mockReset().mockResolvedValue("http://ao-render-fixture.localhost:4000/");
	await hosts.connectHost("http://host");
	vi.stubGlobal("IntersectionObserver", class { constructor(private cb: IntersectionObserverCallback) {} observe(target: Element) { this.cb([{ isIntersecting: true, target } as IntersectionObserverEntry], this as unknown as IntersectionObserver); } disconnect() {} unobserve() {} });
});
afterEach(async () => { cleanup(); client.clear(); await hosts.disconnectHost("host"); vi.restoreAllMocks(); vi.unstubAllGlobals(); });
function view(items: ConversationItem[], tiles = false, safeOrigin = false) {
	return <QueryClientProvider client={client}><ChatLinkProvider sessionLinkHostId="host" onSessionLinkOpen={vi.fn()}>
		<ChatImageSourceProvider hostId="host" projectId="project" sessionId="owner" remoteHost artifacts={files}>
		<TurnArtifactPresentations items={safeOrigin ? [] : items}>
			{items.map(item => item.kind === "message" ? <ArtifactMessage.Provider key={item.id} value={item.id}><ChatMarkdown text={item.text} streaming={item.streaming} safeOrigin={safeOrigin} /></ArtifactMessage.Provider> : item.kind === "activity" ? <ActivityRow key={item.id} activity={item} /> : null)}
			{tiles && <TurnResults reportedArtifacts={files.map(file => ({ path: file.path, status: "added" }))} onOpenArtifact={vi.fn()} />}
		</TurnArtifactPresentations></ChatImageSourceProvider></ChatLinkProvider></QueryClientProvider>;
}
it("renders an ordered labelled comparison once, retaining repeated links and compact result references", async () => {
	const text = `[Before](${href("before.png")}) · [After](${href("after.png")})\n\nAgain [Before](${href("before.png")}).`;
	const { container } = render(view([message(text)], true));
	await screen.findByRole("button", { name: "Open image: Before" });
	expect(screen.getAllByTestId("thumbnail")).toHaveLength(3); // two authored images, one unrelated HTML tile
	expect(screen.getAllByRole("link", { name: "Before" })).toHaveLength(2);
	expect(screen.queryByRole("button", { name: /Open before.png, created/ })).toBeNull();
	expect(renderedFindBlocks(container).some(block => block.text.includes("Before · After"))).toBe(true);
});
it("deduplicates a legacy event and HTML link and never publishes while reopening history", async () => {
	const activity = { kind: "activity", id: "event", sequence: 2, revision: 0, activityKind: "system", status: "completed", summary: "Page", detail: { event: "artifact", artifact: { name: "Page event", path: "page.html", url: "/api/v1/sessions/owner/artifact-files/page.html" } } } as ConversationItem;
	const items = [message(`[Comparison](${href("page.html")})\n\n[Again](${href("page.html")})`), activity];
	const first = render(view(items, true));
	await screen.findByTitle("Comparison");
	expect(document.querySelectorAll("iframe")).toHaveLength(1);
	expect(screen.getByRole("link", { name: "Page event" })).toBeVisible();
	first.unmount();
	render(view(items, true));
	await screen.findByTitle("Comparison");
	expect(document.querySelectorAll("iframe")).toHaveLength(1);
	expect(bridge.renderUrl).toHaveBeenCalledWith("host", "owner", { artifactPath: "page.html" });
});
it("keeps table/prose page chips compact until an explicit preview gesture", async () => {
	render(view([message(`| Page |\n| --- |\n| [Comparison](${href("page.html")}) |`)]));
	const action = await screen.findByRole("button", { name: "Preview: Comparison" });
	expect(document.querySelectorAll("iframe")).toHaveLength(0);
	expect(action.closest("td")).not.toBeNull();
	fireEvent.click(action);
	await screen.findByTitle("Comparison");
});
it("leaves quoted, forwarded and fenced links inert", async () => {
	render(view([message(`[Before](${href("before.png")})\n\n[Page](${href("page.html")})`)], false, true));
	await waitFor(() => expect(screen.getByRole("link", { name: "Before" })).toBeVisible());
	expect(screen.queryByTestId("thumbnail")).toBeNull();
	expect(bridge.renderUrl).not.toHaveBeenCalled();
});
it("shows registering, removed and disconnected states and resolves after metadata arrives", async () => {
	files = [];
	const items = [message(`[Before](${href("before.png")})`)];
	const rendered = render(view(items));
	await screen.findByText("Artifact unavailable or registering");
	files = [file("before.png")];
	fireEvent.click(screen.getByRole("button", { name: "Retry" }));
	await screen.findByRole("button", { name: "Open image: Before" });
	files = [];
	await act(async () => { await client.invalidateQueries({ queryKey: ["artifact-reference-owner"] }); });
	await screen.findByText("Artifact unavailable or registering");
	await act(async () => { await hosts.disconnectHost("host"); });
	rendered.rerender(view(items));
	await screen.findByText("Host disconnected");
	expect(screen.getByRole("link", { name: "Before" })).toHaveAttribute("href", href("before.png"));
});
it("keeps a resolved page mounted when later prose streams and allows it again in another turn", async () => {
	const first = message(`[Comparison](${href("page.html")})\n\n`);
	const rendered = render(view([first]));
	const frame = await screen.findByTitle("Comparison");
	rendered.rerender(view([first, { ...message("Continuing…", "later"), streaming: true }]));
	expect(screen.getByTitle("Comparison")).toBe(frame);
	rendered.rerender(<>{view([first])}{view([message(`[Second turn](${href("page.html")})`, "second")])}</>);
	await screen.findByTitle("Second turn");
	expect(document.querySelectorAll("iframe")).toHaveLength(2);
});

it("retains a completed HTML block across streaming completion without remounting its frame", async () => {
	const text = `[Comparison](${href("page.html")})\n\n`;
	const rendered = render(view([{ ...message(`${text}Working`), streaming: true }]));
	const frame = await screen.findByTitle("Comparison");
	rendered.rerender(view([{ ...message(`${text}More prose arrives`), streaming: true }]));
	expect(screen.getByTitle("Comparison")).toBe(frame);
	rendered.rerender(view([message(`${text}More prose arrives.`)]));
	expect(screen.getByTitle("Comparison")).toBe(frame);
});
it("presents a replacement version and leaves unchanged metadata on the existing frame", async () => {
	render(view([message(`[Comparison](${href("page.html")})`)]));
	const frame = await screen.findByTitle("Comparison");
	await act(async () => { await client.invalidateQueries({ queryKey: ["artifact-reference-owner"] }); });
	expect(screen.getByTitle("Comparison")).toBe(frame);
	files = files.map(file => ({ ...file, updatedAt: "new-version" }));
	await act(async () => { await client.invalidateQueries({ queryKey: ["artifact-reference-owner"] }); });
	await waitFor(() => expect(screen.getByTitle("Comparison")).not.toBe(frame));
	expect(document.querySelectorAll("iframe")).toHaveLength(1);
});
it("keeps caption annotation offsets and raw Markdown copy fidelity", async () => {
	const text = `[Before](${href("before.png")}) · [After](${href("after.png")})`;
	const { container } = render(view([message(text)]));
	await screen.findByRole("button", { name: "Open image: Before" });
	const label = screen.getByRole("link", { name: "After" }).querySelector("[data-excerpt-kind=text]")!.firstChild!;
	const range = document.createRange(); range.selectNodeContents(label);
	const captured = captureExcerptSnapshot(container, range, text);
	expect(captured.text).toBe("After");
	expect(captured.snapshot.rawText).toBe("After");
	expect(captured.snapshot.sourceRange?.start).toBe(text.indexOf("After"));
	expect(renderedExcerptRange(container, captured.text, captured.snapshot)?.toString()).toBe("After");
});
it("offers an honest retry when the file disappears before metadata refresh", async () => {
	vi.mocked(fetch).mockImplementation(async () => new Response("removed", { status: 404 }));
	render(view([message(`[Comparison](${href("page.html")})`)]));
	await screen.findByRole("alert", {}, { timeout: 4000 });
	expect(document.querySelector("iframe")).toBeNull();
	expect(screen.getByRole("button", { name: "Open in Artifacts" })).toBeVisible();
	vi.mocked(fetch).mockImplementation(async () => new Response(""));
	fireEvent.click(screen.getByRole("button", { name: "Try again" }));
	await screen.findByTitle("Comparison");
});
