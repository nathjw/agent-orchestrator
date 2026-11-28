import { expect, it } from "vitest";
import { archivedStandaloneSessions } from "./standalone-archive";
import { isScratchpadWorkspace, ownScratchpadWorkspaces, STANDALONE_PROJECT_KIND, STANDALONE_WORKSPACE_ID, type WorkspaceSession, type WorkspaceSummary } from "../types/workspace";

const session = (id: string, isTerminated = false): WorkspaceSession => ({
	id, workspaceId: STANDALONE_WORKSPACE_ID, workspaceName: "Scratchpad", title: id,
	provider: "claude-code", kind: "worker", status: "working", updatedAt: "", prs: [], isTerminated,
});
const workspaces: WorkspaceSummary[] = [
	{ id: "project", name: "Project", path: "/repo", kind: "single_repo", sessions: [session("project-session", true)] },
	{ id: STANDALONE_WORKSPACE_ID, name: "Scratchpad", path: "", kind: STANDALONE_PROJECT_KIND, hostId: "host-a", sessions: [session("active"), session("archived", true)] },
];

it("groups daemon standalone sessions separately from projects", () => {
	expect(workspaces.map(isScratchpadWorkspace)).toEqual([false, true]);
	expect(ownScratchpadWorkspaces(workspaces)).toEqual([workspaces[1]]);
});

it("lists only archived standalone sessions", () => {
	expect(archivedStandaloneSessions(workspaces).map((entry) => entry.id)).toEqual(["archived"]);
});
