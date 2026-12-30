import { ExecutionFacts, Fact } from "./WorkFacts";
import { Gauge, Pause, Play, Wallet } from "lucide-react";
import { useRefreshRead } from "./Pull";
import { WorkflowSummary } from "./WorkflowSummary";
import { HeaderOptions, useChatMenu } from "./Header";
import { useEffect, useRef, useState } from "react";
import { HostError, type Budget, type GroupCost, type PairedClient, type Session } from "./client";
import { restriction } from "./conversation";
import { instance, title, useWriteState } from "./discovery";
import { readControls, stopped } from "./taskState";
import { useTaskFinish, type FinishContext } from "./TaskFinish";
import { ReadState, RequestNotice } from "./Status";
import { TaskFeedback } from "./Shell";
import { Confirmation, sheetPortal } from "./Surface";
import { QueryState } from "./TaskList";
import { refused, useTaskRead, useTaskReview } from "./taskReview";
import { useView } from "./Workspace";

const dollars = new Intl.NumberFormat("en", { style: "currency", currency: "USD", maximumFractionDigits: 3 });
const cost = (amount?: number | null) => amount == null ? "Not reported" : dollars.format(amount) + " USD";

function Spend({ value, group }: { value: Budget | GroupCost; group?: boolean }) {
	return <ExecutionFacts>
		<Fact name={group ? "Group spend" : "Task spend"} icon={Wallet}>{cost(value.reportedCostUsd)}</Fact>
		<Fact name="Cost limit" icon={Gauge}>{value.maxCostUsd == null ? "Unlimited" : cost(value.maxCostUsd)}</Fact>
	</ExecutionFacts>;
}

function GroupSpend({ name, value }: { name: string; value: GroupCost }) {
	const max = value.maxCostUsd;
	return <>
		<h3 data-anchor="group-cost">Group · {name}</h3>
		<Spend group value={value} />
		{max != null && max > 0 && value.reportedCostUsd != null &&
			<progress aria-label={name + " budget used"} value={Math.min(max, value.reportedCostUsd)} max={max} />}
		<small>{value.reportingTaskCount} of {value.taskCount} tasks reporting
			{!!value.pendingStops && " · " + value.pendingStops + " stops pending"}
			{value.resumeRequired && " · Group release required on Desktop"}</small>
		{value.reached && <strong className="attention">Cost limit reached</strong>}
	</>;
}

type Command = "hold" | "release_hold" | "resume";
const labels = { hold: "Put on hold", release_hold: "Move to active", resume: "Resume agent" };
const effects = {
	hold: "Stop the lead and task agents and block automation. Queued work keeps its lane slot. Other teams keep running.",
	release_hold: "Remove the hold without starting the team. Resume is a separate action.",
	resume: "Start the lead again. The host may restore the conversation, replay the saved prompt or start fresh.",
};

export function TaskControls({ client, lead, stale, details = true, finish }: {
	finish?: FinishContext; details?: boolean; client?: PairedClient; lead: Session; stale: boolean;
}) {
	const project = lead.projectId ?? "";
	const { moreOpen } = useChatMenu();
	const [confirm, ask] = useState<{ key: string; client: PairedClient }>();
	const [unsupported, disable] = useState<{ client: PairedClient; action: Command }>();
	const [pending, setPending] = useState(false);
	const [error, fail] = useState("");
	const [checking, setChecking] = useState(false);
	const [uncertain, setUncertain] = useView<Command | boolean>({ project, instance: instance(lead), form: "task-controls" }, "uncertain", false);
	const [reviewing, review] = useState(false);
	const api = reviewing || details || moreOpen || confirm || pending || uncertain || error ? client : undefined;
	const state = useTaskRead(api, project, instance(lead), (api, signal) => readControls(api, signal, lead));
	const readiness = useWriteState(client);
	const active = useRef<AbortController | undefined>(undefined);
	useEffect(() => () => active.current?.abort(), []);
	const data = state.value?.task.lifecycle === lead.taskLifecycle ? state.value : undefined;
	const action = data?.action;
	const refreshing = data?.task.operation || data?.budget.stopPending || data?.lead.taskOperationId;
	// Checking an unsettled shutdown must leave the receipt available.
	useEffect(() => {
		if (checking && state.verified) {
			setChecking(false);
			if (data && !refreshing) setUncertain(undefined);
		}
	}, [checking, state.verified, data, refreshing]);
	useRefreshRead(() => details && !pending && state.refreshIfIdle());
	useEffect(() => {
		if (!api || state.loading || state.error) return;
		const timer = setTimeout(state.refresh, refreshing ? 3000 : 15000);
		return () => clearTimeout(timer);
	}, [api, state.loading, state.error, state.synced, refreshing]);
	const eligible = readiness === "ready" && state.verified && !stale && !!action &&
		!(unsupported?.client === client && unsupported?.action === action);
	const ending = useTaskFinish({ client, lead, context: finish, data, review,
		ready: readiness === "ready" && state.verified && !stale && !pending && !uncertain,
		refresh: state.afterAttempt });
	const label = action ? labels[action] : "";
	const enabled = eligible && !pending && !uncertain && !ending.busy;
	const check = useTaskReview(client, project, eligible ? data.key : undefined);
	useEffect(() => {
		if (!confirm) return;
		if (!eligible || confirm.client !== client || confirm.key !== data.key) {
			ask(undefined);
			fail("Task state, access or limits changed. Check the latest task state.");
		}
	}, [eligible, client, data?.key, confirm]);
	async function apply() {
		if (!client || !action || !enabled || confirm?.client !== client || confirm.key !== data.key || active.current) return;
		const controller = new AbortController();
		active.current = controller;
		ending.clearPartial();
		setPending(true);
		ask(undefined);
		fail("");
		const sessionId = lead.id;
		const requestId = crypto.randomUUID();
		const continuity = client.continuity;
		let sent = false;
		const dispatched = () => { sent = true; setUncertain(action); };
		try {
			await check(controller.signal, [sessionId], async guard => {
				const fresh = await readControls(client, controller.signal, lead);
				if (fresh.key !== confirm.key) {
					const fact = fresh.task.epoch !== data.task.epoch ? "cycle" :
						fresh.budgetKey !== data.budgetKey ? "budget" : "revision or permissions";
					fail("Task " + fact + " changed. Nothing sent. Check the latest task state.");
					return;
				}
				if (action === "resume") {
					const { body } = await client.write("resumeAgent", { sessionId, expectedOpenRevision: data.task.revision },
						guard, controller.signal, dispatched);
					if (!body.ok || body.sessionId !== sessionId) throw new Error();
				} else {
					const { body } = await client.write("applyTaskCommand", { sessionId, command: action,
						expectedRevision: data.task.revision, requestId }, guard, controller.signal, dispatched);
					const task = body.task;
					if (task.taskId !== sessionId || task.epoch !== data.task.epoch || task.operation ||
						!Number.isSafeInteger(task.revision) || task.revision <= data.task.revision ||
						task.lifecycle !== (action === "hold" ? "on_hold" : "open")) throw new Error();
				}
				setUncertain(undefined);
				if (!controller.signal.aborted && client.writable && client.continuity === continuity) finish?.nav.confirmed(
					action === "resume" ? "Agent resumed" : action === "hold" ? "Task on hold" : "Hold released");
			});
		} catch (e) {
			if (e instanceof HostError && e.unsupported && !e.failure) {
				disable({ client, action });
				setUncertain(undefined);
				fail(label + " unavailable. Update AO on the host.");
			} else if (!sent) fail("Couldn’t verify the latest task state. Nothing sent. Check task state again.");
			else if (refused(e)) {
				setUncertain(undefined);
				fail("Host refused this action. Check the latest task state. " + (e.body?.code ?? ""));
			}
		} finally {
			active.current = undefined;
			setPending(false);
			state.afterAttempt();
			if (!client.signal.aborted) client.invalidate();
		}
	}
	const group = data?.group;
	return <>
		<HeaderOptions more>
			{action && !(action === "resume" && (lead.agentRevision || data.lead.agentRevision)) && <button className="ghost" disabled={!enabled} onClick={() => client && ask({ key: data.key, client })}>
				{action === "hold" ? <Pause /> : <Play />}{label}</button>}
			{ending.actions}
			{!details && !uncertain && state.error && <button className="ghost" onClick={state.refreshIfIdle}>Retry task state
				{state.error.unsupported && <small>Update AO on the host.</small>}</button>}
		</HeaderOptions>
		{ending.feedback}
		{details && !uncertain && <QueryState query={state} name="task controls and budget" />}
		{details && data && <>
			{data.lead.interactionState === "queue_hold" && <small>Release the stop in the work queue.</small>}
			{data.task.waitReason && <WorkflowSummary task={data.task} showLifecycle={false} />}
			<h3 data-anchor="usage">Usage and limits</h3>
			<Spend value={data.budget} />
			{group && <GroupSpend {...group} />}
			{refreshing && <p role="status">Shutdown or task change in progress · {data.task.operation?.phase.replaceAll("_", " ")}
				{" "}Wait for the host to confirm.</p>}
			{(stopped(data.budget) || data.lead.taskCostLimitReached || group?.value.reached || group?.value.resumeRequired) && <p>
				{data.budget.groupReached || data.budget.groupResumeRequired || group?.value.reached || group?.value.resumeRequired ? "Group budget stop" : "Task budget stop"} · Review limits on Desktop.
			</p>}
			{restriction(data.lead) && !refreshing && !action && <p>{restriction(data.lead)}</p>}
			{action === "release_hold" && <p>Releasing a hold does not resume the agent.</p>}
		</>}
		<TaskFeedback>
			{pending && <ReadState label="Waiting for the host…" />}
			{uncertain && !pending && <RequestNotice disabled={!client || !!state.loading && !state.verified}
				check={() => { state.afterAttempt(); setChecking(true); }}>
				{typeof uncertain === "string" ? labels[uncertain] : title(lead)}. {!client ? "Host unavailable. Reconnect to check." :
					state.error ? "Couldn’t verify task state." : "Check before trying again."}
			</RequestNotice>}
			{error && <p role="alert">{error}</p>}
			{!uncertain && (details && state.error || error) && <button className="secondary" disabled={!client || pending}
				onClick={state.refreshIfIdle}>Retry task state</button>}
		</TaskFeedback>
		{data && confirm && confirm.client === client && action && confirm.key === data.key && sheetPortal(
			<Confirmation disabled={!enabled} title={label + "?"} confirmLabel={label} cancel={() => ask(undefined)} confirm={apply}>
				{title(lead)} · {lead.id}. {effects[action]}
			</Confirmation>)}
	</>;
}
