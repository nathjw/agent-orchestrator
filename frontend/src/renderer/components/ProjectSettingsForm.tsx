import { WorkspaceRepoActions } from "./WorkspaceRepoActions";
import { MemoryManagerButton } from "./MemoryManager";
import { resolvePromptGuidance } from "./PromptGuidanceEditor";
import { apiErrorException } from "../lib/api-error-exception";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { ProjectSettingsSection as SettingsSection } from "@aoagents/product-ui";
import type { components } from "../../api/schema";
import { useAgentReadinessQuery, useEnsureAgentReadiness } from "../hooks/useAgentReadinessQuery";
import { useRemoteProjectQuery, workspaceQueryKeyForHost, workspaceQueryOptions } from "../hooks/useWorkspaceQuery";
import { useSettings } from "../hooks/useSettings";
import { useConnectedHosts } from "../hooks/useHostConnection";
import { apiClient } from "../lib/api-client";
import { clientForHost } from "../lib/host-clients";
import { LOCAL_HOST, refKey } from "../lib/hosts";
import { isLaunchableAgent } from "../lib/agent-select-options";
import { WORKER_DEFAULT_REVIEWERS } from "../lib/reviewer-harnesses";
import { OrchestratorSpawnError, spawnOrchestrator } from "../lib/spawn-orchestrator";
import { openRemoteOrchestrator } from "../lib/remote-orchestrator";
import { importableProject } from "../lib/session-import";
import { useSessionImportStore } from "../stores/session-import-store";
import { type OrchestratorReplacementFailure, useUiStore } from "../stores/ui-store";
import { newestActiveOrchestrator } from "../types/workspace";
import { RequiredAgentField } from "./CreateProjectAgentSheet";
import { buildIntake } from "./IntakeFields";
import { ReviewerSelect } from "./ReviewerSelect";
import { ProjectSettingsEditor, type ProjectAgentPickerProps, type ProjectSettingsDraft } from "./ProjectSettingsEditor";
import { SettingsRow } from "./settings/SettingsRow";
import { Button } from "./ui/button";

type Project = components["schemas"]["Project"];
type ProjectConfig = components["schemas"]["ProjectConfig"];
type TrackerIntakeConfig = components["schemas"]["TrackerIntakeConfig"];

const DEFAULT_BRANCH_AUTO = "auto";

const projectQueryKey = (id: string, hostId?: string) => hostId ? ["project", hostId, id] as const : ["project", id] as const;

type SettingsSaveResult = {
	savedKey: string;
	replacementError: string | null;
	replacementSessionId: string | null;
	replacementFailure: OrchestratorReplacementFailure | null;
	spawnError: unknown;
};

export type ProjectSettingsSection = "general" | "agents";
export type ProjectSettingsSaveState = {
	phase: "idle" | "pending" | "saving" | "saved" | "failed";
	dirty?: boolean;
	requestPending?: boolean;
	error?: string;
	replacementError?: string;
	/** The draft is dirty but cannot be saved as it stands (e.g. an invalid name). */
	unsaveable?: boolean;
	retry?: () => void;
};

type ProjectSettingsFormProps = {
	projectId: string;
	/** Installation ID of the self-hosted daemon that owns this project. */
	hostId?: string;
	section?: ProjectSettingsSection;
	onSaveState?: (state: ProjectSettingsSaveState) => void;
};

export function ProjectSettingsForm({
	projectId,
	hostId,
	section = "general",
	onSaveState,
}: ProjectSettingsFormProps) {
	const queryClient = useQueryClient();
	const connected = useConnectedHosts();
	const hostConnected = !hostId || connected.includes(hostId);
	useEffect(() => {
		if (!hostConnected) onSaveState?.({ phase: "idle" });
	}, [hostConnected, onSaveState]);

	const query = useQuery({
		queryKey: projectQueryKey(projectId, hostId),
		enabled: hostConnected,
		queryFn: async () => {
			const { data, error } = await (hostId ? clientForHost(hostId) : apiClient).GET("/api/v1/projects/{id}", {
				params: { path: { id: projectId } },
			});
			if (error) throw apiErrorException(error);
			if (data?.status !== "ok") throw new Error("Project config is unavailable (degraded).");
			return data.project as Project;
		},
	});

	return (
		<>
			{!hostConnected ? <p role="alert" className="text-pretty text-sm text-error">Host is offline. Check its address and password.</p> : null}
			{!query.data && hostConnected && query.isLoading ? (
				<p className="text-sm text-settings-muted">Loading project settings…</p>
			) : !query.data && hostConnected ? (
				<p className="text-sm text-error">{query.error instanceof Error ? query.error.message : "Could not load project."}</p>
			) : query.data ? (
				<div hidden={!hostConnected}>
				<SettingsBody
					key={refKey({ host: hostId ?? LOCAL_HOST, id: projectId })}
					project={query.data}
					onSaved={() =>
						queryClient.invalidateQueries({ queryKey: workspaceQueryKeyForHost(hostId) }).catch(() => {
							// Saving succeeds even if the cache refresh fails.
						})}
					projectId={projectId}
					hostId={hostId}
					hostConnected={hostConnected}
					section={section}
					onSaveState={onSaveState}
				/>
				</div>
			) : null}
		</>
	);
}

function SettingsBody({ project, projectId, hostId, hostConnected, onSaved, section = "general", onSaveState }: {
	project: Project;
	projectId: string;
	hostId?: string;
	hostConnected: boolean;
	onSaved: () => Promise<void>;
	section?: ProjectSettingsSection;
	onSaveState?: (state: ProjectSettingsSaveState) => void;
}) {
	const queryClient = useQueryClient();
	const setOrchestratorReplacementError = useUiStore((state) => state.setOrchestratorReplacementError);
	const workspaceQuery = useQuery({ ...workspaceQueryOptions, enabled: !hostId });
	const remoteProjectQuery = useRemoteProjectQuery(hostId ?? "", projectId);
	const config = project.config ?? {};
	const isScratchProject = project.kind === "scratch";
	const { settings } = useSettings(hostId);
	const intakeVisible = !isScratchProject && !!settings?.trackerIntakeEnabled;
	const workspace = hostId ? remoteProjectQuery.data : workspaceQuery.data?.find((item) => item.id === projectId);
	const activeOrchestrator = newestActiveOrchestrator(workspace?.sessions ?? []);
	const openProjectImport = useSessionImportStore((state) => state.openProjectImport);
	const intake: TrackerIntakeConfig = config.trackerIntake ?? {};
	const initialValues: ProjectSettingsDraft = {
 memoryDirectory: config.memoryDirectory ?? "",
		promptGuidance: config.promptGuidance,
 additionalReviewers: config.additionalReviewers,
		generalAgents: config.generalAgents ?? undefined,
		displayName: project.name,
		defaultBranch: config.defaultBranch ?? DEFAULT_BRANCH_AUTO,
		sessionPrefix: config.sessionPrefix ?? "",
		workerAgent: config.worker?.agent ?? "",
		orchestratorAgent: config.orchestrator?.agent ?? "",
		workerModel: config.worker?.agentConfig?.model ?? config.agentConfig?.model ?? "",
		workerEffort: config.worker?.agentConfig?.effort ?? config.agentConfig?.effort ?? "",
		workerPermissions: config.worker?.agentConfig?.permissions ?? config.agentConfig?.permissions ?? "",
		orchestratorModel: config.orchestrator?.agentConfig?.model ?? config.agentConfig?.model ?? "",
		orchestratorEffort: config.orchestrator?.agentConfig?.effort ?? config.agentConfig?.effort ?? "",
		orchestratorPermissions: config.orchestrator?.agentConfig?.permissions ?? config.agentConfig?.permissions ?? "",
		workerMode: config.worker?.agentConfig?.mode ?? config.agentConfig?.mode ?? "",
		orchestratorMode: config.orchestrator?.agentConfig?.mode ?? config.agentConfig?.mode ?? "",
		reviewerHarness: config.reviewers?.[0]?.harness ?? "",
 reviewerUseMemories: config.reviewers?.[0]?.agentConfig?.useMemories ?? undefined,
		reviewerModel: config.reviewers?.[0]?.agentConfig?.model ?? config.agentConfig?.model ?? "",
		reviewerMode: config.reviewers?.[0]?.agentConfig?.mode ?? config.agentConfig?.mode ?? "",
		reviewerEffort: config.reviewers?.[0]?.agentConfig?.effort ?? config.agentConfig?.effort ?? "",
		reviewerPermissions: config.reviewers?.[0]?.agentConfig?.permissions ?? config.agentConfig?.permissions ?? "",
		autoReview: config.autoReview ?? false,
		workersRequestReview: config.workersRequestReview ?? false,
		intakeEnabled: intake.enabled ?? false,
		intakeRepo: intake.repo ?? "",
		intakeAssignee: intake.assignee ?? "",
	};
	const lastOrchestratorRef = useRef(config.orchestrator?.agent ?? "");
	const replacementAttemptedRef = useRef(false);
	const replacementFailedRef = useRef(false);
	const agentsQuery = useAgentReadinessQuery(true, hostId);
	useEnsureAgentReadiness({ hostId });
	const persist = async (values: ProjectSettingsDraft): Promise<SettingsSaveResult> => {
		const savedKey = JSON.stringify(values);
		const displayName = values.displayName.trim();
		const { model: _legacyModel, mode: _legacyMode, effort: _legacyEffort, permissions: _legacyPermissions, ...sharedAgentConfig } = config.agentConfig ?? {};
		const existingReviewer = config.reviewers?.[0];
		const existingReviewerAgentConfig = existingReviewer?.harness === values.reviewerHarness ? existingReviewer.agentConfig : undefined;
		const next: ProjectConfig = isScratchProject
			? {
					...scratchSupportedConfig(config),
 memoryDirectory: values.memoryDirectory?.trim() || undefined,
					promptGuidance: values.promptGuidance,
					worker: {
						...config.worker,
						agent: values.workerAgent,
						agentConfig: buildRoleAgentConfig(config.worker?.agentConfig, values.workerModel, values.workerMode, values.workerEffort, values.workerPermissions),
					},
					orchestrator: {
						...config.orchestrator,
						agent: values.orchestratorAgent,
						agentConfig: buildRoleAgentConfig(
							config.orchestrator?.agentConfig,
							values.orchestratorModel,
							values.orchestratorMode,
							values.orchestratorEffort,
							values.orchestratorPermissions,
						),
					},
					agentConfig: blankToUndefined({
						...sharedAgentConfig,
						permissions: undefined,
					}),
				}
			: {
					...config,
 memoryDirectory: values.memoryDirectory?.trim() || undefined,
					promptGuidance: values.promptGuidance,
					defaultBranch: values.defaultBranch.trim() === DEFAULT_BRANCH_AUTO ? undefined : values.defaultBranch || undefined,
					sessionPrefix: values.sessionPrefix || undefined,
					worker: {
						...config.worker,
						agent: values.workerAgent,
						agentConfig: buildRoleAgentConfig(config.worker?.agentConfig, values.workerModel, values.workerMode, values.workerEffort, values.workerPermissions),
					},
					orchestrator: {
						...config.orchestrator,
						agent: values.orchestratorAgent,
						agentConfig: buildRoleAgentConfig(
							config.orchestrator?.agentConfig,
							values.orchestratorModel,
							values.orchestratorMode,
							values.orchestratorEffort,
							values.orchestratorPermissions,
						),
					},
					agentConfig: blankToUndefined({
						...sharedAgentConfig,
						permissions: undefined,
					}),
					...(config.additionalReviewers !== undefined || values.additionalReviewers !== undefined
						? { additionalReviewers: values.additionalReviewers?.length ? values.additionalReviewers : undefined }
						: {}),
					reviewers: values.reviewerHarness
						? [
								{
									harness: values.reviewerHarness,
									agentConfig: blankToUndefined({...buildRoleAgentConfig(
										existingReviewerAgentConfig,
										values.reviewerModel,
										values.reviewerMode,
										values.reviewerEffort,
										values.reviewerPermissions,
									), useMemories: values.reviewerUseMemories}),
								},
							]
						: undefined,
					trackerIntake: buildIntake(
						{
							enabled: values.intakeEnabled,
							repo: values.intakeRepo,
							assignee: values.intakeAssignee,
						},
						config.trackerIntake,
					),
					autoReview: values.autoReview,
					workersRequestReview: values.workersRequestReview || undefined,
				};
		// A replacement PUT must retain the latest policy unless this edit changes it.
		if (values.dockerCleanupOverride !== undefined) {
			next.containerReap = values.dockerCleanupOverride ? undefined : { disabled: true };
		}
		if (settings?.generalAgents !== undefined) next.generalAgents = values.generalAgents;
		const { error } = await (hostId ? clientForHost(hostId) : apiClient).PUT("/api/v1/projects/{id}", {
			params: { path: { id: projectId } },
			body: { displayName, config: next },
		});
		if (error) throw apiErrorException(error);
		if (values.dockerCleanupOverride !== undefined) {
			// Keep subsequent edits safe while the post-save refresh is in flight.
			queryClient.setQueryData<Project>(projectQueryKey(projectId, hostId), (current) =>
				current && { ...current, config: { ...current.config, containerReap: next.containerReap } });
		}
		const replaceOrchestrator = replacementFailedRef.current || values.orchestratorAgent !== lastOrchestratorRef.current ||
			(Boolean(activeOrchestrator && activeOrchestrator.provider !== values.orchestratorAgent) && !replacementAttemptedRef.current);
		lastOrchestratorRef.current = values.orchestratorAgent;
		if (replaceOrchestrator) {
			replacementAttemptedRef.current = true;
			try {
				const sessionId = hostId
					? await openRemoteOrchestrator(hostId, projectId, undefined, undefined, true)
					: await spawnOrchestrator(projectId, true);
				replacementFailedRef.current = false;
				return {
					replacementError: null,
					replacementSessionId: sessionId,
					replacementFailure: null,
					spawnError: null,
					savedKey,
				} satisfies SettingsSaveResult;
			} catch (error) {
				replacementFailedRef.current = true;
				const replacementFailure: OrchestratorReplacementFailure = {
					message: error instanceof Error ? error.message : "Could not replace orchestrator",
					...(error instanceof OrchestratorSpawnError
						? {
								code: error.code,
								requestId: error.requestId,
								details: error.details,
							}
						: {}),
				};
				return {
					replacementError: replacementFailure.message,
					replacementSessionId: null,
					replacementFailure,
					spawnError: error,
					savedKey,
				} satisfies SettingsSaveResult;
			}
		}
		return {
			replacementError: null,
			replacementSessionId: null,
			replacementFailure: null,
			spawnError: null,
			savedKey,
		} satisfies SettingsSaveResult;
	};
	const save = async (values: ProjectSettingsDraft) => {
		try {
			const result = await persist(values);
			void queryClient.invalidateQueries({ queryKey: projectQueryKey(projectId, hostId) });
			void queryClient.invalidateQueries({ queryKey: hostId ? ["project-config", hostId, projectId] : ["project-config", projectId] });
			void onSaved();
			if (result.replacementFailure) {
				if (!hostId) setOrchestratorReplacementError(projectId, result.replacementFailure);
			}
			return { values: { ...values, dockerCleanupOverride: undefined }, replacementError: result.replacementError };
		} catch (error) {
			throw error;
		}
	};
	return <ProjectSettingsEditor initialValues={initialValues} dockerCleanup={!config.containerReap?.disabled} section={section} disabled={!hostConnected}
		capabilities={{ memoryDirectory: true, workflow: !isScratchProject, sessionPrefix: !isScratchProject, intake: intakeVisible, reviewer: !isScratchProject, additionalReviewers: !isScratchProject, requiredAgents: true, workersRequestReview: !isScratchProject }}
		details={[{ label: "Project folder", value: project.path, href: hostId ? undefined : `file://${encodeURI(project.path)}` }, { label: "Repository", value: project.repo || "—", href: project.repo ? repositoryHref(project.repo) : undefined }]}
		workspaceRepos={project.kind === "workspace" ? project.workspaceRepos ?? [] : undefined} repository={project.repo} defaultReviewer={(draft) => WORKER_DEFAULT_REVIEWERS[draft.workerAgent] ?? "claude-code"}
		workspaceRepoActions={project.kind === "workspace" && <WorkspaceRepoActions
			hostId={hostId} projectId={projectId} path={project.path}
			onAdded={async (repos) => {
				const queryKey = projectQueryKey(projectId, hostId);
				await queryClient.cancelQueries({ queryKey });
				queryClient.setQueryData<Project>(queryKey, (current) => current && { ...current, workspaceRepos: repos });
				void queryClient.invalidateQueries({ queryKey });
				void onSaved();
			}}
		/>}
		save={save} saveUnchanged onSaveState={onSaveState}
		modelHostId={hostId}
		promptGuidance={settings?.promptGuidanceDefaults ? { scope: "project", inherited: resolvePromptGuidance(settings.promptGuidanceDefaults, settings.promptGuidance) } : undefined}
		generalAgentPresets={settings?.generalAgents !== undefined ? { scope: "project", inherited: settings.generalAgents } : undefined}
		memoryActions={hostId && project.config?.memoryDirectory && project.config.memoryDirectory !== settings?.memoryDirectory ? <MemoryManagerButton hostId={hostId} projectId={projectId} disabled={!hostConnected} /> : undefined}
		generalExtra={workspace && importableProject(workspace) ? <SettingsSection title="Earlier chats" grouped>
			<SettingsRow label="Chats from this folder" description="Continue chats you had here with Claude Code, Codex, and other agents.">
				<Button type="button" variant="quiet" size="sm" onClick={() => openProjectImport(projectId)}>Import chats…</Button>
			</SettingsRow>
		</SettingsSection> : undefined}
		renderAgent={(props) => <LocalAgentPicker {...props} hostId={hostId} agentsQuery={agentsQuery} />} />;
}

export function LocalAgentPicker({ role, draft, value, invalid, onChange, hostId, agentsQuery }: ProjectAgentPickerProps & { hostId?: string; agentsQuery: ReturnType<typeof useAgentReadinessQuery> }) {
	useEnsureAgentReadiness({ agentIds: [draft.workerAgent, draft.orchestratorAgent, draft.reviewerHarness], enabled: role === "worker" && Boolean(draft.workerAgent || draft.orchestratorAgent || draft.reviewerHarness), hostId, purpose: hostId ? "launch" : "display" });
	const disabled = agentsQuery.isFetching && agentsQuery.data === undefined;
	const agents = hostId ? agentsQuery.data?.agents.filter(isLaunchableAgent) : agentsQuery.data?.agents;
	return role === "reviewer"
		? <ReviewerSelect value={value} model={draft.reviewerModel} mode={draft.reviewerMode} hostId={hostId} harnessOnly defaultHarness={WORKER_DEFAULT_REVIEWERS[draft.workerAgent] ?? "claude-code"} triggerClassName="w-full" onChange={onChange} ariaLabel="Reviewer agent" agents={agents} disabled={disabled} />
		: <RequiredAgentField id={`${role}Agent`} variant="settings-control" value={value} placeholder={role === "worker" ? "Select worker agent" : "Select orchestrator agent"} label={role === "worker" ? "Worker agent" : "Orchestrator agent"} agents={agents} hostId={hostId} disabled={disabled} invalid={invalid} onChange={onChange} />;
}

function repositoryHref(repository: string): string | undefined {
	if (/^https?:\/\//i.test(repository)) return repository;
	if (repository.startsWith("git@")) {
		const [host, path] = repository.slice(4).split(":", 2);
		return `https://${host}/${path.replace(/\.git$/, "")}`;
	}
	if (repository.startsWith("ssh://")) {
		try {
			const parsed = new URL(repository);
			return `https://${parsed.hostname}${parsed.pathname.replace(/\.git$/, "")}`;
		} catch {
			return undefined;
		}
	}
	return undefined;
}

function scratchSupportedConfig(config: ProjectConfig): ProjectConfig {
	const {
		defaultBranch: _defaultBranch,
		reviewers: _reviewers,
		autoReview: _legacyAutoReview,
		workersRequestReview: _workersRequestReview,
		trackerIntake: _trackerIntake,
		...supported
	} = config as ProjectConfig;
	return supported;
}

function blankToUndefined<T extends object>(obj: T): T | undefined {
	return Object.values(obj).some((v) => v !== undefined) ? obj : undefined;
}

function buildRoleAgentConfig(
	existing: components["schemas"]["AgentConfig"] | undefined,
	model: string,
	mode: string,
	effort: string,
	permissions: string,
): components["schemas"]["AgentConfig"] | undefined {
	const next = { ...existing };
	if (model) next.model = model;
	else delete next.model;
	if (mode) next.mode = mode;
	else delete next.mode;
	if (effort) next.effort = effort;
	else delete next.effort;
	if (permissions) next.permissions = permissions as components["schemas"]["AgentConfig"]["permissions"];
	else delete next.permissions;
	return Object.keys(next).length > 0 ? next : undefined;
}
