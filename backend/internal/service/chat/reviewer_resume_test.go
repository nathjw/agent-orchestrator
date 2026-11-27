package chat_test

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	reviewcore "github.com/aoagents/agent-orchestrator/backend/internal/review"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	reviewsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

// Use the real owner-bound Chat service for resume, retirement and delivery.
type resumeChatLauncher struct {
	reviewcore.Launcher
	svc *chatsvc.Service
}

func (l resumeChatLauncher) InterfaceMode(domain.ReviewerHarness) domain.ReviewerInterfaceMode {
	return domain.ReviewerInterfaceChat
}

func (l resumeChatLauncher) Alive(_ context.Context, handle, _ string) (bool, error) {
	return l.svc.HasLiveControllerForOwner(domain.ReviewConversationOwner(strings.TrimPrefix(handle, "review-chat:"))), nil
}

func (l resumeChatLauncher) RestoreTerminal(ctx context.Context, spec reviewcore.LaunchSpec) (reviewcore.LaunchResult, error) {
	providerID := spec.ProviderConversationID
	if providerID == "" {
		providerID = spec.AgentSessionID
	}
	started, err := l.svc.StartChat(ctx, chatsvc.StartConfig{Owner: domain.ReviewConversationOwner(spec.ReviewSessionID),
		SessionID: spec.WorkerID, ProjectID: spec.ProjectID, Harness: domain.AgentHarness(spec.Harness),
		WorkspacePath: spec.WorkspacePath, ProviderConversationID: providerID})
	return reviewcore.LaunchResult{HandleID: "review-chat:" + spec.ReviewSessionID, LaunchID: spec.LaunchID,
		AgentSessionID: started.ProviderConversationID, NativeResumed: true}, err
}

func (l resumeChatLauncher) RetireIdleChat(ctx context.Context, reviewID string) (bool, error) {
	return l.svc.RetireIdleReviewChat(ctx, reviewID)
}

func (l resumeChatLauncher) Destroy(ctx context.Context, handle string) error {
	return l.svc.StopForOwner(ctx, domain.ReviewConversationOwner(strings.TrimPrefix(handle, "review-chat:")))
}

func TestCompletedReviewerResumeSurvivesSweepAndDeliversFollowup(t *testing.T) {
	testCompletedReviewerRestore(t, true)
}

func TestCompletedReviewerWorkerRestoreRemainsEligibleForRetirement(t *testing.T) {
	testCompletedReviewerRestore(t, false)
}

func testCompletedReviewerRestore(t *testing.T, explicitResume bool) {
	t.Helper()
	st := openStore(t)
	worker, _, err := st.GetSession(t.Context(), testSession)
	if err != nil {
		t.Fatal(err)
	}
	worker.Kind, worker.ReviewerHarness = domain.KindWorker, domain.ReviewerCodex
	worker.Metadata.WorkspacePath = t.TempDir()
	if err := st.UpdateSession(t.Context(), worker); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	owner := domain.ReviewConversationOwner("interactive-resume")
	review := domain.Review{ID: owner.ID, SessionID: worker.ID, ProjectID: worker.ProjectID, Harness: domain.ReviewerCodex,
		InterfaceMode: domain.ReviewerInterfaceChat, ReviewerHandleID: "review-chat:" + owner.ID,
		AgentSessionID: "native-review-thread", CreatedAt: now, UpdatedAt: now}
	if err := st.UpsertReview(t.Context(), review); err != nil {
		t.Fatal(err)
	}
	original := &hibernationConversation{fakeConversation: newFakeConversation()}
	resumed := &hibernationConversation{fakeConversation: newFakeConversation()}
	resumed.turnSeq = 1 // Native resume continues this conversation's turn IDs.
	for _, provider := range []*hibernationConversation{original, resumed} {
		provider.providerConversationID = "native-review-thread"
		provider.onSend = func(turn string) {
			provider.emit(ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderTurnID: turn})
		}
	}
	var ids, starts, resumes atomic.Uint64
	var resumeConfig ports.ChatResumeConfig
	svc := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, Reader: fullSnapshotReader(st),
		NewID: func() string { return fmt.Sprintf("interactive-%d", ids.Add(1)) },
		Drivers: fakeRegistry{driver: fakeDriver{
			start: func(ports.ChatStartConfig) (ports.ChatConversation, error) { starts.Add(1); return original, nil },
			resume: func(cfg ports.ChatResumeConfig) (ports.ChatConversation, error) {
				resumes.Add(1)
				resumeConfig = cfg
				return resumed, nil
			},
		}}})
	t.Cleanup(func() { svc.StopAll(context.Background()) })
	if _, err := svc.StartChat(t.Context(), chatsvc.StartConfig{Owner: owner, SessionID: worker.ID,
		ProjectID: worker.ProjectID, Harness: domain.HarnessCodex, WorkspacePath: worker.Metadata.WorkspacePath}); err != nil {
		t.Fatal(err)
	}
	run := domain.ReviewRun{ID: "completed-pass", ReviewID: owner.ID, SessionID: worker.ID, Harness: domain.ReviewerCodex,
		BatchID: "batch", PRURL: "https://github.com/o/r/pull/1", TargetSHA: "sha1", Status: domain.ReviewRunComplete,
		Verdict: domain.VerdictApproved, Body: "saved approval", CreatedAt: now}
	if err := st.InsertReviewRun(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SendForOwner(t.Context(), owner, ports.ChatUserMessage{Text: "automatic review"}); err != nil {
		t.Fatal(err)
	}
	conversation, err := st.ConversationForReview(t.Context(), owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	original.emit(ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: "provider-turn-1", TurnState: domain.TurnStateCompleted})
	awaitStoreSnapshot(t, st, conversation.ID, func(s store.ConversationSnapshot) bool {
		return len(s.Turns) == 1 && s.Turns[0].State == domain.TurnStateCompleted
	})
	engine := reviewcore.New(reviewcore.Deps{Store: st, Sessions: st, Launcher: resumeChatLauncher{svc: svc}})
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if err := engine.ReconcileReviewPanels(t.Context()); err != nil {
			t.Fatal(err)
		}
		if !svc.HasLiveControllerForOwner(owner) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("ordinary completed reviewer did not retire after controller quiescence")
		}
	}
	retired, found, err := st.GetReviewByID(t.Context(), owner.ID)
	if err != nil || !found || retired.ControllerGeneration != "" {
		t.Fatalf("retired reviewer retained controller ownership: %+v, %v", retired, err)
	}
	if _, err := svc.SnapshotForReview(t.Context(), owner.ID); err != nil {
		t.Fatal(err)
	}
	if _, live := svc.InspectLiveContext(t.Context(), owner); live || starts.Load() != 1 || resumes.Load() != 0 {
		t.Fatal("read-only history/context inspection started a provider")
	}
	reviews := reviewsvc.New(engine, st)
	if explicitResume {
		err = reviews.ResumeReviewer(t.Context(), worker.ID)
	} else {
		err = reviews.RestoreReviewer(t.Context(), worker.ID)
	}
	if err != nil {
		t.Fatal(err)
	}
	if !explicitResume {
		// Worker restoration can repeat while the reviewer is already alive.
		if err := reviews.RestoreReviewer(t.Context(), worker.ID); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if err := engine.ReconcileReviewPanels(t.Context()); err != nil {
				t.Fatal(err)
			}
			if !svc.HasLiveControllerForOwner(owner) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("worker restoration granted an indefinite reviewer hold")
			}
		}
		saved, _, err := st.GetReviewByID(t.Context(), owner.ID)
		if err != nil || saved.ControllerGeneration != "" || saved.IsArchived || saved.AgentSessionID != "native-review-thread" {
			t.Fatalf("worker-restored retirement lost history or retained ownership: %+v, %v", saved, err)
		}
		history, err := svc.SnapshotForReview(t.Context(), owner.ID)
		if err != nil || history.Conversation.ID != conversation.ID {
			t.Fatalf("worker-restored history: %+v, %v", history, err)
		}
		savedRun, _, err := st.GetReviewRun(t.Context(), run.ID)
		if err != nil || savedRun.Body != run.Body || savedRun.Status != run.Status || starts.Load() != 1 || resumes.Load() != 1 {
			t.Fatalf("worker restore changed report or recreated stopped provider: %+v, %v", savedRun, err)
		}
		return
	}
	for range 2 {
		if err := engine.ReconcileReviewPanels(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if !svc.HasLiveControllerForOwner(owner) {
		t.Fatal("idle sweep retired the explicitly resumed reviewer")
	}
	live, found, err := st.GetReviewByID(t.Context(), owner.ID)
	if err != nil || !found || live.ControllerGeneration == "" {
		t.Fatalf("explicitly resumed reviewer lost controller ownership: %+v, %v", live, err)
	}
	turn, err := svc.SendForOwner(t.Context(), owner, ports.ChatUserMessage{Text: "human follow-up"})
	if err != nil || turn.ConversationID != conversation.ID {
		t.Fatalf("owner-bound follow-up: %+v, %v", turn, err)
	}
	snapshot := awaitStoreSnapshot(t, st, conversation.ID, func(s store.ConversationSnapshot) bool {
		return len(s.Turns) == 2 && s.Turns[1].ProviderTurnID == turn.ProviderTurnID
	})
	bound, err := st.ConversationForReview(t.Context(), owner.ID)
	if err != nil || bound.ID != turn.ConversationID || snapshot.Conversation.Scope != domain.ConversationScopeReview ||
		snapshot.Turns[1].HandledBySessionID != worker.ID {
		t.Fatalf("follow-up persisted under wrong reviewer conversation: %+v, %v", bound, err)
	}
	if got := resumed.sentTexts(); len(got) != 1 || got[0] != "human follow-up" ||
		resumeConfig.ProviderConversationID != "native-review-thread" || starts.Load() != 1 || resumes.Load() != 1 {
		t.Fatalf("follow-up reached wrong native conversation: messages=%v resume=%+v", got, resumeConfig)
	}
	if err := engine.ArchiveReviewer(t.Context(), worker.ID); err != nil || svc.HasLiveControllerForOwner(owner) {
		t.Fatalf("explicit archive did not stop the resumed reviewer: %v", err)
	}
}
