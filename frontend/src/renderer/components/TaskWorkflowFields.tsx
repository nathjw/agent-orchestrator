import { WorkflowEditor } from "./WorkflowEditor";
import {
	useCatalogue,
	taskTypeLabels,
	useTaskTypes,
	workflowSupported,
	changeWorkflow,
	type WorkflowDraft,
	type TaskType,
} from "../hooks/useTaskTypes";
import { SettingsOptionMenu, type SettingsOption } from "./settings/SettingsOptionMenu";
import { Input } from "./ui/input";

function WorkflowSelect<T extends string>({
	label,
	value,
	options,
	onChange,
	compact,
	disabled,
}: {
	label: string;
	value: T;
	options: SettingsOption<T>[];
	onChange: (value: T) => void;
	compact: boolean;
	disabled: boolean;
}) {
	return (
		<div
			className={
				compact ? "flex min-w-0 items-center gap-1 text-xs text-muted-foreground" : "flex items-center gap-2"
			}
		>
			<span>{label}</span>
			{compact ? (
				<SettingsOptionMenu
					aria-label={label}
					value={value}
					options={options}
					onChange={onChange}
					disabled={disabled}
					triggerVariant="ghost"
					menuAlign="start"
				/>
			) : (
				<select
					aria-label={label}
					className="rounded-md border border-border bg-background px-2 py-1"
					value={value}
					disabled={disabled}
					onChange={(event) => onChange(event.target.value as T)}
				>
					{options.map((option) => (
						<option key={option.value} value={option.value} disabled={option.disabled}>
							{option.label}
						</option>
					))}
				</select>
			)}
		</div>
	);
}

export function TaskWorkflowFields({
	value,
	onChange,
	hostId,
	projectId,
	disabled = false,
	allowReview = true,
	compact = false,
}: {
	value: WorkflowDraft;
	onChange: (value: WorkflowDraft) => void;
	hostId?: string;
	projectId?: string;
	disabled?: boolean;
	allowReview?: boolean;
	compact?: boolean;
}) {
	const types = useTaskTypes(hostId, true, projectId);
	const catalogue = useCatalogue(hostId, projectId);
	const refs = types.data?.find((t) => t.type === (value.taskType ?? "implementation"))?.workflowRefs ?? [];
	const selected = value.taskType ?? "implementation";
	const supported =
		workflowSupported(value, types.data) &&
		(selected === "implementation" || types.data?.some((option) => option.type === selected));
	return (
		<fieldset
			disabled={disabled}
			className={
				compact
					? "flex min-w-0 w-full flex-wrap items-center gap-x-4 gap-y-2 text-xs text-muted-foreground"
					: "flex w-full flex-wrap items-start gap-3 text-sm"
			}
		>
			<WorkflowSelect
				label="Task type"
				value={selected}
				compact={compact}
				disabled={disabled}
				onChange={(type) => onChange(changeWorkflow(type))}
				options={(Object.keys(taskTypeLabels) as TaskType[]).map((type) => ({
					value: type,
					label: taskTypeLabels[type],
					disabled:
						type !== "implementation" &&
						(!types.data?.some((option) => option.type === type) || (type === "pr_review" && !allowReview)),
				}))}
			/>
			{!types.isPending && (!supported || types.isError) && (
				<p className="text-xs text-muted-foreground" role={!supported ? "alert" : undefined}>
					{types.error?.message ??
						(value.workflowRef
							? "This host does not support the selected workflow revision."
							: "PR Review is temporarily unavailable.")}
				</p>
			)}
			{!allowReview && (!compact || types.data?.some((option) => option.type === "pr_review")) && (
				<p className="text-xs text-muted-foreground">Choose a project to create a PR Review task.</p>
			)}
			{catalogue.data && hostId && projectId && selected !== "pr_review" && (
				<>
					<WorkflowSelect
						label="Workflow"
						compact={compact}
						disabled={disabled}
						value={value.workflowRef ?? ""}
						onChange={(ref) => onChange({ ...value, workflowRef: ref || undefined })}
						options={[
							{ value: "", label: "Default" },
							...Array.from(new Set([...refs, ...(value.workflowRef ? [value.workflowRef] : [])])).map((ref) => ({
								value: ref,
								label: ref,
								disabled: !refs.includes(ref),
							})),
						]}
					/>
					<WorkflowEditor
						key={JSON.stringify([hostId, projectId])}
						hostId={hostId}
						projectId={projectId}
						catalogue={catalogue.data}
						selected={value.workflowRef}
					/>
				</>
			)}
			{!catalogue.data &&
				selected === "implementation" &&
				(value.workflowRef ||
					types.data?.some(
						(option) => option.type === selected && option.workflowRefs?.includes("ao.implementation@1"),
					)) && (
					<label className="flex items-center gap-2">
						<input
							type="checkbox"
							className="accent-primary"
							disabled={!!value.workflowRef && value.workflowRef !== "ao.implementation@1"}
							checked={!!value.workflowRef}
							onChange={(event) =>
								onChange({ workflowRef: event.target.checked ? "ao.implementation@1" : undefined })
							}
						/>
						Use workflow engine (preview)
					</label>
				)}
			{selected === "planning" && (
				<WorkflowSelect
					label="Expected output"
					value={value.requestedOutput ?? ""}
					compact={compact}
					disabled={disabled}
					onChange={(requestedOutput) => onChange({ ...value, requestedOutput: requestedOutput || undefined })}
					options={[
						{ value: "", label: "No preference" },
						{ value: "plan", label: "Plan" },
						{ value: "exploration", label: "Exploration" },
						{ value: "artifact", label: "Artifact" },
						{ value: "work_proposals", label: "Work proposals" },
					]}
				/>
			)}
			{selected === "pr_review" && (
				<div className="w-full min-w-0 space-y-2">
					<label className="flex flex-col gap-1.5">
						Target PR
						<Input
							aria-label="Target PR"
							required
							className={compact ? "h-8 text-xs" : undefined}
							placeholder="Pull request URL or number in this project"
							value={value.review?.pr ?? ""}
							onChange={(event) =>
								onChange({ ...value, review: { publish: true, ...value.review, pr: event.target.value } })
							}
						/>
					</label>
					<p className="text-xs leading-relaxed text-muted-foreground">
						Enter the review brief in the task prompt. One automatic review is requested; later commits require a
						new explicit request. The task stays open after review.
					</p>
					<div className={compact ? "flex flex-wrap items-center gap-x-4 gap-y-2" : "space-y-2"}>
						<label className="flex items-center gap-2">
							<input
								type="checkbox"
								className={compact ? "size-3 accent-primary" : undefined}
								checked={value.review?.publish ?? true}
								onChange={(event) =>
									onChange({ ...value, review: { pr: "", ...value.review, publish: event.target.checked } })
								}
							/>
							Publish review to provider
						</label>
						<label className="flex items-center gap-2">
							<input
								type="checkbox"
								className={compact ? "size-3 accent-primary" : undefined}
								checked={value.review?.autoArchiveOnMerge ?? true}
								onChange={(event) =>
									onChange({
										...value,
										review: { pr: "", publish: true, ...value.review, autoArchiveOnMerge: event.target.checked },
									})
								}
							/>
							Auto-archive on merge
						</label>
					</div>
				</div>
			)}
		</fieldset>
	);
}
