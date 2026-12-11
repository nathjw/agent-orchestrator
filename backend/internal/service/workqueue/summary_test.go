package workqueue

import (
	"reflect"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestQueueSummaryUsesSavedReviewers(t *testing.T) {
	s, _, _ := fixture(t)
	settings := settingsFixture()
	settings.AutoReview = true
	settings.Reviewer = domain.ReviewerConfig{Harness: domain.ReviewerClaudeCode, AgentConfig: domain.AgentConfig{Model: "opus", Effort: "high"}}
	settings.AdditionalReviewers = []domain.ReviewerConfig{{Harness: domain.ReviewerCodex, AgentConfig: domain.AgentConfig{Model: "gpt-review", Effort: "max"}}}
	item, err := s.Create(t.Context(), "p", ItemInput{Title: "Test work", ClientRequestID: "reviewers", Prompt: "Review saved settings", LaneID: view(t, s).Lanes[0].ID, Settings: &settings})
	if err != nil {
		t.Fatal(err)
	}
	// The view's project defaults differ from this item's saved reviewer choices.
	got := view(t, s).Items[0]
	if got.ID != item.ID || !reflect.DeepEqual(got.Reviewer, settings.Reviewer) || !reflect.DeepEqual(got.AdditionalReviewers, settings.AdditionalReviewers) || got.Lead.AgentConfig.Effort != settings.Lead.AgentConfig.Effort {
		t.Fatalf("summary lost saved agent settings: %+v", got)
	}
}

func TestQueueSummaryPreservesCostLimit(t *testing.T) {
	for _, limit := range []*int64{nil, new(int64), new(int64(50))} {
		got := summary(domain.WorkQueueItem{Settings: domain.WorkQueueSettings{MaxCostUSD: limit}})
		if !reflect.DeepEqual(got.MaxCostUSD, limit) {
			t.Fatalf("limit = %v, want %v", got.MaxCostUSD, limit)
		}
	}
}
