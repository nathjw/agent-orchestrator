import { MessageRow } from "./MessageRow";
import { useState, type ReactNode } from "react";
import { Bot, ChevronDown } from "../../renderer/components/app-icons";
import { ChatMarkdown, SessionLabelLink, useChatLinkWorkspaces } from "../../renderer/components/chat/ChatMarkdown";
import { cn } from "../../renderer/lib/utils";
import { postOutcomes, readCompletionPost, readQueuePost, reportStates } from "./coordination-post";
import { usePlainReferences } from "../../renderer/components/chat/agent-prose";

import { CheckpointPausePost, readCheckpointPause } from "../../renderer/components/chat/CheckpointPausePost";

interface CoordinationPostProps {
	id?: string;
	notice?: ReactNode;
	text: string;
	createdAt: string;
	sessionId?: string;
	projectId?: string;
	name?: string;
	state?: string;
	progress?: boolean;
	midTurn?: boolean;
	queued?: boolean;
	superseded?: boolean;
	originalText?: string;
	children?: ReactNode;
	/** Legacy report artifacts keep their existing session-confined path handling. */
	artifacts?: ReactNode;
}

/** Presentation only. The original provider input and durable statuses stay intact. */
export function CoordinationPost(props: CoordinationPostProps) {
	const workspaces = useChatLinkWorkspaces();
	const references = usePlainReferences();
	const [expanded, setExpanded] = useState(false);
	const displayText = props.text.replace(/^(?::robot:|🤖)\s+/, "");
	const pause = !props.state && !props.progress ? readCheckpointPause(displayText) : undefined;
	if (pause?.state === "resumed" && props.queued) pause.state = "resuming";
	const completion = !props.state && !props.progress ? readCompletionPost(displayText) : undefined;
	const notice = !props.state && !props.progress ? readQueuePost(displayText) : undefined;
	const sessionId = pause?.leadSessionId ?? props.sessionId ?? completion?.sessionId;
	const candidates = workspaces.filter((workspace) => !props.projectId || workspace.id === props.projectId)
		.flatMap((workspace) => workspace.sessions.filter((session) => session.id === sessionId));
	// Resolve only an unambiguous identity within this Chat's owning-host scope.
	const session = candidates.length === 1 ? candidates[0] : undefined;
	const projectId = props.projectId ?? session?.workspaceId;
	const savedName = props.name?.trim();
	const name = session?.kind === "orchestrator" ? "Orchestrator"
		: savedName && savedName !== sessionId ? savedName
			: session?.title && session.title !== sessionId ? session.title
				: sessionId ? "Agent" : savedName || "Orchestrator";
	if (pause) return <CheckpointPausePost pause={pause} originalText={props.originalText ?? props.text} createdAt={props.createdAt} sessionId={sessionId} projectId={projectId} name={session?.title} />;
	if (!props.state && !completion && !notice) return <MessageRow id={props.id ?? `${props.sessionId ?? "unknown"}:${props.createdAt}`} text={displayText} originalText={props.originalText ?? props.text}
		notice={props.notice} legacyIdentity={{ kind: "session", sessionId: props.sessionId, projectId: props.projectId, displayName: props.name }} queued={props.queued} progress={props.progress} createdAt={props.createdAt}>
		{props.artifacts}{props.children}
	</MessageRow>;
	const outcome = completion && Object.hasOwn(postOutcomes, completion.outcome) ? postOutcomes[completion.outcome] : undefined;
	const report = props.state && Object.hasOwn(reportStates, props.state) ? reportStates[props.state] : undefined;
	const status = completion
		? outcome ?? { label: "Outcome unavailable", explanation: "The recorded outcome is available in technical details.", attention: true }
		: notice ? notice
		: props.state
			? report ?? { label: "Agent report", explanation: "The agent’s report is shown below." }
			: props.progress
				? { label: "Progress update", explanation: "For your information; the receiving agent was not interrupted." }
				: { label: name === "Orchestrator" ? "Orchestrator message" : "Agent message", explanation: "" };
	const body = completion?.body ?? notice?.body ?? displayText;
	const related = notice?.leadSessionId ? workspaces.flatMap((workspace) => workspace.sessions.filter((candidate) => candidate.id === notice.leadSessionId)) : [];
	const lead = related.length === 1 ? related[0] : undefined;
	const href = sessionId && projectId ? `ao://sessions/${encodeURIComponent(projectId)}/${encodeURIComponent(sessionId)}` : undefined;
	const date = new Date(props.createdAt);
	return (
		<article data-testid="coordination-post" aria-label={`${status.label} from ${name}`} className="my-2 min-w-0 rounded-lg border border-border bg-surface px-4 py-3 text-sm [overflow-wrap:anywhere]">
			<div className="flex flex-wrap items-center gap-x-2 gap-y-1">
				<Bot aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
				{href ? <SessionLabelLink href={href} className="min-w-0 font-medium hover:underline">{name}</SessionLabelLink> : <span className="font-medium">{name}</span>}
				<time dateTime={props.createdAt} title={Number.isNaN(date.valueOf()) ? props.createdAt : date.toLocaleString()} className="ml-auto text-xs tabular-nums text-muted-foreground">{Number.isNaN(date.valueOf()) ? "" : date.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}</time>
			</div>
			<p className={cn("mt-2 font-medium", status.attention && !props.superseded && "text-status-needs-you")}>{completion?.joined ? "Combined result · " : ""}{status.label}</p>
			{status.explanation && <p className="mt-1 text-xs leading-relaxed text-muted-foreground">{status.explanation}</p>}
			{props.superseded && <p className="mt-1 text-xs text-muted-foreground">Earlier report; a newer update from this agent appears later in the chat.</p>}
			{props.midTurn && <p className="mt-1 text-xs text-muted-foreground">Delivered while the agent was working</p>}
			{props.queued && <p className="mt-1 text-xs text-muted-foreground">Queued for the agent</p>}
			{completion?.issue && <div className="mt-3"><ChatMarkdown text={completion.issue} safeOrigin /></div>}
			{completion?.childIssues.length ? <p className="mt-2 text-xs text-status-needs-you">{completion.childIssues.length} contributing {completion.childIssues.length === 1 ? "request did" : "requests did"} not finish successfully. See technical details.</p> : null}
			{completion?.body && <p className="mt-3 text-xs text-muted-foreground">Response excerpt</p>}
			{body ? <div className={cn("mt-3 min-w-0", !expanded && body.length > 900 && "line-clamp-5")}><ChatMarkdown text={body} safeOrigin remarkPlugins={references} className="text-sm leading-relaxed" /></div> : completion ? <p className="mt-3 text-muted-foreground">No response text was included in this notice.</p> : null}
			{body.length > 900 && <button type="button" aria-expanded={expanded} onClick={() => setExpanded(!expanded)} className="mt-2 text-xs font-medium text-logo-accent">{expanded ? "Show less" : "Read full message"}</button>}
			{completion?.artifacts && <div className="mt-3 text-sm"><ChatMarkdown text={completion.artifacts} safeOrigin /></div>}
			{lead && <div className="mt-3 text-sm"><SessionLabelLink href={`ao://sessions/${encodeURIComponent(lead.workspaceId)}/${encodeURIComponent(lead.id)}`}>View task: {lead.title && lead.title !== lead.id ? lead.title : "Related task"}</SessionLabelLink></div>}
			{props.artifacts}
			{props.children}
			<details className="group/post mt-3 text-xs text-muted-foreground">
				<summary className="flex w-fit cursor-pointer list-none items-center gap-1 [&::-webkit-details-marker]:hidden"><ChevronDown aria-hidden="true" className="size-3 transition-transform group-open/post:rotate-180" />Technical details</summary>
				<div className="mt-2 space-y-2">
					{sessionId && <p>Session: <code>{sessionId}</code></p>}
					{projectId && <p>Project: <code>{projectId}</code></p>}
					{props.state && <p>Report state: <code>{props.state}</code></p>}
					<pre className="max-h-80 overflow-auto whitespace-pre-wrap rounded bg-background p-2 font-mono text-xs">{props.originalText ?? props.text}</pre>
				</div>
			</details>
		</article>
	);
}
