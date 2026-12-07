import { useTranslation } from "react-i18next";
import { taskTypeLabels, type TaskType } from "../hooks/useTaskTypes";

export function TaskTypeBadge({ type = "implementation" }: { type?: TaskType }) {
	const { t } = useTranslation();
	return <span aria-label={t("taskPresentation.badge",{type:taskTypeLabels[type]})} className="relative inline-flex shrink-0 items-center rounded border border-border bg-muted/40 px-1.5 py-0.5 text-[10px] font-medium leading-tight text-muted-foreground">{taskTypeLabels[type]}</span>;
}
