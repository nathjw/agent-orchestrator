import type { ReactNode } from "react";
import { InspectorSection } from "@aoagents/product-ui";
import { ChevronRight, GitBranch, GitCommitHorizontal, Pencil } from "@/components/app-icons";
import { sessionBranchPresentation } from "../lib/session-branch";
import type { SessionGitActionKind } from "../stores/session-git-action-store";
import type { WorkspaceSession } from "../types/workspace";
import { BranchNamingLabel } from "./BranchNamingLabel";
import {
	BranchGitControls,
	branchGitStep,
	commitsRowView,
	gitActionDone,
	gitActionMessage,
	isPushed,
	sum,
	useAgentGitAction,
	useBranchFacts,
	type GitActionPlan,
	type GitFacts,
} from "./BranchGitActions";
import { Pressable } from "./ui/pressable";

/*
 * The branch summary as it was before the PR view: git rows above a list of
 * PR cards. The inspector shows it while the PR view preview (Developer mode)
 * is off. Delete this file with the prView flag.
 */

export function ClassicSessionBranchSummary({
	hostId,
	merged = false,
	onOpenFiles,
	openPRNumber,
	pullRequests,
	session,
	title,
}: {
	hostId?: string;
	merged?: boolean;
	onOpenFiles: () => void;
	/** The open or draft PR that new commits would update. */
	openPRNumber?: number;
	pullRequests: ReactNode;
	session: WorkspaceSession;
	title: string;
}) {
	const { showGit, facts } = useBranchFacts(session, hostId);
	const plan = gitActionPlan(facts, openPRNumber, merged);
	const { pending, run, error } = useAgentGitAction(session, hostId, "", (kind) =>
		// Only the PR view follows updates and conflict resolution.
		kind === "updateBase" || kind === "resolveConflicts" || gitActionDone(kind, facts, openPRNumber),
	);
	const step = branchGitStep(
		plan,
		(kind) => primaryLabel(kind, facts, openPRNumber),
		(kind) => run(kind, gitActionMessage(kind, facts.base, openPRNumber)),
		pending?.kind,
		error,
	);

	const cards = pullRequests ? <div className="flex flex-col gap-2 pb-3 last:pb-0">{pullRequests}</div> : null;
	if (!showGit) return cards ? <InspectorSection surface={false} title={title}>{cards}</InspectorSection> : null;

	const commitsRow = commitsRowView(facts);
	const hasWork = facts.uncommitted.length > 0 || commitsRow !== null;
	const { branch, naming } = sessionBranchPresentation(session);
	if (!branch && !naming && !pullRequests && !hasWork) return null;

	return (
		<InspectorSection surface={false} title={title}>
			<section aria-label="Branch" className="flex flex-col" data-testid="inspector-branch">
				{branch || naming ? <BranchLine base={facts.base} branch={branch} naming={naming} /> : null}
				{cards}
				{facts.uncommitted.length > 0 ? (
					<GitStatusRow
						additions={sum(facts.uncommitted, "additions")}
						deletions={sum(facts.uncommitted, "deletions")}
						icon={<Pencil aria-hidden="true" className="size-icon-sm shrink-0 text-muted-foreground" />}
						label={facts.uncommitted.length === 1 ? `${facts.uncommitted.length} uncommitted file` : `${facts.uncommitted.length} uncommitted files`}
						onClick={onOpenFiles}
					/>
				) : null}
				{commitsRow ? (
					<GitStatusRow
						additions={sum(facts.committed, "additions")}
						deletions={sum(facts.committed, "deletions")}
						icon={<GitCommitHorizontal aria-hidden="true" className="size-icon-sm shrink-0 text-muted-foreground" />}
						label={commitsRow.label}
						note={commitsRow.note}
						noteTone={commitsRow.noteTone}
						onClick={onOpenFiles}
					/>
				) : null}
				<BranchGitControls step={step} hasWork={hasWork} variant={openPRNumber === undefined ? "primary" : "secondary"} />
			</section>
		</InspectorSection>
	);
}

function BranchLine({ base, branch, naming }: { base?: string; branch?: string; naming: boolean }) {
	return (
		<div className="flex min-w-0 items-center gap-1.5 pb-3 font-mono last:pb-0 text-xs text-muted-foreground">
			<GitBranch aria-hidden="true" className="size-icon-2xs shrink-0" />
			{naming ? <BranchNamingLabel /> : <span className="min-w-0 truncate" title={branch}>
				{branch}
			</span>}
			{base && !naming ? <span className="shrink-0 text-passive">→ {base}</span> : null}
		</div>
	);
}

function GitStatusRow({
	additions,
	deletions,
	icon,
	label,
	note,
	noteTone,
	onClick,
}: {
	additions: number;
	deletions: number;
	icon: ReactNode;
	label: string;
	note?: string;
	noteTone?: "warn" | "muted";
	onClick: () => void;
}) {
	return (
		<Pressable
			className="-mx-1.5 flex min-h-8 items-center gap-2 rounded-md px-1.5 text-sm transition-colors hover:bg-interactive-hover"
			onClick={onClick}
		>
			{icon}
			<span className="flex min-w-0 flex-1 items-baseline gap-1.5 text-sm">
				<span className="truncate">{label}</span>
				{note ? (
					<span className={noteTone === "warn" ? "shrink-0 text-xs text-status-in-review" : "shrink-0 text-xs text-passive"}>{note}</span>
				) : null}
			</span>
			<span className="inline-flex shrink-0 gap-1.5 font-mono text-xs tabular-nums">
				<span className="text-success">+{additions}</span>
				<span className="text-error">−{deletions}</span>
			</span>
			<ChevronRight aria-hidden="true" className="size-icon-sm shrink-0 text-passive" />
		</Pressable>
	);
}

function gitActionPlan(facts: GitFacts, openPRNumber: number | undefined, merged = false): GitActionPlan | null {
	if (!facts.loaded) return null;
	const dirty = facts.uncommitted.length > 0;
	const unpushed = facts.branch?.unpushed ?? 0;
	if (openPRNumber !== undefined) {
		if (dirty) return { primary: "commitPush", menu: ["commit"] };
		if (unpushed > 0) return { primary: "push", menu: [] };
		return null;
	}
	if (dirty) return { primary: "createPR", menu: ["commit", "commitPush", "createDraftPR"] };
	if (unpushed > 0) return { primary: "createPR", menu: ["push", "createDraftPR"] };
	if (!merged && facts.branch && facts.branch.commits > 0) return { primary: "createPR", menu: ["createDraftPR"] };
	return null;
}

function primaryLabel(kind: SessionGitActionKind, facts: GitFacts, openPRNumber: number | undefined): string {
	if (kind === "commitPush") return `Commit & push to #${openPRNumber}`;
	if (kind === "push") return `Push to #${openPRNumber}`;
	if (facts.uncommitted.length > 0) return "Commit & create PR";
	if (!isPushed(facts.branch)) return "Push & create PR";
	return "Create PR";
}
