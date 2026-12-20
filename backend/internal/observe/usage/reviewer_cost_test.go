package usage

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	usagesvc "github.com/aoagents/agent-orchestrator/backend/internal/service/usage"
)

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
