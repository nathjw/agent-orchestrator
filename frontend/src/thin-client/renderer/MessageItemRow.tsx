import { OrchestratorCommands } from "../../renderer/components/chat/OrchestratorCommands";
import { WorkerUpdateRows, structuredReportUpdates } from "../../renderer/components/chat/WorkerUpdates";
import { SessionLabelLink } from "../../renderer/components/chat/ChatMarkdown";
import { useTranslation } from "react-i18next";
import { ConversationContentItems } from "../../renderer/components/chat/ConversationContentItems";
import { MessageRow } from "./MessageRow";
import { compactMessagePresentation, messageRowContent, pendingOutgoingMessage } from "./message-row";
import type { ConversationItem } from "../../renderer/types/conversation";
import { stagedAttachmentParts } from "../../renderer/components/chat/messageAttachments";
import { StagedAttachmentItems } from "../../renderer/components/chat/StagedAttachmentItems";
import { stripSteerSenderPrefix } from "../../renderer/components/chat/ChatTimelineItems";

export function MessageItemRow({ item, sessionId, apiBaseUrl }: { item: ConversationItem; sessionId?: string; apiBaseUrl?: string | null }) {
	const { t } = useTranslation();
	const presentation = compactMessagePresentation(item)!;
 const reports = structuredReportUpdates(item);
	const originalText = item.kind === "message" ? item.text : item.detail?.text ?? item.summary;
	const sender = presentation.metadata?.sender?.sessionId ?? (item.kind === "message" ? item.senderSessionId : item.detail?.senderSessionId);
	const { body, attachments } = stagedAttachmentParts(sender ? stripSteerSenderPrefix(originalText, sender) : originalText);
	const detail = item.kind === "activity" ? item.detail as Record<string, unknown> | undefined : undefined;
	const rawContent = item.kind === "message" ? item.content : item.detail?.content;
	const content = messageRowContent(rawContent);
	if (reports?.length) return <WorkerUpdateRows updates={reports} />;
 const subject = presentation.metadata?.subject;
 const taskLink = presentation.metadata?.sourceKind === "queue_notice" && subject?.sessionId && subject.projectId
  ? <SessionLabelLink href={`ao://sessions/${encodeURIComponent(subject.projectId)}/${encodeURIComponent(subject.sessionId)}`}>{t("chat.intent.viewTask")}</SessionLabelLink> : undefined;
 return <><MessageRow createdAt={item.createdAt} actions={taskLink} notice={item.kind === "activity" && item.detail?.deliveredBeforeDelete ? <p className="mt-1 text-xs text-muted-foreground">{t("chat.messageRow.receivedBeforeDelete")}</p> : undefined} id={item.id} presentation={presentation} text={body} originalText={originalText}
		pendingDelivery={pendingOutgoingMessage(item)} content={item.kind === "message" ? item.content : detail?.content} envelope={item.kind === "activity" ? { detail, replacedTools: item.messageTools } : item}
		diagnostic={typeof detail?.diagnostic === "string" ? detail.diagnostic : undefined}>
		<ConversationContentItems content={content} ariaLabel={t("chat.messageRow.attachments")} imageLabel={t("chat.messageRow.attachments")} />
		{sessionId && <StagedAttachmentItems paths={attachments} sessionId={sessionId} apiBaseUrl={apiBaseUrl ?? null} ariaLabel={t("chat.messageRow.attachments")} />}
	</MessageRow>
		{item.kind === "activity" && item.messageTools?.map(tool => <OrchestratorCommands key={tool.id} activity={tool} />)}
	</>;
}
