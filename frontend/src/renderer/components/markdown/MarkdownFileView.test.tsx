import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { aoBridge } from "../../lib/bridge";
import { renderMermaidDiagram } from "../../lib/mermaid-diagram";
import { TooltipProvider } from "../ui/tooltip";
import { SessionFilesPopOut } from "../SessionFilesPopOut";
import { MarkdownFileView } from "./MarkdownFileView";

const { baseUrlForHostMock } = vi.hoisted(() => ({ baseUrlForHostMock: vi.fn((_hostId: string): string | undefined => undefined) }));
vi.mock("../../lib/host-clients", () => ({ baseUrlForHost: baseUrlForHostMock }));
vi.mock("../../lib/api-client", () => ({
	getApiBaseUrl: () => "http://127.0.0.1:4567",
}));

// Same boundary as chat: mermaid needs layout APIs jsdom lacks, so stub the
// engine and assert the preview routes the fence to the diagram.
vi.mock("../../lib/mermaid-diagram", () => ({
	isRenderableDiagram: (code: string) => code.trim().length > 0 && code.length <= 20_000,
	renderMermaidDiagram: vi.fn(async () => '<svg xmlns="http://www.w3.org/2000/svg"><g>diagram</g></svg>'),
}));

beforeEach(() => {
	vi.mocked(renderMermaidDiagram).mockClear();
});

afterEach(() => {
	vi.restoreAllMocks();
});

function view(content: string, filePath = "docs/README.md", truncated = false) {
	return (
		<TooltipProvider>
			<MarkdownFileView
				content={content}
				filePath={filePath}
				sessionId="sess-1"
				truncated={truncated}
				version={7}
			/>
		</TooltipProvider>
	);
}

describe("MarkdownFileView", () => {
	it("omits opening frontmatter in both document and thumbnail views", () => {
		const content = "---\ntitle: Internal metadata\n---\n# Field guide\n\nReadable body.";
		const { container, rerender } = render(view(content));
		expect(container.querySelector(".markdown-body h1")).toHaveTextContent("Field guide");
		expect(container).not.toHaveTextContent("Internal metadata");
		rerender(<MarkdownFileView content={content} filePath="guide.md" presentation="thumbnail" sessionId="sess-1" truncated={false} version={7} />);
		expect(container.querySelector(".markdown-body h1")).toHaveTextContent("Field guide");
		expect(container).not.toHaveTextContent("Internal metadata");
	});

	it("keeps thumbnail formatting, images, and diagrams without nested controls", async () => {
		const content = "# Overview\n\n[Docs](https://example.com)\n\n> [!NOTE]\n> Read this.\n\n![Chart](./chart.png)\n\n```ts\nconst ready = true;\n```\n\n```mermaid\nflowchart TD\n A --> B\n```";
		const { container } = render(<MarkdownFileView artifact={{ origin: "http://artifact.localhost" }} content={content} filePath="reports/guide.md" presentation="thumbnail" sessionId="sess-1" truncated={false} version={7} />);
		expect(container.querySelector(".markdown-body h1")).toHaveTextContent("Overview");
		expect(container.querySelector(".markdown-alert-note")).toHaveTextContent("Read this.");
		expect(container.querySelector("img")).toHaveAttribute("src", "http://artifact.localhost/reports/chart.png");
		expect(container.querySelector("pre.markdown-code")).toHaveTextContent("const ready = true;");
		expect(await screen.findByTestId("mermaid-diagram")).toBeInTheDocument();
		expect(container.querySelector("button, a")).toBeNull();
		expect(container.querySelector("[inert]")).not.toBeNull();
	});

	it("renders GFM, GitHub alerts, and highlighted fenced code", async () => {
		const { container } = render(
			view(
				"| Item | Done |\n| --- | --- |\n| Tests | ✅ |\n\n> [!NOTE]\n> Read this.\n\n```ts\nconst ready = true;\n```",
			),
		);

		expect(screen.getByRole("table")).toBeInTheDocument();
		expect(screen.getByText("Read this.").closest(".markdown-alert")).toHaveClass("markdown-alert-note");
		expect(container.querySelector("pre.markdown-code")).toHaveTextContent("const ready = true;");
		await waitFor(() =>
			expect(container.querySelector(".markdown-code .hljs-keyword")).toHaveTextContent("const"),
		);
	});

	it("copies each fenced code block's source from its copy button", async () => {
		const writeText = vi.spyOn(aoBridge.clipboard, "writeText").mockResolvedValue(undefined);
		render(view("```ts\nconst ready = true;\n```\n\n```\nplain text\n```"));

		const buttons = screen.getAllByRole("button", { name: "Copy code" });
		expect(buttons).toHaveLength(2);
		expect(buttons[0]).toHaveTextContent("");
		fireEvent.click(buttons[1]!);

		await waitFor(() => expect(writeText).toHaveBeenCalledWith("plain text"));
		expect(await screen.findByRole("button", { name: "Copied" })).toBeInTheDocument();
	});

	it("resolves relative images through the workspace blob route without double encoding", () => {
		render(view("![Flow diagram](./assets/flow%20chart.png)", "docs/README.md"));

		expect(screen.getByRole("img", { name: "Flow diagram" })).toHaveAttribute("crossorigin", "anonymous");
		const src = screen.getByRole("img", { name: "Flow diagram" }).getAttribute("src");
		const url = new URL(src!);
		expect(url.searchParams.get("path")).toBe("docs/assets/flow chart.png");
		expect(url.searchParams.get("side")).toBe("after");
	});

	it("uses the selected host for relative images and does not fall back when offline", () => {
		baseUrlForHostMock.mockReturnValue("http://127.0.0.1:4000/token-a");
		const { rerender } = render(<MarkdownFileView content="![Flow](./flow.png)" filePath="docs/README.md" hostId="host-a" sessionId="same-id" truncated={false} version={7} />);
		expect(screen.getByRole("img", { name: "Flow" })).toHaveAttribute("src", expect.stringContaining("http://127.0.0.1:4000/token-a/api/v1/sessions/same-id/"));
		baseUrlForHostMock.mockReturnValue(undefined);
		rerender(<MarkdownFileView content="![Flow](./flow.png)" filePath="docs/README.md" hostId="offline" sessionId="same-id" truncated={false} version={7} />);
		expect(screen.queryByRole("img", { name: "Flow" })).not.toBeInTheDocument();
	});

	it("opens embedded artifact images at their resolved URL and closes with Escape or the close button", async () => {
		const user = userEvent.setup();
		render(<MarkdownFileView artifact={{ origin: "http://artifact.localhost" }} content="![Chart](./chart.png)" filePath="reports/guide.md" sessionId="sess-1" truncated={false} version={7} />);
		const opener = screen.getByRole("button", { name: "Open image: Chart" });
		await user.click(opener);
		let dialog = screen.getByRole("dialog", { name: "Chart" });
		expect(within(dialog).getByRole("img", { name: "Chart" })).toHaveAttribute("src", "http://artifact.localhost/reports/chart.png");
		await user.keyboard("{Escape}");
		expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
		opener.focus();
		await user.keyboard("{Enter}");
		dialog = screen.getByRole("dialog", { name: "Chart" });
		await user.click(within(dialog).getByRole("button", { name: "Close" }));
		expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
	});

	it.each([
		"![Chart](./chart.png)",
		"**![Chart](./chart.png)**",
		"*![Chart](./chart.png)*",
		"***![Chart](./chart.png)***",
	])("zooms linked images without nesting controls or opening their external link: %s", async (image) => {
		const openExternal = vi.spyOn(aoBridge.app, "openExternal").mockResolvedValue(undefined);
		const { container } = render(view(`[${image}](https://example.com/full.png)`));
		expect(container.querySelector("a button")).toBeNull();
		await userEvent.click(screen.getByRole("button", { name: "Open image: Chart" }));
		expect(screen.getByRole("dialog", { name: "Chart" })).toBeVisible();
		expect(openExternal).not.toHaveBeenCalled();
	});

	it("closes only the image when Escape is pressed inside a maximized Files preview", async () => {
		const onClose = vi.fn();
		render(<SessionFilesPopOut onClose={onClose}>{() => view("![Chart](./chart.png)")}</SessionFilesPopOut>);
		await userEvent.click(screen.getByRole("button", { name: "Open image: Chart" }));
		expect(screen.getByRole("dialog", { name: "Chart" })).toBeVisible();
		await userEvent.keyboard("{Escape}");
		expect(screen.queryByRole("dialog", { name: "Chart" })).not.toBeInTheDocument();
		expect(screen.getByRole("dialog", { name: "Maximize" })).toBeVisible();
		expect(onClose).not.toHaveBeenCalled();
	});

	it("keeps failed images as alt text without an image-opening control", () => {
		render(view("![Missing](./missing.png)"));
		fireEvent.error(screen.getByRole("img", { name: "Missing" }));
		expect(screen.getByText("Missing")).toBeVisible();
		expect(screen.queryByRole("button", { name: "Open image: Missing" })).not.toBeInTheDocument();
	});

	it("keeps relative file links inert and escapes raw HTML", () => {
		render(view('[Other file](./OTHER.md) before <img src=x onerror="alert(1)"> after'));

		expect(screen.queryByRole("link", { name: "Other file" })).not.toBeInTheDocument();
		expect(screen.getByText("Other file").tagName).toBe("SPAN");
		expect(document.querySelector("img")).toBeNull();
		expect(document.body.textContent).toContain("onerror");
	});

	it("keeps untrusted artifact citations and images inert until a safe link is selected", () => {
		const open = vi.spyOn(aoBridge.app, "openExternal").mockResolvedValue(undefined);
		const content = "[Study](https://example.org/paper) [Bad](javascript:alert) [Hidden](https://user@example.org/) ![Tracking](https://example.org/pixel)";
		const { container } = render(<MarkdownFileView artifact={{ origin: "http://artifact.localhost" }} content={content} filePath="report.md" sessionId="test" truncated={false} version={1} />);
		expect(container.querySelector("img")).toBeNull();
		expect(screen.getAllByRole("link")).toHaveLength(1);
		expect(open).not.toHaveBeenCalled();
		fireEvent.click(screen.getByRole("link", { name: "Study" }));
		expect(open).toHaveBeenCalledWith("https://example.org/paper");
	});

	it("opens external links in the system browser", () => {
		const openExternal = vi.spyOn(aoBridge.app, "openExternal").mockResolvedValue(undefined);
		render(view("[Orchestrator docs](https://example.com/docs)"));

		fireEvent.click(screen.getByRole("link", { name: "Orchestrator docs" }));

		expect(openExternal).toHaveBeenCalledWith("https://example.com/docs");
	});

	it("renders a mermaid fence as a diagram rather than source text", async () => {
		render(view("```mermaid\nflowchart TD\n    A --> B\n```"));

		expect(await screen.findByTestId("mermaid-diagram")).toBeInTheDocument();
		expect(vi.mocked(renderMermaidDiagram)).toHaveBeenCalledWith(
			"flowchart TD\n    A --> B",
			expect.stringMatching(/light|dark/),
		);
	});

	it("warns when the daemon returned only a prefix of the file", () => {
		render(view("# Partial guide", "docs/README.md", true));

		expect(screen.getByText("Rendered preview truncated.")).toBeInTheDocument();
	});

	it("scrolls the clicked heading when multiple previews contain the same slug", () => {
		const writeText = vi.spyOn(aoBridge.clipboard, "writeText").mockResolvedValue(undefined);
		const { container } = render(
			<>
				{view("# Repeat", "docs/one.md")}
				{view("# Repeat", "docs/two.md")}
			</>,
		);
		const headings = screen.getAllByRole("heading", { name: "Repeat" });
		const firstScroll = vi.fn();
		const secondScroll = vi.fn();
		Object.defineProperty(headings[0], "scrollIntoView", { configurable: true, value: firstScroll });
		Object.defineProperty(headings[1], "scrollIntoView", { configurable: true, value: secondScroll });
		const anchors = container.querySelectorAll<HTMLAnchorElement>("a.anchor");

		fireEvent.click(anchors[1]!);

		expect(firstScroll).not.toHaveBeenCalled();
		expect(secondScroll).toHaveBeenCalledWith({ behavior: "smooth", block: "start" });
		expect(writeText).not.toHaveBeenCalled();
		expect(anchors[1]).not.toHaveAttribute("node");
	});
});

describe("Markdown source selections", () => {
	it("anchors repeated phrases to their original occurrence after frontmatter", async () => {
		const { captureMarkdownSelection } = await import("../../lib/markdown-selection");
		const source = "---\r\ntitle: Plan\r\n---\r\n# First\r\n\r\nKeep this phrase.\r\n\r\n# Second\r\n\r\nKeep this phrase.\r\n";
		const { container } = render(view(source));
		const body = container.querySelector<HTMLElement>(".markdown-body")!;
		const paragraphs = body.querySelectorAll("p");
		const node = paragraphs[1].firstChild!;
		const range = document.createRange(); range.setStart(node, 5); range.setEnd(node, 9);
		const selected = captureMarkdownSelection(body, range, source, "plan.md");
		expect(selected.markdown).toMatchObject({ text: "this", rawText: "this", start: source.lastIndexOf("this"), end: source.lastIndexOf("this") + 4, captureMode: "exact" });
		expect(selected.line).toBe(10);
		expect(selected.markdown?.prefix).toContain("# Second");
		expect(selected.lines[0].text).toBe("Keep this phrase.");
	});
	it("captures Markdown syntax across formatted text and decodes entities", async () => {
		const { captureMarkdownSelection } = await import("../../lib/markdown-selection");
		const source = "# Plan\n\nUse **bold &amp; clear** words.";
		const { container } = render(view(source));
		const body = container.querySelector<HTMLElement>(".markdown-body")!;
		const range = document.createRange(); range.selectNodeContents(body.querySelector("p")!);
		const selected = captureMarkdownSelection(body, range, source, "plan.md");
		expect(selected.markdown?.text).toBe("Use bold & clear words.");
		expect(selected.markdown?.rawText).toBe("Use **bold &amp; clear** words.");
		expect(selected.markdown?.start).toBe(source.indexOf("Use"));
	});
	it("bounds transformed fenced code to its block in a long document", async () => {
		const { captureMarkdownSelection } = await import("../../lib/markdown-selection");
		const source = "Intro\n\n".repeat(5000) + "```ts\nconst value = 1;\n```\n\nAfter";
		const { container } = render(view(source));
		const body = container.querySelector<HTMLElement>(".markdown-body")!;
		const range = document.createRange(); range.selectNodeContents(body.querySelector("pre")!);
		const selected = captureMarkdownSelection(body, range, source, "plan.md");
		expect(selected.markdown?.captureMode).toBe("block");
		expect(selected.markdown?.rawText).toBe("```ts\nconst value = 1;\n```");
		expect(selected.markdown?.start).toBe(source.indexOf("```"));
	});
});


it.each(["next-block-start", "between-blocks", "previous-block-end"])("keeps Markdown %s endpoints bounded to selected source", async boundary => {
	const { captureMarkdownSelection } = await import("../../lib/markdown-selection");
	const source = "First paragraph.\n\nSecond paragraph.\n\n" + "Unrelated remaining text.\n\n".repeat(1500);
	const { container } = render(view(source));
	const body = container.querySelector<HTMLElement>(".markdown-body")!;
	const [first, second] = body.querySelectorAll("p");
	const range = document.createRange();
	let expected: string;
	if (boundary === "next-block-start") {
		range.setStart(first.firstChild!, 6); range.setEnd(second, 0);
		expected = "paragraph.";
	} else {
		if (boundary === "between-blocks") range.setStart(first.nextSibling!, 0);
		else range.setStart(first, first.childNodes.length);
		range.setEnd(second.firstChild!, 6);
		expected = "Second";
	}
	const captured = captureMarkdownSelection(body, range, source, "plan.md");
	expect(captured.markdown).toMatchObject({ text: expected, rawText: expected, start: source.indexOf(expected), end: source.indexOf(expected) + expected.length, captureMode: "exact" });
});
