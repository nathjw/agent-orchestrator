import { HarnessCostSetting } from "../../TaskCostLimit";
import { BookOpen, Check, Copy, ExternalLink, LoaderCircle, LogOut } from "@/components/app-icons";
import { useEffect, useRef, type ReactNode } from "react";
import { agentAccountProviderFor } from "../../../hooks/useAgentAccounts";
import { type InstallJob } from "../../../lib/harness-installs";
import type { TerminalSessionState } from "../../../hooks/useTerminalSession";
import { aoBridge } from "../../../lib/bridge";
import { Button } from "../../ui/button";
import { AgentAccountsPanel } from "../AgentAccountsSection";
import { SettingsOptionMenu } from "../SettingsOptionMenu";
import { installStage, showsInstallProgress, type HarnessDetails } from "./describe-harness";
import { HarnessAuthTerminalPanel } from "./HarnessAuthTerminalPanel";
import { HarnessInstallProgress, useInstallJustFinished } from "./HarnessInstallProgress";
import { HarnessDetailGroup, HarnessDetailRow, HarnessStatusDot, HarnessTimestamp } from "./harness-ui";

/** Install, update and login each own one row. While a job or login runs,
	* the row that started it shows progress instead. */
export function HarnessAccountTab({ details, hostId, authWorkflowActive, signedIn, loginPanel, savedKeys, copied, diagnosticsExpanded, onToggleDiagnostics, onCopyDiagnostics, onInstall, onSelectMethod, onCopyCommand, onLogin, onLogout, onVerify, onCloseAuth, onRetryAuth, onTerminalState }: {
	details: HarnessDetails;
	hostId?: string;
	/** A login or logout terminal is open for any harness. */
	authWorkflowActive: boolean;
	/** A verified sign-in just closed the login panel. */
	signedIn?: boolean;
	loginPanel?: ReactNode;
	/** Keys AO saved for this harness while it is not installed, so they can still be removed. */
	savedKeys?: ReactNode;
	copied: boolean;
	diagnosticsExpanded: boolean;
	onToggleDiagnostics: () => void;
	onCopyDiagnostics: (job: InstallJob) => void;
	onInstall: (methodId: string) => void;
	onSelectMethod: (methodId: string) => void;
	onCopyCommand: (command: string) => void;
	onLogin: () => void;
	onLogout: () => void;
	onVerify: () => void;
	onCloseAuth: () => void;
	onRetryAuth: () => void;
	onTerminalState: (state: TerminalSessionState) => void;
}) {
	const { plan, job, isInstalled, authPlan, rowAuthWorkflow, authBusy, installMethod, availableMethods, failed } = details;
	// The login panel held focus and its status line. Once it closes on a
	// verified sign-in, say so here and hand focus to the account's login
	// action, unless the user has already moved focus somewhere else.
	const rootRef = useRef<HTMLDivElement>(null);
	const showSignedIn = Boolean(signedIn && !loginPanel);
	useEffect(() => {
		if (!showSignedIn || (document.activeElement && document.activeElement !== document.body)) return;
		rootRef.current?.querySelector<HTMLElement>("[data-terminal-focus-handoff]:not(:disabled)")?.focus();
	}, [showSignedIn]);
	// Subscription accounts are for local Claude Code and Codex.
	const accountProvider = isInstalled ? agentAccountProviderFor(details.agentId) : null;
	// The running job's steps stay in the Installation card until it finishes on Done.
	const justFinished = useInstallJustFinished(job);
	const stage = justFinished ? "done" : installStage(job);
	// Progress reads as a solid state, not a greyed-out action.
	const progress = (label: string) => <span role="status"><Button type="button" size="default" variant="secondary" className="min-w-20 disabled:opacity-100" aria-busy="true" disabled><LoaderCircle className="animate-spin" aria-hidden="true" />{label}</Button></span>;
	const progressAction = progress(details.progressLabel);
	const authBusyAction = <Button type="button" size="default" className="min-w-20" disabled>
		{rowAuthWorkflow && !["running", "verifying", "closing"].includes(rowAuthWorkflow.phase) ? null : <LoaderCircle className="animate-spin" aria-hidden="true" />}
		{rowAuthWorkflow?.phase === "verifying" ? (rowAuthWorkflow.action === "logout" ? "Checking logout…" : "Checking…") : rowAuthWorkflow?.action === "logout" ? "Log out" : details.isSetupAction ? "Set up" : "Login"}
	</Button>;
	const installationAction = details.busy ? progressAction
		: authBusy ? null
		: !isInstalled ? (
			!details.installationPending && installMethod ? <span className="flex items-center gap-2">
				{/* One click installs the recommended method; after a failure the
				    user can retry through another available method. */}
				{failed && availableMethods.length > 1 ? <SettingsOptionMenu
					aria-label="Installation method"
					value={installMethod.id}
					options={availableMethods.map((method) => ({ value: method.id, label: method.label }))}
					onChange={onSelectMethod}
					triggerClassName="h-8 w-fit"
				/> : null}
				<Button type="button" data-harness-primary-action="" size="default" className="min-w-20" onClick={() => onInstall(installMethod.id)}>
					{failed ? "Retry install" : "Install"}
				</Button>
			</span> : !details.installationPending && plan?.command ? <Button type="button" size="default" variant="secondary" className="min-w-20" onClick={() => onCopyCommand(plan.command!)}>
				{copied ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}{copied ? "Copied" : "Copy command"}
			</Button> : !details.installationPending && plan?.documentationUrl ? <Button type="button" data-harness-primary-action="" size="default" variant="secondary" className="min-w-20" onClick={() => void aoBridge.app.openExternal(plan.documentationUrl)}>
				<ExternalLink aria-hidden="true" />Open installation guide
			</Button> : null
		)
		: null;
	const canStartUnknownLogin = Boolean(authPlan?.available && authPlan.action !== "instructions" && details.authStatus === "unknown");
	const accountAction = authBusy ? authBusyAction
		: details.busy ? null
		: details.needsLogin || details.showSetup ? <Button type="button" data-harness-primary-action="" data-terminal-focus-handoff="true" size="default" className="min-w-20" disabled={!authPlan?.available || authWorkflowActive} onClick={onLogin}>
			{details.isDocumentationAction ? "View documentation" : details.isSetupAction ? "Set up" : details.authState?.error ? "Retry login" : "Login"}
		</Button>
		: details.canRelogin || canStartUnknownLogin ? <Button type="button" data-terminal-focus-handoff="true" size="default" variant="secondary" className="min-w-20" disabled={authWorkflowActive} onClick={onLogin}>
			{details.isDocumentationAction ? "View documentation" : details.isSetupAction ? (details.canRelogin ? "Open setup" : "Set up") : details.canRelogin ? "Log in again" : "Login"}
		</Button> : null;
	return <div ref={rootRef} className="flex flex-col gap-6">
		{/* Always mounted, so the change is announced. A bare live region, not
		    role="status": the tab's own progress statuses stay the only ones. */}
		<p aria-live="polite" data-signed-in-announcer="" className="sr-only">{showSignedIn ? "Connected" : ""}</p>
		<HarnessDetailGroup title="Installation">
			<HarnessDetailRow
				label={isInstalled ? "Installed"
					: details.installationPending ? "Installation status unknown" : "Not installed"}
				description={details.installNote}
			>
				{installationAction}
			</HarnessDetailRow>
			{job && (justFinished || showsInstallProgress(job)) ? <HarnessInstallProgress job={job} stage={stage} label={justFinished ? "Done" : details.progressLabel} /> : null}
			{isInstalled && details.updatedAt ? <HarnessDetailRow label="Last updated">
				<span className="text-xs text-settings-label"><HarnessTimestamp value={details.updatedAt} /></span>
			</HarnessDetailRow> : null}
		</HarnessDetailGroup>
		{/* A harness with no installable method explains how it is maintained instead. */}
		{isInstalled && details.manualOnly && plan?.reason ? <p className="-mt-3 text-xs text-settings-muted">{plan.reason}</p> : null}

		{/* With accounts listed, the CLI's own login is a row there, not a card of its own. */}
		{(isInstalled || rowAuthWorkflow) && !accountProvider ? <HarnessDetailGroup title="Account">
			{!loginPanel && <HarnessDetailRow
				label={authBusy && rowAuthWorkflow ? (rowAuthWorkflow.action === "logout" ? "Logging out…" : "Logging in…")
					: !authBusy && details.authTone === "ok" ? <span className="inline-flex items-center gap-2"><HarnessStatusDot tone="ok" />{details.authSummary}</span>
					: details.authSummary}
				description={authBusy ? undefined : details.accountDescription}
			>
				{accountAction}
				{isInstalled && authPlan?.logoutCommand && authPlan.available && (details.authStatus === "authorized" || details.authStatus === "configured") ? <Button type="button" size="sm" variant="secondary" disabled={details.busy || authWorkflowActive} onClick={onLogout}><LogOut aria-hidden="true" />Log out</Button> : null}
			</HarnessDetailRow>}
			{loginPanel}
		</HarnessDetailGroup> : null}
		<HarnessCostSetting key={`${hostId}/${details.agentId}`} harness={details.agentId} hostId={hostId}/>
		{savedKeys}
		{accountProvider ? <AgentAccountsPanel provider={accountProvider} hostId={hostId} cliLogin={{
			disabled: authBusy || authWorkflowActive || details.busy || !authPlan?.available || authPlan.action === "instructions",
			canLogout: Boolean(authPlan?.logoutCommand),
			onSignIn: onLogin,
			onLogout,
		}} /> : null}
		{accountProvider && loginPanel ? <HarnessDetailGroup title="Account">{loginPanel}</HarnessDetailGroup> : null}
		{details.loginUnconfirmed && !authBusy ? <p className="-mt-3 text-xs text-settings-muted">The CLI couldn't confirm this login with its provider. If updates or sessions fail with an authentication error, log out and log in again.</p> : null}
		{authPlan?.action === "instructions" && authPlan.documentationUrl ? <div><Button type="button" size="sm" variant="secondary" onClick={() => void aoBridge.app.openExternal(authPlan.documentationUrl)}><BookOpen aria-hidden="true" />Instructions</Button></div> : null}
		{rowAuthWorkflow ? <HarnessAuthTerminalPanel
			workflow={rowAuthWorkflow}
			hostId={hostId}
			onClose={onCloseAuth}
			onRetry={onRetryAuth}
			onTerminalState={onTerminalState}
		/> : null}

		{details.rowError ? <p role="alert" className="text-xs text-error">{details.rowError}</p> : null}
		{details.jobFailed && !authBusy ? <div><Button type="button" size="sm" variant="secondary" disabled={details.busy} onClick={onVerify}>Verify again</Button></div> : null}
		{details.hasDiagnostics ? <div className="space-y-2">
			<Button type="button" aria-expanded={diagnosticsExpanded} size="sm" variant="ghost" onClick={onToggleDiagnostics}>
				{diagnosticsExpanded ? "Hide diagnostics" : "Show diagnostics"}
			</Button>
			{diagnosticsExpanded ? <div data-harness-diagnostics="" className="rounded-md border border-(--color-border-settings-input) bg-(--color-bg-settings-input) p-3 text-xs text-settings-muted">
				{job?.method ? <p><span className="font-medium text-settings-label">Method:</span> {job.method}</p> : null}
				{job?.expectedDestination ? <p className="break-all"><span className="font-medium text-settings-label">Expected destination:</span> {job.expectedDestination}</p> : null}
				{job?.error ? <p className="mt-2 whitespace-pre-wrap text-error">{job.error}</p> : null}
				{job?.output ? <pre className="settings-thin-scrollbar mt-2 max-h-40 overflow-auto overscroll-contain whitespace-pre-wrap break-words font-mono">{job.output}</pre> : null}
				<Button type="button" data-harness-copy-diagnostics="" className="mt-2" size="sm" variant="secondary" onClick={() => job && onCopyDiagnostics(job)}><Copy aria-hidden="true" />Copy diagnostics</Button>
			</div> : null}
		</div> : null}
	</div>;
}
