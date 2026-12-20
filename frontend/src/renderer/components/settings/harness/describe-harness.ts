import type { components } from "../../../../api/schema";
import type { AgentAuthPlan } from "../../../hooks/useAgentAuth";
import type { AgentReadinessSnapshot } from "../../../hooks/useAgentReadinessQuery";
import {
	isActiveInstallJob,
	isFailedInstallJob,
	needsHarnessLogin,
	type InstallJob,
} from "../../../lib/harness-installs";
import type { AgentId } from "../../../lib/agent-options";
import type { AuthTerminalWorkflow } from "./HarnessAuthTerminalPanel";
import type { HarnessTone } from "./harness-ui";

type AgentInstallPlan = components["schemas"]["AgentInstallPlan"];
export type AgentInstallMethod = AgentInstallPlan["methods"][number];
export type AgentOperation = "install" | "reinstall" | "update";
export type OperationAttempt = { operation: AgentOperation; startedAt?: string };
export type AgentAuthState = { pending: boolean; error: string | null };

export type HarnessDescribeInput = {
	agentId: AgentId;
	plan?: AgentInstallPlan;
	job?: InstallJob;
	installed: boolean;
	/** The install method the user picked after a failure, if any. */
	selectedMethodId?: string;
	pending: boolean;
	actionError?: string;
	attempt?: OperationAttempt;
	readinessAgent?: AgentReadinessSnapshot;
	readinessPending: boolean;
	readinessFailed: boolean;
	authPlan?: AgentAuthPlan;
	authPlansPending: boolean;
	authPlansFailed: boolean;
	authState?: AgentAuthState;
	/** The login or logout terminal, when it belongs to this harness. */
	authWorkflow: AuthTerminalWorkflow | null;
	/** The last login check for this harness failed. */
	authCheckFailed?: boolean;
	updatedAt?: string;
};

/** Everything the list row and the harness page show for one harness. */
export function describeHarness(input: HarnessDescribeInput) {
	const { agentId, plan, job, readinessAgent, authPlan, authState, attempt, actionError, pending } = input;
	const isInstalled = input.installed;
	const availableMethods = plan?.methods.filter((method) => method.available) ?? [];
	// The recommended method unless the user picked another, so an install
	// that fails one way can be retried through another available method.
	const installMethod = availableMethods.find((method) => method.id === input.selectedMethodId)
		?? availableMethods.find((method) => method.recommended) ?? availableMethods[0];
	// A harness with no installable method (built into AO, or an installer
	// that must run interactively here) explains itself; ownership is not the question.
	const manualOnly = Boolean(plan?.methods.length) && plan!.methods.every((method) => method.id === "manual");
	const busy = pending || isActiveInstallJob(job);
	const currentOperation = attempt && (pending || actionError || attempt.startedAt === job?.startedAt) ? attempt.operation : undefined;
	const jobFailed = isFailedInstallJob(job);
	const failed = jobFailed || Boolean(actionError);
	const availableMethodsLabel = availableMethods.length > 0
		? new Intl.ListFormat("en", { style: "short", type: "conjunction" }).format(availableMethods.map((method) => method.label))
		: undefined;
	// Unknown inventory is not proof that installing is safe. Preserve the
	// existing cached-readiness fallback when fetching the snapshot fails.
	const installationPending = !input.readinessFailed && (input.readinessPending || readinessAgent?.installation.state === "unknown");
	const isSetupAction = authPlan?.action === "setup";
	// Inline key methods replace the documentation card: the button opens the
	// Account login panel instead of the setup docs.
	const isDocumentationAction = isSetupAction && authPlan?.launchMode === "documentation" && !authPlan?.methods?.length;
	const authStatus = readinessAgent?.authentication.state;
	// Who the harness is signed in as, when its own login check names it.
	const account = authStatus === "authorized" || authStatus === "configured" ? readinessAgent?.authentication.account : undefined;
	const accountWho = account?.email || account?.name;
	// Who and how the harness is signed in. Where the credential was found
	// stays in the readiness data for diagnostics; the row does not show it.
	const accountDescription = account ? [
		accountWho ? `Signed in as ${accountWho}`
			: account.method === "api_key" ? "Using an API key"
			: account.method === "token" ? "Using a token"
			: account.method === "account" ? "Signed in with an account" : undefined,
		account.plan ? account.plan.charAt(0).toUpperCase() + account.plan.slice(1) : undefined,
		account.organization,
		account.provider,
	].filter(Boolean).join(" · ") || undefined : undefined;
	const rowAuthWorkflow = input.authWorkflow;
	const authBusy = Boolean(rowAuthWorkflow || authState?.pending);
	const needsLogin = needsHarnessLogin(authPlan, authStatus);
	const showSetup = isSetupAction && authStatus === "unknown";
	const hasDiagnostics = Boolean(job && jobFailed && (job.error || job.output || job.method || job.expectedDestination));
	const unverifiedProvider = readinessAgent?.authentication.diagnostics?.some((step) => step.method === "provider_validation"
		&& ["provider_unsupported", "provider_inconclusive", "provider_unreachable", "probe_timeout", "probe_cancelled"].includes(step.code))
		|| readinessAgent?.authentication.diagnostics?.some((step) => step.code === "model_selection_unresolved");
	const renewsOnRun = authStatus === "configured" && Boolean(readinessAgent?.authentication.diagnostics?.some((step) => step.code === "token_renewal_pending"));
	// The CLI reports a saved login it could not confirm with its provider
	// (rejected, or the provider was unreachable). It stays signed in, with
	// a caveat instead of a plain "Connected".
	const loginUnconfirmed = authStatus === "authorized" && Boolean(readinessAgent?.authentication.diagnostics?.some((step) => step.code === "account_unconfirmed"));
	// One sign-in tone for the Account and Health tabs: green only for a fresh,
	// successful check. An expired login token the harness renews by itself is
	// signed in, not a problem to fix; a login the CLI could not confirm is not
	// a successful check.
	const authTone: HarnessTone = input.authCheckFailed || readinessAgent?.authentication.freshness !== "fresh" || loginUnconfirmed ? "off"
		: renewsOnRun || authStatus === "authorized" || authStatus === "not_applicable" ? "ok"
		: authStatus === "unauthorized" ? "error" : "off";
	const authSummary = renewsOnRun ? "Connected"
		: loginUnconfirmed ? "Login not confirmed"
		: authStatus === "configured" ? (unverifiedProvider ? "Credentials not verified" : isSetupAction ? "Configured" : "Installed")
		: authStatus === "authorized" ? "Connected"
		: authStatus === "not_applicable" || (!input.authPlansPending && (!authPlan || authPlan.action === "instructions")) ? "Installed"
		: authPlan && !authPlan.available ? (authPlan.reason ?? "Authentication failed.")
		: authStatus === "unauthorized" ? (isSetupAction ? "Not set up" : "Login required")
		: (isSetupAction ? "Setup status unavailable" : "Login status unavailable");
	// Once the installer reports progress, the label names its step, with a
	// percentage only when its output stated one.
	const stage = installStage(job);
	const percent = installPercent(job);
	const progressLabel = job?.status === "verifying" ? "Verifying…"
		: stage === "downloading" ? (percent === undefined ? "Downloading…" : `Downloading ${percent}%`)
		: stage === "installing" ? (percent === undefined ? "Installing…" : `Installing ${percent}%`)
		: currentOperation === "update" ? "Updating…"
		: currentOperation === "install" ? "Installing…" : "Working…";
	const rowError = actionError ?? authState?.error ?? (jobFailed ? job?.error ?? "Installation failed." : undefined);
	const listTone: HarnessTone = !isInstalled ? (rowError ? "error" : "off")
		: rowError || needsLogin ? "error" : "ok";
	const authProgress = rowAuthWorkflow?.phase === "verifying" ? (rowAuthWorkflow.action === "logout" ? "Checking logout…" : "Checking…")
		: rowAuthWorkflow?.phase === "closing" ? "Closing authentication terminal…"
		: rowAuthWorkflow && rowAuthWorkflow.phase !== "running" ? rowAuthWorkflow.reason ?? "Login status unavailable"
		: (rowAuthWorkflow?.action === "logout" ? "Logging out…" : "Logging in…");
	// Why a harness is not installed (or cannot be), without repeating the error alert.
	const installNote = isInstalled || installationPending ? undefined
		: job?.status === "interrupted" ? "Interrupted"
		: installMethod && availableMethodsLabel ? `Available via ${availableMethodsLabel}` : plan?.reason ?? "Manual installation required.";
	const statusLabel = isInstalled ? rowError ?? (authBusy ? authProgress : authSummary)
		: installationPending ? "Installation status unknown"
		: job?.status === "interrupted" ? "Interrupted"
		: rowError ?? installNote;
	const canRelogin = Boolean(authPlan?.available && authPlan.action !== "instructions" && (authStatus === "authorized" || authStatus === "configured"));
	return {
		agentId, plan, job, isInstalled, availableMethods, installMethod, manualOnly,
		busy, failed, jobFailed, currentOperation, readinessAgent,
		authPlan, authState, authStatus, authSummary, authTone, renewsOnRun, loginUnconfirmed, unverifiedProvider, accountDescription, rowAuthWorkflow, authBusy, needsLogin, showSetup, isSetupAction, isDocumentationAction, canRelogin,
		hasDiagnostics, rowError, updatedAt: input.updatedAt, progressLabel, installationPending, installNote, listTone, statusLabel,
	};
}

export type HarnessDetails = ReturnType<typeof describeHarness>;

export type InstallStage = "downloading" | "installing" | "verifying" | "done";

/** The step a running job is on. The daemon reads download and install from the
 * installer's own output, so a job that has not reported progress yet is on no
 * step; it reports verification itself. */
export function installStage(job?: Pick<InstallJob, "status" | "progress">): InstallStage | undefined {
	if (job?.status === "verifying") return "verifying";
	if (job?.status === "installing" || job?.status === "running") return job.progress?.phase;
	return undefined;
}

/** An install or update is running its command or verifying, not waiting for idle sessions. */
export function showsInstallProgress(job?: Pick<InstallJob, "status">): boolean {
	return job?.status === "installing" || job?.status === "running" || job?.status === "verifying";
}

/** The percentage the installer's output stated while its command runs. A bar
 * with no named phase (a script printing only "45%") still fills; the label
 * then stays generic. */
export function installPercent(job?: Pick<InstallJob, "status" | "progress">): number | undefined {
	const percent = job?.progress?.percent;
	return (job?.status === "installing" || job?.status === "running") && typeof percent === "number" ? Math.max(0, Math.min(100, Math.round(percent))) : undefined;
}

