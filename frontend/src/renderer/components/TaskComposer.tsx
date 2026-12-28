import { effectiveWorkflow } from "../../../../packages/product-ui/src/workflow-default";
import { WORKER_DEFAULT_REVIEWERS } from "../lib/reviewer-harnesses";
import { TaskWorkflowFields, type WorkflowValidityChange } from "./TaskWorkflowFields";
import { useTaskTypes, workflowFields, workflowSupported, workflowValid, type WorkflowDraft, type WorkflowLaunchFields } from "../hooks/useTaskTypes";
import { QueueRole } from "../../thin-client/renderer/WorkItemSettingsFields";
import { MemoryOptIn } from "./MemoryOptIn";
import { TaskAutoMergeField } from "./TaskAutoMerge";
import { TaskGroupPicker, refreshGroupSelection, type GroupLaunch, type GroupRef, type RelatedTask } from "./TaskGroups";
import { TaskCostLimitField } from "./TaskCostLimit";
import { apiErrorException } from "../lib/api-error-exception";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
	TaskComposerView,
	type TaskComposerAgentControl,
	type TaskComposerEffortControl,
	type TaskComposerModelControl,
	type TaskComposerModelCatalog,
} from "@aoagents/product-ui";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useSessionDefaults } from "../../thin-client/renderer/session-preferences";
import { RequiredAgentField } from "./CreateProjectAgentSheet";
import type { ApprovalMode, ChatModel, TurnSettings } from "../types/conversation";
import { AGENT_OPTIONS, agentLabel } from "../lib/agent-options";
import type { components } from "../../api/schema";
import { apiClient, apiErrorCode, apiErrorMessage } from "../lib/api-client";
import { clientForHost, connectionRevisionForHost } from "../lib/host-clients";
import { agentAccountProviderFor, type AgentAccountProvider } from "../hooks/useAgentAccounts";
import { useConnectedHosts } from "../hooks/useHostConnection";
import { useResetStaleProjectTuning } from "../hooks/useResetStaleProjectTuning";
import {
	cacheAgentReadiness,
	ensureAgentReadiness,
	useAgentReadinessQuery,
} from "../hooks/useAgentReadinessQuery";
import { type FileAttachmentPayload, useFileAttachments } from "../hooks/useFileAttachments";
import { useChatPermissionModesQuery } from "../hooks/useChatPermissionModes";
import { useSettings } from "../hooks/useSettings";
import { useOfferedModels } from "../hooks/useOfferedModels";
import { isConcreteModelID, isModelSelectable, modelChoiceLabel, splitClaudeModels } from "../lib/agent-model-choices";
import { fallbackEffort } from "../lib/effort";
import {
	buildRankedAgentOptions,
	DEFAULT_AGENT_PRIORITY_RANK,
	isLaunchableAgent,
	isReadyAgent,
	preferredAgentList,
	unknownAgentReadiness,
	type AgentInfo,
} from "../lib/agent-select-options";
import {
	agentModelsQueryKey,
	agentModelsQueryOptions,
	modelCatalogAuthIssue,
	refreshAgentModels,
	revalidateAgentModels,
} from "../hooks/useAgentModelsQuery";
import { useModelCatalogAuthRecovery } from "../hooks/useModelCatalogAuthRecovery";
import { sessionNameFromBrief } from "../lib/report-problem";
import { useUiStore } from "../stores/ui-store";
import { ModelCatalogNotice } from "./ModelCatalogNotice";
import { STANDALONE_WORKSPACE_ID } from "../types/workspace";
import { type EffortAvailability } from "./settings/EffortPicker";
import { COMPOSER_MENU_WIDTH, TaskEffortPicker, TaskModelPicker } from "./TaskModelControls";
import { useModelTuning } from "./settings/ModelTuningControls";
import { SessionApprovalPicker, SessionInterfacePicker } from "../../thin-client/renderer/SessionInterfacePicker";

type AgentDraft = { model: string; mode: string; effort?: string };

type Project = components["schemas"]["Project"];
type DelegateAgent = components["schemas"]["DelegateTaskRequest"]["agent"];

type CreateTaskInput = WorkflowLaunchFields & {
 useMemories?: boolean;
	taskGroup?: GroupLaunch;
	maxCostUsd?: number;
 autoMerge?: boolean;
	clientRequestId?: string;
	projectId: string;
	brief: string;
	branch?: string;
	agent?: DelegateAgent;
	model?: string;
	effort?: string;
	mode?: "chat" | "tui";
	approvalMode?: ApprovalMode;
	accountId?: string;
	attachments?: FileAttachmentPayload[];
	taskPreparation?: string;
};

const CHAT_PREFLIGHT_CODES = new Set([
	"SESSION_MODE_UNSUPPORTED",
	"CHAT_DRIVER_UNAVAILABLE",
	"CHAT_DRIVER_INCOMPATIBLE",
	"CHAT_AUTH_REQUIRED",
]);

const READINESS_RECONCILE_CODES = new Set(["AGENT_BINARY_NOT_FOUND", "AGENT_AUTH_REQUIRED", "CHAT_AUTH_REQUIRED"]);

function cancelTaskPreparation(token: string, hostId?: string): void {
	if (!token) return;
	try {
		void (hostId ? clientForHost(hostId) : apiClient).DELETE("/api/v1/task-preparations/{token}", {
			params: { path: { token } },
		}).catch(() => { /* The host reclaims abandoned preparations after their TTL. */ });
	} catch {
		// A disconnected host will reclaim this preparation on its own TTL.
	}
}

class TaskCreateError extends Error {
	constructor(
		message: string,
		readonly code?: string,
		readonly details?: components["schemas"]["APIError"]["details"],
		/** HTTP status returned by the daemon. */
		readonly status?: number,
	) {
		super(message);
		this.name = "TaskCreateError";
	}
}

type FallbackAction = "tui" | "bypass-permissions";

function hasErrorDetail(details: components["schemas"]["APIError"]["details"] | undefined, key: string, value: string) {
	const values = details?.[key];
	return Array.isArray(values) && values.includes(value);
}

export type TaskComposerProps = {
	projectId?: string;
	hostId?: string;
	onCreated: (sessionId: string) => void;
	onDirtyChange?: (dirty: boolean) => void;
	onSubmittingChange?: (submitting: boolean) => void;
	autoFocusTitle?: boolean;
	createLabel?: string;
};

export type TaskLaunchOptions = {
	interfaceMode?: "chat" | "tui";
	approvalMode?: ApprovalMode;
	/** Idempotency key; a retry with the same key cannot create a second session. */
	clientRequestId?: string;
	/** Send exactly this request instead of the current picks, e.g. a retry of a send whose response was lost. */
	replay?: LaunchReplay;
	/** An earlier POST may already have created a task with this exact selection. */
	retryPending?: boolean;
	/** Files to upload with the task, in place of the ones this hook holds. */
	attachments?: FileAttachmentPayload[];
};

/** The agent, model and permission parts of a create request, saved so a retry can repeat them exactly. */
export type LaunchReplay = WorkflowLaunchFields & {
 useMemories?: boolean;
	taskGroup?: GroupLaunch;
	maxCostUsd?: number;
 autoMerge?: boolean;
	agent?: string;
	model?: string;
	effort?: string;
	approvalMode?: ApprovalMode;
	mode?: "chat" | "tui";
	accountId?: string;
};

/**
 * The New Task launch logic: which project, agent, model, and effort a task runs
 * with, and the create call for remote and standalone targets.
 * The new chat page and TaskComposer render it.
 */
export function useTaskLaunch({ projectId, hostId, taskParentId, taskAgentName, related, initialWorkflow }: {
	initialWorkflow?: WorkflowDraft;
	related?: RelatedTask;
	taskParentId?: string;
	taskAgentName?: string;
	projectId?: string;
	hostId?: string;
}) {
	const queryClient = useQueryClient();
	const remoteConnections = useConnectedHosts();
	const hostConnected = !hostId || remoteConnections.includes(hostId);
	const [previewValid, setPreviewValid] = useState(!effectiveWorkflow(initialWorkflow ?? {}));
	const [readerKey, setReaderKey] = useState<string>();
	const validatePanel = useCallback<WorkflowValidityChange>((valid, _panel, _active, key) => {
		setPreviewValid(valid);
		setReaderKey(key);
	}, []);
	const [workflow, setWorkflow] = useState<WorkflowDraft>(initialWorkflow ?? {});
 const types = useTaskTypes(hostId, hostConnected && !taskParentId, projectId===STANDALONE_WORKSPACE_ID?undefined:projectId);
 const type = workflow.taskType ?? "implementation";
 const eligibility = types.data?.find(option=>option.type===type)?.eligibility;
 const [reviewerValid,setReviewerValid] = useState(true);
 const [autoMerge, setAutoMerge] = useState(false);
 const [useMemories,setUseMemories] = useState(true);
	const [maxCostUsd, setMaxCostUsd] = useState<number | null>(null);
	const [costValid, setCostValid] = useState(true);
	const [editingGroup, setEditingGroup] = useState(false);
	const groupScope = JSON.stringify([hostId, projectId, taskParentId, related?.draftId]);
	const [choice, setChoice] = useState<{ scope: string; group: GroupRef }>();
	const [review, setReview] = useState<{ scope: string; source: RelatedTask | null; pending: boolean }>();
	const refreshed = review?.scope === groupScope ? review : undefined;
	const routeSource = related && related.hostId === hostId && related.projectId === projectId ? related : undefined;
	const missingSource = refreshed?.pending && refreshed.source === null;
	const source = refreshed && !missingSource ? refreshed.source : routeSource;
	const group = choice?.scope === groupScope ? choice.group : source?.group;
	const includeTask = source && !source.group ? source.sourceId : undefined;
	const taskGroup: GroupLaunch | undefined = group?.id ? {
		group,
		...(includeTask ? { includeTaskId: includeTask, includeTaskRevision: source?.sourceRevision } : {}),
	} : undefined;
	useEffect(() => {
		setChoice(undefined);
		setReview(undefined);
		setEditingGroup(false);
	}, [groupScope]);
	useEffect(() => {
		setMaxCostUsd(null);
 setUseMemories(true);
		setAutoMerge(false);
 setWorkflow(initialWorkflow ?? {});
		setCostValid(true);
	}, [projectId, hostId, taskParentId]);
	const [model, setModel] = useState("");
	const [mode, setMode] = useState("");
	const [effort, setEffort] = useState("");
	const [agent, setAgent] = useState("");
	const [agentTouched, setAgentTouched] = useState(false);
	const [modelTouched, setModelTouched] = useState(false);
	const [effortTouched, setEffortTouched] = useState(false);
	// Only a permission the user picks is sent; otherwise the project's own applies.
	const [approvalMode, setApprovalMode] = useState<ApprovalMode>();
	const [interfaceOverride, setInterfaceOverride] = useState<"chat" | "tui">();
	const [isSubmitting, setIsSubmitting] = useState(false);
	const [error, setError] = useState<string | undefined>();
	const [status, setStatus] = useState<string | undefined>();
	const [errorAction, setErrorAction] = useState<"install-agent" | "choose-branch" | undefined>();
	const [branchOverride, setBranchOverride] = useState("");
	const [accountPicks, setAccountPicks] = useState<Partial<Record<AgentAccountProvider, string>>>({});
	useEffect(() => setAccountPicks({}), [hostId]);
	const [branchDraft, setBranchDraft] = useState("");
	useEffect(() => {
		setInterfaceOverride(undefined);
		setBranchOverride("");
		setBranchDraft("");
		setErrorAction(undefined);
		setStatus(undefined);
	}, [projectId, hostId]);
	const [fallbackAction, setFallbackAction] = useState<FallbackAction>();
	const taskPreparationRef = useRef("");
	// The preparation a send in flight will claim. Leaving the page or project does not
	// cancel it; the send does, once answered.
	const launchingPreparationRef = useRef("");
	// The prepared worktree's session id. It becomes the task's session id on send,
	// so files uploaded into it before then are already where the agent reads them.
	const [preparedSessionId, setPreparedSessionId] = useState("");
	const requestRef = useRef<{ payload: string; id: string } | undefined>(undefined);
	const {
		attachments,
		preparing: preparingFiles,
		error: attachmentError,
		addFiles,
		remove: removeAttachment,
		clear: clearAttachments,
		toSettledPayload,
	} = useFileAttachments();
	const isStandalone = projectId === STANDALONE_WORKSPACE_ID;
	const panelValid = previewValid && (!effectiveWorkflow(workflow) || isStandalone || (types.canDelegateWorkflow && !!readerKey));
	const sessionDefaults = useSessionDefaults(isStandalone ? hostId : undefined);
	// Choices belong to this draft only; new tasks always start from configured defaults.
	const agentDrafts = useMemo<Record<string, AgentDraft>>(() => ({}), [hostId, projectId, taskParentId]);
	useEffect(() => {
		setAgent("");
		setAgentTouched(false);
		setModel("");
		setMode("");
		setModelTouched(false);
		setEffort("");
		setEffortTouched(false);
		setApprovalMode(undefined);
	}, [hostId, projectId, taskParentId]);
	const delegateConnection = hostId && types.canDelegateWorkflow ? connectionRevisionForHost(hostId) : undefined;
	const createDaemonTask = useCallback(
		async (input: CreateTaskInput): Promise<string> => {
			try {
				// File preparation and a model refresh can both outlive the checked connection.
				if (input.workflowRef && (!types.canDelegateWorkflow || (hostId && delegateConnection !== connectionRevisionForHost(hostId)))) {
					throw new TaskCreateError("Update AO on the host and reconnect to verify workflow readers.", "WORKFLOW_CHECK_UNAVAILABLE");
				}
				const { data, error, response } = await (hostId ? clientForHost(hostId) : apiClient).POST("/api/v1/orchestrators/delegate", {
					headers: input.attachments?.length ? { "X-AO-Attachment-Upload": "1" } : undefined,
					body: {
						clientRequestId: input.clientRequestId,
 ...workflowFields(input),
						useMemories: input.useMemories ?? false,
 autoMerge: input.autoMerge ?? false,
						...(input.maxCostUsd !== undefined ? { maxCostUsd: input.maxCostUsd } : {}),
						...(input.taskGroup ? { taskGroup: input.taskGroup } : {}),
						projectId: input.projectId,
						brief: input.brief,
						...(input.branch ? { branch: input.branch } : {}),
						agent: input.agent,
						...(input.model ? { model: input.model } : {}),
						...(input.effort !== undefined ? { effort: input.effort } : {}),
						...(input.mode ? { mode: input.mode } : {}),
						...(input.approvalMode ? { approvalMode: input.approvalMode } : {}),
						...(input.accountId ? { accountId: input.accountId } : {}),
						...(input.attachments && input.attachments.length > 0 ? { attachments: input.attachments } : {}),
						...(input.taskPreparation ? { taskPreparation: input.taskPreparation } : {}),
					},
				});
				if (error) {
					throw new TaskCreateError(
						apiErrorMessage(error, "Unable to start task"),
						apiErrorCode(error),
						error.details,
						response?.status,
					);
				}
				if (!data?.workerId) throw new Error("Task creation returned no session");
				return data.workerId;
			} catch (err) {
				if (
					err instanceof TaskCreateError &&
					err.code &&
					READINESS_RECONCILE_CODES.has(err.code) &&
					input.agent
				) {
					try {
						cacheAgentReadiness(queryClient, await ensureAgentReadiness([input.agent], "launch", hostId), hostId);
					} catch {
						// Preserve the launch error when opportunistic reconciliation fails.
					}
				}
				throw err instanceof Error ? err : new Error("Unable to start task");
			}
		},
		[hostId, queryClient, types.canDelegateWorkflow, delegateConnection],
	);

	const createStandaloneTask = useCallback(
		async (input: CreateTaskInput): Promise<string> => {
			try {
			const displayName = taskParentId ? taskAgentName?.trim() ?? "" : sessionNameFromBrief(input.brief) || input.agent || "Standalone agent";
			const { data, error } = await (hostId ? clientForHost(hostId) : apiClient).POST("/api/v1/sessions", {
				headers: input.attachments?.length ? { "X-AO-Attachment-Upload": "1" } : undefined,
				body: {
					clientRequestId: input.clientRequestId,
 ...workflowFields(input),
					useMemories: input.useMemories ?? false,
 autoMerge: input.autoMerge ?? false,
					...(input.maxCostUsd !== undefined ? { maxCostUsd: input.maxCostUsd } : {}),
					...(taskParentId ? { taskParentId, displayNameExplicit: true } : {}),
					kind: "worker",
					harness: input.agent as components["schemas"]["SpawnSessionRequest"]["harness"],
					prompt: input.brief,
					displayName,
					model: input.model,
					...(taskParentId && input.effort !== undefined ? { effort: input.effort, effortOverride: true } : input.effort ? { effort: input.effort } : {}),
					...(input.mode ? { mode: input.mode } : {}),
					...(input.approvalMode ? { approvalMode: input.approvalMode } : {}),
					...(input.accountId ? { accountId: input.accountId } : {}),
					...(input.attachments && input.attachments.length > 0 ? { attachments: input.attachments } : {}),
				},
			});
			if (error) {
				throw new TaskCreateError(apiErrorMessage(error, "Unable to start task"), apiErrorCode(error), error.details);
			}
			if (!data?.session.id) throw new Error("Task creation returned no session");
			return data.session.id;
			} catch (err) {
				throw err instanceof Error ? err : new Error("Unable to start task");
			}
		},
		[hostId, taskParentId, taskAgentName],
	);

	const createTask = useCallback(
		(input: CreateTaskInput): Promise<string> =>
			isStandalone || taskParentId ? createStandaloneTask(input) : createDaemonTask(input),
		[isStandalone, taskParentId, createStandaloneTask, createDaemonTask],
	);

	const projectQuery = useQuery({
		queryKey: hostId ? ["project", hostId, projectId] : ["project", projectId],
		enabled: Boolean(projectId) && !isStandalone,
		queryFn: async () => {
			const { data, error: apiError } = await (hostId ? clientForHost(hostId) : apiClient).GET("/api/v1/projects/{id}", {
				params: { path: { id: projectId ?? "" } },
			});
			if (apiError) throw apiErrorException(apiError);
			if (data?.status !== "ok") throw new Error("Project config is unavailable.");
			return data.project as Project;
		},
	});
	useEffect(() => {
		const id = projectQuery.data?.id;
		if (!id || taskParentId) return;
		let client;
		try {
			client = hostId ? clientForHost(hostId) : apiClient;
		} catch {
			return;
		}
		let disposed = false;
		taskPreparationRef.current = "";
		setPreparedSessionId("");
		void client.POST("/api/v1/projects/{id}/tasks/prepare", {
			params: { path: { id } },
		}).then(
			({ data }) => {
				const token = data?.taskPreparation ?? "";
				if (!token) return;
				if (disposed) {
					cancelTaskPreparation(token, hostId);
					return;
				}
				taskPreparationRef.current = token;
				setPreparedSessionId(token);
			},
			() => undefined,
		);
		return () => {
			disposed = true;
			const token = taskPreparationRef.current;
			taskPreparationRef.current = "";
			setPreparedSessionId("");
			if (token !== launchingPreparationRef.current) cancelTaskPreparation(token, hostId);
		};
	}, [hostId, projectQuery.data?.id, taskParentId]);
	const agentsQuery = useAgentReadinessQuery(true, hostId);
	const { settings, error: settingsError } = useSettings(hostId);
	const projectConfig = projectQuery.data?.config as
		| {
				worker?: { agent?: string; agentConfig?: { model?: string; mode?: string; effort?: string; permissions?: string } };
				agentConfig?: { model?: string; mode?: string; effort?: string; permissions?: string };
		  }
		| undefined;
	const projectWorkerAgent = projectConfig?.worker?.agent ?? "";
	const globalDefaultAgent = projectQuery.data?.agent ?? "";
	const configuredProjectAgent = projectWorkerAgent || globalDefaultAgent;
	const agentCatalog = agentsQuery.data;
	const readyFallbackAgent = agentCatalog && (isStandalone || projectQuery.data)
		? preferredAgentList(agentCatalog.agents.filter(isReadyAgent))[0] ?? "" : "";
	const defaultWorkerAgent = isStandalone
		? sessionDefaults?.harness || readyFallbackAgent
		: configuredProjectAgent || readyFallbackAgent;
	const availableAgents = agentCatalog?.agents;
	const selectedAgent = agent || defaultWorkerAgent;
 const memoryDirectory = projectQuery.data?.config?.memoryDirectory || settings?.memoryDirectory;
 const memoriesAvailable = Boolean(memoryDirectory) && selectedAgent !== "claude-code";
 const defaultReviewer = projectQuery.data?.config?.reviewers?.[0] ?? {
  harness: WORKER_DEFAULT_REVIEWERS[selectedAgent as keyof typeof WORKER_DEFAULT_REVIEWERS] ?? "claude-code",
 };
 const requestedReviewer = workflow.review?.reviewer ?? defaultReviewer;
 const requestedWorkflow: WorkflowLaunchFields = type === "pr_review" ? {
  ...workflow,
  review: {pr:"", publish:true, autoArchiveOnMerge:true, ...workflow.review, reviewer:requestedReviewer},
 } : { ...workflow, workflowRef: taskParentId ? undefined : effectiveWorkflow(workflow) || undefined, workflowReaderKey: readerKey };

	const accountProvider = agentAccountProviderFor(selectedAgent);
	const accountId = accountProvider ? accountPicks[accountProvider] : undefined;
	const defaultWorkerModel =
		projectConfig?.worker?.agentConfig?.model ?? projectConfig?.agentConfig?.model ?? "";
	const defaultWorkerMode = projectConfig?.worker?.agentConfig?.mode ?? projectConfig?.agentConfig?.mode ?? "";
	const defaultWorkerEffort =
		projectConfig?.worker?.agentConfig?.effort ?? projectConfig?.agentConfig?.effort ?? "";
	const projectModelForSelectedAgent = selectedAgent === configuredProjectAgent
		? defaultWorkerModel
		: "";
	const projectModeForSelectedAgent = selectedAgent === configuredProjectAgent
		? defaultWorkerMode
		: "";
	const draftOrSessionConfig = agentDrafts[selectedAgent] ?? (sessionDefaults?.harness === selectedAgent
		? { model: sessionDefaults.model, mode: sessionDefaults.mode, effort: sessionDefaults.effort }
		: undefined);
	const draftOrSessionModel = draftOrSessionConfig?.model ?? "";
	const draftOrSessionMode = draftOrSessionConfig?.mode ?? "";
	// Shares the picker's query key, so this is the same fetch, not a second one.
	const localModelCatalogQuery = useQuery({
		...agentModelsQueryOptions(selectedAgent, hostId),
		enabled: selectedAgent !== "",
	});
	const localCatalog = localModelCatalogQuery.data;
	const revalidationQuery = useQuery({
		queryKey: [
			"agent-model-revalidation",
			hostId ?? "",
			selectedAgent,
			localCatalog?.validatedAt ?? "",
		],
		queryFn: () => revalidateAgentModels(selectedAgent, hostId),
		enabled: selectedAgent !== "" && localCatalog?.refreshRecommended === true,
		staleTime: Number.POSITIVE_INFINITY,
		retry: false,
	});
	useEffect(() => {
		if (revalidationQuery.data) {
			queryClient.setQueryData(
				agentModelsQueryKey(selectedAgent, hostId),
				revalidationQuery.data,
			);
		}
	}, [hostId, queryClient, revalidationQuery.data, selectedAgent]);
	const revalidationWarning = revalidationQuery.isError
		? revalidationQuery.error instanceof Error
			? revalidationQuery.error.message
			: "Could not validate cached models."
		: undefined;
	const modelWarningText =
		revalidationWarning ??
		localCatalog?.warning ??
		(localModelCatalogQuery.isError
			? localModelCatalogQuery.error instanceof Error
				? localModelCatalogQuery.error.message
				: "Could not load models."
			: undefined);
	const modelAuthIssue = revalidationWarning === undefined ? modelCatalogAuthIssue(localCatalog) : undefined;
	useModelCatalogAuthRecovery(selectedAgent, hostId, modelAuthIssue);
	const { models: localOfferedModels } = useOfferedModels(selectedAgent, localCatalog?.models, {
		hostId,
		keep: [model, mode, projectModelForSelectedAgent, projectModeForSelectedAgent],
	});
	const offeredModels = localOfferedModels;
	const localModelCatalog: TaskComposerModelCatalog | undefined = localCatalog
		? {
				allowCustom: localCatalog.allowCustom,
				customModelEntry: localCatalog.customModelEntry,
				models: offeredModels,
				refreshError: localCatalog.refreshError,
				refreshState: localCatalog.refreshState,
				retryAt: localCatalog.retryAt,
				selectionMode: localCatalog.selectionMode,
			}
		: undefined;
	const modelCatalog: TaskComposerModelCatalog | undefined = localModelCatalog;
	// An unmarked first row is not evidence of what the provider will run.
	const catalogModels = offeredModels.filter((item) => isConcreteModelID(item.id));
	// Automatic choices never land on a model the picker shows as unavailable.
	const selectableModels = catalogModels.filter(isModelSelectable);
	const catalogDefaultOption =
		selectableModels.find((item) => item.isDefault)?.id ?? "";
	const catalogUsesModes = modelCatalog?.selectionMode === "mode";
	const claudeFallbackOption =
		selectedAgent === "claude-code" && !catalogUsesModes
			? (splitClaudeModels(selectableModels).current.find((item) => /opus/i.test(modelChoiceLabel(item))))?.id ?? ""
			: "";
	const draftOrSessionModelIsValid =
		isConcreteModelID(draftOrSessionModel) &&
		!catalogModels.some((item) => item.id === draftOrSessionModel && !isModelSelectable(item)) &&
		Boolean(
			modelCatalog &&
				(modelCatalog.allowCustom || catalogModels.some((item) => item.id === draftOrSessionModel)),
		);
	const projectModelIsValid = isConcreteModelID(projectModelForSelectedAgent);
	const draftOrSessionModeIsValid =
		isConcreteModelID(draftOrSessionMode) && catalogModels.some((item) => item.id === draftOrSessionMode);
	const catalogPick = catalogDefaultOption || selectableModels[0]?.id || "";
	// Current draft choices and configured defaults precede the agent catalog default.
	const defaultModelForSelectedAgent =
		(draftOrSessionModelIsValid ? draftOrSessionModel : "") ||
		(projectModelIsValid ? projectModelForSelectedAgent : "") ||
		(catalogUsesModes ? "" : catalogDefaultOption) ||
		claudeFallbackOption ||
		(catalogUsesModes ? "" : catalogPick);
	const defaultModeForSelectedAgent =
		(draftOrSessionModeIsValid ? draftOrSessionMode : "") ||
		(isConcreteModelID(projectModeForSelectedAgent) ? projectModeForSelectedAgent : "") ||
		(catalogUsesModes ? catalogPick : "");
	const selectedModel = model || (modelTouched ? (catalogUsesModes ? "" : catalogPick) : defaultModelForSelectedAgent);
	const selectedMode = mode || (modelTouched ? (catalogUsesModes ? catalogPick : "") : defaultModeForSelectedAgent);
	const selectedModelOrMode = (selectedModel || selectedMode).trim();
	const projectModelOrMode = projectModelForSelectedAgent || projectModeForSelectedAgent;
	const requestedModel = isStandalone
		// Standalone sessions have no project config to inherit. If the UI shows a
		// concrete catalog default, send it explicitly; otherwise the native agent
		// may launch with a different harness-owned default than the one displayed.
		? (isConcreteModelID(selectedModelOrMode) ? selectedModelOrMode : undefined)
		: selectedModelOrMode && selectedModelOrMode !== projectModelOrMode && (
				selectedModelOrMode !== catalogDefaultOption || isConcreteModelID(projectModelOrMode) ||
				(!catalogUsesModes && !projectModelOrMode)
			) ? selectedModelOrMode : undefined;
	const draftOrSessionEffortIsExplicit = Boolean(
		draftOrSessionConfig &&
			Object.prototype.hasOwnProperty.call(draftOrSessionConfig, "effort"),
	);
	const projectEffortForSelectedAgent = selectedAgent === configuredProjectAgent ? defaultWorkerEffort : "";
	const effortWithSelectedModel = projectEffortForSelectedAgent;
	const defaultEffortForSelectedAgent = draftOrSessionEffortIsExplicit
		? (draftOrSessionConfig?.effort ?? "")
		: effortWithSelectedModel;
	// Draft and standalone defaults must be sent explicitly; project defaults are inherited.
	const effortFromPreference = draftOrSessionEffortIsExplicit;
	const { selected: effortModel } = useModelTuning({
		models: catalogModels,
		model: selectedModel,
		effort,
		onEffortChange: setEffort,
		onEffortReset: setEffort,
	});
	const effortOptions = effortModel?.efforts?.filter((option) => option && option.toLowerCase() !== "default") ?? [];
	const inheritedEffort = selectedAgent === configuredProjectAgent ? defaultWorkerEffort : "";
	const implicitEffort = inheritedEffort || effortModel?.defaultEffort || "";
	const selectedAgentLabel = availableAgents?.find((item) => item.id === selectedAgent)?.label || selectedAgent;
	useResetStaleProjectTuning({
		projectId: isStandalone ? undefined : projectQuery.data?.id,
		hostId,
		agent: selectedAgent,
		agentLabel: selectedAgentLabel,
		projectAgent: configuredProjectAgent,
		config: projectQuery.data?.config,
		catalog: localCatalog,
	});
	const chatHarnesses = settings?.chatHarnesses;
	const preferredInterface = interfaceOverride ?? settings?.defaultSessionMode;
	const chatAvailable = (chatHarnesses ?? []).includes(selectedAgent);
	const requiresTuiFallback =
		selectedAgent !== "" &&
		preferredInterface === "chat" &&
		!(chatHarnesses ?? []).includes(selectedAgent);
	const usesChatPermissions = !requiresTuiFallback && preferredInterface === "chat";
	const permissionDiscovery = useChatPermissionModesQuery(hostId, usesChatPermissions ? selectedAgent : undefined);
	const chatPermissionModes = permissionDiscovery.data?.get(selectedAgent);
	const projectPermissions = projectConfig?.worker?.agentConfig?.permissions ?? projectConfig?.agentConfig?.permissions;
	const sessionApproval = sessionDefaults?.harness === selectedAgent ? sessionDefaults.approvalMode : undefined;
	const wantedApproval = approvalMode ?? sessionApproval ?? (APPROVAL_MODES.includes(projectPermissions as ApprovalMode) ? projectPermissions as ApprovalMode : "auto");
	// An inherited or stale choice cannot invent an ACP mode. Use the agent's
	// normal approval behavior when it has no alternatives, never implicitly bypass.
	// Keep the chosen policy intact so switching back restores it.
	const usesNativePermissions = usesChatPermissions && chatPermissionModes?.length === 1 && chatPermissionModes[0] === "default";
	const effectiveApproval = usesNativePermissions ? "default" : wantedApproval;
	// Preserve omission so the daemon can apply project and harness defaults.
	// Only a default-only catalog needs a correction in the launch payload.
	const launchApproval = usesNativePermissions ? "default" : approvalMode ?? sessionApproval;
	// With no provider default for the reported levels AO picks one, shows it as
	// selected, and sends it, so the picker matches what the task runs with.
	const aoDefaultEffort = requiresTuiFallback ? undefined : fallbackEffort(effortOptions, implicitEffort);
	const effectiveEffort = effort && effort !== "default"
		? effort
		: aoDefaultEffort ?? (isStandalone && effortOptions.includes(implicitEffort) ? implicitEffort : "");
	const requestedEffort = isStandalone
		// Standalone sessions have no project role to inherit from. Send the
		// concrete effort shown by the picker even when the UI is retrying in TUI
		// mode, otherwise the native harness may use a different default.
		? (effectiveEffort || undefined)
		: effortTouched || effortFromPreference
			? !effectiveEffort || effectiveEffort === implicitEffort ? undefined : effectiveEffort
			: aoDefaultEffort;
	const effortAvailability: EffortAvailability = requiresTuiFallback
		? "launch-unavailable"
		: !effortModel || effortModel.efforts === undefined
			? "unknown"
			: effortOptions.length > 0
				? "supported"
				: "unsupported";
	// An omitted agent or failed permission probe must still reach daemon admission
	// and its default-Chat-to-TUI fallback once initial discovery settles.
	const canSubmit =
		!editingGroup && !refreshed?.pending &&
		hostConnected &&
		Boolean(projectId) &&
		(!usesChatPermissions || !permissionDiscovery.isPending) &&
		(!isStandalone || selectedAgent !== "") &&
		selectedAgent !== "" &&
		(!hostId || Boolean(agentCatalog?.agents.some((candidate) => candidate.id === selectedAgent && isLaunchableAgent(candidate)))) &&
		(isStandalone || projectQuery.data !== undefined) &&
		(!hostId || (agentsQuery.isSuccess && settings !== undefined));
	const standaloneAgentError = selectedAgent === ""
		? agentsQuery.error instanceof Error ? agentsQuery.error.message : agentsQuery.isSuccess ? "No agent is ready. Set one up in Settings." : undefined
		: undefined;
	// Scratchpad never reads a project, but its disabled query still sees an entry
	// another view cached under the same key, so that entry's error is not its own.
	const projectError = isStandalone ? undefined : projectQuery.error;
	const remoteLoadError = missingSource ? "The original task no longer exists."
		: refreshed?.pending ? "This group changed. Review your selection."
		: includeTask && !taskGroup ? "Choose a group for the related task."
		: !hostId ? (projectError instanceof Error ? projectError.message : standaloneAgentError) : !hostConnected ? "Host is offline. Check its address and password." :
		[projectError, agentsQuery.error].find((cause): cause is Error => cause instanceof Error)?.message ?? settingsError ??
			(agentsQuery.isSuccess && !agentCatalog?.agents.some(isLaunchableAgent) ? "No agent is ready on this host. Configure one there first." : standaloneAgentError);
	const refreshSelectedModels = useCallback(async () => {

		const refreshed = await refreshAgentModels(selectedAgent, hostId);
		queryClient.setQueryData(agentModelsQueryKey(selectedAgent, hostId), refreshed);
	}, [hostId, queryClient, selectedAgent]);
	const openGlobalSettings = useUiStore((state) => state.openGlobalSettings);
	const startAgentLogin = useCallback(() => {
		openGlobalSettings("harness", {
			focusAgentId: selectedAgent,
			...(hostId ? { hostId } : {}),
			startLogin: true,
			preserveProject: true,
		});
	}, [hostId, openGlobalSettings, selectedAgent]);
	// The agent renews an expired access token at launch when its refresh
	// token remains valid; the daemon permits that launch on every host.
	const loginRenewsItself = modelAuthIssue === "expired";
	const showModelNotice = Boolean(modelAuthIssue) && !loginRenewsItself;
	// Reading the list again can clear a failed or stale read, not a model the
	// account's own list lacks: that one is changed in the picker or settings.
	const modelWarningRetries = true;
	const modelWarning = modelAuthIssue && showModelNotice ? (
		<ModelCatalogNotice
			agentLabel={selectedAgentLabel}
			issue={modelAuthIssue}
			detail={modelWarningText}
			onLogin={startAgentLogin}
			onRetry={refreshSelectedModels}
		/>
	) : modelAuthIssue ? undefined : modelWarningText;
	useEffect(() => {
		if (!agentTouched) setAgent(defaultWorkerAgent);
	}, [agentTouched, defaultWorkerAgent]);
	useEffect(() => {
		if (!modelTouched) {
			setModel(defaultModelForSelectedAgent);
			setMode(defaultModeForSelectedAgent);
		}
	}, [defaultModelForSelectedAgent, defaultModeForSelectedAgent, modelTouched]);
	useEffect(() => {
		if (!effortTouched) setEffort(defaultEffortForSelectedAgent);
	}, [defaultEffortForSelectedAgent, effortTouched]);
	useEffect(() => () => clearAttachments(), [clearAttachments]);

	// Rejects with the create error after recording it (and any fallback) here.
	const launch = async (brief: string, { interfaceMode, approvalMode: requestedApproval, clientRequestId, replay, retryPending, attachments: files }: TaskLaunchOptions = {}): Promise<string> => {
		if (!replay && !panelValid && !taskParentId) throw new Error("Check the workflow preview and GitHub publisher.");
  if (!projectId || !canSubmit || !costValid || isSubmitting) throw new Error(remoteLoadError ?? "Unable to start task");

		setIsSubmitting(true);
		setError(undefined);
		setStatus(undefined);
		setErrorAction(undefined);
		setFallbackAction(undefined);
		const heldPreparation = taskPreparationRef.current;
		launchingPreparationRef.current = heldPreparation;
		let submittedPreparation = heldPreparation;
		try {
			if (selectedAgent) {
				// This check lacks the selected project's cwd and environment, so it
				// is advisory: the project-aware launch path remains authoritative.
				// It refreshes the readiness snapshot in the background rather than
				// holding the launch for a CLI probe that can take seconds.
				void Promise.resolve()
					.then(() => ensureAgentReadiness([selectedAgent], "launch", hostId))
					.then((readiness) => cacheAgentReadiness(queryClient, readiness, hostId))
					.catch(() => {});
			}
			const attachmentPayloads = files ?? await toSettledPayload();
			// One that resolved while the checks above ran is claimed too.
			submittedPreparation = heldPreparation || taskPreparationRef.current;
			launchingPreparationRef.current = submittedPreparation;
			const launchWorkflow = workflowFields(replay ?? requestedWorkflow);
			if (!taskParentId && !isStandalone && launchWorkflow.workflowRef && !launchWorkflow.workflowReaderKey) {
				throw new Error("Check the workflow readers before starting this task.");
			}
   if (!taskParentId && !workflowSupported(launchWorkflow, types.data)) throw new Error("This host does not support the selected workflow revision.");
   if (!taskParentId && launchWorkflow.taskType && (!types.data?.some(option=>option.type===launchWorkflow.taskType) || !workflowValid(launchWorkflow))) throw new Error("Choose a supported task type and enter a target PR for review.");
   if (launchWorkflow.taskType === "pr_review" && !brief.trim()) throw new Error("Enter a review brief.");
   const requestedGroup = replay ? replay.taskGroup : taskGroup;
   if ((includeTask && !requestedGroup) || (requestedGroup && (taskParentId || isStandalone))) {
    throw new TaskCreateError("Choose a group for the related task.","TASK_GROUP_REQUIRED");
   }
   const request: CreateTaskInput = {
    ...(requestedGroup ? {taskGroup:requestedGroup} : {}),
 useMemories: replay ? replay.useMemories ?? false : useMemories && memoriesAvailable,
    ...(taskParentId ? {} : launchWorkflow),
				...(taskParentId ? {} : { autoMerge: launchWorkflow.taskType ? false : replay ? replay.autoMerge ?? false : autoMerge, maxCostUsd: replay ? replay.maxCostUsd : maxCostUsd ?? undefined }),
				projectId,
				brief,
				...(branchOverride && !isStandalone ? { branch: branchOverride } : {}),
				...(replay ? {
					agent: replay.agent as CreateTaskInput["agent"],
					model: replay.model,
					effort: replay.effort,
					mode: replay.mode,
					approvalMode: replay.approvalMode,
					accountId: replay.accountId,
				} : {
					agent: selectedAgent ? (selectedAgent as CreateTaskInput["agent"]) : undefined,
					model: requestedModel,
					// Only explicit Codex picks set this; agent changes reset it, and TUI retries preserve it.
					effort: requestedEffort,
					mode: interfaceMode ?? submitMode,
					approvalMode: requestedApproval ?? launchApproval,
					accountId,
				}),
				attachments: attachmentPayloads.length > 0 ? attachmentPayloads : undefined,
				taskPreparation: submittedPreparation || undefined,
			};
			const { taskPreparation: _, attachments: _attachments, ...requestPayload } = request;
			const payload = JSON.stringify({ ...requestPayload, ...(taskParentId ? {taskParentId, taskAgentName} : {}), attachmentIds: attachments.map((attachment) => attachment.id) });
			if (requestRef.current?.payload !== payload) {
				requestRef.current = { payload, id: globalThis.crypto?.randomUUID?.() ?? `${Date.now()}-${Math.random()}` };
			}
			const createRequest = { ...request, clientRequestId: clientRequestId ?? requestRef.current.id };
			let sessionId: string;
			try {
				sessionId = await createTask(createRequest);
			} catch (err) {
				// A model list that went stale cannot vouch for the effort. Refresh it and
				// retry once; the same request id cannot create a second session.
				if (!(err instanceof TaskCreateError) || err.code !== "MODEL_CAPABILITIES_UNAVAILABLE") throw err;
				await refreshSelectedModels().catch(() => undefined);
				try {
					sessionId = await createTask(createRequest);
				} catch (retryErr) {
					if (!(retryErr instanceof TaskCreateError) || retryErr.code !== "MODEL_CAPABILITIES_UNAVAILABLE") throw retryErr;
					throw new TaskCreateError(
						`Couldn't confirm ${selectedAgentLabel}'s models right now. Try again in a moment.`,
						retryErr.code,
						undefined,
						retryErr.status,
					);
				}
			}
			const preparationAfterSubmit = taskPreparationRef.current;
			taskPreparationRef.current = "";
			// DELETE is intentionally idempotent after a successful claim. It also
			// reclaims a preparation that resolved after this submission captured its
			// token, instead of leaving that unused worktree until TTL expiry.
			cancelTaskPreparation(submittedPreparation, hostId);
			cancelTaskPreparation(preparationAfterSubmit, hostId);
			return sessionId;
		} catch (err) {
			const canBypassApprovals =
				err instanceof TaskCreateError &&
				err.code === "SESSION_MODE_UNSUPPORTED" &&
				hasErrorDetail(err.details, "missingCapabilities", "approvals") &&
				hasErrorDetail(err.details, "allowedApprovalModes", "bypass-permissions");
			setFallbackAction(
				canBypassApprovals
					? "bypass-permissions"
					: (replay?.mode ?? interfaceMode ?? interfaceOverride) !== "tui" &&
							err instanceof TaskCreateError &&
							Boolean(err.code && CHAT_PREFLIGHT_CODES.has(err.code))
						? "tui"
						: undefined,
			);
			// A page that has since left this preparation no longer offers it for a retry.
			if (submittedPreparation && taskPreparationRef.current !== submittedPreparation) cancelTaskPreparation(submittedPreparation, hostId);
			let message = err instanceof Error ? err.message : "Unable to start task";
			if (err instanceof TaskCreateError) {
				const workflowChanged = err.code === "TASK_CHANGED" && (replay ?? requestedWorkflow).workflowRef;
				if (workflowChanged || err.code === "WORKFLOW_PANEL_CHANGED" || err.code === "INVALID_WORKFLOW_PANEL" || err.code === "WORKFLOW_AGENT_UNAVAILABLE") {
					if (workflowChanged) message = "Task settings changed. Review the workflow readers before starting again.";
					void queryClient.invalidateQueries({ queryKey: ["workflow-preview", hostId, projectId] });
				} else if (err.code === "TASK_GROUP_CHANGED" && err.status === 409 && !retryPending && hostId && projectId) {
					// Only a definitive refusal may replace the route snapshot. An
					// uncertain send still owns its original request ID and selection.
					message = "This group changed. Review your selection.";
					const selection = replay ? replay.taskGroup : taskGroup;
					const updated = await refreshGroupSelection(queryClient, { hostId, projectId },
						source && selection?.includeTaskId === source.sourceId ? source : undefined,
					).catch(() => undefined);
					if (updated !== undefined && selection) {
						if (updated === null) message = "The original task no longer exists.";
						setReview({ scope: groupScope, pending: true, source: updated });
						setChoice({ scope: groupScope, group: updated?.group ?? selection.group });
					}
				} else if (err.code === "UNSUPPORTED_MODEL") {
					if (!modelTouched && catalogDefaultOption) {
						if (catalogUsesModes) setMode(catalogDefaultOption);
						else setModel(catalogDefaultOption);
						setModelTouched(true);
						message = "The saved model is unavailable. The agent default is selected. Review it and start again.";
					} else message = "The selected model is unavailable. Choose another model before starting.";
				} else if (err.code === "UNSUPPORTED_EFFORT") {
					if (!effortTouched) {
						setEffort(effortModel?.defaultEffort ?? "");
						setEffortTouched(true);
						message = "The saved effort is unavailable. The agent default is selected. Review it and start again.";
					} else message = "The selected effort is unavailable. Choose another level before starting.";
				} else if (err.code === "AGENT_BINARY_NOT_FOUND") {
					setErrorAction("install-agent");
					message = "This agent is not installed. Open Agent Harnesses settings to install it, then try again.";
				} else if (err.code === "DEFAULT_BRANCH_UNRESOLVED") {
					message = "Choose a base branch in project settings, then start again.";
				} else if (err.code === "BRANCH_ALREADY_EXISTS") {
					setErrorAction("choose-branch");
					message = err.message;
				} else if (err.code === "BRANCH_CHECKED_OUT_ELSEWHERE") {
					if (!isStandalone) {
						setErrorAction("choose-branch");
						message = "That branch is open in another worktree. Choose a new branch to start this task.";
					} else message = "That branch is open elsewhere. Choose another project or try again later.";
				}
			}
			setError(message);
			throw err instanceof TaskCreateError
				? new TaskCreateError(message, err.code, err.details, err.status)
				: err instanceof Error ? err : new Error(message);
		} finally {
			launchingPreparationRef.current = "";
			setIsSubmitting(false);
		}
	};
	// The interface a plain submit asks for; a TUI-only agent cannot open Chat.
	const submitMode: TaskLaunchOptions["interfaceMode"] = requiresTuiFallback ? "tui" : interfaceOverride;
	const launchFallback = (brief: string, clientRequestId?: string, files?: FileAttachmentPayload[]) =>
		fallbackAction === "bypass-permissions"
			? launch(brief, { interfaceMode: submitMode, approvalMode: "bypass-permissions", clientRequestId, attachments: files })
			: launch(brief, { interfaceMode: "tui", clientRequestId, attachments: files });

	const changeAgent = (value: string) => {
		setError(undefined);
		setStatus(undefined);
		setErrorAction(undefined);
		setBranchOverride("");
		if (selectedAgent) agentDrafts[selectedAgent] = {
			model: selectedModel ? requestedModel ?? "" : "",
			mode: selectedMode ? requestedModel ?? "" : "",
			...(requestedEffort !== undefined ? { effort: requestedEffort } : {}),
		};
		setAgent(value);
		setAgentTouched(true);
		setModel("");
		setMode("");
		setEffort("");
		setModelTouched(false);
		setEffortTouched(false);
	};

	// The agents the new chat page's picker offers, ranked as in New Task. Locally only
	// installed agents whose sign-in is known to be usable: an "Auth unknown" agent may
	// not start, so it stays in Harness settings. A remote host's readiness can be
	// unknown without anything being wrong, so there definite failures alone are left out.
	const agentChoices = useMemo(() => {
		const agents = agentCatalog?.agents;
		const ranked = buildRankedAgentOptions({
			agents,
			priorityRank: DEFAULT_AGENT_PRIORITY_RANK,
			fallbackAgents: AGENT_OPTIONS.map((agent) => unknownAgentReadiness(agent, agentLabel(agent))),
		});
		return (agents ? ranked.filter(hostId ? isLaunchableAgent : startsLocally) : ranked).map(({ id, label }) => ({ id, label }));
	}, [agentCatalog?.agents, hostId]);
	// A pick from the picker's other agents: that agent, with the model and effort chosen
	// alongside it, if any. Its catalog is cached, since the picker lists its models.
	const switchAgent = (harness: string, pick: { model?: string; effort?: string } = {}) => {
		if (harness !== selectedAgent) changeAgent(harness);
		if (pick.model) {
			const catalog = queryClient.getQueryData(agentModelsQueryOptions(harness, hostId).queryKey);
			if (catalog?.selectionMode === "mode") {
				setMode(pick.model);
				setModel("");
			} else {
				setModel(pick.model);
				setMode("");
			}
			setModelTouched(true);
		}
		if (pick.effort) {
			setEffort(pick.effort);
			setEffortTouched(true);
		}
	};

	const shownEffort = effort;
	const showEffort = !requiresTuiFallback && (effortOptions.length > 0 || Boolean(shownEffort && shownEffort !== "default"));
	// The same choices in the chat composer's shape, so the new chat page can use its settings bar.
	const chatModels = useMemo<ChatModel[]>(() => catalogModels.map((item) => ({
		id: item.id,
		displayName: item.id === "auto" ? "Auto" : catalogUsesModes ? modelChoiceLabel(item) : item.label,
		default: Boolean(item.isDefault),
		efforts: item.efforts,
		defaultEffort: item.defaultEffort,
	})), [catalogModels, catalogUsesModes]);
	const turnSettings: TurnSettings = {
		model: (selectedModel || selectedMode) || undefined,
		reasoningEffort: showEffort ? effectiveEffort || undefined : undefined,
		// Display the inherited policy even when the daemon applies it at launch.
		approvalMode: effectiveApproval,
	};
	const chooseTurnSettings = (next: TurnSettings) => {
		if ((next.model ?? "") !== (turnSettings.model ?? "")) {
			if (catalogUsesModes) {
				setMode(next.model ?? "");
				setModel("");
				setEffort("");
			} else {
				setModel(next.model ?? "");
				setMode("");
			}
			setModelTouched(true);
		}
		if ((next.reasoningEffort ?? "") !== (turnSettings.reasoningEffort ?? "")) {
			setEffort(next.reasoningEffort ?? "");
			setEffortTouched(true);
		}
		if (next.approvalMode && next.approvalMode !== turnSettings.approvalMode) setApprovalMode(next.approvalMode);
	};

	return {
		workflowFileIds: attachments.filter(file => file.bytes > 0 && file.data).map(file => file.id),
		preparingFiles,
		workflowControl: taskParentId ? undefined : {value:{...workflow,workflowRef:effectiveWorkflow(workflow)||undefined}, onValidityChange:validatePanel, lead:JSON.stringify([requestedModel,requestedEffort,accountId]), review:{worker:selectedAgent,autoReview:projectQuery.data?.config?.autoReview??false}, hostId, projectId:isStandalone?undefined:projectId, allowReview:!isStandalone, onChange:(value:WorkflowDraft)=>{setWorkflow(value);if(value.taskType!==workflow.taskType)setAutoMerge(false);if(value.workflowRef!==workflow.workflowRef||value.workflowPublisher)setError(undefined);}},
  reviewerControl: type === "pr_review" ? <QueueRole
   compact role="reviewer" label="Requested reviewer" hostId={hostId ?? ""} memoryDirectory={memoryDirectory}
   value={requestedReviewer} onValidityChange={setReviewerValid}
   onChange={update=>setWorkflow(current=>({...current, review:{
    pr:"", publish:true, autoArchiveOnMerge:true, ...current.review,
    reviewer:update(current.review?.reviewer ?? defaultReviewer),
   }}))}
  /> : undefined,
  memories: {value:useMemories && memoriesAvailable,onChange:setUseMemories,directory:memoryDirectory,harness:selectedAgent},
  autoMerge: taskParentId || (type !== "implementation" && !eligibility?.autoMerge) ? undefined : { value: autoMerge, onChange: setAutoMerge },
		groupControl: hostId && projectId && !isStandalone && !taskParentId ? {
			hostId, projectId, value: group, includeTask, onEditing: setEditingGroup,
			needsConfirmation: refreshed?.pending,
			onContinueWithoutSource: missingSource ? () => {
				setReview({ scope: groupScope, source: null, pending: false });
				setError(undefined);
			} : undefined,
			onChange: (group: GroupRef) => {
				if (refreshed) setReview({ ...refreshed, pending: false });
				setChoice({ scope: groupScope, group });
				setError(undefined);
			},
		} : undefined,
		editingGroup,
		costValid,
		costLimit: taskParentId ? undefined : { value: maxCostUsd, onChange: setMaxCostUsd, onValidityChange: setCostValid },
		launch,
		launchFallback,
		// What a plain send would request right now, to save alongside a send.
		launchSnapshot: (): LaunchReplay => ({
   ...(taskGroup ? {taskGroup} : {}),
 ...workflowFields(requestedWorkflow),
 useMemories: useMemories && memoriesAvailable,
 autoMerge: type === "implementation" && autoMerge,
			maxCostUsd: maxCostUsd ?? undefined,
			agent: selectedAgent || undefined,
			model: requestedModel,
			effort: requestedEffort,
			approvalMode: launchApproval,
			mode: submitMode,
			accountId,
		}),
		account: accountProvider ? {
			provider: accountProvider,
			value: accountId,
			choose: (id: string | undefined) => setAccountPicks((picks) => ({ ...picks, [accountProvider]: id })),
		} : undefined,
		// The interface a plain send starts in, including the Settings default.
		effectiveInterface: (submitMode ?? settings?.defaultSessionMode ?? "tui") as "chat" | "tui",
		interfaceControl: {
			value: (submitMode ?? settings?.defaultSessionMode ?? "tui") as "chat" | "tui",
			onChange: setInterfaceOverride,
			chatAvailable,
			disabled: isSubmitting || !hostConnected || !selectedAgent || !settings,
		},
		refreshModels: refreshSelectedModels,
		preparedSessionId,
		submitMode,
		workflowPreviewReady: Boolean(taskParentId) || panelValid,
		// The daemon reconciles an uncertain send against its original request
		// ID and saved selection, even when a fresh preview is unavailable.
		canRetryPending: canSubmit && costValid,
		canSubmit: canSubmit && costValid && (Boolean(taskParentId) || (panelValid && workflowValid(workflow) && workflowSupported(workflow, types.data) && (type === "implementation" || Boolean(types.data?.some(option=>option.type===type))) && (type !== "pr_review" || reviewerValid))),
		isSubmitting,
		isDirty: Boolean(workflow.workflowRef || taskGroup) || editingGroup || (!useMemories && memoriesAvailable) || type !== "implementation" || autoMerge || maxCostUsd !== null || modelTouched || effortTouched || interfaceOverride !== undefined || attachments.length > 0,
		error,
		status,
		errorAction: errorAction === "install-agent" ? {
			label: "Open Agent Harnesses",
			onClick: () => openGlobalSettings("harness", { focusAgentId: selectedAgent, ...(hostId ? { hostId } : {}), preserveProject: true }),
		} : errorAction === "choose-branch" ? {
			label: "Choose new branch",
			input: {
				label: "New branch name",
				value: branchDraft,
				onChange: setBranchDraft,
			},
			onClick: () => {
				if (!branchDraft.trim()) return;
				setBranchOverride(branchDraft.trim());
				setErrorAction(undefined);
				setError(undefined);
				setStatus(`Branch ${branchDraft.trim()} selected for your next task.`);
			},
		} : undefined,
		remoteLoadError,
		modelWarning,
		modelWarningRetries,
		fallbackAction,
		fallbackLabel: fallbackAction === "bypass-permissions"
			? "Start without approvals"
			: "Create as Terminal UI",
		agent: {
			label: "Agent",
			placeholder: "Select agent",
			value: selectedAgent,
			agents: agentCatalog?.agents,
			disabled:
				isSubmitting || (agentsQuery.isFetching && agentCatalog === undefined),
			onChange: changeAgent,
		},
		model: {
			agentId: selectedAgent,
			agentLabel: selectedAgentLabel,
			disabled: isSubmitting,
			value: selectedModel,
			mode: selectedMode,
			catalog: modelCatalog,
			fetching: localModelCatalogQuery.isFetching,
			loading:
				selectedAgent !== "" &&
				(localModelCatalogQuery.isFetching && localModelCatalogQuery.data === undefined),
			onModelChange: (value: string) => {
				setModel(value);
				setMode("");
				setModelTouched(true);

				const nextEfforts = modelCatalog?.models?.find((item) => item.id === value)?.efforts;
				setEffort((current) => (current !== "" && !nextEfforts?.includes(current) ? "" : current));
			},
			onModeChange: (value: string) => {
				setMode(value);
				setModel("");
				setModelTouched(true);
				// A mode replaces the model entirely, so no model vouches for a
				// previously chosen level any more.
				setEffort("");
			},
		},
		effort: {
			disabled: isSubmitting,
			options: effortOptions,
			value: effectiveEffort,
			onChange: (value: string) => {
				setEffort(value);
				setEffortTouched(true);
			},
		},
		attachments: {
			items: attachments.map(({ id, name, dataUrl }) => ({ id, name, previewUrl: dataUrl })),
			preparing: preparingFiles,
		error: attachmentError,
			onAddFiles: (files: File[]) => void addFiles(files),
			onRemove: removeAttachment,
		},
		showEffort,
		chatModels,
		approvalModes: usesChatPermissions ? chatPermissionModes ?? [] : undefined,
		turnSettings,
		chooseTurnSettings,
		agentChoices,
		switchAgent,
		renderAgentControl: (control: TaskComposerAgentControl) => <DesktopAgentControl {...control} hostId={hostId} />,
		renderEffortControl: (control: TaskComposerEffortControl) => <TaskEffortPicker {...control} value={control.value} defaultEffort={inheritedEffort || effortModel?.defaultEffort} availability={effortAvailability} />,
		renderModelControl: (control: TaskComposerModelControl) => <TaskModelPicker {...control}
			hostId={hostId}
			onRefresh={refreshSelectedModels}
			showFollowAgentAction={Boolean(catalogDefaultOption || !isConcreteModelID(projectModelOrMode))} />,
	};
}

export type TaskLaunch = ReturnType<typeof useTaskLaunch>;

/** Installed, with a sign-in that works, is not needed, or has credentials not yet verified. */
function startsLocally(agent: AgentInfo): boolean {
	return agent.installation.state === "installed" && (isReadyAgent(agent) || agent.authentication.state === "configured");
}

// The launch form as a standalone composer. The app starts tasks from the new
// chat page; this view keeps the launch logic exercised in isolation.
export function TaskComposer({
	projectId,
	hostId,
	onCreated,
	onDirtyChange,
	onSubmittingChange,
	autoFocusTitle,
	createLabel,
}: TaskComposerProps) {
	const taskPlaceholder = useMemo(() => {
		const placeholders = ["Go through the backend files and let me know if there is any dead code in there","Set up a GitHub Actions workflow that runs tests on every pull request","Refactor the authentication module to use JWT tokens instead of sessions","Write unit tests for the payment processing service","Find and fix the memory leak in the WebSocket connection handler","Add rate limiting to the public API endpoints","Migrate the database schema to support multi-tenancy","Review the frontend bundle size and suggest optimizations","Document all public API endpoints with OpenAPI annotations","Add error boundaries to the React component tree and improve error messages","Investigate why the nightly build is 40% slower than last week","Replace the deprecated library usages flagged in the latest audit","Implement dark mode support across all UI components","Profile the database queries on the dashboard page and add missing indexes","Set up structured logging with correlation IDs across all services"] as string[];
		return Array.isArray(placeholders)
			? (placeholders[Math.floor(Math.random() * placeholders.length)] ?? "")
			: "";
	}, []);
	const task = useTaskLaunch({ projectId, hostId });
	const workflowInput = useRef<HTMLInputElement>(null);
	const [isPromptDirty, setIsPromptDirty] = useState(false);
	const isDirty = isPromptDirty || task.isDirty;
	const handlePromptChange = useCallback((value: string) => {
		const nextDirty = value.trim() !== "";
		setIsPromptDirty((wasDirty) => (wasDirty === nextDirty ? wasDirty : nextDirty));
	}, []);
	useEffect(() => {
		onDirtyChange?.(isDirty);
	}, [isDirty, onDirtyChange]);
	useEffect(() => () => onDirtyChange?.(false), [onDirtyChange]);
	useEffect(() => {
		onSubmittingChange?.(task.isSubmitting);
	}, [task.isSubmitting, onSubmittingChange]);
	useEffect(() => () => onSubmittingChange?.(false), [onSubmittingChange]);
	// The hook records a failure for display, so a rejected create just stays put.
	const settle = (created: Promise<string>) => void created.then(onCreated, () => undefined);

	return (
		<>
		{task.interfaceControl ? <div className="flex flex-wrap items-center justify-between gap-2 px-3 py-2">
			<SessionInterfacePicker {...task.interfaceControl} />
			<SessionApprovalPicker
				value={task.turnSettings.approvalMode ?? "default"}
				modes={task.approvalModes}
				disabled={task.interfaceControl.disabled || !task.canSubmit}
				onChange={(approvalMode) => task.chooseTurnSettings({ ...task.turnSettings, approvalMode })}
			/>
		</div> : null}
		{task.workflowControl ? <div className="has-[section]:max-h-[45vh] has-[section]:overflow-y-auto px-3 py-2"><TaskWorkflowFields {...task.workflowControl} disabled={task.isSubmitting}
			files={{ promptProvided: isPromptDirty, ids: task.workflowFileIds, pending: task.preparingFiles, attach: () => workflowInput.current?.click() }} />
			{task.workflowControl.value.workflowRef && <input ref={workflowInput} hidden type="file" multiple onChange={e => {
				task.attachments.onAddFiles(Array.from(e.currentTarget.files ?? []));
				e.currentTarget.value = "";
			}} />}{task.reviewerControl}</div> : null}
		{task.memories ? <div className="px-3 py-2"><MemoryOptIn {...task.memories} /></div> : null}
		{task.autoMerge ? <div className="px-3 py-2"><TaskAutoMergeField {...task.autoMerge} compact /></div> : null}
		{task.groupControl ? <div className="px-3 py-2"><TaskGroupPicker {...task.groupControl} disabled={task.isSubmitting} /></div> : null}
		{task.costLimit ? <div className="px-3 py-2"><TaskCostLimitField {...task.costLimit} /></div> : null}
		<TaskComposerView
			autoFocusPrompt={autoFocusTitle}
			canSubmit={task.canSubmit}
			onPromptChange={handlePromptChange}
			labels={{
				addFile: "Add file",
				effort: "Effort",
				fallbackAction: task.fallbackLabel,
				removeFile: (name) => `Remove ${name}`,
				runsWith: "Runs with",
				start: createLabel ?? "Start task",
				starting: "Starting...",
				task: "Task",
				taskPlaceholder,
			}}
			agent={task.agent}
			model={task.model}
			effort={task.effort}
			attachments={task.attachments}
			submission={{
				showFallbackAction: task.fallbackAction !== undefined,
				error: task.error ?? task.remoteLoadError ?? undefined,
				status: task.status,
				errorAction: task.errorAction,
				isSubmitting: task.isSubmitting,
				modelWarning: task.modelWarning,
				onFallbackAction: (brief) => settle(task.launchFallback(brief)),
				onSubmit: (brief) => settle(task.launch(brief, { interfaceMode: task.submitMode })),
			}}
			renderAgentControl={task.renderAgentControl}
			renderEffortControl={task.renderEffortControl}
			renderModelControl={task.renderModelControl}
			showEffort={task.showEffort}
		/>
		</>
	);
}

const APPROVAL_MODES: ApprovalMode[] = ["default", "accept-edits", "auto", "bypass-permissions"];

function DesktopAgentControl({ hostId, ...control }: TaskComposerAgentControl & { hostId?: string }) {
	return (
		<RequiredAgentField
			{...control}
			hostId={hostId}
			managementLabel={"Manage agents…".replace(/[.…]+$/u, "")}
			variant="chip"
			triggerClassName="composer-toolbar-option w-fit"
			contentClassName={COMPOSER_MENU_WIDTH}
		/>
	);
}
