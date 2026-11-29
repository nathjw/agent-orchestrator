import { useTranslation } from "react-i18next";
import { ConversationContentItems } from "../../renderer/components/chat/ConversationContentItems";
import { MessageRow } from "./MessageRow";
import { compactMessagePresentation, messageRowContent } from "./message-row";
import type { ConversationItem } from "../../renderer/types/conversation";
import { stagedAttachmentParts } from "../../renderer/components/chat/messageAttachments";
import { StagedAttachmentItems } from "../../renderer/components/chat/StagedAttachmentItems";
import { stripSteerSenderPrefix } from "../../renderer/components/chat/ChatTimelineItems";

export function MessageItemRow({ item, sessionId, apiBaseUrl }: { item: ConversationItem; sessionId?: string; apiBaseUrl?: string | null }) {
	const { t } = useTranslation();
	const presentation = compactMessagePresentation(item)!;
	const originalText = item.kind === "message" ? item.text : item.detail?.text ?? item.summary;
	const sender = presentation.metadata?.sender?.sessionId;
	const { body, attachments } = stagedAttachmentParts(sender ? stripSteerSenderPrefix(originalText, sender) : originalText);
	const detail = item.kind === "activity" ? item.detail as Record<string, unknown> | undefined : undefined;
	const rawContent = item.kind === "message" ? item.content : item.detail?.content;
	const content = messageRowContent(rawContent);
	return <MessageRow notice={item.kind === "activity" && item.detail?.deliveredBeforeDelete ? <p className="mt-1 text-xs text-muted-foreground">{t("chat.messageRow.receivedBeforeDelete")}</p> : undefined} id={item.id} presentation={presentation} text={body} originalText={originalText}
		content={item.kind === "message" ? item.content : detail?.content} envelope={item.kind === "activity" ? { detail, replacedTools: item.messageTools } : item}
		diagnostic={typeof detail?.diagnostic === "string" ? detail.diagnostic : undefined}>
		<ConversationContentItems content={content} ariaLabel={t("chat.messageRow.attachments")} imageLabel={t("chat.messageRow.attachments")} />
		{sessionId && <StagedAttachmentItems paths={attachments} sessionId={sessionId} apiBaseUrl={apiBaseUrl ?? null} ariaLabel={t("chat.messageRow.attachments")} />}
	</MessageRow>;
}
