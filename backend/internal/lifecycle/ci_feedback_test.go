package lifecycle

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func TestCIFailureUpdates(t *testing.T) {
	m, st, msg := newManager()
	rec := working("lead")
	st.sessions[rec.ID] = rec
	st.prs[rec.ID] = []domain.PullRequest{{URL: "url", SessionID: rec.ID, HeadSHA: "A", CI: domain.CIFailing, Mergeability: domain.MergeUnknown, Review: domain.ReviewNone}}
	o := ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{URL: "url", HeadSHA: "A"}, CI: ports.SCMCIObservation{Summary: string(domain.CIFailing)}}
	prev := map[string]workflow.Subject{}
	observe := func(want string, checks ...ports.SCMCheckObservation) {
		t.Helper()
		o.CI.FailedChecks = checks
		subjects, facts, err := m.SCMFacts(t.Context(), rec.ID, o, prev)
		if err != nil {
			t.Fatal(err)
		}
		for _, sub := range subjects {
			prev[sub.Scope] = sub
		}
		if want == "" {
			if len(facts) != 0 {
				t.Fatalf("duplicate CI fact for %+v", checks)
			}
			return
		}
		if len(facts) != 1 || facts[0].Name != "ao.ciFailure" {
			t.Fatalf("want %q, got %v", want, facts)
		}
		before := len(msg.msgs)
		if err := m.SendReaction(t.Context(), rec.ID, o, facts[0]); err != nil {
			t.Fatal(err)
		}
		if !m.ReactionAccepted(t.Context(), rec.ID, facts[0]) || len(msg.msgs) != before+1 || !strings.Contains(msg.msgs[before], want) {
			t.Fatalf("missing delivery for %q: %v", want, msg.msgs)
		}
	}
	build := ports.SCMCheckObservation{Name: "build", URL: "run", ProviderID: "1", LogTail: "boom"}
	observe("boom", build)
	m = New(st, msg)
	for _, tail := range []string{"", "  ", "<log fetch failed: not found>", "boom", "", "boom"} {
		build.LogTail = tail
		observe("", build)
	}
	build.LogTail = "new diagnostic"
	observe("new diagnostic", build)
	test := ports.SCMCheckObservation{Name: "test", URL: "job"}
	o.CI.FailureLogTail = build.LogTail
	observe("Failed: test", build, test)
	if strings.Contains(msg.msgs[2], "build") || strings.Contains(msg.msgs[2], build.LogTail) {
		t.Fatalf("resent unrelated failure: %s", msg.msgs[2])
	}
	o.CI.FailureLogTail = ""
	observe("", test, build)
	test.LogTail = "test output"
	observe("test output", test, build)
	observe("", build)
	observe("", build, test)
	build.ProviderID = "2"
	observe("build", build)
	build.URL = "rerun"
	observe("rerun", build)
	st.prs[rec.ID][0].HeadSHA, o.PR.HeadSHA = "B", "B"
	observe("build", build)
}

func TestCIRetryNeedsCompleteMatchingEvidence(t *testing.T) {
	m, st, msg := newManager()
	rec := working("lead")
	st.sessions[rec.ID] = rec
	st.prs[rec.ID] = []domain.PullRequest{{URL: "url", SessionID: rec.ID, HeadSHA: "A", CI: domain.CIFailing, Mergeability: domain.MergeUnknown, Review: domain.ReviewNone}}
	pr := domain.PRFacts{URL: "url", HeadSHA: "A", CI: domain.CIFailing}
	failed := ports.SCMCheckObservation{Name: "test", ProviderID: "attempt-1", Status: string(domain.PRCheckFailed)}
	o := ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{URL: pr.URL, HeadSHA: pr.HeadSHA},
		CI: ports.SCMCIObservation{HeadSHA: pr.HeadSHA, Summary: string(pr.CI), FailedChecks: []ports.SCMCheckObservation{failed}}}
	subjects := map[string]workflow.Subject{}
	observe := func(sibling domain.PRCheckStatus, want bool) []workflow.Fact {
		t.Helper()
		o.CI.Checks = []ports.SCMCheckObservation{o.CI.FailedChecks[0], {Name: "other", Status: string(sibling)}}
		subs, facts, err := m.SCMFacts(t.Context(), rec.ID, o, subjects)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range subs {
			subjects[s.Scope] = s
		}
		if got, evidence := CIRetryDecision(subjects, pr); (got != "") != want || (evidence != "") != want {
			t.Fatalf("sibling %s, partial %v, decision %q, want ready %v", sibling, o.CI.Partial, got, want)
		}
		return facts
	}
	observe(domain.PRCheckQueued, false)
	observe(domain.PRCheckPassed, false) // Queueing a nudge is not delivery.
	if subjects["ci-retry/"+pr.URL].Identity != "clear" {
		t.Fatal("settlement retained an undelivered wait")
	}
	facts := observe(domain.PRCheckInProgress, false)
	st.prs[rec.ID][0].CICheckEvidence = domain.CICheckDigest(pr.HeadSHA, o.CI.CheckRows(o.ObservedAt))
	if len(facts) != 1 {
		t.Fatal(facts)
	}
	if err := m.SendReaction(t.Context(), rec.ID, o, facts[0]); err != nil {
		t.Fatal(err)
	}
	m = New(st, msg)
	observe(domain.PRCheckInProgress, false)
	observe(domain.PRCheckUnknown, false)
	o.CI.Partial = true
	observe(domain.PRCheckPassed, false)
	o.CI.Partial = false
	observe(domain.PRCheckPassed, true)
	id, evidence := CIRetryDecision(subjects, pr)
	o.CI.Partial = true
	observe(domain.PRCheckPassed, false)
	o.CI.Partial = false
	observe(domain.PRCheckPassed, true)
	if got, current := CIRetryDecision(subjects, pr); got != id || current != evidence || len(msg.msgs) != 1 {
		t.Fatal("the same failure generated another decision or input")
	}
	pr.HeadSHA = "B"
	if got, _ := CIRetryDecision(subjects, pr); got != "" {
		t.Fatal("a stale decision followed a new head")
	}
	pr.HeadSHA = "A"
	o.CI.FailedChecks[0].ProviderID = "attempt-2"
	observe(domain.PRCheckPassed, false)
}

func TestCIFailurePreservesEarlierReceipts(t *testing.T) {
	const old = "build\x00a\x00failed\x00run\x00boom\x01test\x00a\x00failed\x00test-url\x00"
	checks := []ports.PRCheckObservation{
		{Name: "test", CommitHash: "a", Status: domain.PRCheckFailed, URL: "test-url"},
		{Name: "build", CommitHash: "a", Status: domain.PRCheckFailed, ProviderID: "1", URL: "run"},
	}
	if _, sig := ciFailureUpdates(checks, "ci:url", map[string]string{"ci:url": old}); sig != old {
		t.Fatalf("upgrade would resend failure: %s", sig)
	}
	checks[0].LogTail = "new"
	updates, sig := ciFailureUpdates(checks, "ci:url", map[string]string{"ci:url": old})
	if sig == old || len(updates) != 1 || updates[0].Name != "test" {
		t.Fatalf("wrong updates after upgrade: %+v", updates)
	}
	checks[1].LogTail = "boom"
	if _, next := ciFailureUpdates(checks, "ci:url", map[string]string{"ci:url": sig}); next != sig {
		t.Fatalf("lost prior diagnostic: %s", next)
	}
}

func TestLegacyCIReplayBindsFirstJobWithoutAcknowledgingNewEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, id, tail string
	}{
		{"rerun without logs", "2", ""},
		{"rerun with identical logs", "2", "boom"},
		{"changed diagnostic", "1", "changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, st, msg := newManager()
			rec := working("lead")
			st.sessions[rec.ID] = rec
			st.prs[rec.ID] = []domain.PullRequest{{URL: "url", SessionID: rec.ID, HeadSHA: "A", CI: domain.CIFailing, Mergeability: domain.MergeUnknown, Review: domain.ReviewNone}}
			const original = "build\x00A\x00failed\x00run\x00boom"
			payload, err := json.Marshal(reactionPayload{Seen: map[string]string{"ci:url": original}, WorkflowReceipt: "pending", Attempts: map[string]int{"ci:url": 1}})
			if err != nil {
				t.Fatal(err)
			}
			st.signatures = map[string]string{"url": string(payload)}
			o := ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{URL: "url", HeadSHA: "A"}, CI: ports.SCMCIObservation{Summary: string(domain.CIFailing), FailedChecks: []ports.SCMCheckObservation{{Name: "build", URL: "run", ProviderID: "1", LogTail: "boom"}}}}
			observe := func() []workflow.Fact {
				t.Helper()
				_, facts, err := m.SCMFacts(t.Context(), rec.ID, o, nil)
				if err != nil {
					t.Fatal(err)
				}
				return facts
			}
			// Failed persistence must not leave an in-memory binding or accept a send.
			st.signatureWriteErr = errors.New("store unavailable")
			if _, facts, err := m.SCMFacts(t.Context(), rec.ID, o, nil); !errors.Is(err, st.signatureWriteErr) || len(facts) != 0 {
				t.Fatalf("failed binding was accepted: %v %v", facts, err)
			}
			st.signatureWriteErr = nil
			if facts := observe(); len(facts) != 0 {
				t.Fatalf("replayed old job: %v", facts)
			}
			if facts := observe(); len(facts) != 0 || st.signatureWrites != 1 {
				t.Fatalf("replay rewrote binding: %v writes=%d", facts, st.signatureWrites)
			}
			m = New(st, msg)
			o.CI.FailedChecks[0].ProviderID = tc.id
			o.CI.FailedChecks[0].LogTail = tc.tail
			facts := observe()
			if len(facts) != 1 || facts[0].Name != "ao.ciFailure" {
				t.Fatalf("lost new failure: %v", facts)
			}
			old := reactionFact(workflow.HeadSubject(nil, "url", "A"), workflow.Subject{}, Reaction{Key: "ci:url", Signature: original})
			state, err := m.recordedReactions(t.Context(), "url")
			if err != nil || state.WorkflowReceipt != "pending" || state.Attempts["ci:url"] != 1 || !m.ReactionAccepted(t.Context(), rec.ID, old) || m.ReactionAccepted(t.Context(), rec.ID, facts[0]) {
				t.Fatalf("delivery state changed before send: %+v %v", state, err)
			}
			if err := m.SendReaction(t.Context(), rec.ID, o, facts[0]); err != nil {
				t.Fatal(err)
			}
			state, err = m.recordedReactions(t.Context(), "url")
			if err != nil || len(state.Seen) != 1 || state.Attempts["ci:url"] != 2 {
				t.Fatalf("legacy binding survived delivery: %+v %v", state, err)
			}
			if state.CIReceipt != ciDeliveryReceipt(rec.ID, facts[0].Occurrence, false) {
				t.Fatal("CI delivery was not bound to the recipient and rerun")
			}
			if len(msg.msgs) != 1 || !m.ReactionAccepted(t.Context(), rec.ID, facts[0]) || len(observe()) != 0 {
				t.Fatalf("new failure was not delivered once: %v", msg.msgs)
			}
			if tc.id != "1" {
				o.CI.FailedChecks[0].ProviderID = "1"
				o.CI.FailedChecks[0].LogTail = "boom"
				if facts := observe(); len(facts) != 0 {
					t.Fatalf("lost delivered job during upgrade: %v", facts)
				}
			}
		})
	}
}
