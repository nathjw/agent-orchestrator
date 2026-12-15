package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestReviewRetirementJournalFencesNewOwnershipAndWork(t *testing.T) {
	for _, action := range []string{"new generation", "new pass", "new turn", "archive"} {
		t.Run(action, func(t *testing.T) {
			s := newTestStore(t)
			seedProject(t, s, "retirement")
			session, err := s.CreateSession(t.Context(), sampleRecord("retirement"))
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC().Truncate(time.Second)
			review := domain.Review{ID: "retirement", SessionID: session.ID, ProjectID: session.ProjectID,
				Harness: domain.ReviewerCodex, InterfaceMode: domain.ReviewerInterfaceChat, CreatedAt: now, UpdatedAt: now}
			if err := s.UpsertReview(t.Context(), review); err != nil {
				t.Fatal(err)
			}
			conversation, err := s.CreateReviewConversation(t.Context(), "retirement-conversation", review.ID, session.ProjectID, session.ID, now)
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := s.ClaimReviewChatController(t.Context(), review.ID, "native", "old-generation", now); err != nil || !ok {
				t.Fatalf("claim: %v %v", ok, err)
			}
			if ok, err := s.AdmitReviewChatRetirement(t.Context(), review.ID, "stale-generation", "host", now); err != nil || ok {
				t.Fatalf("admitted stale owner: %v %v", ok, err)
			}
			if ok, err := s.AdmitReviewChatRetirement(t.Context(), review.ID, "old-generation", "host", now); err != nil || !ok {
				t.Fatalf("admit: %v %v", ok, err)
			}
			op, found, err := s.GetReviewChatRetirement(t.Context(), review.ID)
			if err != nil || !found {
				t.Fatalf("read intent: %v %v", found, err)
			}
			if ok, err := s.ClaimReviewChatRetirement(t.Context(), op, now, now.Add(time.Minute)); err != nil || !ok {
				t.Fatalf("lease: %v %v", ok, err)
			}
			if ok, err := s.ClaimReviewChatRetirement(t.Context(), op, now, now.Add(time.Minute)); err != nil || ok {
				t.Fatalf("duplicate attempt: %v %v", ok, err)
			}
			op.Attempts++
			owner, _, err := s.GetReviewByID(t.Context(), review.ID)
			if err != nil {
				t.Fatal(err)
			}
			switch action {
			case "new generation":
				if ok, err := s.ClaimReviewChatController(t.Context(), review.ID, "new-native", "new-generation", now); err != nil || !ok {
					t.Fatalf("new claim: %v %v", ok, err)
				}
			case "new pass":
				if err := s.InsertReviewRun(t.Context(), domain.ReviewRun{ID: "new-pass", ReviewID: review.ID, SessionID: session.ID,
					Harness: review.Harness, PRURL: "https://github.com/o/r/pull/1", TargetSHA: "sha1", Status: domain.ReviewRunRunning, CreatedAt: now}); err != nil {
					t.Fatal(err)
				}
			case "new turn":
				if ok, err := s.AppendReviewUserMessage(t.Context(), conversation.ID, session.ID, review.ID, "old-generation",
					domain.ConversationMessage{ID: "new-message", Text: "new work", Origin: domain.MessageOriginHuman}, "new-turn", now); err != nil || !ok {
					t.Fatalf("new turn: %v %v", ok, err)
				}
			case "archive":
				review.IsArchived = true
				if err := s.UpsertReview(t.Context(), review); err != nil {
					t.Fatal(err)
				}
			}
			if _, found, err := s.GetReviewChatRetirement(t.Context(), review.ID); err != nil || found {
				t.Fatalf("stale intent survived: %v %v", found, err)
			}
			if ok, err := s.FinishReviewChatRetirement(t.Context(), op, "failed", "stale failure", now); err != nil || ok {
				t.Fatalf("stale result applied: %v %v", ok, err)
			}
			saved, _, err := s.GetReviewByID(t.Context(), review.ID)
			if err != nil || saved.ControllerError == "stale failure" {
				t.Fatalf("stale result changed the review: %+v %v", saved, err)
			}
			if err := s.SettleReviewerStop(t.Context(), session.ID, domain.ReviewerStop{Reviews: []domain.Review{owner}, IdleOnly: true}, now); !errors.Is(err, domain.ErrTaskChanged) {
				t.Fatalf("stale settlement cleared new ownership/work: %v", err)
			}
			if action == "new generation" {
				if current, _, err := s.GetReviewByID(t.Context(), review.ID); err != nil || current.ControllerGeneration != "new-generation" {
					t.Fatalf("replacement epoch was lost: %+v %v", current, err)
				}
			}
			generation := "old-generation"
			if action == "new generation" {
				generation = "new-generation"
			}
			ok, err := s.AdmitReviewChatRetirement(t.Context(), review.ID, generation, "new-host", now)
			if err != nil || ok != (action == "new generation") {
				t.Fatalf("retirement ignored current work/archive: %v %v", ok, err)
			}
		})
	}
}
