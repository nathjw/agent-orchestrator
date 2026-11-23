package controllers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	settingssvc "github.com/aoagents/agent-orchestrator/backend/internal/service/settings"
)

type generalAgentsSettingsService struct {
	hibernationSettingsService
	agents []domain.AgentPreset
	err    error
}

func (s *generalAgentsSettingsService) SetGeneralAgents(_ context.Context, agents []domain.AgentPreset) (settingssvc.Snapshot, error) {
	if s.err != nil {
		return settingssvc.Snapshot{}, s.err
	}
	if err := domain.ValidateAgentPresets(agents); err != nil {
		return settingssvc.Snapshot{}, apierr.Invalid("GENERAL_AGENTS_INVALID", err.Error(), nil)
	}
	s.agents = agents
	return settingssvc.Snapshot{GeneralAgents: agents}, nil
}

func TestSettingsGeneralAgentsValidationAndClear(t *testing.T) {
	svc := &generalAgentsSettingsService{}
	c := &SettingsController{Svc: svc}
	for _, body := range []string{`{}`, `{"generalAgents":null}`, `{"generalAgents":{}}`, `{"generalAgents":[{"name":"Missing harness"}]}`, `{"generalAgents":[],"typo":true}`} {
		w := httptest.NewRecorder()
		c.setGeneralAgents(w, httptest.NewRequest(http.MethodPut, "/api/v1/settings/general-agents", strings.NewReader(body)))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	for _, body := range []string{`{"generalAgents":[{"name":"Claude","harness":"claude-code","agentConfig":{"model":"sonnet","effort":"high","permissions":"bypass-permissions"}}]}`, `{"generalAgents":[]}`} {
		w := httptest.NewRecorder()
		c.setGeneralAgents(w, httptest.NewRequest(http.MethodPut, "/api/v1/settings/general-agents", strings.NewReader(body)))
		var response SettingsResponse
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != http.StatusOK || response.GeneralAgents == nil {
			t.Fatalf("%s: %d %s (%v)", body, w.Code, w.Body, err)
		}
	}
	svc.err = apierr.Conflict("SETTINGS_BUSY", "Try again", nil)
	w := httptest.NewRecorder()
	c.setGeneralAgents(w, httptest.NewRequest(http.MethodPut, "/api/v1/settings/general-agents", strings.NewReader(`{"generalAgents":[]}`)))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "SETTINGS_BUSY") {
		t.Fatalf("lost envelope: %d %s", w.Code, w.Body)
	}
}
