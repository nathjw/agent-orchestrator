package sessionmanager

import (
	"context"
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type reviewContextStore struct {
	*fakeStore
	review domain.Review
}

func (s reviewContextStore) GetReviewByID(_ context.Context, id string) (domain.Review, bool, error) {
	return s.review, s.review.ID == id, nil
}

type inspectionAgent struct {
	fakeAgent
	requests []ports.NativeInspectionRequest
}

func (a *inspectionAgent) ReadNativeInspectionContext(_ context.Context, ref ports.NativeInspectionRequest) (domain.NativeContextSnapshot, error) {
	a.requests = append(a.requests, ref)
	return domain.NativeContextSnapshot{Source: "review-native"}, nil
}
func (a *inspectionAgent) ReadNativeTimeline(_ context.Context, ref ports.NativeInspectionRequest) (domain.NativeTimelineSnapshot, error) {
	a.requests = append(a.requests, ref)
	return domain.NativeTimelineSnapshot{BindingID: ref.NativeSessionID}, nil
}

func TestReviewerNativeInspectionUsesReviewerIdentityAndWorkerDirectory(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mode     domain.ReviewerInterfaceMode
		archived bool
	}{
		{"chat", domain.ReviewerInterfaceChat, false},
		{"terminal", domain.ReviewerInterfaceTUI, false},
		{"archived-chat", domain.ReviewerInterfaceChat, true},
		{"archived-terminal", domain.ReviewerInterfaceTUI, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, st, _, _ := newManager()
			// History inspection must work without any runtime or Chat launcher.
			m.runtime, m.chat = nil, nil
			agent := &inspectionAgent{}
			m.agents = singleAgent{agent: agent}
			m.dataDir = t.TempDir()
			st.sessions["lead"] = domain.SessionRecord{ID: "lead", ProjectID: "mer", Harness: domain.HarnessCodex, Metadata: domain.SessionMetadata{WorkspacePath: "/fixture/worker", ProviderConversationID: "lead-native"}}
			project := st.projects["mer"]
			project.Config.Env = map[string]string{"REVIEW_FIXTURE": "project-value"}
			st.projects["mer"] = project
			m.store = reviewContextStore{fakeStore: st, review: domain.Review{ID: "supporting-review", SessionID: "lead", ProjectID: "mer", Harness: domain.ReviewerClaudeCode, InterfaceMode: tc.mode, IsArchived: tc.archived, ProviderConversationID: "review-chat", AgentSessionID: "review-tui"}}
			context, err := m.NativeReviewContext(t.Context(), "supporting-review")
			if err != nil || context.Source != "review-native" {
				t.Fatal(context, err)
			}
			_, err = m.NativeReviewTimeline(t.Context(), "supporting-review")
			if err != nil || len(agent.requests) != 2 {
				t.Fatal(agent.requests, err)
			}
			want := "review-chat"
			if tc.mode == domain.ReviewerInterfaceTUI {
				want = "review-tui"
			}
			for _, ref := range agent.requests {
				if ref.NativeSessionID != want || ref.OwnerSessionID != "supporting-review" || ref.WorkspacePath != "/fixture/worker" || ref.DataDir != m.dataDir || ref.Env["REVIEW_FIXTURE"] != "project-value" {
					t.Fatalf("wrong reviewer binding: %+v", ref)
				}
			}
			if _, err = m.NativeReviewContext(t.Context(), "missing"); !errors.Is(err, ErrNotFound) {
				t.Fatal("unknown reviewer", err)
			}
			if len(agent.requests) != 2 {
				t.Fatal("unknown reviewer invoked a reader")
			}
		})
	}
}
