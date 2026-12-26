package workqueue

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

// These fixtures have no runtime and are already exited before each command.
type planningCompletionEffects struct{ historyRestoreEffects }

func (planningCompletionEffects) StopMember(context.Context, domain.TaskOperation, domain.TaskStoppedMember) error {
	return nil
}

func TestPlanningReadyPreservesAcceptanceAcrossArchive(t *testing.T) {
	for _, tc := range []struct {
		name     string
		commands []domain.TaskCommand
		deliver  bool
		want     bool
	}{
		{"complete then archive", []domain.TaskCommand{domain.TaskComplete, domain.TaskArchive}, true, true},
		{"manual acceptance then archive", []domain.TaskCommand{domain.TaskComplete, domain.TaskArchive}, false, true},
		{"archive unfinished", []domain.TaskCommand{domain.TaskStopAndArchive}, true, false},
		{"reopen then archive", []domain.TaskCommand{domain.TaskComplete, domain.TaskReopen, domain.TaskStopAndArchive}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := sqlitetest.MustOpen(t)
			lead, err := st.CreateSession(t.Context(), domain.SessionRecord{
				Kind: domain.KindWorker, TaskType: domain.TaskPlanning, Mode: domain.SessionModeTUI,
				Activity: domain.Activity{State: domain.ActivityExited}, CreatedAt: time.Now(), UpdatedAt: time.Now(),
			})
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = st.AddSessionArtifacts(t.Context(), lead.ID, []domain.SessionArtifactRegistration{{Path: "plan.md"}}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			wf, _, err := st.GetTaskWorkflow(t.Context(), lead.ID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.deliver {
				_, err = st.DeliverPlanningResult(t.Context(), lead.ID, domain.PlanningDelivery{RequestID: "deliver", ExpectedRevision: wf.Revision, Summary: "Plan ready", References: []domain.PlanningReference{{Kind: "artifact", Reference: "plan.md"}}})
				if err != nil {
					t.Fatal(err)
				}
			}
			engine := taskworkflow.New(st, planningCompletionEffects{})
			for _, command := range tc.commands {
				workflow, found, err := st.GetTaskWorkflow(t.Context(), lead.ID)
				if err != nil || !found {
					t.Fatalf("workflow: found=%v err=%v", found, err)
				}
				_, err = engine.Run(t.Context(), taskworkflow.Request{TaskID: lead.ID, RequestID: string(command), Command: command, Reason: "accepted", ExpectedRevision: workflow.Revision})
				if err != nil {
					t.Fatalf("%s: %v", command, err)
				}
			}
			// The queue first observes the task after archive, using only saved facts.
			lead, _, err = st.GetSession(t.Context(), lead.ID)
			if err != nil || lead.TaskLifecycle != domain.TaskArchived {
				t.Fatalf("archived lead: %+v err=%v", lead, err)
			}
			runtime := SessionRuntime{Store: st, Sessions: readySessions{task: domain.Session{SessionRecord: lead}}}
			item := domain.WorkQueueItem{ID: "planning-item", LeadSessionID: lead.ID, Settings: domain.WorkQueueSettings{TaskType: domain.TaskPlanning}}
			if ready, err := runtime.Ready(t.Context(), item); err != nil || ready != tc.want {
				t.Fatalf("Ready=%v want=%v err=%v", ready, tc.want, err)
			}
			if ready, err := runtime.MergeReady(t.Context(), item); err != nil || ready {
				t.Fatalf("planning became merge eligible: ready=%v err=%v", ready, err)
			}
		})
	}
}

func TestPlanningAcceptedDeliveryReleasesQueueWithoutPR(t *testing.T) {
	for _, deliver := range []bool{false, true} {
		name := "manual acceptance without delivery"
		if deliver {
			name = "delivered result"
		}
		t.Run(name, func(t *testing.T) { testPlanningAcceptanceReleasesQueue(t, deliver) })
	}
}

func testPlanningAcceptanceReleasesQueue(t *testing.T, deliver bool) {
	s, st, base := fixture(t)
	settings := settingsFixture()
	settings.TaskType = domain.TaskPlanning
	settings.Mode = domain.SessionModeTUI
	settings.RequestedOutput = "plan"
	research, err := s.AddLaneWithConcurrency(t.Context(), "p", "Research", 1)
	if err != nil {
		t.Fatal(err)
	}
	lane := research.ID
	item, err := s.Create(t.Context(), "p", ItemInput{Title: "Compare tile providers", ClientRequestID: "planning", LaneID: lane, Prompt: "Plan the next change", Settings: &settings})
	if err != nil {
		t.Fatal(err)
	}
	next, err := s.Create(t.Context(), "p", ItemInput{Title: "Validate trail licence terms", ClientRequestID: "licence", LaneID: lane, Prompt: "Check licences", DependencyIDs: []string{item.ID}})
	if err != nil {
		t.Fatal(err)
	}
	start(t, s)
	sweep(t, s, 6)
	item = read(t, s, item.ID)
	lead, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", ClientRequestID: "work:" + domain.WorkQueueLeadRequestID(item.ID), Kind: domain.KindWorker, TaskType: domain.TaskPlanning, Mode: domain.SessionModeTUI, ClientRequestCommitted: true, Activity: domain.Activity{State: domain.ActivityExited}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	item.LeadSessionID = lead.ID
	if err = st.UpdateWorkQueueItem(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	proposal, err := s.Raise(t.Context(), "p", lead.ID, AgentDraftInput{Title: "Tune map contrast", ClientRequestID: "contrast", Description: "Improve dark map legibility"})
	if err != nil {
		t.Fatal(err)
	}
	base.leads[item.ID] = lead
	workID := domain.WorkQueueLeadRequestID(item.ID)
	base.work[workID] = domain.CoordinationWork{ID: workID, TargetSessionID: lead.ID, Phase: "finished", Outcome: "completed"}
	runtime := SessionRuntime{Store: st, Sessions: &completionPauseSessions{followupSessions: &followupSessions{store: st}}}
	s.d.Runtime = reviewCompletionRuntime{fakeRuntime: base, real: runtime}
	_, _, err = st.AddSessionArtifacts(t.Context(), lead.ID, []domain.SessionArtifactRegistration{{Path: "plan.md"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 1)
	if read(t, s, item.ID).State == "completed" || read(t, s, next.ID).State != "pending" {
		t.Fatal("intermediate artifact released lane")
	}
	wf, _, err := st.GetTaskWorkflow(t.Context(), lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.SetWorkQueueRunning(t.Context(), "p", view(t, s).Queue.Revision, false, "ready", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err = st.DeliverPlanningResult(t.Context(), lead.ID, domain.PlanningDelivery{RequestID: "while-stopped", ExpectedRevision: wf.Revision, Summary: "Plan delivered", References: []domain.PlanningReference{{Kind: "artifact", Reference: "plan.md"}}}); !errors.Is(err, domain.ErrTaskUnsettled) {
		t.Fatalf("active stopped queue allowed delivery: %v", err)
	}
	if _, err = st.SetWorkQueueRunning(t.Context(), "p", view(t, s).Queue.Revision, true, "ready", time.Now()); err != nil {
		t.Fatal(err)
	}
	data := "Region,Size,Offline\nCedar Ridge,42 MB,Yes"
	_, _, err = st.AddSessionArtifacts(t.Context(), lead.ID, []domain.SessionArtifactRegistration{{Path: "coverage.csv"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	file, _, err := st.AppendSessionArtifactVersion(t.Context(), domain.SessionArtifactVersion{
		SessionID: lead.ID, Path: "coverage.csv", SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(data))),
		Size: int64(len(data)), ContentType: "text/csv", ModTime: time.Now(), CreatedAt: time.Now(),
	}, 2)
	if err != nil {
		t.Fatal(err)
	}
	wf, _, err = st.GetTaskWorkflow(t.Context(), lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	before := wf.Revision
	if deliver {
		_, err = st.DeliverPlanningResult(t.Context(), lead.ID, domain.PlanningDelivery{RequestID: "delivery", ExpectedRevision: wf.Revision, Summary: "Plan delivered", References: []domain.PlanningReference{
			{Kind: "artifact", Reference: file.Path, Version: file.Version, Fingerprint: file.SHA256}, {Kind: "proposal", Reference: proposal.ID},
		}})
		if err != nil {
			t.Fatal(err)
		}
	}
	engine := taskworkflow.New(st, planningCompletionEffects{})
	if deliver {
		if _, err := engine.Run(t.Context(), taskworkflow.Request{TaskID: lead.ID, RequestID: "stale", Command: domain.TaskComplete, Reason: "accepted", ExpectedRevision: before}); !errors.Is(err, domain.ErrTaskChanged) {
			t.Fatalf("stale acceptance: %v", err)
		}
	}
	for range 2 {
		wf, _, err = st.GetTaskWorkflow(t.Context(), lead.ID)
		if err != nil || wf.OutputReady != deliver || wf.Lifecycle != domain.TaskOpen {
			t.Fatalf("unexpected workflow after viewing: %+v %v", wf, err)
		}
		sweep(t, s, 1)
		if read(t, s, item.ID).State == "completed" || read(t, s, next.ID).State != "pending" {
			t.Fatal("viewing released the lane")
		}
	}
	if err := s.SetLanePaused(t.Context(), "p", lane, true); err != nil {
		t.Fatal(err)
	}
	request := taskworkflow.Request{TaskID: lead.ID, RequestID: "accept", Command: domain.TaskComplete, Reason: "accepted", ExpectedRevision: wf.Revision}
	accepted, err := engine.Run(t.Context(), request)
	if err != nil || accepted.CompletedAt == nil || accepted.CompletionReason != "accepted" {
		t.Fatalf("accept: %+v %v", accepted, err)
	}
	replay, err := engine.Run(t.Context(), request)
	if err != nil || replay.CompletedAt == nil || replay.Revision != accepted.Revision || !replay.CompletedAt.Equal(*accepted.CompletedAt) {
		t.Fatalf("lost response replay: %+v %v", replay, err)
	}
	if read(t, s, next.ID).State != "pending" {
		t.Fatal("completion itself admitted dependent work")
	}
	sweep(t, s, 2)
	if got := read(t, s, item.ID); got.State != "completed" || got.Outcome != "completed" {
		t.Fatal("accepted plan did not release lane", got)
	}
	if read(t, s, next.ID).State != "pending" {
		t.Fatal("acceptance bypassed lane pause")
	}
	if err := s.SetLanePaused(t.Context(), "p", lane, false); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 2)
	if got := read(t, s, next.ID); got.State != "in_progress" {
		t.Fatal("next assignment not admitted", got)
	}
	if got := read(t, s, proposal.ID); !got.Draft || got.Revision != proposal.Revision || got.State != "pending" {
		t.Fatal("accepting a plan changed a separate draft")
	}
	pending := false
	promoted, err := s.Edit(t.Context(), "p", proposal.ID, ItemInput{Title: proposal.Title, Prompt: proposal.Prompt, LaneID: proposal.LaneID, Draft: &pending, Revision: proposal.Revision})
	if err != nil || promoted.Draft {
		t.Fatalf("separate approval failed: %+v %v", promoted, err)
	}
	// Completed planning items no longer control execution of a reopened task.
	if _, err = s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
		t.Fatal(err)
	}
	record, found, err := st.GetSession(t.Context(), lead.ID)
	if err != nil || !found || !record.WorkQueueOwned || record.WorkQueueHeld {
		t.Fatalf("historical queue ownership: %+v %v", record, err)
	}
	wf, _, err = st.GetTaskWorkflow(t.Context(), lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	wf, err = taskworkflow.New(st, planningCompletionEffects{}).Run(t.Context(), taskworkflow.Request{TaskID: lead.ID, RequestID: "reopen", Command: domain.TaskReopen, ExpectedRevision: wf.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if deliver && (wf.OutputReady || len(wf.PlanningResults) != 1 || wf.PlanningResults[0].Current) {
		t.Fatal("reopen lost history or retained a current delivery")
	}
	wf, err = st.DeliverPlanningResult(t.Context(), lead.ID, domain.PlanningDelivery{RequestID: "second-cycle", ExpectedRevision: wf.Revision, Summary: "Revised plan", References: []domain.PlanningReference{{Kind: "artifact", Reference: "plan.md"}}})
	if err != nil {
		t.Fatalf("stopped historical queue blocked delivery: %v", err)
	}
	_, err = taskworkflow.New(st, planningCompletionEffects{}).Run(t.Context(), taskworkflow.Request{TaskID: lead.ID, RequestID: "accept-second", Command: domain.TaskComplete, Reason: "accepted", ExpectedRevision: wf.Revision})
	if err != nil {
		t.Fatalf("stopped historical queue blocked acceptance: %v", err)
	}
	if view(t, s).Queue.Running {
		t.Fatal("planning restarted the queue")
	}

}
