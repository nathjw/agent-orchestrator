package testenv

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// SetPRReviewWorkflow restores the source default after a non-parallel test.
func SetPRReviewWorkflow(t testing.TB, enabled bool) {
	t.Helper()
	previous := domain.PRReviewWorkflowEnabled
	domain.PRReviewWorkflowEnabled = enabled
	t.Cleanup(func() { domain.PRReviewWorkflowEnabled = previous })
}
