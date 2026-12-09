import { useQueryClient } from "@tanstack/react-query";
import { beginWorkspaceRefreshBatch, type WorkspaceRefreshBatch } from "../../renderer/lib/workspace-refresh-batch";
import { useRef, useState } from "react";
import { ConfirmDialog } from "../../renderer/components/ConfirmDialog";
import { useTerminateSession } from "../../renderer/hooks/useTerminateSession";
import { useUiStore } from "../../renderer/stores/ui-store";
import type { WorkspaceSummary } from "../../renderer/types/workspace";
import { projectSessionGroups } from "./project-sessions";

export function ArchiveCompletedTasks({ workspace, hostId, hostLabel, connected, onClose }: {
	workspace?: WorkspaceSummary; hostId: string; hostLabel: string; connected: boolean; onClose: () => void;
}) {
	const archive = useTerminateSession();
	const queryClient = useQueryClient();
	const running = useRef(false);
	const [progress, setProgress] = useState<{ done: number; total: number }>();
	const [error, setError] = useState("");
	const [retryIds, setRetryIds] = useState<ReadonlySet<string>>();
	const tasks = workspace?.hostId === hostId ? projectSessionGroups(workspace.sessions).completed
		.filter((task) => !task.taskParentId && task.hostId === hostId && task.workspaceId === workspace.id) : [];
	const candidates = retryIds ? tasks.filter((task) => retryIds.has(task.id)) : tasks;
	const confirm = async () => {
		if (running.current || !connected || !workspace || !candidates.length) return;
		let refreshBatch: WorkspaceRefreshBatch;
		try {
			refreshBatch = beginWorkspaceRefreshBatch(queryClient, hostId);
		} catch (cause) {
			setError(cause instanceof Error ? cause.message : "Could not start archive batch.");
			return;
		}
		running.current = true;
		setError("");
		const batch = [...candidates];
		setProgress({ done: 0, total: batch.length });
		const failures: { id: string; message: string }[] = [];
		let archived = 0;
		// The daemon checks completed under task ownership. A stale snapshot can
		// produce a conflict, but cannot stop newly reopened work.
		try {
			for (const [index, task] of batch.entries()) {
				try {
					await archive.mutateAsync({ ...task, onlyIfCompleted: true, refreshBatch });
					archived++;
				} catch (cause) {
					failures.push({ id: task.id, message: `${task.title}: ${cause instanceof Error ? cause.message : "Could not archive task."}` });
				}
				setProgress({ done: index + 1, total: batch.length });
			}
		} finally {
			await refreshBatch.finish();
		}
		running.current = false;
		setProgress(undefined);
		if (failures.length) {
			setRetryIds(new Set(failures.map(({ id }) => id)));
			setError(`${archived} of ${batch.length} tasks archived. ${failures.map(({ message }) => message).join("; ")}`);
		} else {
			useUiStore.getState().showGlobalToast(`Archived ${archived} completed ${archived === 1 ? "task" : "tasks"}`, workspace.name, "success");
			onClose();
		}
	};
	return <ConfirmDialog open title="Archive all completed tasks?"
		confirmLabel={progress ? `Archiving ${progress.done} of ${progress.total}…` : error ? "Retry remaining tasks" : "Archive all completed tasks"}
		busy={Boolean(progress)} busyLabel={progress ? `Archiving ${progress.done} of ${progress.total} completed tasks` : undefined}
		confirmDisabled={!connected || !candidates.length} error={error || (!connected ? "Connect to this host before archiving tasks." : "")}
		description={<>
			<p>Archive {progress?.total ?? candidates.length} completed tasks in <strong>{workspace?.name ?? "this project"}</strong> on <strong>{hostLabel}</strong>?</p>
			{retryIds && <p className="mt-2">Only failed tasks from this batch will be retried.</p>}
			<p className="mt-2">Task history and artifacts are kept. Restore reveals history; Resume starts work again. Dirty worktrees are protected.</p>
		</>}
		onOpenChange={(open) => { if (!open && !running.current) onClose(); }} onConfirm={() => void confirm()} />;
}
