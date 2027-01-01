package coordination

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestQueueActivityDoesNotStartSupervisorTurns(t *testing.T) {
	ctx := t.Context()
	svc, st, msg, caller, target := coordinationFixture(t)
	conv, err := st.CreateConversation(ctx, "supervisor", domain.ConversationScopeSession, "coord", caller, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	metadata := func(id string, intent domain.MessageIntent) *domain.MessageMetadata {
		m := domain.NewMessageMetadata(domain.MessageSourceQueue, domain.CoordinationWorkDeliveryID(id), domain.MessagePurpose{Intent: intent}, domain.DaemonMessageIdentity())
		m.WorkItemID = "item"
		return m
	}
	const start = "queue-started-item"
	if _, err := svc.TrackQueueInput(ctx, start, caller, "Lead started", metadata(start, domain.MessageIntentProgress)); err != nil {
		t.Fatal(err)
	}
	if err := svc.Process(ctx, start); err != nil {
		t.Fatal(err)
	}
	msg.fast = true
	launch := Input{RequestID: domain.WorkQueueLeadRequestID("item"), Operation: "spawn", CallerSessionID: caller, NotificationPolicy: "on-completion",
		Spawn: &SpawnSpec{TaskType: domain.TaskPlanning, Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, Prompt: "work"}}
	launch.ProducerMetadata = metadata(launch.RequestID, domain.MessageIntentTaskStartRequest)
	followup := sendRequest(caller, target)
	followup.RequestID = "queue-followup-item-decision"
	followup.ProducerMetadata = metadata(followup.RequestID, domain.MessageIntentWorkflowFollowup)
	reads := 0
	svc.d.Artifacts = func(context.Context, domain.SessionID) ([]domain.CoordinationArtifact, error) {
		reads++
		return []domain.CoordinationArtifact{{Path: "report.md"}}, nil
	}
	for _, input := range []Input{launch, followup} {
		if _, err := svc.Submit(ctx, input); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{start, launch.RequestID, followup.RequestID} {
		for range 2 {
			if err := New(svc.d).Process(ctx, id); err != nil {
				t.Fatal(err)
			}
		}
		w, found, err := st.GetCoordinationWork(ctx, id)
		if err != nil || !found || w.Outcome != "completed" || w.WakeState != "unavailable" || w.WakeAcceptedAt != nil {
			t.Fatalf("unexpected receipt %+v %v", w, err)
		}
	}
	if reads != 0 || len(msg.deliveries) != 2 || msg.deliveries[0].target == caller || msg.deliveries[1].target == caller {
		t.Fatalf("artifact reads %d, messages %+v", reads, msg.deliveries)
	}
	snap, err := st.LoadConversationSnapshot(ctx, conv.ID)
	if err != nil || len(snap.Turns) != 0 || len(snap.Messages) != 0 {
		t.Fatal("passive events created conversation input", err)
	}
	events := map[string]int{}
	for _, a := range snap.Activities {
		var detail struct {
			Event           string
			MessageMetadata domain.MessageMetadata
		}
		if json.Unmarshal(a.Detail, &detail) == nil && detail.Event == "agent.progress" {
			m := detail.MessageMetadata
			if m.WorkItemID != "item" || m.Result != nil && len(m.Result.Artifacts) > 0 {
				t.Fatal("wrong event context", m)
			}
			events[m.RequestID]++
		}
	}
	if events[start] != 1 || events[launch.RequestID] != 1 || events[followup.RequestID] != 1 {
		t.Fatal("missing or duplicated queue activity", events)
	}
	result, err := svc.Result(ctx, followup.RequestID)
	if err != nil || result.Text != "Final review response" || len(result.Request.Artifacts) != 1 || reads != 1 {
		t.Fatal("lost on-demand result", result, reads, err)
	}
}

func TestQueueLikeExplicitRequestStillWakesCaller(t *testing.T) {
	svc, _, msg, caller, target := coordinationFixture(t)
	msg.fast = true
	input := sendRequest(caller, target)
	input.RequestID = "queue-followup-item-manual"
	input.Message = "NO ACTION NEEDED"
	if _, err := svc.Submit(t.Context(), input); err != nil {
		t.Fatal(err)
	}
	if err := svc.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(msg.deliveries) != 2 || msg.deliveries[1].target != caller || !strings.Contains(msg.deliveries[1].text, "Final review response") {
		t.Fatal("lost explicit handoff", msg.deliveries)
	}
}

func TestQueueNoticeRecoveryKeepsPriorDeliveryEvidence(t *testing.T) {
	svc, st, msg, caller, _ := coordinationFixture(t)
	ctx := t.Context()
	for _, tc := range []struct {
		item            string
		mode            domain.SessionMode
		launch, outcome string
	}{
		{"chat", domain.SessionModeChat, "", "completed"},
		{"terminal", domain.SessionModeTUI, "", "completed"},
		{"native-write", domain.SessionModeTUI, "previous-launch", "delivery_unknown"},
	} {
		id := "queue-started-" + tc.item
		m := domain.NewMessageMetadata(domain.MessageSourceQueue, domain.CoordinationWorkDeliveryID(id), domain.MessagePurpose{Intent: domain.MessageIntentProgress}, domain.DaemonMessageIdentity())
		m.WorkItemID = tc.item
		st.overrides[caller] = domain.SessionRecord{ID: caller, Mode: tc.mode, Activity: domain.Activity{State: domain.ActivityIdle}}
		if _, err := svc.TrackQueueInput(ctx, id, caller, "Started", m); err != nil {
			t.Fatal(err)
		}
		if begun, err := st.BeginCoordinationDispatch(ctx, id, tc.mode, tc.launch, time.Now()); err != nil || !begun {
			t.Fatal(begun, err)
		}
		if tc.mode == domain.SessionModeChat {
			st.turns[string(caller)+":"+m.ID] = domain.ConversationTurn{ID: "old-turn", State: domain.TurnStateCompleted}
		}
		if err := New(svc.d).Process(ctx, id); err != nil {
			t.Fatal(err)
		}
		w, _, err := st.GetCoordinationWork(ctx, id)
		if err != nil || w.Outcome != tc.outcome || len(msg.deliveries) != 0 || (tc.mode == domain.SessionModeChat) != (w.TargetTurnID == "old-turn") {
			t.Fatal("lost or repeated the previous delivery", w, err)
		}
	}
}
