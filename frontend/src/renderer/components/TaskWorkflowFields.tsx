import { useTranslation } from "react-i18next";
import { taskTypeLabels, useTaskTypes, changeWorkflow, type WorkflowDraft, type TaskType } from "../hooks/useTaskTypes";
import { SettingsOptionMenu, type SettingsOption } from "./settings/SettingsOptionMenu";
import { Input } from "./ui/input";

function WorkflowSelect<T extends string>({ label, value, options, onChange, compact, disabled }: {
	label: string; value: T; options: SettingsOption<T>[]; onChange: (value: T) => void; compact: boolean; disabled: boolean;
}) {
	return <div className={compact ? "flex min-w-0 items-center gap-1 text-xs text-muted-foreground" : "flex items-center gap-2"}>
		<span>{label}</span>
		{compact ? <SettingsOptionMenu aria-label={label} value={value} options={options} onChange={onChange} disabled={disabled} triggerVariant="ghost" menuAlign="start" /> : (
			<select aria-label={label} className="rounded-md border border-border bg-background px-2 py-1" value={value} disabled={disabled} onChange={event => onChange(event.target.value as T)}>
				{options.map(option => <option key={option.value} value={option.value} disabled={option.disabled}>{option.label}</option>)}
			</select>
		)}
	</div>;
}

export function TaskWorkflowFields({ value, onChange, hostId, disabled = false, allowReview = true, compact = false }: {
	value: WorkflowDraft; onChange: (value: WorkflowDraft) => void; hostId?: string; disabled?: boolean; allowReview?: boolean; compact?: boolean;
}) {
	const { t } = useTranslation();
	const types = useTaskTypes(hostId);
	const selected = value.taskType ?? "implementation";
	const supported = selected === "implementation" || types.data?.some(option => option.type === selected);
	return <fieldset disabled={disabled} className={compact ? "flex min-w-0 w-full flex-wrap items-center gap-x-4 gap-y-2 text-xs text-muted-foreground" : "flex w-full flex-wrap items-start gap-3 text-sm"}>
		<WorkflowSelect label={t("taskWorkflow.type")} value={selected} compact={compact} disabled={disabled} onChange={type => onChange(changeWorkflow(type))} options={
			(Object.keys(taskTypeLabels) as TaskType[]).map(type => ({ value: type, label: taskTypeLabels[type], disabled: type !== "implementation" && (!types.data?.some(option => option.type === type) || (type === "pr_review" && !allowReview)) }))
		} />
		{!types.isPending && (!supported || types.isError) && (
			<p className="text-xs text-muted-foreground" role={!supported ? "alert" : undefined}>
				{selected === "pr_review" && !supported ? t("taskWorkflow.prReviewUnavailable") : t("taskWorkflow.updateHost")}
			</p>
		)}
		{!allowReview && <p className="text-xs text-muted-foreground">{t("taskWorkflow.chooseProject")}</p>}
		{selected === "planning" && <WorkflowSelect label={t("taskWorkflow.output")} value={value.requestedOutput ?? ""} compact={compact} disabled={disabled} onChange={requestedOutput => onChange({ ...value, requestedOutput: requestedOutput || undefined })} options={[
			{ value: "", label: t("taskWorkflow.noPreference") },
			{ value: "plan", label: t("taskWorkflow.plan") },
			{ value: "exploration", label: t("taskWorkflow.exploration") },
			{ value: "artifact", label: t("taskWorkflow.artifact") },
			{ value: "work_proposals", label: t("taskWorkflow.proposals") },
		]} />}
		{selected === "pr_review" && <div className="w-full min-w-0 space-y-2">
			<label className="flex flex-col gap-1.5">{t("taskWorkflow.target")}
				<Input aria-label={t("taskWorkflow.target")} required className={compact ? "h-8 text-xs" : undefined} placeholder={t("taskWorkflow.targetPlaceholder")} value={value.review?.pr ?? ""} onChange={event => onChange({ ...value, review: { publish: true, ...value.review, pr: event.target.value } })} />
			</label>
			<p className="text-xs leading-relaxed text-muted-foreground">{t("taskWorkflow.briefHelp")}</p>
			<div className={compact ? "flex flex-wrap items-center gap-x-4 gap-y-2" : "space-y-2"}>
				<label className="flex items-center gap-2"><input type="checkbox" className={compact ? "size-3 accent-primary" : undefined} checked={value.review?.publish ?? true} onChange={event => onChange({ ...value, review: { pr: "", ...value.review, publish: event.target.checked } })} />{t("taskReview.publish")}</label>
				<label className="flex items-center gap-2"><input type="checkbox" className={compact ? "size-3 accent-primary" : undefined} checked={value.review?.autoArchiveOnMerge ?? true} onChange={event => onChange({ ...value, review: { pr: "", publish: true, ...value.review, autoArchiveOnMerge: event.target.checked } })} />{t("taskWorkflow.archive")}</label>
			</div>
		</div>}
	</fieldset>;
}
