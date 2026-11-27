package systeminstall

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	reviewcore "github.com/aoagents/agent-orchestrator/backend/internal/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

type retirementLauncher struct {
	reviewcore.Launcher
	store *sqlite.Store
	busy  bool
	err   error
}

func (retirementLauncher) InterfaceMode(domain.ReviewerHarness) domain.ReviewerInterfaceMode {
	return domain.ReviewerInterfaceChat
}

func (l retirementLauncher) RestoreTerminal(ctx context.Context, spec reviewcore.LaunchSpec) (reviewcore.LaunchResult, error) {
	_, err := l.store.ClaimReviewChatController(ctx, spec.ReviewSessionID, spec.AgentSessionID, "resumed-generation", time.Now().UTC())
	return reviewcore.LaunchResult{HandleID: "review-chat:" + spec.ReviewSessionID,
		LaunchID: spec.LaunchID, AgentSessionID: spec.AgentSessionID, NativeResumed: true}, err
}

func (l retirementLauncher) RetireIdleChat(context.Context, string) (bool, error) {
	return !l.busy, l.err
}

func (retirementLauncher) Alive(context.Context, string, string) (bool, error) {
	return true, nil
}

func TestReviewerRetirementReleasesHarnessOwnership(t *testing.T) {
	stopErr := errors.New("shutdown unconfirmed")
	for _, tc := range []struct {
		name    string
		running bool
		busy    bool
		resume  bool
		stopErr error
	}{
		{name: "completed"},
		{name: "running pass", running: true},
		{name: "busy controller", busy: true},
		{name: "unconfirmed shutdown", stopErr: stopErr},
		{name: "explicit Resume", resume: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := sqlitetest.MustOpen(t)
			ctx, now := t.Context(), time.Now().UTC()
			if err := st.UpsertProject(ctx, domain.ProjectRecord{ID: "cleanup", Path: t.TempDir(), RegisteredAt: now}); err != nil {
				t.Fatal(err)
			}
			worker, err := st.CreateSession(ctx, domain.SessionRecord{ProjectID: "cleanup", Kind: domain.KindWorker,
				Harness: domain.HarnessClaudeCode, ReviewerHarness: domain.ReviewerCodex,
				Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()}, CreatedAt: now, UpdatedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			review := domain.Review{ID: "cleanup-review", SessionID: worker.ID, ProjectID: worker.ProjectID,
				Harness: domain.ReviewerCodex, InterfaceMode: domain.ReviewerInterfaceChat,
				AgentSessionID:   "native-thread",
				ReviewerHandleID: "review-chat:cleanup-review", ReviewerLaunchID: "launch-1",
				ReviewerActivityState: domain.ActivityIdle, CreatedAt: now, UpdatedAt: now}
			if err := st.UpsertReview(ctx, review); err != nil {
				t.Fatal(err)
			}
			conversation, err := st.CreateReviewConversation(ctx, "cleanup-conversation", review.ID, worker.ProjectID, worker.ID, now)
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := st.ClaimReviewChatController(ctx, review.ID, "native-thread", "generation-1", now); err != nil || !ok {
				t.Fatalf("claim controller: %v, %v", ok, err)
			}
			status := domain.ReviewRunComplete
			if tc.running {
				status = domain.ReviewRunRunning
			}
			if err := st.InsertReviewRun(ctx, domain.ReviewRun{ID: "cleanup-pass", ReviewID: review.ID,
				SessionID: worker.ID, Harness: review.Harness, BatchID: "batch", PRURL: "https://github.com/o/r/pull/1",
				TargetSHA: "sha1", Status: status, Body: "saved report", CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
			engine := reviewcore.New(reviewcore.Deps{Store: st, Sessions: st,
				Launcher: retirementLauncher{store: st, busy: tc.busy, err: tc.stopErr}})
			if tc.resume {
				if _, err := engine.RestoreReviewer(ctx, worker.ID); err != nil {
					t.Fatal(err)
				}
			}
			installer := newTestService("linux")
			installer.reviewers = st
			if _, reviewers, err := installer.harnessInUse(ctx, TargetCodex); err != nil || !slices.Equal(reviewers, []domain.SessionID{worker.ID}) {
				t.Fatalf("live reviewer missing from harness gate: %v, %v", reviewers, err)
			}
			if err := engine.ReconcileReviewPanels(ctx); !errors.Is(err, tc.stopErr) {
				t.Fatalf("retirement error = %v, want %v", err, tc.stopErr)
			}
			// Obsolete cleanup must not take ownership from a retained controller.
			if owned, err := st.CleanupOwnedReviewControllerWork(ctx, review.ID, conversation.ID, "obsolete-generation", false, now); err != nil || owned {
				t.Fatalf("obsolete generation owned cleanup: %v, %v", owned, err)
			}
			keep := tc.running || tc.busy || tc.resume || tc.stopErr != nil
			wantGeneration := ""
			if keep {
				wantGeneration = "generation-1"
			}
			if tc.resume {
				wantGeneration = "resumed-generation"
			}
			saved, found, err := st.GetReviewByID(ctx, review.ID)
			if err != nil || !found || saved.ControllerGeneration != wantGeneration || saved.IsArchived || saved.ProviderConversationID != "native-thread" {
				t.Errorf("retirement ownership/history: %+v, %v", saved, err)
			}
			_, reviewers, err := installer.harnessInUse(ctx, TargetCodex)
			if err != nil || (len(reviewers) != 0) != keep {
				t.Fatalf("harnessInUse after retirement: %v, %v; retained=%v", reviewers, err, keep)
			}
			if _, err := installer.gateRunningSessions(ctx, TargetCodex, AgentOperationReinstall, Plan{}); errors.Is(err, ErrHarnessActive) != keep || (err != nil && !keep) {
				t.Fatalf("reinstall gate = %v; retained=%v", err, keep)
			}
		})
	}
}
