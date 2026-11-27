import { useState } from "react";
import { create } from "zustand";
import { useMutation, useMutationState, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Brain, RotateCcw } from "../../renderer/components/app-icons";
import { ConfirmDialog } from "../../renderer/components/ConfirmDialog";
import type { MenuEntry } from "../../renderer/components/menu-model";
import { conversationQueryKey } from "../../renderer/hooks/useConversation";
import { workspaceQueryKeyForHost } from "../../renderer/hooks/useWorkspaceQuery";
import { apiErrorCode, apiErrorMessage, apiErrorRequestId } from "../../renderer/lib/api-client";
import { clientForHost } from "../../renderer/lib/host-clients";
import { sessionUiKey } from "../../renderer/lib/hosts";
import { sessionNavigateTarget } from "../../renderer/lib/navigate-to-session";
import { openRemoteOrchestrator } from "../../renderer/lib/remote-orchestrator";
import { OrchestratorSpawnError } from "../../renderer/lib/spawn-orchestrator";
import { useUiStore } from "../../renderer/stores/ui-store";
import type { WorkspaceSession } from "../../renderer/types/workspace";

type ResetTarget = { hostId: string; projectId: string; sessionId: string };

// Keep confirmation and failures outside the menu's mount lifetime.
export const useOrchestratorResetStore = create<{
	target?: ResetTarget;
	request: (target: ResetTarget) => void;
	close: () => void;
}>((set) => ({ request: (target) => set({ target }), close: () => set({ target: undefined }) }));

export function useOrchestratorContextEntries(session?: WorkspaceSession): MenuEntry[] {
	const queryClient = useQueryClient();
	const mutationKey = ["orchestrator-remind", session?.hostId, session?.id];
	const pending = useMutationState({ filters: { mutationKey, exact: true, status: "pending" } }).length > 0;
	const resetting = useUiStore((state) => Boolean(session && state.restartingProjectIds.has(sessionUiKey(session.workspaceId, session.hostId))));
	const remind = useMutation({
		mutationKey,
		mutationFn: async () => {
			if (!session?.hostId) throw new Error("Choose a connected host.");
			const { error } = await clientForHost(session.hostId).POST("/api/v1/orchestrators/{id}/remind", {
				params: { path: { id: session.id } },
			});
			if (error) {
				throw new Error([apiErrorMessage(error), apiErrorCode(error), apiErrorRequestId(error)].filter(Boolean).join(" · "));
			}
		},
		onSuccess: () => {
			useUiStore.getState().showGlobalToast("Orchestrator reminder sent", "Instructions will be applied after any current turn finishes.");
			void queryClient.invalidateQueries({ queryKey: conversationQueryKey(session!.id, session!.hostId) });
		},
		onError: (error) => useUiStore.getState().showGlobalToast("Could not remind orchestrator", error.message, "error"),
	});
	if (!session?.hostId || session.cloud || session.kind !== "orchestrator" || session.isTerminated) return [];
	const target: ResetTarget = { hostId: session.hostId, projectId: session.workspaceId, sessionId: session.id };
	return [
		{
			kind: "item", id: "orchestrator-remind", label: "Remind orchestrator", icon: <Brain aria-hidden="true" />,
			disabled: pending || resetting,
			onSelect: () => {
				if (!queryClient.isMutating({ mutationKey, exact: true })) remind.mutate();
			},
		},
		{
			kind: "item", id: "orchestrator-reset", label: "Reset orchestrator…", icon: <RotateCcw aria-hidden="true" />,
			disabled: pending || resetting,
			onSelect: () => useOrchestratorResetStore.getState().request(target),
		},
	];
}

export function OrchestratorResetDialog() {
	const target = useOrchestratorResetStore((state) => state.target);
	const close = useOrchestratorResetStore((state) => state.close);
	const queryClient = useQueryClient();
	const navigate = useNavigate();
	const [busy, setBusy] = useState(false);
	const [error, setError] = useState("");
	const reset = async () => {
		if (!target || busy) return;
		setBusy(true);
		setError("");
		const { hostId, projectId } = target;
		useUiStore.getState().setProjectRestarting(projectId, true, hostId);
		try {
			const id = await openRemoteOrchestrator(hostId, projectId, undefined, undefined, true, "restart");
			close();
			void navigate(sessionNavigateTarget(projectId, id, hostId));
		} catch (cause) {
			setError(cause instanceof OrchestratorSpawnError
				? [cause.message, cause.code, cause.requestId].filter(Boolean).join(" · ")
				: cause instanceof Error ? cause.message : "Could not reset orchestrator.");
		} finally {
			void queryClient.invalidateQueries({ queryKey: workspaceQueryKeyForHost(hostId) });
			useUiStore.getState().setProjectRestarting(projectId, false, hostId);
			setBusy(false);
		}
	};
	return <ConfirmDialog
		open={Boolean(target)} title="Reset orchestrator?" confirmLabel="Reset orchestrator" destructive
		description={<>
			Start a fresh orchestrator conversation with this project’s configured agent and current instructions.
			<p className="mt-2">The current orchestrator will stop and its context will be replaced. Previous conversation history remains available in archived sessions.</p>
		</>}
		busy={busy} busyLabel="Resetting…" error={error}
		onConfirm={() => void reset()}
		onOpenChange={(open) => { if (!open) { close(); setError(""); } }}
	/>;
}
