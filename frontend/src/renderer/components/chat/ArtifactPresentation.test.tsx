import { useUiStore } from "../../stores/ui-store";
import { toWorkspaceSession } from "../../hooks/useWorkspaceQuery";
import type { components } from "../../../api/schema";
import * as taskResults from "../TaskResults";
import { captureExcerptSnapshot, renderedExcerptRange } from "../../lib/chat-excerpt-snapshot";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as hosts from "../../lib/host-clients";
import { ChatMarkdown, ChatLinkProvider } from "./ChatMarkdown";
import { ChatImageSourceProvider } from "./chat-image-source";
import { ArtifactMessage, TurnArtifactPresentations } from "./ArtifactPresentation";
import { TurnResults, ActivityRow } from "./ChatTimelineItems";
import type { ConversationItem, ConversationMessage, ConversationSnapshot } from "../../types/conversation";
import { renderedFindBlocks } from "../../lib/chat-find";
import { Timeline } from "./ChatWorkspace";
import { ChatHostId } from "./ChatTimelineItems";
import { TooltipProvider } from "../ui/tooltip";
import { chatFixtureEmpty } from "../../lib/chat-fixture";

const bridge = vi.hoisted(() => ({ connect: vi.fn(), disconnect: vi.fn(), previewUrl: vi.fn(), renderUrl: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ aoBridge: { remotes: bridge } }));
vi.mock("../SessionLinkPreviewCard", () => ({ ArtifactLinkPreviewCard: () => null, SessionLinkPreviewCard: () => null }));
vi.mock("../../lib/use-session-link-navigation", () => ({ useSessionLinkSource: () => ({ workspaces: [] }) }));
vi.mock("../ArtifactThumbnail", () => ({ ArtifactThumbnail: () => <img alt="" data-testid="thumbnail" /> }));
const href = (path: string, owner = "owner") => `ao://sessions/project/${owner}/artifacts/${path}`;
const file = (path: string) => ({ id: path, path, name: path, size: 10, kind: path.endsWith("html") ? "html" as const : "file" as const, updatedAt: "now", registered: true, rawUrl: `http://daemon/api/v1/sessions/owner/preview/files/${path}?source=artifact&raw=true` });
let files: import("../../types/workspace").SessionArtifact[] = [file("before.png"), file("after.png"), file("page.html")];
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
function view(items: ConversationItem[], tiles = false, safeOrigin = false, onOpen = vi.fn()) {
	return <QueryClientProvider client={client}><ChatLinkProvider sessionLinkHostId="host" onSessionLinkOpen={onOpen}>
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

it.each(["completed", "interrupted"] as const)("keeps repeated final image and page previews visible when %s Timeline work folds, including history reopen", async (state) => {
	const text = `[Before](${href("before.png")})\n\n[Comparison](${href("page.html")})`;
	const snapshot: ConversationSnapshot = { ...chatFixtureEmpty, sessionId: "owner", controller: { state: "ready" as const },
		turns: [{ id: "turn", state, requestedAt: "2026-12-07T00:00:00Z", completedAt: "2026-12-07T00:00:10Z", artifacts: [{ path: "before.png", status: "added" as const }, { path: "page.html", status: "added" as const }] }],
		items: [{ ...message(text.replace("Before", "Earlier image").replace("Comparison", "Earlier page"), "progress"), turnId: "turn" }, { ...message(text, "final"), turnId: "turn", sequence: 2 }],
	};
	const timeline = (current = snapshot) => <QueryClientProvider client={client}><TooltipProvider><ChatHostId.Provider value="host">
		<ChatLinkProvider sessionLinkHostId="host" onSessionLinkOpen={vi.fn()}><ChatImageSourceProvider hostId="host" projectId="project" sessionId="owner" remoteHost artifacts={files}>
			<Timeline snapshot={current} draftScope={{ sessionId: "owner", incarnation: "fold-test" }} annotationNavigationRef={{ current: null }} onOpenArtifact={vi.fn()} />
		</ChatImageSourceProvider></ChatLinkProvider>
	</ChatHostId.Provider></TooltipProvider></QueryClientProvider>;
	const first = render(timeline({ ...snapshot, turns: snapshot.turns.map(turn => ({ ...turn, state: "running", completedAt: undefined })) }));
	expect(await screen.findByRole("button", { name: "Open image: Earlier image" })).toBeVisible();
	expect(await screen.findByTitle("Earlier page")).toBeVisible();
	first.rerender(timeline());
	const image = await screen.findByRole("button", { name: "Open image: Before" });
	const frame = await screen.findByTitle("Comparison");
	expect(image).toBeVisible(); expect(frame).toBeVisible();
	expect(screen.getAllByTestId("thumbnail")).toHaveLength(1);
	const fold = screen.getByRole("button", { name: /Worked/ });
	expect(fold).toHaveAttribute("aria-expanded", "false");
	fireEvent.click(fold);
	expect(await screen.findByRole("link", { name: "Earlier image" })).toBeVisible();
	expect(screen.queryByRole("button", { name: "Open image: Earlier image" })).toBeNull();
	expect(screen.getAllByRole("button", { name: "Open image: Before" })).toHaveLength(1);
	expect(screen.getByTitle("Comparison")).toBe(frame);
	fireEvent.click(fold);
	expect(screen.getByTitle("Comparison")).toBe(frame);
	first.unmount();
	render(timeline());
	expect(await screen.findByRole("button", { name: "Open image: Before" })).toBeVisible();
	expect(await screen.findByTitle("Comparison")).toBeVisible();
	expect(document.querySelectorAll("iframe")).toHaveLength(1);
});

it("shows pinned image evidence once beside its repeated live link and offers View latest", async () => {
 files = [{ ...file("before.png"), sha256: "sha" }];
 get.mockImplementation(async (path, options) => path.endsWith("/artifact-versions") ? { data: { versions: [{ version: 1, fileFingerprint: "sha" }] } } : { data: { session: { id: options.params.path.sessionId, projectId: "project", artifactFiles: files } } });
 const event = { kind: "activity", id: "explicit", sequence: 1, revision: 0, activityKind: "system", status: "completed", summary: "Proof", detail: { event: "artifact", artifact: { artifactId: "before.png", savedVersion: 1, fingerprint: "sha", name: "Proof", path: "before.png", url: "/api/v1/sessions/owner/artifact-files/before.png" } } } as ConversationItem;
 render(view([event, message(`[Again](${href("before.png")})`)]));
 await screen.findByRole("button", { name: "Open image: Proof" });
 expect(screen.getAllByTestId("thumbnail")).toHaveLength(1);
 expect(screen.getByText("Saved version 1", { exact: false })).toBeVisible();
 expect(screen.getByRole("button", { name: "View latest" })).toBeVisible();
 expect(screen.getByRole("link", { name: "Again" })).toBeVisible();
});
it("keeps the original render when the unsnapshotted copy has been edited", async () => {
 files = [{ ...file("page.html"), sha256: "edited" }];
 const event = { kind: "activity", id: "kept", sequence: 1, revision: 0, activityKind: "system", status: "completed", summary: "Kept", detail: { event: "render", render: { id: "r1", title: "Kept page", height: 400, path: "/api/v1/sessions/owner/renders/r1", artifact: { artifactId: "page.html", sessionId: "owner", projectId: "project", path: "page.html", version: 0 } } } } as ConversationItem;
 render(view([event, message(`[Again](${href("page.html")})`)]));
 await screen.findByTitle("Kept page");
 expect(bridge.renderUrl).toHaveBeenCalledExactlyOnceWith("host", "owner", { renderId: "r1" });
 expect(document.querySelectorAll("iframe")).toHaveLength(1);
 expect(screen.getByRole("link", { name: "Again" })).toBeVisible();
});

it("curated results suppress matching previews without requiring an active presentation turn", async () => {
 files = toWorkspaceSession({id:"owner",artifactFiles:[{...file("before.png"),sha256:"sha"}]} as unknown as components["schemas"]["ControllersSessionView"],{id:"project",name:"Project"}).artifactFiles!;
 vi.spyOn(taskResults,"useTaskResults").mockReturnValue({taskId:"owner",planningResults:[{id:"curated",current:true,presentationOnly:true,references:[{kind:"artifact",reference:"before.png",artifactId:"before.png",sessionId:"owner",projectId:"project",version:1,fingerprint:"sha"}]}]} as ReturnType<typeof taskResults.useTaskResults>);
 render(view([message(`[Before](${href("before.png")})`)],true));
 await waitFor(()=>expect(screen.queryByTestId("thumbnail")).toBeNull());
 expect(screen.getByRole("link",{name:"Before"})).toBeVisible();
 expect(screen.queryByRole("button",{name:"Open image: Before"})).toBeNull();
});

it.each(["bare", "markdown"])("resolves a %s AO link to the nested mixed-case HTML page", async style => {
	const path = "nested/Bridge report.HTM";
	files = [file(path)];
	const url = href("nested/Bridge%20report.HTM");
	const open = vi.fn();
	render(view([message(style === "bare" ? url : `[Report](${url})`)], false, false, open));
	const link = await screen.findByRole("link");
	expect(link).toHaveAttribute("href", url);
	fireEvent.click(link);
	expect(open).toHaveBeenCalledWith(url);
	if (style === "bare") return;
	await waitFor(() => expect(bridge.renderUrl).toHaveBeenCalledWith("host", "owner", { artifactPath: path }));
	expect(document.querySelectorAll("iframe")).toHaveLength(1);
});

function retainedPage() {
	const artifact = { artifactId: "page.html", sessionId: "owner", projectId: "project", path: "page.html", version: 1, fingerprint: "sha" };
	const event = { kind: "activity", id: "kept", sequence: 1, revision: 0, activityKind: "system", status: "completed", summary: "Kept",
		detail: { event: "render", render: { id: "r1", title: "Kept page", height: 900, path: "/api/v1/sessions/owner/renders/r1", artifact } } } as ConversationItem;
	return { artifact, event };
}

it("opens a retained render at its pinned version and fingerprint", async () => {
	get.mockImplementation(async route => route.endsWith("/artifact-versions")
		? { data: { versions: [{ version: 1, fileFingerprint: "sha" }] } }
		: { data: { session: { id: "owner", projectId: "project", artifactFiles: files } } });
	vi.mocked(fetch).mockImplementation(async () => new Response("", { headers: { etag: '"sha"' } }));
	const { artifact, event } = retainedPage();
	render(view([event]));
	expect(await screen.findByTitle("Kept page")).toHaveStyle({ height: "900px" });
	expect(bridge.renderUrl).toHaveBeenCalledWith("host", "owner", expect.objectContaining({ artifactPath: artifact.path, savedVersion: 1, savedFingerprint: "sha" }));
	fireEvent.click(screen.getByRole("button", { name: "Open in Artifacts" }));
	expect(useUiStore.getState().workspaceFileOpenRequest).toMatchObject({ sessionId: "owner", hostId: "host",
		artifact: { artifactId: artifact.artifactId, projectId: "project", path: artifact.path, savedVersion: 1, savedFingerprint: "sha" } });
});

it("keeps expanded v1 mounted across live edits until pruning is confirmed", async () => {
	const saved = { data: { versions: [{ version: 1, fileFingerprint: "sha" }] } };
	const pending = Promise.withResolvers<typeof saved>();
	const versions = vi.fn().mockResolvedValueOnce(saved).mockReturnValueOnce(pending.promise).mockResolvedValue({ data: { versions: [] } });
	get.mockImplementation(async route => route.endsWith("/artifact-versions") ? versions()
		: { data: { session: { id: "owner", projectId: "project", artifactFiles: files } } });
	vi.mocked(fetch).mockImplementation(async () => new Response("", { headers: { etag: '"sha"' } }));
	files = [{ ...file("page.html"), sha256: "live-v2" }];
	render(view([retainedPage().event]));
	const frame = await screen.findByTitle("Kept page");
	const dialog = frame.closest("dialog")!;
	dialog.close = () => { dialog.open = false; };
	dialog.showModal = () => { dialog.open = true; };
	fireEvent.click(screen.getByRole("button", { name: "Expand preview" }));
	const refresh = async (sha256: string) => {
		files = [{ ...files[0], sha256 }];
		await act(async () => { await client.invalidateQueries({ queryKey: ["artifact-reference-owner"] }); });
	};
	await refresh("live-v3");
	await waitFor(() => expect(versions).toHaveBeenCalledTimes(2));
	expect(screen.getByRole("dialog", { name: "Kept page" })).toContainElement(frame);
	await act(async () => pending.resolve(saved));
	await waitFor(() => expect(client.isFetching()).toBe(0));
	expect(screen.getByRole("dialog", { name: "Kept page" })).toContainElement(frame);
	expect(bridge.renderUrl).toHaveBeenCalledTimes(1);

	await refresh("live-v4");
	await waitFor(() => expect(bridge.renderUrl).toHaveBeenCalledWith("host", "owner", { renderId: "r1" }));
	expect(frame).not.toBeInTheDocument();
});

it.each(["deleted", "pruned", "expired during load"])("uses the stored render when its retained page is %s", async reason => {
	files = reason === "deleted" ? [] : [file("page.html")];
	get.mockImplementation(async route => route.endsWith("/artifact-versions")
		? { data: { versions: reason === "pruned" ? [] : [{ version: 1, fileFingerprint: "sha" }] } }
		: { data: { session: { id: "owner", projectId: "project", artifactFiles: files } } });
	vi.mocked(fetch).mockImplementation(async () => new Response("", { status: 410 }));
	const { event } = retainedPage();
	render(view([event]));
	expect(await screen.findByTitle("Kept page")).toHaveStyle({ height: "900px" });
	expect(bridge.renderUrl).toHaveBeenCalledExactlyOnceWith("host", "owner", { renderId: "r1" });
});

it.each(["renamed", "replaced"])("offers View latest only for the verified ID after a pruned event is %s", async scenario => {
	files = [file("old.html")];
	if (scenario === "renamed") files.push({ ...file("new.html"), id: "original", previousPaths: ["old.html"] });
	get.mockImplementation(async route => route.endsWith("/artifact-versions")
		? { data: { versions: [] } } : { data: { session: { id: "owner", projectId: "project", artifactFiles: files } } });
	const artifact = { artifactId: "original", savedVersion: 1, fingerprint: "sha", name: "Evidence", path: "old.html", url: "/api/v1/sessions/owner/artifact-files/old.html" };
	const event = { kind: "activity", id: "proof", sequence: 1, revision: 0, activityKind: "system", status: "completed", summary: "Proof",
		detail: { event: "artifact", artifact } } as ConversationItem;
	render(view([event]));
	await screen.findByRole("button", { name: "Preview unavailable · Retry" });
	if (scenario === "renamed") {
		fireEvent.click(await screen.findByRole("button", { name: "View latest" }));
		expect(useUiStore.getState().workspaceFileOpenRequest).toMatchObject({ hostId: "host", sessionId: "owner", artifact: { projectId: "project", artifactId: "original", path: "new.html" } });
		expect(useUiStore.getState().workspaceFileOpenRequest?.artifact?.savedVersion).toBeUndefined();
	} else expect(screen.queryByRole("button", { name: "View latest" })).toBeNull();
	expect(bridge.renderUrl).not.toHaveBeenCalled();
});
