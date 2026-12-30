import { createContext, memo, useContext, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { ChevronLeft, ChevronRight, Info } from "lucide-react";
import { GitPullRequestIcon } from "../../packages/product-ui/src/icons";
import {
	forgeURL, readPullRequestAutomation, hasPullRequestEnvelope, pullRequestText, maxPullRequestText,
	type FailedCheck, type PullRequestAutomation, type ReviewComment,
} from "../../packages/shared/chat/pull-request-automation";
import { HostError, type PairedClient } from "./client";
import type { Activity, Message } from "./conversation";
import { Evidence } from "./Evidence";
import { copyMessage } from "./ChatText";
import { createMarkdownRenderer, markdownPreview } from "./Markdown";
import { readSection, ReplyReader, validBodyRef } from "./ReplyReader";
import { Sheet } from "./Surface";

type FileTarget = Parameters<typeof Evidence>[0]["target"];
type Open = (href: string, display?: (file: FileTarget) => void) => void;
type Source = Pick<Parameters<typeof ReplyReader>[0], "client" | "scope" | "refreshEntry">;
type Target = Parameters<typeof ReplyReader>[0]["target"];
export const FeedbackSource = createContext<Source | null>(null);

function Reference({ url, open, children, label }: { url?: string; open: Open; children: ReactNode; label?: string }) {
	const href = forgeURL(url);
	return href ? <button className="ghost document-link" data-destination={href} aria-label={label} onClick={() => open(href)}>{children}</button> :
		<span>{children}</span>;
}

const pageSize = 16384;
const findingsPerPage = 3;

function boundary(text: string, at: number) {
	return /[\udc00-\udfff]/.test(text[at]) ? at - 1 : at;
}

function Original({ text, target, source, open }: { text: string; target?: Target; source?: Source; open: Open }) {
	const [shown, show] = useState(false);
	const [start, move] = useState(0);
	const close = () => { show(false); move(0); };
	return <>
		<small className="pr-problem"><Info aria-hidden="true" />Couldn’t format feedback</small>
		<button className="ghost pr-more" onClick={() => show(true)}>Show original<ChevronRight /></button>
		{shown && (target && source && validBodyRef(target.ref) ?
			<ReplyReader {...source} target={target} original={text} close={close} visit={open} /> :
			<Sheet panel="reply-reader" title="Original feedback" close={close}>
				<div className="full-reply document pr-original">
					<pre key={start} tabIndex={0}>{text.slice(boundary(text, start), boundary(text, start + pageSize))}</pre>
					{target ? <small role="alert">Original unavailable. Refresh the conversation.</small> :
						text.length > pageSize && <div className="pr-line">
							<button className="ghost" disabled={!start} onClick={() => move(start - pageSize)}>Previous</button>
							<small aria-live="polite">{1 + start / pageSize} of {Math.ceil(text.length / pageSize)}</small>
							<button className="ghost" disabled={start + pageSize >= text.length} onClick={() => move(start + pageSize)}>Next</button>
						</div>}
				</div>
			</Sheet>)}
	</>;
}

function Check({ check, open, group }: { check: FailedCheck; open: Open; group: string }) {
	const [shown, show] = useState(false);
	const output = useRef<HTMLPreElement>(null);
	const { name, url, state, log } = check;
	// A tail is already partial on the host. Limit the phone view independently.
	const lines = log?.slice(-pageSize).replace(/^[\udc00-\udfff]/, "").split("\n").slice(-200) ?? [];
	const tail = lines.join("\n");
	const summary = lines.find(line => /\b(error|failed|expected|exception|fatal)\b/i.test(line)) ?? lines.find(line => line.trim());
	useLayoutEffect(() => {
		const node = output.current;
		if (!node) return;
		node.scrollTop = node.scrollHeight;
		// Let the reading pane restore its anchor after expansion first.
		const reveal = () => {
			const event = node.closest<HTMLElement>(".pr-event");
			const pane = node.closest<HTMLElement>(".reading");
			if (!event || !pane) return;
			const target = event.offsetHeight <= pane.clientHeight ? event : node.closest("details");
			if (target && target.getBoundingClientRect().bottom > pane.getBoundingClientRect().bottom)
				target.scrollIntoView({ block: "nearest" });
		};
		let frame = requestAnimationFrame(() => { frame = requestAnimationFrame(reveal); });
		return () => cancelAnimationFrame(frame);
	}, [shown]);
	return <div>
		<div className="pr-line"><Reference url={url} open={open}>{name}</Reference><strong>{state}</strong></div>
		{summary && <small>{summary.length > 160 ? summary.slice(0, boundary(summary, 160)) + "…" : summary}</small>}
		{log && <details name={group} onToggle={e => show(e.currentTarget.open)}>
			<summary aria-label={"Failure log for " + name}>Failure log · {tail.length < log.length ? "truncated tail" :
				"last " + lines.length + (lines.length === 1 ? " line" : " lines")}</summary>
			{shown && <pre ref={output} tabIndex={0}><code>{tail}</code></pre>}
		</details>}
	</div>;
}

const titles = {
	reviewComments: "Review comments",
	reviewSnapshot: "Review snapshot",
	changesRequested: "Changes requested",
	mergeConflict: "Merge conflicts",
	ciFailing: "CI failed",
};

type Finding = { kind: "reviewComments" } & ReviewComment |
	Extract<PullRequestAutomation, { kind: "reviewSnapshot" | "changesRequested" }>;

function longBody(body: string) {
	return body.length > 384 || body.split("\n", 7).length > 6;
}

function needsReader(finding: Finding) {
	return longBody(finding.body) ||
		(finding.kind !== "reviewSnapshot" && (finding.author?.length ?? 0) > 80) ||
		(finding.kind === "reviewComments" && (finding.path?.length ?? 0) > 120);
}

function findingsPage(items: Finding[], start: number, preview: boolean, open: Open) {
	const markdown = createMarkdownRenderer(open);
	const clip = (value: string, max: number) => preview && value.length > max ? value.slice(0, boundary(value, max)) + "…" : value;
	return items.slice(start, start + (preview ? 2 : findingsPerPage)).map((item, i) => {
		const index = start + i;
		const { kind, body } = item;
		const excerpt = preview && longBody(body) ? body.slice(0, boundary(body, 384)) : "";
		const author = kind !== "reviewSnapshot" && item.author ? "@" + clip(item.author, 80) : "Built-in reviewer";
		return <div key={index}>
			{kind !== items[0].kind && (i === 0 || kind !== items[index - 1].kind) && <strong>{titles[kind]}</strong>}
			{kind === "reviewComments" && <small>
				<Reference url={item.url} open={open} label={"Comment " + (index + 1) + " by " + item.author}>{author}</Reference>
				{item.path && <> · <bdi>{clip(item.path, 120)}{item.line ? ":" + item.line : ""}</bdi></>}
			</small>}
			{kind === "changesRequested" && <small>
				<Reference url={item.reviewURL} open={open} label={"Review by " + item.author}>{author}</Reference>
			</small>}
			{excerpt ? <p>{markdownPreview(excerpt).content ?? excerpt}…</p> : body && markdown(body)}
		</div>;
	});
}

function Findings({ items, heading, open }: { items: Finding[]; heading: string; open: Open }) {
	const [start, move] = useState<number>();
	const source = useContext(FeedbackSource);
	const [file, select] = useState<FileTarget>();
	// Keep the normal link and owner checks, but open files above the
	// reader. The companion pane is inert while this sheet is modal.
	const visit = (href: string) => open(href, select);
	const page = useRef<HTMLDivElement>(null);
	useLayoutEffect(() => {
		if (page.current?.parentElement) {
			page.current.parentElement.scrollTop = 0;
			page.current.closest("dialog[open]")?.querySelector("h2")?.focus({ preventScroll: true });
		}
	}, [start]);
	const count = items.length;
	const noun = items.every(item => item.kind === "reviewComments") ? "comments" : "findings";
	return <>
		<div className="pr-findings">{findingsPage(items, 0, true, open)}</div>
		{(count > 2 || items.some(needsReader)) && <button className="ghost pr-more" onClick={() => move(0)}>
			{count === 1 ? "View full feedback" : "View all " + count + " " + noun}<ChevronRight />
		</button>}
		{start !== undefined && (<Sheet panel="reply-reader" title={heading} close={() => move(undefined)}>
			<div className="full-reply document pr-page" ref={page} onCopy={copyMessage}>
				<div className="pr-event">{findingsPage(items, start, false, visit)}</div>
				<div aria-live="polite">{start + 1}–{Math.min(start + findingsPerPage, count)} of {count}</div>
				{start > 0 && <button className="ghost" onClick={() => move(start - findingsPerPage)}><ChevronLeft />Previous {noun}</button>}
				{start + findingsPerPage < count && <button className="ghost" onClick={() => move(start + findingsPerPage)}>Next {noun}<ChevronRight /></button>}
			</div>
			{file && <Evidence client={source?.client} target={file} select={select} />}
		</Sheet>)}
	</>;
}

const FeedbackEvent = memo(function FeedbackEvent({ automation, open }: { automation: PullRequestAutomation; open: Open }) {
	const group = useId();
	const events = automation.kind === "reviewFeedback" ? automation.events : [automation];
	const { pr, kind } = events[0];
	const findings = events.flatMap<Finding>(event => {
		if (event.kind === "reviewComments") return event.comments.map(comment => ({ ...comment, kind: event.kind }));
		return "body" in event ? [event] : [];
	});
	return <div className={kind === "ciFailing" || kind === "mergeConflict" ? "pr-event failure" : "pr-event"}>
		<div className="pr-line">
			<GitPullRequestIcon aria-hidden="true" />
			<Reference url={pr.url} open={open}>PR #{pr.number}</Reference>
			<strong>{titles[kind]}</strong>
		</div>
		{pr.title && <small>{pr.title}</small>}
		{!!findings.length && <Findings items={findings} heading={"PR #" + pr.number + " · " + titles[kind]} open={open} />}
		{automation.kind === "ciFailing" && <div>{automation.checks.map((check, index) =>
			<Check key={index} group={group} check={check} open={open} />)}</div>}
	</div>;
});

// The token binds the entire body to its snapshot. Never parse the page
// prefix, even if it happens to be a complete, valid envelope by itself.
async function hydrate(client: PairedClient, scope: Source["scope"], target: Target, prefix: string, signal: AbortSignal) {
	const { ref } = target;
	let text = "", offset = 0;
	// Host sections are >8 KiB except at EOF. Bound short responses too.
	for (let i = 0; i < 96 && offset < ref.bytes; i++) {
		const part = await readSection(client, scope, target, offset, signal);
		if (!offset && !part.text.startsWith(prefix)) return null;
		text += part.text;
		if (text.length > maxPullRequestText) return null;
		offset = part.next;
	}
	return offset === ref.bytes ? readPullRequestAutomation(text) : null;
}

function Projected({ source, target, prefix, open }: { source: Source; target: Target; prefix: string; open: Open }) {
	const { client, refreshEntry } = source;
	const { sequence, ref } = target;
	const [event, setEvent] = useState<PullRequestAutomation | null>();
	const marker = useRef<HTMLElement>(null);
	// UTF-8 uses at most three bytes per UTF-16 code unit.
	const readable = client && validBodyRef(ref) && !ref.partial && !ref.truncated && ref.bytes <= 3 * maxPullRequestText;
	useLayoutEffect(() => {
		if (!client || !readable || !marker.current) return;
		const controller = new AbortController();
		const { signal } = controller;
		async function read(api: PairedClient) {
			try {
				const result = await hydrate(api, source.scope, target, prefix, signal);
				if (!signal.aborted) setEvent(result);
			} catch (cause) {
				if (signal.aborted) return;
				setEvent(null);
				if (cause instanceof HostError && cause.body?.code === "CHAT_SECTION_CHANGED") refreshEntry(sequence, ref.token);
			}
		}
		if (typeof IntersectionObserver === "undefined") void read(client);
		else {
			const observer = new IntersectionObserver(entries => {
				if (signal.aborted || !entries.some(entry => entry.isIntersecting)) return;
				observer.disconnect();
				void read(client);
			});
			observer.observe(marker.current);
			signal.addEventListener("abort", () => observer.disconnect());
		}
		return () => controller.abort();
	}, [client, readable]);
	if (event) return <FeedbackEvent automation={event} open={open} />;
	if (readable && event === undefined) return <small ref={marker} role="status">Loading feedback…</small>;
	return <Original text={prefix} target={target} source={source} open={open} />;
}

function ProjectedEvent({ target, prefix, open }: { target: Target; prefix: string; open: Open }) {
	const source = useContext(FeedbackSource);
	if (!source) return <Original text={prefix} target={target} open={open} />;
	const { scope, client } = source;
	const key = JSON.stringify([client?.key(), scope.instance, scope.owner, scope.kind, scope.version]);
	return <Projected key={key} source={source} target={target} prefix={prefix} open={open} />;
}

export function pullRequestEvent(item: Message | Activity, open: Open) {
	const text = pullRequestText(item);
	if (!text) return null;
	const { bodyRef: ref, sequence, revision, id } = item;
	const partial = item.kind === "message" ? item.streaming : item.detail?.textTruncated || item.detail?.outputMayBePartial;
	if (ref) {
		if (ref.format !== "markdown" || !hasPullRequestEnvelope(text, true)) return null;
		const key = JSON.stringify([id, sequence, revision, ref.token, ref.bytes, ref.partial, ref.truncated, partial, text]);
		return <ProjectedEvent key={key} target={{ sequence, ref: partial ? { ...ref, partial: true } : ref }} prefix={text} open={open} />;
	}
	const automation = !partial && readPullRequestAutomation(text);
	return automation ? <FeedbackEvent key={revision} automation={automation} open={open} /> :
		hasPullRequestEnvelope(text) ? <Original key={revision} text={text} open={open} /> : null;
}
