package controllers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apispec"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	automationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
)

// AutomationService defines the automation operations exposed over HTTP.
type AutomationService interface {
	DiscoverLinear(context.Context, string, string, string) (domain.LinearDiscovery, error)
	DiscoverWorkflows(context.Context, string, string, int) (domain.WorkflowDiscovery, error)
	TestSource(context.Context, string, string) (domain.SourceHealth, error)
	ResyncSource(context.Context, string, string, int64) (domain.SourceHealth, error)
	EventCatalog(context.Context) ([]domain.EventCatalogEntry, error)
	PreviewEvents(domain.AutomationTrigger, domain.AutomationID, []domain.SourceEvent) ([]domain.EventDecision, error)
	Checks(context.Context, domain.AutomationID, int64, int64) ([]domain.EventCheck, int64, error)
	PreviewCheckpoint(context.Context, domain.AutomationID, string) (*domain.CheckpointManifest, string, error)
	Control(context.Context, string, domain.AutomationControl) (domain.AutomationControlResult, error)
	Feed(context.Context, int64, int64) ([]domain.AutomationRun, int64, error)
	Detail(context.Context, domain.AutomationID, domain.AutomationRunID) (automationsvc.RunDetail, error)
	Preview(context.Context, automationsvc.PreviewInput) (automationsvc.PreviewResult, error)
	Versions(context.Context, domain.AutomationID, int64, int64) (domain.AutomationVersionPage, error)
	Create(context.Context, automationsvc.CreateInput) (domain.Automation, error)
	Get(context.Context, domain.AutomationID) (domain.Automation, error)
	List(context.Context, domain.AutomationFilter) (domain.AutomationPage, error)
	Update(context.Context, domain.AutomationID, automationsvc.UpdateInput) (domain.Automation, error)
	Delete(context.Context, domain.AutomationID) error
	Runs(context.Context, domain.AutomationRunFilter) (domain.AutomationRunPage, error)
}

// AutomationsController serves the automation API routes.
type AutomationsController struct{ Svc AutomationService }

// Register mounts the automation API routes on r.
func (c *AutomationsController) Register(r chi.Router) {
	r.Get("/automations", c.list)
	r.Get("/automations/{automationId}/checkpoint/{name}", c.checkpoint)
	r.Get("/automations/runs", c.feed)
	r.Get("/automations/sources", c.sources)
	r.Post("/automations/sources/linear", c.linear)
	r.Post("/automations/sources/workflows", c.workflows)
	r.Post("/automations/sources/test", c.sourceAction(false))
	r.Post("/automations/sources/resync", c.sourceAction(true))
	r.Post("/automations/events/preview", c.previewEvents)
	r.Get("/automations/{automationId}/checks", c.checks)
	for _, action := range []string{domain.AutomationResetCheckpoint, domain.AutomationRunNow, domain.AutomationArchive, domain.AutomationRestore} {
		r.Post("/automations/{automationId}/"+action, c.control(action))
	}
	for _, action := range []string{domain.AutomationRetryFinalization, domain.AutomationStop, domain.AutomationRetryRun, domain.AutomationRelease, domain.AutomationSkip} {
		r.Post("/automations/{automationId}/runs/{runId}/"+action, c.control(action))
	}
	r.Get("/automations/capabilities", c.capabilities)
	r.Post("/automations/preview", c.preview)
	r.Get("/automations/{automationId}/versions", c.versions)
	r.Post("/automations", c.create)
	r.Get("/automations/{automationId}", c.get)
	r.Patch("/automations/{automationId}", c.update)
	r.Delete("/automations/{automationId}", c.delete)
	r.Get("/automations/{automationId}/runs", c.runs)
	r.Get("/automations/{automationId}/runs/{runId}", c.detail)
}

func (c *AutomationsController) capabilities(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/automations/capabilities")
		return
	}
	agents := []AutomationAgentResponse{}
	if svc, ok := c.Svc.(interface {
		Agents(context.Context, domain.ProjectID) []domain.AutomationAgent
	}); ok && launchOperator(r) {
		for _, a := range svc.Agents(r.Context(), domain.ProjectID(r.URL.Query().Get("projectId"))) {
			modes := []string{}
			for _, mode := range a.ApprovalModes {
				modes = append(modes, string(mode))
			}
			agents = append(agents, AutomationAgentResponse{
				Harness: string(a.Harness), ApprovalModes: modes, Unavailable: a.Unavailable,
				MemoryStatus: a.MemoryStatus, MemoryScope: a.MemoryScope, MemoryKey: a.MemoryKey,
				ContinueConversation: a.ContinueConversation, CompactAfterSuccess: a.CompactAfterSuccess, ContinuationUnavailable: a.ContinuationUnavailable, CompactionUnavailable: a.CompactionUnavailable,
			})
		}
	}
	var projects map[string]string
	if svc, ok := c.Svc.(interface {
		WorkspaceProjects(context.Context) map[string]string
	}); ok && launchOperator(r) {
		projects = svc.WorkspaceProjects(r.Context())
	}
	var draftHost string
	if svc, ok := c.Svc.(interface{ DraftGrantHostID() string }); ok && launchOperator(r) {
		draftHost = svc.DraftGrantHostID()
	}
	envelope.WriteJSON(w, http.StatusOK, AutomationCapabilitiesResponse{
		DraftGrantHostID:   draftHost,
		MarkPending:        draftHost != "",
		CheckpointMaxBytes: domain.MaxCheckpointBytes,
		WorkspaceUpdates:   projects != nil, WorkspaceProjects: projects,
		RunControls: launchOperator(r), Worktree: true, Standalone: true, Agents: agents, RunDetail: true,
		Kinds:              []string{string(domain.KindWorker), string(domain.KindOrchestrator)},
		ConditionalUpdates: true, Versions: true, Preview: true, MaxPreviewCount: automationsvc.MaxPreviewCount,
		MinimumIntervalSeconds: 60, TimezoneFormat: "IANA", RRuleInterval: true, FiniteRules: false,
		RRuleFrequencies: []string{"MINUTELY", "HOURLY", "DAILY", "WEEKLY", "MONTHLY", "YEARLY"},
		Cron:             AutomationCronCapabilities{Minute: "fixed", Hour: "fixed", DayOfMonth: "*", Month: "*", Weekday: []string{"*", "number", "list", "range"}, WeekdayMin: 0, WeekdayMax: 7},
	})
}

// An omitted override inherits the saved grant. Explicit null must never
// select that behavior through encoding/json's nil pointer handling.
func (in *AutomationControlRequest) UnmarshalJSON(data []byte) error {
	type plain AutomationControlRequest
	return decodeStrictObject(data, (*plain)(in), "expectedgeneration", "expectedattempt")
}

func validAutomationBody(w http.ResponseWriter, r *http.Request, out any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	return dec.Decode(out) == nil && dec.Decode(new(any)) == io.EOF
}

func (c *AutomationsController) preview(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/automations/preview")
		return
	}
	var req PreviewAutomationRequest
	if !validAutomationBody(w, r, &req) {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	if (req.DraftGrant != nil || req.RevokeDraftGrant || req.Target == domain.AutomationWorktree || req.ProjectID != "" || req.AutomationID != "") && !allowLaunchControl(w, r) {
		return
	}
	result, err := c.Svc.Preview(r.Context(), automationsvc.PreviewInput{DraftGrant: req.DraftGrant, RevokeDraftGrant: req.RevokeDraftGrant,
		ContinueConversation: req.ContinueConversation, CompactAfterSuccess: req.CompactAfterSuccess, CheckpointName: req.CheckpointName,
		ProjectID: domain.ProjectID(req.ProjectID),
		Target:    req.Target, AccountID: req.AccountID, ApprovalMode: (*domain.PermissionMode)(req.ApprovalMode),
		UseMemories: req.UseMemories, MemoryScope: req.MemoryScope, Harness: (*domain.AgentHarness)(req.Harness),
		Model: req.Model, Effort: req.Effort, AutomationID: domain.AutomationID(req.AutomationID), RRule: req.RRule, Cron: req.Cron,
		Timezone: req.Timezone, Count: req.Count,
	})
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, PreviewAutomationResponse{
		WorkerInstructions:    result.WorkerInstructions,
		DraftOnlyInstructions: result.DraftOnlyInstructions,
		Repositories:          automationRepositories(result.Repositories),
		RRule:                 result.RRuleText, Timezone: result.Timezone, Anchor: result.Anchor,
		NextRuns: result.NextRuns,
	})
}

func (c *AutomationsController) versions(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/automations/{automationId}/versions")
		return
	}
	limit, before, err := automationPage(r)
	if err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_QUERY", err.Error(), nil)
		return
	}
	page, err := c.Svc.Versions(r.Context(), domain.AutomationID(chi.URLParam(r, "automationId")), before, limit)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	response := ListAutomationVersionsResponse{Versions: make([]AutomationVersionResponse, 0, len(page.Items))}
	for _, v := range page.Items {
		response.Versions = append(response.Versions, automationVersionResponse(v))
	}
	if page.NextBefore != 0 {
		response.NextCursor = encodeAutomationCursor(page.NextBefore)
	}
	envelope.WriteJSON(w, http.StatusOK, response)
}

func (c *AutomationsController) create(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/automations")
		return
	}
	var req CreateAutomationRequest
	if !validAutomationBody(w, r, &req) {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	if domain.RestrictedAutomation(req.Target) && !allowLaunchControl(w, r) {
		return
	}
	rec, err := c.Svc.Create(r.Context(), automationsvc.CreateInput{DraftGrant: req.DraftGrant, Trigger: req.Trigger,
		ContinueConversation: req.ContinueConversation, CompactAfterSuccess: req.CompactAfterSuccess, CheckpointName: req.CheckpointName,
		Target: req.Target, RequestID: req.RequestID, AccountID: req.AccountID, ApprovalMode: domain.PermissionMode(req.ApprovalMode), UseMemories: req.UseMemories, MemoryScope: req.MemoryScope,
		ProjectID: domain.ProjectID(req.ProjectID), DisplayName: req.DisplayName, Prompt: req.Prompt, TemplateID: req.TemplateID, UseCase: req.UseCase,
		Kind: domain.SessionKind(req.Kind), Harness: domain.AgentHarness(req.Harness), RRule: req.RRule,
		Cron: req.Cron, Timezone: req.Timezone, Enabled: req.Enabled,
		Model: req.Model, Mode: req.Mode, Effort: req.Effort,
	})
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusCreated, AutomationEnvelope{Automation: automationResponse(rec)})
}

func (c *AutomationsController) get(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/automations/{automationId}")
		return
	}
	id := domain.AutomationID(chi.URLParam(r, "automationId"))
	rec, err := c.Svc.Get(r.Context(), id)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, AutomationEnvelope{Automation: automationResponse(rec)})
}

func (c *AutomationsController) list(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/automations")
		return
	}
	limit, offset, err := automationPage(r)
	if err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_QUERY", err.Error(), nil)
		return
	}
	filter := domain.AutomationFilter{Limit: limit, Offset: offset}
	if value := r.URL.Query().Get("archived"); value != "" {
		if !allowLaunchControl(w, r) {
			return
		}
		filter.Archived, err = strconv.ParseBool(value)
		if err != nil {
			envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_QUERY", "archived must be true or false", nil)
			return
		}
	}
	if value := r.URL.Query().Get("projectId"); value != "" {
		id := domain.ProjectID(value)
		filter.ProjectID = &id
	}
	if value := r.URL.Query().Get("enabled"); value != "" {
		enabled, parseErr := strconv.ParseBool(value)
		if parseErr != nil {
			envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_QUERY", "enabled must be true or false", nil)
			return
		}
		filter.Enabled = &enabled
	}
	page, err := c.Svc.List(r.Context(), filter)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	items := make([]AutomationResponse, 0, len(page.Items))
	for _, rec := range page.Items {
		items = append(items, automationResponse(rec))
	}
	next := ""
	if offset+int64(len(items)) < page.Total {
		next = encodeAutomationCursor(offset + int64(len(items)))
	}
	envelope.WriteJSON(w, http.StatusOK, ListAutomationsResponse{Automations: items, NextCursor: next})
}

func (c *AutomationsController) update(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "PATCH", "/api/v1/automations/{automationId}")
		return
	}
	var req UpdateAutomationRequest
	if !validAutomationBody(w, r, &req) {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	if (req.DraftGrant != nil || req.RevokeDraftGrant || req.Trigger != nil || req.ContinueConversation != nil || req.CompactAfterSuccess != nil || req.CheckpointName != nil || req.ConfirmCheckpointGeneration != nil || req.Target != nil || req.ProjectID != nil || req.Enabled != nil || req.RequestID != "" || req.AccountID != nil || req.ApprovalMode != nil || req.UseMemories != nil || req.MemoryScope != nil) && !allowLaunchControl(w, r) {
		return
	}
	input := automationsvc.UpdateInput{DraftGrant: req.DraftGrant, RevokeDraftGrant: req.RevokeDraftGrant,
		Trigger: req.Trigger, Target: req.Target, ProjectID: req.ProjectID,
		ContinueConversation: req.ContinueConversation, CompactAfterSuccess: req.CompactAfterSuccess, CheckpointName: req.CheckpointName, ConfirmCheckpointGeneration: req.ConfirmCheckpointGeneration,
		RequestID: req.RequestID, AccountID: req.AccountID, ApprovalMode: (*domain.PermissionMode)(req.ApprovalMode), UseMemories: req.UseMemories, MemoryScope: req.MemoryScope,
		ExpectedRevision: req.ExpectedRevision, UseCase: req.UseCase, Model: req.Model,
		Mode: req.Mode, Effort: req.Effort, DisplayName: req.DisplayName,
		Prompt: req.Prompt, RRule: req.RRule, Cron: req.Cron,
		Timezone: req.Timezone, Enabled: req.Enabled,
	}
	if req.Kind != nil {
		value := domain.SessionKind(*req.Kind)
		input.Kind = &value
	}
	if req.Harness != nil {
		value := domain.AgentHarness(*req.Harness)
		input.Harness = &value
	}
	rec, err := c.Svc.Update(r.Context(), domain.AutomationID(chi.URLParam(r, "automationId")), input)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, AutomationEnvelope{Automation: automationResponse(rec)})
}

func (c *AutomationsController) delete(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "DELETE", "/api/v1/automations/{automationId}")
		return
	}
	if err := c.Svc.Delete(r.Context(), domain.AutomationID(chi.URLParam(r, "automationId"))); err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *AutomationsController) runs(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/automations/{automationId}/runs")
		return
	}
	limit, offset, err := automationPage(r)
	if err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_QUERY", err.Error(), nil)
		return
	}
	page, err := c.Svc.Runs(r.Context(), domain.AutomationRunFilter{AutomationID: domain.AutomationID(chi.URLParam(r, "automationId")), Limit: limit, Offset: offset})
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	items := make([]AutomationRunResponse, 0, len(page.Items))
	for _, run := range page.Items {
		items = append(items, automationRunResponse(run))
	}
	next := ""
	if offset+int64(len(items)) < page.Total {
		next = encodeAutomationCursor(offset + int64(len(items)))
	}
	envelope.WriteJSON(w, http.StatusOK, ListAutomationRunsResponse{Runs: items, NextCursor: next})
}

func automationResponse(rec domain.Automation) AutomationResponse {
	var latest *AutomationRunSummaryResponse
	if rec.LatestRun != nil {
		response := automationRunSummaryResponse(*rec.LatestRun)
		latest = &response
	}
	return AutomationResponse{Trigger: rec.Trigger,
		DraftGrant: rec.DraftGrant, ContinueConversation: rec.ContinueConversation, CompactAfterSuccess: rec.CompactAfterSuccess, CheckpointName: rec.CheckpointName, CheckpointGeneration: rec.CheckpointGeneration, Checkpoint: (*AutomationCheckpointResponse)(rec.CheckpointHead),
		ArchivedAt: rec.ArchivedAt, Target: rec.Target, AccountID: rec.AccountID, ApprovalMode: string(rec.ApprovalMode), UseMemories: rec.UseMemories, MemoryScope: rec.MemoryScope,
		Revision: rec.Revision, ID: string(rec.ID), ProjectID: string(rec.ProjectID),
		DisplayName: rec.DisplayName, Prompt: rec.Prompt, TemplateID: rec.TemplateID,
		UseCase: rec.UseCase, Kind: string(rec.Kind), Harness: string(rec.Harness),
		Model: rec.Model, Mode: rec.Mode, Effort: rec.Effort,
		RRule: rec.RRuleText, Timezone: rec.Timezone, Enabled: rec.Enabled,
		NextRunAt: rec.NextRunAt, LastRunAt: rec.LastRunAt, CreatedAt: rec.CreatedAt,
		UpdatedAt: rec.UpdatedAt, LatestRun: latest,
	}
}
func automationRunSummaryResponse(run domain.AutomationRun) AutomationRunSummaryResponse {
	response := AutomationRunSummaryResponse{
		Checkpoint:          (*AutomationCheckpointResponse)(run.Checkpoint),
		MarkPendingOverride: run.MarkPendingOverride, Source: run.Source, StopRequested: run.StopRequested, AttemptCount: run.AttemptCount,
		Held: run.Held, Stage: run.Stage, Revision: run.Revision, ID: string(run.ID), Status: string(run.Status),
		ScheduledFor: run.ScheduledFor, ErrorMessage: run.ErrorMessage, StartedAt: run.StartedAt,
		FinishedAt: run.FinishedAt,
	}
	if run.SessionID != nil {
		response.SessionID = string(*run.SessionID)
	}
	return response
}
func automationRunResponse(run domain.AutomationRun) AutomationRunResponse {
	response := AutomationRunResponse{
		AutomationOrigin:    run.Event != nil && run.Event.AutomationOrigin(),
		Checkpoint:          (*AutomationCheckpointResponse)(run.Checkpoint),
		MarkPendingOverride: run.MarkPendingOverride, Source: run.Source, RequestID: run.RequestID, RetryOf: string(run.RetryOf), ReleasedFrom: run.ReleasedFrom, StopRequested: run.StopRequested,
		Repositories: automationRepositories(run.Repositories),
		Held:         run.Held, Stage: run.Stage, Revision: run.Revision, ID: string(run.ID), AutomationID: string(run.AutomationID),
		ScheduledFor: run.ScheduledFor, Status: string(run.Status), AttemptCount: run.AttemptCount,
		ClaimedAt: run.ClaimedAt, LeaseExpiresAt: run.LeaseExpiresAt, StartedAt: run.StartedAt,
		FinishedAt: run.FinishedAt, ErrorMessage: run.ErrorMessage, CreatedAt: run.CreatedAt,
		UpdatedAt: run.UpdatedAt,
	}
	if run.SessionID != nil {
		response.SessionID = string(*run.SessionID)
	}
	if v := run.RetryContext; v != nil {
		response.RetryContext = &AutomationRetryResponse{
			OriginalRunID: string(v.OriginalRunID), OriginalRevision: v.OriginalRevision, OriginalScheduledFor: v.OriginalScheduledFor,
			ChangedFields: v.ChangedFields, PriorStatus: string(v.PriorStatus), PriorSessionID: string(v.PriorSessionID),
			PriorTurnOutcome: v.PriorTurnOutcome, PriorArtifactCount: v.PriorArtifactCount, PriorEffects: v.PriorEffects,
		}
	}
	return response
}
func automationPage(r *http.Request) (int64, int64, error) {
	limit := int64(50)
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 1 || parsed > 100 {
			return 0, 0, fmt.Errorf("limit must be between 1 and 100")
		}
		limit = parsed
	}
	offset := int64(0)
	if cursor := r.URL.Query().Get("cursor"); cursor != "" {
		decoded, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			return 0, 0, fmt.Errorf("cursor is invalid")
		}
		parsed, err := strconv.ParseInt(string(decoded), 10, 64)
		if err != nil || parsed < 0 {
			return 0, 0, fmt.Errorf("cursor is invalid")
		}
		offset = parsed
	}
	return limit, offset, nil
}
func encodeAutomationCursor(offset int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(offset, 10)))
}

func automationVersionResponse(v domain.AutomationVersion) AutomationVersionResponse {
	return AutomationVersionResponse{Trigger: v.Trigger,
		DraftGrant: v.DraftGrant, ContinueConversation: v.ContinueConversation, CompactAfterSuccess: v.CompactAfterSuccess, CheckpointName: v.CheckpointName,
		Target: v.Target, AccountID: v.AccountID, ApprovalMode: string(v.ApprovalMode), UseMemories: v.UseMemories, MemoryScope: v.MemoryScope,
		AutomationID: string(v.AutomationID), Revision: v.Revision, ProjectID: string(v.ProjectID), DisplayName: v.DisplayName, Prompt: v.Prompt,
		Kind: string(v.Kind), Harness: string(v.Harness), Model: v.Model, Mode: v.Mode, Effort: v.Effort,
		TemplateID: v.TemplateID, UseCase: v.UseCase, RRule: v.RRuleText, Timezone: v.Timezone, Enabled: v.Enabled, SavedAt: v.SavedAt,
	}
}

func (c *AutomationsController) detail(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/automations/{automationId}/runs/{runId}")
		return
	}
	if !allowLaunchControl(w, r) {
		return
	}
	detail, err := c.Svc.Detail(r.Context(), domain.AutomationID(chi.URLParam(r, "automationId")), domain.AutomationRunID(chi.URLParam(r, "runId")))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	res := AutomationRunDetailResponse{Drafts: detail.Drafts, Run: automationRunResponse(detail.Run), Brief: detail.Brief}
	if detail.Version.Revision > 0 {
		v := automationVersionResponse(detail.Version)
		res.Settings = &v
	}
	if t := detail.Turn; t != nil {
		res.Turn = &AutomationTurnResponse{TurnID: t.TurnID, EffectiveApprovalMode: string(t.EffectiveApprovalMode), ID: string(t.ID), SessionID: string(t.SessionID), StartedAt: t.StartedAt, FinishedAt: t.FinishedAt, Outcome: t.Outcome, Answer: t.Answer, Truncated: t.Truncated, Error: t.Error, Artifacts: []AutomationArtifactResponse{}}
		for _, a := range t.Artifacts {
			res.Turn.Artifacts = append(res.Turn.Artifacts, AutomationArtifactResponse{ID: a.ID, Path: a.Path})
		}
	}
	envelope.WriteJSON(w, http.StatusOK, res)
}

func automationRepositories(repos []domain.AutomationRepository) []AutomationRepositoryResponse {
	var out []AutomationRepositoryResponse
	for _, r := range repos {
		out = append(out, AutomationRepositoryResponse(r))
	}
	return out
}

func (c *AutomationsController) control(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !allowLaunchControl(w, r) {
			return
		}
		if c.Svc == nil {
			apispec.NotImplemented(w, r, r.Method, r.URL.Path)
			return
		}
		var req AutomationControlRequest
		if !validAutomationBody(w, r, &req) {
			envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
			return
		}
		res, err := c.Svc.Control(r.Context(), req.RequestID, domain.AutomationControl{
			MarkPendingOverride: req.MarkPendingOverride, Action: action, AutomationID: domain.AutomationID(chi.URLParam(r, "automationId")), RunID: domain.AutomationRunID(chi.URLParam(r, "runId")),
			ExpectedRevision: req.ExpectedRevision, ExpectedGeneration: req.ExpectedGeneration, ExpectedAttempt: req.ExpectedAttempt, Reason: req.Reason,
		})
		if err != nil {
			envelope.WriteError(w, r, err)
			return
		}
		var response AutomationControlResponse
		if res.Automation != nil {
			a := automationResponse(*res.Automation)
			response.Automation = &a
		}
		if res.Run != nil {
			run := automationRunResponse(*res.Run)
			response.Run = &run
		}
		envelope.WriteJSON(w, http.StatusOK, response)
	}
}

func (c *AutomationsController) feed(w http.ResponseWriter, r *http.Request) {
	if !allowLaunchControl(w, r) {
		return
	}
	if c.Svc == nil {
		apispec.NotImplemented(w, r, r.Method, r.URL.Path)
		return
	}
	limit, before, err := automationPage(r)
	if err != nil || before == 0 && r.URL.Query().Get("cursor") != "" {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_QUERY", "Invalid run page", nil)
		return
	}
	rows, next, err := c.Svc.Feed(r.Context(), before, limit)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	res := ListAutomationRunsResponse{Runs: make([]AutomationRunResponse, 0, len(rows))}
	for _, run := range rows {
		res.Runs = append(res.Runs, automationRunResponse(run))
	}
	if next > 0 {
		res.NextCursor = encodeAutomationCursor(next)
	}
	envelope.WriteJSON(w, http.StatusOK, res)
}

func (c *AutomationsController) sources(w http.ResponseWriter, r *http.Request) {
	if !allowLaunchControl(w, r) {
		return
	}
	if c.Svc == nil {
		apispec.NotImplemented(w, r, r.Method, r.URL.Path)
		return
	}
	sources, err := c.Svc.EventCatalog(r.Context())
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, AutomationSourcesResponse{Sources: sources})
}

func (c *AutomationsController) linear(w http.ResponseWriter, r *http.Request) {
	if !allowLaunchControl(w, r) {
		return
	}
	if c.Svc == nil {
		apispec.NotImplemented(w, r, r.Method, r.URL.Path)
		return
	}
	var req DiscoverLinearRequest
	if !validAutomationBody(w, r, &req) {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	result, err := c.Svc.DiscoverLinear(r.Context(), req.Scope, req.Kind, req.After)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, result)
}

func (c *AutomationsController) workflows(w http.ResponseWriter, r *http.Request) {
	if !allowLaunchControl(w, r) {
		return
	}
	if c.Svc == nil {
		apispec.NotImplemented(w, r, r.Method, r.URL.Path)
		return
	}
	var req DiscoverWorkflowsRequest
	if !validAutomationBody(w, r, &req) {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	result, err := c.Svc.DiscoverWorkflows(r.Context(), req.Scope, req.Kind, req.Page)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, result)
}

func (c *AutomationsController) previewEvents(w http.ResponseWriter, r *http.Request) {
	if !allowLaunchControl(w, r) {
		return
	}
	if c.Svc == nil {
		apispec.NotImplemented(w, r, r.Method, r.URL.Path)
		return
	}
	var req PreviewEventsRequest
	if !validAutomationBody(w, r, &req) {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	decisions, err := c.Svc.PreviewEvents(req.Trigger, req.AutomationID, req.Samples)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, PreviewEventsResponse{Decisions: decisions})
}

func (c *AutomationsController) checks(w http.ResponseWriter, r *http.Request) {
	if !allowLaunchControl(w, r) {
		return
	}
	if c.Svc == nil {
		apispec.NotImplemented(w, r, r.Method, r.URL.Path)
		return
	}
	limit, before, err := automationPage(r)
	if err != nil || before == 0 && r.URL.Query().Get("cursor") != "" {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_QUERY", "Invalid check page", nil)
		return
	}
	rows, next, err := c.Svc.Checks(r.Context(), domain.AutomationID(chi.URLParam(r, "automationId")), before, limit)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	res := AutomationChecksResponse{Checks: rows}
	if next > 0 {
		res.NextCursor = encodeAutomationCursor(next)
	}
	envelope.WriteJSON(w, http.StatusOK, res)
}

func (c *AutomationsController) checkpoint(w http.ResponseWriter, r *http.Request) {
	if !allowLaunchControl(w, r) {
		return
	}
	if c.Svc == nil {
		apispec.NotImplemented(w, r, r.Method, r.URL.Path)
		return
	}
	m, text, err := c.Svc.PreviewCheckpoint(r.Context(), domain.AutomationID(chi.URLParam(r, "automationId")), chi.URLParam(r, "name"))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	envelope.WriteJSON(w, http.StatusOK, AutomationCheckpointPreviewResponse{Checkpoint: AutomationCheckpointResponse(*m), Text: text})
}

func (c *AutomationsController) sourceAction(resync bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !allowLaunchControl(w, r) {
			return
		}
		if c.Svc == nil {
			apispec.NotImplemented(w, r, r.Method, r.URL.Path)
			return
		}
		var health domain.SourceHealth
		var err error
		if resync {
			var req ResyncSourceRequest
			if !validAutomationBody(w, r, &req) || req.ExpectedGaps < 1 {
				envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Provide the source, scope and current gap count", nil)
				return
			}
			health, err = c.Svc.ResyncSource(r.Context(), req.Source, req.Scope, req.ExpectedGaps)
		} else {
			var req TestSourceRequest
			if !validAutomationBody(w, r, &req) {
				envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
				return
			}
			health, err = c.Svc.TestSource(r.Context(), req.Source, req.Scope)
		}
		if err != nil {
			envelope.WriteError(w, r, err)
			return
		}
		envelope.WriteJSON(w, http.StatusOK, health)
	}
}
