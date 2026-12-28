import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState, useSyncExternalStore } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createHashHistory } from "@tanstack/react-router";
import { ThinBackNavigation } from "./BackNavigation";
import { Dialog, DialogContent, DialogTitle } from "../../renderer/components/ui/dialog";
import { artifactSessionGroups, artifactOwnerName, artifactTranscriptHref } from "./ArtifactLibrary";
import type { components } from "../../api/schema";
vi.mock("../../renderer/hooks/useHostConnection", () => ({
	useHostConnection: () => ({ baseUrl: "http://fixture.localhost" }),
}));
const mocks = vi.hoisted(() => ({ get: vi.fn(), download: vi.fn(), history: undefined as unknown as ReturnType<typeof createHashHistory> }));
vi.mock("@tanstack/react-router", async (original) => ({ ...await original<typeof import("@tanstack/react-router")>(), useRouter: () => ({ history: mocks.history }) }));
beforeEach(() => {
	mocks.get.mockReset();
	window.history.replaceState(null, "", "#/start");
	mocks.history = createHashHistory();
});
afterEach(() => { cleanup(); mocks.history.destroy(); });
vi.mock("../../renderer/lib/host-clients", async original => ({ ...await original<typeof import("../../renderer/lib/host-clients")>(), clientForSessionHost: () => ({ GET: mocks.get }) }));
vi.mock("../../renderer/lib/bridge", () => ({ aoBridge: { remotes: { previewUrl: vi.fn(), downloadArtifact: mocks.download } } }));
vi.mock("../../renderer/components/SessionArtifactsView", () => ({
	SessionArtifactsView: ({ session, request, renderBreadcrumb }: { session: { id: string }; request?: { path: string }; renderBreadcrumb?: () => React.ReactNode }) => <><div aria-label="Selected artifact">{session.id}: {request?.path}</div>{renderBreadcrumb?.()}</>,
}));
type Session = components["schemas"]["ControllersSessionView"];

it("indexes View transcript from an active file and preserves subsequent native Back order", async () => {
	const { ArtifactLibrary } = await import("./ArtifactLibrary");
	const child = { id: "child", projectId: "project", taskParentId: "lead", kind: "worker", artifactFiles: [{ path: "report.md", name: "report.md" }] };
	mocks.get.mockImplementation(async (path) => path.endsWith("task-agents") ? { data: { agents: [] } } : { data: { sessions: [child] } });
	const artifacts = "/host/host/project/project/artifacts";
	const transcript = "/host/host/project/project/session/lead?agent=child";
	mocks.history.push(artifacts); mocks.history.flush();
	function Routes() {
		const href = useSyncExternalStore((notify) => mocks.history.subscribe(notify), () => mocks.history.location.href);
		const [preview, setPreview] = useState(false);
		return href === artifacts ? <ArtifactLibrary hostId="host" projectId="project" owner="child" path="report.md" /> : <>
			<p>Transcript</p><button onClick={() => setPreview(true)}>Expand preview</button>
			<Dialog open={preview} onOpenChange={setPreview}><DialogContent aria-describedby={undefined}><DialogTitle>Preview</DialogTitle></DialogContent></Dialog>
		</>;
	}
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	render(<QueryClientProvider client={client}><ThinBackNavigation><Routes /></ThinBackNavigation></QueryClientProvider>);
	await screen.findByLabelText("Selected artifact");
	const user = userEvent.setup();
	await user.click(screen.getByRole("link", { name: "View transcript for child" }));
	await waitFor(() => expect(mocks.history.location.href).toBe(transcript));
	expect(mocks.history.location.state.__TSR_index).toBe(2);
	await user.click(screen.getByRole("button", { name: "Expand preview" }));
	expect(screen.getByRole("dialog", { name: "Preview" })).toBeVisible();
	await act(async () => mocks.history.back());
	await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
	// The router stays on the transcript while the browser restores the blocked Back.
	await waitFor(() => expect(window.location.hash).toBe(`#${transcript}`));
	expect(mocks.history.location.href).toBe(transcript);
	expect(mocks.history.location.state.__TSR_index).toBe(2);
	await act(async () => mocks.history.back());
	await screen.findByLabelText("Selected artifact");
	expect(mocks.history.location.href).toBe(artifacts);
	expect(mocks.history.location.state.__TSR_index).toBe(1);
	client.clear();
});
it.each(["project", undefined])("opens an explicitly linked archived agent artifact for %s without showing archived groups by default", async (projectId) => {
	const { render, screen } = await import("@testing-library/react");
	const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
	const { ArtifactLibrary } = await import("./ArtifactLibrary");
	const lead = { id: "lead", projectId, kind: "worker", artifactFiles: [] };
	const child = { ...lead, id: "child", taskParentId: "lead", taskAgentArchived: true, isTerminated: true, artifactFiles: [{ path: "report.md", name: "report.md" }] };
	mocks.get.mockImplementation(async path => path.endsWith("task-agents") ? { data: { agents: [child] } } : { data: { sessions: [lead] } });
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	const view = render(<QueryClientProvider client={client}><ArtifactLibrary hostId="host" projectId={projectId ?? "__standalone__"} owner="child" path="report.md" /></QueryClientProvider>);
	expect(await screen.findByLabelText("Selected artifact")).toHaveTextContent("child: report.md");
	expect(screen.getByRole("link", { name: "View transcript for child" })).toHaveAttribute("href", projectId ? "#/host/host/project/project/session/lead?agent=child" : "#/host/host/session/lead?agent=child");
	view.unmount(); client.clear(); mocks.get.mockReset();
});
it("keeps archived artifacts and groups agent output with its task, orchestrator first", () => {
	const make = (id: string, extra: Partial<Session> = {}): Session =>
		({
			id,
			kind: "worker",
			updatedAt: "2026-11-24T00:00:00Z",
			artifactFiles: [
				{ path: "report.md", name: "report.md", kind: "markdown", size: 10, updatedAt: "2026-11-24T00:00:00Z" },
			],
			...extra,
		}) as Session;
	const groups = artifactSessionGroups(
		[
			make("task-1", { artifactFiles: [] }),
			make("child-1", { taskParentId: "task-1", isTerminated: true, taskAgentArchived: true }),
			make("orch", { kind: "orchestrator" }),
			make("empty", { artifactFiles: [] }),
		],
		{ showArchived: true },
	);
	expect(groups.map((group) => group.parent.id)).toEqual(["orch", "task-1"]);
	expect(groups[1].agents[0]).toMatchObject({ id: "child-1", taskAgentArchived: true });
});

it("surfaces a standalone roster failure", async () => {
	const { render, screen } = await import("@testing-library/react");
	const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
	const { ArtifactLibrary } = await import("./ArtifactLibrary");
	const lead = { id: "standalone", kind: "worker", artifactFiles: [{ path: "report.md", name: "report.md" }] };
	mocks.get.mockImplementation(async path => path.endsWith("task-agents")
		? { error: { code: "TASK_REQUIRED", message: "Choose a project task" }, response: { status: 400 } }
		: { data: { sessions: [lead] } });
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	const view = render(<QueryClientProvider client={client}><ArtifactLibrary hostId="host" projectId="__standalone__" /></QueryClientProvider>);
	expect(await screen.findByText("Choose a project task", {}, { timeout: 3000 })).toBeVisible();
	view.unmount(); client.clear(); mocks.get.mockReset();
});

it("uses the daemon's bounded cursor pagination, retaining earlier pages", async () => {
	const { render, screen } = await import("@testing-library/react");
	const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
	const { ArtifactLibrary } = await import("./ArtifactLibrary");
	const { clientForSessionHost } = await import("../../renderer/lib/host-clients");
	const get = vi.mocked(clientForSessionHost("fixture").GET);
	get.mockResolvedValue({ data: { agents: [] } } as never);
	get.mockResolvedValueOnce({
		data: {
			sessions: [
				{
					id: "one",
					displayName: "First page",
					kind: "worker",
					updatedAt: "2026-11-24T00:00:00Z",
					artifactFiles: [{ path: "report.md", name: "report.md" }],
				},
			],
			nextCursor: "page-two",
		},
	} as never);
	get.mockResolvedValueOnce({ data: { sessions: [] } } as never);
	render(
		<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
			<ArtifactLibrary hostId="fixture" />
		</QueryClientProvider>,
	);
	expect(await screen.findByRole("heading", { name: "First page" })).toBeVisible();
	expect(get).toHaveBeenNthCalledWith(1, "/api/v1/sessions", { signal: expect.any(AbortSignal), params: { query: { limit: 200, cursor: undefined } } });
	expect(get).toHaveBeenNthCalledWith(2, "/api/v1/sessions", { signal: expect.any(AbortSignal), params: { query: { limit: 200, cursor: "page-two" } } });
});

it("hides archived owners and agents by default, including children of an archived worker", () => {
	const base = {
		id: "worker",
		kind: "worker",
		updatedAt: "2026-11-24",
		artifactFiles: [{ path: "report.md", name: "report.md" }],
	} as Session;
	const child = { ...base, id: "agent", taskParentId: "worker", taskAgentArchived: true };
	expect(artifactSessionGroups([base, child])[0].agents).toEqual([]);
	expect(
		artifactSessionGroups([
			{ ...base, isTerminated: true },
			{ ...child, taskAgentArchived: false },
		]),
	).toEqual([]);
	expect(
		artifactSessionGroups([{ ...base, isTerminated: true }, child], { showArchived: true })[0].agents,
	).toHaveLength(1);
});

it("uses Orchestrator and filters by its displayed name", () => {
	const owner = {
		id: "default-1",
		displayName: "default-1",
		kind: "orchestrator",
		updatedAt: "2026-11-24",
		artifactFiles: [{ name: "report.md", path: "report.md" }],
	} as Session;
	expect(artifactOwnerName(owner)).toBe("Orchestrator");
	expect(artifactSessionGroups([owner], { search: "Orchestrator" })).toHaveLength(1);
	expect(artifactSessionGroups([owner], { search: "missing" })).toEqual([]);
});

it("links transcripts to the owning remote session or agent tab", () => {
	expect(artifactTranscriptHref("remote A", { id: "scratch" } as Session)).toBe("#/host/remote%20A/session/scratch");
	expect(
		artifactTranscriptHref("remote A", { id: "research", projectId: "project A", taskParentId: "worker" } as Session),
	).toBe("#/host/remote%20A/project/project%20A/session/worker?agent=research");
});

it("downloads a library file without navigating away from the owning agent", async () => {
	const { ArtifactLibrary } = await import("./ArtifactLibrary");
	const parent = { id: "lead", projectId: "project", kind: "worker", updatedAt: "2026-12-01", artifactFiles: [] };
	const child = { ...parent, id: "child", taskParentId: "lead", artifactFiles: [{ path: "nested/report.md", name: "report.md" }] };
	mocks.get.mockImplementation(async path => path.endsWith("task-agents") ? { data: { agents: [child] } } : { data: { sessions: [parent] } });
	mocks.download.mockResolvedValue({ status: "saved" });
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	render(<QueryClientProvider client={client}><ArtifactLibrary hostId="host-b" projectId="project" /></QueryClientProvider>);
	await userEvent.click(await screen.findByRole("button", { name: "Download: report.md" }));
	expect(mocks.download).toHaveBeenCalledWith("host-b", { sessionId: "child", path: "nested/report.md" });
	expect(screen.queryByLabelText("Selected artifact")).toBeNull();
	client.clear();
});
