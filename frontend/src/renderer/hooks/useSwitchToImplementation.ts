import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { apiErrorException } from "../lib/api-error-exception";
import { clientForSessionHost } from "../lib/host-clients";
import { useUiStore } from "../stores/ui-store";
import type { WorkspaceSession } from "../types/workspace";
import { taskWorkflowKey } from "./useTaskWorkflow";
import { workspaceQueryKeyForHost } from "./useWorkspaceQuery";

export function useSwitchToImplementation(session?: WorkspaceSession) {
	const { t } = useTranslation();
	const cache = useQueryClient();
	const toast = useUiStore(state => state.showGlobalToast);
	const change = useMutation({
		mutationFn: async ({ hostId, sessionId }: { hostId: string; sessionId: string }) => {
			const client = clientForSessionHost(hostId);
			const params = { path: { sessionId } };
			const { data, error } = await client.GET("/api/v1/sessions/{sessionId}/workflow", { params });
			if (error || !data) throw apiErrorException(error);
			const result = await client.POST("/api/v1/sessions/{sessionId}/workflow/implement", {
				params, body: { expectedRevision: data.task.revision },
			});
			if (result.error || !result.data) throw apiErrorException(result.error);
			return result.data.task;
		},
		onSuccess: (task, { hostId, sessionId }) => {
			cache.setQueryData(taskWorkflowKey(sessionId, hostId), task);
			cache.setQueryData(["task-results", hostId, sessionId], task);
			toast(t("taskPresentation.switched"), t("taskPresentation.reloadInstructions"));
		},
		onError: error => toast(t("taskPresentation.switchFailed"), error.message, "error"),
		onSettled: (_, error, { hostId, sessionId }) => {
			void cache.invalidateQueries({ queryKey: workspaceQueryKeyForHost(hostId) });
			if (error) void cache.invalidateQueries({ queryKey: taskWorkflowKey(sessionId, hostId) });
		},
	});
	if (!session?.hostId || session.kind !== "worker" || session.taskParentId || session.taskType !== "planning" ||
		session.taskLifecycle !== "open" || session.isTerminated || session.taskOperationId) return null;
	const { hostId, id: sessionId } = session;
	const busy = session.hasActiveTaskAgent || session.activity?.state === "active" || session.activity?.state === "blocked" ||
		session.provisionState === "provisioning" || session.taskCostLimitReached;
	return {
		label: t("taskPresentation.switchToImplementation"),
		disabled: Boolean(busy || change.isPending),
		description: busy ? t("taskPresentation.switchWait") : undefined,
		onSelect: () => {
			if (window.confirm(t("taskPresentation.switchConfirm", { title: session.title }))) {
				change.mutate({ hostId, sessionId });
			}
		},
	};
}
