import { WorkflowSummary } from "./WorkflowSummary";
import { destination, entryKey, type Entry } from "./inboxModel";
import { ScreenHeader } from "./Header";
import { useEffect, useRef, useState } from "react";
import { HostError, type Budget, type GroupCost, type PairedClient, type Session, type Workflow } from "./client";
import { restriction } from "./conversation";
import { agent, archived, instance, taskRoute, title, useLive, useWriteState, valid } from "./discovery";
import type { Navigation } from "./Shell";
import { Confirmation } from "./Surface";
import { QueryState, TaskStatus } from "./TaskList";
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

function useGroupCosts(projectId: string, client?: PairedClient) {
	return useLive(projectId ? client : undefined, projectId, projectId, async (api, signal) => {
		const [costs, groups] = await Promise.all([api.read("listTaskGroupCosts", { projectId }, signal),
			api.read("listTaskGroups", { projectId }, signal)]);
		if (costs.body.projectId !== projectId || !Array.isArray(costs.body.groups)) throw new HostError("listTaskGroupCosts");
		return costs.body.groups.map(value => ({ value, name: groups.body.groups.find(g =>
			g.projectId === projectId && g.id === value.groupId)?.name ?? value.groupId }));
	});
}

export function Usage({ project, client, nav, group, requests }: { requests?: Entry[]; group?: string; project: string; client?: PairedClient; nav: Navigation }) {
	const groups = useGroupCosts(project, client);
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
export async function readState(api: PairedClient, signal: AbortSignal, expected: Session): Promise<State> {
	const args = { sessionId: expected.id };
	const [session, workflow, cost] = await Promise.all([api.read("getSession", args, signal),
		api.read("getTaskWorkflow", args, signal), api.read("getTaskCostLimit", args, signal)]);
	const lead = session.body.session, task = workflow.body.task, budget = cost.body;
	if (!valid(lead) || instance(lead) !== instance(expected) || lead.projectId !== expected.projectId || lead.taskParentId ||
		task.taskId !== lead.id || budget.taskId !== lead.id || lead.taskLifecycle !== task.lifecycle ||
		!Number.isSafeInteger(task.revision) || typeof budget.reached !== "boolean" || typeof budget.stopPending !== "boolean")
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

export function TaskControls({ client, lead, stale }: { client?: PairedClient; lead: Session; stale: boolean }) {
	const project = lead.projectId ?? "";
	const state = useLive(client, project, instance(lead), (api, signal) => readState(api, signal, lead));
	const groups = useGroupCosts(lead.taskGroupId ? project : "", client);
	const [confirm, ask] = useState<{ action: Command; revision: number; client: PairedClient }>();
	const [pending, setPending] = useState(false);
	const [error, fail] = useState("");
	const [uncertain, setUncertain] = useView<boolean>({ project, instance: instance(lead), form: "task-controls" }, "uncertain", false);
	const readiness = useWriteState(client);
	const active = useRef<AbortController | undefined>(undefined);
	useEffect(() => () => active.current?.abort(), []);
	const data = state.value;
	const action = data && available(data);
	const refreshing = data?.task.operation || data?.budget.stopPending || data?.lead.taskOperationId;
	useEffect(() => {
		if (!client || state.loading || state.error) return;
		const timer = setTimeout(state.refresh, refreshing ? 3000 : 15000);
		return () => clearTimeout(timer);
	}, [client, state.loading, state.error, state.synced, refreshing]);
	const eligible = readiness !== "offline" && !stale && !state.error && !pending && !uncertain;
	const enabled = eligible && readiness === "ready" && !state.loading;
	useEffect(() => {
		if (!eligible || confirm?.client !== client || confirm?.action !== action || confirm?.revision !== data?.task.revision)
			ask(undefined);
	}, [eligible, client, action, data?.task.revision, confirm]);
	async function apply() {
		if (!client?.writable || !action || !enabled || confirm?.client !== client || confirm.action !== action || active.current) return;
		const controller = new AbortController();
		active.current = controller;
		setPending(true);
		ask(undefined);
		fail("");
		const guard = client.guard(project, [lead.id]);
		try {
			const fresh = await readState(client, controller.signal, lead);
			if (fresh.task.revision !== confirm.revision || available(fresh) !== action) throw new HostError("task", 409);
			const sessionId = lead.id;
			setUncertain(true);
			if (action === "resume") {
				const { body } = await client.write("resumeAgent", { sessionId, expectedOpenRevision: confirm.revision }, guard, controller.signal);
				if (!body.ok || body.sessionId !== sessionId) throw new Error();
			} else {
				const { body } = await client.write("applyTaskCommand", { sessionId, command: action,
					expectedRevision: fresh.task.revision, requestId: crypto.randomUUID() }, guard, controller.signal);
				if (body.task.taskId !== sessionId) throw new Error();
			}
			setUncertain(undefined);
		} catch (e) {
			if (e instanceof HostError && (e.unsupported || e.failure === "STALE" || e.status >= 400 && e.status < 500)) {
				setUncertain(undefined);
				fail(e.unsupported ? labels[action] + " unavailable. Update AO on the host." :
					"Host refused this action. Check the latest task state. " + (e.body?.code ?? ""));
			} else fail("Couldn’t confirm the action. Check the host before trying again.");
		} finally {
			guard.dispose();
			active.current = undefined;
			setPending(false);
			if (!client.signal.aborted) { state.refresh(); client.invalidate(); }
		}
	}
	const group = groups.value?.find(g => g.value.groupId === data?.lead.taskGroupId);
	return <>
		<div data-anchor="task">
			<strong>Lead · {agent(lead)} · {lead.id}</strong>
			<div><TaskStatus row={data?.lead ?? lead} /></div>
		</div>
		<QueryState query={state} name="task controls and budget" />
		{data && <>
			{data.lead.queueOwned && <small>Queue-owned task · Queue stops must be released from Queue.</small>}
			{data.task.waitReason && <WorkflowSummary task={data.task} showLifecycle={false} />}
			<strong data-anchor="usage">Usage and limits</strong>
			<Spend name="Task spend · USD" value={data.budget} />
			<QueryState query={groups} name="group costs" />
			{group && <Spend {...group} />}
			<strong data-anchor="controls">Task controls</strong>
			{refreshing && <p role="status">Shutdown or task change in progress · {data.task.operation?.phase.replaceAll("_", " ")}
				{" "}Wait for the host to confirm.</p>}
			{(stopped(data.budget) || data.lead.taskCostLimitReached) && <p>
				{data.budget.groupReached || data.budget.groupResumeRequired ? "Group budget stop" : "Task budget stop"} · Review limits on Desktop.
			</p>}
			{restriction(data.lead) && !refreshing && !action && <p>{restriction(data.lead)}</p>}
			{action && <button disabled={!enabled} onClick={() => client &&
				ask({ action, revision: data.task.revision, client })}>{labels[action]}</button>}
			{action === "release_hold" && <p>Releasing a hold does not resume the agent.</p>}
			{pending && <p role="status">Waiting for the host…</p>}
			{uncertain && !pending && <p role="alert">Receipt unconfirmed. Refresh and review the task before acting.</p>}
			{error && <p role="alert">{error}</p>}
			{confirm && confirm.client === client && confirm.action === action && confirm.revision === data.task.revision &&
				<Confirmation disabled={!enabled} title={labels[action] + "?"} confirmLabel={labels[action]} cancel={() => ask(undefined)} confirm={apply}>
					{title(lead)} · {lead.id}. {effects[action]}
				</Confirmation>}
		</>}
		<button disabled={!client || pending || !!state.loading} className="secondary" onClick={() => {
			state.refresh(); groups.refresh(); setUncertain(undefined);
		}}>Check task state</button>
	</>;
}
