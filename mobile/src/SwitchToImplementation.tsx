import { ArrowRightLeft } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { planningLead, switchWait } from "../../packages/product-ui/src/task-automation";
import { HostError, type PairedClient, type Session, type Workflow } from "./client";
import { archived, instance, title, useWriteState } from "./discovery";
import { checkedWorkflow, teamKey, workflow } from "./planning";
import type { Host } from "./hosts";
import { Sheet } from "./Surface";
import { readState, stopped } from "./TaskControls";
import { refused, useTaskRead, useTaskReview } from "./taskReview";

const queueReason = "Queue tasks keep their original workflow.";
const costReason = "Check the task and group cost limits before switching.";
const changed = "The task changed. Check the latest details before switching.";
const unsupported = "Update AO on the host to switch tasks.";
const label = "Switch to Implementation";

export function switchBlock(lead: Session, agents: Session[], queued = false) {
	if (lead.queueOwned || queued) return queueReason;
	for (const row of [lead, ...agents]) {
		const wait = switchWait(row);
		if (wait) return wait;
		if (row.taskAgentLocked) return "Wait for the agent lock to clear.";
		if (row.taskAgentStopPending) return "Wait for the agent to stop.";
		if (row.activity?.state && !["idle", "waiting_input", "exited"].includes(row.activity.state))
			return "Wait for the host to confirm agent activity.";
	}
	return undefined;
}

function failure(error: unknown, sent: boolean) {
	if (refused(error)) {
		const code = error.body?.code;
		if (error.unsupported || code === "TASK_WORKFLOW_UNAVAILABLE") return unsupported;
		if (code === "WORK_QUEUE_CONFLICT") return queueReason;
		if (code === "TASK_UNSETTLED") return "Wait for all agents to be idle and pending work to finish.";
		if (code === "TASK_GROUP_BUDGET" || code === "TASK_COST_LIMIT_REACHED") return costReason;
		if (error.status === 403) return "Access denied. Check this pairing on the host.";
		return changed;
	}
	return sent ? "Switch unconfirmed. Check the current task before making another choice." :
		"Couldn’t verify the task and team. Nothing sent.";
}

interface SwitchIntent {
	client: PairedClient;
	name: string;
	reply?: HTMLTextAreaElement;
}

interface SwitchTarget {
	host: Host;
	client?: PairedClient;
	row?: Session;
	agents: Session[];
	unavailable?: boolean;
	queued: boolean;
	readPlans: boolean;
	taskRead: Pick<ReturnType<typeof useTaskRead>, "verified" | "loading" | "error" | "afterAttempt">;
	reply?: HTMLTextAreaElement;
}

export function useImplementationSwitch({ host, client, row, agents, unavailable, queued, readPlans, taskRead, reply }: SwitchTarget) {
	const { verified, loading, error: readError, afterAttempt: refresh } = taskRead;
	const [intent, show] = useState<SwitchIntent>();
	const [pending, setPending] = useState(false);
	const [missing, disable] = useState<PairedClient>();
	const [error, report] = useState("");
	const [receipt, save] = useState<Workflow>();
	const active = useRef<AbortController | null>(null);
	const finished = !!error || !!receipt;
	const switched = !!intent && row?.taskType === "implementation" && !pending;
	// Both entry points and Results observe the same workflow. A change of
	// type retires the previous epoch and any in-flight delivery reads.
	const plans = useTaskRead(row && (readPlans || switched || finished) ? client : undefined, row?.projectId ?? "",
		JSON.stringify([row?.id, row?.createdAt, row?.taskType]), (api, signal) => workflow(api, row!, signal));
	const task = readPlans && plans.value;
	const ready = useWriteState(client) === "ready" && verified;
	const visible = client && client.scope.handle === host.handle && row && planningLead(row) && !archived(row) && !(task && (task.operation || task.lifecycle !== "open"));
	const reason = !visible ? changed : missing === client ? unsupported : switchBlock(row, agents, queued) ||
		(unavailable ? "Check Team. Agent status is unavailable." : !ready ? "Waiting for verified task access." : undefined);
	const team = visible && teamKey(row, agents);
	const eligible = visible && !reason && team && intent?.client === client && intent.name === title(row);
	const check = useTaskReview(client, row?.projectId ?? "", eligible ? JSON.stringify([instance(row), team]) : undefined);
	useEffect(() => () => active.current?.abort(), []);
	function close() {
		show(undefined);
		report("");
		save(undefined);
	}
	useEffect(() => {
		if (intent && intent.client !== client && !pending && !error && !receipt) close();
	}, [client, intent, pending, error, receipt]);

	async function submit() {
		if (!eligible || !client || !row || active.current || error || receipt) return;
		const controller = new AbortController();
		active.current = controller;
		const { signal } = controller;
		setPending(true);
		let sent = false;
		try {
			await check(signal, [row.id, ...agents.map(a => a.id)], async guard => {
				const sessionId = row.id;
				const [state, roster] = await Promise.all([readState(client, signal, row),
					client.read("listTaskAgents", { sessionId }, signal)]);
				const { lead, task, budget } = state;
				if (!planningLead(lead) || archived(lead) || task.operation || title(lead) !== intent.name ||
					!Array.isArray(roster.body.agents)) return report(changed);
				const members = roster.body.agents;
				const block = stopped(budget) ? costReason : switchBlock(lead, members);
				if (block || teamKey(lead, members) !== team) return report(block || "Team changed. Check the task agents.");
				const { body } = await client.write("switchToImplementation", { sessionId, expectedRevision: task.revision },
					guard, signal, () => { sent = true; });
				if (body.task?.taskId !== sessionId || body.task.epoch !== task.epoch + 1 ||
					!Number.isSafeInteger(body.task.revision) || body.task.revision <= task.revision ||
					body.task.outputReady !== false) throw new HostError("switchToImplementation");
				save(checkedWorkflow(body.task, sessionId));
			});
		} catch (e) {
			if (refused(e) && e.unsupported && e.operation === "switchToImplementation") disable(client);
			report(failure(e, sent));
		} finally {
			active.current = null;
			setPending(false);
			if (!signal.aborted) {
				plans.afterAttempt();
				refresh();
				if (!client.signal.aborted) client.invalidate();
			}
		}
	}

	const action = visible && <button className="ghost task-settings" aria-label={label} aria-description={reason} disabled={!!reason || pending || !!receipt}
		onClick={() => show({ client, name: title(row), reply })}><ArrowRightLeft /><span>{label}{reason && <small>{reason}</small>}</span></button>;
	const sheet = intent && row && !switched && <Sheet title={receipt ? "Switched to Implementation" : "Switch to Implementation?"} small close={close}
		returnFocus={intent.reply} dismissDisabled={pending} actions={<>
			<button className="secondary" disabled={pending} onClick={close}>{finished ? "Close" : "Cancel"}</button>
			{finished ? <button disabled={!client || loading} onClick={() => { plans.refresh(); refresh(); client?.invalidate(); }}>{receipt ? "Check task receipt" : "Check task"}</button> :
				<button className="implement" disabled={!eligible || pending} onClick={submit}>{label}</button>}
		</>}>
		<div className="task-settings"><strong>{intent.name}</strong><small>Lead · {row.id} · {host.label}</small></div>
		{receipt ? <>
			<p role="status">The host confirmed the switch. No work started.</p>
			{loading ? <p role="status">Refreshing task details…</p> :
				(readError || !client) && <p role="alert">Couldn’t refresh task details. Check again to see task settings.</p>}
		</> : <>
			<p>This change is permanent. Your conversation, workspace and plan history stay here.</p>
			<p>PR reviews become available. Automatic actions stay off and no work starts.</p>
			{pending && <p role="status">Checking the task…</p>}
			{!pending && !eligible && !error && <p role="status">{reason || changed}</p>}
			{error && <p role="alert">{error}</p>}
			{error && verified && row.taskType === "planning" && <small role="status">Current task type · Planning</small>}
		</>}
	</Sheet>;
	return { action, sheet, switched, receipt, close, intent, plans: { ...plans, value: plans.value ?? receipt } };
}
