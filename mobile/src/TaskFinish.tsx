import { Archive, CircleAlert, CircleCheck, Play, X } from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { HostError, StaleWrite, type PairedClient, type Session } from "./client";
import { instance, taskRoute, title } from "./discovery";
import { finishBlock, finishKey, inspectFinish, lifecycleLead, returning, type Controls, type Finish, type Step } from "./finishReview";
import { ready as delivered } from "./planning";
import type { Summary } from "./queue";
import { ReadState, RequestNotice } from "./Status";
import { TaskFeedback, type Navigation } from "./Shell";
import { Sheet, sheetPortal } from "./Surface";
import { refused, useTaskRead, useTaskReview } from "./taskReview";
import { confirmed, readOutcome, transition, type Receipt } from "./lifecycle";
import { useCommitView, useTaskDraft, useView } from "./Workspace";

const taskCopy = {
	complete: ["Mark task complete?", "Accept this work, stop the team and move the task to Completed. You can still read the conversation and results.", "Mark complete"],
	archive: ["Archive completed task?", "Remove this task from Completed. Its history and artifacts stay in the archive.", "Archive task"],
	stop: ["Stop and archive task?", "This stops any running agents and archives the task without marking it complete. History and artifacts are kept.", "Stop and archive"],
};
function description(action: Finish, chat: boolean, name: string) {
	const noun = chat ? "chat" : "task";
	if (action === "restore" || action === "reopen") {
		const restore = action === "restore";
		const label = restore ? "Restore and resume" : "Resume " + noun;
		return { heading: label + "?", label, Icon: Play, body: <>
			<p>{restore ? "Restore this archived " + noun + ", then reopen it if needed and start its agent. Holds stay in place." :
				"Reopen this completed " + noun + " and start its agent."}</p><strong>{name}</strong></> };
	}
	const Icon = action === "complete" ? CircleCheck : Archive;
	if (!chat) {
		const [heading, message, label] = taskCopy[action];
		return { heading, label, Icon, body: <><strong>{name}</strong><p>{message}</p></> };
	}
	const label = action === "complete" ? "Complete chat" : action === "stop" ? "Stop and archive" : "Archive chat";
	return { heading: action === "stop" ? "Stop and archive chat?" : label + "?", label, Icon,
		body: <p>{action === "complete" ? <>Stop the team and move <strong>{name}</strong> from Active to Completed. You can still read the conversation.</> :
			action === "stop" ? <>Stop running agents for <strong>{name}</strong> and move it to Archived without marking it complete. You can still read it there.</> :
			<>Move <strong>{name}</strong> to Archived. Its saved conversation will still be available.</>}</p> };
}
const changed = "Task revision, team or limits changed. Reopen More to review the latest state.";
const resumeRefused = "Resume refused. Review the current state and any holds on Desktop.";
const unsupported = "This action is unavailable. Update AO on the host or use Desktop.";

export interface FinishContext {
	project: string;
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
	if (returning(action)) return resumeRefused;
	return action === "complete" ? "Completion refused. Review the latest task state and pending work in Team and Run." :
		"Archive refused. Check the current task state and any running agents on Desktop.";
}

export function useTaskFinish({ client, lead, data, context, ready, review, refresh }: {
	client?: PairedClient; lead: Session; data?: Controls; context?: FinishContext; ready: boolean;
	review: (open: boolean) => void; refresh: () => void;
}) {
	const project = context?.project ?? lead.projectId ?? "";
	const noun = project ? "task" : "chat";
	const scope = { project, instance: instance(lead), form: "task-finish" };
	const [saved, save] = useView<Receipt | undefined>(scope, "receipt", undefined);
	const receipt = saved?.retryOnly ? undefined : saved;
	const [checking, setChecking] = useState<Receipt>();
	const commit = useCommitView<Receipt>(scope, "receipt");
	const [sheet, setSheet] = useState<Intent>();
	const [submitted, setSubmitted] = useState<Intent>();
	const intent = submitted ?? sheet;
	const pending = !!submitted;
	const [error, report] = useState("");
	const [partial, setPartial] = useState<{ restored: boolean; message: string }>();
	const [missing, disable] = useState<{ client: PairedClient; action: Finish }>();
	const active = useRef<AbortController | undefined>(undefined);
	// Only the originating visit may navigate on settlement. Its callback also
	// checks that the history has not changed since dispatch.
	const origin = useRef<{ id: string; nav: Navigation } | undefined>(undefined);
	useLayoutEffect(() => () => active.current?.abort(), []);
	const agents = context?.agents ?? [];
	const draft = useTaskDraft(project, [scope.instance, ...agents.map(instance)]);
	const base = data && context && finishKey(data, agents);
	const available = !!context && !context.unavailable && ready && !!client && !!data &&
		lead.taskLifecycle === data.task.lifecycle && lead.taskType === data.lead.taskType && title(lead) === title(data.lead);
	const check = useTaskRead(intent && !pending ? client : undefined, project, intent?.id ?? "",
		(api, signal) => inspectFinish(api, signal, lead, intent!.action, project));
	const verified = check.verified ? check.value : undefined;
	const mismatch = intent && (!available || intent.client !== client || intent.continuity !== client.continuity ||
		intent.base !== base || verified && (verified.base !== base || intent.key && intent.key !== verified.key));
	const key = intent && !mismatch && verified && verified.key === intent.key ? intent.key : undefined;
	const guardReview = useTaskReview(client, project, submitted?.key ?? key);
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
		(api, signal) => readOutcome(api, signal, lead, receipt!));
	const current = result.verified ? result.value?.task : undefined;
	const settled = current && !current.operation && !result.value?.lead.taskOperationId;
	useEffect(() => {
		if (!settled || !receipt || !current || pending) return;
		const nav = origin.current?.id === receipt.requestId ? origin.current.nav : undefined;
		const same = current.epoch === receipt.epoch && current.revision === receipt.revision;
		if (confirmed(receipt, current, lead.id)) {
			save(undefined);
			if (!returning(receipt.action)) nav?.finished(scope.instance, receipt.action !== "complete");
			else if (result.value?.usable) nav?.resumed(taskRoute(result.value.lead));
			else {
				const state = current.lifecycle === "on_hold" ? "on hold" : current.lifecycle;
				const next = state === "on hold" ? "Review the hold in More." :
					"Check the connection, then use " + (state === "open" ? "Resume agent" : "Resume " + noun) + " in More.";
				setPartial({ restored: !!receipt.fromArchive, message: "Agent start wasn’t confirmed. This " + noun + " is " + state + ". " + next });
			}
		} else if (same && receipt.fromArchive && receipt.action === "reopen") {
			setPartial({ restored: true, message: "This " + noun + " is still completed. Check the connection, then use Resume " + noun + " in More." });
		} else if (!same) {
			save(undefined);
			report(changed);
		} else if (checking === receipt && current.lifecycle === "open" && (receipt.action === "complete" || receipt.action === "stop")) {
			// A fresh check found the original open version with no operation.
			// Retain the retry ID without blocking replies or resending anything.
			save({ ...receipt, retryOnly: true });
		}
	}, [current, receipt, settled, pending, checking]);
	const busy = pending || !!receipt && !settled;
	function open(action: Finish) {
		if (!available || busy || !base || active.current) return;
		report("");
		setPartial(undefined);
		review(true);
		setSheet({ client, continuity: client.continuity, action, base, name: title(lead), id: crypto.randomUUID() });
	}

	async function submit() {
		if (!intent || !key || !verified?.binding || !client || !data || !context || busy || active.current) return;
		const { binding } = verified;
		const controller = active.current = new AbortController();
		const { signal } = controller;
		let last: Receipt | undefined;
		let previous: Receipt | undefined;
		let sent = false;
		let step: Step = intent.action;
		let source = data.task;
		setSubmitted(intent);
		report("");
		try {
			for (;;) {
				const { epoch, revision } = source;
				const retry = saved?.action === step && saved.epoch === epoch && saved.revision === revision;
				const attempt: Receipt = { action: step, epoch, revision, fromArchive: intent.action === "restore",
					requestId: retry ? saved.requestId : crypto.randomUUID() };
				sent = false;
				await commit(attempt, signal);
				const next = await guardReview(signal, undefined, guard =>
					transition(client, signal, guard, () => {
						sent = true;
						previous = last;
						last = attempt;
						origin.current = { id: attempt.requestId, nav: context.nav };
					}, lead, project, attempt, binding, last ? undefined : key));
				if (next.block) { report(next.block); break; }
				if (!next.task || !returning(step) || next.task.lifecycle === "on_hold") break;
				// Only an acknowledged transition can authorize another step.
				// Its exact version is checked again inside the next guard.
				source = next.task;
				step = source.lifecycle === "completed" ? "reopen" : "start";
			}
		} catch (e) {
			if (!sent || refused(e)) {
				if (sent) save(previous);
				const reason = !sent && last ? "Couldn’t verify the next step. Check the latest state in More." :
					problem(e, sent, intent.action);
				if (reason === unsupported) disable({ client, action: intent.action });
				if (!previous || reason !== resumeRefused) report(reason);
			}
		} finally {
			if (!sent) save(last ?? saved);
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
	const visible = context && lifecycleLead(lead, project) && lifecycle &&
		["open", "on_hold", "completed", "archived"].includes(lifecycle);
	function option(action: Finish) {
		const complete = action === "complete";
		const resume = returning(action);
		const reason = !client ? "Reconnect to verify this task." : missing?.client === client && missing?.action === action ? unsupported :
			context?.unavailable ? "Refresh Team to verify every task agent." :
			data && finishBlock(action, data, agents, project, context?.related);
		return <button className="ghost" data-lifecycle={resume || !project ? action : undefined} disabled={!available || busy || !!reason} onClick={() => open(action)}>
			{resume ? <Play /> : complete ? <CircleCheck /> : <Archive />}
			<span>{resume ? "Resume " + noun : complete ? project ? "Mark complete" : "Complete chat" : "Archive " + noun}
				{reason && <small>{reason}</small>}</span></button>;
	}
	const actions = visible && <>
		{lifecycle === "open" && (lead.taskType === "planning" ?
			!context.results && data && delivered(data.task) && <button className="ghost" disabled={!available || busy}
				onClick={() => context.nav.open(taskRoute(lead, { tab: "Results" }))}><CircleCheck />Review in Results</button> :
			option("complete"))}
		{lifecycle === "completed" && option("reopen")}
		{option(lifecycle === "archived" ? "restore" : lifecycle === "completed" ? "archive" : "stop")}
	</>;
	const copy = sheet && description(sheet.action, !project, sheet.name);
	const compact = sheet && (!project || returning(sheet.action));
	const destructive = sheet?.action === "stop" || !project && sheet?.action === "archive";
	const request = receipt && (receipt.action === "start" ? "Resume agent" :
		description(receipt.action, !project, title(lead)).label);
	const feedback = <>
		<TaskFeedback>
			{pending ? <ReadState label={"Checking the " + noun + " and waiting for the host…"} /> : receipt && !partial &&
				<RequestNotice title={current?.operation ? "Task operation in progress" : undefined}
					disabled={!client || !!result.loading} check={() => {
						setChecking(receipt);
						result.afterAttempt();
					}}>
					{request}. {!client ? "Host unavailable. Reconnect to check." : result.error ? "Couldn’t verify the " + noun + "." :
						current?.operation ? "Check Details or recover on Desktop." : "Check before retrying."}
				</RequestNotice>}
			{partial && <div role="status" className="restored"><strong><CircleAlert />{project ? "Task" : "Chat"} {partial.restored ? "restored" : "reopened"}</strong>
				<p>{partial.message}</p><button className="ghost" onClick={() => setPartial(undefined)}>Dismiss</button></div>}
			{error && <p role="alert">{error} <button className="ghost" onClick={() => report("")}>Dismiss</button></p>}
		</TaskFeedback>
		{sheet && copy && sheetPortal(<Sheet small title={copy.heading} icon={compact ? <copy.Icon /> : undefined} close={close} actions={<>
			<button className={compact ? "ghost" : "secondary"} onClick={close}>{compact && <X />}{pending ? "Close" : "Cancel"}</button>
			<button className={destructive ? "stop-task" : undefined} disabled={!key || busy} onClick={submit}>
				{!compact && <copy.Icon />}{copy.label}</button>
		</>}>
			<section className={compact ? "finish-task lifecycle" : "finish-task"}>
				{copy.body}
				{draft && <p>Unsent replies stay on this phone.{!returning(sheet.action) &&
					<> Open {project ? "Tasks" : "General Chat"} → {sheet.action === "complete" ? "Completed" : "Archived"} → Chat to view the phone copy.</>}</p>}
				{pending ? <p role="status">Waiting for the host. Closing won’t withdraw the request.</p> :
					!key && <ReadState label="Checking task state…" />}
			</section>
		</Sheet>)}
	</>;
	return { actions, feedback, busy, clearPartial: () => setPartial(undefined) };
}
