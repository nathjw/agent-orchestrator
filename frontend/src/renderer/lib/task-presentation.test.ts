import { expect, it } from "vitest";
import { taskProgress, reviewArchiveStatus, type TaskWorkflow } from "./task-presentation";
import type { WorkspaceSession } from "../types/workspace";

const session = { id: "task", taskType: "planning", status: "working", taskLifecycle: "open", activity: { state: "active" } } as WorkspaceSession;
const task: TaskWorkflow = { taskId: "task", lifecycle: "open", epoch: 1, revision: 1, outputReady: false, reviewAutoArchiveOnMerge: true, updatedAt: "2026-12-07" };

it("derives planning progress from delivery and acceptance rather than agent activity", () => {
	expect(taskProgress(session, task)).toBe("Planning");
	expect(taskProgress(session, { ...task, outputReady: true })).toBe("Output ready");
	expect(taskProgress(session, { ...task, outputReady: true, lifecycle: "completed" })).toBe("Completed");
	expect(taskProgress(session, { ...task, epoch: 2, outputReady: false })).toBe("Planning");
	expect(taskProgress({ ...session, taskType: "implementation" }, task)).toBeUndefined();
});

it.each(["pending", "running", "completed", "failed", "cancelled"] as const)("keeps review %s independent of lifecycle and agent activity", status => {
	const workflow = { ...task, reviewRequests: [{ id: "r", taskId: "task", requestId: "explicit", targetSha: "old", status, publish: false, createdAt: "2026-12-07" }] };
	expect(taskProgress({ ...session, taskType: "pr_review" }, workflow)).toBe(`Review ${status}`);
	expect(taskProgress({ ...session, taskType: "pr_review", status: "needs_input" }, workflow)).toBe("Needs input");
	expect(taskProgress({ ...session, taskType: "pr_review", taskAgentLocked: true }, workflow)).toBe("Locked");
	expect(taskProgress({ ...session, taskType: "pr_review", taskCostLimitReached: true }, workflow)).toBe("Cost limit reached");
	expect(taskProgress({ ...session, taskType: "pr_review" }, { ...workflow, lifecycle: "archived" })).toBe("Archived");
});

it("describes auto-archive without promising a merge or bypassing deferred guards", () => {
	expect(reviewArchiveStatus(task)).toBe("Auto-archive on confirmed merge");
	expect(reviewArchiveStatus({ ...task, reviewAutoArchiveOnMerge: false })).toBe("Auto-archive on merge: off");
	expect(reviewArchiveStatus({ ...task, reviewTarget: { state: "merged" } as TaskWorkflow["reviewTarget"] })).toMatch(/archive pending or deferred/);
	expect(reviewArchiveStatus({ ...task, reviewTarget: { state: "closed" } as TaskWorkflow["reviewTarget"] })).toMatch(/Closed without merge/);
});

it("shows held work before purpose progress and suspends review auto-archive", () => {
	for (const taskType of ["implementation", "planning", "pr_review"] as const) {
		expect(taskProgress({ ...session, taskType, taskLifecycle: "on_hold" })).toBe("On hold");
	}
	expect(reviewArchiveStatus({ ...task, lifecycle: "on_hold" })).toBe("On hold · Auto-archive suspended");
});
