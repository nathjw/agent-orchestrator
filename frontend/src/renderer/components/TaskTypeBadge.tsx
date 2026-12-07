import { useTranslation } from "react-i18next";
import { cn } from "../lib/utils";
import { taskTypeLabels, type TaskType } from "../hooks/useTaskTypes";

const abbreviations: Record<TaskType, string> = { implementation: "I", planning: "P", pr_review: "R" };

export function TaskTypeBadge({ type = "implementation", compact = false }: { type?: TaskType; compact?: boolean }) {
	const { t } = useTranslation();
	const label = t("taskPresentation.badge", { type: taskTypeLabels[type] });
	return (
		<span aria-label={label} title={compact ? label : undefined} className={cn(
			"relative inline-flex shrink-0 items-center justify-center rounded border border-border bg-muted/40 text-[10px] font-medium leading-tight text-muted-foreground",
			compact ? "size-4" : "px-1.5 py-0.5",
		)}>
			{compact ? abbreviations[type] : taskTypeLabels[type]}
		</span>
	);
}
