import { expect, it } from "vitest";
import { artifactSessionGroups } from "./ArtifactLibrary";
import type { components } from "../../api/schema";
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
	const groups = artifactSessionGroups([
		make("task-1", { artifactFiles: [] }),
		make("child-1", { taskParentId: "task-1", isTerminated: true, taskAgentArchived: true }),
		make("orch", { kind: "orchestrator" }),
		make("empty", { artifactFiles: [] }),
	]);
	expect(groups.map((group) => group.parent.id)).toEqual(["orch", "task-1"]);
	expect(groups[1].agents[0]).toMatchObject({ id: "child-1", taskAgentArchived: true });
});
