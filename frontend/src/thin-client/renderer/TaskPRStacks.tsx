import { ArrowRight, Layers3, MessageSquare } from "lucide-react";
import { scmUserAvatarUrl, UserAvatar } from "@aoagents/product-ui";
import { useTranslation } from "react-i18next";
import type { SessionPRSummary } from "../../renderer/hooks/useSessionScmSummary";
import { prBrowserUrl, prDisplayKey, prRepositoryFromUrl } from "../../renderer/lib/pr-display";
import { cn } from "../../renderer/lib/utils";
import { ProductExternalLink } from "../../renderer/components/ProductExternalLink";
import { prStateIcon } from "../../renderer/components/PRPills";
import { taskPRKey, type TaskPR, type TaskPRGroups } from "./task-pr-stacks";

/** Ordered task navigation in the inspector, compact ordered links on the board. */
export function TaskPRStacks({ groups, compact = false, focused, onFocus }: {
	groups: TaskPRGroups;
	compact?: boolean;
	focused?: SessionPRSummary;
	onFocus?: (pr: SessionPRSummary) => void;
}) {
	const { t } = useTranslation();
	const renderPR = (pr: TaskPR, title?: string, state?: SessionPRSummary["state"]) => {
		const tracked = "state" in pr;
		const url = tracked ? prBrowserUrl(pr) : pr.url;
		const knownState = tracked ? pr.state : state;
		const StateIcon = prStateIcon[knownState ?? "open"];
		const repository = pr.repo || prRepositoryFromUrl(url);
		const label = `${repository ? `${repository} ` : ""}#${pr.number}${title ? ` ${title}` : ""}`;
		const accessibleLabel = `${label}${knownState ? `, ${t(`pr.state.${knownState}`)}` : ""}`;
		const comments = compact && tracked ? pr.review.unresolvedBy.reduce((sum, reviewer) => sum + reviewer.count, 0) : 0;
		const reviewers = tracked ? [...new Map(pr.review.unresolvedBy.map((reviewer) => [reviewer.reviewerId, reviewer])).values()] : [];
		const content = <>
			<StateIcon.icon aria-hidden="true" className={cn("size-3 shrink-0", StateIcon.className)} />
			<span className="shrink-0 font-medium">#{pr.number}</span>
			{!compact && title ? <span className="min-w-0 truncate">{title}</span> : null}
		</>;
		const className = "inline-flex min-w-0 max-w-full items-center gap-1 rounded-sm text-left hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring";
		const link = tracked && onFocus ? (
			<button aria-label={accessibleLabel} aria-pressed={Boolean(focused && taskPRKey(focused) === taskPRKey(pr))} className={cn(className, focused && taskPRKey(focused) === taskPRKey(pr) && "font-medium text-foreground")} onClick={() => onFocus(pr)} title={accessibleLabel} type="button">{content}</button>
		) : (
			<ProductExternalLink ariaLabel={accessibleLabel} className={className} href={url} stopPropagation title={accessibleLabel}>{content}</ProductExternalLink>
		);
		return <>
			{link}
			{comments > 0 && tracked ? <ProductExternalLink ariaLabel={t("pr.stack.commentCount", { count: comments, number: pr.number })} className="inline-flex shrink-0 items-center gap-1 text-xs tabular-nums hover:text-foreground" href={url} stopPropagation>
				<span className="flex shrink-0 items-center pl-1">
					{reviewers.slice(0, 3).map((reviewer, index) => <span key={reviewer.reviewerId} title={reviewer.reviewerId} className={index > 0 ? "-ml-1.5" : undefined}>
						<UserAvatar name={reviewer.reviewerId} imageUrl={scmUserAvatarUrl(pr.provider, url, reviewer.reviewerId)} className="size-5 rounded-full border-2 border-surface object-cover ring-1 ring-border" />
					</span>)}
				</span>
				<MessageSquare aria-hidden="true" className="size-3" />{comments}
			</ProductExternalLink> : null}
		</>;
	};
	return (
		<div aria-label={t("pr.stack.taskLabel")} className="flex min-w-0 flex-col gap-3 text-xs text-muted-foreground" data-testid="task-pr-stacks">
			{groups.stacks.map((stack) => (
				<div className="min-w-0" key={stack.url}>
					<div className="mb-1 flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-[11px]">
						<ProductExternalLink ariaLabel={t("pr.stack.title", { number: stack.number })} className="inline-flex shrink-0 items-center gap-1 font-medium hover:text-foreground" href={stack.url} stopPropagation>
							<Layers3 aria-hidden="true" className="size-3" /> {t("pr.stack.title", { number: stack.number })}
						</ProductExternalLink>
						<span className="min-w-0 truncate">{prRepositoryFromUrl(stack.layers[0]?.url ?? "")}</span>
						<span className="min-w-0 truncate" title={t("pr.stack.mergeOrderTitle", { branch: stack.baseBranch })}>{t("pr.stack.mergeOrder", { branch: stack.baseBranch })}</span>
						{!stack.open ? <span>{t("pr.stack.closed")}</span> : null}
					</div>
					<ol aria-label={t("pr.stack.mergeOrderLabel", { number: stack.number })} className={compact ? "flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1" : "ml-1 flex min-w-0 flex-col gap-1 border-l border-border pl-2"}>
						{stack.layers.map((layer, index) => {
							const own = groups.linked.get(prDisplayKey(layer));
							return <li className="flex min-w-0 max-w-full items-center gap-1.5" key={layer.url} title={!own ? t("pr.stack.notLinked") : undefined}>
								{compact ? index > 0 ? <ArrowRight aria-hidden="true" className="size-3 shrink-0 text-passive" /> : null : <span aria-hidden="true" className="w-3 shrink-0 text-[10px] tabular-nums text-passive">{index + 1}</span>}
								{renderPR(own ?? { url: layer.url, number: layer.number, provider: "github", host: "", repo: "" }, layer.title, layer.state)}
								{!own ? <span className={compact ? "sr-only" : "shrink-0 text-[10px] text-passive"}>{t("pr.stack.notLinked")}</span> : null}
							</li>;
						})}
					</ol>
				</div>
			))}
			{groups.others.length ? <div className="min-w-0">
				<div className="mb-1 text-[11px] font-medium">{t("pr.stack.otherPRs")}</div>
				<ul aria-label={t("pr.stack.otherPRsLabel")} className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
					{groups.others.map((pr) => <li className="flex min-w-0 max-w-full items-center gap-1.5" key={taskPRKey(pr)}>{renderPR(pr, "title" in pr ? pr.title : undefined)}</li>)}
				</ul>
			</div> : null}
		</div>
	);
}
