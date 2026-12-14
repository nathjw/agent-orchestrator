import { useEffect, useState, useSyncExternalStore } from "react";
import { Button } from "../../renderer/components/ui/button";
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

function describe(host: DaemonHost, state: Snapshot) {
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
		case "deferred": return `Waiting for idle to install ${tag}. ${status.reason ?? ""}`;
		case "preparing": return `Preparing and verifying ${tag}…`;
		case "switching":
			if (status.reason?.startsWith("Recovery required")) return `${status.reason} ${advice(status)}`;
			return `Restart requested for ${tag}. ${status.reason ?? "Waiting for verification."}`;
	}
	const available = tag ? `Daemon ${tag} available.` : "";
	const result = outcome(status, expected);
	if (completed || status.lastResult && status.lastResult !== "ready" && status.lastResult !== "cancelled")
		return [result, available].filter(Boolean).join(" ");
	if (available) return available;
	if (status.mode === "asb" && !status.checkedAt)
		return "No ASB release check reported. Check the scheduled task on the ASB host.";
	return result || (status.checkedAt ? "No update offered." : "Waiting for the first release check.");
}

function Apply({ updates, status, disabled }: { updates: DaemonUpdates; status: UpdateStatus; disabled: boolean }) {
	if (!status.offeredTag || status.mode === "pinned" || status.phase !== "idle") return null;
	return <Button size="sm" disabled={disabled} onClick={() => updates.request("apply", status)}>Update now</Button>;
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

export function DaemonUpdateControls({ host, updates }: Props) {
	const state = useSyncExternalStore(updates.subscribe, updates.snapshot);
	const { status, sending, fresh, error, feedback } = state;
	const connected = host.status === "connected";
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
				<p className="min-w-0 flex-1 break-words" role="status">{describe(host, state)}</p>
				{connected && error && <Button variant="secondary" size="xs" onClick={updates.refresh}>Refresh</Button>}
			</div>
			{connected && fresh && status?.checkError && <p className="text-warning">{status.checkError}</p>}
			{connected && fresh && feedback && <p role="alert" className="text-warning">{feedbackText(feedback, true)}</p>}
		</div>
	);
}
