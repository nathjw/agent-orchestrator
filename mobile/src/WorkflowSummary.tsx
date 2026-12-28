import { taskSummary } from "../../frontend/src/renderer/lib/workflow-status";
import type { Workflow } from "./client";

export function WorkflowSummary({ task, showLifecycle = true }: { task: Workflow; showLifecycle?: boolean }) {
	const { title, detail } = taskSummary(task);
	// Summary and Planning already label held, completed and archived tasks.
	const repeated = !showLifecycle && task.lifecycle !== "open" &&
		["Task on hold", "Task complete", "Task archived"].includes(title);
	if (repeated) return detail ? <p>{detail}</p> : null;
	return <div><strong>{title}</strong>{detail && <p>{detail}</p>}</div>;
}
