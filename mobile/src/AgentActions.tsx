import { Check, CircleAlert, CircleStop, MessageSquare, MoreHorizontal, Play, RefreshCcw, RotateCw, Square, Users, X } from "lucide-react";
import { useLayoutEffect, useRef, useState } from "react";
import { agentName, dispatchAgent, eligible, inspectAgent, permits, type Action, type Outcome, type Review, type Target } from "./agentControl";
import { HostError, type PairedClient } from "./client";
import { instance, presentation, taskRoute, title, useWriteState, valid } from "./discovery";
import { HeaderOptions, useChatMenu } from "./Header";
import { TaskFeedback, type Navigation } from "./Shell";
import { ReadState, RequestNotice } from "./Status";
import { Sheet, sheetPortal } from "./Surface";
import { refused, useTaskRead, useTaskReview } from "./taskReview";
import { useCommitView, useView } from "./Workspace";

const labels = { restart: "Restart agent", resume: "Resume agent", stop: "Stop agent", all: "Stop all agents", reset: "Reset orchestrator" };
const icons = { restart: RotateCw, resume: Play, stop: Square, all: Square, reset: RefreshCcw };
const stopOrchestrator = "Stop orchestrator";
function actionIcon(action: Action, orchestrator: boolean) {
	return orchestrator && action === "stop" ? CircleStop : orchestrator && action === "all" ? Users : icons[action];
}
const changed = "Agent, task or access changed. Review the latest state in the menu.";

function Confirmation({ action, review, projectLabel, memberName, cancel, apply }: {
	action: Action; review: Review; projectLabel?: string; memberName?: string; cancel: () => void; apply: () => void;
}) {
	const { lead, row, orchestrator, project } = review;
	const Icon = actionIcon(action, orchestrator);
	const name = <strong>{orchestrator ? projectLabel : title(lead)}</strong>;
	if (orchestrator && action === "stop") return <Sheet title={stopOrchestrator + "?"} icon={<Icon />} small close={cancel} actions={<>
		<button className="ghost" onClick={cancel}>Cancel</button>
		<button className="stop-task" onClick={apply}>{stopOrchestrator}</button>
	</>}>
		<section className="finish-task lifecycle stop-orchestrator">
			<p>Stop only the orchestrator for {name}. Its current response may be interrupted.</p>
			<p>Task agents and reviewers will keep running. You can resume this conversation later.</p>
		</section>
	</Sheet>;
	const who = <strong>{memberName ?? agentName(row)}</strong>;
	const noun = orchestrator ? "project" : project ? "task" : "chat";
	const heading = action === "all" ? "Stop all " + noun + " agents?" : labels[action] + "?";
	const text = action === "reset" ? <>Start a new orchestrator for {name} with the current project instructions. The old conversation stays in history.</> :
		action === "all" ? orchestrator ? <>Stop the orchestrator and all running agents in {name}, including other tasks and reviewers. Other projects will keep running.</> :
			project ? <>Stop the lead, additional agents and reviewers for {name}. Other tasks will keep running. This does not archive the task.</> :
				<>Stop the agents working on {name}. The conversation stays available. Other chats and projects will keep running.</> :
		action === "resume" ? <>Start only {who} in {name}. The host may restore the conversation, replay the saved prompt or start fresh.</> :
			<>{action === "stop" ? "Stop" : "Stop and resume"} {who} in {name}. Current work may be interrupted. Other agents will keep running.</>;
	return <Sheet title={heading} icon={<Icon />} small close={cancel} actions={<>
		<button className="ghost" onClick={cancel}><X />Cancel</button>
		<button className={["stop", "all", "reset"].includes(action) ? "stop-task" : undefined}
			onClick={apply}>{action === "reset" ? "Reset" : labels[action]}</button>
	</>}><section className="finish-task lifecycle"><p>{text}</p></section></Sheet>;
}

function StopResults({ results, close, team }: { results: Outcome[]; close: () => void; team?: () => void }) {
	const failures = results.filter(r => r.state === "failed").length;
	const unknown = results.some(r => r.state === "unknown");
	const heading = unknown ? "Stop unconfirmed" : failures === 1 ? "One agent could not stop" :
		failures ? failures + " agents could not stop" : "Stop results";
	const states = { stopped: "Stopped", already_stopped: "Already stopped", failed: "Stop failed", unknown: "Unconfirmed" };
	return <Sheet small title={heading} icon={failures || unknown ? <CircleAlert className="attention" /> : <Check />} close={close}
		actions={team ? <button className="ghost" onClick={team}><Users />View team</button> :
			<button className="ghost" onClick={close}>Done</button>}>
		<section className="lifecycle agent-results">{results.map((r, i) => <div key={i}>
			{r.state === "failed" || r.state === "unknown" ? <CircleAlert className="attention" /> : <Check />}
			<bdi>{r.name}</bdi><small>{states[r.state]}</small></div>)}</section>
	</Sheet>;
}

interface Intent { action: Action; review: Review; client: PairedClient; continuity: number }
interface Props extends Target {
	client?: PairedClient; nav: Navigation; stale: boolean;
	member?: { name: string; open: () => void; header: boolean };
}

export function AgentActions({ client, nav, stale, member, ...target }: Props) {
	const { row, lead, project, projectLabel } = target;
	const { moreOpen, close: choosePanel } = useChatMenu();
	const [menu, show] = useState(false);
	const [intent, ask] = useState<Intent>();
	const [results, display] = useState<Outcome[]>();
	const [notice, report] = useState("");
	const [retry, offer] = useState<string>();
	const [pending, wait] = useState(false);
	const [checking, setChecking] = useState(false);
	const active = useRef<AbortController | undefined>(undefined);
	const scope = { project, instance: instance(lead), agent: instance(row), form: "agent-controls" };
	const [uncertain, mark] = useView<Action | boolean>(scope, "uncertain", false);
	const commit = useCommitView<Action>(scope, "uncertain");
	const ready = useWriteState(client) === "ready" && !stale;
	const key = JSON.stringify([scope, projectLabel, nav.route.detail, lead.agentRevision, row.agentRevision]);
	const header = !member || member.header;
	const open = menu || header && moreOpen;
	const available = eligible(lead) && eligible(row);
	const state = useTaskRead(available && (open || intent || retry) ? client : undefined, project, key,
		(api, signal) => inspectAgent(api, signal, target));
	const review = ready && state.verified && !pending ? state.value : undefined;
	const check = useTaskReview(client, project, key);
	useLayoutEffect(() => () => active.current?.abort(), [client, nav.route.detail]);
	useLayoutEffect(() => {
		if (!intent || pending) return;
		if (client !== intent.client || client.continuity !== intent.continuity ||
			!review || review.key !== intent.review.key || review.revision !== intent.review.revision ||
			review.exited !== intent.review.exited || !permits(review, intent.action) ||
			intent.action === "all" && review.team !== intent.review.team) {
			ask(undefined);
			report(changed);
		}
	}, [client, review, intent, pending]);

	function choose(action: Action) {
		if (uncertain || !review || !client || !permits(review, action)) return;
		show(false);
		ask({ action, review, client, continuity: client.continuity });
	}

	async function apply() {
		if (uncertain || !intent || !client || !review || active.current || client !== intent.client || client.continuity !== intent.continuity) return;
		const controller = active.current = new AbortController();
		const { signal } = controller;
		const { action, review: reviewed } = intent;
		let sent = false, stopped = false;
		const current = () => !signal.aborted && client.writable && client.continuity === intent.continuity;
		wait(true);
		report("");
		offer(undefined);
		ask(undefined);
		try {
			// Flush drafts and persist only uncertainty. A reload cannot replay
			// the write or inherit consent to perform the second step.
			await commit(action, signal);
			const run = (step: Action) => check(signal, step === "all" || reviewed.orchestrator ? undefined : [lead.id, row.id],
				guard => dispatchAgent(client, signal, guard, () => { sent = true; }, target, reviewed, step, stopped));
			let result = await run(action);
			if (!current()) return;
			if (action === "restart" && result.results?.[0]?.state === "stopped") {
				stopped = true;
				sent = false;
				result = await run("resume");
				if (!current()) return;
			}
			// A malformed receipt needs the same read-only check as a lost reply.
			const unknown = result.results?.some(r => r.state === "unknown");
			if (!unknown) mark(undefined);
			if (result.changed) report((stopped ? "Stop confirmed. Start skipped. " : "") + changed);
			else if (result.next) nav.open(taskRoute(result.next));
			else if (result.results) {
				const outcome = result.results[0];
				if (action === "stop" && outcome?.state === "stopped") nav.confirmed(reviewed.orchestrator ? "Orchestrator stopped" : "Agent stopped");
				else if (!unknown || action === "all") display(result.results);
			} else nav.confirmed(action === "restart" ? "Agent restarted" : "Agent resumed");
		} catch (error) {
			if (!sent || refused(error)) mark(undefined);
			if (!current()) return;
			if (stopped) {
				report(sent && refused(error) ? "Stop confirmed. The host refused to start the agent." :
					sent ? "Stop confirmed. Start unconfirmed." : "Stop confirmed. Couldn’t verify the agent to start it.");
				offer(reviewed.key);
			} else if (!sent) report("Couldn’t verify the latest state. Nothing sent.");
			else if (error instanceof HostError && error.unsupported && !error.failure) report("Action unavailable. Update AO on the host.");
			else if (refused(error)) report("The host refused this action. Check the latest state.");
		} finally {
			active.current = undefined;
			wait(false);
			state.afterAttempt();
			if (!client.signal.aborted) client.invalidate();
		}
	}

	async function reconcile() {
		if (!uncertain || !ready || !client || active.current) return;
		const controller = active.current = new AbortController();
		const { signal } = controller;
		const continuity = client.continuity;
		setChecking(true);
		try {
			const { body: { session } } = await client.read("getSession", { sessionId: row.id }, signal);
			if (signal.aborted || client.signal.aborted || continuity !== client.continuity) return;
			if (!valid(session) || instance(session) !== instance(row) || session.kind !== row.kind ||
				session.projectId !== row.projectId || session.taskParentId !== row.taskParentId ||
				session.statusReadiness !== "ready" || !session.status || session.status === "no_signal") throw new Error();
			mark(undefined);
			report((member?.name ?? agentName(row)) + " · " + presentation(session).label + ". The earlier request is unconfirmed.");
		} catch {
			if (!signal.aborted && continuity === client.continuity) report("Couldn’t verify this agent.");
		} finally {
			active.current = undefined;
			setChecking(false);
		}
	}

	const orchestrator = lead.kind === "orchestrator";
	const subject = orchestrator ? projectLabel ?? title(lead) : uncertain === "all" ? title(lead) : member?.name ?? agentName(row);
	const operation = typeof uncertain === "string" && (orchestrator && uncertain === "stop" ? stopOrchestrator : labels[uncertain]);
	const guidance = checking ? "Checking…" : !client ? "Host unavailable. Reconnect to check." :
		notice || (!ready ? "Waiting for verified status." : "Check before retrying.");
	const button = (action: Action, hint?: string) => {
		if (!review || !permits(review, action)) return null;
		const Icon = actionIcon(action, review.orchestrator);
		const label = review.orchestrator && action === "stop" ? stopOrchestrator : labels[action];
		return <button className="ghost" data-lifecycle={action} disabled={!!uncertain} onClick={() => choose(action)}>
			<Icon />{label}{hint && <small>{hint}</small>}</button>;
	};
	const single = review?.exited ? "resume" : "restart";
	const scopeLabel = review?.orchestrator ? projectLabel : row.taskParentId ? title(lead) : project ? "This task" : "This chat";
	return <>
		{member && available && <>
			<button className="ghost member-actions" aria-label={"Actions for " + member.name} data-destination={instance(row)} onClick={e => {
				e.currentTarget.focus(); show(true);
			}}><MoreHorizontal /></button>
			{menu && sheetPortal(<Sheet panel="options" title={member.name} close={() => show(false)}>
				<div className="panel-list" data-lifecycle="member"><strong>{member.name}</strong>
					<button className="ghost" onClick={member.open}><MessageSquare />{row.mode === "chat" ? "Open conversation" : "Open details"}</button>
					{button(single)}{button("stop")}
				</div>
			</Sheet>)}
		</>}
		{header && <HeaderOptions more section="agents">
			{button(single, row.taskParentId ? title(row) : undefined)}
			{review?.orchestrator && button("stop")}{button("all", scopeLabel)}{button("reset")}
		</HeaderOptions>}
		<TaskFeedback>
			{pending ? <ReadState label="Waiting for the host…" /> : uncertain ?
				<RequestNotice disabled={!ready || checking} check={reconcile}>
					{operation && <>{operation} · </>}<bdi>{subject}</bdi>. {guidance}
				</RequestNotice> : notice && <div role="status">
					{notice}
					{retry && review?.key === retry && review.exited && <button className="ghost" onClick={() => choose("resume")}>Retry start</button>}
					<button className="ghost" onClick={() => { report(""); offer(undefined); }}>Dismiss</button>
				</div>}
		</TaskFeedback>
		{sheetPortal(<>
			{intent && <Confirmation {...intent} memberName={member?.name} projectLabel={projectLabel} cancel={() => {
				ask(undefined);
				if (intent.review.orchestrator && intent.action === "stop") choosePanel?.("More");
			}} apply={apply} />}
			{results && <StopResults results={results} close={() => display(undefined)}
				team={lead.kind === "worker" ? () => {
					display(undefined);
					if (nav.route.detail?.kind !== "task" || nav.route.detail.tab !== "Team")
						nav.open(taskRoute(lead, { tab: "Team" }, row.taskParentId ? row : undefined));
				} : undefined} />}
		</>)}
	</>;
}
