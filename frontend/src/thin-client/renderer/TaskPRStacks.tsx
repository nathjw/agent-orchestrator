import { ArrowRight, Layers3 } from "lucide-react";
import type { SessionPRSummary } from "../../renderer/hooks/useSessionScmSummary";
import { prDisplayKey, prRepositoryFromUrl } from "../../renderer/lib/pr-display";
import { cn } from "../../renderer/lib/utils";
import { ProductExternalLink } from "../../renderer/components/ProductExternalLink";
import { prStateIcon } from "../../renderer/components/PRPills";
import type { TaskPR, TaskPRGroups } from "./task-pr-stacks";

/** Ordered task navigation in the inspector, compact ordered links on the board. */
export function TaskPRStacks({ groups, compact = false, focused, onFocus }: {
	groups: TaskPRGroups;
	compact?: boolean;
	focused?: SessionPRSummary;
	onFocus?: (pr: SessionPRSummary) => void;
}) {
	const renderPR = (pr: TaskPR, title?: string, state?: SessionPRSummary["state"]) => {
		const tracked = "state" in pr;
		const StateIcon = prStateIcon[state ?? (tracked ? pr.state : "open")];
		const repository = pr.repo || prRepositoryFromUrl(pr.url);
		const label = `${repository ? `${repository} ` : ""}#${pr.number}${title ? ` ${title}` : ""}`;
		const knownState = state ?? (tracked ? pr.state : undefined);
		const accessibleLabel = `${label}${knownState ? `, ${knownState}` : ""}`;
		const content = <>
			<StateIcon.icon aria-hidden="true" className={cn("size-3 shrink-0", StateIcon.className)} />
			<span className="shrink-0 font-medium">#{pr.number}</span>
			{!compact && title ? <span className="min-w-0 truncate">{title}</span> : null}
		</>;
		const className = "inline-flex min-w-0 max-w-full items-center gap-1 rounded-sm text-left hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring";
		return tracked && onFocus ? (
			<button aria-label={accessibleLabel} aria-pressed={Boolean(focused && prDisplayKey(focused) === prDisplayKey(pr))} className={cn(className, focused && prDisplayKey(focused) === prDisplayKey(pr) && "font-medium text-foreground")} onClick={() => onFocus(pr)} title={`${label} · ${pr.state}`} type="button">{content}</button>
		) : (
			<ProductExternalLink ariaLabel={accessibleLabel} className={className} href={pr.url} stopPropagation title={accessibleLabel}>{content}</ProductExternalLink>
		);
	};
	return (
		<div aria-label="Task pull request stacks" className="flex min-w-0 flex-col gap-3 text-xs text-muted-foreground" data-testid="task-pr-stacks">
			{groups.stacks.map((stack) => (
				<div className="min-w-0" key={stack.url}>
					<div className="mb-1 flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-[11px]">
						<ProductExternalLink ariaLabel={`Stack #${stack.number}`} className="inline-flex shrink-0 items-center gap-1 font-medium hover:text-foreground" href={stack.url} stopPropagation>
							<Layers3 aria-hidden="true" className="size-3" /> Stack #{stack.number}
						</ProductExternalLink>
						<span className="min-w-0 truncate">{prRepositoryFromUrl(stack.layers[0]?.url ?? "")}</span>
						<span className="min-w-0 truncate" title={`Merge order into ${stack.baseBranch}`}>Merge order → {stack.baseBranch}</span>
						{!stack.open ? <span>Closed stack</span> : null}
					</div>
					<ol aria-label={`Stack #${stack.number} merge order`} className={compact ? "flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1" : "ml-1 flex min-w-0 flex-col gap-1 border-l border-border pl-2"}>
						{stack.layers.map((layer, index) => {
							const own = groups.linked.get(prDisplayKey(layer));
							return <li className="flex min-w-0 max-w-full items-center gap-1.5" key={layer.url} title={!own ? "Not linked to this task" : undefined}>
								{compact ? index > 0 ? <ArrowRight aria-hidden="true" className="size-3 shrink-0 text-passive" /> : null : <span aria-hidden="true" className="w-3 shrink-0 text-[10px] tabular-nums text-passive">{index + 1}</span>}
								{renderPR(own ?? { url: layer.url, number: layer.number, provider: "github", host: "", repo: "" }, layer.title, layer.state)}
								{!own ? <span className={compact ? "sr-only" : "shrink-0 text-[10px] text-passive"}>Not linked to this task</span> : null}
							</li>;
						})}
					</ol>
				</div>
			))}
			{groups.others.length ? <div className="min-w-0">
				<div className="mb-1 text-[11px] font-medium">Other PRs</div>
				<ul aria-label="Other pull requests" className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
					{groups.others.map((pr) => <li className="min-w-0 max-w-full" key={prDisplayKey(pr)}>{renderPR(pr, "title" in pr ? pr.title : undefined)}</li>)}
				</ul>
			</div> : null}
		</div>
	);
}
