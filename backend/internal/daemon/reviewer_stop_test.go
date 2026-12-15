package daemon

import (
	"context"
	"errors"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/persistenthost"
	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	reviewcore "github.com/aoagents/agent-orchestrator/backend/internal/review"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/daemonupdate"
	reviewsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

type reviewerStopLauncher struct {
	reviewcore.Launcher
	mu     sync.Mutex
	stops  map[string]int
	failed string
}

func (l *reviewerStopLauncher) Destroy(_ context.Context, handle string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.stops[handle]++
	if handle == l.failed {
		return errors.New("shutdown unconfirmed")
	}
	return nil
}

func stoppedReviewFixture(t *testing.T, dir string) (*sessionmanager.Manager, *sqlite.Store, *chatsvc.Service, domain.SessionRecord) {
	t.Helper()
	st := sqlitetest.MustOpenAt(t, dir)
	now := time.Now().UTC()
	require.NoError(t, st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "mer", Path: t.TempDir(), RegisteredAt: now}))
	rec, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "mer", Kind: domain.KindWorker, Harness: domain.HarnessDeepSeek, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityExited, LastActivityAt: now}, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	life := lifecycle.New(st, nil)
	chat := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, Activity: life, StopProviderHost: func(context.Context, domain.SessionID) error { return nil }})
	return sessionmanager.New(sessionmanager.Deps{Store: st, Chat: chatLauncher{svc: chat}, Lifecycle: life, DataDir: t.TempDir()}), st, chat, rec
}

func TestHostStopSettlesReviewersIndependentlyOfWorkerState(t *testing.T) {
	ctx := t.Context()
	m, s, _, exited := stoppedReviewFixture(t, t.TempDir())
	before := time.Now().UTC().Add(-time.Hour)
	create := func(state domain.ActivityState) domain.SessionRecord {
		r, err := s.CreateSession(ctx, domain.SessionRecord{ProjectID: exited.ProjectID, Kind: domain.KindWorker, Harness: domain.HarnessCodex,
			Mode: domain.SessionModeChat, Activity: domain.Activity{State: state, LastActivityAt: before}, CreatedAt: before, UpdatedAt: before})
		require.NoError(t, err)
		return r
	}
	archived := create(domain.ActivityExited)
	live := create(domain.ActivityActive)
	require.NoError(t, s.ClaimChatControllerGeneration(ctx, live.ID, "live-worker"))
	seed := func(worker domain.SessionRecord, id string, mode domain.ReviewerInterfaceMode, state domain.ActivityState) {
		r := domain.Review{ID: id, SessionID: worker.ID, ProjectID: worker.ProjectID, Harness: domain.ReviewerDeepSeek, InterfaceMode: mode,
			ReviewerLaunchID: "launch-" + id, ReviewerActivityState: state, AgentSessionID: "saved-" + id, CreatedAt: before, UpdatedAt: before}
		if mode == domain.ReviewerInterfaceChat {
			r.ProviderConversationID = "native-" + id
			if state != domain.ActivityExited {
				r.ControllerGeneration = "controller-" + id
			}
		} else {
			r.ReviewerHandleID = "review-" + string(worker.ID)
		}
		require.NoError(t, s.UpsertReview(ctx, r))
		require.NoError(t, s.InsertReviewRun(ctx, domain.ReviewRun{ID: id + "-run", ReviewID: id, SessionID: worker.ID, Harness: r.Harness, PRURL: "https://github.com/o/r/pull/1",
			TargetSHA: "head", TriggerSource: domain.ReviewTriggerAuto, Status: domain.ReviewRunFailed, Body: "interrupted", CreatedAt: before}))
	}
	seed(archived, "historical", domain.ReviewerInterfaceChat, domain.ActivityActive)
	seed(exited, "released", domain.ReviewerInterfaceChat, domain.ActivityExited)
	seed(live, "terminal", domain.ReviewerInterfaceTUI, domain.ActivityActive)
	// Reproduce the legacy lifecycle receipt without a reviewer terminator.
	wf, _, err := s.GetTaskWorkflow(ctx, archived.ID)
	require.NoError(t, err)
	_, err = m.ApplyTaskCommand(ctx, taskworkflow.Request{TaskID: archived.ID, RequestID: "old-stop", Command: domain.TaskStopAndArchive, ExpectedRevision: wf.Revision})
	require.NoError(t, err)
	snapshot := func(id string) domain.Review {
		r, ok, err := s.GetReviewByID(ctx, id)
		require.NoError(t, err)
		require.True(t, ok)
		return r
	}
	already := snapshot("released")
	launcher := &reviewerStopLauncher{stops: map[string]int{}, failed: "review-chat:historical"}
	engine := reviewcore.New(reviewcore.Deps{Store: s, Sessions: s, PRs: s, Projects: s, Launcher: launcher})
	reviews := reviewsvc.New(engine, s)
	m.SetReviewerTerminator(reviews)
	stop := func(wantFailure bool) {
		results, err := m.StopAgents(ctx, sessionmanager.StopAgentsSelection{Scope: "host"})
		require.NoError(t, err)
		require.Len(t, results, 3)
		for _, result := range results {
			if result.SessionID == archived.ID && wantFailure {
				require.ErrorContains(t, result.Err, "shutdown unconfirmed")
			} else {
				require.NoError(t, result.Err)
			}
		}
		require.Equal(t, already, snapshot("released"))
	}
	stop(true)
	require.Equal(t, "controller-historical", snapshot("historical").ControllerGeneration)
	require.True(t, snapshot("terminal").RuntimeReleased())
	launcher.failed = ""
	stop(false)
	saved := snapshot("historical")
	require.True(t, saved.RuntimeReleased())
	require.False(t, saved.IsArchived)
	require.Equal(t, "native-historical", saved.ProviderConversationID)
	stop(false)
	require.Equal(t, saved, snapshot("historical"))
	require.Equal(t, map[string]int{"review-chat:historical": 2, "review-" + string(live.ID): 1}, launcher.stops)
	current, _, err := s.GetSession(ctx, archived.ID)
	require.NoError(t, err)
	require.True(t, current.IsTerminated)
	run, _, err := s.GetReviewRun(ctx, "historical-run")
	require.NoError(t, err)
	require.Equal(t, domain.ReviewRunFailed, run.Status)
	require.Equal(t, "interrupted", run.Body)
	// The existing kill endpoint archives, then reads the retained results.
	require.NoError(t, reviews.ArchiveReviewer(ctx, archived.ID))
	list, err := reviews.List(ctx, archived.ID)
	require.NoError(t, err)
	require.Empty(t, list.ReviewerSurface.ReviewID)
	require.Equal(t, []domain.ReviewRun{run}, list.Runs)
	after, _, err := s.GetSession(ctx, archived.ID)
	require.NoError(t, err)
	require.Equal(t, current, after)
}

func TestTaskStopAndArchiveSettlesReviewerWithoutArchivingHistory(t *testing.T) {
	ctx := t.Context()
	m, s, chat, worker := stoppedReviewFixture(t, t.TempDir())
	now := time.Now().UTC()
	r := domain.Review{ID: "interrupted", SessionID: worker.ID, ProjectID: "mer", Harness: domain.ReviewerDeepSeek, InterfaceMode: domain.ReviewerInterfaceChat,
		ReviewerLaunchID: "launch", ReviewerActivityState: domain.ActivityActive, ControllerGeneration: "generation", ProviderConversationID: "saved", CreatedAt: now, UpdatedAt: now}
	require.NoError(t, s.UpsertReview(ctx, r))
	probe := &updateProbe{}
	activity := updateActivity{store: s, chat: chat, jobs: probe, runtime: probe, auth: probe}
	activity.reconciled.Store(true)
	require.Equal(t, "Review in progress", domain.UpdateReason(activity.blockers(ctx)))
	launcher := reviewcore.NewLauncher(nil, nil, t.TempDir(), reviewcore.WithReviewerChat(chatLauncher{svc: chat}))
	m.SetReviewerTerminator(reviewsvc.New(reviewcore.New(reviewcore.Deps{Store: s, Sessions: s, Launcher: launcher}), s))
	wf, _, err := s.GetTaskWorkflow(ctx, worker.ID)
	require.NoError(t, err)
	_, err = m.ApplyTaskCommand(ctx, taskworkflow.Request{TaskID: worker.ID, RequestID: "stop", Command: domain.TaskStopAndArchive, ExpectedRevision: wf.Revision})
	require.NoError(t, err)
	saved, _, err := s.GetReviewByID(ctx, r.ID)
	require.NoError(t, err)
	require.True(t, saved.RuntimeReleased())
	require.False(t, saved.IsArchived)
	reason, err := s.DaemonUpdateBlocker(ctx)
	require.NoError(t, err)
	require.Empty(t, reason)
	owners, err := s.DaemonUpdateChatOwners(ctx)
	require.NoError(t, err)
	require.Empty(t, owners)
	require.Empty(t, chat.UpdateIdle(ctx, owners))
	require.Empty(t, domain.UpdateReason(activity.blockers(ctx)))
}

func TestStoppedReviewerUnblocksNormalASBClaimAfterRestart(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	func() {
		m, st, _, worker := stoppedReviewFixture(t, dir)
		now := time.Now().UTC()
		r := domain.Review{ID: "legacy", SessionID: worker.ID, ProjectID: worker.ProjectID, Harness: domain.ReviewerDeepSeek, InterfaceMode: domain.ReviewerInterfaceChat,
			ReviewerLaunchID: "launch", ReviewerActivityState: domain.ActivityActive, ProviderConversationID: "native", ControllerGeneration: "old-generation", CreatedAt: now, UpdatedAt: now}
		require.NoError(t, st.UpsertReview(ctx, r))
		require.NoError(t, st.InsertReviewRun(ctx, domain.ReviewRun{ID: "pass", ReviewID: r.ID, SessionID: worker.ID, Harness: r.Harness, TriggerSource: domain.ReviewTriggerAuto,
			PRURL: "https://github.com/o/r/pull/1", TargetSHA: "head", Status: domain.ReviewRunFailed, Body: "interrupted", CreatedAt: now}))
		wf, _, err := st.GetTaskWorkflow(ctx, worker.ID)
		require.NoError(t, err)
		_, err = m.ApplyTaskCommand(ctx, taskworkflow.Request{TaskID: worker.ID, RequestID: "legacy-stop", Command: domain.TaskStopAndArchive, ExpectedRevision: wf.Revision})
		require.NoError(t, err)
		require.NoError(t, st.Close())
	}()
	st, err := sqlite.Open(dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, st.Close()) })
	chat := chatsvc.New(chatsvc.Options{Store: st, Sessions: st})
	probe := &updateProbe{}
	activity := updateActivity{store: st, chat: chat, jobs: probe, runtime: probe, auth: probe}
	activity.reconciled.Store(true)
	u, err := daemonupdate.New(ctx, daemonupdate.Config{HostID: "guest", Mode: daemonupdate.ASB, Installed: daemonupdate.Offer{Tag: "v0.1.1"}, Store: st, Gate: new(dispatch.Gate), Blockers: activity.blockers})
	require.NoError(t, err)
	feed := daemonupdate.Feed{FormatVersion: 1, Publisher: "nathanw-io/agent-orchestrator", Component: "daemon", Tag: "v0.1.2", Version: "0.1.2", Channel: "stable", ReleaseNotes: "Fixture",
		SourceCommit: strings.Repeat("a", 40), SchemaCompatibility: "ao-sqlite-" + strings.Repeat("b", 40), Targets: []daemonupdate.Target{{Target: "daemon-linux-x64", Archive: "ao-daemon-v0.1.2-linux-x64.tar.gz", Size: 42, SHA256: strings.Repeat("c", 64)}}}
	feed.APICompatibility.Min, feed.APICompatibility.Max = 1, 1
	require.NoError(t, u.Host(ctx, daemonupdate.HostMessage{HostID: "guest", Action: "apply", Feed: &feed}))
	claim := daemonupdate.HostMessage{HostID: "guest", Action: "claim", Transaction: u.Status().Transaction, Tag: feed.Tag}
	require.ErrorIs(t, u.Host(ctx, claim), daemonupdate.ErrConflict)
	require.Equal(t, "Review in progress", u.Status().Reason)
	owners, err := st.DaemonUpdateChatOwners(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, chat.UpdateIdle(ctx, owners))
	var retired domain.Review
	candidates, err := st.ListStoppedTaskReviewers(ctx)
	require.NoError(t, err)
	require.Len(t, candidates, 1)
	for i := range 2 {
		engine := reviewcore.New(reviewcore.Deps{Store: st, Sessions: st, ChatHostAbsent: func(id string) bool { return persistenthost.Absent(dir, "review-"+id) }})
		require.NoError(t, engine.RecoverChatReviewers(ctx))
		saved, _, err := st.GetReviewByID(ctx, "legacy")
		require.NoError(t, err)
		require.True(t, saved.RuntimeReleased())
		if i == 0 {
			retired = saved
		} else {
			require.Equal(t, retired, saved)
		}
	}
	require.Empty(t, domain.UpdateReason(activity.blockers(ctx)))
	require.NoError(t, u.Host(ctx, claim))
	require.Equal(t, "switching", u.Status().Phase)
}

type missingPaneProbe struct {
	reviewcore.Launcher
	native string
	alive  bool
	err    error
}

func (p *missingPaneProbe) Alive(_ context.Context, handle, _ string) (bool, error) {
	if handle == p.native {
		return p.alive, p.err
	}
	return false, nil
}

func (p *missingPaneProbe) IsChildAlive(ctx context.Context, handle ports.RuntimeHandle) (bool, error) {
	return p.Alive(ctx, handle.ID, "")
}

func TestLostReviewerHandleChecksNativePTYBeforeRecoveryAndUpdate(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("hybrid runtime")
	}
	ctx := t.Context()
	m, st, chat, worker := stoppedReviewFixture(t, t.TempDir())
	now := time.Now().UTC()
	r := domain.Review{ID: "missing-pane", SessionID: worker.ID, ProjectID: worker.ProjectID, Harness: domain.ReviewerKimi, InterfaceMode: domain.ReviewerInterfaceTUI, ReviewerLaunchID: "launch", ReviewerActivityState: domain.ActivityIdle, CreatedAt: now, UpdatedAt: now}
	require.NoError(t, st.UpsertReview(ctx, r))
	wf, _, err := st.GetTaskWorkflow(ctx, worker.ID)
	require.NoError(t, err)
	_, err = m.ApplyTaskCommand(ctx, taskworkflow.Request{TaskID: worker.ID, RequestID: "legacy-stop", Command: domain.TaskStopAndArchive, ExpectedRevision: wf.Revision})
	require.NoError(t, err)
	pane := &missingPaneProbe{native: "ptyhost-v1:review-" + string(worker.ID)}
	engine := reviewcore.New(reviewcore.Deps{Store: st, Sessions: st, Launcher: pane})
	probe := &updateProbe{}
	activity := updateActivity{store: st, chat: chat, jobs: probe, runtime: pane, auth: probe}
	activity.reconciled.Store(true)
	check := func(want string) {
		t.Helper()
		require.Equal(t, want, domain.UpdateReason(activity.blockers(ctx)))
		require.NoError(t, engine.RecoverChatReviewers(ctx))
		saved, _, err := st.GetReviewByID(ctx, r.ID)
		require.NoError(t, err)
		require.Equal(t, want == "", saved.RuntimeReleased())
		require.Equal(t, want, domain.UpdateReason(activity.blockers(ctx)))
	}
	pane.alive = true
	check("Live terminal or command")
	pane.alive, pane.err = false, ports.ErrRuntimeProbeInconclusive
	check("Terminal activity unknown")
	pane.err = nil
	check("")
}

type failedPromptProvider struct {
	reviewerApprovalProbe
	ports.ChatConversation
	events   chan ports.ChatEvent
	closeErr error
}

func (p *failedPromptProvider) Driver(domain.AgentHarness) (ports.ChatDriver, error) { return p, nil }
func (p *failedPromptProvider) Start(context.Context, ports.ChatStartConfig) (ports.ChatConversation, error) {
	return p, nil
}
func (p *failedPromptProvider) ProviderConversationID() string { return "provider" }
func (p *failedPromptProvider) Capabilities() ports.ChatCapabilities {
	caps, _ := p.Probe(context.Background())
	return caps
}
func (p *failedPromptProvider) Events() <-chan ports.ChatEvent { return p.events }
func (p *failedPromptProvider) Close() error                   { close(p.events); return p.closeErr }

func TestReviewerChatLaunchReportsInitialSendCleanup(t *testing.T) {
	for _, tc := range []struct {
		name    string
		stopErr error
	}{{"stopped", nil}, {"unconfirmed", errors.New("stop failed")}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			_, st, _, worker := stoppedReviewFixture(t, t.TempDir())
			now := time.Now().UTC()
			r := domain.Review{ID: "failed-send", SessionID: worker.ID, ProjectID: worker.ProjectID, Harness: domain.ReviewerCodex, InterfaceMode: domain.ReviewerInterfaceChat, ReviewerLaunchID: "attempt", ReviewerActivityState: domain.ActivityActive, CreatedAt: now, UpdatedAt: now}
			require.NoError(t, st.UpsertReview(ctx, r))
			provider := &failedPromptProvider{events: make(chan ports.ChatEvent), closeErr: tc.stopErr}
			svc := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, Drivers: provider, NewID: uuid.NewString, Log: slog.New(slog.DiscardHandler)})
			t.Cleanup(func() { svc.StopAll(context.Background()) })
			// This invalid first message fails in SendForOwner after StartChat
			// has published a real controller and claimed its SQLite generation.
			result, err := (chatLauncher{svc: svc}).StartReviewChat(ctx, reviewcore.ReviewerChatStart{
				ReviewID: r.ID, WorkerID: worker.ID, ProjectID: worker.ProjectID, Harness: domain.HarnessCodex, WorkspacePath: t.TempDir(), Prompt: "/clear",
			})
			require.ErrorIs(t, err, chatsvc.ErrChatResetCommand)
			if tc.stopErr != nil {
				require.ErrorIs(t, err, tc.stopErr)
			}
			require.Equal(t, tc.stopErr == nil, result.StopConfirmed)
			saved, _, err := st.GetReviewByID(ctx, r.ID)
			require.NoError(t, err)
			require.NotEmpty(t, result.ControllerGeneration)
			require.Equal(t, saved.ControllerGeneration, result.ControllerGeneration)
		})
	}
}
