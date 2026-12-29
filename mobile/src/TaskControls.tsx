import { Pause, Play } from "lucide-react";
import { useRefreshRead } from "./Pull";
import { WorkflowSummary } from "./WorkflowSummary";
import { destination, entryKey, type Entry } from "./inboxModel";
import { HeaderOptions, ScreenHeader, useChatMenu } from "./Header";
import { useEffect, useRef, useState } from "react";
import { HostError, type Budget, type GroupCost, type PairedClient, type Session, type Workflow } from "./client";
import { restriction } from "./conversation";
import { archived, instance, taskRoute, title, useLive, useWriteState, valid } from "./discovery";
import { TaskFeedback, type Navigation } from "./Shell";
import { Confirmation, sheetPortal } from "./Surface";
import { QueryState } from "./TaskList";
import { refused, useTaskRead, useTaskReview } from "./taskReview";
import { useView } from "./Workspace";

const dollars = new Intl.NumberFormat("en", { style: "currency", currency: "USD", maximumFractionDigits: 3 });
const cost = (amount?: number | null) => amount == null ? "Not reported" : dollars.format(amount);

function Spend({ name, value }: { name: string; value: Budget | GroupCost }) {
	const max = value.maxCostUsd;
	return <div className="usage-panel">
		<strong>{name}</strong>
		<span>{cost(value.reportedCostUsd)} · {max == null ? "Unlimited" : cost(max) + " limit"}</span>
		{max != null && max > 0 && value.reportedCostUsd != null &&
			<progress aria-label={name + " budget used"} value={Math.min(max, value.reportedCostUsd)} max={max} />}
		{"taskCount" in value && <small>{value.reportingTaskCount} of {value.taskCount} tasks reporting
			{!!value.pendingStops && " · " + value.pendingStops + " stops pending"}
			{value.resumeRequired && " · Group release required on Desktop"}</small>}
		{value.reached && <strong className="attention">Cost limit reached</strong>}
	</div>;
}

async function groupCosts(api: PairedClient, projectId: string, signal: AbortSignal) {
	const [costs, groups] = await Promise.all([api.read("listTaskGroupCosts", { projectId }, signal),
		api.read("listTaskGroups", { projectId }, signal)]);
	if (costs.body.projectId !== projectId || !Array.isArray(costs.body.groups)) throw new HostError("listTaskGroupCosts");
	return costs.body.groups.map(value => ({ value, name: groups.body.groups.find(g =>
		g.projectId === projectId && g.id === value.groupId)?.name ?? value.groupId }));
}

export function Usage({ project, client, nav, group, requests }: { requests?: Entry[]; group?: string; project: string; client?: PairedClient; nav: Navigation }) {
	const groups = useLive(project ? client : undefined, project, project, (api, signal) => groupCosts(api, project, signal));
	const usage = useLive(client, project, project, async (api, signal) =>
		(await api.read("getTaskUsage", { projectId: project }, signal)).body.tasks);
	const [error, report] = useState("");
	const opening = useRef<AbortController | undefined>(undefined);
	useEffect(() => () => opening.current?.abort(), []);
	async function inspect(sessionId: string, source: HTMLElement) {
		report("");
		if (!client) return;
		opening.current?.abort();
		const controller = new AbortController();
		opening.current = controller;
		try {
			const { body: { session } } = await client.read("getSession", { sessionId }, controller.signal);
			if (!valid(session) || session.id !== sessionId || session.projectId !== project || session.taskParentId) throw new Error();
			if (!controller.signal.aborted) nav.open(taskRoute(session, { tab: "Details" }), source);
		} catch { if (!controller.signal.aborted) report("Can’t open this task on the selected host."); }
	}
	const tasks = usage.value ?? [];
	const reported = tasks.flatMap(t => t.cost == null ? [] : [t.cost]);
	const partial = reported.length < tasks.length || tasks.some(t => t.costIncomplete);
	const urgent = (g: GroupCost) => !!(g.reached || g.pendingStops || g.resumeRequired);
	const visible = groups.value?.filter(g => !group || g.value.groupId === group)
		.sort((a, b) => Number(urgent(b.value)) - Number(urgent(a.value)));
	return <section className="usage">
		<ScreenHeader title="Usage &amp; limits" />
		{!group && tasks.length > 0 && <strong>Project estimate · {reported.length ?
			cost(reported.reduce((sum, amount) => sum + amount, 0)) + (partial ? "+" : "") : "Not reported"}</strong>}
		{!group && requests?.filter(e => e.project === project && e.kind === "cost").map(entry => {
			const target = destination(entry);
			return target && <button key={entryKey(entry)} className="task-row" data-anchor={entryKey(entry)}
				onClick={e => nav.open(target, e.currentTarget)}>
				<span><strong>{entry.title}</strong><small className="task-status attention">Task budget stop · {entry.task}</small></span>
			</button>;
		})}
		<QueryState query={groups} name="group costs" />
		{group && !visible?.length && groups.value && <p>Group {group} is no longer available.</p>}
		{visible?.map(g => <Spend key={g.value.groupId} {...g} />)}
		<small>Reported USD. Running calls can exceed a limit. Manage shared limits on Desktop.</small>
		<h3>Project task estimates</h3>
		<small>Includes archived agents and reviewers. + marks a partial total. Open a task for its budget.</small>
		<QueryState query={usage} name="task usage" />
		{error && <p role="alert">{error}</p>}
		{tasks.map(u => <button key={u.sessionId} data-anchor={u.sessionId} className="task-row" disabled={!client}
			onClick={e => inspect(u.sessionId, e.currentTarget)}><span>{u.sessionId} · {cost(u.cost)}{u.cost != null && u.costIncomplete && "+"}
			{u.tokens != null && <small>{u.tokens.toLocaleString()}{u.incomplete && "+"} tokens</small>}</span></button>)}
		{usage.value?.length === 0 && <p>No task usage reported.</p>}
	</section>;
}

interface State { lead: Session; task: Workflow; budget: Budget }
type Command = "hold" | "release_hold" | "resume";
const labels = { hold: "Put on hold", release_hold: "Move to active", resume: "Resume agent" };
const effects = {
	hold: "Stop the lead and task agents and block automation. Queued work keeps its lane slot. Other teams keep running.",
	release_hold: "Remove the hold without starting the team. Resume is a separate action.",
	resume: "Start the lead again. The host may restore the conversation, replay the saved prompt or start fresh.",
};
export async function readBudget(api: PairedClient, signal: AbortSignal, sessionId: string) {
	const { body } = await api.read("getTaskCostLimit", { sessionId }, signal);
	// The Android bridge omits null map entries when re-encoding a response.
	const maxCostUsd = body.maxCostUsd ?? null;
	if (body.taskId !== sessionId || !Number.isSafeInteger(body.revision) || body.revision < 0 ||
		maxCostUsd !== null && (!Number.isSafeInteger(maxCostUsd) || maxCostUsd < 0) ||
		typeof body.reached !== "boolean" || typeof body.stopPending !== "boolean")
		throw new HostError("getTaskCostLimit", 409);
	return { ...body, maxCostUsd };
}

export function limits(lead: Session, budget: Budget) {
	return [lead.taskGroupId, lead.taskGroupRevision, budget.maxCostUsd, budget.revision, !!stopped(budget)];
}

export async function readState(api: PairedClient, signal: AbortSignal, expected: Session): Promise<State> {
	const args = { sessionId: expected.id };
	const [session, workflow, budget] = await Promise.all([api.read("getSession", args, signal),
		api.read("getTaskWorkflow", args, signal), readBudget(api, signal, expected.id)]);
	const lead = session.body.session, task = workflow.body.task;
	if (!valid(lead) || instance(lead) !== instance(expected) || lead.projectId !== expected.projectId || lead.taskParentId ||
		task.taskId !== lead.id || lead.taskLifecycle !== task.lifecycle ||
		!Number.isSafeInteger(task.revision) || task.revision < 1 || !Number.isSafeInteger(task.epoch) || task.epoch < 1)
		throw new HostError("getTaskWorkflow", 409);
	return { lead, task, budget };
}

export function stopped(b: Budget) {
	return b.stopPending || b.reached || b.groupReached || b.groupResumeRequired;
}
export function available({ lead, task, budget }: State): Command | undefined {
	if (lead.kind !== "worker" || archived(lead) || task.operation || lead.taskOperationId || stopped(budget) ||
		lead.taskCostLimitReached || lead.statusReadiness !== "ready" || lead.taskAgentStopPending || lead.taskAgentLocked) return;
	if (task.lifecycle === "on_hold" && lead.interactionState === "blocked") return "release_hold";
	if (task.lifecycle !== "open" || restriction(lead)) return;
	if (lead.needsResume || lead.activity?.state === "exited" || lead.status === "exited")
		return "resume";
	return "hold";
}

async function readControls(api: PairedClient, signal: AbortSignal, expected: Session) {
	const state = await readState(api, signal, expected);
	const { lead, task, budget } = state;
	const group = lead.taskGroupId && lead.projectId ?
		(await groupCosts(api, lead.projectId, signal)).find(g => g.value.groupId === lead.taskGroupId) : undefined;
	if (lead.taskGroupId && !group) throw new HostError("listTaskGroupCosts", 409);
	const cost = group?.value;
	const budgetKey = JSON.stringify([limits(lead, budget), cost?.revision, cost?.maxCostUsd, !!cost?.reached, !!cost?.resumeRequired]);
	const action = cost?.reached || cost?.resumeRequired ? undefined : available(state);
	const key = JSON.stringify([instance(lead), task.epoch, task.revision, task.executor, task.workflowRun, lead.interactionState,
		action === "resume" && [lead.harness, lead.model, lead.mode, lead.branch, lead.terminalGeneration],
		lead.queueOwned, lead.taskType, action, budgetKey]);
	return { ...state, group, action, key, budgetKey };
}

export function TaskControls({ client, lead, stale, details = true }: { details?: boolean; client?: PairedClient; lead: Session; stale: boolean }) {
	const project = lead.projectId ?? "";
	const { moreOpen } = useChatMenu();
	const [confirm, ask] = useState<{ key: string; client: PairedClient }>();
	const [unsupported, disable] = useState<{ client: PairedClient; action: Command }>();
	const [pending, setPending] = useState(false);
	const [error, fail] = useState("");
	const [checking, setChecking] = useState(false);
	const [uncertain, setUncertain] = useView<boolean>({ project, instance: instance(lead), form: "task-controls" }, "uncertain", false);
	const api = details || moreOpen || confirm || pending || uncertain || error ? client : undefined;
	const state = useTaskRead(api, project, instance(lead), (api, signal) => readControls(api, signal, lead));
	const readiness = useWriteState(client);
	const active = useRef<AbortController | undefined>(undefined);
	useEffect(() => () => active.current?.abort(), []);
	// The receipt keeps the reader active even after More closes. Retire it
	// only once the read requested by Check task state has been verified.
	useEffect(() => {
		if (checking && state.verified) {
			setChecking(false);
			setUncertain(undefined);
		}
	}, [checking, state.verified]);
	useRefreshRead(() => details && !pending && state.refreshIfIdle());
	const data = state.value;
	const action = data?.action;
	const refreshing = data?.task.operation || data?.budget.stopPending || data?.lead.taskOperationId;
	useEffect(() => {
		if (!api || state.loading || state.error) return;
		const timer = setTimeout(state.refresh, refreshing ? 3000 : 15000);
		return () => clearTimeout(timer);
	}, [api, state.loading, state.error, state.synced, refreshing]);
	const eligible = readiness === "ready" && state.verified && !stale && !!action &&
		!(unsupported?.client === client && unsupported?.action === action);
	const enabled = eligible && !pending && !uncertain;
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
		setPending(true);
		ask(undefined);
		fail("");
		const sessionId = lead.id;
		const requestId = crypto.randomUUID();
		let sent = false;
		const dispatched = () => { sent = true; setUncertain(true); };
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
					if (body.task.taskId !== sessionId || body.task.epoch !== data.task.epoch) throw new Error();
				}
				setUncertain(undefined);
			});
		} catch (e) {
			if (e instanceof HostError && e.unsupported && !e.failure) {
				disable({ client, action });
				setUncertain(undefined);
				fail(labels[action] + " unavailable. Update AO on the host.");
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
			{action && <button className="ghost" disabled={!enabled} onClick={() => client && ask({ key: data.key, client })}>
				{action === "hold" ? <Pause /> : <Play />}{labels[action]}</button>}
			{!details && state.error && <button className="ghost" onClick={state.refreshIfIdle}>Retry task state</button>}
		</HeaderOptions>
		{details && <QueryState query={state} name="task controls and budget" />}
		{details && data && <>
			{data.lead.interactionState === "queue_hold" && <small>Release the stop in the work queue.</small>}
			{data.task.waitReason && <WorkflowSummary task={data.task} showLifecycle={false} />}
			<h3 data-anchor="usage">Usage and limits</h3>
			<dl className="facts">
				<dt>Task spend</dt><dd>{cost(data.budget.reportedCostUsd)} USD</dd>
				<dt>Cost limit</dt><dd>{data.budget.maxCostUsd == null ? "Unlimited" : cost(data.budget.maxCostUsd)}</dd>
			</dl>
			{group && <Spend {...group} />}
			{refreshing && <p role="status">Shutdown or task change in progress · {data.task.operation?.phase.replaceAll("_", " ")}
				{" "}Wait for the host to confirm.</p>}
			{(stopped(data.budget) || data.lead.taskCostLimitReached || group?.value.reached || group?.value.resumeRequired) && <p>
				{data.budget.groupReached || data.budget.groupResumeRequired || group?.value.reached || group?.value.resumeRequired ? "Group budget stop" : "Task budget stop"} · Review limits on Desktop.
			</p>}
			{restriction(data.lead) && !refreshing && !action && <p>{restriction(data.lead)}</p>}
			{action === "release_hold" && <p>Releasing a hold does not resume the agent.</p>}
		</>}
		<TaskFeedback>
			{pending && <p role="status">Waiting for the host…</p>}
			{uncertain && !pending && <>
				<p role="alert">Receipt unconfirmed. {state.error ? "Couldn’t verify task state." : "Check task state before acting."}</p>
				<button disabled={!client || state.loading && !state.verified} className="secondary"
					onClick={() => { state.afterAttempt(); setChecking(true); }}>Check task state</button>
			</>}
			{error && <p role="alert">{error}</p>}
			{!uncertain && (details && state.error || error) && <button className="secondary" disabled={!client || pending}
				onClick={state.refreshIfIdle}>Retry task state</button>}
		</TaskFeedback>
		{data && confirm && confirm.client === client && action && confirm.key === data.key && sheetPortal(
			<Confirmation disabled={!enabled} title={labels[action] + "?"} confirmLabel={labels[action]} cancel={() => ask(undefined)} confirm={apply}>
				{title(lead)} · {lead.id}. {effects[action]}
			</Confirmation>)}
	</>;
}
