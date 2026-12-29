import { Archive, CircleCheck } from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { HostError, StaleWrite, type PairedClient, type Session } from "./client";
import { archived, instance, taskRoute, title } from "./discovery";
import { finishBlock, finishKey, inspectFinish, type Controls, type Finish } from "./finishReview";
import { ready as delivered } from "./planning";
import type { Summary } from "./queue";
import { TaskFeedback, type Navigation } from "./Shell";
import { Sheet, sheetPortal } from "./Surface";
import { refused, useTaskRead, useTaskReview } from "./taskReview";
import { readLifecycle } from "./taskState";
import { useCommitView, useTaskDraft, useView } from "./Workspace";

const copy = {
	complete: ["Mark task complete?", "Accept this work, stop the team and move the task to Completed. You can still read the conversation and results.", "Mark complete"],
	archive: ["Archive completed task?", "Remove this task from Completed. Its history and artifacts stay in the archive.", "Archive task"],
	stop: ["Stop and archive task?", "This stops any running agents and archives the task without marking it complete. History and artifacts are kept.", "Stop and archive"],
};
const changed = "Task revision, team or limits changed. Reopen More to review the latest state.";
const unsupported = "This action is unavailable. Update AO on the host or use Desktop.";

export interface FinishContext {
	agents: Session[];
	unavailable: boolean;
	related?: Summary;
	nav: Navigation;
	results: boolean;
	refresh: () => void;
}
interface Intent {
	client: PairedClient;
	continuity: number;
	action: Finish;
	name: string;
	base: string;
	key?: string;
	id: string;
}
interface Receipt { action: Finish; epoch: number; revision: number; requestId: string }

function problem(error: unknown, sent: boolean, action: Finish) {
	if (error instanceof StaleWrite) return changed;
	if (error instanceof HostError) {
		if (error.unsupported && !error.failure || ["COMPLETED_ARCHIVE_UNSUPPORTED", "TASK_WORKFLOW_UNAVAILABLE"].includes(error.body?.code ?? "")) return unsupported;
		if (error.body?.code === "TASK_CHANGED" || error.body?.code === "TASK_NOT_SAFELY_COMPLETED")
			return "Task changed or reopened. Review the task and team before trying again.";
		if (error.status === 403) return "Access denied. Check this pairing on the host.";
		if (error.body?.code === "TASK_UNSETTLED") return "Wait for all agents and open requests to settle. Check Team and Run.";
	}
	if (!sent) return "Couldn’t verify the task or save the request. Nothing sent. Reconnect and review More.";
	return action === "complete" ? "Completion refused. Review the latest task state and pending work in Team and Run." :
		"Archive refused. Check the current task state and any running agents on Desktop.";
}

export function useTaskFinish({ client, lead, data, context, ready, review, refresh }: {
	client?: PairedClient; lead: Session; data?: Controls; context?: FinishContext; ready: boolean;
	review: (open: boolean) => void; refresh: () => void;
}) {
	const project = lead.projectId ?? "";
	const scope = { project, instance: instance(lead), form: "task-finish" };
	const [receipt, save] = useView<Receipt | undefined>(scope, "receipt", undefined);
	const commit = useCommitView<Receipt>(scope, "receipt");
	const [sheet, setSheet] = useState<Intent>();
	const [submitted, setSubmitted] = useState<Intent>();
	const intent = submitted ?? sheet;
	const pending = !!submitted;
	const [error, report] = useState("");
	const [missing, disable] = useState<{ client: PairedClient; action: Finish }>();
	const active = useRef<AbortController | undefined>(undefined);
	// Only the originating visit may navigate on settlement. Its callback also
	// checks that the history has not changed since dispatch.
	const origin = useRef<{ id: string; finished: Navigation["finished"] } | undefined>(undefined);
	useLayoutEffect(() => () => active.current?.abort(), []);
	const agents = context?.agents ?? [];
	const draft = useTaskDraft(project, [scope.instance, ...agents.map(instance)]);
	const base = data && context && finishKey(data, agents);
	const available = !!context && !context.unavailable && ready && !!client && !!data &&
		lead.taskLifecycle === data.task.lifecycle && lead.taskType === data.lead.taskType && title(lead) === title(data.lead);
	const check = useTaskRead(intent ? client : undefined, project, intent?.id ?? "",
		(api, signal) => inspectFinish(api, signal, lead, intent!.action));
	const verified = check.verified ? check.value : undefined;
	const mismatch = intent && (!available || intent.client !== client || intent.continuity !== client.continuity ||
		intent.base !== base || verified && (verified.base !== base || intent.key && intent.key !== verified.key));
	const key = intent && !mismatch && verified && verified.key === intent.key ? intent.key : undefined;
	const guardReview = useTaskReview(client, project, key);
	function close() {
		setSheet(undefined);
		if (!active.current) review(false);
	}
	useLayoutEffect(() => {
		if (!intent || pending) return;
		if (mismatch || check.error) {
			close();
			report(intent.action === "archive" && lead.taskLifecycle === "open" ?
				"Task reopened. Nothing archived. Review the active task." :
				verified?.block ?? (check.error ? problem(check.error, false, intent.action) : changed));
		} else if (verified?.key && !intent.key) setSheet({ ...intent, key: verified.key });
	}, [mismatch, check.error, verified, pending, intent]);

	// Only a read started after the attempt can settle it. A missing task,
	// successful cleanup or matching ID on another pairing is not a receipt.
	const result = useTaskRead(!pending && receipt ? client : undefined, project, receipt?.requestId ?? "",
		(api, signal) => readLifecycle(api, signal, lead));
	const current = result.verified ? result.value?.task : undefined;
	const settled = current && !current.operation && !result.value?.lead.taskOperationId;
	useEffect(() => {
		if (!settled || !receipt || !current) return;
		const same = current.epoch === receipt.epoch;
		const archive = receipt.action !== "complete";
		if (same && current.lifecycle === (archive ? "archived" : "completed")) {
			save(undefined);
			if (origin.current?.id === receipt.requestId) origin.current.finished(scope.instance, archive);
		} else if (!same || current.revision !== receipt.revision) {
			save(undefined);
			report(changed);
		}
	}, [current, receipt, settled]);
	const busy = pending || !!receipt && !settled;
	function open(action: Finish) {
		if (!available || busy || !base || active.current) return;
		report("");
		review(true);
		setSheet({ client, continuity: client.continuity, action, base, name: title(lead), id: crypto.randomUUID() });
	}

	async function submit() {
		if (!intent || !key || !client || !data || !context || busy || active.current) return;
		const { action } = intent;
		const { epoch, revision } = data.task;
		const sessionId = lead.id;
		const retry = receipt?.action === action && receipt.epoch === epoch && receipt.revision === revision;
		const attempt = { action, epoch, revision, requestId: retry ? receipt.requestId : crypto.randomUUID() };
		const controller = active.current = new AbortController();
		const { signal } = controller;
		let sent = false;
		const dispatched = () => {
			sent = true;
			origin.current = { id: attempt.requestId, finished: context.nav.finished };
		};
		setSubmitted(intent);
		report("");
		try {
			await commit(attempt, signal);
			await guardReview(signal, undefined, async guard => {
				const fresh = await inspectFinish(client, signal, lead, action);
				if (fresh.key !== key) { report(fresh.block || changed); return; }
				if (action === "complete") {
					const { body } = await client.write("applyTaskCommand", { sessionId, command: "complete", reason: "accepted",
						expectedRevision: revision, requestId: attempt.requestId }, guard, signal, dispatched);
					if (body.task?.taskId !== sessionId || body.task.epoch !== epoch || body.task.lifecycle !== "completed" ||
						body.task.completionReason !== "accepted") throw new Error();
				} else {
					const { body } = action === "archive" ?
						await client.write("archiveCompletedSession", { sessionId, projectId: project }, guard, signal, dispatched) :
						await client.write("killSession", { sessionId }, guard, signal, dispatched);
					if (body.ok !== true || body.sessionId !== sessionId) throw new Error();
				}
			});
		} catch (e) {
			if (!sent || refused(e)) {
				if (sent) save(undefined);
				const reason = problem(e, sent, action);
				if (reason === unsupported && sent) disable({ client, action });
				report(reason);
			}
		} finally {
			if (!sent) save(receipt);
			active.current = undefined;
			close();
			setSubmitted(undefined);
			result.afterAttempt();
			refresh();
			context.refresh();
			if (!client.signal.aborted) client.invalidate();
		}
	}
	const lifecycle = lead.taskLifecycle;
	const visible = context && !archived(lead) && project !== "__standalone__" &&
		(lifecycle === "open" || lifecycle === "on_hold" || lifecycle === "completed");
	function option(action: Finish) {
		const complete = action === "complete";
		const reason = !client ? "Reconnect to verify this task." : missing?.client === client && missing?.action === action ? unsupported :
			context?.unavailable ? "Refresh Team to verify every task agent." :
			data && finishBlock(action, data, agents, context?.related);
		return <button className="ghost" disabled={!available || busy || !!reason} onClick={() => open(action)}>
			{complete ? <CircleCheck /> : <Archive />}<span>{complete ? "Mark complete" : "Archive task"}
				{reason && <small>{reason}</small>}</span></button>;
	}
	const actions = visible && <>
		{lifecycle === "open" && (lead.taskType === "planning" ?
			!context.results && data && delivered(data.task) && <button className="ghost" disabled={!available || busy}
				onClick={() => context.nav.open(taskRoute(lead, { tab: "Results" }))}><CircleCheck />Review in Results</button> :
			option("complete"))}
		{option(lifecycle === "completed" ? "archive" : "stop")}
	</>;
	const feedback = <>
		<TaskFeedback>
			{pending ? <p role="status">Checking the task and waiting for the host…</p> : receipt && <>
				<p role="alert">{current?.operation ? "Task operation in progress. Check Details or recover on Desktop." :
					"Request unconfirmed. Check the latest state before acting again."}</p>
				<button className="secondary" disabled={!client || result.loading} onClick={result.afterAttempt}>Check task state</button>
			</>}
			{error && <p role="alert">{error} <button className="ghost" onClick={() => report("")}>Dismiss</button></p>}
		</TaskFeedback>
		{sheet && sheetPortal(<Sheet small title={copy[sheet.action][0]} close={close} actions={<>
			<button className="secondary" onClick={close}>{pending ? "Close" : "Cancel"}</button>
			<button className={sheet.action === "stop" ? "stop-task" : undefined} disabled={!key || busy} onClick={submit}>
				{sheet.action === "complete" ? <CircleCheck /> : <Archive />}{copy[sheet.action][2]}</button>
		</>}>
			<section className="finish-task">
				<strong>{sheet.name}</strong>
				<p>{copy[sheet.action][1]}</p>
				{draft && <p>Unsent replies stay on this phone. Open Tasks → {sheet.action === "complete" ? "Completed" : "Archived"} → Chat to view the phone copy.</p>}
				{pending ? <p role="status">Waiting for the host. Closing won’t withdraw the request.</p> :
					!key && <p role="status">Checking task state…</p>}
			</section>
		</Sheet>)}
	</>;
	return { actions, feedback, busy };
}
