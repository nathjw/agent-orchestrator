import { fileChangeFiles, type ConversationActivity, type DiffStatus } from "../../types/conversation";
import { activityCommandStep, fileBasename, pastTenseHoldsOnFailure, type CommandStep, type StepIcon } from "./activity-step";

/**
 * A step still under way. Claude Code reports a tool call as pending and then done,
 * with nothing in between, so a pending step is in progress too: "Reading a.ts",
 * not "Read a.ts", and "Deleting build" while it waits for approval.
 */
export function stepInProgress(activity: ConversationActivity): boolean {
	return activity.status === "running" || activity.status === "pending";
}

/**
 * Which form of a step's label to show. In progress reads in the present tense, and
 * so does a step that failed or stopped when its past tense would claim the result:
 * "Deleting build  failed", not "Deleted build  failed". "Ran tests  exit 1" is true
 * as it stands. `step` is absent for a file edit, whose past tense always claims it.
 */
export function stepTense(activity: ConversationActivity, step?: CommandStep): "live" | "done" {
	if (stepInProgress(activity)) return "live";
	const unfinished = activity.status === "failed" || activity.status === "cancelled" || activity.status === "recovered";
	return unfinished && !(step && pastTenseHoldsOnFailure(step)) ? "live" : "done";
}

/**
 * Split a summary into an action and a muted target, which is how the row scans:
 * what happened, then what it happened to ("Read" README.md, "Searched for" TODO).
 * A step still in progress says it in the present tense ("Reading"). Anything
 * without a natural split keeps its whole label.
 */
export function splitSummary(activity: ConversationActivity): { label: string; path?: string; pathTitle?: string; icon?: StepIcon } {
	if (activity.activityKind === "command") {
		const step = activityCommandStep(activity);
		return { label: step[stepTense(activity, step)], path: step.target, pathTitle: step.targetTitle ?? step.target, icon: step.icon };
	}
	const tense = stepTense(activity);
	const files = fileChangeFiles(activity);
	if (activity.activityKind === "file_change" && files.length === 1) {
		const status = files[0]!.status ?? "modified";
		// Basename sits in the chip next to the status verb; the full path is the hover.
		return {
			label: `${tense === "live" ? liveFileChangeVerb(status) : fileChangeVerb(status)} ${fileBasename(files[0]!.path)}`,
			icon: fileChangeIcon(status),
		};
	}
	// The provider sums up an edit of several files once it is done ("Edited 3 files");
	// while it is under way, the row says so itself.
	if (activity.activityKind === "file_change" && files.length > 1 && tense === "live") {
		const statuses = new Set(files.map((file) => file.status ?? "modified"));
		const verb = statuses.size === 1 ? liveFileChangeVerb([...statuses][0]!) : "Editing";
		return { label: `${verb} ${files.length} files`, icon: "write" };
	}
	if (activity.activityKind === "file_change") return { label: activity.summary, icon: "write" };
	return { label: activity.summary };
}

/** Match the daemon's file_change summary verbs (Created/Deleted/Renamed/Edited). */
export function fileChangeVerb(status: DiffStatus): string {
	switch (status) {
		case "added":
			return "Created";
		case "deleted":
			return "Deleted";
		case "renamed":
			return "Renamed";
		default:
			return "Edited";
	}
}

export function liveFileChangeVerb(status: DiffStatus): string {
	switch (status) {
		case "added":
			return "Creating";
		case "deleted":
			return "Deleting";
		case "renamed":
			return "Renaming";
		default:
			return "Editing";
	}
}

export function fileChangeIcon(status: DiffStatus): StepIcon {
	switch (status) {
		case "added":
			return "file-new";
		case "deleted":
			return "delete";
		case "renamed":
			return "move";
		default:
			return "write";
	}
}
