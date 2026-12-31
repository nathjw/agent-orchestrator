import { useEffect, useRef, useState } from "react";
import { implementationTask, mergeLabels } from "../../packages/product-ui/src/task-automation";
import { implementationRef } from "../../packages/product-ui/src/workflow-default";
import { HostError, type AutoMerge, type PairedClient, type Session, type TaskReviewer, type WriteGuard } from "./client";
import { restriction } from "./conversation";
import { instance, title, useWriteState, valid } from "./discovery";
import { ChevronRight, LockKeyhole, UserRoundCheck } from "lucide-react";
import { ReviewerEditor } from "./ReviewerFields";
import { reviewerName } from "./queuePolicy";
import { panelAccess, roleLabel } from "./WorkFacts";
import { checkedReviewers, rosterKey, verifyReviewerChoices } from "./reviewerSettings";
import { known } from "./workSettings";
import { SettingSwitch } from "./SettingSwitch";
import { Sheet } from "./Surface";
import { DelayedNotice } from "./Status";
import { refused, useTaskRead, useTaskReview } from "./taskReview";

interface Target { lead: Session; row: Session }

class ReviewerChoiceError extends Error {}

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
// Auto Review and the reviewer list have no server revision guard.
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
		if (!client || !intent || active.current || unsupported === client) return false;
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
			return !controller.signal.aborted && !client.signal.aborted;
		} catch (e) {
			if (e instanceof ReviewerChoiceError) report(e.message);
			else if (sent && refused(e) && e.unsupported) disable(client);
			else if (!sent) report("Couldn’t verify this choice. Nothing sent. Check the latest settings.");
			else if (refused(e)) report(e.status === 409 ? "Settings or access changed. Check the latest values." :
				"The host refused this change. Check task access.");
			else report("Save unconfirmed. Check the current setting before changing it again.");
			return false;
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

async function readReviewers(api: PairedClient, lead: Session, signal: AbortSignal) {
	const { body } = await api.read("getTaskReviewerSettings", { sessionId: lead.id }, signal);
	const mode = body.mode ?? (!lead.workflowRef || lead.workflowRef === implementationRef ? "native" : undefined);
	const lock = mode === "native" ? "" : mode === "reserved" ?
		"A workflow review is running. Its reviewers must stay unchanged until it finishes." : mode === "panel" ?
		"This workflow pins the panel’s reviewers, order, models and effort." :
		"Update AO on the host to check workflow reviewer settings.";
	return { rows: checkedReviewers(body.reviewers), lock, panel: mode === "reserved" || mode === "panel" };
}

function ReviewerSettings({ client, lead, row, ready, refreshTask, close }: Target & {
	client?: PairedClient; ready: boolean; refreshTask: () => void; close: () => void;
}) {
	const project = lead.projectId ?? "";
	const query = useTaskRead(client, project, instance(lead), async (api, signal) => {
		const roster = await readReviewers(api, lead, signal);
		const agents = roster.lock ? [] : (await api.read("getAgentReadiness", {}, signal)).body.agents.filter(a => known(a.id));
		return { ...roster, agents };
	});
	const [edit, update] = useState<{ original: TaskReviewer[]; rows: TaskReviewer[] }>();
	const current = query.value?.rows;
	const rows = edit?.rows ?? current;
	const original = edit?.original ?? current;
	const dirty = !!edit && rosterKey(edit.rows) !== rosterKey(edit.original);
	const conflict = edit && current && rosterKey(edit.original) !== rosterKey(current);
	const applied = conflict && rosterKey(current) === rosterKey(edit.rows);
	const intent = ready && query.verified && !query.value?.lock && dirty && !conflict && edit ? JSON.stringify(edit) : undefined;
	const save = useChange(client, { lead, row }, intent, async (api, fresh, guard, signal, sent) => {
		if (!edit || reviewBlock(fresh)) throw new HostError("getSession");
		const { rows, original } = edit;
		const issue = await verifyReviewerChoices(api, project, rows, original, signal);
		if (issue) throw new ReviewerChoiceError(issue);
		const latest = await readReviewers(api, fresh.lead, signal);
		if (latest.lock) throw new ReviewerChoiceError(latest.lock);
		if (rosterKey(latest.rows) !== rosterKey(original)) throw new HostError("getTaskReviewerSettings");
		const { body } = await api.write("setTaskReviewerSettings", { sessionId: lead.id, reviewers: rows }, guard, signal, sent);
		if (rosterKey(checkedReviewers(body.reviewers)) !== rosterKey(rows)) throw new Error();
		return body;
	}, query, refreshTask);
	const reload = () => { update(undefined); save.clear(); query.refresh(); };
	if (query.value?.lock) return <Sheet small title="Reviewers" close={close}
		actions={<button onClick={close}>Done</button>}>
		<p>{query.value.lock}</p>
		{query.value.panel && <small>{panelAccess()}</small>}
		{query.value.rows.map((r, i) => <p key={r.id}><strong>{reviewerName(i)}{r.disabled && " · Skipped"}</strong>
			<br />{roleLabel(r.harness, r.agentConfig)}</p>)}
		{query.error && <small role="alert">Couldn’t check the latest reviewers.</small>}
		<button className="secondary" disabled={query.loading} onClick={reload}>Load latest reviewers</button>
	</Sheet>;
	return <Sheet small title="Reviewers" close={close} dismissDisabled={save.pending} dirty={dirty}
		progress={ready && !query.verified && !query.error ? "Loading reviewers…" : undefined}
		actions={<>
			<button className="secondary" disabled={save.pending} onClick={close}>Cancel</button>
			<button disabled={save.disabled} onClick={async () => { if (await save.change()) close(); }}>
				{save.pending ? "Applying…" : "Apply"}</button>
		</>}>
		<small>Changes apply to retries and future reviews. Current attempts keep their settings.</small>
		{!ready && <DelayedNotice><small role="status">Waiting for verified task access.</small></DelayedNotice>}
		{query.error && <p role="alert">{query.error.unsupported ? "Update AO on the host to edit reviewers." :
			"Couldn’t check the reviewers on this task."}</p>}
		{applied ? <p role="status">The host now shows your changes.</p> :
			conflict ? <p role="alert">Reviewers changed on the host. Load the latest settings before editing again.</p> :
			save.message && <p role="alert">{save.message}</p>}
		{(query.error || save.message || conflict) && <button className="secondary" disabled={save.pending || !client}
			onClick={reload}>Load latest reviewers</button>}
		{rows && original && query.value && <fieldset className="reviewer-settings" disabled={!ready || !query.verified || save.pending || conflict}>
			<ReviewerEditor client={client} project={project} agents={query.value.agents} rows={rows} saved={original.length}
				change={rows => update({ original, rows })} />
		</fieldset>}
	</Sheet>;
}

export function TaskSettings({ lead, row, client, stale, refreshTask, close, open, reply, switched, onQueueOwner }: Target & {
	client?: PairedClient; stale: boolean; refreshTask: () => void; close: () => void; onQueueOwner?: (owned: boolean) => void; open: boolean; reply?: HTMLTextAreaElement; switched?: string;
}) {
	const api = open ? client : undefined;
	const project = lead.projectId ?? "";
	const ready = useWriteState(api) === "ready" && !stale;
	// Require new reads on each opening.
	const [cycle, advance] = useState(0);
	const [reviewers, showReviewers] = useState(false);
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
	useEffect(() => {
		if (merge.verified && policy) onQueueOwner?.(policy.owner === "queue");
	}, [merge.verified, policy?.owner, onQueueOwner]);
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
		showReviewers(false);
		advance(n => n + 1);
		close();
	}
	const loadingReview = row.id === lead.id && !review.verified && !review.error && reviewed === undefined;
	const loadingMerge = !merge.verified && !merge.error && !current;
	const progress = saving ? "Saving settings…" : ready && (loadingReview || loadingMerge) ? "Loading settings…" : undefined;
	return <Sheet title="Task settings" progress={progress} small close={dismiss} dismissDisabled={saving} returnFocus={reply}>
		{row.taskParentId && <small>Lead · {title(lead)} · {lead.id}</small>}
		{switched && <p role="status">{switched}. Stop and resume running agents to reload their instructions.</p>}
		<div className="task-settings">
			{typeof reviewed === "boolean" ? <SettingSwitch label="Auto Review" enabled={reviewed}
				help="Review new pull requests automatically."
				disabled={autoReview.disabled} change={autoReview.change} /> :
				!loadingReview && <strong role="status">Auto Review unavailable</strong>}
			{reviewReason && <small>{reviewReason}</small>}
			{autoReview.message && <small role="alert">{autoReview.message}</small>}
			{row.id === lead.id && <button className="inline-action" aria-haspopup="dialog"
				disabled={!ready || !review.verified || !!reviewReason || saving} onClick={() => showReviewers(true)}>
				<UserRoundCheck />Reviewers<ChevronRight />
			</button>}
		</div>
		{reviewers && <ReviewerSettings key={JSON.stringify([api?.scope, instance(lead)])} client={api} lead={lead} row={row} refreshTask={refreshTask}
			ready={ready && review.verified && !reviewReason} close={() => showReviewers(false)} />}
		<div className="task-settings">
			{current ? <>
				<SettingSwitch label="Auto Merge PRs" enabled={current.enabled} revision={current.revision} disabled={autoMerge.disabled} change={autoMerge.change}
					help="Merge eligible PRs when checks pass, even while the task is idle." />
				{current.state !== "off" && <small role="status"><b className={current.state === "merged" ? "merged" : current.state === "blocked" ? "attention" : ""}>
					{mergeLabels[current.state]}</b>
					{current.reason && !mergeReason && " · " + current.reason}</small>}
				{mergeReason && <small className="setting-lock"><LockKeyhole />{mergeReason}</small>}
			</> : !loadingMerge && <strong role="status">Auto Merge unavailable</strong>}
			{autoMerge.message && <small role="alert">{autoMerge.message}</small>}
		</div>
		{!ready && <DelayedNotice><small role="status">Waiting for verified task access.</small></DelayedNotice>}
		{(merge.error || review.error || stale || autoMerge.message || autoReview.message) &&
			<button className="secondary" disabled={!api || saving} onClick={retry}>Check settings</button>}
	</Sheet>;
}
