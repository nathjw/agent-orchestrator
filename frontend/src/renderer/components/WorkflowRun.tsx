import { useCallback, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { useSelectedAgent, useArchivedAgents } from "../lib/task-agent-selection";
import { sessionUiKey } from "../lib/hosts";
import { ProductExternalLink } from "./ProductExternalLink";
import { usePRViewEnabled } from "../lib/pr-view";
import { openPRTab } from "../lib/pr-tabs";
import { clientForSessionHost } from "../lib/host-clients";
import { apiErrorException } from "../lib/api-error-exception";
import { useWorkflowRun } from "../hooks/useTaskWorkflow";
import {
	checks, control, plain, projectRun, reviewStatus, version,
	type Card, type Run, type RunView,
} from "../lib/workflow-run";
import { ArrowLeft, GitPullRequest, History, Maximize2, Route, RotateCcw } from "./app-icons";
import { Badge, Definition, RunMap, Symbol, tones } from "./WorkflowRunMap";
import { Control, Documents, Evidence, PinnedTargets } from "./WorkflowRunEvidence";
import "./workflow-run.css";

type Props = {
	hostId?: string;
	id: string;
	title?: string;
	runId?: string;
	reason?: string;
	nextAction?: string;
};

function Time({ at }: { at?: number }) {
	if (!at) return null;
	const date = new Date(at);
	if (Number.isNaN(date.getTime())) return null;
	return <time dateTime={date.toISOString()} title={date.toLocaleString()}>
		{date.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}
	</time>;
}

function Details({ card, view, agent, choose }: {
	card: Card;
	view: RunView;
	agent: (id: string) => void;
	choose: (card: Card) => void;
}) {
	const { step, review, group, node } = card;
	const location = step?.location ?? group?.location;
	const records = node && !step && !group && !review ? view.steps.filter(c => c.node === node) : [];
	const targets = new Set(step?.subjects?.flatMap(s => s.pr ? [s.pr] : []) ?? []);
	if (review?.pr) targets.add(review.pr);
	const targetLabels = [...targets].map(url => {
		const number = url.match(/\/(?:pull|merge_requests)\/(\d+)$/)?.[1];
		return number ? "PR #" + number : "Pull request";
	});
	const fallback = step?.target?.match(/\/pull\/(\d+)/)?.[1];
	const elapsed = card.started && step?.receivedAt && step.receivedAt > card.started ?
		Math.floor((step.receivedAt - card.started) / 1000) : 0;
	const next = view.edges.find(edge => edge.meaning === "next" && edge.from === node?.id);
	const following = next && view.definitions.get(next.to);
	return <section aria-label="Step details" className="wr-box wr-detail">
		<header><Symbol card={card} /><strong>{card.title}</strong><Badge {...card} /></header>
		{location?.calls?.length ? <p>{location.calls.map(s => version(s.split(" · ").at(-1))).join(" › ")}</p> : null}
		{location?.iterations?.length ? <p>Iteration {location.iterations.join(" › ")}</p> : null}
		{card.note && <p>{card.note}</p>}
		{node?.kind === "wait" && <p>Resumes on the recorded event · {card.title}</p>}
		{review && !step && <p>{plain(review.harness)}{review.created ? <> · Recorded <Time at={review.created} /></> : null}</p>}
		{elapsed > 0 && <p>Request to receipt · {Math.floor(elapsed / 60)}m {elapsed % 60}s</p>}
		{step && <p>Attempt {step.attempt} {step.receivedAt ? <> · Receipt <Time at={step.receivedAt} /></> : null}</p>}
		{step?.target && !targets.size && <p>{fallback ? "PR #" + fallback : "Target in Diagnostics"}</p>}
		{node?.kind === "watch" && <p>Runs when the host observes this event.</p>}
		{node?.kind === "call" && <p>Calls {version(node.name)} at its pinned version.</p>}
		{node?.kind === "parallel" && !group && <p>Waits for all {view.edges.filter(e => e.from === node.id && e.meaning === "split").length} branch results.</p>}
		{step?.agentSettings && <p>{plain(step.agentSettings)}</p>}
		{step?.agentSession && <button className="wr-link" type="button" onClick={() => agent(step.agentSession!)}>
			Open agent conversation
		</button>}
		{targets.size > 0 && <p>Received · {targetLabels.join(", ")}</p>}
		{step?.report && <p>{step.name === "ao.submitReview" ? "Combined report" : "Result"} · {step.report.requiredChanges} required {step.report.requiredChanges === 1 ? "change" : "changes"} · {step.report.suggestions} suggestions</p>}
		{review && <p>{review.comparison === "matching" ? "Matches the recorded PR revision" :
			review.comparison === "superseded" ? "Earlier revision" : "Could not verify the revision"}</p>}
		{group && <p>{group.superseded || review?.comparison === "superseded" ? "This group was superseded." : group.joined ? "All results joined." :
			group.outstanding?.length ? "Waiting for " + group.outstanding.map(m => plain(m) ?? "a branch").join(", ") + " before joining." :
			"No join recorded."}</p>}
		{step?.decision && <p className="whitespace-pre-wrap">{step.decision.choice} · {plain(step.decision.actor)} {step.decision.notes}</p>}
		{step && !["gate", "inspection"].includes(step.status) && <>
			<Documents step={step} /><Evidence step={step} />
		</>}
		{card.tone === "possible" && <p>Part of the pinned workflow. Execution depends on the path taken.</p>}
		{following && <button type="button" className="wr-link" onClick={() => choose(following)}>
			Next in definition · {following.title}
		</button>}
		{records.map(c => <button type="button" key={c.id} className="wr-line" onClick={() => choose(c)}>
			{c.title} · Attempt {c.step?.attempt} <Badge {...c} />
		</button>)}
	</section>;
}

function Activity({ view, all, choose, more }: {
	view: RunView;
	all: boolean;
	choose: (card: Card) => void;
	more: () => void;
}) {
	const receipts = view.activity.filter(e => e.card?.step);
	const entries = all ? view.activity : (receipts.length ? receipts : view.activity).slice(-5);
	return <section className="wr-box wr-activity">
		<header><strong>{all ? "Activity" : "Recent activity"}</strong>
			{!all && <button type="button" onClick={more}><History />All activity</button>}
		</header>
		{entries.map(item => {
			const body = <>{item.card && <Symbol card={item.card} />}<span>{item.title}<small>{item.text}</small></span><Time at={item.at} /></>;
			return item.card ? <button type="button" key={item.id} className="wr-line" onClick={() => choose(item.card!)}>{body}</button> :
				<div key={item.id} className="wr-line">{body}</div>;
		})}
		{!entries.length && <p>No journal entries available.</p>}
	</section>;
}

function PRLink({ url, number, open, compact }: {
	url: string; number: number; open?: (url: string) => void; compact?: boolean;
}) {
	const label = <><GitPullRequest />{compact ? "#" : "PR #"}{number}</>;
	return open ? <button type="button" onClick={() => open(url)}>{label}</button> :
		<ProductExternalLink href={url}>{label}</ProductExternalLink>;
}

function PullRequests({ run, open }: { run: Run; open?: (url: string) => void }) {
	return run.pullRequests?.map(pr => {
		const reviews = run.reviews?.filter(r => r.pr === pr.url && !run.steps.some(s => s.reviewPass === r.id));
		return <div key={pr.url} className="wr-pr">
			{run.pullRequests!.length > 1 && <PRLink url={pr.url} number={pr.number} open={open} />}
			{pr.state === "merged" ? <Badge tone="merged" text="Merged" /> : pr.state === "closed" ? "Closed" : null}
			<span>Checks <Badge {...checks(pr.ci)} /></span>
			{reviews?.map(r => <span key={r.id}>{plain(r.harness) ?? "Review"} <Badge {...reviewStatus(r)} /></span>)}
			{!!pr.checks?.length && <details><summary>{pr.checks.length} {pr.checks.length === 1 ? "check" : "checks"}</summary>
				{pr.checks.map((check, i) => <p key={i}>{plain(check.name) ?? "Check"} <Badge {...checks(check.status)} /></p>)}
			</details>}
		</div>;
	});
}

function Diagnostics({ run }: { run: Run }) {
	const [open, setOpen] = useState(false);
	return <details className="wr-diagnostics" onToggle={e => setOpen(e.currentTarget.open)}>
		<summary>Diagnostics</summary>
		{open && <pre>{JSON.stringify(run, null, 2)}</pre>}
	</details>;
}

function HistoryList({ view, choose }: { view: RunView; choose: (card: Card) => void }) {
	return <details className="wr-history" open={!view.definitions.size || undefined}>
		<summary>Steps and attempts · {view.steps.length}</summary>
		{[...view.panels.values()].map(panel => <div key={panel.split.id}>
			<button type="button" className="wr-line" onClick={() => choose(panel.join)}>
				{panel.split.title} · {panel.split.text} <Badge {...panel.join} />
			</button>
			<ol>{panel.branches.map(c => <li key={c.id}>
				<button type="button" className="wr-line" onClick={() => choose(c)}>
					{c.title}<Badge {...c} />
				</button>
			</li>)}</ol>
		</div>)}
		{view.steps.map(card => {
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
			if (expanded && event.key === "Escape" && !event.defaultPrevented) {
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
	if (!run || (runId && runId !== run.run)) return <p>{disconnected ?
		"Run unavailable. Check the session host and reconnect." : "Loading workflow…"}</p>;
	return <RunReader {...props} key={JSON.stringify([hostId, id, run.run])} run={run}
		stale={disconnected || lastOffline === query.dataUpdatedAt}
		refresh={async () => { await query.refetch(); }} />;
}

function RunReader({ run, hostId, id, title, reason, nextAction, stale, refresh }: Props & {
	run: Run; stale: boolean; refresh: () => Promise<void>;
}) {
	const key = sessionUiKey(id, hostId);
	const [, selectAgent] = useSelectedAgent(key);
	const [, showArchived] = useArchivedAgents(key);
	const view = useMemo(() => projectRun(run), [run]);
	const [expanded, expand] = useState(false);
	const [history, setHistory] = useState(false);
	const [choice, select] = useState<string>();
	const selected = choice ? view.cards.get(choice) : view.current;
	const { headline } = view;
	const diagram = !!view.definitions.size;
	const goBack = () => expand(false);
	const openPR = usePRViewEnabled() ? (url: string) => {
		goBack();
		selectAgent(undefined);
		openPRTab(key, url);
	} : undefined;
	const openAgent = (agent: string) => { goBack(); showArchived(true); selectAgent(agent); };
	const showAdvice = !run.outcome && !view.actions.length &&
		plain(nextAction) && !nextAction?.startsWith("Wait for ") && (reason?.startsWith("Lead assignment failed") ||
			nextAction?.startsWith("Check access") || nextAction?.startsWith("Check delivery"));
	const policy = run.selection?.find(s => s.startsWith("Auto Review") && plain(s));
	const singlePR = run.pullRequests?.length === 1 ? run.pullRequests[0] : undefined;
	const details = useRef<HTMLDivElement>(null);
	const choose = useCallback((card: Card) => {
		select(card.id);
		const origin = document.activeElement;
		requestAnimationFrame(() => {
			if (!origin?.isConnected) details.current?.focus({ preventScroll: true });
			details.current?.scrollIntoView?.({ block: "nearest" });
		});
	}, []);
	const showActivity = () => { setHistory(true); expand(true); };

	return <RunSurface expanded={expanded} close={goBack}>
		<header className="wr-toolbar">
			{expanded ? <>
				<button className="wr-back" type="button" onClick={goBack}><ArrowLeft />Back to task</button>
				<strong>{title ?? "Task"}</strong>
				<button type="button" aria-pressed={!history} onClick={() => setHistory(false)}><Route />Run</button>
				<button type="button" aria-pressed={history} onClick={showActivity}><History />Activity</button>
			</> : <>
				<Route /><strong>{version(run.workflowRef)}</strong>
				<button className="wr-open" type="button" onClick={() => expand(true)}><Maximize2 />Open Run</button>
			</>}
		</header>
		<div className="wr-main">
			{stale && <p role="alert">Showing the last known state. Reconnect to refresh.</p>}
			<div className="wr-headline">
				<Badge tone={headline.tone} text={stale ? "Last known" :
					headline.tone === "attention" && !view.actions.length ? "Changes requested" : tones[headline.tone]} />
				<h2>{headline.title}</h2>
				{headline.reason && <p>{headline.reason}</p>}
				{showAdvice && <p>{plain(reason) && reason + " · "}{nextAction}</p>}
			</div>
			<div className="wr-meta">
				{expanded && <strong>{version(run.workflowRef)}</strong>}
				{singlePR && <PRLink compact url={singlePR.url} number={singlePR.number} open={openPR} />}
				{policy && <span>{policy}</span>}
				{run.signals?.filter(s => s.consumed).map(s => <span key={s.key}>
					{s.name === "ready" ? "Readiness" : s.name === "planAccepted" ? "Plan acceptance" : s.name === "merged" ? "Merge milestone" : "Milestone"} delivered to queue
				</span>)}
				{choice && <button type="button" onClick={() => { select(undefined); setHistory(false); }}><RotateCcw />Follow current work</button>}
			</div>
			<div>
				{view.actions.map(card => {
					const step = card.step!;
					const identity = JSON.stringify([hostId, id, run.run, step.path, step.revision, step.attempt, step.key, step.evidence]);
					const question = step.status === "gate" ? step.name : undefined;
					return <section key={identity} className="wr-box space-y-2" aria-label={question}>
						{question && step.location?.branch && <p>{card.title}</p>}
						<strong className="whitespace-pre-wrap">{question || card.title}</strong>
						<PinnedTargets step={step} />
						{step.location?.iterations?.length ? <p>Iteration {step.location.iterations.join(" › ")}</p> : null}
						<Control step={step} identity={identity} disabled={stale} send={async action => {
							if (stale || !control(run, step)) throw new Error("Refresh the run before continuing.");
							const { error } = await clientForSessionHost(hostId).POST("/api/v1/sessions/{sessionId}/workflow/run", {
								params: { path: { sessionId: id } },
								body: { run: run.run, revision: step.revision, key: step.key!, evidence: step.evidence!, ...action },
							});
							await refresh();
							if (error) throw apiErrorException(error);
						}} />
					</section>;
				})}
			</div>
			{!diagram && <p>History only · The pinned map is unavailable.</p>}
			{run.truncated && <p>Showing recent records. Earlier evidence may be missing.</p>}
			{view.concurrent.length > 1 && <div className="wr-meta">
				{view.concurrent.map(c => <button key={c.id} type="button" onClick={() => choose(c)}>
					{c.title} {run.pullRequests?.filter(p => p.url === c.review?.pr || c.step?.subjects?.some(s => s.pr === p.url))
						.map(p => "#" + p.number).join(", ")} <Badge {...c} />
				</button>)}
			</div>}
			{diagram && !(history && expanded) && <RunMap view={view} selected={selected} choose={choose} />}
			<PullRequests run={run} open={openPR} />
			<div className="wr-columns">
				<div ref={details} tabIndex={-1}>
					{choice && !selected && <p>This step is outside the latest history window.</p>}
					{selected && <Details card={selected} view={view} choose={choose} agent={openAgent} />}
				</div>
				{expanded && <Activity view={view} all={history} choose={choose} more={showActivity} />}
			</div>
			<HistoryList view={view} choose={choose} />
			{diagram && <Definition view={view} selected={selected} choose={choose} />}
			{run.selection?.some(s => s !== policy && plain(s)) && <details>
				<summary>Saved settings</summary>
				{run.selection.filter(s => s !== policy && plain(s)).map((setting, i) => <p key={i}>{setting}</p>)}
			</details>}
			<Diagnostics run={run} />
		</div>
	</RunSurface>;
}
