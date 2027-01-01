package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	reportsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/report"
)

// ErrNoController reports a command for a session with no live Chat controller.
// It is distinct from "unknown session": the session may exist and be terminated,
// or its controller may have stopped, and the client needs to tell those apart.
var ErrNoController = errors.New("no live chat controller for session")

// ErrNotChatMode reports a Chat command against a session whose committed
// controller is currently TUI. An explicit interface transition may change that
// fact later, but callers must route from the persisted mode they read now.
var ErrNotChatMode = errors.New("session is not in chat mode")

var (
	// ErrExcerptInvalid reports malformed or unauthorized excerpt references.
	ErrExcerptInvalid = errors.New("chat excerpt is invalid")
	// ErrExcerptStale reports excerpt references whose source changed or disappeared.
	ErrExcerptStale = errors.New("chat excerpt is stale")
)

const (
	// MaxMessageAnnotations bounds the combined chat excerpts and file references.
	MaxMessageAnnotations  = 25
	maxExcerptTextBytes    = 24 * 1024
	maxExcerptCommentRunes = 4 * 1024
	// Each excerpt carries its source turn so a short selection keeps its
	// meaning. Long turns are truncated to bound each excerpt’s contribution to the
	// provider prompt or the durable delivery row.
	maxExcerptPairedTextBytes = 16 * 1024
)

// SessionReader is the session-fact surface the service needs. It reads the
// persisted mode rather than trusting the caller, so a client cannot talk its way
// into the wrong dispatch path.
type SessionReader interface {
	GetSession(ctx context.Context, id domain.SessionID) (domain.SessionRecord, bool, error)
}

// Service owns the live Chat controllers.
type Service struct {
	DispatchGate           *dispatch.Gate
	renderSaveMu           sync.Mutex
	registerArtifact       func(context.Context, domain.SessionID, domain.ArtifactPresentInput) (domain.ArtifactPresentResult, error)
	findMu                 sync.Mutex
	findCache              map[string]cachedFind
	store                  Store
	reader                 SnapshotReader
	pageReader             SnapshotPageReader
	sessions               SessionReader
	drivers                ports.ChatDriverRegistry
	activity               ActivityRecorder
	log                    *slog.Logger
	newID                  IDFactory
	now                    Clock
	onAccountChanged       func(domain.SessionID, string, domain.AgentHarness)
	recheckAccount         func(domain.SessionID, domain.AgentHarness)
	prChanged              func(domain.SessionID)
	onCodexCapacityChanged func(domain.SessionID, string, ports.CodexCapacityObservation)
	// onModelChanged syncs ChatUI's model override (including clearing it) to
	// session metadata before the next prompt routes or a later TUI rebuild.
	onModelChanged        func(domain.SessionID, string)
	stopTaskProviderHosts func(context.Context, domain.SessionID) error
	stopProviderHost      func(context.Context, domain.SessionID) error
	stopOwnedProviderHost func(context.Context, domain.SessionID, string) error
	reports               *reportsvc.Coordinator
	renders               RenderFiles
	dataDir               string
	reconcileOutput       func(context.Context, domain.SessionID) error
	sides                 *sideManager
	wakeChat              func(context.Context, domain.SessionID) error
	hibernationEnabled    func() bool
	viewMu                sync.Mutex
	viewLeases            map[domain.SessionID]map[string]time.Time
	viewClosedAt          map[domain.SessionID]time.Time
	wakeMu                sync.Mutex
	waking                map[domain.SessionID]int
	wakeRuns              map[domain.SessionID]*wakeRun
	backgroundWakes       map[domain.SessionID]bool
	autoResumeMu          sync.Mutex
	autoResumeRetryAt     map[string]time.Time
	autoResumeInFlight    map[string]bool
	autoResumeScanning    bool
	usageLimitAccounts    usageLimitAccountReader
	handoffMu             sync.Mutex
	handoff               accountHandoffDeps
	handoffSince          time.Time
	handoffScanning       bool
	handoffs              map[string]*accountHandoff

	mu               sync.RWMutex
	controllers      map[domain.SessionID]*Controller
	ownerControllers map[domain.ConversationOwner]*Controller
	startConfigs     map[domain.ConversationOwner]StartConfig
	awakeInterrupted map[domain.ConversationOwner]domain.AwakeAgentTarget
	// handoffInterrupted is the provider turn each session's pending handoff
	// stopped, kept until the account move that stopped it commits.
	handoffInterrupted map[domain.SessionID]string
	archiveFences      map[domain.SessionID]bool
	archiveQueueGates  map[domain.SessionID]*sync.RWMutex
	gateMu             sync.Mutex
	gates              map[domain.ConversationOwner]controllerGate
	probeMu            sync.Mutex
	probed             map[domain.AgentHarness]ports.ChatCapabilities
	prewarming         sync.Map // domain.AgentHarness -> struct{}
	providerSwitches   sync.Map // domain.SessionID -> chan struct{}, one switch at a time
	terminalSwitcher   TerminalProviderSwitcher
}

// SetReportCoordinator installs the report piggyback hook after daemon wiring
// has constructed both services.
func (s *Service) SetReportCoordinator(coordinator *reportsvc.Coordinator) {
	s.reports = coordinator
}

// controllerGate serializes start/stop for one session without making provider
// I/O for that session block lookups or commands for every other Chat session.
type controllerGate chan struct{}

func (g controllerGate) lock(ctx context.Context) error {
	select {
	case g <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g controllerGate) tryLock() bool {
	select {
	case g <- struct{}{}:
		return true
	default:
		return false
	}
}

func (g controllerGate) unlock() { <-g }

// Options configures a Service. The id factory and clock are injected so tests
// are deterministic.
type Options struct {
	AppRunID   string
	Store      Store
	Reader     SnapshotReader
	PageReader SnapshotPageReader
	Sessions   SessionReader
	Drivers    ports.ChatDriverRegistry
	// Activity feeds derived session status from turn events. Nil leaves a chat
	// session reading as idle while it works, so production always wires it.
	Activity ActivityRecorder
	Log      *slog.Logger
	NewID    IDFactory
	Now      Clock
	// OnAccountChanged invalidates daemon-owned account readiness for the
	// harness that emitted an account/updated notification.
	OnAccountChanged func(domain.SessionID, string, domain.AgentHarness)
	// RecheckAccount reads the session's account again when a turn starts while
	// a refused login is pending, so a login that works clears the notice. It
	// is not a refusal and leaves readiness alone.
	RecheckAccount func(domain.SessionID, domain.AgentHarness)
	// OnCodexCapacityChanged attributes a structured provider update to the one
	// globally active AO Codex account. The callback owns profile-independent
	// account state; conversation rows are not the authority for Codex capacity.
	OnCodexCapacityChanged func(domain.SessionID, string, ports.CodexCapacityObservation)
	// OnModelChanged syncs ChatUI's model override to session metadata before
	// the next prompt routes. Nil leaves session metadata unchanged.
	OnModelChanged func(domain.SessionID, string)
	// StopProviderHost destroys current ownership on explicit teardown or failed hibernation,
	// even if its daemon attachment already failed. Never used by StopAll.
	StopProviderHost func(context.Context, domain.SessionID) error
	// StopTaskProviderHosts confirms durable ownership after in-memory controllers stop.
	StopTaskProviderHosts func(context.Context, domain.SessionID) error
	// StopOwnedProviderHost retries a durably admitted retirement for the exact
	// authenticated host instance, without attaching or restoring a controller.
	StopOwnedProviderHost func(context.Context, domain.SessionID, string) error
	// Renders stores agent HTML renders. Nil refuses PublishRender.
	Renders RenderFiles
	// DataDir locates a session's artifact directory when its record names
	// none, for a render kept as an artifact.
	DataDir string
	// PRChanged is told when a finished agent command probably changed the
	// session's pull request (`gh pr merge`, `git push`), so the SCM observer
	// can re-read it early. Nil leaves it to the regular poll.
	PRChanged func(domain.SessionID)
	// ReconcileOutputType updates a session's output type at once after a
	// render is kept as an artifact. Nil leaves it to the artifact observer.
	ReconcileOutputType func(context.Context, domain.SessionID) error
	// HibernationEnabled reads the daemon-owned feature gate. Nil is disabled.
	HibernationEnabled func() bool
}

// New builds a Chat service.
func New(opts Options) *Service {
	log := opts.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	now := opts.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	svc := &Service{
		store:                  opts.Store,
		reader:                 opts.Reader,
		pageReader:             opts.PageReader,
		sessions:               opts.Sessions,
		drivers:                opts.Drivers,
		activity:               opts.Activity,
		log:                    log,
		newID:                  opts.NewID,
		now:                    now,
		onAccountChanged:       opts.OnAccountChanged,
		recheckAccount:         opts.RecheckAccount,
		prChanged:              opts.PRChanged,
		onCodexCapacityChanged: opts.OnCodexCapacityChanged,
		onModelChanged:         opts.OnModelChanged,
		stopProviderHost:       opts.StopProviderHost,
		stopTaskProviderHosts:  opts.StopTaskProviderHosts,
		stopOwnedProviderHost:  opts.StopOwnedProviderHost,
		renders:                opts.Renders,
		dataDir:                opts.DataDir,
		reconcileOutput:        opts.ReconcileOutputType,
		hibernationEnabled:     opts.HibernationEnabled,
		controllers:            make(map[domain.SessionID]*Controller),
		handoffInterrupted:     make(map[domain.SessionID]string),
		ownerControllers:       make(map[domain.ConversationOwner]*Controller),
		startConfigs:           make(map[domain.ConversationOwner]StartConfig),
		awakeInterrupted:       make(map[domain.ConversationOwner]domain.AwakeAgentTarget),
		gates:                  make(map[domain.ConversationOwner]controllerGate),
		probed:                 make(map[domain.AgentHarness]ports.ChatCapabilities),
		waking:                 make(map[domain.SessionID]int),
		wakeRuns:               make(map[domain.SessionID]*wakeRun),
		backgroundWakes:        make(map[domain.SessionID]bool),
	}
	svc.sides = newSideManager(svc, newMemorySideStore(), opts.AppRunID)
	return svc
}

func (s *Service) controllerGate(owner domain.ConversationOwner) controllerGate {
	s.gateMu.Lock()
	defer s.gateMu.Unlock()
	gate := s.gates[owner]
	if gate == nil {
		gate = make(controllerGate, 1)
		s.gates[owner] = gate
	}
	return gate
}

func conversationOwner(cfg StartConfig) domain.ConversationOwner {
	if cfg.Owner.Kind != "" && cfg.Owner.ID != "" {
		return cfg.Owner
	}
	return domain.SessionConversationOwner(cfg.SessionID)
}

func providerHostID(cfg StartConfig) domain.SessionID {
	if owner := conversationOwner(cfg); owner.Kind == domain.ConversationOwnerReview {
		return domain.SessionID("review-" + owner.ID)
	}
	return cfg.SessionID
}

// StartConfig opens a controller for a session.
type StartConfig = ports.ChatControllerStart

// liveControllerClaimer claims a generation for a Chat that reconnected to its
// still-running provider and, in the same write, keeps the harness release and
// stale-release mark the replaced generation recorded for that process.
type liveControllerClaimer interface {
	ClaimLiveChatControllerGeneration(ctx context.Context, session domain.SessionID, generation string) error
}

type reviewerConversationStore interface {
	ConversationForReview(context.Context, string) (domain.ConversationRecord, error)
	GetReviewByID(context.Context, string) (domain.Review, bool, error)
}

// claimChatController claims generation for the session. A live reconnect
// keeps the old provider process, so it carries what that process runs in the
// same write as the claim.
func (s *Service) claimChatController(ctx context.Context, id domain.SessionID, generation string, liveReconnect bool) error {
	if claimer, ok := s.store.(liveControllerClaimer); ok && liveReconnect {
		return claimer.ClaimLiveChatControllerGeneration(ctx, id, generation)
	}
	return s.store.ClaimChatControllerGeneration(ctx, id, generation)
}

// ControllerCommit is the conversation state committed by ControllerReady.
// Carrying it back across the callback avoids a fallible database read after an
// irreversible ownership transfer.
type ControllerCommit = ports.ChatControllerCommit

func conversationReconnectedLive(conv ports.ChatConversation) bool {
	reconnected, ok := conv.(ports.ChatLiveReconnector)
	return ok && reconnected.ReconnectedLive()
}

func controllerStartResult(
	controller *Controller,
	providerBoundary *domain.ConversationBranch,
	commitProviderHistory func(context.Context) error,
) StartResult {
	return StartResult{
		LiveReconnect:          conversationReconnectedLive(controller.conv),
		ProviderConversationID: controller.ProviderConversationID(),
		ControllerGeneration:   controller.Generation(),
		Conversation:           controller.conversation,
		ProviderBoundary:       providerBoundary,
		CommitProviderHistory:  commitProviderHistory,
	}
}

func notifyControllerReady(
	cfg StartConfig,
	controller *Controller,
	providerBoundary *domain.ConversationBranch,
	commitProviderHistory func(context.Context) error,
) (ControllerCommit, error) {
	if cfg.ControllerReady == nil {
		return ControllerCommit{}, nil
	}
	commit, err := cfg.ControllerReady(controllerStartResult(
		controller, providerBoundary, commitProviderHistory,
	))
	if err != nil {
		return ControllerCommit{}, fmt.Errorf("commit chat controller: %w", err)
	}
	return commit, nil
}

// claudeAutoCompactWindowEnv is the token count at which Claude Code compacts on its own.
const claudeAutoCompactWindowEnv = "CLAUDE_CODE_AUTO_COMPACT_WINDOW"

func cloneStartConfig(cfg StartConfig) StartConfig {
	cloned := cfg
	if cfg.AwakeReconnectTarget != nil {
		target := *cfg.AwakeReconnectTarget
		cloned.AwakeReconnectTarget = &target
	}
	cloned.Env = make(map[string]string, len(cfg.Env))
	for key, value := range cfg.Env {
		cloned.Env[key] = value
	}
	cloned.AdditionalDirectories = append([]string(nil), cfg.AdditionalDirectories...)
	cloned.MCPServers = make([]ports.ChatMCPServerConfig, len(cfg.MCPServers))
	for index, server := range cfg.MCPServers {
		server.Args = append([]string(nil), server.Args...)
		server.Env = make(map[string]string, len(cfg.MCPServers[index].Env))
		for key, value := range cfg.MCPServers[index].Env {
			server.Env[key] = value
		}
		server.Headers = make(map[string]string, len(cfg.MCPServers[index].Headers))
		for key, value := range cfg.MCPServers[index].Headers {
			server.Headers[key] = value
		}
		cloned.MCPServers[index] = server
	}
	return cloned
}

// settleOrphanedWork closes out anything a previous controller left behind.
//
// Best-effort by design: a failure here must not stop a session from coming back,
// because a session the user cannot reopen is worse than a stale row. Both
// failures are logged rather than swallowed.
func (s *Service) settleOrphanedWork(ctx context.Context, session domain.SessionID, conversationID string) {
	now := s.now()
	if err := s.store.SettleOrphanedTurns(ctx, session, now); err != nil {
		s.log.Error("chat start: settle orphaned turns", "session", session, "error", err)
	}
	// An approval left pending can never be answered: the provider call it was
	// blocking died with the process that was holding it.
	if err := s.store.FailPendingApprovals(ctx, conversationID, now); err != nil {
		s.log.Error("chat start: close pending approvals", "session", session, "error", err)
	}
	if err := s.store.FailPendingInputs(ctx, conversationID, now); err != nil {
		s.log.Error("chat start: close pending input requests", "session", session, "error", err)
	}
}

// Start launches or resumes the Chat controller for a session.
//
// A resume that fails is reported as a failure rather than quietly becoming a new
// conversation: presenting unrelated history as continuous is worse than an error
// the user can act on.
func (s *Service) Start(ctx context.Context, cfg StartConfig) (*Controller, error) {
	owner := conversationOwner(cfg)
	gate := s.controllerGate(owner)
	if err := gate.lock(ctx); err != nil {
		return nil, err
	}
	defer gate.unlock()
	if owner.Kind == domain.ConversationOwnerSession {
		if s.archiveIntakeFenced(cfg.SessionID) {
			return nil, ErrControllerHandoff
		}
	}
	return s.startLocked(ctx, cfg)
}

// startLocked is the launch implementation shared by ordinary starts and the
// provider-switch saga. Callers must hold the typed controller gate.
func (s *Service) startLocked(ctx context.Context, cfg StartConfig) (*Controller, error) {
	if !s.DispatchGate.Enter() {
		return nil, dispatch.ErrPaused
	}
	defer s.DispatchGate.Leave()
	owner := conversationOwner(cfg)
	if target := cfg.AwakeReconnectTarget; target != nil {
		s.mu.Lock()
		candidate, exists := s.awakeInterrupted[owner]
		old, hasConfig := s.startConfigs[owner]
		valid := cfg.ReconnectOnly && !cfg.FreshIfProviderConversationMissing && owner.Kind == domain.ConversationOwnerSession && target.SessionID == cfg.SessionID && target.Owner == cfg.ExpectedControllerOwner && exists && candidate == *target && hasConfig && old.ExpectedControllerOwner == target.Owner && s.ownerControllers[owner] == nil
		if valid {
			delete(s.awakeInterrupted, owner)
		}
		s.mu.Unlock()
		if !valid {
			return nil, fmt.Errorf("%w: interrupted attachment proof expired or was explicitly stopped", ports.ErrChatRecoveryInconclusive)
		}
	}
	if cfg.HistoryMode > ports.ChatHistoryDeferred {
		return nil, errors.New("invalid Chat history mode")
	}
	if handoff := cfg.ProviderHandoff; handoff != nil {
		if handoff.BoundaryID == "" || cfg.ProviderConversationID == "" || cfg.ControllerReady == nil ||
			(cfg.HistoryMode == ports.ChatHistoryDeferred) || (cfg.ProviderScopeID != "" && cfg.ProviderScopeID != handoff.BoundaryID) {
			return nil, errors.New("incomplete native Chat handoff reservation")
		}
		cfg.ProviderScopeID = handoff.BoundaryID
		cfg.HistoryMode = ports.ChatHistoryRequired
	}

	replayCheckpoint := nativeHistoryCheckpoint{harness: cfg.Harness}
	nativeEvidence := ""
	importingHistory := false
	if cfg.HistoryMode == ports.ChatHistoryRequired {
		if s.sessions == nil {
			return nil, errors.New("native history replay requires a session reader")
		}
		rec, found, err := s.sessions.GetSession(ctx, cfg.SessionID)
		if err != nil {
			return nil, fmt.Errorf("read native history checkpoint: %w", err)
		}
		if !found {
			return nil, ports.ErrSessionNotFound
		}
		importingHistory = rec.NeedsImportResume()
		nativeEvidence = rec.Metadata.NativeCheckpointEvidence
		replayCheckpoint.latestUserPromptAt = rec.Metadata.LatestUserPromptAt
		replayCheckpoint.latestAssistantUpdateAt = rec.Metadata.LatestAssistantUpdateAt
		checkpointState := rec.Metadata.ConversationCheckpointState
		if checkpointState == "" {
			checkpointState = domain.ConversationCheckpointLegacy
		}
		trustedProvenance := checkpointState.Trusted() &&
			rec.Metadata.ConversationCheckpointGeneration != "" &&
			rec.Metadata.ConversationCheckpointNativeID != ""
		trusted := trustedProvenance &&
			rec.Metadata.ConversationCheckpointNativeID == cfg.ProviderConversationID
		if rec.Harness == domain.HarnessClaudeCode && trustedProvenance && nativeEvidence == "" {
			replayCheckpoint.hardMismatches = append(replayCheckpoint.hardMismatches, ports.ChatHistoryMismatchUnsettledBoundary)
		}
		if rec.Metadata.ConversationCheckpointUnsettled ||
			(checkpointState == domain.ConversationCheckpointComplete &&
				strings.TrimSpace(rec.Metadata.LatestUserPrompt) == "" &&
				strings.TrimSpace(rec.Metadata.LatestAssistantUpdate) != "") {
			// A Stop without its prompt/turn identity cannot be matched safely by
			// text: two turns may have identical answers. This hard gate is never
			// waived by provider-history recovery.
			replayCheckpoint.hardMismatches = append(replayCheckpoint.hardMismatches,
				ports.ChatHistoryMismatchUnsettledBoundary)
		}
		switch {
		case trustedProvenance && !trusted:
			// A trusted checkpoint belongs to one exact provider-native thread.
			// Explicit provider-history consent can waive ambiguous legacy text,
			// never an identity boundary such as /clear selecting a new thread.
			replayCheckpoint.hardMismatches = append(replayCheckpoint.hardMismatches,
				ports.ChatHistoryMismatchNativeIdentity)
		case trusted:
			replayCheckpoint.providerTurnID = rec.Metadata.ConversationCheckpointTurnID
			replayCheckpoint.latestUserPrompt = strings.TrimSpace(rec.Metadata.LatestUserPrompt)
			replayCheckpoint.userMismatch = ports.ChatHistoryMismatchTrustedUserText
			if checkpointState == domain.ConversationCheckpointComplete {
				replayCheckpoint.completedUserPrompt = true
				replayCheckpoint.latestAssistantUpdate = strings.TrimSpace(rec.Metadata.LatestAssistantUpdate)
				replayCheckpoint.assistantMismatch = ports.ChatHistoryMismatchTrustedAssistantText
			}
		case cfg.HistoryPolicy != domain.SessionInterfaceTransitionHistoryProvider:
			// Coordination does not erase preceding human text. Its old state
			// format did not preserve that text's trust; like legacy provenance,
			// bypassing it requires explicit provider-history consent.
			replayCheckpoint.latestUserPrompt = strings.TrimSpace(rec.Metadata.LatestUserPrompt)
			replayCheckpoint.latestAssistantUpdate = strings.TrimSpace(rec.Metadata.LatestAssistantUpdate)
			replayCheckpoint.userMismatch = ports.ChatHistoryMismatchUntrustedUserText
			replayCheckpoint.assistantMismatch = ports.ChatHistoryMismatchUntrustedAssistantText
		}
	}

	s.mu.RLock()
	existing := s.ownerControllers[owner]
	s.mu.RUnlock()
	if existing != nil && cfg.ProviderSwitch == nil {
		if existing.State() != ports.ChatControllerStopped {
			return existing, nil
		}
		// A stopped event can reach the UI before the projector finishes its final
		// durable cleanup and the registry goroutine releases the entry. Never hand
		// that dead controller back as a successful resume. Wait for its stream to
		// finish, then remove only that generation before opening the replacement.
		select {
		case <-existing.stopped:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		s.mu.Lock()
		if current := s.ownerControllers[owner]; current == existing {
			delete(s.ownerControllers, owner)
			if owner.Kind == domain.ConversationOwnerSession {
				delete(s.controllers, cfg.SessionID)
			}
		}
		s.mu.Unlock()
	}

	driver, err := s.drivers.Driver(cfg.Harness)
	if err != nil {
		return nil, fmt.Errorf("chat driver for %s: %w", cfg.Harness, err)
	}
	resume := driver.Resume
	if cfg.ReconnectOnly {
		reconnector, ok := driver.(ports.ChatDriverReconnector)
		if !ok || cfg.ProviderConversationID == "" {
			return nil, ports.ErrChatHostNotRunning
		}
		resume = reconnector.Reconnect
	}
	if nativeEvidence != "" {
		for _, mismatch := range replayCheckpoint.hardMismatches {
			if mismatch == ports.ChatHistoryMismatchNativeIdentity {
				return nil, &ports.ChatHistoryUnsettledError{Dimensions: replayCheckpoint.hardMismatches}
			}
		}
		verifier, ok := driver.(ports.NativeCheckpointVerifier)
		if !ok {
			return nil, &ports.ChatHistoryUnsettledError{Dimensions: []ports.ChatHistoryMismatchDimension{ports.ChatHistoryMismatchUnsettledBoundary}}
		}
		boundary, verifyErr := verifyNativeCheckpoint(ctx, verifier, ports.NativeCheckpointRequest{
			ProviderConversationID: cfg.ProviderConversationID, Env: cfg.Env, Evidence: nativeEvidence,
		})
		if verifyErr != nil {
			return nil, verifyErr
		}
		// The provider proved every retained observation against exact native
		// ancestry. Replace the hook-inferred text pair, not AO's high-water gate
		// (which is populated later from the durable conversation).
		verified := nativeHistoryCheckpoint{nativeBoundary: &boundary}
		// Native Stop evidence does not waive a legacy/coordination prompt that
		// strict policy still requires. Only explicit provider-history consent
		// may drop those untrusted text dimensions.
		if replayCheckpoint.userMismatch == ports.ChatHistoryMismatchUntrustedUserText {
			verified.latestUserPrompt = replayCheckpoint.latestUserPrompt
			verified.latestAssistantUpdate = replayCheckpoint.latestAssistantUpdate
			verified.userMismatch = replayCheckpoint.userMismatch
			verified.assistantMismatch = replayCheckpoint.assistantMismatch
		}
		verified.harness = cfg.Harness
		replayCheckpoint = verified
	}

	var caps ports.ChatCapabilities
	if cfg.ProviderConversationID == "" {
		caps, err = s.driverCapabilities(ctx, cfg.Harness, driver)
		if err != nil {
			return nil, err
		}
		if err := chatAdmissionError(driver, cfg.Harness, caps, cfg.Permissions); err != nil {
			return nil, err
		}
	}

	// One read of the session serves every first-controller decision below. A
	// provisioning retry is not necessarily the first controller: only durable
	// controller ownership or provider history proves work was dispatched.
	var sessionRecord domain.SessionRecord
	sessionFound := false
	if s.sessions != nil {
		var readErr error
		sessionRecord, sessionFound, readErr = s.sessions.GetSession(ctx, cfg.SessionID)
		if readErr != nil {
			return nil, fmt.Errorf("read chat session before start: %w", readErr)
		}
	}
	if cfg.AutomationInvocation {
		if !sessionFound || !sessionRecord.AutomationInvocation || sessionRecord.AutomationRunID == nil || sessionRecord.IsTerminated || !sessionRecord.ProvisionState.IsProvisioning() ||
			cfg.ProjectID != sessionRecord.ProjectID || cfg.WorkspacePath == "" || cfg.WorkspacePath != sessionRecord.Metadata.WorkspacePath ||
			sessionRecord.Metadata.ControllerGeneration != "" || cfg.ProviderConversationID != "" || cfg.ProviderSwitch != nil || cfg.ProviderHandoff != nil ||
			cfg.Harness != sessionRecord.Harness || !cfg.CheckLaunchApproval || cfg.Permissions != sessionRecord.Metadata.Permissions || !unattendedPolicy(cfg.Harness, cfg.Permissions, caps) {
			return nil, ErrApprovalChanged
		}
	} else if sessionFound && sessionRecord.ExecutionBlocked() {
		return nil, domain.ErrTaskAgentReadOnly
	}
	// A failed background start is retried from the session, without its
	// original SpawnConfig. Restore the check on fresh starts and reconnects.
	var pendingLaunch bool
	if owner.Kind == domain.ConversationOwnerSession && cfg.ProviderSwitch == nil && cfg.ProviderHandoff == nil &&
		(cfg.Harness == domain.HarnessClaudeCode || cfg.Harness == domain.HarnessOpenCodeV2) {
		pendingLaunch, err = s.store.LaunchApprovalPending(ctx, cfg.SessionID, cfg.Harness)
		if err != nil {
			return nil, fmt.Errorf("read pending launch approval: %w", err)
		}
		cfg.CheckLaunchApproval = cfg.CheckLaunchApproval || pendingLaunch
	}
	firstController := sessionFound && sessionRecord.ProvisionState.IsProvisioning() &&
		sessionRecord.Metadata.ControllerGeneration == "" && sessionRecord.Metadata.ProviderConversationID == ""

	scope := domain.ConversationScopeSession
	if cfg.Kind == domain.KindOrchestrator {
		scope = domain.ConversationScopeProject
	}
	now := s.now()
	var resetBoundary domain.ConversationActivity
	freshProjectContext := scope == domain.ConversationScopeProject &&
		cfg.ProviderConversationID == "" && cfg.ProviderSwitch == nil
	if freshProjectContext {
		detail, marshalErr := json.Marshal(map[string]string{
			"event":  "context.reset",
			"reason": "native conversation was unavailable",
		})
		if marshalErr != nil {
			return nil, fmt.Errorf("encode fresh context boundary: %w", marshalErr)
		}
		resetBoundary = domain.ConversationActivity{
			ID:             s.newID(),
			Kind:           domain.ActivityKindSystem,
			Status:         domain.ActivityStatusCompleted,
			Summary:        "Agent context reset.",
			Detail:         detail,
			ProviderItemID: domain.ConversationContextResetProviderItemID(cfg.SessionID),
		}
	}
	conversationID := s.newID()
	var conversation domain.ConversationRecord
	if owner.Kind == domain.ConversationOwnerReview {
		if cfg.ProviderHandoff != nil || owner.ID == "" {
			return nil, errors.New("reviewer chat does not support provider handoff")
		}
		conversation, err = s.store.CreateReviewConversation(ctx, conversationID, owner.ID, cfg.ProjectID, cfg.SessionID, now)
	} else if cfg.ProviderHandoff != nil {
		// Read the observed owner without rebinding it. Provider I/O can fail;
		// ownership changes only with the prepared history's lifecycle commit.
		handoff := cfg.ProviderHandoff
		conversation, err = s.store.ConversationForSession(ctx, handoff.PreviousSessionID)
		if err == nil && (conversation.ID != handoff.ConversationID ||
			conversation.ActiveBranchID != handoff.PreviousBranchID || conversation.LatestSequence != handoff.PreviousSequence) {
			err = errors.New("native Chat handoff conversation changed")
		}
	} else if providerSwitch := cfg.ProviderSwitch; providerSwitch != nil {
		conversation, err = s.store.ConversationForSession(ctx, cfg.SessionID)
		if err == nil && (conversation.ID != providerSwitch.ConversationID ||
			conversation.ActiveBranchID != providerSwitch.SourceBranchID ||
			conversation.LatestSequence != providerSwitch.SourceSequence) {
			err = errors.New("provider switch conversation changed")
		}
	} else if freshProjectContext && firstController {
		// What the user typed while this orchestrator provisioned waits in a
		// session-scoped row. It moves to the project conversation with the rebind
		// (#6523); a later controller must not replay it.
		conversation, err = s.store.CreateProjectConversationAdoptingQueue(
			ctx, conversationID, cfg.ProjectID, cfg.SessionID, resetBoundary, now)
	} else if freshProjectContext {
		conversation, err = s.store.CreateProjectConversationWithContextReset(
			ctx, conversationID, cfg.ProjectID, cfg.SessionID, resetBoundary, now)
	} else if scope == domain.ConversationScopeProject &&
		cfg.ProviderConversationID != "" && cfg.ProviderScopeID != "" {
		// A coordinator-reserved provider boundary is an ownership transfer, not
		// permission to steal a project narrative from a newer orchestrator.
		// Require the durable current_session_id proof the coordinator observed;
		// ControllerReady/CommitChatSpawn rechecks it after provider I/O.
		conversation, err = s.store.ConversationForSession(ctx, cfg.SessionID)
	} else if cfg.ProviderConversationID != "" {
		conversation, err = s.store.OpenNativeConversation(
			ctx, conversationID, scope, cfg.ProjectID, cfg.SessionID, now)
	} else {
		conversation, err = s.store.CreateConversation(
			ctx, conversationID, scope, cfg.ProjectID, cfg.SessionID, now)
	}
	if err != nil {
		return nil, fmt.Errorf("open conversation: %w", err)
	}
	var repairedBranch domain.ConversationBranch
	var restoredProviderOwner bool
	if cfg.ProviderHandoff == nil && cfg.ProviderSwitch == nil && owner.Kind != domain.ConversationOwnerReview {
		repairedBranch, restoredProviderOwner, err = s.store.RepairIncompleteConversationEdit(
			ctx, cfg.SessionID, conversation.ID, s.now())
		if err != nil {
			return nil, fmt.Errorf("repair incomplete conversation edit: %w", err)
		}
	}
	if repairedBranch.ID != "" {
		conversation.ActiveBranchID = repairedBranch.ID
		// An ordinary restart was handed the abandoned child's provider handle.
		// A coordinator-supplied scope belongs to a pending provider boundary (for
		// example, agent switching) and must keep its independently reserved handle.
		if restoredProviderOwner && cfg.ProviderScopeID == "" {
			cfg.ProviderConversationID = repairedBranch.ProviderConversationID
		}
	}
	activeBranch, err := s.store.ConversationBranch(ctx, conversation.ID, conversation.ActiveBranchID)
	if err != nil {
		return nil, fmt.Errorf("load active conversation branch: %w", err)
	}
	if note := strings.TrimSpace(cfg.ForkHandoffNote); note != "" && cfg.ProviderSwitch == nil && activeBranch.HandoffNote == "" {
		keeper, ok := s.store.(forkHandoffNoteKeeper)
		if !ok {
			return nil, errors.New("chat start: store can't keep a fork's copied conversation")
		}
		if err := keeper.SetConversationBranchHandoffNote(ctx, conversation.ID, activeBranch.ID, note); err != nil {
			return nil, fmt.Errorf("keep fork's copied conversation: %w", err)
		}
		activeBranch.HandoffNote = note
	}
	providerScopeID := activeBranch.ProviderScopeID
	providerHandleOwnedByActiveBranch := true
	if cfg.ProviderScopeID != "" {
		providerScopeID = cfg.ProviderScopeID
		providerHandleOwnedByActiveBranch = providerScopeID == activeBranch.ProviderScopeID
	}
	// A running provider turn also proves dispatch; queued-only intake must
	// survive a failed first drain.
	queuedBeforeFirstController := false
	preserveUndispatchedQueue := false
	waking := s.isWaking(cfg.SessionID)
	if sessionFound && s.accountMoveAwaitingTarget(ctx, cfg.SessionID) {
		waking = true
	}
	// A pending workflow opening fences the entire setup queue, including
	// after provisioning committed but before the first provider turn.
	pendingOpening := false
	if sessionFound && sessionRecord.WorkflowRef != "" && owner.Kind == domain.ConversationOwnerSession {
		pendingOpening, err = workflowOpeningPending(ctx, s.store, cfg.SessionID)
		if wake, ok := s.store.(interface {
			WorkflowChatDrainPending(context.Context, domain.SessionID) (bool, error)
		}); ok && err == nil && !pendingOpening {
			pendingOpening, err = wake.WorkflowChatDrainPending(ctx, cfg.SessionID)
		}
		if err != nil {
			return nil, err
		}
	}
	// A held child can outlive the controller which first woke for it.
	// Keep its undispatched queue for the coordination receipt sweep.
	pendingAssignment := false
	if sessionFound && sessionRecord.TaskParentID != "" && !waking && cfg.ProviderSwitch == nil {
		pendingAssignment, err = s.store.WorkflowAgentDrainPending(ctx, conversation.ID)
		if err != nil {
			return nil, err
		}
	}
	hadProviderHistory := false
	if sessionFound && (sessionRecord.ProvisionState.IsProvisioning() || waking || pendingOpening || pendingAssignment) {
		hadProviderHistory = sessionRecord.Metadata.ProviderConversationID != ""
		running, listErr := s.store.ListVisibleRunningTurnProviderIDs(ctx, conversation.ID)
		if listErr != nil {
			return nil, fmt.Errorf("read running chat turns before start: %w", listErr)
		}
		queuedBeforeFirstController = firstController && len(running) == 0
		preserveUndispatchedQueue = len(running) == 0
	}
	providerBoundaryID := ""
	if cfg.ProviderSwitch != nil {
		providerBoundaryID = s.newID()
		providerScopeID = providerBoundaryID
		providerHandleOwnedByActiveBranch = false
	} else if !providerHandleOwnedByActiveBranch {
		providerBoundaryID = providerScopeID
	} else if cfg.ProviderConversationID == "" && cfg.ProviderScopeID == "" &&
		// An inherited branch belongs to the previous orchestrator even if it
		// never recorded a provider thread. This session's queued intake is new.
		(activeBranch.SessionID != cfg.SessionID || activeBranch.ProviderConversationID != "" || hadProviderHistory ||
			(!preserveUndispatchedQueue && conversation.LatestSequence > 0)) {
		// This conversation already owns provider history, but the caller proved it
		// cannot resume that provider thread. Reserve the next provider boundary
		// before connect so every opaque id emitted by the fresh process is born in
		// the same namespace that ControllerReady will durably publish.
		providerBoundaryID = s.newID()
		providerScopeID = providerBoundaryID
		providerHandleOwnedByActiveBranch = false
	}
	if cfg.ProviderConversationID != "" && providerHandleOwnedByActiveBranch {
		if activeBranch.ProviderConversationID != "" &&
			activeBranch.ProviderConversationID != cfg.ProviderConversationID {
			// Retrying cannot change either handle, so this is a resume failure
			// the user must act on, not an internal error.
			return nil, fmt.Errorf("%w: active conversation branch provider handle %q does not match session handle %q",
				ports.ErrChatResumeFailed, activeBranch.ProviderConversationID, cfg.ProviderConversationID)
		}
	}
	// A switch to Claude Code sets the window, Auto (empty) included.
	if cfg.ProviderSwitch != nil && cfg.Harness == domain.HarnessClaudeCode {
		// The switch's config is the source's, which may still carry the window
		// AO set for an earlier Claude Code start. Drop that value so the new
		// choice, Auto included, is what starts; a project's own value stays.
		if previous := domain.AutoCompactTokens[conversation.Settings.AutoCompactWindow]; previous > 0 &&
			cfg.Env[claudeAutoCompactWindowEnv] == fmt.Sprint(previous) {
			cfg.Env = cloneStartConfig(cfg).Env
			delete(cfg.Env, claudeAutoCompactWindowEnv)
		}
		conversation.Settings.AutoCompactWindow = cfg.ProviderSwitch.AutoCompactWindow
	}
	// Claude Code reads its compaction window when it starts. Auto leaves any
	// window the project's environment sets. The map is copied because the
	// caller's may be the one saved for later restarts.
	if tokens := domain.AutoCompactTokens[conversation.Settings.AutoCompactWindow]; cfg.Harness == domain.HarnessClaudeCode && tokens > 0 {
		cfg.Env = cloneStartConfig(cfg).Env
		cfg.Env[claudeAutoCompactWindowEnv] = fmt.Sprint(tokens)
	}
	// A fork's first start resumes the provider conversation copied for it,
	// into a conversation with no settings saved yet: it starts with the
	// session's, as a new conversation does, not with empty ones.
	if cfg.ProviderConversationID != "" && cfg.ForkFirstStart && cfg.ProviderSwitch == nil {
		conversation.Settings.Model = cfg.Model
		conversation.Settings.ReasoningEffort = cfg.Effort
		conversation.Settings.ApprovalMode = cfg.Permissions
		if err := s.store.SetConversationSettings(ctx, conversation.ID, conversation.Settings, s.now()); err != nil {
			return nil, fmt.Errorf("record initial conversation settings: %w", err)
		}
	}
	// Conversation settings are durable user choices. Restore the selected
	// model when rebuilding a controller after a daemon restart; the caller's
	// session default must not silently replace it.
	if cfg.ProviderSwitch == nil && cfg.ProviderConversationID != "" && conversation.Settings.Model != "" {
		cfg.Model = conversation.Settings.Model
	}
	if cfg.ProviderSwitch == nil && cfg.ProviderConversationID != "" {
		cfg.Effort = conversation.Settings.ReasoningEffort
	}
	// Reviewer approvals are fixed by their launch configuration, not editable in
	// Chat. An explicit launch must also repair older conversations that recorded
	// a hard-coded Auto policy instead of the configured reviewer permissions.
	fixedReviewerPermissions := owner.Kind == domain.ConversationOwnerReview && cfg.Permissions != ""
	if cfg.ProviderSwitch == nil && cfg.ProviderConversationID != "" && conversation.Settings.ApprovalMode != "" && !fixedReviewerPermissions {
		cfg.Permissions = conversation.Settings.ApprovalMode
	}
	if fixedReviewerPermissions && conversation.Settings.ApprovalMode != cfg.Permissions {
		conversation.Settings.ApprovalMode = cfg.Permissions
		if err := s.store.SetConversationSettings(ctx, conversation.ID, conversation.Settings, s.now()); err != nil {
			return nil, fmt.Errorf("record reviewer approval settings: %w", err)
		}
	}
	if owner.Kind == domain.ConversationOwnerReview {
		cfg.ReadOnly = (cfg.Harness != domain.HarnessOpenCodeV2 && cfg.Harness != domain.HarnessCodex && cfg.Harness != domain.HarnessDeepSeek) || ports.NormalizePermissionMode(cfg.Permissions) == ports.PermissionModeDefault
	}
	if cfg.ProviderConversationID == "" || cfg.ProviderSwitch != nil {
		if cfg.ProviderConversationID == "" {
			if err := chatAdmissionError(driver, cfg.Harness, caps, cfg.Permissions); err != nil {
				return nil, err
			}
		}
		conversation.Settings.Model = cfg.Model
		conversation.Settings.ReasoningEffort = cfg.Effort
		conversation.Settings.ApprovalMode = cfg.Permissions
		// A switch target's settings are saved by the switch's commit.
		if cfg.ProviderSwitch == nil {
			if err := s.store.SetConversationSettings(ctx, conversation.ID, conversation.Settings, s.now()); err != nil {
				return nil, fmt.Errorf("record initial conversation settings: %w", err)
			}
		}
	}

	var prepareEnv func(context.Context) (map[string]string, error)
	if cfg.PrepareControllerEnv != nil {
		prepareEnv = func(prepareCtx context.Context) (map[string]string, error) {
			env, prepareErr := cfg.PrepareControllerEnv(prepareCtx, cfg.ExpectedControllerOwner)
			if prepareErr != nil {
				return nil, fmt.Errorf("prepare chat controller environment: %w", prepareErr)
			}
			return env, nil
		}
	}

	// A provider that took over through a switch keeps its handoff note for the
	// life of its branch: the switch supplies it, a later restart reads it back.
	handoffNote := activeBranch.HandoffNote
	if cfg.ProviderSwitch != nil {
		handoffNote = cfg.ProviderSwitch.Bootstrap
	}
	providerSystemPrompt := withHandoffNote(cfg.SystemPrompt, handoffNote)
	if owner.Kind == domain.ConversationOwnerReview {
		if journal, ok := s.store.(reviewRetirementStore); ok {
			intent, found, err := journal.GetReviewChatRetirement(ctx, owner.ID)
			if err != nil {
				return nil, err
			}
			if found {
				// New launch intent supersedes delayed shutdown before native
				// attachment, not only after the replacement claims its epoch.
				if err := journal.CancelReviewChatRetirement(ctx, owner.ID, intent.ControllerGeneration); err != nil {
					return nil, err
				}
			}
		}
	}

	var conv ports.ChatConversation
	hostID := providerHostID(cfg)
	transferBranch := activeBranch
	if cfg.ProviderSwitch != nil {
		transferBranch = domain.ConversationBranch{}
		if cfg.ProviderSwitch.FullTransfer {
			transferBranch.Strategy = domain.ConversationBranchStrategyFullTransfer
			transferBranch.TransferManifest = cfg.ProviderSwitch.TransferManifest
		}
	}
	policy, err := transferPolicyForBranch(transferBranch, cfg.ProviderConversationID, cfg.Model)
	if err != nil {
		return nil, err
	}
	freshIfMissing := cfg.FreshIfProviderConversationMissing
	if cfg.ProviderConversationID != "" {
		// A target that has not answered yet still needs its standing context, though
		// the source's turns come before it.
		// During a switch activeBranch still identifies the source. Its turns
		// cannot prove that the newly seeded target received AO standing context.
		unanswered := cfg.ProviderSwitch != nil || s.branchUnanswered(ctx, cfg.SessionID, conversation.ID, activeBranch)
		freshIfMissing = (freshIfMissing || unanswered) && !policy.full
		conv, err = resume(ctx, ports.ChatResumeConfig{
			CheckLaunchApproval:    cfg.CheckLaunchApproval,
			FullTransfer:           policy.full,
			TransferDigest:         policy.digest,
			SessionID:              hostID,
			ProviderConversationID: cfg.ProviderConversationID,
			FreshIfMissing:         freshIfMissing,
			HasPriorTurns:          conversation.LatestSequence > 0 && !unanswered,
			DataDir:                cfg.DataDir,
			WorkspacePath:          cfg.WorkspacePath,
			Env:                    cfg.Env,
			PrepareEnv:             prepareEnv,
			Model:                  cfg.Model,
			Effort:                 cfg.Effort,
			Permissions:            cfg.Permissions,
			ReadOnly:               cfg.ReadOnly,
			SystemPrompt:           providerSystemPrompt,
			ProviderScopeID:        providerScopeID,
			ProviderIDsScoped:      providerBoundaryID != "" || activeBranch.ProviderIDsScoped,
			AdditionalDirectories:  cfg.AdditionalDirectories,
			MCPServers:             cfg.MCPServers,
		})
	} else {
		start := ports.ChatStartConfig{
			CheckLaunchApproval:   cfg.CheckLaunchApproval,
			ProviderIDsScoped:     providerBoundaryID != "" || activeBranch.ProviderIDsScoped,
			SessionID:             hostID,
			DataDir:               cfg.DataDir,
			WorkspacePath:         cfg.WorkspacePath,
			Env:                   cfg.Env,
			PrepareEnv:            prepareEnv,
			Model:                 cfg.Model,
			Effort:                cfg.Effort,
			Permissions:           cfg.Permissions,
			ReadOnly:              cfg.ReadOnly,
			SystemPrompt:          providerSystemPrompt,
			ProviderScopeID:       providerScopeID,
			AdditionalDirectories: cfg.AdditionalDirectories,
			MCPServers:            cfg.MCPServers,
		}
		if cfg.ContinueConversation {
			if !cfg.AutomationInvocation || !firstController || !checkpointCapable(driver, caps) || cfg.CompactAfterSuccess && !caps.Has(ports.ChatCapabilityCompaction) {
				return nil, ports.ErrChatCapabilityUnavailable
			}
			conv, err = s.startCheckpoint(ctx, driver, sessionRecord, start, cfg.CompactAfterSuccess)
		} else {
			conv, err = driver.Start(ctx, start)
		}
	}
	if err != nil {
		return nil, err
	}
	if cfg.AutomationInvocation {
		if err := chatAdmissionError(driver, cfg.Harness, conv.Capabilities(), cfg.Permissions); err != nil {
			_ = cleanupUnpublishedConversation(conv, true)
			return nil, err
		}
	}
	// A reattached provider may report only its original setup catalog.
	// Keep the live controller available to confirm a replacement policy.
	// Its pending check still gates the first dispatch.
	if cfg.CheckLaunchApproval && cfg.ProviderConversationID == "" && !launchApprovalMatches(ctx, cfg.Harness, conv, cfg.Permissions, cfg.AutomationInvocation) {
		_ = cleanupUnpublishedConversation(conv, true)
		return nil, ports.ErrChatPermissionModeUnsupported
	}
	liveReconnect := false
	if reconnected, ok := conv.(ports.ChatLiveReconnector); ok {
		liveReconnect = reconnected.ReconnectedLive()
	}
	freshReplacement := false
	if cfg.ProviderConversationID != "" &&
		conv.ProviderConversationID() != cfg.ProviderConversationID {
		returned := conv.ProviderConversationID()
		if !freshIfMissing || liveReconnect || returned == "" {
			_ = cleanupUnpublishedConversation(conv, false)
			return nil, fmt.Errorf(
				"resumed provider conversation handle %q does not match requested handle %q",
				returned, cfg.ProviderConversationID,
			)
		}
		// The provider never persisted the requested conversation and started a
		// fresh one in its place. ControllerReady rebinds the session to it.
		freshReplacement = true
		if !cfg.FreshIfProviderConversationMissing {
			// A switch branch that never had a turn: its branch row names the old
			// handle too, so it moves with the session once the start commits.
			cfg.ControllerReady = s.rebindBranchOnReady(ctx, cfg.ControllerReady, conversation.ID, activeBranch.ID, cfg.ProviderConversationID)
		}
	}
	if (cfg.HistoryMode == ports.ChatHistoryRequired) && liveReconnect {
		// A TUI handoff needs a fresh, verified native-history admission. A host
		// left alive by an unpublished target is not an established Chat owner,
		// and adopting it must not take the ordinary live-reconnect fast path.
		// Detach here; the transition coordinator owns conclusive host shutdown.
		cleanupErr := cleanupUnpublishedConversation(conv, false)
		return nil, errors.Join(fmt.Errorf("%w: native-history handoff cannot adopt an existing live provider; a fresh observation is required",
			ports.ErrChatRecoveryInconclusive), cleanupErr)
	}
	if cfg.ProviderConversationID != "" {
		// Resume owns live-host adoption before installation/auth discovery. A
		// desktop update can move a binary while its old process is still running.
		// Admit using what this connection actually negotiated, not a fresh probe.
		caps = maps.Clone(conv.Capabilities())
		if liveReconnect {
			// Live continuation does not require native load/resume support; that
			// capability is relevant only after the provider process itself dies.
			if caps == nil {
				caps = make(ports.ChatCapabilities)
			}
			caps[ports.ChatCapabilityResume] = true
		}
		if err := chatAdmissionError(driver, cfg.Harness, caps, cfg.Permissions); err != nil {
			_ = cleanupUnpublishedConversation(conv, false)
			return nil, err
		}
	}
	if freshReplacement {
		// No native history exists to import; continue as a fresh start.
		cfg.ProviderConversationID = ""
	}
	if !liveReconnect && isOpenCodeHarness(cfg.Harness) && conversation.Settings.OpenCodeMode != "" {
		if err := restoreOpenCodeMode(ctx, conv, conversation.Settings.OpenCodeMode); err != nil {
			_ = cleanupUnpublishedConversation(conv, cfg.ProviderConversationID == "")
			return nil, err
		}
	}
	var liveRows ConversationRows
	if liveReconnect {
		if s.reader == nil {
			_ = cleanupUnpublishedConversation(conv, false)
			return nil, fmt.Errorf("%w: durable conversation snapshot is unavailable", ports.ErrChatRecoveryInconclusive)
		}
		liveRows, err = s.reader.LoadConversationSnapshot(ctx, conversation.ID)
		if err != nil {
			_ = cleanupUnpublishedConversation(conv, false)
			return nil, fmt.Errorf("%w: load live conversation before reconnect: %w", ports.ErrChatRecoveryInconclusive, err)
		}
	}
	if owner.Kind == domain.ConversationOwnerReview && !liveReconnect {
		if reviewStore, ok := s.store.(reviewerConversationStore); ok {
			review, found, readErr := reviewStore.GetReviewByID(ctx, owner.ID)
			if readErr != nil {
				_ = cleanupUnpublishedConversation(conv, cfg.ProviderConversationID == "")
				return nil, fmt.Errorf("read reviewer Chat owner before start: %w", readErr)
			}
			if found {
				if _, cleanupErr := s.store.AbandonOwnedReviewControllerWork(ctx, owner.ID, conversation.ID, review.ControllerGeneration, s.now()); cleanupErr != nil {
					_ = cleanupUnpublishedConversation(conv, cfg.ProviderConversationID == "")
					return nil, fmt.Errorf("settle previous reviewer Chat work: %w", cleanupErr)
				}
			}
		}
	}

	// Reconcile legacy demands before replacing the owning generation, while
	// durable successful turns can still prove recovery for that epoch.
	if _, err := s.store.ReconcileConversationAuthentication(ctx, conversation.ID, "", "", s.now()); err != nil {
		_ = cleanupUnpublishedConversation(conv, false)
		return nil, fmt.Errorf("reconcile conversation authentication: %w", err)
	}

	// Claim the durable fence before the controller starts consuming events. A
	// pending provider boundary claims it in ControllerReady's atomic ownership
	// commit instead, so a failed provider connect or callback cannot split the
	// session owner from the conversation head.
	generation := strings.TrimSpace(cfg.ControllerGeneration)
	if generation == "" {
		generation = s.newID()
	}
	if providerBoundaryID == "" {
		if owner.Kind == domain.ConversationOwnerReview {
			claimed, claimErr := s.store.ClaimReviewChatController(ctx, owner.ID, conv.ProviderConversationID(), generation, s.now())
			if claimErr != nil || !claimed {
				_ = cleanupUnpublishedConversation(conv, cfg.ProviderConversationID == "")
				if claimErr != nil {
					return nil, fmt.Errorf("claim reviewer chat controller: %w", claimErr)
				}
				return nil, errors.New("reviewer chat controller ownership changed")
			}
		} else if err := s.claimChatController(ctx, cfg.SessionID, generation, liveReconnect); err != nil {
			_ = cleanupUnpublishedConversation(conv, cfg.ProviderConversationID == "")
			return nil, fmt.Errorf("claim chat controller: %w", err)
		}
	}
	if liveReconnect {
		// A provider may have accepted a prompt before its ID could be bound.
		// Its replayed events will be adopted separately; leave bound live work
		// and queued intake intact while closing the unbound visible spinner.
		for _, turn := range liveRows.Turns {
			if turn.State != domain.TurnStateRunning || turn.ProviderTurnID != "" || turn.RolledBackAt != nil {
				continue
			}
			if err := s.store.SettleUnboundRunningTurn(ctx, conversation.ID, cfg.SessionID, turn.ID, s.now()); err != nil {
				s.log.Error("chat start: settle unbound running turn", "session", cfg.SessionID, "turn", turn.ID, "error", err)
			}
		}
	}
	providerBoundary := (*domain.ConversationBranch)(nil)
	if providerBoundaryID != "" {
		providerBoundary = &domain.ConversationBranch{
			ID: providerBoundaryID, ConversationID: conversation.ID, SessionID: cfg.SessionID,
			ProviderConversationID: conv.ProviderConversationID(), ParentBranchID: activeBranch.ID,
			ForkAfterSequence: conversation.LatestSequence, ProviderScopeID: providerScopeID,
			ProviderIDsScoped: true,
			CreatedAt:         s.now(),
		}
		if cfg.ProviderSwitch != nil {
			providerBoundary.Strategy = domain.ConversationBranchStrategyApproximateContext
			providerBoundary.ReplayCutoffSequence = cfg.ProviderSwitch.SourceSequence
			providerBoundary.ReplayTruncated = true
			if cfg.ProviderSwitch.FullTransfer {
				providerBoundary.TransferManifest = cfg.ProviderSwitch.TransferManifest
				providerBoundary.Strategy = domain.ConversationBranchStrategyFullTransfer
				providerBoundary.ReplayTruncated = false
			}
			// Stored with the branch, so a later restart of its provider reads it back.
			providerBoundary.HandoffNote = cfg.ProviderSwitch.Bootstrap
		}
	}
	// Whatever the previous controller left in flight is not this controller's, and
	// it is not evidence that any work finished.
	//
	// The graceful path settles this when the event stream ends, but a daemon that
	// was killed never got there — so on a crash the timeline was left claiming a
	// turn was still running and a queued message was still waiting to be sent,
	// behind a controller that no longer existed. Nothing would ever have corrected
	// it. Settling here covers every way a controller can come up, and is a no-op
	// for a session that has none of it.
	//
	// A session whose first controller this is has no previous controller and so
	// no orphaned work — only the intake an asynchronous spawn queued ahead of
	// it. Settling that would fail the user's opening prompt the moment the agent
	// it was waiting for finally arrived.
	if !liveReconnect && cfg.ProviderHandoff == nil &&
		owner.Kind != domain.ConversationOwnerReview &&
		!queuedBeforeFirstController && !preserveUndispatchedQueue {
		s.settleOrphanedWork(ctx, cfg.SessionID, conversation.ID)
	}
	// A fresh generation per launch, so events from the controller this one
	// replaced can be told apart from the current one's.
	controller := newController(
		cfg.SessionID, owner, conversation, generation, cfg.Harness, cfg.WorkspacePath, conv, s.store, s.activity, s.log, s.newID, s.now, s.onAccountChanged, s.recheckAccount, s.prChanged, s.onCodexCapacityChanged, s.reader)
	controller.DispatchGate = s.DispatchGate
	controller.launchApprovalPending = pendingLaunch
	if cfg.AutomationInvocation {
		controller.scheduled = &sessionRecord
	}
	policy.initializeController(controller)
	if owner.Kind != domain.ConversationOwnerReview {
		controller.artifactDir = s.sessionArtifactDir(ctx, cfg.SessionID)
		if cfg.Harness == domain.HarnessClaudeCode || isOpenCodeHarness(cfg.Harness) {
			pending, err := s.store.ConversationPermissionPending(ctx, conversation.ID, cfg.Harness)
			if err != nil {
				_ = cleanupUnpublishedConversation(conv, false)
				return nil, fmt.Errorf("check pending provider permission: %w", err)
			}
			controller.approvalBlocked = pending
		}
	}
	var commitProviderHistory func(context.Context) error
	if liveReconnect {
		if err := s.store.FailReservedQueuedBatch(ctx, conversation.ID, s.now()); err != nil {
			_ = cleanupUnpublishedConversation(conv, false)
			return nil, fmt.Errorf("settle uncertain queued batch: %w", err)
		}
		controller.approvalBlocked = controller.approvalBlocked || controller.reconnectedApprovalUnconfirmed(ctx)
		providerTurnID := controller.restoreLiveTurnOwnership(liveRows.Turns)
		if activator, ok := conv.(ports.ChatLiveReconnectActivator); ok {
			if err := activator.ActivateLiveReconnect(ctx, providerTurnID); err != nil {
				_ = cleanupUnpublishedConversation(conv, false)
				return nil, err
			}
		}
	}
	if cfg.ProviderConversationID != "" && cfg.HistoryMode != ports.ChatHistoryDeferred && !liveReconnect {
		// The provider's native thread is the continuity authority across TUI and
		// Chat. Import it before the live projector starts so the first notification
		// cannot appear ahead of the older prompt, tool work, and answer it follows.
		//
		// Read AO's existing projection too. ACP message/turn ids are opaque, and an
		// agent may assign a different persisted user id from the id AO supplied at
		// prompt time. Reconciliation must therefore happen before projection; doing
		// it in a Claude binding would leave every other ACP harness with the same
		// restart duplication race.
		var existing ConversationRows
		if s.reader != nil {
			existing, err = s.reader.LoadConversationSnapshot(ctx, conversation.ID)
			if err != nil {
				_ = cleanupUnpublishedConversation(conv, false)
				return nil, fmt.Errorf("load conversation before native history import: %w", err)
			}
		}
		retained := existing
		if cfg.ProviderHandoff != nil {
			// Independent context: retain only the current Terminal hook proof.
			existing = ConversationRows{}
		} else {
			existing, err = s.nativeReplayRows(ctx, activeBranch, existing)
			if err != nil {
				_ = cleanupUnpublishedConversation(conv, false)
				return nil, err
			}
			// Older builds carried legacy hook text across edits. Trusted native
			// checkpoints always retain their identity and content requirements.
			// The edit's timestamp proves those facts predate this continuation;
			// newer or undated hooks still gate replay, as does its AO high-water mark.
			if activeBranch.ReplacedTurnID != "" {
				if replayCheckpoint.userMismatch == ports.ChatHistoryMismatchUntrustedUserText &&
					!replayCheckpoint.latestUserPromptAt.IsZero() && replayCheckpoint.latestUserPromptAt.Before(activeBranch.CreatedAt) {
					replayCheckpoint.latestUserPrompt = ""
				}
				if replayCheckpoint.assistantMismatch == ports.ChatHistoryMismatchUntrustedAssistantText &&
					!replayCheckpoint.latestAssistantUpdateAt.IsZero() && replayCheckpoint.latestAssistantUpdateAt.Before(activeBranch.CreatedAt) {
					replayCheckpoint.latestAssistantUpdate = ""
				}
			}
		}
		if cfg.HistoryMode == ports.ChatHistoryRequired {
			replayCheckpoint.captureAOHighWater(
				cfg.SessionID, existing.Turns, existing.Messages, existing.Activities,
			)
		}
		events, historyErr := controller.readNativeHistory(
			ctx, existing.Turns, existing.Messages, existing.Activities,
			(cfg.HistoryMode == ports.ChatHistoryRequired), replayCheckpoint,
		)
		if historyErr == nil && importingHistory && !slices.ContainsFunc(events, func(event ports.ChatEvent) bool {
			return (event.Kind == ports.ChatEventUserMessageCompleted || event.Kind == ports.ChatEventMessageCompleted) &&
				strings.TrimSpace(event.Text) != ""
		}) {
			historyErr = fmt.Errorf("%w: the provider returned no readable messages for the imported conversation", ports.ErrChatHistoryUnavailable)
		}
		if historyErr != nil {
			if cleanupErr := cleanupUnpublishedConversation(conv, false); cleanupErr != nil && (cfg.HistoryMode == ports.ChatHistoryRequired) {
				return nil, fmt.Errorf("%w: failed history target shutdown: %w",
					ports.ErrChatRecoveryInconclusive, errors.Join(historyErr, cleanupErr))
			}
			return nil, historyErr
		}
		events, err = s.withoutInheritedHistory(ctx, conv, activeBranch, retained, events)
		if err != nil {
			_ = cleanupUnpublishedConversation(conv, false)
			return nil, err
		}
		events = reconcileNativeHistory(events, existing.Turns, existing.Messages, existing.Activities)
		if providerBoundary != nil {
			if cfg.ProviderHandoff != nil {
				// Visible, boundary-keyed provenance: earlier rows are retained but
				// are not represented as context inherited by this native provider.
				events = append([]ports.ChatEvent{{
					Kind:            ports.ChatEventActivityCompleted,
					ProviderEventID: providerBoundary.ID + ":context-boundary",
					ProviderItemID:  providerBoundary.ID + ":context-boundary",
					ActivityKind:    domain.ActivityKindSystem, ActivityStatus: domain.ActivityStatusCompleted,
					Summary: "Native conversation changed. Earlier messages are retained; continuity with this agent's context is not verified.",
					Detail:  []byte(`{"event":"context.boundary","reason":"native_terminal_handoff"}`),
				}}, events...)
			}
			// The pending branch does not exist yet. Carry its stable replay into
			// ControllerReady so SQLite can insert/activate the boundary, stage the
			// generation, project every event onto that branch, and publish the
			// live session as one transaction. Until then the terminated target is
			// not exposed to input and no event can be attributed to the old root.
			commitProviderHistory = func(commitCtx context.Context) error {
				if handoff := cfg.ProviderHandoff; handoff != nil {
					// Settle the retired owner's work in the publication transaction.
					// A failed replay must leave it untouched; a successful handoff
					// must not dispatch its queue into an independent native context.
					if err := s.store.SettleOrphanedTurns(commitCtx, handoff.PreviousSessionID, s.now()); err != nil {
						return err
					}
					if err := s.store.FailPendingApprovals(commitCtx, conversation.ID, s.now()); err != nil {
						return err
					}
					if err := s.store.FailPendingInputs(commitCtx, conversation.ID, s.now()); err != nil {
						return err
					}
				}
				return controller.projectNativeHistory(commitCtx, events)
			}
		} else if err := controller.projectNativeHistory(ctx, events); err != nil {
			_ = cleanupUnpublishedConversation(conv, false)
			return nil, err
		}
	}
	commit, err := notifyControllerReady(
		cfg, controller, providerBoundary, commitProviderHistory,
	)
	if err != nil {
		_ = cleanupUnpublishedConversation(conv, cfg.ProviderConversationID == "")
		return nil, err
	}
	if providerBoundary != nil {
		if cfg.ControllerReady == nil {
			if commitProviderHistory != nil {
				_ = cleanupUnpublishedConversation(conv, false)
				return nil, errors.New("commit native history: atomic provider-boundary lifecycle is unavailable")
			}
			var err error
			if owner.Kind == domain.ConversationOwnerReview {
				err = s.store.CreateAndActivateReviewConversationBranch(ctx, owner.ID, *providerBoundary, generation, s.now())
			} else {
				err = s.store.CreateAndActivateConversationBranch(ctx, cfg.SessionID, *providerBoundary, generation, s.now())
			}
			if err != nil {
				_ = cleanupUnpublishedConversation(conv, false)
				return nil, fmt.Errorf("commit fresh provider boundary: %w", err)
			}
			commit.Conversation = controller.conversation
			commit.Conversation.ActiveBranchID = providerBoundary.ID
			commit.Conversation.UpdatedAt = s.now()
		} else if commit.Conversation.ActiveBranchID != providerBoundary.ID {
			_ = cleanupUnpublishedConversation(conv, false)
			return nil, fmt.Errorf("commit chat controller: provider boundary %s was not activated", providerBoundary.ID)
		}
	}
	if commit.Conversation.ID != "" {
		// The controller has not been published and its projector has not started,
		// so this is the one safe point where the activation-mutated cache fields
		// move together. Preserve immutable identity from the controller itself:
		// after ControllerReady commits ownership, synchronization must be an
		// infallible assignment rather than another operation that can strand it.
		controller.conversation.ActiveBranchID = commit.Conversation.ActiveBranchID
		controller.conversation.Settings = commit.Conversation.Settings
		controller.conversation.UpdatedAt = commit.Conversation.UpdatedAt
		controller.settings = commit.Conversation.Settings
	}
	if commit.ControllerOwner != (domain.SessionControllerOwner{}) {
		cfg.ExpectedControllerOwner = commit.ControllerOwner
	} else {
		cfg.ExpectedControllerOwner.Harness = cfg.Harness
		cfg.ExpectedControllerOwner.Mode = domain.SessionModeChat
		cfg.ExpectedControllerOwner.IsTerminated = false
		cfg.ExpectedControllerOwner.RuntimeLaunchID = ""
		cfg.ExpectedControllerOwner.ProviderConversationID = controller.ProviderConversationID()
		cfg.ExpectedControllerOwner.ControllerGeneration = controller.Generation()
	}
	s.mu.Lock()
	s.ownerControllers[owner] = controller
	if owner.Kind == domain.ConversationOwnerSession {
		s.controllers[cfg.SessionID] = controller
	}
	// A committed reservation is consumed. Internal controller restarts must
	// resume the now-current branch, not retry its old ownership snapshot.
	cfg.CheckLaunchApproval = false
	cfg.ProviderHandoff = nil
	cfg.ProviderSwitch = nil
	cfg.ProviderScopeID = ""
	cfg.AwakeReconnectTarget = nil
	cfg.HistoryMode = ports.ChatHistoryImport
	s.startConfigs[owner] = cloneStartConfig(cfg)
	delete(s.awakeInterrupted, owner)
	controller.start()
	s.mu.Unlock()

	// Drop the registry entry when the provider stream ends, so a later command
	// reports ErrNoController instead of writing into a dead controller.
	go func() {
		controller.Wait()
		controller.waitForBranchHandoff()
		s.mu.Lock()
		if current, ok := s.ownerControllers[owner]; ok && current == controller {
			controller.mu.Lock()
			interrupted := controller.transportInterrupted && !controller.explicitClose
			controller.mu.Unlock()
			if interrupted && owner.Kind == domain.ConversationOwnerSession && cfg.ExpectedControllerOwner.ControllerGeneration != "" {
				s.awakeInterrupted[owner] = domain.AwakeAgentTarget{SessionID: cfg.SessionID, Owner: cfg.ExpectedControllerOwner}
			}
			delete(s.ownerControllers, owner)
			if owner.Kind == domain.ConversationOwnerSession {
				delete(s.controllers, cfg.SessionID)
			}
		}
		s.mu.Unlock()
	}()

	return controller, nil
}

// cleanupUnpublishedConversation rolls back a provider opened before its AO
// controller was published. A fresh host must be destroyed even when it opened a
// stored provider conversation; only a proven attachment to the same live host
// is detached so transient AO persistence cannot interrupt work in flight.
func cleanupUnpublishedConversation(conv ports.ChatConversation, fresh bool) error {
	terminator, canTerminate := conv.(ports.ChatProviderTerminator)
	liveReconnect := false
	if reconnected, ok := conv.(ports.ChatLiveReconnector); ok {
		liveReconnect = reconnected.ReconnectedLive()
	}
	// A newly launched persistent process must not be orphaned merely because it
	// was opening an existing provider conversation. Only attachment to the same
	// already-live process is preserve-on-failure ownership.
	if canTerminate && (fresh || !liveReconnect) {
		return terminator.Terminate()
	}
	return conv.Close()
}

// Controller returns a session's live controller.
func (s *Service) Controller(sessionID domain.SessionID) (*Controller, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	controller, ok := s.controllers[sessionID]
	if !ok {
		return nil, ErrNoController
	}
	return controller, nil
}

// ControllerForOwner returns a live controller using the typed durable owner.
func (s *Service) ControllerForOwner(owner domain.ConversationOwner) (*Controller, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	controller, ok := s.ownerControllers[owner]
	if !ok {
		return nil, ErrNoController
	}
	return controller, nil
}

// HasLiveChatController reports whether the service owns a controller that can
// still process provider events. A stopped controller can remain in the registry
// briefly while its final cleanup lands; Start waits for that cleanup before
// replacing it rather than treating the dead entry as a successful resume.
func (s *Service) HasLiveChatController(sessionID domain.SessionID) bool {
	s.mu.RLock()
	controller := s.controllers[sessionID]
	s.mu.RUnlock()
	return controller != nil && controller.State() != ports.ChatControllerStopped
}

// HasLiveControllerForOwner is the typed-owner form used by reviewer chats.
func (s *Service) HasLiveControllerForOwner(owner domain.ConversationOwner) bool {
	controller, err := s.ControllerForOwner(owner)
	return err == nil && controller.State() != ports.ChatControllerStopped
}

// PreservesProviderOnRestart reports only established live ownership. Unknown
// or recovering sessions remain conservative for the desktop update warning.
func (s *Service) PreservesProviderOnRestart(sessionID domain.SessionID) bool {
	controller, err := s.Controller(sessionID)
	if err != nil || controller.State() == ports.ChatControllerStopped {
		return false
	}
	preserver, ok := controller.conv.(ports.ChatProviderPreserver)
	return ok && preserver.PreservesProviderOnClose()
}

func (s *Service) readSessionForChat(ctx context.Context, id domain.SessionID) (domain.SessionRecord, error) {
	record, found, err := s.sessions.GetSession(ctx, id)
	if err != nil {
		return domain.SessionRecord{}, fmt.Errorf("read session %s: %w", id, err)
	}
	if !found {
		return domain.SessionRecord{}, ports.ErrSessionNotFound
	}
	return record, nil
}

// requireChatSession reads the persisted mode and refuses anything that is not a
// Chat session. Dispatch is decided by durable state, never by the caller.
func (s *Service) requireChatSession(ctx context.Context, id domain.SessionID) (domain.SessionRecord, error) {
	record, err := s.readSessionForChat(ctx, id)
	if err != nil {
		return domain.SessionRecord{}, err
	}
	return requireChatAccess(record)
}

func requireChatAccess(record domain.SessionRecord) (domain.SessionRecord, error) {
	if record.ExecutionBlocked() {
		return domain.SessionRecord{}, domain.ErrTaskAgentReadOnly
	}
	if domain.NormalizeSessionMode(record.Mode) != domain.SessionModeChat {
		return domain.SessionRecord{}, ErrNotChatMode
	}
	return record, nil
}

// Send delivers a message to a session's agent.
func (s *Service) Send(
	ctx context.Context,
	id domain.SessionID,
	msg ports.ChatUserMessage,
) (domain.ConversationTurn, error) {
	if err := validateChatLifecycleCommand(msg); err != nil {
		return domain.ConversationTurn{}, err
	}
	record, err := s.requireChatSession(ctx, id)
	if err != nil {
		return domain.ConversationTurn{}, err
	}
	if err := validateFileReferenceContent(msg, string(id)); err != nil {
		return domain.ConversationTurn{}, err
	}
	if msg.Origin == domain.MessageOriginAutomation && !msg.AuthoredByUser && record.HibernatedAt != nil {
		if store, ok := s.store.(interface {
			CooperativePauseInputHeld(context.Context, domain.SessionID, string) (bool, error)
		}); ok {
			held, err := store.CooperativePauseInputHeld(ctx, id, msg.ClientMessageID)
			if err != nil {
				return domain.ConversationTurn{}, err
			}
			if held {
				return domain.ConversationTurn{}, ErrCooperativePauseHeld
			}
		}
	}
	behindAccountMove := !record.ProvisionState.IsProvisioning() && record.HibernatedAt == nil &&
		s.accountMoveAwaitingTarget(ctx, id)
	if msg.ClientMessageID != "" && len(msg.Excerpts) > 0 {
		if controller, controllerErr := s.Controller(id); controllerErr == nil {
			if retry, err := controller.restoreExcerptRetry(ctx, &msg); err != nil {
				return domain.ConversationTurn{}, err
			} else if retry {
				return controller.Send(ctx, msg)
			}
		}
	}
	msg.ClientPayloadHash, err = clientPayloadHash(msg)
	if err != nil {
		return domain.ConversationTurn{}, err
	}
	var reports reportsvc.PreparedBatch
	if s.reports != nil && msg.Origin != domain.MessageOriginAutomation {
		var err error
		reports, err = s.reports.PreparePiggyback(ctx, id)
		if err != nil {
			return domain.ConversationTurn{}, fmt.Errorf("prepare worker reports: %w", err)
		}
		msg.Text = reports.AppendToUserMessage(msg.Text)
		if len(reports.Reports) > 0 {
			msg.MessageMetadata = reports.Metadata(record)
		}
	}
	var turn domain.ConversationTurn
	if record.ProvisionState.IsProvisioning() || record.HibernatedAt != nil || behindAccountMove {
		// Keep messages on the durable queue until provisioning finishes so a
		// new message cannot overtake the opening prompt during handoff.
		turn, err = s.queueWithoutController(ctx, record, msg, behindAccountMove)
		if errors.Is(err, ErrNotProvisioning) {
			// Startup may have become ready after the first read. The store
			// refused a stale queue append; hand the message to its controller.
			latest, readErr := s.requireChatSession(ctx, id)
			if readErr == nil && !latest.IsTerminated && latest.ProvisionState.WithDefault() == domain.SessionProvisionReady {
				turn, err = s.sendToWorkingController(ctx, id, msg)
			}
		}
		if err == nil && record.HibernatedAt != nil && turn.ID != "" {
			s.startBackgroundWake(id)
		}
	} else {
		turn, err = s.sendToWorkingController(ctx, id, msg)
	}
	if err != nil {
		if s.reports != nil {
			_ = s.reports.ReleasePiggyback(ctx, reports, err)
		}
		return turn, err
	}
	if s.reports != nil {
		if turn.ID == "" {
			// A retried client message did not record the newly claimed reports.
			_ = s.reports.ReleasePiggyback(ctx, reports, errors.New("duplicate chat message"))
			return turn, nil
		}
		if err := s.reports.AcceptPiggyback(ctx, reports); err != nil {
			return domain.ConversationTurn{}, fmt.Errorf("acknowledge worker reports: %w", err)
		}
	}
	return turn, nil
}

func (s *Service) sendToWorkingController(ctx context.Context, id domain.SessionID, msg ports.ChatUserMessage) (domain.ConversationTurn, error) {
	controller, release, err := s.workingController(ctx, id)
	if err != nil {
		return domain.ConversationTurn{}, err
	}
	defer release()
	if err := hydrateExcerptReferences(ctx, controller, &msg); err != nil {
		return domain.ConversationTurn{}, err
	}
	return controller.Send(ctx, msg)
}

// A retry can arrive after the excerpt source changed. Reuse the persisted
// payload hash so the controller can deduplicate it without re-reading the source.
func (c *Controller) restoreExcerptRetry(ctx context.Context, msg *ports.ChatUserMessage) (bool, error) {
	existing, found, err := c.store.ConversationMessageByClientID(ctx, c.conversation.ID, msg.ClientMessageID)
	if err != nil {
		return false, fmt.Errorf("read message delivery: %w", err)
	}
	if !found {
		return false, nil
	}
	if !fileReferenceContentsMatch(existing.DeliveryContentJSON, msg.Content) {
		return false, domain.ErrClientMessageConflict
	}
	if err := validateSnapshotRetry(*msg, existing); err != nil {
		return false, err
	}
	msg.ClientPayloadHash = existing.ClientPayloadHash
	return true, nil
}

// SendForOwner sends a user message to an owner-specific chat controller.
func (s *Service) SendForOwner(ctx context.Context, owner domain.ConversationOwner, msg ports.ChatUserMessage) (domain.ConversationTurn, error) {
	controller, err := s.ControllerForOwner(owner)
	if err != nil {
		return domain.ConversationTurn{}, err
	}
	return sendToOwner(ctx, controller, msg)
}

func sendToOwner(ctx context.Context, controller *Controller, msg ports.ChatUserMessage) (domain.ConversationTurn, error) {
	for _, block := range msg.Content {
		if block.Type == "file_reference" {
			return domain.ConversationTurn{}, fmt.Errorf("%w: file annotations require the main chat", ErrExcerptInvalid)
		}
	}
	if msg.ClientMessageID != "" && len(msg.Excerpts) > 0 {
		if retry, err := controller.restoreExcerptRetry(ctx, &msg); err != nil {
			return domain.ConversationTurn{}, err
		} else if retry {
			return controller.Send(ctx, msg)
		}
	}
	if hasExcerptSnapshots(msg.Excerpts) {
		hash, err := clientPayloadHash(msg)
		if err != nil {
			return domain.ConversationTurn{}, err
		}
		msg.ClientPayloadHash = hash
	}
	if err := hydrateExcerptReferences(ctx, controller, &msg); err != nil {
		return domain.ConversationTurn{}, err
	}
	return controller.Send(ctx, msg)
}

func hydrateExcerptReferences(ctx context.Context, controller *Controller, msg *ports.ChatUserMessage) error {
	if len(msg.Excerpts) == 0 {
		return nil
	}
	if err := validateExcerptReferences(msg.Excerpts, controller.conversation.ID); err != nil {
		return err
	}
	if hasExcerptSnapshots(msg.Excerpts) {
		var legacy []ports.ChatExcerptReference
		for _, ref := range msg.Excerpts {
			if ref.Snapshot != nil {
				msg.Content = append(msg.Content, snapshotExcerptContent(ref))
			} else {
				legacy = append(legacy, ref)
			}
		}
		msg.Excerpts = legacy
		if len(legacy) == 0 {
			return nil
		}
	}
	messages, err := controller.store.ConversationMessages(ctx, controller.conversation.ID)
	if err != nil {
		return fmt.Errorf("read excerpt transcript: %w", err)
	}
	for _, excerpt := range msg.Excerpts {
		text := strings.TrimSpace(excerpt.Text)
		var source domain.ConversationMessage
		found := false
		for _, candidate := range messages {
			if candidate.ID == excerpt.MessageID {
				source, found = candidate, true
				break
			}
		}
		if !found || source.Revision != excerpt.Revision || source.Streaming || !sourceContainsExcerptSelection(source, text) || (source.Role != domain.MessageRoleUser && source.Role != domain.MessageRoleAssistant) {
			return fmt.Errorf("%w: source message changed or no longer contains the selection; reselect it", ErrExcerptStale)
		}
		var userText, assistantText string
		if source.TurnID == "" {
			// Provider output with no AO turn, such as Claude Code answering a
			// finished background task. It is settled transcript with no paired
			// prompt, so the message itself is the only context.
			if source.Role == domain.MessageRoleUser {
				userText = source.Text
			} else {
				assistantText = source.Text
			}
		} else if turn, err := controller.store.TurnByID(ctx, source.TurnID); err != nil || turn.ConversationID != controller.conversation.ID || turn.State != domain.TurnStateCompleted || turn.RolledBackAt != nil {
			return fmt.Errorf("%w: source turn is not complete", ErrExcerptStale)
		}
		for _, candidate := range messages {
			if source.TurnID == "" || candidate.TurnID != source.TurnID || candidate.Streaming {
				continue
			}
			switch candidate.Role {
			case domain.MessageRoleUser:
				if userText != "" {
					userText += "\n\n"
				}
				userText += candidate.Text
			case domain.MessageRoleAssistant:
				if assistantText != "" {
					assistantText += "\n\n"
				}
				assistantText += candidate.Text
			}
		}
		if source.TurnID != "" && (userText == "" || assistantText == "") {
			return fmt.Errorf("%w: source turn has no complete user and assistant messages", ErrExcerptStale)
		}
		msg.Content = append(msg.Content, ports.ChatContent{
			Type: "excerpt", URI: ports.ChatExcerptResourceURIPrefix + source.ID,
			Name: fmt.Sprintf("%s message", source.Role), MIMEType: "text/plain", Text: text,
			Excerpt: &ports.ChatExcerptContext{
				Reference: excerpt, SelectedText: text,
				UserMessage:      truncateExcerptContext(userText),
				AssistantMessage: truncateExcerptContext(assistantText),
			},
		})
	}
	msg.Excerpts = nil
	return nil
}

// validateExcerptReferences checks what can be checked without the transcript,
// so a send queued before its controller starts is bounded the same way.
func validateExcerptReferences(excerpts []ports.ChatExcerptReference, conversationID string) error {
	if len(excerpts) > MaxMessageAnnotations {
		return fmt.Errorf("%w: at most %d excerpts may be attached", ErrExcerptInvalid, MaxMessageAnnotations)
	}
	total, rawTotal := 0, 0
	for _, excerpt := range excerpts {
		text := strings.TrimSpace(excerpt.Text)
		if excerpt.ConversationID != conversationID || excerpt.MessageID == "" || (text == "" && !isFlowchartOnlySnapshot(excerpt.Snapshot)) || excerpt.Revision < 0 {
			return fmt.Errorf("%w: source conversation, message, revision, and text are required", ErrExcerptInvalid)
		}
		if utf8.RuneCountInString(excerpt.Comment) > maxExcerptCommentRunes {
			return fmt.Errorf("%w: annotation comment exceeds %d characters", ErrExcerptInvalid, maxExcerptCommentRunes)
		}
		if excerpt.Snapshot != nil {
			if err := validateExcerptSnapshot(excerpt.Snapshot); err != nil {
				return err
			}
			rawTotal += len(excerpt.Snapshot.RawText)
			if rawTotal > maxExcerptTextBytes {
				return fmt.Errorf("%w: raw excerpts exceed %d bytes", ErrExcerptInvalid, maxExcerptTextBytes)
			}
		}
		total += len(excerpt.Text)
		if total > maxExcerptTextBytes {
			return fmt.Errorf("%w: attached excerpts exceed %d bytes", ErrExcerptInvalid, maxExcerptTextBytes)
		}
	}
	return nil
}

func truncateExcerptContext(text string) string {
	if len(text) <= maxExcerptPairedTextBytes {
		return text
	}
	return truncateUTF8Head(text, maxExcerptPairedTextBytes) + "\n[truncated]"
}

// Resolve answers a pending approval.
func (s *Service) Resolve(
	ctx context.Context,
	id domain.SessionID,
	requestID string,
	decision ports.ChatDecision,
) error {
	if _, err := s.requireChatSession(ctx, id); err != nil {
		return err
	}
	controller, err := s.Controller(id)
	if err != nil {
		return err
	}
	return controller.Resolve(ctx, requestID, decision)
}

// ResolveForOwner resolves a pending approval for an owner-specific controller.
func (s *Service) ResolveForOwner(ctx context.Context, owner domain.ConversationOwner, requestID string, decision ports.ChatDecision) error {
	controller, err := s.ControllerForOwner(owner)
	if err != nil {
		return err
	}
	return controller.Resolve(ctx, requestID, decision)
}

// ResolveInput answers a structured user-input request. It remains a separate
// command from approval resolution because the response carries typed form data
// (or URL consent), not a provider-offered permission id.
func (s *Service) ResolveInput(
	ctx context.Context,
	id domain.SessionID,
	requestID string,
	response ports.ChatInputResponse,
) error {
	if _, err := s.requireChatSession(ctx, id); err != nil {
		return err
	}
	controller, err := s.Controller(id)
	if err != nil {
		return err
	}
	return controller.ResolveInput(ctx, requestID, response)
}

// ResolveInputForOwner answers structured input for an owner-specific controller.
func (s *Service) ResolveInputForOwner(ctx context.Context, owner domain.ConversationOwner, requestID string, response ports.ChatInputResponse) error {
	controller, err := s.ControllerForOwner(owner)
	if err != nil {
		return err
	}
	return controller.ResolveInput(ctx, requestID, response)
}

// Interrupt cancels a session's in-flight turn.
func (s *Service) Interrupt(ctx context.Context, id domain.SessionID) error {
	if _, err := s.requireChatSession(ctx, id); err != nil {
		return err
	}
	controller, err := s.Controller(id)
	if err != nil {
		return err
	}
	return controller.Interrupt(ctx)
}

// InterruptForOwner cancels the in-flight turn for an owner-specific controller.
func (s *Service) InterruptForOwner(ctx context.Context, owner domain.ConversationOwner) error {
	controller, err := s.ControllerForOwner(owner)
	if err != nil {
		return err
	}
	return controller.Interrupt(ctx)
}

// ArmChatHandoff closes source intake and queue dispatch at
// interface-transition acceptance time. It is a reversible fence; durable queue
// settlement waits until target preflight succeeds.
func (s *Service) ArmChatHandoff(
	ctx context.Context,
	id domain.SessionID,
	policy domain.SessionInterfaceTransitionPolicy,
) error {
	controller, err := s.Controller(id)
	if errors.Is(err, ErrNoController) {
		return nil
	}
	if err != nil {
		return err
	}
	if controller.State() == ports.ChatControllerStopped {
		return nil
	}
	return controller.ArmHandoff(ctx, policy)
}

// PrepareChatHandoff closes source intake and makes the controller quiescent.
// Session Manager remains responsible for stopping it and starting the target;
// keeping that sequencing outside this package preserves the one-writer rule.
func (s *Service) PrepareChatHandoff(
	ctx context.Context,
	id domain.SessionID,
	policy domain.SessionInterfaceTransitionPolicy,
) error {
	controller, err := s.Controller(id)
	if errors.Is(err, ErrNoController) {
		// A dead/missing source controller is already quiescent. Session Manager
		// can safely stop (a no-op) and resume the native conversation in TUI,
		// which is also the useful recovery path for a broken Chat process.
		return nil
	}
	if err != nil {
		return err
	}
	if controller.State() == ports.ChatControllerStopped {
		return nil
	}
	if err := controller.BeginHandoff(ctx, policy); err != nil {
		return err
	}
	s.mu.Lock()
	if turn := controller.HandoffInterruptedTurn(); turn != "" {
		s.handoffInterrupted[id] = turn
	} else {
		delete(s.handoffInterrupted, id)
	}
	s.mu.Unlock()
	return nil
}

// AbortChatHandoff reopens the existing controller when the user cancels before
// Session Manager has stopped it.
func (s *Service) AbortChatHandoff(id domain.SessionID) {
	s.mu.Lock()
	delete(s.handoffInterrupted, id)
	s.mu.Unlock()
	controller, err := s.Controller(id)
	if err == nil {
		controller.AbortHandoff()
	}
}

// Stop closes a session's controller. Safe to call for a session that has none.
func (s *Service) Stop(ctx context.Context, id domain.SessionID) error {
	return s.stopSession(ctx, id, false)
}

// StopTaskChat requires confirmation for every owned provider, including side
// conversations. A task stop cannot defer a failed side shutdown as cleanup.
func (s *Service) StopTaskChat(ctx context.Context, id domain.SessionID) error {
	if err := s.stopSession(ctx, id, true); err != nil {
		return err
	}
	if s.stopTaskProviderHosts != nil {
		return s.stopTaskProviderHosts(ctx, id)
	}
	return nil
}

func (s *Service) stopSession(ctx context.Context, id domain.SessionID, strict bool) error {
	owner := domain.SessionConversationOwner(id)
	gate := s.controllerGate(owner)
	if err := gate.lock(ctx); err != nil {
		return err
	}
	defer gate.unlock()
	// Each side is marked closed before its host stops, and a host that fails to
	// stop stays queued for the periodic cleanup retry. Stopping the main chat
	// (Exit agent, agent switch, spawn rollback) must not depend on it.
	if err := s.closeSessionSides(ctx, id); err != nil {
		if strict {
			return err
		}
		s.log.Warn("side chat cleanup deferred while stopping session", "session", id, "error", err)
	}
	s.viewMu.Lock()
	delete(s.viewClosedAt, id)
	delete(s.viewLeases, id)
	s.viewMu.Unlock()

	s.mu.RLock()
	controller, ok := s.controllers[id]
	s.mu.RUnlock()
	if !ok {
		if strict && s.stopProviderHost == nil {
			return ports.ErrChatRecoveryInconclusive
		}
		s.mu.Lock()
		delete(s.startConfigs, owner)
		delete(s.awakeInterrupted, owner)
		s.mu.Unlock()
		var stopErr error
		if s.stopProviderHost != nil {
			stopErr = s.stopProviderHost(ctx, id)
		}
		return errors.Join(stopErr, s.clearHibernation(ctx, id))
	}
	controller.mu.Lock()
	preserved := controller.preserveProviderOnStop
	hibernating := controller.handoff == controllerHandoffHibernate
	controller.mu.Unlock()
	var hostErr error
	if hibernating && s.stopProviderHost != nil {
		// Hibernate may already have consumed the adapter's close-once guard.
		// Explicit Kill can still retry authenticated shutdown of this owner.
		hostErr = s.stopProviderHost(ctx, id)
	}
	err := errors.Join(hostErr, controller.Terminate(ctx))
	if preserved && !hibernating && s.stopProviderHost != nil {
		// Close may already have retired this handle (for example after a failed
		// projection). Explicit Stop targets current session ownership under the
		// start/stop gate; a stale handle's Terminate must not target a replacement.
		err = errors.Join(err, s.stopProviderHost(ctx, id))
	}

	// Keep the only handle to a controller whose event stream has not ended. A
	// caller can then retry the idempotent close rather than assuming a timeout
	// killed it and launching a second writer. Once stopped, remove only this
	// generation so a concurrent replacement can never be deleted accidentally.
	select {
	case <-controller.stopped:
		if hibernating {
			// Explicit Kill consumes the queue that idle shutdown preserved.
			err = errors.Join(err, controller.cleanupOwnedControllerWork(ctx, s.now()))
		}
		s.mu.Lock()
		if current, found := s.controllers[id]; found && current == controller {
			delete(s.controllers, id)
		}
		delete(s.startConfigs, owner)
		delete(s.awakeInterrupted, owner)
		s.mu.Unlock()
	default:
	}
	return errors.Join(err, s.clearHibernation(ctx, id))
}

// StopForOwner closes a typed-owner controller without touching its parent
// worker's Chat controller.
func (s *Service) StopForOwner(ctx context.Context, owner domain.ConversationOwner) error {
	if owner.Kind == domain.ConversationOwnerSession {
		return s.Stop(ctx, domain.SessionID(owner.ID))
	}
	gate := s.controllerGate(owner)
	if err := gate.lock(ctx); err != nil {
		return err
	}
	defer gate.unlock()
	return s.stopOwnerController(ctx, owner)
}

// StopReviewGeneration cleans up a failed initial send. The start/stop gate
// prevents the failed launch from stopping a subsequent controller.
func (s *Service) StopReviewGeneration(ctx context.Context, reviewID, generation string) error {
	owner := domain.ReviewConversationOwner(reviewID)
	gate := s.controllerGate(owner)
	if err := gate.lock(ctx); err != nil {
		return err
	}
	defer gate.unlock()
	controller, err := s.ControllerForOwner(owner)
	if err != nil {
		return err
	}
	if generation == "" || controller.Generation() != generation {
		return ports.ErrChatRecoveryInconclusive
	}
	return s.terminateOwnerController(ctx, owner, controller)
}

// RetireIdleReviewChat fences intake only after the live controller and durable
// queue and provider-owned work are quiescent. Admitted retirements may retry
// their captured host; other missing ownership remains inconclusive.
func (s *Service) RetireIdleReviewChat(ctx context.Context, reviewID string) (bool, error) {
	owner := domain.ReviewConversationOwner(reviewID)
	gate := s.controllerGate(owner)
	if !gate.tryLock() {
		return false, ports.ErrChatRecoveryInconclusive
	}
	unlockGate := sync.OnceFunc(gate.unlock)
	defer unlockGate()
	controller, err := s.ControllerForOwner(owner)
	if s.stopOwnedProviderHost != nil {
		if journal, ok := s.store.(reviewRetirementStore); ok {
			intent, found, readErr := journal.GetReviewChatRetirement(ctx, reviewID)
			if readErr != nil {
				return false, readErr
			}
			if found {
				return s.retryReviewRetirement(ctx, owner, controller, intent, journal)
			}
		}
	}
	if errors.Is(err, ErrNoController) || (err == nil && controller.State() == ports.ChatControllerStopped) {
		store, ok := s.store.(reviewerConversationStore)
		if !ok {
			return false, errors.New("reviewer conversation store is unavailable")
		}
		conversation, readErr := store.ConversationForReview(ctx, reviewID)
		if readErr != nil && !errors.Is(readErr, domain.ErrNoConversation) {
			return false, readErr
		}
		if readErr == nil {
			if pending, err := s.conversationWorkPending(ctx, conversation.ID); err != nil || pending {
				return false, err
			}
		}
		return false, fmt.Errorf("%w: reviewer background work cannot be checked without a controller", ports.ErrChatRecoveryInconclusive)
	}
	if err != nil {
		return false, err
	}
	if controller.State() != ports.ChatControllerReady {
		return false, ports.ErrChatRecoveryInconclusive
	}
	hibernator, ok := controller.conv.(ports.ChatProviderHibernator)
	if !ok {
		return false, fmt.Errorf("%w: reviewer provider cannot check background work", ports.ErrChatRecoveryInconclusive)
	}
	// Provider inventory is I/O. Keep automatic retirement out while allowing
	// sends and explicit teardown; recheck generation and work after the probe.
	if !controller.sendMu.TryLock() {
		return false, ports.ErrChatRecoveryInconclusive
	}
	controller.mu.Lock()
	previousSend := controller.sendingTurnID
	busyBeforeProbe := controller.state != ports.ChatControllerReady ||
		(controller.handoff != controllerHandoffNone && controller.handoff != controllerHandoffRetire) ||
		controller.pendingTurnID != "" || controller.dispatchingTurnID != "" ||
		controller.compactionPending || controller.operations != 0
	controller.mu.Unlock()
	if busyBeforeProbe {
		controller.sendMu.Unlock()
		return false, ports.ErrChatRecoveryInconclusive
	}
	release := controller.beginOperation()
	controller.sendMu.Unlock()
	unlockGate()
	ready, err := ports.CanHibernate(ctx, hibernator)
	release()
	if err != nil || !ready {
		if err != nil {
			return false, fmt.Errorf("check reviewer provider background work: %w", err)
		}
		return false, ports.ErrChatRecoveryInconclusive
	}
	if !gate.tryLock() {
		return false, ports.ErrChatRecoveryInconclusive
	}
	defer gate.unlock()
	current, err := s.ControllerForOwner(owner)
	if err != nil || current != controller {
		return false, ports.ErrChatRecoveryInconclusive
	}
	if !controller.sendMu.TryLock() {
		return false, ports.ErrChatRecoveryInconclusive
	}
	unlockDispatch := sync.OnceFunc(controller.sendMu.Unlock)
	defer unlockDispatch()
	controller.mu.Lock()
	retiring := controller.handoff == controllerHandoffRetire
	busy := controller.state != ports.ChatControllerReady || controller.handoff != controllerHandoffNone ||
		controller.pendingTurnID != "" || controller.dispatchingTurnID != "" ||
		controller.compactionPending || controller.operations != 0 || controller.sendingTurnID != previousSend
	controller.mu.Unlock()
	var intent *domain.ReviewChatRetirement
	var retirementJournal reviewRetirementStore
	if !retiring {
		if busy {
			return false, ports.ErrChatRecoveryInconclusive
		}
		if pending, err := s.conversationWorkPending(ctx, controller.conversation.ID); err != nil || pending {
			if err != nil {
				return false, err
			}
			return false, ports.ErrChatRecoveryInconclusive
		}
		if s.stopOwnedProviderHost != nil {
			journal, ok := s.store.(reviewRetirementStore)
			host, identified := controller.conv.(ports.ChatProviderHostIdentity)
			if !ok {
				return false, errors.New("reviewer retirement journal is unavailable")
			}
			identity := ""
			if identified {
				identity = host.ProviderHostIdentity()
			}
			if identity == "" {
				return false, ports.ErrChatRecoveryInconclusive
			}
			op := domain.ReviewChatRetirement{ReviewID: reviewID, ControllerGeneration: controller.Generation(),
				HostIdentity: identity, RetryAt: s.now(), State: "pending"}
			if admitted, err := journal.AdmitReviewChatRetirement(ctx, reviewID, op.ControllerGeneration, op.HostIdentity, s.now()); err != nil || !admitted {
				if err != nil {
					return false, err
				}
				return false, ports.ErrChatRecoveryInconclusive
			}
			if claimed, err := s.claimReviewRetirement(ctx, &op, journal); err != nil || !claimed {
				if err != nil {
					return false, err
				}
				return false, ports.ErrChatRecoveryInconclusive
			}
			intent = &op
			retirementJournal = journal
		}
		controller.mu.Lock()
		controller.handoff = controllerHandoffRetire
		controller.mu.Unlock()
	}
	// Projection and final shutdown need the dispatch lock after intake closes.
	unlockDispatch()
	err = s.terminateOwnerController(ctx, owner, controller)
	if intent != nil {
		return s.finishReviewRetirement(ctx, *intent, err, retirementJournal)
	}
	return err == nil, err
}

func (s *Service) conversationWorkPending(ctx context.Context, conversationID string) (bool, error) {
	if _, err := s.store.NextQueuedTurn(ctx, conversationID); err == nil {
		return true, nil
	} else if !errors.Is(err, domain.ErrNoQueuedTurn) {
		return false, err
	}
	if running, err := s.store.ListVisibleRunningTurnProviderIDs(ctx, conversationID); err != nil || len(running) != 0 {
		return len(running) != 0, err
	}
	return s.store.HasPendingConversationInteractions(ctx, conversationID)
}

// stopOwnerController is called with the owner's start/stop gate held.
func (s *Service) stopOwnerController(ctx context.Context, owner domain.ConversationOwner) error {

	controller, err := s.ControllerForOwner(owner)
	if errors.Is(err, ErrNoController) {
		s.mu.Lock()
		delete(s.startConfigs, owner)
		delete(s.awakeInterrupted, owner)
		s.mu.Unlock()
		// A persistent reviewer host can survive daemon replacement, or the
		// transport can end before its authenticated shutdown is confirmed.
		// Missing in-memory ownership alone never proves that host stopped.
		if owner.Kind == domain.ConversationOwnerReview && s.stopOwnedProviderHost != nil {
			if journal, ok := s.store.(reviewRetirementStore); ok {
				op, found, err := journal.GetReviewChatRetirement(ctx, owner.ID)
				if err != nil {
					return err
				}
				if found {
					if op.State == "confirmed" {
						return nil
					}
					err := s.stopOwnedProviderHost(ctx, providerHostID(StartConfig{Owner: owner}), op.HostIdentity)
					if !errors.Is(err, ports.ErrChatProviderHostChanged) {
						return err
					}
					// Explicit archive may stop the owner's current replacement;
					// automatic retry never takes this unfenced fallback.
				}
			}
		}
		if owner.Kind == domain.ConversationOwnerReview {
			if s.stopProviderHost == nil {
				return ports.ErrChatRecoveryInconclusive
			}
			return s.stopProviderHost(ctx, providerHostID(StartConfig{Owner: owner}))
		}
		return nil
	}
	if err != nil {
		return err
	}
	return s.terminateOwnerController(ctx, owner, controller)
}

func (s *Service) terminateOwnerController(ctx context.Context, owner domain.ConversationOwner, controller *Controller) error {
	err := controller.Terminate(ctx)
	select {
	case <-controller.stopped:
		s.mu.Lock()
		if s.ownerControllers[owner] == controller {
			delete(s.ownerControllers, owner)
			delete(s.startConfigs, owner)
			delete(s.awakeInterrupted, owner)
			if owner.Kind == domain.ConversationOwnerSession {
				delete(s.controllers, controller.sessionID)
			}
		}
		s.mu.Unlock()
	default:
	}
	return err
}

// TerminateAll stops every owned provider on explicit desktop quit.
func (s *Service) TerminateAll(ctx context.Context) error {
	if s.sides != nil {
		s.sides.stopAll()
	}
	s.mu.RLock()
	owners := make([]domain.ConversationOwner, 0, len(s.ownerControllers))
	for owner := range s.ownerControllers {
		owners = append(owners, owner)
	}
	s.mu.RUnlock()
	errs := make(chan error, len(owners))
	var workers sync.WaitGroup
	for _, owner := range owners {
		workers.Go(func() {
			if err := s.StopForOwner(ctx, owner); err != nil {
				errs <- fmt.Errorf("stop chat owner %s/%s: %w", owner.Kind, owner.ID, err)
			}
		})
	}
	workers.Wait()
	close(errs)
	var failures []error
	for err := range errs {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

// StopAll detaches every controller for daemon replacement.
func (s *Service) StopAll(ctx context.Context) {
	if s.sides != nil {
		s.sides.stopAll()
	}
	s.mu.Lock()
	type shutdownTarget struct {
		owner      domain.ConversationOwner
		id         domain.SessionID
		controller *Controller
	}
	targets := make([]shutdownTarget, 0, len(s.ownerControllers))
	for owner, controller := range s.ownerControllers {
		targets = append(targets, shutdownTarget{owner: owner, id: controller.sessionID, controller: controller})
	}
	s.mu.Unlock()
	slices.SortFunc(targets, func(a, b shutdownTarget) int {
		return strings.Compare(string(a.owner.Kind)+":"+a.owner.ID, string(b.owner.Kind)+":"+b.owner.ID)
	})

	for _, target := range targets {
		gate := s.controllerGate(target.owner)
		// Take an uncontended gate immediately so an expired shared shutdown
		// context cannot skip Close. If Start/Stop/edit/branch already holds it,
		// wait only until the original deadline — never past ShutdownTimeout.
		if !gate.tryLock() {
			if err := gate.lock(ctx); err != nil {
				s.log.Error("failed to lock chat controller gate during shutdown", "session", target.id, "error", err)
				continue
			}
		}
		s.mu.RLock()
		current, ok := s.ownerControllers[target.owner]
		s.mu.RUnlock()
		if !ok || current != target.controller {
			gate.unlock()
			continue
		}
		if err := target.controller.Close(ctx); err != nil {
			s.log.Error("failed to close chat controller", "session", target.id, "error", err)
		}
		select {
		case <-target.controller.stopped:
			s.mu.Lock()
			if current, ok := s.ownerControllers[target.owner]; ok && current == target.controller {
				delete(s.ownerControllers, target.owner)
				delete(s.startConfigs, target.owner)
				if target.owner.Kind == domain.ConversationOwnerSession {
					delete(s.controllers, target.id)
				}
			}
			s.mu.Unlock()
		default:
		}
		gate.unlock()
	}
}

// Snapshot is the durable read model a client bootstraps from.
type Snapshot struct {
	Goal                             *domain.ConversationGoal
	Conversation                     domain.ConversationRecord
	ActiveBranch                     domain.ConversationBranch
	EditFloorSequence                int64
	NativeForkAvailableAfterSequence int64
	SessionID                        domain.SessionID
	Harness                          domain.AgentHarness
	Mode                             domain.SessionMode
	Controller                       ports.ChatControllerState
	Turns                            []domain.ConversationTurn
	Messages                         []domain.ConversationMessage
	Activities                       []domain.ConversationActivity
	BranchPoints                     []domain.ConversationBranchPoint
	BranchedFromEarlierMessage       bool
	OldestSequence                   int64
	HasMoreBefore                    bool
	// AfterSequence is the floor of a tail read, or zero for a whole page.
	AfterSequence int64
	// BatchedDeliveries links queued turns AO batched into another turn's input.
	BatchedDeliveries []domain.ConversationBatchedDelivery
	// Usage and RateLimits are current state carried on the snapshot the client
	// already polls, rather than timeline entries or a second request. Both are nil
	// until the provider has reported, so a client can tell "not known yet" from a
	// real zero.
	Usage      *domain.ConversationUsage
	RateLimits *domain.ConversationRateLimits
	// Capabilities is what this session's provider can actually do, so a client can
	// decide what to offer BEFORE offering it. Without this the only way to find out
	// is to try: a session whose harness cannot steer would still draw "Steer this
	// turn", take the press, and withdraw the control on the refusal — which reads
	// as a bug rather than as a harness difference. That matters as soon as a second
	// driver lands, and the abilities already differ per install today. Nil when no
	// controller is live, because an unstarted session's abilities are not yet known
	// and guessing them is how a control appears and then vanishes.
	Capabilities ports.ChatCapabilities
}

// SnapshotReader is the durable read the service serves snapshots from. Kept
// separate from Store so the write path and the read path can be satisfied
// independently.
type SnapshotReader interface {
	LoadConversationSnapshot(ctx context.Context, conversationID string) (ConversationRows, error)
}

// SnapshotPageReader is the production bounded-history path. It is separate from
// SnapshotReader so existing tests and recovery tools can still request a full
// snapshot explicitly.
type SnapshotPageReader interface {
	// afterSequence is a floor: rows at or below it are left out. Zero reads a whole page.
	LoadConversationSnapshotPage(ctx context.Context, conversationID string, beforeSequence, afterSequence, limit int64) (ConversationRows, error)
}

// ConversationRows is the raw durable read.
type ConversationRows = domain.ConversationSnapshot

// idleControllerState is what a session with no live controller reports. A
// session that is still starting is connecting, not stopped: nothing has
// stopped, and a client that reads "stopped" hides the composer on a session
// the user is meant to keep typing into.
func idleControllerState(record domain.SessionRecord) ports.ChatControllerState {
	if record.IsTerminated {
		return ports.ChatControllerStopped
	}
	if record.ProvisionState.IsProvisioning() {
		return ports.ChatControllerConnecting
	}
	if record.HibernatedAt != nil {
		return ports.ChatControllerHibernated
	}
	return ports.ChatControllerStopped
}

// withDispatchingTurnRunning reports the turn being dispatched as running. Its row
// stays queued until the provider binds it, but a client reads queued as "waiting
// behind other work", which is false for a message sent to an idle agent.
func withDispatchingTurnRunning(turns []domain.ConversationTurn, dispatching ...string) []domain.ConversationTurn {
	var out []domain.ConversationTurn
	for i := range turns {
		if turns[i].State != domain.TurnStateQueued || !slices.Contains(dispatching, turns[i].ID) {
			continue
		}
		if out == nil {
			out = append([]domain.ConversationTurn(nil), turns...)
		}
		out[i].State = domain.TurnStateRunning
	}
	if out == nil {
		return turns
	}
	return out
}

type snapshotPage struct {
	before, after, limit int64
}

// Snapshot reads a session's conversation.
//
// It does not require a live controller: history must remain readable after the
// agent process is gone, which is the whole point of persisting it. The
// controller state is reported separately so the client can distinguish "no
// history" from "agent not running".
func (s *Service) Snapshot(ctx context.Context, id domain.SessionID) (Snapshot, error) {
	return s.sessionSnapshot(ctx, id, nil)
}

// SnapshotPage reads one bounded timeline page. The live conversation metadata
// remains current on every page; only turns/messages/activities are windowed.
//
// A positive afterSequence reads only the tail after it; AfterSequence echoes it
// when the reader applied it.
func (s *Service) SnapshotPage(ctx context.Context, id domain.SessionID, beforeSequence, afterSequence, limit int64) (Snapshot, error) {
	return s.sessionSnapshot(ctx, id, &snapshotPage{before: beforeSequence, after: afterSequence, limit: limit})
}

func (s *Service) sessionSnapshot(ctx context.Context, id domain.SessionID, page *snapshotPage) (Snapshot, error) {
	record, err := s.requireReadableConversation(ctx, id)
	if err != nil {
		return Snapshot{}, err
	}

	if record.NeedsImportResume() {
		if page == nil {
			return s.importedSnapshot(ctx, record, 0, 100)
		}
		return s.importedSnapshot(ctx, record, page.before, page.limit)
	}

	conversation, err := s.store.ConversationForSession(ctx, id)
	if errors.Is(err, domain.ErrNoConversation) {
		return s.unboundSnapshot(ctx, record, page)
	}
	if err != nil {
		return Snapshot{}, fmt.Errorf("conversation for %s: %w", id, err)
	}

	var rows ConversationRows
	if page == nil {
		rows, err = s.reader.LoadConversationSnapshot(ctx, conversation.ID)
		if err != nil {
			return Snapshot{}, fmt.Errorf("load conversation %s: %w", conversation.ID, err)
		}
	} else {
		if s.pageReader == nil {
			// A non-production reader (normally a focused test fake) can retain the
			// old full read. Production always wires PageReader.
			return s.Snapshot(ctx, id)
		}
		rows, err = s.pageReader.LoadConversationSnapshotPage(ctx, conversation.ID, page.before, page.after, page.limit)
		if err != nil {
			return Snapshot{}, fmt.Errorf("load conversation page %s: %w", conversation.ID, err)
		}
		if source := record.Metadata.ImportSource; source != nil && source.HistoryThrough > 0 && !rows.HasMoreBefore && rows.AfterSequence == 0 {
			if rows, err = s.withImportedHistory(ctx, id, source.HistoryThrough, rows, page.before, page.limit); err != nil {
				return Snapshot{}, err
			}
		}
	}
	if conversation.Scope == domain.ConversationScopeProject {
		// A reset reuses the conversation ID. Check both the returned owner
		// and the binding after the reader's last query, since metadata and
		// timeline rows can be read on opposite sides of the rebind.
		current, err := s.store.ConversationForSession(ctx, id)
		if err != nil && !errors.Is(err, domain.ErrNoConversation) {
			return Snapshot{}, fmt.Errorf("verify conversation for %s: %w", id, err)
		}
		if err != nil || current.ID != conversation.ID || current.SessionID != id ||
			rows.Conversation.SessionID != id || rows.Conversation.ProjectID != record.ProjectID {
			return s.unboundSnapshot(ctx, record, page)
		}
	}
	waking := s.isWaking(id)
	state := idleControllerState(record)
	if waking && !record.IsTerminated && state == ports.ChatControllerStopped {
		state = ports.ChatControllerHibernated
	}
	var caps ports.ChatCapabilities
	var dispatching []string
	if controller, err := s.Controller(id); err == nil {
		dispatching = controller.DispatchingTurnIDs()
		if live := controller.State(); (record.HibernatedAt == nil && !waking) || live != ports.ChatControllerStopped {
			state = live
			caps = controller.Capabilities()
		}
		// Fast and plan mode live with the controller, not in the stored row.
		live := controller.Settings()
		rows.Conversation.Settings.FastMode, rows.Conversation.Settings.PlanMode = live.FastMode, live.PlanMode
	}
	snapshot := snapshotFromRows(rows, dispatching)
	snapshot.SessionID = id
	snapshot.Harness = record.Harness
	snapshot.Mode = domain.NormalizeSessionMode(record.Mode)
	snapshot.Controller = state
	snapshot.Capabilities = caps
	if page != nil {
		snapshot.AfterSequence = rows.AfterSequence
	} else {
		snapshot.OldestSequence, snapshot.HasMoreBefore = 0, false
	}
	return snapshot, nil
}

func (s *Service) unboundSnapshot(ctx context.Context, record domain.SessionRecord, page *snapshotPage) (Snapshot, error) {
	id := record.ID
	if record.Kind == domain.KindOrchestrator && !record.IsTerminated {
		// Retirement may have completed since the initial session read.
		current, err := s.requireReadableConversation(ctx, id)
		if err != nil {
			return Snapshot{}, err
		}
		if current.ProjectID != record.ProjectID || current.Kind != record.Kind || !current.CreatedAt.Equal(record.CreatedAt) {
			return Snapshot{}, domain.ErrNoConversation
		}
		record = current
	}
	if history, ok := s.store.(interface {
		RetiredOrchestratorHistory(context.Context, domain.SessionID, domain.ProjectID, int64, int64, int64) (ConversationRows, error)
	}); ok && record.IsTerminated && record.Kind == domain.KindOrchestrator && record.ProjectID != "" {
		var bounds snapshotPage
		if page != nil {
			bounds = *page
		}
		rows, readErr := history.RetiredOrchestratorHistory(ctx, id, record.ProjectID, bounds.before, bounds.after, bounds.limit)
		if readErr == nil {
			snapshot := snapshotFromRows(rows, nil)
			snapshot.SessionID, snapshot.Harness, snapshot.Mode = id, record.Harness, domain.SessionModeChat
			snapshot.Controller = ports.ChatControllerStopped
			snapshot.AfterSequence = rows.AfterSequence
			return snapshot, nil
		}
		if !errors.Is(readErr, domain.ErrNoConversation) {
			return Snapshot{}, readErr
		}
	}
	// A chat session has no conversation until its controller first starts.
	// That is an empty conversation, not a failure — returning an error here
	// would make a brand-new session look broken.
	return Snapshot{
		SessionID:  id,
		Harness:    record.Harness,
		Mode:       domain.NormalizeSessionMode(record.Mode),
		Controller: idleControllerState(record),
	}, nil
}

func snapshotFromRows(rows ConversationRows, dispatching []string) Snapshot {
	return Snapshot{
		Conversation:                     rows.Conversation,
		Goal:                             rows.Goal,
		ActiveBranch:                     rows.ActiveBranch,
		EditFloorSequence:                rows.EditFloorSequence,
		NativeForkAvailableAfterSequence: rows.NativeForkAvailableAfterSequence,
		Turns:                            withDispatchingTurnRunning(rows.Turns, dispatching...),
		Messages:                         rows.Messages,
		Activities:                       rows.Activities,
		BranchPoints:                     rows.BranchPoints,
		BranchedFromEarlierMessage:       rows.BranchedFromEarlierMessage,
		OldestSequence:                   rows.OldestSequence,
		HasMoreBefore:                    rows.HasMoreBefore,
		BatchedDeliveries:                rows.BatchedDeliveries,
		Usage:                            rows.Conversation.Usage,
		RateLimits:                       rows.Conversation.RateLimits,
	}
}

// SnapshotForReview reads a reviewer-owned chat narrative without treating the
// reviewer row as an AO session.
func (s *Service) SnapshotForReview(ctx context.Context, reviewID string) (Snapshot, error) {
	return s.reviewSnapshot(ctx, reviewID, nil)
}

// SnapshotPageForReview returns a paginated snapshot of a reviewer-owned chat.
func (s *Service) SnapshotPageForReview(ctx context.Context, reviewID string, beforeSequence, limit int64) (Snapshot, error) {
	if s.pageReader == nil {
		return s.SnapshotForReview(ctx, reviewID)
	}
	return s.reviewSnapshot(ctx, reviewID, &snapshotPage{before: beforeSequence, limit: limit})
}

func (s *Service) reviewSnapshot(ctx context.Context, reviewID string, page *snapshotPage) (Snapshot, error) {
	store, ok := s.store.(reviewerConversationStore)
	if !ok {
		return Snapshot{}, errors.New("reviewer conversation store is unavailable")
	}
	review, found, err := store.GetReviewByID(ctx, reviewID)
	if err != nil {
		return Snapshot{}, err
	}
	if !found {
		return Snapshot{}, ports.ErrSessionNotFound
	}
	if review.InterfaceMode != domain.ReviewerInterfaceChat {
		return Snapshot{}, ErrNotChatMode
	}
	conversation, err := store.ConversationForReview(ctx, reviewID)
	if errors.Is(err, domain.ErrNoConversation) {
		if page != nil {
			return s.SnapshotForReview(ctx, reviewID)
		}
		return Snapshot{SessionID: review.SessionID, Harness: domain.AgentHarness(review.Harness), Mode: domain.SessionModeChat, Controller: ports.ChatControllerStopped}, nil
	}
	if err != nil {
		return Snapshot{}, err
	}
	var rows ConversationRows
	if page == nil {
		rows, err = s.reader.LoadConversationSnapshot(ctx, conversation.ID)
	} else {
		rows, err = s.pageReader.LoadConversationSnapshotPage(ctx, conversation.ID, page.before, 0, page.limit)
	}
	if err != nil {
		return Snapshot{}, err
	}
	state := ports.ChatControllerStopped
	var caps ports.ChatCapabilities
	var dispatching []string
	if controller, err := s.ControllerForOwner(domain.ReviewConversationOwner(review.ID)); err == nil {
		state, caps = controller.State(), controller.Capabilities()
		dispatching = controller.DispatchingTurnIDs()
	}
	snapshot := snapshotFromRows(rows, dispatching)
	snapshot.SessionID = review.SessionID
	snapshot.Harness = domain.AgentHarness(review.Harness)
	snapshot.Mode = domain.SessionModeChat
	snapshot.Controller = state
	snapshot.Capabilities = caps
	return snapshot, nil
}

// SnapshotReaderFunc adapts a plain function to SnapshotReader.
type SnapshotReaderFunc func(ctx context.Context, conversationID string) (ConversationRows, error)

// LoadConversationSnapshot satisfies SnapshotReader.
func (f SnapshotReaderFunc) LoadConversationSnapshot(
	ctx context.Context,
	conversationID string,
) (ConversationRows, error) {
	return f(ctx, conversationID)
}

// SnapshotPageReaderFunc adapts a function to SnapshotPageReader.
type SnapshotPageReaderFunc func(ctx context.Context, conversationID string, beforeSequence, afterSequence, limit int64) (ConversationRows, error)

// LoadConversationSnapshotPage satisfies SnapshotPageReader.
func (f SnapshotPageReaderFunc) LoadConversationSnapshotPage(
	ctx context.Context,
	conversationID string,
	beforeSequence, afterSequence, limit int64,
) (ConversationRows, error) {
	return f(ctx, conversationID, beforeSequence, afterSequence, limit)
}

/* ---- session_manager.ChatLauncher ---------------------------------------- */

// The methods below let the session manager launch a chat controller during spawn
// without importing this package's config types. They are deliberately narrow:
// the manager decides when, this package decides how.

// SupportsChat reports whether a harness has a Chat driver at all, without
// probing the local install. Use it to decide whether Chat is even offerable.
func (s *Service) SupportsChat(harness domain.AgentHarness) bool {
	return s.drivers.SupportsChat(harness)
}

// PreflightChat reports whether a harness can start in chat mode right now.
//
// Called before any durable state exists, so an unsupported request costs nothing
// — no terminated orphan row, no wasted worktree. It never downgrades to TUI:
// that would put the user in a terminal they did not ask for.
func (s *Service) PreflightChat(
	ctx context.Context,
	harness domain.AgentHarness,
	permissions ports.PermissionMode,
) error {
	driver, err := s.drivers.Driver(harness)
	if err != nil {
		return fmt.Errorf("%w: %s has no chat driver", ports.ErrChatUnsupported, harness)
	}
	caps, err := s.driverCapabilities(ctx, harness, driver)
	if err != nil {
		return err
	}
	return chatAdmissionError(driver, harness, caps, permissions)
}

// PermissionModes lists, strictest first, the permission modes harness can run a
// chat in: the ones its capabilities admit (Pi cannot ask, so only bypass) and
// its agent accepts. It starts nothing.
func (s *Service) PermissionModes(ctx context.Context, harness domain.AgentHarness) ([]ports.PermissionMode, error) {
	modes, _, err := s.permissionModes(ctx, harness, false)
	return modes, err
}

// UnattendedCapabilities checks both permitted modes and verified conversation
// transfer in one fresh probe of the configured driver.
func (s *Service) UnattendedCapabilities(ctx context.Context, harness domain.AgentHarness) ([]ports.PermissionMode, ports.UnattendedChatCapabilities, error) {
	return s.permissionModes(ctx, harness, true)
}

func (s *Service) permissionModes(ctx context.Context, harness domain.AgentHarness, unattended bool) ([]ports.PermissionMode, ports.UnattendedChatCapabilities, error) {
	driver, err := s.drivers.Driver(harness)
	if err != nil {
		return nil, ports.UnattendedChatCapabilities{}, fmt.Errorf("%w: %s has no chat driver", ports.ErrChatUnsupported, harness)
	}
	// A saved schedule can outlive a CLI replacement or policy change.
	// Re-probe without changing the interactive catalog's cache lifetime.
	var caps ports.ChatCapabilities
	if unattended {
		caps, err = driver.Probe(ctx)
	} else {
		caps, err = s.driverCapabilities(ctx, harness, driver)
	}
	if err != nil {
		return nil, ports.UnattendedChatCapabilities{}, err
	}
	checker, _ := driver.(ports.ChatPermissionModeChecker)
	var modes []ports.PermissionMode
	for _, mode := range ports.PermissionModesStrictestFirst {
		if unattended && !unattendedPolicy(harness, mode, caps) {
			continue
		}
		if len(ports.MissingCapabilitiesForPermissions(caps, mode)) == 0 && (checker == nil || checker.SupportsPermissionMode(mode)) {
			modes = append(modes, mode)
		}
	}
	continuation := checkpointCapable(driver, caps)
	return modes, ports.UnattendedChatCapabilities{ContinueConversation: continuation, CompactAfterSuccess: continuation && caps.Has(ports.ChatCapabilityCompaction)}, nil
}

// chatAdmissionError keeps preflight and controller admission on the same
// transport floor and provider-native permission contract.
func chatAdmissionError(driver ports.ChatDriver, harness domain.AgentHarness, caps ports.ChatCapabilities, permissions ports.PermissionMode) error {
	if err := capabilityAdmissionError(harness, caps, permissions); err != nil {
		return err
	}
	if checker, ok := driver.(ports.ChatPermissionModeChecker); ok && !checker.SupportsPermissionMode(ports.NormalizePermissionMode(permissions)) {
		return fmt.Errorf("%w: %s cannot run with %q", ports.ErrChatPermissionModeUnsupported, harness, permissions)
	}
	return nil
}

// PreflightChatWithEnv checks the task's native prerequisites separately from
// cached global capabilities, before the session manager allocates durable state.
func (s *Service) PreflightChatWithEnv(
	ctx context.Context,
	harness domain.AgentHarness,
	permissions ports.PermissionMode,
	env map[string]string,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	driver, err := s.drivers.Driver(harness)
	if err != nil {
		return fmt.Errorf("%w: %s has no chat driver", ports.ErrChatUnsupported, harness)
	}
	if validator, ok := driver.(ports.ChatEnvironmentValidator); ok {
		if err := validator.ValidateEnvironment(ctx, env); err != nil {
			return err
		}
	}
	return s.PreflightChat(ctx, harness, permissions)
}

func capabilityAdmissionError(
	harness domain.AgentHarness,
	caps ports.ChatCapabilities,
	permissions ports.PermissionMode,
) error {
	missing := ports.MissingCapabilitiesForPermissions(caps, permissions)
	if len(missing) == 0 {
		return nil
	}
	var allowed []ports.PermissionMode
	if ports.NormalizePermissionMode(permissions) != ports.PermissionModeBypassPermissions &&
		len(ports.MissingCapabilitiesForPermissions(caps, ports.PermissionModeBypassPermissions)) == 0 {
		allowed = []ports.PermissionMode{ports.PermissionModeBypassPermissions}
	}
	return &ports.ChatCapabilityError{
		Harness:                harness,
		Missing:                append([]ports.ChatCapability(nil), missing...),
		AllowedPermissionModes: allowed,
	}
}

// ChatUnavailable maps each of harnesses whose chat adapter is missing to the
// reason. It starts nothing, so it is cheap enough for a picker to ask.
func (s *Service) ChatUnavailable(ctx context.Context, harnesses []domain.AgentHarness) map[domain.AgentHarness]string {
	out := map[domain.AgentHarness]string{}
	for _, harness := range harnesses {
		driver, err := s.drivers.Driver(harness)
		if err != nil {
			continue
		}
		if checker, ok := driver.(ports.ChatInstallChecker); ok {
			if err := checker.CheckChatInstall(ctx); err != nil {
				out[harness] = err.Error()
			}
		}
	}
	return out
}

// branchProviderRebinder moves a branch that never had a turn to a new
// provider conversation.
type branchProviderRebinder interface {
	RebindUnansweredBranchProvider(ctx context.Context, conversationID, branchID, previous, provider string) error
}

// rebindBranchOnReady wraps ready so a committed fresh start also rebinds the
// branch that named the conversation the provider never saved.
func (s *Service) rebindBranchOnReady(
	ctx context.Context,
	ready func(StartResult) (ControllerCommit, error),
	conversationID, branchID, previous string,
) func(StartResult) (ControllerCommit, error) {
	return func(started StartResult) (ControllerCommit, error) {
		commit := ControllerCommit{Conversation: started.Conversation}
		if ready != nil {
			var err error
			if commit, err = ready(started); err != nil {
				return commit, err
			}
		}
		if rebinder, ok := s.store.(branchProviderRebinder); ok {
			if err := rebinder.RebindUnansweredBranchProvider(context.WithoutCancel(ctx), conversationID, branchID, previous, started.ProviderConversationID); err != nil {
				s.log.Warn("rebind unanswered switch branch", "branch", branchID, "error", err)
			}
		}
		return commit, nil
	}
}

// withHandoffNote adds a switch's handoff note to the agent's system prompt. A
// branch keeps its note for life, so every launch on it passes the note again.
// forkHandoffNoteKeeper stores the note a text-handoff fork's agent starts
// with on the branch it runs on.
type forkHandoffNoteKeeper interface {
	SetConversationBranchHandoffNote(ctx context.Context, conversationID, branchID, note string) error
}

func withHandoffNote(systemPrompt, note string) string {
	if note == "" {
		return systemPrompt
	}
	return strings.TrimSpace(strings.TrimSpace(systemPrompt) + "\n\nAO provider handoff context:\n\n" + note)
}

// branchUnanswered reports a branch whose agent never had a turn, so its
// provider may never have saved the conversation: one a switch opened (its
// handoff note holds the context), or a provider boundary the session reserved
// for itself, as a replacement orchestrator's first start does over inherited
// project history. Resuming it would fail forever; it can start fresh.
func (s *Service) branchUnanswered(ctx context.Context, session domain.SessionID, conversationID string, branch domain.ConversationBranch) bool {
	switchBranch := branch.Strategy == domain.ConversationBranchStrategyApproximateContext && branch.HandoffNote != ""
	ownBoundary := branch.ParentBranchID != "" && branch.SessionID == session
	if s.reader == nil || !switchBranch && !ownBoundary {
		return false
	}
	rows, err := s.reader.LoadConversationSnapshot(ctx, conversationID)
	if err != nil {
		return false
	}
	for _, turn := range rows.Turns {
		if turn.BranchID == branch.ID {
			return false
		}
	}
	return true
}

// PrewarmChat runs PreflightChat's capability probe in the background so a
// later switch to harness finds it cached: the probe's throwaway provider
// process (up to ~1.3s) otherwise lands on the switch. Failures are not
// cached, so a later switch still reports them. One check per harness runs at a time.
func (s *Service) PrewarmChat(harness domain.AgentHarness) {
	driver, err := s.drivers.Driver(harness)
	if err != nil {
		return
	}
	if _, running := s.prewarming.LoadOrStore(harness, struct{}{}); running {
		return
	}
	go func() {
		defer s.prewarming.Delete(harness)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = s.driverCapabilities(ctx, harness, driver)
	}()
}

// driverCapabilities performs the provider capability probe once per harness for
// the lifetime of this service. Reconciliation can resume many sessions using
// the same provider; launching a throwaway provider process for every one makes
// startup scale with twice the number of sessions. Only successful probes are
// cached, so a repaired install can be retried without a daemon restart. The raw
// capabilities are cached because admission depends on each session's requested
// permission mode.
func (s *Service) driverCapabilities(
	ctx context.Context,
	harness domain.AgentHarness,
	driver ports.ChatDriver,
) (ports.ChatCapabilities, error) {
	s.probeMu.Lock()
	defer s.probeMu.Unlock()
	if caps, ok := s.probed[harness]; ok {
		return caps, nil
	}
	caps, err := driver.Probe(ctx)
	if err != nil {
		return nil, err
	}
	s.probed[harness] = caps
	return caps, nil
}

// StartChat launches the controller for a freshly created session.
func (s *Service) StartChat(ctx context.Context, cfg StartConfig) (StartResult, error) {
	controller, err := s.Start(ctx, cfg)
	if err != nil {
		return StartResult{}, err
	}
	return controllerStartResult(controller, nil, nil), nil
}

// StartResult is the durable outcome of a launch.
type StartResult = ports.ChatControllerStarted

// StartChatTurn delivers the initial prompt as a normal turn.
//
// It goes through the controller rather than the mode-gated Send, because the
// session row is still being written when spawn calls this: reading the persisted
// mode here would race the write that sets it.
func (s *Service) StartChatTurn(ctx context.Context, id domain.SessionID, text string) (string, error) {
	controller, err := s.Controller(id)
	if err != nil {
		return "", err
	}
	turn, err := controller.Send(ctx, ports.ChatUserMessage{
		Text: text,
		// The initial prompt is the user's task brief. Origin records who AUTHORED
		// a message, not who delivered it — the daemon carrying it to the provider
		// no more makes it the daemon's message than the network makes it the
		// network's. Attributing it to the daemon rendered the user's own request
		// as a system notice.
		Origin: domain.MessageOriginHuman,
	})
	if err != nil {
		return "", err
	}
	return turn.ID, nil
}

// ErrModelsUnsupported reports a driver whose provider cannot enumerate models.
// Distinct from an empty list: "this agent does not offer a choice" is a different
// answer for a client to render than "you have no models available".
var ErrModelsUnsupported = errors.New("chat driver cannot list models")

// ErrConfigOptionsUnsupported reports a conversation whose provider does not
// advertise live session controls. This is an ordinary capability answer: native
// drivers can continue using AO's model/settings surface.
var ErrConfigOptionsUnsupported = errors.New("chat driver has no session config options")

// Models reports what the provider offers for this session, plus what is selected.
//
// Read from the live conversation rather than a table in AO: models are added,
// renamed, hidden per account and gated by entitlement the provider knows about.
func (s *Service) Models(ctx context.Context, id domain.SessionID) ([]ports.ChatModel, domain.ConversationSettings, error) {
	controller, _, release, err := s.readingController(ctx, id)
	if err != nil {
		return nil, domain.ConversationSettings{}, err
	}
	defer release()
	return listModels(ctx, controller)
}

// ModelsForOwner reads the catalog from the owner-specific provider.
func (s *Service) ModelsForOwner(ctx context.Context, owner domain.ConversationOwner) ([]ports.ChatModel, domain.ConversationSettings, error) {
	controller, err := s.ControllerForOwner(owner)
	if err != nil {
		return nil, domain.ConversationSettings{}, err
	}
	return listModels(ctx, controller)
}

func listModels(ctx context.Context, controller *Controller) ([]ports.ChatModel, domain.ConversationSettings, error) {
	lister, ok := controller.conv.(ports.ChatModelLister)
	if !ok {
		return nil, controller.Settings(), ErrModelsUnsupported
	}
	models, err := lister.ListModels(ctx)
	if err != nil {
		return nil, controller.Settings(), err
	}
	return models, controller.Settings(), nil
}

// ConfigOptions reports the provider's live session controls. Unlike AO's
// durable turn settings, these are provider-owned session state and are read from
// the connected conversation so model entitlements and model-dependent choices
// cannot go stale in an AO table.
func (s *Service) ConfigOptions(ctx context.Context, id domain.SessionID) ([]ports.ChatConfigOption, error) {
	controller, record, release, err := s.readingController(ctx, id)
	if err != nil {
		return nil, err
	}
	defer release()
	configurer, ok := controller.conv.(ports.ChatConfigOptionController)
	if !ok {
		return nil, ErrConfigOptionsUnsupported
	}
	controller.configMu.Lock()
	defer controller.configMu.Unlock()
	options, err := configurer.ListConfigOptions(ctx)
	return controller.displayConfigOptions(permissionConfigOptions(record.Harness, options)), err
}

// SetConfigOption applies one provider-advertised value and returns the complete
// post-change catalog. Callers replace their list because changing the model can
// add or remove effort, fast-mode, and other dependent controls.
func (s *Service) SetConfigOption(
	ctx context.Context,
	id domain.SessionID,
	configID string,
	value ports.ChatConfigOptionValue,
) ([]ports.ChatConfigOption, error) {
	record, err := s.requireChatSession(ctx, id)
	if err != nil {
		return nil, err
	}
	controller, release, err := s.workingController(ctx, id)
	if err != nil {
		return nil, err
	}
	defer release()
	if configID == "mode" {
		controller.sendMu.Lock()
		defer controller.sendMu.Unlock()
	}
	controller.configMu.Lock()
	defer controller.configMu.Unlock()
	if controller.handoffActive() {
		return nil, ErrControllerHandoff
	}
	if controller.approvalBlocked {
		if configID != "mode" || value.Boolean != nil {
			return nil, ErrApprovalUnconfirmed
		}
		return s.confirmBlockedPermission(ctx, controller, record, value.Select)
	}
	return s.setConfigOptionLocked(ctx, record, controller, configID, value, false)
}

func (s *Service) setConfigOptionLocked(ctx context.Context, record domain.SessionRecord, controller *Controller, configID string, value ports.ChatConfigOptionValue, modelEffortOnly bool) ([]ports.ChatConfigOption, error) {
	if record.AutomationInvocation {
		return nil, ErrApprovalChanged
	}
	id := record.ID
	configurer, ok := controller.conv.(ports.ChatConfigOptionController)
	if !ok {
		return nil, ErrConfigOptionsUnsupported
	}
	previous := controller.Settings()
	// DSH's validated native contract names its route option "model". Refuse
	// before mutating the provider as well as before saving AO settings.
	if controller.fullTransferModel != "" && configID == "model" && value.Select != controller.fullTransferModel {
		return nil, ErrFullTransferModelFixed
	}
	options, err := configurer.SetConfigOption(ctx, configID, value)
	if err != nil {
		return nil, err
	}
	rebuilt := len(options) != 0
	if !rebuilt {
		if listed, listErr := configurer.ListConfigOptions(ctx); listErr == nil {
			options = listed
		}
	}
	if configID == "model" {
		controller.unconfirmedEfforts = nil
		if !rebuilt {
			efforts := effortSelectors(options)
			// ACP may already have received the authoritative replacement
			// over session/update before the setter returned.
			if len(efforts) > 0 && value.Select != "" {
				rebuilt = !slices.ContainsFunc(efforts, func(o ports.ChatConfigOption) bool { return o.EffortModel != value.Select })
				if !rebuilt {
					controller.unconfirmedEfforts = efforts
				}
			}
		}
	}
	settings := previous
	if modelEffortOnly {
		settings, err = confirmedSelection(previous, options, configID, value.Select, rebuilt)
		if err != nil {
			return nil, err
		}
	}
	options = permissionConfigOptions(record.Harness, options)
	// Codex's provider options own only thread preferences such as Daybreak.
	// Its model and effort remain AO turn settings; an absent effort control
	// must not clear the user's choice when a thread preference changes.
	if !modelEffortOnly && (record.Harness != domain.HarnessCodex || configID != "daybreak") {
		settings, _ = settingsFromConfigOptions(previous, options)
		// A legacy ACP relay can replay the setup mode on reattachment.
		// Only a mode selection may replace the explicit dispatch policy.
		if configID != "mode" {
			settings.ApprovalMode = previous.ApprovalMode
		}
	}
	if record.Harness == domain.HarnessClaudeCode {
		// Provider-owned defaults stay implicit so future Claude defaults still apply.
		if settings.Model == "default" {
			settings.Model = ""
		}
		if settings.ReasoningEffort == "default" {
			settings.ReasoningEffort = ""
		}
	}
	if isOpenCodeHarness(record.Harness) && configID == "mode" {
		for _, option := range options {
			if option.ID == "mode" {
				settings.OpenCodeMode = option.Current.Select
			}
		}
	}
	if settings != previous {
		if err := controller.SetSettings(ctx, settings); err != nil {
			return nil, err
		}
		// The config-options route is how provider-owned pickers (e.g. Claude
		// Code's model menu) change the model; it must persist the pick the same
		// way the turn-settings route does.
		s.persistPickedModel(id, previous, settings)
	}
	if modelEffortOnly && configID == "model" && !rebuilt {
		// The provider accepted the model but did not confirm its new effort list.
		return nil, ErrModelEffortChanged
	}
	return controller.displayConfigOptions(options), nil
}

func isOpenCodeHarness(harness domain.AgentHarness) bool {
	return harness == domain.HarnessOpenCodeV2
}

// Restore the provider-owned choice before publishing a controller. A rejected
// Plan restore must not silently leave a usable controller in Build mode.
func restoreOpenCodeMode(ctx context.Context, conv ports.ChatConversation, mode string) error {
	configurer, ok := conv.(ports.ChatConfigOptionController)
	if !ok {
		return fmt.Errorf("restore OpenCode mode %q: %w", mode, ErrConfigOptionsUnsupported)
	}
	options, err := configurer.SetConfigOption(ctx, "mode", ports.ChatConfigOptionValue{Select: mode})
	if err != nil {
		return fmt.Errorf("restore OpenCode mode %q: %w", mode, err)
	}
	for _, option := range options {
		if option.ID == "mode" && option.Current.Select == mode {
			return nil
		}
	}
	return fmt.Errorf("restore OpenCode mode %q: provider did not confirm selected mode", mode)
}

func settingsFromConfigOptions(
	settings domain.ConversationSettings,
	options []ports.ChatConfigOption,
) (domain.ConversationSettings, bool) {
	next := settings
	hasEffort := false
	for _, option := range options {
		for _, choice := range option.Choices {
			if choice.Value == option.Current.Select && choice.PermissionMode != "" {
				next.ApprovalMode = choice.PermissionMode
			}
		}
		switch {
		case option.ID == "model" || option.Category == "model":
			if option.Current.Select != "" {
				next.Model = option.Current.Select
			}
		case option.ID == "effort" || option.Category == "thought_level":
			hasEffort = true
			next.ReasoningEffort = option.Current.Select
		}
	}
	if !hasEffort {
		next.ReasoningEffort = ""
	}
	return next, next != settings
}

// Compact asks the provider to summarize earlier history and reclaim context.
//
// Why this exists at all: every turn re-sends the whole conversation, so context
// fills on its own and a long conversation eventually cannot accept another turn.
// Compaction is the difference between a session that works for an hour and one
// that works for a day.
//
// The result reports what is about to be reclaimed, not what was. The provider
// accepts the request immediately and does the work as its own turn over the next
// ten seconds or so; the settled figures arrive on the timeline as a compaction
// entry.
func (s *Service) Compact(ctx context.Context, id domain.SessionID) (ports.ChatCompactionResult, error) {
	return s.CompactOnBranch(ctx, id, nil)
}

// CompactOnBranch verifies a client-supplied target at dispatch. Existing
// callers without a branch confirmation request the current branch.
func (s *Service) CompactOnBranch(ctx context.Context, id domain.SessionID, expected *CompactionTarget) (ports.ChatCompactionResult, error) {
	controller, release, err := s.workingController(ctx, id)
	if err != nil {
		return ports.ChatCompactionResult{}, err
	}
	defer release()
	return controller.compact(ctx, expected)
}

// CompactForOwner reclaims context in the selected owner's live conversation.
func (s *Service) CompactForOwner(ctx context.Context, owner domain.ConversationOwner) (ports.ChatCompactionResult, error) {
	controller, err := s.ControllerForOwner(owner)
	if err != nil {
		return ports.ChatCompactionResult{}, err
	}
	return controller.Compact(ctx)
}

// ReloadMCPServers restarts the provider's tool servers for this session.
//
// The failure it addresses is not the agent's. An MCP server that fails to start
// stays failed for the life of the provider process, so a session loses a tool for
// good and the only other way back is to throw the conversation away. Same for a
// server whose config changed on disk, or one whose auth expired: the agent has no
// way to notice and nothing it can do about it.
//
// It returns the servers' state so a caller sees the outcome without polling,
// though the provider's own startup notifications remain the authoritative report
// and land on the conversation regardless of who asked.
func (s *Service) ReloadMCPServers(
	ctx context.Context,
	id domain.SessionID,
) ([]domain.ConversationMCPServer, error) {
	controller, release, err := s.workingController(ctx, id)
	if err != nil {
		return nil, err
	}
	defer release()
	return controller.ReloadMCPServers(ctx)
}

// RetryTurn re-dispatches a failed turn's durable prompt as a new turn.
// The content is loaded from AO's own rows, never from the caller, so the daemon
// owns what gets sent again. The current next-turn settings apply.
func (s *Service) RetryTurn(
	ctx context.Context,
	id domain.SessionID,
	turnID string,
) (domain.ConversationTurn, error) {
	return s.retryTurn(ctx, id, turnID, false)
}

func (s *Service) retryTurn(ctx context.Context, id domain.SessionID, turnID string, autoResume bool) (domain.ConversationTurn, error) {
	controller, release, err := s.workingController(ctx, id)
	if err != nil {
		return domain.ConversationTurn{}, err
	}
	defer release()
	var result domain.ConversationTurn
	if autoResume {
		result, err = controller.retryUsageLimitTurn(ctx, turnID)
	} else {
		result, err = controller.RetryTurn(ctx, turnID)
	}
	if err != nil {
		return domain.ConversationTurn{}, err
	}
	return result, nil
}

// SetTurnSettings records the provider choices for this session's next turn.
//
// Applied per turn, so nothing restarts: the running turn keeps whatever it was
// dispatched with, and the choice takes effect on the next one.
func (s *Service) SetTurnSettings(
	ctx context.Context,
	id domain.SessionID,
	settings domain.ConversationSettings,
) (domain.ConversationSettings, error) {
	return s.updateTurnSettings(ctx, id, settings, false)
}

// SetTurnSettingsPreservingApproval accepts Desktop edits based on an older
// snapshot without reapplying the snapshot's policy over a later phone choice.
func (s *Service) SetTurnSettingsPreservingApproval(ctx context.Context, id domain.SessionID, settings domain.ConversationSettings) (domain.ConversationSettings, error) {
	return s.updateTurnSettings(ctx, id, settings, true)
}

func (s *Service) updateTurnSettings(ctx context.Context, id domain.SessionID, settings domain.ConversationSettings, preserveApproval bool) (domain.ConversationSettings, error) {
	if _, err := s.requireChatSession(ctx, id); err != nil {
		return domain.ConversationSettings{}, err
	}
	controller, release, err := s.workingController(ctx, id)
	if err != nil {
		return domain.ConversationSettings{}, err
	}
	defer release()
	return s.setTurnSettings(ctx, controller, domain.SessionConversationOwner(id), settings, preserveApproval)
}

// ErrReviewerPermissionsFixed rejects changes to unattended reviewer approval policy.
var ErrReviewerPermissionsFixed = errors.New("reviewer approval permissions are fixed")

// SetTurnSettingsForOwner records choices without changing another owner's settings.
func (s *Service) SetTurnSettingsForOwner(ctx context.Context, owner domain.ConversationOwner, settings domain.ConversationSettings) (domain.ConversationSettings, error) {
	controller, err := s.ControllerForOwner(owner)
	if err != nil {
		return domain.ConversationSettings{}, err
	}
	// A model-only reviewer edit must retain the fixed policy under the
	// same settings lock. An explicit different policy still fails.
	return s.setTurnSettings(ctx, controller, owner, settings, owner.Kind == domain.ConversationOwnerReview && settings.ApprovalMode == "")
}

func (s *Service) setTurnSettings(ctx context.Context, controller *Controller, owner domain.ConversationOwner, settings domain.ConversationSettings, preserveApproval bool) (domain.ConversationSettings, error) {
	controller.configMu.Lock()
	defer controller.configMu.Unlock()
	if controller.handoffActive() {
		return domain.ConversationSettings{}, ErrControllerHandoff
	}
	if controller.approvalBlocked {
		return domain.ConversationSettings{}, ErrApprovalUnconfirmed
	}
	// The turn-settings endpoint does not own provider session mode choices.
	previous := controller.Settings()
	if preserveApproval {
		settings.ApprovalMode = previous.ApprovalMode
	}
	if owner.Kind == domain.ConversationOwnerReview && settings.ApprovalMode != previous.ApprovalMode {
		return domain.ConversationSettings{}, ErrReviewerPermissionsFixed
	}
	settings.OpenCodeMode = previous.OpenCodeMode
	if err := controller.SetSettings(ctx, settings); err != nil {
		return domain.ConversationSettings{}, err
	}
	if owner.Kind == domain.ConversationOwnerSession {
		s.persistPickedModel(domain.SessionID(owner.ID), previous, settings)
	}
	return controller.Settings(), nil
}

// persistPickedModel keeps session metadata in sync with the Chat model choice,
// including clearing an override before a later TUI rebuild.
func (s *Service) persistPickedModel(id domain.SessionID, previous, next domain.ConversationSettings) {
	model := strings.TrimSpace(next.Model)
	if model == strings.TrimSpace(previous.Model) || s.onModelChanged == nil {
		return
	}
	s.onModelChanged(id, model)
}

// RelayChatTurn delivers a message AO is carrying for someone else.
//
// Origin is automation, not human: `ao send` and an orchestrator writing to a
// worker are AO acting on the user's instructions, and the timeline attributes
// them so rather than passing them off as something the user typed here. The
// distinction is durable and structural — a reader must not have to infer it
// from a text prefix.
//
// Delivery follows the same rules as any other send: a message arriving mid-turn
// queues instead of racing the running turn.
func (s *Service) RelayChatTurn(ctx context.Context, id domain.SessionID, text string) (string, error) {
	return s.relayChatTurn(ctx, id, text, "", ports.MessageDeliveryOptions{})
}

// RelayChatTurnWithID is RelayChatTurn with a durable caller-supplied
// idempotency key. Interface-transition outbox retries use it so a crash after
// provider acceptance but before the outbox acknowledgement cannot create a
// duplicate Chat turn.
func (s *Service) RelayChatTurnWithID(
	ctx context.Context,
	id domain.SessionID,
	text, clientMessageID string,
) (string, error) {
	return s.relayChatTurn(ctx, id, text, clientMessageID, ports.MessageDeliveryOptions{})
}

// RelayUserAuthoredChatTurn delivers user-written content through AO's relay
// path without changing its automation delivery attribution.
func (s *Service) RelayUserAuthoredChatTurn(ctx context.Context, id domain.SessionID, text string) (string, error) {
	return s.relayChatTurn(ctx, id, text, "", ports.MessageDeliveryOptions{AuthoredByUser: true})
}

func (s *Service) relayChatTurn(
	ctx context.Context,
	id domain.SessionID,
	text, clientMessageID string,
	options ports.MessageDeliveryOptions,
) (string, error) {
	msg := s.resolveSteerSender(ctx, ports.ChatUserMessage{
		Text: text, ClientMessageID: clientMessageID,
		Purpose: options.Purpose, MessageMetadata: options.MessageMetadata, SenderSessionID: options.SenderSessionID, InteractionAt: options.InteractionAt,
		Origin: domain.MessageOriginAutomation, AuthoredByUser: options.AuthoredByUser,
	})
	if options.WorkflowOpening {
		msg.WorkflowOpening = true
		msg.Origin = domain.MessageOriginHuman
	}
	msg = s.resolveMessageMetadata(ctx, id, msg)
	// A relay never wakes a sleeping session inline: it queues and wakes in the
	// background, as a user's send does. Waking here would hold the caller
	// through the provider start, and a caller holding the session's input
	// lease (a lifecycle nudge) deadlocks with the resume, which waits for that
	// lease to drain.
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		record, err := s.requireChatSession(ctx, id)
		if err != nil {
			return "", err
		}
		// Coordination owns tracked launches. Keep the automation origin,
		// caller metadata and original work key on the reserved first turn.
		if request, ok := domain.CoordinationWorkID(clientMessageID); ok && record.WorkflowRef != "" && record.ClientRequestID == clientMessageID && options.MessageMetadata != nil && options.MessageMetadata.RequestID == request {
			msg.WorkflowOpening = true
		}
		if record.HibernatedAt != nil {
			turn, err := s.queueWithoutController(ctx, record, msg, false)
			if err == nil {
				if turn.ID != "" {
					s.startBackgroundWake(id)
				}
				return turn.ID, nil
			}
			if !errors.Is(err, ErrNotProvisioning) {
				return "", err
			}
			// The store refused a stale queue append: the session woke after the
			// read, so its controller takes the message.
		}
		controller, release, err := s.admitController(ctx, id, false)
		if errors.Is(err, errAsleep) {
			// Hibernation finished after the read: queue it after all.
			continue
		}
		if options.WorkflowOpening && errors.Is(err, ErrNoController) {
			return "", errors.Join(ports.ErrWorkflowOpeningDeferred, err)
		}
		if err != nil {
			return "", err
		}
		turn, err := controller.Send(ctx, msg)
		release()
		if err != nil {
			return "", err
		}
		return turn.ID, nil
	}
}

// RelaySessionChatTurn preserves cooperative sender identity and automation origin.
func (s *Service) RelaySessionChatTurn(ctx context.Context, id domain.SessionID, text, clientMessageID string, options ports.MessageDeliveryOptions) (string, error) {
	return s.relayChatTurn(ctx, id, text, clientMessageID, options)
}

// StopChat releases a session's controller.
func (s *Service) StopChat(ctx context.Context, id domain.SessionID) error {
	return s.Stop(ctx, id)
}

// permissionConfigOptions annotates only provider controls whose semantics are
// known. In particular, plan and dontAsk are not AO approval policies.
func permissionConfigOptions(harness domain.AgentHarness, options []ports.ChatConfigOption) []ports.ChatConfigOption {
	out := append([]ports.ChatConfigOption(nil), options...)
	for i := range out {
		out[i].Choices = append([]ports.ChatConfigOptionChoice(nil), out[i].Choices...)
		for j := range out[i].Choices {
			choice := &out[i].Choices[j]
			choice.PermissionMode = ""
			if out[i].ID != "mode" {
				continue
			}
			switch harness {
			case domain.HarnessClaudeCode:
				switch choice.Value {
				case "manual", "default":
					choice.PermissionMode = domain.PermissionModeDefault
				case "acceptEdits":
					choice.PermissionMode = domain.PermissionModeAcceptEdits
				case "auto":
					choice.PermissionMode = domain.PermissionModeAuto
				case "bypassPermissions":
					choice.PermissionMode = domain.PermissionModeBypassPermissions
				}
			case domain.HarnessOpenCodeV2:
				// AO's own permission tiers, injected as OpenCode agents. OpenCode
				// reports an agent's key as its display name, so they are relabelled
				// here into the vocabulary the rest of AO uses. Its native build and
				// plan agents are execution modes and stay unannotated.
				if mode, label, ok := openCodeApprovalTier(choice.Value); ok {
					choice.PermissionMode = mode
					choice.Name = label
				}
			}
		}
	}
	return out
}

func openCodeApprovalTier(value string) (domain.PermissionMode, string, bool) {
	switch value {
	case "ao-default":
		return domain.PermissionModeDefault, "Use agent permissions", true
	case "ao-accept-edits":
		return domain.PermissionModeAcceptEdits, "Accept edits", true
	case "ao-auto":
		return domain.PermissionModeAuto, "Auto-approve", true
	case "ao-bypass":
		return domain.PermissionModeBypassPermissions, "Bypass permissions", true
	default:
		return "", "", false
	}
}

func truncateUTF8Head(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	end := limit
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end]
}

// InterruptedAwakeAgents exposes only a positively observed transport loss.
// It does not infer failure from inactivity, lack of network, or a missing PID.
func (s *Service) InterruptedAwakeAgents() []domain.AwakeAgentTarget {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := []domain.AwakeAgentTarget{}
	for owner, target := range s.awakeInterrupted {
		cfg, ok := s.startConfigs[owner]
		if ok && cfg.ExpectedControllerOwner == target.Owner && s.ownerControllers[owner] == nil {
			result = append(result, target)
		}
	}
	return result
}
