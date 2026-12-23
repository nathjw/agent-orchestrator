package store_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/testenv"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func TestTaskTypePersistenceInheritanceAndMutationGuards(t *testing.T) {
	for _, typ := range []domain.TaskType{"", domain.TaskPlanning, domain.TaskPRReview} {
		t.Run(string(typ), func(t *testing.T) {
			s := newTestStore(t)
			seedProject(t, s, "p")
			rec := sampleRecord("p")
			rec.TaskType, rec.AutoInjectCI, rec.AutoInjectReview = typ, false, false
			parent, err := s.CreateSession(t.Context(), rec)
			if err != nil {
				t.Fatal(err)
			}
			if parent.TaskType != typ.WithDefault() {
				t.Fatalf("create type: %q", parent.TaskType)
			}
			rec.TaskType, rec.TaskParentID = "", parent.ID
			child, err := s.CreateSession(t.Context(), rec)
			if err != nil {
				t.Fatal(err)
			}
			for _, id := range []domain.SessionID{parent.ID, child.ID} {
				got, found, err := s.GetSession(t.Context(), id)
				if err != nil || !found || got.TaskType != typ.WithDefault() {
					t.Fatalf("get type: %+v %v", got, err)
				}
				if typ == "" {
					continue
				}
				for _, setter := range []func() error{
					func() error { _, e := s.SetSessionAutoReview(t.Context(), id, true, time.Now()); return e },
					func() error { _, e := s.SetSessionAutoInjectCI(t.Context(), id, true, time.Now()); return e },
					func() error { _, e := s.SetSessionAutoInjectReview(t.Context(), id, true, time.Now()); return e },
				} {
					if err := setter(); !errors.Is(err, domain.ErrTaskTypeIneligible) {
						t.Fatalf("setter bypass: %v", err)
					}
				}
			}
			if typ != "" {
				if _, err := s.SetTaskAutoMerge(t.Context(), parent.ID, true, 0); !errors.Is(err, domain.ErrTaskTypeIneligible) {
					t.Fatalf("auto merge bypass: %v", err)
				}
				parent.AutoInjectCI = true
				if err := s.UpdateSession(t.Context(), parent); !errors.Is(err, domain.ErrTaskTypeIneligible) {
					t.Fatalf("general update bypass: %v", err)
				}
				parent.AutoInjectCI = false
			}
			parent.TaskType = "invented"
			if err := s.UpdateSession(t.Context(), parent); err == nil {
				t.Fatal("in-place type conversion allowed")
			}
			rows, err := s.ListSessions(t.Context(), "p")
			if err != nil || len(rows) != 2 {
				t.Fatalf("list: %v %v", rows, err)
			}
			for _, row := range rows {
				if row.TaskType != typ.WithDefault() {
					t.Fatalf("list lost type: %+v", row)
				}
			}
		})
	}
}

func TestTaskTypeQueuePersistence(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, true)
	s, p := queueFixture(t)
	for _, typ := range []domain.TaskType{"", domain.TaskPlanning, domain.TaskPRReview} {
		settings := queueSettings()
		settings.TaskType = typ
		item, err := s.CreateWorkQueueItem(t.Context(), domain.WorkQueueItem{ID: string(typ.WithDefault()), CreationHash: "hash", ProjectID: p, LaneID: "lane-a", Prompt: "Brief", Settings: settings, CreatedAt: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		if got := readQueueItem(t, s, item.ID); got.Settings.TaskType != typ.WithDefault() {
			t.Fatalf("lost queue type: %+v", got)
		}
		if typ == "" {
			continue
		}
		item.Settings.AutoMerge = true
		if err := s.EditWorkQueueItem(t.Context(), item); err == nil {
			t.Fatal("invalid queue automation accepted")
		}
	}
}

func TestTaskTypeSurvivesStoreRestart(t *testing.T) {
	dir := t.TempDir()
	s, err := sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	rec := domain.SessionRecord{Kind: domain.KindWorker, TaskType: domain.TaskPRReview, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	rec, err = s.CreateSession(t.Context(), rec)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, found, err := s.GetSession(t.Context(), rec.ID)
	if err != nil || !found || got.TaskType != domain.TaskPRReview {
		t.Fatalf("restart lost type: %+v %v", got, err)
	}
}

func TestInitialReviewCreationIsAtomicAndRetryKeepsHead(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "p")
	rec := sampleRecord("p")
	rec.TaskType, rec.AutoInjectCI, rec.AutoInjectReview = domain.TaskPRReview, false, false
	rec.ClientRequestID, rec.ClientRequestHash = "review-create", "hash"
	archive := false
	rec.InitialReviewArchive = &archive
	rec.InitialReviewBrief = "Check cancellation races\n\nAttached files:\n- .ao/attachments/attachment-1.md"
	rec.InitialReviewPR = &domain.PullRequest{URL: "https://github.com/o/r/pull/7", Number: 7, HeadSHA: "original", Provider: "github", Host: "github.com", Repo: "o/r", SessionID: "someone-else"}
	created, fresh, err := s.CreateClientRequestSession(t.Context(), rec)
	if err != nil || !fresh {
		t.Fatal(created, fresh, err)
	}
	wf := taskWorkflow(t, s, created.ID)
	if wf.ReviewAutoArchiveOnMerge || wf.Lifecycle != domain.TaskOpen || len(wf.ReviewRequests) != 1 || wf.ReviewRequests[0].Brief != rec.InitialReviewBrief || wf.ReviewRequests[0].TargetSHA != "original" || wf.ReviewRequests[0].PR.SessionID != "" {
		t.Fatalf("lost initial workflow: %+v", wf)
	}
	rec.InitialReviewPR.HeadSHA = "new"
	again, fresh, err := s.CreateClientRequestSession(t.Context(), rec)
	if err != nil || fresh || again.ID != created.ID {
		t.Fatal(again, fresh, err)
	}
	wf = taskWorkflow(t, s, created.ID)
	if len(wf.ReviewRequests) != 1 || wf.ReviewRequests[0].TargetSHA != "original" {
		t.Fatal("retry replaced initial head", wf)
	}
	rec.ClientRequestID = "invalid-review"
	rec.InitialReviewPR.HeadSHA = ""
	if _, _, err = s.CreateClientRequestSession(t.Context(), rec); err == nil {
		t.Fatal("invalid target accepted")
	}
	if _, found, err := s.GetSessionByClientRequestID(t.Context(), rec.ClientRequestID); err != nil || found {
		t.Fatal("partial session persisted", found, err)
	}
}

func TestPreparedReviewKeepsWorkspaceAndInitialSettings(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "p")
	prepared := sampleRecord("p")
	prepared.IsTaskPreparation = true
	prep, err := s.CreateSession(t.Context(), prepared)
	if err != nil {
		t.Fatal(err)
	}
	rec := sampleRecord("p")
	rec.TaskType, rec.AutoInjectCI, rec.AutoInjectReview = domain.TaskPRReview, false, false
	rec.ReviewerHarness = domain.ReviewerCodex
	rec.ReviewerConfig = domain.AgentConfig{Model: "chosen", Effort: "high"}
	archive := false
	rec.InitialReviewArchive = &archive
	rec.InitialReviewPR = &domain.PullRequest{URL: "https://github.com/o/r/pull/7", Number: 7, HeadSHA: "head"}
	rec.InitialReviewBrief = "Check prepared attachments\n\nAttached files:\n- .ao/attachments/attachment-1.png"
	for i := range 2 {
		ok, err := s.PromoteTaskPreparation(t.Context(), prep.ID, rec)
		if err != nil || ok != (i == 0) {
			t.Fatal(ok, err)
		}
	}
	saved, found, err := s.GetSession(t.Context(), prep.ID)
	if err != nil || !found || saved.Metadata.WorkspacePath != prep.Metadata.WorkspacePath || saved.ReviewerHarness != domain.ReviewerCodex || saved.ReviewerConfig.Model != "chosen" {
		t.Fatal("lost preparation", saved, err)
	}
	wf := taskWorkflow(t, s, prep.ID)
	if wf.ReviewAutoArchiveOnMerge || len(wf.ReviewRequests) != 1 || wf.ReviewRequests[0].Brief != rec.InitialReviewBrief {
		t.Fatal("lost initial review", wf)
	}
}

func TestSwitchToImplementationKeepsTaskAndHistory(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	seedProject(t, s, "p")
	rec := sampleRecord("p")
	rec.TaskType, rec.AutoInjectCI, rec.AutoInjectReview = domain.TaskPlanning, false, false
	rec.RequestedOutput, rec.Activity.State = "plan", domain.ActivityWaitingInput
	rec.Metadata.Prompt = "Design the workflow"
	root, err := s.CreateSession(ctx, rec)
	if err != nil {
		t.Fatal(err)
	}
	rec.TaskParentID, rec.Activity.State = root.ID, domain.ActivityIdle
	child, err := s.CreateSession(ctx, rec)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddSessionArtifacts(ctx, root.ID, []domain.SessionArtifactRegistration{{Path: "plan.md"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	input := planningDelivery(t, s, root.ID, domain.PlanningReference{Kind: "artifact", Reference: "plan.md"})
	before, err := s.DeliverPlanningResult(ctx, root.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SwitchToImplementation(ctx, child.ID, before.Revision); !errors.Is(err, domain.ErrTaskTypeIneligible) {
		t.Fatal("child changed workflow", err)
	}
	if err := s.SwitchToImplementation(ctx, root.ID, before.Revision+1); !errors.Is(err, domain.ErrTaskChanged) {
		t.Fatal("stale revision", err)
	}
	if err := s.SwitchToImplementation(ctx, root.ID, before.Revision); err != nil {
		t.Fatal(err)
	}
	after := taskWorkflow(t, s, root.ID)
	if after.Lifecycle != domain.TaskOpen || after.Epoch != before.Epoch+1 || after.Revision <= before.Revision || after.OutputReady || len(after.PlanningResults) != 1 || after.PlanningResults[0].ID != before.PlanningResults[0].ID || after.PlanningResults[0].Current {
		t.Fatalf("workflow: %+v", after)
	}
	for _, old := range []domain.SessionRecord{root, child} {
		got, found, err := s.GetSession(ctx, old.ID)
		if err != nil || !found || got.TaskType != domain.TaskImplementation || got.Metadata.Prompt != old.Metadata.Prompt || got.Metadata.WorkspacePath != old.Metadata.WorkspacePath || got.Activity.State != old.Activity.State || got.TaskParentID != old.TaskParentID || got.RequestedOutput != "" || got.AutoReviewEnabled || got.AutoInjectCI || got.AutoInjectReview {
			t.Fatalf("session: %+v %v", got, err)
		}
	}
	if err := s.SwitchToImplementation(ctx, root.ID, after.Revision); !errors.Is(err, domain.ErrTaskTypeIneligible) {
		t.Fatal("repeated switch", err)
	}
	input.RequestID = "new"
	if _, err := s.DeliverPlanningResult(ctx, root.ID, input); !errors.Is(err, domain.ErrTaskTypeIneligible) {
		t.Fatal("allowed planning delivery", err)
	}
	if _, err := s.SetSessionAutoReview(ctx, root.ID, true, time.Now()); err != nil {
		t.Fatal("auto review still blocked", err)
	}
	if _, err := s.SetTaskAutoMerge(ctx, root.ID, true, 0); err != nil {
		t.Fatal("auto merge still blocked", err)
	}
}

func TestSwitchToWorkflowAttachesWithoutAssignment(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	seedProject(t, s, "p")
	rec := sampleRecord("p")
	rec.TaskType, rec.AutoInjectCI, rec.AutoInjectReview = domain.TaskPlanning, false, false
	rec.Activity.State = domain.ActivityIdle
	rec.Metadata.Prompt = "old planning brief"
	root, err := s.CreateSession(ctx, rec)
	if err != nil {
		t.Fatal(err)
	}
	rec.TaskParentID = root.ID
	child, err := s.CreateSession(ctx, rec)
	if err != nil {
		t.Fatal(err)
	}
	before := taskWorkflow(t, s, root.ID)
	if err = s.SwitchWorkflow(ctx, root.ID, before.Revision, domain.ImplementationWorkflow); err != nil {
		t.Fatal(err)
	}
	after := taskWorkflow(t, s, root.ID)
	owner, err := s.WorkflowOwner(ctx, child.ID)
	if err != nil || !owner.Provisioned || owner.Root != string(root.ID) || owner.Assign || owner.Brief != "" || owner.Snapshot == "" || after.Executor != "engine" || after.Epoch != before.Epoch+1 {
		t.Fatal("invalid attachment", owner, err)
	}
	for _, id := range []domain.SessionID{root.ID, child.ID} {
		got, found, err := s.GetSession(ctx, id)
		if err != nil || !found || got.WorkflowRef != domain.ImplementationWorkflow || got.TaskType != domain.TaskImplementation {
			t.Fatal("missing saved workflow", id, err)
		}
	}
}

func TestSwitchToImplementationGuards(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	seedProject(t, s, "p")
	for _, tc := range []struct {
		name string
		want error
	}{
		{"busy", domain.ErrTaskUnsettled},
		{"review", domain.ErrTaskTypeIneligible},
		{"operation", domain.ErrTaskOperationActive},
		{"cost", domain.ErrTaskCostLimitReached},
		{"queue", domain.ErrWorkQueueConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := sampleRecord("p")
			rec.TaskType, rec.AutoInjectCI, rec.AutoInjectReview = domain.TaskPlanning, false, false
			rec.Activity.State = domain.ActivityExited
			switch tc.name {
			case "busy":
				rec.Activity.State = domain.ActivityActive
			case "review":
				rec.TaskType = domain.TaskPRReview
			case "queue":
				rec.ClientRequestID = "work:" + domain.WorkQueueLeadRequestID("item")
				if err := s.EnsureWorkQueue(ctx, "p", "lane", time.Now()); err != nil {
					t.Fatal(err)
				}
				settings := queueSettings()
				settings.TaskType = domain.TaskPlanning
				if _, err := s.CreateWorkQueueItem(ctx, domain.WorkQueueItem{ID: "item", CreationHash: "hash", ProjectID: "p", LaneID: "lane", Prompt: "Plan", Settings: settings, CreatedAt: time.Now()}); err != nil {
					t.Fatal(err)
				}
			}
			root, err := s.CreateSession(ctx, rec)
			if err != nil {
				t.Fatal(err)
			}
			switch tc.name {
			case "operation":
				if _, _, err := s.BeginTaskOperation(ctx, root.ID, "hold", domain.TaskHold, "", taskWorkflow(t, s, root.ID).Revision, time.Now()); err != nil {
					t.Fatal(err)
				}
			case "cost":
				limit := int64(0)
				if _, err := s.SetTaskCostLimit(ctx, root.ID, &limit); err != nil {
					t.Fatal(err)
				}
			}
			before := taskWorkflow(t, s, root.ID)
			if err := s.SwitchToImplementation(ctx, root.ID, before.Revision); !errors.Is(err, tc.want) {
				t.Fatalf("switch: %v, want %v", err, tc.want)
			}
			if after := taskWorkflow(t, s, root.ID); after.Revision != before.Revision {
				t.Fatal("mutated workflow", after)
			}
		})
	}
}

func TestSwitchWorkflowProviderProbeReleasesWriter(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux reader")
	}
	if _, err := os.Stat("/etc/claude-code"); !os.IsNotExist(err) {
		t.Skip("managed host")
	}
	s := newTestStore(t)
	ctx := t.Context()
	seedProject(t, s, "p")
	rec := sampleRecord("p")
	rec.TaskType, rec.AutoInjectCI, rec.AutoInjectReview = domain.TaskPlanning, false, false
	rec.Activity.State = domain.ActivityIdle
	root, err := s.CreateSession(ctx, rec)
	mustNoError(t, err)
	before := taskWorkflow(t, s, root.ID)
	dir := t.TempDir()
	for _, k := range []string{"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_BASE_URL", "AO_WORKFLOW_CLAUDE_CODE_PORT"} {
		t.Setenv(k, "")
	}
	t.Setenv("ANTHROPIC_API_KEY", "trial")
	t.Setenv("AO_WORKFLOW_CLAUDE_CODE_NATIVE", "1")
	t.Setenv("PATH", dir)
	t.Setenv("TRIAL_DIR", dir)
	// Return an unsupported CLI version so the test never probes an account.
	mustNoError(t, os.WriteFile(filepath.Join(dir, "claude"), []byte(`#!/bin/sh
: > "$TRIAL_DIR/started"
while [ ! -e "$TRIAL_DIR/release" ]; do /bin/sleep 0.01; done
echo 1.0.0
`), 0700))
	const ref = "team.probe@1"
	source := strings.Replace(workflow.Implementation, domain.ImplementationWorkflow, ref, 1)
	source = strings.Replace(source, "      - {emit: opened", `      - id: reader
        agent: specification-writer
        session: fresh
        prompt: "Write the plan."
        with: {brief: $in.prompt, files: $in.files, changes: ""}
        returns: Artifact
      - {emit: opened`, 1)
	_, err = s.EditWorkflow(ctx, "p", "publish", "", workflow.Definition{Ref: ref, Source: source, Presets: []workflow.Preset{{Role: "specification-writer", Harness: "claude-code", Model: "default", Effort: "default", Instructions: "write"}}})
	mustNoError(t, err)
	done := make(chan error, 1)
	go func() { done <- s.SwitchWorkflow(ctx, root.ID, before.Revision, ref) }()
	for {
		if _, err := os.Stat(filepath.Join(dir, "started")); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatal("probe did not start", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	write, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	err = s.SetHarnessCostSetting(write, domain.HarnessCodex, false)
	mustNoError(t, os.WriteFile(filepath.Join(dir, "release"), nil, 0600))
	if switchErr := <-done; switchErr == nil || !strings.Contains(switchErr.Error(), "version") {
		t.Fatal(switchErr)
	}
	mustNoError(t, err)
	if taskWorkflow(t, s, root.ID).Revision != before.Revision {
		t.Fatal("failed switch committed")
	}
}
