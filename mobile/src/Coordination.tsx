import { useState, type ReactNode } from "react";
import { ArrowDownLeft, ArrowUpRight, ChevronDown } from "lucide-react";
import { messageIntent, supportsMessageIntent } from "../../frontend/src/thin-client/renderer/message-intent";
import { compactMessagePresentation, messageDelivery, messageIntentLabel, pendingOutgoingMessage,
	type MessagePresentation } from "../../frontend/src/thin-client/renderer/message-row";
import { forgeURL } from "../../packages/shared/chat/pull-request-automation";
import { parseSessionLink } from "../../packages/shared/artifacts/links";
import type { Activity, Message } from "./conversation";
import type { Clock } from "./ChatTime";
import { ArtifactLinks, type ReportLink, type useEvidence } from "./Evidence";
import { createMarkdownRenderer, Markdown } from "./Markdown";
import { ReadBody } from "./ReplyReader";
import { string } from "./interaction";

type Item = Message | Activity;
type Metadata = NonNullable<MessagePresentation["metadata"]>;
type Report = NonNullable<MessagePresentation["reports"]>[number];
type Projection = Pick<MessagePresentation, "delivery" | "direction" | "reports" | "embedded" | "reportsTruncated"> & { metadata: Metadata };

// Activity detail is open JSON. Check the fields consumed by the shared formatters
// before interpreting even a v1 envelope. Unsupported data keeps its ordinary row.
function validMetadata(m?: Metadata | null): m is Metadata {
	if (!m || !supportsMessageIntent(m) || !m.emitter) return false;
	const fields = [m.summary, m.reportId, m.reportState, m.requestId, m.requestedTurnOutcome, m.result?.diagnostic,
		m.pause?.checkpoint, m.pause?.reason, m.pause?.continuation, m.pause?.state, m.workflow?.state, m.workflow?.title, m.workflow?.reason];
	for (const id of [m.emitter, m.recipient, m.subject, m.sender]) {
		if (id && (!["session", "daemon"].includes(id.kind) ||
			[id.sessionId, id.projectId].some(value => typeof value === "string" && /[\ud800-\udfff]/u.test(value)))) return false;
		fields.push(id?.displayName, id?.sessionId, id?.projectId);
	}
	const result = m.result;
	return fields.every(v => v === undefined || typeof v === "string") &&
		(result === undefined || typeof result?.text === "string" &&
			(result.artifacts === undefined || Array.isArray(result.artifacts) && result.artifacts.every(a => typeof a?.href === "string")) &&
			(result.children === undefined || Array.isArray(result.children) && result.children.every(c =>
				typeof c?.requestId === "string" && (c.outcome === undefined || typeof c.outcome === "string"))));
}

export function coordination(item: Item): Projection | undefined {
	const p = item.presentation;
	const d = item.kind === "activity" ? item.detail : undefined;
	if (item.kind === "message" ? item.role !== "user" || item.authoredByUser || item.origin === "provider" :
		!["system", "ao_action"].includes(item.activityKind) || d?.authoredByUser) return;
	const human = (item.kind === "message" ? item.origin : d?.origin) === "human";
	if (p) {
		const kind = item.kind === "message" ? "conversation_message" : "conversation_activity";
		const m = p.metadata;
		const field = p.embedded ? "presentation.reports" : item.kind === "activity" ? "detail.text" : "text";
		const direction = item.kind === "activity" && item.activityKind === "ao_action" ? "outgoing" : "incoming";
		if (p.version !== 1 || p.direction !== direction || !validMetadata(m) || p.source?.kind !== kind || p.source.id !== item.id ||
			p.text?.kind !== kind || p.text.id !== item.id ||
			(p.text.field && p.text.field !== field) ||
			!p.delivery || typeof p.delivery.state !== "string" ||
			(p.embedded !== undefined && typeof p.embedded !== "boolean")) return;
		// InitialChatPrompt uses human origin for retries. Only the incoming
		// assignment's recorded session sender can override that origin.
		const assignment = item.kind === "message" && m.sourceKind === "agent_message" && m.intent === "task_start_request" &&
			m.sender?.kind === "session" && string(m.sender.sessionId) && (!item.senderSessionId || item.senderSessionId === m.sender.sessionId);
		if (p.embedded ? m.sourceKind !== "worker_report" || !human : (human && !assignment) || !compactMessagePresentation(item)) return;
		if (m.sources !== undefined && (!Array.isArray(m.sources) || m.sourceKind !== "worker_report" ||
			!m.sources.every(s => validMetadata(s) && s.sourceKind === "worker_report" && string(s.reportId)))) return;
		if (p.reports !== undefined && (!Array.isArray(p.reports) || !p.reports.every(r => typeof r?.text === "string" &&
			typeof r.id === "string" && (r.outputs === undefined || Array.isArray(r.outputs) && r.outputs.every(o => typeof o?.reference === "string" && !/[\ud800-\udfff]/u.test(o.reference)))))) return;
		return { ...p, metadata: m };
	}
	if (human) return;
	if (item.kind === "message" && validMetadata(item.messageMetadata) && !item.messageMetadata.sources)
		return { direction: "incoming", metadata: item.messageMetadata, delivery: { state: "unknown" } };
	// Passive checkpoint records have no input receipt or message projection.
	if (item.kind === "activity" && item.activityKind === "system" && d?.event === "agent.pause" && string(d.pauseState))
		return { direction: "incoming", delivery: { state: "recorded", recordedAt: item.createdAt },
			metadata: { version: 1, sourceKind: "pause_notice", intent: "workflow_followup", emitter: { kind: "daemon" },
				sender: { kind: "session", sessionId: string(d.pauseLeadSessionId), projectId: string(d.pauseLeadProjectId) },
				pause: { id: string(d.pauseId) ?? "", state: string(d.pauseState)!, checkpoint: string(d.checkpoint) ?? "", reason: string(d.pauseReason) ?? "" } } };
	return undefined;
}

// PreparedBatch.AppendToUserMessage adds this suffix to the provider input.
// Only split a validated embedded carrier. Diagnostics keeps the untouched row.
export function humanCarrier(message: Message, projection?: Projection): Message {
	if (!projection?.embedded || !message.text.endsWith("\n</ao-worker-reports>")) return message;
	const start = message.text.lastIndexOf("\n\n<ao-worker-reports>\nReports since your previous turn:");
	return start < 0 ? message : { ...message, text: message.text.slice(0, start) };
}

function sourceArtifacts(source: Metadata, report: Report | undefined, artifacts?: { href: string }[]): ReportLink[] {
	const links: ReportLink[] = [];
	if (Array.isArray(artifacts)) {
		for (const a of artifacts) if (typeof a?.href === "string") links.push({ reference: a.href });
	}
	const owner = source.sender ?? source.emitter;
	if (!Array.isArray(report?.outputs) || [owner?.projectId, owner?.sessionId].some(id =>
		id !== undefined && (typeof id !== "string" || /[\ud800-\udfff]/u.test(id)))) return links;
	for (const output of report.outputs) {
		if (output?.kind === "artifact" && typeof output.reference === "string" && !/[\ud800-\udfff]/u.test(output.reference))
			links.push({ reference: output.reference, project: owner?.projectId, sessionId: owner?.sessionId });
	}
	return links;
}

// Ordinary replies can carry report attachments without a coordination post.
// Match each output to its recorded source, independently of the turn's files.
export function rowArtifacts(item: Item): ReportLink[] {
	const p = item.presentation;
	const metadata = p?.metadata ?? (item.kind === "message" ? item.messageMetadata : undefined);
	if (!metadata || (p?.version !== undefined && p.version !== 1) || (p?.source && p.source.id !== item.id)) return [];
	const sources = Array.isArray(metadata.sources) && metadata.sources.length ? metadata.sources : [metadata];
	return sources.flatMap(source => {
		if (!source) return [];
		const report = string(source.reportId) && Array.isArray(p?.reports) ? p.reports.find(r => r?.id === source.reportId) : undefined;
		return sourceArtifacts(source, report, source.result?.artifacts);
	});
}

type Props = {
	item: Item; projection: Projection; clock: Clock; handle: string; visit: (href: string) => void;
	preview: ReturnType<typeof useEvidence>["open"]; tools?: Pick<Activity, "id" | "sequence">[]; files?: ReactNode;
};

export function Coordination(props: Props) {
	const { item, projection: p, files, tools } = props;
	const sources = p.metadata.sources?.length ? p.metadata.sources : [p.metadata];
	const assignment = p.metadata.intent === "task_start_request" && sources.length === 1;
	// Keep the bottoms of all scroll anchors in document order. ReadingPane
	// binary-searches them, including when a command has just been replaced.
	return <div className="coordination">
		{tools?.map(tool => <div key={tool.id} data-anchor={tool.id} data-sequence={tool.sequence} />)}
		<div data-anchor={p.embedded ? undefined : item.id} data-sequence={p.embedded ? undefined : item.sequence}>
			{sources.map((source, i) => <Post key={JSON.stringify([item.revision, source.reportId, i])}
				{...props} files={assignment ? files : undefined} source={source} report={p.reports?.find(r => r.id === source.reportId)} />)}
			{!assignment && files}
		</div>
	</div>;
}

function Post({ item, projection: p, source, report, tools, clock, handle, visit, preview, files }: Props & { source: Metadata; report?: Report }) {
	const [expanded, expand] = useState(false);
	const [raw, inspect] = useState(false);
	const outgoing = p.direction === "outgoing";
	const batch = !outgoing && (!!p.embedded || source !== p.metadata);
	const identity = outgoing ? source.recipient : source.subject ?? source.sender ?? source.emitter;
	const name = identity?.displayName?.trim() || identity?.sessionId || (identity?.kind === "daemon" ? "Orchestrator daemon" :
		outgoing ? source.sourceKind === "worker_report" ? "Project orchestrator" : "Recipient not recorded" : "Unknown agent");
	const label = (outgoing ? "To " : "From ") + name;
	const href = identity?.kind === "session" && identity.sessionId && identity.projectId ?
		`ao://sessions/${encodeURIComponent(identity.projectId)}/${encodeURIComponent(identity.sessionId)}` : "";
	const { status, state, times, pending, confirming } = messageDelivery(p.delivery, outgoing, batch, item.kind === "activity" && pendingOutgoingMessage(item));
	const detail = item.kind === "activity" ? item.detail : undefined;
	const original = item.kind === "message" ? item.text : string(detail?.text) ?? item.summary;
	const missing = source.sourceKind === "worker_report" && !report;
	const sender = !outgoing && !p.embedded && source.sender?.sessionId;
	const prefix = sender && new RegExp(`^\\[from (?:worker\\s+)?${sender.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}(?:\\s+"[^"]*")?\\]\\s*`);
	const text = report?.text ?? (p.embedded ? "" : prefix ? original.replace(prefix, "") : original);
	const intent = messageIntent(text, missing ? { ...source, summary: undefined } : source);
	const failed = ["failed", "cancelled"].includes(state) || state === "unconfirmed" && !pending && !confirming && !batch;
	const urgent = failed || intent.attention || source.intent === "decision_request";
	const result = source.sourceKind === "work_result";
	const finished = result && source.requestedTurnOutcome === "completed";
	const title = messageIntentLabel(source.intent);
	const outcome = [(!intent.label || source.intent === "combined_result") && title, intent.label,
		(!intent.label || batch || !["processed", "unknown"].includes(state)) && status].filter(Boolean).join(" · ");
	const diagnostic = outgoing && !["sent", "recorded"].includes(state) && string(detail?.diagnostic);
	// Keep generated callbacks out of both views. A queue notice may carry
	// the whole assignment as well as the short title supplied by its producer.
	const full = source.sourceKind === "queue_notice" && text ? text : intent.bodyText ?? text;
	const questions = [...new Set(full.split(/\n+/).filter(line => /[?？]/.test(line) && !intent.text.includes(line)))];
	const compact = [intent.text, ...questions].filter(Boolean).join("\n");
	const body = expanded || (failed && source.intent !== "decision_request") ? full : compact;
	// An excerpt can end inside an otherwise valid URL or artifact path.
	// Independently projected artifacts and identity links remain actionable.
	const excerpt = !!item.bodyRef;
	const readable = body || (result ? "No response text was included in this notice." : "");
	const more = !!(intent.label || report || item.bodyRef || item.metadataRef || text !== intent.text || text.length > 100 || text.includes("\n"));
	const Icon = outgoing ? ArrowUpRight : ArrowDownLeft;
	const links = sourceArtifacts(source, report, intent.artifacts);
	function toggle() { expand(!expanded); inspect(false); }
	const action = { "aria-label": "Details · " + label + (more ? "" : " · " + outcome), "aria-expanded": expanded, onClick: toggle };
	const tone = urgent ? "attention" : finished ? "finished" : "";
	return <article className="ao-post" aria-label={label + " · " + status}>
		<div className="ao-heading">
			{parseSessionLink(href) ? <button className="ao-agent" onClick={() => visit(href)}><Icon aria-hidden />{label}</button> :
				<strong className="ao-agent"><Icon aria-hidden />{label}</strong>}
			{more ? <span className={tone}>{outcome}</span> :
				<button className={tone} {...action}>{outcome}<ChevronDown aria-hidden /></button>}
		</div>
		{missing && <small>Structured report details are unavailable.</small>}
		<div className={!expanded && !urgent && !missing && !/[?？]/.test(body) && more ? "ao-preview" : undefined}>
			{excerpt ? createMarkdownRenderer()(readable) : <Markdown text={readable} open={visit} />}
		</div>
		{diagnostic && <p className="attention">{diagnostic.slice(0, 2000)}</p>}
		{intent.diagnostic && <p className="attention">{intent.diagnostic}</p>}
		{intent.children?.filter(c => c.outcome !== "completed").map((child, i) =>
			<p className="attention" key={i}>Contributing request: {child.outcome || "Outcome unavailable"}</p>)}
		{!!detail?.deliveredBeforeDelete && <small>Received before it could be deleted.</small>}
		<ArtifactLinks handle={handle} open={preview} reports={links}
			text={excerpt ? undefined : body.replace(/\]\(ao:\/\/sessions\/[^\s]+\)/g, "")} />
		{files}
		{more && <button className="ghost ao-toggle" {...action}>Details<ChevronDown aria-hidden /></button>}
		{expanded && <>
			{intent.explanation && <small>{intent.explanation}</small>}
			{batch && <small>Delivery applies to the report batch. Individual delivery is unknown.</small>}
			{(p.reportsTruncated || report?.outputsTruncated) && <small>Some report details are unavailable.</small>}
			{report?.outputs?.map((output, i) => {
				const url = ["pr_created", "pr_reviewed"].includes(output.kind) && forgeURL(output.reference);
				return url && <button className="ghost" key={i} onClick={() => visit(url)}>{string(output.label) ?? url}</button>;
			})}
			{!p.embedded && <ReadBody item={item} author={label} />}
			{!p.embedded && <ReadBody item={item} author={label} metadata="Message details" />}
			<button className="ghost ao-toggle diagnostics" aria-expanded={raw} onClick={() => inspect(!raw)}>Diagnostics<ChevronDown aria-hidden /></button>
			{raw && <div className="ao-original">
				{times.map(([kind, at]) => <small key={kind}>{batch && "Report batch · "}{kind[0].toUpperCase() + kind.slice(1)} · {clock.exact(at) ?? "Time unavailable"}</small>)}
				<pre>{original}</pre>
				{[intent.requestId, ...(intent.children ?? []).map(c => c.requestId)].map((id, i) => id && <pre key={i}>ao work result {id}</pre>)}
				<pre>{JSON.stringify({ presentation: item.presentation ?? p, detail, content: item.content, tools }, null, 2)}</pre>
			</div>}
		</>}
	</article>;
}
