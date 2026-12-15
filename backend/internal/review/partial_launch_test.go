package review

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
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

type cancelledPanelRuntime struct {
	fakeRuntime
	created, destroyed atomic.Int32
	cancel             context.CancelFunc
}

func (r *cancelledPanelRuntime) Create(_ context.Context, cfg ports.RuntimeConfig) (ports.RuntimeHandle, error) {
	// Both members must reach Create before cancellation can interrupt readiness.
	if r.created.Add(1) == 2 {
		r.cancel()
	}
	return ports.RuntimeHandle{ID: ports.NativePTYHandlePrefix + string(cfg.SessionID)}, nil
}

func (r *cancelledPanelRuntime) Destroy(ctx context.Context, h ports.RuntimeHandle) error {
	if strings.HasPrefix(h.ID, ports.NativePTYHandlePrefix) && ctx.Err() == nil {
		r.destroyed.Add(1)
	}
	return ctx.Err()
}

func TestCancelledPanelReadinessSettlesAllFailedReports(t *testing.T) {
	store := newSQLiteReviewStore(t)
	worker := liveWorker()
	worker.Mode = domain.SessionModeChat
	worker.ReviewerHarness = domain.ReviewerKimi
	seedReviewWorker(t, store, worker)
	executable, err := os.Executable()
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	rt := &cancelledPanelRuntime{cancel: cancel}
	adapter := &fakeReviewerWithLaunchSpec{spec: ports.ReviewCommandSpec{Argv: []string{executable}, InitialMessage: "task"}, hints: ports.PromptReadinessHints{InitialDelay: time.Minute}}
	roster := []domain.ReviewerConfig{{Harness: domain.ReviewerKimi, AgentConfig: domain.AgentConfig{Model: "support"}}}
	engine := New(Deps{Store: store, Sessions: fakeSessions{rec: worker, ok: true}, PRs: prAt("sha1"), Projects: fakeProjects{cfg: domain.ProjectConfig{AdditionalReviewers: roster}}, Launcher: newTestLauncher(t, adapter, rt)})
	_, err = engine.TriggerWithOptions(ctx, worker.ID, TriggerOptions{})
	require.ErrorIs(t, err, context.Canceled)
	require.EqualValues(t, 2, rt.destroyed.Load())
	require.NoError(t, engine.ReconcileReviewPanels(t.Context()))
	runs, err := store.ListReviewRunsBySession(t.Context(), worker.ID)
	require.NoError(t, err)
	require.Len(t, runs, 3)
	for _, run := range runs {
		require.Equal(t, domain.ReviewRunFailed, run.Status, "run %s parent %s", run.ID, run.ParentRunID)
	}
	reason, err := store.DaemonUpdateBlocker(t.Context())
	require.NoError(t, err)
	require.Empty(t, reason)
}

type deferredMessageLauncher struct {
	fakeLauncher
	cancelled bool
	bounded   bool
}

func (l *deferredMessageLauncher) Destroy(ctx context.Context, handle string) error {
	if handle == l.handle && l.destroyCalls == 1 {
		l.cancelled = ctx.Err() != nil
		_, l.bounded = ctx.Deadline()
	}
	return l.fakeLauncher.Destroy(ctx, handle)
}

func TestTriggerFailedDeferredReviewerNotificationAfterCancellation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		stopErr error
	}{{"confirmed", nil}, {"retry", errors.New("stop unconfirmed")}} {
		t.Run(tc.name, func(t *testing.T) {
			store := newSQLiteReviewStore(t)
			worker := liveWorker()
			worker.Mode = domain.SessionModeChat
			worker.ReviewerHarness = domain.ReviewerCodex
			seedReviewWorker(t, store, worker)
			now := time.Now().UTC()
			old := domain.Review{ID: "rev-1", SessionID: worker.ID, ProjectID: worker.ProjectID, Harness: worker.ReviewerHarness, ReviewerLaunchID: "old-chat",
				ReviewerHandleID: "review-chat:rev-1", AgentSessionID: "conv-1", InterfaceMode: domain.ReviewerInterfaceChat,
				ProviderConversationID: "conv-1", ControllerGeneration: "generation-1", ReviewerActivityState: domain.ActivityActive, CreatedAt: now, UpdatedAt: now}
			require.NoError(t, store.UpsertReview(t.Context(), old))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			launcher := &deferredMessageLauncher{fakeLauncher: fakeLauncher{interfaceMode: domain.ReviewerInterfaceChat, alive: true, handle: "ptyhost-v1:review-mer-1",
				notifyErr: errors.New("replacement prompt failed"), destroyErr: tc.stopErr, destroyErrCall: 2, onNotify: func(string, LaunchSpec) { cancel() }}}
			engine := newEngineForTest(store, fakeSessions{rec: worker, ok: true}, prAt("sha1"), fakeProjects{}, launcher)
			_, err := triggerWithSourceAndMode(ctx, engine, worker.ID, old.Harness, domain.AgentConfig{}, domain.ReviewTriggerManual, domain.ReviewerInterfaceTUI)
			require.ErrorIs(t, err, launcher.notifyErr)
			require.NotErrorIs(t, err, domain.ErrTaskChanged)
			require.False(t, launcher.cancelled)
			require.True(t, launcher.bounded)
			if tc.stopErr != nil {
				require.ErrorIs(t, err, tc.stopErr)
			}
			saved, _, err := store.GetReviewByID(t.Context(), old.ID)
			require.NoError(t, err)
			if tc.stopErr == nil {
				require.Equal(t, old.InterfaceMode, saved.InterfaceMode)
				require.Equal(t, old.ProviderConversationID, saved.ProviderConversationID)
				require.Equal(t, old.ReviewerLaunchID, saved.ReviewerLaunchID)
			} else {
				require.Equal(t, launcher.handle, saved.ReviewerHandleID)
				require.Equal(t, launcher.launchID, saved.ReviewerLaunchID)
				require.Equal(t, domain.ReviewerInterfaceTUI, saved.InterfaceMode)
				terminals, err := store.DaemonUpdateTerminals(t.Context())
				require.NoError(t, err)
				require.Contains(t, terminals, launcher.handle)
				_, err = engine.TerminateReviewer(t.Context(), worker.ID, "retry")
				require.NoError(t, err)
				require.Equal(t, 3, launcher.destroyCalls)
				require.Equal(t, launcher.handle, launcher.destroyedHandle)
				saved, _, err = store.GetReviewByID(t.Context(), old.ID)
				require.NoError(t, err)
			}
			require.True(t, saved.RuntimeReleased())
			terminals, err := store.DaemonUpdateTerminals(t.Context())
			require.NoError(t, err)
			require.NotContains(t, terminals, launcher.handle)
			reason, err := store.DaemonUpdateBlocker(t.Context())
			require.NoError(t, err)
			require.Empty(t, reason)
		})
	}
}
