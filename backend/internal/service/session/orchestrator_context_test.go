package session

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
)

type reminderCommander struct {
	*fakeCommander
	id  domain.SessionID
	err error
}

func (c *reminderCommander) OrchestratorInstructions(_ context.Context, id domain.SessionID) (string, error) {
	c.id = id
	return "Current orchestrator core instructions", c.err
}

func TestRemindOrchestratorDeliversCoreInstructions(t *testing.T) {
	c := &reminderCommander{fakeCommander: &fakeCommander{}}
	svc := &Service{manager: c}
	if err := svc.RemindOrchestrator(context.Background(), "mer-orch"); err != nil {
		t.Fatal(err)
	}
	if c.id != "mer-orch" || len(c.sentMessages) != 1 || !strings.Contains(c.sentMessages[0], "Current orchestrator core instructions") {
		t.Fatalf("incorrect reminder delivery: %s %v", c.id, c.sentMessages)
	}
}

func TestRemindOrchestratorRefusalsAndDeliveryErrors(t *testing.T) {
	for _, tc := range []struct {
		name              string
		buildErr, sendErr error
		code              string
	}{
		{"worker", sessionmanager.ErrNotOrchestrator, nil, "NOT_ORCHESTRATOR"},
		{"missing", sessionmanager.ErrNotFound, nil, "SESSION_NOT_FOUND"},
		{"terminated", sessionmanager.ErrTerminated, nil, "SESSION_TERMINATED"},
		{"delivery", nil, errors.New("delivery failed"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &reminderCommander{fakeCommander: &fakeCommander{sendErr: tc.sendErr}, err: tc.buildErr}
			err := (&Service{manager: c}).RemindOrchestrator(context.Background(), "mer-orch")
			if err == nil {
				t.Fatal("expected refusal")
			}
			if tc.code != "" {
				var e *apierr.Error
				if !errors.As(err, &e) || e.Code != tc.code {
					t.Fatalf("got %v, want %s", err, tc.code)
				}
			}
			if len(c.sentMessages) != 0 {
				t.Fatal("refused reminder was delivered")
			}
		})
	}
}
