package ports

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// ReviewTargetStore deliberately exposes no implementation ownership mutation.
type ReviewTargetStore interface {
	RecordReviewPublication(context.Context, string, string, string) error
	GetReviewTarget(context.Context, domain.SessionID) (domain.ReviewTarget, bool, error)
	SaveReviewRequest(context.Context, domain.ReviewTarget, string, bool) (domain.ReviewRequest, error)
	GetReviewRequestByKey(context.Context, domain.SessionID, string) (domain.ReviewRequest, bool, error)
	GetReviewRequest(context.Context, string) (domain.ReviewRequest, bool, error)
	ListPendingReviewRequests(context.Context) ([]domain.ReviewRequest, error)
	FailReviewRequest(context.Context, string, string, string) error
}
