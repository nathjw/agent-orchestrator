import { useEffect, useRef, useState } from "react";
import { implementationTask, mergeLabels } from "../../packages/product-ui/src/task-automation";
import { HostError, type AutoMerge, type PairedClient, type Session, type WriteGuard } from "./client";
import { restriction } from "./conversation";
import { agent, instance, title, useWriteState, valid } from "./discovery";
import { itemRoute } from "./QueueRow";
import { SettingSwitch } from "./SettingSwitch";
import type { Navigation } from "./Shell";
import { Sheet } from "./Surface";
import { refused, useTaskRead, useTaskReview } from "./taskReview";
import { useQueue } from "./useQueue";

interface Target { lead: Session; row: Session }

export function hasTaskSettings({ lead, row }: Target) {
	return lead.kind === "worker" && !lead.taskParentId && implementationTask(lead.taskType) &&
		implementationTask(row.taskType) && (row.id === lead.id || row.taskParentId === lead.id);
}

function checkedSession(row: Session, expected: Session) {
	if (!valid(row) || instance(row) !== instance(expected) || row.projectId !== expected.projectId ||
		row.taskParentId !== expected.taskParentId || row.kind !== expected.kind || !implementationTask(row.taskType))
		throw new HostError("getSession");
	return row;
}

function checkedPolicy(policy: AutoMerge, lead: Session) {
	if (policy?.taskId !== lead.id || typeof policy.enabled !== "boolean" ||
		!Number.isSafeInteger(policy.revision) || policy.revision < 0 || typeof policy.reason !== "string" ||
		!["queue", "task"].includes(policy.owner) || typeof policy.state !== "string" || !Object.hasOwn(mergeLabels, policy.state))
		throw new HostError("getTaskAutoMerge");
	return policy;
}

function reviewBlock({ lead, row }: Target) {
	if (row.id !== lead.id || row.taskParentId || row.kind !== "worker")
		return "Open the lead to change Auto Review. Additional agents can’t run automatic reviews.";
	if (lead.taskEligibility?.implementationReview === false || row.taskEligibility?.implementationReview === false)
		return "Auto Review isn’t available for this session.";
	return restriction(lead) || restriction(row);
}

function mergeBlock(lead: Session, policy: AutoMerge) {
	if (policy.owner === "queue" || lead.queueOwned) return "Managed by work queue";
	if (lead.taskOperationId) return "Task operation in progress";
	// The daemon admits revocation even when execution is held or completed.
	if (policy.enabled) return;
	if (lead.taskEligibility?.autoMerge === false) return "Auto Merge isn’t available for this task.";
	return restriction(lead);
}

async function readSession(api: PairedClient, signal: AbortSignal, expected: Session) {
	const { body } = await api.read("getSession", { sessionId: expected.id }, signal);
	return checkedSession(body.session, expected);
}

// A tap authorizes one value on this pairing and these exact task instances.
// Recheck the session because Auto Review has no server revision guard.
function useChange<T>(client: PairedClient | undefined, target: Target, intent: string | undefined,
	save: (api: PairedClient, fresh: Target, guard: WriteGuard, signal: AbortSignal, sent: () => void) => Promise<T>,
	query: { verified: boolean; afterAttempt: () => void }, refreshTask: () => void) {
	const { lead, row } = target;
	const check = useTaskReview(client, lead.projectId ?? "", intent);
	const active = useRef<AbortController | undefined>(undefined);
	const [pending, setPending] = useState(false);
	const [error, report] = useState("");
	const [unsupported, disable] = useState<PairedClient>();
	const [receipt, setReceipt] = useState<T>();
	useEffect(() => () => active.current?.abort(), [client]);
	// A validated reply bridges only the read immediately after its write.
	useEffect(() => { if (query.verified) setReceipt(undefined); }, [query.verified]);
	async function change() {
		if (!client || !intent || active.current || unsupported === client) return;
		const controller = new AbortController();
		active.current = controller;
		setPending(true);
		report("");
		setReceipt(undefined);
		let sent = false;
		try {
			const result = await check(controller.signal, [lead.id, row.id], async guard => {
				const root = await readSession(client, controller.signal, lead);
				const selected = row.id === lead.id ? root : await readSession(client, controller.signal, row);
				return save(client, { lead: root, row: selected }, guard, controller.signal, () => { sent = true; });
			});
			setReceipt(result);
		} catch (e) {
			if (sent && refused(e) && e.unsupported) disable(client);
			else if (!sent) report("Couldn’t verify this choice. Nothing sent. Check the latest settings.");
			else if (refused(e)) report(e.status === 409 ? "Settings or access changed. Check the latest values." :
				"The host refused this change. Check task access.");
			else report("Save unconfirmed. Check the current setting before changing it again.");
		} finally {
			active.current = undefined;
			setPending(false);
			if (!controller.signal.aborted && !client.signal.aborted) {
				query.afterAttempt();
				refreshTask();
			}
		}
	}
	const unavailable = !!client && unsupported === client;
	return { change, receipt, pending, clear: () => report(""), disabled: !intent || pending || unavailable,
		message: unavailable ? "Update AO on the host to change this setting." : error };
}

export function TaskSettings({ lead, row, client, stale, refreshTask, close, nav, open, reply, switched }: Target & {
	client?: PairedClient; stale: boolean; refreshTask: () => void; close: () => void; nav: Navigation; open: boolean; reply?: HTMLTextAreaElement; switched?: string;
}) {
	const api = open ? client : undefined;
	const project = lead.projectId ?? "";
	const ready = useWriteState(api) === "ready" && !stale;
	// Require new reads on each opening.
	const [cycle, advance] = useState(0);
	const readKey = JSON.stringify([cycle, client?.scope.generation]);
	const merge = useTaskRead(api, project, readKey, async (api, signal) =>
		checkedPolicy((await api.read("getTaskAutoMerge", { sessionId: row.id }, signal)).body, lead));
	const review = useTaskRead(row.id === lead.id ? api : undefined, project, readKey, (api, signal) => readSession(api, signal, row));
	const policy = merge.value;
	const enabled = review.value?.autoReviewEnabled;
	const target = { lead, row };
	const reviewReason = reviewBlock(target) || (review.value && reviewBlock({ lead, row: review.value }));
	const mergeReason = policy && mergeBlock(lead, policy);
	const reviewIntent = ready && review.verified && typeof enabled === "boolean" && !reviewReason ? String(!enabled) : undefined;
	const mergeIntent = ready && merge.verified && policy && !mergeReason ? JSON.stringify([policy.revision, !policy.enabled]) : undefined;
	const autoReview = useChange(client, target, reviewIntent, async (api, fresh, guard, signal, sent) => {
		if (reviewBlock(fresh) || fresh.row.autoReviewEnabled !== enabled) throw new HostError("getSession");
		const { body } = await api.write("setSessionAutoReview", { sessionId: row.id, enabled: !enabled }, guard, signal, sent);
		const result = checkedSession(body.session, row);
		if (result.autoReviewEnabled !== !enabled) throw new Error();
		return result;
	}, review, refreshTask);
	const autoMerge = useChange(client, target, mergeIntent, async (api, fresh, guard, signal, sent) => {
		if (!policy || mergeBlock(fresh.lead, policy)) throw new HostError("getTaskAutoMerge");
		const { body } = await api.write("setTaskAutoMerge", { sessionId: policy.taskId,
			enabled: !policy.enabled, revision: policy.revision }, guard, signal, sent);
		if (checkedPolicy(body, lead).enabled !== !policy.enabled) throw new Error();
		return body;
	}, merge, refreshTask);
	const queue = useQueue(!!api && !!project && (lead.queueOwned || policy?.owner === "queue"));
	const item = queue?.view?.items.find(i => i.leadSessionId === lead.id);
	// Some policy edits do not produce a session event.
	useEffect(() => {
		if (!api) return;
		const timer = setInterval(() => {
			merge.refreshIfIdle();
			review.refreshIfIdle();
			refreshTask();
		}, 10000);
		return () => clearInterval(timer);
	}, [api]);
	if (!open) return null;
	const current = merge.error ? undefined : merge.verified ? policy : autoMerge.receipt ?? policy;
	const reviewed = row.id !== lead.id || review.error ? undefined : review.verified ? enabled : autoReview.receipt?.autoReviewEnabled ?? enabled;
	const saving = autoReview.pending || autoMerge.pending;
	function clearErrors() {
		autoReview.clear();
		autoMerge.clear();
	}
	function retry() {
		clearErrors();
		refreshTask();
		review.refresh();
		merge.refresh();
	}
	function dismiss() {
		clearErrors();
		advance(n => n + 1);
		close();
	}
	return <Sheet title="Task settings" small close={dismiss} dismissDisabled={saving} returnFocus={reply}>
		<div className="task-settings"><strong>{title(lead)}</strong><small>Lead · {agent(lead)} · {lead.id}</small></div>
		{switched && <p role="status">{switched}. Stop and resume running agents to reload their instructions.</p>}
		<div className="task-settings">
			{typeof reviewed === "boolean" ? <SettingSwitch label="Auto Review" enabled={reviewed}
				help={"Automatically review PRs for lead " + row.id + "."}
				disabled={autoReview.disabled} change={autoReview.change} /> :
				<strong role="status">{review.loading ? "Loading Auto Review…" : "Auto Review unavailable"}</strong>}
			{reviewReason && <small>{reviewReason}</small>}
			{autoReview.message && <small role="alert">{autoReview.message}</small>}
		</div>
		<div className="task-settings">
			{current ? <>
				<SettingSwitch label="Auto Merge PRs" enabled={current.enabled} revision={current.revision} disabled={autoMerge.disabled} change={autoMerge.change}
					help="Until turned off, AO can merge current and future tracked PRs on this task when checks pass, even if the agent is idle." />
				<small role="status"><b className={current.state === "merged" ? "merged" : current.state === "blocked" ? "attention" : ""}>
					{mergeLabels[current.state]}</b>
					{current.reason && (current.state !== "off" || current.reason !== "Daemon Auto Merge is off") && " · " + current.reason}</small>
				{mergeReason && <small>{mergeReason}</small>}
				{current.owner === "queue" && item && <button className="secondary" disabled={saving} onClick={() => {
					dismiss(); nav.open(itemRoute(item));
				}}>View queue item · {item.title || item.id}</button>}
			</> : <strong role="status">{merge.loading ? "Loading Auto Merge…" : "Auto Merge unavailable"}</strong>}
			{autoMerge.message && <small role="alert">{autoMerge.message}</small>}
		</div>
		{saving && <small role="status">Saving task settings…</small>}
		{!ready && <small role="status">Waiting for verified task access.</small>}
		{(merge.error || review.error || stale || autoMerge.message || autoReview.message) &&
			<button className="secondary" disabled={!api || saving} onClick={retry}>Check settings</button>}
	</Sheet>;
}
