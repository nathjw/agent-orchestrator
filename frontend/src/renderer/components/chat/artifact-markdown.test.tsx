import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as hosts from "../../lib/host-clients";
import { ChatLinkProvider, ChatMarkdown } from "./ChatMarkdown";
import { ChatImageSourceProvider } from "./chat-image-source";
import { ChatImageViewerScope } from "./ChatImage";

const bridge = vi.hoisted(() => ({ connect: vi.fn(), disconnect: vi.fn(), previewUrl: vi.fn() }));
vi.mock("../../lib/bridge", async original => ({ ...await original<object>(), aoBridge: { remotes: bridge } }));
const get = vi.fn();
const open = vi.fn();
const href = (path: string) => `ao://sessions/project/child/artifacts/${encodeURIComponent(path)}`;
const file = (path: string) => ({ id: path, path, name: path, kind: "file", rawUrl: `http://daemon/${encodeURIComponent(path)}`, size: 1, updatedAt: "now" });
beforeEach(async () => {
	vi.stubGlobal("IntersectionObserver", class { constructor(private cb: IntersectionObserverCallback) {} observe(target: Element) { this.cb([{ isIntersecting: true, target } as IntersectionObserverEntry], this as unknown as IntersectionObserver); } disconnect() {} unobserve() {} });
	get.mockReset().mockResolvedValue({ data: { session: { id: "child", projectId: "project", isTerminated: true, taskParentId: "lead", artifactFiles: [file("diagram.svg"), file("plot #?.png"), file("page.html"), file("document.pdf"), file("movie.mp4")] } } });
	vi.spyOn(hosts, "clientForSessionHost").mockImplementation(() => ({ GET: get }) as never);
	bridge.connect.mockResolvedValue({ hostId: "host-a", base: "http://127.0.0.1:4000/capability", url: "http://fixture", label: "Fixture" });
	bridge.previewUrl.mockImplementation(async (_host, owner, raw) => `http://127.0.0.1:4000/capability/api/v1/sessions/${owner}/preview/files/${new URL(raw).pathname.slice(1)}?source=artifact`);
	await hosts.connectHost("http://fixture");
	open.mockReset();
});
afterEach(async () => { cleanup(); await hosts.disconnectHost("host-a"); vi.restoreAllMocks(); vi.unstubAllGlobals(); });
function view(text: string) {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
	return render(<QueryClientProvider client={client}><ChatLinkProvider sessionId="lead" sessionLinkHostId="host-a" remoteHost onSessionLinkOpen={open}>
		<ChatImageSourceProvider hostId="host-a" sessionId="lead" remoteHost assetBaseUrl="http://127.0.0.1:4000/capability"><ChatImageViewerScope><ChatMarkdown text={text} /></ChatImageViewerScope></ChatImageSourceProvider>
	</ChatLinkProvider></QueryClientProvider>);
}
it.each(["diagram.svg", "plot #?.png"])("resolves canonical %s images from the child and keeps ordinary hrefs canonical", async path => {
	const { container } = view(`![Caption](${href(path)})\n\n[Open artifact](${href(path)})`);
	const image = await screen.findByRole("img", { name: "Caption" });
	expect(image.getAttribute("src")).toContain("/sessions/child/preview/");
	expect(image).toHaveAttribute("crossorigin", "anonymous");
	expect(screen.getByRole("link", { name: "Open artifact" })).toHaveAttribute("href", href(path));
	expect([...container.querySelectorAll("a")].every(a => !a.href.includes("capability"))).toBe(true);
	fireEvent.click(screen.getByRole("button", { name: "Open image: Caption" }));
	expect(screen.getByRole("dialog", { name: "Caption" })).toBeInTheDocument();
	expect(get).toHaveBeenCalledOnce();
});
it.each(["page.html", "document.pdf", "movie.mp4"])("keeps a thumbnail linked to %s a document link", async path => {
	view(`[![Thumbnail](${href("diagram.svg")})](${href(path)})`);
	await screen.findByRole("img", { name: "Thumbnail" });
	fireEvent.click(screen.getByRole("link", { name: "Thumbnail" }));
	expect(open).toHaveBeenCalledWith(href(path));
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(screen.queryByRole("button", { name: "Open image: Thumbnail" })).toBeNull();
});
it("keeps readable canonical navigation when an image is missing or deleted", async () => {
	view(`![Missing chart](${href("missing.png")})`);
	await waitFor(() => expect(screen.getByRole("button", { name: "Retry image" })).toBeVisible());
	expect(screen.getByRole("link", { name: "Missing chart" })).toHaveAttribute("href", href("missing.png"));
});
it("routes staged images to the current attachment owner", async () => {
	view("![Attached](.ao/attachments/attachment-abc.png)");
	const image = await screen.findByRole("img", { name: "Attached" });
	expect(image.getAttribute("src")).toContain("/sessions/lead/preview/files/.ao/attachments/attachment-abc.png");
	expect(get).not.toHaveBeenCalled();
});
it("keeps raw HTML and fenced examples inert", async () => {
	const { container } = view(`<img src="${href("diagram.svg")}">\n\n\`\`\`md\n![Example](${href("diagram.svg")})\n\`\`\``);
	await act(async () => {});
	expect(container.querySelector("img,iframe")).toBeNull();
	expect(get).not.toHaveBeenCalled();
});
it("preserves external image URLs containing artifact directories", async () => {
	view("![External](https://example.com/artifacts/image.png)");
	expect(screen.getByRole("img", { name: "External" })).toHaveAttribute("src", "https://example.com/artifacts/image.png");
	expect(get).not.toHaveBeenCalled();
});
it("does not reinterpret invalid staged or arbitrary absolute paths as image reads", () => {
	const { container } = view("![Invalid](.ao/attachments/private.png) ![Absolute](/tmp/private.png)");
	expect(container.querySelector("img")).toBeNull();
	expect(get).not.toHaveBeenCalled();
});
it("opens the resolved owner from the image gallery", async () => {
	view(`![Caption](${href("diagram.svg")})`);
	await screen.findByRole("img", { name: "Caption" });
	fireEvent.click(screen.getByRole("button", { name: "Open image: Caption" }));
	fireEvent.click(screen.getByRole("button", { name: "Open in Artifacts tab" }));
	expect(open).toHaveBeenCalledWith(href("diagram.svg"));
	expect(screen.queryByRole("dialog")).toBeNull();
});

it.each(["docs/artifacts/chart.png", "./artifacts/chart.png"])("retains the confined workspace fallback for unlisted %s", path => {
	view(`![Workspace chart](${path})`);
	const image = screen.getByRole("img", { name: "Workspace chart" });
	const url = new URL(image.getAttribute("src")!);
	expect(url.pathname).toBe("/capability/api/v1/sessions/lead/workspace/file/blob");
	expect(url.searchParams.get("path")).toBe(path.replace(/^\.\//, ""));
	expect(get).not.toHaveBeenCalled();
});
it.each(["/tmp/artifacts/unknown/chart.png", "file:///tmp/artifacts/unknown/chart.png", "ao://sessions/project/child/artifacts/../chart.png"])("keeps unmatched absolute or scheme-qualified references inert: %s", path => {
	const { container } = view(`![Untrusted](${path})`);
	expect(container.querySelector("img")).toBeNull();
});
