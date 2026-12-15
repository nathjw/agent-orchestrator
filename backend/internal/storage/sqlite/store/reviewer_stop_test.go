package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

type recoveryLauncher struct {
	review.Launcher
	live bool
	err  error
}

func (l recoveryLauncher) Alive(context.Context, string, string) (bool, error) { return l.live, l.err }
func (l recoveryLauncher) RetireIdleChat(context.Context, string) (bool, error) {
	return false, ports.ErrChatRecoveryInconclusive
}

func legacyReviewer(t *testing.T, s *sqlite.Store, mode domain.ReviewerInterfaceMode) (domain.SessionRecord, domain.Review) {
	t.Helper()
	ctx := t.Context()
	worker := sampleRecord("legacy")
	worker.Harness, worker.Mode = domain.HarnessDeepSeek, domain.SessionModeChat
	worker.Metadata.WorkspacePath = ""
	rec, err := s.CreateSession(ctx, worker)
	require.NoError(t, err)
	now := time.Now().UTC().Add(-time.Hour)
	r := domain.Review{ID: "review-" + string(rec.ID), SessionID: rec.ID, ProjectID: rec.ProjectID, Harness: domain.ReviewerDeepSeek,
		InterfaceMode: mode, AgentSessionID: "saved", ReviewerActivityState: domain.ActivityActive, ReviewerLaunchID: "launch", CreatedAt: now, UpdatedAt: now}
	if mode == domain.ReviewerInterfaceChat {
		r.ControllerGeneration = "generation"
		r.ProviderConversationID = "conversation"
	}
	require.NoError(t, s.UpsertReview(ctx, r))
	require.NoError(t, s.InsertReviewRun(ctx, domain.ReviewRun{ID: r.ID + "-failed", ReviewID: r.ID, SessionID: rec.ID, Harness: r.Harness,
		TriggerSource: domain.ReviewTriggerAuto, PRURL: "https://github.com/o/r/pull/1", TargetSHA: "head", Status: domain.ReviewRunFailed, Body: "interrupted", CreatedAt: now}))
	return rec, r
}

func TestStoppedReviewerStartupRequiresReceiptAndRuntimeEvidence(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	seedProject(t, s, "legacy")
	live, open := legacyReviewer(t, s, domain.ReviewerInterfaceChat)
	exited, missing := legacyReviewer(t, s, domain.ReviewerInterfaceChat)
	exited.Activity.State = domain.ActivityExited
	require.NoError(t, s.UpdateSession(ctx, exited))
	worker, chat := legacyReviewer(t, s, domain.ReviewerInterfaceChat)
	closed := archiveTaskFixture(t, s, worker)
	terminal, pane := legacyReviewer(t, s, domain.ReviewerInterfaceTUI)
	archiveTaskFixture(t, s, terminal)
	require.True(t, closed.IsTerminated)
	require.Equal(t, domain.TaskOpen, taskWorkflow(t, s, worker.ID).PreviousLifecycle)
	read := func(id string) domain.Review {
		r, ok, err := s.GetReviewByID(ctx, id)
		require.NoError(t, err)
		require.True(t, ok)
		return r
	}
	recoverRows := func(absent bool, launcher recoveryLauncher) {
		engine := review.New(review.Deps{Store: s, Sessions: s, Launcher: launcher, ChatHostAbsent: func(id string) bool { return absent && id == chat.ID }})
		require.NoError(t, engine.RecoverChatReviewers(ctx))
	}
	// A worker exit without a stopped-member receipt cannot retire its reviewer.
	require.ErrorIs(t, s.SettleReviewerStop(ctx, exited.ID, domain.ReviewerStop{Reviews: []domain.Review{missing}, RecoverTaskStop: true}, time.Now()), domain.ErrTaskChanged)
	recoverRows(false, recoveryLauncher{live: true})
	require.Equal(t, chat.ControllerGeneration, read(chat.ID).ControllerGeneration)
	require.Equal(t, domain.ActivityActive, read(pane.ID).ReviewerActivityState)
	recoverRows(true, recoveryLauncher{err: errors.New("unknown pane")})
	saved := read(chat.ID)
	require.True(t, saved.RuntimeReleased(), "%+v", saved)
	require.False(t, saved.IsArchived)
	require.Equal(t, chat.ProviderConversationID, saved.ProviderConversationID)
	require.Equal(t, chat.AgentSessionID, saved.AgentSessionID)
	require.Equal(t, domain.ActivityActive, read(pane.ID).ReviewerActivityState)
	terminals, err := s.DaemonUpdateTerminals(ctx)
	require.NoError(t, err)
	require.Contains(t, terminals, "review-"+string(terminal.ID))
	recoverRows(true, recoveryLauncher{})
	require.True(t, read(pane.ID).RuntimeReleased())
	terminals, err = s.DaemonUpdateTerminals(ctx)
	require.NoError(t, err)
	require.NotContains(t, terminals, "review-"+string(terminal.ID))
	recoverRows(true, recoveryLauncher{})
	require.Equal(t, saved, read(chat.ID))
	require.Equal(t, closed, reloadSessionRecord(t, s, worker.ID))
	require.Equal(t, open.ControllerGeneration, read(open.ID).ControllerGeneration)
	require.Equal(t, missing.ControllerGeneration, read(missing.ID).ControllerGeneration)
	require.Equal(t, domain.ActivityActive, reloadSessionRecord(t, s, live.ID).Activity.State)
	run, _, err := s.GetReviewRun(ctx, chat.ID+"-failed")
	require.NoError(t, err)
	require.Equal(t, domain.ReviewRunFailed, run.Status)
	require.Equal(t, "interrupted", run.Body)
}

func TestReviewerStopFencesReplacementAndLateHooks(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	seedProject(t, s, "legacy")
	worker, r := legacyReviewer(t, s, domain.ReviewerInterfaceChat)
	now := time.Now().UTC()
	stop := domain.ReviewerStop{Reviews: []domain.Review{r}}
	next := r
	next.ControllerGeneration = "new-controller"
	require.NoError(t, s.UpsertReview(ctx, next))
	require.ErrorIs(t, s.SettleReviewerStop(ctx, worker.ID, stop, now), domain.ErrTaskChanged)
	stop.Reviews[0] = next
	next.ReviewerLaunchID = "new-launch"
	require.NoError(t, s.UpsertReview(ctx, next))
	require.ErrorIs(t, s.SettleReviewerStop(ctx, worker.ID, stop, now), domain.ErrTaskChanged)
	stop.Reviews[0] = next
	_, err := s.UpdateReviewActivity(ctx, r.ID, domain.ActivityActive, "last-native", next.ReviewerLaunchID)
	require.NoError(t, err)
	require.NoError(t, s.SettleReviewerStop(ctx, worker.ID, stop, now))
	for _, launch := range []string{"", r.ReviewerLaunchID, next.ReviewerLaunchID} {
		updated, err := s.UpdateReviewActivity(ctx, r.ID, domain.ActivityActive, "late", launch)
		require.NoError(t, err)
		require.False(t, updated)
	}
	saved, _, err := s.GetReviewByID(ctx, r.ID)
	require.NoError(t, err)
	require.Equal(t, "last-native", saved.AgentSessionID)
	require.True(t, saved.RuntimeReleased())
	next.ReviewerLaunchID = "restored"
	require.NoError(t, s.UpsertReview(ctx, next))
	updated, err := s.UpdateReviewActivity(ctx, r.ID, domain.ActivityIdle, "restored-native", next.ReviewerLaunchID)
	require.NoError(t, err)
	require.True(t, updated)
}

func TestReviewerStopRollsBackPanelWhenOwnerChanges(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	seedProject(t, s, "legacy")
	worker, main := legacyReviewer(t, s, domain.ReviewerInterfaceChat)
	other := main
	other.ID, other.Slot, other.ReviewerLaunchID = "support", "report", "panel-launch"
	require.NoError(t, s.UpsertReview(ctx, other))
	run := domain.ReviewRun{ID: "replacement-pass", ReviewID: other.ID, SessionID: worker.ID, Harness: other.Harness, PRURL: "https://github.com/o/r/pull/1", TargetSHA: "next", Status: domain.ReviewRunRunning, CreatedAt: time.Now().UTC()}
	require.NoError(t, s.InsertReviewRun(ctx, run))
	stop := domain.ReviewerStop{Reviews: []domain.Review{main, other}, CancelRuns: []domain.ReviewRun{run}, Archive: true}
	other.ControllerGeneration = "replacement"
	require.NoError(t, s.UpsertReview(ctx, other))
	require.ErrorIs(t, s.SettleReviewerStop(ctx, worker.ID, stop, time.Now()), domain.ErrTaskChanged)
	for _, r := range []domain.Review{main, other} {
		saved, _, err := s.GetReviewByID(ctx, r.ID)
		require.NoError(t, err)
		require.False(t, saved.IsArchived)
		require.Equal(t, r.ControllerGeneration, saved.ControllerGeneration)
	}
	saved, _, err := s.GetReviewRun(ctx, run.ID)
	require.NoError(t, err)
	require.Equal(t, domain.ReviewRunRunning, saved.Status)
}

func TestLegacyTerminalStopRejectsLaunchlessHook(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	seedProject(t, s, "legacy")
	worker, r := legacyReviewer(t, s, domain.ReviewerInterfaceTUI)
	r.ReviewerLaunchID = ""
	r.ReviewerHandleID = "old-pane"
	ok, err := s.RestoreReviewLaunchState(ctx, r, time.Now())
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, s.SettleReviewerStop(ctx, worker.ID, domain.ReviewerStop{Reviews: []domain.Review{r}}, time.Now()))
	applied, err := s.UpdateReviewActivity(ctx, r.ID, domain.ActivityActive, "late", "")
	require.NoError(t, err)
	require.False(t, applied)
}

func TestFailedReviewerLaunchCannotRetireReplacement(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	seedProject(t, s, "legacy")
	worker, review := legacyReviewer(t, s, domain.ReviewerInterfaceChat)
	failed := domain.ReviewerLaunchFailure{InterfaceMode: review.InterfaceMode, ReviewID: review.ID, LaunchID: review.ReviewerLaunchID, HandleID: "review-chat:" + review.ID, ControllerGeneration: review.ControllerGeneration}
	for _, next := range []struct {
		mode               domain.ReviewerInterfaceMode
		launch, generation string
	}{
		{domain.ReviewerInterfaceChat, "launch", "other-generation"},
		{domain.ReviewerInterfaceChat, "other-launch", "generation"},
		{domain.ReviewerInterfaceTUI, "launch", "generation"},
	} {
		review.InterfaceMode, review.ReviewerLaunchID, review.ControllerGeneration = next.mode, next.launch, next.generation
		require.NoError(t, s.UpsertReview(ctx, review))
		before, _, err := s.GetReviewByID(ctx, review.ID)
		require.NoError(t, err)
		for _, confirmed := range []bool{false, true} {
			failed.StopConfirmed = confirmed
			require.ErrorIs(t, s.RecordFailedReviewerLaunch(ctx, worker.ID, failed, time.Now()), domain.ErrTaskChanged)
			after, _, err := s.GetReviewByID(ctx, review.ID)
			require.NoError(t, err)
			require.Equal(t, before, after)
		}
	}
}
