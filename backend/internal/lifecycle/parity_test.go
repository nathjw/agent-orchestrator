package lifecycle

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestReactionParity(t *testing.T) {
	data, err := os.ReadFile("../workflow/testdata/reactions.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name                                                 string
		Activity                                             domain.ActivityState
		Merge                                                domain.Mergeability
		Incomplete, Parent, CIOff, Closed, Rearm, Completion bool
		Want                                                 []string
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	const batch = "5db877d8404b524dfd3b9d5594f61b017e936614ec2f4db361a90dd415b09487"
	expected := map[string]struct {
		key, sig string
		urgent   bool
	}{
		"ci":       {"ci:p", "build\x00a\x00failed\x00run\x00", false},
		"feedback": {"feedback:p:" + batch, batch, false},
		"conflict": {"merge-conflict:p", "conflicting", true},
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			rec := domain.SessionRecord{TerminateOnPRMerge: true, Activity: domain.Activity{State: tc.Activity}}
			obs := ports.PRObservation{Fetched: true, URL: "p", Closed: tc.Closed, Mergeability: tc.Merge, CI: domain.CIFailing,
				Checks:   []ports.PRCheckObservation{{Name: "build", CommitHash: "a", Status: domain.PRCheckFailed, URL: "run"}},
				Comments: []ports.PRCommentObservation{{ID: "x", Body: "fix", AutoInjectReview: true}}}
			gate := PlanObservation(rec, obs)
			facts := ReactionFacts{Observation: obs, FeedbackReady: !tc.Incomplete, InjectCI: !tc.CIOff, ConflictActionable: !tc.CIOff && !tc.Parent}
			got := PlanReactions(gate, facts)
			if gate.Rearm != tc.Rearm || gate.CheckCompletion != tc.Completion || len(got) != len(tc.Want) {
				t.Fatal(gate, got)
			}
			for i, n := range got {
				want := expected[tc.Want[i]]
				if n.Key != want.key || n.Signature != want.sig || n.Urgent != want.urgent {
					t.Fatal(n)
				}
				seen := map[string]string{want.key: want.sig}
				if r := PriorReaction(n, domain.ReviewFeedbackDeliveryState{}, seen, nil); r.Skip != "duplicate" {
					t.Fatal(r)
				}
				if n.Key == "ci:p" {
					obs.Checks[0].URL = "rerun"
					next := PlanReactions(gate, facts)[0]
					if r := PriorReaction(next, domain.ReviewFeedbackDeliveryState{}, seen, nil); r.Skip != "" {
						t.Fatal(r)
					}
				}
			}
		})
	}
}
