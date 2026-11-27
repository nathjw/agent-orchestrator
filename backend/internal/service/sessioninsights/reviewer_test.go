package sessioninsights

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
)

type reviewerInspectionStore struct {
	*insightStore
	review domain.Review
	owners []domain.ConversationOwner
}

func (s *reviewerInspectionStore) GetSession(context.Context, domain.SessionID) (domain.SessionRecord, bool, error) {
	panic("review inspection must not read the lead conversation")
}
func (s *reviewerInspectionStore) GetReviewByID(_ context.Context, id string) (domain.Review, bool, error) {
	return s.review, s.review.ID == id, nil
}
func (s *reviewerInspectionStore) ConversationForReview(_ context.Context, id string) (domain.ConversationRecord, error) {
	if id != s.review.ID {
		panic("wrong reviewer")
	}
	if s.rows.Conversation.ID == "" {
		return domain.ConversationRecord{}, domain.ErrNoConversation
	}
	return s.rows.Conversation, nil
}
func (s *reviewerInspectionStore) ConversationUsageSamples(_ context.Context, _ string, owner domain.ConversationOwner, _ int64) ([]domain.ConversationUsageSample, error) {
	s.owners = append(s.owners, owner)
	return s.samples, nil
}
func (s *reviewerInspectionStore) LatestContextDetails(_ context.Context, _ string, owner domain.ConversationOwner) (domain.ConversationUsageSample, bool, error) {
	s.owners = append(s.owners, owner)
	return domain.ConversationUsageSample{ContextDetails: json.RawMessage(`{"categories":[]}`)}, true, nil
}

type reviewerInspectionReader struct {
	owner    domain.ConversationOwner
	reviewID string
	err      error
}

func (r *reviewerInspectionReader) NativeContext(context.Context, domain.SessionID) (domain.NativeContextSnapshot, error) {
	panic("must not inspect session native context")
}
func (r *reviewerInspectionReader) NativeTimeline(context.Context, domain.SessionID) (domain.NativeTimelineSnapshot, error) {
	panic("must not inspect session native timeline")
}
func (r *reviewerInspectionReader) NativeReviewContext(_ context.Context, id string) (domain.NativeContextSnapshot, error) {
	r.reviewID = id
	return domain.NativeContextSnapshot{Source: "native-review", Sources: []domain.ContextSource{{ID: "native", Text: "Reviewer system instructions"}}}, r.err
}
func (r *reviewerInspectionReader) NativeReviewTimeline(_ context.Context, id string) (domain.NativeTimelineSnapshot, error) {
	r.reviewID = id
	return domain.NativeTimelineSnapshot{BindingID: "review-native", Items: []domain.InspectionTimelineItem{{ID: "native", Title: "Reviewer native turn"}}}, r.err
}
func (r *reviewerInspectionReader) InspectLiveContext(_ context.Context, owner domain.ConversationOwner) (ports.ChatUsage, bool) {
	r.owner = owner
	return ports.ChatUsage{ContextUsed: 42, ContextWindow: 100}, true
}

func TestReviewerInspectionUsesReviewOwnerAndNativeBinding(t *testing.T) {
	for _, id := range []string{"primary", "support-a"} {
		t.Run(id, func(t *testing.T) {
			st := &reviewerInspectionStore{insightStore: &insightStore{rows: chatsvc.ConversationRows{Conversation: domain.ConversationRecord{ID: "review-conversation"}, ActiveBranch: domain.ConversationBranch{ProviderConversationID: "review-native"}, Messages: []domain.ConversationMessage{{ID: "review-message", Role: domain.MessageRoleUser, Text: "Review this change"}}, OldestSequence: 12, HasMoreBefore: true}}, review: domain.Review{ID: id, SessionID: "lead"}}
			reader := &reviewerInspectionReader{}
			svc := New(st, reader, reader)
			out, err := svc.ReviewContext(t.Context(), id)
			if err != nil || !out.Live || out.Usage.ContextUsed != 42 || out.Text.Source != "native-review" || reader.owner != domain.ReviewConversationOwner(id) || reader.reviewID != id {
				t.Fatalf("review context: %+v, %v, %+v", out, err, reader)
			}
			timeline, err := svc.ReviewTimeline(t.Context(), id, 27)
			if err != nil || !timeline.HasMore || timeline.OldestSequence != 12 || st.before != 27 || reader.reviewID != id {
				t.Fatalf("review timeline: %+v, %v", timeline, err)
			}
			if len(st.owners) != 2 {
				t.Fatalf("owner reads: %+v", st.owners)
			}
			for _, owner := range st.owners {
				if owner != domain.ReviewConversationOwner(id) {
					t.Fatal("wrong durable owner", owner)
				}
			}
			reader.err = errors.New("native unavailable")
			out, err = svc.ReviewContext(t.Context(), id)
			if err != nil || out.Text.Source != "recorded-conversation" || len(out.Text.Sources) != 1 || out.Text.Sources[0].Text != "Review this change" {
				t.Fatalf("recorded reviewer fallback: %+v %v", out, err)
			}
			if _, err = svc.ReviewContext(t.Context(), "missing"); err == nil {
				t.Fatal("missing reviewer must fail")
			}
			if _, err = svc.ReviewTimeline(t.Context(), "missing", 0); err == nil {
				t.Fatal("missing reviewer must fail")
			}
		})
	}
}

func TestReviewerWithoutConversationCanInspectNativeHistory(t *testing.T) {
	st := &reviewerInspectionStore{insightStore: &insightStore{}, review: domain.Review{ID: "terminal", SessionID: "lead"}}
	reader := &reviewerInspectionReader{}
	out, err := New(st, reader, nil).ReviewTimeline(t.Context(), "terminal", 0)
	if err != nil || len(out.Items) != 1 || out.Items[0].Title != "Reviewer native turn" {
		t.Fatalf("native review history: %+v %v", out, err)
	}
}

func TestArchivedReviewerRetainsRecordedInspection(t *testing.T) {
	st := &reviewerInspectionStore{
		insightStore: &insightStore{rows: chatsvc.ConversationRows{
			Conversation: domain.ConversationRecord{ID: "archived-conversation"},
			Messages:     []domain.ConversationMessage{{ID: "saved-message", Role: domain.MessageRoleAssistant, Text: "Retained review findings"}},
		}},
		review: domain.Review{ID: "archived-review", SessionID: "lead", IsArchived: true},
	}
	// No live controller or native runtime is needed to read retained AO history.
	svc := New(st, nil, nil)
	contextView, err := svc.ReviewContext(t.Context(), "archived-review")
	if err != nil || contextView.Live || len(contextView.Text.Sources) != 1 || contextView.Text.Sources[0].Text != "Retained review findings" {
		t.Fatalf("archived context: %+v %v", contextView, err)
	}
	timeline, err := svc.ReviewTimeline(t.Context(), "archived-review", 0)
	if err != nil || len(timeline.Items) != 1 || timeline.Items[0].Text != "Retained review findings" {
		t.Fatalf("archived timeline: %+v %v", timeline, err)
	}
	for _, owner := range st.owners {
		if owner != domain.ReviewConversationOwner("archived-review") {
			t.Fatal("archived history changed owner", owner)
		}
	}
}
