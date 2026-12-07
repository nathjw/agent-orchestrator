import type { components } from "../../api/schema";
import type { MessageKey } from "../../renderer/i18n/messages";
import { readCompletionPost, readQueuePost } from "./coordination-post";
import { readCheckpointPause } from "../../renderer/components/chat/CheckpointPausePost";

type Metadata = components["schemas"]["MessageMetadata"];
export interface IntentContent {
	text: string;
	/** Readable producer body; the original message may contain further detail. */
	bodyText?: string;
	label?: MessageKey;
	explanation?: MessageKey;
	diagnostic?: string;
	attention?: boolean;
	artifacts?: { path: string; href: string }[];
	artifactText?: string;
	children?: { requestId: string; outcome?: string; sessionId?: string }[];
	childIssues?: string[];
	requestId?: string;
}
const outcomes: Record<string, MessageKey> = {
	completed: "chat.intent.completed", failed: "chat.intent.failed", interrupted: "chat.intent.interrupted",
	cancelled: "chat.intent.cancelled", delivery_unknown: "chat.intent.deliveryUnknown",
};
const reports: Record<string, MessageKey> = {
	done: "chat.intent.done", needs_input: "chat.intent.needsInput", stuck: "chat.intent.stuck",
	checkpoint: "chat.intent.checkpoint", information: "chat.messageRow.report",
};
const pauses: Record<string, MessageKey> = {
	requested: "chat.pause.requested", acknowledged: "chat.pause.acknowledged", paused: "chat.pause.paused",
	resuming: "chat.intent.releaseRequested", resumed: "chat.pause.resumed", cancelled: "chat.pause.cancelled",
};
const lookup = (map: Record<string, MessageKey>, key: string, fallback: MessageKey) => Object.hasOwn(map, key) ? map[key] : fallback;

/** Producer facts win. Legacy readers are bounded and never reinterpret another declared source. */
export function messageIntent(text: string, metadata?: Metadata | null, legacyState?: string): IntentContent {
	if (metadata && (metadata.version !== 1 || !["agent_message", "agent_progress", "worker_report", "work_result", "queue_notice", "pause_notice", "joined_request"].includes(metadata.sourceKind) || !["unknown", "request", "guidance", "decision_request", "answer", "progress", "report", "response_result", "combined_result", "task_start_request", "workflow_followup"].includes(metadata.intent))) return { text };
	const source = metadata?.sourceKind;
	const legacy = !metadata;
	// Strip the transport marker only for envelope parsing, never display fallbacks.
	const clean = text.replace(/^(?::robot:|🤖)\s+/, "");
	const result = source === "work_result" ? metadata?.result : undefined;
	const completion = (legacy && !legacyState || source === "work_result" && !result) ? readCompletionPost(clean) : undefined;
	const state = source === "worker_report" ? metadata?.reportState : legacyState;
	if (state) return { text: ["stuck", "needs_input"].includes(state) ? text : metadata?.summary?.trim() || text, label: lookup(reports, state, "chat.messageRow.report"), attention: ["stuck", "needs_input"].includes(state), explanation: state === "done" ? "chat.intent.reportClaim" : undefined };
	if (result || completion || source === "work_result") {
		const outcome = metadata?.requestedTurnOutcome ?? completion?.outcome ?? "unknown";
		// Do not borrow content from an envelope that contradicts the typed outcome.
		const compatible = !metadata || completion?.outcome === outcome;
		const body = result?.text ?? (compatible ? completion?.body : undefined) ?? text;
		return { text: body, bodyText: body,
			label: lookup(outcomes, outcome, "chat.intent.outcomeUnknown"), explanation: outcome === "completed" ? "chat.intent.responseOnly" : undefined,
			diagnostic: result?.diagnostic ?? (compatible ? completion?.issue : undefined), attention: outcome !== "completed",
			artifacts: result?.artifacts, artifactText: compatible ? completion?.artifacts : undefined,
			children: result?.children, childIssues: compatible ? completion?.childIssues : undefined,
			requestId: metadata?.requestId ?? completion?.requestId };
	}
	const pause = source === "pause_notice" ? metadata?.pause : undefined;
	const oldPause = (legacy && !legacyState || source === "pause_notice" && !pause) ? readCheckpointPause(clean) : undefined;
	if (pause || oldPause) {
		const p = pause ?? oldPause!;
		// A legacy resume envelope proves only the request, even after queue delivery.
		const state = pause ? p.state : p.state === "resumed" ? "resuming" : p.state;
		const body = [p.checkpoint, p.reason, p.continuation].filter(Boolean).join("\n");
		return { text: body, bodyText: body, label: lookup(pauses, state, "chat.pause.title"), attention: state === "requested" };
	}
	const workflow = source === "queue_notice" ? metadata?.workflow : undefined;
	if (workflow) {
		const body = [workflow.title, workflow.reason].filter(Boolean).join("\n") || metadata?.summary || text;
		return { text: body, bodyText: body,
			label: workflow.state === "started" ? "chat.intent.started" : workflow.state === "start_requested" ? "chat.intent.startRequested" : "chat.messageRow.followup",
			explanation: workflow.state === "start_requested" ? "chat.intent.startOnly" : undefined };
	}
	const queue = (legacy && !legacyState || source === "queue_notice") ? readQueuePost(clean) : undefined;
	if (queue) return { text: queue.body, bodyText: queue.body, label: queue.attention ? "chat.messageRow.followup" : "chat.intent.startRequested", attention: queue.attention };
	if (metadata?.intent === "decision_request") {
		const lines = text.split(/\n+/).filter(Boolean);
		const questions = [...new Set(lines.filter(line => /[?？]/.test(line)))];
		const summary = metadata.summary?.trim();
		const reason = summary && !questions.some(question => summary.includes(question) || question.includes(summary)) ? summary : lines.find(line => !/[?？]/.test(line));
		return { text: questions.length ? [...questions, ...(reason ? [reason] : [])].join("\n") : text };
	}
	return { text: metadata?.summary?.trim() || text };
}

/** Preserve original detail and add only producer content absent from it. */
export function completeMessageText(original: string, producerBody?: string): string {
	const normalize = (value: string) => value.trim().replace(/\s+/g, " ");
	const contains = (body: string, value: string) => {
		const escaped = value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
		return new RegExp(`(?<![\\p{L}\\p{N}_])${escaped}(?![\\p{L}\\p{N}_])`, "u").test(body);
	};
	const source = normalize(original);
	const producer = normalize(producerBody ?? "");
	if (!producer || contains(source, producer)) return original;
	if (!source || contains(producer, source)) return producerBody!;
	const additional = (producerBody ?? "").split(/\n+/).filter(line => normalize(line) && !contains(source, normalize(line)));
	return additional.length ? [...new Set(additional), "", original].join("\n") : original;
}
