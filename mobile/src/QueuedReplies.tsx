import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { useEvidence } from "./Evidence";
import { PlainPrompt } from "./Markdown";
import { ReadBody } from "./ReplyReader";
import { promptAttachments, promptParts, PromptFiles, type Gallery, type Uploads } from "./PromptFiles";
import type { Echo } from "./Attachments";
import { HostError, type Conversation, type FileScope, type PairedClient, type Promotion, type Session } from "./client";
import { acceptsMessages, activeTurn, chatWrite, checkDestination, matchesPrompt, waitingTurns, type Message, type ThreadSnapshot, type Turn } from "./conversation";
import { cadence, type Clock } from "./ChatTime";
import { Sheet } from "./Surface";
import { useCommitView, useView, type Scope } from "./Workspace";

type Entry = { turn: Pick<Turn, "id" | "queuedPrompt">; message?: Message };
type Attempt = { source: string; active: string; provider: string; activity?: string };
type Review = { client: PairedClient; target: string; body: Promotion };
const changed = "The queue or running turn changed. Choose again.";
const uncertain = "Steer unconfirmed. Check the conversation for guidance. Nothing will be retried.";

function owned(m: Message) {
	const p = m.presentation;
	if (p?.direction === "incoming" && !p.embedded && ["agent_message", "agent_progress"].includes(p.metadata?.sourceKind ?? "")) return false;
	return m.origin === "human" || m.origin === "automation" && m.authoredByUser;
}

function queuedAuthor(message?: Message) {
	return message && owned(message) ? "You" : message?.senderDisplayName || message?.origin || "Unconfirmed";
}

export function queuedReplies(chat: ThreadSnapshot) {
	const byTurn = new Map<string, Message>();
	const turns = waitingTurns(chat);
	const waiting = new Map(turns.map(t => [t.id, t]));
	for (const m of [...chat.messages, ...(chat.offPage ?? [])]) {
		const turn = m.turnId && waiting.get(m.turnId);
		if (turn && m.role === "user" && (!turn.queuedPrompt || m.id === turn.queuedPrompt.messageId))
			byTurn.set(turn.id, m);
	}
	const entries: Entry[] = turns.filter(t => !chat.turnsDeferred || byTurn.has(t.id))
		.map(turn => ({ turn, message: byTurn.get(turn.id) }));
	// A deferred prefix cannot establish positions for the other prompts.
	// Show their verified membership without inventing a steerable turn.
	if (chat.turnsDeferred) {
		for (const message of chat.messages) {
			if (message.queued && message.role === "user" && message.turnId && !waiting.has(message.turnId))
				entries.push({ turn: { id: message.turnId }, message });
		}
	}
	const hidden = new Set(entries.flatMap(({ message }) => message && owned(message) ? [message.id] : []));
	return { entries, hidden };
}

// Include automation in a reviewed prefix even though it is never a
// selectable source. Older daemons ignore the body, so require references.
function reviewFor(chat: Conversation, count: number): Promotion | undefined {
	const active = activeTurn(chat);
	if (chat.turnsDeferred || !active?.providerTurnId || !chat.capabilities?.includes("steer") || !acceptsMessages(chat)) return;
	const prefix: Promotion["prefix"] = [];
	for (const turn of waitingTurns(chat).slice(0, count)) {
		const ref = turn.queuedPrompt;
		if (!ref?.messageId || !Number.isSafeInteger(ref.revision) || ref.revision < 0) return;
		const prompt = chat.messages.find(message => message.id === ref.messageId);
		if (prompt && (prompt.bodyRef || prompt.desktopDetails || !matchesPrompt(turn, prompt) || prefix.length === count - 1 && !owned(prompt))) return;
		prefix.push({ turnId: turn.id, messageId: ref.messageId, revision: ref.revision });
	}
	if (prefix.length === count) return { conversationId: chat.conversationId, activeTurnId: active.id,
		providerTurnId: active.providerTurnId, prefix };
	return undefined;
}

function refusal(error: unknown) {
	if (!(error instanceof HostError)) return;
	if (error.failure === "STALE") return changed;
	if (error.body?.code === "CHAT_CONTROLLER_NOT_READY") return "The agent isn’t ready. Check the latest turn.";
	if (error.body?.code === "UPDATE_IN_PROGRESS") return "Host update in progress. Check the queue after reconnecting.";
	if (error.status === 501 || error.body?.code === "CHAT_STEER_UNSUPPORTED") return "This agent can’t take guidance.";
	if (error.body?.code === "CHAT_UNSUPPORTED_STEER_CONTENT") return "This agent can’t steer these attachments. Leave them queued.";
	if (error.body?.code === "CHAT_PROMOTION_UNCERTAIN") return;
	if (error.body?.code === "CHAT_NO_ACTIVE_TURN") return "The running turn ended. Check the latest reply.";
	if (error.body?.code === "CHAT_TURN_NOT_STEERABLE" || error.body?.code === "CHAT_PROVIDER_REFUSED")
		return "This turn refused guidance. Check the queue.";
	if (error.status === 401 || error.status === 403) return "Access expired. Reconnect to check the queue.";
	if (error.status >= 400 && error.status < 500) return changed;
	return undefined;
}

function QueuedTime({ clock, turn, message }: Entry & { clock: Clock }) {
	// Reordering reassigns requestedAt. Only the verified prompt owns its enqueue time.
	if (!turn.queuedPrompt || !message || !matchesPrompt(turn, message)) return null;
	const queued = owned(message) && cadence(clock)(message.createdAt, "Queued")?.short;
	return queued ? <time className="chat-time" dateTime={message?.createdAt}>Queued {queued}</time> : null;
}

function Content({ message, uploads, gallery }: { message: Message; uploads: Uploads[]; gallery?: Gallery }) {
	const { body, content } = promptParts(message.text, message.content, message.clientMessageId, message.promptFiles?.length ? [] : uploads);
	return <><PromptFiles gallery={gallery} content={content} files={message.promptFiles} sequence={message.sequence} /><PlainPrompt text={body} /><ReadBody item={message} author={queuedAuthor(message)} />
		<ReadBody item={message} author="Message details" metadata="Message details" /></>;
}

interface Props {
	uploads: Uploads[];
	clock: Clock;
	client?: PairedClient; scope: FileScope; view: Scope; row: Session; lead: Session; target: string;
	chat: ThreadSnapshot; entries: Entry[]; pending: Echo[]; enabled: boolean; eligible: boolean;
	report: (value: string) => void;
}

export function QueuedReplies({ uploads, clock, client, scope, view, row, lead, target, chat, entries, pending, enabled, eligible, report }: Props) {
	const [open, show] = useState(false);
	const evidence = useEvidence({ ...view, form: "queued-evidence" }, client);
	const gallery = client && scope.kind === "chat" ? { client, handle: client.scope.handle, row, open: evidence.open } : undefined;
	const [review, select] = useState<Review>();
	const [attempt, save, current] = useView<Attempt | undefined>(view, "promotion", undefined);
	const commit = useCommitView<Attempt>(view, "promotion");
	const [posting, setPosting] = useState(false);
	const request = useRef<AbortController | null>(null);
	useLayoutEffect(() => () => request.current?.abort(), [client, eligible]);
	const count = entries.length + pending.length;
	const through = review?.body.prefix.length ?? 0;
	const unknown = entries.findIndex(({ turn, message }) => message?.bodyRef || message?.desktopDetails || !turn.queuedPrompt || !matchesPrompt(turn, message));
	const valid = review && (unknown < 0 || unknown >= through) && client === review.client &&
		eligible && target === review.target &&
		JSON.stringify(review.body) === JSON.stringify(reviewFor(chat, through));
	useEffect(() => {
		if (review && !valid) { select(undefined); show(false); report(changed); }
		if (!count) show(false);
	}, [review, valid, count]);

	// A lost HTTP reply is not permission to repeat the write. Only a
	// matching activity or an acknowledged removal settles this receipt.
	useEffect(() => {
		if (!attempt || posting) return;
		const destination = chat.turns.find(t => t.id === attempt.active);
		const guidance = chat.activities.find(a => a.detail?.event === "steer" && a.detail.sourceTurnId === attempt.source);
		const landed = guidance && guidance.turnId === attempt.active && destination?.providerTurnId === attempt.provider &&
			(!attempt.activity || guidance.id === attempt.activity);
		const gone = !chat.turnsDeferred && !entries.some(e => e.turn.id === attempt.source);
		if (gone && (landed || attempt.activity && !guidance)) {
			save(undefined);
			report("");
		} else if (!attempt.activity || guidance) {
			report(uncertain);
			if (gone && activeTurn(chat)?.id !== attempt.active) save(undefined);
		}
	}, [attempt, posting, chat]);

	const unavailable = scope.kind === "review" ? "Reviewer messages queue for the next turn. Steering is unavailable." : !client || client.signal.aborted ? "Offline · Reconnect to steer." :
		chat.turnsDeferred ? "Queue details incomplete. Check Conversation details." : !chat.capabilities?.includes("steer") ? "This agent can’t take guidance." :
		!activeTurn(chat)?.providerTurnId ? "No confirmed running turn." : !eligible ? "Steer unavailable. Check the task status." : "";
	// A single native image supplies no steer text. File references, excerpts
	// and a reviewed multi-message batch are formatted by the host.
	const first = entries[0] && matchesPrompt(entries[0].turn, entries[0].message) ? entries[0].message : undefined;
	const needsText = first && !first.text.trim() && !first.hasStoredText && !first.content?.some(p => p.type === "excerpt" || p.fileReference);
	const blocked = !enabled || posting || !!attempt;
	function allowed(i: number) {
		const message = entries[i]?.message;
		return !(i === 0 && needsText) && !unavailable && (unknown < 0 || i < unknown) && !!message && owned(message);
	}
	async function promote(body: Promotion) {
		if (!client || blocked || current() || request.current || !allowed(body.prefix.length - 1)) return;
		const controller = new AbortController();
		request.current = controller;
		setPosting(true);
		select(undefined);
		show(false);
		report("");
		const guard = client.guard(scope.project, [row.id, lead.id]);
		const source = body.prefix.at(-1)!.turnId;
		const receipt = { source, active: body.activeTurnId, provider: body.providerTurnId };
		let submitted = false;
		try {
			await commit(receipt, controller.signal);
			const { body: result } = await chatWrite(client, scope, lead, controller.signal, guard, "promoteQueuedSessionConversationTurn", async checked => {
				const fresh = await checkDestination(client, scope, controller.signal, chat, lead, row);
				if (fresh.harness !== chat.harness || JSON.stringify(reviewFor(fresh, body.prefix.length)) !== JSON.stringify(body))
					throw new HostError("promotion", 409);
				return client.write("promoteQueuedSessionConversationTurn",
					{ sessionId: scope.owner, turnId: source, body }, checked, controller.signal, () => { submitted = true; });
			});
			if (result.sourceTurnId !== source || result.providerTurnId !== receipt.provider ||
				typeof result.activityId !== "string" || !result.activityId.trim()) throw new Error("Unconfirmed");
			save({ ...receipt, activity: result.activityId });
		} catch (error) {
			const reason = refusal(error);
			if ((!submitted || reason) && current() === receipt) save(undefined);
			if (controller.signal.aborted) return;
			report(reason ?? (submitted ? uncertain : "Couldn’t verify or save the queue. Steer wasn’t sent."));
		} finally {
			guard.dispose();
			request.current = null;
			setPosting(false);
			if (!client.signal.aborted) client.invalidate();
		}
	}
	function choose(n: number) {
		const body = reviewFor(chat, n);
		if (!body || !client || blocked) return;
		if (n === 1) void promote(body);
		else select({ body, client, target });
	}
	if (!count || !pending.length && entries.every(e => e.message && !owned(e.message))) return null;
	const parts = first && promptParts(first.text, first.content, first.clientMessageId, first.promptFiles?.length ? [] : uploads);
	const preview = (first ? parts?.body || promptAttachments(parts?.content, first.promptFiles)[0]?.file.name || "Attachment" :
		entries.length ? "Waiting for message details…" : pending[0]?.text)?.slice(0, 200);
	const label = chat.turnsDeferred || count === 1 ? "Queued" : count + " queued";
	const sending = pending.some(e => e.status === "Sending…");
	const pendingLabel = sending ? " · Pending confirmation" : "";
	return <>
		<div className="queued-replies">
			<button className="ghost" aria-label={(chat.turnsDeferred ? "Show queued messages" : "Show " + count + " queued " + (count === 1 ? "message" : "messages")) + " · " + preview + pendingLabel}
				onClick={() => show(true)}>
				<strong role="status">{label}</strong><span>{sending && <b>Pending · </b>}{preview && (parts?.body || !entries.length) ? <PlainPrompt text={preview} /> : preview}</span>
			</button>
			{allowed(0) && <button key={entries[0].turn.id} className="ghost" disabled={blocked} onClick={() => choose(1)}>Steer</button>}
		</div>
		{open && <Sheet key={valid ? "review" : "list"} title={valid ? "Steer through message " + through : "Queued messages"}
			close={() => valid ? select(undefined) : show(false)}>
			{valid && <p>{target} will receive these {through} messages together, in order.</p>}
			{!valid && (unavailable || unknown >= 0 || attempt) && <p role="status">{unavailable || (attempt ?
				attempt.activity ? "Guidance accepted. Refreshing…" : uncertain : "Queue details unverified. Refresh or update the host before steering.")}</p>}
			{entries.slice(0, valid ? through : entries.length).map(({ turn, message }, i) =>
				<section key={turn.id} className="queued-entry">
					<strong>{!chat.turnsDeferred && (i + 1) + ". "}{queuedAuthor(message)}</strong>
					<QueuedTime clock={clock} turn={turn} message={message} />
					{message && matchesPrompt(turn, message) ? <Content gallery={gallery} uploads={uploads} message={message} /> : "Waiting for message details…"}
					{!valid && !i && needsText && <small>Steering this attachment alone requires text. It stays queued.</small>}
					{!valid && allowed(i) && <button className="secondary" disabled={blocked} onClick={() => choose(i + 1)}>
						{i ? "Steer through message " + (i + 1) : "Steer"}</button>}
				</section>)}
			{!valid && pending.map(echo => <section key={echo.id} className="queued-entry"><strong>{echo.status}</strong>
				{echo.quote && <blockquote>{echo.quote.text}</blockquote>}<PlainPrompt text={echo.text} />
				<PromptFiles pending content={echo.files} /></section>)}
			{valid && <><button disabled={blocked} onClick={() => promote(review.body)}>Steer {through} messages</button>
				<button className="secondary" onClick={() => select(undefined)}>Back</button></>}
			{evidence.viewer}
		</Sheet>}
	</>;
}
