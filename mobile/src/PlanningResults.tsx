import { WorkflowSummary } from "./WorkflowSummary";
import { useEffect, useRef, useState } from "react";
import { FileTextIcon, MessageSquareIcon } from "../../packages/product-ui/src/icons";
import type { components } from "../../frontend/src/api/schema";
import { confirmed } from "../../frontend/src/renderer/lib/workflow-activity";
import { AcceptPlanning } from "./AcceptPlanning";
import type { PairedClient, Session, Workflow } from "./client";
import { acceptsMessages, canReply, checkDestination, identity } from "./conversation";
import { agent, instance, taskRoute, useLive } from "./discovery";
import type { Artifact } from "./Evidence";
import { current, currentAgents, inspectResults, linkedProposal, proposalFacts, readRun, ready, runBlocked, references, workflow, type Delivery, type EvidenceCheck } from "./planning";
import type { Host } from "./hosts";
import { describe, itemTitle, type Queue } from "./queue";
import { itemRoute } from "./QueueRow";
import type { Navigation } from "./Shell";
import { QueryState } from "./TaskList";
import type { useTaskRead } from "./taskReview";
import { useQueue } from "./useQueue";
import { useAppendDraft, useView } from "./Workspace";

type Props = { lead: Session; client?: PairedClient; nav: Navigation };
type Run = components["schemas"]["WorkflowInspection"];

export function Research({ run }: { run: Run }) {
	return <>
		{run.exit && <p className="attention">{run.exit.outcome === "insufficient" ? "Insufficient evidence" : run.exit.outcome}
			{" · "}{run.exit.reason} {run.exit.guidance}</p>}
		{run.truncated && <p>Partial run history. Check earlier evidence on Desktop.</p>}
		{currentAgents(run.steps).map((step, i) => {
			if (step.failed || step.receipt === "failed") return <p key={i}>{step.name} · Submission failed</p>;
			if (!confirmed(step)) return <p key={i}>{step.name} · No confirmed submission. Check Run.</p>;
			if (!step.detail) return null;
			try {
				const data = JSON.parse(step.detail);
				const findings = data?.findings ?? data?.claims;
				if (!Array.isArray(findings) || !Array.isArray(data.gaps) ||
					!data.gaps.every((g: unknown) => typeof g === "string")) return null;
				return <div key={i}>
					<strong>{step.name} · {findings.length ? "Check the cited sources" : "No supported findings"}</strong>
					{data.gaps.map((gap: string, n: number) => <p key={n}>Gap · {gap}</p>)}
				</div>;
			} catch { return null; }
		})}
	</>;
}

function Feedback({ lead, client, nav, delivery }: Props & { delivery: Delivery }) {
	const append = useAppendDraft();
	const [error, report] = useState("");
	const active = useRef<AbortController | null>(null);
	useEffect(() => () => active.current?.abort(), []);
	if (!canReply(lead)) return <small>Chat unavailable for this task. Check Details.</small>;
	async function compose(change: boolean) {
		if (!client || active.current) return;
		const controller = new AbortController();
		active.current = controller;
		try {
			const project = lead.projectId ?? "";
			const latest = await workflow(client, lead, controller.signal);
			if (latest.lifecycle !== "open" || latest.operation ||
				!current(latest).some(r => r.id === delivery.id && r.summary === delivery.summary && r.epoch === delivery.epoch))
				throw new Error();
			const chat = await checkDestination(client, { kind: "chat", draft: "reply", version: "1", project,
				instance: instance(lead), owner: lead.id }, controller.signal, undefined, lead);
			if (!acceptsMessages(chat)) throw new Error();
			if (controller.signal.aborted) return;
			const quote = "> " + delivery.summary.replaceAll("\n", "\n> ");
			append({ project, instance: instance(lead), agent: lead.id, form: "chat/reply", version: identity(chat) },
				"Planning delivery " + delivery.id + "\n" + quote + "\n\n" + (change ? "Please revise this result to " : ""));
			nav.open(taskRoute(lead, { tab: "Chat" }));
		} catch { report("Can’t verify the lead conversation. Refresh the task before drafting."); }
		finally { active.current = null; }
	}
	return <>
		<div className="result-actions">
			<button className="ghost" disabled={!client} onClick={() => compose(false)}>Quote in Chat</button>
			<button className="ghost" disabled={!client} onClick={() => compose(true)}>Request changes in Chat</button>
		</div>
		{error && <p role="alert">{error}</p>}
	</>;
}

function proposalRevisions(results: Delivery[], queue?: Queue) {
	return results.flatMap(references).filter(r => r.kind === "proposal")
		.map(ref => proposalFacts(ref, queue));
}

export function DeliveryCard({ lead, nav, result, open, client, checks, feedback }: Props & {
	result: Delivery; open: (target: Artifact) => void; checks?: EvidenceCheck[]; feedback?: boolean;
}) {
	const queue = useQueue();
	const scope = { project: lead.projectId ?? "", instance: instance(lead), form: "history", version: result.id };
	const [expanded, expand] = useView(scope, "expanded", false);
	const [focus, remember] = useView<number | undefined>(scope, "return", undefined);
	const trigger = useRef<HTMLButtonElement>(null);
	useEffect(() => {
		if (focus !== undefined && trigger.current) {
			trigger.current.focus({ preventScroll: true });
			remember(undefined);
		}
	});
	const history = useLive(expanded && !checks ? client : undefined, scope.project,
		JSON.stringify([result.id, proposalRevisions([result], queue?.view)]),
		(api, signal) => inspectResults(api, lead, [result], queue?.view, signal), { epoch: queue?.epoch });
	const values = checks ?? history.value;
	const supporting = new Set(result.references.flatMap(ref => ref.supporting ?? []));
	const label = result.presentationOnly ? "Presentation only" : checks ? "Current delivery" : "Previous delivery";
	return <section className="delivery" aria-label={label}>
		<strong data-anchor={result.id}>{result.summary}</strong>
		<small>{label} · {result.id}{!checks && " · Cycle " + result.epoch} · {new Date(result.deliveredAt).toLocaleString()}</small>
		{!checks && <button className="secondary" aria-expanded={expanded} onClick={() => expand(!expanded)}>
			{expanded ? "Hide" : "Inspect"} evidence</button>}
		<QueryState query={history} name="earlier evidence" />
		{(checks || expanded) && references(result).map((ref, i) => {
			const check = values?.[i];
			const item = ref.kind === "proposal" ? linkedProposal(ref, queue?.view) : undefined;
			const loadingProposal = ref.kind === "proposal" && queue?.query.loading && !queue.view;
			const file = check?.file;
			const owner = check?.owner;
			return <div className="result-ref" data-anchor={result.id + "/" + i} key={i}>
				{ref.group && <small>{ref.group}</small>}
				{ref.kind === "artifact" && file && (ref.projectId ?? "") === scope.project ?
					<button className="secondary result-file" onClick={() => open(file)}>
						<FileTextIcon /><span>{ref.caption || ref.reference} · v{ref.version}
							<small>{file.html && "Preview HTML · "}{supporting.has(ref) ? "Supporting evidence" : "Saved file"} · {ref.sessionId}{ref.caption && " · " + ref.reference}</small>
						</span>
					</button> :
					ref.kind === "proposal" && ref.projectId === scope.project && item ?
						<button className="secondary result-file" ref={focus === i ? trigger : undefined} onClick={() => {
							remember(i);
							nav.open(itemRoute(item));
						}}>
							<FileTextIcon /><span>{itemTitle(item)}
								<small>Review proposal in Queue · {ref.sessionId} · {item.draft ? "Draft · Separate approval required" :
									describe(item, !!queue?.view?.queue.running).phase}</small></span>
						</button> :
						check?.response ? <small>{ref.caption || "Returned response"} · {ref.sessionId}</small> :
							<small>{ref.sessionId} · {ref.caption || ref.kind} · {ref.reference}{ref.version && " · v" + ref.version}</small>}
				{check?.response && <blockquote>{check.response}</blockquote>}
				{owner && (owner.id !== lead.id || ref.kind === "response") ?
					<button className="ghost" ref={focus === i ? trigger : undefined} onClick={() => {
						remember(i);
						nav.open(taskRoute(lead, ref.kind === "response" ? {
							tab: "Chat", messageId: ref.reference, conversationId: ref.conversationId, turnId: ref.turnId,
						} :
							{ tab: "Summary" }, owner.id === lead.id ? undefined : owner));
					}}>
						<MessageSquareIcon />{ref.kind === "response" ? "Open returned response" : "Source agent"} · {owner.id}</button> : null}
				{check?.error && !loadingProposal && <p role="alert">{check.error}</p>}
			</div>;
		})}
		{feedback && lead.taskLifecycle === "open" && <Feedback lead={lead} nav={nav} client={client} delivery={result} />}
	</section>;
}

export type PlanQuery = ReturnType<typeof useTaskRead<Workflow>>;

export function PlanningResults({ open, lead, nav, client, host, refreshTask, stale, recovery, teamBlocked, agents, switchAction, query }: Props & {
	open: (file: Artifact) => void; host: Host; recovery?: React.ReactNode; refreshTask: () => void; stale: boolean; teamBlocked?: boolean; agents: Session[];
	switchAction?: React.ReactNode; query: PlanQuery;
}) {
	const project = lead.projectId ?? "";
	const queue = useQueue();
	const queueItems = queue?.view?.items.filter(i => i.leadSessionId === lead.id);
	const task = query.value;
	// Keep a wrapping queue restriction beside the queue details, below the recommendation.
	const showWithQueue = !!task && (lead.queueOwned || !!queueItems?.length);
	const actual = task ? current(task) : [];
	const pin = nav.route.detail?.kind === "task" ? nav.route.detail.result : undefined;
	const accepted = task?.completionReason === "accepted" && ["completed", "archived"].includes(task.lifecycle);
	// Inbox pins the last declaration in this cycle. Acceptance can advance
	// the task revision several times without adding a new declaration.
	const changed = pin && (actual.at(-1)?.id !== pin.id ||
		pin.revision !== task?.revision && !(accepted && task.revision > pin.revision));
	const earlier = task?.planningResults?.filter(r => !actual.includes(r)).reverse() ?? [];
	const run = useLive(task?.workflowRun ? client : undefined, project, JSON.stringify([task?.workflowRun, task?.epoch]),
		(api, signal) => readRun(api, task!, signal));
	const proposals = proposalRevisions(actual, queue?.view);
	const checks = useLive(actual.length ? client : undefined, project,
		JSON.stringify([task?.epoch, task?.revision, actual, proposals]),
		(api, signal) => inspectResults(api, lead, actual, queue?.view, signal), { epoch: queue?.epoch });
	function refresh(afterAttempt = false) {
		refreshTask();
		if (afterAttempt) query.afterAttempt();
		else query.refresh();
		queue?.refresh();
		run.refresh();
		checks.refresh();
	}
	const blocked = task?.workflowRun && runBlocked(run.value);
	const waiting = checks.loading && !checks.verified || query.loading && !query.verified ||
		run.loading && !run.verified || queue?.query.loading && !queue.query.verified;
	const status = accepted ? "Accepted" : task?.operation ? "Task change pending" :
		task?.lifecycle === "on_hold" ? "On hold" : task?.lifecycle === "archived" ? "Archived" :
		task?.lifecycle === "completed" ? "Completed" : task && ready(task) ? "Output ready" : "No current delivery";
	// Keep the inspection order when pairing each delivery with its evidence.
	let offset = 0;
	const deliveries = actual.map(result => {
		const start = offset;
		offset += references(result).length;
		return { result, checks: checks.value?.slice(start, offset) ?? [] };
	}).reverse();
	return <>
		{!showWithQueue && switchAction}
		<QueryState query={query} name="Planning deliveries" />
		<QueryState query={checks} name="delivery evidence" />
		<QueryState query={run} name="workflow evidence" />
		{queue && <QueryState query={queue.query} name="the queue" />}
		{task && <>
			<div data-anchor="result-state">
				<strong className={accepted ? "result-accepted" : task && ready(task) ? "task-status attention" : ""}>{status}</strong>
				{!changed && actual.length > 0 && <small> · Cycle {task.epoch}</small>}
			</div>
			{!actual.length && !accepted && <p>A finished turn or a saved file alone doesn’t deliver a plan.</p>}
			{task.outputReady && !actual.length && !accepted && <p role="alert">No matching delivery in this cycle. Refresh or check Desktop.</p>}
			{changed && <>
				<p role="status">The linked delivery changed. Open Results again to review the current revision.</p>
				{recovery}
			</>}
			{!changed && deliveries.map(({ result, checks }) =>
				<DeliveryCard key={result.id} {...{ result, lead, client, open, nav, checks }} feedback={task.lifecycle === "open"} />)}
			{task.waitReason && <WorkflowSummary task={task} showLifecycle={!!task.operation} />}
			{run.value && <Research run={run.value} />}
			{queueItems?.map(item =>
				<button key={item.id} className="secondary" onClick={() => nav.open(itemRoute(item))}>
					View queue item · {itemTitle(item)} · {describe(item, !!queue?.view?.queue.running).phase}
				</button>)}
			{showWithQueue && switchAction}
			{teamBlocked && !accepted && actual.length > 0 &&
				<p role="status">Check Team before accepting. Agents are locked, stopping or unavailable.</p>}
			{checks.loading && !checks.verified && <p role="status">Checking delivery evidence…</p>}
			{actual.length > 0 && !accepted && !changed && (blocked && (run.verified || !run.loading) ? <p>Check the current workflow run on Desktop before accepting.</p> :
				<AcceptPlanning agents={agents} teamBlocked={teamBlocked} host={host} lead={lead} task={task} client={client} checks={checks.value ?? []} refresh={() => refresh(true)}
					stale={stale || !query.verified || !checks.verified || !!task.workflowRun && (!run.verified || !!blocked)} />)}
			<small>Lead · {agent(lead)} · {lead.id} · Revision {task.revision}</small>
			{earlier.map(result => <DeliveryCard key={result.id} {...{ result, lead, client, open, nav }} />)}
		</>}
		<button className="secondary" disabled={!client || waiting} onClick={() => refresh()}>Refresh results</button>
	</>;
}
