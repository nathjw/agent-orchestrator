package controllers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	settingssvc "github.com/aoagents/agent-orchestrator/backend/internal/service/settings"
)

type memorySettingsService struct {
	hibernationSettingsService
	directory string
}

func (s *memorySettingsService) SetMemoryDirectory(_ context.Context, directory string) (settingssvc.Snapshot, error) {
	s.directory = directory
	return settingssvc.Snapshot{MemoryDirectory: directory}, nil
}
func TestMemoryDirectorySettingsRequiresValueAndAllowsClear(t *testing.T) {
	svc := &memorySettingsService{}
	c := &SettingsController{Svc: svc}
	for _, body := range []string{`{}`, `{"memoryDirectory":null}`, `{"memoryDirectory":true}`} {
		w := httptest.NewRecorder()
		c.setMemoryDirectory(w, httptest.NewRequest(http.MethodPatch, "/api/v1/settings/memory-directory", strings.NewReader(body)))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("invalid body accepted: %d %s", w.Code, w.Body)
		}
	}
	for _, body := range []string{`{"memoryDirectory":"/host/memories"}`, `{"memoryDirectory":""}`} {
		w := httptest.NewRecorder()
		c.setMemoryDirectory(w, httptest.NewRequest(http.MethodPatch, "/api/v1/settings/memory-directory", strings.NewReader(body)))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"memoryDirectory":`) {
			t.Fatalf("save: %d %s", w.Code, w.Body)
		}
	}
	if svc.directory != "" {
		t.Fatal("clear lost")
	}
}
