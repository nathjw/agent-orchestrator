package workflow

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/scm"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func previewRoot(t *testing.T, assign bool) (*harness, *observedSessions) {
	t.Helper()
	h := fixture(t, implementation, false)
	l, err := flow.ResolveImplementation(implementation, "codex", "test", "default", "auto", false, false)
	must(t, err)
	l.Files = []domain.WorkflowInput{{Path: "proposal", Content: []byte("pinned")}}
	rec, fresh, err := h.Store.CreateClientRequestSession(h.ctx, domain.SessionRecord{
		ClientRequestID: "test-preview", ClientRequestHash: "hash", WorkflowRef: implementation, WorkflowLaunch: l,
		Kind: domain.KindWorker, ProjectID: "project", Harness: domain.HarnessCodex, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now,
	})
	must(t, err)
	if !fresh {
		t.Fatal("expected new session")
	}
	h.id.Root = rec.ID
	must(t, h.Store.ProvisionWorkflow(h.ctx, rec.ID, "test", assign))
	return h, &observedSessions{current: domain.Session{SessionRecord: rec}}
}

func TestLiveImplementationLaunchCommit(t *testing.T) {
	h, s := previewRoot(t, true)
	h.restart()
	rec, found, err := h.Store.GetSessionByClientRequestID(h.ctx, "test-preview")
	must(t, err)
	if !found || !rec.ClientRequestCommitted || rec.ID != h.id.Root {
		t.Fatal("provisioning and launch did not commit together")
	}
	lead := &leadReceiver{onInput: func() {}}
	for range 2 {
		host := liveHost(h, s, &reactionSink{}, &nativeLauncher{})
		host.Sessions = lead
		advanceLive(h, host)
		h.restart()
	}
	if lead.calls != 1 || h.view().State.Inputs["prompt"] != "test" {
		t.Fatal("lost or duplicated first turn", lead.calls)
	}
}

func runLiveTaskCommand(t *testing.T, h *harness, cmd domain.TaskCommand, reason string) {
	t.Helper()
	task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
	must(t, err)
	_, err = taskworkflow.New(h.Store, stopEffects{h: h}).Run(h.ctx, taskworkflow.Request{TaskID: h.id.Root, RequestID: string(cmd), ExpectedRevision: task.Revision, Command: cmd, Reason: reason})
	must(t, err)
}

func TestLiveImplementationDelete(t *testing.T) {
	h, s := previewRoot(t, true)
	host := liveHost(h, s, &reactionSink{}, &nativeLauncher{})
	host.Sessions = &leadReceiver{onInput: func() {}}
	advanceLive(h, host)
	advanceLive(h, host)
	runLiveTaskCommand(t, h, domain.TaskComplete, "accepted")
	advanceLive(h, host)
	runLiveTaskCommand(t, h, domain.TaskArchive, "")
	deleted, err := h.Store.DeleteTerminatedSession(h.ctx, h.id.Root)
	must(t, err)
	if !deleted {
		t.Fatal("archive not deleted")
	}
	if _, err = h.Store.WorkflowRun(h.ctx, h.id.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("retained run", err)
	}
}

func TestLiveImplementationDirectStatus(t *testing.T) {
	h, s := previewRoot(t, false)
	host := liveHost(h, s, &reactionSink{}, &nativeLauncher{})
	merger := &providerGuard{t: t}
	host.Merge.Runtime.Merger = merger
	policy, err := h.Store.SetTaskAutoMerge(h.ctx, h.id.Root, true, 0)
	must(t, err)
	s.current.PRs = []domain.PRFacts{{URL: "https://github.com/a/b/pull/1", Number: 1, HeadSHA: "A", Merged: true, Closed: true}}
	for _, want := range []string{"merged", "pending"} {
		must(t, host.Merge.Reconcile(h.ctx))
		saved, err := h.Store.TaskAutoMerge(h.ctx, h.id.Root)
		must(t, err)
		if saved.State != want || saved.Revision != policy.Revision || merger.calls != 0 {
			t.Fatal("wrong merge status or legacy dispatch", saved, merger.calls)
		}
		s.current.PRs = append(s.current.PRs, domain.PRFacts{URL: "https://github.com/a/b/pull/2", Number: 2, HeadSHA: "B"})
	}
}

type archiveReceiver struct {
	h     *harness
	calls int
}

func (a *archiveReceiver) ArchiveCompletedDelivery(ctx context.Context, id domain.SessionID) (bool, error) {
	task, _, err := a.h.Store.GetTaskWorkflow(ctx, id)
	if err != nil || task.Lifecycle != domain.TaskCompleted || task.CompletionReason != "prs_settled" {
		a.h.Fatal("premature archive", task, err)
	}
	a.calls++
	runLiveTaskCommand(a.h.T, a.h, domain.TaskArchive, "")
	return true, nil
}

func TestLiveImplementationArchiveAfterBusyMerge(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{true: "archive", false: "retain"}[enabled], func(t *testing.T) {
			h, s := previewRoot(t, false)
			host := liveHost(h, s, &reactionSink{}, &nativeLauncher{})
			var calls int
			host.Sessions = completionReceiver{calls: &calls, engine: taskworkflow.New(h.Store, stopEffects{h: h})}
			archive := &archiveReceiver{h: h}
			host.Lifecycle.SetCompletionTerminator(archive)
			activity := func(state domain.ActivityState) {
				_, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(r *domain.SessionRecord) (bool, error) {
					r.Activity.State = state
					r.TerminateOnPRMerge = enabled
					return true, nil
				})
				must(t, err)
			}
			activity(domain.ActivityActive)
			advanceLive(h, host)
			pr := domain.PullRequest{URL: "https://github.com/a/b/pull/1", Number: 1, SessionID: h.id.Root, HeadSHA: "A", Merged: true, Closed: true, UpdatedAt: h.now}
			s.current.PRs = []domain.PRFacts{{URL: pr.URL, HeadSHA: "A", Number: 1, Merged: true, Closed: true}}
			must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
			must(t, host.Lifecycle.ApplySCMObservation(h.ctx, h.id.Root, scm.RecordedObservation(pr, nil)))
			advanceLive(h, host)
			if archive.calls != 0 || calls != 0 {
				t.Fatal("closed busy lead")
			}
			activity(domain.ActivityIdle)
			h.now = h.now.Add(time.Minute)
			for range 5 {
				owners, err := h.Store.LiveWorkflows(h.ctx)
				must(t, err)
				for _, o := range owners {
					must(t, host.advance(h.ctx, o))
				}
			}
			if calls != 1 || archive.calls != map[bool]int{true: 1, false: 0}[enabled] {
				t.Fatal("completion and archive counts", calls, archive.calls)
			}
		})
	}
}
