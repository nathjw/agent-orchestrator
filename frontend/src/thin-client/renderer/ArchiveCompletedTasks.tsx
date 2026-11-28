import { useRef, useState } from "react";
import { ConfirmDialog } from "../../renderer/components/ConfirmDialog";
import { useTerminateSession } from "../../renderer/hooks/useTerminateSession";
import { useUiStore } from "../../renderer/stores/ui-store";
import type { WorkspaceSummary } from "../../renderer/types/workspace";
import { projectSessionGroups } from "./project-sessions";

export function ArchiveCompletedTasks({ workspace, hostId, hostLabel, connected, onClose }: {
	workspace?: WorkspaceSummary;
	hostId: string;
	hostLabel: string;
	connected: boolean;
	onClose: () => void;
}) {
	const archive = useTerminateSession();
	const running = useRef(false);
	const [progress, setProgress] = useState<{ done: number; total: number }>();
	const [error, setError] = useState("");
	const tasks = workspace?.hostId === hostId ? projectSessionGroups(workspace.sessions).completed : [];
	// SCM completion and sidebar placement cannot establish runtime inactivity.
	const completed = tasks.filter((session) => session.statusReadiness === "ready"
		&& (session.activity?.state === "idle" || session.activity?.state === "exited"));
	const confirm = async () => {
		if (running.current || !connected || completed.length === 0) return;
		running.current = true;
		setError("");
		setProgress({ done: 0, total: completed.length });
		const failures: string[] = [];
		let done = 0;
		// Serial requests keep the archive mutation's optimistic rollback snapshots
		// independent, and avoid flooding the host with workspace cleanup requests.
		for (const session of completed) {
			try {
				await archive.mutateAsync({ ...session, hostId });
			} catch (cause) {
				failures.push(`${session.title}: ${cause instanceof Error ? cause.message : "Could not archive task."}`);
			}
			setProgress({ done: ++done, total: completed.length });
		}
		running.current = false;
		setProgress(undefined);
		if (failures.length) {
			setError(`${completed.length - failures.length} of ${completed.length} tasks archived. Could not archive ${failures.length}: ${failures.join("; ")}`);
		} else {
			useUiStore.getState().showGlobalToast(`Archived ${completed.length} completed ${completed.length === 1 ? "task" : "tasks"}`, workspace?.name, "success");
			onClose();
		}
	};
	return <ConfirmDialog
		open
		title="Archive all completed tasks?"
		confirmLabel={progress ? `Archiving ${progress.done} of ${progress.total}…` : error ? "Retry remaining tasks" : "Archive all completed tasks"}
		busy={Boolean(progress)}
		busyLabel={progress ? `Archiving ${progress.done} of ${progress.total} completed tasks` : undefined}
		confirmDisabled={!connected || completed.length === 0}
		error={error || (!connected ? "Connect to this host before archiving tasks." : undefined)}
		description={<>
			<p>Archive {progress?.total ?? completed.length} completed {(progress?.total ?? completed.length) === 1 ? "task" : "tasks"} in <strong>{workspace?.name ?? "this project"}</strong> on <strong>{hostLabel}</strong>?</p>
			{tasks.length > completed.length && <p className="mt-2">Tasks whose activity cannot be verified are kept.</p>}
			<p className="mt-2">Task history and artifacts are kept. You can restore tasks from Archived sessions in the project menu. Dirty worktrees are protected.</p>
		</>}
		onOpenChange={(open) => { if (!open && !running.current) onClose(); }}
		onConfirm={() => void confirm()}
	/>;
}
