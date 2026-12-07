package review

import (
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestTaskTypeBlocksImplementationReviewAndRecovery(t *testing.T) {
	for _, typ := range []domain.TaskType{domain.TaskPlanning, domain.TaskPRReview} {
		store := &fakeStore{}
		launcher := &fakeLauncher{handle: "review-mer-1"}
		worker := liveWorker()
		worker.TaskType = typ
		eng := newEngineForTest(store, fakeSessions{rec: worker, ok: true}, prAt("sha1"), fakeProjects{}, launcher)
		if _, err := trigger(t.Context(), eng, "mer-1", "", domain.AgentConfig{}); !errors.Is(err, domain.ErrTaskTypeIneligible) {
			t.Fatalf("%s trigger: %v", typ, err)
		}
		if _, err := eng.RestoreReviewer(t.Context(), "mer-1"); err != nil {
			t.Fatal(err)
		}
		if launcher.spawned || launcher.notified || len(store.runs) != 0 {
			t.Fatalf("%s started implementation review", typ)
		}
	}
}
