package acp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	acpsdk "github.com/coder/acp-go-sdk"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/persistenthost"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/processalive"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

type retirementDriverRegistry struct{ driver ports.ChatDriver }

func (r retirementDriverRegistry) Driver(domain.AgentHarness) (ports.ChatDriver, error) {
	return r.driver, nil
}

func (retirementDriverRegistry) SupportsChat(domain.AgentHarness) bool { return true }

func TestReviewerRetirementPreservesNativeACPSessionForResume(t *testing.T) {
	callsPath := filepath.Join(t.TempDir(), "calls.log")
	cfg, start := restartFixture(t, map[string]string{"AO_TEST_PERSISTENT_ACP_CALLS": callsPath})
	cfg.Harness, cfg.Probe = domain.HarnessClaudeCode, func(context.Context) error { return nil }
	// This fixture provider has no background tasks; production Claude uses its
	// native task inventory rather than an absent check.
	cfg.CanHibernate = func(context.Context, *acpsdk.ClientSideConnection, acpsdk.SessionId) (bool, error) { return true, nil }
	cfg.ReadOnly = func(LaunchConfig) ReadOnlySession { return ReadOnlySession{Mode: "default"} }
	cfg.Capabilities = ports.ChatCapabilities{ports.ChatCapabilityResume: true, ports.ChatCapabilityStreaming: true,
		ports.ChatCapabilityApprovals: true, ports.ChatCapabilityInterrupt: true}
	owner := domain.ReviewConversationOwner("acp-retirement")
	hostID := "review-" + owner.ID
	t.Cleanup(func() { _ = persistenthost.Shutdown(context.Background(), start.DataDir, hostID) })
	st := sqlitetest.MustOpen(t)
	now := time.Now().UTC()
	if err := st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "acp-retirement", Path: start.WorkspacePath, RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	worker, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "acp-retirement", Kind: domain.KindWorker,
		Harness: domain.HarnessClaudeCode, Mode: domain.SessionModeChat, Metadata: domain.SessionMetadata{WorkspacePath: start.WorkspacePath},
		CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertReview(t.Context(), domain.Review{ID: owner.ID, SessionID: worker.ID, ProjectID: worker.ProjectID,
		Harness: domain.ReviewerClaudeCode, InterfaceMode: domain.ReviewerInterfaceChat, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	var ids atomic.Int64
	svc := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, DataDir: start.DataDir,
		NewID: func() string { return fmt.Sprintf("retirement-%d", ids.Add(1)) },
		Reader: chatsvc.SnapshotReaderFunc(func(ctx context.Context, id string) (chatsvc.ConversationRows, error) {
			rows, err := st.LoadConversationSnapshot(ctx, id)
			if err != nil {
				return chatsvc.ConversationRows{}, err
			}
			return chatsvc.ConversationRows{Goal: rows.Goal, Conversation: rows.Conversation, ActiveBranch: rows.ActiveBranch,
				Turns: rows.Turns, Messages: rows.Messages, Activities: rows.Activities,
				BranchPoints: rows.BranchPoints, BranchedFromEarlierMessage: rows.BranchedFromEarlierMessage}, nil
		}),
		Drivers: retirementDriverRegistry{driver: New(cfg, nil)}})
	t.Cleanup(func() { _ = svc.StopForOwner(context.Background(), owner) })
	chatCfg := chatsvc.StartConfig{Owner: owner, SessionID: worker.ID, ProjectID: worker.ProjectID,
		Harness: domain.HarnessClaudeCode, WorkspacePath: start.WorkspacePath, DataDir: start.DataDir}
	first, err := svc.Start(t.Context(), chatCfg)
	if err != nil {
		t.Fatal(err)
	}
	sendAndPID := func(controller *chatsvc.Controller) int {
		t.Helper()
		turn, err := svc.SendForOwner(t.Context(), owner, ports.ChatUserMessage{Text: "run"})
		if err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			snapshot, err := st.LoadConversationSnapshot(t.Context(), controller.ConversationID())
			if err != nil {
				t.Fatal(err)
			}
			completed := false
			for _, saved := range snapshot.Turns {
				completed = completed || (saved.ID == turn.ID && saved.State == domain.TurnStateCompleted)
			}
			if completed && controller.State() == ports.ChatControllerReady {
				var pid int
				for _, message := range snapshot.Messages {
					var parsed int
					if _, err := fmt.Sscanf(message.Text, "provider-pid=%d", &parsed); err == nil {
						pid = parsed
					}
				}
				if pid == 0 {
					t.Fatal("native provider did not report its PID")
				}
				return pid
			}
			if time.Now().After(deadline) {
				t.Fatal("native reviewer turn did not settle")
			}
		}
	}
	firstPID, providerID := sendAndPID(first), first.ProviderConversationID()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		retired, err := svc.RetireIdleReviewChat(t.Context(), owner.ID)
		if err != nil && !errors.Is(err, ports.ErrChatRecoveryInconclusive) {
			t.Fatal(err)
		}
		if retired {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("native reviewer did not retire")
		}
	}
	if processalive.Alive(firstPID) {
		t.Fatalf("retired ACP provider %d is still alive", firstPID)
	}
	calls, err := os.ReadFile(callsPath)
	if err != nil || strings.Contains(string(calls), "session/close\n") {
		t.Fatalf("retirement closed native ACP state: %q, %v", calls, err)
	}
	chatCfg.ProviderConversationID = providerID
	second, err := svc.Start(t.Context(), chatCfg)
	if err != nil || second.ProviderConversationID() != providerID || second.ConversationID() != first.ConversationID() {
		t.Fatalf("native reviewer resume: %v", err)
	}
	if secondPID := sendAndPID(second); secondPID == firstPID {
		t.Fatalf("resume reused a stopped provider process: %d", secondPID)
	}
	calls, err = os.ReadFile(callsPath)
	if err != nil || strings.Count(string(calls), "session/resume\n") != 1 {
		t.Fatalf("same native session was not resumed: %q, %v", calls, err)
	}
	if err := svc.StopForOwner(t.Context(), owner); err != nil {
		t.Fatal(err)
	}
	calls, err = os.ReadFile(callsPath)
	if err != nil || strings.Count(string(calls), "session/close\n") != 1 {
		t.Fatalf("explicit reviewer teardown did not close the native session: %q, %v", calls, err)
	}
}
