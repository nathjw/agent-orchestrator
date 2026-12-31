import { CircleAlert, CircleCheck } from "lucide-react";
import { HeaderOptions } from "./Header";
import { useEffect, useRef, useState } from "react";
import { HostError, type PairedClient, type Session, type Workflow } from "./client";
import type { Host } from "./hosts";
import { instance, title, useLive, useWriteState } from "./discovery";
import { acceptanceBlock, current, impact, inspectResults, readRun, references, reviewKey, runBlocked, teamKey, verifyFiles, type EvidenceCheck } from "./planning";
import { readQueue } from "./queue";
import { chatFacts, teamBlock, teamFacts } from "./finishReview";
import { TaskFeedback } from "./Shell";
import { ReadState } from "./Status";
import { Sheet, sheetPortal } from "./Surface";
import { refused, useTaskReview } from "./taskReview";
import { limits, readBudget, readState, stopped } from "./taskState";
import { useQueue } from "./useQueue";
import { useCommitView, useView } from "./Workspace";

interface Receipt { requestId: string; revision: number; epoch: number }

export function AcceptPlanning({ agents, teamBlocked, host, lead, task, checks, client, stale, refresh }: {
	agents: Session[]; teamBlocked?: boolean; host: Host; lead: Session; task: Workflow; checks: EvidenceCheck[]; client?: PairedClient; stale: boolean; refresh: () => void;
}) {
	const queue = useQueue();
	const project = lead.projectId ?? "";
	const scope = { project, instance: instance(lead), form: "planning" };
	const [receipt, save] = useView<Receipt | undefined>(scope, "receipt", undefined);
	const commit = useCommitView<Receipt>(scope, "receipt");
	const retry = receipt?.epoch === task.epoch && receipt.revision === task.revision ? receipt : undefined;
	const [sheet, show] = useState<{ client: PairedClient; key: string; continuity: number; id: string }>();
	const [submitted, setSubmitted] = useState<typeof sheet>();
	const confirmation = submitted ?? sheet;
	const pending = !!submitted;
	const [error, report] = useState("");
	const [unsupported, disable] = useState<PairedClient>();
	const active = useRef<AbortController | null>(null);
	useEffect(() => () => active.current?.abort(), []);
	const view = queue?.view;
	const budget = useLive(client, project, scope.instance, (api, signal) => readBudget(api, signal, lead.id), { epoch: queue?.epoch });
	const team = teamKey(lead, agents) && teamFacts(lead, agents);
	const waiting = teamBlock(lead, agents);
	const block = client && client === unsupported ? "Acceptance unavailable on this host." :
		budget.error || budget.value && stopped(budget.value) ? "Check the task budget and any stops in Details." :
		acceptanceBlock(lead, task, view);
	const delivery = reviewKey(lead, task, view, checks);
	const limit = budget.value && JSON.stringify(limits(lead, budget.value));
	const key = JSON.stringify([title(lead), delivery, team, limit]);
	const effect = impact(task, view);
	const eligible = useWriteState(client) === "ready" && !stale && !block && !waiting && !teamBlocked && !!team && budget.verified &&
		(!project || queue?.ready) && checks.length === current(task).flatMap(references).length && !checks.some(c => c.error);
	const enabled = eligible && !pending;
	const chats = useLive(confirmation ? client : undefined, project, confirmation?.id ?? "",
		(api, signal) => chatFacts(api, signal, [lead, ...agents]), { watch: false });
	const changed = confirmation && (!eligible || confirmation.key !== key || confirmation.client !== client ||
		confirmation.continuity !== client?.continuity);
	const reviewed = !changed && chats.verified && chats.value?.key;
	const check = useTaskReview(client, project, reviewed ? JSON.stringify([key, reviewed]) : undefined);
	useEffect(() => {
		if (changed && !pending) {
			show(undefined);
			report("The delivery, team or release conditions changed. Review the latest result.");
		}
	}, [changed, pending]);
	async function submit() {
		if (!enabled || !client || !confirmation || !reviewed || active.current) return;
		const controller = new AbortController();
		const { signal } = controller;
		active.current = controller;
		setSubmitted(confirmation);
		report("");
		const attempt = retry ?? { epoch: task.epoch, revision: task.revision, requestId: crypto.randomUUID() };
		let saved = false;
		let sent = false;
		try {
			const problem = await verifyFiles(client, checks, signal);
			if (problem) { report(problem); return; }
			await check(signal, undefined, async guard => {
				const [fresh, state, roster, run] = await Promise.all([
					project ? readQueue(client, project, signal) : undefined, readState(client, signal, lead),
					client.read("listTaskAgents", { sessionId: lead.id }, signal),
					task.workflowRun ? readRun(client, task, signal) : undefined,
				]);
				if (stopped(state.budget) || JSON.stringify(limits(state.lead, state.budget)) !== limit) {
					report("Budget changed. Check the latest limits in Details before accepting.");
					return;
				}
				if (teamBlock(state.lead, roster.body.agents) || teamFacts(state.lead, roster.body.agents) !== team) {
					report("Team changed. Check Team and review the result again.");
					return;
				}
				if (title(state.lead) !== title(lead) || run && runBlocked(run) || acceptanceBlock(state.lead, state.task, fresh) ||
					state.task.revision !== task.revision || state.task.epoch !== task.epoch) {
					report("Task revision or workflow changed. Review the latest result and any holds.");
					return;
				}
				const latest = await chatFacts(client, signal, [state.lead, ...roster.body.agents]);
				if (latest.key !== reviewed) { report(latest.block || "Chat changed. Review the latest delivery."); return; }
				const verified = await inspectResults(client, state.lead, current(state.task), fresh, signal);
				const missing = verified.find(c => c.error);
				if (missing) { report(missing.error!); return; }
				if (delivery !== reviewKey(state.lead, state.task, fresh, verified)) {
					report("Delivery evidence or queue changed. Review the new version and release conditions.");
					return;
				}
				if (!retry && !saved) {
					await commit(attempt, signal);
					saved = true;
				}
				const { body } = await client.write("applyTaskCommand", { sessionId: lead.id, command: "complete", reason: "accepted",
					expectedRevision: task.revision, requestId: attempt.requestId }, guard, signal, () => { sent = true; });
				if (body.task?.taskId !== lead.id || body.task.epoch !== task.epoch || body.task.completionReason !== "accepted" ||
					body.task.lifecycle !== "completed") throw new Error();
				// A newer epoch may already exist. Never install the command reply.
				save(undefined);
			});
		} catch (e) {
			if (signal.aborted) return;
			if (saved && sent && refused(e)) save(receipt);
			if (e instanceof HostError && e.unsupported && !e.failure) {
				disable(client);
				report("Update the host or review on Desktop.");
			} else if (e instanceof HostError && (e.status === 409 || e.failure === "STALE"))
				report((sent ? "" : "Nothing sent. ") + "Task state changed. Review the refreshed result and any holds.");
			else if (e instanceof HostError && e.status === 403) report("Access denied. Check this pairing on the host.");
			else if (!sent) report("Couldn’t verify this delivery or save its request ID. No acceptance sent.");
			else if (refused(e)) report("The host refused acceptance. Review the latest result.");
			else report("Acceptance unconfirmed. Checking the latest task state.");
		} finally {
			if (saved && !sent) save(receipt);
			show(undefined);
			active.current = null;
			setSubmitted(undefined);
			if (!client.signal.aborted) { client.invalidate(); refresh(); budget.refresh(); }
		}
	}
	return <>
		<TaskFeedback>
			{pending && !sheet && <ReadState label="Checking evidence…" />}
			{error && <p role="alert">{error}</p>}
			{retry && !pending && <p role="status">An earlier request may have arrived. Check the current result before retrying.</p>}
		</TaskFeedback>
		{block ? <p>{block}</p> : <>
			{waiting && !teamBlocked && <p>{waiting}</p>}
			<p className="attention result-reminder"><CircleAlert />Review acceptance in the task menu.</p>
			<HeaderOptions more><button className="ghost" disabled={!enabled} onClick={() => client && show({ client, key, continuity: client.continuity, id: crypto.randomUUID() })}>
			<CircleCheck />{retry ? "Review acceptance again" : "Review acceptance"}</button></HeaderOptions>
		</>}
		{sheet && sheetPortal(<Sheet small title="Accept this Planning result?" close={() => show(undefined)} actions={<>
			<button className="secondary" onClick={() => show(undefined)}>{pending ? "Close" : "Cancel"}</button>
			<button disabled={!enabled || !reviewed} onClick={submit}>{pending ? "Checking…" : "Accept result"}</button>
		</>}>
			{pending ? <p role="status">Checking evidence and waiting for the host. Closing won’t withdraw your request.</p> :
				changed ? <p role="alert">The reviewed delivery or queue changed. Close and review the latest result.</p> : <section className="acceptance">
				{!reviewed && (chats.error || chats.value?.block ?
					<p role="status">{chats.error ? "Couldn’t verify the team. Reconnect and review Results." : chats.value?.block}</p> :
					<ReadState label="Checking chat activity…" />)}
				<strong>{title(lead)} · {lead.id}</strong>
				<small>{host.label} · {host.address} · {project}</small>
				<small>Cycle {task.epoch} · Task revision {task.revision}</small>
				<p className="task-status attention">Acceptance stops the team and completes this Planning task. It stays in Planning.</p>
				{effect ? <>
					<p>This can complete {effect.title} in {effect.lane || "Queue"} and release its queue slot. The host decides when eligible work starts.</p>
					{effect.paused && <p>This lane is paused.</p>}
					{effect.partial && <p>Only part of the queue is visible.</p>}
					{effect.waiting.map(i => <div key={i.id}>
						<strong>{i.title}</strong>
						<small>{i.reason || "May become eligible next"} · {i.lane} · {i.id}</small>
					</div>)}
				</> : <p>No active queue item is linked.</p>}
				<p>Proposals still require separate approval in Queue.</p>
				{retry && <p>An earlier request may have arrived. This retry uses the original request ID.</p>}
				{current(task).map(r => <div key={r.id}>
					<strong>{r.summary}</strong>
					<small>Delivery {r.id}</small>
					{references(r).map((ref, i) => <small key={i}>{ref.sessionId} · {ref.kind === "proposal" ?
						"Proposal · " + (view?.items.find(item => item.id === ref.reference)?.title || ref.reference) :
						ref.kind === "response" ? "Response " + ref.reference : ref.reference}
						{ref.version && " · v" + ref.version}</small>)}
				</div>)}
			</section>}
		</Sheet>)}
	</>;
}
