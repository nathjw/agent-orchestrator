import { useTranslation } from "react-i18next";
import type { ConversationActivity } from "../../types/conversation";
import { activityOrchestratorCommands } from "./orchestrator-commands";

/** Each requested invocation remains readable even when the tool body is closed. */
export function OrchestratorCommands({ activity }: { activity: ConversationActivity }) {
	const { t } = useTranslation();
	const commands = activityOrchestratorCommands(activity);
	if (commands.length === 0) return null;
	return (
		<ul aria-label={t("chat.aoCommands.label")} className="mb-1 ml-5 space-y-0.5 text-xs text-muted-foreground" title={t("chat.aoCommands.requestStatus")}>
			{commands.map((command, index) => (
				<li key={index} className="flex min-w-0 items-start gap-2">
					<span className="shrink-0 rounded border border-border px-1 text-micro">{t("chat.aoCommands.badge")}</span>
					<code className="min-w-0 whitespace-pre-wrap break-words [overflow-wrap:anywhere]">{command}</code>
				</li>
			))}
		</ul>
	);
}
