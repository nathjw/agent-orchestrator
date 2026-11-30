import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { TurnArtifacts } from "../../renderer/components/chat/ChatTimelineItems";
import type { SessionArtifact } from "../../renderer/types/workspace";
import { useState } from "react";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ChatImage, ChatImageLinkScope, ChatImageViewerScope } from "../../renderer/components/chat/ChatImage";
import { ChatImageSourceProvider } from "../../renderer/components/chat/chat-image-source";
import { ChatLinkProvider, ChatMarkdown } from "../../renderer/components/chat/ChatMarkdown";
import { ConversationContentItems } from "../../renderer/components/chat/ConversationContentItems";
import { Dialog, DialogContent, DialogTitle } from "../../renderer/components/ui/dialog";

vi.mock("../../renderer/components/ArtifactThumbnail", () => ({ ArtifactThumbnail: () => <span>Thumbnail</span> }));

beforeEach(() => vi.stubEnv("VITE_AO_THIN_CLIENT", "1"));
afterEach(() => { cleanup(); vi.unstubAllEnvs(); });

const image = (name: string) => <ChatImage src={`data:image/png;base64,${name}`} alt={name} />;

it("maximizes a single image, closes with X or Escape, and restores the thumbnail focus", async () => {
	const user = userEvent.setup();
	render(<ChatImageViewerScope>{image("first")}</ChatImageViewerScope>);
	const thumbnail = screen.getByRole("button", { name: "Open image: first" });
	await user.click(thumbnail);
	const dialog = screen.getByRole("dialog", { name: "first" });
	expect(dialog).toHaveClass("h-svh", "w-screen", "max-w-none");
	expect(within(dialog).getByRole("img")).toHaveClass("size-full", "object-contain");
	expect(within(dialog).queryByRole("button", { name: "Next image" })).toBeNull();
	await user.click(within(dialog).getByRole("button", { name: "Close" }));
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(thumbnail).toHaveFocus();
	await user.keyboard("{Enter}");
	expect(screen.getByRole("dialog")).toBeInTheDocument();
	await user.keyboard("{Escape}");
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(thumbnail).toHaveFocus();
});

it("navigates across messages and attached images with arrows and buttons, stopping at each end", async () => {
	const user = userEvent.setup();
	render(<ChatImageViewerScope>
		<ChatMarkdown text="![first](https://example.test/first.png)" />
		<ConversationContentItems content={[{ type: "image", mimeType: "image/png", data: "second" }]} ariaLabel="Attachments" imageLabel="Image" imageAlt={() => "second"} />
		<ChatMarkdown text="![third](https://example.test/third.png)" />
	</ChatImageViewerScope>);
	await user.click(screen.getByRole("button", { name: "Open image: second" }));
	expect(screen.getByRole("dialog", { name: "second" })).toHaveTextContent("2 / 3");
	await user.keyboard("{ArrowRight}");
	let dialog = screen.getByRole("dialog", { name: "third" });
	expect(within(dialog).getByRole("img")).toHaveAttribute("src", "https://example.test/third.png");
	expect(within(dialog).getByRole("button", { name: "Next image" })).toBeDisabled();
	await user.keyboard("{ArrowRight}");
	expect(dialog).toHaveTextContent("3 / 3");
	await user.click(within(dialog).getByRole("button", { name: "Previous image" }));
	await user.keyboard("{ArrowLeft}");
	dialog = screen.getByRole("dialog", { name: "first" });
	expect(within(dialog).getByRole("button", { name: "Previous image" })).toBeDisabled();
	await user.keyboard("{ArrowLeft}");
	expect(dialog).toHaveTextContent("1 / 3");
	await user.click(within(dialog).getByRole("button", { name: "Next image" }));
	expect(screen.getByRole("dialog", { name: "second" })).toBeInTheDocument();
});

it("uses transcript order after earlier history is inserted and omits removed images", async () => {
	const user = userEvent.setup();
	const view = (names: string[]) => <ChatImageViewerScope>{names.map((name) => <div key={name}>{image(name)}</div>)}</ChatImageViewerScope>;
	const mounted = render(view(["second", "removed"]));
	mounted.rerender(view(["first", "second", "third"]));
	await user.click(screen.getByRole("button", { name: "Open image: second" }));
	expect(screen.getByRole("dialog")).toHaveTextContent("2 / 3");
	await user.keyboard("{ArrowLeft}");
	expect(screen.getByRole("dialog", { name: "first" })).toBeInTheDocument();
});

it("keeps independent chats and images outside the transcript out of the gallery", async () => {
	const user = userEvent.setup();
	render(<>
		<ChatImageViewerScope>{image("first")}{image("second")}</ChatImageViewerScope>
		<ChatImageViewerScope>{image("other chat")}</ChatImageViewerScope>
		{image("draft")}
	</>);
	await user.click(screen.getByRole("button", { name: "Open image: first" }));
	expect(screen.getByRole("dialog")).toHaveTextContent("1 / 2");
	await user.keyboard("{ArrowRight}{ArrowRight}");
	expect(screen.getByRole("dialog", { name: "second" })).toBeInTheDocument();
});

it("closes the viewer when the session scope changes", async () => {
	const user = userEvent.setup();
	const mounted = render(<ChatImageViewerScope key="one">{image("first")}</ChatImageViewerScope>);
	await user.click(screen.getByRole("button", { name: "Open image: first" }));
	mounted.rerender(<ChatImageViewerScope key="two">{image("second")}</ChatImageViewerScope>);
	expect(screen.queryByRole("dialog")).toBeNull();
	await user.click(screen.getByRole("button", { name: "Open image: second" }));
	expect(screen.getByRole("dialog", { name: "second" })).not.toHaveTextContent("/ 2");
});

it("excludes broken thumbnails and linked images", async () => {
	const user = userEvent.setup();
	render(<ChatImageViewerScope>{image("first")}{image("broken")}<ChatImageLinkScope>{image("link")}</ChatImageLinkScope>{image("last")}</ChatImageViewerScope>);
	fireEvent.error(screen.getByRole("img", { name: "broken" }));
	await user.click(screen.getByRole("button", { name: "Open image: first" }));
	expect(screen.getByRole("dialog")).toHaveTextContent("1 / 2");
	await user.keyboard("{ArrowRight}");
	expect(screen.getByRole("dialog", { name: "last" })).toBeInTheDocument();
});

it("keeps the same host-scoped resolved URLs when navigating", async () => {
	const user = userEvent.setup();
	render(<ChatImageSourceProvider sessionId="session" remoteHost assetBaseUrl="http://127.0.0.1:4000/host-token"><ChatImageViewerScope>
		<ChatMarkdown text="![first](first.png) ![second](second.png)" />
	</ChatImageViewerScope></ChatImageSourceProvider>);
	const secondUrl = screen.getByRole("img", { name: "second" }).getAttribute("src");
	await user.click(screen.getByRole("button", { name: "Open image: first" }));
	await user.keyboard("{ArrowRight}");
	expect(within(screen.getByRole("dialog")).getByRole("img")).toHaveAttribute("src", secondUrl);
	expect(secondUrl).toMatch(/^http:\/\/127\.0\.0\.1:4000\/host-token\//);
});

it("shows a failed full-size image without trapping gallery navigation", async () => {
	const user = userEvent.setup();
	render(<ChatImageViewerScope>{image("first")}{image("second")}</ChatImageViewerScope>);
	await user.click(screen.getByRole("button", { name: "Open image: first" }));
	fireEvent.error(within(screen.getByRole("dialog")).getByRole("img"));
	expect(screen.getByRole("status")).toHaveTextContent("Image preview could not be loaded.");
	await user.keyboard("{ArrowRight}");
	expect(within(screen.getByRole("dialog", { name: "second" })).getByRole("img")).toBeInTheDocument();
});

it("does not send viewer keys into the conversation or close an underlying dialog", async () => {
	const user = userEvent.setup();
	const keys = vi.fn();
	function Outer() {
		const [open, setOpen] = useState(true);
		return <Dialog open={open} onOpenChange={setOpen}><DialogContent aria-describedby={undefined}><DialogTitle>Outer</DialogTitle><div onKeyDown={keys}><ChatImageViewerScope>{image("first")}{image("second")}</ChatImageViewerScope></div></DialogContent></Dialog>;
	}
	render(<Outer />);
	await user.click(screen.getByRole("button", { name: "Open image: first" }));
	await user.keyboard("{ArrowRight}{Escape}");
	expect(keys).not.toHaveBeenCalled();
	expect(screen.getByRole("dialog", { name: "Outer" })).toBeInTheDocument();
});

it("keeps upstream's compact dialog outside the thin client", async () => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "0");
	const user = userEvent.setup();
	render(<ChatImageViewerScope>{image("first")}{image("second")}</ChatImageViewerScope>);
	await user.click(screen.getByRole("button", { name: "Open image: first" }));
	expect(screen.getByRole("dialog")).not.toHaveClass("h-svh");
	expect(screen.queryByRole("button", { name: "Next image" })).toBeNull();
});


it("opens turn artifact images directly and navigates with prose and attachments in transcript order", async () => {
	const user = userEvent.setup();
	const onOpenArtifact = vi.fn();
	const artifact = (path: string): SessionArtifact => ({ kind: "file", path, name: path, rawUrl: `http://127.0.0.1:4000/host-a/${path}`, size: 12, updatedAt: "2026-11-30T00:00:00Z" });
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	render(<QueryClientProvider client={client}><ChatImageViewerScope>
		<ChatMarkdown text="![first](https://example.test/first.png)" />
		<TurnArtifacts sessionId="session" artifacts={["chart.png", "notes.txt", "drawing.svg"].map((path) => ({ artifact: artifact(path), status: "added" }))} onOpenArtifact={onOpenArtifact} />
		<ConversationContentItems content={[{ type: "image", mimeType: "image/png", data: "last" }]} ariaLabel="Attachments" imageLabel="Image" imageAlt={() => "last"} />
	</ChatImageViewerScope></QueryClientProvider>);
	const opener = screen.getByRole("button", { name: /Open chart.png/ });
	await user.click(opener);
	expect(onOpenArtifact).not.toHaveBeenCalled();
	expect(screen.getByRole("dialog", { name: "chart.png" })).toHaveClass("h-svh", "w-screen");
	expect(screen.getByRole("dialog")).toHaveTextContent("2 / 4");
	await user.keyboard("{ArrowLeft}");
	expect(screen.getByRole("dialog", { name: "first" })).toBeInTheDocument();
	await user.keyboard("{ArrowRight}{ArrowRight}");
	expect(within(screen.getByRole("dialog", { name: "drawing.svg" })).getByRole("img")).toHaveAttribute("src", "http://127.0.0.1:4000/host-a/drawing.svg");
	await user.keyboard("{ArrowRight}{Escape}");
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(opener).toHaveFocus();
	await user.click(screen.getByRole("button", { name: /Open notes.txt/ }));
	expect(onOpenArtifact).toHaveBeenCalledWith({ path: "notes.txt" });
});

it("opens an image linked to an artifact in the gallery instead of navigating to the inspector", async () => {
	const user = userEvent.setup();
	render(<ChatImageViewerScope><ChatMarkdown text="[![chart](https://example.test/chart.png)](ao://sessions/project/session/artifacts/chart.png)" />{image("next")}</ChatImageViewerScope>);
	await user.click(screen.getByRole("button", { name: "Open image: chart" }));
	expect(screen.getByRole("dialog", { name: "chart" })).toHaveTextContent("1 / 2");
	await user.keyboard("{ArrowRight}");
	expect(screen.getByRole("dialog", { name: "next" })).toBeInTheDocument();
});


it.each(["report.pdf", "report.html", "recording.mp4"])("keeps a thumbnail linked to %s navigable as an artifact", async (path) => {
	const user = userEvent.setup();
	const open = vi.fn();
	const href = `ao://sessions/project/session/artifacts/${path}`;
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	render(<QueryClientProvider client={client}><ChatLinkProvider onSessionLinkOpen={open}><ChatImageViewerScope>
		<ChatMarkdown text={`[![Report](https://example.test/preview.png)](${href})`} />
	</ChatImageViewerScope></ChatLinkProvider></QueryClientProvider>);
	await user.click(screen.getByRole("link", { name: "Report" }));
	expect(open).toHaveBeenCalledWith(href);
	expect(screen.queryByRole("dialog")).toBeNull();
});
