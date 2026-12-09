package daemon

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	reviewcore "github.com/aoagents/agent-orchestrator/backend/internal/review"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestChatLauncherForwardsSessionRelay(t *testing.T) {
	// Exercise the production wrapper through the required launcher interface,
	// rather than a fake that accidentally supplies extra methods.
	store := sqlitetest.MustOpen(t)
	created, err := store.CreateSession(context.Background(), domain.SessionRecord{
		Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeChat,
	})
	if err != nil {
		t.Fatal(err)
	}
	var launcher sessionmanager.ChatLauncher = chatLauncher{svc: chatsvc.New(chatsvc.Options{Sessions: store})}
	for _, tc := range []struct {
		name, clientID string
		options        ports.MessageDeliveryOptions
	}{
		{name: "session-origin send", options: ports.MessageDeliveryOptions{SenderSessionID: "orchestrator-1"}},
		{name: "user-authored outbox replay", clientID: "queued-message-1", options: ports.MessageDeliveryOptions{AuthoredByUser: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, err := launcher.RelaySessionChatTurn(context.Background(), created.ID, "direction", tc.clientID, tc.options)
			// No controller was started: reaching this service error proves forwarding
			// across the real wrapper instead of failing with session relay unavailable.
			if id != "" || !errors.Is(err, chatsvc.ErrNoController) {
				t.Fatalf("relay = (%q, %v), want chat service's missing-controller error", id, err)
			}
		})
	}
}

// Return a sentinel at the driver boundary: exercise the real daemon wrapper
// and Chat service without starting a provider or sending a review prompt.
type reviewerApprovalProbe struct {
	ports.ChatDriver
	ports.ChatDriverRegistry
	started ports.ChatStartConfig
}

func (p *reviewerApprovalProbe) Harness() domain.AgentHarness          { return domain.HarnessCodex }
func (p *reviewerApprovalProbe) SupportsChat(domain.AgentHarness) bool { return true }

var errReviewerApprovalProbe = errors.New("reviewer approval probe reached driver")

func (p *reviewerApprovalProbe) Driver(domain.AgentHarness) (ports.ChatDriver, error) { return p, nil }
func (p *reviewerApprovalProbe) Probe(context.Context) (ports.ChatCapabilities, error) {
	return ports.ChatCapabilities{ports.ChatCapabilityStreaming: true, ports.ChatCapabilityApprovals: true, ports.ChatCapabilityInterrupt: true, ports.ChatCapabilityResume: true}, nil
}
func (p *reviewerApprovalProbe) Start(_ context.Context, cfg ports.ChatStartConfig) (ports.ChatConversation, error) {
	p.started = cfg
	return nil, errReviewerApprovalProbe
}

func TestReviewerLaunchApprovalCapabilitiesThroughDaemon(t *testing.T) {
	for _, harness := range []domain.AgentHarness{domain.HarnessCodex, domain.HarnessOpenCodeV2, domain.HarnessClaudeCode, domain.HarnessDeepSeek} {
		t.Run(string(harness), func(t *testing.T) {
			for _, mode := range []ports.PermissionMode{"", ports.PermissionModeDefault, ports.PermissionModeAuto, ports.PermissionModeAcceptEdits, ports.PermissionModeBypassPermissions} {
				t.Run(string(mode), func(t *testing.T) {
					ctx := context.Background()
					store := sqlitetest.MustOpen(t)
					path := t.TempDir()
					now := time.Now().UTC()
					if err := store.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: path, RegisteredAt: now}); err != nil {
						t.Fatal(err)
					}
					worker, err := store.CreateSession(ctx, domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeChat})
					if err != nil {
						t.Fatal(err)
					}
					if err := store.UpsertReview(ctx, domain.Review{ID: "approval-review", SessionID: worker.ID, ProjectID: "p", Harness: domain.ReviewerHarness(harness), CreatedAt: now, UpdatedAt: now}); err != nil {
						t.Fatal(err)
					}
					probe := &reviewerApprovalProbe{}
					launcher := chatLauncher{svc: chatsvc.New(chatsvc.Options{Store: store, Sessions: store, Drivers: probe, Log: slog.New(slog.DiscardHandler), NewID: func() string { return "approval-conversation" }})}
					_, err = launcher.StartReviewChat(ctx, reviewcore.ReviewerChatStart{ReviewID: "approval-review", WorkerID: worker.ID, ProjectID: "p", Harness: harness, WorkspacePath: path, Permissions: mode})
					if !errors.Is(err, errReviewerApprovalProbe) {
						t.Fatalf("launch err=%v", err)
					}
					want := ports.NormalizePermissionMode(mode)
					readOnly := want == ports.PermissionModeDefault
					if harness == domain.HarnessOpenCodeV2 {
						want = mode
					}
					if harness == domain.HarnessClaudeCode {
						want, readOnly = ports.PermissionModeAuto, true
					}
					if probe.started.Permissions != want || probe.started.ReadOnly != readOnly {
						t.Fatalf("driver approval=%q readonly=%v, want %q", probe.started.Permissions, probe.started.ReadOnly, want)
					}
				})
			}
		})
	}
}
