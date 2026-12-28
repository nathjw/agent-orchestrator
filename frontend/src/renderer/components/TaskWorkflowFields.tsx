import { STANDALONE_WORKSPACE_ID } from "../types/workspace";
import { conversationPolicy } from "../lib/workflow-language";
import { presentationText } from "../lib/workflow-outputs";
import { useLayoutEffect, useMemo, useRef, useState } from "react";
import { WorkflowReviewEvidence } from "./WorkflowReviewEvidence";
import { workflowName } from "../lib/workflow-definitions";
import { WorkflowPanelComparison } from "./WorkflowPanelComparison";
import { useQuery } from "@tanstack/react-query";
import type { components } from "../../api/schema";
import { clientForSessionHost } from "../lib/host-clients";
import { modelIdLabel } from "../lib/model-labels";
import { apiErrorException } from "../lib/api-error-exception";
import { workflowChoices } from "../lib/workflow-choices";
import { useShellMaybe } from "../lib/shell-context";
import { acceptsAssignment, missingFiles, supportsLaunch, taskInputSummary, questionFirstExample, requirementText, taskRequirements } from "./WorkflowBriefing";
import { WorkflowPicker } from "./WorkflowPicker";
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

function standaloneImplementation(value: WorkflowDraft, refs: string[]) {
	return (
		(!value.taskType || value.taskType === "implementation") &&
		(!value.workflowRef || value.workflowRef === "ao.implementation@1") &&
		refs.includes("ao.implementation@1")
	);
}

type Reviewer = components["schemas"]["DomainReviewerConfig"];
export type WorkflowValidityChange = (valid: boolean, panel?: components["schemas"]["WorkflowPanelPreview"], active?: boolean, readerKey?: string) => void;
export type PanelUndo = {
	scope: string;
	previous: Reviewer[];
	original: Reviewer[];
	edited?: boolean;
	panel: components["schemas"]["WorkflowPanelPreview"];
};

// Review & merge replaces just the edited member and keeps references for
// untouched ones. Retain independent edits when leaving the workflow.
function originalRoster(undo: PanelUndo, reviewers: Reviewer[]) {
	const applied = undo.panel.reviewers ?? [];
	const restored = reviewers.flatMap((member, i) => {
		const index = applied[i] === member ? i : applied.indexOf(member);
		if (index < 0) return [member];
		return undo.original[index] ? [undo.original[index]] : [];
	});
	return [...restored, ...undo.original.slice(applied.length)];
}

export function TaskWorkflowFields({
	draft = false,
	files,
	formId,
	readOnly = false,
	lead,
	undo,
	onValidityChange,
	value,
	onChange,
	hostId,
	projectId,
	review,
	queueAutoMerge,
	disabled = false,
	allowReview = true,
	defaultsOnly = false,
	compact = false,
}: {
	value: WorkflowDraft;
	onChange: (value: WorkflowDraft, reviewers?: Reviewer[], undo?: PanelUndo) => void;
	draft?: boolean;
	files?: { promptProvided?: boolean; ids: string[]; pending: boolean; attach: () => void };
	formId?: string;
	readOnly?: boolean;
	lead?: string;
	undo?: PanelUndo;
	onValidityChange?: WorkflowValidityChange;
	hostId?: string;
	projectId?: string;
	review?: components["schemas"]["WorkflowReviewerSelection"];
	/** Undefined for direct tasks, which have no queue delivery requirement. */
	queueAutoMerge?: boolean;
	disabled?: boolean;
	allowReview?: boolean;
	defaultsOnly?: boolean;
	compact?: boolean;
}) {
	const openExamples = useShellMaybe()?.openWorkflowExamples;
	const connection = useWorkflowConnection(hostId);
	const types = useTaskTypes(hostId, true, projectId);
	// Standalone can opt into the built-in only. It still needs the host's counted check.
	const previewProject = projectId ?? (value.workflowRef === "ao.implementation@1" ? STANDALONE_WORKSPACE_ID : undefined);
	const catalogue = useCatalogue(hostId, previewProject);
	const refs = types.data?.find((t) => t.type === (value.taskType ?? "implementation"))?.workflowRefs ?? [];
	const selected = value.taskType ?? "implementation";
	const choices = useMemo(() => workflowChoices(catalogue.data?.definitions ?? [], d => {
		if (d.inspectionIssue) return { blocked: "Could not validate · " + d.inspectionIssue };
		if (selected === "planning" && d.needsDeliverable) return { blocked: "Choose the file to present in a new workflow version." };
		if (d.taskType !== selected) return { blocked: d.taskType
			? "For " + (taskTypeLabels[d.taskType as TaskType] ?? d.taskType) + " tasks only"
			: "Use inside another workflow" };
		if (queueAutoMerge === undefined) return {};
		const contract = catalogue.data?.calls?.[d.ref];
		const merge = selected === "implementation" && queueAutoMerge;
		const issue = merge ? contract?.mergeIssue : contract?.queueIssue;
		return issue ? { blocked: (merge ? "Auto Merge unavailable · " : "Queue delivery unavailable · ") + issue } : {};
	}), [catalogue.data, selected, queueAutoMerge]);
	const current = choices.byRef.get(value.workflowRef ?? "");
	const definition = current && !current.blocked ? current.definition : undefined;
	const standalone = !projectId && standaloneImplementation(value, refs);
	const picker = useRef<HTMLDivElement>(null);
	const fix = useRef<HTMLButtonElement>(null);
	const fileCount = new Set(files?.ids).size;
	const promptProvided = files?.promptProvided === true;
	const editable = !defaultsOnly && !readOnly;
	const projectDelegate = !!projectId && queueAutoMerge === undefined;
	const launchChecks = projectDelegate ? types.canDelegateWorkflow : supportsLaunch(catalogue.data) && !catalogue.isError;
	const unavailable = editable && previewProject && value.workflowRef && !catalogue.isPending && !launchChecks;
	const questionExample = questionFirstExample(catalogue.data, promptProvided);
	const launch = {
		taskType: selected, queued: queueAutoMerge !== undefined, autoMerge: !!queueAutoMerge, draft,
		fileCount, promptProvided,
	};
	const scope = JSON.stringify([
		formId,
		hostId,
		connection,
		projectId,
		value.workflowRef,
		value.taskType,
		lead,
		review?.worker,
		review?.autoReview,
	]);
	const target = JSON.stringify([scope, definition?.revision, launchChecks, value.requestedOutput, review?.reviewers, draft, disabled, queueAutoMerge, promptProvided, files?.ids, files?.pending]);
	const check = useQuery({
		queryKey: ["workflow-preview", hostId, previewProject, value.workflowRef, review, connection, lead, value.requestedOutput, launchChecks, launch, formId, files?.ids, files?.pending, definition?.revision],
		enabled: !!hostId && !!previewProject && !!definition && editable && launchChecks,
		gcTime: 0,
		retry: false,
		queryFn: async ({ signal }) => {
			const { data, error } = await clientForSessionHost(hostId).POST("/api/v1/projects/{projectId}/workflows", {
				signal, params: { path: { projectId: previewProject! } },
				// Direct preview and launch both use the host's current project policy.
				body: {
					operation: "preview",
					launch,
					definition: { ...definition!, document: undefined },
					review: review?.reviewers ? review : review && { worker: review.worker },
				},
			});
			if (error || !data) throw apiErrorException(error);
			if (!data.definition?.published || data.definition.ref !== value.workflowRef ||
				data.definition.taskType !== selected || data.definition.revision !== definition?.revision) {
				throw new Error("The workflow changed. Check the selected version again.");
			}
			return data;
		},
	});
	const preview = editable && launchChecks && definition && !check.isError && !check.isFetching ? check.data : undefined;
	const publisher = preview?.workflowPublisher;
	const selectedPublisher = value.workflowPublisher;
	const samePublisher =
		publisher && publisher.id === selectedPublisher?.id && publisher.login === selectedPublisher.login;
	const panel = preview?.panel;
	const queued = !!review?.reviewers;
	const active = panel?.active ?? (!!preview?.panelRoles?.length && review?.autoReview !== false);
	const applied =
		!!panel?.key &&
		value.workflowPanelKey === panel.key &&
		(queued ? !!undo && !undo.edited && panel.matches : !panel.matches);
	const ready = !panel || (!!panel.key && !panel.blocker && !panel.rows?.some(row => row.blocker) && (panel.matches || applied));
	const entry = preview?.definition ?? definition;
	const contract = taskRequirements(entry);
	const fileIssue = preview?.inputIssues?.find(issue => issue.code === "min_items");
	const minimum = fileIssue?.minimum ?? contract?.files.minItems;
	const remaining = Math.max(0, (minimum ?? 0) - fileCount);
	const missing = editable && !unavailable && (remaining > 0 || !!fileIssue);
	const needsPrompt = editable && !unavailable && !promptProvided && (contract?.question.nonBlank ||
		preview?.inputIssues?.some(issue => issue.code === "non_blank"));
	const inputBlocked = missing || needsPrompt || !!preview?.inputIssues?.length;
	const problems = (preview?.issues ?? []).flatMap((issue, index) => {
		const owner = preview?.issueOwners?.find(o => o.index === index);
		if (owner) {
			const label = workflowName(owner.agent);
			if (owner.reason === "model") return [label + " needs a model and effort available on this host. Check the agent in " + owner.workflow + "."];
			if (owner.reason === "account") return [label + " needs its account restored in Host settings."];
			if (owner.reason === "availability") return [label + " is unavailable. Check Host settings and the agent in " + owner.workflow + "."];
			return [label + " · " + issue + " Check " + owner.workflow + "."];
		}
		// The comparison owns remediable differences and the per-row messages.
		if (issue === panel?.currentIssue || issue === panel?.blocker ||
			panel?.rows?.some(row => row.blocker && issue === row.role + ": " + row.blocker)) return [];
		const member = /^reviewers\[(\d+)\]: (.*)$/.exec(issue);
		if (!member) return [issue];
		const label = member[1] === "0" ? "Primary reviewer" : "Enabled supporting reviewer " + member[1];
		return [label + " · " + member[2] + ". " + (review?.reviewers ? "Check Review & merge." : "Check the project’s reviewer settings.")];
	});
	const setupBlocked = !!preview?.issueOwners?.length || problems.length > 0;
	const missingBefore = useRef(false);
	useLayoutEffect(() => {
		if (missing && !missingBefore.current && !files?.pending) fix.current?.focus();
		missingBefore.current = !!missing && !files?.pending;
	}, [missing, files?.pending]);
	const valid = !value.workflowRef || (workflowSupported(value, types.data) &&
		!!definition && (defaultsOnly || (!types.isError && !!preview &&
			!setupBlocked && !files?.pending && (draft || (!!preview.readerKey && !inputBlocked)) &&
			(!active || (ready && (draft || !!samePublisher))))));
	const panelActive = preview ? active : undefined;
	// A reader key is a project write precondition, never a saved draft setting.
	const readerKey = valid && projectId && !draft ? preview?.readerKey : undefined;
	useLayoutEffect(() => onValidityChange?.(valid, panel, panelActive, readerKey), [onValidityChange, valid, panel, panelActive, readerKey]);

	// A refetch may finish after a different project, item or manual roster has replaced this one.
	const attempt = useRef(0);
	const [notice, setNotice] = useState("");
	const previous = useRef({ scope, roster: JSON.stringify(review?.reviewers) });
	const roster = JSON.stringify(review?.reviewers);
	useLayoutEffect(() => {
		setNotice("");
		return () => {
			attempt.current++;
		};
	}, [target]);
	const reset = (next: WorkflowDraft, reverting = false) => {
		const cleared = { ...next, workflowPublisher: undefined, workflowPanelKey: undefined };
		if (undo) onChange(cleared, reverting ? undo.previous : originalRoster(undo, review?.reviewers ?? []));
		else onChange(cleared);
	};
	useLayoutEffect(() => {
		if (readOnly || defaultsOnly || disabled) return;
		const changed = previous.current.scope !== scope || (undo && undo.scope !== scope);
		const edited = previous.current.roster !== roster && (!undo || JSON.stringify(undo.panel.reviewers) !== roster);
		previous.current = { scope, roster };
		if (changed && (undo || value.workflowPanelKey || selectedPublisher)) {
			reset(value);
		} else if (edited && (undo || value.workflowPanelKey || selectedPublisher)) {
			onChange(
				{ ...value, workflowPublisher: undefined, workflowPanelKey: undefined },
				undefined,
				undo && { ...undo, edited: true },
			);
		} else if (check.isError && selectedPublisher && value.workflowPanelKey) {
			onChange({ ...value, workflowPublisher: undefined }, undefined, undo);
		} else if (value.workflowPanelKey && preview && !check.isFetching && panel?.key !== value.workflowPanelKey) {
			reset(value);
			setNotice("The panel changed. Check the reviewers again.");
		} else if (selectedPublisher && panel && (draft || !active || !samePublisher)) {
			onChange({ ...value, workflowPublisher: undefined }, undefined, undo);
			if (!draft && active) setNotice("GitHub account changed. Check the account before confirming again.");
		}
	});
	const apply = async () => {
		if (!panel?.key || check.isFetching || readOnly || disabled) return;
		const id = ++attempt.current;
		const fresh = await check.refetch();
		if (attempt.current !== id || fresh.isError) return;
		const next = fresh.data?.panel;
		if (!next?.reviewers?.length || next.key !== panel.key ||
			fresh.data?.workflowPublisher?.id !== publisher?.id || fresh.data?.workflowPublisher?.login !== publisher?.login) {
			setNotice("The panel changed. Check the reviewers again.");
			return;
		}
		onChange(
			{ ...value, workflowPanelKey: next.key, workflowPublisher: undefined },
			queued ? next.reviewers : undefined,
			review?.reviewers
				? {
						scope,
						previous: review.reviewers,
						original: undo ? originalRoster(undo, review.reviewers) : review.reviewers,
						panel: next,
					}
				: undefined,
		);
	};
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
				onChange={(type) => reset(changeWorkflow(type))}
				options={(Object.keys(taskTypeLabels) as TaskType[]).map((type) => ({
					value: type,
					label: taskTypeLabels[type],
					disabled:
						type !== "implementation" &&
						(!types.data?.some((option) => option.type === type) || (type === "pr_review" && !allowReview)),
				}))}
			/>
			{!types.isPending && !(projectId && catalogue.isPending) && !unavailable && (!supported || types.isError) && (
				<p className="text-xs text-muted-foreground" role={!supported ? "alert" : undefined}>
					{(catalogue.isError && value.workflowRef ? "Could not check " + value.workflowRef + " on this host." : types.error?.message) ??
						(value.workflowRef
							? `This host does not support ${value.workflowRef} for ${taskTypeLabels[selected]}. Choose another revision or Default.`
							: `${taskTypeLabels[selected]} is temporarily unavailable.`)}
				</p>
			)}
			{!allowReview && (!compact || types.data?.some((option) => option.type === "pr_review")) && (
				<p className="text-xs text-muted-foreground">Choose a project to create a PR Review task.</p>
			)}
			{(catalogue.data || value.workflowRef) && selected !== "pr_review" && (
				<>
					{!standalone && <div ref={picker} className={"flex min-w-0 max-w-full items-baseline gap-2 " + (compact ? "text-xs text-muted-foreground" : "")}>
						<span>Workflow</span>
						<WorkflowPicker catalogue={catalogue.data} key={JSON.stringify([hostId, projectId, connection, selected])}
							label="Workflow" compact={compact} disabled={disabled}
							status={catalogue.isError || types.isError ? "Temporarily unavailable" :
								projectId && catalogue.isPending ? "Loading workflows…" : undefined}
							value={value.workflowRef ?? ""} choices={choices}
							onChange={ref => reset({ ...value, workflowRef: ref || undefined })} />
					</div>}
					{selected === "planning" && !defaultsOnly && !readOnly && !catalogue.isError && hostId && projectId &&
						catalogue.data?.examples?.some(d => d.taskType === "planning") && (!definition || missing) &&
						<div className="w-full text-xs text-muted-foreground">
							{openExamples ? <button type="button" disabled={disabled} className="text-foreground underline" onClick={() => openExamples(hostId, projectId)}>Browse workflow examples</button> : "Workflows → Examples"}
							{questionExample?.initialDetails?.name && " · For a question alone, try " + questionExample.initialDetails.name + "."}
							{" Create and publish a project copy, then return to this draft to select it."}
						</div>}
					{definition && presentationText(definition) && <p className="w-full text-foreground">{presentationText(definition)}</p>}
					{(unavailable || (preview && !draft && !preview.readerKey && !setupBlocked && ready)) && <p role="alert" className="w-full [overflow-wrap:anywhere]">
						Could not check {value.workflowRef}. Update AO on the host and reconnect.
					</p>}
					{entry && !unavailable && <p className="w-full text-foreground">{taskInputSummary(entry)}{editable && minimum != null && minimum > 0 && " · " + fileCount + " ready"}</p>}
					{needsPrompt && <p role="status" className="w-full">Enter a question or task prompt.{draft && !missing && " You can save a draft before approval."}</p>}
					{preview?.inputIssues?.filter(issue => issue.code !== "min_items" && !(needsPrompt && issue.code === "non_blank")).map(issue =>
						<p key={issue.path} role="status" className="w-full">{issue.message}</p>)}
					{missing && <div className="flex w-full flex-wrap items-center gap-2 rounded-md border border-border bg-muted p-2 text-foreground">
						<strong role="status">{files?.pending && "Preparing files… "}{remaining ? missingFiles(remaining) : fileIssue?.message}</strong>
						{draft && <span>You can save a draft. Add the missing files before approval.</span>}
						{launchChecks && selected === "planning" && !readOnly && !catalogue.isError && choices.families.map(({ best }) =>
							best.ref !== value.workflowRef && !best.blocked && !files?.pending && acceptsAssignment(best.definition, promptProvided, fileCount) &&
							<button key={best.ref} type="button" disabled={disabled} className="underline" onClick={() => reset({ ...value, workflowRef: best.ref })}>
								Use {best.name} · {best.ref} · {requirementText(taskRequirements(best.definition)!.files)}
							</button>)}
						{files && <button ref={fix} data-workflow-fix type="button" disabled={files.pending} className="underline" onClick={files.attach}>Attach a file</button>}
						<button type="button" className="underline" onClick={() => picker.current?.querySelector<HTMLButtonElement>("[data-workflow-picker]")?.click()}>Choose another workflow</button>
					</div>}
					{definition && check.isFetching && <p className="w-full text-muted-foreground">Checking workflow setup…</p>}
					{setupBlocked && <div className="w-full text-error [overflow-wrap:anywhere]">
						<p role="alert" className="font-medium">{problems[0] ?? "Check the workflow agents in Host settings."}</p>
						{problems.length > 1 && <details>
							<summary>Other setup problems ({problems.length - 1})</summary>
							{problems.slice(1).map((problem, index) => <p key={index}>{problem}</p>)}
						</details>}
						<button className="underline" type="button" onClick={() => void check.refetch()}>Retry setup</button>
					</div>}
					{notice && (
						<p role="alert" className="w-full">
							{notice}
						</p>
					)}
					{panel && !active && (
						<p className="w-full text-muted-foreground">
							Auto Review off · Manual review available. No automatic panel or GitHub publisher is needed.
						</p>
					)}
					{panel && active && !defaultsOnly && (
						<WorkflowPanelComparison
							key={scope + applied}
							hostId={hostId}
							panel={applied && undo ? undo.panel : panel}
							preview={preview}
							applied={applied}
							queued={queued}
							pending={check.isFetching}
							apply={readOnly ? undefined : apply}
							undo={applied && !readOnly ? () => reset(value, true) : undefined}
						/>
					)}
					{active && !panel && !defaultsOnly && (
						<p className="w-full text-muted-foreground">
							This host requires manual matching. Check {queued ? "Review & merge" : "the project’s reviewer settings"}{" "}
							or update the host for one-step setup.
						</p>
					)}
					{active && (
						<div className="flex w-full flex-wrap items-center gap-x-3 gap-y-2 rounded-xl border border-border p-3 text-[13px] text-foreground [overflow-wrap:anywhere]">
							<div className="min-w-0 flex-1 basis-56">
								<p className="font-medium">GitHub comments {publisher && <>· @{publisher.login}</>}</p>
								<p className="text-muted-foreground">
									One GitHub account posts the combined review comment, separately from the reviewer agents.
								</p>
								{defaultsOnly && <p>Confirm on each work item.</p>}
								{draft && (
									<p>
										Saving a draft grants no consent. Clear Draft to confirm the publisher and mark the item pending.
									</p>
								)}
								{!draft && !ready && !defaultsOnly && <p>Confirm the account after the panel matches.</p>}
							</div>
							{!defaultsOnly && !draft && selectedPublisher && (
								<span>Selected GitHub publisher · @{selectedPublisher.login}</span>
							)}
							{!readOnly && !defaultsOnly && !draft && ready && publisher && !samePublisher && (
								<>
									{selectedPublisher && (
										<span role="alert">
											GitHub account changed. Restore the selected account or choose the new publisher.
										</span>
									)}
									<button
										type="button"
										className="rounded-md border border-border px-2 py-1 hover:bg-muted"
										disabled={setupBlocked || check.isFetching || check.isError}
										onClick={() => {
											setNotice("");
											onChange(
												{ ...value, workflowPublisher: publisher, workflowPanelKey: panel?.key },
												undefined,
												undo,
											);
										}}
									>
										Use @{publisher.login} for GitHub review comments
									</button>
								</>
							)}
							{!readOnly && samePublisher && !draft && !defaultsOnly && (
								<button
									type="button"
									className="underline"
									onClick={() => onChange({ ...value, workflowPublisher: undefined }, undefined, undo)}
								>
									Clear
								</button>
							)}
							{!readOnly && (
								<button
									type="button"
									className="underline"
									disabled={check.isFetching}
									onClick={() => void check.refetch()}
								>
									Refresh GitHub account
								</button>
							)}
						</div>
					)}
					{definition && editable && launchChecks && check.error && (
						<p role="alert" className="w-full">
							{check.error.message}{" "}
							<button
								type="button"
								className="underline"
								disabled={check.isFetching}
								onClick={() => void check.refetch()}
							>
								Retry preview
							</button>
						</p>
					)}
					{preview && (
						<details className="w-full [overflow-wrap:anywhere]">
							<summary>
								Preview · {preview.maxTurns} initial {preview.maxTurns === 1 ? "turn" : "turns"} at most
								{preview.width > 0 && <> · up to {preview.width} parallel branches</>}
							</summary>
							{!!preview.panelRoles?.length && !panel && (
								<p>
									{review?.autoReview === false && "Auto Review off · Manual review available. "}
									Shared worktree · Primary then supporting reviewers · {preview.panelRoles.join(" → ")}. Each pass can
									incur new charges.
								</p>
							)}
							{catalogue.data && <WorkflowReviewEvidence preview={preview} catalogue={catalogue.data} />}
							{!!preview.bindings?.length && <details>
								<summary>Technical details · Connections</summary>
								{preview.bindings.map((line, i) => <p key={i}>{line}</p>)}
							</details>}
							{preview.readers?.filter(reader => !preview.panelWorkflow || reader.workflow !== preview.panelWorkflow || !preview.panelRoles?.includes(reader.role)).map((reader) => (
								<p key={JSON.stringify([reader.workflow, reader.role])}>
									{preview.assignments?.filter(a => a.workflow === reader.workflow && a.agent === reader.role).map(a =>
										<span key={a.path} className="block">{a.step} · {conversationPolicy(a.session)}</span>)}
									{reader.role} · {reader.harness} · {modelIdLabel(reader.model)} · {reader.effort}
								</p>
							))}
						</details>
					)}
				</>
			)}
			{standalone && (
				<label className="flex items-center gap-2">
					<input
						type="checkbox"
						className="accent-primary"
						checked={!!value.workflowRef}
						onChange={event => reset({ ...value, workflowRef: event.target.checked ? "ao.implementation@1" : undefined })}
					/>
					Use workflow engine (preview)
				</label>
			)}
			{standalone && value.workflowRef && <span className="text-xs text-muted-foreground">Implementation v1 · {value.workflowRef}</span>}
			{previewProject && catalogue.isError && selected !== "pr_review" && <div className="text-xs text-muted-foreground">
				{!catalogue.data && !value.workflowRef && "Project workflows temporarily unavailable. "}
				<button type="button" disabled={catalogue.isFetching} className="underline"
					onClick={() => void catalogue.refetch()}>Retry workflows</button>
			</div>}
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
						Enter the review brief in the task prompt. One automatic review is requested; later commits require a new
						explicit request. The task stays open after review.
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
