import { frozenLinear } from "../../../../packages/product-ui/src/linear-source";
import { LinearEvidence } from "../../../../packages/product-ui/src/LinearPicker";
import { frozenAttempt } from "../../../../packages/product-ui/src/workflow-source";
import { frozenMerge } from "../../../../packages/product-ui/src/automation-merge";
import { ConversationEvidence, FileEvidence } from "../../../../packages/product-ui/src/ScheduleContext";
import { staleGrant, runDraftPermission } from "../../../../packages/product-ui/src/schedule-drafts";
import { DraftReceipts } from "../../../../packages/product-ui/src/DraftReceipts";
import { Proposal } from "./AutomationReceipts";
import { reports, saveFailed, saveFailureLabel } from "../../../../packages/product-ui/src/schedule-file";
import { AutomationFile } from "./AutomationFile";
import { unexpectedApproval } from "../../../../packages/product-ui/src/automation-control";
import { setupFailure } from "../../../../packages/product-ui/src/schedule-workspace";
import { Repositories } from "./AutomationRepositories";
import { useQuery } from "@tanstack/react-query";
import { useContext } from "react";
import {
	Bot, CalendarClock, ChevronRight, CircleAlert, CircleCheck, CircleStop, Clock, FileText, History, MessageSquare,
} from "../../renderer/components/app-icons";
import { ArtifactFileView } from "../../renderer/components/ArtifactFileView";
import { formatDuration } from "../../renderer/components/SessionMemoryPanel";
import { Button } from "../../renderer/components/ui/button";
import {
	Dialog, DialogClose, DialogContent, DialogDescription, DialogTitle, DialogTrigger,
	settingsDialogBodyClass, settingsDialogContentClass, settingsDialogFooterClass, settingsDialogHeaderClass,
} from "../../renderer/components/ui/dialog";
import { Pressable } from "../../renderer/components/ui/pressable";
import { useHostConnection } from "../../renderer/hooks/useHostConnection";
import { agentLabel } from "../../renderer/lib/agent-options";
import type { RemoteHost } from "../../renderer/lib/remote-hosts";
import { referenceOwnerQuery, useArtifactReference } from "../../renderer/lib/use-artifact-reference";
import { cn } from "../../renderer/lib/utils";
import { STANDALONE_WORKSPACE_ID } from "../../renderer/types/workspace";
import { useArchivedProjects } from "./Archive";
import { runDetailOptions, terminal, type Automation, type HistoryRun, type Run, type RunDetail } from "./automation-queries";
import { eventSummary, Loading, ReadError, rowClass, schedule, time, timestamp } from "./AutomationShared";
import { memoryLabel, policyLabel } from "./automation-draft";
import { SavedSettings } from "./AutomationVersions";
import { InspectionMarkdown } from "./inspection-content";
import { RemoteHomeContext } from "./RemoteHome";

type Props = {
	host: RemoteHost;
	item: Automation;
	run: HistoryRun;
	linked: (item: Automation, run: Run) => void;
};

export function outcome(run: Run, detail?: RunDetail) {
	if (saveFailed(run)) return saveFailureLabel;
	if (run.held) return "Held";
	// Turn evidence can arrive while the worker is still being stopped or
	// its workspace reclaimed. Only the daemon can finish the run.
	if (!terminal(run)) return run.status === "pending" ? "Queued" : run.status === "spawning" ? "Launching" : "Running";
	if (run.status === "skipped") return "Skipped";
	if (detail?.turn?.outcome === "failed") return "Failed";
	if (run.status === "cancelled" || detail?.turn?.outcome === "cancelled") return "Cancelled";
	if (run.status === "failed") return "Failed";
	return detail?.turn?.outcome === "completed" && detail.turn.turnId && detail.turn.answer?.trim() ? "Succeeded" : "Completed";
}

const stages: Record<string, string> = {
	spawn: "Launch", provision: "Worker setup", ownership: "Session verification", adopt: "Session recovery",
	capture: "Saving the result", turn: "Agent turn", stop: "Stopping the worker", cleanup: "Workspace cleanup",
	completed: "Run finished",
};

export function launchFailed(run: Run) {
	return run.status === "failed" && (run.stage === "spawn" || run.stage === "provision");
}

function summary(run: Run, detail?: RunDetail) {
	if (launchFailed(run)) return run.stage === "provision" ? "Worker setup failed. No agent start was confirmed." : "Launch failed. The agent did not start.";
	switch (outcome(run, detail)) {
		case saveFailureLabel: return "The agent finished. The checkpoint could not be saved.";
		case "Skipped": return "This occurrence was skipped.";
		case "Cancelled":
			if (detail?.turn?.outcome === "cancelled") return "The assigned turn was cancelled. No successful result was recorded.";
			if (detail?.turn?.outcome === "completed") return run.checkpoint
				? "The run was cancelled after the worker finished. The checkpoint was not updated."
				: "The run was cancelled after the worker finished.";
			return "The run was cancelled.";
		case "Failed": return detail?.turn?.error || (run.errorMessage
			? "The run failed. See diagnostics for the recorded error." : "The run failed. No reason was recorded.");
		case "Completed": return "The session ended. The task outcome is unavailable.";
		case "Held": return "Release or skip this run before resuming the schedule.";
		case "Queued": return "Queued for launch on the host.";
		case "Launching": return "The host is preparing the session.";
		case "Running": return run.stage ? stages[run.stage] ?? run.stage : "The run is in progress.";
		case "Succeeded": return detail?.turn?.answer?.split("\n").find(line => line.trim())?.replace(/^#+\s*/, "").slice(0, 140);
	}
}

export function RunButton({ run, detail, inspect, overview }: {
	run: HistoryRun; detail?: RunDetail; inspect: (run: HistoryRun) => void; overview?: boolean;
}) {
	const label = outcome(run, detail);
	const Icon = label === "Succeeded" ? CircleCheck : (label === "Failed" || saveFailed(run)) ? CircleAlert : label === "Cancelled" ? CircleStop : Clock;
	const duration = timestamp(run.finishedAt) - timestamp(run.startedAt);
	const title = overview && label === "Succeeded" ? "View run" : summary(run, detail);
	return <Pressable data-row={"run-" + run.id} className={rowClass} onClick={() => inspect(run)}>
		<Icon className={cn("size-4 shrink-0", label === "Succeeded" ? "text-success" : (label === "Failed" || saveFailed(run)) ? "text-destructive" : "text-muted-foreground")} />
		<span className="min-w-0 flex-1">
			<span className="block truncate font-medium">{title}</span>
			<span className="block text-xs text-muted-foreground">
				{time(run.scheduledFor, detail?.settings?.timezone || "UTC", true)} · {label}{run.source && " · " + run.source}{label === "Completed" && " · Session ended"}{run.revision && " · v" + run.revision}
			</span>
		</span>
		{duration >= 0 && !launchFailed(run) && <span className="text-xs text-muted-foreground">{formatDuration(duration)}</span>}
		<ChevronRight className="size-4 shrink-0 text-muted-foreground" />
	</Pressable>;
}

// A retry or release can run a different definition with the original input.
// Read only display text from the matching frozen envelope, never a link.
function recordedEvent({ run, brief }: RunDetail) {
	if (!brief || run.source !== "event" && run.source !== "retry") return;
	try {
		const trigger = JSON.parse(brief)?.trigger;
		if (trigger?.runId !== run.id || trigger.automationId !== run.automationId || trigger.revision !== run.revision) return;
		const event = trigger.event;
		if (typeof event?.source !== "string" || typeof event.scope !== "string" || typeof event.id !== "string") return;
		return `Event input · ${event.source} · ${event.scope} · ${event.id}`;
	} catch {
		return undefined;
	}
}

function runInput(detail: RunDetail) {
	const { run } = detail;
	const issue = frozenLinear(run, detail.brief);
	if (issue) return "Linear · " + issue.key + " · Label added";
	const event = frozenAttempt(run, detail.brief) ?? frozenMerge(detail.brief, run) ?? recordedEvent(detail);
	if (event) return event;
	if (run.source === "retry") return "Retry input unavailable";
	if (run.source === "manual") return "No event input";
	if (run.releasedFrom) return "Released input unavailable";
	if (run.source === "event") return "Event input unavailable";
	return undefined;
}

function FrozenBrief({ detail, input }: { detail: RunDetail; input?: string }) {
	const { settings, brief, run } = detail;
	const label = run.releasedFrom ? "Released trigger" : run.source === "retry" ? "Retry trigger"
		: run.source === "manual" ? "Manual trigger" : run.source === "event" ? "Event trigger" : "Schedule trigger";
	if (!settings && !brief) return <p className="rounded-lg bg-muted p-3">Original settings and brief unavailable.</p>;
	return <Dialog>
		<DialogTrigger asChild><Button variant="ghost"><FileText />Exact settings{run.revision && " · v" + run.revision}</Button></DialogTrigger>
		<DialogContent className={settingsDialogContentClass} showCloseButton={false}>
			<DialogTitle className={settingsDialogHeaderClass}>Agent brief</DialogTitle>
			<div className={cn(settingsDialogBodyClass, "[overflow-wrap:anywhere]")}>
				<DialogDescription>Run {run.id}{run.revision && " · Version " + run.revision}</DialogDescription>
				<strong>Your instructions</strong>
				<p className="select-text whitespace-pre-wrap">{settings?.prompt || "Unavailable"}</p>
				<strong className="border-t pt-4">{label}</strong>
				{input && <p className="select-text whitespace-pre-wrap">{input}</p>}
				{detail && <LinearEvidence evidence={frozenLinear(detail.run, detail.brief)} />}
				<p className="select-text">{run.automationId} · {time(run.scheduledFor, settings?.timezone || "UTC", true)}</p>
				{brief ? <details className="space-y-2">
					<summary className="cursor-pointer font-medium">Frozen brief and trigger</summary>
					<pre className="select-text text-xs whitespace-pre-wrap">{brief}</pre>
				</details> : <p>Frozen brief unavailable.</p>}
				{turnPolicy(detail)}
				<ConversationEvidence run={run} settings={settings} />
				<FileEvidence run={run} name={settings?.checkpointName} />
				{settings && <>
					<strong className="border-t pt-4">Saved definition · v{settings.revision}</strong>
					<SavedSettings version={settings} run={run} />
				</>}
			</div>
			<div className={settingsDialogFooterClass}><DialogClose asChild><Button>Done</Button></DialogClose></div>
		</DialogContent>
	</Dialog>;
}

function turnPolicy(detail: RunDetail) {
	const mode = detail.turn?.effectiveApprovalMode;
	return mode && <p>Effective policy · {policyLabel(detail.settings?.harness, mode)}</p>;
}

function Timeline({ run, detail }: { run: HistoryRun; detail?: RunDetail }) {
	const settings = detail?.settings;
	const input = detail && runInput(detail);
	const label = detail?.run.releasedFrom ? "Released from v" + detail.run.releasedFrom
		: run.source === "event" ? "Event matched" : run.source === "manual" ? "Manual" : run.source === "retry" ? "Retry" : "Scheduled";
	const turn = detail?.turn;
	const when = (value?: string | null) => time(value ?? "", settings?.timezone || "UTC", true);
	const failedLaunch = launchFailed(run);
	const agent = settings?.harness && agentLabel(settings.harness);
	const scheduled = settings?.target === "standalone" || settings?.target === "worktree";
	return <aside className="min-w-0 space-y-4 border-t pt-5 @4xl:border-t-0 @4xl:border-l @4xl:pt-0 @4xl:pl-6">
		<h2 className="font-semibold">What happened</h2>
		<ol className="space-y-4 text-xs text-muted-foreground [&_li]:flex [&_li]:gap-2 [&_strong]:block [&_strong]:text-sm [&_strong]:text-foreground [&_svg]:size-4 [&_svg]:shrink-0">
			<li><CalendarClock /><div>
				<strong>{label} · {when(run.scheduledFor)}</strong>
				{input && <p className="select-text whitespace-pre-wrap">{input}</p>}
				{detail && <LinearEvidence evidence={frozenLinear(detail.run, detail.brief)} />}
				{settings ? <p>Saved definition · v{settings.revision} · {settings.trigger && settings.trigger.kind !== "timer"
					? eventSummary(settings.trigger) : `${schedule(settings.rrule)} · ${settings.timezone}`}</p>
					: <>Original schedule unavailable{run.revision && " · v" + run.revision}</>}
			</div></li>
			<li><History /><div>
				<strong>Attempts · {run.attemptCount ?? "Unavailable"}</strong>
				{run.claimedAt && <p>Claimed · {when(run.claimedAt)}</p>}
				{failedLaunch ? <p className="text-destructive">Launch blocked</p> : <p>Start time · {when(run.startedAt)}</p>}
			</div></li>
			<li><Bot /><div>
				<strong>{failedLaunch || !Number.isFinite(timestamp(run.startedAt)) ? "Configured agent" : "Effective agent"}</strong>
				{settings ? <>
					<p>{agent || "Agent unavailable"} · {settings.model || "Default model"}</p>
					{scheduled && <p>{settings.projectId || "No repository"} · {settings.continueConversation ? "Continue conversation" : "New conversation"}</p>}
					<p>Effort · {settings.effort || "Agent default"}</p>
					<p>Account · {settings.accountId || "Default login"}</p>
					{settings.approvalMode && <p>Saved policy · {policyLabel(settings.harness, settings.approvalMode)}</p>}
					{scheduled && <p>{memoryLabel(settings)}</p>}
					{settings.draftGrant && detail && <p>{runDraftPermission(settings, detail.run)}</p>}
				</> : "Unavailable"}
			</div></li>
			{turn && !failedLaunch && <li><MessageSquare /><div>
				<strong>Assigned turn · {turn.outcome}</strong>
				{!terminal(run) && turn.error && <p className="select-text whitespace-pre-wrap">{turn.error}</p>}
				{turn.turnId && <p className="select-text">{turn.turnId}</p>}
				{detail && turnPolicy(detail)}
				{when(turn.startedAt)} – {when(turn.finishedAt)}
			</div></li>}
			<li><Clock /><div>
				<strong>{run.stage ? stages[run.stage] ?? run.stage : "Stage unavailable"}</strong>
				{terminal(run) ? "Finished · " + when(run.finishedAt) : "Updated · " + when(run.updatedAt)}
			</div></li>
		</ol>
		{detail && <FrozenBrief detail={detail} input={input} />}
	</aside>;
}

type Artifact = NonNullable<RunDetail["turn"]>["artifacts"][number];
function RunArtifact({ host, item, run, file, sessionId, linked }: Props & { file: Artifact; sessionId: string }) {
	const { resolution, contentUrl, retry } = useArtifactReference({
		kind: "artifact", hostId: host.hostId, projectId: item.projectId || undefined, sessionId,
		artifactId: file.id, path: file.path,
	});
	if (resolution.status === "loading") return <p role="status">Checking {file.path}…</p>;
	if (resolution.status !== "resolved" || !contentUrl) return <p className="text-warning">
		{file.path} is unavailable on this host. <Button variant="quiet" onClick={retry}>Try again</Button>
	</p>;
	const resource = resolution.resource;
	return <Dialog>
		<DialogTrigger asChild>
			<Pressable className={rowClass}><FileText className="size-4 shrink-0" />
				<span className="min-w-0 flex-1">{file.path}</span><ChevronRight className="size-4 shrink-0" />
			</Pressable>
		</DialogTrigger>
		<DialogContent className={cn(settingsDialogContentClass, "h-[80vh] w-[min(56rem,95vw)]")} showCloseButton={false}>
			<DialogTitle className={cn(settingsDialogHeaderClass, "break-all")}>{resource.path}</DialogTitle>
			<DialogDescription className="px-5 py-2">Live file · Run {run.id}{run.revision && " · Automation revision " + run.revision} · {host.label}</DialogDescription>
			<div className="min-h-0 flex-1">
				<ArtifactFileView readOnly disableFeedback artifactName={resource.displayName} path={resource.path} hostId={host.hostId}
					sessionId={resource.sessionId} rawUrl={contentUrl} />
			</div>
			<div className={settingsDialogFooterClass}>
				<LinkedSession host={host} item={item} sessionId={resource.sessionId} open={() => linked(item, run)} />
				<DialogClose asChild><Button>Done</Button></DialogClose>
			</div>
		</DialogContent>
	</Dialog>;
}

export function RunRecord({ inspect, controls, openOriginal, draftHostId, ...props }: Props & {
	draftHostId?: string;
	inspect?: (run: HistoryRun) => void;
	controls?: (detail: RunDetail, current: boolean) => React.ReactNode;
	openOriginal?: (run: HistoryRun) => void;
}) {
	const { host, linked } = props;
	const query = useQuery(runDetailOptions(host, props.item, props.run));
	const detail = query.data;
	const grantNotice = staleGrant(detail, props.item);
	const item = detail?.settings ? { ...props.item, projectId: detail.settings.projectId, target: detail.settings.target } : props.item;
	const setup = setupFailure(detail?.run ?? props.run, detail?.settings?.target === "worktree" ? item.projectId : undefined);
	const run = detail?.run ?? props.run;
	const turn = detail?.turn;
	const retry = detail?.run.retryContext;
	const label = outcome(run, detail);
	const description = label === "Succeeded" ? undefined : summary(run, detail);
	const liveTurnError = !terminal(run) && turn?.error;
	const diagnostics = [...new Set([run.errorMessage, turn?.error])]
		.filter(message => message && message !== description && message !== liveTurnError);
	const files = reports(turn?.artifacts, run, detail?.settings?.checkpointName)?.filter(file => file.id && file.path) ?? [];
	const online = host.status === "connected";
	return <div className={cn("min-w-0", !inspect && "grid gap-6 @4xl:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]")}>
		<div className="min-w-0 space-y-4">
			{inspect ? <RunButton overview run={run} detail={detail} inspect={inspect} /> : <div>
				<h2 className="select-text text-lg font-semibold">Run {run.id}</h2>
				<p className={cn("font-medium", label === "Succeeded" ? "text-success" : (label === "Failed" || saveFailed(run)) ? "text-destructive" : "text-muted-foreground")}>{label}</p>
			</div>}
			{online && query.error && <ReadError error={query.error} cached={!!detail} retry={() => void query.refetch()} />}
			{!online && !detail && <p>Reconnect to read run details.</p>}
			{online && query.isPending && <Loading label="run details" />}
			{!inspect && !setup && description && <p>{description}</p>}
			{label === "Failed" && unexpectedApproval(run, turn) && <p className="rounded-md bg-warning/10 p-3">AO denied the request. No approval is pending. Earlier actions may have completed.</p>}
			{!inspect && grantNotice && <p className="rounded-md bg-warning/10 p-3 text-warning">{grantNotice}</p>}
			{detail && !inspect && <DraftReceipts detail={detail} hostId={draftHostId}>{receipt =>
				<Proposal host={host} receipt={receipt} current={!query.isError && !query.isFetching} />}</DraftReceipts>}
			{detail && controls?.(detail, !query.isError && !query.isFetching)}
			{retry && <div className="space-y-2 rounded-lg border p-3">
				<strong>Retry of {detail.run.retryOf} · {retry.priorStatus}</strong>
				<p>{retry.priorEffects} · {retry.priorArtifactCount} registered artifacts</p>
				<p>Changes since v{retry.originalRevision} · {retry.changedFields.join(", ") || "None"}</p>
				{openOriginal && <Button variant="quiet" onClick={() => openOriginal({ id: retry.originalRunId, revision: retry.originalRevision,
					scheduledFor: retry.originalScheduledFor, status: "pending" })}>Original run · {retry.originalRunId}</Button>}
			</div>}
			{turn?.answer && <div className={inspect ? "max-h-52 overflow-y-auto" : undefined}>
				<InspectionMarkdown value={turn.answer} />
			</div>}
			{turn?.truncated && <p className="text-warning">The host saved only part of this answer.</p>}
			{!online && run.sessionId && <p>Reconnect to open linked files and sessions.</p>}
			{setup && <p className="rounded-md bg-warning/10 p-3 text-warning">{setup}</p>}
			{detail?.settings?.target === "worktree" && <Repositories pinned project={item.projectId} rows={detail.run.repositories} />}
			{detail && <ConversationEvidence run={run} settings={detail.settings} />}
			{detail && <FileEvidence run={run} name={detail.settings?.checkpointName}
				reader={pin => <AutomationFile host={host} project={item.projectId} pin={pin} />} />}
			{!!files.length && <h3 className="font-semibold">Reports for you · Stay in history</h3>}
			{files.map(file => !run.sessionId
				? <p key={file.id} className="text-warning">{file.path} is unavailable on this host.</p>
				: online && <RunArtifact key={file.id} {...props} item={item} run={run} sessionId={run.sessionId} file={file} />)}
			{detail && (!run.sessionId ? !inspect && <p>No linked session recorded.</p> : online &&
				<LinkedSession host={host} item={item} sessionId={run.sessionId} open={() => linked(item, run)} />)}
			{!inspect && diagnostics.length > 0 && <details className="space-y-2 border-t pt-3">
				<summary className="cursor-pointer font-medium">Show diagnostics</summary>
				<pre className="select-text text-xs whitespace-pre-wrap">{diagnostics.join("\n")}</pre>
			</details>}
		</div>
		{!inspect && <Timeline run={run} detail={detail} />}
	</div>;
}

export function useActiveProjectLookup(hostId: string) {
	const home = useContext(RemoteHomeContext);
	return (projectId: string) => !projectId || projectId === STANDALONE_WORKSPACE_ID ||
		!!home?.workspaces.some(w => w.hostId === hostId && w.id === projectId);
}

export function LinkedSession({ host, item, sessionId, open }: Pick<Props, "host" | "item"> & { sessionId: string; open: () => void }) {
	const connection = useHostConnection(host.hostId);
	const isActive = useActiveProjectLookup(host.hostId);
	const active = isActive(item.projectId);
	const query = useQuery({
		...referenceOwnerQuery({ hostId: host.hostId, projectId: item.projectId || undefined, sessionId }, connection.baseUrl, host.revision),
		enabled: !!connection.baseUrl,
		staleTime: 0,
	});
	const archived = useArchivedProjects(host.hostId, !!connection.baseUrl && !!query.data && !active);
	if (!connection.baseUrl) return <p>Reconnect to open the linked session.</p>;
	if (query.isFetching) return <p role="status">Checking linked session…</p>;
	if (query.error) return <div role="alert" className="flex items-center gap-2">
		Could not check the linked session.
		<Button variant="secondary" onClick={() => void query.refetch()}>Try again</Button>
	</div>;
	if (!query.data) return <p className="text-warning">The linked session is no longer available on this host. The run record is still here.</p>;
	if (!active) {
		if (archived.isFetching) return <p role="status">Checking project…</p>;
		if (!archived.isError && archived.data?.some(project => project.id === item.projectId)) {
			return <p className="text-warning">Restore the archived project before opening its linked session.</p>;
		}
		return <p className="text-warning">The linked project is unavailable on this host.</p>;
	}
	return <Button variant="ghost" className="justify-start" onClick={open}><MessageSquare />Open linked session</Button>;
}
