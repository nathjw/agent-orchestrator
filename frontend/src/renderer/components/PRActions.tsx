import { apiErrorException } from "../lib/api-error-exception";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ArrowUpFromLine, ChevronDown, GitCommitHorizontal, GitMerge, GitPullRequest, GitPullRequestClosed, GitPullRequestDraft, Loader2, RefreshCw, type LucideIcon } from "lucide-react";
import { useState } from "react";
import { prStackQueryKey, usePRStack } from "../hooks/usePRStack";
import type { SessionPRSummary } from "../hooks/useSessionScmSummary";
import { sessionScmSummaryQueryKey } from "../hooks/useSessionScmSummary";
import { workspaceQueryKeyForHost } from "../hooks/useWorkspaceQuery";
import { clientForSessionHost } from "../lib/host-clients";
import { prSummaryBlockReason, type PRBlockReason } from "../lib/pr-display";
import { stackBlocker, stackLayersToLand } from "../lib/pr-stack";
import { usesPreviewWorkspaceData as usePreviewData } from "../lib/preview-mode";
import { cn } from "../lib/utils";
import type { SessionGitActionKind } from "../stores/session-git-action-store";
import type { BranchGitStep } from "./SessionBranchSummary";
import { ConfirmDialog } from "./ConfirmDialog";
import { prStateIcon } from "./PRPills";
import { Button } from "./ui/button";
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuLabel,
	DropdownMenuRadioGroup,
	DropdownMenuRadioItem,
	DropdownMenuSeparator,
	DropdownMenuTrigger,
} from "./ui/dropdown-menu";

type PRMergeMethod = "squash" | "merge" | "rebase";
type PRStateAction = "close" | "reopen" | "ready" | "draft";

const MERGE_METHODS: PRMergeMethod[] = ["squash", "merge", "rebase"];

/** The merge method picked per repository; outlives the card like GitHub's own choice. */
const chosenMethod = new Map<string, PRMergeMethod>();

export function resetPRMergeMethods() {
	chosenMethod.clear();
}

const gitIcon: Record<SessionGitActionKind, LucideIcon> = {
	commitPush: ArrowUpFromLine,
	push: ArrowUpFromLine,
	commit: GitCommitHorizontal,
	updateBase: RefreshCw,
	resolveConflicts: GitMerge,
	createPR: GitPullRequest,
	createDraftPR: GitPullRequestDraft,
};

/** Refreshes what the inspector shows of the PR after a write to the provider. */
function useRefreshPR(sessionId: string, hostId?: string) {
	const queryClient = useQueryClient();
	return () => Promise.all([
		queryClient.invalidateQueries({ queryKey: sessionScmSummaryQueryKey(sessionId, hostId) }),
		queryClient.invalidateQueries({ queryKey: workspaceQueryKeyForHost(hostId) }),
	]);
}

/**
 * Changes a PR's state on the provider. The UI shows the confirmed state at once;
 * the refetch reconciles the rest (the workspace refetch alone can take several
 * seconds) without holding the control.
 */
function usePRStateChange(pr: SessionPRSummary, sessionId: string, hostId?: string, onChanged?: () => void) {
	const queryClient = useQueryClient();
	const refresh = useRefreshPR(sessionId, hostId);
	const showState = (state: SessionPRSummary["state"], changedAt: string) => {
		queryClient.setQueryData<{ prs: SessionPRSummary[]; linkedPrs: unknown[] }>(
			sessionScmSummaryQueryKey(sessionId, hostId),
			(current) => current ? {
				...current,
				prs: current.prs.map((cached) => cached.url === pr.url ? { ...cached, state, stateChangedAt: changedAt, updatedAt: changedAt } : cached),
			} : current,
		);
	};
	const change = useMutation({
		mutationFn: async (action: PRStateAction) => {
			if (usePreviewData) return undefined;
			const { data, error } = await clientForSessionHost(hostId).POST("/api/v1/prs/{id}/state", {
				params: { path: { id: String(pr.number) } },
				body: { prUrl: pr.url, action },
			});
			if (error) throw apiErrorException(error, failureMessage[action](pr.number));
			return data;
		},
		onSuccess: (result) => {
			onChanged?.();
			if (result?.state) showState(result.state, result.stateChangedAt);
			void refresh();
		},
	});
	return { change, refresh, showState };
}

/**
 * A PR's one action button, as in other agent apps: it does the next step,
 * the branch's work first (commit and push, update from main), then what the
 * PR is waiting for (Ready for review on a draft; Reopen when closed; merge
 * with the chosen method; or, on a stacked PR, the layers up to it together,
 * since merging one alone would land it on its parent's branch), and its menu
 * holds everything else: the other
 * branch steps, the merge method and Close. Merge stays visible while the PR
 * isn't ready, greyed out with the reason.
 */
export function PRActionButton({ canMerge, git, hostId, pr, sessionId }: {
	/** Readiness allows merging, fenced to the head commit the card shows. */
	canMerge: boolean;
	/** The branch's git step, when this is the PR the branch updates. */
	git?: BranchGitStep;
	hostId?: string;
	pr: SessionPRSummary;
	sessionId: string;
}) {
	const queryClient = useQueryClient();
	const repoKey = pr.repo || pr.url;
	const [method, setMethod] = useState<PRMergeMethod>(() => chosenMethod.get(repoKey) ?? "squash");
	const [confirmClose, setConfirmClose] = useState(false);
	const [confirmStack, setConfirmStack] = useState(false);
	const { change, refresh, showState } = usePRStateChange(pr, sessionId, hostId, () => setConfirmClose(false));
	const stackQuery = usePRStack(pr, hostId, pr.state === "open" || pr.state === "draft");
	const stack = stackQuery.data?.stack;
	const landing = stackLayersToLand(stack, pr.number);

	const merge = useMutation({
		mutationFn: async () => {
			if (usePreviewData) return undefined;
			const { data, error } = await clientForSessionHost(hostId).POST("/api/v1/prs/{id}/merge", {
				params: { path: { id: String(pr.number) } },
				// The PR view merges a PR nothing checks; the daemon confirms it first.
				body: { prUrl: pr.url, expectedHeadSha: pr.headSha, method, allowNoChecks: true },
			});
			if (error) throw apiErrorException(error, `Could not merge PR #${pr.number}.`);
			return data;
		},
		onSuccess: async (result) => {
			// The card turns merged at once; the next sync confirms it.
			if (result?.state === "merged") {
				showState(result.state, result.stateChangedAt);
				void queryClient.invalidateQueries({ queryKey: workspaceQueryKeyForHost(hostId) });
				return;
			}
			await refresh();
		},
	});
	const mergeStack = useMutation({
		mutationFn: async () => {
			if (usePreviewData) return undefined;
			const { data, error } = await clientForSessionHost(hostId).POST("/api/v1/prs/{id}/stack/merge", {
				params: { path: { id: String(pr.number) } },
				body: { prUrl: pr.url, method, allowNoChecks: true, expectedHeads: (landing ?? []).map(({ headSha, number }) => ({ headSha, number })) },
			});
			if (error) throw apiErrorException(error, "Could not merge the stack.");
			return data;
		},
		onSuccess: async (result) => {
			setConfirmStack(false);
			if (result?.status === "merged") showState("merged", result.stateChangedAt);
			void queryClient.invalidateQueries({ queryKey: prStackQueryKey(pr.url, hostId) });
			await refresh();
		},
	});
	if (pr.state === "merged" || !pr.url) return null;
	const busy = merge.isPending || mergeStack.isPending || change.isPending;
	const open = pr.state === "open" || pr.state === "draft";
	const lowerBlock = landing ? stackBlocker(landing, pr.number) : undefined;
	const blocker = lowerBlock
		? `#${lowerBlock.number}: ${blockReasonLabel[lowerBlock.reason]}`
		: canMerge ? undefined : blockedSentence[prSummaryBlockReason(pr) ?? "provider"];
	// Until the stack is known, a merge can't say what it would land. A failed read
	// doesn't hold it up: the daemon re-checks before merging.
	const mergeAllowed = canMerge && !lowerBlock && !stackQuery.isLoading;
	const severalLayers = landing && landing.length > 1 ? landing : undefined;
	const mergeNow = severalLayers ? () => setConfirmStack(true) : landing ? () => mergeStack.mutate() : () => merge.mutate();
	const merging = merge.isPending || mergeStack.isPending;
	const mergeNotice = mergeStack.data?.status === "enqueued" ? "The stack joined the merge queue." : mergeStack.data?.status === "pending" ? "Still merging on GitHub." : null;
	const methodLabel = mergeMethods[method];
	const mergeLabel = severalLayers ? `Merge through #${pr.number} · ${severalLayers.length} PRs` : methodLabel;
	const choose = (next: string) => {
		const value = next as PRMergeMethod;
		chosenMethod.set(repoKey, value);
		setMethod(value);
	};

	// The next step: the branch's work first, then what the PR is waiting for.
	const gitPrimary = git?.pending
		? { label: git.pending, aria: git.pending, icon: Loader2, run: () => {}, disabled: true, tone: "secondary" as const, spinning: true }
		: git?.primary
			? { label: git.primary.label, aria: git.primary.label, icon: gitIcon[git.primary.kind], run: () => git.run(git.primary!.kind), disabled: busy, tone: "secondary" as const, spinning: false }
			: undefined;
	const prPrimary = pr.state === "draft"
		? { label: "Ready for review", aria: "Ready for review", icon: GitPullRequest, run: () => change.mutate("ready"), disabled: busy, tone: "secondary" as const }
		: pr.state === "closed"
			? { label: "Reopen pull request", aria: "Reopen pull request", icon: GitPullRequest, run: () => change.mutate("reopen"), disabled: busy, tone: "secondary" as const }
			: { label: merging ? "Merging…" : mergeLabel, aria: severalLayers ? mergeLabel : `${methodLabel}: PR #${pr.number}`, icon: GitMerge, run: mergeNow, disabled: busy || !mergeAllowed, tone: mergeAllowed ? "go" as const : "secondary" as const };
	const primary = gitPrimary ?? { ...prPrimary, spinning: false };
	const gitMenu = (git?.menu ?? []).filter((step) => step.kind !== git?.primary?.kind);
	// Ready for review, when branch work holds the button on a draft.
	const stateSteps = pr.state === "draft" && gitPrimary ? [{ key: "ready" as const, label: "Ready for review", icon: GitPullRequest }] : [];
	const errorText = [merge.error, change.error, confirmStack ? null : mergeStack.error].find((value): value is Error => value instanceof Error && !confirmClose)?.message ?? git?.error ?? null;

	return (
		<div className="flex min-w-0 flex-col items-stretch gap-1" data-testid="pr-action-button">
			<div className="flex w-full items-stretch">
				<Button
					aria-label={primary.aria}
					className={cn(
						"gap-1 rounded-r-none px-2 text-xs",
						"min-w-0 flex-1",
						// The raised button draws its face, edge, hover and press from
						// --button-color, so the merge green sets that, not just the fill.
						primary.tone === "go" ? "[--button-color:var(--color-success)] text-on-foreground" : "",
					)}
					disabled={primary.disabled}
					onClick={primary.run}
					size="sm"
					title={!gitPrimary && pr.state === "open" && blocker ? blocker : undefined}
					type="button"
					variant={primary.tone === "go" ? "primary" : "secondary"}
				>
					{primary.spinning || (!gitPrimary && busy && (merging || change.variables === "ready" || change.variables === "reopen")) ? <Loader2 aria-hidden="true" className="size-icon-sm animate-spin" /> : <primary.icon aria-hidden="true" className="size-icon-sm" />}
					<span className="truncate">{primary.label}</span>
				</Button>
				<DropdownMenu>
					<DropdownMenuTrigger asChild>
						<Button
							aria-label={`More actions for PR #${pr.number}`}
							className={cn(
								"rounded-l-none border-l px-1",
								"w-control-md px-0",
								primary.tone === "go" ? "[--button-color:var(--color-success)] border-l-on-foreground/25 text-on-foreground" : "border-border",
							)}
							disabled={busy || Boolean(git?.pending)}
							size="sm"
							type="button"
							variant={primary.tone === "go" ? "primary" : "secondary"}
						>
							<ChevronDown aria-hidden="true" className="size-icon-sm" />
						</Button>
					</DropdownMenuTrigger>
					<DropdownMenuContent align="end" className="w-64 max-w-[calc(100vw-2rem)]">
						{gitMenu.length > 0 ? (
							<>
								<DropdownMenuLabel className="text-micro font-medium text-muted-foreground">Branch</DropdownMenuLabel>
								{gitMenu.map((step) => {
									const Icon = gitIcon[step.kind];
									return <DropdownMenuItem key={step.kind} onSelect={() => git?.run(step.kind)}><Icon aria-hidden="true" />{step.label}</DropdownMenuItem>;
								})}
								<DropdownMenuSeparator />
							</>
						) : null}
						{open ? (
							<>
								<DropdownMenuLabel className="text-micro font-medium text-muted-foreground">Merge method</DropdownMenuLabel>
								<DropdownMenuRadioGroup onValueChange={choose} value={method}>
									{MERGE_METHODS.map((value) => (
										<DropdownMenuRadioItem key={value} value={value}>{mergeMethods[value]}</DropdownMenuRadioItem>
									))}
								</DropdownMenuRadioGroup>
								{/* With branch work on the button, merging is still one pick away. */}
								{gitPrimary && pr.state === "open" ? (
									<DropdownMenuItem disabled={!mergeAllowed || busy} onSelect={mergeNow} title={blocker}>
										<GitMerge aria-hidden="true" />
										{mergeLabel}
									</DropdownMenuItem>
								) : null}
								<DropdownMenuSeparator />
								{stateSteps.map((step) => (
									<DropdownMenuItem disabled={busy} key={step.key} onSelect={() => change.mutate(step.key)}>
										<step.icon aria-hidden="true" />
										{step.label}
									</DropdownMenuItem>
								))}
								<DropdownMenuItem className="text-error focus:text-error" onSelect={() => setConfirmClose(true)}>
									<GitPullRequestClosed aria-hidden="true" />
									Close pull request
								</DropdownMenuItem>
							</>
						) : (
							<DropdownMenuItem onSelect={() => change.mutate("reopen")}>
								<GitPullRequest aria-hidden="true" />
								Reopen pull request
							</DropdownMenuItem>
						)}
					</DropdownMenuContent>
				</DropdownMenu>
			</div>
			{errorText ? <p className="m-0 text-xs leading-normal text-error" role="status">{errorText}</p> : null}
			{mergeNotice ? <p className="m-0 text-xs leading-normal text-muted-foreground" role="status">{mergeNotice}</p> : null}
			<ConfirmDialog
				busy={change.isPending}
				confirmLabel="Close pull request"
				description={`This closes PR #${pr.number} without merging it. You can reopen it later.`}
				destructive
				error={change.error instanceof Error && confirmClose ? change.error.message : null}
				onConfirm={() => change.mutate("close")}
				onOpenChange={(next) => { setConfirmClose(next); if (!next) change.reset(); }}
				open={confirmClose}
				title={`Close PR #${pr.number}?`}
			/>
			{severalLayers ? (
				<ConfirmDialog
					busy={mergeStack.isPending}
					confirmLabel="Merge stack"
					description={`${severalLayers.map(({ number }) => `#${number}`).join(", ")} will land on ${stack?.baseBranch ?? pr.targetBranch} together using ${methodLabel}. If one can't merge, none will.`}
					error={mergeStack.error instanceof Error ? mergeStack.error.message : null}
					onConfirm={() => mergeStack.mutate()}
					onOpenChange={(next) => { setConfirmStack(next); if (!next) mergeStack.reset(); }}
					open={confirmStack}
					title={`Merge ${severalLayers.length} pull requests?`}
				/>
			) : null}
		</div>
	);
}

/** The tint behind each state's pill; its text takes the state's own colour. */
const stateTint: Record<SessionPRSummary["state"], string> = {
	draft: "bg-muted",
	open: "bg-success/15",
	merged: "bg-status-merged/15",
	closed: "bg-error/15",
};

const stateLabel = {
	draft: "Draft",
	open: "Open",
	merged: "Merged",
	closed: "Closed",
} as const;

/**
 * The state pill at the top of a PR's tab, and the place to change it, in
 * GitHub's words: an open PR can convert to a draft or close, a draft can be
 * marked ready for review or close, and a closed one can reopen. Closing asks
 * first, as it does on the card. A merged PR is done, so its pill is only a label.
 */
export function PRStateMenu({ hostId, pr, sessionId }: { hostId?: string; pr: SessionPRSummary; sessionId: string }) {
	const [confirmClose, setConfirmClose] = useState(false);
	const { change } = usePRStateChange(pr, sessionId, hostId, () => setConfirmClose(false));
	const { icon: Icon, className } = prStateIcon[pr.state];
	const pill = cn("inline-flex h-7 shrink-0 items-center gap-1.5 rounded-full px-2.5 text-control font-medium", stateTint[pr.state], className);
	const label = stateLabel[pr.state];
	if (pr.state === "merged" || !pr.url) {
		return <span className={pill} data-testid="pr-state"><Icon aria-hidden="true" className="size-icon-sm" />{label}</span>;
	}
	const actions: { key: PRStateAction; label: string; icon: LucideIcon; destructive?: boolean }[] = pr.state === "closed"
		? [{ key: "reopen", label: "Reopen pull request", icon: GitPullRequest }]
		: [
			pr.state === "draft"
				? { key: "ready", label: "Ready for review", icon: GitPullRequest }
				: { key: "draft", label: "Convert to draft", icon: GitPullRequestDraft },
			{ key: "close", label: "Close pull request", icon: GitPullRequestClosed, destructive: true },
		];
	const choose = (action: PRStateAction) => {
		if (action === "close") setConfirmClose(true);
		else change.mutate(action);
	};
	const error = change.error instanceof Error && !confirmClose ? change.error.message : null;
	return (
		<>
			<DropdownMenu>
				<DropdownMenuTrigger asChild>
					<button
						aria-label={`Change the state of PR #${pr.number}, now ${label}`}
						className={cn(pill, "transition-opacity hover:opacity-80 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60 disabled:opacity-60")}
						data-testid="pr-state"
						disabled={change.isPending}
						type="button"
					>
						{change.isPending ? <Loader2 aria-hidden="true" className="size-icon-sm animate-spin" /> : <Icon aria-hidden="true" className="size-icon-sm" />}
						{label}
						<ChevronDown aria-hidden="true" className="size-icon-xs" />
					</button>
				</DropdownMenuTrigger>
				<DropdownMenuContent align="start" className="min-w-44">
					{actions.map(({ key, label: actionLabel, icon: ActionIcon, destructive }) => (
						<DropdownMenuItem className={destructive ? "text-error focus:text-error" : undefined} key={key} onSelect={() => choose(key)}>
							<ActionIcon aria-hidden="true" />
							{actionLabel}
						</DropdownMenuItem>
					))}
				</DropdownMenuContent>
			</DropdownMenu>
			{error ? <p className="m-0 basis-full text-xs text-error" role="status">{error}</p> : null}
			<ConfirmDialog
				busy={change.isPending}
				confirmLabel="Close pull request"
				description={`This closes PR #${pr.number} without merging it. You can reopen it later.`}
				destructive
				error={change.error instanceof Error && confirmClose ? change.error.message : null}
				onConfirm={() => change.mutate("close")}
				onOpenChange={(next) => { setConfirmClose(next); if (!next) change.reset(); }}
				open={confirmClose}
				title={`Close PR #${pr.number}?`}
			/>
		</>
	);
}

/** Why Merge is greyed out, as one plain line. */
const blockedSentence = {
	draft: "Mark it ready for review to merge.",
	conflict: "Merging opens once the conflict with the base branch is resolved.",
	checks: "Merging opens once the failing checks pass.",
	cancelled: "A check was cancelled and nothing replaced it. Re-run it to get a result.",
	checking: "Waiting for checks and mergeability.",
	changes: "Merging opens once the requested changes are addressed.",
	review: "Merging opens once a required review approves it.",
	threads: "Merging opens once the open review threads are resolved.",
	provider: "GitHub doesn't allow merging this pull request yet.",
} as const;

/** The same reasons as a label, short enough for a row. */
export const blockReasonLabel: Record<PRBlockReason, "Draft" | "Merge conflict" | "Checks failing" | "Checks cancelled" | "Checks running" | "Changes requested" | "Review required" | "Unresolved threads"> = {
	draft: "Draft",
	conflict: "Merge conflict",
	checks: "Checks failing",
	cancelled: "Checks cancelled",
	checking: "Checks running",
	changes: "Changes requested",
	review: "Review required",
	threads: "Unresolved threads",
};

const failureMessage = {
	ready: (number: number) => `Could not mark PR #${number} ready for review.`,
	draft: (number: number) => `Could not convert PR #${number} to a draft.`,
	close: (number: number) => `Could not close PR #${number}.`,
	reopen: (number: number) => `Could not reopen PR #${number}.`,
};

const mergeMethods = {
	squash: "Squash and merge",
	merge: "Create a merge commit",
	rebase: "Rebase and merge",
};
