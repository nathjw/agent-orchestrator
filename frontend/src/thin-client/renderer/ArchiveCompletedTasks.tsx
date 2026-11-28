import { useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { components } from "../../api/schema";
import { ConfirmDialog } from "../../renderer/components/ConfirmDialog";
import { useTerminateSession } from "../../renderer/hooks/useTerminateSession";
import { remoteSessionsQueryKey, remoteWorkspaceQueryKey, toWorkspaceSession, useRemoteHostWorkspacesQuery } from "../../renderer/hooks/useWorkspaceQuery";
import { Button } from "../../renderer/components/ui/button";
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

async function verifyAdditionalAgents(hostId: string, projectId: string, id: string, signal?: AbortSignal) {
	const { data, error } = await clientForHost(hostId).GET("/api/v1/sessions/{sessionId}/task-agents", {
		params: { path: { sessionId: id } }, signal,
	});
	if (error || !Array.isArray(data?.agents)) throw apiErrorException(error, "Could not verify additional task agents.");
	return data.agents.every((agent) => agent.taskParentId === id && agent.projectId === projectId
		&& agent.kind === "task_agent" && !agent.taskAgentStopPending
		&& (agent.isTerminated || (agent.statusReadiness === "ready" && agent.status !== "no_signal"
			&& (agent.activity?.state === "idle" || agent.activity?.state === "exited"))));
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
	// Keep detail data fresh while this dialog is open. An inactive snapshot must
	// not permanently veto newer sidebar data, including newly created tasks.
	const detail = useRemoteHostWorkspacesQuery(hostId, { enabled: connected, refetchOnMount: "always" });
	const tasks = workspace?.hostId === hostId ? projectSessionGroups(workspace.sessions).completed : [];
	// SCM completion and sidebar placement cannot establish runtime inactivity.
	const eligible = tasks.filter((session) => session.hostId === hostId && session.workspaceId === workspace?.id && safelyCompleted(session));
	const candidates = retryIds ? eligible.filter((session) => retryIds.has(session.id)) : eligible;
	const resolveCurrent = (id: string, projectId: string) => {
		const latest = current.current;
		if (!latest.connected || latest.hostId !== hostId || latest.workspace?.hostId !== hostId || latest.workspace.id !== projectId) return;
		const detailState = queryClient.getQueryState(remoteWorkspaceQueryKey(hostId));
		if (detailState?.status !== "success") return;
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
	const admission = useQuery({
		queryKey: ["bulk-archive-verification", hostId, workspace?.id, candidates.map((session) => session.id)],
		enabled: connected && !progress && candidates.length > 0,
		gcTime: 0,
		retry: false,
		queryFn: async ({ signal }) => {
			const allowed: string[] = [];
			const failures: string[] = [];
			for (const session of candidates) {
				try {
					if (await verifyAdditionalAgents(hostId, session.workspaceId, session.id, signal)) allowed.push(session.id);
				} catch (cause) {
					if (signal.aborted) throw cause;
					failures.push(`${session.title}: ${cause instanceof Error ? cause.message : "Could not verify additional agents."}`);
				}
			}
			return { allowed, failures };
		},
	});
	const checking = connected && !progress && (detail.isPending || detail.isFetching
		|| (candidates.length > 0 && (admission.isPending || admission.isFetching)));
	const completed = checking || detail.isError ? [] : candidates.filter((session) => admission.data?.allowed.includes(session.id)
		&& resolveCurrent(session.id, session.workspaceId));
	const verificationError = detail.isError ? "Could not refresh task activity. Retry verification."
		: admission.data?.failures.length ? `Could not verify additional agents for ${admission.data.failures.length} task(s). ${admission.data.failures.join("; ")}`
		: admission.isError ? "Could not verify additional agents. Retry verification." : "";
	const confirm = async () => {
		if (running.current || checking || !connected || !workspace || completed.length === 0) return;
		const projectId = workspace.id;
		const confirmedIds = completed.map((session) => session.id);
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
			const session = resolveCurrent(id, projectId);
			if (!session) {
				skipped++;
			} else {
				try {
					const agentsInactive = await verifyAdditionalAgents(hostId, projectId, id);
					// Roster reads can take time: verify the lead again after this await.
					const verified = resolveCurrent(id, projectId);
					if (!verified) {
						skipped++;
					} else if (!agentsInactive) {
						skipped++;
						unsafeAgents++;
					} else {
						await archive.mutateAsync({ ...verified, onlyIfCompleted: true });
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
		confirmLabel={progress ? `Archiving ${progress.done} of ${progress.total}…` : checking ? "Checking tasks…" : error ? "Retry remaining tasks" : "Archive all completed tasks"}
		confirmAriaLabel={checking ? "Archive all completed tasks" : undefined}
		busy={Boolean(progress)}
		busyLabel={progress ? `Archiving ${progress.done} of ${progress.total} completed tasks` : undefined}
		confirmDisabled={checking || !connected || completed.length === 0}
		error={error || (!connected ? "Connect to this host before archiving tasks." : verificationError)}
		description={<>
			<p>Archive {progress?.total ?? completed.length} completed {(progress?.total ?? completed.length) === 1 ? "task" : "tasks"} in <strong>{workspace?.name ?? "this project"}</strong> on <strong>{hostLabel}</strong>?</p>
			{!checking && tasks.length > completed.length && <p className="mt-2">Tasks that are active or cannot be verified as completed are kept.</p>}
			{retryIds && <p className="mt-2">Only failed tasks from this batch will be retried.</p>}
			<p className="mt-2">Additional agents are checked before archiving. Tasks with active or unverified agents are kept.</p>
			<p className="mt-2">Task history and artifacts are kept. You can restore tasks from Archived sessions in the project menu. Dirty worktrees are protected.</p>
		</>}
		onOpenChange={(open) => { if (!open && !running.current) onClose(); }}
		onConfirm={() => void confirm()}
	>
		{checking && <p role="status" className="text-sm text-muted-foreground">Checking task activity and additional agents…</p>}
		{!progress && !checking && (verificationError || candidates.length > completed.length) && <Button variant="secondary" size="sm" disabled={!connected}
			onClick={() => { void Promise.all([detail.refetch(), admission.refetch()]); }}>Retry verification</Button>}
	</ConfirmDialog>;
}
