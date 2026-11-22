import { useState } from "react";
import { useTranslation } from "react-i18next";
import { useCloudAgentSwitch } from "../hooks/useCloudAgentSwitch";
import { useProviderSwitchCommand } from "../hooks/useConversation";
import { agentLabel } from "../lib/agent-options";
import { apiErrorMessage } from "../lib/api-client";
import { errorDetails } from "../lib/error-details";
import { useUiStore } from "../stores/ui-store";
import type { WorkspaceSession } from "../types/workspace";
import { AgentModelPicker, DismissButton, switchEffort, type PendingAgentSwitch } from "./chat/AgentSwitchPicker";
import { ProviderMark } from "./chat/ProviderMark";
import { useCloseMenu } from "./menu-model";
import { Button } from "./ui/button";

const NO_CHOICES = { models: [], modelLabel: "", efforts: [] };

/**
 * A terminal session tab's agent row, in either of the tab's menus. A picked
 * agent adds Switch and Cancel, since a terminal has no next message to wait
 * on; a successful switch closes the menu. The thin client also offers this
 * explicit action in a Chat tab's menu, alongside the composer's pending pick.
 * A Cloud session's switch is its interface transition to the picked agent,
 * among the agents its control plane can switch to.
 */
export function TerminalAgentPickerRow({
	session,
	hostId,
	blocked,
}: {
	session: WorkspaceSession;
	hostId?: string;
	/** The agent is working, so it cannot be replaced right now. */
	blocked: boolean;
}) {
	const { t } = useTranslation();
	const closeMenu = useCloseMenu();
	const [pending, setPending] = useState<PendingAgentSwitch>();
	const providerSwitch = useProviderSwitchCommand(session.id, hostId);
	const cloud = session.cloud;
	const cloudSwitch = useCloudAgentSwitch(cloud ? session : undefined);
	const showGlobalToast = useUiStore((state) => state.showGlobalToast);
	const agentSwitch = cloud
		? { projectId: session.workspaceId, cloudOrgId: cloud.orgId, pending, onPendingChange: setPending, agents: cloudSwitch.agents, harnessView: "cloud" as const }
		: { projectId: session.workspaceId, sessionKind: session.kind, hostId, pending, onPendingChange: setPending };
	const switchPending = cloud ? cloudSwitch.switching : providerSwitch.isPending;
	const switchNow = () => {
		if (!pending) return;
		const { harness: targetHarness, model, fastMode, ultracode, autoCompactWindow } = pending;
		const switched = cloud
			? cloudSwitch.start(pending)
			: providerSwitch.mutateAsync({ targetHarness, model, effort: switchEffort(pending), fastMode, ultracode, autoCompactWindow });
		void switched
			.then(() => { setPending(undefined); closeMenu(); })
			.catch((error) => showGlobalToast(t("agentSwitch.switchFailed"), apiErrorMessage(error), import.meta.env.VITE_AO_THIN_CLIENT === "1"
				? { tone: "error", placement: "top-center", durationMs: 0, dismissible: true, details: errorDetails(error) }
				: "error"));
	};
	const target = pending ? [agentLabel(pending.harness), pending.modelLabel].filter(Boolean).join(" · ") : "";
	// One bordered bar under the picked agent's settings: what it switches to, Switch, cancel.
	const footer = pending ? (
		<div className="mt-1 box-border flex h-10 shrink-0 items-center border-t border-border px-1.5 pt-1">
			<div role="status" className="flex h-7 min-w-0 flex-1 items-center gap-1.5 rounded-lg border border-border bg-interactive-active/50 pl-2 pr-1 text-xs text-foreground">
				<ProviderMark provider={pending.harness} className="size-3.5" />
				{/* The mark names the agent, so the model alone fits beside Switch. */}
				<span className="min-w-0 flex-1 truncate" title={target}>{pending.modelLabel ?? agentLabel(pending.harness)}</span>
				<Button
					type="button"
					disabled={blocked || switchPending || pending.resolving || Boolean(pending.unavailableReason)}
					title={blocked ? t("agentSwitch.busy") : t("agentSwitch.switchTerminalTo", { target })}
					onClick={switchNow}
					className="disabled:pointer-events-auto disabled:cursor-not-allowed"
					size="xs"
					variant="primary"
				>
					{switchPending ? t("agentSwitch.switchingNow") : t("agentSwitch.switchAction")}
				</Button>
				<DismissButton label={t("agentSwitch.cancel")} disabled={switchPending} onClick={() => setPending(undefined)} />
			</div>
		</div>
	) : null;
	return <AgentModelPicker confirmSwitch terminal={session.mode !== "chat"} currentHarness={session.provider} current={{ ...NO_CHOICES, modelLabel: agentLabel(session.provider) }} agentSwitch={agentSwitch} pendingFooter={footer} />;
}
