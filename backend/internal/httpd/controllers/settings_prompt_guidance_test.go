package controllers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	settingssvc "github.com/aoagents/agent-orchestrator/backend/internal/service/settings"
)

type guidanceSettingsService struct {
	hibernationSettingsService
	calls int
}

func (s *guidanceSettingsService) SetPromptGuidance(_ context.Context, g domain.PromptGuidance) (settingssvc.Snapshot, error) {
	s.calls++
	return settingssvc.Snapshot{PromptGuidance: g}, nil
}
func TestPromptGuidanceSettingsStrictBodyAndReset(t *testing.T) {
	svc := &guidanceSettingsService{}
	c := &SettingsController{Svc: svc}
	for _, body := range []string{`{}`, `{"promptGuidance":null}`, `{"promptGuidance":"text"}`, `{"promptGuidance":{"unknown":"bad"}}`} {
		w := httptest.NewRecorder()
		c.setPromptGuidance(w, httptest.NewRequest(http.MethodPut, "/api/v1/settings/prompt-guidance", strings.NewReader(body)))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", body, w.Code)
		}
	}
	if svc.calls != 0 {
		t.Fatal("invalid request reached service")
	}
	for _, body := range []string{`{"promptGuidance":{"review":"Check races"}}`, `{"promptGuidance":{}}`} {
		w := httptest.NewRecorder()
		c.setPromptGuidance(w, httptest.NewRequest(http.MethodPut, "/api/v1/settings/prompt-guidance", strings.NewReader(body)))
		var response SettingsResponse
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != http.StatusOK || response.PromptGuidanceDefaults.Review == "" {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
}
