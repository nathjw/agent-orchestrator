package deepseekharnessacp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/deepseekharness"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/hookutil"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/persistenthost"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// One shutdown per captured host and at most two launch reservations, including
// interrupted attempts. The journal is independent of the daemon
// lifetime and contains no prompt, credentials, or permission override.
type integrationRecovery struct {
	Host           string `json:"host"`
	NativeID       string `json:"nativeId"`
	Version        string `json:"version"`
	History        string `json:"history"`
	Phase          string `json:"phase"`
	LaunchAttempts int    `json:"launchAttempts"`
}

func recoveryPath(cfg ports.ChatResumeConfig) string {
	sum := sha256.Sum256([]byte(string(cfg.SessionID) + "\x00" + cfg.ProviderScopeID))
	return filepath.Join(cfg.DataDir, "agent-runtime", "deepseek-harness", fmt.Sprintf("integration-recovery-%x.json", sum[:16]))
}

func (d *workspaceDriver) Start(ctx context.Context, cfg ports.ChatStartConfig) (ports.ChatConversation, error) {
	conv, err := d.Driver.Start(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return d.wrapRecovery(conv, ports.ChatResumeConfig{
		SessionID: cfg.SessionID, DataDir: cfg.DataDir, WorkspacePath: cfg.WorkspacePath,
		Env: cfg.Env, PrepareEnv: cfg.PrepareEnv, Model: cfg.Model, Effort: cfg.Effort,
		Permissions: cfg.Permissions, ReadOnly: cfg.ReadOnly, SystemPrompt: cfg.SystemPrompt,
		ProviderScopeID: cfg.ProviderScopeID, ProviderIDsScoped: cfg.ProviderIDsScoped,
		AdditionalDirectories: cfg.AdditionalDirectories, MCPServers: cfg.MCPServers,
		ProviderConversationID: conv.ProviderConversationID(),
	})
}

func (d *workspaceDriver) Resume(ctx context.Context, cfg ports.ChatResumeConfig) (ports.ChatConversation, error) {
	conv, err := resumeIntegrationProvider(ctx, cfg, d.Driver.Resume, func(ctx context.Context, host string) error {
		return persistenthost.ShutdownOwned(ctx, cfg.DataDir, string(cfg.SessionID), host)
	})
	if err != nil {
		return nil, err
	}
	return d.wrapRecovery(conv, cfg)
}

func resumeIntegrationProvider(ctx context.Context, cfg ports.ChatResumeConfig, open func(context.Context, ports.ChatResumeConfig) (ports.ChatConversation, error), confirmStopped func(context.Context, string) error) (ports.ChatConversation, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	path := recoveryPath(cfg)
	journal, exists, err := readIntegrationRecovery(path)
	if err != nil {
		return nil, err
	}
	if exists && journal.NativeID == cfg.ProviderConversationID && journal.Phase != "complete" {
		ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		// Reattachment is read-only and does not spend another launch. A missing
		// descriptor alone is insufficient: confirm the captured old process exited.
		reconnect := cfg
		reconnect.ReconnectOnly = true
		conv, err := open(ctx, reconnect)
		if err == nil {
			return conv, nil
		}
		if !errors.Is(err, ports.ErrChatHostNotRunning) || cfg.ReconnectOnly {
			return nil, err
		}
		if journal.LaunchAttempts >= 2 {
			return nil, fmt.Errorf("DSH integration recovery exhausted; native conversation %s retained; inspect provider/history and recovery record %s", cfg.ProviderConversationID, path)
		}
		if err := confirmStopped(ctx, journal.Host); err != nil {
			return nil, fmt.Errorf("DSH integration recovery cannot confirm old provider shutdown: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		journal.LaunchAttempts++
		journal.Phase = "launching"
		if err := writeIntegrationRecovery(path, journal); err != nil {
			return nil, err
		}
		cfg.FreshIfMissing = false
		return open(ctx, cfg)
	}
	return open(ctx, cfg)
}

func readIntegrationRecovery(path string) (integrationRecovery, bool, error) {
	var journal integrationRecovery
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return journal, false, nil
	}
	if err != nil {
		return journal, false, err
	}
	if err := json.Unmarshal(raw, &journal); err != nil {
		return journal, false, err
	}
	if journal.Host == "" || journal.NativeID == "" || journal.Version == "" || journal.History == "" || journal.LaunchAttempts < 0 || journal.LaunchAttempts > 2 {
		return journal, false, errors.New("invalid DSH integration recovery record")
	}
	switch journal.Phase {
	case "stopping", "stopped", "launching", "complete":
	default:
		return journal, false, errors.New("invalid DSH recovery phase")
	}
	return journal, true, nil
}
func writeIntegrationRecovery(path string, journal integrationRecovery) error {
	raw, err := json.Marshal(journal)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return hookutil.AtomicWriteFile(path, raw, 0o600)
}

func (d *workspaceDriver) Reconnect(ctx context.Context, cfg ports.ChatResumeConfig) (ports.ChatConversation, error) {
	cfg.ReconnectOnly = true
	return d.Resume(ctx, cfg)
}

// DSH's native ACP wrapper retains these optional contracts. Check the complete
// shape once, before publishing it, instead of asserting capabilities per call.
type dshConversation interface {
	ports.ChatConversation
	ports.ChatProviderPreserver
	ports.ChatProviderTerminator
	ports.ChatProviderHibernator
	ports.ChatProviderHostIdentity
	ports.ChatLiveReconnector
	ports.ChatLiveReconnectActivator
	ports.ChatProviderEventAcknowledger
	ports.ChatDeferredTurnStarter
	ports.ChatHistoryRefresher
	ports.ChatConfigOptionController
	ports.ChatCompactor
	ports.ChatSteerer
	ports.ChatSteerWithdrawer
	ports.ChatSkillLister
	ports.ChatContextInspector
	ports.ChatForkDeleter
	ports.ChatInputResponder
	CheckStartupIntegrationIdle(context.Context) error
}

// The outer stream and controller stay stable while an idle native provider is
// replaced. All calls use the current provider; teardown cancels recovery first.
type recoveryConversation struct {
	// Serialize replacements independently of provider access: controller guards
	// must run without mu because projection may read provider metadata while
	// holding the controller's mutex. Only preparation replaces current.
	prepareMu  sync.Mutex
	mu         sync.RWMutex
	current    dshConversation
	cfg        ports.ChatResumeConfig
	resume     func(context.Context, ports.ChatResumeConfig) (ports.ChatConversation, error)
	events     chan ports.ChatEvent
	next       chan ports.ChatConversation
	notices    chan ports.ChatEvent
	done       chan struct{}
	once       sync.Once
	recovering atomic.Bool
	cancelMu   sync.Mutex
	cancel     context.CancelFunc
	closed     bool
}

func (d *workspaceDriver) wrapRecovery(conv ports.ChatConversation, cfg ports.ChatResumeConfig) (ports.ChatConversation, error) {
	// Review-owned providers retain their separate permission and lifecycle policy.
	if cfg.ReadOnly || cfg.Env["AO_REVIEW_SESSION_ID"] != "" {
		return conv, nil
	}
	current, ok := conv.(dshConversation)
	if !ok {
		_ = conv.Close()
		return nil, errors.New("DSH provider lacks required recovery lifecycle contracts")
	}
	cfg.ProviderConversationID = conv.ProviderConversationID()
	c := &recoveryConversation{current: current, cfg: cfg, resume: d.Driver.Resume,
		events: make(chan ports.ChatEvent, 256), next: make(chan ports.ChatConversation, 1),
		notices: make(chan ports.ChatEvent, 4), done: make(chan struct{})}
	go c.relay(conv)
	return c, nil
}

func (c *recoveryConversation) relay(conv ports.ChatConversation) {
	defer close(c.events)
	emit := func(e ports.ChatEvent) bool {
		select {
		case c.events <- e:
			return true
		case <-c.done:
			return false
		}
	}
	for {
		select {
		case <-c.done:
			return
		case e := <-c.notices:
			if !emit(e) {
				return
			}
		case e, ok := <-conv.Events():
			if !ok {
				if !c.recovering.Load() {
					return
				}
				select {
				case conv = <-c.next:
					c.recovering.Store(false)
					continue
				case <-c.done:
					return
				}
			}
			if c.recovering.Load() && (e.Kind == ports.ChatEventControllerState || e.Kind == ports.ChatEventError) {
				continue
			}
			if !emit(e) {
				return
			}
		}
	}
}

func (c *recoveryConversation) Events() <-chan ports.ChatEvent { return c.events }

// PrepareStartupIntegration is called only before an undispatched turn. A model
// error never reaches this path as a recovery signal and no prompt is retried.
func (c *recoveryConversation) PrepareStartupIntegration(ctx context.Context, settings ports.ChatTurnSettings, guard func(context.Context, []ports.ChatEvent) error) error {
	c.prepareMu.Lock()
	defer c.prepareMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	check := deepseekharness.CheckPolicyIntegration(ctx, c.cfg.DataDir, string(c.cfg.SessionID), c.cfg.ProviderScopeID)
	path := recoveryPath(c.cfg)
	previous, exists, err := readIntegrationRecovery(path)
	if err != nil {
		return err
	}
	pending := exists && previous.NativeID == c.cfg.ProviderConversationID && previous.Phase != "complete"
	if check == nil && !pending {
		return nil
	}
	if check != nil && !errors.Is(check, deepseekharness.ErrStartupIntegrationUnavailable) {
		return check
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	c.cancelMu.Lock()
	if c.closed {
		c.cancelMu.Unlock()
		return errors.New("DSH provider was stopped")
	}
	c.cancel = cancel
	c.cancelMu.Unlock()
	defer func() { c.cancelMu.Lock(); c.cancel = nil; c.cancelMu.Unlock() }()
	validate := func(history []ports.ChatEvent) error {
		err := func() error {
			c.mu.Unlock()
			defer c.mu.Lock()
			return guard(ctx, history)
		}()
		if err != nil {
			return err
		}
		// Close can finish while the guard runs. Its cancellation and stop intent
		// must win before recovery mutates state or launches another provider.
		if err := ctx.Err(); err != nil {
			return err
		}
		c.cancelMu.Lock()
		closed := c.closed
		c.cancelMu.Unlock()
		if closed {
			return errors.New("DSH provider was stopped")
		}
		return nil
	}
	fail := func(err error) error {
		return fmt.Errorf("DSH integration recovery stopped; native conversation retained. Stop the agent and inspect its provider/history before resuming: %w", err)
	}
	if err := validate(nil); err != nil {
		return err
	}
	host := c.current.ProviderHostIdentity()
	if host == "" {
		return fail(ports.ErrChatRecoveryInconclusive)
	}
	if pending && previous.Host == host {
		return fail(errors.New("automatic replacement for this provider was already attempted; its shutdown remains unverified"))
	}
	// Native persistence may finish just after ACP emits turn/completed. Wait
	// briefly only for an explicitly unsettled boundary, never for model errors.
	history, err := c.settledHistory(ctx)
	if err != nil {
		return fail(err)
	}
	digest, err := recoveryHistoryDigest(history)
	if err != nil {
		return fail(err)
	}
	if err := validate(history); err != nil {
		return fail(err)
	}
	if pending {
		if check != nil || previous.History != digest {
			return fail(errors.New("interrupted recovery has no verified replacement history"))
		}
		previous.Phase = "complete"
		return writeIntegrationRecovery(path, previous)
	}
	journal := integrationRecovery{Host: host, NativeID: c.cfg.ProviderConversationID,
		Version: deepseekharness.PolicyIntegrationVersion(), History: digest, Phase: "stopping"}
	save := func(phase string) error {
		journal.Phase = phase
		return writeIntegrationRecovery(path, journal)
	}
	if err := save("stopping"); err != nil {
		return fail(err)
	}
	c.recovering.Store(true)
	c.notices <- ports.ChatEvent{Kind: ports.ChatEventActivityCompleted, ActivityKind: domain.ActivityKindSystem,
		ActivityStatus: domain.ActivityStatusCompleted, Summary: "Recovering DSH integration; preserving this conversation"}
	succeeded := false
	defer func() {
		if !succeeded {
			c.cancelMu.Lock()
			c.closed = true
			c.cancelMu.Unlock()
			// The spent journal fences another automatic attempt, including after a
			// crash. Detaching never asserts that uncertain shutdown actually finished.
			_ = c.current.Close()
			c.once.Do(func() { close(c.done) })
		}
	}()
	// Hibernate explicitly avoids session/close, which may destroy native state.
	if err := c.current.CheckStartupIntegrationIdle(ctx); err != nil {
		return fail(err)
	}
	if err := c.current.Hibernate(); err != nil {
		return fail(err)
	}
	if err := save("stopped"); err != nil {
		return fail(err)
	}
	if err := validate(history); err != nil {
		return err
	}
	cfg := c.cfg
	cfg.ReconnectOnly = false
	cfg.FreshIfMissing = false
	cfg.HasPriorTurns = true
	cfg.Model, cfg.Effort, cfg.Permissions = settings.Model, settings.Effort, settings.Approval
	journal.LaunchAttempts = 1
	if err := save("launching"); err != nil {
		return fail(err)
	}
	opened, err := c.resume(ctx, cfg)
	if err != nil {
		return fail(err)
	}
	replacement, ok := opened.(dshConversation)
	if !ok {
		_ = opened.Close()
		return fail(errors.New("replacement lacks required recovery lifecycle contracts"))
	}
	c.current = replacement
	defer func() {
		if !succeeded {
			_ = replacement.Hibernate()
		}
	}()
	if replacement.ProviderConversationID() != cfg.ProviderConversationID {
		return fail(errors.New("native conversation identity changed"))
	}
	if replacement.ReconnectedLive() {
		return fail(errors.New("old provider shutdown was not confirmed"))
	}
	recovered, err := replacement.ReadHistory(ctx)
	if err != nil {
		return fail(err)
	}
	after, err := recoveryHistoryDigest(recovered)
	if err != nil {
		return fail(err)
	}
	if after != digest {
		return fail(errors.New("native history changed during integration replacement"))
	}
	if err := validate(recovered); err != nil {
		return err
	}
	if err := deepseekharness.CheckPolicyIntegration(ctx, cfg.DataDir, string(cfg.SessionID), cfg.ProviderScopeID); err != nil {
		return fail(err)
	}
	if err := save("complete"); err != nil {
		return fail(err)
	}
	c.next <- replacement
	c.notices <- ports.ChatEvent{Kind: ports.ChatEventActivityCompleted, ActivityKind: domain.ActivityKindSystem, ActivityStatus: domain.ActivityStatusCompleted, Summary: "DSH integration recovered; continuing the same conversation"}
	// Remain recovering until the relay has consumed the retired stream. This
	// flag only suppresses lifecycle noise, never turn output or prompt receipts.
	succeeded = true
	return nil
}

func recoveryHistoryDigest(events []ports.ChatEvent) (string, error) {
	users := 0
	for _, e := range events {
		if e.Kind == ports.ChatEventUserMessageCompleted {
			users++
		}
	}
	if users == 0 {
		return "", fmt.Errorf("%w: native history contains no user turns", ports.ErrChatHistoryUnavailable)
	}
	raw, err := json.Marshal(events)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw)), nil
}

func recoveryCall[T any](c *recoveryConversation, fn func(dshConversation) (T, error)) (T, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return fn(c.current)
}
func recoveryValue[T any](c *recoveryConversation, fn func(dshConversation) T) T {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return fn(c.current)
}
func (c *recoveryConversation) close(terminate, hibernate bool) error {
	c.cancelMu.Lock()
	c.closed = true
	if c.cancel != nil {
		c.cancel()
	}
	c.cancelMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	var err error
	if hibernate {
		err = c.current.Hibernate()
	} else if terminate {
		err = c.current.Terminate()
	} else {
		err = c.current.Close()
	}
	return err
}
func (c *recoveryConversation) Close() error                   { return c.close(false, false) }
func (c *recoveryConversation) Terminate() error               { return c.close(true, false) }
func (c *recoveryConversation) Hibernate() error               { return c.close(false, true) }
func (c *recoveryConversation) ProviderConversationID() string { return c.cfg.ProviderConversationID }
func (c *recoveryConversation) Capabilities() ports.ChatCapabilities {
	return recoveryValue(c, func(p dshConversation) ports.ChatCapabilities { return p.Capabilities() })
}
func (c *recoveryConversation) SendTurn(ctx context.Context, msg ports.ChatUserMessage) (ports.ChatTurnRef, error) {
	return recoveryCall(c, func(p dshConversation) (ports.ChatTurnRef, error) {
		if err := c.checkDispatchable(ctx); err != nil {
			return ports.ChatTurnRef{}, err
		}
		return p.SendTurn(ctx, msg)
	})
}
func (c *recoveryConversation) Steer(ctx context.Context, id string, msg ports.ChatUserMessage) (ports.ChatTurnRef, error) {
	for _, item := range msg.Content {
		if item.Type != "resource_link" {
			return ports.ChatTurnRef{}, fmt.Errorf("%w: DSH steering accepts text and resource links only", ports.ErrChatSteerContentUnsupported)
		}
	}
	return recoveryCall(c, func(p dshConversation) (ports.ChatTurnRef, error) {
		if err := c.checkDispatchable(ctx); err != nil {
			return ports.ChatTurnRef{}, err
		}
		return p.Steer(ctx, id, msg)
	})
}
func (c *recoveryConversation) WithdrawPendingSteers() func() {
	return recoveryValue(c, func(p dshConversation) func() { return p.WithdrawPendingSteers() })
}
func (c *recoveryConversation) Interrupt(ctx context.Context, id string) error {
	_, err := recoveryCall(c, func(p dshConversation) (bool, error) { return false, p.Interrupt(ctx, id) })
	return err
}
func (c *recoveryConversation) ResolveRequest(ctx context.Context, id string, decision ports.ChatDecision) error {
	_, err := recoveryCall(c, func(p dshConversation) (bool, error) { return false, p.ResolveRequest(ctx, id, decision) })
	return err
}
func (c *recoveryConversation) PreservesProviderOnClose() bool {
	return recoveryValue(c, func(p dshConversation) bool { return p.PreservesProviderOnClose() })
}
func (c *recoveryConversation) ReconnectedLive() bool {
	return recoveryValue(c, func(p dshConversation) bool { return p.ReconnectedLive() })
}
func (c *recoveryConversation) ProviderHostIdentity() string {
	return recoveryValue(c, func(p dshConversation) string {
		return p.ProviderHostIdentity()
	})
}
func (c *recoveryConversation) ActivateLiveReconnect(ctx context.Context, id string) error {
	_, err := recoveryCall(c, func(p dshConversation) (bool, error) {
		return false, p.ActivateLiveReconnect(ctx, id)
	})
	return err
}
func (c *recoveryConversation) AcknowledgeProviderEvent(ctx context.Context, id string) error {
	_, err := recoveryCall(c, func(p dshConversation) (bool, error) {
		return false, p.AcknowledgeProviderEvent(ctx, id)
	})
	return err
}
func (c *recoveryConversation) StartDeferredTurn(id string) error {
	_, err := recoveryCall(c, func(p dshConversation) (bool, error) {
		return false, p.StartDeferredTurn(id)
	})
	return err
}
func (c *recoveryConversation) DiscardDeferredTurn(id string) {
	recoveryValue(c, func(p dshConversation) bool {
		p.DiscardDeferredTurn(id)
		return false
	})
}
func (c *recoveryConversation) ReadHistory(ctx context.Context) ([]ports.ChatEvent, error) {
	return recoveryCall(c, func(p dshConversation) ([]ports.ChatEvent, error) {
		return p.ReadHistory(ctx)
	})
}
func (c *recoveryConversation) RefreshHistory(ctx context.Context) ([]ports.ChatEvent, error) {
	return recoveryCall(c, func(p dshConversation) ([]ports.ChatEvent, error) {
		return p.RefreshHistory(ctx)
	})
}
func (c *recoveryConversation) CanHibernate(ctx context.Context) (bool, error) {
	return recoveryCall(c, func(p dshConversation) (bool, error) {
		return p.CanHibernate(ctx)
	})
}
func (c *recoveryConversation) ListConfigOptions(ctx context.Context) ([]ports.ChatConfigOption, error) {
	return recoveryCall(c, func(p dshConversation) ([]ports.ChatConfigOption, error) {
		return p.ListConfigOptions(ctx)
	})
}
func (c *recoveryConversation) SetConfigOption(ctx context.Context, id string, v ports.ChatConfigOptionValue) ([]ports.ChatConfigOption, error) {
	return recoveryCall(c, func(p dshConversation) ([]ports.ChatConfigOption, error) {
		return p.SetConfigOption(ctx, id, v)
	})
}
func (c *recoveryConversation) Compact(ctx context.Context) (ports.ChatCompactionResult, error) {
	return recoveryCall(c, func(p dshConversation) (ports.ChatCompactionResult, error) {
		if err := c.checkDispatchable(ctx); err != nil {
			return ports.ChatCompactionResult{}, err
		}
		return p.Compact(ctx)
	})
}
func (c *recoveryConversation) ListSkills(ctx context.Context) ([]ports.ChatSkill, error) {
	return recoveryCall(c, func(p dshConversation) ([]ports.ChatSkill, error) {
		return p.ListSkills(ctx)
	})
}
func (c *recoveryConversation) InspectContext(ctx context.Context) (ports.ChatUsage, error) {
	return recoveryCall(c, func(p dshConversation) (ports.ChatUsage, error) {
		return p.InspectContext(ctx)
	})
}
func (c *recoveryConversation) DeleteFork(ctx context.Context, id string) error {
	_, err := recoveryCall(c, func(p dshConversation) (bool, error) {
		return false, p.DeleteFork(ctx, id)
	})
	return err
}

func (c *recoveryConversation) ResolveInput(ctx context.Context, id string, response ports.ChatInputResponse) error {
	_, err := recoveryCall(c, func(p dshConversation) (bool, error) {
		return false, p.ResolveInput(ctx, id, response)
	})
	return err
}

func (c *recoveryConversation) checkDispatchable(ctx context.Context) error {
	c.cancelMu.Lock()
	closed := c.closed
	c.cancelMu.Unlock()
	if closed {
		return errors.New("DSH provider was stopped")
	}
	if err := deepseekharness.CheckPolicyIntegration(ctx, c.cfg.DataDir, string(c.cfg.SessionID), c.cfg.ProviderScopeID); err != nil {
		return err
	}
	journal, exists, err := readIntegrationRecovery(recoveryPath(c.cfg))
	if err != nil {
		return err
	}
	if exists && journal.NativeID == c.cfg.ProviderConversationID && journal.Phase != "complete" {
		return errors.New("DSH integration recovery history has not been verified; continuation was not sent")
	}
	return nil
}

func (c *recoveryConversation) settledHistory(ctx context.Context) ([]ports.ChatEvent, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for {
		err := c.current.CheckStartupIntegrationIdle(ctx)
		var history []ports.ChatEvent
		if err == nil {
			history, err = c.current.ReadHistory(ctx)
		}
		if !errors.Is(err, ports.ErrChatHistoryUnsettled) {
			return history, err
		}
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, fmt.Errorf("%w: %w", ports.ErrChatHistoryUnsettled, ctx.Err())
		case <-timer.C:
		}
	}
}
