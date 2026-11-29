package session

import (
	"context"
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
)

type completedArchiveCommander struct {
	*fakeCommander
	id      domain.SessionID
	project domain.ProjectID
}

func (c *completedArchiveCommander) RequestArchiveCompleted(_ context.Context, id domain.SessionID, project domain.ProjectID) (sessionmanager.KillResult, error) {
	c.id, c.project = id, project
	return sessionmanager.KillResult{}, sessionmanager.ErrTaskNotSafelyCompleted
}

func TestRequestArchiveCompletedRejectsWithoutReportingTermination(t *testing.T) {
	svc, st, fc := actionFixture(t)
	guard := &completedArchiveCommander{fakeCommander: fc}
	svc.manager = guard
	_, err := svc.RequestArchiveCompleted(t.Context(), "mer-1", "mer")
	var apiErr *apierr.Error
	ok := errors.As(err, &apiErr)
	if !ok || apiErr.Code != "TASK_NOT_SAFELY_COMPLETED" || guard.id != "mer-1" || guard.project != "mer" {
		t.Fatalf("guard delegation: %v", err)
	}
	if len(st.activities) != 0 {
		t.Fatal("rejected archive reported termination")
	}
	svc.manager = fc
	if _, err := svc.RequestArchiveCompleted(t.Context(), "mer-1", "mer"); err == nil {
		t.Fatal("missing capability fell back to unconditional kill")
	}
}
