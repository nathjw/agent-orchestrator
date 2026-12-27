import { useEffect, useRef, useState } from "react";
import { HostError, type PairedClient, type Session, type Workflow } from "./client";
import type { Host } from "./hosts";
import { instance, title, useWriteState } from "./discovery";
import { acceptanceBlock, current, impact, inspectResults, readRun, references, reviewKey, runBlocked, verifyFiles, type EvidenceCheck } from "./planning";
import { readQueue } from "./queue";
import { Sheet } from "./Surface";
import { readState, stopped } from "./TaskControls";
import { useQueue } from "./useQueue";
import { useCommitView, useView } from "./Workspace";

interface Receipt { requestId: string; revision: number; epoch: number }

export function AcceptPlanning({ teamBlocked, host, lead, task, checks, client, stale, refresh }: {
	teamBlocked?: boolean; host: Host; lead: Session; task: Workflow; checks: EvidenceCheck[]; client?: PairedClient; stale: boolean; refresh: () => void;
}) {
	const queue = useQueue();
	const project = lead.projectId ?? "";
	const scope = { project, instance: instance(lead), form: "planning" };
	const [receipt, save] = useView<Receipt | undefined>(scope, "receipt", undefined);
	const commit = useCommitView<Receipt>(scope, "receipt");
	const retry = receipt?.epoch === task.epoch && receipt.revision === task.revision ? receipt : undefined;
	const [confirmation, show] = useState<{ client: PairedClient; key: string }>();
	const [pending, setPending] = useState(false);
	const [error, report] = useState("");
	const [unsupported, disable] = useState<PairedClient>();
	const active = useRef<AbortController | null>(null);
	useEffect(() => () => active.current?.abort(), []);
	const view = queue?.view;
	const block = client && client === unsupported ? "Acceptance unavailable on this host." : acceptanceBlock(lead, task, view);
	const key = reviewKey(lead, task, view, checks);
	const effect = impact(task, view);
	const enabled = useWriteState(client) === "ready" && !pending && !stale && !block && !teamBlocked &&
		(!project || queue?.ready) && checks.length === current(task).flatMap(references).length && !checks.some(c => c.error);
	const changed = confirmation && (confirmation.key !== key || confirmation.client !== client);
	useEffect(() => { if (changed || block || teamBlocked) show(undefined); }, [changed, block, teamBlocked]);
	async function submit() {
		if (!enabled || !client || !confirmation || changed || active.current) return;
		const controller = new AbortController();
		const { signal } = controller;
		active.current = controller;
		setPending(true);
		report("");
		let sent = false;
		try {
			const problem = await verifyFiles(client, checks, signal);
			if (problem) { report(problem); return; }
			const version = client.version;
			const [fresh, state, roster, run] = await Promise.all([
				project ? readQueue(client, project, signal) : undefined, readState(client, signal, lead),
				client.read("listTaskAgents", { sessionId: lead.id }, signal),
				task.workflowRun ? readRun(client, task, signal) : undefined,
			]);
			if (run && runBlocked(run) || stopped(state.budget) || roster.body.agents.some(a => a.taskAgentLocked || a.taskAgentStopPending) ||
				acceptanceBlock(state.lead, state.task, fresh) || state.task.revision !== task.revision ||
				state.task.epoch !== task.epoch) throw new HostError("getTaskWorkflow", 409);
			const verified = await inspectResults(client, state.lead, current(state.task), fresh, signal);
			const missing = verified.find(c => c.error);
			if (missing) { report(missing.error!); return; }
			if (key !== reviewKey(state.lead, state.task, fresh, verified) || !client.writable || version !== client.version)
				throw new HostError("getTaskWorkflow", 409);
			const attempt = retry ?? { epoch: task.epoch, revision: task.revision, requestId: crypto.randomUUID() };
			if (!retry) await commit(attempt, signal);
			sent = true;
			const { body } = await client.write("applyTaskCommand", { sessionId: lead.id, command: "complete", reason: "accepted",
				expectedRevision: task.revision, requestId: attempt.requestId }, version, signal);
			if (body.task?.taskId !== lead.id || body.task.epoch !== task.epoch || body.task.completionReason !== "accepted" ||
				body.task.lifecycle !== "completed") throw new Error();
			// A newer epoch may already exist. Never install the command reply.
			save(undefined);
		} catch (e) {
			if (signal.aborted) return;
			// The client can also reject a stale write before dispatch while saving its ID.
			if (sent && !retry && e instanceof HostError && e.failure === "STALE") save(undefined);
			if (e instanceof HostError && e.unsupported) {
				disable(client);
				report("Update the host or review on Desktop.");
			} else if (e instanceof HostError && (e.status === 409 || e.failure === "STALE"))
				report("The task, evidence or queue changed. Review the refreshed result and any holds.");
			else if (!sent) report("Couldn’t verify this delivery or save its request ID. No acceptance sent.");
			else report("Acceptance unconfirmed. Checking the latest task state.");
		} finally {
			show(undefined);
			active.current = null;
			setPending(false);
			if (!client.signal.aborted) { client.invalidate(); refresh(); }
		}
	}
	return <>
		{pending && <p role="status">Checking evidence and waiting for the host…</p>}
		{error && <p role="alert">{error}</p>}
		{retry && !pending && <p role="status">An earlier request may have arrived. Check the current result before retrying.</p>}
		{block ? <p>{block}</p> : <button disabled={!enabled} onClick={() => client && show({ client, key })}>
			{retry ? "Review acceptance again" : "Review acceptance"}</button>}
		{confirmation && <Sheet small title="Accept this Planning result?" close={() => show(undefined)} actions={<>
			<button className="secondary" onClick={() => show(undefined)}>{pending ? "Close" : "Cancel"}</button>
			<button disabled={!enabled || changed} onClick={submit}>{pending ? "Checking…" : "Accept result"}</button>
		</>}>
			{pending ? <p role="status">Checking evidence and waiting for the host. Closing won’t withdraw your request.</p> :
				changed ? <p role="alert">The reviewed delivery or queue changed. Close and review the latest result.</p> : <section className="acceptance">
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
		</Sheet>}
	</>;
}
