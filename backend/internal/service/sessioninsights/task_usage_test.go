package sessioninsights

import (
	"context"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
)

type taskStore struct {
	*insightStore
	records []domain.SessionRecord
	costs   []domain.InspectionOwnerCost
	reviews map[domain.SessionID][]domain.Review
}

func (f *taskStore) ListSessions(context.Context, domain.ProjectID) ([]domain.SessionRecord, error) {
	return f.records, nil
}
func (f *taskStore) ListAllSessions(context.Context) ([]domain.SessionRecord, error) {
	return f.records, nil
}
func (f *taskStore) ListReviewsBySession(_ context.Context, id domain.SessionID) ([]domain.Review, error) {
	return f.reviews[id], nil
}
func (f *taskStore) ConversationForReview(context.Context, string) (domain.ConversationRecord, error) {
	return domain.ConversationRecord{Usage: &domain.ConversationUsage{TotalTokens: 30}}, nil
}
func (f *taskStore) InspectionOwnerCosts(context.Context) ([]domain.InspectionOwnerCost, error) {
	return f.costs, nil
}

type usageRows []domain.CompactSessionUsage

func (f usageRows) ListCompact(context.Context, domain.ProjectID) ([]domain.CompactSessionUsage, error) {
	return f, nil
}
func TestTaskUsageIncludesArchivedTabsAndReviewersWithoutCountingNativeChildrenTwice(t *testing.T) {
	lead, child := int64(100), int64(200)
	st := &taskStore{insightStore: &insightStore{}, records: []domain.SessionRecord{{ID: "lead", Kind: domain.KindWorker}, {ID: "child", Kind: domain.KindTaskAgent, TaskParentID: "lead", TaskAgentArchived: true, IsTerminated: true}, {ID: "orchestrator", Kind: domain.KindOrchestrator}}, reviews: map[domain.SessionID][]domain.Review{"lead": {{ID: "review", SessionID: "lead"}}}, costs: []domain.InspectionOwnerCost{{Owner: domain.SessionConversationOwner("lead"), Amount: 1}, {Owner: domain.SessionConversationOwner("child"), Amount: 2}, {Owner: domain.ReviewConversationOwner("review"), Amount: .5}}}
	out, err := New(st, nil, nil).WithUsage(usageRows{{SessionID: "lead", ProcessedTokens: &lead}, {SessionID: "child", ProcessedTokens: &child}}).TaskUsage(t.Context(), "project")
	if err != nil || len(out) != 1 || out[0].Agents != 3 || out[0].Tokens == nil || *out[0].Tokens != 330 || out[0].Cost == nil || *out[0].Cost != 3.5 || !out[0].CostIncomplete || !out[0].Incomplete {
		t.Fatalf("task aggregate: %+v %v", out, err)
	}
}
func TestTaskUsageUnknownIsNotZero(t *testing.T) {
	st := &taskStore{insightStore: &insightStore{}, records: []domain.SessionRecord{{ID: "lead", Kind: domain.KindWorker}}}
	out, err := New(st, nil, nil).WithUsage(usageRows{}).TaskUsage(t.Context(), "")
	if err != nil || len(out) != 1 || out[0].Tokens != nil || out[0].Cost != nil || !out[0].Incomplete {
		t.Fatalf("unknown: %+v %v", out, err)
	}
}

type pricingReader struct{ calls int }

func (f *pricingReader) NativeContext(context.Context, domain.SessionID) (domain.NativeContextSnapshot, error) {
	return domain.NativeContextSnapshot{}, nil
}
func (f *pricingReader) SessionCost(context.Context, domain.SessionID) (domain.SessionCost, error) {
	f.calls++
	amount, subscription := 1.25, 3.0
	return domain.SessionCost{Supported: true, Amount: &amount, SubscriptionAmount: &subscription, Currency: "USD", Source: "status-line"}, nil
}
func TestTaskUsageReusesCachedHostPricingForArchivedClaudeWithoutBillingSubscriptionValue(t *testing.T) {
	reader := &pricingReader{}
	st := &taskStore{insightStore: &insightStore{}, records: []domain.SessionRecord{{ID: "lead", Kind: domain.KindWorker, Harness: domain.HarnessClaudeCode, IsTerminated: true}}, costs: []domain.InspectionOwnerCost{{Owner: domain.SessionConversationOwner("lead"), Amount: 99}}}
	svc := New(st, reader, nil).WithUsage(usageRows{})
	for range 2 {
		out, err := svc.TaskUsage(t.Context(), "")
		if err != nil || len(out) != 1 || out[0].Cost == nil || *out[0].Cost != 1.25 || out[0].SubscriptionValue == nil || *out[0].SubscriptionValue != 3 {
			t.Fatalf("host pricing: %+v %v", out, err)
		}
	}
	if reader.calls != 1 {
		t.Fatal("pricing cache missed", reader.calls)
	}
}

func TestTaskCostRetainsOlderNativeConversationsAndRefreshesAfterBindingChange(t *testing.T) {
	reader := &pricingReader{}
	st := &taskStore{insightStore: &insightStore{}, records: []domain.SessionRecord{{ID: "lead", Kind: domain.KindWorker, Harness: domain.HarnessClaudeCode, Mode: domain.SessionModeChat, Metadata: domain.SessionMetadata{ProviderConversationID: "current"}}}, costs: []domain.InspectionOwnerCost{{Owner: domain.SessionConversationOwner("lead"), NativeID: "current", Amount: 99}, {Owner: domain.SessionConversationOwner("lead"), NativeID: "older", Amount: 2}}}
	svc := New(st, reader, nil).WithUsage(usageRows{})
	out, err := svc.TaskUsage(t.Context(), "")
	if err != nil || len(out) != 1 || out[0].Cost == nil || *out[0].Cost != 3.25 {
		t.Fatalf("lost historic native cost: %+v %v", out, err)
	}
	st.records[0].Metadata.ProviderConversationID = "replacement"
	if _, err = svc.TaskUsage(t.Context(), ""); err != nil || reader.calls != 2 {
		t.Fatal("reused a replaced native binding", reader.calls, err)
	}
}

func TestTaskTokensUseOnePartialChatSnapshotOnlyWhenNativeUsageIsMissing(t *testing.T) {
	st := &taskStore{insightStore: &insightStore{rows: chatsvc.ConversationRows{Conversation: domain.ConversationRecord{Usage: &domain.ConversationUsage{TotalTokens: 44}}}}, records: []domain.SessionRecord{{ID: "lead", Kind: domain.KindWorker}}}
	out, err := New(st, nil, nil).WithUsage(usageRows{}).TaskUsage(t.Context(), "")
	if err != nil || len(out) != 1 || out[0].Tokens == nil || *out[0].Tokens != 44 || !out[0].Incomplete {
		t.Fatal("missing partial Chat counter", out, err)
	}
	normalized := int64(200)
	out, err = New(st, nil, nil).WithUsage(usageRows{{SessionID: "lead", ProcessedTokens: &normalized}}).TaskUsage(t.Context(), "")
	if err != nil || *out[0].Tokens != 200 || out[0].Incomplete {
		t.Fatal("double-counted native and Chat counters", out, err)
	}
}

type nativeFallbackPricing struct{ pricingReader }

func (f *nativeFallbackPricing) SessionCost(ctx context.Context, id domain.SessionID) (domain.SessionCost, error) {
	value, err := f.pricingReader.SessionCost(ctx, id)
	value.Source = "claude"
	value.SubscriptionAmount = nil
	return value, err
}
func TestFreshStreamedNativeCostOutranksCachedGenericFallback(t *testing.T) {
	reader := &nativeFallbackPricing{}
	st := &taskStore{insightStore: &insightStore{}, records: []domain.SessionRecord{{ID: "lead", Kind: domain.KindWorker, Harness: domain.HarnessClaudeCode}}, costs: []domain.InspectionOwnerCost{{Owner: domain.SessionConversationOwner("lead"), Amount: 1.25}}}
	svc := New(st, reader, nil).WithUsage(usageRows{})
	if _, err := svc.TaskUsage(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	st.costs[0].Amount = 1.5
	out, err := svc.TaskUsage(t.Context(), "")
	if err != nil || out[0].Cost == nil || *out[0].Cost != 1.5 || reader.calls != 1 {
		t.Fatal("cached generic estimate hid fresh native cost", out, reader.calls, err)
	}
}
