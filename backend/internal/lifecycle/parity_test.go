package lifecycle

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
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
	const id = "ao.implementation@1"
	registry := workflow.SimulationRegistry()
	plan, err := workflow.Compile(id, map[string]string{id: workflow.Implementation}, registry)
	if err != nil {
		t.Fatal(err)
	}
	state, err := workflow.Start(plan, "parity", workflow.Record{"prompt": "", "files": []any{}}, workflow.Record{"assign": false}, 0)
	if err != nil {
		t.Fatal(err)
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
			// Drive the same occurrences through the embedded workflow. Only one
			// lead input may be outstanding even with all three facts in one read.
			subjects := []workflow.Subject{workflow.HeadSubject(nil, "p", "a"), workflow.Revision(nil, "conflict/p", "conflict")}
			in := workflow.RecordedInput{Sequence: 1, Subjects: subjects}
			names := map[string]string{"ci": "ao.ciFailure", "feedback": "ao.feedbackReady", "conflict": "ao.stackConflict"}
			actions := map[string]string{"ci": "ao.sendCI", "feedback": "ao.sendFeedback", "conflict": "ao.sendConflict"}
			for i, n := range got {
				name := names[tc.Want[i]]
				f := reactionFact(subjects[0], subjects[1], n)
				if f.Name != name || f.Occurrence != workflow.Identity(expected[tc.Want[i]].key, expected[tc.Want[i]].sig) {
					t.Fatal(f)
				}
				in.Facts = append(in.Facts, f)
			}
			d := workflow.Decide(plan, state, in)
			for _, want := range tc.Want {
				if len(d.Effects) != 1 || d.Effects[0].Name != actions[want] {
					t.Fatal(d)
				}
				in.Sequence++
				in.Responses = []workflow.Response{{Key: d.Effects[0].Key, Result: workflow.Ref{Kind: "Receipt", ID: want}}}
				d = workflow.Decide(plan, d.State, in)
			}
			if len(d.Effects) != 0 {
				t.Fatal(d)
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

func TestImplementationMixedSCM(t *testing.T) {
	st := &feedbackStore{fakeStore: newFakeStore(), runs: []domain.ReviewRun{{PRURL: "url", ID: "panel", Status: domain.ReviewRunRunning}}}
	rec := working("lead")
	rec.Mode = domain.SessionModeChat
	st.sessions[rec.ID] = rec
	st.prs[rec.ID] = []domain.PullRequest{{URL: "url", SessionID: rec.ID, HeadSHA: "A", CI: domain.CIFailing, Mergeability: domain.MergeConflicting, Review: domain.ReviewNone}}
	st.comments["url"] = []domain.PullRequestComment{{ID: "one", Body: "fix", AutoInjectReview: true}}
	msg := &feedbackRecorder{}
	m := New(st, msg)
	o := ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{URL: "url", HeadSHA: "A"}, Mergeability: ports.SCMMergeabilityObservation{State: string(domain.MergeConflicting)}, CI: ports.SCMCIObservation{Summary: string(domain.CIFailing), FailedChecks: []ports.SCMCheckObservation{{Name: "check", URL: "run-1"}}}}
	prev := map[string]workflow.Subject{}
	collect := func() []workflow.Fact {
		subs, facts, err := m.SCMFacts(t.Context(), rec.ID, o, prev)
		if err != nil && !errors.Is(err, domain.ErrReviewFeedbackPanelPending) {
			t.Fatal(err)
		}
		for _, s := range subs {
			prev[s.Scope] = s
		}
		return facts
	}
	checkReceipt := func(action string, f workflow.Fact) {
		t.Helper()
		e := workflow.Effect{Name: action, Subjects: f.Subjects, Occurrence: f.Key()}
		if !m.ReactionCommandAccepted(t.Context(), rec.ID, e) {
			t.Fatal("missing receipt", action)
		}
		e.Occurrence = "other"
		if m.ReactionCommandAccepted(t.Context(), rec.ID, e) {
			t.Fatal("accepted unrelated command", action)
		}
	}
	first := collect()
	if len(msg.msgs) != 0 || len(first) != 2 || first[0].Name != "ao.ciFailure" || first[1].Name != "ao.stackConflict" {
		t.Fatal(first)
	}
	if err := m.SendReaction(t.Context(), rec.ID, o, first[0]); err != nil || len(msg.msgs) != 1 {
		t.Fatal(err, msg.msgs)
	}
	o.CI.FailedChecks[0].URL = "run-2"
	checkReceipt("ao.sendCI", first[0])
	if collect()[0].Key() == first[0].Key() {
		t.Fatal("lost rerun")
	}
	for range 2 {
		if err := m.SendReaction(t.Context(), rec.ID, o, first[1]); err != nil {
			t.Fatal(err)
		}
	}
	if len(msg.msgs) != 2 {
		t.Fatal(msg.msgs)
	}
	checkReceipt("ao.sendConflict", first[1])
	o.Mergeability.State = string(domain.MergeUnknown)
	collect()
	o.Mergeability.State = string(domain.MergeConflicting)
	if len(collect()) != 1 || !m.ReactionAccepted(t.Context(), rec.ID, first[1]) {
		t.Fatal("unknown rearmed")
	}
	o.Mergeability.State = string(domain.MergeMergeable)
	collect()
	o.Mergeability.State = string(domain.MergeConflicting)
	if collect()[1].Key() == first[1].Key() {
		t.Fatal("clear did not rearm")
	}
	if err := m.SendReaction(t.Context(), rec.ID, o, collect()[1]); err != nil || len(msg.msgs) != 3 {
		t.Fatal(err, msg.msgs)
	}
	st.runs = nil
	next := collect()
	if len(next) != 2 || next[1].Name != "ao.feedbackReady" {
		t.Fatal(next)
	}
	for range 2 {
		if err := m.SendReaction(t.Context(), rec.ID, o, next[1]); err != nil {
			t.Fatal(err)
		}
	}
	checkReceipt("ao.sendFeedback", next[1])
	if len(msg.keys) != 1 || len(msg.msgs) != 4 || !m.ReactionAccepted(t.Context(), rec.ID, next[1]) || len(collect()) != 1 {
		t.Fatal("double feedback", msg.msgs)
	}
}
