import { useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import type { components } from "../../api/schema";
import { ConfirmDialog } from "../../renderer/components/ConfirmDialog";
import { useTerminateSession } from "../../renderer/hooks/useTerminateSession";
import { remoteSessionsQueryKey, remoteWorkspaceQueryKey, toWorkspaceSession } from "../../renderer/hooks/useWorkspaceQuery";
import { useUiStore } from "../../renderer/stores/ui-store";
import { clientForHost } from "../../renderer/lib/host-clients";
import { apiErrorException } from "../../renderer/lib/api-error-exception";
import type { WorkspaceSession, WorkspaceSummary } from "../../renderer/types/workspace";
import { projectSessionGroups } from "./project-sessions";

function safelyCompleted(session: WorkspaceSession) {
	return !session.taskParentId && projectSessionGroups([session]).completed.length > 0
		&& session.statusReadiness === "ready"
		&& (session.activity?.state === "idle" || session.activity?.state === "exited");
}

export function ArchiveCompletedTasks({ workspace, hostId, hostLabel, connected, onClose }: {
	workspace?: WorkspaceSummary;
	hostId: string;
	hostLabel: string;
	connected: boolean;
	onClose: () => void;
}) {
	const archive = useTerminateSession();
	const queryClient = useQueryClient();
	const running = useRef(false);
	const current = useRef({ workspace, hostId, connected });
	current.current = { workspace, hostId, connected };
	const [progress, setProgress] = useState<{ done: number; total: number }>();
	const [error, setError] = useState("");
	const [retryIds, setRetryIds] = useState<ReadonlySet<string>>();
	const tasks = workspace?.hostId === hostId ? projectSessionGroups(workspace.sessions).completed : [];
	// SCM completion and sidebar placement cannot establish runtime inactivity.
	const eligible = tasks.filter((session) => session.hostId === hostId && session.workspaceId === workspace?.id && safelyCompleted(session));
	const completed = retryIds ? eligible.filter((session) => retryIds.has(session.id)) : eligible;
	const confirm = async () => {
		if (running.current || !connected || !workspace || completed.length === 0) return;
		const projectId = workspace.id;
		const confirmedIds = completed.map((session) => session.id);
		const resolveCurrent = (id: string) => {
			const latest = current.current;
			if (!latest.connected || latest.hostId !== hostId || latest.workspace?.hostId !== hostId || latest.workspace.id !== projectId) return;
			const sources = [latest.workspace.sessions.find((session) => session.id === id)];
			// A refresh can finish before React delivers the new workspace props.
			// Check every available projection; stale views may only make us skip.
			const cached = queryClient.getQueryData<WorkspaceSummary[]>(remoteWorkspaceQueryKey(hostId));
			if (cached) sources.push(cached.find((item) => item.hostId === hostId && item.id === projectId)?.sessions.find((session) => session.id === id));
			const remote = queryClient.getQueryData<components["schemas"]["ControllersSessionView"][]>(remoteSessionsQueryKey(hostId));
			if (remote) {
				const session = remote.find((session) => session.id === id && session.projectId === projectId);
				sources.push(session ? { ...toWorkspaceSession(session, latest.workspace), hostId } : undefined);
			}
			if (sources.some((session) => !session || session.hostId !== hostId || session.workspaceId !== projectId || !safelyCompleted(session))) return;
			return sources.at(-1);
		};
		running.current = true;
		setError("");
		setProgress({ done: 0, total: confirmedIds.length });
		const failures: { id: string; message: string }[] = [];
		let done = 0;
		let archived = 0;
		let skipped = 0;
		let unsafeAgents = 0;
		// Serial requests keep the archive mutation's optimistic rollback snapshots
		// independent, and avoid flooding the host with workspace cleanup requests.
		for (const id of confirmedIds) {
			const session = resolveCurrent(id);
			if (!session) {
				skipped++;
			} else {
				try {
					const { data, error } = await clientForHost(hostId).GET("/api/v1/sessions/{sessionId}/task-agents", {
						params: { path: { sessionId: id } },
					});
					if (error || !Array.isArray(data?.agents)) throw apiErrorException(error, "Could not verify additional task agents.");
					// Roster reads can take time: verify the lead again after this await.
					const verified = resolveCurrent(id);
					if (!verified) {
						skipped++;
					} else if (!data.agents.every((agent) => agent.taskParentId === id && agent.projectId === projectId
						&& agent.kind === "worker" && !agent.taskAgentStopPending
						&& (agent.isTerminated || (agent.statusReadiness === "ready"
							&& (agent.activity?.state === "idle" || agent.activity?.state === "exited"))))) {
						skipped++;
						unsafeAgents++;
					} else {
						await archive.mutateAsync(verified);
						archived++;
					}
				} catch (cause) {
					failures.push({ id, message: `${session.title}: ${cause instanceof Error ? cause.message : "Could not archive task."}` });
				}
			}
			setProgress({ done: ++done, total: confirmedIds.length });
		}
		running.current = false;
		setProgress(undefined);
		const reason = unsafeAgents ? (unsafeAgents === skipped ? "with active or unverified additional agents"
			: "because their state changed or additional agents could not be verified as inactive") : "whose state changed";
		const kept = skipped ? `Kept ${skipped} ${skipped === 1 ? "task" : "tasks"} ${reason}.` : "";
		if (failures.length) {
			setRetryIds(new Set(failures.map(({ id }) => id)));
			setError(`${archived} of ${confirmedIds.length} tasks archived. ${kept ? `${kept} ` : ""}Could not archive ${failures.length}: ${failures.map(({ message }) => message).join("; ")}`);
		} else {
			useUiStore.getState().showGlobalToast(`Archived ${archived} completed ${archived === 1 ? "task" : "tasks"}`, [workspace.name, kept].filter(Boolean).join(" · "), archived ? "success" : "info");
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
			{tasks.length > eligible.length && <p className="mt-2">Tasks whose activity cannot be verified are kept.</p>}
			{retryIds && <p className="mt-2">Only failed tasks from this batch will be retried.</p>}
			<p className="mt-2">Additional agents are checked before archiving. Tasks with active or unverified agents are kept.</p>
			<p className="mt-2">Task history and artifacts are kept. You can restore tasks from Archived sessions in the project menu. Dirty worktrees are protected.</p>
		</>}
		onOpenChange={(open) => { if (!open && !running.current) onClose(); }}
		onConfirm={() => void confirm()}
	/>;
}
