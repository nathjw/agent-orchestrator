package acp

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	acpsdk "github.com/coder/acp-go-sdk"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestACPAutomaticLifecycleRequiresInventory(t *testing.T) {
	for _, reviewer := range []bool{true, false} {
		for _, inventory := range []string{"missing", "background running", "inventory error", "quiescent"} {
			mode := "idle hibernation"
			if reviewer {
				mode = "reviewer retirement"
			}
			t.Run(mode+"/"+inventory, func(t *testing.T) {
				st := sqlitetest.MustOpen(t)
				now := time.Now().UTC()
				workspace := t.TempDir()
				harness := domain.HarnessOpenCodeV2
				if !reviewer {
					harness = domain.HarnessDeepSeek
				}
				if err := st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "inventory", Path: workspace, RegisteredAt: now}); err != nil {
					t.Fatal(err)
				}
				worker, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "inventory", Kind: domain.KindWorker,
					Harness: harness, Mode: domain.SessionModeChat,
					Metadata: domain.SessionMetadata{WorkspacePath: workspace}, CreatedAt: now, UpdatedAt: now})
				if err != nil {
					t.Fatal(err)
				}
				owner := domain.SessionConversationOwner(worker.ID)
				if reviewer {
					owner = domain.ReviewConversationOwner("inventory-review")
					if err := st.UpsertReview(t.Context(), domain.Review{ID: owner.ID, SessionID: worker.ID, ProjectID: worker.ProjectID,
						Harness: domain.ReviewerHarness(worker.Harness), InterfaceMode: domain.ReviewerInterfaceChat,
						CreatedAt: now, UpdatedAt: now}); err != nil {
						t.Fatal(err)
					}
				}
				inventoryErr := errors.New("provider inventory unavailable")
				var checks, stops atomic.Int32
				cfg := Config{Harness: worker.Harness, Probe: func(context.Context) error { return nil },
					Capabilities: ports.ChatCapabilities{ports.ChatCapabilityStreaming: true, ports.ChatCapabilityResume: true,
						ports.ChatCapabilityApprovals: true, ports.ChatCapabilityInterrupt: true},
					ReadOnly: func(LaunchConfig) ReadOnlySession { return ReadOnlySession{Mode: "default"} },
					Launch:   func(context.Context, LaunchConfig) (Launch, error) { return Launch{Command: "fixture"}, nil }}
				if inventory != "missing" {
					cfg.CanHibernate = func(context.Context, *acpsdk.ClientSideConnection, acpsdk.SessionId) (bool, error) {
						checks.Add(1)
						if inventory == "inventory error" {
							return false, inventoryErr
						}
						return inventory == "quiescent", nil
					}
				}
				agent := &fakeAgent{promptNoPermission: true}
				driver := New(cfg, nil)
				spawn := fakeSpawn(agent)
				driver.useTestProcess(func(launch Launch, workspace string) (*process, error) {
					proc, err := spawn(launch, workspace)
					if err == nil {
						stop := proc.stop
						var stoppedOnce sync.Once
						proc.stop = func() error { stoppedOnce.Do(func() { stops.Add(1) }); return stop() }
					}
					return proc, err
				})
				var ids atomic.Int64
				svc := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, Drivers: retirementDriverRegistry{driver: driver},
					NewID:              func() string { return fmt.Sprintf("inventory-%d", ids.Add(1)) },
					HibernationEnabled: func() bool { return true },
					Reader: chatsvc.SnapshotReaderFunc(func(ctx context.Context, id string) (chatsvc.ConversationRows, error) {
						rows, err := st.LoadConversationSnapshot(ctx, id)
						return chatsvc.ConversationRows{Goal: rows.Goal, Conversation: rows.Conversation, ActiveBranch: rows.ActiveBranch,
							Turns: rows.Turns, Messages: rows.Messages, Activities: rows.Activities,
							BranchPoints: rows.BranchPoints, BranchedFromEarlierMessage: rows.BranchedFromEarlierMessage}, err
					})})
				t.Cleanup(func() { _ = svc.StopForOwner(context.Background(), owner) })
				ctrl, err := svc.Start(t.Context(), chatsvc.StartConfig{Owner: owner, SessionID: worker.ID,
					ProjectID: worker.ProjectID, Harness: worker.Harness, WorkspacePath: workspace})
				if err != nil {
					t.Fatal(err)
				}
				turn, err := svc.SendForOwner(t.Context(), owner, ports.ChatUserMessage{Text: "complete review"})
				if err != nil {
					t.Fatal(err)
				}
				for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
					snapshot, err := st.LoadConversationSnapshot(t.Context(), ctrl.ConversationID())
					if err != nil {
						t.Fatal(err)
					}
					if len(snapshot.Turns) == 1 && snapshot.Turns[0].ID == turn.ID &&
						snapshot.Turns[0].State == domain.TurnStateCompleted && ctrl.State() == ports.ChatControllerReady {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("actual ACP turn did not settle")
					}
				}
				worker, _, err = st.GetSession(t.Context(), worker.ID)
				if err != nil {
					t.Fatal(err)
				}
				worker.Metadata.ProviderConversationID = ctrl.ProviderConversationID()
				worker.Activity = domain.Activity{State: domain.ActivityIdle, LastActivityAt: now.Add(-2 * chatsvc.IdleBeforeHibernate)}
				if err := st.UpdateSession(t.Context(), worker); err != nil {
					t.Fatal(err)
				}
				retire := func() (bool, error) { return svc.HibernateChat(t.Context(), worker.ID) }
				if reviewer {
					retire = func() (bool, error) { return svc.RetireIdleReviewChat(t.Context(), owner.ID) }
				}
				// The durable receipt precedes release of the controller's dispatch lock.
				if !reviewer {
					if err := svc.DrainQueued(t.Context(), worker.ID); err != nil {
						t.Fatal(err)
					}
				}
				var stopped bool
				wait := 5 * time.Second
				if inventory == "missing" {
					wait = 500 * time.Millisecond
				}
				for deadline := time.Now().Add(wait); ; time.Sleep(10 * time.Millisecond) {
					stopped, err = retire()
					if stopped || (inventory != "quiescent" && inventory != "missing" && checks.Load() > 0) || (err != nil && !errors.Is(err, ports.ErrChatRecoveryInconclusive)) {
						break
					}
					if time.Now().After(deadline) {
						if inventory == "missing" {
							break
						}
						t.Fatal("ACP inventory was never reached")
					}
				}
				if inventory != "missing" && checks.Load() == 0 {
					t.Fatalf("configured inventory was never called: %v", err)
				}
				if inventory != "inventory error" && err != nil && !errors.Is(err, ports.ErrChatRecoveryInconclusive) {
					t.Fatal(err)
				}
				if inventory == "inventory error" && !errors.Is(err, inventoryErr) {
					t.Fatalf("inventory error was lost: %v", err)
				}
				if stopped != (inventory == "quiescent") || (stopped && stops.Load() != 1) || (!stopped && stops.Load() != 0) {
					t.Fatalf("automatic ACP shutdown: stopped=%v process stops=%d err=%v", stopped, stops.Load(), err)
				}
				agent.mu.Lock()
				closed := agent.closeCalls
				agent.mu.Unlock()
				if closed != 0 {
					t.Fatal("automatic shutdown closed the native conversation")
				}
				if !stopped {
					if !svc.HasLiveControllerForOwner(owner) {
						t.Fatal("unverified provider lost its controller")
					}
					if reviewer {
						saved, _, err := st.GetReviewByID(t.Context(), owner.ID)
						if err != nil || saved.ControllerGeneration == "" {
							t.Fatalf("unverified reviewer lost ownership: %+v, %v", saved, err)
						}
					} else {
						saved, _, err := st.GetSession(t.Context(), worker.ID)
						if err != nil || saved.HibernatedAt != nil || saved.Metadata.ControllerGeneration == "" {
							t.Fatalf("unverified session was hibernated or released: %+v, %v", saved, err)
						}
					}
					if err := svc.StopForOwner(t.Context(), owner); err != nil || stops.Load() != 1 {
						t.Fatalf("explicit stop could not release unverified provider: %v", err)
					}
					agent.mu.Lock()
					closed = agent.closeCalls
					agent.mu.Unlock()
					if closed != 1 {
						t.Fatal("explicit stop failed to close the native conversation")
					}
				}
			})
		}
	}
}
