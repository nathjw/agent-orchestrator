import { render, screen, fireEvent, within } from "@testing-library/react";
import { describe, it, expect, vi, beforeEach } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ChatTaskResults, TaskResultsProvider, TaskResults } from "./TaskResults";
import { useUiStore } from "../stores/ui-store";
import { observeLinkForPreload } from "../lib/link-preload";
import { sessionUiKey } from "../lib/hosts";
import { resultEntries, evidenceGroups } from "../../../../packages/shared/artifacts/results";
import type { components } from "../../api/schema";
import { resolveResourceReference, type ResourceReference } from "../lib/artifact-reference";
import type { SessionArtifact } from "../types/workspace";
const { referenceMock, versionMock } = vi.hoisted(() => ({ referenceMock: vi.fn(), versionMock: vi.fn() }));
vi.mock("../lib/link-preload", () => ({ observeLinkForPreload: vi.fn() }));
vi.mock("../lib/use-artifact-reference", () => ({ useArtifactReference: referenceMock }));
vi.mock("../hooks/useHostConnection", () => ({ useConnectedHosts: () => ["host-a", "host-b"], useHostConnection: () => ({ baseUrl: "https://preview.test" }) }));
vi.mock("../hooks/useArtifactVersions", () => ({
	useArtifactVersion: versionMock,
	useArtifactVersions: () => ({ data: [{ version: 1, createdAt: "2026-12-07T00:00:00Z" }] }),
}));
vi.mock("./chat/ArtifactLinkMedia", () => ({ ArtifactLinkMedia: ({ children }: { children: import("react").ReactNode }) => <>{children}</> }));
beforeEach(() => {
	referenceMock.mockReset().mockReturnValue({ resolution: { status: "unavailable" }, retry: vi.fn() });
	versionMock.mockReset().mockReturnValue({ isPending: false, data: { content: "Saved report", createdAt: "2026-12-07T00:00:00Z" } });
});
vi.mock("./ArtifactDownloadButton", () => ({ ArtifactDownloadButton: ({ name }: { name: string }) => <button>Download {name}</button> }));
vi.mock("../lib/host-clients", () => ({
	baseUrlForHost: () => "https://preview.test",
	clientForSessionHost: () => ({
		GET: () => Promise.resolve({ data: { item: { id: "draft-1", title: "A proposal", draft: true, state: "pending" } } }),
	}),
}));
const ref = (reference: string) => ({
	kind: "artifact" as const,
	reference,
	sessionId: "owner",
	projectId: "project",
	artifactId: reference,
	version: 1,
});
const result = (count: number) => ({
	id: "result",
	current: true,
	presentationOnly: true,
	taskId: "owner",
	epoch: 0,
	summary: "Results",
	deliveredAt: "2026-12-07T00:00:00Z",
	references: [
		{
			...ref("comparison.html"),
			caption: "Comparison",
			supporting: Array.from({ length: count }, (_, i) => ({
				...ref(`capture-${i}.png`),
				caption: i === 0 ? "Before" : i === 1 ? "After" : `Capture ${i}`,
				group: i < 2 ? "Settings" : "",
			})),
		},
	],
});
const task = (count: number) =>
	({
		taskId: "owner",
		lifecycle: "open",
		outputReady: false,
		planningResults: [result(count)],
	}) as components["schemas"]["DomainTaskWorkflow"];
function mount(value: ReturnType<typeof task>) {
	return render(
		<QueryClientProvider client={new QueryClient()}>
			<TaskResults task={value} hostId="host-a" />
		</QueryClientProvider>,
	);
}
describe("Result hierarchy", () => {
	it.each([11, 13, 18])("keeps %i evidence references bounded and all discoverable", (count) => {
		mount(task(count));
		expect(screen.getByText("Primary result · Presented")).toBeVisible();
		expect(screen.getByText("Task: open")).toBeVisible();
		expect(screen.queryByText("Output ready")).not.toBeInTheDocument();
		expect(screen.getByRole("region", { name: "Settings" })).toHaveTextContent("Before");
		expect(screen.getByRole("button", { name: "Capture 4", hidden: true })).not.toBeVisible();
		const disclosure = screen.getByText(`Show all evidence (${count})`);
		fireEvent.click(disclosure);
		expect(screen.getByRole("button", { name: `Capture ${count - 1}` })).toBeVisible();
	});
	it("retains multiple primaries and keeps old revisions historical", () => {
		const first = result(1),
			second = { ...result(0), id: "new", references: [ref("comparison.html"), ref("plan.md")] };
		const entries = resultEntries([first, second]);
		expect(entries.current.map((x) => x.reference.reference)).toEqual(["comparison.html", "plan.md"]);
		expect(entries.history).toHaveLength(1);
		const value = task(0);
		value.planningResults = [first, second];
		mount(value);
		expect(screen.getAllByText("Primary result · Presented")).toHaveLength(2);
		expect(screen.getByText("Result history (1)")).toBeVisible();
	});
	it("groups by authored intent without filename heuristics", () => {
		expect(evidenceGroups([{ ...ref("after.png"), group: "Before" }, ref("report.md")]).map((x) => x.label)).toEqual([
			"Before",
			"Supporting evidence",
		]);
	});
	it("shows a saved conversation response without fabricating a file", () => {
		const value = task(0);
		value.planningResults![0].references = [
			{ kind: "response", reference: "message-126", sessionId: "child", projectId: "project", caption: "Findings" },
		];
		mount(value);
		expect(screen.getByRole("link", { name: "Findings" })).toHaveAttribute(
			"href",
			expect.stringContaining("host-a/project/project/session/owner?agent=child"),
		);
		expect(screen.getByText("child · Saved response")).toBeVisible();
	});
	it("reads the actual proposal and retains its draft identity", async () => {
		const value = task(0);
		value.planningResults![0].references = [{ kind: "proposal", reference: "draft-1", sessionId: "child", projectId: "project" }];
		mount(value);
		expect(await screen.findByRole("link", { name: "A proposal" })).toHaveAttribute("href", expect.stringContaining("queue?item=draft-1"));
		expect(screen.getByText(/draft-1 · Draft · Requires human approval/)).toBeVisible();
	});
	it("has no invented result for old sessions", () => {
		const value = task(0);
		value.planningResults = [];
		mount(value);
		expect(screen.queryByRole("region", { name: "Task results" })).toBeNull();
	});
});

function resolvedFiles(files: Pick<SessionArtifact, "id" | "path" | "name" | "kind">[]) {
	referenceMock.mockImplementation((reference: ResourceReference) => {
		const resolution = resolveResourceReference(reference, files.map(file => ({ ...file, size: 100, updatedAt: "2026-12-07T00:00:00Z" })));
		return { resolution, retry: vi.fn(), contentUrl: resolution.status === "resolved" ? `https://preview.test/${resolution.resource.path}?artifactVersion=1` : undefined };
	});
}
describe("Saved result access", () => {
	it("opens a saved briefing without loading remote images or preloading citations", () => {
		resolvedFiles([{ id: "brief.md", path: "brief.md", name: "brief.md", kind: "markdown" }]);
		const value = task(0);
		value.planningResults![0].references = [ref("brief.md")];
		const href = "https://github.com/example/project/pull/12";
		versionMock.mockReturnValue({ data: { content: `[Study](${href}) ![Tracker](https://example.org/pixel) ![Local](./private.png)` } });
		mount(value);
		fireEvent.click(screen.getByRole("button", { name: "brief.md" }));
		const dialog = within(screen.getByRole("dialog"));
		expect(dialog.getByRole("link", { name: "Study" })).toHaveAttribute("href", href);
		expect.soft(dialog.queryAllByRole("img")).toHaveLength(0);
		expect(observeLinkForPreload).not.toHaveBeenCalled();
	});
	it("opens saved media captions using the resolved version content URL", () => {
		resolvedFiles([{ id: "image-id", path: "renamed.png", name: "renamed.png", kind: "file" }]);
		const value = task(0);
		value.planningResults![0].references = [{ ...ref("old.png"), artifactId: "image-id", caption: "Saved capture" }];
		mount(value);
		fireEvent.click(screen.getByRole("button", { name: "Saved capture" }));
		const image = within(screen.getByRole("dialog")).getByRole("img", { name: "renamed.png" });
		expect(image).toHaveAttribute("src", "https://preview.test/renamed.png?artifactVersion=1&v=1");
	});
	it("cannot read a deleted artifact through a replacement at the same path", () => {
		const value = task(0);
		value.planningResults![0].references = [{ ...ref("report.md"), artifactId: "deleted-id", caption: "Old report" }];
		resolvedFiles([{ id: "replacement-id", path: "report.md", name: "report.md", kind: "markdown" }]);
		mount(value);
		expect(screen.getByRole("button", { name: "Old report" })).toBeDisabled();
		expect(screen.getByRole("button", { name: "View latest" })).toBeDisabled();
		fireEvent.click(screen.getByRole("button", { name: "Old report" }));
		expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Download Old report" })).not.toBeInTheDocument();
		expect(versionMock).not.toHaveBeenCalled();
	});
	it("closes saved reads when the resolved identity disappears while the dialog is open", () => {
		const value = task(0);
		value.planningResults![0].references = [{ ...ref("report.md"), artifactId: "deleted-id", caption: "Old report" }];
		resolvedFiles([{ id: "deleted-id", path: "report.md", name: "report.md", kind: "markdown" }]);
		const view = mount(value);
		fireEvent.click(screen.getByRole("button", { name: "Old report" }));
		expect(screen.getByRole("dialog")).toBeVisible();
		resolvedFiles([{ id: "replacement-id", path: "report.md", name: "report.md", kind: "markdown" }]);
		view.rerender(<QueryClientProvider client={new QueryClient()}><TaskResults task={value} hostId="host-a" /></QueryClientProvider>);
		expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Download Old report" })).not.toBeInTheDocument();
	});
});

function mountChat(value: ReturnType<typeof task>, hostId: string | undefined = "host-a") {
	const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
	client.setQueryData(["task-results", hostId, "owner"], value);
	return render(<QueryClientProvider client={client}>
		<TaskResultsProvider sessionId="owner" hostId={hostId}>
			<ChatTaskResults hostId={hostId} />
		</TaskResultsProvider>
	</QueryClientProvider>);
}
describe("Chat results bar", () => {
	it("counts distinct current primaries without mounting cards or evidence", () => {
		const value = task(18);
		value.planningResults!.push({ ...result(0), id: "new", references: [ref("comparison.html"), ref("plan.md")] });
		mountChat(value);
		expect(screen.getByRole("button", { name: "2 primary results View in inspector" })).toBeVisible();
		expect(screen.queryByRole("region", { name: "Task results" })).not.toBeInTheDocument();
		expect(screen.queryByText("Comparison")).not.toBeInTheDocument();
		expect(referenceMock).not.toHaveBeenCalled();
	});
	it.each([false, true])("opens this host's task inspector from an open=%s rail", (open) => {
		const key = sessionUiKey("owner", "host-b");
		const otherKey = sessionUiKey("owner", "host-a");
		useUiStore.getState().setInspectorView(key, "files");
		useUiStore.getState().setInspectorView(otherKey, "summary");
		useUiStore.getState().setInspectorOpen(open);
		mountChat(task(0), "host-b");
		fireEvent.click(screen.getByRole("button", { name: "1 primary result View in inspector" }));
		expect(useUiStore.getState().isInspectorOpen).toBe(true);
		expect(useUiStore.getState().inspectorSessions[key].view).toBe("artifacts");
		expect(useUiStore.getState().inspectorSessions[otherKey].view).toBe("summary");
	});
	it("keeps history discoverable without claiming current primary results", () => {
		const value = task(0);
		value.planningResults![0].current = false;
		mountChat(value);
		expect(screen.getByRole("button", { name: "Result history (1) View in inspector" })).toBeVisible();
	});
	it("renders nothing without results", () => {
		const value = task(0);
		value.planningResults = [];
		const { container } = mountChat(value);
		expect(container).toBeEmptyDOMElement();
	});
});
