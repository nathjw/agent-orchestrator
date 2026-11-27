import { ChevronDown } from "../../renderer/components/app-icons";
import type { ConversationGoal } from "../../renderer/types/conversation";

const statuses: Record<string, { label: string; color: string }> = {
	active: { label: "Active", color: "text-blue-400" },
	paused: { label: "Paused", color: "text-amber-400" },
	blocked: { label: "Blocked", color: "text-amber-400" },
	usageLimited: { label: "Usage limited", color: "text-amber-400" },
	budgetLimited: { label: "Budget limited", color: "text-amber-400" },
	complete: { label: "Complete", color: "text-green-400" },
};

/** Current provider state stays outside the paginated, collapsible work history. */
export function GoalPanel({ goal }: { goal?: ConversationGoal }) {
	if (!goal) return null;
	const status = statuses[goal.status] ?? { label: goal.status, color: "text-muted-foreground" };
	const usage: string[] = [];
	if (goal.tokensUsed != null) {
		usage.push(`${goal.tokensUsed.toLocaleString("en-US")}${goal.tokenBudget != null ? ` of ${goal.tokenBudget.toLocaleString("en-US")}` : ""} tokens`);
	} else if (goal.tokenBudget != null) {
		usage.push(`${goal.tokenBudget.toLocaleString("en-US")} token budget`);
	}
	if (goal.timeUsedSeconds != null) {
		const seconds = Math.max(0, goal.timeUsedSeconds);
		usage.push(seconds < 60 ? `${seconds}s elapsed` : `${Math.floor(seconds / 60)}m ${seconds % 60}s elapsed`);
	}
	if (goal.rounds != null) usage.push(`${goal.rounds}${goal.maxRounds != null ? ` of ${goal.maxRounds}` : ""} rounds`);
	return (
		<section aria-label="Goal" className="rounded-lg bg-surface px-3 py-2 text-caption">
			<details className="group/goal">
				<summary className="flex cursor-pointer list-none items-center gap-2 [&::-webkit-details-marker]:hidden">
					<span className="shrink-0 font-medium">Goal</span>
					<span role="status" className={`shrink-0 ${status.color}`}>{status.label}</span>
					<span className="min-w-0 flex-1 truncate text-muted-foreground">{goal.objective}</span>
					<ChevronDown aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground transition-transform group-open/goal:rotate-180" />
				</summary>
				<div className="mt-2 max-h-48 space-y-2 overflow-y-auto break-words [overflow-wrap:anywhere]">
					<p className="whitespace-pre-wrap">{goal.objective}</p>
					{goal.reason && <p className="whitespace-pre-wrap text-muted-foreground">{goal.reason}</p>}
					{usage.length > 0 && <p className="text-muted-foreground">{usage.join(" · ")}</p>}
					{goal.activation === "disarmed" && goal.status === "active" && <p className="text-amber-400">Automatic continuation disarmed; resume the goal in dsh to continue.</p>}
				</div>
			</details>
		</section>
	);
}
