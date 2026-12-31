import { Children, createContext, useContext, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { BookOpen, ChevronDown, ChevronRight, Terminal } from "lucide-react";
import { stripAnsi } from "../../packages/shared/chat/ansi";
import { BotIcon } from "../../packages/product-ui/src/icons";
import { HostError, type PairedClient } from "./client";
import { identity, readPage, type Activity, type ChatScope, type Message } from "./conversation";
import { copyMessage } from "./ChatText";
import { createMarkdownRenderer, Markdown } from "./Markdown";
import { Sheet } from "./Surface";

type Target = { sequence: number; ref: NonNullable<Message["bodyRef"]>; author?: string; stepId?: string; historyBefore?: number };
export const OpenReply = createContext<{
	open: (target: Target) => void;
	reading?: Target;
	setOwner: (button: HTMLButtonElement | null) => void;
}>({ open: () => {}, setOwner: () => {} });

export function validBodyRef(ref: Target["ref"]) {
	return /^[a-f0-9]{64}$/.test(ref.token) && Number.isSafeInteger(ref.bytes) && ref.bytes > 0 &&
		["markdown", "output", "details", "metadata"].includes(ref.format);
}

export type ResponsePin = { handle: string; owner: string; sequence: number; ref: Target["ref"] };

export function responseSource(api: PairedClient, pin: ResponsePin) {
	return { size: pin.ref.bytes, read(offset: number, signal: AbortSignal) {
		if (api.scope.handle !== pin.handle) throw new HostError("section", 409);
		return readSection(api, pin, pin, offset, signal);
	} };
}

export async function readSection(api: PairedClient, scope: Pick<ChatScope, "owner" | "reviewer">, { sequence, ref }: Target, offset: number, signal: AbortSignal) {
	const args = { sequence, offset, token: ref.token, ...(ref.pageLimit !== undefined && {
		pageLimit: ref.pageLimit, beforeSequence: ref.beforeSequence, afterSequence: ref.afterSequence,
	}) };
	const { body } = scope.reviewer ?
		await api.read("getReviewerConversationSection", { reviewId: scope.owner, ...args }, signal) :
		await api.read("getSessionConversationSection", { sessionId: scope.owner, ...args }, signal);
	signal.throwIfAborted();
	api.signal?.throwIfAborted();
	// Reject isolated surrogates. TextEncoder would silently replace them.
	if (body.token !== ref.token || body.offset !== offset || typeof body.text !== "string" ||
		!body.text || body.text.length > 16384 || /[\ud800-\udfff]/u.test(body.text) ||
		body.next !== offset + new TextEncoder().encode(body.text).length ||
		body.next > ref.bytes || body.next - offset > 16384) throw new HostError("section", 409);
	return body;
}

export function ReadBody({ item, author, step, metadata }: {
	item: Message | Activity; author?: string; step?: boolean; metadata?: string;
}) {
	const { open, reading, setOwner } = useContext(OpenReply);
	const ref = metadata ? item.metadataRef : item.kind === "message" && item.streaming && item.bodyRef ?
		{ ...item.bodyRef, partial: true } : item.bodyRef;
	if (!ref) return null;
	if (!validBodyRef(ref) || metadata && ref.format !== "metadata") return <small>Open the full entry on Desktop.</small>;
	const reply = ref.format === "markdown";
	const label = metadata ?? (reply ? "Read full reply" : "Read full output");
	if (step) return <button className="step-part read-body" aria-haspopup="dialog" data-destination={ref.token}
		ref={reading?.stepId === item.id && reading.sequence === item.sequence && (reading.ref.format === "metadata") === !!metadata ? setOwner : undefined}
		onClick={event => {
			event.currentTarget.focus({ preventScroll: true });
			setOwner(event.currentTarget);
			open({ sequence: item.sequence, ref, author, stepId: item.id });
		}}>
		{reply ? <BookOpen /> : <Terminal />}<span>{label}</span><ChevronDown />
	</button>;
	return <button className="ghost read-body" aria-haspopup="dialog" data-destination={ref.token}
		onClick={() => open({ sequence: item.sequence, ref, author })}>
		{reply ? <BookOpen /> : <Terminal />}{label}<ChevronRight />
	</button>;
}

// Use the displayed blocks in order. Literal code can contain any of the
// delimiters that would be ambiguous in prose cut off by the byte budget.
export function excerptQuote(content: HTMLElement) {
	const fragments = [""];
	function separateBlocks() {
		const last = fragments.length - 1;
		if (fragments[last] && !fragments[last].endsWith("\n\n")) fragments[last] += "\n\n";
	}
	function collect(node: Node) {
		if (node instanceof HTMLElement && node.dataset.shortcode) {
			fragments[fragments.length - 1] += node.dataset.shortcode;
		} else if (node.nodeName === "CODE") {
			fragments[fragments.length - 1] += node.textContent;
		} else if (node.nodeType === Node.TEXT_NODE) {
			const [first, ...rest] = (node.textContent ?? "").split(/[*`~]|(?<![\p{L}\p{N}])_+|!?\[|\]|\\$|&(?:#\w*|\w*)$|<(?=[^>]*$)/u);
			fragments[fragments.length - 1] += first;
			fragments.push(...rest);
		} else {
			// A tight list item can start with inline text immediately
			// followed by a nested block. Match the host on both edges.
			const block = /^(BR|HR|LI|UL|OL|P|TH|TD|PRE|H3|BLOCKQUOTE)$/.test(node.nodeName);
			if (block) separateBlocks();
			node.childNodes.forEach(collect);
			if (block) separateBlocks();
		}
	}
	content.querySelectorAll("[data-excerpt]").forEach(collect);
	return fragments.find(part => part.trim())?.trim() ?? "";
}

export function ReplyExcerpt({ item, author }: { item: Message; author: string }) {
	// Lex once before separating the opening block from the card. Blank
	// lines inside fences, lists and block quotes belong to their block.
	const blocks = Children.toArray(createMarkdownRenderer()(item.text));
	const intro = blocks.length > 1 && blocks.shift();
	return <>
		{intro && <div data-excerpt>{intro}</div>}
		<div className="reply-excerpt">
			{blocks.map((block, i) => <div key={i} data-excerpt>{block}</div>)}
			<ReadBody item={item} author={author} />
		</div>
	</>;
}

// Carry an unfinished paragraph or code fence across a window replacement.
// Never parse the middle of a long code block as navigation or prose.
function continuation(text: string) {
	let fence = "";
	let start = 0;
	let index = 0;
	for (const line of text.split("\n")) {
		const marker = /^ {0,3}(`{3,}|~{3,})(.*)$/.exec(line);
		if (marker && !fence) {
			fence = marker[1];
			start = index;
		} else if (marker && marker[1].startsWith(fence) && !marker[2].trim()) {
			fence = "";
		}
		index += line.length + 1;
		if (!fence && !line.trim() && index <= text.length) start = index;
	}
	const tail = text.slice(start);
	if (tail.length < 4096) return tail;
	if (fence) return fence.slice(0, 256) + "\n";
	// An exceptionally long single paragraph can still end inside a link.
	const link = tail.lastIndexOf("[");
	return link >= tail.length - 2048 && !tail.slice(link).includes(")") ? tail.slice(link) : "";
}

export function ReplyReader({ client, scope, target, close, visit, refreshEntry, original }: {
	original?: string;
	refreshEntry: (sequence: number, token: string) => void;
	client?: PairedClient; scope: ChatScope; target: Target; close: () => void; visit: (href: string) => void;
}) {
	const { sequence, author, historyBefore } = target;
	const [history, bind] = useState<Target["ref"] | "inline">();
	const ref = history && history !== "inline" ? history : target.ref;
	const literal = original !== undefined;
	const reply = !literal && ref.format === "markdown";
	const metadata = ref.format === "metadata";
	const title = literal ? "Original feedback" : reply ? "Full reply" : metadata ? author || "Details" : "Command output";
	const [page, setPage] = useState({ start: 0, next: 0, text: original ?? "" });
	const [request, load] = useState<{ offset: number } | undefined>(literal ? undefined : { offset: 0 });
	const [error, report] = useState<ReactNode>();
	const article = useRef<HTMLElement>(null);
	useLayoutEffect(() => {
		if (!request || !client) return;
		const controller = new AbortController();
		const { offset } = request;
		async function read(api: PairedClient) {
			try {
				// A previous head had no upper cursor. Resolve its retained
				// range once on open, then pin every chunk to that fresh token.
				let section = ref;
				if (historyBefore && !history) {
					const range = await readPage(api, scope.reviewer?.sessionId ?? scope.owner, controller.signal, historyBefore, scope.reviewer);
					if (!range.mobilePage || identity(range) !== scope.version || !range.messages.length && !range.activities.length)
						throw new HostError("section", 409);
					if (!range.metadataRef) {
						// The smaller historical state may now fit on the page.
						const text = JSON.stringify({ ...range, messages: undefined, activities: undefined }, null, 2);
						bind("inline");
						setPage({ start: 0, next: 0, text });
						report(undefined);
						return;
					}
					if (!validBodyRef(range.metadataRef)) throw new HostError("section", 409);
					section = range.metadataRef;
				}
				const body = await readSection(api, scope, { ...target, ref: section }, offset, controller.signal);
				if (controller.signal.aborted) return;
				if (historyBefore && !history) bind(section);
				if (!offset && original && !body.text.startsWith(original)) throw new HostError("section", 409);
				// Reparse adjacent sections together so prose, fences and links
				// can cross a transport boundary. Replace the window at 64 KiB.
				setPage(previous => {
					if (!offset) return { start: 0, next: body.next, text: body.text };
					if (body.next - previous.start <= 65536)
						return { ...previous, next: body.next, text: previous.text + body.text };
					const tail = reply ? continuation(previous.text) : "";
					return { start: offset, next: body.next, text: tail + body.text };
				});
				report(undefined);
			} catch (cause) {
				if (controller.signal.aborted) return;
				if (cause instanceof HostError && cause.status === 409 && cause.body?.code === "CHAT_SECTION_CHANGED") {
					if (!historyBefore) refreshEntry(sequence, ref.token);
					report("Entry changed. Return to the conversation and reopen the updated entry.");
					return;
				}
				report(cause instanceof HostError && (cause.unsupported || cause.failure === "LIMIT") ? "Update AO on the host or read this entry on Desktop." :
					cause instanceof HostError && [403, 404, 409].includes(cause.status) ?
						"Entry changed or unavailable. Return to the conversation and refresh." :
						<>Couldn’t load this section. <button className="ghost" onClick={() => load({ offset })}>Retry section</button></>);
			} finally {
				if (!controller.signal.aborted) load(undefined);
			}
		}
		void read(client);
		return () => controller.abort();
	}, [client, request, scope.owner, scope.reviewer?.reviewId, scope.version, sequence, target.ref.token, target.ref.bytes, historyBefore, original]);
	useLayoutEffect(() => {
		if (article.current?.parentElement) article.current.parentElement.scrollTop = 0;
	}, [page.start]);
	return <Sheet panel="reply-reader" title={title} close={close} progress={client && request ? "Loading section…" : undefined}>
		<article ref={article} className={literal ? "full-reply document pr-original" : "full-reply document"}>
			{!literal && !metadata && <div className="byline">{reply ? <BotIcon /> : <Terminal />}{author || (reply ? "Message" : "Command output")}</div>}
			{page.start > 0 && <button className="ghost" disabled={!!request || !client} onClick={() => load({ offset: 0 })}>Read from start</button>}
			{reply ? <div onCopy={copyMessage}><Markdown text={page.text} open={visit} /></div> : <pre tabIndex={0}>{ref.format === "output" ? stripAnsi(page.text) : page.text}</pre>}
			{history === "inline" || page.next === ref.bytes ? <small role="status">{ref.truncated ? "The host truncated this entry. No more was stored." :
				ref.partial && reply ? "End of stored text. This reply may be incomplete." :
				ref.partial ? "End of stored output. The host may have received only part of it." : metadata ? "End of details" : literal ? "End of feedback" : reply ? "End of reply" : "End of output"}</small> :
				!client ? <small role="status">Reconnect to continue reading.</small> :
				!request && error ? <div role="alert">{error}</div> :
				<button className="ghost read-body" disabled={!!request} onClick={() => load({ offset: page.next })}><ChevronDown />Load more</button>}
		</article>
	</Sheet>;
}
