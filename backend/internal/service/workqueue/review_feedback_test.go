package workqueue

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type feedbackRuntimeStore struct {
	runtimeStore
	pr        domain.PullRequest
	comments  []domain.PullRequestComment
	summaries []domain.PullRequestReview
	signature string
}

func (s feedbackRuntimeStore) GetPR(context.Context, string) (domain.PullRequest, bool, error) {
	return s.pr, true, nil
}
func (s feedbackRuntimeStore) ListPRComments(context.Context, string) ([]domain.PullRequestComment, error) {
	return s.comments, nil
}
func (s feedbackRuntimeStore) ListPRReviews(context.Context, string) ([]domain.PullRequestReview, error) {
	return s.summaries, nil
}
func (s feedbackRuntimeStore) GetPRLastNudgeSignature(context.Context, string) (string, error) {
	return s.signature, nil
}

func eligibleFeedbackStore(base runtimeStore) feedbackRuntimeStore {
	return feedbackRuntimeStore{runtimeStore: base, pr: domain.PullRequest{URL: "pr", Review: domain.ReviewChangesRequest}, comments: []domain.PullRequestComment{{ID: "finding", Body: "fix", AutoInjectReview: true}}}
}

func TestManagedFeedbackWaitsWithoutWakingOrchestrator(t *testing.T) {
	s, st, base := fixture(t)
	item := add(t, s, "item", view(t, s).Lanes[0].ID)
	next := add(t, s, "next", item.LaneID)
	start(t, s)
	sweep(t, s, 6)
	item = read(t, s, item.ID)
	// A previous daemon may have already marked this item blocked.
	item.Phase, item.Error = "blocked", workflowAttentionPrefix+"Review feedback is managed by the daemon."
	if err := st.UpdateWorkQueueItem(t.Context(), item); err != nil {
		t.Fatal(err)
	}

	lead := base.leads[item.ID]
	lead.Mode, lead.Activity.State = domain.SessionModeChat, domain.ActivityIdle
	sessions := &readySessions{task: domain.Session{SessionRecord: lead, StatusReadiness: "ready", PRs: []domain.PRFacts{{URL: "pr", ReviewComments: true}}}}
	root := base.work[domain.WorkQueueLeadRequestID(item.ID)]
	root.Phase, root.Outcome, root.WakeState = "finished", "completed", "accepted"
	store := eligibleFeedbackStore(progressStore{
		readyStore: readyStore{settled: true, requests: []domain.CoordinationWork{root}, agents: []domain.SessionRecord{lead}},
		work:       root, latest: domain.ConversationTurn{ID: "turn", State: domain.TurnStateCompleted},
	})
	s.d.Runtime = reviewCompletionRuntime{fakeRuntime: base, real: SessionRuntime{Store: store, Sessions: sessions}}
	sweep(t, s, 4)
	if got := read(t, s, item.ID); got.Phase != "running" || got.Error != "" || len(base.notices) != 0 {
		t.Fatalf("managed feedback: phase=%s error=%q notices=%v", got.Phase, got.Error, base.notices)
	}
	if read(t, s, next.ID).State != "pending" {
		t.Fatal("waiting for feedback released the lane")
	}

	sessions.task.PRs = append(sessions.task.PRs, domain.PRFacts{URL: "second", CI: domain.CIFailing})
	sweep(t, s, 3)
	if got := read(t, s, item.ID); !strings.Contains(got.Error, "CI is failing") || len(base.notices) != 1 {
		t.Fatalf("CI failure: error=%q notices=%v", got.Error, base.notices)
	}
}

func TestReviewAttentionUsesStoredEligibilityAndDeliveryBlockers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*feedbackRuntimeStore)
		want   string
	}{
		{"eligible", func(*feedbackRuntimeStore) {}, "waiting"},
		{"comment disabled", func(s *feedbackRuntimeStore) { s.comments[0].AutoInjectReview = false }, "manual_intervention"},
		{"summary disabled", func(s *feedbackRuntimeStore) {
			s.summaries = []domain.PullRequestReview{{ID: "summary", State: domain.ReviewChangesRequest, Body: "fix"}}
		}, "manual_intervention"},
		{"mixed findings", func(s *feedbackRuntimeStore) {
			s.comments = append(s.comments, domain.PullRequestComment{ID: "disabled", Body: "also fix"})
		}, "manual_intervention"},
		{"durable receipt blocker", func(s *feedbackRuntimeStore) {
			item := domain.ReviewFeedbackItem{Kind: "comment", ID: "finding", Body: "old content"}
			raw, _ := json.Marshal(struct {
				Feedback domain.ReviewFeedbackDeliveryState `json:"feedback"`
			}{domain.ReviewFeedbackDeliveryState{Blocked: map[string]string{item.Identity(): "running turn cannot take guidance"}}})
			s.signature = string(raw)
		}, "manual_intervention"},
		{"resolved disabled finding", func(s *feedbackRuntimeStore) {
			s.comments = append(s.comments, domain.PullRequestComment{ID: "resolved", Body: "fixed", Resolved: true})
		}, "waiting"},
		{"author reply excluded", func(s *feedbackRuntimeStore) {
			s.pr.Author = "author"
			s.comments[0].ThreadID = "thread"
			s.comments = append(s.comments, domain.PullRequestComment{ID: "reply", ThreadID: "thread", Author: "author", Body: "fixed"})
		}, "waiting"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := eligibleFeedbackStore(nil)
			tc.change(&st)
			task := domain.Session{SessionRecord: domain.SessionRecord{ID: "lead", Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle}}, StatusReadiness: "ready", PRs: []domain.PRFacts{{URL: "pr", ReviewComments: true}}}
			rt := SessionRuntime{Store: st, Sessions: readySessions{task: task}}
			got, err := rt.Progress(t.Context(), domain.WorkQueueItem{ID: "item", LeadSessionID: "lead"})
			if err != nil || got.State != tc.want {
				t.Fatalf("progress=%+v err=%v", got, err)
			}
			if tc.want == "manual_intervention" && !strings.HasPrefix(got.Reason, manualInterventionPrefix) {
				t.Fatal(got)
			}
		})
	}
}

func TestSavedReviewNoticeDoesNotSuppressCIOnUpgrade(t *testing.T) {
	for _, prior := range []string{"review", "CI"} {
		t.Run(prior, func(t *testing.T) {
			ctx := t.Context()
			s, st, rt, co, delivery, item := attentionDeliveryFixtureWithMode(t, domain.SessionModeChat)
			lead := rt.Sessions.(readySessions).task
			lead.PRs = []domain.PRFacts{{URL: "first", ReviewComments: true}, {URL: "second", CI: domain.CIFailing}}
			rt.Sessions = readySessions{task: lead}
			rt.Store = eligibleFeedbackStore(st)
			now := time.Now()
			conv, err := st.CreateConversation(ctx, "lead", domain.ConversationScopeSession, item.ProjectID, lead.ID, now)
			require.NoError(t, err)
			require.NoError(t, st.ClaimChatControllerGeneration(ctx, lead.ID, "generation"))
			_, err = st.AppendUserMessage(ctx, conv.ID, lead.ID, "generation", domain.ConversationMessage{ID: "prompt", Text: "work", Origin: domain.MessageOriginAutomation}, "turn", now)
			require.NoError(t, err)
			require.NoError(t, st.BindTurnToProvider(ctx, "turn", "provider", now))
			require.NoError(t, st.SettleTurn(ctx, conv.ID, "provider", domain.TurnStateCompleted, "", now))

			// The old scheduler stopped at the first PR. Both notices used the
			// same turn and PR facts to identify the finished work.
			progress, err := rt.Progress(ctx, item)
			require.NoError(t, err)
			require.Contains(t, progress.Reason, "CI is failing")
			id := "queue-attention-" + item.ID + "-" + progress.Boundary
			if prior == "review" {
				message := "[AO project work queue: review feedback — NO ACTION NEEDED]\nItem " + item.ID
				metadata := queueFollowupMetadata(item, id, "Review feedback is outstanding.")
				_, err := co.TrackQueueInput(ctx, id, item.OrchestratorID, message, metadata)
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, rt.NotifyAttention(ctx, item, progress), errRecoveryPending)
			}
			require.NoError(t, st.FinishCoordinationWork(ctx, id, "completed", "", "", now))
			sweep(t, s, 4)
			if prior == "review" {
				w := attentionReceipt(t, st)
				require.NotEqual(t, id, w.ID)
				require.Contains(t, w.PayloadJSON, "CI is failing")
				require.NoError(t, co.Process(ctx, w.ID))
				require.NoError(t, st.SettleTurn(ctx, delivery.conversation, "attention-provider-turn", domain.TurnStateCompleted, "", time.Now()))
				require.NoError(t, co.RunOnce(ctx))
				require.Equal(t, 1, delivery.calls)
				require.Equal(t, "completed", attentionWork(t, st, w.ID).Outcome)
			}
			sweep(t, New(s.d), 4)
			rows, err := st.ListOutstandingCoordinationWork(ctx, 100)
			require.NoError(t, err)
			require.Empty(t, rows)
			require.Equal(t, "completed", attentionWork(t, st, id).Outcome)
		})
	}
}
