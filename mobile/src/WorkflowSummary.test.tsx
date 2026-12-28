import { render } from "@testing-library/react";
import { expect, it } from "vitest";
import type { Workflow } from "./client";
import { WorkflowSummary } from "./WorkflowSummary";

it("keeps the phone summary compact beside the lifecycle and drops obsolete guidance", () => {
	const task: Workflow = { taskId: "lead", lifecycle: "on_hold", revision: 1, epoch: 1,
		updatedAt: "2026-01-01", outputReady: false, reviewAutoArchiveOnMerge: false,
		waitReason: "Task on hold", nextAction: "The workflow hasn’t started." };
	const { container, rerender } = render(<WorkflowSummary task={task} />);
	expect(container.querySelector("strong")?.textContent).toBe("Task on hold");
	expect(container.querySelector("p")?.textContent).toBe(task.nextAction);
	rerender(<WorkflowSummary task={{ ...task, workflowRun: "current", nextAction: "The workflow is paused." }} showLifecycle={false} />);
	expect(container.textContent).toBe("The workflow is paused.");
	rerender(<WorkflowSummary task={{ ...task, waitReason: "on_hold", nextAction: "Inspect task lifecycle" }} />);
	expect(container.textContent).toBe("Task on hold");
	const open = { ...task, lifecycle: "open" as const, workflowRun: "current" };
	rerender(<WorkflowSummary task={{ ...open, waitReason: "A decision is pending", nextAction: "Open Run to review the question." }} />);
	expect(container.querySelector("strong")?.textContent).toBe("A decision is pending");
	expect(container.querySelector("p")?.textContent).toBe("Open Run to review the question.");
	for (const waitReason of ["Task open", "unknown_rule", "$/steps/private", "disabled"]) {
		rerender(<WorkflowSummary task={{ ...open, waitReason, nextAction: undefined }} />);
		expect(container.textContent).toBe("Task open");
		expect(container.querySelector("p")).toBeNull();
	}
});
