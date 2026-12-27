import { Reference } from "./Reference";
import { Views } from "./Header";
import { useContext, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { BotIcon, MessageSquareIcon } from "../../packages/product-ui/src/icons";
import { stagedAttachmentParts } from "../../frontend/src/renderer/components/chat/messageAttachments";
import { projectRun, type Card, type Run, type RunView } from "../../frontend/src/renderer/lib/workflow-run";
import { withHistory, type HistoryPage } from "../../frontend/src/renderer/lib/workflow-history";
import { CompanionChat } from "./Chat";
import type { PairedClient, Session } from "./client";
import { instance, taskRoute, title, useLive, type Task } from "./discovery";
import { WorkflowFiles } from "./FileScreens";
import type { Host } from "./hosts";
import { launchEditor } from "./NewTask";
import { initialSettings, type WorkSettings } from "./workSettings";
import { Research } from "./PlanningResults";
import { gateId, inspect, permitted, sameRun, type Inspection } from "./run";
import { OldNotes, RunDecision } from "./RunDecision";
import { context, Documents, Pins, RecordDetails } from "./RunEvidence";
import { Companion, type Navigation } from "./Shell";
import { Sheet } from "./Surface";
import { QueryState } from "./TaskList";
import { ReadingPane, useAppendDraft, useDraft, useView, type Scope } from "./Workspace";
import "./run.css";

interface Props {
	lead: Session; agents: Session[]; client?: PairedClient; host: Host; nav: Navigation; stale: boolean; target: Task;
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
				save({ ...initialSettings, workflowRef: run.workflowRef!, taskType: "planning" });
				// Staged files belong to the original workspace. An attachment-only brief starts blank.
				append(scope, stagedAttachmentParts(body.draftQuestion).body);
			}
			nav.open({ kind: "brief", origin });
		} catch { fail(true); } finally { active.current = null; wait(false); }
	}
	return <>
		<button className="secondary" disabled={!client || loading} onClick={prepare}>
			{existing ? "Continue Planning draft" : "Prepare new Planning draft"}</button>
		{error && <p role="alert">Original question unavailable. Check this run on Desktop.</p>}
	</>;
}

function Sequence({ view, parent = "" }: { view: RunView; parent?: string }) {
	return view.map.children.get(parent)?.map(card => {
		const node = card.node!;
		const records = view.map.occurrences.get(node.id) ?? [];
		const last = records.at(-1);
		return <details key={node.id} className="run-node" data-anchor={card.id}>
			<summary>{node.kind === "watch" ? "Event · " : node.arm === "branch" ? "Branch · " :
				node.kind === "call" ? "Call · " : node.kind === "parallel" ? "Parallel · " : ""}{card.title}
				<small>{last?.text ?? card.text}{records.length > 1 && " · " + records.length + " records"}</small></summary>
			<small>{node.workflow}{node.kind === "call" && " → " + node.name}</small>
			{records.map(c => <p key={c.id}>{c.step && context(c.step) + " · "}{c.text} {c.step?.agentSession}</p>)}
			<Sequence view={view} parent={node.id} />
		</details>;
	});
}

function History({ view, tab, scope, ...props }: Props & { view: RunView; tab: string; scope: Scope }) {
	const [open, select] = useView<string[]>(scope, "expanded", []);
	const entries = tab === "Activity" ? view.activity : view.steps.filter(c => c.step?.agentSession || c.step?.kind === "agent")
		.map(card => ({ card, id: card.id, at: card.at, title: card.title, text: card.text, revision: card.step!.revision }));
	return <>
		{tab === "Agents" && <button className="secondary" onClick={() => props.nav.open(taskRoute(props.lead, { tab: "Team" }))}>
			<BotIcon />Team and reports</button>}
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

function RunBody({ inspection, refresh, ...props }: Props & { inspection: Inspection; refresh: () => void }) {
	const { lead, client, nav, host, target, stale } = props;
	const { run, task } = inspection;
	const project = lead.projectId ?? "";
	const base = { project, instance: instance(lead), form: "run" };
	const scope = { ...base, version: JSON.stringify([run.run, run.epoch, run.snapshot, ...(target.evidence ? [target.stepId, target.evidence] : [])]) };
	const [tab, select] = useView<Tab>(scope, "tab", "Current");
	const [side, show] = useView(scope, "beside", "");
	const [zoom, enlarge] = useView(scope, "enlarged", "");
	const [message, report] = useState("");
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
	const compared = actions.find(c => gateId(run, c.step!) === side);
	const chat = side === "chat" && lead.mode === "chat";
	const pinned = !target.evidence && (target.runId || target.stepId || target.version);
	const pane = !pinned && tab === "Current" && (compared || chat) && slot?.pane;
	useLayoutEffect(() => {
		if (!pane || !slot) return;
		slot.show(() => () => show(""));
		return () => slot.show(undefined);
	}, [pane]);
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
	const { headline } = current;
	const focus = current.focus?.step;
	const owner = !client ? "" : actions.length ? "Waiting for you" : current.ended ? "" :
		focus?.agentSession || (focus?.name === "task.lead" ? "Lead" : "Workflow host");
	const historyOnly = !current.definitions.size || current.partial;
	const heading = <div className="run-heading" data-anchor="heading">
		<small>{title(lead)} · {run.workflowRef}</small>
		<h2 className={headline.tone}>{headline.title}</h2>
		{owner && <strong>{owner}</strong>}
		<p>{actions[0]?.step?.status !== "gate" && headline.reason} {(!current.actions.length || actions.length > 0) && headline.next} {headline.guidance}</p>
		{current.queue.map(q => <p key={q}>{q}</p>)}
	</div>;
	const [, clearAnchor] = useView({ ...scope, form: "run/Current" }, "anchor", undefined);
	const follow = () => { clearAnchor(undefined); select("Current"); };
	const match = (c: Card) => (!target.stepId || c.step?.effectKey === target.stepId) &&
		(!target.version || [c.step?.candidate, c.step?.previous, c.step?.plan].some(d => d?.version === target.version));
	const linkedRun = !target.runId || target.runId === run.run;
	const linked = linkedRun && (target.stepId || target.version) && view.steps.find(match);
	if (pinned) return <ReadingPane scope={{ ...scope, form: "pinned", version: JSON.stringify(target) }} label="Workflow reference">
		<section className="run-view">{linkedRun && !target.stepId && !target.version ? heading : linked ? <><strong>{linked.title} · {linked.text}</strong><RecordDetails card={linked} {...props} /></> :
			<Reference host={host} project={project} target={target} reason="Check this reference in Activity or on Desktop." />}
			<button onClick={() => { follow(); nav.replace(taskRoute(lead, { tab: "Run" })); }}>Follow current work</button>
		</section>
	</ReadingPane>;
	return <>
		{!nav.foldedReply && <Views label="Run view" tabs={tabs} current={tab} select={select} />}
		{tab !== "Current" && <button className="ghost" onClick={follow}>Follow current work · {headline.title}</button>}
		<ReadingPane scope={{ ...scope, form: "run/" + tab }} label="Workflow run">
			<section className="run-view">
				{tab === "Current" && heading}
				{target.evidence && !actions.length && <div className="run-card">
					<p role="status">This decision is no longer available. Check the recorded outcome or current work.</p>
					<Reference host={host} project={project} target={target} />
					<button onClick={() => nav.replace(taskRoute(lead, { tab: "Run" }))}>Open latest run</button>
				</div>}
				{message && <p role="status">{message}</p>}
				{historyOnly && <p role="alert">History only · The pinned workflow map is unavailable or incomplete. Review on Desktop.</p>}
				{cursor && <button className="secondary" disabled={loading || !client} onClick={earlier}>
					{loading ? "Loading…" : history.gapBefore || history.refreshBefore ? "Load missing history" : "Load earlier history"}</button>}
				{error && <p role="alert">Earlier history unavailable. Try again on the original host.</p>}
				{tab !== "Current" ? <History {...props} scope={{ ...scope, form: tab }} tab={tab} view={view} /> : <>
					<OldNotes scope={base} inspection={{ task, run: history.run }} active={eligible.map(c => gateId(run, c.step!))} />
					{actions.map(({ step: s }) => {
						const step = s!;
						const id = gateId(run, step);
						const docs = { step, run: history.run, scope: { ...base, version: id } };
						return <section className="run-card" key={id} data-anchor={id}>
							<strong>{step.name}</strong>
							<small>{context(step)}
								{step.draft && " · " + (step.draft.limit - step.location!.round!) +
									(step.draft.limit - step.location!.round! === 1 ? " revision left" : " revisions left")}</small>
							<Pins step={step} />
							{(step.candidate || step.previous) && <>
								{pane && side === id ? createPortal(<>
									<div className="bar"><strong>Draft {step.location?.round} · r{step.revision}</strong>
										<button className="ghost" onClick={() => show("")}>Close</button></div>
									<Documents {...docs} expanded />
								</>, pane) : <>
									<Documents {...docs} />
									<div className="run-tools">
										<button className="ghost" onClick={() => enlarge(id)}>Open comparison</button>
										{slot && <button className="ghost" onClick={() => show(id)}>Beside notes</button>}
									</div>
								</>}
								{zoom === id && <Sheet title="Pinned comparison" close={() => enlarge("")}>
									<div className="run-reader"><Documents {...docs} expanded /></div>
								</Sheet>}
							</>}
							<RunDecision key={id} {...{ inspection, client, lead, step, stale, refresh, report }} scope={base} />
						</section>;
					})}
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
					{!historyOnly && <div><strong>Pinned sequence</strong><Sequence view={view} /></div>}
					<details><summary>Run details and files</summary>
						<p>Run {run.run} · Revision {run.revision} · Cycle {run.epoch}</p>
						<p>Snapshot {run.snapshot}</p>
						{run.selection?.map((s, i) => <p key={i}>{s}</p>)}
						<WorkflowFiles row={lead} client={client} host={host} run={history.run} />
					</details>
				</>}
				<button className="secondary" disabled={!client || loading} onClick={refresh}>Refresh run</button>
			</section>
		</ReadingPane>
		{slot && tab === "Current" && lead.mode === "chat" && <button className="ghost" onClick={() => show(chat ? "" : "chat")}>
			<MessageSquareIcon />{chat ? "Close chat" : "Beside chat"}</button>}
		{chat && !pinned && tab === "Current" && <CompanionChat pane={pane || null} lead={lead} client={client}
			handle={host.handle} stale={stale} nav={nav} />}
	</>;
}

export function WorkflowRun({ refreshTask, ...props }: Props & { refreshTask: () => void }) {
	const { lead, client } = props;
	const query = useLive(client, lead.projectId ?? "", instance(lead), (api, signal) => inspect(api, lead, signal));
	const task = query.value?.task;
	const run = query.value?.run;
	function refresh() {
		refreshTask();
		query.refresh();
	}
	useEffect(() => {
		if (!client || query.loading || query.error || run?.active === false) return;
		const timer = setTimeout(query.refresh, 5000);
		return () => clearTimeout(timer);
	}, [query.synced, query.loading, query.error, client, run]);
	return <>
		<QueryState query={query} name="the workflow run" />
		{run && task ? <RunBody {...props} key={JSON.stringify([run.run, run.epoch, run.snapshot])} inspection={{ run, task }}
			refresh={refresh} stale={props.stale || !!query.loading || !!query.error || !client} /> :
			<section><strong>{lead.workflowRef}</strong>
				{!query.loading && <p>{task?.waitReason || (query.error ? "Inspect this run on Desktop." : "No run available yet.")} {task?.nextAction}</p>}
				{!query.loading && (props.target.runId || props.target.stepId || props.target.version) &&
					<Reference host={props.host} project={lead.projectId ?? ""} target={props.target} />}
				<button disabled={!client || query.loading} onClick={refresh}>Refresh run</button>
			</section>}
	</>;
}
