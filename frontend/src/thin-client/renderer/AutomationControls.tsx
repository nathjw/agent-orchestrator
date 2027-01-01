import { conversationIssue, supportsContext } from "../../../../packages/product-ui/src/schedule-conversation";
import { PendingSwitch, useDraftAccess } from "./AutomationDrafts";
import { pendingSupported, pendingUnavailable, launchPending, runChoice, pausedLane } from "../../../../packages/product-ui/src/schedule-drafts";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useLayoutEffect, useRef, useState } from "react";
import { create } from "zustand";
import { saveFailed } from "../../../../packages/product-ui/src/schedule-file";
import { checkpointActions, actionLabels, changed, controlConflict, decision, effects, launches, matches, runActions, unknownResult, type Action, type Decision } from "../../../../packages/product-ui/src/automation-control";
import { AttemptReview } from "../../../../packages/product-ui/src/AttemptReview";
import { launchDraftAccess, workspaceIssue } from "../../../../packages/product-ui/src/schedule-workspace";
import { ConfirmDialog } from "../../renderer/components/ConfirmDialog";
import { Button } from "../../renderer/components/ui/button";
import type { RemoteHost } from "../../renderer/lib/remote-hosts";
import { AgentSummary, modelSummary } from "./AutomationAgent";
import { canToggle, policyError, previewInput, startEditing, supported } from "./automation-draft";
import { controlAutomation, currentConnection, runDetailOptions, SaveRejected, useAutomationPreview,
	type Automation, type Capabilities, type HistoryRun, type RunDetail } from "./automation-queries";
import type { useAutomationAgent } from "./useAutomationAgent";

const usePending = create<Record<string, Decision | undefined>>(() => ({}));

type Props = {
	host: RemoteHost; item: Automation; caps: Capabilities; enabled: boolean; sourceUnavailable?: boolean;
	recheckCapabilities: () => Promise<Capabilities | undefined>;
	selection: ReturnType<typeof useAutomationAgent>; context?: boolean; checkpointRun?: RunDetail["run"]; detail?: RunDetail;
	inspect?: (run: HistoryRun) => void; edit?: () => void;
};

export function AutomationControls({ host, item, caps, enabled, sourceUnavailable, selection, detail, context, checkpointRun, inspect, edit, recheckCapabilities }: Props) {
	const run = checkpointRun ?? detail?.run;
	const checkpoint = context || run && saveFailed(run);
	const scope = JSON.stringify([host.hostId, host.url, item.id, item.createdAt, run?.id, !!checkpoint]);
	const pending = usePending(state => state[scope]);
	const cache = useQueryClient();
	const [review, show] = useState<{ request: Decision; identity: string }>();
	const [error, report] = useState("");
	const [busy, setBusy] = useState(false);
	const [redeliver, retry] = useState(false);
	const checking = !!pending && !redeliver;
	const lock = useRef(false);
	const active = useRef(false);
	useLayoutEffect(() => {
		active.current = true;
		return () => { active.current = false; };
	}, []);
	const identity = JSON.stringify([host.revision, item.checkpointGeneration, checkpoint ? [] : [caps.markPending, selection.loginKey, selection.model?.id, modelSummary(selection), selection.choice?.memoryKey]]);
	const request = review?.request;
	const action = request?.action;
	const launch = !!action && launches(action);
	const override = request?.body.markPendingOverride;
	const permission = launchPending(caps, launch && item.enabled ? item.draftGrant : undefined, action, override);
	function setPending(on: boolean) {
		if (!review || !item.draftGrant || !permission.manual || pending || busy) return;
		const { request } = review;
		show({ ...review, request: { ...request, body: { ...request.body, markPendingOverride: runChoice(item.draftGrant, on) } } });
	}
	const event = !!item.trigger && item.trigger.kind !== "timer";
	const preview = useAutomationPreview(host, launch && !checking && !event && selection.valid && canToggle(item)
		? { ...previewInput(startEditing(caps, item), caps), ...permission.preview } : undefined, item);
	const { draftGrant, instructions } = launchDraftAccess(item, action, run, preview.data, override);
	const prior = run?.retryContext;
	const originalQuery = useQuery({
		...runDetailOptions(host, item, { id: prior?.originalRunId ?? "", scheduledFor: prior?.originalScheduledFor ?? "",
			revision: prior?.originalRevision, status: "pending" }),
		enabled: enabled && !!prior && action === "retry" && !checking,
	});
	const original = prior ? originalQuery.data : detail;
	const regular = caps.runControls && caps.runDetail;
	const archived = !!item.archivedAt;
	const available: Action[] = checkpoint ? (supportsContext(caps) ? checkpointActions(item, run) : [])
		: !regular ? []
		: run ? runActions(run, archived, !!detail?.settings && (!run.retryOf || !!prior), !!detail?.turn)
		: archived ? ["restore"] : ["run-now", "archive"];
	const actions = sourceUnavailable && !checkpoint ? available.filter(a => !launches(a)) : available;
	const access = useDraftAccess(host, caps, item.projectId, launch && !checking ? draftGrant : undefined);
	const issue = access.issue || selection.problem || conversationIssue(selection.choice, item, item) || workspaceIssue(caps, item.projectId, item.projectId);
	const outdated = request && (request.automationId !== item.id || request.createdAt !== item.createdAt || request.runId !== run?.id ||
		request.body.expectedGeneration !== undefined && request.body.expectedGeneration !== (item.checkpointGeneration ?? 0) ||
		request.body.expectedRevision !== item.revision || request.body.expectedAttempt !== run?.attemptCount ||
		!actions.includes(request.action));
	const stale = outdated || request && (launch || checkpoint) && review.identity !== identity;
	const ready = !permission.unavailable && enabled && !stale && !error && (!launch || !issue && !access.checking && selection.ready && (event || preview.data && !preview.isError && !preview.isFetching)
		&& (action !== "retry" || original?.settings && !originalQuery.error));
	const refresh = () => cache.invalidateQueries({ queryKey: ["automations", host.hostId, host.url, host.revision] });
	async function submit(check: boolean) {
		if (!request || lock.current || !currentConnection(host) || !check && !ready) return;
		lock.current = true;
		setBusy(true);
		report("");
		try {
			if (!check && launch && (!await selection.recheckLogin() || selection.recheckDefaults && !await selection.recheckDefaults())) {
				report("Could not verify the reviewed login or project defaults. Review settings first.");
				return;
			}
			if (!check && checkpoint && !supportsContext(await recheckCapabilities().catch(() => undefined))) {
				report("Could not verify run context support. Refresh the host settings.");
				return;
			}
			if (!check && launch && (item.useMemories || draftGrant)) {
				const fresh = await recheckCapabilities().catch(() => undefined);
				if (permission.recheck && !pendingSupported(fresh, draftGrant)) {
					report(pendingUnavailable);
					return;
				}
				const problem = await access.recheck(fresh);
				if (problem) { report(problem); return; }
				const agent = fresh?.agents?.find(a => a.harness === item.harness);
				if (!fresh?.runControls || !fresh.runDetail || !supported(fresh) || workspaceIssue(fresh, item.projectId, item.projectId) ||
					item.useMemories && (!agent?.memoryKey || agent.memoryKey !== selection.choice?.memoryKey) || policyError(agent, item)) {
					report("Could not verify the reviewed memory source and agent. Review settings before launching.");
					return;
				}
			}
			if (!active.current || !currentConnection(host)) return;
			usePending.setState({ [scope]: request });
			const receipt = await controlAutomation(host, request, check);
			if (!matches(request, receipt)) {
				report(check ? "No matching confirmation yet." : "");
				return;
			}
			usePending.setState({ [scope]: undefined });
			if (!active.current) return;
			show(undefined);
			if (caps.runDetail && "run" in receipt && receipt.run) inspect?.(receipt.run);
		} catch (cause) {
			if (cause instanceof SaveRejected && !check && (!pending || controlConflict(cause.code))) {
				usePending.setState({ [scope]: undefined });
				report(cause.message);
			}
		} finally {
			retry(false);
			lock.current = false;
			setBusy(false);
			void refresh();
		}
	}
	function open(request: Decision) {
		report("");
		retry(false);
		show({ request, identity });
		if (launches(request.action) && !pending) {
			selection.refresh();
			void selection.refreshCapabilities();
		}
	}
	return <>
		{pending ? <Button variant="secondary" onClick={() => open(pending)}>Check status</Button> :
			actions.map(a => <Button key={a} variant={a === "archive" ? "quiet" : "secondary"}
				disabled={!enabled || launches(a) && (!selection.ready || !!issue)} onClick={() => open(decision(a, item, run))}>
				{actionLabels[a]}</Button>)}
		{run?.stopRequested && !["cancelled", "failed", "completed"].includes(run.status) && <>
			<p role="status">Stop requested. Waiting for the host to verify the outcome.</p>
			{!pending && <Button variant="quiet" onClick={() => void refresh()}>Check status</Button>}
		</>}
		{!checkpoint && run && edit && run.status === "failed" && <Button variant="quiet" onClick={edit}>Review automation settings</Button>}
		{request && action && <ConfirmDialog open title={checking && !busy ? "Checking the host" : actionLabels[action] + (run ? " " + run.id : " · " + item.displayName)}
			description={host.label + " · " + item.displayName + " · v" + request.body.expectedRevision}
			confirmLabel={checking && !busy ? "Check status" : actionLabels[action]} busy={busy} confirmDisabled={!checking && !ready}
			cancelLabel={checking ? "Close" : "Cancel"} onOpenChange={value => { if (!value) show(undefined); }}
			onConfirm={() => void submit(checking)} error={error || (!checking && stale ? changed : undefined)}>
			<div className="space-y-3 select-text [overflow-wrap:anywhere]">
				{checkpoint && <p>{item.checkpointName || "Conversation"} · Generation {request.body.expectedGeneration}</p>}
				{request.runId && <p>{request.runId} · Attempt {request.body.expectedAttempt} · {request.scheduledFor}</p>}
				{checking ? <>
					<p role="status">{unknownResult}</p>
					<p>{actionLabels[action]} · {request.body.requestId}</p>
					{error && !busy && (outdated ? <Button variant="secondary" onClick={() => { usePending.setState({ [scope]: undefined }); show(undefined); }}>Dismiss outdated request</Button> :
						!stale && <Button variant="secondary" onClick={() => { report(""); retry(true); }}>Review same request</Button>)}
				</> : <>
					{redeliver && <p>Sending the same request ID will recover the original receipt or apply the action once if it never reached the host.</p>}
					{action === "stop" && run?.sessionId && <p>Linked session · {run.sessionId}</p>}
					{action === "retry" && detail && (original?.settings && !originalQuery.error
						? <AttemptReview previous={detail} original={original} current={{ ...item, draftGrant }} />
						: <p>{originalQuery.error ? "Original evidence unavailable." : "Checking original evidence…"}</p>)}
					{launch && <>
						<strong>Run settings · v{item.revision}</strong>
						<p className="whitespace-pre-wrap">{item.prompt}</p>
						{access.paused && <p className="text-warning">{pausedLane}</p>}
						{event && action === "run-now" && <p className="rounded-md bg-interactive-active p-3">Manual input · No event is supplied. This run skips the filters and leaves the poll position and future matches unchanged.</p>}
						{permission.manual && item.draftGrant && <PendingSwitch
							saved={item.draftGrant} on={!!draftGrant?.markPending} disabled={!!pending || busy || !!issue} change={setPending} />}
						{permission.unavailable && <p role="alert">{pendingUnavailable}</p>}
						<AgentSummary manual={event && action === "run-now"} agent={{ ...item, draftGrant }} modelLabel={modelSummary(selection)} projectId={item.projectId}
							repositories={preview.data?.repositories} instructions={instructions} account={selection.accountLabel} />
						{(issue || preview.error) && <p role="alert">{issue || preview.error?.message}</p>}
					</>}
					<p className="rounded-md bg-muted p-3">{event && action === "run-now" ? (item.enabled ? "Polling settings stay unchanged." : "Stays paused.") + " If another run is busy, this one waits." : effects(action, item)}</p>
					{edit && (issue || error) && <Button variant="quiet" onClick={() => { show(undefined); edit(); }}>Edit definition</Button>}
				</>}
			</div>
		</ConfirmDialog>}
	</>;
}
