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
	useMemories?: boolean;
	memoryScope?: string;
};

type DraftGrant = { markPending?: boolean; projectId: string; laneId: string; maxDrafts: number; expiresAt: string };
type Brief = { workerInstructions?: string; draftOnlyInstructions?: string };

// Keep the summary and the daemon's full brief on the same permission.
// A schedule edit already accounted for by Preview has no alternate brief.
function draftAccess<T extends DraftGrant>(grant: T | undefined, preview: Brief | undefined, draftOnly: boolean) {
	if (grant?.markPending && draftOnly) return {
		draftGrant: { ...grant, markPending: false },
		instructions: preview?.draftOnlyInstructions ?? preview?.workerInstructions,
	};
	return { draftGrant: grant, instructions: preview?.workerInstructions };
}

type Timer = { rrule: string; timezone: string };
type ScheduleSettings = ScheduleRecipient & Retention & { displayName: string; enabled: boolean; effort?: string };

// An explicit grant replaces the saved destination, including when host
// support changes and only the drafts-only fields can be sent. For an
// inherited grant, compare the settings the daemon will actually save.
export function editedDraftAccess<T extends DraftGrant>(
	saved: ScheduleSettings & Timer & { draftGrant?: T; trigger?: { kind: string } } | undefined,
	next: ScheduleSettings & { draftGrant?: T; savedFile: string | null }, scheduleEdited: boolean, preview?: Brief & Timer, submitted?: T,
) {
	if (submitted) return draftAccess(submitted, preview, false);
	if (!saved || saved.projectId !== next.projectId || !next.draftGrant?.markPending)
		return draftAccess(next.draftGrant, preview, true);
	// Cron and presets can resolve to the same anchored rule. Both editors
	// save the verified timer. Event edits have no timer preview.
	const scheduleChanged = preview && saved.trigger?.kind !== "event"
		? preview.rrule !== saved.rrule || preview.timezone !== saved.timezone
		: scheduleEdited;
	const changed = scheduleChanged || saved.enabled !== next.enabled || saved.displayName !== next.displayName.trim() ||
		saved.prompt !== next.prompt.trim() || (saved.checkpointName || "") !== (next.savedFile || "") ||
		!!saved.continueConversation !== !!next.continueConversation || !!saved.compactAfterSuccess !== !!next.compactAfterSuccess ||
		!!saved.useMemories !== !!next.useMemories ||
		(["harness", "accountId", "model", "effort", "approvalMode", "memoryScope"] as const)
			.some(key => (saved[key] ?? "") !== (next[key] ?? ""));
	return draftAccess(saved.draftGrant, preview, changed);
}

export function launchDraftAccess<T extends DraftGrant>(row: { enabled: boolean; draftGrant?: T }, action: string | undefined,
	run?: { automationOrigin?: boolean }, preview?: Brief, override?: boolean) {
	if (!row.enabled && row.draftGrant) return { draftGrant: undefined, instructions: undefined };
	if (action === "run-now" && row.draftGrant && override !== undefined)
		return draftAccess({ ...row.draftGrant, markPending: override }, preview, false);
	return draftAccess(row.draftGrant, preview, action === "release" || action === "retry" && !!run?.automationOrigin);
}

type Retention = { continueConversation?: boolean; compactAfterSuccess?: boolean; checkpointName?: string };

export function conversationSummary(row?: Retention, switched = false) {
	if (row?.continueConversation) {
		const policy = row.compactAfterSuccess ? " Compact after each run is on." : " Compact after each run is off.";
		return switched
			? { title: "Start a new conversation", detail: "Changing workspace clears the retained conversation. Later runs continue from the last successful run." + policy }
			: { title: "Continue conversation", detail: "Reuse the conversation from the last successful run. Provider context limits apply." + policy };
	}
	return { title: "New conversation", detail: row?.checkpointName && !switched
		? "No previous chat. The named file and any enabled AO memories are available." : "No previous chat or working files" };
}

// Mirror the host's checkpointChange for the fields these editors can change.
// Snapshot the generation when opening the dialog. A run can replace the
// checkpoint without changing the schedule revision.
export function scheduleReview(row: ScheduleRecipient & Retention & { checkpointGeneration?: number },
	next: ScheduleRecipient & { continueConversation?: boolean; compactAfterSuccess?: boolean; savedFile?: string | null }) {
	const switched = next.projectId !== row.projectId;
	const recipientChanged = (["harness", "accountId", "model", "approvalMode"] as const)
		.some(key => (next[key] ?? "") !== (row[key] ?? ""));
	const fileChanged = next.savedFile !== undefined && (next.savedFile || "") !== (row.checkpointName || "");
	const continuing = next.continueConversation ?? !!row.continueConversation;
	const modeChanged = continuing !== !!row.continueConversation;
	const retained = row.continueConversation || !!row.checkpointName;
	const memoryChanged = row.continueConversation && (!!next.useMemories !== !!row.useMemories ||
		(next.memoryScope ?? "") !== (row.memoryScope ?? ""));
	if (!switched && !modeChanged && !fileChanged && (!retained || !recipientChanged && !memoryChanged && next.prompt.trim() === row.prompt)) {
		// Compaction alone keeps the generation, but the host checks a queued
		// run's original compaction request against the policy at claim time.
		if (!continuing || !row.compactAfterSuccess || next.compactAfterSuccess !== false) return;
		return {
			switched, generation: undefined, title: "Turn off compaction?", action: "Turn off compaction",
			description: "Future runs will continue the saved conversation without compacting it. Earlier summaries cannot be undone.",
			warning: "While compaction is off, queued runs that requested it will fail before a worker starts.",
		};
	}
	const generation = retained || modeChanged || fileChanged ? row.checkpointGeneration ?? 0 : undefined;
	const effect = switched ? "will start empty in the new workspace" : fileChanged ? "will be cleared" : "will be kept for the updated schedule";
	const description = !continuing ? row.continueConversation ? "Turning off continuation clears the saved conversation. Future runs start a new conversation." : "Future runs start a new conversation."
		: !row.continueConversation ? "The first run starts without earlier messages. Later runs continue from the last successful run."
		: switched ? "Changing workspace clears the retained conversation. Later runs continue from the last successful run."
		: "Future runs will reuse the conversation from the last successful run.";
	const warning = [
		switched && retained && "Changing workspace starts a new generation without the previous conversation or file.",
		row.checkpointName && `Checkpoint ${row.checkpointName} (generation ${generation}) ${effect}.`,
		fileChanged && next.savedFile && `${next.savedFile} starts without a previous file.`,
		fileChanged && !next.savedFile && "Future runs will receive no file.",
		row.continueConversation && !switched && `Conversation checkpoint (generation ${generation}) ${continuing ? "will be kept for the updated schedule" : "will be cleared"}.`,
		!switched && continuing && row.continueConversation && row.useMemories && !next.useMemories &&
			"Turning off AO memories stops new memories from being added. It cannot remove information already in the conversation.",
		retained && "Queued runs using the previous checkpoint will fail before a worker starts.",
		row.checkpointName && "Earlier runs keep their files.",
	].filter(Boolean).join(" ");
	return {
		switched, generation, warning,
		description: description + " Earlier runs keep their original settings.",
		title: switched ? "Change workspace?" : modeChanged ? "Change conversation?" : fileChanged ? "Change file handoff?" : "Keep checkpoint?",
		action: switched ? "Change workspace" : modeChanged ? "Change conversation" : fileChanged ? "Change file handoff" : "Keep checkpoint",
	};
}

// Keep the confirmation ephemeral, including when retrying a lost receipt.
// Compose with the checkpoint decision so both consequences stay visible.
export function reviewSave(context: ReturnType<typeof scheduleReview>, pendingScope?: string) {
	if (!pendingScope) return context && { ...context, pendingScope: undefined };
	return { ...context, generation: context?.generation, switched: context?.switched, warning: context?.warning,
		title: "Allow moving to Pending?", action: "Allow and save", pendingScope,
		description: "Applies to future runs until revoked or expired. " + (context?.description ?? "") };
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
