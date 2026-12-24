import { useQuery } from "@tanstack/react-query";
import type { components } from "../../api/schema";
import { clientForSessionHost } from "../lib/host-clients";
import { modelIdLabel } from "../lib/model-labels";
import { apiErrorException } from "../lib/api-error-exception";
import { workflowName } from "../lib/workflow-definitions";
import {
	useCatalogue,
	useWorkflowConnection,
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
				compact ? "flex min-w-0 items-center gap-1 text-xs text-muted-foreground" : "flex min-w-0 items-center gap-2"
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
					className="min-w-0 rounded-md border border-border bg-background px-2 py-1"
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

function selectedFallback(value: WorkflowDraft, refs: string[]) {
	return (!value.taskType || value.taskType === "implementation") &&
		(!value.workflowRef || value.workflowRef === "ao.implementation@1") &&
		refs.includes("ao.implementation@1");
}

export function TaskWorkflowFields({
	value,
	onChange,
	hostId,
	projectId,
	review,
	disabled = false,
	allowReview = true,
	defaultsOnly = false,
	compact = false,
}: {
	value: WorkflowDraft;
	onChange: (value: WorkflowDraft) => void;
	hostId?: string;
	projectId?: string;
	review?: components["schemas"]["WorkflowReviewerSelection"];
	disabled?: boolean;
	allowReview?: boolean;
	defaultsOnly?: boolean;
	compact?: boolean;
}) {
	const connection = useWorkflowConnection(hostId);
	const types = useTaskTypes(hostId, true, projectId);
	const catalogue = useCatalogue(hostId, projectId);
	const refs = types.data?.find((t) => t.type === (value.taskType ?? "implementation"))?.workflowRefs ?? [];
	const definition = catalogue.data?.definitions.find(
		(d) => d.published && d.ref === value.workflowRef && refs.includes(d.ref),
	);
	const fallback = !catalogue.data && (!projectId || catalogue.isError) && selectedFallback(value, refs);
	const check = useQuery({
		queryKey: ["workflow-preview", hostId, projectId, value.workflowRef, review, connection],
		enabled: !!hostId && !!projectId && !!definition,
		retry: false,
		queryFn: async () => {
			const { data, error } = await clientForSessionHost(hostId).POST(
				"/api/v1/projects/{projectId}/workflows",
				{
					params: { path: { projectId: projectId! } },
					body: { operation: "preview", definition: { ...definition!, document: undefined }, review },
				},
			);
			if (error || !data) throw apiErrorException(error);
			return data;
		},
	});
	const preview = definition && !check.isError ? check.data : undefined;
	const publisher = preview?.workflowPublisher;
	const selectedPublisher = value.workflowPublisher;
	const samePublisher = publisher && publisher.id === selectedPublisher?.id && publisher.login === selectedPublisher.login;
	const selected = value.taskType ?? "implementation";
	const supported =
		workflowSupported(value, types.data) &&
		(selected === "implementation" || types.data?.some((option) => option.type === selected));
	return (
		<fieldset
			disabled={disabled}
			className={
				compact
					? "workflow-selection flex min-w-0 w-full flex-wrap items-center gap-x-4 gap-y-2 text-xs text-muted-foreground"
					: "workflow-selection flex min-w-0 w-full flex-wrap items-start gap-3 text-sm"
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
			{!types.isPending && !(projectId && catalogue.isPending) && (!supported || types.isError) && (
				<p className="text-xs text-muted-foreground" role={!supported ? "alert" : undefined}>
					{types.error?.message ??
						(value.workflowRef
							? `This host does not support ${value.workflowRef} for ${taskTypeLabels[selected]}. Choose another revision or Default.`
							: `${taskTypeLabels[selected]} is temporarily unavailable.`)}
				</p>
			)}
			{!allowReview && (!compact || types.data?.some((option) => option.type === "pr_review")) && (
				<p className="text-xs text-muted-foreground">Choose a project to create a PR Review task.</p>
			)}
			{(catalogue.data || (value.workflowRef && !fallback)) && selected !== "pr_review" && (
				<>
					<WorkflowSelect
						label="Workflow"
						compact={compact}
						disabled={disabled}
						value={value.workflowRef ?? ""}
						onChange={(ref) => onChange({ ...value, workflowRef: ref || undefined, workflowPublisher: undefined })}
						options={[
							{ value: "", label: "Default" },
							...Array.from(new Set([...refs, ...(value.workflowRef ? [value.workflowRef] : [])])).map(
								(ref) => ({
									value: ref,
									label: workflowName(ref) + " · " + ref + (refs.includes(ref) ? "" : " · unavailable"),
									disabled: !refs.includes(ref),
								}),
							),
						]}
					/>
					{!!preview?.panelRoles?.length && review?.autoReview !== false && (
						<div className="flex w-full flex-wrap items-center gap-2">
							{selectedPublisher && <span>Selected GitHub publisher · @{selectedPublisher.login}</span>}
							{defaultsOnly && publisher && <span>GitHub publisher · @{publisher.login} · Confirm on each work item</span>}
							{!defaultsOnly && publisher && !samePublisher && (
								<>
									{selectedPublisher && <span role="alert">GitHub account changed. Restore the selected account or choose the new publisher.</span>}
									<button
										type="button"
										className="rounded-md border border-border px-2 py-1 text-foreground hover:bg-muted"
										disabled={check.isFetching || check.isError}
										onClick={() => onChange({ ...value, workflowPublisher: publisher })}
									>
										Use @{publisher.login} for GitHub review comments
									</button>
								</>
							)}
							<button type="button" className="underline" disabled={check.isFetching} onClick={() => void check.refetch()}>
								Refresh GitHub account
							</button>
						</div>
					)}
					{definition && check.error && <p role="alert" className="w-full">
						{check.error.message}{" "}
						<button type="button" className="underline" disabled={check.isFetching} onClick={() => void check.refetch()}>Retry preview</button>
					</p>}
					{preview?.issues?.map(problem => {
						const member = /^reviewers\[(\d+)\]: (.*)$/.exec(problem);
						return <p key={problem} className="w-full text-error [overflow-wrap:anywhere]" role="alert">
							{member ? <>
								{member[1] === "0" ? "Primary reviewer" : "Enabled supporting reviewer " + member[1]} · {member[2]}.{" "}
								{review?.reviewers ? "Check Review & merge." : "Check the project’s reviewer settings."}
							</> : problem}
						</p>;
					})}
					{preview && (
						<details className="w-full [overflow-wrap:anywhere]">
							<summary>
								Preview · {preview.maxTurns} initial {preview.maxTurns === 1 ? "turn" : "turns"} at most
								{preview.width > 0 && <> · up to {preview.width} parallel branches</>}
							</summary>
							{!!preview.panelRoles?.length && (
								<p>
									{review?.autoReview === false && "Auto Review off · Manual review available. "}
									Shared worktree · Primary then supporting reviewers · {preview.panelRoles.join(" → ")}.
									Each pass can incur new charges.
								</p>
							)}
							{preview.bindings?.map((line, i) => <p key={i}>{line}</p>)}
							{preview.readers?.map((reader) => (
								<p key={reader.role}>
									{reader.role} · {reader.harness} · {modelIdLabel(reader.model)} · {reader.effort}
								</p>
							))}
						</details>
					)}
				</>
			)}
			{fallback && (
				<label className="flex items-center gap-2">
					<input
						type="checkbox"
						className="accent-primary"
						checked={!!value.workflowRef}
						onChange={(event) => onChange({
							...value,
							workflowRef: event.target.checked ? "ao.implementation@1" : undefined,
							workflowPublisher: undefined,
						})}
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
					onChange={(requestedOutput) =>
						onChange({ ...value, requestedOutput: requestedOutput || undefined })
					}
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
						Enter the review brief in the task prompt. One automatic review is requested; later commits
						require a new explicit request. The task stays open after review.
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
										review: {
											pr: "",
											publish: true,
											...value.review,
											autoArchiveOnMerge: event.target.checked,
										},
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
