import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import type { HarnessInUse } from "../../../hooks/useHarnessUpdates";
import { Pressable } from "../../ui/pressable";
import { workspaceQueryKeyForHost } from "../../../hooks/useWorkspaceQuery";
import { agentLabel, type AgentId } from "../../../lib/agent-options";
import { useNavigateToSession } from "../../../lib/navigate-to-session";
import type { WorkspaceSummary } from "../../../types/workspace";
import { useUiStore } from "../../../stores/ui-store";
import { ConfirmDialog } from "../../ConfirmDialog";

/** Explains why an update must wait and lists the sessions it waits for, each one link away. */
export function HarnessSessionsDialog({ agentId, inUse, hostId, onOpenChange }: {
	agentId: AgentId | null;
	inUse?: HarnessInUse;
	hostId?: string;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation();
	const queryClient = useQueryClient();
	const navigateToSession = useNavigateToSession();
	const closeSettings = useUiStore((state) => state.closeSettings);
	const workspaces = queryClient.getQueryData<WorkspaceSummary[]>(workspaceQueryKeyForHost(hostId)) ?? [];
	const ids = new Set(inUse?.sessionIds ?? []);
	const sessions = workspaces.flatMap((workspace) => workspace.sessions
		.filter((session) => ids.has(session.id))
		.map((session) => ({ session, projectId: workspace.id, projectName: workspace.name })));
	const agent = agentId ? agentLabel(agentId) : "";
	const open = (projectId: string, sessionId: string) => {
		onOpenChange(false);
		closeSettings();
		navigateToSession(projectId, sessionId, hostId);
	};
	return <ConfirmDialog
		open={agentId !== null && inUse !== undefined}
		title={t("settings.harness.sessionsUsingTitle", { agent })}
		description={inUse?.starting ? t("settings.harness.inUseStarting", { agent })
			: t("settings.harness.inUseBlocked", { count: inUse?.count ?? 0, agent })}
		confirmLabel={t("settings.harness.sessionsUsingDone")}
		cancelLabel={t("confirm.cancel")}
		onConfirm={() => onOpenChange(false)}
		onOpenChange={onOpenChange}
	>
		{inUse?.starting ? null : sessions.length === 0
			? <p className="text-control text-settings-muted">{t("settings.harness.sessionsUsingUnavailable")}</p>
			: <ul className="max-h-48 space-y-1 overflow-y-auto">
				{sessions.map(({ session, projectId, projectName }) => <li key={session.id}>
					<Pressable className="flex w-full items-baseline justify-between gap-3 rounded-md px-2 py-1 text-control hover:bg-muted" onClick={() => open(projectId, session.id)}>
						<span className="min-w-0 truncate font-medium text-settings-label">{session.title || session.id}</span>
						<span className="shrink-0 text-caption text-settings-muted">{projectName}</span>
					</Pressable>
				</li>)}
			</ul>}
	</ConfirmDialog>;
}
