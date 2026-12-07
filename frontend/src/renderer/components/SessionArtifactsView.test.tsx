import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { aoBridge } from "../lib/bridge";
import * as hostClients from "../lib/host-clients";
import { isMacPlatform } from "../lib/platform";
import { ArtifactInspectorStateProvider } from "../lib/artifact-inspector-state";
import { BackNavigationContext } from "../lib/back-navigation";

// The zoom chord is Cmd on macOS and Ctrl elsewhere, never both, as in the app menu.
const primaryModifier = () => (isMacPlatform() ? { metaKey: true } : { ctrlKey: true });
import type { SessionArtifact, WorkspaceSession } from "../types/workspace";
import { ArtifactActionsMenu } from "./ArtifactActionsMenu";
import { SessionArtifactsView } from "./SessionArtifactsView";
import { TooltipProvider } from "./ui/tooltip";

const { deleteArtifactMock, openPreviewMock, } = vi.hoisted(() => ({
	deleteArtifactMock: vi.fn(),
	openPreviewMock: vi.fn(),
}));

vi.mock("../hooks/useSessionWorkspaceFiles", () => ({
	deleteSessionArtifactFile: deleteArtifactMock,
	sessionArtifactFileQueryOptions: (sessionId: string, path: string) => ({
		queryKey: ["artifact-file", sessionId, path],
		queryFn: async () => (/\.(png|zip)$/.test(path) ? { binary: true, content: "" } : { content: `contents of ${path}`, editable: true, fileFingerprint: "fingerprint" }),
	}),
}));
const { hostServesMediaVersionsMock } = vi.hoisted(() => ({ hostServesMediaVersionsMock: vi.fn(() => false) }));
vi.mock("../hooks/useArtifactVersions", async (importOriginal) => ({
	...(await importOriginal<typeof import("../hooks/useArtifactVersions")>()),
	useHostServesMediaVersions: hostServesMediaVersionsMock,
}));
vi.mock("./ArtifactFileView", () => ({
	ArtifactFileView: ({ feedbackRequestKey, initialEditing, onEditingChange, path, rawUrl, readOnly }: { feedbackRequestKey?: number; initialEditing?: boolean; onEditingChange?: (editing: boolean) => void; path: string; rawUrl?: string; readOnly?: boolean; }) => (
		<div data-editing={initialEditing ? "true" : "false"} data-feedback-key={feedbackRequestKey ?? ""} data-raw-url={rawUrl ?? ""} data-read-only={readOnly ? "true" : "false"} data-testid="artifact-view">
			{`viewer:${path}`}
			<button type="button" onClick={() => onEditingChange?.(true)}>start editing</button>
			<button type="button" onClick={() => onEditingChange?.(false)}>stop editing</button>
		</div>
	),
}));




const artifacts: SessionArtifact[] = [
	{ kind: "markdown", name: "notes.md", path: "notes.md", size: 12, updatedAt: "2026-09-22T00:00:00Z", registered: true },
	{ kind: "html", name: "report.html", path: "report.html", previewUrl: "http://artifact.localhost/report.html", inlineUrl: "http://ao-inline-artifact.sess-1.localhost/report.html", size: 20, updatedAt: "2026-09-23T00:00:00Z", registered: true },
	{ kind: "file", name: "plan.md", path: "reports/plan.md", size: 20, updatedAt: "2026-09-21T00:00:00Z", registered: true },
];

function session(artifactFiles: SessionArtifact[] = artifacts): WorkspaceSession {
	return { id: "sess-1", artifactFiles } as WorkspaceSession;
}

function renderView(ui: ReactNode) {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	const wrap = (node: ReactNode) => (
		<QueryClientProvider client={client}>
			<TooltipProvider>{node}</TooltipProvider>
		</QueryClientProvider>
	);
	const view = render(wrap(ui));
	return { ...view, rerender: (next: ReactNode) => view.rerender(wrap(next)) };
}


beforeEach(() => {
	vi.stubGlobal("IntersectionObserver", class {
		constructor(private callback: (entries: { isIntersecting: boolean }[]) => void) {}
		observe() { this.callback([{ isIntersecting: true }]); }
		disconnect() {}
	});
});
afterEach(() => { vi.unstubAllGlobals(); vi.unstubAllEnvs(); });

describe("SessionArtifactsView", () => {
	beforeEach(() => {
		openPreviewMock.mockReset();
		deleteArtifactMock.mockReset().mockResolvedValue(undefined);
	});

	it("uses one supplied breadcrumb for both the overview and a file, keeping the file menu", async () => {
		renderView(<SessionArtifactsView session={session()} renderBreadcrumb={(file) => <nav aria-label="Artifact breadcrumbs"><button>All artifacts</button><button>Worker</button>{file}</nav>} />);
		expect(screen.getByRole("navigation", { name: "Artifact breadcrumbs" })).toHaveTextContent("All artifactsWorker");
		await userEvent.click(screen.getByRole("button", { name: /^notes\.md/ }));
		const breadcrumb = screen.getByRole("navigation", { name: "Artifact breadcrumbs" });
		expect(within(breadcrumb).getByRole("button", { name: "notes.md" })).toBeInTheDocument();
		expect(screen.getAllByRole("navigation", { name: "Artifact breadcrumbs" })).toHaveLength(1);
	});



	it("lists only the registered files, and still opens another file by its link", () => {
		const files: SessionArtifact[] = [
			{ kind: "html", name: "brand.html", path: "brand.html", size: 20, updatedAt: "2026-09-23T00:00:00Z", registered: true },
			{ kind: "markdown", name: "draft.md", path: "draft.md", size: 12, updatedAt: "2026-09-24T00:00:00Z" },
			{ kind: "file", name: "a.png", path: "assets/a.png", size: 20, updatedAt: "2026-09-25T00:00:00Z" },
		];
		const { unmount } = renderView(<SessionArtifactsView session={session(files)} />);
		expect(within(screen.getByRole("list")).getAllByRole("listitem")).toHaveLength(1);
		expect(screen.getByRole("button", { name: /^brand\.html/ })).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: /^draft\.md/ })).not.toBeInTheDocument();
		unmount();

		renderView(<SessionArtifactsView request={{ key: 1, path: "assets/a.png" }} session={session(files)} />);
		expect(screen.queryByText("No artifacts")).not.toBeInTheDocument();
		expect(screen.queryByRole("list")).not.toBeInTheDocument();
	});

	it("keeps a renamed file open, and opens it by a link from before the rename", () => {
		const before: SessionArtifact[] = [
			{ id: "art-1", kind: "markdown", name: "draft.md", path: "draft.md", size: 12, updatedAt: "2026-09-24T00:00:00Z", registered: true },
		];
		const after: SessionArtifact[] = [
			{ id: "art-1", kind: "markdown", name: "summary.md", path: "final/summary.md", size: 12, updatedAt: "2026-09-24T00:00:00Z", registered: true, previousPaths: ["draft.md"] },
		];
		const view = renderView(<SessionArtifactsView request={{ key: 1, path: "draft.md" }} session={session(before)} />);
		expect(screen.getByRole("button", { name: "draft.md" })).toBeInTheDocument();
		view.rerender(<SessionArtifactsView request={{ key: 1, path: "draft.md" }} session={session(after)} />);
		expect(screen.getByRole("button", { name: "summary.md" })).toBeInTheDocument();
		view.unmount();

		renderView(<SessionArtifactsView request={{ key: 2, path: "draft.md" }} session={session(after)} />);
		expect(screen.getByRole("button", { name: "summary.md" })).toBeInTheDocument();
	});

	it("falls back to the root files when nothing is registered", () => {
		const files: SessionArtifact[] = [
			{ kind: "html", name: "brand.html", path: "brand.html", size: 20, updatedAt: "2026-09-23T00:00:00Z" },
			{ kind: "file", name: "a.png", path: "assets/a.png", size: 20, updatedAt: "2026-09-25T00:00:00Z" },
		];
		renderView(<SessionArtifactsView session={session(files)} />);
		expect(within(screen.getByRole("list")).getAllByRole("listitem")).toHaveLength(1);
	});

	it("lists a bundle as one card with no file actions", () => {
		const files: SessionArtifact[] = [
			{ kind: "file", name: "icon.json", path: "app.icon/icon.json", size: 20, updatedAt: "2026-09-23T00:00:00Z", registered: true },
			{ kind: "file", name: "mark.png", path: "app.icon/mark.png", size: 20, updatedAt: "2026-09-23T00:00:00Z", registered: true },
		];
		renderView(<SessionArtifactsView session={session(files)} />);
		expect(within(screen.getByRole("list")).getAllByRole("listitem")).toHaveLength(1);
		expect(screen.getByRole("button", { name: /^app\.icon/ })).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: /actions/i })).not.toBeInTheDocument();
	});

	it("lists every registered artifact newest first", () => {
		renderView(<SessionArtifactsView session={session()} />);

		expect(within(screen.getByRole("list")).getAllByRole("listitem").map((item) => within(item).getAllByRole("button")[0].textContent)).toEqual([
			expect.stringContaining("report.html"),
			expect.stringContaining("notes.md"),
			expect.stringContaining("plan.md"),
		]);
	});

	it("caps the sidebar gallery at four live HTML previews", async () => {
		const pages: SessionArtifact[] = Array.from({ length: 6 }, (_, index) => ({
			kind: "html",
			name: `page-${index}.html`,
			path: `page-${index}.html`,
			inlineUrl: `http://ao-inline-artifact.sess-1.localhost/page-${index}.html`,
			rawUrl: `http://127.0.0.1:3002/page-${index}.html?raw=true`,
			size: 20,
			updatedAt: "2026-09-23T00:00:00Z",
		}));
		const fetch = vi.fn().mockImplementation(async () => new Response("<h1>Preview</h1>"));
		vi.stubGlobal("fetch", fetch);
		const { container } = renderView(<SessionArtifactsView session={session(pages)} />);

		await vi.waitFor(() => expect(container.querySelectorAll("iframe")).toHaveLength(4));
		expect(screen.getAllByRole("listitem")).toHaveLength(6);
		expect(screen.getAllByTitle("No preview available")).toHaveLength(2);
		expect(fetch).toHaveBeenCalledTimes(4);
	});

	it("shows an empty state when the session has no artifacts", () => {
		renderView(<SessionArtifactsView session={session([])} />);

		expect(screen.getByText("No artifacts in this session yet.")).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: /^Open in (?!session)/ })).not.toBeInTheDocument();
	});

	it("opens the artifact folder in the file manager and the terminal", async () => {
		const openArtifacts = vi.spyOn(aoBridge.editorHandoff, "openArtifacts");
		renderView(<SessionArtifactsView session={session()} />);

		const [fileManager, terminal] = screen.getAllByRole("button", { name: /^Open in (?!session)/ });
		await userEvent.click(fileManager);
		await userEvent.click(terminal);

		expect(openArtifacts).toHaveBeenNthCalledWith(1, { sessionId: "sess-1", targetId: "file-manager" });
		expect(openArtifacts).toHaveBeenNthCalledWith(2, { sessionId: "sess-1", targetId: "terminal" });
		openArtifacts.mockRestore();
	});

	it("shows why the artifact folder could not open", async () => {
		const openArtifacts = vi.spyOn(aoBridge.editorHandoff, "openArtifacts").mockRejectedValue(
			new Error("Error invoking remote method 'editorHandoff:openArtifacts': Error: This session has no artifacts folder yet."),
		);
		renderView(<SessionArtifactsView session={session()} />);

		await userEvent.click(screen.getAllByRole("button", { name: /^Open in (?!session)/ })[0]);

		expect(await screen.findByRole("alert")).toHaveTextContent("This session has no artifacts folder yet.");
		openArtifacts.mockRestore();
	});

	it("clears a failed open after a few seconds", async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		const openArtifacts = vi.spyOn(aoBridge.editorHandoff, "openArtifacts").mockRejectedValue(new Error("Could not open Terminal."));
		try {
			renderView(<SessionArtifactsView request={{ key: 1, path: "notes.md" }} session={session()} />);

			await userEvent.click(screen.getByRole("button", { name: "notes.md" }));
			await userEvent.click(screen.getByRole("menuitem", { name: "Show in Terminal" }));
			expect(await screen.findByRole("alert")).toHaveTextContent("Could not open Terminal.");

			await act(() => vi.advanceTimersByTimeAsync(5_000));
			expect(screen.queryByRole("alert")).not.toBeInTheDocument();
		} finally {
			openArtifacts.mockRestore();
			vi.useRealTimers();
		}
	});

	it("hides the folder actions for a session on a remote host", () => {
		renderView(<SessionArtifactsView hostId="remote-1" session={session()} />);

		expect(screen.queryByRole("button", { name: /^Open in (?!session)/ })).not.toBeInTheDocument();
	});

	it("opens HTML in the artifact viewer and can switch to its source", async () => {
		renderView(<SessionArtifactsView session={session()} />);
		await userEvent.click(screen.getByRole("button", { name: /^report\.html/ }));
		expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
		expect(document.querySelector("iframe")).toHaveAttribute("src", "http://ao-inline-artifact.sess-1.localhost/report.html");
		expect(document.querySelector("iframe")).toHaveAttribute("sandbox", "allow-scripts allow-same-origin");
		expect(screen.getByTestId("artifact-view").parentElement).toHaveClass("hidden");
		// Page and source are a single choice in the file's name menu.
		await userEvent.click(screen.getByRole("button", { name: "report.html" }));
		expect(screen.getByRole("menuitemradio", { name: "Rich preview" })).toHaveAttribute("aria-checked", "true");
		await userEvent.click(screen.getByRole("menuitemradio", { name: "View source" }));
		expect(screen.getByTestId("artifact-view").parentElement).not.toHaveClass("hidden");
		expect(document.querySelector("iframe")).toBeNull();
		await userEvent.click(screen.getByRole("button", { name: "report.html" }));
		await userEvent.click(screen.getByRole("menuitemradio", { name: "Rich preview" }));
		expect(document.querySelector("iframe")).not.toBeNull();
		// The header keeps only Share and full screen beside the menu.
		expect(screen.queryByRole("button", { name: "View source" })).not.toBeInTheDocument();
	});

	it("offers feedback on a local HTML artifact shown as its page", async () => {
		renderView(<SessionArtifactsView session={session()} />);
		await userEvent.click(screen.getByRole("button", { name: /^report\.html/ }));
		await userEvent.click(screen.getByRole("button", { name: "report.html" }));
		await userEvent.click(screen.getByRole("menuitem", { name: "Add feedback" }));

		expect(screen.getByRole("textbox")).toBeInTheDocument();
		expect(document.querySelector("iframe")).not.toBeNull();
	});

	it("opens requested feedback over a local HTML artifact's page, not its hidden source", async () => {
		renderView(<SessionArtifactsView request={{ feedback: true, key: 4, path: "report.html" }} session={session()} />);

		expect(await screen.findByRole("textbox")).toBeInTheDocument();
		expect(screen.getByTestId("artifact-view")).toHaveAttribute("data-feedback-key", "");
	});

	it("opens a page in the default browser from the file's menu", async () => {
		const openExternal = vi.spyOn(aoBridge.editorHandoff, "openArtifactInBrowser");
		renderView(<SessionArtifactsView session={session()} />);
		await userEvent.click(screen.getByRole("button", { name: /^notes\.md/ }));
		// A Markdown file is not one a browser renders.
		await userEvent.click(screen.getByRole("button", { name: "notes.md" }));
		expect(screen.queryByRole("menuitem", { name: "Open in browser" })).not.toBeInTheDocument();
		await userEvent.keyboard("{Escape}");
		await userEvent.click(screen.getByRole("button", { name: "Back to artifacts" }));
		await userEvent.click(screen.getByRole("button", { name: /^report\.html/ }));
		// The file's actions stay in its menu, not the header.
		expect(screen.queryByRole("button", { name: "Open in browser" })).not.toBeInTheDocument();
		await userEvent.click(screen.getByRole("button", { name: "report.html" }));
		await userEvent.click(screen.getByRole("menuitem", { name: "Open in browser" }));
		expect(openExternal).toHaveBeenCalledExactlyOnceWith({ sessionId: "sess-1", path: "report.html" });
		openExternal.mockRestore();
	});

	it("shows why the artifact could not open in the browser", async () => {
		const openExternal = vi.spyOn(aoBridge.editorHandoff, "openArtifactInBrowser").mockRejectedValue(new Error("This file does not open in a browser."));
		renderView(<SessionArtifactsView request={{ key: 1, path: "report.html" }} session={session()} />);
		await userEvent.click(screen.getByRole("button", { name: "report.html" }));
		await userEvent.click(screen.getByRole("menuitem", { name: "Open in browser" }));
		expect(await screen.findByRole("alert")).toHaveTextContent("This file does not open in a browser.");
		openExternal.mockRestore();
	});

	it("zooms an HTML page from the toolbar and its shortcuts, and resets to fit", async () => {
		renderView(<SessionArtifactsView request={{ key: 1, path: "report.html" }} session={session()} />);
		const reset = screen.getByRole("button", { name: "Reset zoom" });
		expect(reset).toHaveTextContent("100%");
		await userEvent.click(screen.getByRole("button", { name: "Zoom in" }));
		expect(reset).toHaveTextContent("110%");
		await userEvent.click(screen.getByRole("button", { name: "Zoom out" }));
		await userEvent.click(screen.getByRole("button", { name: "Zoom out" }));
		expect(reset).toHaveTextContent("90%");
		await userEvent.click(reset);
		expect(reset).toHaveTextContent("100%");
		act(() => { screen.getByRole("button", { name: "Zoom in" }).dispatchEvent(new KeyboardEvent("keydown", { bubbles: true, cancelable: true, ...primaryModifier(), key: "=" })); });
		expect(reset).toHaveTextContent("110%");
	});

	it("fades the zoom controls out when idle and brings them back on a zoom", async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		try {
			renderView(<SessionArtifactsView request={{ key: 1, path: "report.html" }} session={session()} />);
			const toolbar = screen.getByRole("group", { name: "Zoom" });
			expect(toolbar).toHaveAttribute("data-state", "visible");
			await act(() => vi.advanceTimersByTimeAsync(1_500));
			expect(toolbar).toHaveAttribute("data-state", "hidden");
			act(() => { toolbar.dispatchEvent(new KeyboardEvent("keydown", { bubbles: true, cancelable: true, ...primaryModifier(), key: "=" })); });
			expect(toolbar).toHaveAttribute("data-state", "visible");
			expect(screen.getByRole("button", { name: "Reset zoom" })).toHaveTextContent("110%");
		} finally {
			vi.useRealTimers();
		}
	});

	it("brings the zoom controls back when the pointer nears the bottom of a framed page", async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		try {
			renderView(<SessionArtifactsView request={{ key: 1, path: "report.html" }} session={session()} />);
			const toolbar = screen.getByRole("group", { name: "Zoom" });
			await act(() => vi.advanceTimersByTimeAsync(1_500));
			expect(toolbar).toHaveAttribute("data-state", "hidden");
			// Pointer moves inside the cross-origin page reach the viewer only through its bridge.
			const frame = document.querySelector("iframe")!;
			act(() => {
				window.dispatchEvent(new MessageEvent("message", { source: frame.contentWindow, data: { jsonrpc: "2.0", method: "ao/zoom", params: { reveal: true } } }));
			});
			expect(toolbar).toHaveAttribute("data-state", "visible");
		} finally {
			vi.useRealTimers();
		}
	});

	it("brings the faded zoom controls back when the pointer reaches them, over any page", async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		try {
			renderView(<SessionArtifactsView request={{ key: 1, path: "report.html" }} session={session()} />);
			const toolbar = screen.getByRole("group", { name: "Zoom" });
			await act(() => vi.advanceTimersByTimeAsync(1_500));
			expect(toolbar).toHaveAttribute("data-state", "hidden");
			// Hidden, it still takes the pointer, so it can be found over a cloud page too.
			expect(toolbar).not.toHaveClass("pointer-events-none");
			fireEvent.pointerEnter(toolbar);
			expect(toolbar).toHaveAttribute("data-state", "visible");
		} finally {
			vi.useRealTimers();
		}
	});

	it("takes zoom shortcuts the desktop app claims while the viewer is under the pointer", () => {
		let shortcut: ((action: "in" | "out" | "reset") => void) | undefined;
		const onShortcut = vi.spyOn(aoBridge.artifactZoom, "onShortcut").mockImplementation((listener) => {
			shortcut = listener;
			return () => undefined;
		});
		const setEngaged = vi.spyOn(aoBridge.artifactZoom, "setEngaged");
		renderView(<SessionArtifactsView request={{ key: 1, path: "report.html" }} session={session()} />);
		const frame = screen.getByRole("button", { name: "Back to artifacts" }).closest<HTMLElement>("[tabindex='-1']")!;
		fireEvent.pointerEnter(frame);
		expect(setEngaged).toHaveBeenLastCalledWith(true);
		act(() => shortcut?.("in"));
		expect(screen.getByRole("button", { name: "Reset zoom" })).toHaveTextContent("110%");
		fireEvent.pointerLeave(frame);
		expect(setEngaged).toHaveBeenLastCalledWith(false);
		onShortcut.mockRestore();
		setEngaged.mockRestore();
	});

	it("shows no zoom controls when the open file cannot zoom", async () => {
		renderView(<SessionArtifactsView request={{ key: 1, path: "notes.md" }} session={session()} />);
		expect(screen.queryByRole("button", { name: "Reset zoom" })).not.toBeInTheDocument();
	});

	it("never frames an HTML artifact from the daemon's own origin", () => {
		const html: SessionArtifact = { kind: "html", name: "report.html", path: "report.html", inlineUrl: "http://127.0.0.1:3002/report.html", size: 20, updatedAt: "2026-09-23T00:00:00Z" };
		renderView(<SessionArtifactsView request={{ key: 1, path: "report.html" }} session={session([html])} />);
		expect(document.querySelector("iframe")).toBeNull();
		expect(screen.getByTestId("artifact-view")).toHaveTextContent("viewer:report.html");
	});

	it("opens a file artifact in the viewer and returns to the list", async () => {
		renderView(<SessionArtifactsView session={session()} />);

		await userEvent.click(screen.getByRole("button", { name: /^plan\.md/ }));
		expect(screen.getByTestId("artifact-view")).toHaveTextContent("viewer:reports/plan.md");

		await userEvent.click(screen.getByRole("button", { name: "Back to artifacts" }));
		expect(screen.queryByTestId("artifact-view")).not.toBeInTheDocument();
		expect(screen.getByRole("button", { name: /^notes\.md/ })).toBeInTheDocument();
	});

	it("says a requested file is not listed yet, and opens it once the session lists it", () => {
		// A chat link to a file the agent just wrote opens Artifacts before the
		// session's list has it.
		const request = { key: 1, path: "notes/fresh.md" };
		const view = renderView(<SessionArtifactsView request={request} session={session()} />);
		expect(screen.getByText("notes/fresh.md isn't in this session's artifacts yet. It opens here once the session lists it.")).toBeInTheDocument();
		expect(screen.queryByTestId("artifact-view")).not.toBeInTheDocument();

		view.rerender(<SessionArtifactsView request={request} session={session([...artifacts, { kind: "markdown", name: "fresh.md", path: "notes/fresh.md", size: 5, updatedAt: "2026-09-24T00:00:00Z" }])} />);
		expect(screen.getByTestId("artifact-view")).toHaveTextContent("viewer:notes/fresh.md");
	});

	it("opens a requested file listed under a new name, not the not-listed-yet note", () => {
		// A link written before the agent renamed the file names its old path.
		const request = { key: 1, path: "notes/draft.md" };
		const view = renderView(<SessionArtifactsView request={request} session={session()} />);
		expect(screen.getByText(/notes\/draft\.md isn't in this session's artifacts yet/)).toBeInTheDocument();

		view.rerender(<SessionArtifactsView request={request} session={session([...artifacts, { kind: "markdown", name: "final.md", path: "notes/final.md", size: 5, updatedAt: "2026-09-24T00:00:00Z", previousPaths: ["notes/draft.md"] }])} />);
		expect(screen.queryByText(/isn't in this session's artifacts yet/)).not.toBeInTheDocument();
		expect(screen.getByTestId("artifact-view")).toHaveTextContent("viewer:notes/final.md");
	});

	it("returns to the gallery, not the not-listed-yet note, when the open file leaves the list", async () => {
		// Deleted from the viewer's menu, or by the agent: the file is gone, not on its way.
		const view = renderView(<SessionArtifactsView session={session()} />);
		await userEvent.click(screen.getByRole("button", { name: /^notes\.md/ }));
		expect(screen.getByTestId("artifact-view")).toHaveTextContent("viewer:notes.md");
		const remaining = artifacts.filter((artifact) => artifact.path !== "notes.md");
		view.rerender(<SessionArtifactsView session={session(remaining)} />);
		expect(screen.queryByText(/isn't in this session's artifacts yet/)).not.toBeInTheDocument();
		expect(screen.getByRole("button", { name: /^plan\.md/ })).toBeInTheDocument();

		// A requested file that was listed and then removed goes back to the gallery too.
		const request = { key: 1, path: "notes/fresh.md" };
		const fresh: SessionArtifact = { kind: "markdown", name: "fresh.md", path: "notes/fresh.md", size: 5, updatedAt: "2026-09-24T00:00:00Z" };
		view.rerender(<SessionArtifactsView request={request} session={session([...remaining, fresh])} />);
		expect(screen.getByTestId("artifact-view")).toHaveTextContent("viewer:notes/fresh.md");
		view.rerender(<SessionArtifactsView request={request} session={session(remaining)} />);
		expect(screen.queryByText(/isn't in this session's artifacts yet/)).not.toBeInTheDocument();
		expect(screen.getByRole("button", { name: /^plan\.md/ })).toBeInTheDocument();
	});

	it("returns to the gallery from a requested file that is not listed", async () => {
		renderView(<SessionArtifactsView request={{ key: 1, path: "missing.md" }} session={session()} />);
		await userEvent.click(screen.getByRole("button", { name: "Back to artifacts" }));
		expect(screen.queryByText(/isn't in this session's artifacts yet/)).not.toBeInTheDocument();
		expect(screen.getByRole("button", { name: /^notes\.md/ })).toBeInTheDocument();
	});

	it("opens a file card directly in the artifact viewer", async () => {
		renderView(<SessionArtifactsView session={session()} />);
		await userEvent.click(screen.getByRole("button", { name: /^notes\.md/ }));
		expect(screen.getByTestId("artifact-view")).toHaveTextContent("viewer:notes.md");
		expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
	});

	it("edits a card in the artifact viewer without pin or open-in-session controls", async () => {
		renderView(<SessionArtifactsView session={session()} />);
		expect(screen.queryByRole("button", { name: /^Pin artifact:/ })).not.toBeInTheDocument();
		expect(screen.queryByRole("button", { name: /^Open in session:/ })).not.toBeInTheDocument();
		await userEvent.click(screen.getByRole("button", { name: "Edit file: notes.md" }));
		expect(await screen.findByTestId("artifact-view")).toHaveTextContent("viewer:notes.md");
		await vi.waitFor(() => expect(screen.getByTestId("artifact-view")).toHaveAttribute("data-editing", "true"));
	});

	it("limits the card menu to showing the file in the file manager", async () => {
		const openArtifacts = vi.spyOn(aoBridge.editorHandoff, "openArtifacts");
		renderView(<SessionArtifactsView session={session()} />);
		await userEvent.click(screen.getByRole("button", { name: "More actions: notes.md" }));
		const items = screen.getAllByRole("menuitem");
		expect(items).toHaveLength(1);
		expect(items[0]).toHaveTextContent(/^Show in /);
		await userEvent.click(items[0]);
		expect(openArtifacts).toHaveBeenCalledWith({ sessionId: "sess-1", targetId: "file-manager", path: "notes.md" });
		openArtifacts.mockRestore();
	});

	it("confirms a card deletion before removing the artifact", async () => {
		renderView(<SessionArtifactsView session={session()} />);
		await userEvent.click(screen.getByRole("button", { name: "Delete artifact: notes.md" }));
		expect(deleteArtifactMock).not.toHaveBeenCalled();
		const dialog = screen.getByRole("dialog");
		await userEvent.click(within(dialog).getByRole("button", { name: "Delete artifact" }));
		await vi.waitFor(() => expect(deleteArtifactMock).toHaveBeenCalledWith({ path: "notes.md", sessionId: "sess-1", hostId: undefined }));
	});

	it.each([true, false])("offers a remote image history after returning to the panel only when supported (%s)", async (supported) => {
		vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
		const image = galleryImage("chart.png");
		hostServesMediaVersionsMock.mockReturnValue(supported);
		renderView(<SessionArtifactsView hostId="remote-1" request={{ key: 1, path: "chart.png" }} session={session([image])} />);
		expect(screen.getByRole("dialog", { name: "chart.png" })).toHaveClass("h-svh", "w-screen");
		await userEvent.click(screen.getByRole("button", { name: "Return to panel" }));
		expect(screen.queryByRole("dialog")).toBeNull();
		await userEvent.click(screen.getByRole("button", { name: "chart.png" }));
		expect(Boolean(screen.queryByRole("menuitem", { name: "Version history" }))).toBe(supported);
		expect(hostServesMediaVersionsMock).toHaveBeenCalledWith(expect.objectContaining({ enabled: true, hostId: "remote-1", path: "chart.png" }));
		hostServesMediaVersionsMock.mockReturnValue(false);
	});

	it("offers version history for text and local media files but not for another binary file", async () => {
		const image: SessionArtifact = { kind: "file", name: "chart.png", path: "chart.png", size: 30, updatedAt: "2026-09-20T00:00:00Z", registered: true };
		const archive: SessionArtifact = { kind: "file", name: "bundle.zip", path: "bundle.zip", size: 30, updatedAt: "2026-09-20T00:00:00Z", registered: true };
		renderView(<SessionArtifactsView session={session([...artifacts, image, archive])} />);

		await userEvent.click(screen.getByRole("button", { name: /^plan\.md/ }));
		expect(screen.queryByRole("button", { name: "Version history" })).not.toBeInTheDocument();
		await userEvent.click(screen.getByRole("button", { name: /^plan\.md/ }));
		expect(await screen.findByRole("menuitem", { name: "Version history" })).toBeInTheDocument();
		await userEvent.keyboard("{Escape}");

		await userEvent.click(screen.getByRole("button", { name: "Back to artifacts" }));
		await userEvent.click(screen.getByRole("button", { name: /^chart\.png/ }));
		await userEvent.click(screen.getByRole("button", { name: /^chart\.png/ }));
		expect(await screen.findByRole("menuitem", { name: "Version history" })).toBeInTheDocument();
		expect(screen.queryByRole("menuitem", { name: "Copy contents" })).not.toBeInTheDocument();
		await userEvent.keyboard("{Escape}");

		await userEvent.click(screen.getByRole("button", { name: "Back to artifacts" }));
		await userEvent.click(screen.getByRole("button", { name: /^bundle\.zip/ }));
		await userEvent.click(screen.getByRole("button", { name: /^bundle\.zip/ }));
		expect(screen.queryByRole("menuitem", { name: "Version history" })).not.toBeInTheDocument();
	});

	it("shows the open artifact full screen, keeping the same viewer, until Escape", async () => {
		renderView(<SessionArtifactsView session={session()} />);
		await userEvent.click(screen.getByRole("button", { name: /^notes\.md/ }));
		const viewer = screen.getByTestId("artifact-view");

		await userEvent.click(screen.getByRole("button", { name: "Maximize" }));

		const overlay = screen.getByRole("dialog", { name: "notes.md" });
		expect(overlay.parentElement).toBe(document.body);
		expect(within(overlay).getByTestId("artifact-view")).toBe(viewer);
		expect(overlay).toHaveFocus();
		expect(within(overlay).getByRole("button", { name: "Return to panel" })).toBeInTheDocument();

		await userEvent.keyboard("{Escape}");

		expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
		expect(screen.getByTestId("artifact-view")).toBe(viewer);
		expect(screen.getByRole("button", { name: "Maximize" })).toBeInTheDocument();
	});

	it.each(["notes.md", "NOTES.MARKDOWN"])("toggles full width only in the expanded Markdown viewer for %s", async (path) => {
		const file = { ...artifacts[0], name: path, path };
		renderView(<SessionArtifactsView request={{ key: 1, path }} session={session([file])} />);
		const viewer = screen.getByTestId("artifact-view");
		const isFullWidth = () => viewer.closest('[data-markdown-full-width="true"]');
		expect(screen.queryByRole("button", { name: "Full width" })).not.toBeInTheDocument();
		expect(isFullWidth()).toBeNull();

		await userEvent.click(screen.getByRole("button", { name: "Maximize" }));
		const toggle = screen.getByRole("button", { name: "Full width" });
		expect(toggle).toHaveAttribute("aria-pressed", "false");
		toggle.focus();
		await userEvent.keyboard(" ");
		expect(toggle).toHaveAttribute("aria-pressed", "true");
		expect(isFullWidth()).not.toBeNull();
		expect(screen.getByTestId("artifact-view")).toBe(viewer);

		await userEvent.click(screen.getByRole("button", { name: "Return to panel" }));
		expect(isFullWidth()).toBeNull();
		expect(screen.queryByRole("button", { name: "Full width" })).not.toBeInTheDocument();
		await userEvent.click(screen.getByRole("button", { name: "Maximize" }));
		expect(screen.getByRole("button", { name: "Full width" })).toHaveAttribute("aria-pressed", "true");
		await userEvent.click(screen.getByRole("button", { name: "Full width" }));
		expect(isFullWidth()).toBeNull();
		expect(screen.getByRole("button", { name: "Full width" })).toHaveAttribute("aria-pressed", "false");
	});

	it("does not offer Markdown full width for an expanded HTML artifact", async () => {
		renderView(<SessionArtifactsView request={{ key: 1, path: "report.html" }} session={session()} />);
		await userEvent.click(screen.getByRole("button", { name: "Maximize" }));
		expect(screen.queryByRole("button", { name: "Full width" })).not.toBeInTheDocument();
	});

	it("covers the whole app window without taking the window itself full screen", async () => {
		const action = vi.spyOn(aoBridge.menu, "action").mockResolvedValue(undefined);
		renderView(<SessionArtifactsView session={session()} />);
		await userEvent.click(screen.getByRole("button", { name: /^notes\.md/ }));

		await userEvent.click(screen.getByRole("button", { name: "Maximize" }));

		expect(screen.getByRole("dialog", { name: "notes.md" })).toHaveClass("fixed", "inset-0");
		await userEvent.click(screen.getByRole("button", { name: "Return to panel" }));
		expect(action).not.toHaveBeenCalled();
		action.mockRestore();
	});

	it("leaves full screen when going back to the list", async () => {
		renderView(<SessionArtifactsView session={session()} />);
		await userEvent.click(screen.getByRole("button", { name: /^notes\.md/ }));
		await userEvent.click(screen.getByRole("button", { name: "Maximize" }));

		await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Back to artifacts" }));

		expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
		expect(screen.getByRole("list")).toBeInTheDocument();
	});

	it("names the open artifact once, as a menu that reveals it in the file manager and the terminal", async () => {
		const openArtifacts = vi.spyOn(aoBridge.editorHandoff, "openArtifacts");
		renderView(<SessionArtifactsView request={{ key: 1, path: "reports/plan.md" }} session={session()} />);

		expect(screen.getByRole("button", { name: "Back to artifacts" })).toBeInTheDocument();
		expect(screen.getAllByText("plan.md")).toHaveLength(1);
		await userEvent.click(screen.getByRole("button", { name: "plan.md" }));
		const items = screen.getAllByRole("menuitem").map((item) => item.textContent);
		expect(items).toEqual(["Version history", expect.stringMatching(/^Show in /), expect.stringMatching(/^Show in /), "Copy as Markdown", "Delete artifact"]);
		await userEvent.click(screen.getByRole("menuitem", { name: /^Show in (?!Terminal)/ }));
		await userEvent.click(screen.getByRole("button", { name: "plan.md" }));
		await userEvent.click(screen.getByRole("menuitem", { name: "Show in Terminal" }));

		expect(openArtifacts).toHaveBeenNthCalledWith(1, { sessionId: "sess-1", targetId: "file-manager", path: "reports/plan.md" });
		expect(openArtifacts).toHaveBeenNthCalledWith(2, { sessionId: "sess-1", targetId: "terminal", path: "reports/plan.md" });
		openArtifacts.mockRestore();
	});

	it("copies a markdown artifact as Markdown", async () => {
		const writeText = vi.spyOn(aoBridge.clipboard, "writeText").mockResolvedValue(undefined);
		renderView(<SessionArtifactsView request={{ key: 1, path: "notes.md" }} session={session()} />);

		await userEvent.click(screen.getByRole("button", { name: "notes.md" }));
		await userEvent.click(screen.getByRole("menuitem", { name: "Copy as Markdown" }));

		await vi.waitFor(() => expect(writeText).toHaveBeenCalledWith("contents of notes.md"));
		writeText.mockRestore();
	});

	it.each([
		{ location: "local", hostId: undefined, path: "chart.png", separators: 1, actions: [expect.stringMatching(/^Show in /), expect.stringMatching(/^Show in /), "Open in browser", "Delete artifact"] },
		{ location: "remote", hostId: "remote-1", path: "chart.png", separators: 0, actions: ["Download", "Delete artifact"] },
		{ location: "local", hostId: undefined, path: "notes.md", separators: 2, actions: [expect.stringMatching(/^Show in /), expect.stringMatching(/^Show in /), "Copy as Markdown", "Delete artifact"] },
		{ location: "remote", hostId: "remote-1", path: "notes.md", separators: 1, actions: ["Download", "Copy as Markdown", "Delete artifact"] },
	])("separates only populated action groups for $location $path", async ({ hostId, path, separators, actions }) => {
		const artifact: SessionArtifact = { kind: "file", name: path, path, size: 2, updatedAt: "2026-09-24T00:00:00Z" };
		const currentSession = session([artifact]);
		renderView(<SessionArtifactsView hostId={hostId} request={{ key: 1, path }} session={currentSession} />);

		await userEvent.click(screen.getByRole("button", { name: path }));
		const menu = screen.getByRole("menu");
		// A media file's versions are reachable locally, or on a host that says it serves them.
		const hasHistory = !(path.endsWith(".png") && hostId);
		expect(within(menu).getAllByRole("menuitem").map((item) => item.textContent)).toEqual(hasHistory ? ["Version history", ...actions] : actions);
		expect(within(menu).queryAllByRole("separator")).toHaveLength(separators + (hasHistory ? 1 : 0));
		const children = Array.from(menu.children);
		expect(children[0]).not.toHaveAttribute("role", "separator");
		expect(children.at(-1)).not.toHaveAttribute("role", "separator");
		for (let index = 1; index < children.length; index += 1) {
			if (children[index].getAttribute("role") === "separator") expect(children[index - 1]).not.toHaveAttribute("role", "separator");
		}
	});

	it("copies other artifact contents on a remote host without local reveal actions", async () => {
		const writeText = vi.spyOn(aoBridge.clipboard, "writeText").mockResolvedValue(undefined);
		const other: SessionArtifact = { kind: "file", name: "data.json", path: "data.json", size: 2, updatedAt: "2026-09-24T00:00:00Z" };
		renderView(<SessionArtifactsView hostId="remote-1" request={{ key: 1, path: "data.json" }} session={session([other])} />);

		await userEvent.click(screen.getByRole("button", { name: "data.json" }));
		expect(screen.getAllByRole("menuitem").map((item) => item.textContent)).toEqual(["Version history", "Download", "Copy contents", "Delete artifact"]);
		await userEvent.click(screen.getByRole("menuitem", { name: "Copy contents" }));

		await vi.waitFor(() => expect(writeText).toHaveBeenCalledWith("contents of data.json"));
		writeText.mockRestore();
	});

	it("deletes the open artifact after confirming", async () => {
		renderView(<SessionArtifactsView request={{ key: 1, path: "reports/plan.md" }} session={session()} />);

		await userEvent.click(screen.getByRole("button", { name: "plan.md" }));
		await userEvent.click(screen.getByRole("menuitem", { name: "Delete artifact" }));
		const dialog = await screen.findByRole("dialog");
		expect(dialog).toHaveTextContent("This permanently deletes plan.md");
		expect(deleteArtifactMock).not.toHaveBeenCalled();
		await userEvent.click(within(dialog).getByRole("button", { name: "Delete artifact" }));

		await vi.waitFor(() => expect(deleteArtifactMock).toHaveBeenCalledWith({ path: "reports/plan.md", sessionId: "sess-1", hostId: undefined }));
		await vi.waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
	});

	it("keeps the confirm open with the reason when the delete fails", async () => {
		deleteArtifactMock.mockRejectedValue(new Error("artifact file not found"));
		renderView(<SessionArtifactsView request={{ key: 1, path: "notes.md" }} session={session()} />);

		await userEvent.click(screen.getByRole("button", { name: "notes.md" }));
		await userEvent.click(screen.getByRole("menuitem", { name: "Delete artifact" }));
		const dialog = await screen.findByRole("dialog");
		await userEvent.click(within(dialog).getByRole("button", { name: "Delete artifact" }));

		expect(await within(dialog).findByText("artifact file not found")).toBeInTheDocument();
	});

	it("opens a requested artifact and passes its feedback request through", () => {
		renderView(<SessionArtifactsView request={{ feedback: true, key: 7, path: "notes.md" }} session={session()} />);

		const viewer = screen.getByTestId("artifact-view");
		expect(viewer).toHaveTextContent("viewer:notes.md");
		expect(viewer).toHaveAttribute("data-feedback-key", "7");
	});
});


it.each(["chart.png", "drawing.svg"])("opens %s from Assets expanded and restores the grid focus on Escape", async (name) => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	const user = userEvent.setup();
	const image: SessionArtifact = { kind: "file", name, path: name, rawUrl: `http://127.0.0.1:4000/host-a/${name}`, size: 12, updatedAt: "2026-11-30T00:00:00Z", registered: true };
	const view = renderView(<SessionArtifactsView hostId="host-a" session={session([image])} />);
	const opener = screen.getByRole("button", { name: new RegExp(`^${name}`) });
	await user.click(opener);
	const dialog = screen.getByRole("dialog", { name });
	expect(dialog).toHaveClass("h-svh", "w-screen");
	expect(within(dialog).getByRole("img")).toHaveAttribute("src", `${image.rawUrl}?v=${encodeURIComponent(image.updatedAt)}`);
	expect(screen.queryByTestId("artifact-view")).toBeNull();
	await user.keyboard("{Escape}");
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(opener).toHaveFocus();
	expect(screen.getByRole("list")).toBeInTheDocument();
	await user.keyboard("{Enter}");
	expect(screen.getByRole("dialog", { name })).toBeInTheDocument();
	view.rerender(<SessionArtifactsView hostId="host-b" session={session([image])} />);
	expect(screen.queryByRole("dialog")).toBeNull();
	vi.unstubAllEnvs();
});


function galleryImage(name: string, updatedAt = "2026-11-30T00:00:00Z"): SessionArtifact {
	return { kind: "file", name, path: name, rawUrl: `http://127.0.0.1:4000/host-a/${name}`, size: 12, updatedAt, registered: true };
}

it.each(["button", "navigation"])("abandons a missing-file request on Back via %s before returning an image to its panel", async (back) => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	const user = userEvent.setup();
	const image = galleryImage("existing.png");
	const dismissers = new Set<() => void>();
	const navigation = {
		register: (dismiss: () => void) => { dismissers.add(dismiss); return () => { dismissers.delete(dismiss); }; },
		dismiss: () => { dismissers.forEach((dismiss) => dismiss()); return true; },
		subscribe: () => () => {},
		hasLayers: () => dismissers.size > 0,
	};
	const ui = (files: SessionArtifact[]) => <BackNavigationContext.Provider value={navigation}>
		<SessionArtifactsView active hostId="host-a" request={{ key: 1, path: "missing.png" }} session={session(files)} />
	</BackNavigationContext.Provider>;
	const view = renderView(ui([image]));
	expect(screen.getByText(/missing.png isn't in this session's artifacts yet/)).toBeInTheDocument();
	if (back === "button") await user.click(screen.getByRole("button", { name: "Back to artifacts" }));
	else act(() => { navigation.dismiss(); });
	await user.click(screen.getByRole("button", { name: /^existing.png/ }));
	expect(screen.getByRole("dialog", { name: image.name })).toHaveClass("h-svh", "w-screen");
	await user.click(screen.getByRole("button", { name: "Return to panel" }));
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(screen.getByTestId("artifact-view")).toHaveTextContent("viewer:existing.png");
	// Even if the abandoned file arrives, refreshing must leave this panel open.
	view.rerender(ui([image, galleryImage("missing.png")]));
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(screen.getByTestId("artifact-view")).toHaveTextContent("viewer:existing.png");
});

it("navigates inspector images in grid order, skipping other files and retaining the open gallery during updates", async () => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	const user = userEvent.setup();
	const first = galleryImage("first.png", "2026-12-02T00:00:00Z");
	const middle = galleryImage("middle.svg", "2026-12-01T00:00:00Z");
	const last = galleryImage("last.jpg");
	const hidden = { ...galleryImage("support.png"), registered: false };
	const view = renderView(<SessionArtifactsView hostId="host-a" session={session([last, hidden, ...artifacts, middle, first])} />);
	const opener = screen.getByRole("button", { name: /^middle.svg/ });
	await user.click(opener);
	const dialog = screen.getByRole("dialog", { name: middle.name });
	expect(dialog).toHaveClass("h-svh", "w-screen");
	expect(within(dialog).getByText("2 / 3")).toBeInTheDocument();
	await user.click(within(dialog).getByRole("button", { name: "Zoom in" }));
	expect(within(dialog).getByRole("button", { name: "Reset zoom" })).toHaveTextContent("110%");
	await user.keyboard("{ArrowRight}");
	expect(dialog).toHaveAccessibleName(last.name);
	expect(within(dialog).getByRole("img")).toHaveAttribute("src", `${last.rawUrl}?v=${encodeURIComponent(last.updatedAt)}`);
	expect(within(dialog).getByRole("button", { name: "Reset zoom" })).toHaveTextContent("100%");
	expect(within(dialog).getByRole("button", { name: "Next image" })).toBeDisabled();
	await user.keyboard("{ArrowRight}");
	expect(dialog).toHaveAccessibleName(last.name);
	view.rerender(<SessionArtifactsView hostId="host-a" session={session([galleryImage("new.png", "2026-12-03T00:00:00Z"), last, first])} />);
	await user.keyboard("{ArrowLeft}");
	expect(dialog).toHaveAccessibleName(middle.name);
	await user.click(within(dialog).getByRole("button", { name: "Previous image" }));
	expect(dialog).toHaveAccessibleName(first.name);
	expect(dialog).toHaveFocus();
	expect(within(dialog).getByRole("button", { name: "Previous image" })).toBeDisabled();
	await user.keyboard("{ArrowLeft}");
	expect(dialog).toHaveAccessibleName(first.name);
	await user.keyboard("{ArrowRight}");
	expect(dialog).toHaveAccessibleName(middle.name);
	await user.keyboard("{Escape}");
	expect(screen.queryByRole("dialog")).toBeNull();
});

it.each([false, true])("opens an inspector image request expanded (delayed registration: %s) without reopening on refresh", async (delayed) => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	const user = userEvent.setup();
	const first = galleryImage("first.png");
	const second = { ...galleryImage("second.svg"), previousPaths: ["old.svg"] };
	const request = { key: 1, path: "old.svg" };
	const ui = (files: SessionArtifact[]) => <ArtifactInspectorStateProvider><SessionArtifactsView hostId="host-a" request={request} session={session(files)} /></ArtifactInspectorStateProvider>;
	const view = renderView(ui(delayed ? [first] : [first, second]));
	if (delayed) {
		expect(screen.queryByRole("dialog")).toBeNull();
		view.rerender(ui([first, second]));
	}
	const dialog = screen.getByRole("dialog", { name: second.name });
	expect(dialog).toHaveClass("h-svh", "w-screen");
	expect(screen.queryByTestId("artifact-view")).toBeNull();
	await user.keyboard("{ArrowLeft}");
	expect(dialog).toHaveAccessibleName(first.name);
	await user.keyboard("{Escape}");
	view.rerender(ui([first, second]));
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(screen.getByRole("list")).toBeInTheDocument();
});

it.each(["dismissed", "navigated"])("does not replay a %s image request on library refresh without a state provider", async (state) => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	const user = userEvent.setup();
	const first = galleryImage("first.png");
	const second = galleryImage("second.svg");
	// ArtifactLibrary allocates a new request object on every query refresh.
	const ui = (key = 1, hostId = "host-a", sessionId = "sess-1") => <SessionArtifactsView
		hostId={hostId} request={{ key, path: first.path }}
		session={{ ...session([{ ...first }, { ...second }]), id: sessionId }} />;
	const view = renderView(ui());
	expect(screen.getByRole("dialog", { name: first.name })).toBeInTheDocument();
	if (state === "dismissed") await user.keyboard("{Escape}");
	else await user.keyboard("{ArrowRight}");
	view.rerender(ui());
	if (state === "dismissed") expect(screen.queryByRole("dialog")).toBeNull();
	else {
		const dialog = screen.getByRole("dialog", { name: second.name });
		expect(dialog).toHaveClass("h-svh", "w-screen");
		expect(within(dialog).getByText("2 / 2")).toBeInTheDocument();
	}
	// A genuinely new request must still open, even for the same path.
	view.rerender(ui(2));
	expect(screen.getByRole("dialog", { name: first.name })).toBeInTheDocument();
	await user.keyboard("{Escape}");
	// Identical request keys on another host or session are independent.
	view.rerender(ui(2, "host-b"));
	expect(screen.getByRole("dialog", { name: first.name })).toBeInTheDocument();
	await user.keyboard("{Escape}");
	view.rerender(ui(2, "host-b", "sess-2"));
	expect(screen.getByRole("dialog", { name: first.name })).toBeInTheDocument();
});

it("opens a linked supporting image alone, while explicit feedback still opens its file view", async () => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	const user = userEvent.setup();
	const hidden = { ...galleryImage("support.png"), registered: false };
	const files = [galleryImage("listed.png"), hidden];
	const view = renderView(<SessionArtifactsView request={{ key: 1, path: hidden.path }} session={session(files)} />);
	const dialog = screen.getByRole("dialog", { name: hidden.name });
	expect(within(dialog).queryByRole("button", { name: "Next image" })).toBeNull();
	await user.keyboard("{ArrowRight}{ArrowLeft}");
	expect(dialog).toHaveAccessibleName(hidden.name);
	view.rerender(<SessionArtifactsView request={{ feedback: true, key: 2, path: hidden.path }} session={session(files)} />);
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(screen.getByTestId("artifact-view")).toHaveAttribute("data-feedback-key", "2");
});

it("keeps saved image preview, download and restore reachable for the navigated image's owner", async () => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	const user = userEvent.setup();
	const first = galleryImage("a.png");
	const image = galleryImage("chart.png");
	const versions = [2, 1].map(version => ({ version, source: "agent", harness: "codex", size: 12,
		fileFingerprint: String(version), createdAt: `2026-11-0${version}T12:00:00Z` }));
	const get = vi.fn().mockResolvedValue({ data: { versions } });
	const post = vi.fn().mockResolvedValue({ data: { versions } });
	const client = vi.spyOn(hostClients, "clientForSessionHost").mockReturnValue({ GET: get, POST: post } as unknown as ReturnType<typeof hostClients.clientForSessionHost>);
	const download = vi.spyOn(aoBridge.remotes, "downloadArtifact").mockResolvedValue({ status: "saved" });
	hostServesMediaVersionsMock.mockReturnValue(true);
	try {
		const ui = () => <SessionArtifactsView hostId="remote-history" request={{ key: 1, path: first.path }}
			session={{ ...session([first, image]), id: "image-owner", provider: "codex" }} />;
		const view = renderView(ui());
		await user.keyboard("{ArrowRight}");
		expect(screen.getByRole("dialog", { name: image.name })).toHaveClass("h-svh", "w-screen");
		await user.click(screen.getByRole("button", { name: "Return to panel" }));
		expect(screen.queryByRole("dialog")).toBeNull();
		expect(screen.getByTestId("artifact-view")).toHaveTextContent(`viewer:${image.path}`);
		await vi.waitFor(() => expect(document.activeElement).toContainElement(screen.getByTestId("artifact-view")));
		// A refresh must not replace the file/history route with the old image request.
		view.rerender(ui());
		expect(screen.queryByRole("dialog")).toBeNull();
		await user.click(screen.getByRole("button", { name: image.name }));
		await user.click(screen.getByRole("menuitem", { name: "Version history" }));
		const history = await screen.findByRole("menu", { name: "Version history" });
		act(() => within(history).getAllByRole("menuitem")[1].focus());
		await user.keyboard("{Enter}");
		expect(await screen.findByRole("img", { name: image.path })).toHaveAttribute("src", `${image.rawUrl}?artifactVersion=1&v=1`);
		expect(get).toHaveBeenCalledWith("/api/v1/sessions/{sessionId}/artifact-versions", {
			params: { path: { sessionId: "image-owner" }, query: { path: image.path } },
		});
		expect(client.mock.calls.every(([hostId]) => hostId === "remote-history")).toBe(true);
		await user.click(screen.getByRole("button", { name: `Download: ${image.name}` }));
		expect(download).toHaveBeenCalledWith("remote-history", { sessionId: "image-owner", path: image.path, version: 1 });
		await user.click(screen.getByRole("button", { name: "Restore this version" }));
		await vi.waitFor(() => expect(post).toHaveBeenCalledWith("/api/v1/sessions/{sessionId}/artifact-versions/restore", {
			params: { path: { sessionId: "image-owner" } }, body: { path: image.path, version: 1 },
		}));
		await vi.waitFor(() => expect(screen.queryByRole("button", { name: "Back to current" })).toBeNull());
		expect(screen.getByTestId("artifact-view")).toHaveTextContent(`viewer:${image.path}`);
		await user.click(screen.getByRole("button", { name: "Back to artifacts" }));
		await user.click(screen.getByRole("button", { name: /^chart.png/ }));
		expect(screen.getByRole("dialog", { name: image.name })).toHaveClass("h-svh", "w-screen");
	} finally {
		client.mockRestore(); download.mockRestore(); hostServesMediaVersionsMock.mockReturnValue(false);
	}
});

it("retains image zoom, pan, pinch and native shortcuts when an Assets card opens expanded", async () => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	let shortcut: ((action: "in" | "out" | "reset") => void) | undefined;
	const onShortcut = vi.spyOn(aoBridge.artifactZoom, "onShortcut").mockImplementation((listener) => { shortcut = listener; return () => undefined; });
	const engaged = vi.spyOn(aoBridge.artifactZoom, "setEngaged");
	const user = userEvent.setup();
	const artifact: SessionArtifact = { kind: "file", name: "large.png", path: "large.png", rawUrl: "http://127.0.0.1:4000/host-a/large.png", size: 12, updatedAt: "2026-11-30T00:00:00Z", registered: true };
	renderView(<SessionArtifactsView hostId="host-a" session={session([artifact])} />);
	await user.click(screen.getByRole("button", { name: /^large.png/ }));
	const dialog = screen.getByRole("dialog");
	const image = within(dialog).getByRole("img") as HTMLImageElement;
	const box = image.parentElement!;
	for (const [key, value] of Object.entries({ clientWidth: 100, clientHeight: 100 })) Object.defineProperty(box, key, { configurable: true, value });
	for (const [key, value] of Object.entries({ naturalWidth: 1000, naturalHeight: 1000 })) Object.defineProperty(image, key, { configurable: true, value });
	const reset = within(dialog).getByRole("button", { name: "Reset zoom" });
	await user.click(within(dialog).getByRole("button", { name: "Zoom in" }));
	expect(image.style.transform).toContain("scale(1.1)");
	fireEvent.keyDown(dialog, { key: "=", code: "Equal", ...primaryModifier() });
	expect(reset).toHaveTextContent("125%");
	expect(engaged).toHaveBeenLastCalledWith(true);
	act(() => shortcut?.("in"));
	expect(image.style.transform).toContain("scale(1.5)");
	fireEvent.wheel(box, { deltaX: -10, deltaY: 0 });
	expect(image.style.transform).toMatch(/translate3d\(10px, 0px, 0(px)?\)/);
	fireEvent.wheel(box, { ctrlKey: true, deltaY: -25, clientX: 0, clientY: 0 });
	expect(reset).not.toHaveTextContent("150%");
	await user.click(reset);
	expect(image.style.transform).toBe("");
	await user.keyboard("{Escape}");
	expect(engaged).toHaveBeenLastCalledWith(false);
	onShortcut.mockRestore();
	engaged.mockRestore();
	vi.unstubAllEnvs();
});


it("clears an artifact menu's failed-download alert when the historical version changes", async () => {
	const save = vi.spyOn(aoBridge.remotes, "downloadArtifact").mockRejectedValue(new Error("Version unavailable"));
	try {
		const artifact = { name: "report.md", path: "report.md", updatedAt: "2026-12-03" };
		const menu = (version: number) => <ArtifactActionsMenu hostId="remote-1" session={{ id: "sess-1" }} artifact={artifact} downloadVersion={version} />;
		const view = renderView(menu(1));
		await userEvent.click(screen.getByRole("button", { name: "report.md" }));
		await userEvent.click(screen.getByRole("menuitem", { name: "Download" }));
		expect(await screen.findByRole("alert")).toHaveTextContent("Version unavailable");
		view.rerender(menu(2));
		expect(screen.queryByRole("alert")).toBeNull();
		view.rerender(menu(1));
		expect(screen.queryByRole("alert")).toBeNull();
		expect(save).toHaveBeenCalledTimes(1);
	} finally { save.mockRestore(); }
});

it("expires an artifact menu's failed-download alert without retrying", async () => {
	const save = vi.spyOn(aoBridge.remotes, "downloadArtifact").mockRejectedValue(new Error("Host disconnected"));
	try {
		renderView(<ArtifactActionsMenu hostId="remote-1" session={{ id: "sess-1" }} artifact={{ name: "report.md", path: "report.md", updatedAt: "2026-12-03" }} />);
		await userEvent.click(screen.getByRole("button", { name: "report.md" }));
		vi.useFakeTimers({ shouldAdvanceTime: true });
		await act(async () => { fireEvent.click(screen.getByRole("menuitem", { name: "Download" })); });
		expect(screen.getByRole("alert")).toHaveTextContent("Host disconnected");
		await act(async () => { await vi.advanceTimersByTimeAsync(5_000); });
		expect(screen.queryByRole("alert")).toBeNull();
		expect(save).toHaveBeenCalledTimes(1);
	} finally { save.mockRestore(); vi.useRealTimers(); }
});
