package lifecycle

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestFeedbackMovingAnchorsKeepIdentityAndOriginalPayload(t *testing.T) {
	for _, uncertain := range []bool{false, true} {
		t.Run(map[bool]string{false: "accepted", true: "uncertain"}[uncertain], func(t *testing.T) {
			st := newFakeStore()
			st.sessions["mer-1"] = working("mer-1")
			st.comments["pr1"] = []domain.PullRequestComment{{ID: "comment", ThreadID: "thread", ReviewID: "review", File: "old.go", Line: 10, Body: "fix this", AutoInjectReview: true}}
			msg := &feedbackRecorder{fail: uncertain}
			o := ports.PRObservation{Fetched: true, URL: "pr1"}
			if err := New(st, msg).ApplyPRObservation(t.Context(), "mer-1", o); (err != nil) != uncertain {
				t.Fatal(err)
			}
			st.comments["pr1"][0].Line = 20
			msg.fail = false
			if err := New(st, msg).ApplyPRObservation(t.Context(), "mer-1", o); err != nil {
				t.Fatal(err)
			}
			want := 1
			if uncertain {
				want = 2
			}
			if len(msg.keys) != want || msg.keys[0] != msg.keys[want-1] || msg.inputs[0] != msg.inputs[want-1] || !strings.Contains(msg.inputs[want-1], "old.go:10") {
				t.Fatalf("retry changed: keys=%v inputs=%v", msg.keys, msg.inputs)
			}
			st.comments["pr1"][0].File = "renamed.go"
			if err := New(st, msg).ApplyPRObservation(t.Context(), "mer-1", o); err != nil || len(msg.keys) != want {
				t.Fatalf("file move redelivered: %v %v", msg.keys, err)
			}
			st.comments["pr1"][0].Body = "updated feedback"
			if err := New(st, msg).ApplyPRObservation(t.Context(), "mer-1", o); err != nil || len(msg.keys) != want+1 || msg.keys[want] == msg.keys[0] || !strings.Contains(msg.inputs[want], "renamed.go:20") {
				t.Fatalf("new content lost: %v %v", msg.inputs, err)
			}
		})
	}
}

func TestFeedbackPayloadMustPersistBeforeProviderInput(t *testing.T) {
	st := newFakeStore()
	st.sessions["mer-1"] = working("mer-1")
	st.comments["pr1"] = []domain.PullRequestComment{{ID: "c", Body: "fix", AutoInjectReview: true}}
	st.signatureWriteErr = errors.New("disk unavailable")
	msg := &feedbackRecorder{}
	if err := New(st, msg).ApplyPRObservation(t.Context(), "mer-1", ports.PRObservation{Fetched: true, URL: "pr1"}); err == nil || len(msg.keys) != 0 {
		t.Fatalf("unreserved input sent: %v %v", msg.keys, err)
	}
}

func TestPublicationDoesNotReleaseCachedPreCompletionFeedback(t *testing.T) {
	now := time.Now().UTC()
	st := &feedbackStore{fakeStore: newFakeStore(), runs: []domain.ReviewRun{{ID: "panel", PRURL: "pr1", Status: domain.ReviewRunRunning}}}
	st.sessions["mer-1"] = working("mer-1")
	st.prs["mer-1"] = []domain.PullRequest{{URL: "pr1", ReviewObservedAt: now.Add(-time.Minute)}}
	st.comments["pr1"] = []domain.PullRequestComment{{ID: "early", Body: "first finding", AutoInjectReview: true}}
	msg := &feedbackRecorder{}
	m := New(st, msg)
	m.clock = func() time.Time { return now }
	m.SetReviewPublicationVerifier(func(context.Context, domain.PullRequest, string) (bool, error) { return true, nil })
	o := ports.PRObservation{Fetched: true, URL: "pr1"}
	if err := m.ApplyPRObservation(t.Context(), "mer-1", o); err == nil {
		t.Fatal("running panel released feedback")
	}
	st.runs[0].Status, st.runs[0].Verdict, st.runs[0].GithubReviewID = domain.ReviewRunComplete, domain.VerdictChangesRequested, "123"
	if err := m.ApplyPRObservation(t.Context(), "mer-1", o); err == nil {
		t.Fatal("REST publication lookup released pre-completion snapshot")
	}
	// Failed thread refresh preserves ReviewObservedAt/comments, while a CI or
	// metadata update still reaches lifecycle. A restart cannot release it.
	m = New(st, msg)
	if err := m.ApplySCMObservation(t.Context(), "mer-1", ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{URL: "pr1"}, CI: ports.SCMCIObservation{Summary: string(domain.CIPassing)}}); err == nil || len(msg.keys) != 0 {
		t.Fatalf("failed refresh released cached feedback: %v %v", msg.keys, err)
	}
	st.prs["mer-1"][0].ReviewObservedAt = now.Add(time.Second)
	st.comments["pr1"] = append(st.comments["pr1"], domain.PullRequestComment{ID: "later", Body: "second finding", AutoInjectReview: true})
	if err := m.ApplyPRObservation(t.Context(), "mer-1", o); err != nil {
		t.Fatal(err)
	}
	if len(msg.msgs) != 1 || !strings.Contains(msg.msgs[0], "first finding") || !strings.Contains(msg.msgs[0], "second finding") {
		t.Fatalf("split feedback: %v", msg.msgs)
	}
}

func TestDeferredFeedbackResolvesStaleReadyNotification(t *testing.T) {
	for _, state := range []domain.ActivityState{domain.ActivityWaitingInput, domain.ActivityBlocked} {
		t.Run(string(state), func(t *testing.T) {
			st := newFakeStore()
			st.sessions["mer-1"] = working("mer-1")
			sink := &fakeNotificationSink{}
			msg := &feedbackRecorder{}
			m := New(st, msg, WithNotificationSink(sink))
			o := ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{URL: "pr1"}, CI: ports.SCMCIObservation{Summary: string(domain.CIPassing)}, Mergeability: ports.SCMMergeabilityObservation{State: string(domain.MergeMergeable)}}
			if err := m.ApplySCMObservation(t.Context(), "mer-1", o); err != nil {
				t.Fatal(err)
			}
			if len(sink.intents) != 1 || sink.intents[0].Type != domain.NotificationReadyToMerge {
				t.Fatalf("not initially ready: %v", sink.intents)
			}
			rec := st.sessions["mer-1"]
			rec.Activity.State = state
			st.sessions["mer-1"] = rec
			st.comments["pr1"] = []domain.PullRequestComment{{ID: "c", Body: "fix", AutoInjectReview: true}}
			if err := m.ApplySCMObservation(t.Context(), "mer-1", o); err == nil {
				t.Fatal("guarded delivery must remain pending")
			}
			if len(msg.keys) != 0 || len(sink.resolutions) != 1 || sink.resolutions[0].Type != domain.NotificationReadyToMerge {
				t.Fatalf("stale ready notification: %v", sink.resolutions)
			}
		})
	}
}
