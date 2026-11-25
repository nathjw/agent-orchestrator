package sessionmanager

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func stopFixture(t *testing.T) (*Manager, *fakeStore, *fakeRuntime, *fakeWorkspace) {
	t.Helper()
	m, st, rt, ws := newManager()
	m.store = &taskAgentTestStore{st}
	rt.aliveByHandle = map[string]bool{}
	for _, item := range []struct {
		id              string
		kind            domain.SessionKind
		project, parent string
	}{
		{"orch", domain.KindOrchestrator, "mer", ""}, {"lead", domain.KindWorker, "mer", ""},
		{"child", domain.KindTaskAgent, "mer", "lead"}, {"other", domain.KindWorker, "other", ""}, {"solo", domain.KindWorker, "", ""},
	} {
		rec := domain.SessionRecord{ID: domain.SessionID(item.id), ProjectID: domain.ProjectID(item.project), Kind: item.kind, TaskParentID: domain.SessionID(item.parent), Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityActive}, Metadata: domain.SessionMetadata{RuntimeHandleID: item.id, RuntimeLaunchID: "launch-" + item.id, WorkspacePath: "/keep/" + item.id, AgentSessionID: "native-" + item.id}}
		st.sessions[rec.ID] = rec
		rt.aliveByHandle[item.id] = true
	}
	return m, st, rt, ws
}

func TestStopAgentsScopesAndPreservesHistory(t *testing.T) {
	for _, tc := range []struct {
		name      string
		selection StopAgentsSelection
		want      []string
	}{
		{"agent", StopAgentsSelection{Scope: "agent", SessionID: "lead"}, []string{"lead"}},
		{"task", StopAgentsSelection{Scope: "task", SessionID: "lead"}, []string{"lead", "child"}},
		{"project", StopAgentsSelection{Scope: "project", ProjectID: "mer"}, []string{"orch", "lead", "child"}},
		{"host", StopAgentsSelection{Scope: "host"}, []string{"orch", "lead", "other", "solo", "child"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, st, rt, ws := stopFixture(t)
			reviewers := &fakeReviewerTerminator{}
			m.SetReviewerTerminator(reviewers)
			results, err := m.StopAgents(t.Context(), tc.selection)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(rt.destroyedIDs, tc.want) {
				t.Fatalf("order/scope: %v want %v", rt.destroyedIDs, tc.want)
			}
			for _, result := range results {
				if result.Err != nil {
					t.Fatal(result.SessionID, result.Err)
				}
				rec := st.sessions[result.SessionID]
				if rec.IsTerminated || rec.Activity.State != domain.ActivityExited || rec.Metadata.WorkspacePath != "/keep/"+string(rec.ID) || rec.Metadata.AgentSessionID != "native-"+string(rec.ID) {
					t.Fatalf("lost retained history: %+v", rec)
				}
			}
			if len(st.sessions) != 5 || ws.destroyed != 0 {
				t.Fatal("removed session or checkout")
			}
			if tc.name == "agent" && len(reviewers.calls) != 0 {
				t.Fatal("single stop included reviewer")
			}
			if tc.name == "task" && !reflect.DeepEqual(reviewers.calls, []domain.SessionID{"lead"}) {
				t.Fatalf("reviewers: %v", reviewers.calls)
			}
		})
	}
}

func TestStopAgentsIncludesLastChildAndReportsUnconfirmedStop(t *testing.T) {
	m, st, rt, _ := stopFixture(t)
	rt.onDestroy = func(_ int, handle ports.RuntimeHandle) {
		if handle.ID == "lead" {
			rec := st.sessions["child"]
			rec.ID = "late"
			rec.Metadata.RuntimeHandleID = "late"
			rec.Metadata.RuntimeLaunchID = "launch-late"
			st.sessions[rec.ID] = rec
			rt.aliveByHandle["late"] = true
		}
	}
	results, err := m.StopAgents(t.Context(), StopAgentsSelection{Scope: "task", SessionID: "lead"})
	if err != nil || len(results) != 3 || st.sessions["late"].Activity.State != domain.ActivityExited {
		t.Fatal("missed child", results, err)
	}
	m, st, rt, _ = stopFixture(t)
	rt.destroyErrSequence = []error{errors.New("runtime did not stop"), errors.New("runtime did not stop")}
	rt.fencedResult = ports.FencedProbeResult{Liveness: ports.FencedUnknown, Reason: "probe unavailable"}
	results, err = m.StopAgents(t.Context(), StopAgentsSelection{Scope: "task", SessionID: "lead"})
	if err != nil || len(results) != 2 || results[0].Err == nil || results[1].Err != nil {
		t.Fatalf("partial failure: %+v %v", results, err)
	}
	if st.sessions["lead"].Activity.State == domain.ActivityExited {
		t.Fatal("unknown probe claimed agent stopped")
	}
}

type stopQueueChat struct {
	*recordingLauncher
	cancelled []domain.SessionID
}

func (c *stopQueueChat) CancelTaskAgentWork(_ context.Context, id domain.SessionID) error {
	c.cancelled = append(c.cancelled, id)
	return nil
}

func TestStopAgentsClosesSleepingProviderAndCancelsQueueOnRetry(t *testing.T) {
	m, st, _, _ := newManager()
	chat := &stopQueueChat{recordingLauncher: &recordingLauncher{}}
	m.chat = chat
	rec := domain.SessionRecord{ID: "chat", Kind: domain.KindWorker, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityExited}, Metadata: domain.SessionMetadata{ControllerGeneration: "owner-1", AgentSessionID: "native-1"}}
	st.sessions[rec.ID] = rec
	for range 2 {
		results, err := m.StopAgents(t.Context(), StopAgentsSelection{Scope: "agent", SessionID: rec.ID})
		if err != nil || len(results) != 1 || results[0].Err != nil {
			t.Fatalf("stop: %+v %v", results, err)
		}
	}
	if len(chat.stopped) != 2 || len(chat.cancelled) != 2 || st.sessions[rec.ID].Metadata.AgentSessionID != "native-1" {
		t.Fatal("stop failed to close retained provider/cancel queue")
	}
}

func TestStopAgentsRejectsAmbiguousSelections(t *testing.T) {
	m, _, rt, _ := stopFixture(t)
	for _, selection := range []StopAgentsSelection{{}, {Scope: "all"}, {Scope: "host", SessionID: "lead"}, {Scope: "project"}, {Scope: "agent"}, {Scope: "task", SessionID: "child"}, {Scope: "agent", SessionID: "lead", ProjectID: "mer"}} {
		if _, err := m.StopAgents(t.Context(), selection); !errors.Is(err, ErrInvalidStopScope) {
			t.Fatal(selection, err)
		}
	}
	if _, err := m.StopAgents(t.Context(), StopAgentsSelection{Scope: "agent", SessionID: "missing"}); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if rt.destroyed != 0 {
		t.Fatal("invalid selection stopped agents")
	}
}
