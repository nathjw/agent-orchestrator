package session

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
)

// asyncCommander behaves like an asynchronous Chat start: Spawn writes
// "provisioning" through the observer on the request goroutine and answers;
// the test then settles the start the way the background goroutine would.
type asyncCommander struct {
	*fakeCommander
	observer sessionmanager.ProvisionObserver
	clock    *fakeClock
	answerIn time.Duration
	// afterAsync is work between the provisioning write and the answer
	// (attachments, the queued prompt).
	afterAsync time.Duration
	// settleDuringSpawn settles the start before Spawn answers (a fast start).
	settleDuringSpawn  domain.SessionProvisionState
	spawnErrAfterAsync error
}

func (a *asyncCommander) SetProvisionObserver(fn sessionmanager.ProvisionObserver) { a.observer = fn }

func (a *asyncCommander) Spawn(ctx context.Context, cfg ports.SpawnConfig) (domain.SessionRecord, int, int, error) {
	rec := domain.SessionRecord{ID: "chat-1", ProjectID: cfg.ProjectID, Kind: cfg.Kind, Harness: cfg.Harness, ProvisionState: domain.SessionProvisionProvisioning}
	a.clock.advance(a.answerIn)
	a.observer(ctx, rec, domain.SessionProvisionProvisioning, nil)
	if a.settleDuringSpawn != "" {
		a.observer(context.Background(), rec, a.settleDuringSpawn, nil)
	}
	a.clock.advance(a.afterAsync)
	if a.spawnErrAfterAsync != nil {
		return domain.SessionRecord{}, 0, 0, a.spawnErrAfterAsync
	}
	return rec, 0, 0, nil
}

type fakeClock struct{ now time.Time }

func (c *fakeClock) advance(d time.Duration) { c.now = c.now.Add(d) }

func newAsyncSpawnService(t *testing.T) (*Service, *asyncCommander, *fakeStore) {
	t.Helper()
	clock := &fakeClock{now: time.Unix(1_700_000_000, 0)}
	cmd := &asyncCommander{fakeCommander: &fakeCommander{}, clock: clock, answerIn: 40 * time.Millisecond, afterAsync: 25 * time.Millisecond}
	st := newFakeStore()
	st.projects["mer"] = domain.ProjectRecord{ID: "mer"}
	svc := NewWithDeps(Deps{Manager: cmd, Store: st, Clock: func() time.Time { return clock.now }})
	return svc, cmd, st
}

func TestSessionReportsWhetherItsWorkspaceIsPublished(t *testing.T) {
	st := newFakeStore()
	st.sessions["starting"] = domain.SessionRecord{ID: "starting", ProjectID: "mer", ProvisionState: domain.SessionProvisionProvisioning}
	failed := domain.SessionRecord{ID: "failed-kept", ProjectID: "mer", ProvisionState: domain.SessionProvisionFailed}
	failed.Metadata.WorkspacePath = "/tmp/worktrees/failed-kept"
	st.sessions[failed.ID] = failed
	retry := domain.SessionRecord{ID: "agent-retry", ProjectID: "mer", ProvisionState: domain.SessionProvisionProvisioning,
		ProvisionSteps: []domain.SessionProvisionStep{{ID: domain.SessionProvisionStepAgent, Status: domain.SessionProvisionStepRunning}}}
	retry.Metadata.WorkspacePath = "/tmp/worktrees/agent-retry"
	st.sessions[retry.ID] = retry
	svc := NewWithDeps(Deps{Manager: &fakeCommander{}, Store: st})
	for id, want := range map[domain.SessionID]bool{"starting": false, "failed-kept": true, "agent-retry": true} {
		got, err := svc.Get(context.Background(), id)
		if err != nil {
			t.Fatalf("Get %s: %v", id, err)
		}
		if got.WorkspacePublished != want {
			t.Errorf("%s workspacePublished = %t, want %t", id, got.WorkspacePublished, want)
		}
	}
}

func TestAsyncSpawnEarlyOutcomesSettleLimiterOnce(t *testing.T) {
	for _, early := range []bool{false, true} {
		t.Run(fmt.Sprintf("settles-before-answer=%t", early), func(t *testing.T) {
			svc, cmd, _ := newAsyncSpawnService(t)
			cfg := ports.SpawnConfig{ProjectID: "mer", Kind: domain.KindWorker, Harness: domain.HarnessCodex, CreatedBy: domain.SessionCreatedByAutomation}
			if early {
				cmd.settleDuringSpawn = domain.SessionProvisionReady
			}
			cmd.spawnErrAfterAsync = sessionmanager.ErrUnsupportedModel
			for i := 0; i < 3; i++ {
				if _, _, _, err := svc.Spawn(t.Context(), cfg); err == nil {
					t.Fatal("expected spawn error")
				}
			}
			_, _, _, err := svc.Spawn(t.Context(), cfg)
			if early {
				if spawnCode(err) == "AUTO_SPAWN_PAUSED" {
					t.Fatal("settled success was counted as a failure")
				}
			} else if spawnCode(err) != "AUTO_SPAWN_PAUSED" {
				t.Fatalf("error = %v, want AUTO_SPAWN_PAUSED", err)
			}
			if len(svc.asyncSpawns.open) != 0 {
				t.Fatal("failed spawn left an asynchronous attempt")
			}
		})
	}
}
