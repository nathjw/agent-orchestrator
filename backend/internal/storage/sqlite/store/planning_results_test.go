package store_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

type planningEffects struct{}

func (planningEffects) Prepare(context.Context, domain.TaskWorkflow, domain.TaskCommand) (func(), error) {
	return func() {}, nil
}
func (planningEffects) StopMember(context.Context, domain.TaskOperation, domain.TaskStoppedMember) error {
	return nil
}

func planningSession(t *testing.T, s *sqlite.Store, project domain.ProjectID) domain.SessionRecord {
	t.Helper()
	rec, err := s.CreateSession(t.Context(), domain.SessionRecord{ProjectID: project, Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()}, Kind: domain.KindWorker, TaskType: domain.TaskPlanning, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityExited}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	return rec
}
func planningDelivery(t *testing.T, s *sqlite.Store, id domain.SessionID, refs ...domain.PlanningReference) domain.PlanningDelivery {
	t.Helper()
	return domain.PlanningDelivery{RequestID: "delivery", ExpectedRevision: taskWorkflow(t, s, id).Revision, Summary: "Planning results ready for acceptance", References: refs}
}
func TestPlanningArtifactDeliveryRestartAndNewCycle(t *testing.T) {
	dir := t.TempDir()
	s, err := sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	rec := planningSession(t, s, "")
	_, _, err = s.AddSessionArtifacts(t.Context(), rec.ID, []domain.SessionArtifactRegistration{{Path: "plan.md"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	wf := taskWorkflow(t, s, rec.ID)
	if wf.OutputReady {
		t.Fatal("registration inferred delivery")
	}
	_, _, err = s.BeginTaskOperation(t.Context(), rec.ID, "premature", domain.TaskComplete, "prs_settled", wf.Revision, time.Now())
	if !errors.Is(err, domain.ErrTaskDeliveryUnaccepted) {
		t.Fatalf("automatically accepted missing delivery: %v", err)
	}
	in := planningDelivery(t, s, rec.ID, domain.PlanningReference{Kind: "artifact", Reference: "plan.md"})
	wf, err = s.DeliverPlanningResult(t.Context(), rec.ID, in)
	if err != nil || !wf.OutputReady || wf.Lifecycle != domain.TaskOpen || len(wf.PlanningResults) != 1 {
		t.Fatalf("delivery: %+v %v", wf, err)
	}
	if wf.PlanningResults[0].References[0].ArtifactID == "" {
		t.Fatal("missing stable artifact identity")
	}
	if _, err = s.DeliverPlanningResult(t.Context(), rec.ID, in); err != nil {
		t.Fatal("exact retry", err)
	}
	changed := in
	changed.Summary = "different"
	if _, err = s.DeliverPlanningResult(t.Context(), rec.ID, changed); !errors.Is(err, domain.ErrTaskRequestConflict) {
		t.Fatal("conflicting retry", err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	wf = taskWorkflow(t, s, rec.ID)
	if !wf.OutputReady || len(wf.PlanningResults) != 1 {
		t.Fatal("lost result on restart", wf)
	}
	engine := taskworkflow.New(s, planningEffects{})
	for _, cmd := range []domain.TaskCommand{domain.TaskComplete, domain.TaskArchive, domain.TaskRestore, domain.TaskReopen} {
		wf = taskWorkflow(t, s, rec.ID)
		wf, err = engine.Run(t.Context(), taskworkflow.Request{TaskID: rec.ID, RequestID: string(cmd), Command: cmd, Reason: "accepted", ExpectedRevision: wf.Revision})
		if err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
		if wf.OutputReady != (cmd != domain.TaskReopen) {
			t.Fatalf("%s readiness: %+v", cmd, wf)
		}
	}
	if wf.PlanningResults[0].Current {
		t.Fatal("reopen retained current delivery")
	}
	_, _, err = s.BeginTaskOperation(t.Context(), rec.ID, "stale-accept", domain.TaskComplete, "prs_settled", wf.Revision, time.Now())
	if !errors.Is(err, domain.ErrTaskDeliveryUnaccepted) {
		t.Fatal("old result accepted", err)
	}
	in = planningDelivery(t, s, rec.ID, domain.PlanningReference{Kind: "artifact", Reference: "plan.md"})
	in.RequestID = "new-cycle"
	if wf, err = s.DeliverPlanningResult(t.Context(), rec.ID, in); err != nil || !wf.OutputReady || len(wf.PlanningResults) != 2 {
		t.Fatalf("new cycle: %+v %v", wf, err)
	}
}

func TestPlanningReferencesRequireOwnedExplicitEvidence(t *testing.T) {
	s, p := queueFixture(t)
	rec := planningSession(t, s, p)
	other := planningSession(t, s, p)
	_, _, err := s.AddSessionArtifacts(t.Context(), other.ID, []domain.SessionArtifactRegistration{{Path: "foreign.md"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	draft, err := s.CreateWorkQueueItem(t.Context(), domain.WorkQueueItem{ID: "proposal", ProjectID: p, LaneID: "lane-a", Prompt: "Proposed work", Settings: queueSettings(), Draft: true, RaisedByAgent: &domain.WorkQueueAgent{SessionID: rec.ID}, CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []domain.PlanningReference{{Kind: "artifact", Reference: "missing.md"}, {Kind: "artifact", SessionID: other.ID, Reference: "foreign.md"}, {Kind: "response", Reference: "missing"}, {Kind: "proposal", Reference: "missing"}} {
		_, err = s.DeliverPlanningResult(t.Context(), rec.ID, planningDelivery(t, s, rec.ID, ref))
		if !errors.Is(err, domain.ErrPlanningResultInvalid) {
			t.Fatalf("accepted invalid %+v: %v", ref, err)
		}
	}
	wf, err := s.DeliverPlanningResult(t.Context(), rec.ID, planningDelivery(t, s, rec.ID, domain.PlanningReference{Kind: "proposal", Reference: draft.ID}))
	if err != nil || !wf.OutputReady {
		t.Fatal(wf, err)
	}
	saved := readQueueItem(t, s, draft.ID)
	if !saved.Draft || saved.State != "pending" || saved.RaisedByAgent.SessionID != rec.ID {
		t.Fatal("delivery executed or lost attribution", saved)
	}
	enableQueue(t, s, p)
	if _, claimed, err := s.ClaimWorkQueueItem(t.Context(), p, "attempt", "dispatch", time.Now()); err != nil || claimed {
		t.Fatal("draft approval bypass", claimed, err)
	}
}

func TestPlanningConversationDeliveryRequiresCompletedAssistantResponse(t *testing.T) {
	for _, state := range []domain.TurnState{domain.TurnStateCompleted, domain.TurnStateCancelled, domain.TurnStateFailed} {
		t.Run(string(state), func(t *testing.T) {
			s := newTestStore(t)
			rec, err := s.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindWorker, TaskType: domain.TaskPlanning, Mode: domain.SessionModeChat, CreatedAt: time.Now(), UpdatedAt: time.Now()})
			if err != nil {
				t.Fatal(err)
			}
			conv, err := s.CreateConversation(t.Context(), "conversation", domain.ConversationScopeSession, "", rec.ID, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if err = s.ClaimChatControllerGeneration(t.Context(), rec.ID, "generation"); err != nil {
				t.Fatal(err)
			}
			_, err = s.AppendUserMessage(t.Context(), conv.ID, rec.ID, "generation", domain.ConversationMessage{ID: "question", Origin: domain.MessageOriginHuman, Text: "Explore alternatives"}, "turn", time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if err = s.BindTurnToProvider(t.Context(), "turn", "provider-turn", time.Now()); err != nil {
				t.Fatal(err)
			}
			if err = s.SettleAssistantMessage(t.Context(), conv.ID, "response", "provider-turn", "Findings: use the existing queue", "response", "", time.Now()); err != nil {
				t.Fatal(err)
			}
			if taskWorkflow(t, s, rec.ID).OutputReady {
				t.Fatal("assistant output inferred delivery")
			}
			_, err = s.DeliverPlanningResult(t.Context(), rec.ID, planningDelivery(t, s, rec.ID, domain.PlanningReference{Kind: "response", Reference: "response"}))
			if !errors.Is(err, domain.ErrPlanningResultInvalid) {
				t.Fatal("running turn accepted", err)
			}
			if err = s.SettleTurn(t.Context(), conv.ID, "provider-turn", state, "", time.Now()); err != nil {
				t.Fatal(err)
			}
			_, err = s.DeliverPlanningResult(t.Context(), rec.ID, planningDelivery(t, s, rec.ID, domain.PlanningReference{Kind: "response", Reference: "question"}))
			if !errors.Is(err, domain.ErrPlanningResultInvalid) {
				t.Fatal("question accepted", err)
			}
			wf, err := s.DeliverPlanningResult(t.Context(), rec.ID, planningDelivery(t, s, rec.ID, domain.PlanningReference{Kind: "response", Reference: "response"}))
			if state != domain.TurnStateCompleted {
				if !errors.Is(err, domain.ErrPlanningResultInvalid) {
					t.Fatal("failed attempt delivered", err)
				}
				return
			}
			if err != nil || !wf.OutputReady {
				t.Fatal(wf, err)
			}
			ref := wf.PlanningResults[0].References[0]
			if ref.ConversationID != conv.ID || ref.TurnID != "turn" || ref.SessionID != rec.ID {
				t.Fatal("missing attribution", ref)
			}
		})
	}
}

func TestPlanningDeliveryAndAcceptanceRespectHolds(t *testing.T) {
	for _, hold := range []string{"pause", "child lock", "cost", "pending message"} {
		t.Run(hold, func(t *testing.T) {
			s := newTestStore(t)
			rec := planningSession(t, s, "")
			_, _, err := s.AddSessionArtifacts(t.Context(), rec.ID, []domain.SessionArtifactRegistration{{Path: "plan.md"}}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.DeliverPlanningResult(t.Context(), rec.ID, planningDelivery(t, s, rec.ID, domain.PlanningReference{Kind: "artifact", Reference: "plan.md"})); err != nil {
				t.Fatal(err)
			}
			expected := domain.ErrTaskUnsettled
			switch hold {
			case "pause":
				_, err = s.ReserveCooperativePause(t.Context(), domain.CooperativePause{ID: "hold", CallerSessionID: "requester", TargetSessionID: rec.ID, Checkpoint: "Before delivery", Reason: "Wait", CreatedAt: time.Now()})
			case "child lock":
				var child domain.SessionRecord
				child, err = s.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindTaskAgent, TaskParentID: rec.ID, Activity: domain.Activity{State: domain.ActivityExited}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
				if err == nil {
					err = s.SetTaskAgentState(t.Context(), child.ID, true, false, time.Now())
				}
			case "cost":
				limit := int64(0)
				_, err = s.SetTaskCostLimit(t.Context(), rec.ID, &limit)
				expected = domain.ErrTaskCostLimitReached
			case "pending message":
				var conv domain.ConversationRecord
				conv, err = s.CreateConversation(t.Context(), "pending-conv", domain.ConversationScopeSession, "", rec.ID, time.Now())
				if err == nil {
					err = s.ClaimChatControllerGeneration(t.Context(), rec.ID, "generation")
				}
				if err == nil {
					_, err = s.AppendUserMessage(t.Context(), conv.ID, rec.ID, "generation", domain.ConversationMessage{ID: "pending", Origin: domain.MessageOriginHuman, Text: "Additional work"}, "pending-turn", time.Now())
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			wf := taskWorkflow(t, s, rec.ID)
			_, _, err = s.BeginTaskOperation(t.Context(), rec.ID, "accept", domain.TaskComplete, "accepted", wf.Revision, time.Now())
			if !errors.Is(err, expected) {
				t.Fatalf("%s accepted: %v", hold, err)
			}
			if hold != "pending message" {
				in := planningDelivery(t, s, rec.ID, domain.PlanningReference{Kind: "artifact", Reference: "plan.md"})
				in.RequestID = "second"
				if _, err = s.DeliverPlanningResult(t.Context(), rec.ID, in); !errors.Is(err, expected) {
					t.Fatalf("%s delivery bypassed: %v", hold, err)
				}
			}
		})
	}
}

func TestPlanningManualAcceptanceWithoutDelivery(t *testing.T) {
	for _, registered := range []bool{false, true} {
		name := "no output"
		if registered {
			name = "registered artifact"
		}
		t.Run(name, func(t *testing.T) {
			s := newTestStore(t)
			rec := planningSession(t, s, "")
			if registered {
				if _, _, err := s.AddSessionArtifacts(t.Context(), rec.ID, []domain.SessionArtifactRegistration{{Path: "plan.md"}}, time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			engine := taskworkflow.New(s, planningEffects{})
			for i, command := range []domain.TaskCommand{domain.TaskComplete, domain.TaskReopen, domain.TaskComplete} {
				wf := taskWorkflow(t, s, rec.ID)
				request := taskworkflow.Request{TaskID: rec.ID, RequestID: fmt.Sprintf("acceptance-%d", i), Command: command, Reason: "accepted", ExpectedRevision: wf.Revision}
				got, err := engine.Run(t.Context(), request)
				if err != nil {
					t.Fatal(err)
				}
				if got.OutputReady || len(got.PlanningResults) != 0 {
					t.Fatalf("manual acceptance invented delivery: %+v", got)
				}
				if command == domain.TaskComplete {
					if got.Lifecycle != domain.TaskCompleted || got.CompletionReason != "accepted" || got.CompletedAt == nil {
						t.Fatalf("acceptance not saved: %+v", got)
					}
					if _, err := engine.Run(t.Context(), request); err != nil {
						t.Fatalf("exact acceptance retry: %v", err)
					}
				}
			}
		})
	}
}
