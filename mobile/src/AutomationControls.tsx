import { linearSource } from "../../packages/product-ui/src/linear-source";
import { conversationIssue, nextConversation } from "../../packages/product-ui/src/schedule-conversation";
import { triggerGuard } from "./automationEvents";
import { recheckGrant, PendingSwitch, useDraftAccess } from "./AutomationDrafts";
import { draftPermission, pendingSupported, pendingUnavailable, launchPending, runChoice, pausedLane } from "../../packages/product-ui/src/schedule-drafts";
import { useLayoutEffect, useRef, useState } from "react";
import { AttemptReview } from "../../packages/product-ui/src/AttemptReview";
import { nextFile, reportsPolicy, saveFailed } from "../../packages/product-ui/src/schedule-file";
import { checkpointActions, actionLabels, changed, controlConflict, decision, effects, findReceipt, launches, matches, newRun, runActions, unknownResult,
	type Action, type Decision } from "../../packages/product-ui/src/automation-control";
import { conversationSummary, disposable, launchDraftAccess, workspaceFields, workspaceIssue } from "../../packages/product-ui/src/schedule-workspace";
import { historyPage, readAutomation, readRun, validRun, type Schedule } from "./automationModel";
import { useSchedulePreview } from "./AutomationEditor";
import { LaunchFacts } from "./AutomationVersions";
import { Checkouts } from "./ScheduleSettings";
import { HostError, type Automation, type AutomationCapabilities, type AutomationDetailRecord, type PairedClient, type WriteGuard } from "./client";
import { useLive, useWriteState } from "./discovery";
import { capabilities, selectionOf } from "./schedule";
import type { ScheduledAgent } from "./scheduledAgent";
import type { Navigation } from "./Shell";
import { Sheet } from "./Surface";
import { Archive, ArchiveRestore, Play } from "lucide-react";
import { HeaderOptions } from "./Header";
import { useView } from "./Workspace";

function sendControl(api: PairedClient, d: Decision, guard: WriteGuard, signal: AbortSignal) {
	const { action, automationId, runId, body } = d;
	const owner = { automationId, body };
	if (action === "reset-checkpoint") return api.write("resetAutomationCheckpoint",
		{ automationId, body: { ...body, expectedGeneration: body.expectedGeneration! } }, guard, signal);
	if (action === "archive") return api.write("archiveAutomation", owner, guard, signal);
	if (action === "restore") return api.write("restoreAutomation", owner, guard, signal);
	if (action === "run-now") return api.write("runAutomationNow", owner, guard, signal);
	if (!runId || body.expectedAttempt === undefined) throw new Error("Missing attempt");
	const args = { automationId, runId, body: { ...body, expectedAttempt: body.expectedAttempt } };
	if (action === "retry-finalization") return api.write("retryAutomationFinalization",
		{ ...args, body: { ...args.body, expectedGeneration: body.expectedGeneration! } }, guard, signal);
	if (action === "skip") return api.write("skipAutomationRun", { ...args, body: { ...args.body, reason: body.reason! } }, guard, signal);
	if (action === "stop") return api.write("stopAutomationRun", args, guard, signal);
	if (action === "retry") return api.write("retryAutomationRun", args, guard, signal);
	return api.write("releaseAutomationRun", args, guard, signal);
}

async function checkControl(client: PairedClient, target: Schedule, d: Decision, signal: AbortSignal) {
	if (newRun(d.action)) {
		return { run: await findReceipt(d, cursor => historyPage(client, signal, cursor, d.automationId)) };
	}
	if (!d.runId) return { automation: await readAutomation(client, signal, target) };
	const { body } = await client.read("getAutomationRun", { automationId: d.automationId, runId: d.runId }, signal);
	return { run: body.run };
}

export function AutomationControls({ menuOnly, caps, client, row, target, nav, agent, detail, regular, detailed, contextSupport, context, checkpointRun, host, edit, current, sourceUnavailable }: {
	menuOnly?: boolean; caps?: AutomationCapabilities; sourceUnavailable: boolean;
	client?: PairedClient; row: Automation; target: Schedule; nav: Navigation; agent: ScheduledAgent;
	regular: boolean; detailed: boolean; contextSupport: boolean; context?: boolean; checkpointRun?: AutomationDetailRecord["run"]; detail?: AutomationDetailRecord; host: string; edit?: () => void; current: boolean;
}) {
	const run = checkpointRun ?? detail?.run;
	const checkpoint = context || run && saveFailed(run);
	const conversation = conversationSummary(row);
	const scope = { project: "", form: checkpoint ? "automation/checkpoint" : "automation/control", instance: row.id, version: row.createdAt, agent: run?.id };
	const [pending, save] = useView<Decision | undefined>(scope, "request", undefined);
	const [review, show] = useState<{ request: Decision; identity: string; source: HTMLButtonElement }>();
	const [error, report] = useState("");
	const [busy, setBusy] = useState(false);
	const [redeliver, retry] = useState(false);
	const checking = !!pending && !redeliver;
	const lock = useRef<AbortController | null>(null);
	useLayoutEffect(() => () => lock.current?.abort(), [client]);
	const identity = (action: Action) => JSON.stringify([client?.scope.handle, client?.scope.generation, client?.continuity, row.checkpointGeneration,
		...(launches(action) ? [caps?.markPending, agent.current?.resolved, agent.current?.device, agent.memory.key] : [])]);
	const request = review?.request;
	const action = request?.action;
	const launch = !!action && launches(action);
	const override = request?.body.markPendingOverride;
	const permission = launchPending(caps, launch && row.enabled ? row.draftGrant : undefined, action, override);
	function setPending(on: boolean) {
		if (!review || !row.draftGrant || !permission.manual || pending || busy) return;
		const { request } = review;
		show({ ...review, request: { ...request, body: { ...request.body, markPendingOverride: runChoice(row.draftGrant, on) } } });
	}
	const connection = useWriteState(client);
	const enabled = connection === "ready" && current;
	// A release may already have changed the revision pinned by the inspector.
	const canCheck = connection !== "offline" && !!pending && pending.body.requestId === request?.body.requestId;
	const event = row.trigger?.kind === "event";
	const preview = useSchedulePreview(launch && !event && !checking && agent.canPreview ? client : undefined, row.revision, row.timezone,
		{ ...selectionOf(row), ...workspaceFields(row.projectId), ...permission.preview, count: 1, automationId: row.id }, row.checkpointGeneration);
	const { draftGrant, instructions } = launchDraftAccess(row, action, run, preview.value, override);
	const prior = run?.retryContext;
	const evidence = useLive(prior && action === "retry" && !checking ? client : undefined, target.projectId,
		JSON.stringify([target.automationId, prior]), (api, signal) => readRun(api, signal, target, {
			id: prior!.originalRunId, scheduledFor: prior!.originalScheduledFor, revision: prior!.originalRevision,
		}), { watch: false });
	const original = prior ? evidence.verified && evidence.value : detail;
	const available: Action[] = checkpoint ? (contextSupport ? checkpointActions(row, run) : [])
		: !regular ? []
		: run ? runActions(run, !!row.archivedAt, !!detail?.settings && (!run.retryOf || !!prior), !!detail?.turn)
		: row.archivedAt ? ["restore"] : ["run-now", "archive"];
	// Checkpoint recovery uses captured state and never launches work from the trigger.
	const actions = sourceUnavailable && !checkpoint ? available.filter(a => a === "stop" || a === "archive") : available;
	const outdated = request && (request.automationId !== row.id || request.createdAt !== row.createdAt || request.runId !== run?.id ||
		request.body.expectedGeneration !== undefined && request.body.expectedGeneration !== (row.checkpointGeneration ?? 0) ||
		request.body.expectedRevision !== row.revision || request.body.expectedAttempt !== run?.attemptCount ||
		!actions.includes(request.action));
	const stale = outdated || request && (review.identity !== identity(request.action));
	const access = useDraftAccess(client, caps, row.projectId, launch && !checking ? draftGrant : undefined);
	const ready = !permission.unavailable && !access.issue && !access.checking && enabled && !stale && !error && (!launch || agent.valid && (event || preview.verified) && (action !== "retry" || original && original.settings));
	async function submit(check: boolean) {
		if (!request || !client || lock.current || !(check ? canCheck : ready)) return;
		if (request.automationId !== row.id || request.createdAt !== row.createdAt || request.runId !== run?.id) return;
		const control = new AbortController();
		const { signal } = control;
		lock.current = control;
		setBusy(true);
		report("");
		const guard = launch ? triggerGuard(client, row.projectId, undefined, draftGrant?.projectId) : client.guard("", []);
		let sent = false;
		try {
			if (!check) {
				const fresh = await capabilities(client, signal, row.projectId);
				if (permission.recheck && !pendingSupported(fresh.author, draftGrant)) {
					report(pendingUnavailable);
					return;
				}
				if ((checkpoint ? !fresh.context : !fresh.runControls) || launch && (!fresh.author || conversationIssue(fresh.author.agents.find(a => a.harness === row.harness), row, row) || workspaceIssue(fresh.author, row.projectId, row.projectId) ||
					draftGrant && await recheckGrant(client, signal, fresh.author, row.projectId, draftGrant) || !await agent.recheck(client, fresh.author, signal)) || !guard.current()) {
					report("Couldn’t verify the saved login, settings or host support. Review the definition.");
					agent.refresh();
					return;
				}
				save(request);
				sent = true;
			}
			const receipt = check ? await checkControl(client, target, request, signal) : (await sendControl(client, request, guard, signal)).body;
			if (client.signal.aborted || signal.aborted || guard.continuity !== client.continuity) return;
			const result = receipt.run;
			if (!matches(request, receipt) || result && !validRun(result)) {
				report(check ? "No matching confirmation yet." : "");
				return;
			}
			save(undefined);
			show(undefined);
			if (result && detailed) {
				const { id, revision, sessionId, scheduledFor } = result;
				const route = { ...target, run: { id, revision, sessionId, scheduledFor } };
				if (id === target.run?.id) nav.replace(route);
				else nav.open(route);
			} else if (result) nav.confirmed("Checkpoint saved");
			else nav.confirmed(request.action === "reset-checkpoint" ? "Run context cleared" : request.action === "archive" ? "Automation archived" : "Restored paused");
		} catch (cause) {
			if (signal.aborted || client.signal.aborted || guard.continuity !== client.continuity) return;
			const rejected = cause instanceof HostError && (cause.status === 501 ||
				cause.status >= 400 && cause.status < 500 && cause.status !== 408 || cause.failure === "STALE");
			const conflict = sent && cause instanceof HostError && cause.status === 409 && controlConflict(cause.body?.code);
			if (!check && (pending ? conflict : !sent || rejected)) {
				save(undefined);
				report(cause instanceof HostError && cause.status === 409 ? changed :
					cause instanceof HostError && cause.body?.message || "Request declined. Check the saved settings.");
			}
		} finally {
			retry(false);
			guard.dispose();
			setBusy(false);
			lock.current = null;
			client.invalidate();
		}
	}
	const close = () => { if (!lock.current) show(undefined); };
	function open(source: HTMLButtonElement, request: Decision) {
		report("");
		retry(false);
		show({ source, request, identity: identity(request.action) });
	}
	function command(a: Action) {
		const menu = a === "archive";
		return <button key={a} className={menu ? "ghost danger" : launches(a) || a === "restore" ? undefined : "secondary"}
			disabled={!enabled || launches(a) && !agent.valid}
			onClick={e => open(e.currentTarget, decision(a, row, run))}>
			{menu ? <Archive /> : a === "run-now" ? <Play /> : a === "restore" && <ArchiveRestore />}{actionLabels[a]}
		</button>;
	}
	const visible = actions.filter(a => a !== "archive");
	const status = run?.stopRequested && !["failed", "cancelled", "completed"].includes(run.status);
	return <>
		{status && <>
			<p role="status">Stop requested. Waiting for the host to verify the outcome.</p>
			{!pending && <button className="ghost" onClick={() => client?.invalidate()}>Check status</button>}
		</>}
		{!pending && actions.includes("archive") && <HeaderOptions more>{command("archive")}</HeaderOptions>}
		{!menuOnly && (pending || !!visible.length) && <div className="invocation-actions">
			{pending ? <button className="secondary" onClick={e => open(e.currentTarget, pending)}>Check status</button> :
				visible.map(command)}
		</div>}
		{review && action && request && <Sheet back title={checking && !busy ? "Checking the host" : actionLabels[action]}
			subtitle={host} close={close} dismissDisabled={busy} returnFocus={review.source}
			actions={<><button className="secondary" disabled={busy} onClick={close}>{checking ? "Close" : "Cancel"}</button>
				<button disabled={busy || !(checking ? canCheck : ready)} onClick={() => void submit(checking)}>
					{busy ? "Checking…" : checking ? "Check status" : actionLabels[action]}</button></>}>
			<strong>{row.displayName} · v{request.body.expectedRevision}</strong>
			{checkpoint && <p>{row.checkpointName || "Conversation"} · Generation {request.body.expectedGeneration}</p>}
			{request.runId && <p>{request.runId} · Attempt {request.body.expectedAttempt} · {request.scheduledFor}</p>}
			{checking ? <>
				<p role="status">{unknownResult}</p>
				<p>{actionLabels[action]} · {request.body.requestId}</p>
				{error && !busy && (outdated ? <button className="secondary" onClick={() => { save(undefined); show(undefined); }}>Dismiss outdated request</button> :
					!stale && <button className="secondary" onClick={() => { report(""); retry(true); }}>Review same request</button>)}
			</> : <>
				{action === "run-now" && event ?
					<small>{!row.enabled ? "Polling stays paused." : row.trigger?.source === linearSource ?
						"This run leaves polling unchanged." : "Listening stays on."} If another run is busy, this one waits.</small> :
					<p className="hint">{effects(action, row)}</p>}
				{redeliver && <p>Sending the same request ID will recover the original receipt or apply the action once if it never reached the host.</p>}
				{action === "stop" && run?.sessionId && <p>Linked session · {run.sessionId}</p>}
				{action === "retry" && detail && (original && original.settings ? <AttemptReview previous={detail} original={original} current={{ ...row, draftGrant }} />
					: <p>{evidence.error ? "Original evidence unavailable." : "Checking original evidence…"}</p>)}
				{launch && <>
					{event && action === "run-now" && <>
						<strong>Manual input</strong>
						<p className="hint">Run once with the saved instructions. No task event is attached. The poll position and future matches stay unchanged.</p>
					</>}
					<strong>Run settings</strong>
					<dl className="review-facts"><LaunchFacts row={row} agent={agent} effective={agent.policy.effective} /></dl>
					<strong>{row.projectId ? "Project · " + row.projectId : "No repository · New temporary folder"}</strong>
					{permission.manual && row.draftGrant && <PendingSwitch
						saved={row.draftGrant} on={!!draftGrant?.markPending} disabled={!!pending || busy || !!access.issue} change={setPending} />}
					{permission.unavailable && <p role="alert">{pendingUnavailable}</p>}
					<p>{draftPermission(draftGrant)}</p>
					{access.issue && <p role="alert">{access.issue}</p>}
					{access.paused && <p className="hint">{pausedLane}</p>}
					<p>Automatic publishing, Auto Review and Auto Merge off. {disposable}</p>
					<details className="automation-expand">
						<summary>Review full settings</summary>
						<p className="schedule-prompt">{row.prompt}</p>
						<Checkouts project={row.projectId} rows={preview.value?.repositories} />
						<p>Saved file · {nextFile(row)}</p>
						<small>{reportsPolicy}</small>
						<p><strong>{conversation.title}</strong> · {conversation.detail} {nextConversation(row, row.latestRun)}</p>
						{instructions && <><strong>Added by AO</strong><p className="schedule-prompt">{instructions}</p></>}
					</details>
					{(agent.issue || preview.error) && <p role="alert">{agent.issue || preview.error?.body?.message || "Couldn’t verify settings."}</p>}
				</>}
				{stale && <p role="alert">{changed}</p>}
				{edit && (agent.issue || error) && <button className="ghost" onClick={() => { close(); edit(); }}>Edit definition</button>}
			</>}
			{error && <p role="alert">{error}</p>}
		</Sheet>}
	</>;
}
