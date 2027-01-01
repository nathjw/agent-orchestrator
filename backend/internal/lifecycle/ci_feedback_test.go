package lifecycle

import (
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

func TestCIFailurePreservesEarlierReceipts(t *testing.T) {
	const old = "build\x00a\x00failed\x00run\x00boom\x01test\x00a\x00failed\x00test-url\x00"
	checks := []ports.PRCheckObservation{
		{Name: "test", CommitHash: "a", Status: domain.PRCheckFailed, URL: "test-url"},
		{Name: "build", CommitHash: "a", Status: domain.PRCheckFailed, ProviderID: "1", URL: "run"},
	}
	if _, sig := ciFailureUpdates(checks, old); sig != old {
		t.Fatalf("upgrade would resend failure: %s", sig)
	}
	checks[0].LogTail = "new"
	updates, sig := ciFailureUpdates(checks, old)
	if sig == old || len(updates) != 1 || updates[0].Name != "test" {
		t.Fatalf("wrong updates after upgrade: %+v", updates)
	}
	checks[1].LogTail = "boom"
	if _, next := ciFailureUpdates(checks, sig); next != sig {
		t.Fatalf("lost prior diagnostic: %s", next)
	}
}
