import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ConfirmDialog } from "../../renderer/components/ConfirmDialog";
import { clientForHost } from "../../renderer/lib/host-clients";
import { apiErrorException } from "../../renderer/lib/api-error-exception";
import { useAgentStopStore } from "../../renderer/stores/agent-stop-store";
import { useUiStore } from "../../renderer/stores/ui-store";
import { workspaceQueryKeyForHost } from "../../renderer/hooks/useWorkspaceQuery";

export function AgentStopDialog() {
	const target = useAgentStopStore((state) => state.target);
	const close = useAgentStopStore((state) => state.close);
	const queryClient = useQueryClient();
	const [busy, setBusy] = useState(false);
	const [error, setError] = useState("");
	const stop = async () => {
		if (!target || busy) return;
		setBusy(true);
		setError("");
		try {
			const { label, hostId, ...body } = target;
			const { data, error: apiError, response } = await clientForHost(hostId).POST("/api/v1/sessions/stop-agents", { body });
			if (apiError || !data) throw apiErrorException(apiError, "Could not stop agents.");
			void queryClient.invalidateQueries({ queryKey: workspaceQueryKeyForHost(hostId) });
			void queryClient.invalidateQueries({
				predicate: (query) => /conversation|task-agents|review/.test(String(query.queryKey[0])) && query.queryKey.includes(hostId),
			});
			const failed = data.agents.filter((agent) => agent.state === "failed");
			if (failed.length) {
				const requestId = response.headers.get("x-request-id");
				setError(
					`${data.agents.length - failed.length} stopped or already stopped. ${failed.map((agent) => `${agent.sessionId}: ${agent.error ?? "Stop unconfirmed"}${agent.errorCode ? ` (${agent.errorCode})` : ""}`).join("\n")}${requestId ? `\nRequest: ${requestId}` : ""}`,
				);
			} else {
				useUiStore.getState().showGlobalToast(target.scope === "agent" ? "Agent stopped" : "Agents stopped", label);
				close();
			}
		} catch (cause) {
			setError(cause instanceof Error ? cause.message : "Could not stop agents.");
		} finally {
			setBusy(false);
		}
	};
	return (
		<ConfirmDialog
			open={Boolean(target)}
			title={target?.scope === "agent" ? "Stop agent?" : "Stop all agents?"}
			description={
				<>
					<strong>{target?.label}</strong>
					<p className="mt-2">
						Stop current and queued work{target?.scope === "agent" ? "." : ", including additional agents and reviewers."} Sessions,
						history, artifacts and workspaces are kept. Resume agents when you need them again.
					</p>
				</>
			}
			confirmLabel={target?.scope === "agent" ? "Stop agent" : "Stop all agents"}
			busy={busy}
			error={error}
			onConfirm={() => void stop()}
			onOpenChange={(open) => {
				if (!open) {
					close();
					setError("");
				}
			}}
		/>
	);
}
