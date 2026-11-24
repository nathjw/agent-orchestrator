package sessionmanager

import (
	"context"
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type costAgent struct {
	fakeAgent
	request ports.SessionCostRequest
	calls   int
}

func (a *costAgent) ReadSessionCost(_ context.Context, request ports.SessionCostRequest) (domain.SessionCost, error) {
	a.request = request
	a.calls++
	return domain.SessionCost{Supported: true}, nil
}

func TestSessionCostUsesOwningNativeIdentityAndProjectEnv(t *testing.T) {
	for _, tc := range []struct {
		name    string
		kind    domain.SessionKind
		project domain.ProjectID
	}{
		{"task", domain.KindWorker, "mer"},
		{"orchestrator", domain.KindOrchestrator, "mer"},
		{"general", domain.KindWorker, ""},
	} {
		for _, mode := range []domain.SessionMode{domain.SessionModeChat, domain.SessionModeTUI} {
			t.Run(tc.name+"/"+string(mode), func(t *testing.T) {
				m, st, _, _ := newManager()
				agent := &costAgent{}
				m.agents = singleAgent{agent: agent}
				m.dataDir = t.TempDir()
				project := st.projects["mer"]
				project.Config.Env = map[string]string{"PRICING_FIXTURE": "project-value"}
				st.projects["mer"] = project
				st.sessions["mer-7"] = domain.SessionRecord{
					ID: "mer-7", Kind: tc.kind, ProjectID: tc.project, Mode: mode, Harness: domain.HarnessClaudeCode,
					Metadata: domain.SessionMetadata{ProviderConversationID: "chat-native", AgentSessionID: "terminal-native", WorkspacePath: "/fixture/worktree"},
				}
				cost, err := m.SessionCost(context.Background(), "mer-7")
				if err != nil || !cost.Supported || agent.calls != 1 {
					t.Fatalf("cost = %+v, calls = %d, err = %v", cost, agent.calls, err)
				}
				want := "chat-native"
				if mode == domain.SessionModeTUI {
					want = "terminal-native"
				}
				if agent.request.NativeSessionID != want || agent.request.DataDir != m.dataDir || agent.request.WorkspacePath != "/fixture/worktree" {
					t.Fatalf("wrong cost source: %+v", agent.request)
				}
				if tc.project != "" && agent.request.Env["PRICING_FIXTURE"] != "project-value" {
					t.Fatal("pricing did not receive the session's project environment")
				}
			})
		}
	}
}

func TestSessionCostUnknownAndUnsupportedDoNotInvokeReader(t *testing.T) {
	m, st, _, _ := newManager()
	agent := &costAgent{}
	m.agents = singleAgent{agent: agent}
	if _, err := m.SessionCost(context.Background(), "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown session error = %v", err)
	}
	st.sessions["mer-7"] = domain.SessionRecord{ID: "mer-7", Harness: domain.HarnessOpenCodeV2}
	cost, err := m.SessionCost(context.Background(), "mer-7")
	if err != nil || cost.Supported || cost.Amount != nil || agent.calls != 0 {
		t.Fatalf("unsupported cost = %+v, calls = %d, err = %v", cost, agent.calls, err)
	}
}

type costConversationStore struct {
	*fakeStore
	running []string
}

func (s costConversationStore) ConversationForSession(context.Context, domain.SessionID) (domain.ConversationRecord, error) {
	amount := 2.0
	return domain.ConversationRecord{ID: "conversation", SessionID: "mer-7", Usage: &domain.ConversationUsage{Currency: "USD", Cost: &amount}}, nil
}

func (s costConversationStore) ListVisibleRunningTurnProviderIDs(context.Context, string) ([]string, error) {
	return s.running, nil
}

func TestSessionCostRequestsLiveEstimateDuringLaterTurns(t *testing.T) {
	m, st, _, _ := newManager()
	agent := &costAgent{}
	m.agents = singleAgent{agent: agent}
	st.sessions["mer-7"] = domain.SessionRecord{ID: "mer-7", ProjectID: "mer", Mode: domain.SessionModeChat, Harness: domain.HarnessClaudeCode}
	for _, running := range []bool{true, false} {
		store := costConversationStore{fakeStore: st}
		if running {
			store.running = []string{"active-provider-turn"}
		}
		m.store = store
		if _, err := m.SessionCost(t.Context(), "mer-7"); err != nil {
			t.Fatal(err)
		}
		if agent.request.Running != running || agent.request.NativeCost == nil || *agent.request.NativeCost != 2 {
			t.Fatalf("live request lost the running state or previous native total: %+v", agent.request)
		}
	}
}
