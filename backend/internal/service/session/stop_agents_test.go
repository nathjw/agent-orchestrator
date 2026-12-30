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

type stopCommander struct {
	*fakeCommander
	results   []sessionmanager.StopAgentResult
	selection StopAgentsRequest
	err       error
}

func (c *stopCommander) StopAgents(_ context.Context, selection sessionmanager.StopAgentsSelection) ([]sessionmanager.StopAgentResult, error) {
	c.selection = selection
	if c.results != nil {
		return c.results, c.err
	}
	return []sessionmanager.StopAgentResult{{SessionID: "lead"}, {SessionID: "child", AlreadyStopped: true}, {SessionID: "failed", Err: errors.New("private runtime credential detail")}}, c.err
}

func TestStopAgentsServiceDelegatesAndHidesRuntimeInternals(t *testing.T) {
	c := &stopCommander{fakeCommander: &fakeCommander{}}
	s := &Service{manager: c}
	selection := StopAgentsRequest{Scope: "project", ProjectID: domain.ProjectID("mer")}
	out, err := s.StopAgents(t.Context(), selection)
	if err != nil || c.selection != selection || len(out.Agents) != 3 || out.Agents[0].State != "stopped" || out.Agents[1].State != "already_stopped" || out.Agents[2].State != "failed" {
		t.Fatal(out, err)
	}
	if strings.Contains(out.Agents[2].Error, "credential") || out.Agents[2].ErrorCode == "" {
		t.Fatal("leaked internal failure", out.Agents[2])
	}
	c.err = sessionmanager.ErrInvalidStopScope
	_, err = s.StopAgents(t.Context(), selection)
	var apiErr *apierr.Error
	if !errors.As(err, &apiErr) || apiErr.Code != "INVALID_STOP_SCOPE" {
		t.Fatal(err)
	}
	c.err = sessionmanager.ErrNotFound
	_, err = s.StopAgents(t.Context(), selection)
	if !errors.As(err, &apiErr) || apiErr.Kind != apierr.KindNotFound {
		t.Fatal(err)
	}
}

func TestAndroidGuardedOrchestratorReplacement(t *testing.T) {
	st := newFakeStore()
	st.projects["mer"] = domain.ProjectRecord{ID: "mer"}
	original := domain.SessionRecord{ID: "mer-1", ProjectID: "mer", Kind: domain.KindOrchestrator,
		Mode: domain.SessionModeChat, Metadata: domain.SessionMetadata{ControllerGeneration: "first"}}
	ctx := sessionmanager.WithAgentRevision(t.Context(), sessionmanager.AgentRevision(original))
	replacement := original
	replacement.Metadata.ControllerGeneration = "replacement"
	st.sessions[original.ID] = replacement
	fc := &fakeCommander{}
	svc := &Service{manager: fc, store: st}
	if _, err := svc.SpawnOrchestrator(ctx, "mer", true, "", ""); err == nil || fc.spawned || len(fc.retired)+len(fc.sent) != 0 {
		t.Fatal("stale reset reached replacement", err)
	}
	st.sessions[original.ID] = original
	if _, err := svc.SpawnOrchestrator(ctx, "mer", true, "", ""); err != nil || !fc.spawned || len(fc.retired) != 1 {
		t.Fatal("reviewed replacement failed", err)
	}
}

func TestStopAgentsIndependentReviewerFailure(t *testing.T) {
	failure := errors.New("private failure")
	s := &Service{manager: &stopCommander{fakeCommander: &fakeCommander{}, results: []sessionmanager.StopAgentResult{
		{SessionID: "a", ReviewerErr: failure},
		{SessionID: "b", ReviewerErr: failure, Err: failure},
		{SessionID: "c", ReviewerErr: failure, AlreadyStopped: true},
	}}}
	out, err := s.StopAgents(t.Context(), StopAgentsRequest{Scope: "project", ProjectID: "mer"})
	if err != nil || len(out.Agents) != 3 {
		t.Fatal(out, err)
	}
	for i, want := range []string{"stopped", "failed", "already_stopped"} {
		a := out.Agents[i]
		if !a.ReviewerFailed || a.State != "failed" || a.AgentState != want || strings.Contains(a.Error, "private") {
			t.Errorf("want agent %s plus reviewer failure, got %+v", want, a)
		}
	}
}
