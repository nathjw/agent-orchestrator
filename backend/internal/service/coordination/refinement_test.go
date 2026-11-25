package coordination

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestJoinDeclaredBeforeChildrenSurvivesRestartAndSendsOneSynthesisAndFinalResult(t *testing.T) {
	svc, st, msg, parent, lead := coordinationFixture(t)
	msg.fast = true
	in := JoinInput{RequestID: "synthesis", LeadSessionID: lead, ReportTo: parent, NotificationPolicy: "on-completion", Requests: []string{"child-a", "child-b"}, Message: "Compare the two reviews"}
	w, err := svc.Join(t.Context(), in)
	if err != nil || w.Phase != "pending" || len(msg.deliveries) != 0 || len(w.Dependencies) != 2 || w.Dependencies[0].Phase != "unsubmitted" {
		t.Fatal(w, err, msg.deliveries)
	}
	svc = New(svc.d)
	for _, id := range []string{"child-a", "child-b"} {
		if _, err := svc.Submit(t.Context(), Input{RequestID: id, CallerSessionID: lead, NotificationPolicy: "on-completion", Operation: "send", TargetSessionID: parent, Message: "Review independently"}); err != nil {
			t.Fatal(err)
		}
		if err := svc.Process(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		child, err := svc.Get(t.Context(), id)
		if err != nil || child.Callback.State != "joined" || child.JoinedBy != "synthesis" {
			t.Fatal(child, err)
		}
		if id == "child-a" {
			if err := svc.Process(t.Context(), w.ID); err != nil {
				t.Fatal(err)
			}
			if len(msg.deliveries) != 1 {
				t.Fatal("synthesis ran before both children", msg.deliveries)
			}
		}
	}
	if err := svc.Process(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	if len(msg.deliveries) != 3 || msg.deliveries[2].target != lead || !strings.Contains(msg.deliveries[2].text, "Do not send a completion ping or run ao report --done") {
		t.Fatal(msg.deliveries)
	}
	svc = New(svc.d)
	for range 3 {
		if err := svc.Process(t.Context(), w.ID); err != nil {
			t.Fatal(err)
		}
	}
	if len(msg.deliveries) != 4 || msg.deliveries[3].target != parent || !strings.Contains(msg.deliveries[3].text, "[AO assignment result]") {
		t.Fatal("missing or duplicate final assignment", msg.deliveries)
	}
	w, err = svc.Get(t.Context(), w.ID)
	if err != nil || w.Outcome != "completed" || w.WakeState != "accepted" {
		t.Fatal(w, err)
	}
	if _, err := svc.Join(t.Context(), in); err != nil {
		t.Fatal("exact join retry failed", err)
	}
	if len(msg.deliveries) != 4 {
		t.Fatal("retry duplicated work")
	}
	member, _, found, err := st.CoordinationJoinForMember(t.Context(), "child-a")
	if err != nil || !found || member != "synthesis" {
		t.Fatal(member, found, err)
	}
}

func TestExplicitlyStoppedCallerCancelsUndispatchedWork(t *testing.T) {
	svc, st, msg, caller, target := coordinationFixture(t)
	w, err := svc.Join(t.Context(), JoinInput{RequestID: "pending-stop", LeadSessionID: caller, ReportTo: target, NotificationPolicy: "on-completion", Requests: []string{"not-submitted"}, Message: "Summarize later"})
	if err != nil {
		t.Fatal(err)
	}
	rec, _, _ := st.GetSession(t.Context(), caller)
	rec.Activity.State = domain.ActivityExited
	st.overrides[caller] = rec
	if err := svc.Process(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	w, err = svc.Get(t.Context(), w.ID)
	if err != nil || w.Outcome != "cancelled" || len(msg.deliveries) != 0 {
		t.Fatal(w, err, msg.deliveries)
	}
}

func TestJoinRejectsStealingMembersAndNestedOrConflictingJoins(t *testing.T) {
	svc, _, _, parent, lead := coordinationFixture(t)
	in := JoinInput{RequestID: "join", LeadSessionID: lead, ReportTo: parent, NotificationPolicy: "on-completion", Requests: []string{"child"}, Message: "Summarize"}
	if _, err := svc.Join(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	stolen := sendRequest(parent, lead)
	stolen.RequestID = "child"
	if _, err := svc.Submit(t.Context(), stolen); err == nil {
		t.Fatal("another caller stole a declared child")
	}
	in.RequestID = "another-join"
	if _, err := svc.Join(t.Context(), in); err == nil {
		t.Fatal("same member bound twice")
	}
	in.RequestID = "child"
	in.Requests = []string{"nested"}
	if _, err := svc.Join(t.Context(), in); err == nil {
		t.Fatal("nested/cyclic join accepted")
	}
	in.RequestID = "self"
	in.Requests = []string{"self"}
	if _, err := svc.Join(t.Context(), in); err == nil {
		t.Fatal("self dependency accepted")
	}
}

func TestJoinInfersOriginalCallerAndKeepsDispatchFrameStableAfterDeferredDelivery(t *testing.T) {
	svc, st, msg, parent, lead := coordinationFixture(t)
	msg.fast = true
	outer := domain.CoordinationWork{ID: "outer", RequestHash: "outer-hash", CallerSessionID: parent, TargetSessionID: lead, Operation: "spawn", PayloadJSON: `{"operation":"spawn"}`, CreatedAt: time.Now().UTC()}
	if _, _, err := st.ReserveCoordinationWork(t.Context(), outer); err != nil {
		t.Fatal(err)
	}
	rec, _, _ := st.GetSession(t.Context(), lead)
	rec.ClientRequestID = domain.CoordinationWorkDeliveryID("outer")
	st.overrides[lead] = rec
	w, err := svc.Join(t.Context(), JoinInput{RequestID: "join", LeadSessionID: lead, NotificationPolicy: "on-completion", Requests: []string{"child"}, Message: "Synthesize"})
	if err != nil || w.CallerSessionID != parent {
		t.Fatal(w, err)
	}
	if _, err := svc.Submit(t.Context(), Input{RequestID: "child", CallerSessionID: lead, NotificationPolicy: "on-completion", Operation: "send", TargetSessionID: parent, Message: "Review"}); err != nil {
		t.Fatal(err)
	}
	artifactCalls := 0
	svc.d.Artifacts = func(context.Context, domain.SessionID) ([]domain.CoordinationArtifact, error) {
		artifactCalls++
		return []domain.CoordinationArtifact{{Path: "first.md", Href: "ao://sessions/p/s/artifacts/first.md"}}, nil
	}
	msg.workErr = ErrDeliveryDeferred
	if err := svc.Process(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	saved, _, err := st.GetCoordinationWork(t.Context(), w.ID)
	if err != nil || !strings.Contains(saved.DispatchMessage, "first.md") || artifactCalls != 1 {
		t.Fatal(saved, err, artifactCalls)
	}
	msg.workErr = nil
	svc = New(svc.d)
	if err := svc.Process(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	savedAgain, _, err := st.GetCoordinationWork(t.Context(), w.ID)
	if err != nil || savedAgain.DispatchMessage != saved.DispatchMessage || artifactCalls != 1 {
		t.Fatal("restart changed the delivery payload", savedAgain, err, artifactCalls)
	}
}

func TestJoinIncludesFailedChildAndNeverRestartsStoppedLead(t *testing.T) {
	for _, stop := range []bool{false, true} {
		t.Run(map[bool]string{false: "child_failure", true: "stopped_lead"}[stop], func(t *testing.T) {
			svc, st, msg, parent, lead := coordinationFixture(t)
			msg.fast = true
			w, err := svc.Join(t.Context(), JoinInput{RequestID: "join", LeadSessionID: lead, ReportTo: parent, NotificationPolicy: "on-completion", Requests: []string{"child"}, Message: "Report failures accurately"})
			if err != nil {
				t.Fatal(err)
			}
			if stop {
				rec, _, _ := st.GetSession(t.Context(), lead)
				rec.IsTerminated = true
				st.overrides[lead] = rec
			} else {
				msg.fast = false
				child, err := svc.Submit(t.Context(), Input{RequestID: "child", CallerSessionID: lead, NotificationPolicy: "on-completion", Operation: "send", TargetSessionID: parent, Message: "Review"})
				if err != nil {
					t.Fatal(err)
				}
				// Retain an authoritative failure for the joined request.
				st.mu.Lock()
				st.turns[string(parent)+":"+domain.CoordinationWorkDeliveryID(child.ID)] = domain.ConversationTurn{ID: "turn-child", State: domain.TurnStateFailed, ErrorMessage: "provider failed"}
				st.mu.Unlock()
				if err := svc.Process(t.Context(), child.ID); err != nil {
					t.Fatal(err)
				}
				msg.fast = true
			}
			if err := svc.Process(t.Context(), w.ID); err != nil {
				t.Fatal(err)
			}
			w, err = svc.Get(t.Context(), w.ID)
			if err != nil {
				t.Fatal(err)
			}
			if stop && (w.Outcome != "cancelled" || len(msg.deliveries) != 0) {
				t.Fatal(w, msg.deliveries)
			}
			if !stop {
				if !strings.Contains(msg.deliveries[len(msg.deliveries)-1].text, "outcome failed") {
					t.Fatal(msg.deliveries)
				}
				if err := svc.Process(t.Context(), w.ID); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(msg.deliveries[len(msg.deliveries)-1].text, "Child child: failed") {
					t.Fatal("failed child disappeared from final delivery", msg.deliveries)
				}
			}
		})
	}
}

func TestProgressNeverDispatchesModelInputAndRespectsStoppedTargets(t *testing.T) {
	svc, st, msg, caller, target := coordinationFixture(t)
	calls := 0
	svc.d.Progress = func(context.Context, ProgressInput, domain.SessionRecord, domain.SessionRecord) (string, error) {
		calls++
		return "notice", nil
	}
	in := ProgressInput{ID: "progress", SenderSessionID: caller, TargetSessionID: target, Message: "Useful progress"}
	result, err := svc.Progress(t.Context(), in)
	if err != nil || result.WakesAgent || calls != 1 || len(msg.deliveries) != 0 {
		t.Fatal(result, err, calls, msg.deliveries)
	}
	rec, _, _ := st.GetSession(t.Context(), target)
	rec.IsTerminated = true
	st.overrides[target] = rec
	if _, err := svc.Progress(t.Context(), in); err == nil || calls != 1 {
		t.Fatal("progress bypassed stopped target", err, calls)
	}
	rec.IsTerminated = false
	rec.Mode = domain.SessionModeTUI
	st.overrides[target] = rec
	if _, err := svc.Progress(t.Context(), in); err == nil || calls != 1 {
		t.Fatal("progress typed into terminal", err, calls)
	}
}

func TestCallbackInspectionDistinguishesQueueProcessingAndCompletion(t *testing.T) {
	svc, st, msg, caller, target := coordinationFixture(t)
	msg.fast = true
	w, err := svc.Submit(t.Context(), sendRequest(caller, target))
	if err != nil {
		t.Fatal(err)
	}
	queued := time.Now().UTC()
	started := queued.Add(time.Minute)
	finished := started.Add(time.Second)
	for _, state := range []domain.TurnState{domain.TurnStateQueued, domain.TurnStateRunning, domain.TurnStateCompleted} {
		turn := domain.ConversationTurn{ID: "callback", State: state, RequestedAt: queued}
		want := "queued"
		if state == domain.TurnStateRunning {
			want = "processing"
			turn.StartedAt = &started
		}
		if state == domain.TurnStateCompleted {
			want = "finished"
			turn.StartedAt = &started
			turn.CompletedAt = &finished
		}
		st.mu.Lock()
		st.turns[string(caller)+":"+domain.CoordinationWakeDeliveryID(w.ID)] = turn
		st.mu.Unlock()
		got, err := svc.Get(t.Context(), w.ID)
		if err != nil || got.Callback.State != want || got.Callback.TurnID != "callback" || got.Callback.QueuedAt == nil {
			t.Fatal(got, err, want)
		}
	}
	result, err := svc.Result(t.Context(), w.ID)
	if err != nil || result.Request.TargetTurnID != "turn-review-1" || result.Text != "Final review response" || result.Source != "chat_turn" {
		t.Fatal(result, err)
	}
}
