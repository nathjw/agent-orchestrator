import { render, screen, fireEvent } from "@testing-library/react";
import { describe, it, expect, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { TaskResults } from "./TaskResults";
import { resultEntries, evidenceGroups } from "../../../../packages/shared/artifacts/results";
import type { components } from "../../api/schema";
vi.mock("../lib/use-artifact-reference", () => ({
	useArtifactReference: () => ({ resolution: { status: "unavailable" }, retry: vi.fn() }),
}));
vi.mock("./ArtifactDownloadButton", () => ({ ArtifactDownloadButton: ({ name }: { name: string }) => <button>Download {name}</button> }));
vi.mock("../lib/host-clients", () => ({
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
