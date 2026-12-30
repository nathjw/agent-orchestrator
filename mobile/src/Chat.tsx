import { useChatRequest, type RequestInbox, type RequestSearch } from "./ChatRequest";
import { Pull } from "./Pull";
import { createPortal } from "react-dom";
import { Fragment, useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { ActionRow, FileIcon } from "./ActionRow";
import { BotIcon } from "../../packages/product-ui/src/icons";
import { readArtifactRef, readRenderRef, renderResourceOwner } from "../../frontend/src/renderer/lib/render-frame";
import { isHtmlArtifact } from "../../packages/shared/artifacts/deliverables";
import { parseSessionLink } from "../../packages/shared/artifacts/links";
import { PromptFiles, promptParts, type Gallery, type Uploads } from "./PromptFiles";
import { excerptQuote, OpenReply, ReadBody, ReplyExcerpt, ReplyReader, validBodyRef } from "./ReplyReader";
import { ChevronUp, CircleCheck, CircleStop, ClipboardList, CloudAlert, Ellipsis, History, Lock, MessageSquare, Quote, RotateCw, Square } from "lucide-react";
import { FileComposer, type Echo } from "./Attachments";
import { Day, TimeButton, useLocalClock, type Clock, type Stamp } from "./ChatTime";
import { InputCard, requestKey, useAnswers } from "./InputCard";
import { string } from "./interaction";
import { FeedbackSource, pullRequestEvent } from "./PullRequestEvent";
import { copyMessage, sourceSelection } from "./ChatText";
import { Markdown, PlainPrompt } from "./Markdown";
import { conversationPageLimit, HostError, type Conversation, type FileScope, type PairedClient, type Session } from "./client";
import { ReviewCopies } from "./ReviewerRows";
import { reviewTarget, type Reviewer } from "./reviewers";
import { crossesGap, reviewInstance, reviewerLive, type ChatScope, type ThreadSnapshot, acceptsMessages, activeTurn, canQuote, canReply, liveChatSession, chatWrite, checkDestination, reviewWriteTarget, identity, recorded, restriction, useConversation, type Activity, type DraftQuote, type Message, type Turn } from "./conversation";
import { agent, instance, presentation, taskRoute, title, useWriteState, valid } from "./discovery";
import { ArtifactLinks, artifactReference, PromptRefresh, type ReportLink, useEvidence } from "./Evidence";
import type { FileEntry } from "./files";
import { ApprovalMenu } from "./ApprovalPolicy";
import { ModelEffortMenu } from "./ModelEffort";
import { ReadState } from "./Status";
import { ChatContext, Connection, HeaderOptions, HeaderScope } from "./Header";
import { Companion, type Navigation } from "./Shell";
import { Confirmation, PortalSheets, Sheet } from "./Surface";
import { QueryState } from "./TaskList";
import { ReadingPane, useDraft, useReadingAnchor, useView, type Scope } from "./Workspace";
import { queueScope, useCreations } from "./QueueEditor";
import { queuedReplies, QueuedReplies } from "./QueuedReplies";
import { Coordination, coordination, humanCarrier, rowArtifacts } from "./Coordination";
import { activityLabel, humanSteer, Steps, useTimeline } from "./Steps";
import { compactLabel, compaction, currentWork, useManualCompact, WorkSignal } from "./ChatWork";
import "./chat.css";

interface Props {
	reviewer?: Reviewer;
	client?: PairedClient;
	handle: string;
	row: Session;
	lead: Session;
	conversationId?: string;
	messageId?: string;
	requestKind?: "user_input" | "approval";
	withdrawn?: boolean;
	inbox?: RequestInbox;
	turnId?: string;
	nav: Navigation;
	stale: boolean;
	recovery?: ReactNode;
	readOnlyHeader?: boolean;
	restoring?: boolean;
	refreshTask?: () => unknown;
	inputCard?: (activity: Activity, chat: Conversation) => ReactNode;
}

function readOnlyStatus(row: Session, chat: Conversation, reason?: string) {
	if (chat.liveStateIncomplete) return <small>Read-only · Conversation state unverified</small>;
	if (reason) return <small>Read-only · {reason}</small>;
	if (row.needsResume) return <small>Read-only · Resume from the task menu</small>;
	if (row.provisionState === "failed") return <small>Read-only · Setup failed</small>;
	const thread = chat.threadState;
	if (thread?.status === "closed" || thread?.archivedAt || thread?.closedAt) return <small>Read-only · Conversation closed</small>;
	if (thread?.status === "system_error") return <small>Read-only · Conversation error</small>;
	if (row.statusReadiness !== "ready") return <small>Read-only · {presentation(row).label}</small>;
	if (chat.controller === "stopped" || row.status === "exited" || row.activity?.state === "exited") {
		return <div className="chat-stopped">
			<span><CircleStop aria-hidden />Agent stopped</span>
			<span><Lock aria-hidden />Read-only</span>
		</div>;
	}
	if (chat.controller === "connecting") return null;
	const state = chat.controller === "recovering" ? "Recovering conversation" : presentation(row).label;
	return <small>Read-only · {state}</small>;
}

// Goal snapshots and clears complete an observation, even mid-turn.
function visibleActivity(item: Activity) {
	return item.activityKind !== "system" || item.detail?.event !== "goal.updated";
}

function ReplyActions({ body, sequence, selected, capture }: {
	body: string; sequence: number; selected: () => string; capture: (text: string) => void;
}) {
	const picked = useRef("");
	const button = useRef<HTMLButtonElement>(null);
	const [brief, show] = useState("");
	const excerpt = (text: string, length: number) => text.length > length ? text.slice(0, length).trimEnd() + "…" : text;
	return <>
		<button ref={button} className="ghost reply-actions" aria-haspopup="dialog" aria-expanded={!!brief}
			aria-label={["Reply actions", sequence, excerpt(body.trim(), 60)].filter(Boolean).join(" · ")}
			onPointerDown={() => { picked.current = selected(); }}
			onPointerCancel={() => { picked.current = ""; }}
			onKeyDown={() => { picked.current = ""; }}
			onClick={() => {
				show(picked.current || selected() || body);
				picked.current = "";
			}}><Ellipsis aria-hidden /></button>
		{brief && <Sheet small title="Reply actions" returnFocus={button.current ?? undefined} close={() => show("")}>
			<div className="capture-reply">
				<p>{excerpt(brief, 240)}</p>
				<button className="ghost" onClick={() => { show(""); capture(brief); }}>
					<ClipboardList aria-hidden />Create work item
				</button>
			</div>
		</Sheet>}
	</>;
}

function Bubble({ message, gallery, uploads, turn, stamp, clock, name, receipt, quote, open, handle, preview, capture, reports }: {
	reports?: ReportLink[];
	message: Message; gallery?: Gallery; uploads: Uploads[]; turn?: Turn; stamp?: Stamp; clock: Clock; name: string; receipt?: string; quote?: (value: string) => void; capture?: (value: string) => void; open: (href: string) => void;
	handle: string; preview: ReturnType<typeof useEvidence>["open"];
}) {
	const content = useRef<HTMLDivElement>(null);
	const picked = useRef("");
	const human = message.origin === "human" || message.authoredByUser;
	const assistant = message.role === "assistant";
	const author = human ? "You" : message.senderDisplayName || (assistant ? name : message.origin);
	const time = useMemo(() => stamp && <TimeButton stamp={stamp} clock={clock} turn={turn} />, [stamp, clock, turn]);
	const feedback = useMemo(() => !message.metadataRef && pullRequestEvent(message, open), [message, open]);
	if (feedback) return <article data-anchor={message.id} data-sequence={message.sequence}>{feedback}
		<ArtifactLinks reports={reports} handle={handle} open={preview} /></article>;
	const { body, content: parts } = promptParts(message.text, message.content, message.clientMessageId, message.promptFiles?.length ? [] : uploads);
	const files = <PromptFiles content={parts} files={message.promptFiles} sequence={message.sequence} gallery={gallery} />;
	const opening = message.promptFiles?.some(file => file.opening);
	// Markdown already renders inline destinations. Only collect the remaining explicit links.
	const links = !message.bodyRef && body.includes("ao://sessions/") ? body.replace(/\]\(ao:\/\/sessions\/[^\s]+\)/g, "") : "";
	function selected() {
		const selection = window.getSelection();
		if (selection?.rangeCount === 1 && content.current?.contains(selection.getRangeAt(0).commonAncestorContainer)) {
			const text = sourceSelection(selection.getRangeAt(0), selection.toString());
			return message.bodyRef ? text : text.trim();
		}
		return "";
	}
	return <article className={human ? "human" : ""} aria-label={human ? "You" : undefined} data-anchor={message.id} data-sequence={message.sequence}>
		<div className="message-content">
			{!human && <div className="byline">
				{assistant && <BotIcon />}<strong>{author}</strong>
				{time}
				{quote && canQuote(message, turn) && !!body.trim() && <button aria-label={message.bodyRef ? "Quote excerpt" : "Quote"} className="ghost" onPointerDown={e => { picked.current = selected(); e.preventDefault(); }}
					onClick={e => {
						const selection = selected() || (e.detail ? picked.current : "");
						picked.current = "";
						// Only the automatic excerpt can be shortened. The host
						// verifies selected text unchanged against the pinned revision.
						if (selection) return quote(selection);
						const node = content.current;
						if (!node) return;
						if (message.bodyRef) return quote(excerptQuote(node));
						const range = document.createRange();
						range.selectNodeContents(node);
						quote(sourceSelection(range, node.innerText ?? node.textContent ?? "").trim());
					}}><Quote /></button>}
				{capture && assistant && (!message.origin || message.origin === "provider") && !message.presentation &&
					!message.messageMetadata && !message.bodyRef && !message.metadataRef && !message.streaming && !!body.trim() &&
					<ReplyActions key={JSON.stringify([message.id, message.sequence, message.revision])}
						body={body} sequence={message.sequence} selected={selected} capture={capture} />}
			</div>}
			{human && (turn?.state === "queued" ? <small>Queued</small> : receipt && <small role="status">{receipt}</small>)}
			{!opening && files}
			<div ref={content} className="message-text">{message.bodyRef ?
				<ReplyExcerpt item={message} author={[author, stamp?.short].filter(Boolean).join(" · ")} /> :
				<Markdown text={body} open={open} />}</div>
			{opening && files}
			<ReadBody item={message} author="Message details" metadata="Message details" />
			{(links || reports?.length) ? <ArtifactLinks reports={reports} text={links} handle={handle} open={preview} /> : null}
		</div>
		{human && time}
	</article>;
}

// Earlier installs saved one draft per task instance without a conversation
// or branch ID. Never reuse its file grants or delivery ID in a new thread.
function EarlierDraft({ scope }: { scope: Scope }) {
	const [draft] = useDraft(scope);
	const [files] = useView<FileEntry[]>(scope, "files", []);
	const [show, setShow] = useState(false);
	if (!draft.text && !files.length) return null;
	return <>
		<button className="ghost" onClick={() => setShow(true)}>View earlier phone draft</button>
		{show && <Sheet title="Earlier phone draft" close={() => setShow(false)} small>
			<p>This draft may belong to a different conversation. Check the host before copying it.</p>
			{draft.text && <label>Select to copy<textarea readOnly value={draft.text} onFocus={e => e.currentTarget.select()} /></label>}
			{!!files.length && <p>Attach files again if needed. {files.map(f => f.name).join(", ")}</p>}
		</Sheet>}
	</>;
}

function Thread({ chat, scope, earlier, recent, refreshEntry, search, availability, ...props }: Props & {
	availability?: ReactNode;
	search: RequestSearch;
	refreshEntry: (sequence: number, token: string) => void; recent: () => void; chat: ThreadSnapshot; scope: ChatScope; earlier?: ReactNode }) {
	const { client, handle, row, lead, messageId, nav, stale, inputCard } = props;
	// Keep changing catalogue details out of the composer key and native file address.
	const { reviewer, ...fileScope } = scope;
	const view = { project: scope.project, instance: scope.instance, agent: scope.owner,
		form: scope.kind + "/" + scope.draft, version: scope.version };
	const origin = "orchestrator";
	const [, seed, readWork] = useDraft(queueScope(scope.project, origin));
	const [, list, readCreations] = useCreations(scope.project);
	const [quote, setQuote] = useView<DraftQuote | undefined>(view, "quote", undefined);
	const [echoes, setEchoes] = useState<Echo[]>([]);
	function show(value?: Echo) {
		setEchoes(previous => value ? [...previous.filter(e => e.id !== value.id), value] :
			previous.filter(e => e.status !== "Sending…"));
	}
	const [recordedId, markRecorded] = useState<string>();
	const [link, inspect] = useState("");
	const [reading, read] = useState<Parameters<typeof ReplyReader>[0]["target"]>();
	// During a group split React detaches and reattaches the same call's
	// button in one commit. Only close if the owner is still absent afterwards.
	const [owner, setOwner] = useState<HTMLButtonElement | null>(null);
	useLayoutEffect(() => {
		if (reading?.stepId && !owner) read(undefined);
		if (!reading && owner?.isConnected) owner.focus({ preventScroll: true });
	}, [reading, owner]);
	const [problem, report] = useState("");
	const [confirm, ask] = useState<{ turn: string; provider?: string; client: PairedClient }>();
	const [stopping, stop] = useView<string | undefined>(view, "interruptPending", undefined);
	const editor = useRef<HTMLTextAreaElement>(null);
	const jump = useRef<(() => void) | null>(null);
	const { open: preview, viewer } = useEvidence({ ...view, form: "chat-evidence" }, client, true);
	function open(target: Parameters<typeof preview>[0], display = preview) {
		const owner = "sessionId" in target && [row, lead].find(s => s.id === target.sessionId && (s.projectId ?? "") === target.project);
		display(owner ? { ...target, instance: instance(owner) } : target);
	}
	const turn = activeTurn(chat);
	const turns = new Map(chat.turns.map(t => [t.id, t]));
	const readiness = useWriteState(client);
	const reviewReason = reviewer && (reviewer.readOnly || restriction(lead) ||
		(lead.statusReadiness !== "ready" ? "Task state unverified" :
			!chat.reviewBranchGuard || !chat.reviewId ? "Update AO on the host to reply to reviewers" :
			!chat.activeBranchId ? "Reviewer branch unverified" : !reviewerLive(chat) ?
			chat.controller === "stopped" ? "Reviewer stopped" : "Reviewer not accepting messages" : undefined));
	const closed = reviewer ? !!reviewReason : !!props.restoring || !canReply(row) || !!restriction(lead) ||
		!!chat.harness && chat.harness !== row.harness || !acceptsMessages(chat);
	const eligible = !closed && !stale && readiness !== "offline";
	const enabled = eligible && readiness === "ready";
	const [posting, setPosting] = useState(false);
	const [acknowledged, acknowledge] = useState<string>();
	const locked = !!stopping && turn?.id === stopping;
	useEffect(() => {
		if (confirm && (!eligible || confirm.client !== client || confirm.turn !== turn?.id || confirm.provider !== turn.providerTurnId)) ask(undefined);
	}, [confirm, client, eligible, turn?.id, turn?.providerTurnId]);
	const waiting = posting || locked && acknowledged === stopping;
	const retry = locked && !waiting;
	const unconfirmed = echoes.filter(e => !recorded(chat, e.id) &&
		!(e.turnId && (e.queued && turns.has(e.turnId) || chat.messages.some(m => m.turnId === e.turnId && m.role === "user") ||
			chat.activities.some(a => a.detail?.sourceTurnId === e.turnId))) &&
		!(e.activityId && chat.activities.some(a => a.id === e.activityId)));
	useEffect(() => {
		if (unconfirmed.length === echoes.length) return;
		for (const echo of echoes) if (!unconfirmed.includes(echo) && echo.status === "Message recorded") markRecorded(echo.id);
		setEchoes(unconfirmed);
	}, [chat, echoes]);
	useEffect(() => {
		if (stopping && !locked && !stale) stop(undefined);
	}, [locked, stopping, stale]);
	// Keep Markdown memoized while routing taps through the current pane layout.
	const openFile = useRef(open);
	openFile.current = open;
	const visit = useCallback((href: string, display?: typeof preview) => {
		const target = artifactReference(handle, href);
		if (target) openFile.current(target, display);
		else inspect(href);
	}, [handle]);
	const session = parseSessionLink(link);
	const navigation = useRef<AbortController | undefined>(undefined);
	const [opening, setOpening] = useState(false);
	useLayoutEffect(() => {
		setOpening(false);
		return () => { navigation.current?.abort(); navigation.current = undefined; };
	}, [client, link]);
	async function follow() {
		if (!session || !client || navigation.current) return;
		setOpening(true);
		const controller = new AbortController();
		navigation.current = controller;
		try {
			const { body: { session: target } } = await client.read("getSession", { sessionId: session.sessionId }, controller.signal);
			if (!valid(target) || target.id !== session.sessionId || (target.projectId ?? "") !== scope.project) throw new Error();
			const parent = target.taskParentId && (await client.read("getSession", { sessionId: target.taskParentId }, controller.signal)).body.session;
			if (target.taskParentId && (!parent || !valid(parent) || parent.taskParentId || parent.id !== target.taskParentId || (parent.projectId ?? "") !== scope.project)) throw new Error();
			if (client.signal.aborted || controller.signal.aborted) return;
			inspect("");
			nav.open(taskRoute(parent || target, {}, parent ? target : undefined));
		} catch {
			if (!controller.signal.aborted) { inspect(""); report("This conversation isn’t available here."); }
		} finally {
			if (navigation.current === controller) { navigation.current = undefined; setOpening(false); }
		}
	}
	const interrupting = useRef<AbortController | undefined>(undefined);
	useLayoutEffect(() => () => interrupting.current?.abort(), [client, eligible, turn?.id, turn?.providerTurnId]);
	async function interrupt() {
		if (!client || confirm?.client !== client || !enabled || interrupting.current || waiting) return;
		const controller = new AbortController();
		interrupting.current = controller;
		setPosting(true);
		const guard = client.guard(scope.project, [row.id, lead.id]);
		ask(undefined);
		report("");
		let dispatched = false;
		try {
			// A new turn can start while we wait for a bridge slot.
			await chatWrite(client, scope, lead, controller.signal, guard, reviewer ? "interruptReviewerConversationTurn" : "interruptSessionConversationTurn", async checked => {
				const latest = await checkDestination(client, scope, controller.signal, chat, lead, row);
				const active = activeTurn(latest);
				if (latest.turnsDeferred || active?.id !== confirm.turn || active.providerTurnId !== confirm.provider || !acceptsMessages(latest)) {
					report("The active turn changed. Review the latest reply.");
					return;
				}
				const sent = () => {
					dispatched = true;
					stop(confirm.turn);
				};
				if (reviewer) {
					if (!confirm.provider || !latest.capabilities?.includes("interrupt")) throw new Error();
					await client.write("interruptReviewerConversationTurn", {
						...reviewWriteTarget(reviewer, latest), expectedTurnId: confirm.turn, expectedProviderTurnId: confirm.provider,
					}, checked, controller.signal, sent);
				} else await client.write("interruptSessionConversationTurn", { sessionId: row.id }, checked, controller.signal, sent);
				acknowledge(confirm.turn);
			});
		} catch (error) {
			// A failed retry cannot settle the original unconfirmed interrupt.
			if (controller.signal.aborted || retry) return;
			if (!dispatched || error instanceof HostError && (error.status >= 400 && error.status < 500 || error.unsupported)) {
				stop(undefined);
				report("Interrupt not applied. Check the current turn and access.");
			}
		} finally {
			guard.dispose();
			interrupting.current = undefined;
			setPosting(false);
			if (!client.signal.aborted) client.invalidate();
		}
	}
	const interruptPending = locked || posting;
	const { manual, compactRequest } = useManualCompact(chat, enabled);
	// A workflow assignment owns the composer, but the assigned turn
	// remains visible to a reader following it from Run.
	const verified = !stale && readiness === "ready" && !interruptPending && (reviewer ?
		reviewer.reviewId === chat.reviewId && !reviewReason :
		liveChatSession(row) && !restriction(lead) && (!chat.harness || chat.harness === row.harness) &&
		(row.interactionState === "workflow" || !restriction(row)));
	const requestOwner = (!client || client.scope.handle === handle) && (lead.projectId ?? "") === scope.project &&
		(row.taskParentId ? row.taskParentId === lead.id : instance(row) === instance(lead)) &&
		(!reviewer || reviewer.sessionId === lead.id);
	const requestClient = requestOwner && verified && enabled && !props.readOnlyHeader ? client : undefined;
	const request = useChatRequest(chat, search, requestClient,
		lead, row, reviewer ? undefined : props.inbox, props.withdrawn ? messageId : undefined);
	// Keep the original page and sequence numbers for history and requests.
	const visible = useMemo(() => ({ ...chat, activities: chat.activities.filter(visibleActivity) }), [chat]);
	const activity = useMemo(() => verified && !request.waiting && !request.target ? currentWork(visible, manual, request.withdrawn) :
		undefined, [visible, verified, manual, request.waiting, request.target, request.withdrawn]);
	const answers = useAnswers(lead, row, chat, !stale, reviewer && scope.instance);
	const queue = useMemo(() => queuedReplies(chat), [chat]);
	const clock = useLocalClock();
	const timeline = useMemo(() => {
		const start = request.boundary;
		return start ? { ...visible, messages: visible.messages.filter(m => m.sequence >= start),
			activities: visible.activities.filter(a => a.sequence >= start) } : visible;
	}, [visible, request.boundary]);
	const { rows, times, runs, save, replaced } = useTimeline(timeline, queue.hidden, view, clock, client, messageId);
	const [uploads] = useView<Uploads[]>(view, "sentFiles", []);
	// Attach the daemon's registered changes once, at the end of their
	// turn. No file discovery or document loads while scrolling.
	const turnFiles = useMemo(() => {
		const last = new Map<string, string>();
		for (const item of rows) {
			const entry = Array.isArray(item) ? item[0].row : item;
			if (entry.turnId) last.set(entry.turnId, entry.id);
		}
		const reports = new Map<string, string[]>();
		for (const turn of chat.turns) {
			const id = last.get(turn.id);
			if (!id || turn.rolledBack || !turn.artifacts?.files?.length) continue;
			const paths = turn.artifacts.files.filter(isHtmlArtifact).map(f => f.path);
			if (paths.length) reports.set(id, [...new Set(paths)]);
		}
		return reports;
	}, [rows, chat.turns]);
	const ended = chat.turns.at(-1);
	const details = chat.metadataRef;
	const historyDetails = chat.historyDetails?.filter(({ ref }) => validBodyRef(ref) && ref.format === "metadata");
	const name = reviewer?.name || agent(row);
	const closedLead = !reviewer && row.kind === "worker" && !row.taskParentId && (row.taskLifecycle === "completed" || row.taskLifecycle === "archived");
	const canInterrupt = turn && !chat.turnsDeferred && !closed && (!reviewer || turn.providerTurnId && chat.capabilities?.includes("interrupt"));
	const interruptStatus = waiting ? "Waiting for the turn to stop…" : retry ? "Interrupt unconfirmed. Review the turn in More." : "";
	const recipient = row.taskParentId ? "Child · " + name + " · " + row.id : name;
	const target = reviewer ? reviewTarget(reviewer) : [recipient, title(row) !== row.id && title(row), !row.taskParentId && row.id].filter(Boolean).join(" · ");

	const gallery = requestOwner && (!reviewer || chat.reviewId === reviewer.reviewId) ?
		{ client, handle, row, open, reviewId: reviewer?.reviewId } : undefined;
	function entry(item: typeof rows[number], reports: ReportLink[], projection: ReturnType<typeof coordination>): ReactNode {
		if (Array.isArray(item)) return <Steps rows={item} scope={view} visit={visit}
			runs={runs} save={save} progress={step => <Fragment key={step.id}>{entry(step, [], coordination(step))}</Fragment>} />;
		const stamp = times.get(item.id);
		if (projection && !projection.embedded) return <>
			<Coordination item={item} projection={projection} clock={clock} handle={handle} visit={visit} preview={open}
				tools={replaced.get(item.id)} files={<PromptFiles content={item.content} files={item.promptFiles} sequence={item.sequence} gallery={gallery} />} />
			{item.kind === "message" && <ArtifactLinks reports={reports} handle={handle} open={open} />}
		</>;
		const embedded = projection && <Coordination item={item} projection={projection} clock={clock} handle={handle} visit={visit} preview={open} />;
		if (item.kind === "message") return <>{embedded}<Bubble gallery={gallery} reports={reports} uploads={uploads} message={humanCarrier(item, projection)} name={name} stamp={stamp} clock={clock}
			turn={turns.get(item.turnId ?? "")} open={visit} receipt={recordedId && recordedId === item.clientMessageId ? "Message recorded" : undefined}
			capture={nav && !reviewer && row.kind === "orchestrator" && scope.project ? text => {
				// Back can close the loading sheet before the editor mounts.
				const creations = readCreations();
				if (!creations.some(c => c.draft === origin)) {
					const work = readWork();
					list([...creations, { draft: origin, lane: "" }]);
					if (!work.text) seed({ ...work, text });
				}
				nav.open({ kind: "brief", lane: "", origin });
			} : undefined} preview={open} handle={handle}
			quote={closed || reviewer ? undefined : text => {
				if (!text.trim()) { report("Select words from the excerpt to quote."); return; }
				if (new TextEncoder().encode(text).length > 24576) { report("Select a shorter quote (24 KiB maximum)."); return; }
				report("");
				setQuote({ text, sequence: item.sequence, messageId: item.id, revision: item.revision, conversationId: chat.conversationId });
				editor.current?.focus({ preventScroll: true });
			}} /></>;
		const steer = item.detail?.event === "steer";
		const from = item.presentation?.metadata?.sender;
		const sender = steer && (string(from?.displayName) ?? string(from?.sessionId) ??
			string(item.detail?.senderDisplayName) ?? string(item.detail?.senderSessionId) ??
			(item.detail?.origin === "automation" ? "Automation" : undefined));
		const text = typeof item.detail?.text === "string" ? item.detail.text : item.summary;
		if (humanSteer(item)) {
			const id = item.detail?.clientMessageId;
			const message: Message = { ...item, kind: "message", text, role: "user", origin: "human",
				streaming: false, editAvailable: false, clientMessageId: typeof id === "string" ? id : undefined };
			return <>{embedded}<Bubble gallery={gallery} uploads={uploads} message={humanCarrier(message, projection)} stamp={stamp} clock={clock} name={name}
				turn={turns.get(item.turnId ?? "")} open={visit} handle={handle} preview={open}
				receipt={recordedId && recordedId === id ? "Message recorded" : undefined} /></>;
		}
		const feedback = steer && !item.metadataRef && pullRequestEvent(item, visit);
		if (feedback) return <article data-anchor={item.id} data-sequence={item.sequence}>{feedback}</article>;
		if (item.activityKind === "system" && !item.bodyRef) {
			if (compaction(item)) {
				const owner = turns.get(item.turnId ?? "");
				if (owner?.rolledBack) return null;
				const done = item.detail?.event === "compaction" && item.status === "completed" &&
					!item.detail.error && item.detail.success !== false;
				const failure = item.status === "failed" || item.detail?.error || item.detail?.success === false;
				if (!done && !failure && item.status !== "cancelled") return null;
				return <div className="compact-event" data-anchor={item.id} data-sequence={item.sequence}>
					{done ? <><CircleCheck />Conversation compacted</> : failure ? "Compaction failed" : "Compaction cancelled"}
				</div>;
			}
			const saved = readArtifactRef(item.detail);
			const render = readRenderRef(item.detail);
			const rendered = render?.artifact;
			if (rendered && (renderResourceOwner(render.path) !== rendered.sessionId ||
				!Number.isSafeInteger(rendered.version) || rendered.version < 0))
				return <p key={item.id}>Saved report unavailable. Check the original owner and version.</p>;
			const file = saved ?? rendered;
			const version = saved?.savedVersion ?? (rendered?.version || undefined);
			const sessionId = saved ? renderResourceOwner(saved.url) : rendered?.sessionId;
			if (file && sessionId) return <article className="activity-line" data-anchor={item.id} data-sequence={item.sequence}>
				<ActionRow icon={<FileIcon path={file.path} />}
					aria-label={[saved?.name || file.path, isHtmlArtifact(file) && "Preview HTML", version && "v" + version].filter(Boolean).join(" · ")}
					onClick={() => open({ handle, project: rendered?.projectId ?? scope.project, sessionId,
						path: file.path, artifactId: file.artifactId, version,
						fingerprint: saved?.fingerprint ?? (typeof rendered?.fingerprint === "string" ? rendered.fingerprint : undefined) })}>
					<bdi>{saved?.name || file.path}</bdi>
					{version && " · v" + version}
				</ActionRow>
			</article>;
		}
		// Inbox can confirm a Desktop resolution before this page catches up.
		// Keep the anchor, but retire even an open confirmation for this pin.
		if (request.withdrawn.has(item.id) && item.status === "pending")
			return <article data-anchor={item.id} role="status">This request is no longer open.</article>;
		const decision = ["user_input", "approval"].includes(item.activityKind);
		return <article ref={request.target === item ? request.observe : undefined} data-anchor={item.id} data-sequence={item.sequence}>
			{!decision && <div className="activity-line"><small>{steer ? "Guidance" : activityLabel(item)}</small>
				{sender && <small>{sender}</small>}</div>}
			{decision && item.metadataRef ? <>
				<strong>{item.activityKind === "approval" ? "Approval request" : "Question"}</strong>
				{item.summary && <p>{item.summary}</p>}
				<ReadBody item={item} author="Request details" metadata="Read full request" />
				{item.status === "pending" && <small>Respond on Desktop.</small>}
			</> : decision && (item.desktopDetails || item.bodyRef || item.status === "pending" && request.unverified(item)) ? <p role="status">Review the complete request on Desktop.</p> :
				decision ? inputCard?.(item, chat) ?? <InputCard key={requestKey(chat, item)} item={item} chat={chat}
				client={requestClient} row={row} lead={lead} enabled={!!requestClient} scope={scope} answers={answers} /> : <>
				{steer && <PromptFiles content={item.content} files={item.promptFiles} sequence={item.sequence} gallery={gallery} />}
				{item.bodyRef ? <><p>{steer ? <PlainPrompt text={text} /> : text}</p><ReadBody item={item} author={sender || undefined} /></> :
					<Markdown text={text} open={visit} />}
				<ReadBody item={item} author="Entry details" metadata="Entry details" />
			</>}
		</article>;
	}
	return <OpenReply.Provider value={{ open: read, reading, setOwner }}>
		{details && validBodyRef(details) && details.format === "metadata" &&
			<HeaderOptions more section="links">
				<button className="ghost" aria-haspopup="dialog" onClick={() => read({ sequence: 0, ref: details, author: "Conversation details" })}>
					<History />Conversation details
				</button>
			</HeaderOptions>}
		{!!historyDetails?.length && <HeaderOptions more section="links">
			{historyDetails.map(({ start, end, ref }) => {
				const label = "Earlier conversation details · " + start + (end > start + 1 ? "–" + (end - 1) : "");
				return <button key={start} className="ghost" aria-haspopup="dialog"
					onClick={() => read({ sequence: 0, ref, author: label, historyBefore: ref.beforeSequence ? undefined : end })}><History />{label}</button>;
			})}
		</HeaderOptions>}
		{(!reviewer || chat.reviewId === reviewer.reviewId) && <ChatContext usage={chat.usage} />}
		{!closedLead && <ModelEffortMenu {...{ client, scope, row, lead, target, chat, stale }} closed={closed || !!props.readOnlyHeader} />}
		{!closedLead && !reviewer && <ApprovalMenu {...{ client, scope, row, lead, chat, stale }} closed={closed || !!props.readOnlyHeader} />}
		{closed && !props.readOnlyHeader && readOnlyStatus(row, chat, reviewReason || restriction(lead) || restriction(row))}
		<FeedbackSource.Provider value={{ client, scope, refreshEntry }}><div className="thread document" onCopy={copyMessage}>
			<ReadingPane jumpRef={jump} scope={readingScope(scope)} ordered label="Conversation" refresh={props.refreshTask} refreshLabel="conversation" follow messageId={request.pin ?? messageId}>
				{request.boundary ? <div className="earlier">
					<button className="ghost" onPointerDown={event => event.preventDefault()} onClick={request.reveal}>
						<ChevronUp aria-hidden />Earlier messages
					</button>
				</div> : earlier}
				{!stale && !rows.length && !chat.messages.length && !chat.hasMoreBefore && !activity && !unconfirmed.length &&
					chat.conversationId && !chat.liveStateIncomplete && (acceptsMessages(chat) || chat.controller === "stopped") &&
					<ReadState pane icon={MessageSquare} label="No messages yet." />}
				{rows.map((item, index) => {
					const first = Array.isArray(item) ? item[0].row : item;
					const previous = rows[index - 1];
					const gap = previous && crossesGap(chat, (Array.isArray(previous) ? previous.at(-1)!.row : previous).sequence, first.sequence);
					const id = first.id;
					const reports: ReportLink[] = (turnFiles.get(id) ?? []).map(reference =>
						({ reference, project: scope.project, sessionId: row.id }));
					const projection = Array.isArray(item) ? undefined : coordination(item);
					if (!projection && !Array.isArray(item)) reports.push(...rowArtifacts(item));
					return <Fragment key={id}>{gap && <div>
						<small>Some messages between these entries are unloaded.</small>
						<button className="ghost" onClick={() => {
							// A deep link may take many manual reads to reach. Keep
							// its window mounted while resuming live follow.
							jump.current?.();
							if (!messageId) recent();
						}}>Return to recent history</button>
					</div>}<Day stamp={times.get(id)} />{entry(item, reports, projection)}
						{!Array.isArray(item) && item.desktopDetails && !item.metadataRef && item.kind === "message" && <small>Additional message details are available on Desktop.</small>}
						{first.kind !== "message" && !!reports.length && <ArtifactLinks reports={reports} handle={handle} open={open} />}
					</Fragment>;
				})}
				{chat.desktopDetails && !chat.metadataRef && <small>Additional conversation details are available on Desktop.</small>}
				{answers.previous}
				{ended && ["failed", "interrupted", "cancelled"].includes(ended.state) && <>
					<div className="activity-line"><p>Turn {ended.state}{ended.errorMessage && " · " + ended.errorMessage}</p></div>
				</>}
				{unconfirmed.map(echo => !echo.queued && <article key={echo.id} className="human" data-anchor={echo.id}>
					<small role="status">You · {echo.status}</small>{echo.quote && <blockquote>{echo.quote.text}</blockquote>}<PlainPrompt text={echo.text} />
					<PromptFiles pending content={echo.files} />
				</article>)}
			</ReadingPane>
		</div></FeedbackSource.Provider>
		{/* Keep the first visible message in place as the connection settles. */}
		{availability}
		{closed && problem && <p role="alert">{problem}</p>}
		{reviewer ? <ReviewCopies lead={lead} member={reviewer} excludeVersion={scope.version} /> :
			<EarlierDraft scope={{ ...view, version: "1" }} />}
		<QueuedReplies gallery={gallery} uploads={uploads} clock={clock} client={client} scope={scope} view={view} row={row} lead={lead} target={target}
			chat={chat} entries={queue.entries} pending={unconfirmed.filter(e => e.queued)}
			enabled={enabled && !interruptPending} eligible={eligible && !interruptPending} report={report} />
		<WorkSignal work={request.signal ?? activity} />
		<FileComposer scope={fileScope} client={client} handle={handle} disabled={stale || interruptPending} closed={closed}
			controls={{ compactRequest, compacting: activity?.label === compactLabel, snapshot: chat, row, lead, reviewer, editor, quote, removeQuote: () => setQuote(undefined), echo: show,
				recipient, target, feedback: problem, clearFeedback: () => report(""), interruptStatus,
				interrupt: canInterrupt && <button className="ghost"
					disabled={!enabled || waiting} onClick={() => client && ask({ turn: turn.id, provider: turn.providerTurnId, client })}>
					<Square />{retry ? "Retry interrupt" : "Interrupt response"}</button> }} />
		{reading && <ReplyReader refreshEntry={refreshEntry} client={client} target={reading} scope={scope} close={() => read(undefined)} visit={visit} />}
		{viewer}
		{confirm && <Confirmation title="Interrupt this turn?" disabled={!enabled || waiting} cancel={() => ask(undefined)} confirm={interrupt} confirmLabel="Interrupt">
			Stop the current response and cancel messages queued behind it, including those from Desktop or other devices.
			Work already done stays on the host. Send a new message to continue.<br />{target}
		</Confirmation>}
		{link && <Sheet title="Link destination" close={() => inspect("")} small>
			<label>Select to copy<textarea readOnly value={link} onFocus={e => e.currentTarget.select()} /></label>
			{session && (session.projectId === "__standalone__" ? "" : session.projectId) === scope.project ?
				<button disabled={!client || opening} aria-busy={opening} onClick={follow}>Open conversation</button> : <p>Open this link outside AO.</p>}
		</Sheet>}
	</OpenReply.Provider>;
}

const readingScope = (scope: FileScope): Scope => ({ project: scope.project, instance: scope.instance, form: "conversation" });

export function Chat(props: Props) {
	const { row, client, turnId, reviewer } = props;
	const scope: ChatScope = { project: row.projectId ?? "", owner: reviewer?.reviewId ?? row.id,
		instance: reviewer ? reviewInstance(row, reviewer) : instance(row), reviewer,
		kind: reviewer ? "review" : "chat", draft: "reply", version: "1" };
	const anchor = useReadingAnchor(readingScope(scope));
	const query = useConversation(client, scope, props.messageId || (!turnId ? anchor?.start ?? anchor?.item : undefined),
		props.messageId || turnId ? undefined : anchor?.sequence, turnId);
	const absent = reviewer && (query.value && !query.value.conversationId || query.error?.body?.code === "SESSION_NOT_FOUND");
	const terminal = reviewer && query.error?.body?.code === "SESSION_MODE_MISMATCH";
	const chat = absent || terminal ? undefined : query.value;
	const messageId = props.messageId ?? (turnId ? chat?.messages.find(m => m.turnId === turnId)?.id ??
		chat?.activities.find(a => a.turnId === turnId && visibleActivity(a))?.id : undefined);
	const changed = props.conversationId && chat && props.conversationId !== chat.conversationId;
	const missing = chat && (messageId ? ![...chat.messages, ...chat.activities].some(item =>
		item.id === messageId && (!turnId || item.turnId === turnId)) : !!turnId);
	const replaced = props.requestKind && chat && !missing &&
		!chat.activities.some(item => item.id === messageId && item.activityKind === props.requestKind);
	const unavailable = changed ? "The linked conversation is no longer available." :
		replaced ? "This request has changed. Go back to choose again." : undefined;
	const earlier = !unavailable && chat?.hasMoreBefore && <div className="earlier">
		{query.historyLimited && <span role="status"><History aria-hidden />Earlier messages unavailable</span>}
		<button className={missing && !query.historyLimited ? undefined : "ghost"}
			data-destination={JSON.stringify(["earlier", identity(chat), chat.oldestSequence])}
			disabled={!query.verified || query.prepending} aria-busy={query.prepending}
			onPointerDown={event => event.preventDefault()} onClick={query.earlier}
			aria-label={query.historyLimited ? "Retry earlier messages" : undefined}>
			{query.historyLimited ? "Retry" : <><ChevronUp aria-hidden />Earlier messages</>}
		</button>
	</div>;
	const limited = conversationPageLimit(query.error);
	const { phase } = useContext(Connection);
	const emptyPage = !chat || !chat.messages.length && !chat.activities.length && !chat.hasMoreBefore;
	const connecting = !phase && client && !query.error && !absent && !unavailable && !missing &&
		(!chat || !query.verified && emptyPage || !reviewer && chat.controller === "connecting" &&
			!readOnlyStatus(row, chat, restriction(props.lead) || restriction(row)));
	const availability = connecting ? <ReadState pane={emptyPage} label="Connecting…" /> :
		!phase && client && chat && !query.error && !query.verified && <small role="status">Last known messages</small>;
	const read = () => Promise.all([query.refreshIfIdle(), props.refreshTask?.()]);
	if (limited && !chat) return <div className="chat">
		<div className="chat-recovery">
			<CloudAlert aria-hidden />
			<strong role="status">Couldn’t load the latest messages</strong>
			<p>{query.error?.failure === "LIMIT" ? "Try again. If your host runs an older version of AO, update it or read this chat on Desktop." :
				"Try again. If the chat still won’t open, you can read it on Desktop."}</p>
			<button className="ghost" disabled={!client} onClick={query.refresh}><RotateCw aria-hidden />Retry conversation</button>
		</div>
		<Pull name="conversation" read={read} />
	</div>;
	return <div className="chat">
		{connecting && emptyPage ? availability :
			limited ? <p role="status">Latest messages unverified. Retry before sending or responding.</p> :
			absent ? <p role="status">No saved conversation for this review.</p> : terminal ?
			<p role="status">Terminal only · Use Desktop to inspect this reviewer.</p> :
			query.error && <QueryState query={query} name={reviewer ? "reviewer history" : "conversation"} />}
		{query.error && !terminal && <button className="ghost" disabled={!client} onClick={query.refresh}>Retry conversation</button>}
		{!limited && (query.error || absent) && !chat && props.recovery}
		{(!chat || unavailable || missing) && <Pull name="conversation" read={read} />}
		{chat && <>
			{!changed && !props.messageId && turnId && <small>Assigned turn · {messageId ? chat.turns.find(t => t.id === turnId)?.state : "Outside this page"}</small>}
			{unavailable || missing ? <section className="missing-target">
				<p role="status">{unavailable ?? (messageId ? "The linked message" : "The assigned turn") + " isn’t in this page."}</p>
				{earlier}
				{props.recovery}
			</section> : <PromptRefresh.Provider value={query.refreshEntry}><Thread search={query} refreshEntry={query.refreshEntry} earlier={earlier} recent={query.refreshFromHead} {...props} refreshTask={read} messageId={messageId} key={JSON.stringify([props.handle, scope.project, instance(props.lead), scope.instance, identity(chat)])} chat={chat} stale={props.stale || !query.verified}
				availability={!emptyPage && availability} scope={{ ...scope, version: identity(chat) }} /></PromptRefresh.Provider>}
		</>}
	</div>;
}

export function CompanionChat({ pane, hidden, row, ...props }: Omit<Props, "row"> & { pane: HTMLDivElement | null; hidden?: boolean; row?: Session }) {
	// A dialog stays foreground even if a fold hides its conversation.
	const [sheets, count] = useState(0);
	const present = useCallback(() => {
		count(n => n + 1);
		return () => count(n => n - 1);
	}, []);
	// Shell keeps the portal node mounted when a native split hides the
	// companion. A foreground reader must outlive the slot's visibility.
	const retained = useRef(pane);
	useLayoutEffect(() => {
		if (pane || !sheets) retained.current = pane;
	}, [pane, sheets]);
	const target = pane ?? (sheets ? retained.current : null);
	return target && createPortal(<div className="chat">
		<Companion.Provider value={undefined}>
			<PortalSheets.Provider value={{ present }}>
				<HeaderScope active={!!pane && !hidden}>
					<Chat row={row ?? props.lead} {...props} client={hidden && !sheets ? undefined : props.client} />
				</HeaderScope>
			</PortalSheets.Provider>
		</Companion.Provider>
	</div>, target);
}
