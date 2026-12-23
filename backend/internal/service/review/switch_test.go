package review

import (
	"context"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/codexops"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	reviewcore "github.com/aoagents/agent-orchestrator/backend/internal/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

type observedAccountGate struct {
	*codexops.Gate
	waiting chan struct{}
}

func (g *observedAccountGate) AcquireSharedWait(ctx context.Context) (func(), error) {
	close(g.waiting)
	return g.Gate.AcquireSharedWait(ctx)
}

type restoreLauncher struct {
	reviewcore.Launcher
	restored domain.ReviewerHarness
}

func (l *restoreLauncher) RestoreTerminal(_ context.Context, spec reviewcore.LaunchSpec) (reviewcore.LaunchResult, error) {
	l.restored = spec.Harness
	return reviewcore.LaunchResult{HandleID: "pane", LaunchID: spec.LaunchID}, nil
}

func (*restoreLauncher) Alive(context.Context, string, string) (bool, error) { return true, nil }

func TestSwitchReviewerClearWaitsForCodexAccount(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	now := time.Now().UTC()
	if err := st.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := st.EnsureWorkQueue(ctx, "p", "lane", now); err != nil {
		t.Fatal(err)
	}
	_, err := st.CreateWorkQueueItem(ctx, domain.WorkQueueItem{
		ID: "item", ProjectID: "p", LaneID: "lane", Prompt: "Implement", CreationHash: "item", CreatedAt: now,
		Settings: domain.WorkQueueSettings{
			Lead: domain.RoleOverride{Harness: domain.HarnessClaudeCode, AgentConfig: domain.AgentConfig{Model: "lead-model", Permissions: domain.PermissionModeAuto}},
			Mode: domain.SessionModeChat, AutoReview: true, AutoMerge: true,
			Reviewer: domain.ReviewerConfig{Harness: domain.ReviewerCodex},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	lead, err := st.CreateSession(ctx, domain.SessionRecord{
		ProjectID: "p", Kind: domain.KindWorker, Harness: domain.HarnessClaudeCode, Mode: domain.SessionModeTUI,
		ClientRequestID: "work:" + domain.WorkQueueLeadRequestID("item"), AutoReviewEnabled: true,
		ReviewerHarness: domain.ReviewerCodex, CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	// A prior Codex review can restore its controller when DeepSeek is cleared.
	if err := st.UpsertReview(ctx, domain.Review{ID: "previous", SessionID: lead.ID, ProjectID: "p", Harness: domain.ReviewerCodex, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	gate := &observedAccountGate{Gate: codexops.NewGate(), waiting: make(chan struct{})}
	launcher := &restoreLauncher{}
	engine := reviewcore.New(reviewcore.Deps{Store: st, Sessions: st, PRs: st, Projects: st, Launcher: launcher})
	svc := New(engine, st, WithCodexAccountOperationGate(gate))
	if _, err := svc.SwitchReviewer(ctx, lead.ID, domain.ReviewerDeepSeek, domain.AgentConfig{}); err != nil {
		t.Fatal(err)
	}
	lease, err := gate.AcquireExclusive(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	done := make(chan error, 1)
	go func() {
		_, err := svc.SwitchReviewer(ctx, lead.ID, "", domain.AgentConfig{})
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("switch completed during exclusive operation: restored=%q err=%v", launcher.restored, err)
	case <-gate.waiting:
	}
	current, found, err := st.GetSession(ctx, lead.ID)
	if err != nil || !found || current.ReviewerHarness != domain.ReviewerDeepSeek {
		t.Fatalf("preference changed before admission: %q %v", current.ReviewerHarness, err)
	}
	lease.Release()
	if err := <-done; err != nil || launcher.restored != domain.ReviewerCodex {
		t.Fatalf("restored=%q err=%v", launcher.restored, err)
	}
}
