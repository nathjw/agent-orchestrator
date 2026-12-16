import { TimelineRow } from "../../renderer/components/chat/TimelineTimestamp";
import { useContext, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { ArrowUpRight, ChevronDown } from "../../renderer/components/app-icons";
import { ChatMarkdown, SessionLabelLink, useChatLinkWorkspaces } from "../../renderer/components/chat/ChatMarkdown";
import { cn } from "../../renderer/lib/utils";
import type { MessageIdentity, MessagePresentation } from "./message-row";

import { completeMessageText, messageIntent, type IntentContent } from "./message-intent";
import { MessageDetailsContext } from "./message-details-context";

export interface MessageRowProps {
	/** Retained carrier context, not an empty response or a per-report excerpt. */
	reportProjectionMissing?: boolean;
	id: string;
	text: string;
	originalText?: string;
	presentation?: MessagePresentation;
	/** Batch receipt, explicitly separate from this report's own unknown delivery. */
	carrierDelivery?: MessagePresentation["delivery"];
	pendingDelivery?: boolean;
	legacyIdentity?: MessageIdentity;
	/** Older hosts: queue/progress are positive evidence; absence proves nothing. */
	queued?: boolean;
	progress?: boolean;
	createdAt?: string;
	content?: unknown;
	envelope?: unknown;
	diagnostic?: string;
	children?: ReactNode;
	notice?: ReactNode;
 intentContent?: IntentContent;
 legacyState?: string;
 superseded?: boolean;
 actions?: ReactNode;
}

/** Read-only delivery presentation. No provider/turn lifecycle inference or per-row requests. */
export function MessageRow(props: MessageRowProps) {
	const { t, i18n } = useTranslation();
	const workspaces = useChatLinkWorkspaces();
	const savedDetails = useContext(MessageDetailsContext);
	const [expanded, setExpanded] = useState({ id: props.id, scope: savedDetails, open: savedDetails?.get(props.id) ?? false });
	const requestedOpen = expanded.id === props.id && expanded.scope === savedDetails ? expanded.open : savedDetails?.get(props.id) ?? false;
	const p = props.presentation;
	const outgoing = p?.direction === "outgoing";
	const metadata = p?.metadata;
	// Legacy report identity describes the author, never an outgoing recipient.
	const identity = outgoing ? metadata?.recipient : metadata?.subject ?? metadata?.sender ?? metadata?.emitter ?? props.legacyIdentity;
	const candidates = identity?.sessionId ? workspaces.filter((workspace) => !identity.projectId || workspace.id === identity.projectId)
		.flatMap((workspace) => workspace.sessions.filter((session) => session.id === identity.sessionId)) : [];
	const session = candidates.length === 1 ? candidates[0] : undefined;
	const projectId = identity?.projectId ?? session?.workspaceId;
	const name = identity?.displayName?.trim() || (session?.kind === "orchestrator" ? t("chat.messageRow.orchestrator") : session?.title?.trim()) || identity?.sessionId || t(identity?.kind === "daemon" ? "chat.messageRow.daemon" : outgoing ? metadata?.sourceKind === "worker_report" ? "chat.messageRow.projectOrchestrator" : "chat.messageRow.unknownRecipient" : "chat.messageRow.unknownAgent");
	const href = identity?.sessionId && projectId ? `ao://sessions/${encodeURIComponent(projectId)}/${encodeURIComponent(identity.sessionId)}` : undefined;
	const batch = !outgoing && Boolean(props.carrierDelivery);
	const delivery = (batch ? props.carrierDelivery : p?.delivery) ?? (props.progress ? { state: "recorded", recordedAt: props.createdAt } : props.queued ? { state: "queued", queuedAt: props.createdAt } : { state: "unknown" });
	// Outgoing never displays recipient input state, even on a malformed future record.
	const knownState = ["queued", "processed", "sent", "recorded", "failed", "cancelled", "unconfirmed", "unknown"].includes(delivery.state) ? delivery.state : "unknown";
	const state = outgoing && !["sent", "recorded", "failed", "cancelled", "unconfirmed", "unknown"].includes(delivery.state) ? "unconfirmed" : knownState;
	const pending = outgoing && state === "unconfirmed" && props.pendingDelivery;
	const confirming = !outgoing && !batch && state === "unconfirmed" && p?.delivery.evidence === "provider_input_pending";
	const deliveryStatus = t(confirming ? "chat.messageRow.confirming" : pending ? "chat.messageRow.pending" : state === "failed" && outgoing ? "chat.messageRow.failedSend" : `chat.messageRow.${state}` as "chat.messageRow.unknown");
	const status = batch ? ["unknown", "unconfirmed"].includes(state) ? t("chat.messageRow.batch") : t("chat.messageRow.batchStatus", { status: deliveryStatus }) : deliveryStatus;
	const direction = t(outgoing ? "chat.messageRow.to" : "chat.messageRow.from");
	const intent = metadata?.intent ?? (props.progress ? "progress" : "unknown");
	const intentKeys = { request: "request", guidance: "guidance", decision_request: "decision", answer: "answer", progress: "progress", report: "report", response_result: "result", combined_result: "combined", task_start_request: "taskStart", workflow_followup: "followup" } as const;
	const intentKey = Object.hasOwn(intentKeys, intent) ? intentKeys[intent as keyof typeof intentKeys] : "message";
	const label = `${direction} ${name} · ${status}`;
	const specialized = props.intentContent ?? (props.progress && !metadata ? { text: props.text } : messageIntent(props.text, metadata, props.legacyState));
	const attention = (!props.superseded && specialized.attention) || ["failed", "cancelled"].includes(state) || (state === "unconfirmed" && !pending && !confirming && !batch) || intent === "decision_request";
	const text = props.text;
	// Questions stay visible even when a sender supplied a less useful summary.
	const excerpt = props.reportProjectionMissing ? text : specialized.text;
	const emptyText = props.reportProjectionMissing ? "" : t("chat.intent.noResponse");
	const fullText = props.reportProjectionMissing ? text : completeMessageText(text, specialized.bodyText === "" ? emptyText : specialized.bodyText);
	const questionLines = [...new Set(text.split(/\n+/).filter((line) => /[?？]/.test(line)))];
	const preview = excerpt && questionLines.find(line => line.includes(excerpt)) || excerpt;
	const questions = questionLines.filter(line => !preview.includes(line)).join("\n");
	const showQuestions = Boolean(questions && !props.reportProjectionMissing && !specialized.attention && intent !== "decision_request");
	const canClamp = !props.reportProjectionMissing && !specialized.attention && intent !== "decision_request" && !/[?？]/.test(preview);
	const normalize = (value: string) => value.trim().replace(/\s+/g, " ");
	const compactText = [preview || emptyText, showQuestions ? questions : ""].filter(Boolean).join("\n");
	const hasAdditionalText = normalize(fullText || emptyText) !== normalize(compactText);
	const bodyId = useId();
	const bodyRef = useRef<HTMLDivElement>(null);
	const [previewHasFocus, setPreviewHasFocus] = useState(false);
	const [overflow, setOverflow] = useState({ text: preview, clipped: false });
	const hasDetails = hasAdditionalText || (canClamp && overflow.text === preview && overflow.clipped);
	const open = hasDetails && requestedOpen;
	const setOpen = (next: boolean) => {
		setExpanded({ id: props.id, scope: savedDetails, open: next });
		savedDetails?.set(props.id, next);
	};
	useLayoutEffect(() => {
		const node = bodyRef.current;
		if (!node || !canClamp) return;
		const measure = () => {
			if (!node.clientHeight) return; // Hidden rows have no reliable layout yet.
			const lineHeight = Number.parseFloat(getComputedStyle(node).lineHeight) || 20;
			const clipped = node.scrollHeight > (open || previewHasFocus ? lineHeight * 2 : node.clientHeight) + 1;
			setOverflow(current => current.text === preview && current.clipped === clipped ? current : { text: preview, clipped });
		};
		measure();
		if (typeof ResizeObserver === "undefined") return;
		const observer = new ResizeObserver(measure);
		observer.observe(node);
		if (node.firstElementChild) observer.observe(node.firstElementChild);
		return () => observer.disconnect();
	}, [preview, fullText, open, canClamp, previewHasFocus]);
	const times: [string, string | null | undefined][] = state === "sent" ? [["sent", delivery.sentAt]]
		: state === "recorded" ? [["recorded", delivery.recordedAt]]
		: state === "queued" ? [["queued", delivery.queuedAt]]
		: state === "processed" ? [["queued", delivery.queuedAt], ["processed", delivery.processedAt]] : [];
	const Icon = ArrowUpRight;
	return <TimelineRow id={props.id} at={props.createdAt} important><article data-testid="message-row" aria-label={label} className="my-2 min-w-0 rounded-md border border-border bg-surface px-3 py-2 text-sm [overflow-wrap:anywhere]">
		<div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
			<Icon aria-hidden="true" className={cn("size-3.5 shrink-0", !outgoing && "rotate-180")} />
			<span>{direction}</span>
			{href ? <SessionLabelLink href={href} className="font-medium text-foreground hover:underline">{name}</SessionLabelLink> : <span className="font-medium text-foreground">{name}</span>}
			<span>{t(`chat.messageRow.${intentKey}` as "chat.messageRow.message")}</span>
   {specialized.label && <span className={cn("font-medium", specialized.attention && !props.superseded && "text-status-needs-you")}>{t(specialized.label)}</span>}
			<span className={cn("font-medium", attention && "text-status-needs-you")} title={batch ? t("chat.messageRow.batchHelp") : state === "processed" ? t("chat.messageRow.processedHelp") : state === "recorded" ? t("chat.messageRow.recordedHelp") : undefined}>{status}</span>
			<span className="ml-auto flex flex-wrap gap-x-2 gap-y-1 tabular-nums">
				{times.map(([kind, value]) => { const date = value ? new Date(value) : undefined; const valid = date && !Number.isNaN(date.valueOf()); return <span key={kind} className="inline-flex gap-1">
					{state === "processed" && <span>{t(`chat.messageRow.${kind}` as "chat.messageRow.queued")}</span>}
					{valid ? <time dateTime={value ?? undefined} title={date.toLocaleString(i18n.language)}>{date.toLocaleTimeString(i18n.language, { hour: "2-digit", minute: "2-digit" })}</time> : <span>{t("chat.messageRow.timeUnavailable")}</span>}
				</span>; })}
			</span>
		</div>
		<div id={bodyId} data-testid="message-content" className="mt-1 space-y-2">
			{props.reportProjectionMissing && <p className="text-xs text-muted-foreground">{t("chat.intent.reportUnavailable")}</p>}
			<div ref={bodyRef} data-message-body
				onFocusCapture={() => {
					// Keep differing previews mounted: the focused control may exist only
					// in the summary, or move to a different Markdown node in the full body.
					if (hasAdditionalText) setPreviewHasFocus(true);
					else if (!open && canClamp && overflow.clipped) setOpen(true);
				}}
				onBlurCapture={event => { if (!event.currentTarget.contains(event.relatedTarget)) setPreviewHasFocus(false); }}
				className={cn(!open && !previewHasFocus && canClamp && "line-clamp-2")}>
				<ChatMarkdown text={(open ? fullText : preview) || emptyText} safeOrigin className="text-sm" />
			</div>
			{!open && showQuestions && <ChatMarkdown text={questions} safeOrigin className="text-sm" />}
			{props.diagnostic && <p className="whitespace-pre-wrap text-status-needs-you">{props.diagnostic.slice(0, 2000)}</p>}
			{specialized.diagnostic && <p className="whitespace-pre-wrap text-status-needs-you">{specialized.diagnostic}</p>}
			{specialized.explanation && <p className="text-xs text-muted-foreground">{t(specialized.explanation)}</p>}
			{props.superseded && <p className="text-xs text-muted-foreground">{t("chat.intent.superseded")}</p>}
			{specialized.children?.filter(child => child.outcome !== "completed").map(child => <p key={child.requestId} className="text-status-needs-you">{t("chat.intent.childIssue", { outcome: child.outcome || t("chat.intent.outcomeUnknown") })}</p>)}
			{specialized.childIssues?.map(issue => <p key={issue} className="text-status-needs-you">{issue}</p>)}
			<div data-message-attachments className="space-y-2 empty:hidden">
				{specialized.artifacts?.map(artifact => <div key={artifact.href}><ChatMarkdown text={`[${artifact.path.replace(/[\[\]\\]/g, "\\$&")}](${artifact.href})`} safeOrigin /></div>)}
				{specialized.artifactText && <ChatMarkdown text={specialized.artifactText} safeOrigin />}
				{props.children}
				{props.actions}
			</div>
			{props.notice}
		</div>
		{hasDetails && <button type="button" aria-expanded={open} aria-controls={bodyId} aria-label={t("chat.messageRow.detailsLabel", { message: label })}
			onClick={() => setOpen(!open)}
			className="mt-1 flex w-fit cursor-pointer items-center gap-1 rounded text-xs text-muted-foreground focus-visible:outline focus-visible:outline-2 focus-visible:outline-ring">
			<ChevronDown aria-hidden="true" className={cn("size-3 transition-transform", open && "rotate-180")} />{t("chat.messageRow.details")}
		</button>}
		<div hidden={hasDetails && !open} className="mt-2">
			<details data-message-diagnostics className="group/diagnostics text-xs text-muted-foreground">
				<summary className="flex w-fit cursor-pointer list-none items-center gap-1 rounded focus-visible:outline focus-visible:outline-2 focus-visible:outline-ring [&::-webkit-details-marker]:hidden"><ChevronDown aria-hidden="true" className="size-3 transition-transform group-open/diagnostics:rotate-180" />{t("chat.messageRow.diagnostics")}</summary>
				<div className="mt-2 space-y-2">
					{specialized.requestId && <p>{t("chat.intent.exactResult")} <code>ao work result {specialized.requestId}</code></p>}
					{specialized.children?.map(child => <p key={child.requestId}><code>ao work result {child.requestId}</code> · {child.outcome}</p>)}
					<pre className="max-h-80 overflow-auto whitespace-pre-wrap rounded bg-background p-2">{props.originalText ?? props.text}</pre>
					<pre className="max-h-80 overflow-auto whitespace-pre-wrap rounded bg-background p-2">{JSON.stringify({ presentation: p, carrierDelivery: props.carrierDelivery, pendingDelivery: props.pendingDelivery, identity, reportState: props.legacyState, content: props.content, envelope: props.envelope }, null, 2)}</pre>
				</div>
			</details>
		</div>
	</article></TimelineRow>;
}
