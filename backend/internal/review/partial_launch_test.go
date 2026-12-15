package review

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type failedMessageRuntime struct {
	fakeRuntime
	handle  string
	stopErr error
	cancel  context.CancelFunc
}

func (r *failedMessageRuntime) Create(_ context.Context, cfg ports.RuntimeConfig) (ports.RuntimeHandle, error) {
	r.handle = "ptyhost-v1:" + string(cfg.SessionID)
	r.alive = true
	if r.cancel != nil {
		r.cancel()
	}
	return ports.RuntimeHandle{ID: r.handle}, nil
}
func (r *failedMessageRuntime) SendMessage(context.Context, ports.RuntimeHandle, string) error {
	return errors.New("initial message failed")
}
func (r *failedMessageRuntime) Destroy(ctx context.Context, h ports.RuntimeHandle) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if h.ID == r.handle {
		r.destroyed = h.ID
		if r.stopErr != nil {
			return r.stopErr
		}
		r.alive = false
	}
	return nil
}

type failedMessageChat struct {
	sqliteReviewChatController
	stopErr error
}

func (c failedMessageChat) StartReviewChat(ctx context.Context, cfg ReviewerChatStart) (LaunchResult, error) {
	ok, err := c.store.ClaimReviewChatController(ctx, cfg.ReviewID, "provider", "failed-generation", time.Now())
	if err != nil || !ok {
		return LaunchResult{}, errors.New("claim failed")
	}
	return LaunchResult{ControllerGeneration: "failed-generation", AgentSessionID: "provider", StopConfirmed: c.stopErr == nil}, errors.Join(errors.New("initial message failed"), c.stopErr)
}

func TestFailedRetriggerAfterRuntimeCreation(t *testing.T) {
	for _, mode := range []domain.ReviewerInterfaceMode{domain.ReviewerInterfaceTUI, domain.ReviewerInterfaceChat} {
		for _, outcome := range []string{"stopped", "unconfirmed"} {
			t.Run(string(mode)+"/"+outcome, func(t *testing.T) {
				ctx := t.Context()
				store := newSQLiteReviewStore(t)
				worker := liveWorker()
				worker.ReviewerHarness = domain.ReviewerCodex
				seedReviewWorker(t, store, worker)
				now := time.Now().UTC()
				old := domain.Review{ID: "retrigger", SessionID: worker.ID, ProjectID: worker.ProjectID, Harness: worker.ReviewerHarness,
					InterfaceMode: mode, ReviewerLaunchID: "stopped", ReviewerActivityState: domain.ActivityExited, CreatedAt: now, UpdatedAt: now}
				if mode == domain.ReviewerInterfaceChat {
					old.ProviderConversationID = "provider"
				}
				require.NoError(t, store.UpsertReview(ctx, old))
				rt := &failedMessageRuntime{}
				if outcome == "unconfirmed" {
					rt.stopErr = errors.New("shutdown unconfirmed")
				}
				executable, err := os.Executable()
				require.NoError(t, err)
				var adapter ports.Reviewer = &fakeReviewerWithLaunchSpec{spec: ports.ReviewCommandSpec{Argv: []string{executable}, InitialMessage: "task"}}
				if mode == domain.ReviewerInterfaceChat {
					adapter = chatReviewAdapter{}
				}
				chat := failedMessageChat{sqliteReviewChatController: sqliteReviewChatController{store: store}, stopErr: rt.stopErr}
				launcher := NewLauncher(singleReviewerResolver{reviewer: adapter}, rt, t.TempDir(), WithReviewerChat(chat))
				engine := newEngineForTest(store, fakeSessions{rec: worker, ok: true}, prAt("sha1"), fakeProjects{}, launcher)
				_, err = trigger(ctx, engine, worker.ID, old.Harness, domain.AgentConfig{})
				require.ErrorContains(t, err, "initial message failed")
				saved, _, err := store.GetReviewByID(ctx, old.ID)
				require.NoError(t, err)
				owners, err := store.DaemonUpdateChatOwners(ctx)
				require.NoError(t, err)
				terminals, err := store.DaemonUpdateTerminals(ctx)
				require.NoError(t, err)
				if mode == domain.ReviewerInterfaceTUI {
					require.NotEmpty(t, rt.handle)
					require.Equal(t, rt.handle, rt.destroyed)
					require.Equal(t, outcome == "unconfirmed", rt.alive)
				}
				if outcome == "unconfirmed" {
					require.False(t, saved.RuntimeReleased())
					require.NotEqual(t, old.ReviewerLaunchID, saved.ReviewerLaunchID)
					if mode == domain.ReviewerInterfaceTUI {
						require.Equal(t, rt.handle, saved.ReviewerHandleID)
						require.Contains(t, terminals, rt.handle)
					} else {
						require.Equal(t, "failed-generation", saved.ControllerGeneration)
						require.Contains(t, owners, domain.SessionID("review-"+old.ID))
					}
					rt.stopErr = nil
					_, err = engine.TerminateReviewer(ctx, worker.ID, "retry")
					require.NoError(t, err)
					require.False(t, rt.alive)
					saved, _, err = store.GetReviewByID(ctx, old.ID)
					require.NoError(t, err)
				} else {
					require.Equal(t, old.ReviewerLaunchID, saved.ReviewerLaunchID)
				}
				owners, err = store.DaemonUpdateChatOwners(ctx)
				require.NoError(t, err)
				require.NotContains(t, owners, domain.SessionID("review-"+old.ID))
				terminals, err = store.DaemonUpdateTerminals(ctx)
				require.NoError(t, err)
				require.NotContains(t, terminals, rt.handle)
				runs, err := store.ListReviewRunsBySession(ctx, worker.ID)
				require.NoError(t, err)
				require.Len(t, runs, 1)
				require.Equal(t, domain.ReviewRunFailed, runs[0].Status)
				require.True(t, saved.RuntimeReleased())
				require.False(t, saved.IsArchived)
				require.Equal(t, old.ProviderConversationID, saved.ProviderConversationID)
				reason, err := store.DaemonUpdateBlocker(ctx)
				require.NoError(t, err)
				require.NotEqual(t, "Review in progress", reason)
			})
		}
	}
}

func TestCancelledReviewerReadinessCleansUpCreatedPaneAndRun(t *testing.T) {
	store := newSQLiteReviewStore(t)
	worker := liveWorker()
	seedReviewWorker(t, store, worker)
	executable, err := os.Executable()
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	rt := &failedMessageRuntime{cancel: cancel}
	adapter := &fakeReviewerWithLaunchSpec{spec: ports.ReviewCommandSpec{Argv: []string{executable}, InitialMessage: "task"}, hints: ports.PromptReadinessHints{InitialDelay: time.Minute}}
	engine := newEngineForTest(store, fakeSessions{rec: worker, ok: true}, prAt("sha1"), fakeProjects{}, newTestLauncher(t, adapter, rt))
	_, err = trigger(ctx, engine, worker.ID, domain.ReviewerKimi, domain.AgentConfig{})
	require.ErrorIs(t, err, context.Canceled)
	require.NotEmpty(t, rt.handle)
	require.Equal(t, rt.handle, rt.destroyed)
	require.False(t, rt.alive)
	runs, err := store.ListReviewRunsBySession(t.Context(), worker.ID)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	require.Equal(t, domain.ReviewRunFailed, runs[0].Status)
}
