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
	profiles := []AutomationProfileResponse{}
	if svc, ok := c.Svc.(interface {
		Profiles(context.Context) []domain.AutomationProfile
	}); ok && launchOperator(r) {
		for _, p := range svc.Profiles(r.Context()) {
			profiles = append(profiles, AutomationProfileResponse{AccountID: p.AccountID, Harness: string(p.Harness), Model: p.Model, Efforts: p.Efforts})
		}
	}
	envelope.WriteJSON(w, http.StatusOK, AutomationCapabilitiesResponse{
		Worktree: true, Standalone: true, StandaloneProfiles: profiles, RunDetail: true,
		Kinds:              []string{string(domain.KindWorker), string(domain.KindOrchestrator)},
		ConditionalUpdates: true, Versions: true, Preview: true, MaxPreviewCount: automationsvc.MaxPreviewCount,
		MinimumIntervalSeconds: 60, TimezoneFormat: "IANA", RRuleInterval: true, FiniteRules: false,
		RRuleFrequencies: []string{"MINUTELY", "HOURLY", "DAILY", "WEEKLY", "MONTHLY", "YEARLY"},
		Cron:             AutomationCronCapabilities{Minute: "fixed", Hour: "fixed", DayOfMonth: "*", Month: "*", Weekday: []string{"*", "number", "list", "range"}, WeekdayMin: 0, WeekdayMax: 7},
	})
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
	if (req.Target == domain.AutomationWorktree || req.ProjectID != "" || req.AutomationID != "") && !allowLaunchControl(w, r) {
		return
	}
	result, err := c.Svc.Preview(r.Context(), automationsvc.PreviewInput{
		ProjectID: domain.ProjectID(req.ProjectID),
		Target:    req.Target, AccountID: req.AccountID, Harness: domain.AgentHarness(req.Harness), Model: req.Model, Effort: req.Effort, AutomationID: domain.AutomationID(req.AutomationID), RRule: req.RRule, Cron: req.Cron,
		Timezone: req.Timezone, Count: req.Count,
	})
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, PreviewAutomationResponse{
		WorkerInstructions: result.WorkerInstructions,
		Repositories:       automationRepositories(result.Repositories),
		RRule:              result.RRuleText, Timezone: result.Timezone, Anchor: result.Anchor,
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
	rec, err := c.Svc.Create(r.Context(), automationsvc.CreateInput{
		Target: req.Target, RequestID: req.RequestID, AccountID: req.AccountID,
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
	if (req.RequestID != "" || req.AccountID != nil) && !allowLaunchControl(w, r) {
		return
	}
	input := automationsvc.UpdateInput{
		RequestID: req.RequestID, AccountID: req.AccountID,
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
	return AutomationResponse{
		Target: rec.Target, AccountID: rec.AccountID,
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
	return AutomationVersionResponse{
		Target: v.Target, AccountID: v.AccountID,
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
	res := AutomationRunDetailResponse{Run: automationRunResponse(detail.Run), Brief: detail.Brief}
	if detail.Version.Revision > 0 {
		v := automationVersionResponse(detail.Version)
		res.Settings = &v
	}
	if t := detail.Turn; t != nil {
		res.Turn = &AutomationTurnResponse{ID: string(t.ID), SessionID: string(t.SessionID), StartedAt: t.StartedAt, FinishedAt: t.FinishedAt, Outcome: t.Outcome, Answer: t.Answer, Truncated: t.Truncated, Error: t.Error, Artifacts: []AutomationArtifactResponse{}}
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
