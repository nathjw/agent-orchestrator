import { frozenLinear, linearRule, linearSource } from "../../packages/product-ui/src/linear-source";
import { LinearEvidence } from "../../packages/product-ui/src/LinearPicker";
import { frozenAttempt } from "../../packages/product-ui/src/workflow-source";
import { frozenMerge } from "../../packages/product-ui/src/automation-merge";
import { ConversationEvidence, FileEvidence } from "../../packages/product-ui/src/ScheduleContext";
import { DraftReceipts } from "../../packages/product-ui/src/DraftReceipts";
import { runDraftPermission, staleGrant, queueWait, changedDraft, currentDraft, deletedDraft, type Receipt } from "../../packages/product-ui/src/schedule-drafts";
import { itemTitle, readItem, readQueue } from "./queue";
import { useRefreshRead } from "./Pull";
import { itemRoute } from "./QueueRow";
import { pinLabel, readablePin, reports, type FilePin } from "../../packages/product-ui/src/schedule-file";
import { useEvidence } from "./Evidence";
import { denied, unexpectedApproval } from "../../packages/product-ui/src/automation-control";
import { setupFailure } from "../../packages/product-ui/src/schedule-workspace";
import { elapsed, runOrigin, StatusLine } from "./AutomationRows";
import { Checkouts } from "./ScheduleSettings";
import { useLayoutEffect, useState } from "react";
import { ChevronRight, Clock, FileText, History, Info, ListChecks, MessageSquare } from "lucide-react";
import { bridgeIdentifier, readRun, runResult, scheduleClock, terminalRun, type RunPin, type Schedule } from "./automationModel";
import { HostError, type Automation, type AutomationDetailRecord, type AutomationRun, type PairedClient } from "./client";
import { instance, taskRoute, useLive, valid, type Query } from "./discovery";
import type { Host } from "./hosts";
import type { Navigation } from "./Shell";
import { HeaderOptions, ScreenHeader } from "./Header";
import { QueryState } from "./TaskList";
import { Sheet } from "./Surface";
import { capitalise, Disclosure, Fact, join } from "./WorkFacts";
import { ReadingPane, useView } from "./Workspace";
import { VersionFacts } from "./AutomationVersions";
import type { Artifact } from "./Evidence";
import { RunFiles } from "./FileScreens";
import { FileMarkdown } from "./Markdown";

export function ReadStatus({ query, name, client, reconnect }: {
	query: Query<unknown> & { verified: boolean; refresh: () => void }; name: string; client?: PairedClient;
	reconnect?: () => void;
}) {
	if (query.error?.unsupported) return <div className="schedule-empty" role="alert">
		<strong>{capitalise(name)} unavailable</strong>
		<p>This host doesn’t support this read. Reconnect after updating the daemon.</p>
		{client && reconnect && <button onClick={reconnect}>Reconnect</button>}
	</div>;
	if (!client && !query.value) return <p role="status">Reconnect to load {name}.</p>;
	return <>
		<QueryState query={query} name={name} pane={!query.value} />
		{query.error && client && <button className="secondary" onClick={query.refresh}>Retry {name}</button>}
		{!query.verified && !!query.value && <p className="hint" role="status">Last known {name}. Times may have changed.</p>}
	</>;
}

export function runStatus(row: AutomationRun) {
	if (row.held) return join("Held", row.revision ? "v" + row.revision : undefined);
	return row.status === "completed" ? "Completed · Session ended" : capitalise(row.status);
}

export function RunLinks({ row, project, client, source, changed, open, files, openFile, reportsOnly }: {
	reportsOnly?: boolean;
	row: AutomationRun; project: string; client?: PairedClient; source?: HTMLButtonElement;
	openFile?: (file: Artifact) => void; changed?: boolean; open: Navigation["open"]; files?: NonNullable<AutomationDetailRecord["turn"]>["artifacts"];
}) {
	const { sessionId } = row;
	const supported = sessionId && bridgeIdentifier(sessionId);
	const scope = { project, form: "automation/session", instance: row.id, version: row.scheduledFor };
	// The legacy run only has an ID. Once resolved, never let a live
	// refresh redirect this open sheet to a replacement with the same ID.
	const [pinned, pin] = useView<string | undefined>(scope, "owner", undefined);
	const linked = useLive(supported ? client : undefined, project, JSON.stringify([row.id, sessionId]), async (api, signal) => {
		const { body: { session } } = await api.read("getSession", { sessionId: sessionId! }, signal);
		if (!valid(session) || session.id !== sessionId || (session.projectId ?? "") !== project || session.taskParentId ||
			!["worker", "orchestrator"].includes(session.kind) || (!project && (session.kind !== "worker" || session.mode !== "chat")))
			throw new HostError("getSession", 404);
		if (pinned && pinned !== instance(session)) throw new HostError("getSession", 410);
		return session;
	});
	useLayoutEffect(() => {
		if (linked.verified && linked.value && !pinned) pin(instance(linked.value));
	}, [linked.verified, linked.value]);
	return <>
		{files && files.length > 0 && <RunFiles scope={scope} compact={reportsOnly} files={files} openFile={openFile}
			client={linked.verified ? client : undefined} owner={linked.verified ? linked.value : undefined} />}
		{changed ? <p role="alert">The run changed. Close this record and choose the run again.</p> :
			!sessionId ? <p>No session link is available for this run.</p> :
			!supported ? <p>Android can’t open this session ID. Check the linked session on Desktop.</p> :
			!client ? <p>Reconnect to verify the linked session.</p> :
			linked.error?.status === 404 || linked.error?.status === 410 ?
				<p role="alert">The linked session is unavailable on this host. The run record is still here.</p> :
				<ReadStatus query={linked} client={client} name="linked session" />}
		{!reportsOnly && linked.verified && linked.value && <button className="task-row secondary" data-anchor="session" data-destination={sessionId} data-created={linked.value.createdAt} onClick={event => {
			if (linked.value && client && !client.signal.aborted && linked.continuity === client.continuity) open(taskRoute(linked.value), source ?? event.currentTarget, project);
		}}><MessageSquare /><span>Open linked session<small>{sessionId}</small></span><ChevronRight /></button>}
	</>;
}

export function RunSheet({ row, definition, host, client, changed, close, open, source }: {
	row: AutomationRun; definition: Automation; host: Host; client?: PairedClient; close: () => void;
	source: HTMLButtonElement; open: Navigation["open"]; changed: boolean;
}) {
	const time = scheduleClock("UTC");
	return <Sheet title="Automation run" subtitle={host.label} close={close} returnFocus={source}
		actions={<button onClick={close}>Done</button>}>
		<strong>{definition.displayName}</strong>
		<div>{runStatus(row)}<p>{join(time(row.scheduledFor), "UTC · Original zone unknown", elapsed(row))}</p></div>
		{row.held && <p>This match was held when paused.</p>}
		{row.errorMessage && <p role="alert">{row.errorMessage}</p>}
		{row.status === "completed" && <div className="hint"><Info />This host recorded the session ending. The task outcome and original settings are unavailable.</div>}
		<RunLinks {...{ row, client, source, open, changed }} project={definition.projectId} />
		<dl className="review-facts">
			{row.startedAt && <Fact icon={Clock} name="Started">{time(row.startedAt)}</Fact>}
			{row.finishedAt && <Fact icon={Clock} name="Finished">{time(row.finishedAt)}</Fact>}
			<Fact icon={History} name="Run ID">{row.id}</Fact>
		</dl>
	</Sheet>;
}

function Timeline({ run, settings, turn }: AutomationDetailRecord) {
	const zone = settings?.timezone || undefined;
	const time = scheduleClock(zone ?? "UTC", true);
	const events = [
		{ name: run.source ? capitalise(run.source) : "Scheduled", at: run.scheduledFor },
		{ name: "Claimed", at: run.claimedAt },
		{ name: "Started", at: run.startedAt },
		{ name: "Agent started", at: turn?.startedAt !== run.startedAt ? turn?.startedAt : undefined },
		{ name: "Agent " + turn?.outcome, at: turn?.finishedAt },
		{ name: "Run finished", at: run.finishedAt },
	].filter(event => event.at).sort((a, b) => Date.parse(a.at!) - Date.parse(b.at!));
	return <>

		<small>{join(zone ?? "UTC · Original zone unknown", !!run.revision && "v" + run.revision,
			run.attemptCount ? "Attempt " + run.attemptCount : "No attempts recorded")}</small>
		<dl className="review-facts">
			{events.map(event => <Fact key={event.name} icon={Clock} name={event.name}>{time(event.at!)}</Fact>)}
		</dl>
	</>;
}

export function savedFileReader(client: PairedClient | undefined, project: string, open: (file: Artifact) => void) {
	return (pin: FilePin) => {
		if (!readablePin(pin) || !bridgeIdentifier(pin.sessionId)) return <p>Saved file version unavailable.</p>;
		return <button className="task-row secondary" disabled={!client} data-anchor={"file-" + pin.runId} onClick={event => {
			if (!client || client.signal.aborted) return;
			event.currentTarget.focus({ preventScroll: true });
			open({ handle: client.scope.handle, project, sessionId: pin.sessionId, path: pin.name, artifactId: pin.artifactId,
				version: pin.version, fingerprint: pin.sha256, size: pin.size, pinned: true, checkpoint: true });
		}}><FileText /><span>{pinLabel(pin)}</span><ChevronRight /></button>;
	};
}

export function RunInspector({ target, pin, client, nav, host, name, refresh, status, controls, draftHostId, current, edit }: {
	edit?: () => void;
	current?: Automation;
	draftHostId?: string;
	controls?: (detail: AutomationDetailRecord, current: boolean) => React.ReactNode;
	target: Schedule; pin: RunPin; client?: PairedClient; nav: Navigation; host: Host; name?: string;
	refresh: () => unknown; status: React.ReactNode;
}) {
	const scope = { project: target.projectId, form: "automation/run", instance: target.automationId, agent: pin.id,
		version: JSON.stringify([target.createdAt, pin.scheduledFor, pin.revision]) };
	const evidence = useEvidence(scope, client, true);
	const [timeline, toggleTimeline] = useView(scope, "timeline", false);
	const [commits, toggleCommits] = useView(scope, "commits", false);
	const [diagnostics, expand] = useView(scope, "diagnostics", false);
	const [brief, show] = useState(false);
	const [full, readAll] = useView(scope, "full", false);
	const query = useLive(client, target.projectId, JSON.stringify(target), (api, signal, previous?: AutomationDetailRecord) =>
		readRun(api, signal, target, { ...pin, sessionId: pin.sessionId ?? previous?.run.sessionId ?? previous?.turn?.sessionId }));
	const detail = query.value;
	const grantNotice = staleGrant(detail, current);
	const { run, settings, turn } = detail ?? {};
	const merge = run && frozenMerge(detail?.brief, run);
	const owner = settings?.projectId ?? target.projectId;
	const attempt = run && frozenAttempt(run, detail?.brief);
	const setup = run && setupFailure(run, settings?.target === "worktree" ? owner : undefined);
	const result = run && runResult(run, turn?.outcome);
	const answer = turn?.answer;
	const long = answer && (answer.length > 800 || answer.split("\n", 12).length === 12);
	const error = turn?.error || run?.errorMessage;
	const interaction = result === "Failed" && run && unexpectedApproval(run, turn);
	const retry = run?.retryContext;
	const blocked = run?.status === "failed" && !run.sessionId && !run.startedAt && run.stage === "spawn";
	const finished = run && terminalRun(run);
	return <>
		<ScreenHeader title="Run details" notice={join(host.label, settings?.displayName ?? name)} />
		<HeaderOptions more>
			<button className="ghost" onClick={() => nav.open({ kind: "automation", automationId: target.automationId,
				projectId: target.projectId, createdAt: target.createdAt })}><History />View automation</button>
		</HeaderOptions>
		<ReadingPane scope={scope} label="Run details" refresh={() => Promise.all([refresh(), query.refreshIfIdle()])}>
			{status}
			{(client || detail) && <ReadStatus query={query} client={client} name="run details" />}
			{detail && run && result && <section className="schedule-detail">
				<section className="automation-heading" data-anchor="result">
					<div className="automation-line"><StatusLine result={result === "Completed" ? "Outcome unknown" : result}
						note={!!run.revision ? "v" + run.revision : undefined} /><small>{elapsed(run)}</small></div>
					<strong>{interaction ? "Approval denied" : blocked ? "Launch blocked before a session started" :
						run.held ? "Held when paused" : error?.split("\n")[0].slice(0, 180) ||
						(result === "Running" ? "Agent working" : settings?.displayName || name || "Run " + pin.id)}</strong>
					<small>{join(scheduleClock(settings?.timezone || "UTC")(run.scheduledFor), settings?.timezone || "UTC", runOrigin(run))}</small>
				</section>
				{blocked && error && <p className="schedule-error">{error.split("\n")[0].slice(0, 180)}</p>}
				{run.held && <p>Release using the current settings or skip this run permanently. Scheduled work waits until you resume.</p>}
				{result === "Cancelled" && <p>This attempt ended. Earlier actions may have completed.</p>}
				{result === "Running" && <p>Results will appear when the agent finishes.</p>}
				{result === "Completed" && <p>Session ended. Original outcome unknown.</p>}
				{run.stage && run.stage !== "completed" && <p>Stage · {capitalise(run.stage)}</p>}
				{turn && !finished && <p>Agent outcome · {capitalise(turn.outcome)}. The run has not finished.</p>}
				{edit && result === "Failed" && <button className="ghost" onClick={edit}>Review automation settings</button>}
				{interaction && <p>{denied}</p>}
				{settings?.draftGrant && run.markPendingOverride != null && <p>{runDraftPermission(settings, run)}</p>}
				{grantNotice && <p className="request-notice">{grantNotice}</p>}
				<Proposals key={JSON.stringify([run.id, settings?.draftGrant?.projectId])} detail={detail}
					hostId={draftHostId} nav={nav} client={query.verified ? client : undefined} />
				{!!detail.drafts?.length && settings && <details className="automation-expand">
					<summary>Permission at creation</summary>
					<VersionFacts row={settings} run={run} effective={turn?.effectiveApprovalMode} />
				</details>}
				{retry && <>
					<strong>Retry of {run.retryOf} · {retry.priorStatus}</strong>
					<p>{retry.priorEffects} · {retry.priorArtifactCount} registered artifacts</p>
					<p>Changes since v{retry.originalRevision} · {retry.changedFields.join(", ") || "None"}</p>
					<button className="ghost" onClick={e => nav.open({ ...target, run: { id: retry.originalRunId, revision: retry.originalRevision,
						scheduledFor: retry.originalScheduledFor } }, e.currentTarget)}>Original run · {retry.originalRunId}</button>
				</>}
				{answer ? <>
					<article className="markdown-body"><FileMarkdown anchor="answer"
						text={long && !full ? answer.slice(0, 240).split("\n", 4).join("\n").trimEnd() + "…" : answer} /></article>
					{long && <button className="ghost" aria-expanded={full} onClick={() => readAll(!full)}>
						{full ? "Collapse answer" : turn.truncated ? "Read saved answer" : "Read full answer"}</button>}
				</> : finished && <small>No answer recorded.</small>}
				{turn?.truncated && <p>The host saved only part of this answer.</p>}
				{setup && <p className="schedule-error">{setup}</p>}
				<RunLinks row={run} project={owner} client={query.verified ? client : undefined} open={nav.open} files={reports(turn?.artifacts, run, settings?.checkpointName)} />
				{merge && <p className="merged">Merged · {merge}</p>}
				<ConversationEvidence run={run} settings={settings} />
				<FileEvidence run={run} name={settings?.checkpointName} reader={savedFileReader(query.verified ? client : undefined, owner, evidence.open)} />
				{run && <LinearEvidence evidence={frozenLinear(run, detail.brief)} />}
				{settings?.trigger?.source === linearSource && <small className="schedule-prompt">{linearRule(settings.trigger)}</small>}
				{attempt && <div className="schedule-prompt attempt-reference">{attempt}</div>}
				<strong>Run details</strong>
				{!settings && <p>Historical settings unavailable. The original model and instructions are unknown.</p>}
				{(detail.brief || settings) && <button className="task-row secondary" data-anchor="brief" onClick={() => show(true)}>
					<FileText />{detail.brief ? "Agent brief" : "Saved instructions"}{!!run.revision && " · v" + run.revision}</button>}
				<details className="automation-expand" open={timeline} onToggle={e => toggleTimeline(e.currentTarget.open)}>
					<summary><History />What happened</summary>
					<Timeline {...detail} />
				</details>
				{!!run.repositories?.length && <details className="automation-expand" open={commits} onToggle={e => toggleCommits(e.currentTarget.open)}>
					<summary>Pinned base commits</summary>
					<Checkouts project={owner} rows={run.repositories} pinned />
				</details>}
				<Disclosure technical open={diagnostics} toggle={() => expand(!diagnostics)}>
					<dl className="review-facts">
						<Fact icon={History} name="Run ID">{run.id}</Fact>
						<Fact icon={Clock} name="Scheduled">{run.scheduledFor}</Fact>
						{run.sessionId && <Fact icon={MessageSquare} name="Session ID">{run.sessionId}</Fact>}
						{run.stage && <Fact icon={History} name="Stage">{run.stage}</Fact>}
					</dl>
					{settings?.rrule && <p className="schedule-prompt">{settings.rrule}</p>}
					{run.errorMessage && <p className="schedule-prompt">{run.errorMessage}</p>}
					{turn?.error && turn.error !== run.errorMessage && <p className="schedule-prompt">{turn.error}</p>}
				</Disclosure>
				{brief && <Sheet title="Agent brief" subtitle={join(host.label, !!run.revision && "Version " + run.revision)}
					close={() => show(false)} actions={<button onClick={() => show(false)}>Done</button>}>
					{settings && <VersionFacts row={settings} run={run} effective={turn?.effectiveApprovalMode} />}
					{merge && <p className="merged">Merged · {merge}</p>}
					<ConversationEvidence run={run} settings={settings} />
					<FileEvidence run={run} name={settings?.checkpointName} />
					{settings && settings.prompt !== detail.brief && <><strong>Saved instructions</strong>
						<div className="schedule-prompt">{settings.prompt}</div></>}
					{detail.brief ? <><strong>{turn ? "Prompt as run" : "Prepared prompt"}</strong>
						<div className="schedule-prompt">{detail.brief}</div></> : <small>Full launch prompt unavailable.</small>}
				</Sheet>}
			</section>}
		</ReadingPane>
		{detail && <div className="automation-footer">{controls?.(detail, query.verified && !query.loading)}</div>}
		{evidence.viewer}
	</>;
}

// Attributed receipts share the pinned destination. Subscribe once, and
// only while a verified item needs the queue's current running state.
function Proposals({ detail, hostId, client, nav }: {
	detail: AutomationDetailRecord; hostId?: string; client?: PairedClient; nav: Navigation;
}) {
	const project = detail.settings?.draftGrant?.projectId ?? "";
	const [waiting, setWaiting] = useState(0);
	const queue = useLive(waiting ? client : undefined, project, "proposal-queue",
		async (api, signal) => (await readQueue(api, project, signal)).queue.running);
	useRefreshRead(queue.refreshIfIdle);
	return <DraftReceipts detail={detail} hostId={hostId}>{receipt =>
		<Proposal {...{ receipt, nav, client, setWaiting }} running={queue.verified && !queue.loading ? queue.value : undefined} />
	}</DraftReceipts>;
}

function Proposal({ receipt, client, nav, running, setWaiting }: {
	receipt: Receipt; client?: PairedClient; nav: Navigation; running?: boolean; setWaiting: React.Dispatch<React.SetStateAction<number>>;
}) {
	const { projectId, itemId } = receipt;
	const query = useLive(client, projectId, JSON.stringify(["proposal", receipt.runId, itemId]),
		(api, signal) => readItem(api, projectId, itemId, signal));
	useRefreshRead(query.refreshIfIdle);
	const item = query.value;
	const status = item && currentDraft(receipt, item);
	const waiting = !!(query.verified && status && item && queueWait(item));
	useLayoutEffect(() => {
		if (!waiting) return;
		setWaiting(count => count + 1);
		return () => setWaiting(count => count - 1);
	}, [waiting, setWaiting]);
	if (!client) return <p>Refresh the run to check the current work item.</p>;
	if (query.error) return <><p role="alert">{query.error.status === 403 ? "Access denied." : "Couldn’t check this work item."}</p>
		<button className="ghost" onClick={query.refresh}>Retry item</button></>;
	if (!query.verified || item === undefined) return <p role="status">Checking work item…</p>;
	if (item === null) return <p className="hint">{deletedDraft}</p>;
	const changed = changedDraft(receipt, item);
	const wait = queueWait(item, running);
	if (!status) return <p role="alert">Couldn’t verify this item’s origin.</p>;
	return <>
		{!query.loading && wait && <p className="hint">{wait}</p>}
		{!query.loading && changed && <small>{changed}</small>}
		<button className="task-row secondary" data-anchor={"proposal-" + itemId} data-created={item.createdAt}
			aria-disabled={query.loading} onClick={e => {
				if (!client.signal.aborted && !query.loading && query.continuity === client.continuity)
					nav.open(itemRoute(item), e.currentTarget, projectId);
			}}>
			<ListChecks /><span>{itemTitle(item)}<small>{status}</small>Open work item</span><ChevronRight />
		</button>
	</>;
}
