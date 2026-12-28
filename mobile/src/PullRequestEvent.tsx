import { useState, type ReactNode } from "react";
import { GitPullRequestIcon } from "../../packages/product-ui/src/icons";
import {
	forgeURL, readPullRequestAutomation, hasPullRequestEnvelope, pullRequestText,
	type FailedCheck, type PullRequestAutomation,
} from "../../packages/shared/chat/pull-request-automation";
import type { Activity, Message } from "./conversation";
import { createMarkdownRenderer } from "./Markdown";

type Open = (href: string) => void;
type PREvent = Exclude<PullRequestAutomation, { kind: "reviewFeedback" }>;

function Reference({ url, open, children, label }: { url?: string; open: Open; children: ReactNode; label?: string }) {
	const href = forgeURL(url);
	return href ? <button className="ghost document-link" data-destination={href} aria-label={label} onClick={() => open(href)}>{children}</button> :
		<span>{children}</span>;
}

const pageSize = 16384;

function Original({ text }: { text: string }) {
	const [shown, show] = useState(false);
	const [start, move] = useState(0);
	return <details className="pr-original" onToggle={e => show(e.currentTarget.open)}>
		<summary>Couldn’t format PR feedback · Show original</summary>
		{shown && <>
			<pre tabIndex={0}>{text.slice(start, start + pageSize)}</pre>
			{text.length > pageSize && <div className="pr-line">
				<button className="ghost" disabled={!start} onClick={() => move(start - pageSize)}>Previous</button>
				<small aria-live="polite">{1 + start / pageSize} of {Math.ceil(text.length / pageSize)}</small>
				<button className="ghost" disabled={start + pageSize >= text.length} onClick={() => move(start + pageSize)}>Next</button>
			</div>}
		</>}
	</details>;
}

function Check({ check, open }: { check: FailedCheck; open: Open }) {
	const [shown, show] = useState(false);
	const { name, url, state, log } = check;
	// A tail is already partial on the host. Limit the phone view independently.
	const lines = log?.slice(-pageSize).split("\n").slice(-200) ?? [];
	const tail = lines.join("\n");
	const summary = lines.find(line => /\b(error|failed|expected|exception|fatal)\b/i.test(line)) ?? lines.find(line => line.trim());
	return <div>
		<div className="pr-line"><Reference url={url} open={open}>{name}</Reference><strong>{state}</strong></div>
		{summary && <small>{summary.length > 160 ? summary.slice(0, 160) + "…" : summary}</small>}
		{log && <details onToggle={e => show(e.currentTarget.open)}>
			<summary aria-label={"Failure log for " + name}>Failure log · {tail.length < log.length ? "truncated tail" :
				"last " + lines.length + (lines.length === 1 ? " line" : " lines")}</summary>
			{shown && <pre tabIndex={0}><code>{tail}</code></pre>}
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

function eventBody(event: PREvent, open: Open, markdown: (text: string) => ReactNode) {
	const { kind } = event;
	return <>
		{kind === "reviewComments" && event.comments.map(({ author, path, line, url, body }, index) =>
			<div key={index}>
				<small><Reference url={url} open={open} label={"Comment " + (index + 1) + " by " + author}>
					@{author}
				</Reference>{path && <> · <bdi>{path}{line ? ":" + line : ""}</bdi></>}</small>
				{markdown(body)}
			</div>)}
		{kind === "changesRequested" && <small>
			<Reference url={event.reviewURL} open={open} label={"Review by " + event.author}>
				{event.author ? "@" + event.author : "Built-in reviewer"}
			</Reference>
		</small>}
		{"body" in event && event.body && markdown(event.body)}
		{kind === "ciFailing" && event.checks.map((check, index) => <Check key={index} check={check} open={open} />)}
	</>;
}

export function pullRequestEvent(item: Message | Activity, open: Open, time?: ReactNode) {
	const text = pullRequestText(item);
	if (!text) return null;
	const automation = readPullRequestAutomation(text);
	if (!automation) return hasPullRequestEnvelope(text) ? <div className="activity-line"><Original text={text} />{time}</div> : null;
	const events = automation.kind === "reviewFeedback" ? automation.events : [automation];
	const { pr, kind } = events[0];
	const markdown = createMarkdownRenderer(open);
	return <div className={kind === "ciFailing" || kind === "mergeConflict" ? "pr-event failure" : "pr-event"}>
		<div className="pr-line">
			<GitPullRequestIcon aria-hidden="true" />
			<Reference url={pr.url} open={open}>PR #{pr.number}</Reference>
			<strong>{titles[kind]}</strong>{time}
		</div>
		{pr.title && <small>{pr.title}</small>}
		{events.map((event, index) => <div key={index}>
			{index > 0 && event.kind !== events[index - 1].kind && <strong>{titles[event.kind]}</strong>}
			{eventBody(event, open, markdown)}
		</div>)}
	</div>;
}
