import { guidanceLabels, PromptGuidanceEditor, promptGuidanceError, type PromptGuidance } from "./PromptGuidanceEditor";
import { useMutation } from "@tanstack/react-query";
import { MAX_PROJECT_DISPLAY_NAME_LEN, ProjectSettingsFormView, ProjectSettingsInputRow, ProjectSettingsRow, ProjectSettingsSection, ProjectSettingsValueRow } from "@aoagents/product-ui";
import { Pencil } from "@/components/app-icons";
import { useEffect, useRef, useState, type ReactNode } from "react";
import type { ProjectSettingsSaveState, ProjectSettingsSection as SettingsSection } from "./ProjectSettingsForm";
import { deriveRepoHost, deriveRepoPath, IntakeFields, intakeNeedsRule } from "./IntakeFields";
import { ProductExternalLink } from "./ProductExternalLink";
import { AgentModelField, ProjectAutoReviewToggle, ProjectToggleRow, ProjectWorkersRequestReviewToggle } from "./settings/ProjectAgentRoleControls";
import { ProjectAgentRow } from "./settings/ProjectAgentRow";
import { ProjectRolePermissions, roleLabels } from "./settings/ProjectRolePermissions";
import { Button } from "./ui/button";
import { GeneralAgentPresetsEditor, type AgentPreset, generalAgentPresetsError } from "./GeneralAgentPresetsEditor";

import { ConfigMemoryOptIn } from "./MemoryOptIn";
import { AdditionalReviewersEditor } from "../../thin-client/renderer/AdditionalReviewersEditor";
import type { components } from "../../api/schema";

export type ProjectSettingsDraft = {
	promptGuidance?: PromptGuidance;
 memoryDirectory?: string;
 additionalReviewers?: components["schemas"]["WorkQueueSettings"]["reviewer"][];
	generalAgents?: AgentPreset[];
	displayName: string;
	defaultBranch: string;
	sessionPrefix: string;
	workerAgent: string;
	orchestratorAgent: string;
	reviewerHarness: string;
	workerModel: string;
	orchestratorModel: string;
	reviewerModel: string;
	workerMode: string;
	orchestratorMode: string;
	reviewerMode: string;
	workerEffort: string;
	orchestratorEffort: string;
	reviewerEffort: string;
	workerPermissions: string;
	orchestratorPermissions: string;
	reviewerPermissions: string;
 reviewerUseMemories?: boolean;
	autoReview: boolean;
	dockerCleanupOverride?: boolean;
	/** Local-only: workers may ask AO to review their own PRs. */
	workersRequestReview?: boolean;
	intakeEnabled: boolean;
	intakeRepo: string;
	intakeAssignee: string;
};

const roles = ["worker", "orchestrator", "reviewer"] as const;
export type ProjectSettingsRole = typeof roles[number];
export type ProjectAgentPickerProps = {
	role: ProjectSettingsRole;
	draft: ProjectSettingsDraft;
	value: string;
	invalid: boolean;
	disabled?: boolean;
	onChange: (agent: string) => void;
};
type Capabilities = {
 memoryDirectory?: boolean;
	workflow: boolean;
	sessionPrefix: boolean;
	intake: boolean;
	reviewer: boolean;
 additionalReviewers?: boolean;
	requiredAgents: boolean;
	workersRequestReview?: boolean;
};
type RoleFields = {
	agent: "workerAgent" | "orchestratorAgent" | "reviewerHarness";
	model: "workerModel" | "orchestratorModel" | "reviewerModel";
	mode: "workerMode" | "orchestratorMode" | "reviewerMode";
	effort: "workerEffort" | "orchestratorEffort" | "reviewerEffort";
	permissions: "workerPermissions" | "orchestratorPermissions" | "reviewerPermissions";
};
const roleFields: Record<ProjectSettingsRole, RoleFields> = {
	worker: { agent: "workerAgent", model: "workerModel", mode: "workerMode", effort: "workerEffort", permissions: "workerPermissions" },
	orchestrator: { agent: "orchestratorAgent", model: "orchestratorModel", mode: "orchestratorMode", effort: "orchestratorEffort", permissions: "orchestratorPermissions" },
	reviewer: { agent: "reviewerHarness", model: "reviewerModel", mode: "reviewerMode", effort: "reviewerEffort", permissions: "reviewerPermissions" },
};

function AgentRoles({ grouped, children }: { grouped: boolean; children: ReactNode }) {
	return grouped ? <ProjectSettingsSection title="Agent roles" grouped>{children}</ProjectSettingsSection> : children;
}

// Shared draft validation, autosave and controls for daemon project settings.
export function ProjectSettingsEditor({ projectLayout = false, initialValues, dockerCleanup, section, capabilities, details, workspaceRepos, repository, renderAgent, defaultReviewer = () => "", modelHostId, autoReviewDescription, intakeDescription, save, onSaveState, saveUnchanged = false, disabled = false, generalExtra, memoryActions, rolesToEdit, generalAgentPresets, promptGuidance }: {
	projectLayout?: boolean;
	initialValues: ProjectSettingsDraft;
	dockerCleanup?: boolean;
	section: SettingsSection;
	capabilities: Capabilities;
	details: Array<{ label: string; value: string; href?: string }>;
	workspaceRepos?: Array<{ name: string; relativePath: string; repo?: string }>;
	repository?: string;
	renderAgent: (props: ProjectAgentPickerProps) => ReactNode;
	defaultReviewer?: (draft: ProjectSettingsDraft) => string;
	/** Self-hosted daemon whose model catalog the role pickers read. */
	modelHostId?: string;
	autoReviewDescription?: string;
	/** The issue intake row's description, for an intake with rules of its own. */
	intakeDescription?: string;
	save: (values: ProjectSettingsDraft) => Promise<{ values?: ProjectSettingsDraft; replacementError?: string | null }>;
	onSaveState?: (state: ProjectSettingsSaveState) => void;
	saveUnchanged?: boolean;
	/** Read-only sections appended to the General page. */
	generalExtra?: ReactNode;
	/** Management actions for the saved memory collection. */
	memoryActions?: ReactNode;
	/** Pauses autosave and submit, e.g. while the owning host is offline. */
	disabled?: boolean;
	/** A defaults editor can expose a single role without creating a project. */
	rolesToEdit?: readonly ProjectSettingsRole[];
	promptGuidance?: { scope: "host" | "project"; inherited: PromptGuidance };
	generalAgentPresets?: { scope: "global" | "project"; inherited?: AgentPreset[] };
}) {
	const [draft, setDraft] = useState(initialValues);
	const saved = useRef(JSON.stringify(initialValues));
	const failedKey = useRef<string | undefined>(undefined);
	const [error, setError] = useState<string>();
	const [replacementError, setReplacementError] = useState<string>();
	const [didSave, setDidSave] = useState(false);
	const [showSaving, setShowSaving] = useState(false);
	const [validity, setValidity] = useState({ worker: true, orchestrator: true, reviewer: true });
	const [additionalValid, setAdditionalValid] = useState(true);
	const [generalAgentsValid, setGeneralAgentsValid] = useState(true);
	const mutation = useMutation({
		mutationFn: (values: ProjectSettingsDraft) => save(values),
		onSuccess: (result, values) => {
			const normalized = result.values ?? values;
			saved.current = JSON.stringify(normalized);
			failedKey.current = undefined;
			setDraft((current) => JSON.stringify(current) === JSON.stringify(values) ? normalized : current);
			setReplacementError(result.replacementError ?? undefined);
			setDidSave(true);
		},
		onError: (cause, values) => {
			failedKey.current = JSON.stringify(values);
			setError(cause instanceof Error ? cause.message : "Save failed");
		},
	});
	const dirty = JSON.stringify(draft) !== saved.current;
	const intake = { enabled: draft.intakeEnabled, repo: draft.intakeRepo, assignee: draft.intakeAssignee };
	const intakeIncomplete = capabilities.intake && intakeNeedsRule(intake);
	const visibleRoles = rolesToEdit ?? (capabilities.reviewer ? roles : roles.slice(0, 2));
	const nameLimit = MAX_PROJECT_DISPLAY_NAME_LEN;
	const validate = () => {
		if (promptGuidance) {
			const problem = promptGuidanceError(draft.promptGuidance);
			if (problem) return `${guidanceLabels[problem]} guidance must be at most 16 KiB of text without NUL characters.`;
		}
 if (capabilities.additionalReviewers && !additionalValid) return "Choose valid settings for every additional reviewer.";
		if (capabilities.requiredAgents && (!draft.workerAgent || !draft.orchestratorAgent)) return "Worker and orchestrator agents are required.";
		if (!draft.displayName.trim()) return "Project name is required.";
		if ([...draft.displayName.trim()].length > nameLimit && draft.displayName.trim() !== initialValues.displayName.trim()) return `Project name must be ${nameLimit} characters or fewer.`;
		if (visibleRoles.some((role) => !validity[role])) return "Choose supported model tuning values before saving.";
		if (generalAgentPresets && draft.generalAgents) {
			const problem = generalAgentPresetsError(draft.generalAgents);
			if (problem) return problem;
		}
		if (generalAgentPresets && !generalAgentsValid) return "Choose supported model tuning values before saving.";
		return undefined;
	};
	const submit = () => {
		if (disabled || mutation.isPending || intakeIncomplete || (!dirty && !saveUnchanged)) return;
		// General-agent fields own their inline validation; do not repeat it in
		// the settings footer while a new row is being filled in.
		if (generalAgentPresets && (!generalAgentsValid || (draft.generalAgents && generalAgentPresetsError(draft.generalAgents)))) {
			setError(undefined);
			return;
		}
		const problem = validate();
		setError(problem);
		if (problem) return;
		setReplacementError(undefined);
		setDidSave(false);
		mutation.mutate(draft);
	};
	useEffect(() => {
		if (disabled || !dirty || mutation.isPending || JSON.stringify(draft) === failedKey.current) return;
		const timeout = window.setTimeout(submit, 650);
		return () => window.clearTimeout(timeout);
	}, [disabled, draft, dirty, mutation.isPending, validity, generalAgentsValid, additionalValid]);
	useEffect(() => {
		if (!mutation.isPending) { setShowSaving(false); return; }
		const timeout = window.setTimeout(() => setShowSaving(true), 200);
		return () => window.clearTimeout(timeout);
	}, [mutation.isPending]);
	// Inline preset validation prevents submit without a form-level error.
	const incompleteHostPreset = generalAgentPresets?.scope === "global" && !generalAgentsValid;
	useEffect(() => {
		onSaveState?.({ phase: error ? "failed" : mutation.isPending ? showSaving ? "saving" : "pending" : dirty && !intakeIncomplete ? "pending" : didSave ? "saved" : "idle", dirty: dirty && !intakeIncomplete, requestPending: mutation.isPending, unsaveable: incompleteHostPreset, error, replacementError });
	}, [dirty, didSave, error, incompleteHostPreset, intakeIncomplete, mutation.isPending, onSaveState, replacementError, showSaving]);
	useEffect(() => {
		if (!didSave) return;
		const timeout = window.setTimeout(() => setDidSave(false), 1800);
		return () => window.clearTimeout(timeout);
	}, [didSave]);
	const patch = (values: Partial<ProjectSettingsDraft>) => setDraft((current) => ({ ...current, ...values }));
	return <ProjectSettingsFormView id="project-settings-form" className="project-settings-form" onSubmit={submit}>
		<fieldset disabled={disabled || mutation.isPending} className="flex min-w-0 flex-col gap-(--size-settings-section-gap)">
			{section === "general" ? <>
				<ProjectSettingsSection title="Project details" grouped>
					<ProjectSettingsInputRow id="projectName" label="Project name" editLabel={`Edit Project name`} editIcon={<Pencil className="settings-inline-edit-icon" aria-hidden="true" />} value={draft.displayName} onChange={(displayName) => patch({ displayName })} />
					{details.map((detail) => <ProjectSettingsValueRow key={detail.label} {...detail} externalLink={ProductExternalLink} />)}
				</ProjectSettingsSection>
				{workspaceRepos && <ProjectSettingsSection title="Workspace repos" grouped>
					{workspaceRepos.length ? workspaceRepos.map((repo) => (
						<div key={repo.name} className="settings-row-bar flex-wrap gap-y-1 text-sm [overflow-wrap:anywhere]">
							<div className="min-w-0">
								{repo.name}
								{repo.relativePath !== repo.name && <p className="text-control text-settings-muted">{repo.relativePath}</p>}
							</div>
							{repo.repo && <span className="min-w-0 text-control text-settings-muted">{repo.repo}</span>}
						</div>
					)) : <div className="settings-row-bar text-sm text-settings-muted">No child repositories are registered.</div>}
				</ProjectSettingsSection>}
				{capabilities.workflow && <>
					<ProjectSettingsSection title="Worktrees" grouped>
						<ProjectSettingsInputRow id="defaultBranch" label="Default branch" editLabel={`Edit Default branch`} editIcon={<Pencil className="settings-inline-edit-icon" aria-hidden="true" />} value={draft.defaultBranch} placeholder="auto" onChange={(defaultBranch) => patch({ defaultBranch })} />
						{capabilities.sessionPrefix && <><ProjectSettingsInputRow id="sessionPrefix" label="Session and branch prefix" editLabel={`Edit Session and branch prefix`} editIcon={<Pencil className="settings-inline-edit-icon" aria-hidden="true" />} value={draft.sessionPrefix} placeholder="ao" onChange={(sessionPrefix) => patch({ sessionPrefix })} /><p className="settings-field-help">Use a Git-safe prefix without spaces or slashes (work → work/login-fix/root). Empty keeps derived session names and ao/ branches. Existing and explicitly named branches stay unchanged.</p></>}
					</ProjectSettingsSection>
					{capabilities.intake && <ProjectSettingsSection title="Issues" grouped><IntakeFields variant="settings" description={intakeDescription} form={intake} onChange={(values) => patch({ intakeEnabled: values.enabled ?? draft.intakeEnabled, intakeRepo: values.repo ?? draft.intakeRepo, intakeAssignee: values.assignee ?? draft.intakeAssignee })} repoPreview={{ value: draft.intakeRepo.trim() || deriveRepoPath(repository ?? ""), host: deriveRepoHost(repository ?? "") }} /></ProjectSettingsSection>}
					<ProjectSettingsSection title="Pull requests" grouped>
						<ProjectAutoReviewToggle description={autoReviewDescription} checked={draft.autoReview} onCheckedChange={(autoReview) => patch({ autoReview })} />
						{capabilities.workersRequestReview && <ProjectWorkersRequestReviewToggle checked={draft.workersRequestReview ?? false} onCheckedChange={(workersRequestReview) => patch({ workersRequestReview })} />}
					</ProjectSettingsSection>
				</>}
				{dockerCleanup !== undefined && <ProjectSettingsSection title="Containers" grouped>
					<ProjectToggleRow
						id="project-docker-cleanup"
						label="Docker cleanup"
						description="Remove task-owned containers when tasks stop. Turn this off if this project doesn't use Docker. Existing containers will be left in place."
						checked={draft.dockerCleanupOverride ?? dockerCleanup}
						onCheckedChange={(checked) => patch({ dockerCleanupOverride: checked === dockerCleanup ? undefined : checked })}
					/>
				</ProjectSettingsSection>}
				{capabilities.memoryDirectory && <ProjectSettingsSection title="Memories" grouped>
 <ProjectSettingsInputRow id="memoryDirectory" label="Memory folder on this host" editLabel="Edit memory folder" editIcon={<Pencil className="settings-inline-edit-icon" aria-hidden="true" />} value={draft.memoryDirectory ?? ""} placeholder="Inherit host setting" onChange={(memoryDirectory)=>patch({memoryDirectory})} />
 <p className="settings-field-help">Enter an absolute path or leave blank to inherit the host setting. With a folder configured, new sessions and work items use memories by default.</p>
 {memoryActions && <div className="px-4 pb-3">{memoryActions}</div>}
 </ProjectSettingsSection>}
 {generalExtra}
			</> : <>
				<AgentRoles grouped={projectLayout}>
					{visibleRoles.map((role) => {
						const fields = roleFields[role];
						const selectedAgent = draft[fields.agent];
						const agent = selectedAgent || (role === "reviewer" ? defaultReviewer(draft) : "");
						// With no reviewer configured, review runs with the worker agent's own
						// model and effort when that agent is also the reviewer. Show that, and
						// keep it when the user pins the reviewer by editing one field.
						const inheritsWorker = role === "reviewer" && !selectedAgent && agent !== "" && agent === draft.workerAgent;
						const updateConfig = (key: RoleFields["model"] | RoleFields["mode"] | RoleFields["effort"] | RoleFields["permissions"], value: string) => setDraft((current) => ({
							...current,
							...(role === "reviewer" && !current.reviewerHarness && agent
								? { reviewerHarness: agent, ...(agent === current.workerAgent ? { reviewerModel: current.workerModel, reviewerEffort: current.workerEffort } : {}) }
								: {}),
							[key]: value,
						}));
						const pickers = <>
							<div className="min-w-0">{renderAgent({ role, draft, value: selectedAgent, invalid: error !== undefined && !selectedAgent, onChange: (value) => setDraft((current) => ({ ...current, [fields.agent]: value, ...(value !== current[fields.agent] ? { [fields.model]: "", [fields.mode]: "", [fields.effort]: "", ...(role === "reviewer" ? { [fields.permissions]: "" } : {}) } : {}) })) })}</div>
							<div className="contents"><AgentModelField warningClassName="order-last basis-full px-0" role={role} agentId={agent} hostId={modelHostId} model={inheritsWorker ? draft.workerModel : draft[fields.model]} mode={draft[fields.mode]} effort={inheritsWorker ? draft.workerEffort : draft[fields.effort]}
								onModelChange={(value) => updateConfig(fields.model, value)} onModeChange={(value) => updateConfig(fields.mode, value)} onEffortChange={(value) => updateConfig(fields.effort, value)} onValidityChange={(valid) => setValidity((current) => current[role] === valid ? current : { ...current, [role]: valid })} />
							</div>
						</>;
						const approval = <ProjectRolePermissions role={role} agent={agent} value={draft[fields.permissions]} onChange={(value) => updateConfig(fields.permissions, value)} />;
						const memories = role === "reviewer" && <ConfigMemoryOptIn hostId={modelHostId} directory={draft.memoryDirectory} harness={agent} value={draft.reviewerUseMemories} onChange={reviewerUseMemories => setDraft(current => ({
								...current,
								...(!current.reviewerHarness && agent
									? { reviewerHarness: agent, ...(agent === current.workerAgent ? { reviewerModel: current.workerModel, reviewerEffort: current.workerEffort } : {}) }
									: {}),
								reviewerUseMemories,
							}))} />;
						if (projectLayout) {
							return <ProjectAgentRow key={role} label={roleLabels[role]} approval={approval} memories={memories}>
								{pickers}
							</ProjectAgentRow>;
						}
						return <ProjectSettingsSection key={role} title={roleLabels[role]} grouped>
							<ProjectSettingsRow label="Agent" className="flex-wrap items-start justify-end gap-x-2 gap-y-1.5 [&>:first-child]:mr-auto [&>:first-child]:min-h-control-md [&>:last-child]:contents">{pickers}</ProjectSettingsRow>
							<ProjectSettingsRow label="Approval"><div className="min-w-0">{approval}</div></ProjectSettingsRow>
							{memories && <ProjectSettingsRow label="Memories">{memories}</ProjectSettingsRow>}
						</ProjectSettingsSection>;
					})}
				</AgentRoles>
				{capabilities.additionalReviewers && visibleRoles.includes("reviewer") && <AdditionalReviewersEditor value={draft.additionalReviewers ?? []} hostId={modelHostId} memoryDirectory={draft.memoryDirectory} onValidityChange={setAdditionalValid} onChange={update => setDraft(current => { const additionalReviewers = update(current.additionalReviewers ?? []); return {...current, additionalReviewers: additionalReviewers.length ? additionalReviewers : undefined}; })} />}
 {promptGuidance && <PromptGuidanceEditor value={draft.promptGuidance} inherited={promptGuidance.inherited} scope={promptGuidance.scope} onChange={(promptGuidance) => patch({ promptGuidance })} />}
 {generalAgentPresets && <GeneralAgentPresetsEditor value={draft.generalAgents} inherited={generalAgentPresets.inherited} scope={generalAgentPresets.scope} hostId={modelHostId} memoryDirectory={draft.memoryDirectory} onChange={(value) => setDraft((current) => ({ ...current, generalAgents: typeof value === "function" ? value(current.generalAgents) : value }))} onValidityChange={setGeneralAgentsValid} />}
				{capabilities.requiredAgents && (!draft.workerAgent || !draft.orchestratorAgent) && <p className="px-(--settings-row-inset) text-xs text-error" role="alert">Worker and orchestrator agents are required.</p>}
			</>}
		</fieldset>
		{error && !onSaveState && <p role="alert" className="px-(--settings-row-inset) text-xs text-error">{error}</p>}
		{!onSaveState && <div className="flex justify-end"><Button type="submit" disabled={!dirty || mutation.isPending}>{mutation.isPending ? "Saving" : "Save"}</Button></div>}
	</ProjectSettingsFormView>;
}
