package controllers_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
)

type guardedArchiveService struct {
	*fakeSessionService
	project domain.ProjectID
	id      domain.SessionID
	err     error
}

func (s *guardedArchiveService) RequestArchiveCompleted(_ context.Context, id domain.SessionID, project domain.ProjectID) (sessionmanager.KillResult, error) {
	s.id, s.project = id, project
	return sessionmanager.KillResult{}, s.err
}

func TestSessionsAPI_ArchiveCompletedUsesGuardWithoutKillOrArtifactDeletion(t *testing.T) {
	for _, rejected := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "active lead"}[rejected], func(t *testing.T) {
			svc := &guardedArchiveService{fakeSessionService: newFakeSessionService()}
			if rejected {
				svc.err = apierr.Conflict("TASK_NOT_SAFELY_COMPLETED", "Task is active", nil)
			}
			log := slog.New(slog.NewTextHandler(io.Discard, nil))
			srv := httptest.NewServer(httpd.NewRouterWithControl(config.Config{}, log, nil, httpd.APIDeps{Sessions: svc}, httpd.ControlDeps{}))
			defer srv.Close()
			body, status, _ := doRequest(t, srv, http.MethodPost, "/api/v1/sessions/ao-1/archive-completed", `{"projectId":"project-b"}`)
			want := http.StatusOK
			if rejected {
				want = http.StatusConflict
			}
			if status != want || svc.id != "ao-1" || svc.project != "project-b" {
				t.Fatalf("response %d %s; scope %s/%s", status, body, svc.project, svc.id)
			}
			if svc.sessions["ao-1"].IsTerminated || len(svc.artifactsDeleted) != 0 {
				t.Fatal("guarded route invoked unconditional kill or deleted artifacts")
			}
			if rejected && !strings.Contains(string(body), "TASK_NOT_SAFELY_COMPLETED") {
				t.Fatalf("missing API error: %s", body)
			}
		})
	}
}

func TestSessionsAPI_ArchiveCompletedFailsClosedWithoutCapabilityOrScope(t *testing.T) {
	svc := newFakeSessionService()
	srv := newSessionTestServer(t, svc)
	for _, body := range []string{"", `{}`, `{"projectId":""}`, `{"projectId":"mer","deleteArtifacts":true}`} {
		_, status, _ := doRequest(t, srv, http.MethodPost, "/api/v1/sessions/ao-1/archive-completed", body)
		if status != http.StatusBadRequest {
			t.Fatalf("body %s: status %d", body, status)
		}
	}
	body, status, _ := doRequest(t, srv, http.MethodPost, "/api/v1/sessions/ao-1/archive-completed", `{"projectId":"mer"}`)
	if status != http.StatusConflict || !strings.Contains(string(body), "COMPLETED_ARCHIVE_UNSUPPORTED") || svc.sessions["ao-1"].IsTerminated {
		t.Fatalf("unsupported guard: %d %s", status, body)
	}
}
