import { useEffect, useState, useSyncExternalStore } from "react";
import { ConfirmDialog } from "../../renderer/components/ConfirmDialog";
import { Button } from "../../renderer/components/ui/button";
import { elapsed, IdleDetails, schedulerWarning, type UpdateNavigation } from "./IdleDetails";
import { CheckTimes } from "./UpdateChecks";
import { Switch } from "../../renderer/components/ui/switch";
import { X } from "../../renderer/components/app-icons";
import {
	canForce, identityChanged, incompatible, longWaitMs, unauthorized, unavailable, waitingForIdle,
	type DaemonHost, type DaemonUpdates, type UpdateStatus,
} from "./daemon-updates";

type Props = { host: DaemonHost; updates: DaemonUpdates };
type Snapshot = ReturnType<DaemonUpdates["snapshot"]>;

function policyRetry(feedback: Snapshot["feedback"]) {
	return feedback === "enable-auto" || feedback === "disable-auto";
}

function feedbackText(feedback: Snapshot["feedback"], inSettings = false) {
	if (feedback === "rejected") return "Request rejected. Review the refreshed status before retrying.";
	if (feedback === "force") return "Force request unconfirmed. Choose Force update to review and retry.";
	if (feedback === "apply") return "Update request unconfirmed. Choose Update now to retry.";
	if (!feedback) return "";
	const action = feedback === "enable-auto" ? "enable" : "disable";
	const where = inSettings ? "the switch" : "the switch in Manage";
	return `Request to ${action} auto-update unconfirmed. Use ${where} to retry.`;
}

function advice(status: UpdateStatus) {
	return status.mode === "asb" ? "Check the ASB host scheduler and deployment log."
		: "Check ~/.ao/local-host/update-status.json and the service journal on the host.";
}

// A separate deployment can install the target without verifying the interrupted request.
function interruptedTargetInstalled(host: DaemonHost, { status, fresh, expected }: Snapshot) {
	return fresh && host.status === "connected" && host.hostId === status?.hostId &&
		status.phase === "idle" && status.lastResult === "interrupted" &&
		status.installedTag.trim() !== "" && status.installedTag === status.lastTag &&
		(!expected || expected === status.installedTag);
}

function outcome(status: UpdateStatus, expected = status.lastTag) {
	const { lastResult, lastTag, installedTag } = status;
	if (!lastResult) return "";
	if (lastResult === "ready") {
		return expected && installedTag === expected && lastTag === expected
			? `Verified daemon ${installedTag} is running.`
			: `Could not verify ${expected || "the update"}. Running ${installedTag || "an unknown version"}. ${advice(status)}`;
	}
	if (lastResult === "cancelled") return "Automatic update cancelled.";
	const results = {
		"rolled-back": "rolled back",
		"verification-failed": "failed verification",
		"recovery-required": "requires recovery",
		"submission-failed": "could not start",
		rejected: "was rejected",
		interrupted: "was interrupted",
		failed: "failed",
	};
	return `Update ${lastTag ?? ""} ${results[lastResult] ?? "has an unknown result"}. ${status.lastFailure || advice(status)}`;
}

function describe(host: DaemonHost, state: Snapshot, inSettings = false) {
	const { status, fresh, error, sending, expected, completed } = state;
	if (host.failureReason === "identity") return identityChanged;
	if (host.failureReason === "incompatible") return incompatible;
	if (host.failureReason === "unauthorized") return unauthorized;
	if (host.status !== "connected" || !fresh) {
		if (status?.phase === "switching" && (!error || error === unavailable))
			return `Reconnecting after requested restart for ${status.offeredTag}. ${advice(status)}`;
		if (host.status === "offline") return "Host offline. Reconnecting automatically…";
		return error || "Checking daemon version…";
	}
	if (!status) return "";
	if (sending) return "Sending request…";
	if (status.mode === "pinned") return "Pinned installation. Manage releases on the host.";
	const tag = status.offeredTag;
	if (status.forced && status.phase === "pending") {
		if (status.mode === "asb") {
			const progress = status.reason || "Waiting for the next ASB scheduler pass (normally within a minute).";
			return `Force update to ${tag} requested. ${progress} If delayed, check the scheduled task and ASB version.`;
		}
		return `Force update to ${tag} queued. Idle checks will be skipped.`;
	}
	switch (status.phase) {
		case "pending": return status.mode === "asb"
			? `Waiting for the ASB host scheduler to stage ${tag}. Check the scheduled task if this persists.`
			: `Waiting for idle to install ${tag}.`;
		case "deferred": {
			if (!status.decisionAt) return `Waiting for idle to install ${tag}. ${status.reason ?? ""}`;
			if (status.idleCheckedAt && !status.blockers?.length) return `Waiting for the next ${status.mode === "asb" ? "ASB" : "daemon"} retry for ${tag}.`;
			if (inSettings) return `Waiting for idle to install ${tag}.`;
			return `Waiting for idle to install ${tag}. Last decision · ${status.reason ?? "Deferred"}`;
		}
		case "preparing": return `Preparing and verifying ${tag}…`;
		case "switching":
			if (status.reason?.startsWith("Recovery required")) return `${status.reason} ${advice(status)}`;
			return `Restart requested for ${tag}. ${status.reason ?? "Waiting for verification."}`;
	}
	if (status.checkState === "checking") return "Checking for updates on the daemon host…";
	if (status.checkState === "queued") return "Check queued for the next ASB host scheduler pass. If it stays queued, verify the scheduled task and upgrade ASB.";
	const available = tag ? `Daemon ${tag} available.` :
		status.checkedAt > status.finishedAt ? "Up to date. No newer compatible stable release." : "";
	const installed = interruptedTargetInstalled(host, state);
	const result = installed ? "" : outcome(status, expected);
	const showResult = completed || (status.lastResult && status.lastResult !== "ready" && status.lastResult !== "cancelled");
	if (status.checkError) return [showResult && result, tag && `Last offered ${tag}.`, "Release status unavailable."].filter(Boolean).join(" ");
	if (installed) return available || "Waiting for the next release check.";
	if (showResult) return [result, available].filter(Boolean).join(" ");
	if (available) return available;
	if (status.mode === "asb" && !status.checkedAt)
		return "No ASB release check reported. Check the scheduled task on the ASB host.";
	return result || (status.checkedAt ? "Up to date. No newer compatible stable release." : "Waiting for the first release check.");
}

// The daemon atomically revalidates the displayed token against the offer and transaction.
export function ForceUpdate({ host, updates }: Props) {
	const { status, fresh, sending, feedback } = useSyncExternalStore(updates.subscribe, updates.snapshot);
	const [confirmation, setConfirmation] = useState<string>();
	if (!status || !canForce(status) || host.status !== "connected" || !fresh ||
		host.hostId !== status.hostId || policyRetry(feedback) || feedback === "apply") return null;
	const key = JSON.stringify([host.hostId, host.url, host.revision, status.requestId, status.offeredTag, status.forceToken]);
	const confirm = () => {
		if (confirmation !== key) return;
		setConfirmation(undefined);
		updates.request("force", status);
	};
	return <>
		<Button variant="destructive-ghost" size="sm" disabled={sending}
			onClick={() => setConfirmation(key)}>Force update</Button>
		<ConfirmDialog open={confirmation === key} onOpenChange={open => { if (!open) setConfirmation(undefined); }}
			title={`Force update on ${host.label}?`}
			description={`Install daemon ${status.offeredTag} on ${host.label} (${host.url}) without waiting for idle? The restart can interrupt running agents, terminals and jobs. Unsaved work may be lost. This applies once and leaves Auto-update when idle unchanged.`}
			confirmLabel="Force update" cancelLabel="Cancel" destructive confirmDisabled={sending} onConfirm={confirm} />
	</>;
}

function InstallActions({ host, updates, state }: Props & { state: Snapshot }) {
	const { status, sending, feedback, fresh } = state;
	if (!status?.offeredTag || status.mode === "pinned" || policyRetry(feedback)) return null;
	const disabled = !fresh || host.status !== "connected" || sending || status.checkState === "checking" || status.checkState === "queued";
	return <>
		{status.phase === "idle" && feedback !== "force" &&
			<Button size="sm" disabled={disabled} onClick={() => updates.request("apply", status)}>Update now</Button>}
		<ForceUpdate host={host} updates={updates} />
	</>;
}

export function DaemonUpdateNotice({ host, updates, onManage }: Props & { onManage: () => void }) {
	const state = useSyncExternalStore(updates.subscribe, updates.snapshot);
	const [dismissed, setDismissed] = useState("");
	// Retain only the last dismissed request per host, never its force token.
	const storageKey = `ao.thin.daemon-wait.${host.hostId}`;
	const [keptWaiting, setKeptWaiting] = useState(() => {
		try { return localStorage.getItem(storageKey); } catch { return null; }
	});
	useEffect(() => {
		if (host.status === "connected" && host.revision !== undefined) return updates.watch(host.revision);
		return undefined;
	}, [host.status, host.revision, updates]);
	const { status, sending, fresh, feedback, completed } = state;
	if (!status || status.mode === "pinned") return null;
	const active = status.phase !== "idle";
	const offered = status.offeredTag && host.status === "connected" && (fresh || state.error);
	const announce = completed && (status.checkError || !interruptedTargetInstalled(host, state));
	if (!active && !announce && !feedback && !offered && !sending) return null;
	const current = fresh && host.status === "connected" && host.hostId === status.hostId;
	const canPrompt = current && !sending && !feedback;
	if (canPrompt && waitingForIdle(status) && keptWaiting === status.requestId) return null;
	const duration = canPrompt && longWaitMs(status);
	const message = [describe(host, state), current && feedbackText(feedback)].filter(Boolean).join(" ");
	const key = [host.url, status.offeredTag, status.requestId, status.phase, status.finishedAt, message].join("|");
	if (!duration && dismissed === key) return null;
	const keepWaiting = () => {
		if (!status.requestId) return;
		setKeptWaiting(status.requestId);
		try { localStorage.setItem(storageKey, status.requestId); } catch { /* Dismiss for this window. */ }
	};
	return (
		<div className="flex flex-wrap items-center gap-2 border-b border-border bg-surface px-4 py-1 text-xs" role="status">
			<span className="min-w-0 flex-1 basis-56 break-words"><strong>{host.label}</strong> · {duration ? <>
				<strong>Daemon {status.offeredTag} has waited {elapsed(duration)}.</strong>{" "}
				{schedulerWarning(status) || (status.reason ? `Last decision · ${status.reason}.` : "Waiting for idle.")}{" "}
				Forcing a restart can interrupt work.
			</> : message}</span>
			{current && <InstallActions host={host} updates={updates} state={state} />}
			{duration && <Button variant="secondary" size="sm" onClick={keepWaiting}>Keep waiting</Button>}
			<Button variant="quiet" size="sm" onClick={onManage}>Manage</Button>
			{!duration && <Button variant="quiet" size="icon-sm" aria-label={`Dismiss daemon update for ${host.label}`} onClick={() => setDismissed(key)}>
				<X aria-hidden="true" />
			</Button>}
		</div>
	);
}

export function DaemonUpdateControls({ host, updates, navigation }: Props & { navigation?: UpdateNavigation }) {
	const state = useSyncExternalStore(updates.subscribe, updates.snapshot);
	const { status, sending, fresh, feedback } = state;
	const connected = host.status === "connected";
	const waiting = status && waitingForIdle(status);
	const inspectRequest = connected && fresh && waiting && status.waitingSince ? status.requestId : undefined;
	useEffect(() => {
		if (inspectRequest && updates.snapshot().fresh) updates.refresh();
	}, [updates, inspectRequest, host.revision]);
	const checking = status?.checkState === "checking" || status?.checkState === "queued";
	const disabled = !connected || !fresh || Boolean(sending) || status?.phase === "switching";
	return (
		<div role="group" aria-label={`Daemon updates for ${host.label}`} className="w-full space-y-2 border-t border-border pt-2 text-xs">
			{status && <div className="flex flex-wrap items-center gap-x-5 gap-y-2">
				<span className="mr-auto">
					{fresh && connected ? "Daemon" : "Last seen"} {status.installedTag || "version unknown"}{status.mode === "asb" && " · ASB"}
				</span>
				{status.mode !== "pinned" && <label className="flex items-center gap-3">
					Auto-update when idle
					<Switch checked={status.autoUpdateWhenIdle} disabled={disabled || feedback === "apply" || feedback === "force"}
						onCheckedChange={enabled => updates.request(enabled ? "enable-auto" : "disable-auto", status)} />
				</label>}
				<InstallActions host={host} updates={updates} state={state} />
			</div>}
			<div className="flex items-center gap-2 text-muted-foreground">
				<p className="min-w-0 flex-1 break-words" role="status">{describe(host, state, true)}</p>
				{connected && <Button variant="quiet" size="xs" disabled={sending} onClick={updates.refresh}>Refresh status</Button>}
			</div>
			<div className="flex flex-wrap items-center gap-2">
				{status && status.mode !== "pinned" && <div className={waiting ? "w-full min-w-0" : "mr-auto"}>
					{waiting && status.waitingSince ? <IdleDetails status={status} current={Boolean(fresh && connected)} navigation={navigation} />
						: status.checkState ? <CheckTimes checkedAt={status.checkedAt} nextCheckAt={status.nextCheckAt}
						retry={Boolean(status.checkError)} /> : <p>Upgrade this daemon for on-demand checks and scheduling details.</p>}
					{status.offeredTag && (checking || !fresh || !connected) && <p>Last offered {status.offeredTag}</p>}
				</div>}
				<Button variant="secondary" size="xs"
					disabled={disabled || !status || status.mode === "pinned" || status.phase !== "idle" || status.checkState !== "idle" || Boolean(feedback && feedback !== "rejected")}
					onClick={() => status && updates.request("check", status)}>Check for updates now</Button>
			</div>
			{connected && fresh && status?.offeredTag && !status.forceToken && !status.forced &&
				(status.phase === "idle" || waiting) && status.mode !== "pinned" &&
				<p className="text-muted-foreground">Upgrade the running daemon on the host to enable Force update.</p>}
			{connected && fresh && !checking && status?.checkError && <p className="text-warning">{status.checkError}</p>}
			{connected && fresh && feedback && <p role="alert" className="text-warning">{feedbackText(feedback, true)}</p>}
		</div>
	);
}
