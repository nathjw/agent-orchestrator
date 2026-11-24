import { expect, it, vi } from "vitest";
import { artifactSessionGroups, artifactOwnerName, artifactTranscriptHref } from "./ArtifactLibrary";
import type { components } from "../../api/schema";
vi.mock("../../renderer/hooks/useHostConnection", () => ({
	useHostConnection: () => ({ baseUrl: "http://fixture.localhost" }),
}));
const mocks = vi.hoisted(() => ({ get: vi.fn() }));
vi.mock("../../renderer/lib/host-clients", () => ({ clientForSessionHost: () => ({ GET: mocks.get }) }));
vi.mock("../../renderer/lib/bridge", () => ({ aoBridge: { remotes: { previewUrl: vi.fn() } } }));
type Session = components["schemas"]["ControllersSessionView"];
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

it("uses the daemon's bounded cursor pagination, retaining earlier pages", async () => {
	const { render, screen } = await import("@testing-library/react");
	const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
	const { ArtifactLibrary } = await import("./ArtifactLibrary");
	const { clientForSessionHost } = await import("../../renderer/lib/host-clients");
	const get = vi.mocked(clientForSessionHost("fixture").GET);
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
	expect(get).toHaveBeenNthCalledWith(1, "/api/v1/sessions", { params: { query: { limit: 200, cursor: undefined } } });
	expect(get).toHaveBeenNthCalledWith(2, "/api/v1/sessions", { params: { query: { limit: 200, cursor: "page-two" } } });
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
