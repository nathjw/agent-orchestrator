import { useEffect, useState, useSyncExternalStore } from "react";
import { Button } from "../../renderer/components/ui/button";
import { IdleDetails, type UpdateNavigation } from "./IdleDetails";
import { CheckTimes } from "./UpdateChecks";
import { Switch } from "../../renderer/components/ui/switch";
import { X } from "../../renderer/components/app-icons";
import { identityChanged, incompatible, unauthorized, unavailable, type DaemonHost, type DaemonUpdates, type UpdateStatus } from "./daemon-updates";

type Props = { host: DaemonHost; updates: DaemonUpdates };
type Snapshot = ReturnType<DaemonUpdates["snapshot"]>;

function policyRetry(feedback: Snapshot["feedback"]) {
	return feedback === "enable-auto" || feedback === "disable-auto";
}

function feedbackText(feedback: Snapshot["feedback"], inSettings = false) {
	if (feedback === "rejected") return "Request rejected. Review the refreshed status before retrying.";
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
	return `Update ${lastTag ?? ""} ${results[lastResult] ?? "has an unknown result"}. ${advice(status)}`;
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
	const result = outcome(status, expected);
	const showResult = completed || (status.lastResult && status.lastResult !== "ready" && status.lastResult !== "cancelled");
	if (status.checkError) return [showResult && result, tag && `Last offered ${tag}.`, "Release status unavailable."].filter(Boolean).join(" ");
	if (showResult) return [result, available].filter(Boolean).join(" ");
	if (available) return available;
	if (status.mode === "asb" && !status.checkedAt)
		return "No ASB release check reported. Check the scheduled task on the ASB host.";
	return result || (status.checkedAt ? "Up to date. No newer compatible stable release." : "Waiting for the first release check.");
}

function Apply({ updates, status, disabled }: { updates: DaemonUpdates; status: UpdateStatus; disabled: boolean }) {
	if (!status.offeredTag || status.mode === "pinned" || status.phase !== "idle") return null;
	return <Button size="sm" disabled={disabled || status.checkState === "checking" || status.checkState === "queued"} onClick={() => updates.request("apply", status)}>Update now</Button>;
}

export function DaemonUpdateNotice({ host, updates, onManage }: Props & { onManage: () => void }) {
	const state = useSyncExternalStore(updates.subscribe, updates.snapshot);
	const [dismissed, setDismissed] = useState("");
	useEffect(() => {
		if (host.status === "connected" && host.revision !== undefined) return updates.watch(host.revision);
		return undefined;
	}, [host.status, host.revision, updates]);
	const { status, sending, fresh, feedback, completed } = state;
	if (!status || status.mode === "pinned") return null;
	const active = status.phase !== "idle";
	const offered = status.offeredTag && host.status === "connected" && (fresh || state.error);
	if (!active && !completed && !feedback && !offered && !sending) return null;
	const message = [describe(host, state), fresh && host.status === "connected" && feedbackText(feedback)]
		.filter(Boolean).join(" ");
	const key = [host.url, status.offeredTag, status.requestId, status.phase, status.finishedAt, message].join("|");
	if (dismissed === key) return null;
	return (
		<div className="flex items-center gap-2 border-b border-border bg-surface px-4 py-1 text-xs" role="status">
			<span className="min-w-0 flex-1 break-words"><strong>{host.label}</strong> · {message}</span>
			{fresh && host.status === "connected" && !policyRetry(feedback) && <Apply updates={updates} status={status} disabled={Boolean(sending)} />}
			<Button variant="quiet" size="sm" onClick={onManage}>Manage</Button>
			<Button variant="quiet" size="icon-sm" aria-label={`Dismiss daemon update for ${host.label}`} onClick={() => setDismissed(key)}>
				<X aria-hidden="true" />
			</Button>
		</div>
	);
}

export function DaemonUpdateControls({ host, updates, navigation }: Props & { navigation?: UpdateNavigation }) {
	const state = useSyncExternalStore(updates.subscribe, updates.snapshot);
	const { status, sending, fresh, feedback } = state;
	const connected = host.status === "connected";
	const waiting = status?.phase === "pending" || status?.phase === "deferred";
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
					<Switch checked={status.autoUpdateWhenIdle} disabled={disabled || feedback === "apply"}
						onCheckedChange={enabled => updates.request(enabled ? "enable-auto" : "disable-auto", status)} />
				</label>}
				{!policyRetry(feedback) && <Apply updates={updates} status={status} disabled={disabled} />}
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
			{connected && fresh && !checking && status?.checkError && <p className="text-warning">{status.checkError}</p>}
			{connected && fresh && feedback && <p role="alert" className="text-warning">{feedbackText(feedback, true)}</p>}
		</div>
	);
}
