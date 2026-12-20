import { Info, LoaderCircle, Plus, RefreshCw, RotateCcw, Trash2, TriangleAlert, X } from "@/components/app-icons";
import { useCallback, useEffect, useRef, useState } from "react";
import { agentAccountLabel, agentAccountProviderFor, agentAccountProviderNames, describeAccountProblem, useAgentAccountActions, useAgentAccounts, useAgentAccountUsage, withoutSameLogins, type AgentAccount, type AgentAccountLimitWindow, type AgentAccountLogin, type AgentAccountProvider } from "../../hooks/useAgentAccounts";
import type { TerminalSessionState } from "../../hooks/useTerminalSession";
import { baseUrlForHost } from "../../lib/host-clients";
import { useShellMaybe } from "../../lib/shell-context";
import { formatRelativeTime } from "../../lib/usage-format";
import { cn } from "../../lib/utils";
import { useSettings, useUpdateAccountHandoff } from "../../hooks/useSettings";
import { createTerminalMux, muxUrlFromApiBase } from "../../lib/terminal-mux";
import { useResolvedTheme, useUiStore } from "../../stores/ui-store";
import { ConfirmDialog } from "../ConfirmDialog";
import { TerminalPane } from "../TerminalPane";
import { Button } from "../ui/button";
import { Switch } from "../ui/switch";
import { Tooltip, TooltipContent, TooltipTrigger } from "../ui/tooltip";
import { HarnessDetailGroup, HarnessDetailRow } from "./harness/harness-ui";

const providerNames = agentAccountProviderNames;

// One sign-in per host and provider, kept outside the page so leaving Settings
// does not lose a browser sign-in in progress.
let pendingLogins: Partial<Record<string, AgentAccountLogin>> = {};

/** The CLI's own login signs in and out through the harness's login terminal. */
export type CliLoginControls = {
	/** A login or logout terminal is open, or the harness is busy. */
	disabled: boolean;
	canLogout: boolean;
	onSignIn: () => void;
	onLogout: () => void;
};

/** One CLI's subscription accounts on its Harness Account tab: the CLI's own
 * login and the accounts added in AO, with their limits, default and sign-in. */
export function AgentAccountsPanel({ provider, cliLogin, hostId }: { provider: AgentAccountProvider; cliLogin?: CliLoginControls; hostId?: string }) {
	const accounts = useAgentAccounts(true, hostId);
	const usage = useAgentAccountUsage(30, hostId);
	const actions = useAgentAccountActions(hostId);
	const loginKey = `${hostId ?? ""}|${provider}`;
	const [logins, setLogins] = useState(() => pendingLogins);
	const [loginNote, setLoginNote] = useState("");
	const [busy, setBusy] = useState<string | null>(null);
	const [error, setError] = useState("");
	const [removing, setRemoving] = useState<AgentAccount | null>(null);
	const tokensByAccount = new Map((usage.data ?? []).map((row) => [row.accountId, row.inputTokens + row.outputTokens]));
	const providerAccounts = (accounts.data ?? []).filter((account) => account.provider === provider);
	const hasMultipleAccounts = withoutSameLogins(providerAccounts).filter((account) => !account.device || account.signedIn).length > 1;
	const rows = withoutSameLogins(providerAccounts, providerAccounts.find((account) => account.default)?.id);
	const cliTwinOf = (account: AgentAccount) => account.device ? undefined : providerAccounts.find((other) => other.sameLoginAs === account.id && !rows.includes(other));
	const login = logins[loginKey];

	const run = useCallback(async (key: string, action: () => Promise<unknown>) => {
		setBusy(key);
		setError("");
		try {
			await action();
		} catch (err) {
			setError(err instanceof Error ? err.message : String(err));
		} finally {
			setBusy(null);
		}
	}, []);

	const setLogin = (next: AgentAccountLogin | undefined) => {
		pendingLogins = { ...pendingLogins, [loginKey]: next };
		setLogins(pendingLogins);
	};
	// accountId signs that saved account in again, in its own folder.
	const startLogin = (accountId?: string) => run(`login:${provider}`, async () => {
		if (login) await actions.cancelLogin(login.operationId).catch(() => undefined);
		setLogin(undefined);
		setLoginNote("");
		setLogin(await (accountId ? actions.signInAgain(accountId) : actions.startLogin(provider)));
	});
	// One check at a time: the CLI exiting checks on its own, and a second check
	// racing a click would find the sign-in already finished and report an error.
	const verifying = useRef(false);
	const checkLogin = (current: AgentAccountLogin) => {
		// A closed sign-in's terminal still reports its exit; there is nothing left to check.
		if (pendingLogins[loginKey]?.operationId !== current.operationId || verifying.current) return;
		void verifyLogin(current);
	};
	const verifyLogin = (current: AgentAccountLogin) => run(`verify:${provider}`, async () => {
		verifying.current = true;
		const result = await actions.verifyLogin(current.operationId).finally(() => { verifying.current = false; });
		if (result.status === "waiting") setLoginNote("Not signed in yet. Finish in the terminal, then check again.");
		else if (result.status === "not_subscription") setLoginNote("This is an API key, not a subscription. Sign in with your subscription account.");
		else {
			setLogin(undefined);
			if (result.status === "duplicate") setError(`${result.account?.email ?? ""} is already added.`);
			if (result.status === "mismatch") setError(`This account is ${[result.account?.email, result.account?.orgName].filter(Boolean).join(" · ")}. Sign in again with that login.`);
			if (result.status === "complete") {
				// A chat turn that sent the user here to log in gets them back.
				const ui = useUiStore.getState();
				const waiting = ui.loginReturn;
				if (waiting && agentAccountProviderFor(waiting.agentId) === provider) {
					ui.completeLoginReturn(waiting.agentId, hostId, result.account?.id);
				}
			}
		}
	});
	const closeLogin = (current: AgentAccountLogin) => {
		setLogin(undefined);
		void actions.cancelLogin(current.operationId).catch(() => undefined);
	};
	const requestedLogin = useUiStore((state) => state.accountLogin);
	useEffect(() => {
		if (hostId) return;
		const account = rows.find((row) => row.id === requestedLogin);
		if (!account || (account.device && (!cliLogin || cliLogin.disabled))) return;
		useUiStore.setState({ accountLogin: null });
		if (account.device) cliLogin?.onSignIn();
		else void startLogin(account.id);
	}, [requestedLogin, accounts.data, cliLogin?.disabled, hostId]);

	return <>
		<HarnessDetailGroup
			title="Subscriptions"
			action={<div className="flex items-center gap-1">
				<Tooltip><TooltipTrigger asChild><Button type="button" size="icon-sm" variant="ghost" aria-label="Refresh limits" disabled={busy !== null} onClick={() => void run("refresh", actions.refresh)}>{busy === "refresh" ? <LoaderCircle className="animate-spin" aria-hidden="true" /> : <RefreshCw aria-hidden="true" />}</Button></TooltipTrigger><TooltipContent>Refresh limits</TooltipContent></Tooltip>
				<Tooltip><TooltipTrigger asChild><Button type="button" size="icon-sm" variant="secondary" aria-label="Add account" data-terminal-focus-handoff="true" disabled={busy !== null} onClick={() => void startLogin()}><Plus aria-hidden="true" /></Button></TooltipTrigger><TooltipContent>Add account</TooltipContent></Tooltip>
			</div>}
		>
			{error ? <p role="alert" className="px-3 py-2.5 text-xs text-error">{error}</p> : null}
			{login ? <div className="px-3 py-2.5"><LoginTerminal login={login} hostId={hostId} note={loginNote} pending={busy === `verify:${provider}`} onCheck={checkLogin} onClose={closeLogin} /></div> : null}
			{accounts.isError ? <p role="alert" className="px-3 py-2.5 text-xs text-error">{accounts.error.message}</p> : null}
			{accounts.isLoading ? <p className="px-3 py-2.5 text-xs text-muted-foreground">Loading accounts…</p> : null}
			{/* The CLI login does not wait on the list: a cold read can take a while, and a failed one has no row. */}
			{cliLogin && !providerAccounts.some((account) => account.device) ? <div className="flex items-center justify-between gap-3 px-3 py-2.5">
				<p className="truncate text-sm font-medium text-foreground">{`${providerNames[provider]} CLI login`}</p>
				<Button type="button" size="sm" variant="ghost" data-terminal-focus-handoff="true" disabled={busy !== null || cliLogin.disabled} onClick={cliLogin.onSignIn}>Login</Button>
			</div> : null}
			{rows.map((account) => { const cliTwin = cliTwinOf(account); return <AccountRow
				key={account.id}
				account={account}
				name={agentAccountLabel(account, rows)}
				aoTokens={(tokensByAccount.get(account.id) ?? 0) + (cliTwin ? tokensByAccount.get(cliTwin.id) ?? 0 : 0) || undefined}
				busy={busy}
				cliLogin={account.device ? cliLogin : undefined}
				onMakeDefault={() => void run(`default:${account.id}`, () => actions.makeDefault(account.id))}
				onUseReset={() => void run(`reset:${account.id}`, () => actions.useReset(account.id))}
				onSignInAgain={() => void startLogin(account.id)}
				onRemove={() => { setError(""); setRemoving(account); }}
			/>; })}
			{!hostId && hasMultipleAccounts ? <AccountHandoffRow /> : null}
		</HarnessDetailGroup>
		{removing ? <ConfirmDialog open destructive
			title="Remove account"
			description={`Orchestrator stops the agents that run on ${agentAccountLabel(removing, rows)}, signs it out and deletes its folder. A stopped session continues on the default account when you open it. You can then move it to another account in its Summary.`}
			confirmLabel={busy === `remove:${removing.id}` ? "Removing…" : "Remove account"}
			busy={busy === `remove:${removing.id}`}
			error={error || undefined}
			onConfirm={() => void run(`remove:${removing.id}`, async () => { await actions.remove(removing.id); setRemoving(null); })}
			onOpenChange={(open) => { if (!open) setRemoving(null); }}
		/> : null}
	</>;
}

function AccountRow({ account, name, aoTokens, busy, cliLogin, onMakeDefault, onUseReset, onSignInAgain, onRemove }: {
	account: AgentAccount;
	name: string;
	aoTokens: number | undefined;
	busy: string | null;
	/** Only on the CLI's own login, which has no folder of its own to remove. */
	cliLogin?: CliLoginControls;
	onMakeDefault: () => void;
	onUseReset: () => void;
	onSignInAgain: () => void;
	onRemove: () => void;
}) {
	const plan = formatPlanName(account.plan);
	const resets = account.limits?.resetCredits ?? 0;
	const meta = [
		plan ? `${plan} plan` : null,
		// An API key (or a cloud provider login) launches the CLI but is not a
		// subscription: no limits, and no account to move a session to.
		account.signedIn ? null : account.loggedIn ? "Logged in without a subscription" : "Signed out",
		aoTokens ? `${formatCompactNumber(aoTokens)} tokens in Orchestrator, last 30 days` : null,
	].filter(Boolean).join(" · ");
	return <div className="px-3 py-2.5" data-agent-account={account.id}>
		<div className="flex items-start justify-between gap-3">
			<div className="min-w-0">
				<p className="truncate text-sm font-medium text-foreground">{name}</p>
				<p className="mt-0.5 truncate text-xs text-muted-foreground">{meta}</p>
			</div>
			<div className="flex shrink-0 items-center gap-2">
				{cliLogin
					? <Button type="button" size="sm" variant="ghost" data-terminal-focus-handoff="true" disabled={busy !== null || cliLogin.disabled} onClick={cliLogin.onSignIn}>Sign in again</Button>
					: !account.signedIn && !account.device
						? <Button type="button" size="sm" variant="ghost" data-terminal-focus-handoff="true" disabled={busy !== null} onClick={onSignInAgain}>Sign in again</Button>
						: null}
				{account.default
					? <span className="text-xs text-muted-foreground">Default for new tasks</span>
					: account.signedIn ? <Button type="button" size="sm" variant="ghost" disabled={busy !== null} onClick={onMakeDefault}>Make default</Button> : null}
				{resets > 0 ? <Tooltip><TooltipTrigger asChild><Button type="button" size="sm" variant="ghost" disabled={busy !== null} onClick={onUseReset}>{busy === `reset:${account.id}` ? <LoaderCircle className="animate-spin" aria-hidden="true" /> : <RotateCcw aria-hidden="true" />}Use reset</Button></TooltipTrigger><TooltipContent>{resets === 1 ? `${resets} reset available` : `${resets} resets available`}</TooltipContent></Tooltip> : null}
				{account.device
					? cliLogin?.canLogout && account.loggedIn ? <Button type="button" size="sm" variant="ghost" disabled={busy !== null || cliLogin.disabled} onClick={cliLogin.onLogout}>Log out</Button> : null
					: <Tooltip><TooltipTrigger asChild><Button type="button" size="icon-sm" variant="destructive-ghost" aria-label="Remove account" disabled={busy !== null} onClick={onRemove}><Trash2 aria-hidden="true" /></Button></TooltipTrigger><TooltipContent>Remove account</TooltipContent></Tooltip>}
			</div>
		</div>
		<AccountProblemNote account={account} />
		<AccountLimits account={account} />
	</div>;
}

/** Why the account's last check failed, in plain words. A failure that clears
 * on its own reads as a muted note beside the age of the numbers still shown;
 * one that needs the user is a warning. The CLI's own error is under Details. */
export function AccountProblemNote({ account }: { account: AgentAccount }) {
	const problem = describeAccountProblem(account);
	if (!problem) return null;
	const fetchedAt = account.limits?.windows.length ? account.limits.fetchedAt : undefined;
	const age = !problem.actionable && fetchedAt ? `Updated ${formatRelativeTime(fetchedAt, new Date())}` : null;
	return <p className={cn("mt-2 flex items-start gap-1.5 text-xs", problem.actionable ? "text-warning" : "text-muted-foreground")} data-account-problem={account.problemKind ?? "unavailable"}>
		{problem.actionable ? <TriangleAlert aria-hidden="true" className="mt-px size-icon-sm shrink-0" /> : null}
		<span className="min-w-0">
			{age ? `${age} · ${problem.text}` : problem.text}
			{problem.detail ? <> <Tooltip><TooltipTrigger asChild><button type="button" className="text-muted-foreground underline decoration-dotted underline-offset-2 hover:text-foreground focus-visible:text-foreground">Details</button></TooltipTrigger><TooltipContent className="max-w-sm break-words font-mono">{problem.detail}</TooltipContent></Tooltip></> : null}
		</span>
	</p>;
}

function AccountHandoffRow() {
	const { settings, isLoading } = useSettings();
	const { update, saving, error } = useUpdateAccountHandoff();
	return <>
		<HarnessDetailRow label={<span className="inline-flex items-center gap-1.5">
			Move to another account at a usage limit
			<Tooltip>
				<TooltipTrigger asChild>
					<Button type="button" size="icon-xs" variant="quiet" aria-label="Details">
						<Info className="size-icon-sm" aria-hidden="true" />
					</Button>
				</TooltipTrigger>
				<TooltipContent className="max-w-sm">Applies to Claude Code and Codex. When a Chat session hits a usage limit, Orchestrator moves it to another signed-in account with room and retries the prompt once. If no account has room, Orchestrator resumes the session at the reset when the provider reports one.</TooltipContent>
			</Tooltip>
		</span>}>
			<Switch
				aria-label="Move to another account at a usage limit"
				checked={settings?.accountHandoff ?? false}
				disabled={isLoading || saving || !settings}
				onCheckedChange={update}
			/>
		</HarnessDetailRow>
		{error ? <p role="alert" className="px-3 pb-2 text-xs text-error">{error}</p> : null}
	</>;
}

/** The account's limit meters, shared by the Harness Account tab and the session summary. */
export function AccountLimits({ account }: { account: AgentAccount }) {
	const windows = account.limits?.windows ?? [];
	const extra = account.limits?.extraUsage;
	if (windows.length === 0 && !extra?.enabled) return null;
	// One grid for every row, so bars and figures line up. The label keeps its
	// width; the reset time gives way first, and the bar stays short.
	return <div className="mt-3 space-y-2 text-xs">
		{windows.length ? <div className="grid grid-cols-[auto_minmax(0,1fr)_3rem_auto] items-center gap-x-2 gap-y-2">
			{windows.map((window) => <LimitRow key={window.id} window={window} />)}
		</div> : null}
		{extra?.enabled && extra.usedCredits != null && extra.monthlyLimit != null ? <p className="text-muted-foreground tabular-nums">{`Extra usage ${formatMoney(extra.usedCredits, extra.currency)} of ${formatMoney(extra.monthlyLimit, extra.currency)}`}</p> : null}
	</div>;
}

export function formatPlanName(plan: string | null | undefined): string | null {
	const value = plan?.trim();
	if (!value) return null;
	const known: Record<string, string> = { free: "Free", plus: "Plus", pro: "Pro", max: "Max", team: "Team", business: "Business", enterprise: "Enterprise" };
	return known[value.toLowerCase()] ?? value;
}

function formatPercentage(value: number): string {
	return `${new Intl.NumberFormat("en", { maximumFractionDigits: 1 }).format(value)}%`;
}

function formatCompactNumber(value: number): string {
	return new Intl.NumberFormat("en", { notation: "compact", maximumFractionDigits: 1 }).format(value);
}

/** A reset time: the hour today, or day and hour later; `full` is the tooltip. */
function formatResetTime(value: string | null | undefined): { visible: string; full: string } | null {
	if (!value) return null;
	const date = new Date(value);
	if (Number.isNaN(date.getTime())) return null;
	const now = new Date();
	const sameDay = date.getFullYear() === now.getFullYear() && date.getMonth() === now.getMonth() && date.getDate() === now.getDate();
	return {
		visible: new Intl.DateTimeFormat("en", sameDay ? { hour: "2-digit", minute: "2-digit" } : { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" }).format(date),
		full: new Intl.DateTimeFormat("en", { dateStyle: "full", timeStyle: "long" }).format(date),
	};
}

/** Formats an amount in the server's currency. A code Intl does not know
 * throws, so it falls back to the bare number and the code. */
function formatMoney(value: number, currency: string | undefined): string {
	try {
		return new Intl.NumberFormat("en", { style: "currency", currency: currency || "USD" }).format(value);
	} catch {
		return `${new Intl.NumberFormat("en", { maximumFractionDigits: 2 }).format(value)} ${currency ?? ""}`.trim();
	}
}

function LimitRow({ window }: { window: AgentAccountLimitWindow }) {
	// The provider reports consumed capacity; the meter fills as usage grows.
	const used = Math.max(0, Math.min(100, window.usedPercent));
	const value = formatPercentage(used);
	const reset = formatResetTime(window.resetsAt);
	const fill = used >= 100 ? "bg-error" : used >= 75 ? "bg-warning" : "bg-foreground/80";
	return <>
		<p className="whitespace-nowrap text-foreground">{window.label}</p>
		<p className="min-w-0 truncate text-muted-foreground" title={reset?.full}>{reset ? `Resets ${reset.visible}` : null}</p>
		<div role="progressbar" aria-label={`${window.label}, ${value} used`} aria-valuemin={0} aria-valuemax={100} aria-valuenow={used} className="h-1.5 w-full overflow-hidden rounded-full bg-muted"><div className={`h-full rounded-full ${fill}`} style={{ width: `${used}%` }} /></div>
		<p className="whitespace-nowrap text-right tabular-nums text-muted-foreground">{`${value} used`}</p>
	</>;
}

function LoginTerminal({ login, hostId, note, pending, onCheck, onClose }: {
	login: AgentAccountLogin;
	hostId?: string;
	note: string;
	pending: boolean;
	onCheck: (login: AgentAccountLogin) => void;
	onClose: (login: AgentAccountLogin) => void;
}) {
	const theme = useResolvedTheme();
	const shell = useShellMaybe();
	const [state, setState] = useState<TerminalSessionState>("connecting");
	const createMux = useCallback(() => {
		const base = hostId ? baseUrlForHost(hostId) : undefined;
		if (!base) throw new Error("Remote host disconnected");
		return createTerminalMux(muxUrlFromApiBase(base));
	}, [hostId]);
	const checkRef = useRef(onCheck);
	checkRef.current = onCheck;
	// The CLI exits when its sign-in finishes, so check once without a click.
	const handleState = useCallback((next: TerminalSessionState) => {
		setState(next);
		if (next === "exited") checkRef.current(login);
	}, [login]);
	return <div className="overflow-hidden rounded-md border border-border bg-terminal" data-settings-inline-edit="" data-testid="agent-account-login-terminal">
		<div className="flex min-h-10 items-center justify-between gap-3 border-b border-border px-3 py-2">
			<p className="truncate text-xs font-medium text-foreground">{`Sign in to ${providerNames[login.provider]}`}</p>
			<Button type="button" size="icon-sm" variant="quiet" aria-label="Close sign-in" className="shrink-0" onClick={() => onClose(login)}><X aria-hidden="true" /></Button>
		</div>
		<div className="h-[300px] min-h-0"><TerminalPane key={login.operationId} createMux={hostId ? createMux : undefined} daemonReady={hostId || !shell ? true : shell.daemonStatus.state === "ready"} focusRequested={state === "attached"} fontSize={12} onTerminalStateChange={handleState} terminalTarget={{ kind: "shell", handleId: login.shellTerminal.handleId, generation: login.shellTerminal.createdAt, title: login.shellTerminal.title }} theme={theme} /></div>
		<div className="flex items-center justify-between gap-3 border-t border-border px-3 py-2">
			<p className="min-w-0 truncate text-xs text-muted-foreground" role="status" aria-live="polite">{note}</p>
			<Button type="button" size="sm" variant="secondary" disabled={pending} onClick={() => onCheck(login)}>{pending ? <LoaderCircle className="animate-spin" aria-hidden="true" /> : null}Check sign-in</Button>
		</div>
	</div>;
}
