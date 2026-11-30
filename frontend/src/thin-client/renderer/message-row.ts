import type { components } from "../../api/schema";
import type { ConversationItem, ConversationActivity, ConversationContentSummary } from "../../renderer/types/conversation";

export type MessagePresentation = components["schemas"]["MessagePresentation"];
export type MessageIdentity = components["schemas"]["MessageIdentity"];

/** Older projections map durable outbox intake to unconfirmed. Keep it distinct from uncertain I/O. */
export function pendingOutgoingMessage(item: ConversationItem): boolean {
	if (item.kind !== "activity" || item.activityKind !== "ao_action") return false;
	const detail = item.detail as Record<string, unknown> | undefined;
	// Reports also stay pending after unsuccessful/uncertain delivery attempts.
	// Their last_error is retained here; never neutralize that unresolved evidence.
	if (typeof detail?.diagnostic === "string" && detail.diagnostic.trim()) return false;
	return item.presentation?.version === 1 && item.presentation.direction === "outgoing" && item.presentation.delivery.state === "unconfirmed"
		&& detail?.version === 1 && detail.action === "message.outgoing" && detail.state === "pending";
}

/** Supported producer families; future contracts retain their original text. */
export function compactMessagePresentation(item: ConversationItem): MessagePresentation | undefined {
	const p = item.presentation;
	if (!p || p.version !== 1 || p.metadata?.version !== 1 || p.embedded) return undefined;
	if (p.direction === "outgoing" || ["agent_message", "agent_progress", "worker_report", "work_result", "queue_notice", "pause_notice", "joined_request"].includes(p.metadata.sourceKind)) return p;
	return undefined;
}

/** Only a single, correlated CLI send may be replaced. Compound/ambiguous work stays visible. */
export function replacedMessageTools(items: readonly ConversationItem[]): ReadonlyMap<string, ConversationActivity[]> {
	const outgoing = items.filter((item) => compactMessagePresentation(item)?.direction === "outgoing");
	const replaced = new Map<string, ConversationActivity[]>();
	for (const item of items) {
		if (item.kind !== "activity" || item.activityKind !== "command" || item.status !== "completed") continue;
		const command = item.detail?.command;
		// A newline can separate shell commands even without an explicit operator.
		// Keep all multiline calls rather than guessing which newlines are quoted.
		if (!command || /[\r\n]/.test(command)) continue;
		// Deliberately bounded grammar: quoted content may contain punctuation, but
		// shell substitutions, operators and multiple commands are never suppressed.
		const tokens = command.match(/"[^"`$]*"|'[^']*'|[^\s'";&|<>`$()]+/g);
		if (!tokens || tokens.join(" ") !== command.trim().replace(/\s+/g, " ")) continue;
		const words = tokens.map((token) => /^['"]/.test(token) ? token.slice(1, -1) : token);
		if (!/(?:^|\/)ao$/.test(words[0] ?? "") || !["send", "report"].includes(words[1] ?? "")) continue;
		const flag = (name: string) => { const index = words.indexOf(name); return index >= 2 ? words[index + 1] : undefined; };
		const output = item.detail?.output ?? "";
		const requestId = flag("--request-id") ?? /^Work request (\S+); inspect with: ao work get \1(?:\n|$)/.exec(output)?.[1];
		const reportId = words[1] === "report" ? /^Recorded report (\S+)\. Queued for the project orchestrator;/.exec(output)?.[1] : undefined;
		const deliveryId = flag("--client-message-id") ?? /^(?:Steering accepted by provider for active turn \S+|Recovered steering receipt for turn \S+|No active turn to steer\. Message accepted as a normal Chat turn in \S+ state) with delivery handle (\S+);/.exec(output)?.[1];
		const recipient = flag("--session");
		if (!requestId && !reportId && !deliveryId) continue;
		const matches = outgoing.filter((row) => {
			const metadata = row.presentation!.metadata!;
			if (recipient && metadata.recipient?.sessionId !== recipient) return false;
			const detail = row.kind === "activity" ? row.detail as Record<string, unknown> | undefined : undefined;
			return (requestId && metadata.requestId === requestId) || (reportId && metadata.reportId === reportId) || (deliveryId && detail?.clientMessageId === deliveryId);
		});
		if (matches.length !== 1) continue;
		const match = matches[0]!;
		replaced.set(match.id, [...(replaced.get(match.id) ?? []), item]);
	}
	return replaced;
}

/** Outgoing producers retain either content JSON or the complete steer request. */
export function messageRowContent(value: unknown): ConversationContentSummary[] {
	if (typeof value === "string") {
		try { value = JSON.parse(value); } catch { return []; }
	}
	if (value && typeof value === "object" && !Array.isArray(value)) value = (value as { content?: unknown }).content;
	return Array.isArray(value) ? value.filter((item): item is ConversationContentSummary => Boolean(item && typeof item === "object" && typeof item.type === "string")) : [];
}
