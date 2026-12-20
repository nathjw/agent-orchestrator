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
						require.Contains(t, owners, domain.ReviewConversationOwner(old.ID))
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
				require.NotContains(t, owners, domain.ReviewConversationOwner(old.ID))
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
	_, err = trigger(ctx, engine, worker.ID, domain.ReviewerDeepSeek, domain.AgentConfig{})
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
	worker.ReviewerHarness = domain.ReviewerDeepSeek
	seedReviewWorker(t, store, worker)
	executable, err := os.Executable()
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	rt := &cancelledPanelRuntime{cancel: cancel}
	adapter := &fakeReviewerWithLaunchSpec{spec: ports.ReviewCommandSpec{Argv: []string{executable}, InitialMessage: "task"}, hints: ports.PromptReadinessHints{InitialDelay: time.Minute}}
	roster := []domain.ReviewerConfig{{Harness: domain.ReviewerDeepSeek, AgentConfig: domain.AgentConfig{Model: "support"}}}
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

// replacementRuntime models a native host and its tmux fallback separately.
// Native creation is unavailable, so the replacement uses the bare handle.
// Only a live pane can fail shutdown, once, before a subsequent Stop retries.
type replacementRuntime struct {
	fakeRuntime
	live      map[string]bool
	created   string
	stopped   []string
	createErr error
	failStop  string
}

func (r *replacementRuntime) IsExactSupervisedProcessAlive(_ context.Context, h ports.RuntimeHandle, _ ports.SupervisedProcessRef) (bool, error) {
	return r.live[h.ID], nil
}
func (r *replacementRuntime) Create(_ context.Context, cfg ports.RuntimeConfig) (ports.RuntimeHandle, error) {
	if r.createErr != nil {
		if effect, ok := r.createErr.(ports.RuntimeEffectError); ok {
			r.live[effect.PossibleHandle().ID] = true
		}
		return ports.RuntimeHandle{}, r.createErr
	}
	id := string(cfg.SessionID)
	r.created = id
	r.live[id] = true
	return ports.RuntimeHandle{ID: id}, nil
}
func (r *replacementRuntime) Destroy(_ context.Context, h ports.RuntimeHandle) error {
	if r.live[h.ID] {
		if h.ID == r.failStop {
			r.failStop = ""
			return errors.New("pane shutdown unconfirmed")
		}
		r.stopped = append(r.stopped, h.ID)
		r.live[h.ID] = false
	}
	return nil
}
func (r *replacementRuntime) SendMessage(context.Context, ports.RuntimeHandle, string) error {
	return errors.New("replacement initial message failed")
}

type partialCreateError struct{ id string }

func (e partialCreateError) Error() string { return "pane cleanup failed" }
func (e partialCreateError) PossibleHandle() ports.RuntimeHandle {
	return ports.RuntimeHandle{ID: e.id}
}
func (partialCreateError) EffectOutcome() ports.RuntimeEffectOutcome {
	return ports.RuntimeEffectPossible
}
func (partialCreateError) CleanupOutcome() ports.RuntimeCleanupOutcome {
	return ports.RuntimeCleanupFailed
}

func TestFailedTUIConfigReplacementTracksDisplacedPane(t *testing.T) {
	const bare = "review-mer-1"
	const native = ports.NativePTYHandlePrefix + bare
	for _, tc := range []struct {
		name, oldHandle, head string
		createErr             error
		failStop              string
	}{
		{"unconfirmed native stop prevents fallback", native, "sha1", nil, native},
		{"native displaced before failed tmux fallback", native, "sha1", nil, ""},
		{"unconfirmed tmux fallback shutdown", native, "sha1", nil, bare},
		{"same handle displaced before delivery", bare, "sha1", nil, ""},
		{"same handle displaced before create failed", bare, "sha1", errors.New("create failed"), ""},
		{"same handle displaced on a newer head", bare, "sha2", nil, ""},
		{"same handle with uncertain create cleanup", bare, "sha1", partialCreateError{id: bare}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			store := newSQLiteReviewStore(t)
			worker := liveWorker()
			worker.Mode = domain.SessionModeChat
			worker.ReviewerHarness = domain.ReviewerClaudeCode
			worker.ReviewerConfig = domain.AgentConfig{Model: "old-model"}
			seedReviewWorker(t, store, worker)
			now := time.Now().UTC()
			old := domain.Review{ID: "old", SessionID: worker.ID, ProjectID: worker.ProjectID, Harness: worker.ReviewerHarness,
				InterfaceMode: domain.ReviewerInterfaceTUI, ReviewerHandleID: tc.oldHandle, ReviewerLaunchID: "old-launch", AgentSessionID: "old-session",
				ReviewerActivityState: domain.ActivityActive, AgentConfig: worker.ReviewerConfig, CreatedAt: now, UpdatedAt: now}
			if tc.failStop == native {
				old.ReviewerActivityState = domain.ActivityIdle
			}
			require.NoError(t, store.UpsertReview(ctx, old))
			run := domain.ReviewRun{ID: "existing", BatchID: "batch", ReviewID: old.ID, SessionID: worker.ID, Harness: old.Harness,
				PRURL: "https://github.com/o/r/pull/1", TargetSHA: "sha1", Status: domain.ReviewRunRunning, CreatedAt: now}
			require.NoError(t, store.InsertReviewRun(ctx, run))
			rt := &replacementRuntime{live: map[string]bool{tc.oldHandle: true}, createErr: tc.createErr, failStop: tc.failStop}
			exe, err := os.Executable()
			require.NoError(t, err)
			adapter := &fakeReviewerWithLaunchSpec{spec: ports.ReviewCommandSpec{Argv: []string{exe}, InitialMessage: "task"}}
			engine := newEngineForTest(store, fakeSessions{rec: worker, ok: true}, prAt(tc.head), fakeProjects{}, newTestLauncher(t, adapter, rt))
			_, err = trigger(ctx, engine, worker.ID, old.Harness, domain.AgentConfig{Model: "new-model"})
			switch {
			case tc.failStop == native:
				require.ErrorContains(t, err, "pane shutdown unconfirmed")
				require.Empty(t, rt.created)
			case tc.createErr != nil:
				require.ErrorIs(t, err, tc.createErr)
			default:
				require.ErrorContains(t, err, "replacement initial message failed")
				require.Equal(t, bare, rt.created)
				require.Equal(t, tc.failStop == bare, rt.live[bare])
				if tc.failStop == bare {
					require.ErrorContains(t, err, "pane shutdown unconfirmed")
				}
			}
			saved, _, err := store.GetReviewByID(ctx, old.ID)
			require.NoError(t, err)
			prior, found, err := store.GetReviewRun(ctx, run.ID)
			require.NoError(t, err)
			require.True(t, found)
			terminals, err := store.DaemonUpdateTerminals(ctx)
			require.NoError(t, err)
			if tc.failStop == bare {
				require.Equal(t, []string{native}, rt.stopped)
				require.Equal(t, domain.ActivityActive, saved.ReviewerActivityState)
			}
			if tc.failStop == native {
				require.True(t, rt.live[native])
				require.Equal(t, native, saved.ReviewerHandleID)
				require.Equal(t, old.ReviewerActivityState, saved.ReviewerActivityState)
				require.Equal(t, old.ReviewerLaunchID, saved.ReviewerLaunchID)
				require.Equal(t, old.AgentSessionID, saved.AgentSessionID)
				require.Equal(t, domain.ReviewRunRunning, prior.Status)
				require.Contains(t, terminals, native)
				_, err = engine.TerminateReviewer(ctx, worker.ID, "stop preserved reviewer")
				require.NoError(t, err)
				require.False(t, rt.live[native])
				require.Equal(t, []string{native}, rt.stopped)
			} else {
				require.False(t, rt.live[native], "native reviewer survived alongside tmux")
				require.Equal(t, domain.ReviewRunFailed, prior.Status)
				if rt.live[bare] {
					require.Equal(t, bare, saved.ReviewerHandleID)
					require.NotEmpty(t, saved.ReviewerLaunchID)
					require.NotEqual(t, old.ReviewerLaunchID, saved.ReviewerLaunchID)
					require.Contains(t, terminals, bare)
					_, err = engine.TerminateReviewer(ctx, worker.ID, "retry failed cleanup")
					require.NoError(t, err)
					require.False(t, rt.live[bare])
				} else {
					require.True(t, saved.RuntimeReleased())
					require.NotContains(t, terminals, bare)
				}
			}
			if tc.oldHandle == native && tc.failStop != native {
				require.Equal(t, []string{native, bare}, rt.stopped)
			}
			terminals, err = store.DaemonUpdateTerminals(ctx)
			require.NoError(t, err)
			require.NotContains(t, terminals, native)
			require.NotContains(t, terminals, bare)
			reason, err := store.DaemonUpdateBlocker(ctx)
			require.NoError(t, err)
			require.Empty(t, reason)
		})
	}
}
