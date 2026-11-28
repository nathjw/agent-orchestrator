import { Check, Copy, LoaderCircle, RefreshCw } from "@/components/app-icons";
import { useTranslation } from "react-i18next";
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
	const { t } = useTranslation();
	const { readinessAgent, isInstalled, renewsOnRun } = details;
	const installation = readinessAgent?.installation;
	const installState: { tone: HarnessTone; label: string } = installation?.state === "installed" ? { tone: "ok", label: t("settings.harness.installed") }
		: installation?.state === "not_installed" ? { tone: "off", label: t("settings.harness.notInstalled") }
		: { tone: "off", label: t("settings.harness.installationUnknown") };
	const { authTone } = details;
	const authLabel = renewsOnRun ? t("settings.harness.health.authRenewsOnRun")
		: details.authStatus === "configured" && !details.unverifiedProvider ? t("settings.harness.health.connectionNotChecked")
		: details.authSummary;
	// Only facts AO has observed: a row with nothing to report is left out rather than filled with a placeholder.
	const credential = detectedCredential(details, t);
	const executable = details.job?.expectedDestination;
	return <div className="flex flex-col gap-6">
		{updateError ? <p role="alert" className="break-words text-xs text-error">{updateError}</p> : null}
		<HarnessDetailGroup title={t("settings.harness.health.status")}>
			<HarnessDetailRow label={t("settings.harness.installation")} description={installation?.state !== "installed" ? installation?.reason || undefined : undefined}>
				<HarnessStateText tone={installState.tone}>{installState.label}</HarnessStateText>
			</HarnessDetailRow>
			{isInstalled ? <HarnessDetailRow label={t("settings.harness.health.authentication")}>
				<HarnessStateText tone={authTone}>{authLabel}</HarnessStateText>
			</HarnessDetailRow> : null}
			{executable ? <HarnessDetailRow label={t("settings.harness.health.executable")}>
				<span className="min-w-0 break-all font-mono text-xs text-settings-label">{executable}</span>
			</HarnessDetailRow> : null}
			{isInstalled && credential ? <HarnessDetailRow label={t("settings.harness.health.detectedCredential")}>
				<span className="min-w-0 break-all font-mono text-xs text-settings-label">{credential}</span>
			</HarnessDetailRow> : null}
			{hasValidTimestamp(installation?.checkedAt) ? <HarnessDetailRow label={t("settings.harness.health.lastChecked")}>
				<span className="text-xs text-settings-label"><HarnessTimestamp value={installation?.checkedAt} />{installation?.freshness === "stale" ? ` · ${t("settings.harness.health.stale")}` : ""}</span>
			</HarnessDetailRow> : null}
		</HarnessDetailGroup>
		<div className="flex flex-wrap gap-2">
			<Button type="button" size="sm" variant="secondary" disabled={checking || details.busy} onClick={onCheckAgain}>
				{checking ? <LoaderCircle className="animate-spin" aria-hidden="true" /> : <RefreshCw aria-hidden="true" />}
				{t(checking ? "settings.harness.health.checking" : "settings.harness.health.checkAgain")}
			</Button>
			<Button type="button" size="sm" variant="ghost" onClick={onCopyReport}>
				{copied ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}{t(copied ? "settings.harness.copied" : "settings.harness.copyDiagnostics")}
			</Button>
		</div>
		{authCheckFailed ? <p role="alert" className="text-xs text-error">{t("settings.harness.health.checkFailed")}</p> : null}
	</div>;
}
