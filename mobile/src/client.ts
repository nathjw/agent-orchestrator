import type { WorkspaceFields } from "../../packages/product-ui/src/schedule-workspace";
import type { ApprovalMode } from "../../packages/product-ui/src/approval";
import type { components, operations } from "../../frontend/src/api/schema";
import type { NativePort } from "./bridge";

declare global {
	interface Window { aoData?: NativePort }
}

type Schema = components["schemas"];
type Path<K extends keyof operations> = operations[K]["parameters"]["path"];
type QueueAction = "createWorkQueueLane" | "updateWorkQueueLane" | "setProjectWorkQueueRunning" | "retryWorkQueueItem" | "cancelWorkQueueItem";
type QueueWrites = { [K in QueueAction]: Path<K> & { body: Input<K> } } &
	{
		deleteWorkQueueLane: Path<"deleteWorkQueueLane">;
		deleteWorkQueueItem: Path<"deleteWorkQueueItem"> & operations["deleteWorkQueueItem"]["parameters"]["query"];
		returnWorkQueueDraft: Path<"editWorkQueueItem"> & { body: Pick<QueueBody, "laneId" | "title" | "prompt"> & { revision: number; draft: true } };
	};
type Input<K extends "createWorkQueueItem" | "moveWorkQueueItem" | QueueAction> =
	operations[K]["requestBody"]["content"]["application/json"];
type Output<K extends keyof operations> = operations[K]["responses"] extends
	{ 200: { content: { "application/json": infer T } } } ? T :
	operations[K]["responses"] extends { 201: { content: { "application/json": infer T } } } ? T :
	operations[K]["responses"] extends { 202: { content: { "application/json": infer T } } } ? T : never;

export type Promotion = Schema["ControllersPromoteQueuedTurnRequest"];
export type PolicyCatalog = Output<"listSessionConversationConfigOptions">;
export type ModelEffort = Schema["ConversationModelEffortResponse"];
export type Conversation = Schema["ConversationSnapshotResponse"];
export type Excerpt = Pick<Schema["ConversationExcerptReferenceRequest"], "conversationId" | "messageId" | "revision" | "text">;
export type AutoMerge = Output<"getTaskAutoMerge">;
export type TaskReviewer = Schema["TaskReviewer"];
export type ReviewerConfig = Schema["DomainReviewerConfig"];
export type TaskCounts = Schema["SessionTaskCounts"];
export type StopSelection = { scope: "agent" | "task"; sessionId: string } | { scope: "project"; projectId: string };
export type StoppedAgent = Schema["StoppedAgent"];
export type Session = Schema["ControllersSessionView"];
export type Group = Schema["TaskGroup"];
export type Projects = Output<"listProjects">;
export type Automation = Schema["AutomationResponse"];
export type AutomationRun = Schema["AutomationRunSummaryResponse"];
export type AutomationDetailRecord = Schema["AutomationRunDetailResponse"];
export type AutomationVersion = Schema["AutomationVersionResponse"];
export type AutomationCapabilities = Schema["AutomationCapabilitiesResponse"];
export type AutomationPreview = Schema["PreviewAutomationResponse"];
export type ScheduleSelection = Required<Pick<Automation, "accountId" | "harness" | "model" | "effort" | "approvalMode" | "useMemories" | "memoryScope">>;
export type ScheduleFields = { timezone?: string; rrule?: string; cron?: string };
export type GrantChange = Pick<Schema["UpdateAutomationRequest"], "draftGrant" | "revokeDraftGrant">;
export type ConversationFields = Pick<Automation, "continueConversation" | "compactAfterSuccess">;
export type PreviewFields = GrantChange & ConversationFields & ScheduleSelection & ScheduleFields & WorkspaceFields & { count: number; automationId?: string; checkpointName?: string };
type Authored = ConversationFields & ScheduleSelection & Pick<Automation, "displayName" | "prompt" | "checkpointName"> & { requestId: string };
export type EventEntry = Schema["EventCatalogEntry"];
export type EventCheck = Schema["EventCheck"];
export type EventSample = Schema["SourceEvent"];
export type EventRule = Schema["EventPredicate"];
type Opening = Pick<import("../../packages/product-ui/src/workflow-source").Opening, "source" | "permission">;
type GitHubSource = "github.workflow.completed" | Opening["source"];
export type EventTrigger = {
	kind: "event";
	scope: string; match: "all" | "any"; filters?: EventRule[];
} & (Opening | { source: "ao.task.completed"; permission: "automation.task-completions.read" } |
	{ source: "ao.pr.merged"; permission: "automation.pr-merges.read" } |
	{ source: "linear.issue.label.added"; permission: "automation.linear.read" } |
	{ source: "github.workflow.completed"; permission: "automation.github-actions.read" });
type EventFields = { trigger: EventTrigger; timezone?: never; rrule?: never };
export type NewAutomation = Pick<GrantChange, "draftGrant"> & Authored & { enabled: boolean } &
	(EventFields | { trigger?: never; timezone: string; rrule: string }) &
	WorkspaceFields & { kind: "worker" };
export type AutomationPatch = { requestId: string; expectedRevision: number } &
	({ enabled: boolean } | { revokeDraftGrant: true } | GrantChange & Authored & (EventFields | { trigger?: { kind: "timer" }; timezone?: string; rrule?: string }) & (WorkspaceFields | { target?: never }) & { confirmCheckpointGeneration?: number });
type AutomationPage = Required<Pick<NonNullable<operations["listAutomationRuns"]["parameters"]["query"]>, "limit" | "cursor">>;
export type Scope = Readonly<{ handle: string; generation: string }>;
export type Change = { type: string; seq: string; projectId: string; sessionId: string };
type Listener = (change?: Change, reason?: "periodic") => void;
type Attachment = Required<Pick<Schema["WorkQueueAttachmentInput"], "name" | "mimeType" | "data">>;
type Draft = Required<Pick<Input<"createWorkQueueItem">, "laneId" | "title" | "prompt" | "clientRequestId">> &
	{ draft: true; attachments?: [Attachment] };
type SessionQuery = NonNullable<operations["listSessions"]["parameters"]["query"]>;
export interface FileScope {
	project: string; owner: string; instance: string; draft: string; version: string; kind: "chat" | "review" | "launch" | "queue" | "standalone";
}
export type PromptAttachment = Path<"downloadConversationAttachment"> & operations["downloadConversationAttachment"]["parameters"]["query"] &
	Pick<Schema["ControllersPromptFileResponse"], "identity" | "name" | "mimeType" | "bytes">;
export type QueueDownload = Path<"downloadWorkQueueAttachment"> & Omit<operations["downloadWorkQueueAttachment"]["parameters"]["query"], "original"> &
	Pick<Schema["WorkQueueAttachment"], "name" | "bytes" | "mimeType">;
export interface ImageSource { source: string; width: number; height: number }
export interface ImageRegion { left: number; top: number; right: number; bottom: number; sample: number }
export const rasterUrl = (src: string) => /^https:\/\/appassets\.androidplatform\.net\/preview\/[a-f0-9-]{36}$/.test(src);
export interface ArchiveEntry {
	id: string; parent?: string | null; name: string; bytes: number; exportable: boolean;
	kind: "folder" | "image" | "pdf" | "text" | "markdown" | "encrypted" | "unsupported" | "limit" | "html" | "nested";
}
export interface Archive { kind: "archive"; archive: string; entries: ArchiveEntry[] }
export interface TextPreview {
	kind: "text"; text: string; truncated: boolean;
	textSource?: string; size?: number; offset?: number; next?: number;
}
export type MemberPreview = TextPreview |
	{ kind: "pdf" | "image"; src: string; pages: number; frameOnly: boolean; document?: string; detail?: ImageSource };
export type Preview = MemberPreview | Archive;
interface Upload {
	scope: FileScope;
	ids: string[];
	retained: Pick<Schema["WorkQueueAttachment"], "bytes" | "path">[];
}
type QueueConfig = Schema["AgentConfig"] & { permissions: ApprovalMode };
type QueueReviewer = Schema["DomainReviewerConfig"] & { agentConfig?: Partial<QueueConfig> };
type QueueSettings = Omit<Schema["WorkQueueSettings"], "lead" | "taskAgents" | "reviewer" | "additionalReviewers"> & {
	lead: { agent: string; agentConfig: QueueConfig };
	taskAgents: (Schema["AgentPreset"] & { agentConfig: QueueConfig })[];
	reviewer: QueueReviewer;
	additionalReviewers?: QueueReviewer[];
};
export type QueueBody = Required<Pick<Schema["WorkQueueItemRequest"],
	"laneId" | "title" | "prompt" | "dependencyIds">> & Pick<Schema["WorkQueueItemRequest"], "workflowReaderKey"> & {
		settings: QueueSettings; category: NonNullable<Schema["WorkQueueItemRequest"]["category"]>; parallelisable: boolean;
		taskGroup?: Schema["TaskGroupRef"]; draft: boolean;
	};
export type LaunchBody = Required<Pick<Schema["SpawnSessionRequest"], "prompt" | "clientRequestId" | "expectedLaunchKey" | "harness">> &
	{ useMemories: NonNullable<Schema["SpawnSessionRequest"]["useMemories"]>;
		autoReview?: NonNullable<Schema["SpawnSessionRequest"]["autoReview"]> } &
	Pick<Schema["SpawnSessionRequest"], "approvalMode" | "expectedApprovalMode" | "autoMerge" | "expectedMemoryKey" | "displayName" | "taskGroup" | "accountId" | "model" | "effort" | "maxCostUsd" |
		"requestedOutput" | "expectedDefaultAccountId" | "workflowReaderKey" | "workflowRef" | "workflowPublisher" | "workflowPanelKey" | "reviewers"> & { taskType: "implementation" | "planning" };
export type StandaloneBody = Pick<LaunchBody, "approvalMode" | "expectedApprovalMode" | "prompt" | "clientRequestId" | "harness" | "useMemories" |
	"expectedMemoryKey" | "accountId" | "expectedDefaultAccountId" | "model" | "effort" | "displayName">;
export type StandaloneScope = FileScope & { project: ""; owner: "standalone"; kind: "standalone"; draft: "first"; version: "1" };
type GuardedWrite<K extends keyof operations, Q = NonNullable<operations[K]["parameters"]["query"]>> =
	Path<K> & { [P in keyof Q]-?: NonNullable<Q[P]> };
interface FileWrites {
	sendReviewerConversationMessage: GuardedWrite<"sendReviewerConversationMessage"> &
		Required<Pick<Schema["SendConversationMessageRequest"], "text" | "clientMessageId">> &
		{ images?: { scope: FileScope; ids: string[] } };
	setReviewerConversationSettings: GuardedWrite<"setReviewerConversationSettings"> & {
		body: Required<Pick<Schema["ConversationTurnSettingsPayload"], "model" | "reasoningEffort">>;
	};
	interruptReviewerConversationTurn: GuardedWrite<"interruptReviewerConversationTurn">;
	setSessionConversationTurnSettings: Path<"setSessionConversationTurnSettings"> & {
		body: Required<Pick<Schema["ConversationTurnSettingsPayload"], "approvalMode" | "approvalRevision">>;
	};
	setSessionConversationConfigOption: Path<"setSessionConversationConfigOption"> & {
		configId: "mode"; body: Required<Pick<Schema["SetConversationConfigOptionRequest"], "value" | "approvalRevision">>;
	};
	spawnStandalone: Upload & { scope: StandaloneScope; retained: []; body: StandaloneBody };
	changeSessionConversationModelEffort: Path<"changeSessionConversationModelEffort"> & { body: Schema["ChangeConversationModelEffortRequest"] };
	stageSessionAttachments: Upload & { body: Pick<Schema["StageSessionAttachmentsRequest"], "prompt" | "clientMessageId"> };
	spawnSession: Upload & { body: LaunchBody };
	sendSessionConversationMessage: Path<"sendSessionConversationMessage"> &
		Required<Pick<Schema["SendConversationMessageRequest"], "text" | "clientMessageId">> & { excerpts?: [Excerpt] };
	steerSessionConversationTurn: Path<"steerSessionConversationTurn"> &
		{ text: ""; clientMessageId: string; recoverOnly: true };
	promoteQueuedSessionConversationTurn: Path<"promoteQueuedSessionConversationTurn"> & { body: Promotion };
	compactSessionConversation: GuardedWrite<"compactSessionConversation">;
	interruptSessionConversationTurn: Path<"interruptSessionConversationTurn">;
	createPendingItem: Upload & { body: QueueBody & { draft: false; clientRequestId: string } };
	createFileDraft: Upload & { body: QueueBody & { draft: true; clientRequestId: string } };
	editWorkQueueItem: Upload & { body: QueueBody & { revision: number } };
}
export type Assignment = Schema["CoordinationWork"];
export type Budget = Schema["TaskCostLimitResponse"];
export type GroupCost = Schema["TaskGroupCost"];
export type Workflow = Schema["DomainTaskWorkflow"];
export type Report = Schema["ReportResponse"];
type Interaction = { expected: Schema["ChatInteractionReference"] };
export type GateInput = Pick<Schema["WorkflowGateInput"], "run" | "key" | "evidence" | "requestId" | "revision"> &
	({ operation: "recheck"; choice?: never; notes?: never } | { operation?: never; choice: string; notes: string });
type ProjectPolicyChange = {
	projectId: string; sessionId: string; revision: string; approvalRevision: string;
	sourceHarness: string; permissions: ApprovalMode;
};
interface TaskWrites {
	resolveReviewerConversationInput: Path<"resolveReviewerConversationInput"> & Interaction &
		Required<Pick<Schema["ControllersSessionInputRequest"], "content">>;
	resolveReviewerConversationApproval: Path<"resolveReviewerConversationApproval"> & Interaction &
		Pick<Schema["ControllersSessionApprovalRequest"], "decisionId">;
	setProjectPermissions: ProjectPolicyChange;
	forgetProjectPermissions: ProjectPolicyChange;
	switchToImplementation: Path<"switchToImplementation"> & Pick<Schema["ControllersSwitchToImplementationRequest"], "expectedRevision">;
	renameSession: Path<"renameSession"> & { body: Schema["RenameSessionRequest"] };
	setSessionAutoReview: Path<"setSessionAutoReview"> & Schema["ControllersSetSessionAutoReviewRequest"];
	setTaskReviewerSettings: Path<"setTaskReviewerSettings"> & Schema["TaskReviewerSettings"];
	setTaskAutoMerge: Path<"setTaskAutoMerge"> & Schema["SetTaskAutoMergeRequest"];
	decideWorkflowGate: Path<"decideWorkflowGate"> & GateInput;
	resolveSessionConversationInput: Path<"resolveSessionConversationInput"> & Interaction &
		Required<Pick<Schema["ControllersSessionInputRequest"], "content">>;
	resolveSessionConversationApproval: Path<"resolveSessionConversationApproval"> & Interaction &
		Pick<Schema["ControllersSessionApprovalRequest"], "decisionId">;
	applyTaskCommand: Path<"applyTaskCommand"> & Schema["ControllersTaskCommandRequest"] &
		({ command: "hold" | "release_hold" | "archive" | "stop_and_archive" | "restore" | "reopen"; reason?: never } | { command: "complete"; reason: "accepted" });
	archiveCompletedSession: Path<"archiveCompletedSession"> & Schema["ControllersArchiveCompletedSessionRequest"];
	killSession: Path<"killSession">;
	resumeAgent: Path<"resumeAgent"> & { expectedOpenRevision: number; expectedAgentRevision?: string };
	resumeMember: Path<"resumeAgent"> & { expectedAgentRevision: string };
	resumeOrchestrator: Path<"resumeAgent"> & { expectedAgentRevision: string };
	stopAgents: StopSelection & { expectedAgentRevision: string };
	spawnOrchestrator: { projectId: string; clean: true; expectedAgentRevision: string };
}
type PullRequest = Required<Pick<Schema["WorkspaceCommitSelectionRequest"], "prNumber" | "sourceUrl">>;
interface Reads {
	getDaemonUpdate: { inspect?: "1" };
	getReviewerConversationSection: Path<"getReviewerConversationSection"> &
		operations["getReviewerConversationSection"]["parameters"]["query"];
	getSessionConversationSection: Path<"getSessionConversationSection"> &
		operations["getSessionConversationSection"]["parameters"]["query"];
	getReviewerConversation: Path<"getReviewerConversation"> &
		Pick<NonNullable<operations["getReviewerConversation"]["parameters"]["query"]>, "beforeSequence" | "limit">;
	listReviewerConversationModels: Path<"listReviewerConversationModels">;
	getTaskAutoMerge: Path<"getTaskAutoMerge">;
	getTaskReviewerSettings: Path<"getTaskReviewerSettings">;
	getInbox: Required<NonNullable<operations["getInbox"]["parameters"]["query"]>>;
	listSessionPRs: Path<"listSessionPRs">;
	listReviews: Path<"listReviews">;
	getPRStack: Path<"getPRStack"> & operations["getPRStack"]["parameters"]["query"];
	getSessionWorkspaceManifest: Path<"getSessionWorkspaceManifest">;
	getSessionWorkspaceCommitSelection: Path<"getSessionWorkspaceCommitSelection"> & PullRequest;
	getSessionWorkspaceFile: Path<"getSessionWorkspaceFile"> & { path: string } &
		({ prNumber?: never } | PullRequest & Required<Pick<Schema["WorkspaceCommitSelectionRequest"], "expectedTipSha" | "expectedBaseSha">>);
	getStandaloneLaunch: { worker: string };
	getStandaloneReceipt: Path<"getStandaloneReceipt">;
	getTaskLaunch: Path<"getTaskLaunch"> & { worker: string };
	getTaskReceipt: Path<"getTaskReceipt">;
	getTaskTypes: Record<string, never>;
	getAgentReadiness: Record<string, never>;
	ensureAgentReadiness: Required<Pick<Schema["EnsureAgentReadinessRequest"], "agentIds">>;
	listAgentAccounts: Record<string, never> | { refresh: true };
	getAgentUILogin: { agent: "codex"; operationId: string };
	probeAgent: { agent: "codex" };
	listChatPermissionModes: { agents: LaunchBody["harness"] };
	getAgentModels: Path<"getAgentModels">;
	getWorkflowCatalogue: Path<"getWorkflowCatalogue">;
	previewWorkflow: Path<"editWorkflow"> & Pick<Schema["WorkflowLaunchCheck"], "fileCount" | "promptProvided"> &
		Pick<LaunchBody, "taskType"> & { workflowRef: string; worker: string;
			direct?: { autoReview: boolean; autoMerge: boolean; reviewers?: ReviewerConfig[] };
			queue?: { draft: boolean; autoMerge: boolean; autoReview: boolean; reviewers: QueueReviewer[] } };
	getTaskCostLimit: Path<"getTaskCostLimit">;
	listTaskGroupCosts: Path<"listTaskGroupCosts">;
	listReports: operations["listReports"]["parameters"]["query"];
	listCoordinationWork: { callerSessionId: string };
	getTaskWorkflow: Path<"getTaskWorkflow">;
	getWorkflowRun: Path<"getWorkflowRun"> & Pick<NonNullable<operations["getWorkflowRun"]["parameters"]["query"]>, "beforeRevision" | "draftFor">;
	getSessionMemoryContext: Path<"getSessionMemoryContext">;
	listSessionConversationConfigOptions: Path<"listSessionConversationConfigOptions">;
	getSessionConversationModelEffort: Path<"getSessionConversationModelEffort">;
	listSessionConversationSkills: Path<"listSessionConversationSkills">;
	getSessionConversation: Path<"getSessionConversation"> &
		Pick<NonNullable<operations["getSessionConversation"]["parameters"]["query"]>, "beforeSequence" | "limit">;
	listSessionArtifactVersions: Path<"listSessionArtifactVersions"> & { path: string };
	openHtmlArtifact: Path<"getSessionArtifactVersion"> & {
		projectId: string; createdAt: string; artifactId: string; path: string; fingerprint: string; size: number; light: boolean;
		saved?: true; verifyOnly?: true; reader?: string;
	};
	previewVersion: Path<"getSessionArtifactVersion"> & { path: string; fingerprint: string; size: number; page: number };
	downloadConversationImage: PromptAttachment & { thumbnail: boolean };
	downloadWorkQueueAttachment: QueueDownload & { page: number };
	previewText: { textSource: string; offset: number };
	previewMember: { archive: string; entry: string; page: number };
	pdfPage: { document: string; page: number };
	imageRegion: ImageRegion & { source: string };
	previewLocal: { scope: FileScope; file: string; page: number };
	listSessions: Required<Pick<SessionQuery, "project" | "kind" | "limit" | "cursor">> & Pick<SessionQuery, "sort"> & { active: boolean };
	getSession: Path<"getSession">;
	listTaskAgents: Path<"listTaskAgents">;
	listTaskGroups: Path<"listTaskGroups">;
	listProjects: Record<string, never>;
	getAutomationCapabilities: { projectId?: string };
	previewAutomation: { body: PreviewFields };
	listAutomationSources: Record<string, never>;
	discoverAutomationLinear: { body: Schema["DiscoverLinearRequest"] };
	discoverAutomationWorkflows: { body: Schema["DiscoverWorkflowsRequest"] };
	testAutomationSource: { body: { source: GitHubSource | "linear.issue.label.added"; scope: string } };
	previewAutomationEvents: { body: { trigger: EventTrigger; samples: EventSample[]; automationId?: string } };
	listAutomationChecks: Path<"listAutomationChecks"> & AutomationPage;
	listAutomations: AutomationPage & ({ projectId?: string } | { archived: true });
	listHostAutomationRuns: AutomationPage;
	getAutomation: Path<"getAutomation">;
	listAutomationRuns: Path<"listAutomationRuns"> & AutomationPage;
	getAutomationRun: Path<"getAutomationRun">;
	previewAutomationCheckpoint: Path<"previewAutomationCheckpoint">;
	listAutomationVersions: Path<"listAutomationVersions"> & AutomationPage;
	getProjectWorkQueue: Path<"getProjectWorkQueue">;
	getWorkQueueItem: Path<"getWorkQueueItem">;
	getSessionArtifactVersion: Path<"getSessionArtifactVersion"> &
		Required<NonNullable<operations["getSessionArtifactVersion"]["parameters"]["query"]>>;
}
export type UpdateDecision = { action: "check"; requestId: string } |
	{ action: "force"; requestId: string; offeredTag: string; forceToken: string };

export interface Writes {
	createDraft: Path<"createWorkQueueItem"> & { body: Draft };
	moveWorkQueueItem: Path<"moveWorkQueueItem"> & { body: Input<"moveWorkQueueItem"> };
}
type DefinitionAction = "resetAutomationCheckpoint" | "runAutomationNow" | "archiveAutomation" | "restoreAutomation";
type RunAction = "retryAutomationFinalization" | "stopAutomationRun" | "retryAutomationRun" | "releaseAutomationRun" | "skipAutomationRun";
type Controls = { [K in DefinitionAction | RunAction]: Path<K> & {
	body: Pick<Schema["AutomationControlRequest"], "requestId" | "expectedRevision"> &
		(K extends "resetAutomationCheckpoint" | "retryAutomationFinalization" ? { expectedGeneration: number } : unknown) &
		(K extends "runAutomationNow" ? Pick<Schema["AutomationControlRequest"], "markPendingOverride"> : unknown) &
		(K extends RunAction ? { expectedAttempt: number } : unknown) & (K extends "skipAutomationRun" ? { reason: string } : unknown)
} };
type Mutations = Controls & {
	resyncAutomationSource: { body: { source: GitHubSource | "linear.issue.label.added"; scope: string; expectedGaps: number } };
	createAutomation: { body: NewAutomation };
	updateAutomation: Path<"updateAutomation"> & { body: AutomationPatch };
} & Writes & FileWrites & TaskWrites & QueueWrites & { requestDaemonUpdate: UpdateDecision } & {
	startAgentUILogin: { agent: "codex"; method: "device_code" };
	cancelAgentUILogin: { agent: "codex"; operationId: string };
};
type Args = Reads & Mutations & { events: Record<string, never>; openPullRequest: { url: string }; openCodexDevicePage: { code: string } };
type Reply<K extends keyof Args> = K extends "events" ? never : K extends "openPullRequest" | "openCodexDevicePage" ? Record<string, never> :
	K extends "setProjectPermissions" | "forgetProjectPermissions" ? Record<string, never> :
	K extends "resumeMember" | "resumeOrchestrator" ? Output<"resumeAgent"> :
	K extends "spawnStandalone" ? Output<"spawnSession"> :
	K extends "openHtmlArtifact" ? { closed: true } | { versions: true } | { verified: true } :
	K extends "previewText" ? TextPreview :
	K extends "previewMember" | "pdfPage" ? MemberPreview :
	K extends "imageRegion" ? { src: string } :
	K extends "previewWorkflow" ? Schema["WorkflowPreview"] :
	K extends "previewVersion" | "previewLocal" | "downloadConversationImage" | "downloadWorkQueueAttachment" ? Preview :
	K extends "interruptReviewerConversationTurn" | "resolveReviewerConversationApproval" | "resolveReviewerConversationInput" |
		"interruptSessionConversationTurn" | "resolveSessionConversationInput" | "resolveSessionConversationApproval" ? Record<string, never> :
	K extends "promoteQueuedSessionConversationTurn" ? Output<K> :
	K extends "steerSessionConversationTurn" ? Schema["SteerConversationResponse"] :
	K extends "sendSessionConversationMessage" ? Schema["SendConversationMessageResponse"] :
	Output<K extends "createDraft" | "createFileDraft" | "createPendingItem" ? "createWorkQueueItem" :
		K extends "returnWorkQueueDraft" ? "editWorkQueueItem" :
		K & keyof operations>;
type Frame = Change | { type: "cursor"; seq: string } | { type: "heartbeat" };
interface Response<T> { status: number; requestId: string; body: T }

export class HostError extends Error {
	constructor(readonly operation: string, readonly status = 0, readonly body?: Schema["APIError"],
		readonly requestId = body?.requestId, readonly failure?: string) {
		super(operation + " failed");
	}
	get unsupported() {
		return this.status === 501 || this.status === 405 || this.body?.code === "ROUTE_NOT_FOUND" ||
			this.operation === "stopAgents" && this.status === 409 && this.body?.code === "AGENT_STOP_UNSUPPORTED" ||
			this.status === 404 && (!this.body?.code || ["listProjects", "events"].includes(this.operation)) ||
			// Decoding can fail after a write committed. Only an explicit
			// missing route should disable further guarded edits.
			this.failure === "INCOMPATIBLE" &&
			!["resyncAutomationSource", "resetAutomationCheckpoint", "retryAutomationFinalization", "runAutomationNow", "archiveAutomation", "restoreAutomation", "stopAutomationRun", "retryAutomationRun", "releaseAutomationRun", "skipAutomationRun",
				"createAutomation", "updateAutomation", "compactSessionConversation", "listChatPermissionModes", "renameSession", "updateWorkQueueLane", "setSessionAutoReview", "setTaskReviewerSettings", "setTaskAutoMerge", "switchToImplementation",
					"stopAgents", "spawnOrchestrator", "resumeMember", "resumeOrchestrator", "resumeAgent", "applyTaskCommand", "archiveCompletedSession", "killSession"].includes(this.operation);
	}
}

// Only a conversation page can be retried at a smaller row count. A section
// conflict, access failure or write response must retain its own semantics.
export function conversationPageLimit(error: unknown) {
	return error instanceof HostError &&
		(error.operation === "getSessionConversation" || error.operation === "getReviewerConversation") &&
		(error.status === 0 && error.failure === "LIMIT" ||
			error.status === 409 && error.body?.code === "CHAT_PAGE_METADATA_LIMIT");
}

// A local refusal is the only safe point to recheck without risking replay.
export class StaleWrite extends HostError {
	constructor(operation: string) { super(operation, 0, undefined, undefined, "STALE"); }
}

export interface WriteGuard {
	readonly signal: AbortSignal;
	readonly continuity: number;
	current(): boolean;
	dispose(): void;
}

// Correlate on the native pairing (bound to a verified daemon identity), a
// fresh connection and a per-frame id. Replies never carry a URL or headers.
let sequence = 0;
export class PairedClient {
	private readonly pending = new Map<string, (message: Record<string, unknown>) => void>();
	// DataChannel accepts one event stream plus four concurrent operations.
	private active = 0;
	private readonly waiting = new Set<() => void>();
	private drain = () => {
		for (const start of this.waiting) {
			if (this.active >= 4 || this.signal.aborted) break;
			start();
		}
	};
	private readonly controller = new AbortController();
	readonly signal = this.controller.signal;
	private readonly listeners = new Set<Listener>();
	private readonly missing = new Set<string>();
	private ready = false;
	private readonly readiness = new Set<() => void>();
	observeReadiness = (listener: () => void) => {
		this.readiness.add(listener);
		return () => { this.readiness.delete(listener); };
	};
	private setReady(next: boolean, changed = false) {
		// Closing during reconciliation changes the connection even when writes are already disabled.
		if (!changed && this.ready === next && !this.signal.aborted) return;
		this.ready = next;
		for (const listener of this.readiness) listener();
	}
	private revision = 0;
	private epoch = 0;
	private projects?: Set<string>;
	constructor(private readonly port: NativePort, readonly scope: Scope,
		private readonly lost: (error: HostError) => void, readonly refreshProjects?: () => Promise<void>) {
		if (port.onmessage) throw new Error("Connection already active");
		port.onmessage = ({ data }) => {
			if (typeof data !== "string" || data.length > 3500000) return;
			let reply;
			try { reply = JSON.parse(data); } catch { return; }
			if (reply?.v !== 1 || reply.handle !== scope.handle || reply.generation !== scope.generation) return;
			this.pending.get(reply.id)?.(reply);
		};
	}

	key(...parts: string[]) { return [this.scope.handle, this.scope.generation, ...parts] as const; }
	subscribe(listener: Listener) {
		this.listeners.add(listener);
		return () => { this.listeners.delete(listener); };
	}
	// Cache dirtiness never revokes trust. Only a snapshot started after
	// the last gap can establish (or restore) continuity.
	invalidate(change?: Change | "periodic") {
		this.revision++;
		for (const listener of this.listeners) {
			if (change === "periodic") listener(undefined, change);
			else listener(change);
		}
	}
	get cacheVersion() { return this.revision; }
	get continuity() { return this.epoch; }
	loseContinuity() {
		this.epoch++;
		this.setReady(false, true);
		this.invalidate();
	}
	reconciled(epoch: number, projects?: Projects["projects"]) {
		if (this.signal.aborted || epoch !== this.epoch) return false;
		if (projects) this.projects = new Set(projects.filter(p => !p.archivedAt).map(p => p.id));
		this.setReady(true);
		return true;
	}

	// Watch only during preflight and dispatch. No history of every session
	// on the host. Project-wide changes can affect any target in the project.
	// Omit sessions for team-wide actions, pass [] for project metadata only.
	guard(project: string, sessions?: readonly string[]): WriteGuard {
		const epoch = this.epoch;
		let valid = this.writable;
		const unsubscribe = this.subscribe(change => {
			if (!change || change.projectId && change.projectId !== project) return;
			if (!change.sessionId || !sessions || sessions.includes(change.sessionId)) valid = false;
		});
		return {
			signal: this.signal, continuity: epoch,
			current: () => valid && this.writable && epoch === this.epoch &&
				(!project || !this.projects || this.projects.has(project)),
			dispose: () => { valid = false; unsubscribe(); },
		};
	}
	get laneUpdatesUnavailable() { return this.missing.has("updateWorkQueueLane"); }
	get stopAgentsUnavailable() { return this.missing.has("stopAgents"); }
	get updateDecisionsUnavailable() { return this.missing.has("requestDaemonUpdate"); }
	get writable() { return this.ready && !this.signal.aborted; }

	close() {
		if (this.signal.aborted) return;
		this.controller.abort();
		this.setReady(false);
		this.readiness.clear();
		this.listeners.clear();
		this.port.onmessage = null;
	}

	read<K extends keyof Reads>(op: K, args: Args[K], signal?: AbortSignal, progress?: (received: number) => void, displayed?: (reader: string) => void) {
		return this.call(op, args, signal, { progress, displayed });
	}
	openPullRequest(url: string) {
		return this.call("openPullRequest", { url });
	}
	/** Copies the code on the phone, then opens OpenAI's fixed device page in the browser. */
	openCodexDevicePage(code: string) {
		return this.call("openCodexDevicePage", { code });
	}
	stream(consume: (frame: Frame) => void) {
		return this.call("events", {}, undefined, { consume });
	}
	write<K extends keyof Mutations>(op: K, args: Args[K], checked: WriteGuard, signal?: AbortSignal, dispatched?: () => void) {
		if (!this.canDispatch(checked)) throw new StaleWrite(op);
		return this.call(op, args, signal, { checked, dispatched });
	}

	private canDispatch(guard: WriteGuard) {
		return this.writable && guard.signal === this.signal && guard.continuity === this.epoch && guard.current();
	}

	private call<K extends keyof Args>(op: K, args: Args[K], signal?: AbortSignal,
		{ consume, checked, dispatched, progress, displayed }: {
			consume?: (frame: Frame) => void; checked?: WriteGuard; dispatched?: () => void; progress?: (received: number) => void; displayed?: (reader: string) => void;
		} = {}) {
		return new Promise<Response<Reply<K>>>((resolve, reject) => {
			if (this.signal.aborted || signal?.aborted) return reject(new DOMException("Cancelled", "AbortError"));
			if (this.missing.has(op)) return reject(new HostError(op, 501));
			const id = String(++sequence);
			const envelope = { v: 1, id, ...this.scope };
			const payload = JSON.stringify({ ...envelope, op, args });
			if (payload.length > 262144) return reject(new HostError(op, 413));
			const download = ["previewVersion", "downloadConversationImage", "downloadWorkQueueAttachment"].includes(op);
			const preview = download || ["previewLocal", "previewMember", "previewText", "pdfPage", "imageRegion"].includes(op);
			const jsonRead = !checked && !consume && !preview && op !== "openPullRequest" && op !== "openCodexDevicePage" && op !== "openHtmlArtifact";
			const chunks: string[] = [];
			let timer: ReturnType<typeof setTimeout>;
			const finish = () => {
				clearTimeout(timer);
				chunks.length = 0;
				this.waiting.delete(start);
				if (this.pending.delete(id) && !consume) {
					this.active--;
					// Finish cancellation or connection loss before filling the slot.
					queueMicrotask(this.drain);
				}
				this.signal.removeEventListener("abort", cancel);
				signal?.removeEventListener("abort", cancel);
			};
			const release = () => {
				try { this.port.postMessage(JSON.stringify({ ...envelope, op: "cancel", args: {} })); } catch { /* detached */ }
			};
			const cancel = () => {
				const sent = this.pending.has(id);
				finish();
				if (sent) release();
				reject(new DOMException("Cancelled", "AbortError"));
			};
			const arm = () => {
				clearTimeout(timer);
				timer = setTimeout(() => {
					cancel();
					this.lost(new HostError(op, 0, undefined, undefined, "OFFLINE"));
				}, consume ? 40000 : jsonRead ? 90000 : op === "openHtmlArtifact" ? 18 * 60000 :
					["stopAgents", "spawnOrchestrator", "resumeMember", "resumeOrchestrator", "resumeAgent", "applyTaskCommand", "archiveCompletedSession", "killSession"].includes(op) ? 690000 :
					download || ["sendReviewerConversationMessage", "stageSessionAttachments", "spawnStandalone", "spawnSession", "createFileDraft", "createPendingItem", "editWorkQueueItem"].includes(op) ? 140000 : 30000);
			};
			const malformed = () => {
				finish();
				release();
				reject(new HostError(op, 0, undefined, undefined, "MALFORMED"));
			};
			const receive = (reply: Record<string, unknown>) => {
				if (consume && reply.event) {
					arm();
					try { consume(reply.event as Frame); } catch { cancel(); }
					return;
				}
				// Chunks belong only to this pending call on this generation.
				// Acknowledge one at a time and publish only a complete result.
				if (jsonRead && reply.progress === true) return arm();
				if (op === "openHtmlArtifact" && typeof reply.reader === "string" && /^[a-f0-9-]{36}$/.test(reply.reader)) {
					displayed?.(reply.reader);
					return arm();
				}
				if ((download || op === "openHtmlArtifact") && typeof reply.received === "number" && Number.isSafeInteger(reply.received)) {
					progress?.(reply.received);
					return arm();
				}
				if ("chunk" in reply) {
					const { index, chunk } = reply;
					if (!jsonRead || index !== chunks.length || typeof chunk !== "string" || !chunk.length || chunk.length > 32768)
						return malformed();
					chunks.push(chunk);
					arm();
					try { this.port.postMessage(JSON.stringify({ ...envelope, op: "ack", args: { index } })); }
					catch { cancel(); }
					return;
				}
				if ("chunks" in reply) {
					if (!jsonRead || !chunks.length || reply.chunks !== chunks.length) return malformed();
					try { reply = JSON.parse(chunks.join("")); } catch { return malformed(); }
					if (!Number.isInteger(reply?.status) || !reply.body || typeof reply.body !== "object" || Array.isArray(reply.body))
						return malformed();
				} else if (chunks.length && !reply.failure) return malformed();
				const status = typeof reply.status === "number" ? reply.status : 0;
				const requestId = typeof reply.requestId === "string" ? reply.requestId : undefined;
				if (!consume && status >= 200 && status < 300 && reply.body && typeof reply.body === "object") {
					// Keep native snapshots and one-use rasters tied to the reader after delivery.
					if (preview &&
						("src" in reply.body || "archive" in reply.body || op !== "previewText" && "textSource" in reply.body))
						signal?.addEventListener("abort", release, { once: true });
					// Let the snapshot consumer see removals or access loss before
					// the next queued write takes this operation's slot.
					resolve({ status, requestId: requestId ?? "", body: reply.body as Reply<K> });
					finish();
					return;
				}
				const error = new HostError(op, status, reply.body as Schema["APIError"], requestId,
					typeof reply.failure === "string" ? reply.failure : undefined);
				if (error.unsupported && op !== "downloadWorkQueueAttachment" && op !== "downloadConversationImage") this.missing.add(op);
				reject(error);
				finish();
				if (status === 401 || status === 421 || ["IDENTITY", "STORAGE", "OFFLINE"].includes(error.failure ?? "")) this.lost(error);
			};
			const start = () => {
				this.waiting.delete(start);
				if (this.missing.has(op)) {
					finish();
					return reject(new HostError(op, 501));
				}
				if (this.signal.aborted || signal?.aborted) return cancel();
				if (checked && !this.canDispatch(checked)) {
					finish();
					return reject(new StaleWrite(op));
				}
				if (!consume) this.active++;
				this.pending.set(id, receive);
				arm();
				try { this.port.postMessage(payload); } catch { cancel(); return; }
				dispatched?.();
			};
			this.signal.addEventListener("abort", cancel);
			signal?.addEventListener("abort", cancel);
			if (consume) start();
			else {
				this.waiting.add(start);
				this.drain();
			}
		});
	}
}
