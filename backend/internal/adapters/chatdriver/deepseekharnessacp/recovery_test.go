package deepseekharnessacp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/deepseekharness"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type recoveryProvider struct {
	dshConversation
	events                       chan ports.ChatEvent
	once                         sync.Once
	host, id                     string
	history                      []ports.ChatEvent
	historyErr, stopErr, idleErr error
	stopped, sent, started       atomic.Int32
	stop                         func()
}

func (p *recoveryProvider) ProviderConversationID() string { return p.id }
func (p *recoveryProvider) ProviderHostIdentity() string   { return p.host }
func (p *recoveryProvider) Events() <-chan ports.ChatEvent { return p.events }
func (p *recoveryProvider) Close() error                   { p.once.Do(func() { close(p.events) }); return nil }
func (p *recoveryProvider) Hibernate() error {
	p.stopped.Add(1)
	if p.stop != nil {
		p.stop()
	}
	_ = p.Close()
	return p.stopErr
}
func (p *recoveryProvider) CanHibernate(context.Context) (bool, error)        { return false, nil }
func (p *recoveryProvider) Terminate() error                                  { return p.Hibernate() }
func (p *recoveryProvider) ReconnectedLive() bool                             { return false }
func (p *recoveryProvider) CheckStartupIntegrationIdle(context.Context) error { return p.idleErr }
func (p *recoveryProvider) ReadHistory(context.Context) ([]ports.ChatEvent, error) {
	return p.history, p.historyErr
}
func (p *recoveryProvider) SendTurn(context.Context, ports.ChatUserMessage) (ports.ChatTurnRef, error) {
	p.sent.Add(1)
	return ports.ChatTurnRef{ProviderTurnID: "prepared"}, nil
}
func (p *recoveryProvider) StartDeferredTurn(string) error { p.started.Add(1); return nil }
func (p *recoveryProvider) DiscardDeferredTurn(string)     {}

func recoveryFixture(t *testing.T) (*recoveryConversation, *recoveryProvider, *recoveryProvider, *atomic.Int32) {
	t.Helper()
	history := []ports.ChatEvent{
		{Kind: ports.ChatEventTurnStarted, ProviderTurnID: "native-turn"},
		{Kind: ports.ChatEventUserMessageCompleted, ProviderTurnID: "native-turn", Text: "earlier request"},
		{Kind: ports.ChatEventMessageCompleted, ProviderTurnID: "native-turn", Text: "earlier answer"},
		{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: "native-turn", TurnState: domain.TurnStateRecovered},
	}
	old := &recoveryProvider{events: make(chan ports.ChatEvent, 8), host: "old-host", id: "native-thread", history: history}
	fresh := &recoveryProvider{events: make(chan ports.ChatEvent, 8), host: "new-host", id: old.id, history: history}
	cfg := ports.ChatResumeConfig{SessionID: "task", ProviderConversationID: old.id, ProviderScopeID: "scope", DataDir: t.TempDir(), WorkspacePath: t.TempDir(), Permissions: ports.PermissionModeAcceptEdits, Model: "selected", Effort: "high", SystemPrompt: "standing"}
	wrapped, err := (&workspaceDriver{}).wrapRecovery(old, cfg)
	if err != nil {
		t.Fatal(err)
	}
	c := wrapped.(*recoveryConversation)
	launches := &atomic.Int32{}
	c.resume = func(ctx context.Context, got ports.ChatResumeConfig) (ports.ChatConversation, error) {
		launches.Add(1)
		if old.stopped.Load() != 1 {
			t.Error("replacement launched before confirmed stop")
		}
		if got.ProviderConversationID != cfg.ProviderConversationID || got.SessionID != cfg.SessionID || got.WorkspacePath != cfg.WorkspacePath || got.ProviderScopeID != cfg.ProviderScopeID || got.SystemPrompt != cfg.SystemPrompt || got.Permissions != ports.PermissionModeAcceptEdits || got.Model != "selected" || got.Effort != "high" || got.FreshIfMissing || got.ReconnectOnly {
			t.Errorf("resume changed identity/settings: %#v", got)
		}
		err := deepseekharness.WritePolicySelection(ctx, cfg.DataDir, string(cfg.SessionID), cfg.ProviderScopeID, "workspace-write")
		return fresh, err
	}
	t.Cleanup(func() { _ = c.Close(); _ = old.Close(); _ = fresh.Close() })
	return c, old, fresh, launches
}
func recoverySettings() ports.ChatTurnSettings {
	return ports.ChatTurnSettings{Approval: ports.PermissionModeAcceptEdits, Model: "selected", Effort: "high"}
}
func allowRecovery(ctx context.Context, _ []ports.ChatEvent) error { return ctx.Err() }

func TestIntegrationRecoveryPreservesConversationAndDefersPrompt(t *testing.T) {
	c, old, fresh, launches := recoveryFixture(t)
	if err := c.PrepareStartupIntegration(t.Context(), recoverySettings(), allowRecovery); err != nil {
		t.Fatal(err)
	}
	if launches.Load() != 1 || old.stopped.Load() != 1 || fresh.sent.Load() != 0 || fresh.started.Load() != 0 {
		t.Fatal("recovery dispatched a prompt or duplicated a provider")
	}
	if err := c.PrepareStartupIntegration(t.Context(), recoverySettings(), allowRecovery); err != nil {
		t.Fatal(err)
	}
	ref, err := c.SendTurn(t.Context(), ports.ChatUserMessage{Text: "continue"})
	if err != nil {
		t.Fatal(err)
	}
	if fresh.started.Load() != 0 {
		t.Fatal("prompt crossed durable binding boundary")
	}
	if err := c.StartDeferredTurn(ref.ProviderTurnID); err != nil {
		t.Fatal(err)
	}
	if launches.Load() != 1 || fresh.sent.Load() != 1 || fresh.started.Load() != 1 {
		t.Fatal("continuation did not execute once")
	}
	fresh.events <- ports.ChatEvent{Kind: ports.ChatEventMessageCompleted, Text: "new answer"}
	deadline := time.After(time.Second)
	for {
		select {
		case e := <-c.Events():
			if e.Text == "new answer" {
				return
			}
		case <-deadline:
			t.Fatal("replacement event stream was lost")
		}
	}
}

func TestIntegrationRecoveryRefusesUnsafeBoundaries(t *testing.T) {
	for _, name := range []string{"unsettled", "missing history", "empty history", "shutdown failed", "shutdown uncertain", "changed history", "missing replacement history", "cancel before launch", "model unavailable"} {
		t.Run(name, func(t *testing.T) {
			c, old, fresh, launches := recoveryFixture(t)
			guard := allowRecovery
			switch name {
			case "unsettled":
				old.idleErr = ports.ErrChatHistoryUnsettled
			case "missing history":
				old.historyErr = os.ErrNotExist
			case "empty history":
				old.history = nil
			case "shutdown failed":
				old.stopErr = errors.New("stop refused")
			case "shutdown uncertain":
				old.stopErr = ports.ErrChatRecoveryInconclusive
			case "changed history":
				fresh.history = append([]ports.ChatEvent(nil), fresh.history...)
				fresh.history[2].Text = "different"
			case "missing replacement history":
				fresh.historyErr = ports.ErrChatHistoryUnavailable
			case "cancel before launch":
				guard = func(ctx context.Context, h []ports.ChatEvent) error {
					if old.stopped.Load() > 0 {
						return context.Canceled
					}
					return nil
				}
			case "model unavailable":
				c.resume = func(context.Context, ports.ChatResumeConfig) (ports.ChatConversation, error) {
					launches.Add(1)
					return nil, errors.New("model server unavailable")
				}
			}
			if err := c.PrepareStartupIntegration(t.Context(), recoverySettings(), guard); err == nil {
				t.Fatal("unsafe recovery succeeded")
			}
			if old.sent.Load() != 0 || fresh.sent.Load() != 0 {
				t.Fatal("replayed a prompt")
			}
			if launches.Load() > 1 {
				t.Fatal("unbounded retry")
			}
			if (name == "unsettled" || name == "missing history" || name == "empty history") && old.stopped.Load() != 0 {
				t.Fatal("stopped without settlement/history proof")
			}
			if (name == "shutdown failed" || name == "shutdown uncertain" || name == "cancel before launch") && launches.Load() != 0 {
				t.Fatal("launched without shutdown/permission proof")
			}
		})
	}
}

func TestIntegrationRecoveryCompatibleProviderStaysAlive(t *testing.T) {
	c, old, _, launches := recoveryFixture(t)
	if err := deepseekharness.WritePolicySelection(t.Context(), c.cfg.DataDir, string(c.cfg.SessionID), c.cfg.ProviderScopeID, "workspace-write"); err != nil {
		t.Fatal(err)
	}
	old.historyErr = errors.New("model server unavailable")
	if err := c.PrepareStartupIntegration(t.Context(), recoverySettings(), allowRecovery); err != nil {
		t.Fatal(err)
	}
	if launches.Load() != 0 || old.stopped.Load() != 0 {
		t.Fatal("compatible provider restarted")
	}
}

func TestIntegrationRecoveryConcurrentStopPreventsLaunch(t *testing.T) {
	c, old, _, launches := recoveryFixture(t)
	stopping := make(chan struct{})
	release := make(chan struct{})
	var stopOnce sync.Once
	old.stop = func() { stopOnce.Do(func() { close(stopping); <-release }) }
	result := make(chan error, 1)
	go func() { result <- c.PrepareStartupIntegration(context.Background(), recoverySettings(), allowRecovery) }()
	<-stopping
	closed := make(chan error, 1)
	go func() { closed <- c.Terminate() }()
	// Teardown cancellation is observable before it waits for the provider lock.
	deadline := time.Now().Add(time.Second)
	for {
		c.cancelMu.Lock()
		stopped := c.closed
		c.cancelMu.Unlock()
		if stopped {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Stop did not cancel recovery")
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("recovery result: %v", err)
	}
	<-closed
	if launches.Load() != 0 {
		t.Fatal("Stop lost to replacement launch")
	}
}

func TestIntegrationRecoveryRestartRetainsSpentAttempt(t *testing.T) {
	c, old, _, launches := recoveryFixture(t)
	digest, _ := recoveryHistoryDigest(old.history)
	for _, phase := range []string{"stopping", "stopped", "launching"} {
		if err := writeIntegrationRecovery(recoveryPath(c.cfg), integrationRecovery{Host: old.host, NativeID: old.id, Version: deepseekharness.PolicyIntegrationVersion(), History: digest, Phase: phase, LaunchAttempts: 1}); err != nil {
			t.Fatal(err)
		}
		if err := c.PrepareStartupIntegration(t.Context(), recoverySettings(), allowRecovery); err == nil {
			t.Fatal("repeated spent host attempt after restart")
		}
	}
	if launches.Load() != 0 || old.stopped.Load() != 0 {
		t.Fatal("restart repeated shutdown or launch")
	}
}

func TestIntegrationRecoveryRestartVerifiesSurvivingReplacement(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(map[bool]string{false: "same history", true: "changed history"}[changed], func(t *testing.T) {
			c, old, _, launches := recoveryFixture(t)
			digest, _ := recoveryHistoryDigest(old.history)
			if changed {
				digest = "different"
			}
			if err := writeIntegrationRecovery(recoveryPath(c.cfg), integrationRecovery{Host: "previous-host", NativeID: old.id, Version: deepseekharness.PolicyIntegrationVersion(), History: digest, Phase: "launching", LaunchAttempts: 1}); err != nil {
				t.Fatal(err)
			}
			if err := deepseekharness.WritePolicySelection(t.Context(), c.cfg.DataDir, string(c.cfg.SessionID), c.cfg.ProviderScopeID, "workspace-write"); err != nil {
				t.Fatal(err)
			}
			err := c.PrepareStartupIntegration(t.Context(), recoverySettings(), allowRecovery)
			if (err != nil) != changed {
				t.Fatalf("history verification: %v", err)
			}
			if launches.Load() != 0 || old.stopped.Load() != 0 {
				t.Fatal("restarted an existing replacement")
			}
		})
	}
}

func TestIntegrationRecoveryRestartBoundsLaunches(t *testing.T) {
	c, old, _, _ := recoveryFixture(t)
	digest, _ := recoveryHistoryDigest(old.history)
	if err := writeIntegrationRecovery(recoveryPath(c.cfg), integrationRecovery{Host: old.host, NativeID: old.id, Version: deepseekharness.PolicyIntegrationVersion(), History: digest, Phase: "stopped"}); err != nil {
		t.Fatal(err)
	}
	launches := 0
	confirmations := 0
	open := func(_ context.Context, cfg ports.ChatResumeConfig) (ports.ChatConversation, error) {
		if cfg.ReconnectOnly {
			return nil, ports.ErrChatHostNotRunning
		}
		launches++
		if cfg.FreshIfMissing {
			t.Fatal("restart allowed empty-session fallback")
		}
		return nil, errors.New("model provider unavailable")
	}
	confirm := func(_ context.Context, host string) error {
		confirmations++
		if host != old.host {
			t.Fatal("shutdown fence changed")
		}
		return nil
	}
	cfg := c.cfg
	cfg.FreshIfMissing = true
	for range 4 {
		if _, err := resumeIntegrationProvider(t.Context(), cfg, open, confirm); err == nil {
			t.Fatal("unavailable model succeeded")
		}
	}
	if launches != 2 || confirmations != 2 {
		t.Fatalf("launches=%d confirmations=%d; durable budget lost", launches, confirmations)
	}
	journal, _, err := readIntegrationRecovery(recoveryPath(cfg))
	if err != nil || journal.LaunchAttempts != 2 {
		t.Fatalf("journal=%+v err=%v", journal, err)
	}
}

func TestIntegrationRecoveryRestartRequiresConfirmedDeath(t *testing.T) {
	for _, name := range []string{"uncertain", "cancelled", "reconnect only"} {
		t.Run(name, func(t *testing.T) {
			c, old, _, _ := recoveryFixture(t)
			digest, _ := recoveryHistoryDigest(old.history)
			path := recoveryPath(c.cfg)
			if err := writeIntegrationRecovery(path, integrationRecovery{Host: old.host, NativeID: old.id, Version: deepseekharness.PolicyIntegrationVersion(), History: digest, Phase: "stopping"}); err != nil {
				t.Fatal(err)
			}
			cfg := c.cfg
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if name == "cancelled" {
				cancel()
			}
			if name == "reconnect only" {
				cfg.ReconnectOnly = true
			}
			open := func(_ context.Context, cfg ports.ChatResumeConfig) (ports.ChatConversation, error) {
				if !cfg.ReconnectOnly {
					t.Fatal("launched without confirmed old provider death")
				}
				return nil, ports.ErrChatHostNotRunning
			}
			_, err := resumeIntegrationProvider(ctx, cfg, open, func(context.Context, string) error { return ports.ErrChatRecoveryInconclusive })
			if err == nil {
				t.Fatal("uncertain restart accepted")
			}
			journal, _, err := readIntegrationRecovery(path)
			if err != nil || journal.LaunchAttempts != 0 {
				t.Fatal("spent launch budget without shutdown proof")
			}
		})
	}
}

func TestIntegrationRecoveryRestartAdoptsExistingReplacement(t *testing.T) {
	c, old, fresh, _ := recoveryFixture(t)
	digest, _ := recoveryHistoryDigest(old.history)
	if err := writeIntegrationRecovery(recoveryPath(c.cfg), integrationRecovery{Host: old.host, NativeID: old.id, Version: deepseekharness.PolicyIntegrationVersion(), History: digest, Phase: "launching", LaunchAttempts: 1}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	got, err := resumeIntegrationProvider(t.Context(), c.cfg, func(_ context.Context, cfg ports.ChatResumeConfig) (ports.ChatConversation, error) {
		calls++
		if !cfg.ReconnectOnly {
			t.Fatal("duplicate provider launch")
		}
		return fresh, nil
	}, func(context.Context, string) error { t.Fatal("stopped surviving replacement"); return nil })
	if err != nil || got != fresh || calls != 1 {
		t.Fatalf("adopt: %v %v %d", got, err, calls)
	}
}

func TestIntegrationRecoveryCloseDrainsReceipts(t *testing.T) {
	c, old, _, _ := recoveryFixture(t)
	old.events <- ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderEventID: "durable-receipt", TurnState: domain.TurnStateCompleted}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	timer := time.After(time.Second)
	found := false
	for {
		select {
		case event, ok := <-c.Events():
			if !ok {
				if !found {
					t.Fatal("Close discarded provider receipt")
				}
				return
			}
			if event.ProviderEventID == "durable-receipt" {
				found = true
			}
		case <-timer:
			t.Fatal("Close did not settle event stream")
		}
	}
}

func TestIntegrationRecoveryConcurrentContinuationsShareReplacement(t *testing.T) {
	c, old, _, launches := recoveryFixture(t)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if err := c.PrepareStartupIntegration(t.Context(), recoverySettings(), allowRecovery); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if launches.Load() != 1 || old.stopped.Load() != 1 {
		t.Fatal("concurrent continuations duplicated replacement")
	}
}

func TestIntegrationRecoveryNeverDispatchesUnverifiedRestart(t *testing.T) {
	c, old, _, _ := recoveryFixture(t)
	digest, _ := recoveryHistoryDigest(old.history)
	if err := writeIntegrationRecovery(recoveryPath(c.cfg), integrationRecovery{Host: "previous-host", NativeID: old.id, Version: deepseekharness.PolicyIntegrationVersion(), History: digest, Phase: "launching", LaunchAttempts: 1}); err != nil {
		t.Fatal(err)
	}
	if err := deepseekharness.WritePolicySelection(t.Context(), c.cfg.DataDir, string(c.cfg.SessionID), c.cfg.ProviderScopeID, "workspace-write"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SendTurn(t.Context(), ports.ChatUserMessage{Text: "continue"}); err == nil {
		t.Fatal("unverified restart dispatched")
	}
	if _, err := c.Steer(t.Context(), "turn", ports.ChatUserMessage{Text: "correction"}); err == nil {
		t.Fatal("unverified restart accepted steering")
	}
	if old.sent.Load() != 0 {
		t.Fatal("prompt reached provider")
	}
}

func TestIntegrationRecoveryVersionMismatch(t *testing.T) {
	c, old, _, launches := recoveryFixture(t)
	if err := deepseekharness.WritePolicySelection(t.Context(), c.cfg.DataDir, string(c.cfg.SessionID), c.cfg.ProviderScopeID, "workspace-write"); err != nil {
		t.Fatal(err)
	}
	paths, err := filepath.Glob(filepath.Join(c.cfg.DataDir, "agent-runtime", "deepseek-harness", "policy-selection-*.json"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("policy paths: %v %v", paths, err)
	}
	if err := os.WriteFile(paths[0], []byte(`{"mode":"workspace-write","integration":"previous-integration"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.PrepareStartupIntegration(t.Context(), recoverySettings(), allowRecovery); err != nil {
		t.Fatal(err)
	}
	if launches.Load() != 1 || old.stopped.Load() != 1 {
		t.Fatal("stale integration did not recover once")
	}
}

func TestIntegrationRecoveryRetainsFailedNativeTurn(t *testing.T) {
	c, old, fresh, launches := recoveryFixture(t)
	old.history[len(old.history)-1].TurnState = domain.TurnStateFailed
	if err := c.PrepareStartupIntegration(t.Context(), recoverySettings(), allowRecovery); err != nil {
		t.Fatal(err)
	}
	if launches.Load() != 1 || fresh.history[len(fresh.history)-1].TurnState != domain.TurnStateFailed || old.sent.Load() != 0 || fresh.sent.Load() != 0 {
		t.Fatal("recovery replayed or relabelled the failed model turn")
	}
}

func (p *recoveryProvider) PreservesProviderOnClose() bool { return true }

func TestIntegrationRecoveryDisconnectDoesNotDeadlockGuard(t *testing.T) {
	c, old, _, launches := recoveryFixture(t)
	// Reproduce Controller.projectUnit's disconnect lock order: it holds its
	// mutex while asking the provider whether Close preserves the process.
	var controllerMu sync.Mutex
	projectionLocked := make(chan struct{})
	projected := make(chan struct{})
	abort := make(chan struct{})
	var abortOnce sync.Once
	defer abortOnce.Do(func() { close(abort) })
	go func() {
		controllerMu.Lock()
		defer controllerMu.Unlock()
		close(projectionLocked)
		event := <-c.Events()
		if !errors.Is(event.Err, ports.ErrChatRecoveryInconclusive) {
			t.Error("expected disconnect event")
		}
		if !c.PreservesProviderOnClose() {
			t.Error("disconnect lost provider preservation")
		}
		close(projected)
	}()
	<-projectionLocked
	guardEntered := make(chan struct{})
	prepared := make(chan error, 1)
	go func() {
		prepared <- c.PrepareStartupIntegration(t.Context(), recoverySettings(), func(context.Context, []ports.ChatEvent) error {
			close(guardEntered)
			// Waiting for projection before taking controllerMu makes the inversion
			// deterministic. abort releases the old implementation on test failure.
			select {
			case <-projected:
			case <-abort:
				return ports.ErrChatRecoveryInconclusive
			}
			controllerMu.Lock()
			defer controllerMu.Unlock()
			return ports.ErrChatRecoveryInconclusive
		})
	}()
	<-guardEntered
	old.events <- ports.ChatEvent{Kind: ports.ChatEventControllerState, ControllerState: ports.ChatControllerStopped, Err: ports.ErrChatRecoveryInconclusive}
	select {
	case err := <-prepared:
		if !errors.Is(err, ports.ErrChatRecoveryInconclusive) {
			t.Fatalf("disconnect guard: %v", err)
		}
	case <-time.After(time.Second):
		abortOnce.Do(func() { close(abort) })
		<-prepared
		<-projected
		t.Fatal("disconnect projection and preparation guard deadlocked")
	}
	stopped := make(chan error, 1)
	go func() { stopped <- c.Terminate() }()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Stop blocked after concurrent disconnect")
	}
	if launches.Load() != 0 {
		t.Fatal("disconnected provider launched a replacement")
	}
}

func TestIntegrationRecoveryGuardAllowsStopAtEveryBoundary(t *testing.T) {
	for stopAt := 1; stopAt <= 4; stopAt++ {
		t.Run(fmt.Sprintf("guard-%d", stopAt), func(t *testing.T) {
			c, old, fresh, launches := recoveryFixture(t)
			calls := 0
			err := c.PrepareStartupIntegration(t.Context(), recoverySettings(), func(context.Context, []ports.ChatEvent) error {
				calls++
				if calls != stopAt {
					return nil
				}
				closed := make(chan error, 1)
				go func() { closed <- c.Close() }()
				select {
				case err := <-closed:
					if err != nil {
						t.Error(err)
					}
				case <-time.After(time.Second):
					return errors.New("provider lock blocked Close during guard")
				}
				// Deliberately ignore cancellation: preparation must recheck it after
				// reacquiring the provider lock, before making another recovery mutation.
				return nil
			})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Stop at guard %d: %v", stopAt, err)
			}
			wantLaunches := int32(0)
			if stopAt == 4 {
				wantLaunches = 1
				if fresh.stopped.Load() != 1 {
					t.Fatal("cancelled replacement was not stopped")
				}
			}
			if launches.Load() != wantLaunches || old.sent.Load() != 0 || fresh.sent.Load() != 0 {
				t.Fatal("Stop allowed a later launch or prompt")
			}
		})
	}
}
