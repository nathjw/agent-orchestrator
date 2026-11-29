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
	for _, retrying := range []bool{false, true} {
		t.Run(map[bool]string{false: "accepted", true: "receipt recovery pending"}[retrying], func(t *testing.T) {
			st := newFakeStore()
			st.sessions["mer-1"] = working("mer-1")
			st.comments["pr1"] = []domain.PullRequestComment{{ID: "comment", ThreadID: "thread", ReviewID: "review", File: "old.go", Line: 10, Body: "fix this", AutoInjectReview: true}}
			msg := &feedbackRecorder{fail: retrying}
			o := ports.PRObservation{Fetched: true, URL: "pr1"}
			if err := New(st, msg).ApplyPRObservation(t.Context(), "mer-1", o); (err != nil) != retrying {
				t.Fatal(err)
			}
			st.comments["pr1"][0].Line = 20
			msg.fail = false
			if err := New(st, msg).ApplyPRObservation(t.Context(), "mer-1", o); err != nil {
				t.Fatal(err)
			}
			want := 1
			if retrying {
				want = 2
			}
			if len(msg.keys) != want || msg.keys[0] != msg.keys[want-1] || msg.inputs[0] != msg.inputs[want-1] || !strings.Contains(msg.inputs[want-1], `"path":"old.go","line":10`) {
				t.Fatalf("retry changed: keys=%v inputs=%v", msg.keys, msg.inputs)
			}
			st.comments["pr1"][0].File = "renamed.go"
			if err := New(st, msg).ApplyPRObservation(t.Context(), "mer-1", o); err != nil || len(msg.keys) != want {
				t.Fatalf("file move redelivered: %v %v", msg.keys, err)
			}
			st.comments["pr1"][0].Body = "updated feedback"
			if err := New(st, msg).ApplyPRObservation(t.Context(), "mer-1", o); err != nil || len(msg.keys) != want+1 || msg.keys[want] == msg.keys[0] || !strings.Contains(msg.inputs[want], `"path":"renamed.go","line":20`) {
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

func TestFeedbackResolutionSubsetsDoNotRedeliverAcceptedFindings(t *testing.T) {
	st := newFakeStore()
	st.sessions["mer-1"] = working("mer-1")
	st.comments["pr1"] = []domain.PullRequestComment{{ID: "A", Body: "first finding", AutoInjectReview: true}, {ID: "B", Body: "second finding", AutoInjectReview: true}}
	st.reviews["pr1"] = []domain.PullRequestReview{{ID: "R", State: domain.ReviewChangesRequest, Body: "summary", AutoInjectReview: true}}
	msg := &feedbackRecorder{}
	o := ports.PRObservation{Fetched: true, URL: "pr1", Review: domain.ReviewChangesRequest}
	apply := func(want int) {
		t.Helper()
		if err := New(st, msg).ApplyPRObservation(t.Context(), "mer-1", o); err != nil {
			t.Fatal(err)
		}
		if len(msg.inputs) != want {
			t.Fatalf("inputs=%v, want %d", msg.inputs, want)
		}
	}
	apply(1)
	st.comments["pr1"][0].Resolved = true
	apply(1)
	st.comments["pr1"][1].Resolved = true
	apply(1)
	st.comments["pr1"] = append(st.comments["pr1"], domain.PullRequestComment{ID: "C", Body: "new finding", AutoInjectReview: true})
	apply(2)
	if !strings.Contains(msg.inputs[1], "new finding") || !strings.Contains(msg.inputs[1], "summary") {
		t.Fatal("new finding did not deliver the complete selected set")
	}
	st.reviews["pr1"][0].Body = "edited summary"
	apply(3)
	if !strings.Contains(msg.inputs[2], "new finding") || !strings.Contains(msg.inputs[2], "edited summary") {
		t.Fatal("edit did not deliver complete set")
	}
}

func TestFeedbackPermanentReceiptBlockerSurvivesRestartAndEdits(t *testing.T) {
	st := newFakeStore()
	st.sessions["mer-1"] = working("mer-1")
	st.comments["pr1"] = []domain.PullRequestComment{{ID: "A", Body: "first", AutoInjectReview: true}, {ID: "B", Body: "second", AutoInjectReview: true}}
	msg := &feedbackRecorder{err: domain.ErrReviewFeedbackDeliveryBlocked}
	o := ports.PRObservation{Fetched: true, URL: "pr1"}
	if err := New(st, msg).ApplyPRObservation(t.Context(), "mer-1", o); !errors.Is(err, domain.ErrReviewFeedbackDeliveryBlocked) {
		t.Fatal(err)
	}
	st.comments["pr1"][0].Resolved = true
	st.comments["pr1"][1].Body = "edited second"
	st.comments["pr1"][1].Line = 20
	msg.err = nil
	for range 2 {
		if err := New(st, msg).ApplyPRObservation(t.Context(), "mer-1", o); !errors.Is(err, domain.ErrReviewFeedbackDeliveryBlocked) {
			t.Fatal(err)
		}
	}
	if len(msg.inputs) != 1 {
		t.Fatalf("saved blocker retried: %v", msg.inputs)
	}
	// Resolving the blocked findings does not block an unrelated later finding.
	st.comments["pr1"][1].Resolved = true
	st.comments["pr1"] = append(st.comments["pr1"], domain.PullRequestComment{ID: "C", Body: "new", AutoInjectReview: true})
	if err := New(st, msg).ApplyPRObservation(t.Context(), "mer-1", o); err != nil || len(msg.inputs) != 2 {
		t.Fatalf("unrelated feedback held: %v %v", msg.inputs, err)
	}
}

func TestFeedbackChangedSubsetRecoversOriginalReservation(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		t.Run(map[bool]string{false: "accepted receipt", true: "permanent receipt"}[blocked], func(t *testing.T) {
			st := newFakeStore()
			st.sessions["mer-1"] = working("mer-1")
			st.comments["pr1"] = []domain.PullRequestComment{{ID: "A", Body: "first", AutoInjectReview: true}, {ID: "B", Body: "second", AutoInjectReview: true}}
			msg := &feedbackRecorder{fail: true}
			o := ports.PRObservation{Fetched: true, URL: "pr1"}
			if err := New(st, msg).ApplyPRObservation(t.Context(), "mer-1", o); err == nil {
				t.Fatal("expected interrupted receipt reconciliation")
			}
			st.comments["pr1"][0].Resolved = true
			msg.fail = false
			if blocked {
				msg.err = domain.ErrReviewFeedbackDeliveryBlocked
			}
			if err := New(st, msg).ApplyPRObservation(t.Context(), "mer-1", o); err == nil {
				t.Fatal("changed selection must be reconciled after original receipt")
			}
			if len(msg.keys) != 2 || msg.keys[0] != msg.keys[1] || msg.inputs[0] != msg.inputs[1] {
				t.Fatalf("changed subset replaced reservation: %v", msg.inputs)
			}
			err := New(st, msg).ApplyPRObservation(t.Context(), "mer-1", o)
			if errors.Is(err, domain.ErrReviewFeedbackDeliveryBlocked) != blocked || len(msg.keys) != 2 {
				t.Fatalf("settled receipt retried: %v %v", msg.keys, err)
			}
		})
	}
}
