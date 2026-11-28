import { type ReactNode, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useCloseShellTerminal } from "../hooks/useShellTerminals";
import { useGitHubAuthRequirement, useGitHubAuthTerminal, useStartGitHubAuthTerminal, useSystemRequirementsGate } from "../hooks/useSystemRequirementsGate";
import type { TerminalSessionState } from "../hooks/useTerminalSession";
import { useShellMaybe } from "../lib/shell-context";
import { useResolvedTheme } from "../stores/ui-store";
import { TerminalPane } from "./TerminalPane";
import { GitHubIcon } from "./GitHubIcon";
import { InstallAction, useInstallRunner } from "./InstallDependencyDialog";
import { Button } from "./ui/button";

export type GitHubState = {
	/** False until both the CLI and sign-in checks have answered. */
	known: boolean;
	/** The CLI is installed and signed in, so the user's repositories can be listed. */
	hasGitHub: boolean;
	/**
	 * The CLI is known to be missing or signed out, so a git-related action should
	 * first offer to install it or sign in. A probe that failed or timed out is
	 * not a reason to block anyone, so unknown never counts as needing setup.
	 */
	needsSetup: boolean;
};

/** Reads the GitHub CLI state for project setup; the checks run only while this is mounted. */
export function WithGitHubState({ children }: { children: (state: GitHubState) => ReactNode }) {
	const { query, requirements } = useSystemRequirementsGate();
	const auth = useGitHubAuthRequirement();
	// A probe that errors, never starts (preview builds) or hangs must not leave
	// the source step on its placeholder: after a short wait, treat GitHub as unavailable.
	const [gaveUp, setGaveUp] = useState(false);
	useEffect(() => {
		const timer = window.setTimeout(() => setGaveUp(true), 4000);
		return () => window.clearTimeout(timer);
	}, []);
	const answered = (query.isSuccess || query.isError) && (auth.isSuccess || auth.isError);
	const known = answered || gaveUp;
	const installed = requirements.find((requirement) => requirement.id === "gh")?.satisfied !== false;
	const hasGitHub = known && installed && auth.data?.satisfied === true;
	const needsSetup = !installed || auth.data?.satisfied === false;
	return <>{children({ known, hasGitHub, needsSetup })}</>;
}

/** Install the GitHub CLI if it is missing, then sign in. Calls `onReady` once both are done. */
export function GitHubSetupPanel({ onReady }: { onReady: () => void }) {
	const { t } = useTranslation();
	const { query, requirements } = useSystemRequirementsGate();
	const cliMissing = requirements.find((requirement) => requirement.id === "gh")?.satisfied === false;
	const [terminalState, setTerminalState] = useState<TerminalSessionState>("idle");
	const loginRunning = terminalState === "connecting" || terminalState === "attached" || terminalState === "reattaching";
	const auth = useGitHubAuthRequirement(loginRunning);
	const startLogin = useStartGitHubAuthTerminal();
	const terminalQuery = useGitHubAuthTerminal();
	const terminal = terminalQuery.data;
	const { mutate: closeTerminal } = useCloseShellTerminal();
	const theme = useResolvedTheme();
	const shell = useShellMaybe();
	const authRefetch = useRef(auth.refetch);
	authRefetch.current = auth.refetch;
	const readyRef = useRef(onReady);
	readyRef.current = onReady;
	const install = useInstallRunner(() => {
		void Promise.resolve(query.refetch())
			.then(() => authRefetch.current())
			.then((result) => {
				if (result.data?.satisfied) readyRef.current();
			});
	});
	const { inspect } = install;
	useEffect(() => {
		if (cliMissing) void inspect("gh");
	}, [cliMissing, inspect]);

	// Signed in, from the login terminal or from outside the app: nothing left to do.
	const signedIn = auth.data?.satisfied === true;
	useEffect(() => {
		if (!signedIn) return;
		if (terminal) closeTerminal(terminal.handleId, { onSuccess: terminalQuery.clear });
		readyRef.current();
	}, [signedIn, terminal, closeTerminal, terminalQuery.clear]);
	// The login process ending usually means it finished; confirm with a fresh check.
	useEffect(() => {
		if (terminalState === "exited" || terminalState === "error") void authRefetch.current();
	}, [terminalState]);

	const loginEnded = terminalState === "exited" || terminalState === "error";
	return (
		<div className="flex flex-col gap-3">
			<GitHubIcon className="mx-auto my-10 size-10 text-foreground" />
			{cliMissing ? (
				<InstallAction
					primaryLabel={t("startup.installGh")}
					disabled={install.running}
					job={install.jobFor("gh")}
					planChecked={install.inspectionFinished("gh")}
					error={install.target === "gh" ? install.startError : undefined}
					onInstall={() => void install.start("gh")}
					t={t}
				/>
			) : (
				<>
					<Button
						type="button"
						variant="primary"
						className="w-full"
						disabled={startLogin.isPending || (loginRunning && !loginEnded)}
						onClick={() => {
							if (loginEnded && terminal) closeTerminal(terminal.handleId, { onSuccess: () => { terminalQuery.clear(); setTerminalState("idle"); startLogin.mutate(); } });
							else startLogin.mutate();
						}}
					>
						{startLogin.isPending ? t("startup.githubLoginStarting") : loginEnded ? t("startup.githubLoginTryAgain") : t("startup.githubLogin")}
					</Button>
					{startLogin.isError ? <p className="text-xs text-destructive" role="alert">{startLogin.error.message}</p> : null}
					{terminal ? (
						<div className="overflow-hidden rounded-lg border border-[var(--color-border-import-modal)] bg-terminal" data-testid="github-auth-terminal">
							<div className="h-[220px] min-h-0">
								<TerminalPane daemonReady={shell ? shell.daemonStatus.state === "ready" : true} focusRequested={terminalState === "attached"} fontSize={12} onTerminalStateChange={setTerminalState} terminalTarget={{ kind: "shell", handleId: terminal.handleId, generation: terminal.createdAt, title: terminal.title }} theme={theme} />
							</div>
						</div>
					) : null}
				</>
			)}
		</div>
	);
}

