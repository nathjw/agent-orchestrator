package store_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func coordinatedRequest(id string, caller, target domain.SessionID) domain.CoordinationWork {
	return domain.CoordinationWork{ID: id, CallerSessionID: caller, TargetSessionID: target,
		RequestHash: "payload-fingerprint", Operation: "send", PayloadJSON: `{"text":"Review the cancellation path"}`, CreatedAt: time.Now().UTC()}
}

func TestCoordinationReservationIsIdempotentAndRejectsConflictingWork(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	request := coordinatedRequest("review-1", coordinationCallerFixture(t, s, "caller"), coordinationCallerFixture(t, s, "target"))
	w, fresh, err := s.ReserveCoordinationWork(ctx, request)
	if err != nil || !fresh || w.Phase != "pending" || w.WakeState != "pending" {
		t.Fatalf("reserve = %+v fresh=%v err=%v", w, fresh, err)
	}
	if _, err := s.BeginCoordinationDispatch(ctx, w.ID, domain.SessionModeChat, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	again, fresh, err := s.ReserveCoordinationWork(ctx, request)
	if err != nil || fresh || again.Phase != "dispatching" {
		t.Fatalf("retry reset work: %+v fresh=%v err=%v", again, fresh, err)
	}
	for _, change := range []func(*domain.CoordinationWork){
		func(w *domain.CoordinationWork) { w.RequestHash = "different-work" },
		func(w *domain.CoordinationWork) { w.CallerSessionID = "different-caller" },
		func(w *domain.CoordinationWork) { w.Operation = "spawn" },
	} {
		other := request
		change(&other)
		if _, _, err := s.ReserveCoordinationWork(ctx, other); !errors.Is(err, domain.ErrCoordinationRequestConflict) {
			t.Fatalf("conflicting request accepted: %+v, %v", other, err)
		}
	}
}

func TestCoordinationCompletionAndPendingWakeSurviveRestart(t *testing.T) {
	dir := t.TempDir()
	s, err := sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	request := coordinatedRequest("durable-1", coordinationCallerFixture(t, s, "caller"), coordinationCallerFixture(t, s, "target"))
	if _, _, err := s.ReserveCoordinationWork(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishCoordinationWork(t.Context(), request.ID, "completed", strings.Repeat("x", 3000), "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	w, found, err := s.GetCoordinationWork(t.Context(), request.ID)
	if err != nil || !found || w.Phase != "finished" || w.Outcome != "completed" || w.WakeState != "pending" || w.CompletedAt == nil || len([]rune(w.ResultExcerpt)) != 1601 {
		t.Fatalf("restart lost completion/wake: %+v found=%v err=%v", w, found, err)
	}
	// A late duplicate failure cannot overwrite the committed outcome.
	if err := s.FinishCoordinationWork(t.Context(), request.ID, "failed", "different reply", "late error", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCoordinationWakeState(t.Context(), request.ID, "accepted", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCoordinationWakeState(t.Context(), request.ID, "pending", "late retry", time.Now()); err != nil {
		t.Fatal(err)
	}
	w, _, _ = s.GetCoordinationWork(t.Context(), request.ID)
	if w.Outcome != "completed" || w.WakeState != "accepted" || w.WakeAcceptedAt == nil {
		t.Fatalf("late writer reset completion or wake acceptance: %+v", w)
	}
	rows, err := s.ListOutstandingCoordinationWork(t.Context(), 100)
	if err != nil || len(rows) != 0 {
		t.Fatalf("completed/accepted work still scheduled: %+v %v", rows, err)
	}
}

func TestCoordinationNativeCompletionRequiresMatchingAcceptedBoundary(t *testing.T) {
	s, target := semanticDeliveryFixture(t)
	ctx := t.Context()
	request := coordinatedRequest("native-1", coordinationCallerFixture(t, s, "caller"), target)
	if _, _, err := s.ReserveCoordinationWork(ctx, request); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BeginCoordinationDispatch(ctx, request.ID, domain.SessionModeTUI, "launch-1", time.Now()); err != nil {
		t.Fatal(err)
	}
	acceptedAt := time.Now().UTC()
	rec, _, err := s.GetSession(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	rec.Metadata.AgentSessionID = "native-session-1"
	rec.Activity.State = domain.ActivityActive
	rec.UpdatedAt = acceptedAt
	prompt := ports.ActivitySignal{Event: "user-prompt-submit", Timestamp: acceptedAt, CoordinationProtocol: 1,
		CoordinationID: domain.CoordinationWorkDeliveryID(request.ID), ProviderTurnID: "native-turn-1"}
	applied, err := s.UpdateSessionFromActivitySignalAndRecordCoordination(ctx, rec, rec.Revision, prompt.CoordinationID, prompt)
	if err != nil || !applied {
		t.Fatalf("prompt projection = %v %v", applied, err)
	}
	w, _, _ := s.GetCoordinationWork(ctx, request.ID)
	if w.Phase != "running" || w.TargetLaunchID != "launch-1" || w.TargetProviderTurnID != "native-turn-1" {
		t.Fatalf("native acceptance not durable: %+v", w)
	}
	if supported, err := s.CoordinationNativeProtocol(ctx, target, "launch-1"); err != nil || !supported {
		t.Fatalf("owned native protocol not observed: %v %v", supported, err)
	}
	if supported, err := s.CoordinationNativeProtocol(ctx, target, "other-launch"); err != nil || supported {
		t.Fatalf("protocol leaked across runtime launch: %v %v", supported, err)
	}
	stop := ports.ActivitySignal{Event: "stop", Timestamp: acceptedAt.Add(time.Second), CoordinationID: prompt.CoordinationID, ProviderTurnID: prompt.ProviderTurnID, FinalAssistantMessage: "No cancellation bugs found"}
	// The original revision has already lost, so neither its activity nor its
	// work completion may land.
	if applied, err := s.UpdateSessionFromActivitySignalAndRecordCoordination(ctx, rec, rec.Revision, "", stop); err != nil || applied {
		t.Fatalf("stale activity completed work: %v %v", applied, err)
	}
	for _, change := range []func(*ports.ActivitySignal){
		func(s *ports.ActivitySignal) { s.ProviderTurnID = "other-turn" },
		func(s *ports.ActivitySignal) { s.Timestamp = acceptedAt.Add(-time.Second) },
		func(s *ports.ActivitySignal) { s.SubagentID = "native-child" },
		func(s *ports.ActivitySignal) { s.CoordinationID = "work:other-request" },
	} {
		wrong := stop
		change(&wrong)
		rec, _, _ = s.GetSession(ctx, target)
		rec.UpdatedAt = time.Now()
		if _, err := s.UpdateSessionFromActivitySignalAndRecordCoordination(ctx, rec, rec.Revision, "", wrong); err != nil {
			t.Fatal(err)
		}
		w, _, _ = s.GetCoordinationWork(ctx, request.ID)
		if w.Phase != "running" {
			t.Fatalf("unrelated native boundary finished request: %+v", w)
		}
	}
	rec, _, _ = s.GetSession(ctx, target)
	rec.Activity.State = domain.ActivityIdle
	rec.UpdatedAt = stop.Timestamp
	if applied, err := s.UpdateSessionFromActivitySignalAndRecordCoordination(ctx, rec, rec.Revision, "", stop); err != nil || !applied {
		t.Fatalf("matching completion = %v %v", applied, err)
	}
	w, _, _ = s.GetCoordinationWork(ctx, request.ID)
	if w.Phase != "finished" || w.Outcome != "completed" || w.WakeState != "pending" || w.ResultExcerpt != stop.FinalAssistantMessage {
		t.Fatalf("matching native completion lost: %+v", w)
	}
}

func TestCoordinationChatCorrelationFollowsBatchedInputUntilItsRealTurnEnds(t *testing.T) {
	s, target, conversation := conversationFixture(t)
	ctx := t.Context()
	for i, id := range []string{"primary", "work:queued-review"} {
		_, err := s.AppendUserMessage(ctx, conversation, target, "gen-1",
			domain.ConversationMessage{ID: "message-" + id, Text: id, ClientMessageID: id, Origin: domain.MessageOriginAutomation},
			"turn-"+id, histClock.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
	}
	batch, err := s.ClaimQueuedBatch(ctx, conversation, true, 0, histClock.Add(time.Minute))
	if err != nil || len(batch) != 2 {
		t.Fatalf("claim batch: %+v %v", batch, err)
	}
	if err := s.BindTurnToProvider(ctx, batch[0].TurnID, "executing-provider-turn", histClock.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteQueuedBatch(ctx, conversation, []string{batch[1].TurnID}, "executing-provider-turn", "", histClock.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	turn, _, found, err := s.CoordinationChatTurn(ctx, target, "work:queued-review")
	if err != nil || !found || turn.ID != batch[0].TurnID || turn.State != domain.TurnStateRunning {
		t.Fatalf("queue acceptance mistaken for completion: %+v found=%v err=%v", turn, found, err)
	}
	if err := s.SettleTurnByID(ctx, batch[0].TurnID, domain.TurnStateFailed, "Provider refused the model", histClock.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	turn, _, found, err = s.CoordinationChatTurn(ctx, target, "work:queued-review")
	if err != nil || !found || turn.ID != batch[0].TurnID || turn.State != domain.TurnStateFailed || turn.ErrorMessage != "Provider refused the model" {
		t.Fatalf("batched work lost actual execution failure: %+v found=%v err=%v", turn, found, err)
	}
	if _, _, found, err := s.CoordinationChatTurn(ctx, "different-session", "work:queued-review"); err != nil || found {
		t.Fatalf("correlation escaped target session: found=%v err=%v", found, err)
	}
}

func coordinationCallerFixture(t *testing.T, s *sqlite.Store, project string) domain.SessionID {
	t.Helper()
	seedProject(t, s, project)
	rec, err := s.CreateSession(t.Context(), sampleRecord(project))
	if err != nil {
		t.Fatal(err)
	}
	return rec.ID
}
