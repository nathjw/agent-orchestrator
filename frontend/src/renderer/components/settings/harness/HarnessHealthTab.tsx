import { Check, Copy, LoaderCircle, RefreshCw } from "@/components/app-icons";
import { Button } from "../../ui/button";
import type { HarnessDetails } from "./describe-harness";
import { detectedCredential } from "./harness-diagnostics";
import { HarnessDetailGroup, HarnessDetailRow, HarnessStateText, HarnessTimestamp, hasValidTimestamp, type HarnessTone } from "./harness-ui";

/** Read-only facts AO observed about one harness. */
export function HarnessHealthTab({ details, checking, authCheckFailed, updateError, copied, onCheckAgain, onCopyReport }: {
	details: HarnessDetails;
	checking: boolean;
	authCheckFailed: boolean;
	/** The update failure a notice shortcut opened this tab for; also in the copied report. */
	updateError?: string;
	copied: boolean;
	onCheckAgain: () => void;
	onCopyReport: () => void;
}) {
	const { readinessAgent, isInstalled, renewsOnRun } = details;
	const installation = readinessAgent?.installation;
	const installState: { tone: HarnessTone; label: string } = installation?.state === "installed" ? { tone: "ok", label: "Installed" }
		: installation?.state === "not_installed" ? { tone: "off", label: "Not installed" }
		: { tone: "off", label: "Installation status unknown" };
	const { authTone } = details;
	const authLabel = renewsOnRun ? "Connected · token renews on next run"
		: details.authStatus === "configured" && !details.unverifiedProvider ? "Connection not checked"
		: details.authSummary;
	// Only facts AO has observed: a row with nothing to report is left out rather than filled with a placeholder.
	const credential = detectedCredential(details);
	const executable = details.job?.expectedDestination;
	return <div className="flex flex-col gap-6">
		{updateError ? <p role="alert" className="break-words text-xs text-error">{updateError}</p> : null}
		<HarnessDetailGroup title="Status">
			<HarnessDetailRow label="Installation" description={installation?.state !== "installed" ? installation?.reason || undefined : undefined}>
				<HarnessStateText tone={installState.tone}>{installState.label}</HarnessStateText>
			</HarnessDetailRow>
			{isInstalled ? <HarnessDetailRow label="Authentication">
				<HarnessStateText tone={authTone}>{authLabel}</HarnessStateText>
			</HarnessDetailRow> : null}
			{executable ? <HarnessDetailRow label="Executable">
				<span className="min-w-0 break-all font-mono text-xs text-settings-label">{executable}</span>
			</HarnessDetailRow> : null}
			{isInstalled && credential ? <HarnessDetailRow label="Detected credential">
				<span className="min-w-0 break-all font-mono text-xs text-settings-label">{credential}</span>
			</HarnessDetailRow> : null}
			{hasValidTimestamp(installation?.checkedAt) ? <HarnessDetailRow label="Last checked">
				<span className="text-xs text-settings-label"><HarnessTimestamp value={installation?.checkedAt} />{installation?.freshness === "stale" ? ` · stale` : ""}</span>
			</HarnessDetailRow> : null}
		</HarnessDetailGroup>
		<div className="flex flex-wrap gap-2">
			<Button type="button" size="sm" variant="secondary" disabled={checking || details.busy} onClick={onCheckAgain}>
				{checking ? <LoaderCircle className="animate-spin" aria-hidden="true" /> : <RefreshCw aria-hidden="true" />}
				{checking ? "Checking…" : "Check again"}
			</Button>
			<Button type="button" size="sm" variant="ghost" onClick={onCopyReport}>
				{copied ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}{copied ? "Copied" : "Copy diagnostics"}
			</Button>
		</div>
		{authCheckFailed ? <p role="alert" className="text-xs text-error">Could not complete the check. Try again or copy diagnostics.</p> : null}
	</div>;
}
