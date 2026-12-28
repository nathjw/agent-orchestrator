import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useBackNavigation } from "../lib/back-navigation";
import { createPortal } from "react-dom";
import { useSelectedAgent, useArchivedAgents, useAgentTurn } from "../lib/task-agent-selection";
import { sessionUiKey } from "../lib/hosts";
import { ProductExternalLink } from "./ProductExternalLink";
import { usePRViewEnabled } from "../lib/pr-view";
import { openPRTab } from "../lib/pr-tabs";
import { clientForSessionHost } from "../lib/host-clients";
import { apiErrorException } from "../lib/api-error-exception";
import { useWorkflowRun, withHistory, type HistoryPage } from "../hooks/useTaskWorkflow";
import {
	checks, control, plain, projectRun, version,
	type Card, type Run, type RunView,
} from "../lib/workflow-run";
import { ArrowLeft, GitPullRequest, History, Maximize2, Route, RotateCcw } from "./app-icons";
import { Badge, Definition, Occurrences, RunMap, scopedStatus, Symbol, tones } from "./WorkflowRunMap";
import { definitionScope, locationOf, scopeOf, type MapScope } from "../lib/workflow-run-map";
import { confirmed, targetName } from "../lib/workflow-activity";
import { ReviewComparison } from "./WorkflowRunReviews";
import { CopyText, Control, Documents, Evidence, PinnedTargets, TurnCost } from "./WorkflowRunEvidence";
import { WorkflowEnding } from "./WorkflowEnding";
import { WorkflowRecovery } from "./WorkflowRecovery";
import { conversationPolicy, expressionName, label, port } from "../lib/workflow-language";
import { outputName } from "../lib/workflow-outputs";
import "./workflow-run.css";

type Props = {
	projectId?: string;
	summaryOnly?: boolean;
	hostId?: string;
	id: string;
	title?: string;
	runId?: string;
	onOpenSession?: (id: string) => void;
	archived?: boolean;
	reason?: string;
	nextAction?: string;
};

// Keep the host workspace and the conversation stationary.
function reveal(node: HTMLElement | null | undefined, block: ScrollLogicalPosition) {
	const options = { block, container: "nearest" };
	node?.scrollIntoView?.(options);
}

function Time({ at }: { at?: number }) {
	if (!at) return null;
	const date = new Date(at);
	if (Number.isNaN(date.getTime())) return null;
	return <time dateTime={date.toISOString()} title={date.toLocaleString()}>
		{date.toDateString() !== new Date().toDateString() && <>{date.toLocaleDateString([], { day: "numeric", month: "short" })}<br /></>}
		{date.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}
	</time>;
}

function AgentDetails({ card, choose }: { card: Card; choose: (card: Card) => void }) {
	const { node, step, review } = card;
	if (step?.name === "task.lead" || node?.session === "lead") return <p>Task lead</p>;
	if (review && !step && card.requestId) return <p>Native reviewer · {plain(review.harness) ?? "Settings unavailable"}</p>;
	if (node?.kind !== "agent" && step?.kind !== "agent" && !step?.workflow) return null;
	const ref = step?.template ?? node?.template;
	const template = ref && node?.templateName && node.template === ref ? node.templateName + " v" + ref.split("@").at(-1) : version(ref);
	return <div className="wr-agent">
		{(step?.workflow || node?.workflow) && <p>{version(step?.workflow ?? node?.workflow)} · {label(step?.name ?? node?.name ?? "Agent")}</p>}
		<strong>{ref ? template : step?.agentSource === "independent" ? "Independent agent" : "Agent details weren’t recorded"}</strong>
		{step?.conversation ? <>
			<p>{card.conversation}</p>
			<p>Step setting · {conversationPolicy(step.conversation.policy)}</p>
			{card.previous ? <button className="wr-link" type="button" onClick={() => choose(card.previous!)}>
				Open previous assignment
			</button> : step.conversation.previous && <p>Earlier evidence unavailable in this history. Check Activity.</p>}
		</> : step?.kind === "agent" && step.agentRequest ? <p>Conversation history unavailable</p> :
			!step && node?.session && <p>When this step runs again · {conversationPolicy(node.session)}</p>}
		{step?.conversation?.reason && <p>{step.conversation.reason}</p>}
		{step?.requestedSettings && <p>Requested · {step.requestedSettings}</p>}
		{step?.agentSource && step.agentSession && <p>Assigned · {step.agentSettings || "Settings unavailable"}</p>}
		{!step && node?.origins?.length ? <p>Inputs · {node.origins.map(path => expressionName("$" + path)).join(", ")}</p> : null}
	</div>;
}

function InputEvidence({ step }: { step: NonNullable<Card["step"]> }) {
	const versions = step.inputVersions ?? [];
	const origins = step.origins ?? {};
	const names = new Set([...Object.keys(origins), ...versions.map(v => v.input)]);
	if (!names.size && !step.presented) return null;
	return <div className="wr-agent">
		{[...names].map(name => {
			const files = versions.filter(v => v.input === name);
			const source = step.deliverable ? outputName(step.deliverable) : origins[name] && expressionName(origins[name]);
			return <div key={name}>
				<strong>{step.deliverable ? "Source file" : port(name)}</strong>{source && " ← " + source}
				{files.length === 1 && files[0].version > 0 && " · v" + files[0].version}
				{files.length > 1 && " · " + files.length + " files"}
			</div>;
		})}
		{step.presented && <p>Presented for acceptance · {step.presented.reference} · v{step.presented.version}</p>}
		<details><summary>{versions.length ? "Supplied files and connections" : "Exact connections"}</summary>
			{Object.entries(origins).map(([key, ref]) => <p key={key}>{key} ← <code>{ref}</code></p>)}
			{versions.map(v => <p key={v.input + ":" + v.id}>{v.input} · {v.version > 0 ? "v" + v.version : "Version unavailable"} · <code>{v.id}</code></p>)}
			{step.presented && <p>Session artifact · <code>{step.presented.artifactId}</code> · v{step.presented.version}</p>}
		</details>
	</div>;
}

function Details({ card, view, agent, choose, hostId, scope, compact }: {
	compact: boolean;
	scope?: MapScope;
	hostId?: string;
	card: Card;
	view: RunView;
	agent: (id: string) => void;
	choose: (card: Card) => void;
}) {
	const { step, review, group, node } = card;
	const state = scopedStatus(view, card, scopeOf(card, scope));
	const [technical, setTechnical] = useState(false);
	const row = view.prs.find(r => r.card === card);
	const [, jumpToTurn] = useAgentTurn(sessionUiKey(step?.agentSession ?? "", hostId));
	const location = locationOf(card);
	const calls = location?.calls?.map(s => s.split(" · ").at(-1)).filter(ref => ref !== "ao.output@1");
	const elapsed = card.started && step?.receivedAt && step.receivedAt > card.started ?
		Math.floor((step.receivedAt - card.started) / 1000) : 0;
	const next = view.edges.find(edge => edge.meaning === "next" && edge.from === node?.id);
	const following = next && view.definitions.get(next.to);
	const caller = node && view.map.paths.get(node.id)?.findLast(c => c.kind === "call" && c.node !== node);
	return <section aria-label="Step details" className="wr-box wr-detail">
		{!view.actions.includes(card) && !(compact && step?.received && !group) && <header><Symbol card={card} /><strong>{card.title}</strong><Badge {...state} /></header>}
		{row && <>
			{row.pr.observed && <p>Last checked <Time at={row.pr.observed} /></p>}
			{row.details.map((check, i) => <p key={i}>
				{check.url ? <ProductExternalLink href={check.url}>{check.name}</ProductExternalLink> : check.name}
				{" "}<Badge {...checks(check.status)} /> <Time at={check.created} />
			</p>)}
		</>}
		<Occurrences view={view} selected={card} choose={choose} />
		{calls?.length ? <p>{calls.map(ref => version(ref)).join(" › ")}</p> : null}
		{location?.iterations?.length ? <p>Iteration {location.iterations.join(" › ")}</p> : null}
		{card.pin && <p>{targetName(...card.pin)}</p>}
		{card.note && <p>{card.note}</p>}
		{!view.ended && node?.kind === "wait" && <p>Resumes on the recorded event · {card.title}</p>}
		{review && !step && review.created ? <p>Recorded <Time at={review.created} /></p> : null}
		{elapsed > 0 && <p>Request to response · {Math.floor(elapsed / 60)}m {elapsed % 60}s</p>}
		{step && <p>{step.reviewRound && "Round " + step.reviewRound + " · "}Attempt {step.attempt} {step.receivedAt ? <> · {step.received ? "Receipt" : "Response"} <Time at={step.receivedAt} /></> : null}</p>}
		{!view.actions.includes(card) && <PinnedTargets step={step} review={review} />}
		{!view.ended && node?.kind === "if" && <p>Only the matching branch runs. An evaluated condition does not confirm its actions.</p>}
		{!view.ended && node?.kind === "watch" && card.tone === "possible" && <p>Runs only when the host observes this event.</p>}
		{node?.kind === "call" && <p>Calls {version(node.name)} at its pinned version.</p>}
		{!view.ended && node?.kind === "repeat" && node.limit && <p>The body can run up to {node.limit} times. An earlier return ends the sequence.</p>}
		{!view.ended && node?.kind === "parallel" && !group && <p>Waits for all {view.edges.filter(e => e.from === node.id && e.meaning === "split").length} branch results.</p>}
		{card.exit?.location.handler && <WorkflowEnding {...card.exit} />}
		<AgentDetails card={card} choose={choose} />
		{step?.agentTurn && step.agentSession && step.conversation && <TurnCost hostId={hostId}
			sessionId={step.agentSession} turnId={step.agentTurn}
			settled={step.status === "settled" || step.receipt === "accepted" || step.receipt === "failed" || step.receipt === "unapplied"} />}
		{step && <InputEvidence step={step} />}
		{node && <details onToggle={e => setTechnical(e.currentTarget.open)}><summary>Technical details</summary>{technical && <><p>{node.workflow} · {node.binding} · {node.name} · {node.template}</p><code>{node.id}</code>
			{step?.conversation && <>
				<p>Scope · {step.conversation.basis}</p><code>{step.conversation.scope}</code>
				{step.agentRequest && <p>Assignment · <code>{step.agentRequest}</code></p>}
				{step.conversation.previous && <p>Previous assignment · <code>{step.conversation.previous}</code></p>}
			</>}
		</>}</details>}
		{step?.agentSession && <button className="wr-link" type="button" onClick={() => {
			jumpToTurn(step.agentTurn);
			agent(step.agentSession!);
		}}>
			Open agent conversation
		</button>}
		{step?.plan && <details><summary>{step.planApproved ? "Approved plan" : "Provided plan"}</summary>
			<pre tabIndex={0}>{step.plan.content}</pre></details>}
		{step?.failed && !step.conversation?.reason && <p>This attempt failed. Review the conversation and check for a later attempt in Activity.</p>}
		{step?.request && !view.actions.includes(card) && <details><summary>Original request</summary><pre tabIndex={0}>{step.request}</pre></details>}
		{step?.name === "ao.merge" && step.mergeOutcome === "refused" && <p>Check the PR head and branch rules. AO needs fresh evidence before another attempt.</p>}
		{step?.status === "gate" && !view.actions.includes(card) && <p>This decision is read-only. Open the current version to respond.</p>}
		{step?.status === "finished" && !step.received && <p>The turn ended without a confirmed result.</p>}
		{review && !step && <>
			{["complete", "delivered"].includes(review.status) && <p>{review.verdict === "approved" ? "Approved" :
				review.verdict === "changes_requested" ? "Changes requested" : "Verdict unavailable"}</p>}
			<p>{review.publication ? "Publication recorded" : "Publication unconfirmed"}</p>
		</>}
		{step?.name === "ao.sendFeedback" && confirmed(step) && <p>Feedback delivered to the lead for this revision.</p>}
		{step?.name === "ao.sendCI" && confirmed(step) && <p>The lead received this failure. Check the PR for updated results.</p>}
		{step?.name === "ao.submitReview" && confirmed(step) && <p>Publication confirmed</p>}
		{review?.body && <p className="whitespace-pre-wrap">{review.body}</p>}
		{step?.report && <p>{step.name === "ao.submitReview" ? "Combined report" : "Result"} · {step.report.requiredChanges} required {step.report.requiredChanges === 1 ? "change" : "changes"} · {step.report.suggestions} suggestions</p>}
		{review && <p>{review.comparison === "matching" ? "Matches the recorded PR revision" :
			review.comparison === "superseded" ? "Earlier version of this PR" : "Could not verify the revision"}</p>}
		{group && <p>{group.superseded || review?.comparison === "superseded" ? "This group was superseded." : group.joined ? "All results joined." :
			!view.ended && group.outstanding?.length ? "Waiting for " + group.outstanding.map(m => plain(m) ?? "a branch").join(", ") + " before joining." :
			"No join recorded."}</p>}
		{step?.decision && <p className="whitespace-pre-wrap">{step.decision.actor === "daemon-control" ? "Operator" : plain(step.decision.actor) ?? "Human"} decision · {step.decision.choice}{"\n"}{step.decision.notes}</p>}
		{step?.name === "ao.submitReview" && step.report?.summary && <p>{step.report.summary}</p>}
		{step && !view.actions.includes(card) && <>
			<Documents key={card.id} step={step} />
			{(!step.conversation?.reason || step.detail !== step.conversation.reason) && <Evidence key={"evidence:" + card.id} step={step} />}
		</>}
		{state.tone === "possible" && <p>Part of the pinned workflow. Execution depends on the path taken.</p>}
		{caller && <button type="button" className="wr-link" onClick={() => choose(caller)}>
			<ArrowLeft />Back to {caller.title}
		</button>}
		{following && <button type="button" className="wr-link" onClick={() => choose(following)}>
			Next in definition · {following.title}
		</button>}
	</section>;
}

const pageSize = 16;
function Activity({ view, all, choose, more, selected, older, gap, loading }: {
	view: RunView;
	all: boolean;
	choose: (card: Card) => void;
	more: () => void;
	selected?: Card;
	older?: () => Promise<void>;
	gap?: () => Promise<void>;
	loading: boolean;
}) {
	const [anchor, setAnchor] = useState<Pick<RunView["activity"][number], "id" | "revision">>();
	const [previousPage, setPreviousPage] = useState(false);
	const [failed, setFailed] = useState(false);
	const { activity } = view;
	// A loaded transition replaces its command-only fallback. Keep paging
	// relative to that revision even when the old entry ID no longer exists.
	let offset = anchor ? activity.findIndex(e => e.id === anchor.id) : -1;
	if (anchor && offset < 0) offset = activity.findIndex(e => e.revision >= anchor.revision);
	const start = all && offset >= 0 ? Math.max(0, offset - (previousPage ? pageSize : 0)) : Math.max(0, activity.length - (all ? pageSize : 5));
	useLayoutEffect(() => {
		if (previousPage && !loading) {
			setAnchor(activity[start]);
			setPreviousPage(false);
		}
	}, [activity, start, previousPage, loading]);
	const entries = activity.slice(start, start + (all ? pageSize : 5));
	const recent = start + pageSize >= activity.length;
	return <section className="wr-box wr-activity" aria-label="Run activity">
		<header><strong>{all ? "Activity" : "Recent activity"}</strong>
			{all ? <small>Local time</small> : <button type="button" onClick={more}><History />All activity</button>}
		</header>
		{all && (older || gap || activity.length > pageSize || failed) && <div className="wr-meta">
			<button type="button" disabled={loading || !start && !older} onClick={async () => {
				setFailed(false);
				if (start) setAnchor(activity[Math.max(0, start - pageSize)]);
				else {
					try {
						await older?.();
						setAnchor(activity[0]);
						setPreviousPage(true);
					} catch { setFailed(true); }
				}
			}}>{loading ? "Loading…" : start || !older ? "Older" : "Load earlier history"}</button>
			<button type="button" disabled={recent} onClick={() => setAnchor(activity[start + pageSize])}>Newer</button>
			<button type="button" disabled={recent} onClick={() => setAnchor(undefined)}>Latest</button>
			{gap && <button type="button" disabled={loading} onClick={async () => {
				setFailed(false);
				try { await gap(); } catch { setFailed(true); }
			}}>Load missing history</button>}
		</div>}
		{failed && <p role="alert">Earlier records unavailable. Check the connection and try again.</p>}
		{entries.map(item => {
			const body = <>{item.card ? <Symbol card={item.card} /> : <span className="wr-symbol"><History /></span>}<span>{item.title}<small>{item.text}</small></span><Time at={item.at} /></>;
			return item.card ? <button type="button" key={item.id} className="wr-line" aria-pressed={selected === item.card}
				onFocus={() => { if (all) setAnchor(entries[0]); }}
				onClick={() => choose(item.card!)}>{body}</button> :
				<div key={item.id} className="wr-line">{body}</div>;
		})}
		{!entries.length && <p>No journal entries available.</p>}
	</section>;
}

function PRLink({ url, number, open, compact, qualify }: {
	url: string; number: number; open?: (url: string) => void; compact?: boolean; qualify?: boolean;
}) {
	const label = <><GitPullRequest />{qualify ? targetName(url) : (compact ? "#" : "PR #") + number}</>;
	return open ? <button type="button" onClick={() => open(url)}>{label}</button> :
		<ProductExternalLink href={url}>{label}</ProductExternalLink>;
}

function PullRequests({ view, open, compare, history, inspect }: {
	view: RunView; history: Run; inspect: (id: string) => void; open?: (url: string) => void; compare: (url: string) => void;
}) {
	return view.prs.map(({ pr, ci, details, card, sent, reviewing, highlighted, failure, name, issue, conflict }) => {
		const rounds = history.reviews?.filter(r => r.pr === pr.url && !r.parent).length ?? 0;
		return <div key={pr.url} className="wr-pr" data-current={highlighted}>
			<PRLink url={pr.url} number={pr.number} compact={view.prs.length === 1}
				qualify={view.prs.some(other => other.pr !== pr && other.pr.number === pr.number)} open={open} />
			{pr.state === "merged" ? <Badge tone="merged" text="Merged" /> : pr.state === "closed" ? "Closed" : null}
			<span>Checks <Badge {...ci} /></span>
			{failure && (!highlighted || view.current !== card && !sent) && <span>{failure}</span>}
			{sent && <span>With the lead</span>}
			{conflict && (conflict.step ? <button type="button" onClick={() => inspect(conflict.id)}>Merge conflict</button> :
				<span>Merge conflict</span>)}
			{issue?.focus && <button type="button" onClick={() => inspect(issue.focus!.id)}>{issue.focus.text}</button>}
			{!!details.length && <button type="button" aria-label={"Inspect checks on " + name} onClick={() => inspect(card.id)}>
				Inspect {details.length} {details.length === 1 ? "check" : "checks"}
			</button>}
			{reviewing && <span>Review in progress</span>}
			{rounds > 0 && <button type="button" onClick={() => compare(pr.url)}>
				<History />{rounds > 1 ? "Compare rounds" : "Review details"}
			</button>}
		</div>;
	});
}

function Diagnostics({ run }: { run: Run }) {
	const [open, setOpen] = useState(false);
	return <details className="wr-diagnostics" onToggle={e => setOpen(e.currentTarget.open)}>
		<summary>Diagnostics</summary>
		{open && <><CopyText text={JSON.stringify(run, null, 2)} label="diagnostics" />
			<pre tabIndex={0}>{JSON.stringify(run, null, 2)}</pre></>}
	</details>;
}

function HistoryList({ view, choose }: { view: RunView; choose: (card: Card) => void }) {
	return <details className="wr-history" open={!view.definitions.size || undefined}>
		<summary>Steps and attempts · {view.steps.length}</summary>
		{view.steps.length > pageSize && <p>Recent attempts. Open Activity for earlier records.</p>}
		{[...view.panels.values()].slice(-pageSize).map(panel => <div key={panel.split.id}>
			<button type="button" className="wr-line" onClick={() => choose(panel.join)}>
				{panel.split.title} · {panel.split.text} <Badge {...panel.join} />
			</button>
			<ol>{panel.branches.map(c => <li key={c.id}>
				<button type="button" className="wr-line" onClick={() => choose(c)}>
					{c.title}<Badge {...c} />
				</button>
			</li>)}</ol>
		</div>)}
		{view.steps.slice(-pageSize).map(card => {
			const step = card.step!;
			return <div key={card.id}>
				<button className="wr-line" type="button" onClick={() => choose(card)}>
					<Symbol card={card} />{card.title}
					{step.location?.round ? " · Round " + step.location.round : ""} · Attempt {step.attempt}
					<Badge {...card} />
				</button>
			</div>;
		})}
	</details>;
}

// A stable portal keeps the mounted controls, request identities, open
// disclosures and selection while leaving the session split at its real size.
function RunSurface({ expanded, children, close }: {
	expanded: boolean;
	children: ReactNode;
	close: () => void;
}) {
	const placeholder = useRef<HTMLDivElement>(null);
	const [surface] = useState(() => document.createElement("div"));
	const scroll = useRef(0);
	useLayoutEffect(() => {
		const home = placeholder.current!;
		const split = home.closest<HTMLElement>(".session-split");
		const workspace = home.closest<HTMLElement>("[data-session-workspace]") ?? home;
		surface.className = "wr-surface" + (expanded ? " wr-expanded" : "");
		(expanded ? workspace : home).append(surface);
		if (!expanded) {
			home.style.height = "";
			return () => {
				home.style.height = home.offsetHeight + "px";
				surface.remove();
			};
		}
		if (split && workspace !== home) split.inert = true;
		surface.scrollTop = scroll.current;
		surface.querySelector<HTMLElement>(".wr-back")?.focus({ preventScroll: true });
		return () => {
			scroll.current = surface.scrollTop;
			if (split) split.inert = false;
			home.style.height = "";
			surface.remove();
			queueMicrotask(() => surface.querySelector<HTMLElement>(".wr-open")?.focus({ preventScroll: true }));
		};
	}, [expanded, surface]);
	return <div ref={placeholder}>{createPortal(
		<section className="wr" aria-label="Workflow run" onKeyDown={event => {
			if (expanded && event.key === "Escape" && !event.defaultPrevented && !event.nativeEvent.isComposing &&
				!(event.target as HTMLElement).closest("textarea, input, select")) {
				event.stopPropagation();
				close();
			}
		}}>{children}</section>, surface,
	)}</div>;
}

export function WorkflowRun(props: Props) {
	const { id, hostId, runId } = props;
	const { query, connected } = useWorkflowRun(id, hostId);
	const run = query.data;
	const disconnected = !connected || query.isError;
	const [lastOffline, setLastOffline] = useState<number>();
	useLayoutEffect(() => {
		if (disconnected) setLastOffline(query.dataUpdatedAt);
	}, [disconnected, query.dataUpdatedAt]);
	if (run && runId && runId !== run.run) return <p>Earlier run · Refresh the task to see current work.</p>;
	if (!run) return <p>{disconnected ?
		"Run unavailable. Check the session host and reconnect." : "Loading workflow…"}</p>;
	return <RunReader {...props} key={JSON.stringify([hostId, id, run.run, run.epoch, run.snapshot])} run={run}
		stale={disconnected || !query.isFetchedAfterMount || lastOffline === query.dataUpdatedAt}
		refresh={async () => (await query.refetch({ throwOnError: true })).data} />;
}

function RunReader({ run: live, hostId, id, projectId, summaryOnly, onOpenSession, title, archived, reason, nextAction, stale, refresh }: Props & {
	run: Run; stale: boolean; refresh: () => Promise<Run | undefined>;
}) {
	const key = sessionUiKey(id, hostId);
	const [, selectAgent] = useSelectedAgent(key);
	const [, showArchived] = useArchivedAgents(key);
	const [pages, setPages] = useState<HistoryPage[]>([]);
	const [loading, setLoading] = useState(false);
	const [reading, pinWindow] = useState<Run>();
	const { run, gapBefore, refreshBefore } = useMemo(() => withHistory(live, pages, reading), [live, pages, reading]);
	const current = useMemo(() => projectRun(live, stale), [live, stale]);
	const view = useMemo(() => run === live ? current : projectRun(run, stale, current.presentation), [run, live, current, stale]);
	const readPage = useCallback(async (before: number, signal?: AbortSignal) => {
		const { data, error } = await clientForSessionHost(hostId).GET("/api/v1/sessions/{sessionId}/workflow/run", {
			signal, params: { path: { sessionId: id }, query: { beforeRevision: before, knownSnapshot: live.snapshot } },
		});
		if (signal?.aborted) return;
		if (error || data.run !== live.run || data.snapshot !== live.snapshot || data.epoch !== live.epoch ||
			(data.olderBefore && data.olderBefore >= before)) throw new Error("History changed");
		setPages(previous => [...previous.filter(page => page.before !== before), { before, data }]);
	}, [id, hostId, live.run, live.snapshot, live.epoch]);
	const [failedRefresh, setFailedRefresh] = useState<number>();
	useEffect(() => {
		setFailedRefresh(undefined);
		if (!refreshBefore || stale) return;
		const controller = new AbortController();
		readPage(refreshBefore, controller.signal).catch(() => {
			if (!controller.signal.aborted) setFailedRefresh(refreshBefore);
		});
		return () => controller.abort();
	}, [readPage, refreshBefore, stale]);
	const loadPage = (before?: number) => before && !stale ? async () => {
		setLoading(true);
		try {
			await readPage(before);
		} finally { setLoading(false); }
	} : undefined;
	const [expanded, expand] = useState(false);
	const [history, setHistory] = useState(false);
	const [selection, select] = useState<{ id: string } & MapScope>();
	const choice = selection?.id;
	const [comparison, compare] = useState<string>();
	const selected = view.cards.get(choice ?? current.current?.id ?? "");
	const { headline } = current;
	const diagram = !!view.definitions.size;
	const [origin, setOrigin] = useState<{ element: HTMLElement; scroll: number }>();
	const goBack = () => { setOrigin(undefined); expand(false); };
	const dismiss = () => {
		if (!origin) return goBack();
		setOrigin(undefined);
		const surface = main.current?.closest(".wr-surface");
		if (surface) surface.scrollTop = origin.scroll;
		const source = origin.element.isConnected ? origin.element : main.current?.querySelector<HTMLElement>('.wr-map [aria-pressed="true"]');
		source?.focus({ preventScroll: true });
		reveal(source, "nearest");
	};
	useBackNavigation(expanded, dismiss, 30);
	const openPR = usePRViewEnabled() ? (url: string) => {
		goBack();
		selectAgent(undefined);
		openPRTab(key, url);
		onOpenSession?.(id);
	} : undefined;
	const openAgent = (agent: string) => {
		goBack();
		showArchived(true);
		selectAgent(agent);
		onOpenSession?.(id);
	};
	const assignmentFailed = !stale && run.currentEpoch !== false && run.active !== false && !run.hold && (!run.lifecycle || run.lifecycle === "open") && !run.outcome &&
		!current.actions.length && reason === "Lead assignment failed before dispatch" && (nextAction === "Relaunch the Terminal and send the brief manually" ||
			nextAction === "Check the tracked request and send the brief manually");
	const policy = run.autoReview != null || run.autoMerge != null ?
		[run.autoReview != null && "Auto Review " + (run.autoReview ? "on" : "off"), run.autoMerge != null && "Auto Merge " + (run.autoMerge ? "on" : "off")].filter(Boolean).join(" · ") : undefined;

	const details = useRef<HTMLDivElement>(null);
	const main = useRef<HTMLDivElement>(null);
	const revealMap = (follow = false) => {
		setOrigin(undefined);
		if (follow) {
			select(undefined);
			pinWindow(undefined);
			setPages([]);
		}
		compare(undefined);
		setHistory(false);
		requestAnimationFrame(() => {
			const target = (follow ? main.current?.querySelector<HTMLElement>("fieldset:not(:disabled) textarea, fieldset:not(:disabled) button:not(:disabled)") : null)
				?? main.current?.querySelector<HTMLElement>('.wr-map [aria-pressed="true"]') ?? details.current;
			target?.focus({ preventScroll: true });
			reveal(target, "center");
		});
	};
	const choose = useCallback((card: Card, source?: Card) => {
		pinWindow(previous => previous ?? live);
		compare(undefined);
		let scope = scopeOf(source ?? card);
		if (!source && card.node && card === view.definitions.get(card.node.id)) {
			const from = view.map.paths.get(selected?.node?.id ?? "") ?? [];
			const to = view.map.paths.get(card.node.id) ?? [];
			scope = definitionScope(from, to, scopeOf(selected, selection));
		}
		select({ id: card.id, ...scope });
		const origin = document.activeElement;
		const narrow = expanded && main.current && main.current.clientWidth > 0 && main.current.clientWidth < 850;
		if (narrow && origin instanceof HTMLElement && !details.current?.contains(origin)) {
			setOrigin({ element: origin, scroll: main.current?.closest(".wr-surface")?.scrollTop ?? 0 });
		}
		requestAnimationFrame(() => {
			// Expanding the inspector can replace the compact card before paint.
			if (document.activeElement !== origin && document.activeElement !== document.body) return;
			if (narrow || !origin?.isConnected || origin.closest(".wr-activity, .wr-pr")) details.current?.focus({ preventScroll: true });
			if (!expanded || narrow || origin?.closest(".wr-activity, .wr-pr")) reveal(details.current, "start");
			else if (details.current?.parentElement) details.current.parentElement.scrollTop = 0;
		});
	}, [live, expanded, view, selected, selection]);
	const showActivity = () => {
		setOrigin(undefined);
		const origin = document.activeElement;
		pinWindow(previous => previous ?? live);
		setHistory(true);
		requestAnimationFrame(() => {
			// A user may already have moved to a different attempt before paint.
			if (document.activeElement !== origin && document.activeElement !== document.body) return;
			const list = main.current?.querySelector<HTMLElement>(".wr-activity");
			const target = list?.querySelector<HTMLElement>('[aria-pressed="true"]') ?? list?.querySelector<HTMLElement>("button.wr-line");
			target?.focus({ preventScroll: true });
			reveal(list, "start");
		});
	};
	const review = (url: string) => {
		pinWindow(previous => previous ?? live);
		compare(url);
		requestAnimationFrame(() => {
			details.current?.focus({ preventScroll: true });
			reveal(details.current, "start");
		});
	};

	const showingPR = view.prs.some(row => row.card === selected);
	const follow = (history || choice || comparison) ? <>
		<button type="button" onClick={() => revealMap(true)}><RotateCcw />Follow current work</button>
		{(history || comparison || !current.actions.some(c => c.id === choice)) && !stale && current.actions.length > 0 &&
			<button className="wr-action" type="button" onClick={() => revealMap(true)}>{current.actions[0].step?.status === "gate" ? "Open current decision" : "Check original request"}</button>}
	</> : null;

	const short = summaryOnly && !expanded;
	const completed = live.exit ? current.steps.filter(c => c.step && (c.step.kind === "agent" || c.step.decision) &&
		confirmed(c.step) && !c.step.superseded && c.step.status === "settled" && c.tone === "done" && view.cards.has(c.id)) : [];
	const recovery = live.exit && live.exit.outcome === live.outcome && (live.graphAvailable || live.item) && !stale && !history && !live.active && live.currentEpoch && live.lifecycle === "open" && hostId && projectId ?
		<WorkflowRecovery run={live} hostId={hostId} id={id} projectId={projectId} /> : null;
	return <RunSurface expanded={expanded} close={dismiss}>
		<header className="wr-toolbar">
			{expanded && <button className="wr-back" type="button" onClick={goBack}><ArrowLeft />Back to task</button>}
			<strong title={expanded ? title : version(run.workflowRef)}>{expanded ? title ?? "Task" : version(run.workflowRef)}</strong>
			{expanded && follow && <div className="wr-meta">{follow}</div>}
			<button hidden={expanded} className="wr-open" type="button" onClick={() => expand(true)}><Maximize2 />Open Run</button>
			<button type="button" hidden={short} aria-pressed={!history} onClick={() => revealMap()}><Route />Run</button>
			<button type="button" hidden={short} aria-pressed={history} onClick={showActivity}><History />Activity</button>
		</header>
		<div className="wr-main" ref={main} data-history={history}>
			<div className="wr-primary">
				<div className="wr-overview">
					<div className="wr-headline" aria-live="polite" aria-atomic="true">
						<Badge tone={headline.tone} text={stale ? "Last known" : live.currentEpoch && ["insufficient", "rejected", "exhausted"].includes(live.outcome ?? "") ? "Run ended" : ["failed", "done", "merged"].includes(headline.tone) ? "" : tones[headline.tone]} />
						<h2>{headline.title}</h2>
						{live.exit && !stale && live.currentEpoch ? <WorkflowEnding reason={headline.reason} guidance={headline.guidance} /> : headline.reason && <p>{headline.reason}</p>}
						{headline.next && <p className="wr-next">{headline.next}</p>}
					</div>
					{live.active && live.currentEpoch && !stale && live.problems?.map(problem => problem.exit &&
						<div key={JSON.stringify(problem.exit.location)} className="mt-2">
							<strong>Handler stopped · {problem.exit.outcome}</strong>
							<WorkflowEnding {...problem.exit} />
						</div>)}
					{!short && live.exit && completed.length > 0 && <div className="wr-meta" aria-label="Confirmed work">
						{completed.map(c =>
							<button key={c.id} type="button" onClick={() => choose(view.cards.get(c.id)!)}>{c.title} {c.step?.decision ? <span>· {c.text}</span> : <Badge {...c} />}</button>)}
					</div>}
					{recovery}
					{assignmentFailed && <p>{reason} · {nextAction}</p>}
					<div className="wr-meta">
						{expanded && <strong>{version(run.workflowRef)}</strong>}
						{archived && <span>Workflow archived</span>}
						{policy && <span>{policy}</span>}
						{current.queue.map(text => <span key={text}>{text}</span>)}
						{!expanded && follow}
					</div>
				</div>
				{!short && <>
				{(gapBefore || failedRefresh) && <p>History has a gap. Load missing history in Activity.</p>}
				{!diagram && <p>History only · The pinned map is unavailable.</p>}
				{view.partial && !run.truncated && <p>Some earlier activity is unavailable.</p>}
				{run.truncated && <p>{run.olderBefore ? "Earlier records are available in Activity." : "Some earlier activity is unavailable."}</p>}
				{current.concurrent.some(c => c !== current.current) && <div className="wr-meta">
					{current.concurrent.filter(c => c !== current.current).map(c => <button key={c.id} type="button" onClick={() => choose(view.cards.get(c.id)!)}>
						{c.title} {run.pullRequests?.filter(p => p.url === c.review?.pr || c.step?.subjects?.some(s => s.pr === p.url))
							.map(p => targetName(p.url)).join(", ")} <Badge {...c} />
					</button>)}
				</div>}
				<PullRequests view={current} history={run} inspect={cardId => choose(view.cards.get(cardId)!)} open={openPR} compare={review} />
				{diagram && <div hidden={history}><RunMap expanded={expanded} manual={!!choice} scope={selection} view={view} selected={selected} choose={choose} /></div>}
				</>}
			</div>
			{!short && <>
			<div className="wr-columns" data-history={history}>
				<div className="wr-inspect" ref={details} tabIndex={-1}>
					{origin && <button className="wr-link" type="button" onClick={dismiss}><ArrowLeft />Return to selection</button>}
					<div hidden={history || !!comparison || (!!choice && !current.actions.some(c => c.id === choice))}>
						{current.actions.map(card => {
							const step = card.step!;
							const pins = step.subjects?.map(s => JSON.stringify([s.scope, s.version, s.identity, s.pr, s.head, s.base])).sort();
							const identity = JSON.stringify([hostId, id, run.run, run.epoch, run.snapshot, step.path, step.revision,
								step.attempt, step.status, step.key, step.evidence, step.candidate?.version, step.previous?.version, step.target, pins, step.choices, step.requireNotes]);
							const question = step.status === "gate" ? step.name : undefined;
							return <section key={identity} className="wr-box space-y-2" aria-label={question}>
								{question && step.location?.branch && <p>{card.title}</p>}
								{(!question || headline.reason !== question || headline.focus !== card) &&
									<strong className="whitespace-pre-wrap">{question || card.title}</strong>}
								<PinnedTargets step={step} />
								{!step.guidance?.round && step.location?.iterations?.length ? <p>Iteration {step.location.iterations.join(" › ")}</p> : null}
								{step.status === "inspection" && current.advice && <p>{current.advice}</p>}
								{step.previous && current.steps.filter(c => c.step?.decision?.notes && c.step.candidate?.version === step.previous?.version)
									.map(c => <p key={c.id}>Previous decision · {c.step!.decision!.choice} · {c.step!.decision!.notes}</p>)}
								<Control step={step} identity={identity} disabled={stale || history} explained={!stale && headline.focus === card}
									verify={async () => {
										// A sibling may settle without changing this command's revision.
										// Refresh the visible inspection and compare the entire reviewed gate.
										const fresh = await refresh();
										if (!fresh || fresh.run !== live.run || fresh.epoch !== live.epoch || fresh.snapshot !== live.snapshot ||
											fresh.workflowRef !== live.workflowRef || !Number.isSafeInteger(fresh.revision) || fresh.revision < live.revision) return false;
										const gate = fresh.steps.find(s => s.key === step.key);
										return !!gate && control(fresh, gate) === "decide" && JSON.stringify(gate) === JSON.stringify(step);
									}} send={async action => {
									if (stale || history || !control(live, step)) throw new Error("Refresh the run before continuing.");
									try {
										const { data, error } = await clientForSessionHost(hostId).POST("/api/v1/sessions/{sessionId}/workflow/run", {
											params: { path: { sessionId: id } },
											body: { run: live.run, revision: step.revision, key: step.key!, evidence: step.evidence!, ...action },
										});
										if (error) throw apiErrorException(error);
										if (!data || data.run !== live.run || data.epoch !== live.epoch || data.snapshot !== live.snapshot ||
											!Array.isArray(data.steps) || !Number.isSafeInteger(data.revision) || data.revision < live.revision)
											throw new Error("Invalid reply");
									} finally {
										await refresh();
									}
								}} />
							</section>;
						})}
					</div>
					{expanded && selected && !comparison && <p className="wr-caption">{selected.id === current.current?.id ? view.ended ? "Run ending" : "Current work" : "Selected step"}</p>}
					{comparison && <button className="wr-link" type="button" onClick={() => { compare(undefined); details.current?.focus(); }}>Back to step</button>}
					{choice && !selected && <p>This step is unavailable in the loaded activity.</p>}
					{history && selected && diagram && !comparison && <button type="button" className="wr-link" onClick={() => revealMap()}><Route />Show on map</button>}
					{comparison ? <ReviewComparison key={comparison} url={comparison} run={run} view={view} choose={choose} /> :
						selected && (expanded || choice || !current.exit) && (!showingPR || expanded || choice) && <Details card={selected} compact={!expanded && !history && diagram} scope={selection} view={view} choose={choose} agent={openAgent} hostId={hostId} />}
				</div>
				<div hidden={!expanded && !history}>
					<Activity view={view} all={history} selected={selected} choose={choose}
						more={showActivity} older={loadPage(run.olderBefore)} gap={loadPage(failedRefresh ?? gapBefore)} loading={loading} />
				</div>
			</div>
			{!history && run.graphAvailable === undefined && !run.events?.length && <HistoryList view={view} choose={choose} />}
			{diagram && !history && expanded && <Definition view={view} selected={selected} choose={choose} />}
			{run.selection?.some(s => s !== policy && plain(s)) && <details>
				<summary>Saved settings</summary>
				{run.selection.filter(s => s !== policy && plain(s)).map((setting, i) => <p key={i}>{setting}</p>)}
			</details>}
			<Diagnostics run={run} />
			</>}
		</div>
	</RunSurface>;
}
