// Empty ID means a temporary folder. Null means Project is selected but
// the user hasn't picked one yet. Never submit that as a standalone run.
export type Workspace = string | null;
export type WorkspaceFields = { target: "standalone" } | { target: "worktree"; projectId: string };
type Support = { standalone: boolean; worktree: boolean; workspaceUpdates?: boolean; workspaceProjects?: Record<string, string> };
export type Repository = { name: string; relativePath: string; remote: string; branch: string; sha?: string };

export function workspaceFields(project: Workspace): WorkspaceFields {
	if (project === null) throw new Error("Choose a project.");
	return project ? { target: "worktree", projectId: project } : { target: "standalone" };
}

type ScheduleRecipient = {
	projectId: Workspace;
	prompt: string;
	harness?: string;
	accountId?: string;
	model?: string;
	approvalMode?: string;
};

// Mirror the host's checkpointChange for the fields these editors can change.
// Snapshot the generation when opening the dialog. A run can replace the
// checkpoint without changing the schedule revision.
export function scheduleReview(row: ScheduleRecipient & { checkpointName?: string; checkpointGeneration?: number }, next: ScheduleRecipient) {
	const switched = next.projectId !== row.projectId;
	const recipientChanged = (["harness", "accountId", "model", "approvalMode"] as const)
		.some(key => (next[key] ?? "") !== (row[key] ?? ""));
	if (!switched && (!row.checkpointName || !recipientChanged && next.prompt.trim() === row.prompt)) return;
	const generation = row.checkpointName ? row.checkpointGeneration ?? 0 : undefined;
	const effect = switched ? "will start empty in the new workspace" : "will be kept for the updated schedule";
	return {
		switched, generation,
		title: switched ? "Change workspace?" : "Keep checkpoint?",
		action: switched ? "Change workspace" : "Keep checkpoint",
		warning: row.checkpointName && `Checkpoint ${row.checkpointName} (generation ${generation}) ${effect}. Queued runs using the previous checkpoint will fail before a worker starts. Earlier runs keep their files.`,
	};
}

export function projectChoices(c?: Support) {
	if (c?.worktree !== true || !c.workspaceProjects || Array.isArray(c.workspaceProjects) || typeof c.workspaceProjects !== "object") return [];
	return Object.entries(c.workspaceProjects)
		.filter(([id, name]) => /^[a-z0-9][a-z0-9._-]*$/i.test(id) && !id.includes("..") && typeof name === "string")
		.map(([value, name]) => ({ value, label: name && name !== value ? name + " · " + value : value }));
}

export function workspaceIssue(c: Support, project: Workspace, original?: string) {
	if (project === null) return "Choose a project.";
	if (!project && !c.standalone) return "This host requires a project.";
	if (original !== undefined && project !== original && c.workspaceUpdates !== true)
		return "This host cannot change the workspace of a saved schedule.";
	if (project && (!c.worktree || (c.workspaceUpdates || project !== original) && !projectChoices(c).some(p => p.value === project)))
		return "This project is missing, archived or unavailable. Choose another project or No repository.";
	return undefined;
}

export function validRepositories(rows?: Repository[]): rows is Repository[] {
	return Array.isArray(rows) && rows.length > 0 && rows.every(r => r &&
		[r.name, r.relativePath, r.remote, r.branch].every(value => typeof value === "string" && value.trim()) &&
		(r.sha === undefined || typeof r.sha === "string"));
}

export function repositoryLabel(r: Repository, project: string) {
	return r.relativePath === "." ? project + " (root)" : r.name === r.relativePath ? r.name : r.name + " · " + r.relativePath;
}

export function setupFailure(run: { status: string; stage?: string }, project?: string) {
	return project && run.status === "failed" && (run.stage === "spawn" || run.stage === "provision")
		? "Workspace or agent setup failed. No agent start was confirmed. Check the branch, remote access and agent settings. Earlier checkouts are never reused."
		: undefined;
}

export const disposable = "Working files and local changes are discarded after each run. Save reports as artifacts.";
