import { BusyIcon } from "./BusyIcon";
import { ActionRow } from "./ActionRow";
import { ChevronRight, ChevronUp, FilePenLine, Circle, CircleAlert, CircleCheck, FolderOpen, GitFork } from "lucide-react";
import { WorkflowSummary } from "./WorkflowSummary";
import { implementationRef, implementationLabel } from "../../packages/product-ui/src/workflow-default";
import { Reference } from "./Reference";
import { HeaderOptions, Views } from "./Header";
import { useContext, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { BotIcon, MessageSquareIcon } from "../../packages/product-ui/src/icons";
import { stagedAttachmentParts } from "../../frontend/src/renderer/components/chat/messageAttachments";
import { projectRun, type Card, type Run, type RunView, type Step } from "../../frontend/src/renderer/lib/workflow-run";
import { decisionRound } from "../../frontend/src/renderer/lib/workflow-status";
import { withHistory, type HistoryPage } from "../../frontend/src/renderer/lib/workflow-history";
import { CompanionChat } from "./Chat";
import type { PairedClient, Session } from "./client";
import { instance, taskRoute, type Task } from "./discovery";
import { useEvidence } from "./Evidence";
import { RunArtifacts, WorkflowFiles } from "./FileScreens";
import type { Host } from "./hosts";
import { launchEditor } from "./NewTask";
import { initialSettings, type WorkSettings } from "./workSettings";
import { useTaskRead } from "./taskReview";
import { Research } from "./PlanningResults";
import { gateId, inspect, permitted, sameRun, type Inspection } from "./run";
import { OldNotes, RunDecision } from "./RunDecision";
import { context, Documents, Pins, RecordDetails } from "./RunEvidence";
import { Companion, type Navigation } from "./Shell";
import { QueryState } from "./TaskList";
import { ReadingPane, useAppendDraft, useDraft, useView, type Scope } from "./Workspace";
import "./run.css";

interface Props {
	lead: Session; agents: Session[]; client?: PairedClient; host: Host; nav: Navigation; taskVerified: boolean; target: Task;
}

// A separate editor keeps existing New task text, file handles and launch receipts intact.
function ResearchDraft({ run, lead, client, nav }: Props & { run: Run }) {
	const origin = "research-" + run.run;
	const scope = launchEditor(lead.projectId!, origin);
	const [draft] = useDraft(scope);
	const [settings, save] = useView<WorkSettings | undefined>(scope, "settings", undefined);
	const append = useAppendDraft();
	const [loading, wait] = useState(false);
	const [error, fail] = useState(false);
	const active = useRef<AbortController | null>(null);
	useEffect(() => () => active.current?.abort(), []);
	const existing = !!settings || !!draft.text;
	async function prepare() {
		if (!client || active.current) return;
		const controller = new AbortController();
		active.current = controller;
		wait(true);
		fail(false);
		try {
			if (!existing) {
				const { body } = await client.read("getWorkflowRun", { sessionId: lead.id, draftFor: run.run }, controller.signal);
				if (!sameRun(run, body) || !body.currentEpoch || body.exit?.outcome !== "insufficient" ||
					body.active || body.item || body.lifecycle !== "open" || !body.draftQuestion?.trim()) throw new Error();
				save({ ...initialSettings, useMemories: "fresh", workflowRef: run.workflowRef!, taskType: "planning" });
				// Staged files belong to the original workspace. An attachment-only brief starts blank.
				append(scope, stagedAttachmentParts(body.draftQuestion).body);
			}
			nav.open({ kind: "brief", origin });
		} catch { fail(true); } finally { active.current = null; wait(false); }
	}
	return <>
		<button className="inline-action" aria-busy={loading} disabled={!client || loading} onClick={prepare}>
			<FilePenLine />{existing ? "Continue Planning draft" : "Prepare new Planning draft"}</button>
		{error && <p role="alert">Original question unavailable. Check this run on Desktop.</p>}
	</>;
}

function Sequence({ view, parent = "" }: { view: RunView; parent?: string }) {
	const children = view.map.children.get(parent) ?? [];
	function render(card: Card) {
		const node = card.node!;
		const records = view.map.occurrences.get(node.id) ?? [];
		const last = records.at(-1);
		return <details key={node.id} className="run-node" data-anchor={card.id}>
			<summary>{node.arm === "branch" ? "Branch · " :
				node.kind === "call" ? "Call · " : node.kind === "parallel" ? "Parallel · " : ""}{card.title}
				<small>{last?.text ?? card.text}{records.length > 1 && " · " + records.length + " records"}</small></summary>
			<small>{node.workflow}{node.kind === "call" && " → " + node.name}</small>
			{records.map(c => <p key={c.id}>{c.step && context(c.step) + " · "}{c.text} {c.step?.agentSession}</p>)}
			<Sequence view={view} parent={node.id} />
		</details>;
	}
	return <>{children.map(render)}</>;
}

// The graph describes all possible paths. Keep the recorded work separate
// so unselected branches and conditional handlers don't look like progress.
function Progress({ view }: { view: RunView }) {
	const cards = view.steps.filter(card => !card.step?.decision && !card.step?.control).slice(-4);
	if (!cards.length) return null;
	return <div className="sequence" role="list" aria-label="Recent progress">
		{cards.map(card => {
			const Icon = card.tone === "done" || card.tone === "merged" ? CircleCheck :
				card.tone === "active" ? BusyIcon : ["failed", "attention", "blocked"].includes(card.tone) ? CircleAlert : Circle;
			return <div key={card.id} role="listitem">
				<Icon className={card.tone} />
				<span>{card.title}<small>{card.text}</small></span>
			</div>;
		})}
	</div>;
}

function History({ view, tab, scope, ...props }: Props & { view: RunView; tab: string; scope: Scope }) {
	const [open, select] = useView<string[]>(scope, "expanded", []);
	const entries = tab === "Activity" ? view.activity : view.steps.filter(c => c.step?.agentSession || c.step?.kind === "agent")
		.map(card => ({ card, id: card.id, at: card.at, title: card.title, text: card.text, revision: card.step!.revision }));
	return <>
		{tab === "Agents" && <ActionRow icon={<BotIcon />} onClick={() => props.nav.open(taskRoute(props.lead, { tab: "Team" }))}>
			Team and reports</ActionRow>}
		{!entries.length && <p>{tab === "Agents" ? "No assignments recorded." : "No recorded activity."}</p>}
		{entries.map(({ card, id, at, title, text, revision }) => <details key={id} data-anchor={id} className="run-node"
			open={open.includes(id)} onToggle={e => {
				if (e.currentTarget.open !== open.includes(id)) select(e.currentTarget.open ? [...open, id] : open.filter(i => i !== id));
			}}>
			<summary>{title}<small>{text} · r{revision}{at ? " · " + new Date(at).toLocaleString() : ""}</small></summary>
			{open.includes(id) && card && <RecordDetails card={card} {...props} />}
		</details>)}
	</>;
}

const tabs = ["Current", "Activity", "Agents"] as const;
type Tab = typeof tabs[number];

function RunBody({ inspection, refresh, afterAttempt, decisionStale, ...props }: Props & { inspection: Inspection; refresh: () => void; afterAttempt: () => void; decisionStale: boolean }) {
	const { lead, client, nav, host, target } = props;
	const { run, task } = inspection;
	const project = lead.projectId ?? "";
	const base = { project, instance: instance(lead), form: "run" };
	const scope = { ...base, version: JSON.stringify([run.run, run.epoch, run.snapshot, ...(target.evidence ? [target.stepId, target.evidence] : [])]) };
	const [tab, select] = useView<Tab>(scope, "tab", "Current");
	const [side, show] = useView(scope, "beside", "auto");
	const [submitting, lock] = useState<string>();
	const [notice, setNotice] = useState<{ text: string; key?: string; revision?: number }>();
	const report = (text: string, uncertain?: Step) => setNotice({ text, key: uncertain?.key, revision: uncertain?.revision });
	const recorded = notice?.key && run.steps.find(s => s.effectKey === notice.key && s.revision === notice.revision)?.decision;
	const message = recorded ? "Recorded answer · " + recorded.choice : notice?.text;
	const [pages, setPages] = useState<HistoryPage[]>([]);
	// Restore the historical window without checkpointing any host response.
	const [savedBefore, remember] = useView<number | undefined>(scope, "before", undefined);
	const [reading, pin] = useState<Run>();
	const [loading, wait] = useState(false);
	const [error, fail] = useState(false);
	const busy = useRef<AbortController | null>(null);
	useEffect(() => () => busy.current?.abort(), []);
	const current = useMemo(() => projectRun(run, !client), [run, client]);
	const history = useMemo(() => withHistory(run, pages, reading), [run, pages, reading]);
	const view = useMemo(() => history.run === run ? current : projectRun(history.run, false, current.presentation),
		[current, history, run]);
	useEffect(() => {
		pin(old => tab === "Current" ? undefined : old ?? run);
	}, [tab, run]);
	const eligible = current.actions.filter(c => !current.partial && permitted(lead, task, run, c.step!));
	// An Inbox selection must never silently retarget a replacement gate.
	const actions = target.evidence ? eligible.filter(c => target.runId === run.run &&
		c.step?.key === target.stepId && c.step?.evidence === target.evidence && c.step?.revision === target.gateRevision) : eligible;
	const slot = useContext(Companion);
	const files = actions.filter(c => c.step?.candidate || c.step?.previous);
	const compared = side && side !== "chat" ? files.find(c => gateId(run, c.step!) === side) ?? files[0] : undefined;
	const chat = side === "chat" && lead.mode === "chat";
	const pinned = !target.evidence && (target.runId || target.stepId || target.version);
	const pane = !pinned && tab === "Current" && (compared || chat) && slot?.pane;
	useLayoutEffect(() => {
		if (!pane || !slot || !chat) return;
		slot.show(() => () => show("auto"));
		return () => slot.show(undefined);
	}, [pane, chat]);
	const restore = run.truncated && savedBefore && !pages.length ? savedBefore : undefined;
	const cursor = restore ?? history.refreshBefore ?? history.gapBefore ?? history.run.olderBefore;
	useEffect(() => {
		if (client && restore) void earlier();
	}, [client, restore]);
	async function earlier() {
		if (!cursor || !client || busy.current) return;
		const controller = new AbortController();
		busy.current = controller;
		wait(true);
		fail(false);
		try {
			const { body } = await client.read("getWorkflowRun", { sessionId: lead.id, beforeRevision: cursor }, controller.signal);
			if (!sameRun(run, body) || !Array.isArray(body.steps) || body.olderBefore && body.olderBefore >= cursor) throw new Error();
			setPages(old => [...old.filter(p => p.before !== cursor), { before: cursor, data: body }]);
			remember(cursor);
			if (history.refreshBefore === cursor) pin(undefined);
		} catch { fail(true); } finally { wait(false); busy.current = null; }
	}
	const loadHistory = <>
		{cursor && <button className="inline-action" aria-busy={loading} disabled={loading || !client} onClick={earlier}>
			<ChevronUp />{loading ? "Loading…" : history.gapBefore || history.refreshBefore ? "Load missing history" : "Load earlier history"}</button>}
		{error && <p role="alert">Earlier history unavailable. Try again on the original host.</p>}
	</>;
	const { headline } = current;
	const focus = current.focus?.step;
	const owner = !client ? "" : actions.length ? "Waiting for you" : current.ended ? "" :
		focus?.agentSession || (focus?.name === "task.lead" ? "Lead" : "");
	const historyOnly = !current.definitions.size || current.partial;
	const deciding = actions.length > 0 && actions.every(c => c.step?.control === "decide");
	const description = [actions[0]?.step?.status !== "gate" && headline.reason,
		(!current.actions.length || actions.length > 0) && headline.next, headline.guidance].filter(Boolean).join(" ");
	const heading = <div className="run-heading" data-anchor="heading">
		<small>{run.workflowRef === implementationRef ? implementationLabel : run.workflowRef}</small>
		<h2 className={headline.tone}>{headline.title}</h2>
		{owner && <strong>{owner}</strong>}
		{description && <p>{description}</p>}
		{current.queue.map(q => <p key={q}>{q}</p>)}
	</div>;
	// Never restore an old editor's scroll offset over a replacement question.
	const currentScope = { ...scope, form: "run/Current", version: actions.length ?
		JSON.stringify([scope.version, actions[0].step!.key, actions[0].step!.revision, actions[0].step!.evidence]) : scope.version };
	const [, clearAnchor] = useView(currentScope, "anchor", undefined);
	const follow = () => { clearAnchor(undefined); select("Current"); };
	const match = (c: Card) => (!target.stepId || c.step?.effectKey === target.stepId) &&
		(!target.version || [c.step?.candidate, c.step?.previous, c.step?.plan].some(d => d?.version === target.version));
	const linkedRun = !target.runId || target.runId === run.run;
	const linked = linkedRun && (target.stepId || target.version) && view.steps.find(match);
	if (pinned) return <ReadingPane scope={{ ...scope, form: "pinned", version: JSON.stringify(target) }} label="Workflow reference" refresh={refresh} refreshLabel="run">
		<section className="run-view">{linkedRun && !target.stepId && !target.version ? heading : linked ? <><strong>{linked.title} · {linked.text}</strong><RecordDetails card={linked} {...props} /></> :
			<Reference host={host} project={project} target={target} reason="Check this reference in Activity or on Desktop." />}
			<button onClick={() => { follow(); nav.replace(taskRoute(lead, { tab: "Run" })); }}>Follow current work</button>
		</section>
	</ReadingPane>;
	return <>
		{!nav.foldedReply && <Views label="Run view" tabs={tabs} current={tab} select={select} />}
		{slot && tab === "Current" && lead.mode === "chat" && !nav.foldedReply && <HeaderOptions more>
			<button className="ghost" onClick={() => show(chat ? "auto" : "chat")}>
				<MessageSquareIcon />{chat ? "Close chat" : "Beside chat"}</button>
		</HeaderOptions>}
		<ReadingPane scope={tab === "Current" ? currentScope : { ...scope, form: "run/" + tab }} label="Workflow run" refresh={refresh} refreshLabel="run">
			<section className="run-view">
				{tab !== "Current" ? <button className="ghost" onClick={follow}>Follow current work · {headline.title}</button> :
					!deciding && heading}
				{target.evidence && !actions.length && <div className="run-card">
					<p role="status">This decision is no longer available. Check the recorded outcome or current work.</p>
					<Reference host={host} project={project} target={target} />
					<button onClick={() => nav.replace(taskRoute(lead, { tab: "Run" }))}>Open latest run</button>
				</div>}
				{message && <p role="status">{message}</p>}
				{historyOnly && <p role="alert">History only · The pinned workflow map is unavailable or incomplete. Review on Desktop.</p>}
				{tab !== "Current" && loadHistory}
				{tab !== "Current" ? <History {...props} scope={{ ...scope, form: tab }} tab={tab} view={view} /> : <>
					{actions.map(({ step: s }) => {
						const step = s!;
						const id = gateId(run, step);
						const docs = { step, run: history.run, scope: { ...base, version: id } };
						const round = decisionRound(step);
						const paired = pane && compared?.step === step ? pane : undefined;
						return <section className="run-gate" key={id} data-anchor={id}>
							{step.control === "decide" && <small className="task-status attention">
								Decision needed · {round ?? "Attempt " + step.attempt}
							</small>}
							<h2>{step.name}</h2>
							{step.target && <p>{step.target}</p>}
							{(step.candidate || step.previous) && <Documents {...docs} pane={paired}
								beside={slot ? () => show(id) : undefined} dismiss={() => show("")} />}
							{step.control === "recheck" && <Pins step={step} />}
							<RunDecision {...{ inspection, client, lead, step, report, host, lock }} scope={base}
								refresh={afterAttempt} stale={decisionStale || !!submitting && submitting !== id}
								expandDecision={paired ? () => show("") : undefined} />
							{step.control === "decide" && <Pins step={step} />}
							<small>{context(step)}</small>
						</section>;
					})}
					{deciding && current.queue.map(q => <p key={q}>{q}</p>)}
					{loadHistory}
					<OldNotes scope={base} inspection={{ task, run: history.run }} active={eligible.map(c => gateId(run, c.step!))} />
					{!historyOnly && current.actions.length > eligible.length && <p role="alert">A current request cannot be verified on this phone. Review on Desktop.</p>}
					{!actions.length && current.current?.step && <RecordDetails card={current.current} {...props} />}
					{run.blockers?.map((b, i) => <p key={i}>{b}</p>)}
					{run.problems?.map((p, i) => <p key={i}>{p.reason}</p>)}
					{run.exit?.outcome === "insufficient" && <>
						<Research run={history.run} />
						{project && run.draftQuestionProvided && run.graphAvailable && run.currentEpoch && !run.item &&
							lead.taskType === "planning" && <ResearchDraft {...props} run={run} />}
					</>}
					{task.outputReady && lead.taskType === "planning" &&
						<button onClick={() => nav.open(taskRoute(lead, { tab: "Results" }))}>Open Planning results</button>}
					{view.steps.filter(c => c.step?.decision).map(c =>
						<details key={c.id} className="run-node" data-anchor={c.id}>
							<summary>Answered · {c.step!.decision!.choice} · r{c.step!.revision}</summary>
							<RecordDetails card={c} {...props} />
						</details>)}
					{!historyOnly && <Progress view={view} />}
					<h3>Workflow</h3>
					{!historyOnly && <details className="run-info">
						<summary><GitFork />Events<small>{view.definitions.size}</small><ChevronRight /></summary>
						<Sequence view={view} />
					</details>}
					<details className="run-info"><summary><FolderOpen />Run details and files<ChevronRight /></summary>
						{deciding && <p>{run.workflowRef === implementationRef ? implementationLabel : run.workflowRef}</p>}
						<p>Run {run.run} · Revision {run.revision} · Cycle {run.epoch}</p>
						<p>Snapshot {run.snapshot}</p>
						{run.selection?.map((s, i) => <p key={i}>{s}</p>)}
						<WorkflowFiles row={lead} run={history.run} />
					</details>
				</>}
			</section>
		</ReadingPane>
		{chat && !pinned && tab === "Current" && <CompanionChat pane={pane || null} lead={lead} client={client}
			handle={host.handle} stale={!props.taskVerified} nav={nav} />}
	</>;
}

export function WorkflowRun({ refreshTask, readTask, ...props }: Props & { refreshTask: () => void; readTask: () => unknown }) {
	const { lead, client } = props;
	const query = useTaskRead(client, lead.projectId ?? "", instance(lead), (api, signal) => inspect(api, lead, signal));
	const task = query.value?.task;
	const run = query.value?.run;
	const checking = query.loading && !query.verified;
	const { open, viewer } = useEvidence({ project: lead.projectId ?? "", form: "workflow-files", instance: instance(lead) }, client);
	function refresh() {
		return Promise.all([readTask(), query.refreshIfIdle()]);
	}
	useEffect(() => {
		if (!client || query.loading || query.error || run?.active === false) return;
		const timer = setTimeout(query.refreshIfIdle, 5000);
		return () => clearTimeout(timer);
	}, [query.synced, query.loading, query.error, client, run]);
	return <>
		<QueryState query={query} name="the workflow run" />
		{run && task ? <RunArtifacts.Provider value={{ handle: props.host.handle, open: file => {
			const owner = [lead, ...props.agents].find(row => row.id === file.sessionId);
			open(owner ? { ...file, instance: instance(owner) } : file);
		} }}>
			<RunBody {...props} key={JSON.stringify([run.run, run.epoch, run.snapshot])} inspection={{ run, task }}
				refresh={refresh} afterAttempt={() => { refreshTask(); query.afterAttempt(); }} decisionStale={!props.taskVerified || !query.verified} />
			{viewer}
		</RunArtifacts.Provider> :
			<ReadingPane scope={{ project: lead.projectId ?? "", instance: instance(lead), form: "no-run" }} label="Workflow run" refresh={refresh} refreshLabel="run">
			<section><strong>{lead.workflowRef === implementationRef ? implementationLabel : lead.workflowRef}</strong>
				{!checking && (task ? <WorkflowSummary task={task} /> :
					<p>{query.error ? "Inspect this run on Desktop." : "No run available yet."}</p>)}
				{!checking && (props.target.runId || props.target.stepId || props.target.version) &&
					<Reference host={props.host} project={lead.projectId ?? ""} target={props.target} />}
				{query.error && <button disabled={!client || checking} onClick={refresh}>Retry run</button>}
			</section></ReadingPane>}
	</>;
}
