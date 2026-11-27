package chat_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	reviewcore "github.com/aoagents/agent-orchestrator/backend/internal/review"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

func TestColdCompletedReviewerRetainsUnverifiedProviderWithoutStartingRuntime(t *testing.T) {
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
	review := domain.Review{ID: "cold-background", SessionID: worker.ID, ProjectID: worker.ProjectID,
		Harness: domain.ReviewerCodex, InterfaceMode: domain.ReviewerInterfaceChat,
		ReviewerActivityState: domain.ActivityIdle, CreatedAt: now, UpdatedAt: now}
	if err := st.UpsertReview(t.Context(), review); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateReviewConversation(t.Context(), "cold-conversation", review.ID, worker.ProjectID, worker.ID, now); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.ClaimReviewChatController(t.Context(), review.ID, "saved-native-thread", "saved-generation", now); err != nil || !ok {
		t.Fatalf("claim old ownership: %v, %v", ok, err)
	}
	run := domain.ReviewRun{ID: "cold-completed-pass", ReviewID: review.ID, SessionID: worker.ID,
		Harness: review.Harness, BatchID: "batch", PRURL: "https://github.com/o/r/pull/1", TargetSHA: "sha1",
		Status: domain.ReviewRunComplete, Verdict: domain.VerdictApproved, Body: "saved approval", CreatedAt: now}
	if err := st.InsertReviewRun(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	var starts, stops atomic.Uint64
	svc := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, Reader: fullSnapshotReader(st),
		Drivers: fakeRegistry{driver: fakeDriver{resume: func(ports.ChatResumeConfig) (ports.ChatConversation, error) {
			starts.Add(1)
			return nil, errors.New("unexpected runtime restore")
		}}},
		StopProviderHost: func(_ context.Context, id domain.SessionID) error {
			if id != "review-"+domain.SessionID(review.ID) {
				t.Fatalf("wrong owned host: %s", id)
			}
			stops.Add(1)
			return nil
		}})
	engine := reviewcore.New(reviewcore.Deps{Store: st, Sessions: st, Launcher: resumeChatLauncher{svc: svc}})
	if err := engine.RecoverChatReviewers(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := engine.ReconcileReviewPanels(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SnapshotForReview(t.Context(), review.ID); err != nil {
		t.Fatal(err)
	}
	if _, live := svc.InspectLiveContext(t.Context(), domain.ReviewConversationOwner(review.ID)); live || starts.Load() != 0 || stops.Load() != 0 {
		t.Fatal("automatic cleanup/history inspection started or stopped an unverified provider")
	}
	saved, _, err := st.GetReviewByID(t.Context(), review.ID)
	if err != nil || saved.ControllerGeneration != "saved-generation" || saved.ProviderConversationID != "saved-native-thread" || saved.IsArchived {
		t.Fatalf("cold cleanup lost durable ownership/history: %+v, %v", saved, err)
	}
	if err := engine.ArchiveReviewer(t.Context(), worker.ID); err != nil || stops.Load() != 1 || starts.Load() != 0 {
		t.Fatalf("explicit archive failed to stop the owned host: stops=%d, err=%v", stops.Load(), err)
	}
	preserved, _, err := st.GetReviewRun(t.Context(), run.ID)
	if err != nil || preserved.Body != run.Body || preserved.Status != run.Status {
		t.Fatalf("archive lost retained review: %+v, %v", preserved, err)
	}
}

func TestReviewerRetirementChecksProviderBackgroundWork(t *testing.T) {
	for _, tc := range []struct {
		name    string
		running bool
		err     error
		unknown bool
	}{
		{name: "background running", running: true},
		{name: "inventory error", err: errors.New("background inventory unavailable")},
		{name: "unsupported check", unknown: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := openStore(t)
			owner := domain.ReviewConversationOwner("background-review")
			now := time.Now().UTC()
			if err := st.UpsertReview(t.Context(), domain.Review{ID: owner.ID, SessionID: testSession,
				ProjectID: testProject, Harness: domain.ReviewerCodex, CreatedAt: now, UpdatedAt: now}); err != nil {
				t.Fatal(err)
			}
			conv := &hibernationConversation{fakeConversation: newFakeConversation(), backgroundRunning: tc.running, backgroundErr: tc.err}
			conv.onSend = func(turn string) {
				conv.emit(ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderTurnID: turn})
			}
			var provider ports.ChatConversation = conv
			if tc.unknown {
				provider = conv.fakeConversation
			}
			var ids atomic.Uint64
			svc := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, Reader: fullSnapshotReader(st),
				NewID:   func() string { return fmt.Sprintf("background-%d", ids.Add(1)) },
				Drivers: fakeRegistry{driver: fakeDriver{conv: provider}}})
			t.Cleanup(func() { _ = svc.StopForOwner(context.Background(), owner) })
			controller, err := svc.Start(t.Context(), chatsvc.StartConfig{Owner: owner, SessionID: testSession,
				ProjectID: testProject, Harness: domain.HarnessCodex, WorkspacePath: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			turn, err := svc.SendForOwner(t.Context(), owner, ports.ChatUserMessage{Text: "review completed"})
			if err != nil {
				t.Fatal(err)
			}
			conv.emit(ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: turn.ProviderTurnID, TurnState: domain.TurnStateCompleted})
			awaitStoreSnapshot(t, st, controller.ConversationID(), func(s store.ConversationSnapshot) bool {
				return len(s.Turns) == 1 && s.Turns[0].State == domain.TurnStateCompleted && controller.State() == ports.ChatControllerReady
			})
			before, _, err := st.GetReviewByID(t.Context(), owner.ID)
			if err != nil || before.ControllerGeneration == "" {
				t.Fatalf("live ownership: %+v, %v", before, err)
			}
			var stopped bool
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				stopped, err = svc.RetireIdleReviewChat(t.Context(), owner.ID)
				if stopped || conv.backgroundChecks.Load() != 0 || (tc.unknown && err != nil) || (err != nil && !errors.Is(err, ports.ErrChatRecoveryInconclusive)) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("reviewer inventory was not checked after dispatch quiescence")
				}
			}
			wantErr := tc.err
			if tc.unknown || tc.running {
				wantErr = ports.ErrChatRecoveryInconclusive
			}
			if stopped || !errors.Is(err, wantErr) || !svc.HasLiveControllerForOwner(owner) {
				t.Fatalf("retired unverifiable background work: stopped=%v err=%v", stopped, err)
			}
			after, _, err := st.GetReviewByID(t.Context(), owner.ID)
			if err != nil || after.ControllerGeneration != before.ControllerGeneration || after.ProviderConversationID != before.ProviderConversationID {
				t.Fatalf("background refusal lost ownership/history: %+v, %v", after, err)
			}
			if !tc.unknown {
				conv.backgroundRunning, conv.backgroundErr = false, nil
				for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
					stopped, err = svc.RetireIdleReviewChat(t.Context(), owner.ID)
					if err != nil && !errors.Is(err, ports.ErrChatRecoveryInconclusive) {
						t.Fatal(err)
					}
					if stopped {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("quiescent reviewer did not retire")
					}
				}
				if conv.calls.Load() != 1 {
					t.Fatalf("retirement did not preserve native resume with Hibernate: %d", conv.calls.Load())
				}
				return
			}
			if err := svc.StopForOwner(t.Context(), owner); err != nil || svc.HasLiveControllerForOwner(owner) {
				t.Fatalf("explicit archive of unverified provider failed: %v", err)
			}
		})
	}
}

func TestReviewerRetirementRechecksWorkAndGenerationAfterInventory(t *testing.T) {
	for _, action := range []string{"running follow-up", "completed follow-up", "replacement"} {
		t.Run(action, func(t *testing.T) {
			st := openStore(t)
			owner := domain.ReviewConversationOwner("inventory-race")
			now := time.Now().UTC()
			if err := st.UpsertReview(t.Context(), domain.Review{ID: owner.ID, SessionID: testSession,
				ProjectID: testProject, Harness: domain.ReviewerCodex, CreatedAt: now, UpdatedAt: now}); err != nil {
				t.Fatal(err)
			}
			original := &hibernationConversation{fakeConversation: newFakeConversation()}
			replacement := &hibernationConversation{fakeConversation: newFakeConversation()}
			original.onSend = func(turn string) {
				original.emit(ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderTurnID: turn})
			}
			var ids, starts atomic.Uint64
			svc := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, Reader: fullSnapshotReader(st),
				NewID: func() string { return fmt.Sprintf("inventory-race-%d", ids.Add(1)) },
				Drivers: fakeRegistry{driver: fakeDriver{start: func(ports.ChatStartConfig) (ports.ChatConversation, error) {
					if starts.Add(1) == 1 {
						return original, nil
					}
					return replacement, nil
				}}}})
			t.Cleanup(func() { svc.StopAll(context.Background()) })
			cfg := chatsvc.StartConfig{Owner: owner, SessionID: testSession, ProjectID: testProject,
				Harness: domain.HarnessCodex, WorkspacePath: t.TempDir()}
			controller, err := svc.Start(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			original.onBackgroundCheck = func(ctx context.Context) {
				if action == "replacement" {
					if err := svc.StopForOwner(ctx, owner); err != nil {
						t.Fatal(err)
					}
					if _, err := svc.Start(ctx, cfg); err != nil {
						t.Fatal(err)
					}
					return
				}
				turn, err := svc.SendForOwner(ctx, owner, ports.ChatUserMessage{Text: "accepted during inventory"})
				if err != nil {
					t.Fatal(err)
				}
				if action == "completed follow-up" {
					original.emit(ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: turn.ProviderTurnID, TurnState: domain.TurnStateCompleted})
					awaitStoreSnapshot(t, st, controller.ConversationID(), func(s store.ConversationSnapshot) bool {
						return len(s.Turns) == 1 && s.Turns[0].State == domain.TurnStateCompleted && controller.State() == ports.ChatControllerReady
					})
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			if stopped, err := svc.RetireIdleReviewChat(ctx, owner.ID); !errors.Is(err, ports.ErrChatRecoveryInconclusive) || stopped || !svc.HasLiveControllerForOwner(owner) {
				t.Fatalf("stale inventory retired new work/generation: %v, %v", stopped, err)
			}
			if original.backgroundChecks.Load() != 1 || original.calls.Load() != 0 || replacement.calls.Load() != 0 {
				t.Fatal("inventory check did not preserve the active provider")
			}
			saved, _, err := st.GetReviewByID(t.Context(), owner.ID)
			if err != nil || saved.ControllerGeneration == "" || (action == "replacement" && saved.ControllerGeneration == controller.Generation()) {
				t.Fatalf("new work lost controller ownership: %+v, %v", saved, err)
			}
		})
	}
}
