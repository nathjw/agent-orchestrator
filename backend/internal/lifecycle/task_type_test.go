package lifecycle

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestTaskTypeSuppressesPRFixingWithStaleSwitches(t *testing.T) {
	for _, typ := range []domain.TaskType{domain.TaskPlanning, domain.TaskPRReview} {
		st := newFakeStore()
		rec := working("mer-1")
		rec.TaskType = typ
		rec.AutoInjectCI, rec.AutoInjectReview, rec.AutoReviewEnabled = true, true, true
		st.sessions[rec.ID] = rec
		st.comments["pr1"] = []domain.PullRequestComment{{ID: "c", Body: "fix me", AutoInjectReview: true}}
		st.prs[rec.ID] = []domain.PullRequest{{URL: "pr1", AutoInjectCI: true}}
		msg := &feedbackRecorder{}
		for _, head := range []string{"old", "new"} {
			st.prs[rec.ID][0].HeadSHA = head
			err := New(st, msg).ApplySCMObservation(t.Context(), rec.ID, ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{URL: "pr1", HeadSHA: head}, CI: ports.SCMCIObservation{Summary: string(domain.CIFailing)}, Mergeability: ports.SCMMergeabilityObservation{State: string(domain.MergeConflicting)}})
			if err != nil {
				t.Fatal(err)
			}
		}
		if len(msg.keys) != 0 {
			t.Fatalf("%s received automatic fixes: %v", typ, msg.keys)
		}
	}
}
