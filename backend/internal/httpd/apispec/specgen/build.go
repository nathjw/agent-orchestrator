// Package specgen builds the code-first OpenAPI document from the Go contract
// types. It lives outside apispec because it imports the controllers (to
// reflect their request/response shapes), and controllers import apispec (for
// the 501 stub) — keeping Build here breaks that cycle. apispec only embeds and
// serves the committed openapi.yaml; specgen produces it.
package specgen

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/agentauth"
	importsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/importer"
	projectsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/project"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/sessionimport"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/systeminstall"
	workflowsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	jsonschema "github.com/swaggest/jsonschema-go"
	openapi "github.com/swaggest/openapi-go"
	"github.com/swaggest/openapi-go/openapi31"
)

// Build reflects the Go contract types and the operation registry below into
// the OpenAPI document. It is the single source of truth for the /api/v1
// contract: `cmd/genspec` writes its output to apispec/openapi.yaml (the
// committed, embedded artifact) and TestBuild_MatchesEmbedded asserts the embed
// equals fresh Build() output so the two can never drift. Schema facets live as
// struct tags on the service.*/controllers.* types; operation metadata (path,
// status codes, summaries) lives here.
//
// Every wire shape is reflected straight from where it is used at runtime — the
// request bodies, path params, and response envelopes from controllers, the
// error envelope from httpd/envelope — so the served responses and the
// generated schema share one definition each.
func Build() ([]byte, error) {
	r := openapi31.NewReflector()
	// Derive `required` from the idiomatic Go convention: a JSON field without
	// `omitempty` is required. swaggest does not infer this on its own, so the
	// structs stay clean (only description/enum tags) and this hook adds the
	// required array. nonNullableSlices drops the spurious "null" type swaggest
	// stamps on every Go slice.
	r.DefaultOptions = append(r.DefaultOptions,
		func(rc *jsonschema.ReflectContext) { rc.EnvelopNullability = true },
		jsonschema.InterceptProp(requiredFromJSONTag),
		jsonschema.InterceptProp(enumFromVocabulary),
		jsonschema.InterceptNullability(nonNullableSlices),
		jsonschema.InterceptNullability(validNullableReferenceUnions),
		// Clean component schema names (which become the generated TS type names):
		// swaggest defaults to PackageType, e.g. "ProjectProject", "EnvelopeAPIError".
		jsonschema.InterceptDefName(schemaName),
	)

	r.Spec.SetTitle("Agent Orchestrator HTTP daemon")
	r.Spec.SetVersion("0.1.0-route-shell")
	r.Spec.SetDescription("Loopback-only HTTP surface served by the Go daemon. " +
		"Generated from Go (code-first) — do not edit by hand; run `go generate ./...`.")
	r.Spec.Servers = []openapi31.Server{
		*(&openapi31.Server{URL: "http://127.0.0.1:3001"}).WithDescription("Local daemon (loopback only)"),
	}
	r.Spec.Tags = []openapi31.Tag{
		*(&openapi31.Tag{Name: "guides"}).WithDescription("Versioned, focused workflow guidance"),
		*(&openapi31.Tag{Name: "agents"}).WithDescription(
			"Supported and locally runnable agent adapters"),
		*(&openapi31.Tag{Name: "projects"}).WithDescription(
			"Project registry, configuration, and lifecycle administration"),
		*(&openapi31.Tag{Name: "sessions"}).WithDescription(
			"Agent session lifecycle and messaging"),
		*(&openapi31.Tag{Name: "automations"}).WithDescription(
			"Recurring daemon-owned session schedules and durable run history"),
		*(&openapi31.Tag{Name: "prs"}).WithDescription(
			"Pull-request actions (SCM lane)"),
		*(&openapi31.Tag{Name: "reviews"}).WithDescription(
			"Code-review runs and findings"),
		*(&openapi31.Tag{Name: "notifications"}).WithDescription(
			"Durable dashboard notifications"),
		*(&openapi31.Tag{Name: "reports"}).WithDescription(
			"Durable worker reports"),
		*(&openapi31.Tag{Name: "coordination"}).WithDescription(
			"Explicitly requested turn completion and durable caller wakeups"),
		*(&openapi31.Tag{Name: "usage"}).WithDescription(
			"Token usage telemetry for AO sessions"),
		*(&openapi31.Tag{Name: "events"}).WithDescription(
			"Server-sent CDC event stream with durable replay"),
		*(&openapi31.Tag{Name: "import"}).WithDescription(
			"Project folder validation, Git preparation and agent history import"),
		*(&openapi31.Tag{Name: "mobile"}).WithDescription(
			"Connect Mobile LAN bridge control (loopback/desktop only)"),
		*(&openapi31.Tag{Name: "browser"}).WithDescription(
			"Target-isolated desktop browser runtime (loopback only)"),
		*(&openapi31.Tag{Name: "fs"}).WithDescription(
			"Read-only filesystem browsing for remote clients"),
		*(&openapi31.Tag{Name: "system"}).WithDescription(
			"Local machine readiness checks the desktop app runs before showing the board"),
		*(&openapi31.Tag{Name: "computer-use"}).WithDescription(
			"Cua Driver computer-use integration behind Settings and the agents' computer-use tools (loopback only)"),
		*(&openapi31.Tag{Name: "link-preview"}).WithDescription(
			"Server-side unfurl of external links for the CSP-locked renderer"),
		*(&openapi31.Tag{Name: "github"}).WithDescription(
			"Local GitHub personal access token storage and repository listing"),
	}

	for _, op := range operations() {
		oc, err := r.NewOperationContext(op.method, op.path)
		if err != nil {
			return nil, fmt.Errorf("new operation %s %s: %w", op.method, op.path, err)
		}
		oc.SetID(op.id)
		oc.SetSummary(op.summary)
		oc.SetTags(op.tag)
		for _, param := range op.pathParams {
			oc.AddReqStructure(param)
		}
		if op.reqBody != nil {
			// AddReqStructure leaves requestBody.required absent, which
			// OpenAPI reads as optional. Most of these bodies are mandatory, so
			// force it — otherwise validators/generators treat the body as
			// skippable. Ops that genuinely accept an empty body opt out.
			if op.optionalReqBody {
				oc.AddReqStructure(op.reqBody)
			} else {
				oc.AddReqStructure(op.reqBody, openapi.WithCustomize(markRequestBodyRequired))
			}
		}
		for _, resp := range op.resps {
			opts := []openapi.ContentOption{openapi.WithHTTPStatus(resp.status)}
			if op.contentTypes != nil && op.contentTypes[resp.status] != "" {
				opts = append(opts, openapi.WithContentType(op.contentTypes[resp.status]))
			}
			oc.AddRespStructure(resp.body, opts...)
		}
		if err := r.AddOperation(oc); err != nil {
			return nil, fmt.Errorf("add operation %s %s: %w", op.method, op.path, err)
		}
	}

	return r.Spec.MarshalYAML()
}

// schemaName maps swaggest's default PackageType component names (e.g.
// "ProjectProject", "EnvelopeAPIError") to the clean, stable schema names that
// become the generated TypeScript type names. Every reflected type is listed
// explicitly: an unrecognised default name is returned verbatim, so a new type
// surfaces as a visibly-wrong "PackageType" name in the diff (and the drift
// test) rather than silently colliding with an existing schema via a
// TrimPrefix catch-all.
func schemaName(_ reflect.Type, defaultName string) string {
	if clean, ok := schemaNames[defaultName]; ok {
		return clean
	}
	return defaultName
}

// schemaNames is the exhaustive default→clean mapping for every type reflected
// by projectOperations(). Add an entry when a new contract type is introduced;
// the drift test fails until the spec is regenerated, which flags the gap.
var schemaNames = map[string]string{ //nolint:gosec // Public OpenAPI type names include reset-credit contracts; no credential value is stored here.
	"DomainTaskEligibility":                                "TaskEligibility",
	"DomainTaskAutoMerge":                                  "TaskAutoMergeResponse",
	"ControllersSetTaskAutoMergeRequest":                   "SetTaskAutoMergeRequest",
	"DomainTaskGroup":                                      "TaskGroup",
	"DomainTaskGroupRef":                                   "TaskGroupRef",
	"DomainTaskGroupLaunch":                                "TaskGroupLaunch",
	"ControllersCreateTaskGroupRequest":                    "CreateTaskGroupRequest",
	"ControllersRenameTaskGroupRequest":                    "RenameTaskGroupRequest",
	"ControllersSetGroupLimitRequest":                      "SetGroupLimitRequest",
	"ControllersResumeGroupRequest":                        "ResumeGroupRequest",
	"DomainTaskGroupPreview":                               "TaskGroupPreview",
	"DomainTaskGroupCost":                                  "TaskGroupCost",
	"DomainTaskGroupCostMember":                            "TaskGroupCostMember",
	"ControllersTaskGroupCostsResponse":                    "TaskGroupCostsResponse",
	"ControllersTaskGroupsResponse":                        "TaskGroupsResponse",
	"ControllersSetTaskGroupRequest":                       "SetTaskGroupRequest",
	"ControllersTaskGroupActionResponse":                   "TaskGroupActionResponse",
	"DomainTaskCostLimit":                                  "TaskCostLimitResponse",
	"DomainHarnessCostSetting":                             "HarnessCostSetting",
	"ControllersSetTaskCostLimitRequest":                   "SetTaskCostLimitRequest",
	"ControllersHarnessCostSettingsResponse":               "HarnessCostSettingsResponse",
	"ControllersSetHarnessCostSettingRequest":              "SetHarnessCostSettingRequest",
	"DomainConversationGoal":                               "ConversationGoal",
	"WorkqueueAttachmentInput":                             "WorkQueueAttachmentInput",
	"DomainWorkQueueAttachment":                            "WorkQueueAttachment",
	"ControllersWorkQueueResponse":                         "WorkQueueResponse",
	"ControllersWorkQueueCreateItemRequest":                "WorkQueueCreateItemRequest",
	"ControllersWorkQueueItemRequest":                      "WorkQueueItemRequest",
	"ControllersWorkQueueRaiseResponse":                    "WorkQueueRaiseResponse",
	"DomainAutomationDraftGrant":                           "AutomationDraftGrant",
	"DomainAutomationDraftReceipt":                         "AutomationDraftReceipt",
	"ControllersWorkQueueItemResponse":                     "WorkQueueItemResponse",
	"ControllersWorkQueueStateResponse":                    "WorkQueueStateResponse",
	"ControllersWorkQueueRunningRequest":                   "WorkQueueRunningRequest",
	"ControllersWorkQueueLaneReview":                       "WorkQueueLaneReview",
	"ControllersWorkQueueLaneUpdateRequest":                "WorkQueueLaneUpdateRequest",
	"ControllersWorkQueueLaneRequest":                      "WorkQueueLaneRequest",
	"ControllersWorkQueueLaneCreateRequest":                "WorkQueueLaneCreateRequest",
	"ControllersWorkQueueLanePauseRequest":                 "WorkQueueLanePauseRequest",
	"ControllersWorkQueueLaneConcurrencyRequest":           "WorkQueueLaneConcurrencyRequest",
	"ControllersWorkQueueLaneResponse":                     "WorkQueueLaneResponse",
	"ControllersWorkQueueRevisionRequest":                  "WorkQueueRevisionRequest",
	"ControllersWorkQueueMoveRequest":                      "WorkQueueMoveRequest",
	"ControllersWorkQueueLaunchRequest":                    "WorkQueueLaunchRequest",
	"ControllersWorkQueueInspectionResponse":               "WorkQueueInspectionResponse",
	"ControllersWorkQueueMessageRequest":                   "WorkQueueMessageRequest",
	"ControllersWorkQueueReviewView":                       "WorkQueueReviewView",
	"ControllersWorkQueueActionResponse":                   "WorkQueueActionResponse",
	"ControllersWorkQueuePresetsResponse":                  "WorkQueuePresetsResponse",
	"DomainProjectWorkQueue":                               "ProjectWorkQueue",
	"DomainWorkQueueLane":                                  "WorkQueueLane",
	"DomainWorkQueueAgent":                                 "WorkQueueAgent",
	"ControllersWorkQueueDraftEditRequest":                 "WorkQueueDraftEditRequest",
	"ControllersWorkQueueDraftEditResponse":                "WorkQueueDraftEditResponse",
	"ControllersWorkQueueDraftDeleteResponse":              "WorkQueueDraftDeleteResponse",
	"ControllersWorkQueueAgentDraftRequest":                "WorkQueueAgentDraftRequest",
	"DomainWorkQueueDependency":                            "WorkQueueDependency",
	"DomainWorkQueueItem":                                  "WorkQueueItem",
	"DomainWorkQueueItemSummary":                           "WorkQueueItemSummary",
	"DomainWorkQueueSettings":                              "WorkQueueSettings",
	"DomainAutoSpawnPause":                                 "AutoSpawnPause",
	"DomainChatExcerptSnapshot":                            "ChatExcerptSnapshot",
	"DomainChatExcerptRange":                               "ChatExcerptRange",
	"DomainChatExcerptTurnSnapshot":                        "ChatExcerptTurnSnapshot",
	"DomainChatExcerptTurnMessage":                         "ChatExcerptTurnMessage",
	"ControllersConversationFindResponse":                  "ConversationFindResponse",
	"ChatFindOccurrence":                                   "ConversationFindOccurrence",
	"ControllersAgentAccountIDParam":                       "AgentAccountIDParam",
	"ControllersAgentLoginActionRequest":                   "AgentLoginActionRequest",
	"ControllersAgentAccountLoginIDParam":                  "AgentAccountLoginIDParam",
	"ControllersAgentAccountSessionIDParam":                "AgentAccountSessionIDParam",
	"ControllersAgentAccountListQuery":                     "AgentAccountListQuery",
	"ControllersAgentAccountUsageQuery":                    "AgentAccountUsageQuery",
	"ControllersAgentAccountResponse":                      "AgentAccountResponse",
	"ControllersAgentAccountsResponse":                     "AgentAccountsResponse",
	"ControllersStartAgentAccountLoginRequest":             "StartAgentAccountLoginRequest",
	"ControllersStartAgentAccountLoginResponse":            "StartAgentAccountLoginResponse",
	"ControllersVerifyAgentAccountLoginResponse":           "VerifyAgentAccountLoginResponse",
	"ControllersConsumeAgentAccountResetCreditRequest":     "ConsumeAgentAccountResetCreditRequest",
	"ControllersConsumeAgentAccountResetCreditResponse":    "ConsumeAgentAccountResetCreditResponse",
	"ControllersAgentAccountUsageResponse":                 "AgentAccountUsageResponse",
	"ControllersAgentAccountUsageRow":                      "AgentAccountUsageRow",
	"ControllersAgentAccountUsageDay":                      "AgentAccountUsageDay",
	"ControllersAgentAccountUsageByModel":                  "AgentAccountUsageByModel",
	"ControllersSessionAgentAccountsResponse":              "SessionAgentAccountsResponse",
	"ControllersSwitchSessionAgentAccountRequest":          "SwitchSessionAgentAccountRequest",
	"DomainAgentAccountLimits":                             "AgentAccountLimits",
	"DomainAgentAccountLimitWindow":                        "AgentAccountLimitWindow",
	"DomainAgentAccountExtraUsage":                         "AgentAccountExtraUsage",
	"DomainAgentAccountActivity":                           "AgentAccountActivity",
	"DomainAwakeState":                                     "AwakeState",
	"DomainAwakeSettings":                                  "AwakeSettings",
	"DomainAwakeSession":                                   "AwakeSession",
	"DomainAwakeRule":                                      "AwakeRule",
	"DomainAwakeCondition":                                 "AwakeCondition",
	"DomainAwakeCapability":                                "AwakeCapability",
	"DomainAwakeObservation":                               "AwakeObservation",
	"DomainAwakeApplication":                               "AwakeApplication",
	"DomainStartAwakeRequest":                              "StartAwakeRequest",
	"ControllersAwakeIDParam":                              "AwakeIDParam",
	"ControllersExtendAwakeRequest":                        "ExtendAwakeRequest",
	"ControllersAwakeRulesRequest":                         "AwakeRulesRequest",
	"ControllersAwakeDownloadsRequest":                     "AwakeDownloadsRequest",
	"ControllersResolveFileReferenceResponse":              "ResolveFileReferenceResponse",
	"ControllersConversationFileReferenceRequest":          "ConversationFileReferenceRequest",
	"PortsChatFileReferenceSource":                         "ChatFileReferenceSource",
	"PortsChatMarkdownSelection":                           "ChatMarkdownSelection",
	"PortsChatFileReferenceLine":                           "ChatFileReferenceLine",
	"DomainHarnessDefault":                                 "HarnessDefault",
	"DomainAgentPreset":                                    "AgentPreset",
	"ControllersUpdatePromptGuidanceRequest":               "UpdatePromptGuidanceRequest",
	"DomainPromptGuidance":                                 "PromptGuidance",
	"ControllersUpdateGeneralAgentsRequest":                "UpdateGeneralAgentsRequest",
	"ControllersUpdateHarnessDefaultRequest":               "UpdateHarnessDefaultRequest",
	"ControllersSettingsResponse":                          "SettingsResponse",
	"ControllersDesktopWorkspaceLocationResponse":          "DesktopWorkspaceLocationResponse",
	"ControllersDesktopArtifactLocationResponse":           "DesktopArtifactLocationResponse",
	"ControllersMemoryCollectionResponse":                  "MemoryCollectionResponse",
	"ControllersManagedMemoryFileResponse":                 "ManagedMemoryFileResponse",
	"ControllersSaveMemoryRequest":                         "SaveMemoryRequest",
	"ControllersDeleteMemoryRequest":                       "DeleteMemoryRequest",
	"ControllersSyncMemoriesRequest":                       "SyncMemoriesRequest",
	"ControllersUpdateMemoryDirectoryRequest":              "UpdateMemoryDirectoryRequest",
	"ControllersUpdateSessionInterfaceRequest":             "UpdateSessionInterfaceRequest",
	"ControllersUpdateChatHibernationRequest":              "UpdateChatHibernationRequest",
	"ControllersUpdateSessionRetentionRequest":             "UpdateSessionRetentionRequest",
	"ControllersUpdateAccountHandoffRequest":               "UpdateAccountHandoffRequest",
	"ControllersConversationSnapshotResponse":              "ConversationSnapshotResponse",
	"ControllersConversationTurnResponse":                  "ConversationTurnResponse",
	"ControllersConversationUsageLimitResponse":            "ConversationUsageLimitResponse",
	"ControllersSetTurnAutoResumeRequest":                  "SetTurnAutoResumeRequest",
	"ControllersConversationTurnDiffResponse":              "ConversationTurnDiffResponse",
	"ControllersConversationDiffFileResponse":              "ConversationDiffFileResponse",
	"DomainMessagePresentationReport":                      "MessagePresentationReport",
	"DomainMessagePresentationOutput":                      "MessagePresentationOutput",
	"DomainMessagePresentation":                            "MessagePresentation",
	"DomainMessagePresentationReference":                   "MessagePresentationReference",
	"DomainMessageDelivery":                                "MessageDelivery",
	"DomainMessageResultContext":                           "MessageResultContext",
	"WorkflowPanelSetup":                                   "WorkflowPanelPreview",
	"DomainWorkflowPublisher":                              "WorkflowPublisher",
	"DomainMessageWorkflowContext":                         "MessageWorkflowContext",
	"DomainMessagePauseContext":                            "MessagePauseContext",
	"DomainMessageMetadata":                                "MessageMetadata",
	"DomainMessageIdentity":                                "MessageIdentity",
	"DomainMessagePurpose":                                 "MessagePurpose",
	"ControllersConversationMessageResponse":               "ConversationMessageResponse",
	"ControllersConversationActivityResponse":              "ConversationActivityResponse",
	"ControllersSendConversationMessageRequest":            "SendConversationMessageRequest",
	"ControllersSetChatViewRequest":                        "SetChatViewRequest",
	"ControllersConversationImageContentRequest":           "ConversationImageContentRequest",
	"ControllersConversationResourceContentRequest":        "ConversationResourceContentRequest",
	"ControllersConversationExcerptReferenceRequest":       "ConversationExcerptReferenceRequest",
	"ControllersSendConversationMessageResponse":           "SendConversationMessageResponse",
	"ControllersEditConversationMessageRequest":            "EditConversationMessageRequest",
	"ControllersEditQueuedConversationMessageRequest":      "EditQueuedConversationMessageRequest",
	"ControllersReorderQueuedConversationTurnsRequest":     "ReorderQueuedConversationTurnsRequest",
	"ControllersConversationContentSummaryResponse":        "ConversationContentSummaryResponse",
	"ControllersEditConversationMessageResponse":           "EditConversationMessageResponse",
	"ControllersActivateConversationBranchResponse":        "ActivateConversationBranchResponse",
	"ControllersCreateConversationSideChatRequest":         "CreateConversationSideChatRequest",
	"ControllersCreateConversationSideChatResponse":        "CreateConversationSideChatResponse",
	"ControllersSideChatListResponse":                      "SideChatListResponse",
	"ControllersSideChatSnapshotResponse":                  "SideChatSnapshotResponse",
	"ControllersSendSideQuestionRequest":                   "SendSideQuestionRequest",
	"ControllersSideQuestionResponse":                      "SideQuestionResponse",
	"ControllersSideLabelRequest":                          "SideLabelRequest",
	"ControllersSideSettingsRequest":                       "SideSettingsRequest",
	"ControllersSideDraftRequest":                          "SideDraftRequest",
	"ControllersSideDraftResponse":                         "SideDraftResponse",
	"ControllersSideChatLaunchClaimRequest":                "SideChatLaunchClaimRequest",
	"ControllersSideChatLaunchState":                       "SideChatLaunchState",
	"ChatSideRecoveryRecord":                               "SideRecoveryRecord",
	"ChatSideRecoveryTurn":                                 "SideRecoveryTurn",
	"DomainSideConversation":                               "SideConversation",
	"DomainSideTurn":                                       "SideTurn",
	"DomainSideContent":                                    "SideContent",
	"DomainSideMessage":                                    "SideMessage",
	"DomainSideActivity":                                   "SideActivity",
	"DomainSideDecision":                                   "SideDecision",
	"DomainSideInput":                                      "SideInput",
	"DomainSideSnapshot":                                   "SideSnapshot",
	"ControllersConversationBranchPointResponse":           "ConversationBranchPointResponse",
	"ControllersConversationBranchMaterializationResponse": "ConversationBranchMaterializationResponse",
	"ControllersResolveConversationApprovalRequest":        "ResolveConversationApprovalRequest",
	"ControllersResolveConversationInputRequest":           "ResolveConversationInputRequest",
	"ControllersConversationModelEffortResponse":           "ConversationModelEffortResponse",
	"ControllersChangeConversationModelEffortRequest":      "ChangeConversationModelEffortRequest",
	"ControllersConversationModelsResponse":                "ConversationModelsResponse",
	"ControllersConversationModelResponse":                 "ConversationModelResponse",
	"ControllersConversationApprovalPolicy":                "ConversationApprovalPolicy",
	"ControllersConversationApprovalLimits":                "ConversationApprovalLimits",
	"ControllersConversationConfigOptionsResponse":         "ConversationConfigOptionsResponse",
	"ControllersConversationConfigOptionResponse":          "ConversationConfigOptionResponse",
	"ControllersConversationConfigChoiceResponse":          "ConversationConfigChoiceResponse",
	"ControllersSetConversationConfigOptionRequest":        "SetConversationConfigOptionRequest",
	"ControllersConversationSkillsResponse":                "ConversationSkillsResponse",
	"ControllersConversationSkillResponse":                 "ConversationSkillResponse",
	"ControllersConversationTurnSettingsPayload":           "ConversationTurnSettingsPayload",
	"ControllersConversationUsagePayload":                  "ConversationUsagePayload",
	"ControllersConversationRateLimitsPayload":             "ConversationRateLimitsPayload",
	"ControllersConversationPlanResponse":                  "ConversationPlanResponse",
	"ControllersConversationPlanStepResponse":              "ConversationPlanStepResponse",
	"ControllersConversationModelReroutePayload":           "ConversationModelReroutePayload",
	"ControllersConversationAccountPayload":                "ConversationAccountPayload",
	"ControllersConversationThreadStatePayload":            "ConversationThreadStatePayload",
	"ControllersConversationMCPServerPayload":              "ConversationMCPServerPayload",
	"ControllersReloadConversationMCPServersResponse":      "ReloadConversationMCPServersResponse",
	"ControllersCompactConversationResponse":               "CompactConversationResponse",
	"ControllersPrewarmChatAgentResponse":                  "PrewarmChatAgentResponse",
	"ControllersUnavailableChatAgentsResponse":             "UnavailableChatAgentsResponse",
	"ControllersUnavailableChatAgent":                      "UnavailableChatAgent",
	"ControllersChatPermissionModesResponse":               "ChatPermissionModesResponse",
	"ControllersChatAgentPermissionModes":                  "ChatAgentPermissionModes",
	"ControllersProviderSwitchResponse":                    "ProviderSwitchResponse",
	"ControllersProviderSwitchRequest":                     "ProviderSwitchRequest",
	"ControllersSessionHistoryQuery":                       "SessionHistoryQuery",
	"DomainHandoffTurn":                                    "SessionHistoryTurn",
	"ControllersSessionHistoryResponse":                    "SessionHistoryResponse",
	"ControllersRollbackConversationRequest":               "RollbackConversationRequest",
	"ControllersRollbackConversationResponse":              "RollbackConversationResponse",
	"ControllersRollbackPreviewResponse":                   "RollbackPreviewResponse",
	"ControllersRollbackFileChange":                        "RollbackFileChange",
	"ControllersRetryTurnResponse":                         "RetryTurnResponse",
	"ControllersSetConversationTitleRequest":               "SetConversationTitleRequest",
	"ControllersSetConversationTitleResponse":              "SetConversationTitleResponse",
	"ControllersSteerConversationRequest":                  "SteerConversationRequest",
	"ControllersPublishRenderRequest":                      "PublishRenderRequest",
	"ControllersPublishRenderResponse":                     "PublishRenderResponse",
	"ControllersSaveRenderArtifactRequest":                 "SaveRenderArtifactRequest",
	"ControllersSaveRenderArtifactResponse":                "SaveRenderArtifactResponse",
	"ControllersSteerConversationResponse":                 "SteerConversationResponse",
	"ControllersSteerOrSendConversationResponse":           "SteerOrSendConversationResponse",
	"ControllersPromoteQueuedTurnResponse":                 "PromoteQueuedTurnResponse",
	"DomainCheckpointCompaction":                           "AutomationCheckpointCompaction",
	"DomainConversationCheckpointRef":                      "AutomationConversationCheckpointRef",
	"DomainCheckpointRef":                                  "AutomationCheckpointRef",
	"ControllersAutomationCheckpointParam":                 "AutomationCheckpointParam",
	"ControllersAutomationCheckpointResponse":              "AutomationCheckpointResponse",
	"ControllersAutomationCheckpointPreviewResponse":       "AutomationCheckpointPreviewResponse",
	"ControllersAutomationRepositoryResponse":              "AutomationRepositoryResponse",
	"DomainAutomationTrigger":                              "AutomationTrigger",
	"DomainEventPredicate":                                 "EventPredicate",
	"DomainEventValue":                                     "EventValue",
	"DomainEventField":                                     "EventField",
	"ControllersDiscoverLinearRequest":                     "DiscoverLinearRequest",
	"DomainLinearDiscovery":                                "LinearDiscovery",
	"DomainLinearChoice":                                   "LinearChoice",
	"ControllersDiscoverWorkflowsRequest":                  "DiscoverWorkflowsRequest",
	"DomainWorkflowRepository":                             "WorkflowRepository",
	"DomainWorkflowChoice":                                 "WorkflowChoice",
	"DomainWorkflowDiscovery":                              "WorkflowDiscovery",
	"DomainEventSource":                                    "EventSource",
	"DomainSourceEvent":                                    "SourceEvent",
	"DomainEventCatalogEntry":                              "EventCatalogEntry",
	"DomainSourceHealth":                                   "SourceHealth",
	"DomainEventDecision":                                  "EventDecision",
	"DomainEventCheck":                                     "EventCheck",
	"ControllersAutomationSourcesResponse":                 "AutomationSourcesResponse",
	"ControllersTestSourceRequest":                         "TestSourceRequest",
	"ControllersResyncSourceRequest":                       "ResyncSourceRequest",
	"ControllersPreviewEventsRequest":                      "PreviewEventsRequest",
	"ControllersPreviewEventsResponse":                     "PreviewEventsResponse",
	"ControllersAutomationChecksResponse":                  "AutomationChecksResponse",
	"ControllersAutomationAgentResponse":                   "AutomationAgentResponse",
	"ControllersAutomationRunIDParam":                      "AutomationRunIDParam",
	"ControllersAutomationArtifactResponse":                "AutomationArtifactResponse",
	"ControllersAutomationTurnResponse":                    "AutomationTurnResponse",
	"ControllersAutomationRunDetailResponse":               "AutomationRunDetailResponse",
	"ControllersAutomationCapabilitiesResponse":            "AutomationCapabilitiesResponse",
	"ControllersAutomationCronCapabilities":                "AutomationCronCapabilities",
	"ControllersPreviewAutomationRequest":                  "PreviewAutomationRequest",
	"ControllersPreviewAutomationResponse":                 "PreviewAutomationResponse",
	"ControllersAutomationVersionResponse":                 "AutomationVersionResponse",
	"ControllersListAutomationVersionsResponse":            "ListAutomationVersionsResponse",
	"ControllersAutomationIDParam":                         "AutomationIDParam",
	"ControllersListAutomationsQuery":                      "ListAutomationsQuery",
	"ControllersListAutomationRunsQuery":                   "ListAutomationRunsQuery",
	"ControllersCreateAutomationRequest":                   "CreateAutomationRequest",
	"ControllersUpdateAutomationRequest":                   "UpdateAutomationRequest",
	"ControllersAutomationControlRequest":                  "AutomationControlRequest",
	"ControllersAutomationControlResponse":                 "AutomationControlResponse",
	"ControllersAutomationRetryResponse":                   "AutomationRetryResponse",
	"ControllersAutomationRunSummaryResponse":              "AutomationRunSummaryResponse",
	"ControllersAutomationResponse":                        "AutomationResponse",
	"ControllersAutomationEnvelope":                        "AutomationEnvelope",
	"ControllersListAutomationsResponse":                   "ListAutomationsResponse",
	"ControllersAutomationRunResponse":                     "AutomationRunResponse",
	"ControllersListAutomationRunsResponse":                "ListAutomationRunsResponse",
	// httpd/envelope
	"EnvelopeAPIError": "APIError",
	// domain
	"DomainProjectID":                 "ProjectID",
	"DomainSessionID":                 "SessionID",
	"DomainIssueID":                   "IssueID",
	"DomainSession":                   "Session",
	"DomainSessionProvisionStep":      "SessionProvisionStep",
	"DomainSessionBranchState":        "SessionBranchState",
	"DomainProjectConfig":             "ProjectConfig",
	"DomainTrackerIntakeConfig":       "TrackerIntakeConfig",
	"ControllersTriggerReviewRequest": "TriggerReviewRequest",
	"DomainContainerReapConfig":       "ContainerReapConfig",
	"DomainAgentConfig":               "AgentConfig",
	"DomainRoleOverride":              "RoleOverride",
	// httpd/controllers (wire envelopes)
	"ControllersListProjectsResponse":                     "ListProjectsResponse",
	"ControllersProjectResponse":                          "ProjectResponse",
	"ControllersClonePrepareStreamEvent":                  "ClonePrepareStreamEvent",
	"ControllersAgentIDParam":                             "AgentIDParam",
	"ControllersCodexAccountIDParam":                      "CodexAccountIDParam",
	"ControllersCodexAccountLoginIDParam":                 "CodexAccountLoginIDParam",
	"ControllersGetProjectResponse":                       "ProjectGetResponse",
	"ControllersProjectOrDegraded":                        "ProjectOrDegraded",
	"ControllersListSessionsQuery":                        "ListSessionsQuery",
	"ControllersListDirsQuery":                            "ListDirsQuery",
	"ControllersListDirsResponse":                         "ListDirsResponse",
	"ControllersFSEntry":                                  "FSEntry",
	"ControllersCleanupSessionsQuery":                     "CleanupSessionsQuery",
	"ControllersListSessionsResponse":                     "ListSessionsResponse",
	"ControllersSessionArchiveSummary":                    "SessionArchiveSummary",
	"ControllersSpawnSessionRequest":                      "SpawnSessionRequest",
	"ControllersSpawnSessionResponse":                     "SpawnSessionResponse",
	"ControllersSessionResponse":                          "SessionResponse",
	"ControllersSessionArtifactView":                      "SessionArtifact",
	"ControllersSetSessionMergePolicyRequest":             "SetSessionMergePolicyRequest",
	"ControllersSetSessionMergePolicyResponse":            "SetSessionMergePolicyResponse",
	"ControllersSetSessionAutoInjectReviewRequest":        "SetSessionAutoInjectReviewRequest",
	"ControllersSetSessionAutoInjectReviewResponse":       "SetSessionAutoInjectReviewResponse",
	"ControllersSetSessionAutoInjectCIRequest":            "SetSessionAutoInjectCIRequest",
	"ControllersSetSessionAutoInjectCIResponse":           "SetSessionAutoInjectCIResponse",
	"ControllersRenameSessionRequest":                     "RenameSessionRequest",
	"DomainTaskReviewerSettings":                          "TaskReviewerSettings",
	"DomainTaskReviewer":                                  "TaskReviewer",
	"ControllersSetSessionReviewerRequest":                "SetSessionReviewerRequest",
	"ControllersRenameSessionResponse":                    "RenameSessionResponse",
	"ControllersRestoreSessionResponse":                   "RestoreSessionResponse",
	"ControllersExitAgentResponse":                        "ExitAgentResponse",
	"SessionManagerStopAgentsSelection":                   "StopAgentsRequest",
	"SessionStopAgentsResult":                             "StopAgentsResponse",
	"SessionStoppedAgent":                                 "StoppedAgent",
	"ControllersResumeAgentResponse":                      "ResumeAgentResponse",
	"ControllersStartSessionInterfaceTransitionRequest":   "StartSessionInterfaceTransitionRequest",
	"ControllersSessionInterfaceTransitionView":           "SessionInterfaceTransition",
	"ControllersSessionInterfaceTransitionStatusResponse": "SessionInterfaceTransitionStatusResponse",
	"ControllersTaskAgentsResponse":                       "TaskAgentsResponse",
	"ControllersTaskAgentActionRequest":                   "TaskAgentActionRequest",
	"ControllersTaskAgentTerminalHistoryResponse":         "TaskAgentTerminalHistoryResponse",
	"ControllersTaskUsageResponse":                        "TaskUsageResponse",
	"SessioninsightsTaskUsage":                            "TaskUsage",
	"ControllersSessionContextResponse":                   "SessionContextResponse",
	"ControllersChatCostsResponse":                        "ChatCostsResponse",
	"SessioninsightsChatTurnCost":                         "ChatTurnCost",
	"SessioninsightsChatCostInterval":                     "ChatCostInterval",
	"ControllersSessionTimelineResponse":                  "SessionTimelineResponse",
	"DomainInspectionTimelineItem":                        "InspectionTimelineItem",
	"SessioninsightsUsagePoint":                           "InspectionUsagePoint",
	"DomainNativeContextSnapshot":                         "NativeContextSnapshot",
	"DomainContextSource":                                 "ContextSource",
	"ControllersSessionCostResponse":                      "SessionCostResponse",
	"ControllersStartSessionInterfaceTransitionResponse":  "StartSessionInterfaceTransitionResponse",
	"ControllersCancelSessionInterfaceTransitionResponse": "CancelSessionInterfaceTransitionResponse",
	"ControllersInterfaceTransitionNoticeAckResponse":     "AcknowledgeSessionInterfaceTransitionNoticeResponse",
	"ControllersCleanupSessionsResponse":                  "CleanupSessionsResponse",
	"ControllersCleanupSkippedSession":                    "CleanupSkippedSession",
	"ControllersWorkspaceFileQuery":                       "WorkspaceFileQuery",
	"ControllersArtifactFileQuery":                        "ArtifactFileQuery",
	"ControllersArtifactFileResponse":                     "ArtifactFileResponse",
	"ControllersUpdateArtifactFileRequest":                "UpdateArtifactFileRequest",
	"ControllersGitHubStatusResponse":                     "GitHubStatusResponse",
	"ControllersArtifactVersionQuery":                     "ArtifactVersionQuery",
	"ControllersArtifactVersionSummary":                   "ArtifactVersionSummary",
	"ControllersListArtifactVersionsResponse":             "ListArtifactVersionsResponse",
	"ControllersArtifactVersionResponse":                  "ArtifactVersionResponse",
	"ControllersRestoreArtifactVersionRequest":            "RestoreArtifactVersionRequest",
	"ControllersSyncArtifactVersionsRequest":              "SyncArtifactVersionsRequest",
	"DomainArtifactReference":                             "ArtifactReference",
	"ControllersRegisterArtifactsRequest":                 "RegisterArtifactsRequest",
	"ControllersRegisterArtifactsResponse":                "RegisterArtifactsResponse",
	"ControllersPRFileQuery":                              "PRFileQuery",
	"ControllersPRFileRevisionQuery":                      "PRFileRevisionQuery",
	"ControllersUpdateWorkspaceFileRequest":               "UpdateWorkspaceFileRequest",
	"ControllersWorkspaceFileBlobQuery":                   "WorkspaceFileBlobQuery",
	"ControllersWorkspaceFileRevisionQuery":               "WorkspaceFileRevisionQuery",
	"ControllersWorkspaceSearchQuery":                     "WorkspaceSearchQuery",
	"ControllersStageSessionAttachmentsRequest":           "StageSessionAttachmentsRequest",
	"ControllersStageSessionAttachmentsResponse":          "StageSessionAttachmentsResponse",
	"ControllersAttachmentInput":                          "AttachmentInput",
	"ControllersListWorkspacePathsResponse":               "ListWorkspacePathsResponse",
	"ControllersListWorkspaceFilesResponse":               "ListWorkspaceFilesResponse",
	"ControllersWorkspaceManifestResponse":                "WorkspaceManifestResponse",
	"ControllersWorkspaceHistoryResponse":                 "WorkspaceHistoryResponse",
	"ControllersWorkspaceHistoryQuery":                    "WorkspaceHistoryQuery",
	"ControllersWorkspaceViewResponse":                    "WorkspaceViewResponse",
	"ControllersWorkspaceCommitSelectionRequest":          "WorkspaceCommitSelectionRequest",
	"ControllersWorkspaceCommitSelectionResponse":         "WorkspaceCommitSelectionResponse",
	"ControllersWorkspaceCommitConflictResponse":          "WorkspaceCommitConflictResponse",
	"ControllersWorkspaceBranchesResponse":                "WorkspaceBranchesResponse",
	"ControllersWorkspaceBranchResponse":                  "WorkspaceBranchResponse",
	"ControllersListPRFilesResponse":                      "ListPRFilesResponse",
	"ControllersWorkspaceFileSummary":                     "WorkspaceFileSummary",
	"ControllersWorkspaceFileSections":                    "WorkspaceFileSections",
	"ControllersWorkspaceCommitSummary":                   "WorkspaceCommitSummary",
	"ControllersWorkspaceSummary":                         "WorkspaceSummary",
	"ControllersEnsureCodexAccountsRequest":               "EnsureCodexAccountsRequest",
	"ControllersConsumeCodexAccountResetCreditRequest":    "ConsumeCodexAccountResetCreditRequest",
	"ControllersCodexAccountsResponse":                    "CodexAccountsResponse",
	"ControllersCodexDeviceReconciliationResponse":        "CodexDeviceReconciliationResponse",
	"ControllersCodexAccountResponse":                     "CodexAccountResponse",
	"ControllersCodexAuthenticationResponse":              "CodexAuthenticationResponse",
	"ControllersCodexAccountCapacityResponse":             "CodexAccountCapacityResponse",
	"ControllersCodexCapacityBucketResponse":              "CodexCapacityBucketResponse",
	"ControllersCodexCapacityWindowResponse":              "CodexCapacityWindowResponse",
	"ControllersCodexResetCreditsSummaryResponse":         "CodexResetCreditsSummaryResponse",
	"ControllersCodexAccountUsageSummaryResponse":         "CodexAccountUsageSummaryResponse",
	"ControllersCodexCapabilityObservationResponse":       "CodexCapabilityObservationResponse",
	"ControllersCodexAccountCapabilitiesResponse":         "CodexAccountCapabilitiesResponse",
	"ControllersCodexAccountLoginResponse":                "CodexAccountLoginResponse",
	"ControllersCodexActiveLoginResponse":                 "CodexActiveLoginResponse",
	"ControllersCodexAccountSwitchResponse":               "CodexAccountSwitchResponse",
	"ControllersCodexAccountSwitchPhase":                  "CodexAccountSwitchPhase",
	"ControllersStartCodexAccountSwitchRequest":           "StartCodexAccountSwitchRequest",
	"ControllersCodexAccountSwitchIDParam":                "CodexAccountSwitchIDParam",
	"DomainCodexCapacitySummary":                          "CodexCapacitySummary",
	"ControllersWorkspaceFileResponse":                    "WorkspaceFileResponse",
	"ControllersWorkspaceDiffRequest":                     "WorkspaceDiffRequest",
	"ControllersWorkspaceDiffDeferredResponse":            "WorkspaceDiffDeferredResponse",
	"ControllersWorkspaceDiffErrorResponse":               "WorkspaceDiffErrorResponse",
	"ControllersWorkspaceDiffGroupResponse":               "WorkspaceDiffGroupResponse",
	"ControllersWorkspaceDiffsResponse":                   "WorkspaceDiffsResponse",
	"ControllersWorkspaceFileRevisionResponse":            "WorkspaceFileRevisionResponse",
	"ControllersWorkspaceFileSearchResultResponse":        "WorkspaceFileSearchResultResponse",
	"ControllersWorkspaceFileSearchResponse":              "WorkspaceFileSearchResponse",
	"ControllersWorkspaceContentSearchHitResponse":        "WorkspaceContentSearchHitResponse",
	"ControllersWorkspaceContentSearchResponse":           "WorkspaceContentSearchResponse",
	"ControllersConversationSearchHitResponse":            "ConversationSearchHitResponse",
	"ControllersConversationSearchResponse":               "ConversationSearchResponse",
	"ControllersWorkspaceResolveQuery":                    "WorkspaceResolveQuery",
	"ControllersSessionMemoryContextResponse":             "SessionMemoryContextResponse",
	"ControllersMemoryFileResponse":                       "MemoryFileResponse",
	"ControllersWorkspacePathResolutionResponse":          "WorkspacePathResolutionResponse",
	"ControllersLinkedWorkspaceFilesResponse":             "LinkedWorkspaceFilesResponse",
	"ControllersWorkspaceTreeQuery":                       "WorkspaceTreeQuery",
	"ControllersListWorkspaceTreeResponse":                "ListWorkspaceTreeResponse",
	"ControllersWorkspaceTreeEntry":                       "WorkspaceTreeEntry",
	"ControllersListEditorsResponse":                      "ListEditorsResponse",
	"ControllersEditorSummary":                            "EditorSummary",
	"ControllersOpenSessionEditorRequest":                 "OpenSessionEditorRequest",
	"ControllersOpenSessionEditorResponse":                "OpenSessionEditorResponse",
	"ControllersKillSessionResponse":                      "KillSessionResponse",
	"ControllersRollbackSessionResponse":                  "RollbackSessionResponse",
	"ControllersDeleteSessionResponse":                    "DeleteSessionResponse",
	"ControllersSendSessionMessageRequest":                "SendSessionMessageRequest",
	"ControllersSendSessionMessageResponse":               "SendSessionMessageResponse",
	"ControllersDelegateTaskRequest":                      "DelegateTaskRequest",
	"ControllersDelegateTaskResponse":                     "DelegateTaskResponse",
	"ControllersPrepareTaskResponse":                      "PrepareTaskResponse",
	"ControllersClaimPRResponse":                          "ClaimPRResponse",
	"ControllersClaimPRRequest":                           "ClaimPRRequest",
	"ControllersSessionPRFacts":                           "SessionPRFacts",
	"ControllersSessionPRSummary":                         "SessionPRSummary",
	"ControllersSessionPRLabel":                           "SessionPRLabel",
	"ControllersSessionPRRequestedReviewer":               "SessionPRRequestedReviewer",
	"ControllersSessionPRCommit":                          "SessionPRCommit",
	"ControllersSessionPRThread":                          "SessionPRThread",
	"ControllersSessionPRComment":                         "SessionPRComment",
	"ControllersSessionPRReference":                       "SessionPRReference",
	"ControllersSessionPRCISummary":                       "SessionPRCISummary",
	"ControllersSessionPRFailingCheck":                    "SessionPRFailingCheck",
	"ControllersSessionPRCheck":                           "SessionPRCheck",
	"ControllersSessionPRReviewSummary":                   "SessionPRReviewSummary",
	"ControllersSessionPRReviewEntry":                     "SessionPRReviewEntry",
	"ControllersSessionPRUnresolvedReviewer":              "SessionPRUnresolvedReviewer",
	"ControllersSessionPRReviewCommentLink":               "SessionPRReviewCommentLink",
	"ControllersSessionPRMergeabilitySummary":             "SessionPRMergeabilitySummary",
	"ControllersSessionPRConflictFile":                    "SessionPRConflictFile",
	"ControllersListSessionPRsResponse":                   "ListSessionPRsResponse",
	"ControllersSetActivityRequest":                       "SetActivityRequest",
	"ControllersSetActivityResponse":                      "SetActivityResponse",
	"ControllersSetReviewActivityRequest":                 "SetReviewActivityRequest",
	"ControllersSetReviewActivityResponse":                "SetReviewActivityResponse",
	"ControllersSpawnOrchestratorRequest":                 "SpawnOrchestratorRequest",
	"ControllersSpawnOrchestratorResponse":                "SpawnOrchestratorResponse",
	"ControllersOrchestratorResponse":                     "OrchestratorResponse",
	"AgentInventory":                                      "ListAgentsResponse",
	"AgentInfo":                                           "AgentInfo",
	"AgentProbeResult":                                    "ProbeAgentResponse",
	"AgentReadiness":                                      "AgentReadinessResponse",
	"ControllersEnsureAgentReadinessRequest":              "EnsureAgentReadinessRequest",
	"DomainAgentReadinessSnapshot":                        "AgentReadinessSnapshot",
	"DomainAgentInstallationObservation":                  "AgentInstallationObservation",
	"DomainAgentAuthDiagnostic":                           "AgentAuthDiagnostic",
	"DomainAgentAccountIdentity":                          "AgentAccountIdentity",
	"DomainAgentAuthenticationObservation":                "AgentAuthenticationObservation",
	// service/systemcheck: "SystemcheckReport" is a generic default name that
	// reads like an internal type, not a wire response — rename to match the
	// endpoint it serves, same treatment as AgentInventory above.
	"SystemcheckReport":             "SystemRequirementsResponse",
	"SystemcheckRequirement":        "SystemRequirement",
	"ControllersInstallTargetParam": "InstallTargetParam",
	// service/systeminstall: Job backs both StartInstallResponse and
	// InstallStatusResponse (they're the same Go type), so it reflects to one
	// shared component — name it after the domain concept, not either alias.
	"SysteminstallJob":                            "InstallJob",
	"SysteminstallProgress":                       "InstallProgress",
	"SysteminstallAgentPlan":                      "AgentInstallPlan",
	"SysteminstallAgentInstallMethod":             "AgentInstallMethod",
	"ControllersAgentInstallerCatalogResponse":    "AgentInstallerCatalogResponse",
	"ControllersStartAgentInstallRequest":         "StartAgentInstallRequest",
	"ControllersAgentInstallJobsResponse":         "AgentInstallJobsResponse",
	"AgentauthAction":                             "AgentAuthAction",
	"AgentauthPlan":                               "AgentAuthPlan",
	"ControllersListAgentAuthPlansResponse":       "ListAgentAuthPlansResponse",
	"ControllersStartAgentAuthResponse":           "StartAgentAuthResponse",
	"ControllersStartAgentUILoginRequest":         "StartAgentUILoginRequest",
	"ControllersSubmitAgentUILoginCodeRequest":    "SubmitAgentUILoginCodeRequest",
	"AgentauthLoginMethod":                        "AgentLoginMethod",
	"AgentauthLoginSnapshot":                      "AgentLoginSnapshot",
	"AgentauthProviderKey":                        "ProviderKey",
	"ProviderkeysCheckResult":                     "ProviderKeyCheck",
	"ControllersProviderKeyNameParam":             "ProviderKeyNameParam",
	"ControllersListProviderKeysResponse":         "ListProviderKeysResponse",
	"ControllersSaveProviderKeyRequest":           "SaveProviderKeyRequest",
	"ControllersCheckProviderKeyRequest":          "CheckProviderKeyRequest",
	"ControllersRecordAgentSignInResponse":        "RecordAgentSignInResponse",
	"PortsAgentModelCatalog":                      "AgentModelsResponse",
	"PortsAgentModelInfo":                         "AgentModelInfo",
	"ControllersListNotificationsQuery":           "ListNotificationsQuery",
	"ControllersNotificationStreamQuery":          "NotificationStreamQuery",
	"ControllersNotificationIDParam":              "NotificationIDParam",
	"ControllersNotificationTarget":               "NotificationTarget",
	"ControllersNotificationResponse":             "NotificationResponse",
	"ControllersInboxResponse":                    "InboxResponse",
	"WorkflowInboxEntry":                          "InboxEntry",
	"ControllersListNotificationsResponse":        "ListNotificationsResponse",
	"ControllersMarkNotificationReadRequest":      "MarkNotificationReadRequest",
	"ControllersNotificationEnvelope":             "NotificationEnvelope",
	"ControllersMarkAllNotificationsReadRequest":  "MarkAllNotificationsReadRequest",
	"ControllersMarkAllNotificationsReadResponse": "MarkAllNotificationsReadResponse",
	"ControllersCreateReportRequest":              "CreateReportRequest",
	"ControllersReportOutputRequest":              "ReportOutputRequest",
	"ControllersCreateReportResponse":             "CreateReportResponse",
	"ControllersReportOutputResponse":             "ReportOutputResponse",
	"ControllersReportResponse":                   "ReportResponse",
	"ControllersListReportsResponse":              "ListReportsResponse",
	"ControllersSubmitCoordinationRequest":        "SubmitCoordinationRequest",
	"ControllersCoordinationWorkResponse":         "CoordinationWorkResponse",
	"ControllersListCoordinationWorkResponse":     "ListCoordinationWorkResponse",
	"DomainCoordinationWork":                      "CoordinationWork",
	"DomainCoordinationCallback":                  "CoordinationCallback",
	"DomainCoordinationArtifact":                  "CoordinationArtifact",
	"DomainCoordinationDependency":                "CoordinationDependency",
	"ControllersCooperativePauseRequest":          "CooperativePauseRequest",
	"ControllersCooperativePauseAction":           "CooperativePauseAction",
	"ControllersCooperativePauseResponse":         "CooperativePauseResponse",
	"DomainCooperativePause":                      "CooperativePause",
	"ControllersCoordinationProgressRequest":      "CoordinationProgressRequest",
	"ControllersCoordinationProgressResponse":     "CoordinationProgressResponse",
	"ControllersCoordinationResultResponse":       "CoordinationResultResponse",
	"ControllersCoordinationJoinRequest":          "CoordinationJoinRequest",
	"ControllersCoordinationSpawnRequest":         "CoordinationSpawnSpec",
	"ControllersClearNotificationsResponse":       "ClearNotificationsResponse",
	"ControllersUsageHookMetadata":                "UsageHookMetadata",
	"ControllersListUsageSessionsQuery":           "ListUsageSessionsQuery",
	"ControllersUsageLimitHistoryRequest":         "UsageLimitHistoryRequest",
	"ControllersUsageLimitHistoryResponse":        "UsageLimitHistoryResponse",
	"ControllersUsageLimitWindowsQuery":           "UsageLimitWindowsQuery",
	"ControllersUsageLimitWindowsResponse":        "UsageLimitWindowsResponse",
	"DomainUsageLimitLogin":                       "UsageLimitLogin",
	"DomainUsageLimitSpan":                        "UsageLimitSpan",
	"DomainUsageLimitPoint":                       "UsageLimitPoint",
	"ControllersUsageReportQuery":                 "UsageReportQuery",
	"ControllersUsageReportResponse":              "UsageReportResponse",
	"ControllersUsageReportRowResponse":           "UsageReportRowResponse",
	"ControllersUsageReportSessionResponse":       "UsageReportSessionResponse",
	"ControllersEstimatedCostResponse":            "EstimatedCostResponse",
	"ControllersCompactSessionUsageResponse":      "CompactSessionUsageResponse",
	"ControllersListSessionMemoryResponse":        "ListSessionMemoryResponse",
	"ControllersSessionMemoryResponse":            "SessionMemoryResponse",
	"ControllersSessionMemoryProcessResponse":     "SessionMemoryProcessResponse",
	"ControllersSystemMemoryResponse":             "SystemMemoryResponse",
	"ControllersAppMemoryResponse":                "AppMemoryResponse",
	"ControllersMemoryPressureResponse":           "MemoryPressureResponse",
	"ControllersSessionActivityResponse":          "SessionActivityResponse",
	"ControllersSessionStepResponse":              "SessionStepResponse",
	"ControllersListCompactSessionUsageResponse":  "ListCompactSessionUsageResponse",
	// httpd/controllers — standalone shell terminal wire envelopes
	"ControllersShellTerminalHandleIDParam":            "ShellTerminalHandleIDParam",
	"ControllersOpenShellTerminalRequest":              "OpenShellTerminalRequest",
	"ControllersUpdateShellTerminalRequest":            "UpdateShellTerminalRequest",
	"ControllersShellTerminalResponse":                 "ShellTerminalResponse",
	"ControllersListShellTerminalsResponse":            "ListShellTerminalsResponse",
	"ControllersTerminalShellResponse":                 "TerminalShellResponse",
	"ControllersTerminalShellsResponse":                "TerminalShellsResponse",
	"ControllersTerminalShellCheckResponse":            "TerminalShellCheckResponse",
	"ControllersShellTerminalEnvelope":                 "ShellTerminalEnvelope",
	"ControllersOpenCodexAccountLoginTerminalResponse": "OpenCodexAccountLoginTerminalResponse",
	"ControllersCodexAccountLoginTerminalResponse":     "CodexAccountLoginTerminalResponse",
	// httpd/controllers — project cue wire envelopes
	"ControllersCueIDParam":           "CueIDParam",
	"ControllersCueProjectIDParam":    "CueProjectIDParam",
	"ControllersCueDefinitionRequest": "CueDefinitionRequest",
	"ControllersCueResponse":          "CueResponse",
	"ControllersListCuesResponse":     "ListCuesResponse",
	"ControllersInvokeCueRequest":     "InvokeCueRequest",
	"ControllersInvokeCueResponse":    "InvokeCueResponse",
	"ControllersCueEnvelope":          "CueEnvelope",
	// httpd/controllers — PR wire envelopes
	"ControllersMergePRRequest":             "MergePRRequest",
	"ControllersPRStackLayerResponse":       "PRStackLayerResponse",
	"ControllersPRStackResponse":            "PRStackResponse",
	"ControllersPRStackParentResponse":      "PRStackParentResponse",
	"ControllersPRStackQuery":               "PRStackQuery",
	"ControllersGetPRStackResponse":         "GetPRStackResponse",
	"ControllersAddPRToStackRequest":        "AddPRToStackRequest",
	"ControllersLoadPRDetailsRequest":       "LoadPRDetailsRequest",
	"ControllersPRStackHead":                "PRStackHead",
	"ControllersMergePRStackRequest":        "MergePRStackRequest",
	"ControllersMergePRStackResponse":       "MergePRStackResponse",
	"ControllersMergePRResponse":            "MergePRResponse",
	"ControllersResolveCommentsRequest":     "ResolveCommentsRequest",
	"ControllersResolveCommentsResponse":    "ResolveCommentsResponse",
	"ControllersChangePRStateRequest":       "ChangePRStateRequest",
	"ControllersChangePRStateResponse":      "ChangePRStateResponse",
	"ControllersPostPRCommentRequest":       "PostPRCommentRequest",
	"ControllersPostPRCommentResponse":      "PostPRCommentResponse",
	"ControllersPRCommentAttachment":        "PRCommentAttachment",
	"ControllersPRAttachmentAccessResponse": "PRAttachmentAccessResponse",
	// httpd/controllers — review wire envelopes
	"ControllersListReviewsResponse":   "ListReviewsResponse",
	"ControllersReviewRunResponse":     "ReviewRunResponse",
	"ControllersTriggerReviewResponse": "TriggerReviewResponse",
	"ControllersCancelReviewResponse":  "CancelReviewResponse",
	"ControllersKillReviewResponse":    "KillReviewResponse",
	"ControllersRestoreReviewResponse": "RestoreReviewResponse",
	"ControllersSubmitReviewItem":      "SubmitReviewItem",
	"ControllersSubmitReviewInput":     "SubmitReviewInput",
	// domain review entities
	"DomainReviewRun":                  "ReviewRun",
	"DomainReviewTarget":               "ReviewTarget",
	"DomainReviewRequest":              "ReviewRequest",
	"ReviewPRReviewState":              "PRReviewState",
	"SessionimportCandidate":           "SessionImportCandidate",
	"SessionimportPreview":             "SessionImportPreview",
	"SessionimportResult":              "SessionImportResult",
	"ControllersSessionImportRequest":  "SessionImportRequest",
	"ControllersSessionImportResponse": "SessionImportResponse",
	// service/importer: project import onboarding DTOs
	"ImporterImportValidationInput":         "ImportValidationInput",
	"ImporterImportValidationResult":        "ImportValidationResult",
	"ImporterRepoGitStatus":                 "RepoGitStatus",
	"ImporterGitPreparationInput":           "GitPreparationInput",
	"ImporterGitPreparationResult":          "GitPreparationResult",
	"ImporterGitPreparationEvent":           "GitPreparationEvent",
	"ImporterGitHubRepositoryPreparation":   "GitHubRepositoryPreparation",
	"ImporterGitRepositoryPreparationInput": "GitRepositoryPreparationInput",
	// httpd/controllers: mobile wire envelopes
	"ControllersMobileStatusResponse":             "MobileStatusResponse",
	"MobilebridgeEndpoint":                        "MobileEndpoint",
	"ControllersGuideSummary":                     "GuideSummary",
	"ControllersHeapProfileStatus":                "HeapProfileStatus",
	"ControllersGuideListResponse":                "GuideListResponse",
	"ControllersGuideResponse":                    "GuideResponse",
	"ControllersGuideTopicParam":                  "GuideTopicParam",
	"ControllersDaemonUpdateBlocker":              "DaemonUpdateBlocker",
	"ControllersDaemonUpdateRequest":              "DaemonUpdateRequest",
	"ControllersDaemonUpdateStatus":               "DaemonUpdateStatus",
	"ControllersIdentityResponse":                 "IdentityResponse",
	"ControllersEndpointsResponse":                "EndpointsResponse",
	"ControllersLinkPreviewQuery":                 "LinkPreviewQuery",
	"ControllersLinkPreviewResponse":              "LinkPreviewResponse",
	"ControllersSessionSearchQuery":               "SessionSearchQuery",
	"ControllersSessionSearchResponse":            "SessionSearchResponse",
	"ControllersSessionSearchResult":              "SessionSearchResult",
	"ControllersSessionSearchHighlight":           "SessionSearchHighlight",
	"ControllersSessionSearchCoverage":            "SessionSearchCoverage",
	"ControllersSessionSearchIndexStatusResponse": "SessionSearchIndexStatusResponse",
	"ControllersMobileDeviceResponse":             "MobileDeviceResponse",
	"ControllersMobileDevicesResponse":            "MobileDevicesResponse",
	"ControllersMobileDeviceIDParam":              "MobileDeviceIDParam",
	// service/project entities + DTOs
	"ProjectProject":                    "Project",
	"ProjectSummary":                    "ProjectSummary",
	"ProjectDegraded":                   "DegradedProject",
	"ProjectAddInput":                   "AddProjectInput",
	"ProjectCloneInput":                 "CloneProjectInput",
	"ProjectClonePreparationResult":     "ClonePreparationResult",
	"ProjectCloneDestination":           "CloneDestination",
	"ProjectCloneProgress":              "CloneProgress",
	"ProjectInitializeRepositoryInput":  "InitializeRepositoryInput",
	"ProjectInitializeRepositoryResult": "InitializeRepositoryResult",
	"ProjectRemoveResult":               "RemoveProjectResult",
	"ProjectSetPermissionsInput":        "SetProjectPermissionsInput",
	"ProjectSetConfigInput":             "SetProjectConfigInput",
	"ProjectUpdateSettingsInput":        "UpdateProjectSettingsInput",
	"ProjectWorkspaceRepo":              "WorkspaceRepo",
	"SessionWorkspaceFileStatus":        "WorkspaceFileStatus",
}

// markRequestBodyRequired sets requestBody.required: true on the operation's
// JSON body. swaggest leaves it absent (== optional) for AddReqStructure bodies.
func markRequestBodyRequired(cor openapi.ContentOrReference) {
	if rb, ok := cor.(*openapi31.RequestBodyOrReference); ok && rb.RequestBody != nil {
		rb.RequestBody.WithRequired(true)
	}
}

// nonNullableSlices drops the "null" that swaggest unions into every Go slice
// type (a nil slice marshals as JSON null). A required array field should be
// `T[]`, not `T[] | null`; the handlers normalise nil to an empty slice, so
// null never reaches the wire. Byte slices (base64 strings) are left alone.
func nonNullableSlices(p jsonschema.InterceptNullabilityParams) {
	if !p.NullAdded || p.Type == nil || p.Type.Kind() != reflect.Slice {
		return
	}
	if p.Type.Elem().Kind() == reflect.Uint8 {
		return
	}
	p.Schema.TypeEns().WithSimpleTypes(jsonschema.Array)
	p.Schema.Type.SliceOfSimpleTypeValues = nil
}

// validNullableReferenceUnions removes the original concrete type left beside
// an enveloped null-or-reference anyOf. Keeping that sibling type would apply
// it conjunctively and reject null despite the explicit null branch.
func validNullableReferenceUnions(p jsonschema.InterceptNullabilityParams) {
	if p.Schema.Type == nil || len(p.Schema.AnyOf) == 0 {
		return
	}
	for _, option := range p.Schema.AnyOf {
		if option.TypeObject != nil && option.TypeObject.HasType(jsonschema.Null) {
			p.Schema.Type = nil
			return
		}
	}
}

// vocabularies are the enums a field names with an `enumOf` tag, so an agent is
// listed once in Go instead of in every DTO.
var vocabularies = map[string][]any{
	"harness":       anySlice(domain.AllHarnesses),
	"reviewer":      anySlice(domain.AllReviewerHarnesses),
	"installTarget": anySlice(systeminstall.Targets()),
}

func anySlice[T ~string](values []T) []any {
	out := make([]any, len(values))
	for i, value := range values {
		out[i] = string(value)
	}
	return out
}

func enumFromVocabulary(p jsonschema.InterceptPropParams) error {
	name := p.Field.Tag.Get("enumOf")
	if !p.Processed || name == "" {
		return nil
	}
	values, ok := vocabularies[name]
	if !ok {
		return fmt.Errorf("unknown enumOf vocabulary %q on %s", name, p.Name)
	}
	p.PropertySchema.Enum = values
	return nil
}

// requiredFromJSONTag marks a property required when its json tag has neither
// `omitempty` nor `omitzero` (the Go convention for "always present"). Runs after default
// processing so ParentSchema exists; skips fields without a json tag (e.g. path
// params, which swaggest marks required on their own).
func requiredFromJSONTag(p jsonschema.InterceptPropParams) error {
	if !p.Processed || p.ParentSchema == nil {
		return nil
	}
	jsonTag := p.Field.Tag.Get("json")
	if jsonTag == "" || jsonTag == "-" {
		return nil
	}
	parts := strings.Split(jsonTag, ",")
	name := parts[0]
	if name == "" {
		name = p.Name
	}
	for _, opt := range parts[1:] {
		if opt == "omitempty" || opt == "omitzero" {
			return nil
		}
	}
	for _, existing := range p.ParentSchema.Required {
		if existing == name {
			return nil
		}
	}
	p.ParentSchema.Required = append(p.ParentSchema.Required, name)
	return nil
}

// --- operation registry -----------------------------------------------------

type respUnit struct {
	status int
	body   any
}

type operation struct {
	method, path, id, summary string
	tag                       string
	pathParams                []any // path/query param containers (e.g. ProjectIDParam)
	reqBody                   any   // JSON request body struct, nil when the op takes none
	// optionalReqBody declares the body without marking it required, for the
	// handlers that accept an empty body as a meaningful default.
	optionalReqBody bool
	resps           []respUnit
	contentTypes    map[int]string // optional non-JSON response content types by status
}

func operations() []operation {
	ops := append([]operation{}, eventOperations()...)
	ops = append(ops, agentOperations()...)
	ops = append(ops, projectOperations()...)
	ops = append(ops, sessionOperations()...)
	ops = append(ops, automationOperations()...)
	ops = append(ops, prOperations()...)
	ops = append(ops, reviewOperations()...)
	ops = append(ops, notificationOperations()...)
	ops = append(ops, reportOperations()...)
	ops = append(ops, coordinationOperations()...)
	ops = append(ops, launchOperations()...)
	ops = append(ops, taskGroupOperations()...)
	ops = append(ops, workQueueOperations()...)
	ops = append(ops, usageOperations()...)
	ops = append(ops, importOperations()...)
	ops = append(ops, fsOperations()...)
	ops = append(ops, mobileOperations()...)
	ops = append(ops, awakeOperations()...)
	ops = append(ops, mobileDeviceOperations()...)
	ops = append(ops, browserOperations()...)
	ops = append(ops, paneOperations()...)
	ops = append(ops, shellTerminalOperations()...)
	ops = append(ops, cueOperations()...)
	ops = append(ops, systemOperations()...)
	ops = append(ops, identityOperations()...)
	ops = append(ops, daemonUpdateOperations()...)
	ops = append(ops, heapProfileOperations()...)
	ops = append(ops, guideOperations()...)
	ops = append(ops, endpointsOperations()...)
	ops = append(ops, linkPreviewOperations()...)
	ops = append(ops, sessionSearchOperations()...)
	return ops
}

func automationOperations() []operation {
	id := []any{controllers.AutomationIDParam{}}
	commonErrors := []respUnit{
		{http.StatusBadRequest, envelope.APIError{}},
		{http.StatusNotFound, envelope.APIError{}},
		{http.StatusInternalServerError, envelope.APIError{}},
		{http.StatusNotImplemented, envelope.APIError{}},
	}
	control := func(path, name, summary string, params []any) operation {
		return operation{method: http.MethodPost, path: "/api/v1/automations/{automationId}/" + path, id: name, tag: "automations", summary: summary, pathParams: params, reqBody: controllers.AutomationControlRequest{}, resps: append([]respUnit{{http.StatusOK, controllers.AutomationControlResponse{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusForbidden, envelope.APIError{}}}, commonErrors...)}
	}
	run := []any{controllers.AutomationIDParam{}, controllers.AutomationRunIDParam{}}
	return []operation{
		{method: http.MethodGet, path: "/api/v1/automations/sources", id: "listAutomationSources", tag: "automations", summary: "List event sources, scopes, permissions, typed fields, required predicates, examples and health", resps: append([]respUnit{{http.StatusOK, controllers.AutomationSourcesResponse{}}, {http.StatusForbidden, envelope.APIError{}}}, commonErrors...)},
		{method: http.MethodPost, path: "/api/v1/automations/sources/linear", id: "discoverAutomationLinear", tag: "automations", summary: "Discover Linear workspace, teams, statuses and issue labels", reqBody: controllers.DiscoverLinearRequest{}, resps: append([]respUnit{{http.StatusOK, domain.LinearDiscovery{}}, {http.StatusForbidden, envelope.APIError{}}}, commonErrors...)},
		{method: http.MethodPost, path: "/api/v1/automations/sources/workflows", id: "discoverAutomationWorkflows", tag: "automations", summary: "Discover accessible host repositories and GitHub Actions workflows", reqBody: controllers.DiscoverWorkflowsRequest{}, resps: append([]respUnit{{http.StatusOK, domain.WorkflowDiscovery{}}, {http.StatusForbidden, envelope.APIError{}}}, commonErrors...)},
		{method: http.MethodPost, path: "/api/v1/automations/sources/test", id: "testAutomationSource", tag: "automations", summary: "Test one installed resource without ingesting events", reqBody: controllers.TestSourceRequest{}, resps: append([]respUnit{{http.StatusOK, domain.SourceHealth{}}, {http.StatusForbidden, envelope.APIError{}}}, commonErrors...)},
		{method: http.MethodPost, path: "/api/v1/automations/sources/resync", id: "resyncAutomationSource", tag: "automations", summary: "Acknowledge a coverage gap and rebaseline all subscribers", reqBody: controllers.ResyncSourceRequest{}, resps: append([]respUnit{{http.StatusOK, domain.SourceHealth{}}, {http.StatusForbidden, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}}, commonErrors...)},
		{method: http.MethodPost, path: "/api/v1/automations/events/preview", id: "previewAutomationEvents", tag: "automations", summary: "Evaluate supplied samples without polling, saving or dispatching", reqBody: controllers.PreviewEventsRequest{}, resps: append([]respUnit{{http.StatusOK, controllers.PreviewEventsResponse{}}, {http.StatusForbidden, envelope.APIError{}}}, commonErrors...)},
		{method: http.MethodGet, path: "/api/v1/automations/{automationId}/checks", id: "listAutomationChecks", tag: "automations", summary: "Read event decisions and skip reasons newest first", pathParams: []any{controllers.AutomationIDParam{}, controllers.ListAutomationRunsQuery{}}, resps: append([]respUnit{{http.StatusOK, controllers.AutomationChecksResponse{}}, {http.StatusForbidden, envelope.APIError{}}}, commonErrors...)},
		control("reset-checkpoint", "resetAutomationCheckpoint", "Clear the selected conversation and file and fence in-flight updates", id),
		control("runs/{runId}/retry-finalization", "retryAutomationFinalization", "Retry a checkpoint commit without relaunching the worker", run),
		{method: http.MethodGet, path: "/api/v1/automations/{automationId}/checkpoint/{name}", id: "previewAutomationCheckpoint", tag: "automations", summary: "Preview the selected checkpoint by exact filename", pathParams: []any{controllers.AutomationIDParam{}, controllers.AutomationCheckpointParam{}}, resps: append([]respUnit{{http.StatusOK, controllers.AutomationCheckpointPreviewResponse{}}, {http.StatusForbidden, envelope.APIError{}}}, commonErrors...)},
		control("run-now", "runAutomationNow", "Queue one reviewed revision even while paused", id),
		control("archive", "archiveAutomation", "Pause and archive a definition while preserving history", id),
		control("restore", "restoreAutomation", "Restore an archived definition paused", id),
		control("runs/{runId}/stop", "stopAutomationRun", "Stop only the selected attempt and reconcile termination", run),
		control("runs/{runId}/retry", "retryAutomationRun", "Queue a linked retry with reviewed settings and original trigger", run),
		control("runs/{runId}/release", "releaseAutomationRun", "Release held work under reviewed settings", run),
		control("runs/{runId}/skip", "skipAutomationRun", "Skip a held occurrence with a reason", run),
		{method: http.MethodGet, path: "/api/v1/automations/runs", id: "listHostAutomationRuns", tag: "automations", summary: "Page through host runs newest insertion first using an exclusive cursor", pathParams: []any{controllers.ListAutomationRunsQuery{}}, resps: append([]respUnit{{http.StatusOK, controllers.ListAutomationRunsResponse{}}, {http.StatusForbidden, envelope.APIError{}}}, commonErrors...)},
		{method: http.MethodGet, path: "/api/v1/automations/capabilities", id: "getAutomationCapabilities", tag: "automations", summary: "Get recurring schedule features, Chat agents, unattended policies and memory sources", pathParams: []any{controllers.AutomationCapabilitiesQuery{}}, resps: append([]respUnit{{http.StatusOK, controllers.AutomationCapabilitiesResponse{}}}, commonErrors...)},
		{method: http.MethodPost, path: "/api/v1/automations/preview", id: "previewAutomation", tag: "automations", summary: "Preview schedule instants and worktree scope without saving", reqBody: controllers.PreviewAutomationRequest{}, resps: append([]respUnit{{http.StatusOK, controllers.PreviewAutomationResponse{}}, {http.StatusForbidden, envelope.APIError{}}}, commonErrors...)},
		{method: http.MethodGet, path: "/api/v1/automations/{automationId}/versions", id: "listAutomationVersions", tag: "automations", summary: "List immutable automation configurations newest first", pathParams: []any{controllers.AutomationIDParam{}, controllers.ListAutomationRunsQuery{}}, resps: append([]respUnit{{http.StatusOK, controllers.ListAutomationVersionsResponse{}}}, commonErrors...)},
		{method: http.MethodGet, path: "/api/v1/automations", id: "listAutomations", tag: "automations", summary: "List recurring automations", pathParams: []any{controllers.ListAutomationsQuery{}}, resps: append([]respUnit{{http.StatusOK, controllers.ListAutomationsResponse{}}, {http.StatusForbidden, envelope.APIError{}}}, commonErrors...)},
		{method: http.MethodPost, path: "/api/v1/automations", id: "createAutomation", tag: "automations", summary: "Create a recurring automation", reqBody: controllers.CreateAutomationRequest{}, resps: append([]respUnit{{http.StatusCreated, controllers.AutomationEnvelope{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusForbidden, envelope.APIError{}}}, commonErrors...)},
		{method: http.MethodGet, path: "/api/v1/automations/{automationId}", id: "getAutomation", tag: "automations", summary: "Get one recurring automation", pathParams: id, resps: append([]respUnit{{http.StatusOK, controllers.AutomationEnvelope{}}}, commonErrors...)},
		{method: http.MethodPatch, path: "/api/v1/automations/{automationId}", id: "updateAutomation", tag: "automations", summary: "Update a recurring automation and its future workspace", pathParams: id, reqBody: controllers.UpdateAutomationRequest{}, resps: append([]respUnit{{http.StatusOK, controllers.AutomationEnvelope{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusForbidden, envelope.APIError{}}}, commonErrors...)},
		{method: http.MethodDelete, path: "/api/v1/automations/{automationId}", id: "deleteAutomation", tag: "automations", summary: "Delete an automation and its run history", pathParams: id, resps: append([]respUnit{{http.StatusNoContent, nil}, {http.StatusConflict, envelope.APIError{}}}, commonErrors...)},
		{method: http.MethodGet, path: "/api/v1/automations/{automationId}/runs/{runId}", id: "getAutomationRun", tag: "automations", summary: "Read an occurrence, its immutable settings and assigned turn", pathParams: []any{controllers.AutomationIDParam{}, controllers.AutomationRunIDParam{}}, resps: append([]respUnit{{http.StatusOK, controllers.AutomationRunDetailResponse{}}, {http.StatusForbidden, envelope.APIError{}}}, commonErrors...)},
		{method: http.MethodGet, path: "/api/v1/automations/{automationId}/runs", id: "listAutomationRuns", tag: "automations", summary: "List durable automation run history", pathParams: []any{controllers.AutomationIDParam{}, controllers.ListAutomationRunsQuery{}}, resps: append([]respUnit{{http.StatusOK, controllers.ListAutomationRunsResponse{}}}, commonErrors...)},
	}
}

// sessionSearchOperations declares the ranked search over past sessions. Must
// stay 1:1 with the routes SessionSearchController.Register mounts (enforced by
// the parity test).
func sessionSearchOperations() []operation {
	commonErrors := []respUnit{
		{http.StatusBadRequest, envelope.APIError{}},
		{http.StatusInternalServerError, envelope.APIError{}},
		{http.StatusNotImplemented, envelope.APIError{}},
	}
	return []operation{
		{
			method: http.MethodGet, path: "/api/v1/search/sessions", id: "searchSessions", tag: "sessions",
			summary:    "Search past sessions by title, message text, tool output, and touched file paths",
			pathParams: []any{controllers.SessionSearchQuery{}},
			resps: append([]respUnit{
				{http.StatusOK, controllers.SessionSearchResponse{}},
			}, commonErrors...),
		},
		{
			method: http.MethodGet, path: "/api/v1/search/index-status", id: "getSessionSearchIndexStatus", tag: "sessions",
			summary: "Report what the session search index covers",
			resps: append([]respUnit{
				{http.StatusOK, controllers.SessionSearchIndexStatusResponse{}},
			}, commonErrors...),
		},
		{
			method: http.MethodPost, path: "/api/v1/search/reindex", id: "reindexSessionSearch", tag: "sessions",
			summary: "Empty the session search index and rebuild it from scratch in the background",
			resps: append([]respUnit{
				{http.StatusAccepted, controllers.SessionSearchIndexStatusResponse{}},
				{http.StatusServiceUnavailable, envelope.APIError{}},
			}, commonErrors...),
		},
	}
}

// linkPreviewOperations declares the server-side link unfurl. Must stay 1:1
// with the routes LinkPreviewController.Register mounts (enforced by the
// parity test).
func linkPreviewOperations() []operation {
	return []operation{
		{
			method: http.MethodGet, path: "/api/v1/link-preview", id: "getLinkPreview", tag: "link-preview",
			summary:    "Fetch link-preview metadata (Open Graph) for an external URL",
			pathParams: []any{controllers.LinkPreviewQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.LinkPreviewResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusBadGateway, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
	}
}

// endpointsOperations declares the phone's endpoint refresh. Not under
// /api/v1/mobile, which lanControlBlock 404s on the only listener a phone can
// reach.
func endpointsOperations() []operation {
	return []operation{
		{
			method: http.MethodGet, path: "/api/v1/endpoints", id: "getEndpoints", tag: "identity",
			summary: "List the ways this daemon can currently be reached",
			resps: []respUnit{
				{http.StatusOK, controllers.EndpointsResponse{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
	}
}

// identityOperations declares the unauthenticated host-identity probe. It is
// the one route the Connect Mobile LAN listener serves without the connection
// password, so the phone can confirm which machine answered before presenting
// a credential. See docs/adr/0003-unauthenticated-identity-probe.md.
func identityOperations() []operation {
	return []operation{
		{
			method: http.MethodGet, path: "/api/v1/identity", id: "getIdentity", tag: "identity",
			summary: "Identify the daemon so a client can confirm which machine answered",
			resps: []respUnit{
				{http.StatusOK, controllers.IdentityResponse{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
	}
}

func coordinationOperations() []operation {
	return append(cooperativePauseOperations(), []operation{{
		method: http.MethodPost, path: "/api/v1/work-joins", id: "createCoordinationJoin", tag: "coordination", summary: "Join selected child requests into one lead synthesis and automatic final result",
		reqBody: controllers.CoordinationJoinRequest{},
		resps:   []respUnit{{http.StatusAccepted, controllers.CoordinationWorkResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
	}, {
		method: http.MethodPost, path: "/api/v1/work-progress", id: "recordCoordinationProgress", tag: "coordination", summary: "Record a Chat timeline notice without waking any agent",
		reqBody: controllers.CoordinationProgressRequest{},
		resps:   []respUnit{{http.StatusCreated, controllers.CoordinationProgressResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
	}, {
		method: http.MethodGet, path: "/api/v1/work-requests/{requestId}/result", id: "getCoordinationResult", tag: "coordination", summary: "Read one exact request's final response and registered artifact references",
		pathParams: []any{controllers.CoordinationWorkIDParam{}},
		resps:      []respUnit{{http.StatusOK, controllers.CoordinationResultResponse{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
	}, {
		method: http.MethodPost, path: "/api/v1/work-requests", id: "submitCoordinationWork", tag: "coordination",
		summary: "Start correlated agent work with an explicit caller completion notification",
		reqBody: controllers.SubmitCoordinationRequest{},
		resps: []respUnit{
			{http.StatusAccepted, controllers.CoordinationWorkResponse{}},
			{http.StatusBadRequest, envelope.APIError{}},
			{http.StatusNotFound, envelope.APIError{}},
			{http.StatusConflict, envelope.APIError{}},
			{http.StatusServiceUnavailable, envelope.APIError{}},
			{http.StatusInternalServerError, envelope.APIError{}},
			{http.StatusNotImplemented, envelope.APIError{}},
		},
	}, {
		method: http.MethodGet, path: "/api/v1/work-requests/{requestId}", id: "getCoordinationWork", tag: "coordination",
		summary:    "Read durable work and callback state without waking agents",
		pathParams: []any{controllers.CoordinationWorkIDParam{}},
		resps: []respUnit{
			{http.StatusOK, controllers.CoordinationWorkResponse{}},
			{http.StatusNotFound, envelope.APIError{}},
			{http.StatusInternalServerError, envelope.APIError{}},
			{http.StatusNotImplemented, envelope.APIError{}},
		},
	}, {
		method: http.MethodGet, path: "/api/v1/work-requests", id: "listCoordinationWork", tag: "coordination",
		summary:    "List a caller's work requests without starting or resuming any agent",
		pathParams: []any{controllers.ListCoordinationWorkQuery{}},
		resps: []respUnit{
			{http.StatusOK, controllers.ListCoordinationWorkResponse{}},
			{http.StatusBadRequest, envelope.APIError{}},
			{http.StatusInternalServerError, envelope.APIError{}},
			{http.StatusNotImplemented, envelope.APIError{}},
		},
	}}...)
}

func reportOperations() []operation {
	return []operation{{
		method: http.MethodGet, path: "/api/v1/reports", id: "listReports", tag: "reports",
		summary:    "List persisted project reports without changing delivery state",
		pathParams: []any{controllers.ListReportsQuery{}},
		resps: []respUnit{
			{http.StatusOK, controllers.ListReportsResponse{}},
			{http.StatusBadRequest, envelope.APIError{}},
			{http.StatusInternalServerError, envelope.APIError{}},
			{http.StatusNotImplemented, envelope.APIError{}},
		},
	}, {
		method: http.MethodPost, path: "/api/v1/reports", id: "createReport", tag: "reports",
		summary: "Persist a worker report for later orchestrator delivery",
		reqBody: controllers.CreateReportRequest{},
		resps: []respUnit{
			{http.StatusCreated, controllers.CreateReportResponse{}},
			{http.StatusBadRequest, envelope.APIError{}},
			{http.StatusNotFound, envelope.APIError{}},
			{http.StatusInternalServerError, envelope.APIError{}},
			{http.StatusNotImplemented, envelope.APIError{}},
		},
	}}
}

// systemOperations declares the startup requirements gate the desktop loading
// screen polls before showing the board, plus the real-install operations for
// the fixed system/install target allowlist.
func systemOperations() []operation {
	return []operation{
		{
			method: http.MethodGet, path: "/api/v1/system/requirements", id: "getSystemRequirements", tag: "system",
			summary: "Check local machine readiness (git, tmux, agent harness, gh)",
			resps: []respUnit{
				{http.StatusOK, controllers.SystemRequirementsResponse{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/system/install/{target}", id: "startSystemInstall", tag: "system",
			summary:    "Start (or return the already-running) install job for a fixed system target",
			pathParams: []any{controllers.InstallTargetParam{}},
			resps: []respUnit{
				{http.StatusAccepted, controllers.StartInstallResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/system/install/{target}", id: "getSystemInstallStatus", tag: "system",
			summary:    "Get the current or last known install job status for a system target",
			pathParams: []any{controllers.InstallTargetParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.InstallStatusResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
	}
}

func paneOperations() []operation {
	return []operation{
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/panes", id: "getSessionPanes", tag: "sessions",
			summary:    "Read the split-pane layout the desktop window shows for a session",
			pathParams: []any{controllers.SessionIDParam{}, controllers.BrowserCapabilityHeader{}},
			resps: []respUnit{
				{http.StatusOK, controllers.PaneLayoutResponse{}},
				{http.StatusForbidden, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
				{http.StatusServiceUnavailable, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/panes/input", id: "typeIntoSessionPane", tag: "sessions",
			summary:    "Type into, or interrupt, one of the session's own terminal tabs",
			pathParams: []any{controllers.SessionIDParam{}, controllers.BrowserCapabilityHeader{}},
			reqBody:    controllers.PaneInputRequest{},
			resps: []respUnit{
				{http.StatusNoContent, nil},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusForbidden, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
				{http.StatusServiceUnavailable, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/panes/output", id: "readSessionPaneOutput", tag: "sessions",
			summary:    "Read what one of the session's own terminal tabs shows",
			pathParams: []any{controllers.SessionIDParam{}, controllers.PaneOutputQuery{}, controllers.BrowserCapabilityHeader{}},
			resps: []respUnit{
				{http.StatusOK, controllers.PaneOutputResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusForbidden, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
				{http.StatusServiceUnavailable, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/panes", id: "commandSessionPanes", tag: "sessions",
			summary:    "Ask the desktop window to split, unsplit or focus a session's tabs",
			pathParams: []any{controllers.SessionIDParam{}, controllers.BrowserCapabilityHeader{}},
			reqBody:    controllers.PaneCommandRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.PaneLayoutResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusForbidden, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
				{http.StatusServiceUnavailable, envelope.APIError{}},
				{http.StatusGatewayTimeout, envelope.APIError{}},
			},
		},
	}
}

func browserOperations() []operation {
	return []operation{}
}

type terminalShellCheckQuery struct {
	Path string `query:"path" description:"Custom shell: an absolute path, a ~/ path, or a command on PATH."`
}

type renderSourceQuery struct {
	Source *string `query:"source,omitempty" enum:"1" description:"Set to 1 to read the page as the agent wrote it: the stored bytes as text/plain, without the theme bootstrap."`
}

type approvalPolicyQuery struct {
	ApprovalPolicy *bool `query:"approvalPolicy,omitempty" description:"Return only the effective approval policy, its revision and mapped permission choices."`
}

type compactionQuery struct {
	ExpectedConversationID *string `query:"expectedConversationId,omitempty" description:"Require this conversation and expectedActiveBranchId together at compaction dispatch."`
	ExpectedActiveBranchID *string `query:"expectedActiveBranchId,omitempty" description:"Require this active branch and expectedConversationId together at compaction dispatch."`
}

type reviewWriteQuery struct {
	ExpectedRunID          *string `query:"expectedRunId,omitempty" description:"Require the native reviewer pass, conversation and active branch together."`
	ExpectedConversationID *string `query:"expectedConversationId,omitempty" description:"Require the selected reviewer conversation."`
	ExpectedActiveBranchID *string `query:"expectedActiveBranchId,omitempty" description:"Require the selected reviewer conversation branch."`
}

type reviewInterruptQuery struct {
	ExpectedRunID          *string `query:"expectedRunId,omitempty" description:"Require the native reviewer pass, conversation, active branch and both turn identifiers together."`
	ExpectedConversationID *string `query:"expectedConversationId,omitempty"`
	ExpectedActiveBranchID *string `query:"expectedActiveBranchId,omitempty" description:"Require the selected reviewer conversation branch."`
	ExpectedTurnID         *string `query:"expectedTurnId,omitempty"`
	ExpectedProviderTurnID *string `query:"expectedProviderTurnId,omitempty"`
}

type conversationSectionQuery struct {
	Sequence       int64  `query:"sequence" required:"true" minimum:"0" description:"Sequence carrying this reference, or zero for snapshot metadata."`
	PageLimit      *int64 `query:"pageLimit,omitempty" minimum:"1" maximum:"500" description:"Original limit when supplied by the metadata reference."`
	BeforeSequence *int64 `query:"beforeSequence,omitempty" minimum:"1"`
	AfterSequence  *int64 `query:"afterSequence,omitempty" minimum:"1"`
	Token          string `query:"token" required:"true" description:"Opaque body reference from a mobile page."`
	Offset         int64  `query:"offset" required:"true" minimum:"0" description:"UTF-8 byte offset, initially zero."`
}

type conversationSnapshotQuery struct {
	PromptFiles    *bool  `query:"promptFiles,omitempty" description:"Project verified inline reviewer images on mobile pages."`
	MobilePage     *bool  `query:"mobilePage,omitempty" description:"Return a byte-bounded timeline with revision-bound body references, steer summaries and a cursor for remaining entries. Supersedes outputLimit."`
	BeforeSequence *int64 `query:"beforeSequence,omitempty" minimum:"1" description:"Read items older than this conversation sequence. Omit for the newest page."`
	Limit          *int64 `query:"limit,omitempty" minimum:"1" maximum:"500" description:"Maximum messages to return; tool activity between them comes along without counting. Defaults to 200."`
}

type sessionConversationSnapshotQuery struct {
	PromptFiles    *bool  `query:"promptFiles,omitempty" description:"Opt into verified prompt files on mobile pages. Replaces corresponding attachment footers and inline image summaries."`
	MobilePage     *bool  `query:"mobilePage,omitempty" description:"Return a byte-bounded timeline with revision-bound body references, steer summaries and a cursor for remaining entries. Supersedes outputLimit."`
	SteerSummaries *bool  `query:"steerSummaries,omitempty" description:"Return guidance receipts and attachment summaries without embedded attachments or provider replay input."`
	BeforeSequence *int64 `query:"beforeSequence,omitempty" minimum:"1" description:"Read items older than this conversation sequence. Omit for the newest page."`
	Limit          *int64 `query:"limit,omitempty" minimum:"1" maximum:"500" description:"Maximum messages to return; tool activity between them comes along without counting. Defaults to 200."`
	AfterSequence  *int64 `query:"afterSequence,omitempty" minimum:"1" description:"Read only items newer than this conversation sequence. The response echoes afterSequence when it applied the floor. Omit for a whole page."`
	OutputLimit    *int64 `query:"outputLimit,omitempty" minimum:"64" maximum:"65536" description:"Keep at most this many bytes of each command output: its head and tail. A cut output carries outputBytes, the full size. Omit for whole outputs."`
}

func usageOperations() []operation {
	return []operation{
		{
			method: http.MethodGet, path: "/api/v1/usage/report", id: "getUsageReport", tag: "usage",
			summary:    "Read token and estimated cost usage over a window, by day or hour, for the usage page",
			pathParams: []any{controllers.UsageReportQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.UsageReportResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPut, path: "/api/v1/usage/limit-history", id: "setUsageLimitHistory", tag: "usage",
			summary: "Turn keeping limit readings, and reading limits in the background, on or off",
			reqBody: controllers.UsageLimitHistoryRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.UsageLimitHistoryResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/usage/limit-windows", id: "getUsageLimitWindows", tag: "usage",
			summary:    "Read each login's five-hour and weekly windows from the limit readings AO took",
			pathParams: []any{controllers.UsageLimitWindowsQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.UsageLimitWindowsResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/usage/sessions", id: "listCompactSessionUsage", tag: "usage",
			summary:    "List compact token and estimated cost usage for session cards",
			pathParams: []any{controllers.ListUsageSessionsQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ListCompactSessionUsageResponse{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/usage/sessions/memory", id: "listSessionMemory", tag: "usage",
			summary:    "List resident memory of each live session's runtime process tree",
			pathParams: []any{controllers.ListUsageSessionsQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ListSessionMemoryResponse{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/usage/memory/pressure", id: "getMemoryPressure", tag: "usage",
			summary: "Read the machine's memory-pressure verdict without sampling any process",
			resps: []respUnit{
				{http.StatusOK, controllers.MemoryPressureResponse{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
	}
}

// shellTerminalOperations describes the standalone shell terminal surface:
// shells the user opens by hand, with no agent session behind them.
func shellTerminalOperations() []operation {
	return []operation{
		{method: http.MethodPatch, path: "/api/v1/sessions/{sessionId}/conversation/side-chats/{sideId}/label", id: "renameSessionSideChat", tag: "conversations", pathParams: []any{controllers.SessionIDParam{}, controllers.SideChatIDParam{}}, reqBody: controllers.SideLabelRequest{}, resps: []respUnit{{http.StatusNoContent, nil}, {http.StatusConflict, envelope.APIError{}}}},
		{method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/side-chats/{sideId}/turns/{turnId}/cancel", id: "cancelSessionSideQuestion", tag: "conversations", pathParams: []any{controllers.SessionIDParam{}, controllers.SideChatIDParam{}, controllers.ConversationTurnIDParam{}}, resps: []respUnit{{http.StatusNoContent, nil}, {http.StatusConflict, envelope.APIError{}}}},
		{
			method: http.MethodGet, path: "/api/v1/settings", id: "getSettings", tag: "settings",
			summary: "Read the daemon-owned user preferences",
			resps: []respUnit{
				{http.StatusOK, controllers.SettingsResponse{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPut, path: "/api/v1/settings/prompt-guidance", id: "updatePromptGuidance", tag: "settings",
			reqBody: controllers.UpdatePromptGuidanceRequest{},
			summary: "Replace host prompt guidance overrides",
			resps:   []respUnit{{http.StatusOK, controllers.SettingsResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPut, path: "/api/v1/settings/general-agents", id: "updateGeneralAgents", tag: "settings",
			summary: "Replace the named General agent defaults",
			reqBody: controllers.UpdateGeneralAgentsRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.SettingsResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPatch, path: "/api/v1/settings/harness-defaults/{agent}", id: "updateHarnessDefault", tag: "settings",
			summary:    "Choose which models one harness's pickers offer",
			pathParams: []any{controllers.AgentIDParam{}},
			reqBody:    controllers.UpdateHarnessDefaultRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.SettingsResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{method: http.MethodGet, path: "/api/v1/memories", id: "getMemories", tag: "settings",
			pathParams: []any{controllers.MemoryScopeQuery{}},
			resps:      []respUnit{{http.StatusOK, controllers.MemoryCollectionResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}}},

		{method: http.MethodGet, path: "/api/v1/memories/file", id: "readMemory", tag: "settings",
			pathParams: []any{controllers.ManagedMemoryFileQuery{}},
			resps:      []respUnit{{http.StatusOK, controllers.ManagedMemoryFileResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}}},

		{method: http.MethodPut, path: "/api/v1/memories/file", id: "saveMemory", tag: "settings",
			reqBody: controllers.SaveMemoryRequest{},
			resps:   []respUnit{{http.StatusOK, controllers.ManagedMemoryFileResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}}},

		{method: http.MethodPost, path: "/api/v1/memories/delete", id: "deleteMemory", tag: "settings",
			reqBody: controllers.DeleteMemoryRequest{},
			resps:   []respUnit{{http.StatusNoContent, nil}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}}},

		{method: http.MethodPost, path: "/api/v1/memories/sync", id: "syncMemories", tag: "settings",
			reqBody: controllers.SyncMemoriesRequest{},
			resps:   []respUnit{{http.StatusNoContent, nil}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}}},

		{
			method: http.MethodPatch, path: "/api/v1/settings/memory-directory", id: "updateMemoryDirectory", tag: "settings",
			reqBody: controllers.UpdateMemoryDirectoryRequest{},
			resps:   []respUnit{{http.StatusOK, controllers.SettingsResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPatch, path: "/api/v1/settings/session-interface", id: "updateSessionInterface", tag: "settings",
			summary: "Choose the default interface for new sessions",
			reqBody: controllers.UpdateSessionInterfaceRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.SettingsResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPatch, path: "/api/v1/settings/chat-hibernation", id: "updateChatHibernation", tag: "settings",
			summary: "Turn idle Chat hibernation on or off for this machine",
			reqBody: controllers.UpdateChatHibernationRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.SettingsResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPatch, path: "/api/v1/settings/session-retention", id: "updateSessionRetention", tag: "settings",
			summary: "Choose how long archived sessions are kept before they are deleted",
			reqBody: controllers.UpdateSessionRetentionRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.SettingsResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPatch, path: "/api/v1/settings/account-handoff", id: "updateAccountHandoff", tag: "settings",
			summary: "Choose whether a usage-limited Chat session moves to another account and retries its prompt",
			reqBody: controllers.UpdateAccountHandoffRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.SettingsResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/chat-view", id: "setSessionChatView", tag: "conversations",
			summary:    "Keep a viewed chat awake or release its view lease",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.SetChatViewRequest{},
			resps: []respUnit{
				{http.StatusNoContent, nil},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/conversation/image", id: "downloadConversationImage", tag: "conversations",
			summary: "Read a verified raster attachment from the current conversation revision", pathParams: []any{controllers.SessionIDParam{}, controllers.PromptImageQuery{}},
			resps: []respUnit{{http.StatusOK, controllers.WorkQueueAttachmentDownload{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		}, {
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/conversation/attachment", id: "downloadConversationAttachment", tag: "conversations",
			summary: "Read a verified original attachment from the current conversation revision", pathParams: []any{controllers.SessionIDParam{}, controllers.PromptAttachmentQuery{}},
			resps: []respUnit{{http.StatusOK, controllers.WorkQueueAttachmentDownload{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		}, {
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/conversation/section", id: "getSessionConversationSection", tag: "conversations",
			summary: "Read one section of a stored timeline entry", pathParams: []any{controllers.SessionIDParam{}, conversationSectionQuery{}},
			resps: []respUnit{{http.StatusOK, controllers.ConversationSectionResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		}, {
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/conversation", id: "getSessionConversation", tag: "conversations",
			summary:    "Read a chat session's durable conversation",
			pathParams: []any{controllers.SessionIDParam{}, sessionConversationSnapshotQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ConversationSnapshotResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/messages", id: "sendSessionConversationMessage", tag: "conversations",
			summary:    "Send a message with up to 25 combined chat/file annotations to a chat session's agent",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.SendConversationMessageRequest{},
			resps: []respUnit{
				{http.StatusAccepted, controllers.SendConversationMessageResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/provider-switch", id: "switchSessionProvider", tag: "conversations",
			summary:    "Switch an idle Chat session; Claude to DSH may explicitly preserve full retained history",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.ProviderSwitchRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.ProviderSwitchResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusServiceUnavailable, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/history", id: "getSessionHistory", tag: "conversations",
			summary:    "Read a session's turns, newest first, across Chat and Terminal",
			pathParams: []any{controllers.SessionIDParam{}, controllers.SessionHistoryQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.SessionHistoryResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/turns/{turnId}/edit", id: "editSessionConversationMessage", tag: "conversations",
			summary:    "Branch before and replace an earlier human prompt",
			pathParams: []any{controllers.SessionIDParam{}, controllers.ConversationTurnIDParam{}},
			reqBody:    controllers.EditConversationMessageRequest{},
			resps: []respUnit{
				{http.StatusAccepted, controllers.EditConversationMessageResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/branches/{branchId}/activate", id: "activateSessionConversationBranch", tag: "conversations",
			summary:    "Resume a durable conversation branch without sending",
			pathParams: []any{controllers.SessionIDParam{}, controllers.ConversationBranchIDParam{}},
			resps: []respUnit{
				{http.StatusAccepted, controllers.ActivateConversationBranchResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/side-chats", id: "createSessionConversationSideChat", tag: "conversations",
			summary:    "Open an independent launch-scoped side chat",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.CreateConversationSideChatRequest{},
			resps: []respUnit{
				{http.StatusCreated, controllers.CreateConversationSideChatResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/conversation/side-chats", id: "listSessionSideChats", tag: "conversations",
			pathParams: []any{controllers.SessionIDParam{}},
			resps:      []respUnit{{http.StatusOK, controllers.SideChatListResponse{}}, {http.StatusConflict, envelope.APIError{}}},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/conversation/side-chats/{sideId}", id: "getSessionSideChat", tag: "conversations",
			pathParams: []any{controllers.SessionIDParam{}, controllers.SideChatIDParam{}, controllers.SideChatPageQuery{}},
			resps:      []respUnit{{http.StatusOK, controllers.SideChatSnapshotResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}},
		},
		{
			method: http.MethodDelete, path: "/api/v1/sessions/{sessionId}/conversation/side-chats/{sideId}", id: "deleteSessionSideChat", tag: "conversations",
			pathParams: []any{controllers.SessionIDParam{}, controllers.SideChatIDParam{}},
			resps:      []respUnit{{http.StatusNoContent, nil}, {http.StatusNotFound, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/side-chats/{sideId}/messages", id: "sendSessionSideChatQuestion", tag: "conversations",
			pathParams: []any{controllers.SessionIDParam{}, controllers.SideChatIDParam{}}, reqBody: controllers.SendSideQuestionRequest{},
			resps: []respUnit{{http.StatusAccepted, controllers.SideQuestionResponse{}}, {http.StatusConflict, envelope.APIError{}}},
		},
		{
			method: http.MethodPatch, path: "/api/v1/sessions/{sessionId}/conversation/side-chats/{sideId}/turns/{turnId}", id: "editSessionQueuedSideQuestion", tag: "conversations",
			pathParams: []any{controllers.SessionIDParam{}, controllers.SideChatIDParam{}, controllers.ConversationTurnIDParam{}}, reqBody: controllers.SendSideQuestionRequest{},
			resps: []respUnit{{http.StatusNoContent, nil}, {http.StatusConflict, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/side-chats/{sideId}/turns/{turnId}/retry", id: "retrySessionSideQuestion", tag: "conversations",
			pathParams: []any{controllers.SessionIDParam{}, controllers.SideChatIDParam{}, controllers.ConversationTurnIDParam{}},
			resps:      []respUnit{{http.StatusAccepted, nil}, {http.StatusConflict, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/side-chats/{sideId}/interrupt", id: "interruptSessionSideQuestion", tag: "conversations",
			pathParams: []any{controllers.SessionIDParam{}, controllers.SideChatIDParam{}},
			resps:      []respUnit{{http.StatusNoContent, nil}, {http.StatusConflict, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/side-chats/{sideId}/recover", id: "recoverSessionSideChat", tag: "conversations",
			pathParams: []any{controllers.SessionIDParam{}, controllers.SideChatIDParam{}},
			resps:      []respUnit{{http.StatusAccepted, nil}, {http.StatusConflict, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/side-chats/{sideId}/compact", id: "compactSessionSideChat", tag: "conversations",
			pathParams: []any{controllers.SessionIDParam{}, controllers.SideChatIDParam{}},
			resps: []respUnit{{http.StatusAccepted, controllers.CompactConversationResponse{}},
				{http.StatusConflict, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/conversation/side-chats/{sideId}/events", id: "streamSessionSideChat", tag: "conversations",
			pathParams:   []any{controllers.SessionIDParam{}, controllers.SideChatIDParam{}},
			resps:        []respUnit{{http.StatusOK, nil}, {http.StatusNotFound, envelope.APIError{}}},
			contentTypes: map[int]string{http.StatusOK: "text/event-stream"},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/side-chats/{sideId}/approvals/{requestId}/resolve", id: "resolveSessionSideChatApproval", tag: "conversations",
			pathParams: []any{controllers.SessionIDParam{}, controllers.SideChatIDParam{}, controllers.ConversationRequestIDParam{}},
			reqBody:    controllers.ResolveConversationApprovalRequest{},
			resps:      []respUnit{{http.StatusNoContent, nil}, {http.StatusConflict, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/side-chats/{sideId}/inputs/{requestId}/resolve", id: "resolveSessionSideChatInput", tag: "conversations",
			pathParams: []any{controllers.SessionIDParam{}, controllers.SideChatIDParam{}, controllers.ConversationRequestIDParam{}},
			reqBody:    controllers.ResolveConversationInputRequest{},
			resps:      []respUnit{{http.StatusNoContent, nil}, {http.StatusConflict, envelope.APIError{}}},
		},
		{
			method: http.MethodPatch, path: "/api/v1/sessions/{sessionId}/conversation/side-chats/{sideId}/settings", id: "updateSessionSideChatSettings", tag: "conversations",
			pathParams: []any{controllers.SessionIDParam{}, controllers.SideChatIDParam{}}, reqBody: controllers.SideSettingsRequest{},
			resps: []respUnit{{http.StatusNoContent, nil}, {http.StatusConflict, envelope.APIError{}}},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/conversation/side-chats/{sideId}/draft", id: "getSessionSideChatDraft", tag: "conversations",
			pathParams: []any{controllers.SessionIDParam{}, controllers.SideChatIDParam{}},
			resps:      []respUnit{{http.StatusOK, controllers.SideDraftResponse{}}, {http.StatusNotFound, envelope.APIError{}}},
		},
		{
			method: http.MethodPut, path: "/api/v1/sessions/{sessionId}/conversation/side-chats/{sideId}/draft", id: "putSessionSideChatDraft", tag: "conversations",
			pathParams: []any{controllers.SessionIDParam{}, controllers.SideChatIDParam{}}, reqBody: controllers.SideDraftRequest{},
			resps: []respUnit{{http.StatusNoContent, nil}, {http.StatusNotFound, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/side-chats/launch/claim", id: "claimSideChatLaunch", tag: "conversations",
			reqBody: controllers.SideChatLaunchClaimRequest{},
			resps:   []respUnit{{http.StatusNoContent, nil}, {http.StatusConflict, envelope.APIError{}}},
		},
		{
			method: http.MethodGet, path: "/api/v1/side-chats/launch/state", id: "exportSideChatLaunch", tag: "conversations",
			resps: []respUnit{{http.StatusOK, controllers.SideChatLaunchState{}}, {http.StatusConflict, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/side-chats/launch/state", id: "recoverSideChatLaunch", tag: "conversations",
			reqBody: controllers.SideChatLaunchState{},
			resps:   []respUnit{{http.StatusNoContent, nil}, {http.StatusConflict, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/side-chats/launch/retire", id: "retireSideChatLaunch", tag: "conversations",
			reqBody: controllers.SideChatLaunchClaimRequest{},
			resps:   []respUnit{{http.StatusNoContent, nil}, {http.StatusConflict, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/approvals/{requestId}/resolve", id: "resolveSessionConversationApproval", tag: "conversations",
			summary:    "Answer a pending approval in a chat session",
			pathParams: []any{controllers.SessionIDParam{}, controllers.ConversationRequestIDParam{}},
			reqBody:    controllers.SessionApprovalRequest{},
			resps: []respUnit{
				{http.StatusNoContent, nil},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/inputs/{requestId}/resolve", id: "resolveSessionConversationInput", tag: "conversations",
			summary:    "Answer a structured input request in a chat session",
			pathParams: []any{controllers.SessionIDParam{}, controllers.ConversationRequestIDParam{}},
			reqBody:    controllers.SessionInputRequest{},
			resps: []respUnit{
				{http.StatusNoContent, nil},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/compact", id: "compactSessionConversation", tag: "conversations",
			summary:    "Summarize earlier history to reclaim context in a chat session",
			pathParams: []any{controllers.SessionIDParam{}, compactionQuery{}},
			resps: []respUnit{
				{http.StatusAccepted, controllers.CompactConversationResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/mcp/reload", id: "reloadSessionConversationMcpServers", tag: "conversations",
			summary:    "Restart the tool servers a chat session can reach",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ReloadConversationMCPServersResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/conversation/model-effort", id: "getSessionConversationModelEffort", tag: "conversations",
			summary:    "Read live chat model and effort choices",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ConversationModelEffortResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPatch, path: "/api/v1/sessions/{sessionId}/conversation/model-effort", id: "changeSessionConversationModelEffort", tag: "conversations",
			summary:    "Change a reviewed model or effort for the next chat dispatch",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.ChangeConversationModelEffortRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.ConversationModelEffortResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/conversation/models", id: "listSessionConversationModels", tag: "conversations",
			summary:    "List the models the provider offers for a chat session",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ConversationModelsResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/conversation/config-options", id: "listSessionConversationConfigOptions", tag: "conversations",
			summary:    "List the live session controls the provider advertises",
			pathParams: []any{controllers.SessionIDParam{}, approvalPolicyQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ConversationConfigOptionsResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPatch, path: "/api/v1/sessions/{sessionId}/conversation/config-options/{configId}", id: "setSessionConversationConfigOption", tag: "conversations",
			summary:    "Choose one provider-advertised session configuration value",
			pathParams: []any{controllers.SessionIDParam{}, controllers.ConversationConfigIDParam{}},
			reqBody:    controllers.SetConversationConfigOptionRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.ConversationConfigOptionsResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/conversations/{conversationId}/find", id: "findConversation", tag: "conversations",
			summary:    "Find literal occurrences in the active conversation branch",
			pathParams: []any{controllers.ConversationFindParam{}, controllers.ConversationFindQuery{}},
			resps:      []respUnit{{http.StatusOK, controllers.ConversationFindResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodGet, path: "/api/v1/conversations/{conversationId}/find-window", id: "findConversationWindow", tag: "conversations",
			summary:    "Load a read-only transcript page around a find result",
			pathParams: []any{controllers.ConversationFindParam{}, controllers.ConversationFindWindowQuery{}},
			resps:      []respUnit{{http.StatusOK, controllers.ConversationSnapshotResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodGet, path: "/api/v1/conversations/search", id: "searchConversations", tag: "conversations",
			summary:    "Search visible chat messages across conversations",
			pathParams: []any{controllers.ConversationSearchQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ConversationSearchResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/conversation/skills", id: "listSessionConversationSkills", tag: "conversations",
			summary:    "List the named skills the provider offers for a chat session",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ConversationSkillsResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPatch, path: "/api/v1/sessions/{sessionId}/conversation/settings", id: "setSessionConversationTurnSettings", tag: "conversations",
			summary:    "Choose the model, reasoning effort and approval mode for the next turn",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.ConversationTurnSettingsPayload{},
			resps: []respUnit{
				{http.StatusOK, controllers.ConversationTurnSettingsPayload{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/interrupt", id: "interruptSessionConversationTurn", tag: "conversations",
			summary:    "Cancel the in-flight turn in a chat session",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusNoContent, nil},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/reviews/{reviewId}/conversation/models", id: "listReviewerConversationModels", tag: "conversations",
			summary: "List the models offered for a Chat reviewer", pathParams: []any{controllers.ReviewIDParam{}},
			resps: []respUnit{{http.StatusOK, controllers.ConversationModelsResponse{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPatch, path: "/api/v1/reviews/{reviewId}/conversation/settings", id: "setReviewerConversationSettings", tag: "conversations",
			summary: "Select model and effort for the reviewer's next Chat turn", pathParams: []any{controllers.ReviewIDParam{}, reviewWriteQuery{}}, reqBody: controllers.ConversationTurnSettingsPayload{},
			resps: []respUnit{{http.StatusOK, controllers.ConversationTurnSettingsPayload{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodGet, path: "/api/v1/reviews/{reviewId}/conversation/section", id: "getReviewerConversationSection", tag: "conversations",
			summary: "Read one section of a stored timeline entry", pathParams: []any{controllers.ReviewIDParam{}, conversationSectionQuery{}},
			resps: []respUnit{{http.StatusOK, controllers.ConversationSectionResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		}, {
			method: http.MethodGet, path: "/api/v1/reviews/{reviewId}/conversation", id: "getReviewerConversation", tag: "conversations",
			summary: "Read a reviewer's durable Chat conversation", pathParams: []any{controllers.ReviewIDParam{}, conversationSnapshotQuery{}},
			resps: []respUnit{{http.StatusOK, controllers.ConversationSnapshotResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/reviews/{reviewId}/conversation/messages", id: "sendReviewerConversationMessage", tag: "conversations",
			summary: "Send a message to a Chat reviewer", pathParams: []any{controllers.ReviewIDParam{}, reviewWriteQuery{}}, reqBody: controllers.SendConversationMessageRequest{},
			resps: []respUnit{{http.StatusAccepted, controllers.SendConversationMessageResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/reviews/{reviewId}/conversation/approvals/{requestId}/resolve", id: "resolveReviewerConversationApproval", tag: "conversations",
			summary: "Answer a pending approval in a reviewer conversation", pathParams: []any{controllers.ReviewIDParam{}, controllers.ConversationRequestIDParam{}}, reqBody: controllers.SessionApprovalRequest{},
			resps: []respUnit{{http.StatusNoContent, nil}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/reviews/{reviewId}/conversation/inputs/{requestId}/resolve", id: "resolveReviewerConversationInput", tag: "conversations",
			summary: "Answer a structured reviewer input request", pathParams: []any{controllers.ReviewIDParam{}, controllers.ConversationRequestIDParam{}}, reqBody: controllers.SessionInputRequest{},
			resps: []respUnit{{http.StatusNoContent, nil}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/reviews/{reviewId}/conversation/compact", id: "compactReviewerConversation", tag: "conversations",
			summary: "Summarize earlier history to reclaim context in a reviewer conversation", pathParams: []any{controllers.ReviewIDParam{}},
			resps: []respUnit{{http.StatusAccepted, controllers.CompactConversationResponse{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/reviews/{reviewId}/conversation/interrupt", id: "interruptReviewerConversationTurn", tag: "conversations",
			summary: "Cancel the in-flight reviewer turn", pathParams: []any{controllers.ReviewIDParam{}, reviewInterruptQuery{}},
			resps: []respUnit{{http.StatusNoContent, nil}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/steer", id: "steerSessionConversationTurn", tag: "conversations",
			summary:    "Send guidance into the in-flight turn of a chat session",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.SteerConversationRequest{},
			resps: []respUnit{
				{http.StatusAccepted, controllers.SteerConversationResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/renders", id: "publishSessionRender", tag: "conversations",
			summary:    "Show an agent's self-contained HTML page inline in its chat thread",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.PublishRenderRequest{},
			resps: []respUnit{
				{http.StatusCreated, controllers.PublishRenderResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/renders/{renderId}", id: "getSessionRender", tag: "conversations",
			summary:    "Serve a published render as a sandboxed HTML document",
			pathParams: []any{controllers.SessionIDParam{}, controllers.RenderIDParam{}, renderSourceQuery{}},
			resps: []respUnit{
				{http.StatusOK, ""},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
			contentTypes: map[int]string{http.StatusOK: "text/html"},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/renders/{renderId}/artifact", id: "saveSessionRenderArtifact", tag: "conversations",
			summary:    "Keep a published render as a session artifact",
			pathParams: []any{controllers.SessionIDParam{}, controllers.RenderIDParam{}},
			reqBody:    controllers.SaveRenderArtifactRequest{},
			resps: []respUnit{
				{http.StatusCreated, controllers.SaveRenderArtifactResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/steer-or-send", id: "steerOrSendSessionConversationTurn", tag: "conversations",
			summary:    "Steer the active turn or send a new turn when idle",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.SteerConversationRequest{},
			resps: []respUnit{
				{http.StatusAccepted, controllers.SteerOrSendConversationResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/turns/{turnId}/steer", id: "promoteQueuedSessionConversationTurn", tag: "conversations",
			summary: "Promote a queued message into the in-flight turn",
			reqBody: controllers.PromoteQueuedTurnRequest{}, optionalReqBody: true,
			pathParams: []any{controllers.SessionIDParam{}, controllers.ConversationTurnIDParam{}},
			resps: []respUnit{
				{http.StatusAccepted, controllers.PromoteQueuedTurnResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/turns/{turnId}/cancel", id: "cancelQueuedSessionConversationTurn", tag: "conversations",
			summary:    "Remove one queued message without stopping the running turn",
			pathParams: []any{controllers.SessionIDParam{}, controllers.ConversationTurnIDParam{}},
			resps: []respUnit{
				{http.StatusNoContent, nil},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/turns/{turnId}/queue/edit", id: "editQueuedSessionConversationTurn", tag: "conversations",
			summary:    "Rewrite one queued message before it dispatches",
			pathParams: []any{controllers.SessionIDParam{}, controllers.ConversationTurnIDParam{}},
			reqBody:    controllers.EditQueuedConversationMessageRequest{},
			resps: []respUnit{
				{http.StatusNoContent, nil},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/queue/reorder", id: "reorderQueuedSessionConversationTurns", tag: "conversations",
			summary:    "Rewrite the durable queue order for undispatched turns",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.ReorderQueuedConversationTurnsRequest{},
			resps: []respUnit{
				{http.StatusNoContent, nil},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/conversation/turns/{turnId}/rollback", id: "previewSessionConversationRollback", tag: "conversations",
			summary:    "List the worktree files rolling back to a turn would restore",
			pathParams: []any{controllers.SessionIDParam{}, controllers.ConversationTurnIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.RollbackPreviewResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/turns/{turnId}/rollback", id: "rollbackSessionConversation", tag: "conversations",
			summary:         "Discard a turn and everything after it from the agent's memory, optionally restoring its files",
			pathParams:      []any{controllers.SessionIDParam{}, controllers.ConversationTurnIDParam{}},
			reqBody:         controllers.RollbackConversationRequest{},
			optionalReqBody: true,
			resps: []respUnit{
				{http.StatusOK, controllers.RollbackConversationResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPatch, path: "/api/v1/sessions/{sessionId}/conversation/turns/{turnId}/auto-resume", id: "setSessionConversationTurnAutoResume", tag: "conversations",
			summary: "Schedule or cancel a usage-limited turn retry", pathParams: []any{controllers.SessionIDParam{}, controllers.ConversationTurnIDParam{}}, reqBody: controllers.SetTurnAutoResumeRequest{},
			resps: []respUnit{{http.StatusNoContent, nil}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/turns/{turnId}/retry", id: "retrySessionConversationTurn", tag: "conversations",
			summary:    "Re-dispatch a failed turn's durable prompt as a new turn",
			pathParams: []any{controllers.SessionIDParam{}, controllers.ConversationTurnIDParam{}},
			resps: []respUnit{
				{http.StatusAccepted, controllers.RetryTurnResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPut, path: "/api/v1/sessions/{sessionId}/conversation/title", id: "setSessionConversationTitle", tag: "conversations",
			summary:    "Name the provider's conversation thread",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.SetConversationTitleRequest{},
			resps: []respUnit{
				{http.StatusAccepted, controllers.SetConversationTitleResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/shell-terminals", id: "listShellTerminals", tag: "shellTerminals",
			summary: "List the standalone shell terminals owned by the current app run",
			resps: []respUnit{
				{http.StatusOK, controllers.ListShellTerminalsResponse{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/shell-terminals", id: "openShellTerminal", tag: "shellTerminals",
			summary: "Open a standalone shell terminal",
			reqBody: controllers.OpenShellTerminalRequest{},
			resps: []respUnit{
				{http.StatusCreated, controllers.ShellTerminalEnvelope{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPatch, path: "/api/v1/shell-terminals/{handleId}", id: "renameShellTerminal", tag: "shellTerminals",
			summary:    "Rename a standalone shell terminal tab",
			pathParams: []any{controllers.ShellTerminalHandleIDParam{}},
			reqBody:    controllers.UpdateShellTerminalRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.ShellTerminalEnvelope{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/terminal-shells", id: "listTerminalShells", tag: "shellTerminals",
			summary: "List the shells installed on this machine for new terminals",
			resps: []respUnit{
				{http.StatusOK, controllers.TerminalShellsResponse{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/terminal-shells/check", id: "checkTerminalShell", tag: "shellTerminals",
			summary:    "Check that a custom shell path is an executable",
			pathParams: []any{terminalShellCheckQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.TerminalShellCheckResponse{}},
			},
		},
		{
			method: http.MethodDelete, path: "/api/v1/shell-terminals/{handleId}", id: "closeShellTerminal", tag: "shellTerminals",
			summary:    "Close a standalone shell terminal and destroy its PTY",
			pathParams: []any{controllers.ShellTerminalHandleIDParam{}},
			resps: []respUnit{
				{http.StatusNoContent, nil},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
	}
}

// cueOperations declares the project cue surface: reusable quick actions a
// user defines per project and invokes through an agent session or normal shell terminal.
func cueOperations() []operation {
	return []operation{
		{
			method: http.MethodGet, path: "/api/v1/projects/{projectId}/cues", id: "listProjectCues", tag: "cues",
			summary:    "List a project's cues in name order",
			pathParams: []any{controllers.CueProjectIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ListCuesResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/projects/{projectId}/cues", id: "createCue", tag: "cues",
			summary:    "Create a cue for a project",
			pathParams: []any{controllers.CueProjectIDParam{}},
			reqBody:    controllers.CueDefinitionRequest{},
			resps: []respUnit{
				{http.StatusCreated, controllers.CueEnvelope{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusRequestEntityTooLarge, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/cues/{cueId}", id: "getCue", tag: "cues",
			summary:    "Get a cue",
			pathParams: []any{controllers.CueIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.CueEnvelope{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPatch, path: "/api/v1/cues/{cueId}", id: "updateCue", tag: "cues",
			summary:    "Replace a cue's definition",
			pathParams: []any{controllers.CueIDParam{}},
			reqBody:    controllers.CueDefinitionRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.CueEnvelope{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusRequestEntityTooLarge, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodDelete, path: "/api/v1/cues/{cueId}", id: "deleteCue", tag: "cues",
			summary:    "Delete a cue",
			pathParams: []any{controllers.CueIDParam{}},
			resps: []respUnit{
				{http.StatusNoContent, nil},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/cues/{cueId}/invoke", id: "invokeCue", tag: "cues",
			summary:    "Dispatch an agent cue to a session or send a command cue to a scoped shell terminal",
			pathParams: []any{controllers.CueIDParam{}},
			reqBody:    controllers.InvokeCueRequest{}, optionalReqBody: true,
			resps: []respUnit{
				{http.StatusOK, controllers.InvokeCueResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusForbidden, envelope.APIError{}},
				{http.StatusRequestEntityTooLarge, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
	}
}

func agentOperations() []operation {
	return []operation{
		{
			method: http.MethodPost, path: "/api/v1/agents/{agent}/auth/operations/{operationId}/actions", id: "actOnAgentUILogin", tag: "agents",
			summary:    "Send a fixed action to a recognized native login menu",
			pathParams: []any{controllers.AgentIDParam{}, controllers.AgentUILoginIDParam{}},
			reqBody:    controllers.AgentLoginActionRequest{},
			resps:      []respUnit{{http.StatusOK, agentauth.LoginSnapshot{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/{agent}/auth/operations/{operationId}/code", id: "submitAgentUILoginCode", tag: "agents",
			summary:    "Submit a one-time Claude sign-in code to the existing native login",
			pathParams: []any{controllers.AgentIDParam{}, controllers.AgentUILoginIDParam{}},
			reqBody:    controllers.SubmitAgentUILoginCodeRequest{},
			resps:      []respUnit{{http.StatusAccepted, agentauth.LoginSnapshot{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/{agent}/auth/operations", id: "startAgentUILogin", tag: "agents",
			summary:    "Start a fixed native login in the background without exposing a terminal",
			pathParams: []any{controllers.AgentIDParam{}},
			reqBody:    controllers.StartAgentUILoginRequest{},
			resps:      []respUnit{{http.StatusAccepted, agentauth.LoginSnapshot{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodGet, path: "/api/v1/agents/{agent}/auth/operations/{operationId}", id: "getAgentUILogin", tag: "agents",
			summary:    "Read recognized login prompts and background process state",
			pathParams: []any{controllers.AgentIDParam{}, controllers.AgentUILoginIDParam{}},
			resps:      []respUnit{{http.StatusOK, agentauth.LoginSnapshot{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodDelete, path: "/api/v1/agents/{agent}/auth/operations/{operationId}", id: "cancelAgentUILogin", tag: "agents",
			summary:    "Cancel a background login and wait for its native process to stop",
			pathParams: []any{controllers.AgentIDParam{}, controllers.AgentUILoginIDParam{}},
			resps:      []respUnit{{http.StatusOK, agentauth.LoginSnapshot{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodGet, path: "/api/v1/agents/auth-plans", id: "listAgentAuthPlans", tag: "agents",
			summary: "Return display-safe native authentication plans for supported agents",
			resps: []respUnit{
				{http.StatusOK, controllers.ListAgentAuthPlansResponse{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/{agent}/auth/signed-in", id: "recordAgentSignIn", tag: "agents",
			summary:    "Apply a sign-in completed in an agent's own terminal login",
			pathParams: []any{controllers.AgentIDParam{}},
			resps:      []respUnit{{http.StatusOK, controllers.RecordAgentSignInResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}},
		},
		{
			method: http.MethodGet, path: "/api/v1/agents/provider-keys", id: "listProviderKeys", tag: "agents",
			summary: "List reviewed provider keys with display-safe saved state; values are never returned",
			resps:   []respUnit{{http.StatusOK, controllers.ListProviderKeysResponse{}}, {http.StatusServiceUnavailable, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPut, path: "/api/v1/agents/provider-keys/{name}", id: "saveProviderKey", tag: "agents",
			summary:    "Save a provider key for AO sessions and set whether it is published to the OS user environment",
			pathParams: []any{controllers.ProviderKeyNameParam{}},
			reqBody:    controllers.SaveProviderKeyRequest{},
			resps:      []respUnit{{http.StatusOK, agentauth.ProviderKey{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodDelete, path: "/api/v1/agents/provider-keys/{name}", id: "removeProviderKey", tag: "agents",
			summary:    "Remove a provider key from AO and from the OS user environment when AO published it",
			pathParams: []any{controllers.ProviderKeyNameParam{}},
			resps:      []respUnit{{http.StatusOK, agentauth.ProviderKey{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/provider-keys/{name}/check", id: "checkProviderKey", tag: "agents",
			summary:    "Ask the provider whether it accepts a key and list the models it offers",
			pathParams: []any{controllers.ProviderKeyNameParam{}},
			reqBody:    controllers.CheckProviderKeyRequest{},
			resps:      []respUnit{{http.StatusOK, agentauth.ProviderKeyCheck{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodGet, path: "/api/v1/agents/chat/unavailable", id: "listUnavailableChatAgents", tag: "conversations",
			summary:    "List which agents cannot run a chat because an adapter they need is not installed",
			pathParams: []any{controllers.UnavailableChatAgentsQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.UnavailableChatAgentsResponse{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/agents/chat/permission-modes", id: "listChatPermissionModes", tag: "conversations",
			summary:    "List the permission modes each agent can run a chat in, strictest first",
			pathParams: []any{controllers.UnavailableChatAgentsQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ChatPermissionModesResponse{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/{agent}/chat/prewarm", id: "prewarmChatAgent", tag: "conversations",
			summary:    "Run an agent's Chat readiness check in the background so a later switch to it skips it",
			pathParams: []any{controllers.AgentIDParam{}},
			resps: []respUnit{
				{http.StatusAccepted, controllers.PrewarmChatAgentResponse{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/{agent}/auth", id: "startAgentAuth", tag: "agents",
			summary:    "Open the fixed native authentication flow for one agent",
			pathParams: []any{controllers.AgentIDParam{}},
			resps: []respUnit{
				{http.StatusCreated, controllers.StartAgentAuthResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/{agent}/logout", id: "logoutAgent", tag: "agents",
			summary:    "Open the fixed native logout flow for one agent",
			pathParams: []any{controllers.AgentIDParam{}},
			resps: []respUnit{
				{http.StatusCreated, controllers.StartAgentAuthResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/agents", id: "listAgents", tag: "agents",
			summary: "Return cached supported and locally installed agent adapters",
			resps: []respUnit{
				{http.StatusOK, controllers.ListAgentsResponse{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/agents/readiness", id: "getAgentReadiness", tag: "agents",
			summary: "Return cached normalized agent readiness without running native checks",
			resps: []respUnit{
				{http.StatusOK, controllers.AgentReadinessResponse{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/readiness/ensure", id: "ensureAgentReadiness", tag: "agents",
			summary: "Ensure normalized readiness for selected agent adapters",
			reqBody: controllers.EnsureAgentReadinessRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.AgentReadinessResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/agents/codex/accounts", id: "getCodexAccounts", tag: "agents",
			summary: "Return cached AO Codex accounts and active-account state",
			resps:   []respUnit{{http.StatusOK, controllers.CodexAccountsResponse{}}, {http.StatusServiceUnavailable, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/codex/accounts/ensure", id: "ensureCodexAccounts", tag: "agents",
			summary: "Discover Codex accounts and ensure authentication, capacity, and optional usage",
			reqBody: controllers.EnsureCodexAccountsRequest{},
			resps:   []respUnit{{http.StatusOK, controllers.CodexAccountsResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/codex/accounts/{accountId}/reset-credit/consume", id: "consumeCodexAccountResetCredit", tag: "agents",
			summary: "Consume one provider-reported Codex usage-limit reset credit", pathParams: []any{controllers.CodexAccountIDParam{}},
			reqBody: controllers.ConsumeCodexAccountResetCreditRequest{},
			resps:   []respUnit{{http.StatusOK, controllers.CodexAccountsResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/codex/accounts/{accountId}/login-terminal", id: "openCodexAccountReauthenticationTerminal", tag: "agents",
			summary: "Open native Codex sign-in for one retained account", pathParams: []any{controllers.CodexAccountIDParam{}},
			resps: []respUnit{{http.StatusAccepted, controllers.OpenCodexAccountLoginTerminalResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/codex/accounts/{accountId}/logout", id: "logoutCodexAccount", tag: "agents",
			summary: "Log out one retained Codex account", pathParams: []any{controllers.CodexAccountIDParam{}},
			resps: []respUnit{{http.StatusOK, controllers.CodexAccountsResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}},
		},
		{
			method: http.MethodDelete, path: "/api/v1/agents/codex/accounts/{accountId}", id: "deleteCodexAccount", tag: "agents",
			summary: "Delete one inactive signed-out Codex account", pathParams: []any{controllers.CodexAccountIDParam{}},
			resps: []respUnit{{http.StatusOK, controllers.CodexAccountsResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/codex/accounts/login-terminal", id: "openCodexAccountLoginTerminal", tag: "agents",
			summary: "Open an inline native login terminal for a new AO Codex account",
			resps:   []respUnit{{http.StatusAccepted, controllers.OpenCodexAccountLoginTerminalResponse{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/codex/accounts/login-operations/{operationId}/verify", id: "verifyCodexAccountLogin", tag: "agents",
			summary: "Verify one native Codex account login operation", pathParams: []any{controllers.CodexAccountLoginIDParam{}},
			resps: []respUnit{{http.StatusOK, controllers.CodexAccountLoginResponse{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/codex/accounts/login-operations/{operationId}/cancel", id: "cancelCodexAccountLogin", tag: "agents",
			summary: "Cancel one native Codex account login operation", pathParams: []any{controllers.CodexAccountLoginIDParam{}},
			resps: []respUnit{{http.StatusOK, controllers.CodexAccountLoginResponse{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}},
		},
		{
			method: http.MethodGet, path: "/api/v1/agents/codex/accounts/events", id: "streamCodexAccounts", tag: "agents",
			summary:      "Stream cached and live Codex account state",
			resps:        []respUnit{{http.StatusOK, controllers.CodexAccountsResponse{}}, {http.StatusServiceUnavailable, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
			contentTypes: map[int]string{http.StatusOK: "text/event-stream"},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/codex/account-switches", id: "startCodexAccountSwitch", tag: "agents",
			summary: "Start a global AO Codex account switch", reqBody: controllers.StartCodexAccountSwitchRequest{},
			resps: []respUnit{{http.StatusAccepted, controllers.CodexAccountSwitchResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}},
		},
		{
			method: http.MethodGet, path: "/api/v1/agents/codex/account-switches/{switchId}", id: "getCodexAccountSwitch", tag: "agents",
			summary: "Read one durable Codex account switch", pathParams: []any{controllers.CodexAccountSwitchIDParam{}},
			resps: []respUnit{{http.StatusOK, controllers.CodexAccountSwitchResponse{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodGet, path: "/api/v1/agents/accounts", id: "listAgentAccounts", tag: "agents",
			summary: "List Claude Code and Codex accounts with identity and limits check results", pathParams: []any{controllers.AgentAccountListQuery{}},
			resps: []respUnit{{http.StatusOK, controllers.AgentAccountsResponse{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodGet, path: "/api/v1/agents/accounts/usage", id: "getAgentAccountUsage", tag: "agents",
			summary: "Sum each account's model usage in AO sessions", pathParams: []any{controllers.AgentAccountUsageQuery{}},
			resps: []respUnit{{http.StatusOK, controllers.AgentAccountUsageResponse{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/accounts/login", id: "startAgentAccountLogin", tag: "agents",
			summary: "Add an account by running the provider's own sign-in in a terminal",
			reqBody: controllers.StartAgentAccountLoginRequest{},
			resps:   []respUnit{{http.StatusAccepted, controllers.StartAgentAccountLoginResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/accounts/login/{operationId}/verify", id: "verifyAgentAccountLogin", tag: "agents",
			summary: "Check a sign-in and save the account when it finished", pathParams: []any{controllers.AgentAccountLoginIDParam{}},
			resps: []respUnit{{http.StatusOK, controllers.VerifyAgentAccountLoginResponse{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/accounts/login/{operationId}/cancel", id: "cancelAgentAccountLogin", tag: "agents",
			summary: "Stop a sign-in and remove its unsaved folder", pathParams: []any{controllers.AgentAccountLoginIDParam{}},
			resps: []respUnit{{http.StatusNoContent, nil}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodGet, path: "/api/v1/agents/accounts/sessions/{sessionId}", id: "getSessionAgentAccounts", tag: "agents",
			summary: "Read the account a session uses per provider", pathParams: []any{controllers.AgentAccountSessionIDParam{}},
			resps: []respUnit{{http.StatusOK, controllers.SessionAgentAccountsResponse{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPut, path: "/api/v1/agents/accounts/sessions/{sessionId}", id: "switchSessionAgentAccount", tag: "agents",
			summary: "Start moving a session to another account through the durable controller handoff", pathParams: []any{controllers.AgentAccountSessionIDParam{}},
			reqBody: controllers.SwitchSessionAgentAccountRequest{},
			resps:   []respUnit{{http.StatusAccepted, controllers.StartSessionInterfaceTransitionResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/accounts/{accountId}/login", id: "signInAgentAccountAgain", tag: "agents",
			summary: "Sign a saved account in again, in its own folder", pathParams: []any{controllers.AgentAccountIDParam{}},
			resps: []respUnit{{http.StatusAccepted, controllers.StartAgentAccountLoginResponse{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/accounts/{accountId}/default", id: "setDefaultAgentAccount", tag: "agents",
			summary: "Make an account the default for new sessions of its provider", pathParams: []any{controllers.AgentAccountIDParam{}},
			resps: []respUnit{{http.StatusOK, controllers.AgentAccountsResponse{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/accounts/{accountId}/reset-credit", id: "consumeAgentAccountResetCredit", tag: "agents",
			summary: "Spend one Codex usage-limit reset of an account", pathParams: []any{controllers.AgentAccountIDParam{}},
			reqBody: controllers.ConsumeAgentAccountResetCreditRequest{},
			resps:   []respUnit{{http.StatusOK, controllers.ConsumeAgentAccountResetCreditResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodDelete, path: "/api/v1/agents/accounts/{accountId}", id: "removeAgentAccount", tag: "agents",
			summary: "Sign an account out and remove it", pathParams: []any{controllers.AgentAccountIDParam{}},
			resps: []respUnit{{http.StatusOK, controllers.AgentAccountsResponse{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/refresh", id: "refreshAgents", tag: "agents",
			summary: "Refresh the cached local agent adapter catalog",
			resps: []respUnit{
				{http.StatusOK, controllers.RefreshAgentsResponse{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/{agent}/probe", id: "probeAgent", tag: "agents",
			summary:    "Ensure launch-fresh readiness for one agent adapter",
			pathParams: []any{controllers.AgentIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ProbeAgentResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/agents/installers", id: "listAgentInstallers", tag: "agents",
			summary: "Resolve the safe installation plan for every supported agent harness",
			resps: []respUnit{
				{http.StatusOK, controllers.AgentInstallerCatalogResponse{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/{agent}/install", id: "startAgentInstall", tag: "agents",
			summary:    "Start an asynchronous install, reinstall, or update for one fixed agent harness",
			pathParams: []any{controllers.AgentIDParam{}},
			reqBody:    controllers.StartAgentInstallRequest{}, optionalReqBody: true,
			resps: []respUnit{
				{http.StatusAccepted, controllers.AgentInstallResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/agents/install-jobs", id: "listAgentInstallJobs", tag: "agents",
			summary: "Return the latest durable install job for every agent harness",
			resps: []respUnit{
				{http.StatusOK, controllers.AgentInstallJobsResponse{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/{agent}/verify", id: "verifyAgentInstall", tag: "agents",
			summary:    "Verify an installed harness without reinstalling or probing authentication",
			pathParams: []any{controllers.AgentIDParam{}},
			resps: []respUnit{
				{http.StatusAccepted, controllers.AgentInstallResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/agents/{agent}/install", id: "getAgentInstallStatus", tag: "agents",
			summary:    "Get the current or last install job for one agent harness",
			pathParams: []any{controllers.AgentIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.AgentInstallResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/agents/{agent}/models", id: "getAgentModels", tag: "agents",
			summary:    "Return the cached model picker for one agent, discovering it on first use",
			pathParams: []any{controllers.AgentIDParam{}, controllers.AgentModelsQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.AgentModelsResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/agents/{agent}/models/refresh", id: "refreshAgentModels", tag: "agents",
			summary:    "Refresh and cache the model picker for one agent",
			pathParams: []any{controllers.AgentIDParam{}, controllers.AgentModelsRefreshQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.AgentModelsResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
	}
}

// mobileOperations declares remote pairing and listener controls. These are
// mounted on the loopback router (mountMobile in router.go), not the REST
// /api/v1 group — only the desktop/CLI may enable, disable, or regenerate the
// phone's LAN access; the phone never toggles its own connection. Must stay
// 1:1 with the routes mountMobile registers (enforced by the parity test).
func mobileOperations() []operation {
	return []operation{
		{
			method: http.MethodPost, path: "/api/v1/remote-host/devices", id: "pairRemoteHostDevice", tag: "mobile",
			summary:         "Exchange a one-time pairing code, or the pairing password, for this device's own token",
			reqBody:         controllers.PairDeviceRequest{},
			optionalReqBody: true,
			resps: []respUnit{
				{http.StatusOK, controllers.PairDeviceResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusUnauthorized, envelope.APIError{}},
				{http.StatusForbidden, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/mobile/pairing-code", id: "createMobilePairingCode", tag: "mobile",
			summary: "Make a one-time code a new device exchanges for its own token",
			resps: []respUnit{
				{http.StatusOK, controllers.PairingCodeResponse{}},
				{http.StatusForbidden, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/mobile/require-device-credentials", id: "setMobileRequireDeviceCredentials", tag: "mobile",
			summary: "Refuse or accept the pairing password on the remote listener",
			reqBody: controllers.SetRequireDeviceCredentialsRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.MobileStatusResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusForbidden, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/mobile/status", id: "getMobileStatus", tag: "mobile",
			summary: "Check whether Connect Mobile's LAN bridge is enabled",
			resps: []respUnit{
				{http.StatusOK, controllers.MobileStatusResponse{}},
				{http.StatusForbidden, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/mobile/enable", id: "enableMobile", tag: "mobile",
			summary: "Enable the Connect Mobile LAN bridge and issue a fresh password",
			resps: []respUnit{
				{http.StatusOK, controllers.MobileStatusResponse{}},
				{http.StatusForbidden, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/mobile/enable-lan-only", id: "enableMobileLANOnly", tag: "mobile",
			summary: "Enable the authenticated LAN bridge without a managed public tunnel",
			resps: []respUnit{
				{http.StatusOK, controllers.MobileStatusResponse{}},
				{http.StatusForbidden, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/mobile/enable-loopback-only", id: "enableMobileLoopbackOnly", tag: "mobile",
			summary: "Enable authenticated host access on loopback without a managed tunnel",
			resps: []respUnit{
				{http.StatusOK, controllers.MobileStatusResponse{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusForbidden, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/mobile/disable", id: "disableMobile", tag: "mobile",
			summary: "Disable the Connect Mobile LAN bridge",
			resps: []respUnit{
				{http.StatusOK, controllers.MobileStatusResponse{}},
				{http.StatusForbidden, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/mobile/regenerate", id: "regenerateMobile", tag: "mobile",
			summary: "Revoke every device: rotate the pairing password, remove all device tokens and unlink the account",
			resps: []respUnit{
				{http.StatusOK, controllers.MobileStatusResponse{}},
				{http.StatusForbidden, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/mobile/keep-awake", id: "setMobileKeepAwake", tag: "mobile",
			summary: "Keep this Mac from idle-sleeping while Connect Mobile is on",
			reqBody: controllers.SetKeepAwakeRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.MobileStatusResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusForbidden, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
	}
}

// mobileDeviceOperations declares the desktop-only mobile device roster
// routes. These sit under /api/v1/mobile — like mobileOperations above — so
// they inherit the LAN listener's transport-level block; a paired phone can
// neither list nor manage the household's other devices. Must stay 1:1 with
// the routes mountMobileDevices registers (enforced by the parity test).
func mobileDeviceOperations() []operation {
	return []operation{
		{
			method: http.MethodGet, path: "/api/v1/mobile/devices", id: "listMobileDevices", tag: "mobile",
			summary: "List the devices that can reach this host, with their live status",
			resps: []respUnit{
				{http.StatusOK, controllers.MobileDevicesResponse{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusServiceUnavailable, envelope.APIError{}},
			},
		},
		{
			method: http.MethodDelete, path: "/api/v1/mobile/devices/{id}", id: "removeMobileDevice", tag: "mobile",
			summary:    "Remove a device: revoke its token and stop its notifications",
			pathParams: []any{controllers.MobileDeviceIDParam{}},
			resps: []respUnit{
				{http.StatusNoContent, nil},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusServiceUnavailable, envelope.APIError{}},
			},
		},
	}
}

// importOperations declares the /import operations. Must stay 1:1 with
// the routes ImportController.Register mounts (enforced by the parity test).
func importOperations() []operation {
	return []operation{
		{method: http.MethodGet, path: "/api/v1/session-import", id: "scanSessionImport", tag: "import", summary: "Preview readable local agent histories from Git folders and Standalone", resps: []respUnit{{http.StatusOK, sessionimport.Preview{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}}},
		{method: http.MethodPost, path: "/api/v1/session-import", id: "importSelectedSessions", tag: "import", summary: "Import selected histories as idle AO sessions without starting providers", reqBody: controllers.SessionImportRequest{}, resps: []respUnit{{http.StatusOK, controllers.SessionImportResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}}},

		{
			method: http.MethodPost, path: "/api/v1/imports/validate", id: "validateImport", tag: "import",
			summary: "Validate a selected folder for project import onboarding",
			reqBody: importsvc.ImportValidationInput{},
			resps: []respUnit{
				{http.StatusOK, importsvc.ImportValidationResult{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/imports/prepare-git", id: "prepareImportGit", tag: "import",
			summary: "Run approved Git preparation actions for project import onboarding",
			reqBody: importsvc.GitPreparationInput{},
			resps: []respUnit{
				{http.StatusOK, importsvc.GitPreparationResult{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
	}
}

// fsOperations declares the read-only filesystem-browsing operations. Must stay
// 1:1 with the routes FSController.Register mounts (enforced by the parity test).
func fsOperations() []operation {
	return []operation{
		{
			method: http.MethodGet, path: "/api/v1/fs/dirs", id: "listDirs", tag: "fs",
			summary:    "List the subdirectories of a directory on the daemon host",
			pathParams: []any{controllers.ListDirsQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ListDirsResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusForbidden, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
	}
}

func notificationOperations() []operation {
	return []operation{
		{
			method: http.MethodGet, path: "/api/v1/notifications", id: "listNotifications", tag: "notifications",
			summary:    "List notification history",
			pathParams: []any{controllers.ListNotificationsQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ListNotificationsResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPatch, path: "/api/v1/notifications/{id}", id: "markNotificationRead", tag: "notifications",
			summary:    "Mark a notification read",
			pathParams: []any{controllers.NotificationIDParam{}},
			reqBody:    controllers.MarkNotificationReadRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.NotificationEnvelope{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodDelete, path: "/api/v1/notifications/{id}", id: "deleteNotification", tag: "notifications",
			summary:    "Delete a notification",
			pathParams: []any{controllers.NotificationIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.NotificationEnvelope{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/notifications/read-all", id: "markAllNotificationsRead", tag: "notifications",
			summary: "Mark notifications read",
			reqBody: controllers.MarkAllNotificationsReadRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.MarkAllNotificationsReadResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/notifications/stream", id: "streamNotifications", tag: "notifications",
			summary:    "Stream notification changes",
			pathParams: []any{controllers.NotificationStreamQuery{}},
			resps: []respUnit{
				{http.StatusOK, ""},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
			contentTypes: map[int]string{http.StatusOK: "text/event-stream"},
		},
		{
			method: http.MethodDelete, path: "/api/v1/notifications", id: "clearNotifications", tag: "notifications",
			summary: "Clear all notifications",
			resps: []respUnit{
				{http.StatusOK, controllers.ClearNotificationsResponse{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
	}
}

func reviewOperations() []operation {
	return []operation{
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/reviews", id: "listReviews", tag: "reviews",
			summary:    "List a worker's code-review runs",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ListReviewsResponse{}},
				{http.StatusUnprocessableEntity, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/reviews/trigger", id: "triggerReview", tag: "reviews",
			summary:    "Trigger a code review of a worker's PR",
			pathParams: []any{controllers.SessionIDParam{}},
			// Optional: an empty body runs under the project's configured reviewer.
			reqBody:         controllers.TriggerReviewRequest{},
			optionalReqBody: true,
			resps: []respUnit{
				{http.StatusOK, controllers.TriggerReviewResponse{}},
				{http.StatusCreated, controllers.TriggerReviewResponse{}},
				{http.StatusUnprocessableEntity, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/reviews/comments/resolve", id: "resolveReviewComment", tag: "reviews",
			summary:    "Resolve an external review comment thread",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.ResolveReviewCommentRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.ResolveReviewCommentResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusUnprocessableEntity, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/reviews/rerequest", id: "requestRereview", tag: "reviews",
			summary:    "Ask an external reviewer to re-review a worker's PR",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.RequestRereviewRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.RequestRereviewResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusUnprocessableEntity, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/reviews/cancel", id: "cancelReview", tag: "reviews",
			summary:    "Cancel a running code review",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.CancelReviewResponse{}},
				{http.StatusUnprocessableEntity, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/reviews/kill", id: "killReviewSession", tag: "reviews",
			summary:    "Archive reviewers and retain history, including on closed tasks",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.KillReviewResponse{}},
				{http.StatusUnprocessableEntity, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/reviews/restore", id: "restoreReviewSession", tag: "reviews",
			summary:    "Restore a worker's reviewer terminal session",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.RestoreReviewResponse{}},
				{http.StatusUnprocessableEntity, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},

		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/reviews/settings", id: "getTaskReviewerSettings", tag: "reviews",
			summary:    "Get the task reviewer roster, including before a PR exists",
			pathParams: []any{controllers.SessionIDParam{}},
			resps:      []respUnit{{http.StatusOK, controllers.TaskReviewerSettingsResponse{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPut, path: "/api/v1/sessions/{sessionId}/reviews/settings", id: "setTaskReviewerSettings", tag: "reviews",
			summary:    "Save task reviewers, preserving pinned workflow roles and active reservations. Optional native reviewers can be skipped.",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.SetTaskReviewerSettingsRequest{},
			resps:      []respUnit{{http.StatusOK, domain.TaskReviewerSettings{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusUnprocessableEntity, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/reviews/switch", id: "switchReviewSession", tag: "reviews",
			summary:    "Switch a worker's reviewer harness",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.SetSessionReviewerRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.ListReviewsResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusUnprocessableEntity, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/reviews/submit", id: "submitReview", tag: "reviews",
			summary:    "Record a reviewer's result for a worker's PR",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.SubmitReviewInput{},
			resps: []respUnit{
				{http.StatusOK, controllers.ReviewRunResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusUnprocessableEntity, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
	}
}

type eventsQuery struct {
	After *string `query:"after,omitempty" description:"Replay events after a non-negative sequence, or use latest to start at the current head. Last-Event-ID overrides latest on reconnect."`
}

func eventOperations() []operation {
	return []operation{
		{
			method: http.MethodGet, path: "/api/v1/events", id: "streamEvents", tag: "events",
			summary:    "Stream CDC events with durable replay",
			pathParams: []any{eventsQuery{}},
			resps: []respUnit{
				{http.StatusOK, ""},
				{status: http.StatusBadRequest, body: envelope.APIError{}},
				{status: http.StatusInternalServerError, body: envelope.APIError{}},
				{status: http.StatusNotImplemented, body: envelope.APIError{}},
			},
			contentTypes: map[int]string{http.StatusOK: "text/event-stream"},
		},
	}
}

// projectOperations declares the canonical /projects operations. The set must
// stay 1:1 with the routes ProjectsController.Register mounts —
// TestRouteSpecParity fails the build otherwise.
func projectOperations() []operation {
	return []operation{
		{
			method: http.MethodGet, path: "/api/v1/projects/archived", id: "listArchivedProjects", tag: "projects",
			summary: "List archived project registrations without starting agents",
			resps:   []respUnit{{http.StatusOK, controllers.ListProjectsResponse{}}, {http.StatusInternalServerError, envelope.APIError{}}},
		},
		{
			method: http.MethodPost, path: "/api/v1/projects/{id}/restore", id: "restoreProject", tag: "projects",
			summary:    "Restore project registration and settings; sessions remain archived",
			pathParams: []any{controllers.ProjectIDParam{}},
			resps:      []respUnit{{http.StatusOK, controllers.ProjectResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}},
		},
		{
			method: http.MethodGet, path: "/api/v1/projects", id: "listProjects", tag: "projects",
			summary: "List all registered projects (active + degraded)",
			resps: []respUnit{
				{http.StatusOK, controllers.ListProjectsResponse{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/projects", id: "addProject", tag: "projects",
			summary: "Register a project or workspace with optional child repository selection",
			reqBody: projectsvc.AddInput{},
			resps: []respUnit{
				{http.StatusCreated, controllers.ProjectResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/projects/clone", id: "cloneProject", tag: "projects",
			summary: "Clone and register a project from a git repository URL",
			reqBody: projectsvc.CloneInput{},
			resps: []respUnit{
				{http.StatusCreated, controllers.ProjectResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusServiceUnavailable, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/projects/clone/check", id: "checkCloneDestination", tag: "projects",
			summary: "Check a clone destination and normalize its repository URL without network access",
			reqBody: projectsvc.CloneInput{},
			resps: []respUnit{
				{http.StatusOK, projectsvc.CloneDestination{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/projects/clone/prepare", id: "prepareCloneProject", tag: "projects",
			summary: "Clone a project without registering it so Git setup can be completed",
			reqBody: projectsvc.CloneInput{},
			resps: []respUnit{
				{http.StatusOK, projectsvc.ClonePreparationResult{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusServiceUnavailable, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/projects/clone/prepare/stream", id: "prepareCloneProjectStream", tag: "projects",
			summary: "Clone a project without registering it, streaming each git step as a server-sent event",
			reqBody: projectsvc.CloneInput{},
			resps: []respUnit{
				{http.StatusOK, controllers.ClonePrepareStreamEvent{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
			contentTypes: map[int]string{http.StatusOK: "text/event-stream"},
		},
		{
			method: http.MethodPost, path: "/api/v1/projects/clone/cleanup", id: "cleanupPreparedClone", tag: "projects",
			summary: "Remove an abandoned clone created for project preparation",
			reqBody: projectsvc.ClonePreparationCleanupInput{},
			resps: []respUnit{
				{http.StatusNoContent, nil},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/projects/initialize", id: "initializeProjectRepository", tag: "projects",
			summary: "Initialize a selected folder as a Git repository with an initial commit",
			reqBody: projectsvc.InitializeRepositoryInput{},
			resps: []respUnit{
				{http.StatusOK, projectsvc.InitializeRepositoryResult{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		}, {
			method: http.MethodGet, path: "/api/v1/projects/{id}", id: "getProject", tag: "projects",
			summary:    "Fetch one project; discriminates ok vs degraded",
			pathParams: []any{controllers.ProjectIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.GetProjectResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/projects/{id}/workspace-repos/candidates", id: "workspaceRepoCandidates", tag: "projects",
			summary:    "List ready direct child repositories available to add to a workspace",
			pathParams: []any{controllers.ProjectIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.WorkspaceRepoCandidatesResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/projects/{id}/workspace-repos", id: "addWorkspaceRepo", tag: "projects",
			summary:    "Register a direct child repository for future workspace checkouts",
			pathParams: []any{controllers.ProjectIDParam{}},
			reqBody:    controllers.AddWorkspaceRepoInput{},
			resps: []respUnit{
				{http.StatusOK, controllers.ProjectResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPut, path: "/api/v1/projects/{id}", id: "updateProjectSettings", tag: "projects",
			summary:    "Atomically replace a project's display name and config",
			pathParams: []any{controllers.ProjectIDParam{}},
			reqBody:    projectsvc.UpdateSettingsInput{},
			resps: []respUnit{
				{http.StatusOK, controllers.ProjectResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPut, path: "/api/v1/projects/{id}/config", id: "setProjectConfig", tag: "projects",
			summary:    "Replace a project's per-project config",
			pathParams: []any{controllers.ProjectIDParam{}},
			reqBody:    projectsvc.SetConfigInput{},
			resps: []respUnit{
				{http.StatusOK, controllers.ProjectResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPatch, path: "/api/v1/projects/{id}/permissions", id: "setProjectPermissions", tag: "projects",
			summary:    "Remember project permissions for future sessions",
			pathParams: []any{controllers.ProjectIDParam{}, controllers.ProjectPolicyHeader{}},
			reqBody:    projectsvc.SetPermissionsInput{},
			resps: []respUnit{
				{http.StatusOK, controllers.ProjectResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusForbidden, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodDelete, path: "/api/v1/projects/{id}/permissions", id: "forgetProjectPermissions", tag: "projects",
			summary:    "Forget remembered project permissions",
			pathParams: []any{controllers.ProjectIDParam{}, controllers.ProjectPolicyHeader{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ProjectResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusForbidden, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodDelete, path: "/api/v1/projects/{id}", id: "removeProject", tag: "projects",
			summary:    "Remove a project; stops sessions, cleans workspaces, unregisters",
			pathParams: []any{controllers.ProjectIDParam{}},
			resps: []respUnit{
				{http.StatusOK, projectsvc.RemoveResult{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
	}
}

func sessionOperations() []operation {
	return []operation{
		{
			method: http.MethodGet, path: "/api/v1/sessions", id: "listSessions", tag: "sessions",
			summary:    "List sessions with optional compact rows, standalone Chat scope and project task ordering",
			pathParams: []any{controllers.ListSessionsQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ListSessionsResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions", id: "spawnSession", tag: "sessions",
			summary: "Spawn a session with optional task reviewers and memories (task agent memories default on when configured)",
			reqBody: controllers.SpawnSessionRequest{},
			resps: []respUnit{
				{http.StatusCreated, controllers.SpawnSessionResponse{}},
				{http.StatusForbidden, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}", id: "getSession", tag: "sessions",
			summary:    "Fetch one session",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.SessionResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/pin", id: "pinSession", tag: "sessions",
			summary:    "Pin a session",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.SessionResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodDelete, path: "/api/v1/sessions/{sessionId}/pin", id: "unpinSession", tag: "sessions",
			summary:    "Unpin a session",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.SessionResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/preview/files/*", id: "getSessionPreviewFile", tag: "sessions",
			summary:    "Serve a static browser preview file from a session workspace or artifact directory",
			pathParams: []any{controllers.SessionIDParam{}, controllers.PreviewFileQuery{}},
			resps: []respUnit{
				{http.StatusOK, ""},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
			contentTypes: map[int]string{http.StatusOK: "text/html"},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/artifact-files/*", id: "getSessionArtifactFile", tag: "sessions",
			summary:    "Serve a session artifact file sandboxed, an HTML page with the render theme bootstrap",
			pathParams: []any{controllers.SessionIDParam{}, renderSourceQuery{}},
			resps: []respUnit{
				{http.StatusOK, ""},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
			contentTypes: map[int]string{http.StatusOK: "text/html"},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/artifact-events", id: "streamSessionArtifactChanges", tag: "sessions",
			summary:    "Stream changes to the files in a session's artifact directory",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, ""},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
			contentTypes: map[int]string{http.StatusOK: "text/event-stream"},
		},
		{
			method: http.MethodDelete, path: "/api/v1/sessions/{sessionId}/artifact-files", id: "deleteSessionArtifactFile", tag: "sessions",
			summary:    "Delete one file from a session's artifact directory and return the session with its refreshed artifact list",
			pathParams: []any{controllers.SessionIDParam{}, controllers.ArtifactFileQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.SessionResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPut, path: "/api/v1/sessions/{sessionId}/artifact-files", id: "updateSessionArtifactFile", tag: "sessions",
			summary:    "Replace the text content of one file in a session's artifact directory",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.UpdateArtifactFileRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.ArtifactFileResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/artifact-versions", id: "listSessionArtifactVersions", tag: "sessions",
			summary:    "List the saved versions of one file in a session's artifact directory",
			pathParams: []any{controllers.SessionIDParam{}, controllers.ArtifactVersionQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ListArtifactVersionsResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/artifact-versions/{version}", id: "getSessionArtifactVersion", tag: "sessions",
			summary:    "Read one saved version of an artifact file",
			pathParams: []any{controllers.SessionIDParam{}, controllers.ArtifactVersionParam{}, controllers.ArtifactVersionQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ArtifactVersionResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/artifact-registrations", id: "registerSessionArtifacts", tag: "sessions",
			summary:    "Register artifacts and optionally author primary results with supporting evidence",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.RegisterArtifactsRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.RegisterArtifactsResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/artifact-versions/sync", id: "syncSessionArtifactVersions", tag: "sessions",
			summary:    "Record an artifact file's unrecorded edit, then list its saved versions",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.SyncArtifactVersionsRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.ListArtifactVersionsResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/artifact-versions/restore", id: "restoreSessionArtifactVersion", tag: "sessions",
			summary:    "Restore an artifact file to an earlier saved version",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.RestoreArtifactVersionRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.ArtifactFileResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/attachments", id: "stageSessionAttachments", tag: "sessions",
			summary:    "Write images into a running session's worktree and return their paths",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.StageSessionAttachmentsRequest{},
			resps: []respUnit{
				{http.StatusCreated, controllers.StageSessionAttachmentsResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/workspace/manifest", id: "getSessionWorkspaceManifest", tag: "sessions",
			summary:    "Get the compact changed-file manifest for the initial workspace review paint",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.WorkspaceManifestResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/workspace/history", id: "getSessionWorkspaceHistory", tag: "sessions",
			summary:    "Get lazy commit and upstream metadata for a workspace review",
			pathParams: []any{controllers.SessionIDParam{}, controllers.WorkspaceHistoryQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.WorkspaceHistoryResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/workspace/history/selection", id: "getSessionWorkspaceCommitSelection", tag: "sessions",
			summary:    "Resolve ticked commits, or a view's whole range, to their combined changed files",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.WorkspaceCommitSelectionRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.WorkspaceCommitSelectionResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/workspace/branches", id: "listSessionWorkspaceBranches", tag: "sessions",
			summary:    "List the local branches and pull requests a workspace review can read, checked-out branch first",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.WorkspaceBranchesResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/workspace/paths", id: "listSessionWorkspacePaths", tag: "sessions",
			summary:    "List non-deleted workspace paths for chat links and mentions",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ListWorkspacePathsResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/workspace/files", id: "listSessionWorkspaceFiles", tag: "sessions",
			summary:    "List files in a session workspace with git change status",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ListWorkspaceFilesResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/pr/{prNumber}/files", id: "listSessionPRFiles", tag: "sessions",
			summary:    "List the exact base-to-head changed files for an associated pull request",
			pathParams: []any{controllers.SessionIDParam{}, controllers.PRNumberParam{}, controllers.PRFilesQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ListPRFilesResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/pr/{prNumber}/file", id: "getSessionPRFile", tag: "sessions",
			summary:    "Read one file from an associated pull request base-to-head diff",
			pathParams: []any{controllers.SessionIDParam{}, controllers.PRNumberParam{}, controllers.PRFileQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.WorkspaceFileResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/workspace/events", id: "streamSessionWorkspaceChanges", tag: "sessions",
			summary:    "Stream session workspace file changes",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, ""},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
			contentTypes: map[int]string{http.StatusOK: "text/event-stream"},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/conversation/file-references/resolve", id: "resolveFileReference", tag: "sessions",
			summary:    "Resolve the current source of a captured file annotation without modifying it",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.ConversationFileReferenceRequest{},
			resps:      []respUnit{{http.StatusOK, controllers.ResolveFileReferenceResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/workspace/file", id: "getSessionWorkspaceFile", tag: "sessions",
			summary:    "Read one session workspace file and its git diff",
			pathParams: []any{controllers.SessionIDParam{}, controllers.WorkspaceFileQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.WorkspaceFileResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPut, path: "/api/v1/sessions/{sessionId}/workspace/file", id: "updateSessionWorkspaceFile", tag: "sessions",
			summary:    "Replace one existing text file in a session workspace",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.UpdateWorkspaceFileRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.WorkspaceFileResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/workspace/diffs", id: "getSessionWorkspaceDiffs", tag: "sessions",
			summary:    "Read grouped unified patches for a bounded set of workspace files",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.WorkspaceDiffRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.WorkspaceDiffsResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/workspace/file/revision", id: "getSessionWorkspaceFileRevision", tag: "sessions",
			summary:    "Read one comparison side, optionally including a pinned changed file’s original bytes",
			pathParams: []any{controllers.SessionIDParam{}, controllers.WorkspaceFileRevisionQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.WorkspaceFileRevisionResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/pr/{prNumber}/file/revision", id: "getSessionPRFileRevision", tag: "sessions",
			summary:    "Read one text-capable side of a pull request comparison",
			pathParams: []any{controllers.SessionIDParam{}, controllers.PRNumberParam{}, controllers.PRFileRevisionQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.WorkspaceFileRevisionResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/workspace/search", id: "searchSessionWorkspaceFiles", tag: "sessions",
			summary:    "Search visible workspace file paths",
			pathParams: []any{controllers.SessionIDParam{}, controllers.WorkspaceSearchQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.WorkspaceFileSearchResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/workspace/search/content", id: "searchSessionWorkspaceContent", tag: "sessions",
			summary:    "Search the contents of visible workspace files",
			pathParams: []any{controllers.SessionIDParam{}, controllers.WorkspaceContentSearchQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.WorkspaceContentSearchResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/workspace/linked-worktree", id: "getLinkedWorkspaceFiles", tag: "sessions",
			summary:    "Review changes in a registered worktree of this session's repository",
			pathParams: []any{controllers.SessionIDParam{}, controllers.WorkspaceResolveQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.LinkedWorkspaceFilesResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},

		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/memory-context", id: "getSessionMemoryContext", tag: "sessions",
			pathParams: []any{controllers.SessionIDParam{}},
			resps:      []respUnit{{http.StatusOK, controllers.SessionMemoryContextResponse{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/memory-file", id: "getSessionMemoryFile", tag: "sessions",
			summary:    "Read current UTF-8 memory file content (at most 1 MiB) beneath the configured memory directory",
			pathParams: []any{controllers.SessionIDParam{}, controllers.MemoryFileQuery{}},
			resps:      []respUnit{{http.StatusOK, controllers.MemoryFileResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusUnprocessableEntity, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/workspace/resolve", id: "resolveSessionWorkspacePath", tag: "sessions",
			summary:    "Classify a path as a workspace file, a session artifact, or neither",
			pathParams: []any{controllers.SessionIDParam{}, controllers.WorkspaceResolveQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.WorkspacePathResolutionResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/desktop/sessions/{sessionId}/workspace", id: "getDesktopSessionWorkspace", tag: "sessions",
			summary:    "Resolve a session workspace for the loopback desktop supervisor",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.DesktopWorkspaceLocationResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/desktop/sessions/{sessionId}/artifacts", id: "getDesktopSessionArtifacts", tag: "sessions",
			summary:    "Resolve a session artifact directory for the loopback desktop supervisor",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.DesktopArtifactLocationResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/workspace/file/blob", id: "getSessionWorkspaceFileBlob", tag: "sessions",
			summary:    "Read one side of a session workspace image file",
			pathParams: []any{controllers.SessionIDParam{}, controllers.WorkspaceFileBlobQuery{}},
			resps: []respUnit{
				{http.StatusOK, ""},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
			contentTypes: map[int]string{http.StatusOK: "application/octet-stream"},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/workspace/tree", id: "listSessionWorkspaceTree", tag: "sessions",
			summary:    "List one directory level of a session workspace's full file tree, git-status decorated",
			pathParams: []any{controllers.SessionIDParam{}, controllers.WorkspaceTreeQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ListWorkspaceTreeResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/pr", id: "listSessionPRs", tag: "sessions",
			summary:    "List pull requests owned by a session",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ListSessionPRsResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/fork-options", id: "getSessionForkOptions", tag: "sessions",
			summary:    "Report whether a session can be forked",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.SessionForkOptionsResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/fork", id: "forkSession", tag: "sessions",
			summary:    "Fork a session at a finished turn",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.ForkSessionRequest{},
			resps: []respUnit{
				{http.StatusCreated, controllers.ForkSessionResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/pr/claim", id: "claimSessionPR", tag: "sessions",
			summary:    "Claim an existing pull request for a session",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.ClaimPRRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.ClaimPRResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusUnprocessableEntity, envelope.APIError{}},
				{http.StatusServiceUnavailable, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPatch, path: "/api/v1/sessions/{sessionId}", id: "renameSession", tag: "sessions",
			summary:    "Rename a session display name",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.RenameSessionRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.RenameSessionResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPatch, path: "/api/v1/sessions/{sessionId}/merge-policy", id: "setSessionMergePolicy", tag: "sessions",
			summary:    "Configure whether PR completion terminates the session",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.SetSessionMergePolicyRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.SetSessionMergePolicyResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPatch, path: "/api/v1/sessions/{sessionId}/auto-inject-review", id: "setSessionAutoInjectReview", tag: "sessions",
			summary:    "Set the auto-inject review setting for a session",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.SetSessionAutoInjectReviewRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.SetSessionAutoInjectReviewResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPatch, path: "/api/v1/sessions/{sessionId}/auto-inject-ci", id: "setSessionAutoInjectCI", tag: "sessions",
			summary:    "Set automatic CI-failure injection for a session and its PRs",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.SetSessionAutoInjectCIRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.SetSessionAutoInjectCIResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPut, path: "/api/v1/sessions/{sessionId}/reviewer", id: "setSessionReviewer", tag: "sessions",
			summary:    "Set the reviewer harness for a session",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.SetSessionReviewerRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.SessionResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusUnprocessableEntity, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPut, path: "/api/v1/sessions/{sessionId}/auto-review", id: "setSessionAutoReview", tag: "sessions",
			summary:    "Enable or disable automatic review for a session",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.SetSessionAutoReviewRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.SessionResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/cleanup", id: "cleanupSessions", tag: "sessions",
			summary:    "Clean up terminated session workspaces",
			pathParams: []any{controllers.CleanupSessionsQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.CleanupSessionsResponse{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/restore", id: "restoreSession", tag: "sessions",
			summary:    "Restore a terminated session",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.RestoreSessionResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/stop-agents", id: "stopAgents", tag: "sessions",
			summary:    "Stop agents while preserving sessions, conversations and workspaces",
			pathParams: []any{controllers.AgentRevisionQuery{}},
			reqBody:    controllers.StopAgentsRequest{},
			resps: []respUnit{
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusOK, controllers.StopAgentsResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/exit-agent", id: "exitAgent", tag: "sessions",
			summary:    "Exit the agent while preserving its AO session",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.ExitAgentResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/resume-agent", id: "resumeAgent", tag: "sessions",
			summary:    "Resume an exited agent in its existing session",
			pathParams: []any{controllers.SessionIDParam{}, controllers.ResumeAgentQuery{}, controllers.AgentRevisionQuery{}},
			resps: []respUnit{
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusOK, controllers.ResumeAgentResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/interface-transition", id: "getSessionInterfaceTransition", tag: "sessions",
			summary:    "Inspect TUI and Chat interface handoff support and progress",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.SessionInterfaceTransitionStatusResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},

		{method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/task-agents", id: "listTaskAgents", tag: "sessions", summary: "List a task's independent agents including archived history", pathParams: []any{controllers.SessionIDParam{}}, resps: []respUnit{{http.StatusOK, controllers.TaskAgentsResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}}},
		{method: http.MethodPatch, path: "/api/v1/sessions/{sessionId}/task-agent", id: "manageTaskAgent", tag: "sessions", summary: "Lock, unlock, archive, restore or rename an independent task agent", pathParams: []any{controllers.SessionIDParam{}}, reqBody: controllers.TaskAgentActionRequest{}, resps: []respUnit{{http.StatusOK, controllers.SessionResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}}},
		{method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/task-agent/terminal-history", id: "taskAgentTerminalHistory", tag: "sessions", summary: "Read retained terminal output without starting the agent", pathParams: []any{controllers.SessionIDParam{}}, resps: []respUnit{{http.StatusOK, controllers.TaskAgentTerminalHistoryResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}}},

		{method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/auto-merge", id: "getTaskAutoMerge", tag: "sessions", summary: "Read effective daemon Auto Merge policy and status", pathParams: []any{controllers.SessionIDParam{}}, resps: []respUnit{{http.StatusOK, controllers.TaskAutoMergeResponse{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}}},
		{method: http.MethodPut, path: "/api/v1/sessions/{sessionId}/auto-merge", id: "setTaskAutoMerge", tag: "sessions", summary: "Explicitly opt a direct task into daemon Auto Merge for current and future PRs", pathParams: []any{controllers.SessionIDParam{}}, reqBody: controllers.SetTaskAutoMergeRequest{}, resps: []respUnit{{http.StatusOK, controllers.TaskAutoMergeResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}}},
		{method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/cost-limit", id: "getTaskCostLimit", tag: "sessions", summary: "Read a task cost limit and reported USD total", pathParams: []any{controllers.SessionIDParam{}}, resps: []respUnit{{http.StatusOK, controllers.TaskCostLimitResponse{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}}},
		{method: http.MethodPut, path: "/api/v1/sessions/{sessionId}/cost-limit", id: "setTaskCostLimit", tag: "sessions", summary: "Set or remove a task cost limit", pathParams: []any{controllers.SessionIDParam{}}, reqBody: controllers.SetTaskCostLimitRequest{}, resps: []respUnit{{http.StatusOK, controllers.TaskCostLimitResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}}},
		{method: http.MethodGet, path: "/api/v1/settings/harness-costs", id: "getHarnessCostSettings", tag: "settings", summary: "Read host harness cost counting settings", resps: []respUnit{{http.StatusOK, controllers.HarnessCostSettingsResponse{}}}},
		{method: http.MethodPut, path: "/api/v1/settings/harness-costs", id: "setHarnessCostSettings", tag: "settings", summary: "Set whether a harness counts towards task cost limits", reqBody: controllers.SetHarnessCostSettingRequest{}, resps: []respUnit{{http.StatusOK, controllers.HarnessCostSettingsResponse{}}, {http.StatusBadRequest, envelope.APIError{}}}},
		{method: http.MethodGet, path: "/api/v1/usage/tasks", id: "getTaskUsage", tag: "usage", summary: "Read task tokens and recorded Claude cost including archived child agents and reviewers", pathParams: []any{controllers.TaskUsageQuery{}}, resps: []respUnit{{http.StatusOK, controllers.TaskUsageResponse{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}}},
		{method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/context", id: "getSessionContext", tag: "sessions", summary: "Inspect measured context and recorded source text without starting an agent", pathParams: []any{controllers.SessionIDParam{}}, resps: []respUnit{{http.StatusOK, controllers.SessionContextResponse{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}}},
		{method: http.MethodGet, path: "/api/v1/reviews/{reviewId}/context", id: "getReviewContext", tag: "reviews", summary: "Inspect reviewer context and recorded source text without starting an agent", pathParams: []any{controllers.ReviewIDParam{}}, resps: []respUnit{{http.StatusOK, controllers.SessionContextResponse{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}}},
		{method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/chat-costs", id: "getSessionChatCosts", tag: "sessions", summary: "Read bounded Claude chat cost intervals", pathParams: []any{controllers.SessionIDParam{}}, resps: []respUnit{{http.StatusOK, controllers.ChatCostsResponse{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}}},
		{method: http.MethodGet, path: "/api/v1/reviews/{reviewId}/chat-costs", id: "getReviewChatCosts", tag: "reviews", summary: "Read bounded Claude chat cost intervals", pathParams: []any{controllers.ReviewIDParam{}}, resps: []respUnit{{http.StatusOK, controllers.ChatCostsResponse{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}}},
		{method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/timeline", id: "getSessionTimeline", tag: "sessions", summary: "Read a bounded session timeline without thinking content", pathParams: []any{controllers.SessionIDParam{}, controllers.SessionTimelineQuery{}}, resps: []respUnit{{http.StatusOK, controllers.SessionTimelineResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}}},
		{method: http.MethodGet, path: "/api/v1/reviews/{reviewId}/timeline", id: "getReviewTimeline", tag: "reviews", summary: "Read a bounded reviewer timeline", pathParams: []any{controllers.ReviewIDParam{}, controllers.SessionTimelineQuery{}}, resps: []respUnit{{http.StatusOK, controllers.SessionTimelineResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}}},
		{
			method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/cost", id: "getSessionCost", tag: "sessions",
			summary:    "Read the current native harness session's cost estimate",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.SessionCostResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/interface-transition", id: "startSessionInterfaceTransition", tag: "sessions",
			summary:    "Switch a live session between its TUI and Chat controllers",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.StartSessionInterfaceTransitionRequest{},
			resps: []respUnit{
				{http.StatusAccepted, controllers.StartSessionInterfaceTransitionResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodDelete, path: "/api/v1/sessions/{sessionId}/interface-transition", id: "cancelSessionInterfaceTransition", tag: "sessions",
			summary:    "Cancel an interface handoff before its source controller stops",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusAccepted, controllers.CancelSessionInterfaceTransitionResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPut, path: "/api/v1/sessions/{sessionId}/interface-transition/{transitionId}/notice-acknowledgement", id: "acknowledgeSessionInterfaceTransitionNotice", tag: "sessions",
			summary:    "Acknowledge a failed or recovered interface handoff notice",
			pathParams: []any{controllers.SessionIDParam{}, controllers.SessionInterfaceTransitionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.InterfaceTransitionNoticeAckResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{method: http.MethodGet, path: "/api/v1/projects/{projectId}/workflows", id: "getWorkflowCatalogue", tag: "sessions", summary: "List project workflows, preview capabilities, exact call contracts and expansion limits", pathParams: []any{controllers.WorkQueueProjectIDParam{}, controllers.WorkflowCatalogueQuery{}}, resps: []respUnit{{http.StatusOK, controllers.WorkflowCatalogue{}}, {http.StatusConflict, envelope.APIError{}}}},
		{method: http.MethodPost, path: "/api/v1/projects/{projectId}/workflows/simulate", id: "simulateWorkflow", tag: "sessions", summary: "Replay synthetic workflow inputs in memory", pathParams: []any{controllers.WorkQueueProjectIDParam{}}, reqBody: flow.SimulationRequest{}, resps: []respUnit{{http.StatusOK, flow.SimulationTrace{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusForbidden, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}}},
		{method: http.MethodPost, path: "/api/v1/projects/{projectId}/workflows/manage", id: "manageWorkflow", tag: "sessions", summary: "Inspect uses or manage a project workflow at its expected revision", pathParams: []any{controllers.WorkQueueProjectIDParam{}}, reqBody: flow.LibraryRequest{}, resps: []respUnit{{http.StatusOK, flow.Usage{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusForbidden, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}}},
		{method: http.MethodPost, path: "/api/v1/projects/{projectId}/workflows/activity", id: "workflowActivity", tag: "sessions", summary: "Read project workflow selections or recorded runs", pathParams: []any{controllers.WorkQueueProjectIDParam{}}, reqBody: store.WorkflowActivityRequest{}, resps: []respUnit{{http.StatusOK, store.WorkflowActivityPage{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusForbidden, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}}},
		{method: http.MethodPost, path: "/api/v1/projects/{projectId}/workflows/templates", id: "workflowTemplates", tag: "sessions", summary: "Inspect or manage versioned project agent templates", pathParams: []any{controllers.WorkQueueProjectIDParam{}}, reqBody: flow.TemplateRequest{}, resps: []respUnit{{http.StatusOK, flow.TemplateResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusForbidden, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}}},
		{method: http.MethodPost, path: "/api/v1/projects/{projectId}/workflows", id: "editWorkflow", tag: "sessions", summary: "Check task readiness, preview a panel replacement, inspect, save, move or publish a workflow", pathParams: []any{controllers.WorkQueueProjectIDParam{}}, reqBody: controllers.WorkflowEdit{}, resps: []respUnit{{http.StatusOK, flow.Preview{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}}},
		{method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/workflow/run", id: "getWorkflowRun", tag: "sessions", summary: "Inspect a pinned workflow, merge evidence, earlier activity or an ended run’s question", pathParams: []any{controllers.SessionIDParam{}, controllers.WorkflowRunQuery{}}, resps: []respUnit{{http.StatusOK, workflowsvc.Inspection{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusForbidden, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}}},
		{method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/workflow/run", id: "decideWorkflowGate", tag: "sessions", summary: "Decide a pinned workflow gate or request a receipt recheck", pathParams: []any{controllers.SessionIDParam{}}, reqBody: workflowsvc.GateInput{}, resps: []respUnit{{http.StatusOK, workflowsvc.Inspection{}}, {http.StatusForbidden, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}}},
		{method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/workflow/agent", id: "workflowAgent", tag: "sessions", summary: "Read assigned inputs or submit a typed workflow result", pathParams: []any{controllers.SessionIDParam{}}, reqBody: controllers.WorkflowAgentRequest{}, resps: []respUnit{{http.StatusOK, controllers.WorkflowAgentResponse{}}, {http.StatusConflict, envelope.APIError{}}}},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/workflow/agent/artifact", id: "workflowAgentArtifact", tag: "sessions",
			summary:    "Read up to 8 MiB of an assigned workflow artifact at a byte offset (short reply ends file)",
			pathParams: []any{controllers.SessionIDParam{}}, reqBody: controllers.WorkflowAgentArtifactRequest{},
			resps: []respUnit{
				{http.StatusOK, ""},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusForbidden, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
			},
			contentTypes: map[int]string{http.StatusOK: "application/octet-stream"},
		},
		{method: http.MethodGet, path: "/api/v1/task-types", id: "getTaskTypes", tag: "sessions", summary: "Supported task types and workflow revisions. Implementation defaults to ao.implementation@1", resps: []respUnit{{http.StatusOK, controllers.TaskTypesResponse{}}}},
		{method: http.MethodGet, path: "/api/v1/inbox", id: "getInbox", tag: "sessions", summary: "List current human requirements or a versioned snapshot of project activity", pathParams: []any{controllers.InboxQuery{}}, resps: []respUnit{{http.StatusOK, controllers.InboxResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}}},
		{method: http.MethodGet, path: "/api/v1/sessions/{sessionId}/workflow", id: "getTaskWorkflow", tag: "sessions", summary: "Get task lifecycle, results and independent review target evidence", pathParams: []any{controllers.SessionIDParam{}}, reqBody: nil, resps: []respUnit{{http.StatusOK, controllers.TaskWorkflowResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}}},
		{method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/workflow", id: "applyTaskCommand", tag: "sessions", summary: "Hold, release, complete, archive or restore a task", pathParams: []any{controllers.SessionIDParam{}}, reqBody: controllers.TaskCommandRequest{}, resps: []respUnit{{http.StatusOK, controllers.TaskWorkflowResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}}},
		{method: http.MethodPatch, path: "/api/v1/sessions/{sessionId}/workflow/review-settings", id: "setReviewSettings", tag: "sessions", summary: "setReviewSettings", pathParams: []any{controllers.SessionIDParam{}}, reqBody: controllers.ReviewSettingsRequest{}, resps: []respUnit{{http.StatusOK, controllers.TaskWorkflowResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}}},
		{method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/workflow/implement", id: "switchToImplementation", tag: "sessions", summary: "Switch a Planning task to Implementation", pathParams: []any{controllers.SessionIDParam{}}, reqBody: controllers.SwitchToImplementationRequest{}, resps: []respUnit{{http.StatusOK, controllers.TaskWorkflowResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}}},
		{method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/workflow/deliver", id: "deliverPlanningResult", tag: "sessions", summary: "deliverPlanningResult", pathParams: []any{controllers.SessionIDParam{}}, reqBody: controllers.DeliverPlanningResultRequest{}, resps: []respUnit{{http.StatusOK, controllers.TaskWorkflowResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}}},
		{method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/workflow/recover", id: "recoverTaskOperation", tag: "sessions", summary: "recoverTaskOperation", pathParams: []any{controllers.SessionIDParam{}}, reqBody: controllers.RecoverTaskOperationRequest{}, resps: []respUnit{{http.StatusOK, controllers.TaskWorkflowResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}}},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/archive-completed", id: "archiveCompletedSession", tag: "sessions",
			summary:    "Archive a task whose durable lifecycle is completed",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.ArchiveCompletedSessionRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.KillSessionResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/kill", id: "killSession", tag: "sessions",
			summary:         "Mark a session terminated and tear down runtime/workspace resources",
			pathParams:      []any{controllers.SessionIDParam{}},
			reqBody:         controllers.KillSessionRequest{},
			optionalReqBody: true,
			resps: []respUnit{
				{http.StatusOK, controllers.KillSessionResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodDelete, path: "/api/v1/sessions/{sessionId}", id: "deleteSession", tag: "sessions",
			summary:    "Permanently delete a terminated session whose workspace is released",
			pathParams: []any{controllers.SessionIDParam{}, controllers.DeleteSessionQuery{}},
			resps: []respUnit{
				{http.StatusOK, controllers.DeleteSessionResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				// Conflict: the session is live, its worktree is not cleaned up
				// yet (or cleanup-first kept it), or its turns belong to a
				// conversation that outlives it.
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/rollback", id: "rollbackSession", tag: "sessions",
			summary:    "Undo a partially-completed spawn (delete seed row, or kill if spawn output exists)",
			pathParams: []any{controllers.SessionIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.RollbackSessionResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/send", id: "sendSessionMessage", tag: "sessions",
			summary:    "Send a message to a running session's agent",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.SendSessionMessageRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.SendSessionMessageResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				// Conflict: the session is terminated, or paused on a permission
				// decision (SESSION_AWAITING_DECISION) — the guarded send refuses
				// to paste into a pending dialog.
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/sessions/{sessionId}/activity", id: "setSessionActivity", tag: "sessions",
			summary:    "Report an agent activity-state signal for a session",
			pathParams: []any{controllers.SessionIDParam{}},
			reqBody:    controllers.SetActivityRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.SetActivityResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/reviews/{reviewSessionID}/activity", id: "setReviewActivity", tag: "reviews",
			summary:    "Report a reviewer-owned hook signal",
			pathParams: []any{controllers.ReviewSessionIDParam{}},
			reqBody:    controllers.SetReviewActivityRequest{},
			resps: []respUnit{
				{http.StatusOK, controllers.SetReviewActivityResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/orchestrators", id: "listOrchestrators", tag: "sessions",
			summary: "List orchestrator sessions across projects",
			resps: []respUnit{
				{http.StatusOK, controllers.ListSessionsResponse{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/orchestrators", id: "spawnOrchestrator", tag: "sessions",
			summary:    "Spawn an orchestrator session",
			pathParams: []any{controllers.AgentRevisionQuery{}},
			reqBody:    controllers.SpawnOrchestratorRequest{},
			resps: []respUnit{
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusCreated, controllers.SpawnOrchestratorResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/orchestrators/delegate", id: "delegateTask", tag: "sessions",
			summary: "Start a worker task and refine its title in the background",
			reqBody: controllers.DelegateTaskRequest{},
			resps: []respUnit{
				{http.StatusAccepted, controllers.DelegateTaskResponse{}},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/projects/{id}/tasks/prepare", id: "prepareTask", tag: "projects",
			summary:    "Speculatively create the next task's worktree",
			pathParams: []any{controllers.ProjectIDParam{}},
			resps: []respUnit{
				{http.StatusAccepted, controllers.PrepareTaskResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodDelete, path: "/api/v1/task-preparations/{token}", id: "cancelTaskPreparation", tag: "projects",
			summary:    "Cancel an unclaimed speculative task worktree",
			pathParams: []any{controllers.TaskPreparationTokenParam{}},
			resps: []respUnit{
				{http.StatusNoContent, nil},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/orchestrators/{id}/remind", id: "remindOrchestrator", tag: "sessions",
			summary:    "Resend current project orchestrator standing instructions",
			pathParams: []any{controllers.OrchestratorIDParam{}},
			resps: []respUnit{
				{http.StatusNoContent, nil},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/orchestrators/{id}", id: "getOrchestrator", tag: "sessions",
			summary:    "Fetch one orchestrator session",
			pathParams: []any{controllers.OrchestratorIDParam{}},
			resps: []respUnit{
				{http.StatusOK, controllers.SessionResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
	}
}

// prOperations declares the PR action operations. These live in the SCM lane:
// the handler delegates to a PRService backed by the SCM provider. A nil
// PRService (SCM not configured) returns 501 for both routes.
func prOperations() []operation {
	return []operation{
		{
			method: http.MethodPost, path: "/api/v1/prs/{id}/merge", id: "mergePR", tag: "prs",
			summary:    "Merge a pull request (squash, merge commit, or rebase)",
			pathParams: []any{controllers.PRIDParam{}},
			reqBody:    controllers.MergePRRequest{},
			resps: []respUnit{
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusOK, controllers.MergePRResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusUnprocessableEntity, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/prs/{id}/stack", id: "getPRStack", tag: "prs",
			summary:    "Read a pull request's stack, or the open pull request it could be stacked on",
			pathParams: []any{controllers.PRIDParam{}, controllers.PRStackQuery{}},
			resps: []respUnit{
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusOK, controllers.GetPRStackResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/prs/{id}/stack", id: "addPRToStack", tag: "prs",
			summary:    "Stack a pull request on the open pull request it is based on",
			pathParams: []any{controllers.PRIDParam{}},
			reqBody:    controllers.AddPRToStackRequest{},
			resps: []respUnit{
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusOK, controllers.GetPRStackResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusUnprocessableEntity, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/prs/{id}/stack/merge", id: "mergePRStack", tag: "prs",
			summary:    "Merge a pull request and the unmerged layers below it, all or nothing",
			pathParams: []any{controllers.PRIDParam{}},
			reqBody:    controllers.MergePRStackRequest{},
			resps: []respUnit{
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusOK, controllers.MergePRStackResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusUnprocessableEntity, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/prs/{id}/resolve-comments", id: "resolveComments", tag: "prs",
			summary:    "Resolve review threads on a pull request",
			pathParams: []any{controllers.PRIDParam{}},
			reqBody:    nil, // body is optional: omitting it resolves all unresolved threads
			resps: []respUnit{
				{http.StatusOK, controllers.ResolveCommentsResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusUnprocessableEntity, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/prs/{id}/state", id: "changePRState", tag: "prs",
			summary:    "Close, reopen, mark ready, or convert a pull request to draft",
			pathParams: []any{controllers.PRIDParam{}},
			reqBody:    controllers.ChangePRStateRequest{},
			resps: []respUnit{
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusOK, controllers.ChangePRStateResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusUnprocessableEntity, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/prs/{id}/comments", id: "postPRComment", tag: "prs",
			summary:    "Post a pull request conversation comment or review-thread reply",
			pathParams: []any{controllers.PRIDParam{}},
			reqBody:    controllers.PostPRCommentRequest{},
			resps: []respUnit{
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusOK, controllers.PostPRCommentResponse{}},
				{http.StatusForbidden, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusUnprocessableEntity, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodPost, path: "/api/v1/prs/{id}/details", id: "loadPRDetails", tag: "prs",
			summary:    "Read a tracked pull request's details from its provider when none are stored",
			pathParams: []any{controllers.PRIDParam{}},
			reqBody:    controllers.LoadPRDetailsRequest{},
			resps: []respUnit{
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusNoContent, nil},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusUnprocessableEntity, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/prs/{id}/attachment-access", id: "getPRAttachmentAccess", tag: "prs",
			summary:    "Whether files can be attached to a pull request's comments, and where they would be stored",
			pathParams: []any{controllers.PRIDParam{}, controllers.PRAttachmentAccessQuery{}},
			resps: []respUnit{
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusOK, controllers.PRAttachmentAccessResponse{}},
				{http.StatusNotFound, envelope.APIError{}},
			},
		},
		{
			method: http.MethodGet, path: "/api/v1/github/status", id: "getGitHubStatus", tag: "github",
			summary: "Report the GitHub username used by the daemon SCM provider",
			resps:   []respUnit{{http.StatusOK, controllers.GitHubStatusResponse{}}, {http.StatusInternalServerError, envelope.APIError{}}},
		},
	}
}

func awakeOperations() []operation {
	common := func(method, path, id string, body any, params []any) operation {
		return operation{method: method, path: path, id: id, tag: "settings", summary: "Manage desktop Stay Awake", reqBody: body, pathParams: params, resps: []respUnit{{http.StatusOK, domain.AwakeState{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}}}
	}
	return []operation{
		common(http.MethodGet, "/api/v1/awake", "getAwake", nil, nil),
		common(http.MethodGet, "/api/v1/awake/observations", "observeAwake", nil, nil),
		common(http.MethodPost, "/api/v1/awake/sessions", "startAwake", domain.StartAwakeRequest{}, nil),
		common(http.MethodPost, "/api/v1/awake/sessions/{awakeId}/end", "endAwake", nil, []any{controllers.AwakeIDParam{}}),
		common(http.MethodPost, "/api/v1/awake/sessions/{awakeId}/extend", "extendAwake", controllers.ExtendAwakeRequest{}, []any{controllers.AwakeIDParam{}}),
		common(http.MethodPut, "/api/v1/awake/settings", "setAwakeSettings", domain.AwakeSettings{}, nil),
		common(http.MethodPut, "/api/v1/awake/rules", "setAwakeRules", controllers.AwakeRulesRequest{}, nil),
		common(http.MethodPost, "/api/v1/awake/low-power/authorize", "authorizeAwakeLowPower", nil, nil),
		common(http.MethodPost, "/api/v1/awake/low-power/revoke", "revokeAwakeLowPower", nil, nil),
		common(http.MethodPost, "/api/v1/awake/stop", "stopAwake", nil, nil),
		common(http.MethodPost, "/api/v1/awake/resume", "resumeAwake", nil, nil),
		common(http.MethodPost, "/api/v1/awake/recover", "recoverAwake", nil, nil),
		common(http.MethodDelete, "/api/v1/awake/history", "clearAwakeHistory", nil, nil),
		common(http.MethodPost, "/api/v1/awake/downloads", "awakeDownloads", controllers.AwakeDownloadsRequest{}, nil),
	}
}

func launchOperations() []operation {
	project := []any{controllers.WorkQueueProjectIDParam{}}
	launchOp := func(tag, path, id, summary string, params []any, response any) operation {
		return operation{method: http.MethodGet, path: path, id: id, tag: tag, summary: summary, pathParams: params,
			resps: []respUnit{
				{http.StatusOK, response},
				{http.StatusBadRequest, envelope.APIError{}},
				{http.StatusForbidden, envelope.APIError{}},
				{http.StatusNotFound, envelope.APIError{}},
				{http.StatusConflict, envelope.APIError{}},
				{http.StatusInternalServerError, envelope.APIError{}},
				{http.StatusNotImplemented, envelope.APIError{}},
			}}
	}
	return []operation{
		launchOp("sessions", "/api/v1/standalone/launch", "getStandaloneLaunch", "List Chat harnesses and preview host memories for a standalone worker", []any{controllers.TaskLaunchQuery{}}, controllers.StandaloneLaunchResponse{}),
		launchOp("sessions", "/api/v1/standalone/receipts/{clientRequestId}", "getStandaloneReceipt", "Look up a standalone Chat creation without starting work", []any{controllers.TaskReceiptParam{}}, controllers.TaskReceiptResponse{}),
		launchOp("projects", "/api/v1/projects/{projectId}/task-launch", "getTaskLaunch", "Preview worker and reviewer defaults and paired Implementation automation choices", append(project, controllers.TaskLaunchQuery{}), controllers.TaskLaunchResponse{}),
		launchOp("projects", "/api/v1/projects/{projectId}/task-receipts/{clientRequestId}", "getTaskReceipt", "Look up a task creation without starting work", append(project, controllers.TaskReceiptParam{}), controllers.TaskReceiptResponse{}),
	}
}

func taskGroupOperations() []operation {
	project := []any{controllers.WorkQueueProjectIDParam{}}
	group := []any{controllers.WorkQueueProjectIDParam{}, controllers.TaskGroupIDParam{}}
	makeOp := func(method, path, id, summary string, params []any, body any, response any, status int) operation {
		return operation{method: method, path: path, id: id, tag: "projects", summary: summary, pathParams: params, reqBody: body,
			resps: []respUnit{{status, response}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}}}
	}

	base := "/api/v1/projects/{projectId}/task-groups"
	return []operation{
		makeOp("GET", base, "listTaskGroups", "List project task groups", project, nil, controllers.TaskGroupsResponse{}, 200),
		makeOp("GET", base+"/costs", "listTaskGroupCosts", "Reported lifetime USD by project task group", project, nil, controllers.TaskGroupCostsResponse{}, 200),
		makeOp("GET", base+"/{groupId}/costs", "getTaskGroupCosts", "Reported lifetime USD by member task", group, nil, controllers.TaskGroupCostsResponse{}, 200),
		makeOp("PUT", base+"/{groupId}/cost-limit", "setTaskGroupLimit", "Replace a shared whole USD limit", group, controllers.SetGroupLimitRequest{}, controllers.TaskGroupActionResponse{}, 200),
		makeOp("POST", base+"/{groupId}/resume", "resumeTaskGroup", "Allow explicit resumption after group shutdown", group, controllers.ResumeGroupRequest{}, controllers.TaskGroupActionResponse{}, 200),
		makeOp("GET", base+"/{groupId}/preview/{sessionId}", "previewTaskGroup", "Preview full historical spend after attaching a task", append(group, controllers.SessionIDParam{}), nil, domain.TaskGroupPreview{}, 200),
		makeOp("POST", base, "createTaskGroup", "Create a named group once", project, controllers.CreateTaskGroupRequest{}, domain.TaskGroup{}, 200),
		makeOp("PUT", base+"/{groupId}", "renameTaskGroup", "Rename a task group", group, controllers.RenameTaskGroupRequest{}, domain.TaskGroup{}, 200),
		makeOp("DELETE", base+"/{groupId}", "deleteTaskGroup", "Delete an empty task group", append(group, controllers.WorkQueueDeleteQuery{}), nil, controllers.TaskGroupActionResponse{}, 200),
		makeOp("PUT", "/api/v1/projects/{projectId}/tasks/{sessionId}/group", "setTaskGroup", "Move or ungroup one root task", append(project, controllers.SessionIDParam{}), controllers.SetTaskGroupRequest{}, controllers.TaskGroupActionResponse{}, 200),
	}
}

func workQueueOperations() []operation {
	project := []any{controllers.WorkQueueProjectIDParam{}}
	item := []any{controllers.WorkQueueProjectIDParam{}, controllers.WorkQueueItemIDParam{}}
	lane := []any{controllers.WorkQueueProjectIDParam{}, controllers.WorkQueueLaneIDParam{}}
	makeOp := func(method, path, id, summary string, params []any, body any, response any, status int) operation {
		return operation{method: method, path: path, id: id, tag: "projects", summary: summary, pathParams: params, reqBody: body,
			resps: []respUnit{{status, response}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}}}
	}
	base := "/api/v1/projects/{projectId}/work-queue"
	inspect := makeOp("GET", "/api/v1/work-queue/items/{itemId}/inspect", "inspectWorkQueueItem", "Inspect the caller's saved queue workflow and receipts", []any{controllers.WorkQueueItemIDParam{}}, nil, controllers.WorkQueueInspectionResponse{}, 200)
	inspect.resps = append(inspect.resps, respUnit{http.StatusForbidden, envelope.APIError{}})
	message := makeOp("POST", "/api/v1/work-queue/items/{itemId}/message", "messageWorkQueueLead", "Guide this item's existing lead with a completion callback", []any{controllers.WorkQueueItemIDParam{}}, controllers.WorkQueueMessageRequest{}, controllers.CoordinationWorkResponse{}, 202)
	message.resps = append(message.resps, respUnit{http.StatusForbidden, envelope.APIError{}})
	raise := makeOp("POST", base+"/raise", "raiseWorkQueueDraft", "Raise a project draft or return only a creation receipt for a scheduled Chat draft grant", project, controllers.WorkQueueAgentDraftRequest{}, controllers.WorkQueueRaiseResponse{}, 201)
	raise.resps = append(raise.resps, respUnit{http.StatusForbidden, envelope.APIError{}})
	draftOp := func(method, id, summary string, params []any, body, response any) operation {
		op := makeOp(method, base+"/drafts/{itemId}", id, summary, params, body, response, 200)
		op.resps = append(op.resps, respUnit{http.StatusForbidden, envelope.APIError{}})
		return op
	}
	return []operation{
		draftOp("GET", "readWorkQueueDraft", "Read an unstarted draft or pending item through scoped agent transport", item, nil, controllers.WorkQueueItemResponse{}),
		draftOp("PUT", "editWorkQueueDraft", "Edit or transition at a supplied revision. A scheduled worker with permission can only mark its own unchanged draft pending and receives a receipt", item, controllers.WorkQueueDraftEditRequest{}, controllers.WorkQueueDraftEditResponse{}),
		draftOp("DELETE", "deleteWorkQueueDraft", "Delete a planning draft at the supplied revision; retries return not found", append(append([]any{}, item...), controllers.WorkQueueDeleteQuery{}), nil, controllers.WorkQueueDraftDeleteResponse{}),
		raise,
		makeOp("GET", base, "getProjectWorkQueue", "Read a project's work queue and frozen defaults", project, nil, controllers.WorkQueueResponse{}, 200),
		makeOp("PUT", base, "setProjectWorkQueueRunning", "Start or stop a project work queue", project, controllers.WorkQueueRunningRequest{}, controllers.WorkQueueStateResponse{}, 202),
		makeOp("POST", base+"/lanes", "createWorkQueueLane", "Add a lane with an optional concurrency limit", project, controllers.WorkQueueLaneCreateRequest{}, controllers.WorkQueueLaneResponse{}, 201),
		makeOp("PUT", base+"/lanes/{laneId}", "renameWorkQueueLane", "Rename a lane", lane, controllers.WorkQueueLaneRequest{}, controllers.WorkQueueActionResponse{}, 200),
		makeOp("PUT", base+"/lanes/{laneId}/settings", "updateWorkQueueLane", "Update name and concurrency together or pause alone if the reviewed lane still matches", lane, controllers.WorkQueueLaneUpdateRequest{}, controllers.WorkQueueActionResponse{}, 200),
		makeOp("PUT", base+"/lanes/{laneId}/paused", "setWorkQueueLanePaused", "Pause or resume new work admissions in a lane", lane, controllers.WorkQueueLanePauseRequest{}, controllers.WorkQueueActionResponse{}, 200),
		makeOp("PUT", base+"/lanes/{laneId}/concurrency", "setWorkQueueLaneConcurrency", "Set the maximum number of items running at once in a lane", lane, controllers.WorkQueueLaneConcurrencyRequest{}, controllers.WorkQueueActionResponse{}, 200),
		makeOp("DELETE", base+"/lanes/{laneId}", "deleteWorkQueueLane", "Delete an empty lane", lane, nil, controllers.WorkQueueActionResponse{}, 200),
		makeOp("POST", base+"/items", "createWorkQueueItem", "Save a pending work item with optional workflow reader verification", project, controllers.WorkQueueCreateItemRequest{}, controllers.WorkQueueItemResponse{}, 201),
		makeOp("GET", base+"/items/{itemId}", "getWorkQueueItem", "Read a full saved work item", item, nil, controllers.WorkQueueItemResponse{}, 200),
		makeOp("GET", base+"/items/{itemId}/attachment", "downloadWorkQueueAttachment", "Download a verified saved file at the reviewed revision (up to 50 MiB for originals or supported previews)", append(item, controllers.WorkQueueAttachmentQuery{}), nil, controllers.WorkQueueAttachmentDownload{}, 200),
		makeOp("PUT", base+"/items/{itemId}", "editWorkQueueItem", "Edit a pending work item with optional workflow reader verification", item, controllers.WorkQueueItemRequest{}, controllers.WorkQueueItemResponse{}, 200),
		makeOp("DELETE", base+"/items/{itemId}", "deleteWorkQueueItem", "Delete a pending work item", append(append([]any{}, item...), controllers.WorkQueueDeleteQuery{}), nil, controllers.WorkQueueActionResponse{}, 200),
		makeOp("POST", base+"/items/{itemId}/move", "moveWorkQueueItem", "Move pending work before an item or to the end, optionally checking the preceding item", item, controllers.WorkQueueMoveRequest{}, controllers.WorkQueueActionResponse{}, 200),
		makeOp("POST", base+"/items/{itemId}/cancel", "cancelWorkQueueItem", "Cancel admitted work and stop its agents", item, controllers.WorkQueueRevisionRequest{}, controllers.WorkQueueActionResponse{}, 202),
		makeOp("POST", base+"/items/{itemId}/retry", "retryWorkQueueItem", "Retry an item needing attention", item, controllers.WorkQueueRevisionRequest{}, controllers.WorkQueueActionResponse{}, 202),
		makeOp("POST", "/api/v1/work-queue/items/{itemId}/launch", "launchWorkQueueItem", "Start one saved item from its orchestrator", []any{controllers.WorkQueueItemIDParam{}}, controllers.WorkQueueLaunchRequest{}, controllers.WorkQueueItemResponse{}, 202),
		inspect, message,
		makeOp("GET", "/api/v1/sessions/{sessionId}/work-queue-presets", "getWorkQueuePresets", "Read queue-owned task-agent preset snapshots", []any{controllers.SessionIDParam{}}, nil, controllers.WorkQueuePresetsResponse{}, 200),
	}
}

func cooperativePauseOperations() []operation {
	responses := []respUnit{{http.StatusAccepted, controllers.CooperativePauseResponse{}}, {http.StatusBadRequest, envelope.APIError{}}, {http.StatusForbidden, envelope.APIError{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusConflict, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}}
	result := make([]operation, 0, 5)
	result = append(result, operation{method: http.MethodPost, path: "/api/v1/work-pauses", id: "requestCooperativePause", tag: "coordination", summary: "Request a cooperative checkpoint pause", reqBody: controllers.CooperativePauseRequest{}, resps: responses},
		operation{method: http.MethodGet, path: "/api/v1/work-pauses/{pauseId}", id: "getCooperativePause", tag: "coordination", summary: "Read a checkpoint pause without waking agents", pathParams: []any{controllers.CooperativePauseIDParam{}}, resps: []respUnit{{http.StatusOK, controllers.CooperativePauseResponse{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}, {http.StatusNotImplemented, envelope.APIError{}}}})
	for _, action := range []string{"ack", "resume", "cancel"} {
		result = append(result, operation{method: http.MethodPost, path: "/api/v1/work-pauses/{pauseId}/" + action, id: action + "CooperativePause", tag: "coordination", summary: action + " a correlated checkpoint pause", pathParams: []any{controllers.CooperativePauseIDParam{}}, reqBody: controllers.CooperativePauseAction{}, resps: responses})
	}
	return result
}

func heapProfileOperations() []operation {
	const path = "/api/v1/dev/heap-profile"
	responses := []respUnit{
		{http.StatusOK, controllers.HeapProfileStatus{}},
		{http.StatusBadRequest, envelope.APIError{}},
		{http.StatusForbidden, envelope.APIError{}},
		{http.StatusServiceUnavailable, envelope.APIError{}},
	}
	return []operation{
		{method: http.MethodGet, path: path, id: "getHeapProfileStatus", tag: "system", summary: "Read local heap capture progress", resps: responses},
		{method: http.MethodPost, path: path, id: "startHeapProfile", tag: "system", summary: "Capture a private heap baseline and five one-minute follow-ups", resps: append(responses, respUnit{http.StatusConflict, envelope.APIError{}}, respUnit{http.StatusTooManyRequests, envelope.APIError{}})},
		{method: http.MethodDelete, path: path, id: "stopHeapProfile", tag: "system", summary: "Stop a CLI heap capture and keep its files", resps: append(responses, respUnit{http.StatusConflict, envelope.APIError{}})},
	}
}

func guideOperations() []operation {
	return []operation{
		{method: http.MethodGet, path: "/api/v1/guides", id: "listGuides", tag: "guides", summary: "List focused Orchestrator guide topics",
			resps: []respUnit{{http.StatusOK, controllers.GuideListResponse{}}, {http.StatusInternalServerError, envelope.APIError{}}}},
		{method: http.MethodGet, path: "/api/v1/guides/{topic}", id: "getGuide", tag: "guides", summary: "Read one allowlisted Orchestrator guide",
			pathParams: []any{controllers.GuideTopicParam{}},
			resps:      []respUnit{{http.StatusOK, controllers.GuideResponse{}}, {http.StatusNotFound, envelope.APIError{}}, {http.StatusInternalServerError, envelope.APIError{}}}},
	}
}

func daemonUpdateOperations() []operation {
	const path = "/api/v1/daemon-update"
	responses := []respUnit{{http.StatusOK, controllers.DaemonUpdateStatus{}}, {http.StatusUnauthorized, envelope.APIError{}}, {http.StatusForbidden, envelope.APIError{}}, {http.StatusServiceUnavailable, envelope.APIError{}}}
	return []operation{
		{method: http.MethodGet, path: path, id: "getDaemonUpdate", pathParams: []any{controllers.DaemonUpdateQuery{}}, tag: "system", summary: "Read the paired host's daemon update status and installation mode", resps: responses},
		{method: http.MethodPost, path: path, id: "requestDaemonUpdate", tag: "system", summary: "Check for releases, request, force or cancel a daemon update, or change idle update policy", reqBody: controllers.DaemonUpdateRequest{}, resps: append(responses, respUnit{http.StatusBadRequest, envelope.APIError{}}, respUnit{http.StatusConflict, envelope.APIError{}})},
	}
}
