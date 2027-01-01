package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/activitydispatch"
	agentregistry "github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/registry"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/persistenthost"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/container/dockerreap"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/reviewer"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/runtime/runtimeselect"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/gitworktree"
	workspacerouter "github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/router"
	scratchworkspace "github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/scratch"
	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
	"github.com/aoagents/agent-orchestrator/backend/internal/artifactversions"
	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/memory"
	activityobserver "github.com/aoagents/agent-orchestrator/backend/internal/observe/activity"
	artifactsobserver "github.com/aoagents/agent-orchestrator/backend/internal/observe/artifacts"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/reaper"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	reviewcore "github.com/aoagents/agent-orchestrator/backend/internal/review"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	reviewsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	shelltermsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/shellterm"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

const startupReconcileWorkers = 4

type notificationSink interface {
	Notify(context.Context, ports.NotificationIntent) error
	Resolve(context.Context, ports.NotificationResolution) error
}

// lifecycleStack owns the runtime reaper goroutine started with the lifecycle
// reducer. The reducer itself is only used for wiring observations into storage.
type lifecycleStack struct {
	// LCM is the Lifecycle Manager (the canonical write path). It is exposed so
	// startSession can share the same reducer the reaper drives, rather than
	// standing up a second store+LCM pair that would diverge under writes.
	LCM *lifecycle.Manager
	// ArtifactVersions is the one artifact version capturer. The session
	// service deletes artifacts through it so a delete holds the capture lock.
	ArtifactVersions        *artifactversions.Capturer
	runtimeReaper           *reaper.Reaper
	reaperStart             chan struct{}
	reaperStartOnce         sync.Once
	reaperDone              <-chan struct{}
	activityDone            <-chan struct{}
	turnFailureDone         <-chan struct{}
	artifactsDone           <-chan struct{}
	panelReconciliationDone <-chan struct{}
	scmDone                 <-chan struct{}
	mergeRecoveryDone       <-chan struct{}
	trackerDone             <-chan struct{}
}

// startLifecycle constructs the Lifecycle Manager over the store and starts the
// reaper. The goroutine stops when ctx is cancelled; Stop waits for it to drain.
// The messenger is the per-daemon agent messenger the LCM uses to nudge agents
// in response to SCM observations (CI failure, review feedback, merge conflict).
func startLifecycle(ctx context.Context, dataDir string, store *sqlite.Store, runtime ports.Runtime, messenger ports.AgentMessenger, notifier notificationSink, agents ports.AgentResolver, logger *slog.Logger) *lifecycleStack {
	lcm := lifecycle.New(store, messenger,
		lifecycle.WithNotificationSink(notifier),
		lifecycle.WithContainerReaper(dockerreap.New(), store),
		lifecycle.WithActiveSteering(activeTurnSteering(agents)),
		lifecycle.WithStartupSignalGate(startupSignalGatesInput(agents)),
		lifecycle.WithUrgentNudgeGate(urgentNudgeWaitingInputSafe(agents)),
		lifecycle.WithDataDir(dataDir),
	)
	reaperStart := make(chan struct{})
	rp := reaper.New(lcm, store, runtime, reaper.Config{Logger: logger, StartAfter: reaperStart})
	activityPoller := activityobserver.New(store, lcm, runtime, agents, activityobserver.Config{Logger: logger})
	turnFailurePoller := activityobserver.NewTurnFailureObserver(store, lcm, agents, activityobserver.TurnFailureConfig{Logger: logger})
	artifactVersions := artifactversions.New(store, dataDir, logger)
	artifactsPoller := artifactsobserver.New(store, lcm, artifactVersions, artifactsobserver.Config{Logger: logger})
	return &lifecycleStack{
		LCM:              lcm,
		ArtifactVersions: artifactVersions,
		runtimeReaper:    rp,
		reaperStart:      reaperStart,
		reaperDone:       rp.Start(ctx),
		activityDone:     activityPoller.Start(ctx),
		turnFailureDone:  turnFailurePoller.Start(ctx),
		artifactsDone:    artifactsPoller.Start(ctx),
	}
}

// startupSignalGatesInput resolves whether an adapter promises that its first
// hook proves native TUI startup dialogs have cleared. Unknown and hookless
// adapters remain ungated.
func startupSignalGatesInput(agents ports.AgentResolver) func(domain.AgentHarness) bool {
	return func(harness domain.AgentHarness) bool {
		if agents == nil {
			return false
		}
		agent, ok := agents.Agent(harness)
		if !ok {
			return false
		}
		signaler, ok := agent.(ports.StartupInputReadinessSignaler)
		return ok && signaler.FirstSignalProvesInputReady()
	}
}

// urgentNudgeWaitingInputSafe resolves whether an adapter reports a permission
// dialog AS blocked (ports.BlockedActivitySignaler) rather than as
// waiting_input. Only then is an urgent merge-conflict nudge safe to paste at a
// waiting_input prompt — a harness like codex, which maps permission-request to
// waiting_input and opts out of the signal, must not receive that unsolicited
// write while it could be sitting on a masked decision. Unknown and opted-out
// adapters answer false, so lifecycle withholds the urgent nudge there.
func urgentNudgeWaitingInputSafe(agents ports.AgentResolver) func(domain.AgentHarness) bool {
	return func(harness domain.AgentHarness) bool {
		if agents == nil {
			return false
		}
		agent, ok := agents.Agent(harness)
		if !ok {
			return false
		}
		signaler, ok := agent.(ports.BlockedActivitySignaler)
		return ok && signaler.EmitsBlockedActivity()
	}
}

// ReconcileRuntime runs the same conservative runtime/workload observation as
// the periodic reaper. The daemon calls it after session-manager reconciliation
// so exits missed while AO was stopped are folded after the startup check has
// kept those sessions stopped and resumable. The periodic loop starts after it.
func (l *lifecycleStack) ReconcileRuntime(ctx context.Context) error {
	return l.runtimeReaper.Tick(ctx)
}

// StartReaperLoop lets the periodic reaper run. The boot goroutine defers it,
// so it runs after ReconcileRuntime, and a panic before that pass cannot leave
// the reaper off for good.
func (l *lifecycleStack) StartReaperLoop() {
	l.reaperStartOnce.Do(func() { close(l.reaperStart) })
}

func activeTurnSteering(agents ports.AgentResolver) func(domain.AgentHarness) bool {
	return func(harness domain.AgentHarness) bool {
		if agents == nil {
			return false
		}
		agent, ok := agents.Agent(harness)
		if !ok {
			return false
		}
		steerer, ok := agent.(ports.ActiveTurnSteerer)
		return ok && steerer.SteersActiveTurn()
	}
}

// Stop waits for the reaper goroutine to exit. The caller must cancel the ctx
// passed to startLifecycle before calling Stop.
func (l *lifecycleStack) Stop() {
	<-l.reaperDone
	if l.activityDone != nil {
		<-l.activityDone
	}
	if l.turnFailureDone != nil {
		<-l.turnFailureDone
	}
	if l.artifactsDone != nil {
		<-l.artifactsDone
	}
	if l.panelReconciliationDone != nil {
		<-l.panelReconciliationDone
	}
	if l.scmDone != nil {
		<-l.scmDone
	}
	if l.mergeRecoveryDone != nil {
		<-l.mergeRecoveryDone
	}
	if l.trackerDone != nil {
		<-l.trackerDone
	}
}

// sessionLifecycle is the narrow surface of sessionmanager.Manager used for
// boot/shutdown wiring. A minimal interface keeps the daemon testable without
// depending on the concrete manager type.
//
// SaveAndTeardownAll is deliberately ABSENT from this interface so the daemon
// cannot remove worktrees on shutdown. Explicit desktop quit may stop agent
// processes; ordinary daemon replacement still preserves them for adoption.
type sessionLifecycle interface {
	Reconcile(ctx context.Context) error
	ReconcileStartupSafety(ctx context.Context) error
	ReconnectAwakeAgent(ctx context.Context, target domain.AwakeAgentTarget) error
	ReconcileBackground(ctx context.Context) error
	HibernateIdleChats(ctx context.Context) error
	// ReconcileWorkspaceCleanup finishes interrupted workspace cleanups and
	// records sessions with nothing left on disk; it never deletes a worktree
	// the user has not asked to remove.
	ReconcileWorkspaceCleanup(ctx context.Context) error
	RestoreAll(ctx context.Context) error
	WaitBackgroundWorkers(ctx context.Context) error
	WaitAgentSwitchWorkers(ctx context.Context) error
	StopAgentsForQuit(ctx context.Context) error
	Kill(ctx context.Context, id domain.SessionID) (bool, error)
	ArchiveCompletedDelivery(ctx context.Context, id domain.SessionID) (bool, error)
	Send(ctx context.Context, id domain.SessionID, message string, attachment *ports.SpawnAttachment) error
	// SetShellTerminalCloser late-binds Kill/Cleanup to close a session's
	// scoped shell terminals before its worktree is torn down. shellterm.Service
	// is built after Session Manager during boot (see startShellTerminals), so
	// this cannot be a constructor argument.
	SetShellTerminalCloser(closer sessionmanager.ShellTerminalCloser)
	// AcquireSessionInput holds direct terminal writes across the actual pane
	// write while ownership may move between provider processes.
	AcquireSessionInput(id domain.SessionID) (release func(), ok bool)
	// SessionMutationInProgress suppresses observation-driven termination while
	// Session Manager deliberately replaces or relaunches a provider process.
	SessionMutationInProgress(id domain.SessionID) bool
	// SetTerminalInputGate prevents mux input from racing a TUI-to-Chat handoff.
	SetTerminalInputGate(gate sessionmanager.TerminalInputGate)
	// SetReviewerTerminator late-binds worker lifecycle teardown to the review
	// service, which is built alongside the controller-facing service below.
	SetReviewerTerminator(terminator sessionmanager.ReviewerTerminator)
	// SetHarnessUseGate prevents lifecycle operations from racing a harness
	// executable replacement.
	SetHarnessUseGate(gate sessionmanager.HarnessUseGate)
	// SetImportArchiveRefresher rereads an imported conversation before its
	// first open, using the same import service the REST surface serves.
	SetImportArchiveRefresher(refresher sessionmanager.ImportArchiveRefresher)
	// PersistChatModel records the model the user picked in ChatUI onto the
	// session's durable metadata before the next prompt routes. A later TUI
	// rebuild reads it back so ChatUI model changes survive the handoff.
	PersistChatModel(ctx context.Context, id domain.SessionID, model string) error
}

// sessionLifecycleMessenger adapts sessionLifecycle to ports.AgentMessenger so
// the fully-wired manager can replace the boot-time pane messenger once ready.
// None of the daemon-internal sends this feeds (interface-transition drains,
// lifecycle nudges) carry an attachment, so it is always nil here; the
// attachment-aware send path only exists at the HTTP /send endpoint.
type sessionLifecycleMessenger struct {
	sessionLifecycle
	feedback interface {
		SteerOrSend(context.Context, domain.SessionID, ports.ChatUserMessage, bool) (chatsvc.SteerOrSendResult, error)
	}
}

func (m sessionLifecycleMessenger) SteerFeedback(ctx context.Context, id domain.SessionID, message, key string) error {
	if m.feedback == nil {
		return fmt.Errorf("review feedback steering is unavailable")
	}
	_, err := m.feedback.SteerOrSend(ctx, id, ports.ChatUserMessage{Text: message, ClientMessageID: key, Origin: domain.MessageOriginAutomation}, false)

	// These outcomes are durable refusals or uncertain receipts. Replaying their
	// handle cannot recover automatically; a new handle could duplicate input.
	for _, blocked := range []error{chatsvc.ErrTurnNotSteerable, chatsvc.ErrSteerUnsupported,
		chatsvc.ErrSteerDeliveryUncertain, chatsvc.ErrSteerIdempotencyConflict,
		chatsvc.ErrSteerContentUnsupported, chatsvc.ErrSteerTextRequired,
		chatsvc.ErrProviderRefused, chatsvc.ErrNotChatMode, domain.ErrClientMessageConflict} {
		if errors.Is(err, blocked) {
			return fmt.Errorf("%w: %w", domain.ErrReviewFeedbackDeliveryBlocked, err)
		}
	}
	return err
}

func (m sessionLifecycleMessenger) Send(ctx context.Context, id domain.SessionID, message string) error {
	return m.sessionLifecycle.Send(ctx, id, message, nil)
}

// startSession builds the controller-facing session service: a session manager
// over the selected runtime, routed git/scratch workspaces, the shared store +
// LCM, the per-session agent resolver, and the agent messenger. The tracker is
// built once by the caller (Run) and shared with the intake observer; it may
// be nil (no usable credentials) — the service's nil-guard handles that
// (issue #2685). The returned service is mounted at httpd APIDeps.Sessions.
// It also returns the manager so the caller can wire Reconcile into the boot
// sequence.
func startSession(ctx context.Context, gate *dispatch.Gate, cfg config.Config, runtime runtimeselect.Runtime, store *sqlite.Store, lcm *lifecycle.Manager, artifactVersions *artifactversions.Capturer, messenger ports.AgentMessenger, notifications notificationSink, agents ports.AgentResolver, agentReadiness ports.AgentReadinessProvider, browserCapabilities sessionmanager.BrowserCapabilityIssuer, chat sessionmanager.ChatLauncher, reviewerRecoveryDone <-chan struct{}, defaults sessionmanager.SessionModeDefaults, tracker ports.Tracker, codexOperationGate ports.CodexOperationGate, reviewers *reviewer.Resolver, reviewRefresher reviewsvc.ThreadRefresher, log *slog.Logger, agentTransports ...*agentcli.Broker) (*sessionsvc.Service, reviewsvc.Manager, sessionLifecycle, error) {
	gitWS, err := gitworktree.New(gitworktree.Options{
		// Per-session worktrees live under the data dir, so a single AO_DATA_DIR
		// override moves all durable per-user state together.
		ManagedRoot: filepath.Join(cfg.DataDir, "worktrees"),
		// Resolve each project's source repo from the projects table, so a
		// session spawned for a registered project materialises its worktree off
		// that repo. Unregistered projects fail loudly.
		RepoResolver: projectRepoResolver{store: store},
		Logger:       log,
	})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("session workspace: %w", err)
	}
	scratchWS, err := scratchworkspace.New(scratchworkspace.Options{
		ManagedRoot: filepath.Join(cfg.DataDir, "worktrees"),
	})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("scratch session workspace: %w", err)
	}
	ws := workspacerouter.New(workspacerouter.Deps{
		Git:      gitWS,
		Scratch:  scratchWS,
		Projects: store,
	})
	var cliTransport *agentcli.Broker
	if len(agentTransports) > 0 {
		cliTransport = agentTransports[0]
	}
	mgr := sessionmanager.New(sessionmanager.Deps{
		AgentCLI:            cliTransport,
		Runtime:             runtime,
		Agents:              agents,
		Workspace:           ws,
		Store:               store,
		Messenger:           messenger,
		Chat:                chat,
		Defaults:            defaults,
		Lifecycle:           lcm,
		BrowserCapabilities: browserCapabilities,
		DataDir:             cfg.DataDir,
		RunFilePath:         cfg.RunFilePath,
		BackgroundContext:   ctx,
		Logger:              log,
		ReconcileWorkers:    startupReconcileWorkers,
		CodexOperationGate:  codexOperationGate,
	})
	mgr.SetAgentReadiness(agentReadiness)
	scmProvider := newMultiSCMProvider(cfg.GitLab, log)
	if lcm != nil {
		lcm.SetReviewPublicationVerifier(func(ctx context.Context, pr domain.PullRequest, id string) (bool, error) {
			return reviewPublished(ctx, scmProvider, pr, id)
		})
	}
	deps := sessionsvc.Deps{
		Manager:           mgr,
		Store:             store,
		PRClaimer:         store,
		SCM:               scmProvider,
		DataDir:           cfg.DataDir,
		Tracker:           tracker,
		Logger:            log,
		BackgroundContext: ctx,
		AgentReadiness:    agentReadiness,
		// no_signal only makes sense for harnesses with complete lifecycle signal
		// coverage; partial callbacks cannot prove that silence is abnormal.
		SignalCapable:        activitydispatch.SupportsHarness,
		OutputTypeReconciler: lcm,
		ArtifactDeleter:      artifactVersions,
	}
	// Guard the typed nil some tests pass, so reads list files by path instead.
	if artifactVersions != nil {
		deps.ArtifactTracker = artifactVersions
	}
	sessionSvc := sessionsvc.NewWithDeps(deps)
	mgr.SetBranchStateRecorder(sessionSvc)
	// Triggering a review spawns a reviewer over the worker's worktree, resolved
	// from the reviewer registry (distinct from the worker agent set). The
	// reviewer posts its review to the PR itself, so the service needs no SCM
	// writer.
	if reviewers == nil {
		if reviewers, err = reviewer.NewResolver(); err != nil {
			return nil, nil, nil, fmt.Errorf("reviewer resolver: %w", err)
		}
	}
	reviewerChat, _ := chat.(reviewcore.ReviewerChatController)
	reviewEngine := reviewcore.New(reviewcore.Deps{
		ChatHostAbsent: func(id string) bool {
			return reviewerChat != nil && !reviewerChat.ReviewChatAlive(id) && persistenthost.Absent(cfg.DataDir, "review-"+id)
		},
		FeedbackCheck: func(ctx context.Context, pr domain.PullRequest) error {
			if scmProvider == nil {
				return checkReviewFeedback(ctx, nil, pr)
			}
			runs, err := store.ListReviewRunsBySession(ctx, pr.SessionID)
			if err != nil {
				return fmt.Errorf("%w: cannot read review rounds: %w", reviewcore.ErrFeedbackOutstanding, err)
			}
			return checkReviewFeedback(ctx, scmProvider, pr, runs...)
		},
		// The manager's installer gate is bound after the installer is built.
		HarnessUse: mgr,
		Store:      store,
		Sessions:   store,
		PRs:        store,
		Projects:   store,
		Launcher: reviewcore.NewLauncher(reviewers, runtime, cfg.DataDir,
			reviewcore.WithPromptGuidance(func(ctx context.Context, id domain.ProjectID) (string, error) {
				host, err := store.GetAppSettings(ctx)
				if err != nil {
					return "", err
				}
				var project domain.PromptGuidance
				if id != "" {
					record, found, err := store.GetProject(ctx, string(id))
					if err != nil {
						return "", err
					}
					if !found {
						return "", fmt.Errorf("review project %s not found", id)
					}
					project = record.Config.PromptGuidance
				}
				return domain.ResolvePromptGuidance(host.PromptGuidance, project).Review, nil
			}),
			reviewcore.WithMemories(func(ctx context.Context, id domain.ProjectID) (string, error) {
				host, err := store.GetAppSettings(ctx)
				if err != nil {
					return "", err
				}
				directory := host.MemoryDirectory
				if id != "" {
					project, found, err := store.GetProject(ctx, string(id))
					if err != nil {
						return "", err
					}
					if !found {
						return "", fmt.Errorf("review project %s not found", id)
					}
					if project.Config.MemoryDirectory != "" {
						directory = project.Config.MemoryDirectory
					}
				}
				if directory == "" {
					return "", fmt.Errorf("configure a memory directory for this host or project before using memories")
				}
				return memory.ReviewPrompt(ctx, directory)
			}),
			reviewcore.WithRunFilePath(cfg.RunFilePath),
			reviewcore.WithAgentCLITransport(cliTransport),
			reviewcore.WithAgentAuth(reviewerAgentAuth{readiness: agentReadiness}),
			reviewcore.WithReviewerChat(reviewerChat)),

		ChatRecoveryDone: reviewerRecoveryDone,
	})
	reviewOpts := []reviewsvc.Option{
		reviewsvc.WithNotificationSink(notifications),
		reviewsvc.WithReviewTargetResolver(sessionSvc.RequestPRReview),
		reviewsvc.WithCodexAccountOperationGate(codexOperationGate),
		reviewsvc.WithPublicationVerifier(func(ctx context.Context, run domain.ReviewRun, id string, scoped ports.SCMReviewPublicationVerifier) error {
			pr, found, err := store.GetPR(ctx, run.PRURL)
			if err != nil {
				return err
			}
			if !found {
				target, hasTarget, targetErr := store.GetReviewTarget(ctx, run.SessionID)
				if targetErr != nil {
					return targetErr
				}
				if !hasTarget || target.PR.URL != run.PRURL {
					return fmt.Errorf("review PR is not tracked")
				}
				pr = target.PR
			}
			if strings.HasPrefix(run.ID, reviewcore.WorkflowPrefix) {
				if scoped == nil {
					return ports.ErrSCMUnsupported
				}
				ref := reviewFeedbackRef(pr)
				ref.ReviewTargetSHA = run.TargetSHA
				published, err := scoped.HasPublishedReview(ctx, ref, id)
				if err != nil {
					return err
				}
				if !published {
					return fmt.Errorf("review is not published for the workflow head")
				}
				return nil
			}
			request, requested, err := store.GetReviewRequest(ctx, run.ID)
			if err != nil {
				return err
			}
			if requested {
				verifier := scmProvider
				if verifier == nil {
					return ports.ErrSCMUnsupported
				}
				ref := reviewFeedbackRef(request.PR)
				ref.ReviewTargetSHA = request.TargetSHA
				published, err := verifier.HasPublishedReview(ctx, ref, id)
				if err != nil {
					return err
				}
				if !published {
					return fmt.Errorf("review is not published for the requested head")
				}
				return nil
			}
			published, err := reviewPublished(ctx, scmProvider, pr, id)
			if err != nil {
				return err
			}
			if !published {
				return fmt.Errorf("review is not published on this PR")
			}
			return nil
		}),
	}
	if scmProvider != nil {
		reviewOpts = append(reviewOpts,
			reviewsvc.WithReviewRequester(scmProvider),
			reviewsvc.WithReviewResolver(scmProvider),
		)
	}
	reviewOpts = append(reviewOpts, reviewsvc.WithPRRefresher(reviewPRRefresher{sessions: sessionSvc}))
	if reviewRefresher != nil {
		reviewOpts = append(reviewOpts, reviewsvc.WithThreadRefresher(reviewRefresher))
	}
	reviewSvc := reviewsvc.New(reviewEngine, store, reviewOpts...)
	mgr.DispatchGate = gate
	reviewSvc.DispatchGate = gate
	// No listener, recovery loop or scheduler is running yet. Stop fenced
	// owners using persisted reviewer identities before opening those paths.
	// Shells can survive the last daemon. Teardown needs only the stored
	// handles and runtime. Bind the full service once workspace lookup is ready.
	mgr.SetShellTerminalCloser(shelltermsvc.NewService(runtime, store, nil, nil, cfg.DataDir, cfg.AppRunID, log))
	if err := store.DeleteObsoleteWorkflows(ctx, func(ctx context.Context, id domain.SessionID) error {
		return mgr.StopObsoleteWorkflowSession(ctx, id, reviewEngine.StopReviewerBeforeRecovery)
	}); err != nil {
		return nil, nil, nil, err
	}
	mgr.SetReviewerTerminator(reviewSvc)
	return sessionSvc, reviewSvc, mgr, nil
}

// runtimeMessageSender is the narrow part of the concrete runtime needed by
// ao send. Both tmux.Runtime and conpty.Runtime implement this via SendMessage.
type runtimeMessageSender interface {
	SendMessage(ctx context.Context, handle ports.RuntimeHandle, message string) error
}

// runtimeMessenger sends the user's message directly to the session's live
// runtime pane. The HTTP controller has already validated and sanitized the
// message body; this adapter only resolves the stored runtime handle.
type terminalMessageAdmission struct {
	sync.Mutex
	pending  string
	baseline string
	handleID string
	launchID string
}

const terminalAdmissionCaptureLines = 200

type runtimeMessenger struct {
	store      *sqlite.Store
	runtime    runtimeMessageSender
	agents     ports.AgentResolver
	inputLocks *sync.Map
}

func (m runtimeMessenger) Send(ctx context.Context, id domain.SessionID, message string) error {
	rec, ok, err := m.store.GetSession(ctx, id)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("session %s: %w", id, sessionmanager.ErrNotFound)
	}
	if rec.IsTerminated {
		return fmt.Errorf("session %s: %w", id, sessionmanager.ErrTerminated)
	}
	if m.agents != nil {
		agent, found := m.agents.Agent(rec.Harness)
		if policy, supports := agent.(interface{ ValidateTerminalMessage(string, string) error }); found && supports {
			lock, _ := m.inputLocks.LoadOrStore(id, &terminalMessageAdmission{})
			admission, validAdmission := lock.(*terminalMessageAdmission)
			if !validAdmission {
				return fmt.Errorf("session %s: invalid input admission state", id)
			}
			admission.Lock()
			defer admission.Unlock()
			reader, supports := m.runtime.(interface {
				GetStyledOutput(context.Context, ports.RuntimeHandle, int) (string, error)
			})
			if !supports {
				return fmt.Errorf("session %s: current rendered terminal unavailable", id)
			}
			screen, err := reader.GetStyledOutput(ctx, ports.RuntimeHandle{ID: rec.Metadata.RuntimeHandleID}, terminalAdmissionCaptureLines)
			if err != nil {
				return err
			}
			witness, hasWitness := agent.(interface {
				TerminalMessageObserved(string, string, string) bool
			})
			if admission.pending != "" && (admission.handleID != rec.Metadata.RuntimeHandleID || admission.launchID != rec.Metadata.RuntimeLaunchID) {
				admission.pending = ""
			}
			if admission.pending != "" {
				if !hasWitness || !witness.TerminalMessageObserved(admission.pending, admission.baseline, screen) {
					// Admission resets only on a new runtime handle or launch, so name the
					// recovery instead of looking like a transient failure.
					return fmt.Errorf("session %s: prior terminal submission remains unconfirmed; check the terminal, then kill and restore the session to resume Orchestrator input", id)
				}
				admission.pending = ""
			}
			if err := policy.ValidateTerminalMessage(message, screen); err != nil {
				return err
			}
			current, exists, err := m.store.GetSession(ctx, id)
			if err != nil {
				return err
			}
			if !exists || current.IsTerminated || current.Metadata.RuntimeHandleID != rec.Metadata.RuntimeHandleID || current.Metadata.RuntimeLaunchID != rec.Metadata.RuntimeLaunchID {
				return fmt.Errorf("session %s: runtime changed before input", id)
			}
			admission.pending = message
			admission.baseline = screen
			admission.handleID = rec.Metadata.RuntimeHandleID
			admission.launchID = rec.Metadata.RuntimeLaunchID
			if err := m.runtime.SendMessage(ctx, ports.RuntimeHandle{ID: rec.Metadata.RuntimeHandleID}, message); err != nil {
				// A runtime may report an error after applying input, so a failed write
				// stays pending until a native witness or a new runtime generation.
				return fmt.Errorf("session %s: terminal submission may have been written: %w", id, err)
			}
			// A socket write acknowledgement precedes native acceptance. Hold admission
			// until the adapter witnesses submission through busy chrome or a committed
			// transcript echo; an unrelated idle redraw cannot release admission.
			deadline := time.NewTimer(2 * time.Second)
			defer deadline.Stop()
			ticker := time.NewTicker(20 * time.Millisecond)
			defer ticker.Stop()
			for {
				frame, captureErr := reader.GetStyledOutput(ctx, ports.RuntimeHandle{ID: rec.Metadata.RuntimeHandleID}, terminalAdmissionCaptureLines)
				if captureErr == nil && hasWitness && witness.TerminalMessageObserved(message, admission.baseline, frame) {
					admission.pending = ""
					return nil
				}
				select {
				case <-ctx.Done():
					return fmt.Errorf("session %s: terminal submission written but unconfirmed: %w", id, ctx.Err())
				case <-deadline.C:
					return fmt.Errorf("session %s: terminal submission written but native echo unconfirmed; do not automatically retry", id)
				case <-ticker.C:
				}
			}

		}
	}
	handleID := rec.Metadata.RuntimeHandleID
	if handleID == "" {
		return fmt.Errorf("session %s: %w", id, sessionmanager.ErrIncompleteHandle)
	}
	return m.runtime.SendMessage(ctx, ports.RuntimeHandle{ID: handleID}, message)
}

// newSessionMessenger assembles the per-daemon agent messenger. For now, ao
// send is intentionally minimal: submit the message to the live runtime pane.
func newSessionMessenger(store *sqlite.Store, runtime runtimeMessageSender, _ *slog.Logger, resolvers ...ports.AgentResolver) ports.AgentMessenger {
	var agents ports.AgentResolver
	if len(resolvers) > 0 {
		agents = resolvers[0]
	}
	return runtimeMessenger{store: store, runtime: runtime, agents: agents, inputLocks: &sync.Map{}}
}

// modeAwareMessenger lets lifecycle start before the session manager while
// ensuring every reaction crosses the same persisted-mode dispatcher as an
// explicit `ao send`. A send in the short boot window waits for Bind instead of
// falling through to the terminal runtime, which would be wrong for Chat sessions.
type modeAwareMessenger struct {
	mu     sync.RWMutex
	target ports.AgentMessenger
	ready  chan struct{}
	once   sync.Once
}

func newModeAwareMessenger() *modeAwareMessenger {
	return &modeAwareMessenger{ready: make(chan struct{})}
}

func (m *modeAwareMessenger) Bind(target ports.AgentMessenger) {
	m.mu.Lock()
	m.target = target
	m.mu.Unlock()
	m.once.Do(func() { close(m.ready) })
}

func (m *modeAwareMessenger) targetFor(ctx context.Context) (ports.AgentMessenger, error) {
	m.mu.RLock()
	target := m.target
	m.mu.RUnlock()
	if target == nil {
		select {
		case <-m.ready:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		m.mu.RLock()
		target = m.target
		m.mu.RUnlock()
	}
	if target == nil {
		return nil, fmt.Errorf("mode-aware lifecycle messenger bound without a target")
	}
	return target, nil
}

func (m *modeAwareMessenger) Send(ctx context.Context, id domain.SessionID, message string) error {
	target, err := m.targetFor(ctx)
	if err != nil {
		return err
	}
	return target.Send(ctx, id, message)
}

func (m *modeAwareMessenger) SteerFeedback(ctx context.Context, id domain.SessionID, message, key string) error {
	target, err := m.targetFor(ctx)
	if err != nil {
		return err
	}
	sender, ok := target.(interface {
		SteerFeedback(context.Context, domain.SessionID, string, string) error
	})
	if !ok {
		return fmt.Errorf("review feedback steering is unavailable")
	}
	return sender.SteerFeedback(ctx, id, message, key)
}

// buildAgentRegistry returns a registry populated with the agent adapters the
// daemon ships, keyed by manifest id. Registration only fails on an
// empty/duplicate id — a programmer error, not a runtime condition.
// The shipped adapter list lives in the adapters/agent/registry package
// (registry.Constructors). Adding a new harness is a one-line edit there.
func buildAgentRegistry() (*adapters.Registry, error) {
	return agentregistry.Build()
}

// agentRegistry adapts the generic adapter Registry to ports.AgentResolver: it
// maps a session's harness onto the registered adapter of the same id and
// asserts that adapter drives an agent. Empty harnesses are invalid at the
// session manager boundary and deliberately do not resolve here.
type agentRegistry struct {
	reg *adapters.Registry
}

var _ ports.AgentResolver = agentRegistry{}

func (a agentRegistry) Agent(harness domain.AgentHarness) (ports.Agent, bool) {
	adapter, ok := a.reg.Get(string(harness))
	if !ok {
		return nil, false
	}
	agent, ok := adapter.(ports.Agent)
	return agent, ok
}

type reviewerAgentAuth struct {
	readiness ports.AgentReadinessProvider
}

func (r reviewerAgentAuth) AuthStatus(ctx context.Context, harness domain.ReviewerHarness) (ports.AgentAuthStatus, bool, error) {
	if r.readiness == nil {
		return "", false, nil
	}
	snapshot, err := r.readiness.EnsureAgentReadiness(ctx, string(harness), domain.AgentReadinessPurposeLaunch)
	if err != nil {
		return "", false, err
	}
	switch snapshot.Authentication.State {
	case domain.AgentAuthenticationAuthorized, domain.AgentAuthenticationNotApplicable:
		return ports.AgentAuthStatusAuthorized, true, nil
	case domain.AgentAuthenticationConfigured:
		return ports.AgentAuthStatusConfigured, true, nil
	case domain.AgentAuthenticationUnauthorized:
		return ports.AgentAuthStatusUnauthorized, true, nil
	default:
		return ports.AgentAuthStatusUnknown, true, nil
	}
}

// buildAgentResolver constructs the per-session agent resolver the Session
// Manager consumes (sessionmanager.Deps.Agents): a registry of the shipped
// adapters. It still validates AO_AGENT at startup for compatibility with the
// config surface, but worker/orchestrator spawns must provide a resolved
// harness before calling Agent.
func buildAgentResolver(defaultAgent string, log *slog.Logger) (ports.AgentResolver, error) {
	if defaultAgent == "" {
		defaultAgent = config.DefaultAgent
	}
	reg, err := buildAgentRegistry()
	if err != nil {
		return nil, err
	}
	resolver := agentRegistry{reg: reg}
	if _, ok := resolver.Agent(domain.AgentHarness(defaultAgent)); !ok {
		return nil, fmt.Errorf("configured agent %q is not a registered adapter", defaultAgent)
	}
	ids := make([]string, 0)
	for _, mf := range reg.Manifests() {
		ids = append(ids, mf.ID)
	}
	log.Info("built per-session agent resolver", "default", defaultAgent, "registered", ids)
	return resolver, nil
}

// projectRepoResolver resolves a project's on-disk repo path from the projects
// table so gitworktree can materialise per-session worktrees off it. It replaces
// the empty StaticRepoResolver the daemon used before (which failed every
// lookup), turning a registered project into a spawnable one.
type projectRepoResolver struct{ store *sqlite.Store }

var _ gitworktree.RepoResolver = projectRepoResolver{}

func (r projectRepoResolver) RepoPath(projectID domain.ProjectID) (string, error) {
	rec, ok, err := r.store.GetProject(context.Background(), string(projectID))
	if err != nil {
		return "", fmt.Errorf("look up project %q: %w", projectID, err)
	}
	if !ok {
		return "", fmt.Errorf("no project registered with id %q — add one with `ao project add`: %w", projectID, sessionmanager.ErrProjectNotResolvable)
	}
	if !rec.ArchivedAt.IsZero() {
		return "", fmt.Errorf("project %q is archived: %w", projectID, sessionmanager.ErrProjectNotResolvable)
	}
	if rec.Path == "" {
		return "", fmt.Errorf("project %q has no repo path on record: %w", projectID, sessionmanager.ErrProjectNotResolvable)
	}
	return rec.Path, nil
}

// chatLauncher adapts the chat service to session_manager.ChatLauncher.
//
// The two packages define their own request/result types on purpose so neither
// depends on the other's; this is the one place that knows both, which keeps the
// translation in the wiring rather than in either domain.
type chatLauncher struct {
	svc                         *chatsvc.Service
	persistentHostReconcileDone <-chan struct{}
}

func (c chatLauncher) waitForPersistentHostReconcile(ctx context.Context) error {
	if c.persistentHostReconcileDone == nil {
		return nil
	}
	select {
	case <-c.persistentHostReconcileDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

var _ interface {
	HibernateChat(context.Context, domain.SessionID) (bool, error)
} = chatLauncher{}

var _ sessionmanager.ChatLauncher = chatLauncher{}

// Session Manager asserts these optional capabilities at runtime: a missing
// forward compiles but silently turns the feature off.
var _ interface {
	RunBackgroundTask(context.Context, domain.AgentHarness, ports.ChatStartConfig, string) (string, error)
	ArmChatHandoff(context.Context, domain.SessionID, domain.SessionInterfaceTransitionPolicy) error
	PrepareChatHandoff(context.Context, domain.SessionID, domain.SessionInterfaceTransitionPolicy) error
	AbortChatHandoff(domain.SessionID)
	FenceIdleChat(context.Context, domain.SessionID) (func(), error)
	FenceTaskStop(context.Context, domain.SessionID) (func(), error)
	StopTaskChat(context.Context, domain.SessionID) error
} = chatLauncher{}

// FenceIdleChat retains Chat's intake/dispatch boundary through conditional archival.
func (c chatLauncher) FenceIdleChat(ctx context.Context, id domain.SessionID) (func(), error) {
	return c.svc.FenceIdleChat(ctx, id)
}
func (c chatLauncher) FenceTaskStop(ctx context.Context, id domain.SessionID) (func(), error) {
	return c.svc.FenceTaskStop(ctx, id)
}

func (c chatLauncher) SupportsChat(harness domain.AgentHarness) bool {
	return c.svc.SupportsChat(harness)
}

func (c chatLauncher) UnattendedCapabilities(ctx context.Context, h domain.AgentHarness) ([]ports.PermissionMode, ports.UnattendedChatCapabilities, error) {
	return c.svc.UnattendedCapabilities(ctx, h)
}

func (c chatLauncher) PermissionModes(ctx context.Context, harness domain.AgentHarness) ([]ports.PermissionMode, error) {
	return c.svc.PermissionModes(ctx, harness)
}

func (c chatLauncher) PreflightChat(
	ctx context.Context,
	harness domain.AgentHarness,
	permissions ports.PermissionMode,
) error {
	return c.svc.PreflightChat(ctx, harness, permissions)
}

func (c chatLauncher) PreflightChatWithEnv(
	ctx context.Context,
	harness domain.AgentHarness,
	permissions ports.PermissionMode,
	env map[string]string,
) error {
	return c.svc.PreflightChatWithEnv(ctx, harness, permissions, env)
}

func (c chatLauncher) SupportsReviewChat(harness domain.AgentHarness) bool {
	return c.svc.SupportsChat(harness)
}

func (c chatLauncher) PreflightReviewChat(ctx context.Context, harness domain.AgentHarness) error {
	return c.svc.PreflightChat(ctx, harness, ports.PermissionModeAuto)
}

func (c chatLauncher) StartReviewChat(ctx context.Context, cfg reviewcore.ReviewerChatStart) (reviewcore.LaunchResult, error) {
	return c.startReviewChat(ctx, cfg, true)
}

func (c chatLauncher) RestoreReviewChat(ctx context.Context, cfg reviewcore.ReviewerChatStart) (reviewcore.LaunchResult, error) {
	return c.startReviewChat(ctx, cfg, false)
}

func (c chatLauncher) startReviewChat(ctx context.Context, cfg reviewcore.ReviewerChatStart, sendPrompt bool) (reviewcore.LaunchResult, error) {
	if err := c.waitForPersistentHostReconcile(ctx); err != nil {
		return reviewcore.LaunchResult{}, err
	}
	owner := domain.ReviewConversationOwner(cfg.ReviewID)
	permissions := ports.PermissionModeAuto
	switch cfg.Harness {
	case domain.HarnessOpenCodeV2:
		permissions = cfg.Permissions
	case domain.HarnessDeepSeek:
		permissions = ports.NormalizePermissionMode(cfg.Permissions)
	case domain.HarnessCodex:
		permissions = ports.NormalizePermissionMode(cfg.Permissions)
	}
	started, err := c.svc.StartChat(ctx, chatsvc.StartConfig{Owner: owner, SessionID: cfg.WorkerID, ProjectID: cfg.ProjectID, Kind: domain.KindWorker, Harness: cfg.Harness, DataDir: cfg.DataDir, WorkspacePath: cfg.WorkspacePath, Env: cfg.Env, Model: cfg.Model, Effort: cfg.Effort, Permissions: permissions, SystemPrompt: cfg.SystemPrompt, ProviderConversationID: cfg.ProviderConversationID})
	if err != nil {
		return reviewcore.LaunchResult{}, err
	}
	launch := reviewcore.LaunchResult{AgentSessionID: started.ProviderConversationID, ControllerGeneration: started.ControllerGeneration}
	if !sendPrompt || strings.TrimSpace(cfg.Prompt) == "" {
		return launch, nil
	}
	if _, err := c.svc.SendForOwner(ctx, owner, ports.ChatUserMessage{Text: cfg.Prompt, Origin: domain.MessageOriginDaemon, ClientMessageID: reviewcore.BatchMessageID(cfg.BatchID)}); err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		stopErr := c.svc.StopReviewGeneration(cleanup, cfg.ReviewID, started.ControllerGeneration)
		launch.StopConfirmed = stopErr == nil
		return launch, errors.Join(err, stopErr)
	}
	return launch, nil
}

func (c chatLauncher) SendReviewChat(ctx context.Context, reviewID, message, batchID string) error {
	_, err := c.svc.SendForOwner(ctx, domain.ReviewConversationOwner(reviewID), ports.ChatUserMessage{Text: message, Origin: domain.MessageOriginDaemon, ClientMessageID: reviewcore.BatchMessageID(batchID)})
	return err
}

func (c chatLauncher) ReviewChatAlive(reviewID string) bool {
	return c.svc.HasLiveControllerForOwner(domain.ReviewConversationOwner(reviewID))
}

func (c chatLauncher) InterruptReviewChat(ctx context.Context, reviewID string) error {
	err := c.svc.InterruptForOwner(ctx, domain.ReviewConversationOwner(reviewID))
	if errors.Is(err, chatsvc.ErrNoActiveTurn) || errors.Is(err, ports.ErrChatNoActiveTurn) {
		return nil
	}
	return err
}

func (c chatLauncher) StopReviewChat(ctx context.Context, reviewID string) error {
	return c.svc.StopForOwner(ctx, domain.ReviewConversationOwner(reviewID))
}

func (c chatLauncher) RetireIdleReviewChat(ctx context.Context, reviewID string) (bool, error) {
	return c.svc.RetireIdleReviewChat(ctx, reviewID)
}

func (c chatLauncher) StartChat(ctx context.Context, cfg sessionmanager.ChatStart) (sessionmanager.ChatStarted, error) {
	if err := c.waitForPersistentHostReconcile(ctx); err != nil {
		return sessionmanager.ChatStarted{}, err
	}
	return c.svc.StartChat(ctx, cfg)
}

func (c chatLauncher) RunBackgroundTask(ctx context.Context, harness domain.AgentHarness, cfg ports.ChatStartConfig, prompt string) (string, error) {
	return c.svc.RunBackgroundTask(ctx, harness, cfg, prompt)
}

func (c chatLauncher) StartChatTurn(ctx context.Context, id domain.SessionID, text string) (string, error) {
	return c.svc.StartChatTurn(ctx, id, text)
}

func (c chatLauncher) RelaySessionChatTurn(ctx context.Context, id domain.SessionID, text, clientMessageID string, options ports.MessageDeliveryOptions) (string, error) {
	return c.svc.RelaySessionChatTurn(ctx, id, text, clientMessageID, options)
}

func (c chatLauncher) QueueChatPrompt(ctx context.Context, id domain.SessionID, text string) (string, error) {
	turn, err := c.svc.QueueUserMessage(ctx, id, ports.ChatUserMessage{
		Text: text,
		// The opening prompt is the user's own task brief, whatever carries it.
		Origin: domain.MessageOriginHuman,
	})
	if err != nil {
		return "", err
	}
	return turn.ID, nil
}

func (c chatLauncher) DrainChatQueue(ctx context.Context, id domain.SessionID) error {
	return c.svc.DrainQueued(ctx, id)
}

func (c chatLauncher) HasLiveChatController(id domain.SessionID) bool {
	return c.svc.HasLiveChatController(id)
}

func (c chatLauncher) HibernateChat(ctx context.Context, id domain.SessionID) (bool, error) {
	return c.svc.HibernateChat(ctx, id)
}

// ArmChatHandoff closes Chat intake and dispatch synchronously at transition
// acceptance. PrepareChatHandoff then settles interrupt work or waits for drain
// work before Session Manager stops the source. These methods intentionally live
// on the wiring adapter: Session Manager's handoff capability is optional, but
// wrapping the concrete Chat service must not erase it.
func (c chatLauncher) ArmChatHandoff(
	ctx context.Context,
	id domain.SessionID,
	policy domain.SessionInterfaceTransitionPolicy,
) error {
	return c.svc.ArmChatHandoff(ctx, id, policy)
}

// MarkAccountSwitch marks the turn an account move stopped, so the chat shows
// the switch instead of a failure.
func (c chatLauncher) MarkAccountSwitch(ctx context.Context, id domain.SessionID, accountID string) error {
	return c.svc.MarkAccountSwitch(ctx, id, accountID)
}

func (c chatLauncher) PrepareChatHandoff(
	ctx context.Context,
	id domain.SessionID,
	policy domain.SessionInterfaceTransitionPolicy,
) error {
	return c.svc.PrepareChatHandoff(ctx, id, policy)
}

func (c chatLauncher) AbortChatHandoff(id domain.SessionID) {
	c.svc.AbortChatHandoff(id)
}

func (c chatLauncher) CancelTaskAgentWork(ctx context.Context, id domain.SessionID) error {
	return c.svc.CancelTaskAgentWork(ctx, id)
}

func (c chatLauncher) StopChat(ctx context.Context, id domain.SessionID) error {
	return c.svc.StopChat(ctx, id)
}

// reviewPRRefresher lets a review trigger fetch a worker's PR fresh from the
// provider through the session service's claim, which re-reads the PR and
// records it on the session. Claiming a PR the session already owns only
// refreshes its facts; another active session's PR is never taken over.
type reviewPRRefresher struct {
	sessions interface {
		ClaimPR(ctx context.Context, id domain.SessionID, ref string, opts sessionsvc.ClaimPROptions) (sessionsvc.ClaimPRResult, error)
		FindBranchPRs(ctx context.Context, id domain.SessionID) (sessionsvc.BranchPRs, error)
	}
}

func (r reviewPRRefresher) FindBranchPRs(ctx context.Context, workerID domain.SessionID) (reviewsvc.BranchPRs, error) {
	found, err := r.sessions.FindBranchPRs(ctx, workerID)
	return reviewsvc.BranchPRs{Own: found.Own, OtherAuthor: found.OtherAuthor}, err
}

func (r reviewPRRefresher) RefreshPR(ctx context.Context, workerID domain.SessionID, prURL string) error {
	_, err := r.sessions.ClaimPR(ctx, workerID, prURL, sessionsvc.ClaimPROptions{AllowTakeover: false})
	var owned ports.PRClaimedByActiveSessionError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &owned):
		return fmt.Errorf("%w: %s belongs to active session %s", reviewcore.ErrPROwnedElsewhere, prURL, owned.Owner)
	case errors.Is(err, sessionsvc.ErrPRNotFound):
		return fmt.Errorf("%w: pull request %s was not found on the provider", reviewcore.ErrNotFound, prURL)
	case errors.Is(err, sessionsvc.ErrPRNotOpen):
		return fmt.Errorf("%w: pull request %s is not open", reviewcore.ErrInvalid, prURL)
	case errors.Is(err, sessionsvc.ErrInvalidPRRef), errors.Is(err, sessionsvc.ErrProjectMismatch):
		return fmt.Errorf("%w: %s is not a pull request in this project's repository", reviewcore.ErrInvalid, prURL)
	case errors.Is(err, sessionsvc.ErrSCMUnavailable):
		return fmt.Errorf("%w: Orchestrator could not fetch %s from the provider; try again shortly", reviewcore.ErrInvalid, prURL)
	default:
		return err
	}
}

func (c chatLauncher) StopTaskChat(ctx context.Context, id domain.SessionID) error {
	return c.svc.StopTaskChat(ctx, id)
}

func (c chatLauncher) InitialChatPrompt(ctx context.Context, id domain.SessionID, text string, metadata *domain.MessageMetadata, queued bool) (string, error) {
	return c.svc.InitialChatPrompt(ctx, id, text, metadata, queued)
}

func (c chatLauncher) AutomationCompaction(ctx context.Context, rec domain.SessionRecord, target domain.CompactionTarget, start bool) (string, error) {
	return c.svc.AutomationCompaction(ctx, rec, target, start)
}
