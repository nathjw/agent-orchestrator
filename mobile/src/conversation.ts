import { useEffect, useRef } from "react";
import { conversationPageLimit, HostError, StaleWrite, type WriteGuard, type Conversation, type Excerpt, type FileScope, type PairedClient, type Session } from "./client";
import { readReviews, reviewsApply, type Reviewer } from "./reviewers";
import { instance, presentation, title, useLive } from "./discovery";

export type ChatScope = FileScope & { reviewer?: Reviewer };
export type Message = Conversation["messages"][number];
export type Activity = Conversation["activities"][number];
export type Turn = Conversation["turns"][number];
export const activeTurn = (chat: Conversation) => chat.turns.find(t => t.state === "running" && !t.rolledBack);
export const identity = (chat: Conversation) => JSON.stringify([chat.conversationId, chat.activeBranchId]);
export const recorded = (chat: ThreadSnapshot, id: string) => chat.offPage?.some(m => m.clientMessageId === id) || chat.messages.some(m => m.clientMessageId === id) ||
	chat.activities.some(a => a.detail?.event === "steer" && a.detail.clientMessageId === id);

export function canQuote(message: Message, turn?: Turn) {
	return message.role === "assistant" && !message.streaming && !message.id.startsWith("mobile:") && message.revision >= 0 &&
		(!message.turnId || turn?.state === "completed" && !turn.rolledBack);
}

// Older phone drafts may only have the wire reference. Keep the cursor
// locally for newer quotes so a restart or a busy page can't hide an edit.
export type DraftQuote = Excerpt & { sequence?: number };

export async function checkQuote(api: PairedClient, chat: Conversation, signal: AbortSignal, quote: DraftQuote) {
	const { sequence } = quote;
	const page = sequence && chat.hasMoreBefore && sequence < (chat.oldestSequence ?? 0)
		? await readPage(api, chat.sessionId, signal, sequence + 1) : chat;
	if (chat.mobilePage && !page.mobilePage || identity(page) !== identity(chat)) throw new ChatChanged("branch");
	if (!acceptsMessages(page)) throw new ChatChanged("closed");
	const source = page.messages.find(m => m.id === quote.messageId);
	// The host still validates an older off-page excerpt with no cursor.
	if (chat.conversationId !== quote.conversationId || (source ?
		sequence !== undefined && source.sequence !== sequence || source.revision !== quote.revision ||
			!canQuote(source, page.turns.find(t => t.id === source.turnId)) :
		sequence !== undefined || !page.hasMoreBefore)) throw new Error("STALE_QUOTE");
}

export async function readPage(api: PairedClient, sessionId: string, signal: AbortSignal, beforeSequence?: number, reviewer?: Reviewer) {
	const operation = reviewer ? "getReviewerConversation" : "getSessionConversation";
	for (const limit of [12, 4, 1]) {
		try {
			const { body } = reviewer ?
				await api.read("getReviewerConversation", { reviewId: reviewer.reviewId, beforeSequence, limit }, signal) :
				await api.read("getSessionConversation", { sessionId, beforeSequence, limit }, signal);
			// sessionId in a reviewer snapshot is the worker, never the review ID.
			if (reviewer && (body.mobilePage && !body.reviewId || body.reviewId && body.reviewId !== reviewer.reviewId ||
				body.harness && body.harness !== reviewer.harness)) throw new HostError(operation, 409);
			signal.throwIfAborted();
			api.signal?.throwIfAborted();
			if (!reviewer && body.reviewId || body.sessionId !== sessionId || body.mode !== "chat" || typeof body.conversationId !== "string" ||
				(body.activeBranchId != null && typeof body.activeBranchId !== "string") ||
				![body.messages, body.turns, body.activities].every(Array.isArray) ||
				!body.messages.every(m => m?.kind === "message" && m.id && typeof m.text === "string") ||
				!body.activities.every(a => a?.kind === "activity" && a.id && typeof a.activityKind === "string") ||
				!body.turns.every(t => t?.id && typeof t.state === "string") ||
				!body.mobilePage && (body.metadataRef || body.messages.some(m => m.bodyRef || m.metadataRef) ||
					body.activities.some(a => a.bodyRef || a.metadataRef)) ||
				body.metadataRef && (body.metadataRef.format !== "metadata" || body.metadataRef.pageLimit !== limit ||
					body.metadataRef.beforeSequence !== beforeSequence || body.metadataRef.afterSequence !== undefined) ||
				body.hasMoreBefore && (!Number.isSafeInteger(body.oldestSequence) || !(body.oldestSequence! > 0)) ||
				beforeSequence !== undefined && ((body.oldestSequence ?? 0) >= beforeSequence ||
					body.mobilePage && [...body.messages, ...body.activities].some(row =>
						!Number.isSafeInteger(row.sequence) || !body.oldestSequence || row.sequence < body.oldestSequence || row.sequence >= beforeSequence)))
				throw new HostError(operation, 409);
			// Some hosts mark only projected prompts. Carry the evidence from
			// a complete range before merging it into a deferred live page.
			if (body.mobilePage && !body.turnsDeferred && !body.queueRevision) {
				const queued = new Map(waitingTurns(body).map(turn => [turn.id, turn]));
				for (const message of body.messages) {
					const turn = message.turnId && queued.get(message.turnId);
					if (turn && matchesPrompt(turn, message)) message.queued = true;
				}
			}
			return body;
		} catch (error) {
			if (signal.aborted || !conversationPageLimit(error) || limit === 1 || api.signal?.aborted) throw error;
		}
	}
	throw new HostError(operation);
}

// New snapshots own the overlapping range, including removals. Turns may
// span pages. Never let a preceding page replace a live turn with stale data.
export function mergeHistory(older: ThreadSnapshot, newer: ThreadSnapshot): ThreadSnapshot {
	if (!newer.hasMoreBefore || older.reviewId !== newer.reviewId || identity(older) !== identity(newer) || older.sessionId !== newer.sessionId ||
		(older.oldestSequence ?? Infinity) >= newer.oldestSequence!) return newer;
	function combine<T extends Message | Activity>(left: T[], right: T[]) {
		const items = new Map<string, T>();
		for (const item of left) if (item.sequence < newer.oldestSequence!) items.set(item.id, item);
		for (const item of right) items.set(item.id, item);
		return [...items.values()];
	}
	// Only the head can provide current live turns. A deferred queue also
	// carries membership on individual prompts, never promotion authority.
	const past = older.turns.filter(t => t.state !== "running" && t.state !== "queued");
	// requestedAt is truncated to seconds on the wire. Only the daemon
	// knows the sub-second order and its row-id tie breaker.
	const current = new Set(newer.turns.map(t => t.id));
	const turns = [...past.filter(t => !current.has(t.id)), ...newer.turns];
	const deliveries = new Map([...(older.batchedDeliveries ?? []), ...(newer.batchedDeliveries ?? [])]
		.map(d => [d.turnId, d]));
	// Keep the original request cursor even if a later read replaces part
	// of its range. When the live head shifts, the old token is no longer
	// replayable. Retain its displaced interval for an on-demand page read.
	const ranges = [...(older.historyDetails ?? [])];
	if (older.metadataRef) {
		ranges.push({ start: older.headStart ?? older.oldestSequence!, end: older.metadataRef.beforeSequence ?? newer.oldestSequence!, ref: older.metadataRef });
	}
	const historyDetails = ranges.filter(r => r.start < newer.oldestSequence!)
		.map(r => ({ ...r, end: Math.min(r.end, newer.oldestSequence!) })).concat(newer.historyDetails ?? []);
	return { ...newer, historyDetails, batchedDeliveries: [...deliveries.values()], messages: combine(older.messages, newer.messages), activities: combine(older.activities, newer.activities),
		turns, hasMoreBefore: older.hasMoreBefore, oldestSequence: older.oldestSequence };
}

export const waitingTurns = (chat: Conversation) => chat.turns.filter(t => t.state === "queued" && !t.rolledBack);
export function matchesPrompt(turn: Pick<Turn, "id" | "queuedPrompt">, message?: Message) {
	const ref = turn.queuedPrompt;
	return message?.role === "user" && message.turnId === turn.id && (!ref ||
		message.id === ref.messageId && message.revision === ref.revision && message.sequence === ref.sequence);
}

// Keep off-page prompts separate from the reading cursor. A single range
// read fills a page of missing or edited prompts, cached by exact revision.
// Re-read departures inside retained history too: a cancellation disappears,
// a batch member stays in sequence and a promoted source becomes an activity.
export type ThreadSnapshot = Conversation & {
	historyDetails?: { start: number; end: number; ref: NonNullable<Conversation["metadataRef"]> }[];
	offPage?: Message[]; pendingDepartures?: number[];
	gaps?: number[]; historyLimited?: { cursor: number; signal: AbortSignal };
	headStart?: number; headRead?: number; settledTurn?: string;
	requestBoundary?: number; unverifiedRequests?: Set<string>;
};

// Keep both ends and the linked or visible row when reading far back. Never
// present them as adjacent or let a step group cross the unloaded range.
const sizes = new WeakMap<object, number>();
function retainedSize(item: object) {
	const bytes = sizes.get(item) ?? new TextEncoder().encode(JSON.stringify(item)).length;
	sizes.set(item, bytes);
	return bytes;
}

export function crossesGap(chat: ThreadSnapshot, previous: number, next: number) {
	return chat.gaps?.some(first => previous < first && first <= next);
}

export function retainHistory(chat: ThreadSnapshot, keepStart: boolean, anchor?: string, turnId?: string): ThreadSnapshot {
	const rows = [...chat.messages, ...chat.activities].sort((a, b) => a.sequence - b.sequence);
	const turns = new Map(chat.turns.map(t => [t.id, t]));
	const keep = new Set<string>();
	const selected = new Set<Message | Activity>();
	let budget = 4 * 1024 * 1024;
	function take(item: Message | Activity) {
		if (selected.has(item)) return;
		selected.add(item);
		const turn = item.turnId && turns.get(item.turnId);
		budget -= retainedSize(item) + (turn && !keep.has(turn.id) ? retainedSize(turn) : 0);
		if (item.turnId) keep.add(item.turnId);
	}
	// Reserve context around the actual target before sharing the rest
	// between the earlier page and the live tail. A turn link prefers
	// its first message, just like Chat's destination lookup.
	const id = anchor || (turnId && (chat.messages.find(m => m.turnId === turnId) ?? chat.activities.find(a => a.turnId === turnId))?.id);
	const target = id ? rows.findIndex(r => r.id === id) : -1;
	if (target >= 0) {
		take(rows[target]);
		for (let d = 1; d <= 12 && budget > 3 * 1024 * 1024; d++) {
			if (rows[target - d]) take(rows[target - d]);
			if (rows[target + d]) take(rows[target + d]);
		}
	}
	if (keepStart || chat.gaps?.length) {
		for (let i = 0; i < rows.length && selected.size < 600 && budget > 2 * 1024 * 1024; i++) take(rows[i]);
	}
	for (let i = rows.length - 1; i >= 0 && selected.size < 1200 && budget > 0; i--) take(rows[i]);
	// At most one reference per retained page. Evict its cursor together
	// with the last visible row, including after a queue cancellation.
	if (chat.historyDetails?.length) {
		let index = 0;
		const historyDetails = chat.historyDetails.filter(range => {
			while (index < rows.length && (rows[index].sequence < range.start || !selected.has(rows[index]))) index++;
			return index < rows.length && rows[index].sequence < range.end;
		});
		if (historyDetails.length !== chat.historyDetails.length) chat = { ...chat, historyDetails };
	}
	if (selected.size === rows.length) return chat;
	const gaps: number[] = [];
	let previous = -1, first = -1;
	rows.forEach((row, i) => {
		if (!selected.has(row)) return;
		if (first < 0) first = i;
		else if (i !== previous + 1 || crossesGap(chat, rows[previous].sequence, row.sequence)) gaps.push(row.sequence);
		previous = i;
	});
	return { ...chat, gaps, oldestSequence: rows[first].sequence, hasMoreBefore: first > 0 || chat.hasMoreBefore,
		messages: chat.messages.filter(m => selected.has(m)), activities: chat.activities.filter(a => selected.has(a)),
		turns: chat.turns.filter(t => keep.has(t.id) || t.state === "running" || t.state === "queued"),
		batchedDeliveries: chat.batchedDeliveries?.filter(d => keep.has(d.turnId)) };
}

// The poll may have observed a cancellation before this page was retained.
// Check again on prefix replay too. Keep departures out of the transcript
// until refreshQueue reads the sequence and can distinguish delivery from removal.
function prependHistory(older: Conversation, current: ThreadSnapshot): ThreadSnapshot {
	const merged: ThreadSnapshot = mergeHistory(older, current);
	if (merged === current) return current;
	merged.historyLimited = undefined;
	const queued = new Set(waitingTurns(older).map(t => t.id));
	if (!queued.size && !older.turnsDeferred) return merged;
	const live = new Map(waitingTurns(current).map(t => [t.id, t]));
	const departures = new Set(current.pendingDepartures);
	merged.messages = merged.messages.flatMap(message => {
		if (message.sequence >= current.oldestSequence! || message.role !== "user" ||
			!message.turnId || !queued.has(message.turnId) && !message.queued) return [message];
		if (current.turnsDeferred && message.queued && older.queueRevision === current.queueRevision) return [message];
		const turn = live.get(message.turnId);
		if (turn && matchesPrompt(turn, message)) return [message];
		const cached = turn && current.offPage?.find(m => matchesPrompt(turn, m));
		if (cached && cached.sequence === message.sequence) return [cached];
		departures.add(message.sequence);
		return [];
	});
	merged.pendingDepartures = [...departures];
	merged.offPage = current.offPage?.filter(m => m.sequence < merged.oldestSequence!);
	return merged;
}

async function refreshQueue(next: ThreadSnapshot, previous: ThreadSnapshot | undefined,
	page: (before: number) => Promise<Conversation | undefined>, headStart: number) {
	const queued = waitingTurns(next);
	const prior = previous ? waitingTurns(previous) : [];
	const floor = next.oldestSequence ?? 0;
	// A burst can consume the entire read budget before we verify a departure.
	// Keep its sequence until a fresh page covers it or it leaves the retained range.
	const departures = new Set(previous?.pendingDepartures?.filter(n => n >= floor && n < headStart));
	if (!queued.length && !prior.length && !departures.size && !previous?.turnsDeferred) return;
	const live = new Set(queued.map(t => t.id));
	const messages = new Map(next.messages.map(m => [m.id, m]));
	const cached = new Map(previous?.offPage?.map(m => [m.id, m]));
	const unresolved = new Set(departures);
	const needed = new Set(departures);
	for (const turn of queued) {
		const ref = turn.queuedPrompt;
		if (!ref || matchesPrompt(turn, messages.get(ref.messageId))) continue;
		const old = cached.get(ref.messageId);
		if (old && matchesPrompt(turn, old)) messages.set(old.id, old);
		// Avoid speculative reads for an entire deferred prefix. Retained
		// prompts and unresolved departures still need reconciliation.
		else if (!next.turnsDeferred || ref.sequence >= floor) needed.add(ref.sequence);
	}
	// Only reuse membership when the full queue (including edits outside
	// the prefix) is unchanged. Outstanding departures still need a read.
	const stable = next.turnsDeferred && /^[a-f0-9]{64}$/.test(next.queueRevision ?? "") && next.queueRevision === previous?.queueRevision;
	const priorIDs = new Set(prior.map(t => t.id));
	for (const m of previous?.messages ?? []) {
		if (stable && m.queued) continue;
		if (m.role !== "user" || !m.turnId || m.sequence >= headStart || m.sequence < floor ||
			!m.queued && !priorIDs.has(m.turnId) || live.has(m.turnId) || !messages.has(m.id)) continue;
		// A missing turn in a prefix proves neither cancellation nor delivery.
		// Hide the old text until a fresh page covers its sequence.
		messages.delete(m.id);
		departures.add(m.sequence);
		needed.add(m.sequence);
	}
	// Give previously unverified departures the first reads in this poll.
	for (const seq of [...needed].sort((a, b) => Number(unresolved.has(b)) - Number(unresolved.has(a)) || b - a)) {
		if (!needed.has(seq)) continue;
		const range = await page(seq + 1);
		if (!range || next.queueRevision && range.queueRevision !== next.queueRevision) continue;
		for (const m of range.messages) if (needed.delete(m.sequence)) messages.set(m.id, m);
		// Sequences absent inside this authoritative range were removed.
		for (const n of needed) if (n <= seq && n >= (range.oldestSequence ?? 0)) needed.delete(n);
	}
	next.pendingDepartures = [...departures].filter(n => needed.has(n));
	next.messages = [...messages.values()].filter(m => m.sequence >= floor).sort((a, b) => a.sequence - b.sequence);
	let allowance = 2 * 1024 * 1024;
	next.offPage = [...messages.values()].filter(m => m.sequence < floor && live.has(m.turnId ?? "") &&
		(allowance -= retainedSize(m)) >= 0);
}

export const isDecision = (a: Activity) => a.activityKind === "approval" || a.activityKind === "user_input";

function sameRequestTurn(head: Conversation, page: Conversation) {
	const turn = activeTurn(head);
	const older = activeTurn(page);
	return identity(page) === identity(head) && page.reviewId === head.reviewId && (!head.reviewId || page.reviewBranchGuard) &&
		(!head.harness || !page.harness || page.harness === head.harness) && (!head.mobilePage || page.mobilePage) &&
		turn && older && !older.completedAt && turn.id === older.id && turn.providerTurnId === older.providerTurnId &&
		page.controller === "busy" && acceptsMessages(page) && page.threadState?.status !== "system_error";
}

// Only one ordered reader per visible conversation. Coalesce foreground
// changes and also sample active text revisions that don't advance sequence.
export function useConversation(api: PairedClient | undefined, scope: ChatScope, anchor?: string, sequence?: number, turnId?: string) {
	const changed = useRef<{ instance: string; branch: string; sequence: number; token: string }>(undefined);
	const query = useLive<ThreadSnapshot>(api, scope.project, scope.instance, async (client, signal, previous?: ThreadSnapshot) => {
		const page = (before?: number) => readPage(client, scope.reviewer?.sessionId ?? scope.owner, signal, before, scope.reviewer);
		let next: ThreadSnapshot = await page();
		let headStart = next.oldestSequence ?? 0;
		next.headStart = headStart;
		next.headRead = (previous?.headRead ?? 0) + 1;
		const same = previous && identity(previous) === identity(next);
		if (same && (previous.mobilePage && !next.mobilePage || next.latestSequence < previous.latestSequence)) throw new HostError("getSessionConversation", 409);
		// A replay can predate an in-place completion even at the same
		// sequence. Don't resurrect a settled turn, tool or compaction.
		if (same) {
			// settledTurn only suppresses progress and navigation signals.
			// InputCard verifies a fresh request against the actual live turn.
			const active = activeTurn(next);
			const priorTurn = active && previous.turns.find(t => t.id === active.id);
			if (priorTurn && (previous.settledTurn === priorTurn.id || priorTurn.rolledBack ||
				!["running", "queued"].includes(priorTurn.state))) next.settledTurn = priorTurn.id;
			const activities = new Map(previous.activities.map(a => [a.id, a]));
			next.activities = next.activities.map(a => {
				const prior = activities.get(a.id);
				if (!prior || prior.activityKind !== a.activityKind || prior.turnId !== a.turnId || prior.sequence !== a.sequence) return a;
				if (isDecision(a)) {
					// Never substitute a cached pending decision for a live read.
					if (a.status !== "pending") return a;
					if (prior.status !== "pending" && prior.revision >= a.revision) return prior;
					if (prior.revision > a.revision || prior.requestId !== a.requestId)
						(next.unverifiedRequests ??= new Set()).add(a.id);
					return a;
				}
				return prior.revision > a.revision || prior.revision === a.revision &&
					!["pending", "running"].includes(prior.status) && ["pending", "running"].includes(a.status) ? prior : a;
			});
		}
		// The live reader's signal changes on reconnect or a continuity gap.
		const limited = same && previous.historyLimited?.signal === signal ? previous.historyLimited : undefined;
		let remaining = 8;
		// Only optional reads within this snapshot may leave a range unverified.
		// Required reads (including write preflights) always propagate the error.
		async function optionalPage(before: number) {
			if (remaining <= 0) return undefined;
			remaining--;
			try {
				const range = await page(before);
				if (next.mobilePage && !range.mobilePage || identity(range) !== identity(next))
					throw new HostError("getSessionConversation", 409);
				return range;
			} catch (cause) {
				if (signal.aborted || !conversationPageLimit(cause)) throw cause;
				return undefined;
			}
		}
		// Stitch a burst back to retained history only when the pages meet.
		async function prepend() {
			const cursor = next.oldestSequence!;
			const older = await optionalPage(cursor);
			if (!older) {
				next.historyLimited = { cursor, signal };
				remaining = 0;
				return;
			}
			next = mergeHistory(older, next);
		}
		if (same) {
			while (remaining && next.hasMoreBefore && next.oldestSequence! > previous.latestSequence + 1)
				await prepend();
			if (next.oldestSequence! <= previous.latestSequence + 1) {
				const boundary = next.oldestSequence;
				headStart = boundary ?? 0;
				next = mergeHistory(previous, next);
				if (previous.requestBoundary && boundary && next.oldestSequence! < boundary)
					next.requestBoundary = Math.min(previous.requestBoundary, boundary);
				if (previous.gaps?.length && boundary && previous.oldestSequence! < boundary)
					next.gaps = [...new Set(previous.gaps.map(first => Math.min(first, boundary)))];
				// A resolution updates the old sequence in place. Refresh retained
				// gates even when newer queued messages own the entire live page.
				const retained = next.activities.filter(a => boundary && a.sequence < boundary &&
					a.status === "pending" && isDecision(a));
				for (const item of retained) {
					(next.unverifiedRequests ??= new Set()).add(item.id);
					const refreshed = await optionalPage(item.sequence + 1);
					if (!refreshed) continue;
					const current = refreshed.activities.find(a => a.sequence === item.sequence && a.id === item.id &&
						a.activityKind === item.activityKind && a.turnId === item.turnId);
					if (current && current.status === "pending" && (!sameRequestTurn(next, refreshed) ||
						current.requestId !== item.requestId || current.revision < item.revision)) continue;
					next.unverifiedRequests?.delete(item.id);
					next.activities = current ? next.activities.map(a => a === item ? current : a) :
						next.activities.filter(a => a !== item);
				}
			}
		}
		// A returned response pins a specific message even when another
		// message from the same turn is already on this page.
		const matches = (item: Message | Activity) => anchor ? item.id === anchor : item.turnId === turnId;
		while (remaining > 0 && next.hasMoreBefore && (anchor || turnId) &&
			(!previous || sequence && limited?.cursor !== next.oldestSequence && next.oldestSequence! > sequence) &&
			!next.messages.some(matches) && !next.activities.some(matches))
			await prepend();
		if (limited && next.hasMoreBefore && next.oldestSequence === limited.cursor) next.historyLimited = limited;
		// Section or image conflicts can concern an entry far behind the
		// head. Recheck just that row, once, on the ordered conversation read.
		const stale = changed.current;
		if (stale && !signal.aborted) {
			changed.current = undefined;
			const history = stale.sequence === 0 && next.historyDetails?.find(r => r.ref.token === stale.token);
			if (history && history.ref.beforeSequence && stale.instance === scope.instance && stale.branch === identity(next)) {
				const range = await optionalPage(history.ref.beforeSequence);
				if (range) next.historyDetails = next.historyDetails?.flatMap(r => r !== history ? [r] :
					range.metadataRef ? [{ ...r, ref: range.metadataRef }] : []);
			}
			const match = (row: Message | Activity) => row.sequence === stale.sequence &&
				(row.bodyRef?.token === stale.token || row.metadataRef?.token === stale.token || row.promptFiles?.some(file => file.token === stale.token));
			if (same && stale.instance === scope.instance && stale.branch === identity(next) && stale.sequence < headStart &&
				(next.messages.some(match) || next.activities.some(match))) {
				let range: Conversation | undefined;
				remaining--;
				try {
					range = await page(stale.sequence + 1);
				} catch (error) {
					if (signal.aborted || error instanceof HostError && [403, 404, 410].includes(error.status)) throw error;
					// Optional content must not disable the verified live thread.
				}
				if (range && range.mobilePage && identity(range) === stale.branch) {
					function replace<T extends Message | Activity>(rows: T[], fresh: T[]) {
						return rows.map(row => match(row) ? fresh.find(item => item.sequence === row.sequence &&
							item.id === row.id && item.revision >= row.revision) ?? row : row);
					}
					next.messages = replace(next.messages, range.messages);
					next.activities = replace(next.activities, range.activities);
				}
			}
		}
		await refreshQueue(next, same ? previous : undefined, optionalPage, headStart);
		return retainHistory(next, !!anchor || !!turnId, anchor, turnId);
	});
	const historyLimited = !!query.pageError || query.verified && !!query.value?.historyLimited &&
		query.value.historyLimited.cursor === query.value.oldestSequence;
	const restoring = !historyLimited && !!sequence && !!query.value?.hasMoreBefore && query.value.oldestSequence! > sequence;
	const busy = query.value?.controller === "busy" || query.value?.messages.some(m => m.streaming);
	useEffect(() => {
		if (!api || query.loading || query.error) return;
		const timer = setTimeout(query.refreshIfIdle, restoring ? 100 : busy ? 900 : 15000);
		return () => clearTimeout(timer);
	}, [api, query.loading, query.synced, query.error, busy, restoring]);
	function earlier() {
		const chat = query.value;
		const cursor = chat?.oldestSequence;
		if (!chat?.hasMoreBefore || !cursor) return;
		const branch = identity(chat);
		const overlaps = (current: ThreadSnapshot) => identity(current) === branch && current.hasMoreBefore &&
			(current.oldestSequence ?? Infinity) <= cursor;
		query.prepend({
			overlaps,
			matches: current => overlaps(current) && current.oldestSequence === cursor,
			async read(client, signal) {
				const older = await readPage(client, scope.reviewer?.sessionId ?? scope.owner, signal, cursor, scope.reviewer);
				if (chat.mobilePage && !older.mobilePage || identity(older) !== branch) throw new HostError("getSessionConversation", 409);
				// The live snapshot owns overlapping sequences, removals and turns.
				// Never join across a branch change or an unfilled gap.
				return current => overlaps(current) ? retainHistory(prependHistory(older, current), true, anchor, turnId) : current;
			},
		});
	}
	// Polls can refresh the live tail while the lookup is in flight. Keep only
	// the requested pages and apply them to the latest compatible snapshot.
	function findRequest(match: (a: Activity) => boolean, current: () => boolean) {
		const chat = query.value;
		if (historyLimited || !chat?.hasMoreBefore || !chat.oldestSequence) return;
		const start = chat.oldestSequence;
		const flags = (head: ThreadSnapshot) => JSON.stringify([...(head.threadState?.waitingOn ?? [])].sort());
		const overlaps = (head: ThreadSnapshot) => current() && !!sameRequestTurn(chat, head) &&
			activeTurn(head)?.id !== head.settledTurn && flags(chat) === flags(head) &&
			!!head.hasMoreBefore && (head.oldestSequence ?? Infinity) <= start;
		query.prepend({
			overlaps,
			matches: head => overlaps(head) && head.oldestSequence === start,
			async read(client, signal) {
				const pages: Conversation[] = [];
				let cursor = start;
				while (pages.length < 4 && current()) {
					let older: Conversation;
					try {
						older = await readPage(client, chat.sessionId, signal, cursor, scope.reviewer);
					} catch (error) {
						// Only the first page shares the manual history cursor.
						if (error instanceof HostError && [403, 404, 410].includes(error.status)) throw error;
						if (cursor === start && conversationPageLimit(error)) throw error;
						break;
					}
					if (signal.aborted || !sameRequestTurn(chat, older) || !older.oldestSequence ||
						older.oldestSequence >= cursor || ![...older.messages, ...older.activities].every(row =>
							Number.isSafeInteger(row.sequence) && row.sequence >= older.oldestSequence! && row.sequence < cursor)) break;
					pages.push(older);
					const found = older.activities.find(match);
					if (found) return head => {
						if (!overlaps(head) || found.sequence >= head.oldestSequence! ||
							head.activities.some(a => a.id === found.id || match(a))) return head;
						const merged = pages.reduce<ThreadSnapshot>((tail, page) => prependHistory(page, tail), head);
						const prefix = retainHistory(merged, true, anchor || found.id, turnId);
						return prefix.activities.includes(found)
							? { ...prefix, requestBoundary: head.requestBoundary ?? head.oldestSequence } : head;
					};
					if (!older.hasMoreBefore) break;
					cursor = older.oldestSequence;
				}
				return head => head;
			},
		});
	}
	function refreshEntry(sequence: number, token: string) {
		if (!query.value) return;
		changed.current = { instance: scope.instance, branch: identity(query.value), sequence, token };
		query.refresh();
	}
	return { ...query, historyLimited, earlier, refreshEntry, findRequest };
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

export function liveChatSession(session: Session) {
	return session.mode === "chat" && session.statusReadiness === "ready" && !presentation(session).closed &&
		!session.taskAgentLocked && !session.taskAgentStopPending && !session.taskCostLimitReached &&
		!session.needsResume && session.activity?.state !== "exited" && session.provisionState !== "failed" && session.status !== "exited";
}

export function canReply(session: Session) {
	return !restriction(session) && liveChatSession(session);
}

export const acceptsMessages = (chat: Conversation) => !chat.liveStateIncomplete && ["ready", "busy", "hibernated"].includes(chat.controller) &&
	chat.threadState?.status !== "system_error" && chat.threadState?.status !== "closed" && !chat.threadState?.archivedAt && !chat.threadState?.closedAt;

export class ChatChanged extends HostError {
	constructor(readonly reason: "recipient" | "branch" | "access" | "closed") {
		super("getSessionConversation", 409);
	}
}

function checkAccess(row: Session, lead = false) {
	if (presentation(row).closed) throw new ChatChanged("closed");
	if (lead ? restriction(row) || row.statusReadiness !== "ready" : !canReply(row)) throw new ChatChanged("access");
}

export const reviewInstance = (lead: Session, reviewer: Reviewer) => JSON.stringify([instance(lead), reviewer.pin]);
export function reviewWriteTarget(reviewer: Reviewer, chat: Conversation) {
	if (!reviewer.run || chat.reviewId !== reviewer.reviewId || !chat.reviewBranchGuard || !chat.conversationId ||
		!chat.activeBranchId) throw new ChatChanged("recipient");
	return { reviewId: reviewer.reviewId, expectedRunId: reviewer.run.id,
		expectedConversationId: chat.conversationId, expectedActiveBranchId: chat.activeBranchId };
}

export const reviewerLive = (chat: Conversation) => !!chat.reviewId && !!chat.reviewBranchGuard && !!chat.conversationId && !!chat.activeBranchId &&
	(chat.controller === "ready" || chat.controller === "busy") && acceptsMessages(chat);

export async function checkDestination(api: PairedClient, scope: ChatScope, signal: AbortSignal, expected?: Conversation, expectedLead?: Session, expectedRow?: Session) {
	const reviewer = scope.reviewer;
	if ((scope.kind === "review") !== !!reviewer) throw new ChatChanged("recipient");
	const sessionId = reviewer?.sessionId ?? scope.owner;
	const { body: { session } } = await api.read("getSession", { sessionId }, signal);
	if (!session || session.id !== sessionId || instance(session) !== (reviewer ? expectedLead && instance(expectedLead) : scope.instance) || (session.projectId ?? "") !== scope.project ||
		expectedRow && (session.kind !== expectedRow.kind || session.harness !== expectedRow.harness || session.taskParentId !== expectedRow.taskParentId || title(session) !== title(expectedRow)) ||
		expectedLead && (session.taskParentId ?? session.id) !== expectedLead.id) throw new ChatChanged("recipient");
	if (reviewer) {
		if (!reviewsApply(session) || scope.owner !== reviewer.reviewId || !expected ||
			scope.instance !== reviewInstance(session, reviewer)) throw new ChatChanged("recipient");
		checkAccess(session, true);
		const selected = (await readReviews(api, session, signal)).members.get(reviewer.pin);
		if (!selected || selected.reviewId !== reviewer.reviewId || selected.readOnly) throw new ChatChanged("recipient");
		const current = await readPage(api, sessionId, signal, undefined, selected);
		if (expected.mobilePage && !current.mobilePage || identity(current) !== identity(expected) || current.reviewId !== expected.reviewId) throw new ChatChanged("branch");
		if (!reviewerLive(current)) throw new ChatChanged("closed");
		return current;
	}
	checkAccess(session);
	if (session.taskParentId) {
		const { body: { session: lead } } = await api.read("getSession", { sessionId: session.taskParentId }, signal);
		if (!lead || lead.id !== session.taskParentId || lead.taskParentId || expectedLead && instance(lead) !== instance(expectedLead) ||
			(lead.projectId ?? "") !== scope.project) throw new ChatChanged("recipient");
		checkAccess(lead, true);
	} else if (expectedLead && instance(session) !== instance(expectedLead)) throw new ChatChanged("recipient");
	const current = await readPage(api, sessionId, signal);
	if (current.liveStateIncomplete || current.harness && current.harness !== session.harness) throw new ChatChanged("access");
	if (expected && (expected.mobilePage && !current.mobilePage || expected.sessionId !== sessionId || identity(current) !== identity(expected))) throw new ChatChanged("branch");
	return current;
}

// Start a new observation window for each distinct operation. Updates during a
// previous upload or phone save are covered by the next authoritative read.
// Only a local refusal at the bridge (including in its slot queue) can repeat
// preflight. Never retry a posted operation or cross a connection/gap boundary.
export async function chatWrite<T>(api: PairedClient, scope: FileScope, lead: Session | undefined, signal: AbortSignal,
	original: WriteGuard, operation: string, run: (guard: WriteGuard) => Promise<T>): Promise<T> {
	for (let retry = 0; ; retry++) {
		if (signal.aborted || !api.writable || api.signal !== original.signal || api.continuity !== original.continuity)
			throw new StaleWrite(operation);
		const guard = original.current() ? original : api.guard(scope.project, [scope.owner, lead?.id ?? scope.owner]);
		try {
			if (!guard.current()) throw new ChatChanged("access");
			return await run(guard);
		} catch (error) {
			if (!(error instanceof StaleWrite) || retry >= 2) throw error;
		} finally {
			if (guard !== original) guard.dispose();
		}
	}
}
