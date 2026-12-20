import { useTaskTypes } from "../hooks/useTaskTypes";
import { useTaskWorkflow, taskWorkflowKey } from "../hooks/useTaskWorkflow";
import { reviewArchiveStatus } from "../lib/task-presentation";
import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import {
	ArrowUpRight,
	BadgeCheck,
	CircleCheck,
	CircleX,
	Clock3,
	Eye,
	GitCommitHorizontal,
	GitPullRequest,
	Loader2,
	ShieldCheck,
	TriangleAlert,
} from "lucide-react";
import { Button } from "./ui/button";
import { cn } from "../lib/utils";
import {
	InspectorPullRequestCardView,
	type InspectorPullRequest,
	InspectorSection,
} from "@aoagents/product-ui";
import type { components } from "../../api/schema";
import { clientForSessionHost } from "../lib/host-clients";
import { apiErrorException } from "../lib/api-error-exception";
import { useConnectedHosts } from "../hooks/useHostConnection";
import { ProductExternalLink } from "./ProductExternalLink";

type Workflow = components["schemas"]["DomainTaskWorkflow"];

const reviewStatusStyle = {
	pending: {
		icon: Clock3,
		color: "text-muted-foreground",
		tone: "passive",
		label: "Review pending",
	},
	running: {
		icon: Loader2,
		color: "text-working",
		tone: "review",
		label: "Review running",
	},
	completed: {
		icon: CircleCheck,
		color: "text-success",
		tone: "success",
		label: "Review completed",
	},
	failed: {
		icon: CircleX,
		color: "text-error",
		tone: "error",
		label: "Review failed",
	},
	cancelled: {
		icon: CircleX,
		color: "text-muted-foreground",
		tone: "passive",
		label: "Review cancelled",
	},
} as const;

export function ReviewTargetDetails({
	task,
	compact = false,
}: {
	task: Workflow;
	compact?: boolean;
}) {
	const target = task.reviewTarget;
	const attempt = task.reviewRequests?.[0];
	if (!target)
		return (
			<span className="text-xs text-muted-foreground">
				PR Review · No review target
			</span>
		);
	const status = attempt?.status ?? "pending";
	const style = reviewStatusStyle[status];
	const changes =
		status === "completed" && attempt?.result?.verdict === "changes_requested";
	const StatusIcon = changes ? TriangleAlert : style.icon;
	const color = changes ? "text-warning" : style.color;
	const label =
		style.label + (changes ? ` · Changes requested` : "");
	const head = (status === "completed" ? `Reviewed head: ${attempt?.targetSha.slice(0, 12) ?? "—"}` : `Target head: ${attempt?.targetSha.slice(0, 12) ?? "—"}`);
	const changed = status === "completed" && attempt && target.headSha && target.headSha !== attempt.targetSha;
	const changedNotice = changed ? (
		<p className="flex items-start gap-1.5 text-xs leading-relaxed text-warning">
			<TriangleAlert aria-hidden="true" className="mt-0.5 size-3 shrink-0" />
			New commits since review · No review of the new head requested
		</p>
	) : null;
    const evidence = <div className="space-y-1 text-[11px] text-muted-foreground">
        {target.observationUnavailable ? <p role="status" className="text-warning">Provider observation unavailable · showing last confirmed facts</p> : null}
        <p>{`CI: ${target.ciObservedAt ? target.ci || "unknown" : "unavailable"} · Provider review: ${target.reviewObservedAt ? target.review?.replaceAll("_", " ") || "none" : "unavailable"}${target.reviewPartial ? " (partial)" : ""}`}</p>
        {!compact ? <><p>{`Last confirmed observation: ${new Date(target.updatedAt).toLocaleString("en")}`}</p>{target.observationUnavailable && target.lastAttemptAt ? <p>{`Last attempt: ${new Date(target.lastAttemptAt).toLocaleString("en")}`}</p> : null}</> : null}
    </div>;
	const statusIcon = (
		<StatusIcon
			aria-hidden="true"
			className={cn(
				"size-3.5 shrink-0",
				color,
				status === "running" && "animate-spin",
			)}
		/>
	);
	if (compact)
		return (
			<div className="min-w-0 space-y-2 text-xs" data-testid="review-target">
				<div className="flex items-center gap-1.5 text-[11px] font-medium text-muted-foreground">
					<Eye aria-hidden="true" className="size-3 shrink-0" />
					Review target · Review only
				</div>
				<ProductExternalLink
					className="flex min-w-0 items-start gap-1.5 rounded-sm font-medium text-foreground hover:underline focus-visible:ring-2 focus-visible:ring-ring"
					href={target.prUrl}
					stopPropagation
				>
					<GitPullRequest
						aria-hidden="true"
						className="mt-0.5 size-3.5 shrink-0 text-muted-foreground"
					/>
					<span className="min-w-0 break-words">
						#{target.number} {target.title}
					</span>
					<ArrowUpRight
						aria-hidden="true"
						className="mt-0.5 size-3 shrink-0 text-muted-foreground"
					/>
				</ProductExternalLink>
				<p
					className={cn(
						"flex items-start gap-1.5 font-medium leading-relaxed",
						color,
					)}
				>
					{statusIcon}
					<span>{label}</span>
				</p>
				<p className="flex items-center gap-1.5 font-mono text-[10px] text-muted-foreground">
					<GitCommitHorizontal aria-hidden="true" className="size-3 shrink-0" />
					{head}
				</p>
                <p className="text-muted-foreground">{target.state ?? "open"}</p>
				{changedNotice}
                {evidence}
				<p className="text-muted-foreground">{`Task ${task.lifecycle} · ${reviewArchiveStatus(task)}`}</p>
			</div>
		);
	const state = target.state ?? "open";
	const pr: InspectorPullRequest = {
		...target,
		href: target.prUrl,
		// Provider images are outside the thin client CSP; use the shared initials fallback.
		authorAvatarUrl: null,
		state,
		stateLabel: state,
		repositoryLabel: target.repo,
		changedFiles: target.changedFiles ?? 0,
		additions: target.additions ?? 0,
		deletions: target.deletions ?? 0,
		card: {
			primary: {
				key: "review",
				label,
				detail: head,
				links: [],
				tone: changes ? "warning" : style.tone,
				breathe: status === "running",
			},
			supporting: [],
		},
	};
	const PublicationIcon = attempt?.publish ? BadgeCheck : ShieldCheck;
	return (
		<div className="min-w-0 space-y-2" data-testid="review-target">
			<p className="flex items-center gap-1.5 text-xs font-medium text-muted-foreground">
				<Eye aria-hidden="true" className="size-3.5" />
				Review target · Review only
			</p>
			{state === "merged" ? <p className={cn("text-xs font-medium", color)}>{label}</p> : null}
			<InspectorPullRequestCardView
				pr={pr}
				externalLink={ProductExternalLink}
				openLabel={`Open PR #${target.number}`}
				pullRequestIcon={<GitPullRequest aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground" />}
				statusNotice={<div className="mt-2 space-y-2 border-t border-border pt-2 text-xs leading-relaxed">
						{changedNotice}
                        {evidence}
                        <p className="font-mono break-all">{`Current head: ${target.headSha || "unavailable"}`}</p>
                        <p className="text-muted-foreground">{`Task ${task.lifecycle} · ${reviewArchiveStatus(task)}`}</p>
                        {attempt ? (
							<>
								<p
									className={cn(
										"flex items-center gap-1.5",
										attempt.result?.githubReviewId
											? "text-success"
											: "text-muted-foreground",
									)}
								>
									<PublicationIcon
										aria-hidden="true"
										className="size-3.5 shrink-0"
									/>
									{attempt.publish
										? attempt.result?.githubReviewId
											? "Provider publication verified"
											: "Provider publication pending"
										: "Internal review only"}
								</p>
								{attempt.error || attempt.publicationError ? (
									<p className="text-error" role="alert">
										{attempt.error || attempt.publicationError}
									</p>
								) : null}
								{attempt.result?.body ? (
									<details className="rounded-md border border-border bg-background/40 px-2.5 py-2">
										<summary className="cursor-pointer font-medium text-foreground">
											Report
										</summary>
										<p className="mt-2 whitespace-pre-wrap break-words text-muted-foreground">
											{attempt.result.body}
										</p>
									</details>
								) : null}
								{attempt.result?.githubReviewId && target.provider === "github" ? (
                                    <ProductExternalLink href={`${target.prUrl}#pullrequestreview-${encodeURIComponent(attempt.result.githubReviewId)}`} stopPropagation>Published review</ProductExternalLink>
                                ) : null}
                                <p className="text-muted-foreground">{`Attempt: ${attempt.id} · ${attempt.result?.verdict?.replaceAll("_", " ") || status}`}</p>
                                {attempt.publicationId ? (
									<p className="font-mono text-muted-foreground">
										{`Provider review ID: ${attempt.publicationId}`}
									</p>
								) : null}
							</>
						) : null}
					</div>}
			/>
			<p className="text-[11px] leading-relaxed text-muted-foreground">
				Internal verdicts are separate from provider approval. Review completion leaves this task open. CI and provider reviews are evidence only. Review completion does not mean approval or merge readiness.
			</p>
		</div>
	);
}

export function TaskReviewTarget({
	sessionId,
	hostId,
	compact = false,
	live = true,
}: {
	sessionId: string;
	hostId?: string;
	compact?: boolean;
	live?: boolean;
}) {
	const hosts = useConnectedHosts();
	const connected = !hostId || hosts.includes(hostId);
	const cache = useQueryClient();
	const key = taskWorkflowKey(sessionId, hostId);
	const [pr, setPR] = useState("");
	const [publish, setPublish] = useState(true);
	const query = useTaskWorkflow(sessionId, hostId, live);
	const target = query.data?.reviewTarget;
	const active = query.data?.reviewRequests?.some(
		(attempt) => attempt.status === "pending" || attempt.status === "running",
	);
	const canRequest = !compact && query.data?.lifecycle === "open" && !active &&
		!["merged", "closed"].includes(target?.state ?? "");
	const types = useTaskTypes(hostId, canRequest && connected && live);
	const reviewAvailable = types.isSuccess && types.data.some(option => option.type === "pr_review");
	const archive = useMutation({mutationFn:async(enabled:boolean)=>{
  const {error}=await clientForSessionHost(hostId).PATCH("/api/v1/sessions/{sessionId}/workflow/review-settings",{params:{path:{sessionId}},body:{autoArchiveOnMerge:enabled,expectedRevision:query.data!.revision}});
  if(error)throw apiErrorException(error);
 },onSuccess:()=>cache.invalidateQueries({queryKey:key})});
 const request = useMutation({
		mutationFn: async () => {
			const { error } = await clientForSessionHost(hostId).POST(
				"/api/v1/sessions/{sessionId}/reviews/trigger",
				{
					params: { path: { sessionId } },
					body: {
						requestId: crypto.randomUUID(),
						prUrl: target?.prUrl ?? pr,
						publish,
					},
				},
			);
			if (error) throw apiErrorException(error);
		},
		onSuccess: () => cache.invalidateQueries({ queryKey: key }),
	});
	const content = query.data ? (
		<ReviewTargetDetails task={query.data} compact={compact} />
	) : (
		<span className="text-xs text-muted-foreground">
			{query.isError ? "PR Review · Target unavailable" : "PR Review · Loading target"}
		</span>
	);
	if (compact)
		return <div className="border-t border-border px-3 py-2.5">{content}{query.isError && query.data ? <p role="status" className="text-xs text-warning">Refresh unavailable · showing saved review evidence</p> : null}</div>;
	return (
		<InspectorSection title="PR Review">
			{content}
            {query.isError && query.data ? <p role="status" className="text-xs text-warning">Refresh unavailable · showing saved review evidence</p> : null}
   {query.data ? <label className="mt-2 flex items-center gap-2 text-xs"><input type="checkbox" checked={query.data.reviewAutoArchiveOnMerge} disabled={!connected||archive.isPending} onChange={event=>archive.mutate(event.target.checked)}/>Auto-archive on merge</label> : null}
   {archive.error ? <p role="alert" className="text-xs text-error">{archive.error.message}</p> : null}
			{canRequest && !types.isPending && !reviewAvailable ? (
				<p role="status" className="mt-2 text-xs text-muted-foreground">
					PR Review is temporarily unavailable.
				</p>
			) : null}
			{canRequest && reviewAvailable ? (
				<form
					className="mt-2 space-y-2 text-xs"
					onSubmit={(event) => {
						event.preventDefault();
						request.mutate();
					}}
				>
					{!target ? (
						<label className="block">
							Pull request URL
							<input
								className="mt-1 w-full rounded border bg-background p-2"
								aria-label="Pull request URL"
								value={pr}
								onChange={(event) => setPR(event.target.value)}
								required
							/>
						</label>
					) : null}
					<label className="flex items-center gap-2">
						<input
							type="checkbox"
							checked={publish}
							onChange={(event) => setPublish(event.target.checked)}
						/>
						Publish review to provider
					</label>
					<Button
						type="submit"
						size="sm"
						variant="secondary"
						className="w-full gap-1.5"
						disabled={
							!connected ||
							request.isPending ||
							(!target && !pr.trim())
						}
					>
						<Eye aria-hidden="true" className="size-3.5" />
						{target ? "Request another review" : "Attach target and request review"}
					</Button>
					{request.error ? <p role="alert">{request.error.message}</p> : null}
				</form>
			) : null}
		</InspectorSection>
	);
}
