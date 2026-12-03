package usage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	usagesvc "github.com/aoagents/agent-orchestrator/backend/internal/service/usage"
)

func TestTerminalReviewerReportedCostReachesTaskLimit(t *testing.T) {
	st, lead := seedUsageTestSession(t, t.TempDir(), "review-cost", domain.HarnessCodex, domain.ActivityIdle, "", time.Now())
	var err error
	limit := int64(1)
	_, err = st.SetTaskCostLimit(t.Context(), lead.ID, &limit)
	mustNoError(t, err)
	review := domain.Review{ID: "terminal-review", SessionID: lead.ID, ProjectID: lead.ProjectID, Harness: domain.ReviewerGrok, InterfaceMode: domain.ReviewerInterfaceTUI, AgentSessionID: grokTestSessionID, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	mustNoError(t, st.UpsertReview(t.Context(), review))
	root := t.TempDir()
	path := filepath.Join(root, "repo", grokTestSessionID, "usage.json")
	mustNoError(t, os.MkdirAll(filepath.Dir(path), 0700))
	snapshot := fmt.Sprintf(`{"sessionId":%q,"turns":[{"turnNumber":1,"primaryModelId":"grok","inputTokens":1,"outputTokens":1,"costUsdTicks":20000000000}]}`, grokTestSessionID)
	mustNoError(t, os.WriteFile(path, []byte(snapshot), 0600))
	collector := usagesvc.NewCollector(st, usagesvc.SourceRoots{GrokSessions: root}, nil)
	mustNoError(t, collector.ReconcileSources(context.Background(), -1))
	reader := NewReviewerCosts(st, collector)
	mustNoError(t, reader.Reconcile(t.Context()))
	budgets, err := st.ReconcileTaskCostLimits(t.Context())
	mustNoError(t, err)
	if len(budgets) != 1 || budgets[0].ReportedCostUSD != 2 || !budgets[0].StopPending {
		t.Fatalf("terminal reviewer spend did not fence task: %+v", budgets)
	}
}

func TestTerminalReviewerCostsRetainRoundsReplayAndHarnessPolicy(t *testing.T) {
	st, lead := seedUsageTestSession(t, t.TempDir(), "review-rounds", domain.HarnessCodex, domain.ActivityIdle, "", time.Now())
	review := domain.Review{ID: "rounds", SessionID: lead.ID, ProjectID: lead.ProjectID, Harness: domain.ReviewerGrok, InterfaceMode: domain.ReviewerInterfaceTUI, AgentSessionID: "round-one", CreatedAt: time.Now(), UpdatedAt: time.Now()}
	mustNoError(t, st.UpsertReview(t.Context(), review))
	root := t.TempDir()
	write := func(native, cost string) {
		t.Helper()
		path := filepath.Join(root, "repo", native, "usage.json")
		mustNoError(t, os.MkdirAll(filepath.Dir(path), 0700))
		mustNoError(t, os.WriteFile(path, []byte(fmt.Sprintf(`{"sessionId":%q,"turns":[{"turnNumber":1,"primaryModelId":"grok","inputTokens":1,"outputTokens":1%s}]}`, native, cost)), 0600))
	}
	write("round-one", `,"costUsdTicks":20000000000`)
	collector := usagesvc.NewCollector(st, usagesvc.SourceRoots{GrokSessions: root}, nil)
	reader := NewReviewerCosts(st, collector)
	mustNoError(t, reader.Reconcile(t.Context()))
	_, err := st.UpdateReviewAgentSessionID(t.Context(), review.ID, "round-two")
	mustNoError(t, err)
	write("round-two", `,"costUsdTicks":30000000000`)
	_, err = st.UpdateReviewAgentSessionID(t.Context(), review.ID, "tokens-only")
	mustNoError(t, err)
	write("tokens-only", "")
	// Restart with no in-memory cursor: the persisted native owners retain all rounds.
	reader = NewReviewerCosts(st, collector)
	for range 2 {
		mustNoError(t, reader.Reconcile(t.Context()))
	}
	budget, err := st.TaskCostLimit(t.Context(), lead.ID)
	mustNoError(t, err)
	if budget.ReportedCostUSD != 5 {
		t.Fatalf("round replay total=%v", budget.ReportedCostUSD)
	}
	write("round-one", `,"costUsdTicks":40000000000`)
	mustNoError(t, reader.Reconcile(t.Context()))
	conversation, err := st.CreateReviewConversation(t.Context(), "review-chat", review.ID, lead.ProjectID, lead.ID, time.Now())
	mustNoError(t, err)
	cost := 4.0
	mustNoError(t, st.RecordConversationUsageSample(t.Context(), domain.ConversationUsageSample{ID: "same-native", ConversationID: conversation.ID, Owner: domain.ReviewConversationOwner(review.ID), BranchID: "round-one", Harness: domain.HarnessGrok, ControllerGeneration: "generation", SampledAt: time.Now(), CostReported: true, Usage: domain.ConversationUsage{Cost: &cost, Currency: "USD"}}))
	budget, err = st.TaskCostLimit(t.Context(), lead.ID)
	mustNoError(t, err)
	if budget.ReportedCostUSD != 7 {
		t.Fatalf("late price/native dedup=%v", budget.ReportedCostUSD)
	}
	mustNoError(t, st.SetHarnessCostSetting(t.Context(), domain.HarnessGrok, false))
	budget, err = st.TaskCostLimit(t.Context(), lead.ID)
	mustNoError(t, err)
	if budget.ReportedCostUSD != 0 {
		t.Fatal("excluded reviewer still counted")
	}
	mustNoError(t, st.SetHarnessCostSetting(t.Context(), domain.HarnessGrok, true))
	limit := int64(7)
	budget, err = st.SetTaskCostLimit(t.Context(), lead.ID, &limit)
	mustNoError(t, err)
	if !budget.Reached || !budget.StopPending {
		t.Fatalf("retained rounds did not reach limit: %+v", budget)
	}
}

func TestOpenCodeTerminalReviewerIncludesNativeChildrenOnce(t *testing.T) {
	st, lead := seedUsageTestSession(t, t.TempDir(), "opencode-review", domain.HarnessCodex, domain.ActivityIdle, "", time.Now())
	review := domain.Review{ID: "opencode-review", SessionID: lead.ID, ProjectID: lead.ProjectID, Harness: domain.ReviewerOpenCode, InterfaceMode: domain.ReviewerInterfaceTUI, AgentSessionID: openCodeTestRoot, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	mustNoError(t, st.UpsertReview(t.Context(), review))
	path, db := openCodeFixtureDB(t, "opencode.db")
	insertOpenCodeStep(t, db, openCodeTestRoot, "lead", "openai", "gpt", openCodeTestTime, 1, 1, 0, 0, 0, 1)
	insertOpenCodeStep(t, db, openCodeTestChild, "child", "openai", "gpt", openCodeTestTime+1, 1, 1, 0, 0, 0, 2)
	insertOpenCodeStep(t, db, openCodeTestOther, "foreign", "openai", "gpt", openCodeTestTime+2, 1, 1, 0, 0, 0, 100)
	reader := NewReviewerCosts(st, usagesvc.NewCollector(st, usagesvc.SourceRoots{OpenCodeData: filepath.Dir(path)}, nil))
	for range 2 {
		mustNoError(t, reader.Reconcile(t.Context()))
	}
	limit := int64(3)
	budget, err := st.SetTaskCostLimit(t.Context(), lead.ID, &limit)
	mustNoError(t, err)
	if budget.ReportedCostUSD != 3 || !budget.Reached {
		t.Fatalf("opencode review cost: %+v", budget)
	}
}
