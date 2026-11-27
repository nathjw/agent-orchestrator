package sessioninsights

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// ReviewContext inspects only the named reviewer's retained conversation.
func (s *Service) ReviewContext(ctx context.Context, id string) (ContextView, error) {
	return s.context(ctx, domain.ReviewConversationOwner(id))
}

// ReviewTimeline pages reviewer events without starting or resuming a controller.
func (s *Service) ReviewTimeline(ctx context.Context, id string, before int64) (TimelineView, error) {
	return s.timeline(ctx, domain.ReviewConversationOwner(id), before)
}

type reviewerNativeReader interface {
	NativeReviewContext(context.Context, string) (domain.NativeContextSnapshot, error)
	NativeReviewTimeline(context.Context, string) (domain.NativeTimelineSnapshot, error)
}

type reviewerNativeAdapter struct{ reviewerNativeReader }

func (r reviewerNativeAdapter) NativeContext(ctx context.Context, id domain.SessionID) (domain.NativeContextSnapshot, error) {
	return r.NativeReviewContext(ctx, string(id))
}
func (r reviewerNativeAdapter) NativeTimeline(ctx context.Context, id domain.SessionID) (domain.NativeTimelineSnapshot, error) {
	return r.NativeReviewTimeline(ctx, string(id))
}

func (s *Service) nativeForOwner(owner domain.ConversationOwner) NativeReader {
	if owner.Kind == domain.ConversationOwnerReview {
		if reader, ok := s.native.(reviewerNativeReader); ok {
			return reviewerNativeAdapter{reader}
		}
		return nil
	}
	return s.native
}
