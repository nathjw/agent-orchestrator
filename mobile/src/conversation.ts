import { useEffect, useRef } from "react";
import { HostError, type Conversation, type Excerpt, type FileScope, type PairedClient, type Session } from "./client";
import { instance, presentation, useLive } from "./discovery";

export type Message = Conversation["messages"][number];
export type Activity = Conversation["activities"][number];
export type Turn = Conversation["turns"][number];
export const activeTurn = (chat: Conversation) => chat.turns.find(t => t.state === "running" && !t.rolledBack);
export const identity = (chat: Conversation) => JSON.stringify([chat.conversationId, chat.activeBranchId]);
export const recorded = (chat: Conversation, id: string) => chat.messages.some(m => m.clientMessageId === id) ||
	chat.activities.some(a => a.detail?.event === "steer" && a.detail.clientMessageId === id);

export function canQuote(message: Message, turn?: Turn) {
	return message.role === "assistant" && !message.streaming && message.revision >= 0 &&
		(!message.turnId || turn?.state === "completed" && !turn.rolledBack);
}

export function checkQuote(chat: Conversation, quote?: Excerpt) {
	if (!quote) return;
	const source = chat.messages.find(m => m.id === quote.messageId);
	// Sources outside this page are validated by the host on send.
	if (chat.conversationId !== quote.conversationId || (source ?
		source.revision !== quote.revision || !canQuote(source, chat.turns.find(t => t.id === source.turnId)) :
		!chat.hasMoreBefore)) throw new Error("STALE_QUOTE");
}

export async function readPage(api: PairedClient, sessionId: string, signal: AbortSignal, beforeSequence?: number) {
	for (const limit of [12, 4, 1]) {
		try {
			const { body } = await api.read("getSessionConversation", { sessionId, beforeSequence, limit }, signal);
			if (body.sessionId !== sessionId || body.mode !== "chat" || typeof body.conversationId !== "string" ||
				![body.messages, body.turns, body.activities].every(Array.isArray) ||
				!body.messages.every(m => m?.kind === "message" && m.id && typeof m.text === "string") ||
				!body.activities.every(a => a?.kind === "activity" && a.id && typeof a.activityKind === "string") ||
				!body.turns.every(t => t?.id && typeof t.state === "string") ||
				body.hasMoreBefore && (!body.oldestSequence || body.oldestSequence >= (beforeSequence ?? Infinity)))
				throw new HostError("getSessionConversation", 409);
			return body;
		} catch (error) {
			if (!(error instanceof HostError && error.failure === "LIMIT" && limit > 1)) throw error;
		}
	}
	throw new HostError("getSessionConversation");
}

// New snapshots own the overlapping range, including removals. Turns may
// span pages. Never let a preceding page replace a live turn with stale data.
export function mergeHistory(older: Conversation, newer: Conversation): Conversation {
	if (!newer.hasMoreBefore || identity(older) !== identity(newer) || older.sessionId !== newer.sessionId ||
		(older.oldestSequence ?? Infinity) >= newer.oldestSequence!) return newer;
	function combine<T extends Message | Activity>(left: T[], right: T[]) {
		const items = new Map<string, T>();
		for (const item of left) if (item.sequence < newer.oldestSequence!) items.set(item.id, item);
		for (const item of right) items.set(item.id, item);
		return [...items.values()];
	}
	// The host includes every live turn in each page. A queued/running
	// entry absent from the head has finished or been removed on Desktop.
	const past = older.turns.filter(t => t.state !== "running" && t.state !== "queued");
	const turns = new Map([...past, ...newer.turns].map(t => [t.id, t]));
	const deliveries = new Map([...(older.batchedDeliveries ?? []), ...(newer.batchedDeliveries ?? [])]
		.map(d => [d.turnId, d]));
	return { ...newer, batchedDeliveries: [...deliveries.values()], messages: combine(older.messages, newer.messages), activities: combine(older.activities, newer.activities),
		turns: [...turns.values()].sort((a, b) => a.requestedAt.localeCompare(b.requestedAt)), hasMoreBefore: older.hasMoreBefore, oldestSequence: older.oldestSequence };
}

// Only one ordered reader per visible conversation. Coalesce foreground
// changes and also sample active text revisions that don't advance sequence.
export function useConversation(api: PairedClient | undefined, scope: FileScope, anchor?: string, sequence?: number, turnId?: string) {
	const earlier = useRef(false);
	const query = useLive(api, scope.project, scope.instance, async (client, signal, previous?: Conversation) => {
		const page = (before?: number) => readPage(client, scope.owner, signal, before);
		let next = await page();
		const same = previous && identity(previous) === identity(next);
		if (same && next.latestSequence < previous.latestSequence) return previous;
		const requested = earlier.current;
		earlier.current = false;
		// Stitch a burst larger than one page back to the retained history.
		// Cursors must decrease. Keep recovery bounded even on a busy host.
		let remaining = 8;
		async function prepend() {
			const older = await page(next.oldestSequence);
			if (identity(older) !== identity(next)) throw new HostError("getSessionConversation", 409);
			next = mergeHistory(older, next);
			remaining--;
		}
		if (same) {
			while (remaining && next.hasMoreBefore && next.oldestSequence! > previous.latestSequence + 1)
				await prepend();
			if (next.oldestSequence! <= previous.latestSequence + 1) {
				const boundary = next.oldestSequence;
				next = mergeHistory(previous, next);
				// A resolution updates the old sequence in place. Refresh retained
				// gates even when newer queued messages own the entire live page.
				const retained = next.activities.filter(a => boundary && a.sequence < boundary &&
					a.status === "pending" && (a.activityKind === "user_input" || a.activityKind === "approval"));
				for (const item of retained.slice(0, remaining)) {
					const refreshed = await page(item.sequence + 1);
					if (identity(refreshed) !== identity(next)) throw new HostError("getSessionConversation", 409);
					const current = refreshed.activities.filter(a => a.sequence === item.sequence);
					next.activities = next.activities.flatMap(a => a === item ? current : [a]);
				}
			}
		}
		if (requested && next.hasMoreBefore) await prepend();
		// A returned response pins a specific message even when another
		// message from the same turn is already on this page.
		const matches = (item: Message | Activity) => anchor ? item.id === anchor : item.turnId === turnId;
		while (remaining > 0 && next.hasMoreBefore && (anchor || turnId) &&
			(!previous || sequence && next.oldestSequence! > sequence) &&
			!next.messages.some(matches) && !next.activities.some(matches))
			await prepend();
		return next;
	});
	const restoring = !!sequence && !!query.value?.hasMoreBefore && query.value.oldestSequence! > sequence;
	const busy = query.value?.controller === "busy" || query.value?.messages.some(m => m.streaming);
	useEffect(() => {
		if (!api || query.loading || query.error) return;
		const timer = setTimeout(query.refresh, restoring ? 100 : busy ? 900 : 15000);
		return () => clearTimeout(timer);
	}, [api, query.loading, query.synced, query.error, busy, restoring]);
	return { ...query, earlier: () => { earlier.current = true; query.refresh(); } };
}

export function restriction(row: Session) {
	if (row.taskAgentLocked) return "Agent locked";
	if (row.taskAgentStopPending || row.taskOperationId) return "Task operation in progress";
	if (row.interactionState === "checkpoint") return "Checkpoint pause · Only the requester can release it";
	if (row.interactionState === "workflow") return "Workflow assignment · History only";
	if (row.interactionState === "transition") return "Interface change in progress";
	if (row.interactionState === "queue_hold") return "Stopped by the queue · Check Queue";
	if (row.taskCostLimitReached || presentation(row).closed) return presentation(row).label;
	if (row.interactionState === "blocked") return "Input blocked by host";
	if (row.interactionState !== "available") return "Input permission unavailable · Check the host version";
	return undefined;
}

export function canReply(session: Session) {
	return !restriction(session) && session.mode === "chat" && session.statusReadiness === "ready" && !presentation(session).closed &&
		!session.taskAgentLocked && !session.taskAgentStopPending && !session.taskCostLimitReached &&
		!session.needsResume && session.provisionState !== "failed" && session.status !== "exited";
}

export const acceptsMessages = (chat: Conversation) => ["ready", "busy", "hibernated"].includes(chat.controller) &&
	chat.threadState?.status !== "closed" && !chat.threadState?.archivedAt && !chat.threadState?.closedAt;

export async function checkDestination(api: PairedClient, scope: FileScope, signal: AbortSignal, expected?: Conversation, expectedLead?: Session) {
	const sessionId = scope.owner;
	const stale = new HostError("getSessionConversation", 409);
	const { body: { session } } = await api.read("getSession", { sessionId }, signal);
	if (instance(session) !== scope.instance || (session.projectId ?? "") !== scope.project || !canReply(session)) throw stale;
	if (expectedLead && (session.taskParentId ?? session.id) !== expectedLead.id) throw stale;
	if (session.taskParentId) {
		const { body: { session: lead } } = await api.read("getSession", { sessionId: session.taskParentId }, signal);
		if (lead.id !== session.taskParentId || expectedLead && instance(lead) !== instance(expectedLead) || restriction(lead) || (lead.projectId ?? "") !== scope.project) throw stale;
	}
	const current = await readPage(api, sessionId, signal);
	if (expected && identity(current) !== identity(expected)) throw stale;
	return current;
}
