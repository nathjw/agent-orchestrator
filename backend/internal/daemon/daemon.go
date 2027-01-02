// Package daemon owns the Agent Orchestrator backend process: config loading,
// loopback HTTP serving, durable storage, CDC fan-out, lifecycle wiring, and
// graceful shutdown.
package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/binaryutil"
	claudecodeagent "github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/claudecode"
	codexagent "github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/codex"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/modelcatalog"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/opencodev2"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agentaccount"
	chatdriveracp "github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/acp"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/codexappserver"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/persistenthost"
	chatdriverregistry "github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/registry"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/reviewer"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/runtime/runtimeselect"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/systemexec"
	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
	"github.com/aoagents/agent-orchestrator/backend/internal/agentlaunch"
	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/autoreview"
	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/cdc"
	"github.com/aoagents/agent-orchestrator/backend/internal/clienttz"
	"github.com/aoagents/agent-orchestrator/backend/internal/codexops"
	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/daemon/supervisor"
	"github.com/aoagents/agent-orchestrator/backend/internal/datadirlock"
	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecyclelog"
	"github.com/aoagents/agent-orchestrator/backend/internal/mobilebridge"
	"github.com/aoagents/agent-orchestrator/backend/internal/nativeevents"
	"github.com/aoagents/agent-orchestrator/backend/internal/notify"
	automationobserver "github.com/aoagents/agent-orchestrator/backend/internal/observe/automations"
	usagepipeline "github.com/aoagents/agent-orchestrator/backend/internal/observe/usage"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/providerkeys"
	"github.com/aoagents/agent-orchestrator/backend/internal/runfile"
	agentsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/agent"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/agentaccounts"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/agentauth"
	automationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	awakesvc "github.com/aoagents/agent-orchestrator/backend/internal/service/awake"
	browsersvc "github.com/aoagents/agent-orchestrator/backend/internal/service/browser"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	coordinationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	cuesvc "github.com/aoagents/agent-orchestrator/backend/internal/service/cue"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/daemonupdate"
	fsbrowsersvc "github.com/aoagents/agent-orchestrator/backend/internal/service/fsbrowser"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/hookprocess"
	importsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/importer"
	linkpreviewsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/linkpreview"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/memories"
	notificationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/notification"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/panes"
	prsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/pr"
	projectsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/project"
	reportsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/report"
	reviewsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/sessionimport"
	settingssvc "github.com/aoagents/agent-orchestrator/backend/internal/service/settings"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/shellagent"
	shelltermsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/shellterm"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/systemcheck"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/systeminstall"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/taskbudget"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/terminaltitle"
	usagesvc "github.com/aoagents/agent-orchestrator/backend/internal/service/usage"
	workflowsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/workflow"
	workqueuesvc "github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/skillassets"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/terminal"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// usageReconcileTick is the safety-net interval for the usage pipeline
// reconcile: hookless resume transcripts and silently lost fsnotify watches
// are healed on this cadence even when no event or hook fires.
const usageReconcileTick = 3 * time.Minute

const chatHibernateSweepTick = 30 * time.Second

// workspaceCleanupSweepTick paces the terminated-session cleanup reconcile.
// Its work is retry and bookkeeping, not anything a user waits on.
const workspaceCleanupSweepTick = 10 * time.Minute

// Session Manager asserts the terminal input gate's optional capabilities at
// runtime: a signature drift compiles but silently turns the send guard's
// keystroke fence off (#5711).
var _ interface {
	sessionmanager.TerminalInputGate
	sessionmanager.TerminalInputObserver
	sessionmanager.TerminalInputFencer
	sessionmanager.TerminalInputForgetter
} = (*terminal.Manager)(nil)

// daemonShutdownContext separates worker cancellation from signal cleanup.
// Keep stopSignals deferred until restoration and all shutdown stages finish:
// a second SIGTERM must not restore the default process-termination behavior.
func daemonShutdownContext() (ctx context.Context, cancelWorkers, stopSignals context.CancelFunc) {
	signalCtx, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	ctx, cancelWorkers = context.WithCancel(signalCtx)
	return ctx, cancelWorkers, stopSignals
}

// Run starts the daemon and blocks until it exits. SIGINT/SIGTERM drive
// graceful shutdown through the HTTP server and background workers.
func Run(version, commit string) (retErr error) {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := prepareLocalStateDirectory(cfg.StateDir); err != nil {
		return fmt.Errorf("prepare private daemon state: %w", err)
	}
	// A daemon started from an AO shell tab must not pass that tab's marker to
	// the agents it launches, or none of them would name itself to the daemon.
	// Shell tabs set it again explicitly.
	_ = os.Unsetenv(caller.ShellTerminalEnv)
	if cwd, err := os.Getwd(); err == nil {
		cfg.StartupWorkingDirectory = cwd
	}
	if err := stabilizeWorkingDirectory(cfg.DataDir); err != nil {
		return err
	}
	ignoreBrokenPipeSignal()

	// Persistent lifecycle record under <dataDir>/logs. stderr belongs to the
	// desktop app and is lost with it, so without this a daemon exit or crash
	// left no evidence of why.
	// Beside the desktop's logs (normally ~/.ao/logs), next to running.json.
	logRoot := cfg.DataDir
	if cfg.RunFilePath != "" {
		logRoot = filepath.Dir(cfg.RunFilePath)
	}
	lifecycle := lifecyclelog.Open(logRoot, "")
	startedAt := time.Now()
	startFields := lifecyclelog.ProcessContext()
	startFields["owner"] = os.Getenv("AO_OWNER")
	startFields["port"] = cfg.Port
	if err := lifecycle.InstallCrashOutput(); err != nil {
		startFields["crashOutput"] = "unavailable"
	}
	lifecycle.Record("daemon_start", startFields)
	defer func() {
		fields := map[string]any{"uptimeMs": time.Since(startedAt).Milliseconds()}
		if recovered := recover(); recovered != nil {
			fields["panic"] = true
			lifecycle.RecordError("daemon_exit", fmt.Errorf("panic: %v", recovered), fields)
			panic(recovered)
		}
		if retErr != nil {
			lifecycle.RecordError("daemon_exit", retErr, fields)
			return
		}
		lifecycle.Record("daemon_exit", fields)
	}()

	log, openLogFile := newDaemonLogger()
	browserAuthority := browsersvc.NewAuthority()

	// Fail fast only if a daemon is genuinely still serving the recorded port.
	// CheckStale confirms the run-file's PID is alive, but that alone is not
	// proof a predecessor owns the port: the file leaks when the daemon is hard
	// killed without a graceful shutdown (the norm on Windows, where the desktop
	// supervisor can only TerminateProcess it), and Windows reuses the recorded
	// PID for unrelated processes. So a "live" PID is verified against an actual
	// /healthz probe; a run-file left by a crashed/hard-killed/reused-PID
	// predecessor is treated as stale and overwritten when the new server starts.
	if live, err := runfile.CheckStale(cfg.RunFilePath); err != nil {
		return fmt.Errorf("inspect run-file: %w", err)
	} else if live != nil && runFileOwnerServing(&http.Client{Timeout: staleProbeTimeout}, config.LoopbackHost, live) {
		return fmt.Errorf("daemon already running (pid %d, port %d); refusing to start", live.PID, live.Port)
	}

	// Take the data-directory lock before touching SQLite. The run-file check
	// above only proves nobody else owns this port/run file; it says nothing
	// about the data dir, so a second daemon with a different AO_PORT/AO_RUN_FILE
	// but the same AO_DATA_DIR would otherwise open and hot-migrate the database
	// underneath the first daemon, invalidating its prepared statements against
	// the new schema (issue #3716). The lock is scoped to the data dir alone and
	// is held until Run returns; a crashed holder's lock is dropped by the OS, so
	// a successor reclaims it with no stale-lock bookkeeping.
	//
	// A desktop takeover spawns this daemon as soon as the old one's /healthz
	// goes dark, which happens when its shutdown starts. With T = ShutdownTimeout
	// and I = installerShutdownTimeout, capped shutdown takes at most 7T+I+18s:
	//   - the HTTP drain and six stages capped at T each: failure dispatcher,
	//     background workers, agent-switch workers, Codex account-switch workers,
	//     chat StopAll, LAN listener; the harness installer gets I;
	//   - fixed caps: 5s agent-switch fault enqueue, 3s `tailscale serve off`,
	//     5s closed-lid lease release plus 3s caffeinate exit (keep-awake), and
	//     a further 2s of shutdown margin.
	// Wait 8T+I+18s (382s by default), one stage of margin. Run's uncapped waits
	// (startup reconcile, preview servers, chat side stops, usage, pricing,
	// lifecycle stack) are not covered: a predecessor stuck in one past the
	// wait still makes this daemon exit 75.
	installerShutdownTimeout := max(cfg.ShutdownTimeout, cmp.Or(cfg.InstallerShutdownTimeout, systeminstall.DefaultShutdownTimeout()))
	dataDirLock, err := lockDataDir(context.Background(), cfg.DataDir, dataDirTakeoverWait(cfg.ShutdownTimeout, installerShutdownTimeout), log)
	if err != nil {
		return err
	}
	defer func() { _ = dataDirLock.Release() }()
	closeLog := openLogFile(cfg.DataDir)
	defer closeLog()
	if err := purgeRetiredState(cfg.DataDir); err != nil {
		return err
	}

	// Open the durable store and bring up the CDC substrate: DB triggers capture
	// changes into change_log, the poller tails it, and the broadcaster fans
	// events out to live transports.
	store, err := sqlite.Open(cfg.DataDir)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer func() { _ = store.Close() }()
	if _, err := store.RequeueClaimedReports(context.Background()); err != nil {
		return fmt.Errorf("recover report delivery claims: %w", err)
	}
	// Refresh the embedded using-ao skill into the data dir so worker sessions
	// in any project can read the ao CLI catalog from a stable absolute path.
	// Non-fatal: the skill is an enhancement over `ao --help`, not required.
	if err := skillassets.Install(cfg.DataDir); err != nil {
		log.Warn("install AO skills", "err", err)
	}
	// Before any session starts: an AppImage remounts under a new path on every
	// launch, so sessions get a link under the data dir that follows it.
	if err := agentlaunch.UseStableExecutable(cfg.DataDir, os.Getenv); err != nil {
		log.Warn("link a stable ao for sessions of this AppImage", "err", err)
	}

	// signal.NotifyContext cancels ctx on SIGINT/SIGTERM, which drives the
	// graceful shutdown inside Server.Run and stops the background goroutines.
	ctx, stop, stopSignals := daemonShutdownContext()
	defer stopSignals()
	defer stop()
	// Capture durable ownership before controller recovery can mark idle
	// sessions exited. No receiver or automatic dispatch is live at this point.
	if err := store.ReconcileImplementationOwners(ctx, true); err != nil {
		return fmt.Errorf("inventory Implementation owners: %w", err)
	}
	hostIdentity, err := startupIdentity(ctx, store, cfg.DataDir, log)
	if err != nil {
		return err
	}

	gate := new(dispatch.Gate)
	activity := &updateActivity{store: store}
	var updates *daemonupdate.Service
	if hostIdentity.HostID != "" {
		updateConfig := daemonupdate.Config{HostID: hostIdentity.HostID, Gate: gate, Store: store, Blockers: activity.collectBlockers}
		daemonupdate.Detect(ctx, &updateConfig, version, commit, cfg.DataDir, cfg.RunFilePath)
		updates, err = daemonupdate.New(ctx, updateConfig)
		if err != nil {
			return fmt.Errorf("restore daemon update state: %w", err)
		}
	}
	cdcPipe, err := startCDC(ctx, store, log)
	if err != nil {
		return err
	}

	// Terminal streaming: the selected platform runtime supplies the
	// attach Stream and liveness; the CDC broadcaster feeds the session-state channel. The manager
	// is handed to httpd, which mounts it at /mux. Raw PTY bytes never flow
	// through the CDC change_log -- only session-state events do.
	runtimeAdapter := runtimeselect.New(log, cfg.RunFilePath)
	termMgr := terminal.NewManager(runtimeAdapter, cdcPipe.Broadcaster, log)
	// Agents split the desktop window's panes through this relay; the window
	// links to it over the terminal mux (ch "panes").
	paneBroker := panes.NewBroker()
	termMgr.DispatchGate = gate
	termMgr.SetPanes(paneSource{paneBroker})
	defer termMgr.Close()

	// The agent messenger sends validated user input to the session's live
	// runtime pane. Keep this path small until durable inbox semantics are needed.
	// Built before the Lifecycle Manager so the LCM can use it for SCM-driven
	// agent nudges (CI failure, review feedback, merge conflict).
	lifecycleMessenger := newModeAwareMessenger()
	notificationHub := notify.NewHub()
	notificationBarrier := &sync.Mutex{}
	notifier := notificationsvc.New(notificationsvc.Deps{
		Store: store, Publisher: notificationHub, Barrier: notificationBarrier, Logger: log,
	})
	notificationWriter := notify.New(notify.Deps{Store: store, Publisher: notificationHub, Barrier: notificationBarrier})
	// Resolution transitions that happened while the daemon was down never
	// reached lifecycle, so re-check open notifications against the durable
	// session/PR facts before serving. Best-effort: a failure here only leaves
	// stale rows in the unresolved list, never blocks startup.
	if err := notificationWriter.Reconcile(ctx); err != nil {
		log.Warn("notification resolution reconcile failed", "err", err)
	}

	// Bring up the Lifecycle Manager and the reaper first: it makes the session
	// lifecycle write path live (reducer write -> store -> DB trigger ->
	// change_log -> poller -> broadcaster) and gives startSession the shared LCM.
	// The agent resolver is built before the LCM so lifecycle can consume the
	// adapter-declared active-turn steering capability; startSession reuses it.
	defaultAgent := cfg.Agent
	if defaultAgent == "" {
		defaultAgent = config.DefaultAgent
	}
	agents, err := buildAgentResolver(defaultAgent, log)
	if err != nil {
		stop()
		if cdcErr := cdcPipe.Stop(); cdcErr != nil {
			log.Error("cdc pipeline shutdown", "err", cdcErr)
		}
		return fmt.Errorf("wire agent resolver: %w", err)
	}
	messenger := newSessionMessenger(store, runtimeAdapter, log, agents)

	lcStack := startLifecycle(ctx, cfg.DataDir, store, runtimeAdapter, lifecycleMessenger, notificationWriter, agents, log)

	// Wire the controller-facing session service over the same store + LCM, the
	// selected runtime, routed git/scratch workspaces, the per-session agent
	// resolver (AO_AGENT validated here for compatibility), and the agent
	// messenger, then mount it on the API.
	var agentSvc *agentsvc.Service
	var agentAccountSvc *agentaccounts.Service
	chatDrivers := chatdriverregistry.Build(log, func() {
		if agentSvc == nil {
			return
		}
		agentSvc.InvalidateAgentAuthentication(string(domain.HarnessClaudeCode))
		agentSvc.RecheckAgent(string(domain.HarnessClaudeCode))
	})

	// Daemon-owned preferences. The store's type is field-compatible with the
	// service's, adapted here so neither package imports the other. Offering
	// gates ride along: they are boot-time config, not stored preferences.
	settingsSvc := settingssvc.New(
		settingsStore{store: store},
		chatDrivers,
		settingssvc.OfferingFromConfig(cfg),
		func() time.Time { return time.Now().UTC() },
	)

	// Chat service. The driver registry is the capability gate: a harness with no
	// registered driver cannot start in chat mode, so an unsupported request fails
	// loudly instead of silently becoming a TUI session.
	var sessMgr sessionLifecycle
	// The session's own account (a saved one, or this computer's login) is read
	// again off the chat path; the CLI probe can take seconds.
	recheckSessionAccount := func(sessionID domain.SessionID, harness domain.AgentHarness) {
		if accounts := agentAccountSvc; accounts != nil {
			go func() {
				accounts.RecheckSessionAccount(ctx, sessionID, harness)
			}()
		}
	}
	// The review and chat services and the hook route start before the SCM
	// observer they ask for early refreshes, so they hold a late-bound handle.
	reviewRefresher := &scmReviewRefresher{}
	workflowCoordinator := &workflowsvc.Coordinator{Store: store}
	store.SetWorkflowTurnAdmission(workflowCoordinator.AdmitAgentTurn)
	chatSvc := chatsvc.New(chatsvc.Options{

		PRChanged:           reviewRefresher.RequestSessionRefresh,
		Store:               store,
		Sessions:            store,
		Renders:             attachmentstore.New(cfg.DataDir),
		DataDir:             cfg.DataDir,
		ReconcileOutputType: lcStack.LCM.ReconcileSessionOutputType,
		HibernationEnabled:  settingsSvc.ChatHibernationEnabled,
		AppRunID:            cfg.AppRunID,
		StopTaskProviderHosts: func(ctx context.Context, id domain.SessionID) error {
			return persistenthost.ShutdownTaskHosts(ctx, cfg.DataDir, string(id))
		},
		StopProviderHost: func(ctx context.Context, id domain.SessionID) error {
			return persistenthost.Shutdown(ctx, cfg.DataDir, string(id))
		},
		StopOwnedProviderHost: func(ctx context.Context, id domain.SessionID, identity string) error {
			err := persistenthost.ShutdownOwned(ctx, cfg.DataDir, string(id), identity)
			if errors.Is(err, persistenthost.ErrHostChanged) {
				return ports.ErrChatProviderHostChanged
			}
			return err
		},
		Reader:     store,
		PageReader: chatsvc.SnapshotPageReaderFunc(store.LoadConversationSnapshotRange),
		Drivers:    chatDrivers,
		// The LCM satisfies ActivityRecorder directly: a chat turn is a pure
		// lifecycle reduction, same as a hook signal from a terminal session.
		Activity: lcStack.LCM,
		Log:      log,
		NewID:    uuid.NewString,
		OnAccountChanged: func(sessionID domain.SessionID, generation string, harness domain.AgentHarness) {
			recheckSessionAccount(sessionID, harness)
			if harness != domain.HarnessCodex || agentSvc == nil || agentSvc.CodexAccountSwitchInProgress() {
				return
			}
			rec, ok, readErr := store.GetSession(ctx, sessionID)
			if readErr == nil && ok && rec.Harness == domain.HarnessCodex && rec.Metadata.ControllerGeneration == generation {
				agentSvc.InvalidateCodexAccountAuthentication()
			}
		},
		RecheckAccount: recheckSessionAccount,
		OnCodexCapacityChanged: func(sessionID domain.SessionID, generation string, observation ports.CodexCapacityObservation) {
			if agentSvc == nil || agentSvc.CodexAccountSwitchInProgress() {
				return
			}
			rec, ok, readErr := store.GetSession(ctx, sessionID)
			if readErr != nil || !ok || rec.Harness != domain.HarnessCodex || rec.Metadata.ControllerGeneration != generation {
				return
			}
			agentSvc.ObserveActiveCodexAccountCapacity(observation)
		},
		// Sync ChatUI's model choice, including clearing its override, before a
		// later TUI rebuild reads the session metadata.
		OnModelChanged: func(sessionID domain.SessionID, model string) {
			if sessMgr == nil {
				return
			}
			if err := sessMgr.PersistChatModel(ctx, sessionID, model); err != nil {
				log.Warn("persist ChatUI model on session failed; a TUI rebuild may resume with a different model",
					"sessionID", sessionID, "model", model, "error", err)
			}
		},
	})

	chatSvc.DispatchGate = gate
	if err := chatSvc.InitializeSideChats(ctx); err != nil {
		log.Warn("side chat initialization failed", "error", err)
	}
	codexModelPlugin := codexagent.New()
	codexModelDriver := codexappserver.New(codexModelPlugin, log)
	modelDiscoverer := modelcatalog.Discoverer{
		OpenCodeV2Models: func(listCtx context.Context, request ports.AgentModelDiscoveryRequest) ([]ports.ChatModel, error) {
			dataHome, err := opencodev2.DataHome(listCtx)
			if err != nil {
				return nil, err
			}
			env := make(map[string]string, len(request.Env)+1)
			for key, value := range request.Env {
				env[key] = value
			}
			env["XDG_DATA_HOME"] = dataHome
			return chatdriveracp.DiscoverModelsForHarness(listCtx, chatdriveracp.Launch{Command: request.Binary, Args: []string{"acp"}, Env: env}, request.WorkingDir, domain.HarnessOpenCodeV2, log)
		},
		CodexModels: func(listCtx context.Context, request ports.AgentModelDiscoveryRequest) ([]ports.ChatModel, error) {
			return codexModelDriver.DiscoverModels(listCtx, request.WorkingDir, request.Env)
		},
		DeepSeekModels: func(listCtx context.Context, request ports.AgentModelDiscoveryRequest) ([]ports.ChatModel, error) {
			return chatdriveracp.DiscoverModelsForHarness(listCtx, chatdriveracp.Launch{
				Command: request.Binary, Args: []string{"--profile", "acp"}, Env: request.Env,
			}, request.WorkingDir, domain.HarnessDeepSeek, log)
		},
		// Claude's model IDs are provider-specific — first-party aliases,
		// Bedrock ARNs-in-miniature, Vertex @-versions — so the list has to come
		// from whichever provider is configured. On failure, the service retains
		// the matching persisted catalog instead of inventing model aliases.
		ClaudeModels: func(listCtx context.Context, request ports.AgentModelDiscoveryRequest) ([]ports.AgentModelInfo, error) {
			return claudecodeagent.ProviderModels(listCtx, request.Binary, request.WorkingDir, request.Env)
		},
		ClaudeFingerprint: func(fingerprintCtx context.Context, request ports.AgentModelDiscoveryRequest) string {
			return claudecodeagent.ProviderCatalogFingerprint(fingerprintCtx, request.Binary, request.WorkingDir, request.Env)
		},
	}
	// Build the multi-tracker dispatching to both GitHub and GitLab once,
	// shared between the session service and the intake observer below.
	// Env-configured tokens are validated eagerly here; CLI credential probing
	// (`gh auth token`) stays lazy inside the multi-tracker so boot is not
	// blocked. May be nil (no usable credentials) — the session service's
	// nil-guard and the intake resolver's backoff both tolerate that
	// (issue #2685).
	tracker := newMultiTracker(cfg.GitLab, log)
	codexPlugin := codexagent.New()
	codexHome, err := codexPlugin.NativeSessionConfigDir(ctx, nil)
	if err != nil {
		stop()
		lcStack.Stop()
		if cdcErr := cdcPipe.Stop(); cdcErr != nil {
			log.Error("cdc pipeline shutdown", "err", cdcErr)
		}
		return fmt.Errorf("resolve device-global Codex home: %w", err)
	}
	codexOperationGate := codexops.NewGate()
	agentDeps := agentsvc.Deps{
		DataDir: cfg.DataDir,
		Cache:   store, Discoverer: modelDiscoverer, Sessions: store, Context: ctx, Logger: log,
		ModelDiscoveryDir:      filepath.Join(cfg.DataDir, "model-discovery"),
		CodexAccountRoot:       filepath.Join(cfg.StateDir, "harnesses", "codex", "accounts"),
		CodexPendingRoot:       filepath.Join(cfg.StateDir, "harnesses", "codex", "pending-accounts"),
		CodexSwitchStagingRoot: filepath.Join(cfg.StateDir, "harnesses", "codex", "switch-staging"),
		CodexGlobalHome:        codexHome,
		CodexAccountSwitches:   store,
		CodexAccounts: codexappserver.NewAccountFactoryWithResolver(func(resolveCtx context.Context) (string, error) {
			return codexagent.New().ResolveBinary(resolveCtx)
		}, log),
		CodexOperationGate: codexOperationGate,
		ModelGate:          claudeModelGate,
	}
	// Minimum Claude Code versions the API has reported per model persist
	// across restarts so a model stays marked unavailable until the CLI updates.
	claudecodeagent.ConfigureModelVersionRequirements(
		filepath.Join(cfg.StateDir, "harnesses", "claude-code", "model-versions.json"))
	agentSvc = agentsvc.NewWithDeps(agentDeps)

	persistentHostsReconciled := make(chan struct{})
	cliTransport, err := agentcli.New(cfg.DataDir, store)
	if err != nil {
		return fmt.Errorf("agent CLI transport: %w", err)
	}
	cliTransport.HostID = hostIdentity.HostID
	defer func() { _ = cliTransport.Close() }()

	reviewerChatsRecovered := make(chan struct{})
	reviewers, err := reviewer.NewResolver()
	if err != nil {
		stop()
		lcStack.Stop()
		if cdcErr := cdcPipe.Stop(); cdcErr != nil {
			log.Error("cdc pipeline shutdown", "err", cdcErr)
		}
		return fmt.Errorf("reviewer resolver: %w", err)
	}
	sessionSvc, reviewSvc, wiredSessMgr, err := startSession(ctx, gate, cfg, runtimeAdapter, store, lcStack.LCM, lcStack.ArtifactVersions, messenger, notificationWriter, agents, agentSvc, browserAuthority, chatLauncher{svc: chatSvc, persistentHostReconcileDone: persistentHostsReconciled}, reviewerChatsRecovered, settingsSvc, tracker, codexOperationGate, reviewers, reviewRefresher, log, cliTransport)
	if err != nil {
		stop()
		lcStack.Stop()
		if cdcErr := cdcPipe.Stop(); cdcErr != nil {
			log.Error("cdc pipeline shutdown", "err", cdcErr)
		}
		return fmt.Errorf("wire session service: %w", err)
	}
	sessionSvc.SetChatProviderPreserver(chatSvc.PreservesProviderOnRestart)
	memoryReader := usagesvc.NewMemoryReader(usagesvc.MemoryReaderDeps{
		Store: store, Runtime: runtimeAdapter, Reviewers: store, CacheTTL: 2 * time.Second,
		ChatHostPID: func(id domain.SessionID) (int, bool) {
			return persistenthost.HostPID(cfg.DataDir, string(id))
		},
		// The desktop shell spawns an app-owned daemon, so its parent is
		// the Electron main process and that tree is the rest of AO. Once
		// Electron dies the daemon is reparented to init, whose tree is the
		// whole host, so PID 1 is never a root.
		AppRootPIDs: func() []int {
			roots := []int{os.Getpid()}
			if p := os.Getppid(); p > 1 && os.Getenv("AO_OWNER") == "app" {
				roots = append(roots, p)
			}
			// The tmux server behind AO's sessions detaches and reparents to
			// init, so it is a descendant of neither of the above.
			if pid, ok := runtimeAdapter.ServerPID(context.Background()); ok {
				roots = append(roots, pid)
			}
			return roots
		},
	})
	sessMgr = wiredSessMgr
	if switcher, ok := wiredSessMgr.(chatsvc.TerminalProviderSwitcher); ok {
		chatSvc.SetTerminalProviderSwitcher(switcher)
	}
	agentAccountSvc = newAgentAccounts(cfg, store, codexHome, agentDeps.CodexAccounts, log)
	agentAccountSvc.SetLimitLog(store)
	store.SetWorkflowAgentResolver(func(ctx context.Context, id domain.ProjectID, r flow.Role) (flow.TaskAgentSettings, error) {
		h := domain.AgentHarness(r.Harness)
		var out flow.TaskAgentSettings
		if err := checkWorkflowAgentReadiness(ctx, agentSvc, r.Harness); err != nil {
			return out, err
		}
		project, ok, err := store.GetProject(ctx, string(id))
		if err != nil || !ok {
			return out, errors.Join(err, errors.New("task project unavailable"))
		}
		cfg := ports.SpawnConfig{Kind: domain.KindTaskAgent, Harness: h}
		if r.Model != "default" {
			cfg.AgentConfig.Model = r.Model
		}
		if r.Effort != "default" {
			cfg.AgentConfig.Effort = r.Effort
			cfg.EffortOverride = true
		}
		models, err := agentSvc.Models(ctx, r.Harness, false)
		if err != nil {
			return out, err
		}
		out, err = workflowAgentSettings(cfg, project.Config, models)
		if err != nil {
			return out, fmt.Errorf("%w: %w", flow.ErrReviewerModel, err)
		}
		out.AccountID, err = agentAccountSvc.NewSessionAccountID(ctx, h)
		if err != nil {
			return out, flow.ErrReviewerAccount
		}
		return out, nil
	})
	go agentAccountSvc.KeepReadingLimits(ctx, time.Minute)
	// The mode-aware messenger, so a Chat original is told as a chat message.
	budgetSvc := &taskbudget.Service{Store: store, Notifications: notificationWriter, Stop: func(stopCtx context.Context, id domain.SessionID) error {
		result, err := sessionSvc.StopAgents(stopCtx, sessionsvc.StopAgentsRequest{Scope: "task", SessionID: id})
		if err != nil {
			return err
		}
		for _, agent := range result.Agents {
			if agent.State == "failed" {
				return fmt.Errorf("budget stop %s: %s", agent.SessionID, agent.Error)
			}
		}
		return nil
	}}
	budgetCtx, cancelBudget := context.WithCancel(ctx)
	budgetDone := make(chan struct{})
	go func() {
		defer close(budgetDone)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			if err := budgetSvc.Reconcile(budgetCtx); err != nil && ctx.Err() == nil {
				log.Warn("task cost enforcement failed", "err", err)
			}
			select {
			case <-budgetCtx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	// Reconcile dispatches per-task jobs. Joining this scanner never joins a
	// provider's cancellation-independent close; pending stops recover on boot.
	defer func() { cancelBudget(); <-budgetDone }()
	chatSvc.SetArtifactRegistrar(sessionSvc.RegisterRetainedArtifact)
	sessionForkSvc := wireSessionFork(store, sessionSvc, wiredSessMgr, chatSvc, chatDrivers, agentAccountSvc, lcStack.ArtifactVersions, lifecycleMessenger, log)
	chatSvc.SetUsageLimitAccounts(agentAccountSvc)
	if mover, ok := wiredSessMgr.(chatsvc.AccountHandoffMover); ok {
		chatSvc.SetAccountHandoff(settingsSvc.AccountHandoffEnabled, agentAccountSvc, mover)
	}
	if wired, ok := sessMgr.(interface {
		SetAgentAccounts(ports.AgentAccountLaunchEnv)
	}); ok {
		wired.SetAgentAccounts(agentAccountSvc)
	}
	if stopper, ok := sessMgr.(interface {
		ExitAgentsOnAccount(context.Context, string) error
	}); ok {
		agentAccountSvc.SetAgentStopper(stopper.ExitAgentsOnAccount)
	}
	sessionSvc.SetComputerLoginCheck(agentAccountSvc.RunsOnComputerLogin)
	// A chat refused its credentials keeps asking for a sign-in until a reading
	// of its own account finds the login working again, however it came back.
	agentAccountSvc.SetLoginConfirmed(func(account domain.AgentAccount, at time.Time) {
		go func() {
			waiting, err := store.ConversationsAwaitingLogin(ctx)
			if err != nil {
				log.Warn("list chats awaiting sign-in", "error", err)
				return
			}
			for _, conversation := range waiting {
				id, err := agentAccountSvc.SessionAccountID(ctx, conversation.SessionID, conversation.Harness)
				if err != nil || id != account.ID {
					continue
				}
				if _, err := store.ConfirmConversationLogin(ctx, conversation.ConversationID, at, time.Now().UTC()); err != nil {
					log.Warn("clear chat sign-in demand", "conversation", conversation.ConversationID, "error", err)
				}
			}
		}()
	})
	if agentSvc != nil {
		agentSvc.SetSavedDefaultSignIn(agentAccountSvc.DefaultSignIn)
		agentSvc.SetSavedDefaultLaunchEnv(agentAccountSvc.DefaultLaunchEnv)
		agentAccountSvc.SetDefaultChanged(func(p domain.AgentAccountProvider) {
			harness := map[domain.AgentAccountProvider]domain.AgentHarness{
				domain.AgentAccountProviderClaude: domain.HarnessClaudeCode,
				domain.AgentAccountProviderCodex:  domain.HarnessCodex,
			}[p]
			if harness != "" {
				agentSvc.InvalidateAgentAuthentication(string(harness))
			}
		})
		agentSvc.WarmModelCatalogs(ctx)
	}

	if fenced, ok := sessMgr.(interface{ SetPersistentHostReconcileDone(<-chan struct{}) }); ok {
		fenced.SetPersistentHostReconcileDone(persistentHostsReconciled)
	}
	if wake, ok := sessMgr.(interface {
		WakeHibernatedChat(context.Context, domain.SessionID) error
	}); ok {
		chatSvc.SetWakeCallback(func(requestCtx context.Context, id domain.SessionID) error {
			wakeCtx, cancel := context.WithCancel(requestCtx)
			stopOnShutdown := context.AfterFunc(ctx, cancel)
			defer stopOnShutdown()
			defer cancel()
			return wake.WakeHibernatedChat(wakeCtx, id)
		})
	}
	if tunable, ok := sessMgr.(interface {
		SetModelCatalog(interface {
			Models(context.Context, string, bool) (ports.AgentModelCatalog, error)
		})
	}); ok {
		tunable.SetModelCatalog(agentSvc)
	}

	sessMgr.SetTerminalInputGate(termMgr)
	sessionImportSvc := sessionimport.New(store, cfg.DataDir, chatDrivers.SupportsChat)
	sessMgr.SetImportArchiveRefresher(sessionImportSvc)
	lifecycleMessenger.Bind(sessionLifecycleMessenger{sessionLifecycle: sessMgr, feedback: chatSvc})
	lcStack.LCM.SetCompletionTerminator(sessMgr)
	// Lifecycle reactions deliberately do not hold Session Manager's input
	// lease: they reach the agent through sessMgr.Send, which leases its own
	// pane writes. Holding it here deadlocked every reaction to a hibernated
	// Chat session, because waking it waits for admitted input to drain.
	lcStack.LCM.SetSessionOperationGate(sessMgr)
	termMgr.SetSessionInputLease(sessMgr)
	githubRepos := newGitHubRepoResolver(log)
	if githubRepos != nil {
		sessionSvc.SetGitHubRepositoryResolver(githubRepos)
	}
	projectSvc := projectsvc.NewWithDeps(projectsvc.Deps{Store: store, Sessions: sessionSvc, DefaultHarness: domain.AgentHarness(cfg.Agent), Logger: log, GitHubRepos: githubRepos})
	go projectSvc.WarmCanonicalRepos(ctx)
	reportSessions, ok := sessMgr.(reportSemanticSession)
	if !ok {
		return errors.New("wire report delivery: session manager lacks semantic send support")
	}
	var reportCoordinator *reportsvc.Coordinator
	reportSvc := reportsvc.New(reportsvc.Deps{Store: store, OnCreated: func(domain.ReportRecord) {
		if reportCoordinator != nil {
			reportCoordinator.Wake()
		}
	}})
	reportCoordinator = reportsvc.NewCoordinator(reportsvc.CoordinatorDeps{
		Store:    store,
		Delivery: reportSemanticDelivery{chat: chatSvc, sessions: reportSessions, store: store},
	})
	reportCoordinator.DispatchGate = gate
	chatSvc.SetReportCoordinator(reportCoordinator)
	reportDeliveryDone := reportCoordinator.Start(ctx)
	coordinationSessions, ok := sessMgr.(coordinationSession)
	if !ok {
		return errors.New("wire work coordination: session manager lacks semantic input support")
	}
	hookActivity := hookprocess.New(lcStack.LCM, store, runtimeAdapter, nil, log)
	var workQueueSvc *workqueuesvc.Service
	workflowReview, ok := reviewSvc.(*reviewsvc.Service)
	if !ok {
		return errors.New("workflow review receiver unavailable")
	}
	workflowGitHub, _ := newGitHubSCMProvider(log)
	if workflowGitHub != nil {
		store.SetWorkflowPublisherResolver(workflowGitHub.WorkflowPublisher)
	}
	workflowCoordinator.ReviewProvider = workflowGitHub
	workflowCoordinator.Reviewers = workflowReview.TaskReviewerSettings
	coordinationSvc := coordinationsvc.New(coordinationsvc.Deps{
		AdmitWorkflowAgent: workflowCoordinator.AdmitAgent,
		DrainWorkflowTurn:  chatSvc.DrainWorkflowTurn,
		Store:              store, Spawner: sessionSvc, InputGate: coordinationSessions, Log: log,
		PauseBoundary: chatSvc.WithPauseBoundary, PauseNotice: recordPauseNotice(store),
		Messenger: coordinationDelivery{sessions: coordinationSessions, chat: chatSvc, store: store},
		OnDispatchReleased: func(project domain.ProjectID) {
			if workQueueSvc != nil {
				workQueueSvc.WakeProject(project)
			}
		},
		QueueNoticeGate: func(ctx context.Context, w domain.CoordinationWork) (func(), bool, error) {
			if workQueueSvc == nil {
				return func() {}, true, nil
			}
			return workQueueSvc.QueueNoticeGate(ctx, w)
		},
		HoldWork: func(ctx context.Context, w domain.CoordinationWork) (bool, error) {
			if workQueueSvc == nil {
				return false, nil
			}
			return workQueueSvc.HoldWork(ctx, w)
		},
		Artifacts: coordinationArtifacts(store), Progress: recordCoordinationProgress(store),
		NativeSupported: func(harness domain.AgentHarness) bool {
			agent, found := agents.Agent(harness)
			signaler, capable := agent.(ports.CoordinationTurnSignaler)
			return found && capable && signaler.EmitsCoordinationTurns()
		},
		RecoverNativeEvents: func(ctx context.Context) error {
			return nativeevents.Drain(ctx, cfg.DataDir, func(ctx context.Context, receipt nativeevents.Receipt) error {
				err := hookActivity.ApplyActivitySignal(ctx, receipt.SessionID, receipt.Signal)
				if errors.Is(err, ports.ErrSessionNotFound) {
					return nil
				}
				return err
			})
		},
	})
	workflowCoordinator.Agents = coordinationSvc
	coordinationSvc.DispatchGate = gate
	if mergeErr := store.ReconcileAOMerges(ctx); mergeErr != nil {
		log.Warn("AO merge reconciliation failed", "err", mergeErr)
	}
	var prActions prsvc.ActionManager
	prReader := newMultiSCMProvider(cfg.GitLab, log)
	prMerger := newMultiSCMMerger(cfg.GitLab, log)
	if prReader != nil && prMerger != nil {
		actions := prsvc.NewActionService(prsvc.ActionDeps{
			Store:         store,
			Merger:        prMerger,
			Reader:        prReader,
			Resolver:      prReader,
			Writer:        store,
			MergeWriter:   store,
			ThreadWriter:  store,
			StateChanger:  prReader,
			StateWriter:   store,
			Commenter:     prReader,
			CommentWriter: store,
			Refresher:     reviewRefresher,
			Attachments:   prReader,
			Stacker:       prReader,
			HeadChecks:    prReader,
			Details:       store,
			Lifecycle:     lcStack.LCM,
			Logger:        log,
		})
		prActions = actions
		lcStack.mergeRecoveryDone = startMergeRecovery(ctx, actions)
	} else {
		log.Warn("pr action service disabled: no usable SCM provider")
	}

	queueCLIPath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve queue CLI executable: %w", err)
	}
	taskRuntime := workqueuesvc.SessionRuntime{FeedbackReady: lcStack.LCM.ReviewFeedbackReady, CLIPath: queueCLIPath, Merger: prActions, Sessions: sessionSvc, Coordination: coordinationSvc, Store: store, Reviews: reviewSvc}
	workQueueSvc = workqueuesvc.New(workqueuesvc.Deps{HostID: hostIdentity.HostID, Attachments: attachmentstore.New(cfg.DataDir), Store: store, Notifications: notificationWriter, Defaults: workQueueDefaults(settingsSvc, domain.AgentHarness(cfg.Agent)), Runtime: taskRuntime})
	workQueueSvc.DispatchGate = gate
	unsubscribeQueue := cdcPipe.Broadcaster.Subscribe(func(event cdc.Event) {
		workQueueSvc.WakeProject(domain.ProjectID(event.ProjectID))
		coordinationSvc.Wake()
	})
	defer unsubscribeQueue()
	if err := workQueueSvc.Recover(ctx); err != nil {
		return fmt.Errorf("recover project work queues: %w", err)
	}
	taskMergeSvc := &workqueuesvc.TaskMergeService{DispatchGate: gate, Store: store, Runtime: taskRuntime}
	memorySvc := memories.New(settingsSvc, store)
	memorySyncDone := memorySvc.Start(ctx)
	workQueueDone := workQueueSvc.Start(ctx)
	coordinationDone := coordinationSvc.Start(ctx)
	defer func() {
		stop()
		<-memorySyncDone
		<-workQueueDone
		<-coordinationDone
		<-reportDeliveryDone
	}()
	lcStack.trackerDone = startTrackerIntake(ctx, cfg, store, sessionSvc, tracker, log)

	hostCommands := systemexec.New(cfg.DataDir)
	systemChecks := systemcheck.New(agentSvc, hostCommands)
	privateNPMPrefixes := map[systeminstall.Target]string{}
	if prefix, err := opencodev2.V2NPMPrefix(); err == nil {
		privateNPMPrefixes[systeminstall.TargetOpencodeV2] = prefix
	}
	privateInstallerHomes := map[systeminstall.Target]string{}
	if home, err := opencodev2.V2InstallerHome(); err == nil {
		privateInstallerHomes[systeminstall.TargetOpencodeV2] = home
	}
	systemInstall := systeminstall.NewWithDeps(hostCommands, hostCommands, systeminstall.Deps{
		JobStore:              store,
		Verifier:              systeminstall.NewVerifier(agents, hostCommands),
		Sessions:              store,
		Reviewers:             store,
		ManagedRoot:           cfg.ManagedHarnessRoot(),
		Releases:              store,
		PrivateNPMPrefixes:    privateNPMPrefixes,
		PrivateInstallerHomes: privateInstallerHomes,
	})
	systemInstall.DispatchGate = gate
	if err := systemInstall.Recover(ctx); err != nil {
		stop()
		lcStack.Stop()
		if cdcErr := cdcPipe.Stop(); cdcErr != nil {
			log.Error("cdc pipeline shutdown", "err", cdcErr)
		}
		return fmt.Errorf("recover harness install jobs: %w", err)
	}
	sessMgr.SetHarnessUseGate(systemInstall)
	// Harness resolvers prefer AO's managed launchers once an update created them.
	binaryutil.SetManagedBinDir(systemInstall.ManagedBinDir())
	binaryCaches := []harnessBinaryCache{
		resolverBinaryCache{agents: agents},
		chatDrivers,
		reviewers,
		pluginBinaryCache{harness: domain.HarnessCodex, plugin: codexModelPlugin},
	}
	systemInstall.SetBinaryInvalidator(func(target systeminstall.Target) {
		if harness, ok := installedAgentHarness(target); ok {
			invalidateHarnessBinary(agentSvc, harness, binaryCaches...)
		}
	})
	systemInstall.SetOnSucceeded(func(target systeminstall.Target) {
		harness, ok := installedAgentHarness(target)
		if !ok {
			return
		}
		invalidateHarnessBinary(agentSvc, harness, binaryCaches...)
		agentSvc.RecheckAgent(harness)
	})

	// Connect Mobile: the bridge service needs the LAN listener, but the LAN
	// listener needs the built router's handler, which only exists once srv is
	// constructed — and srv's router mounts the mobile controller, which needs
	// the bridge service. Break the cycle with late binding: build bs with LAN
	// left nil, hand its controller into NewWithDeps, then once srv exists,
	// build the LAN listener over srv.Handler() and assign it onto bs.LAN.
	// Shared by the bridge service and the LAN listener. A damaged registry starts empty.
	accessDevices, accessErr := mobilebridge.LoadAccessDevices(mobilebridge.AccessDevicesPath(cfg.DataDir))
	if accessErr != nil {
		log.Warn("load access device registry failed; paired devices must pair again", "err", accessErr)
	}
	pairingCodes := mobilebridge.NewPairingCodes(nil)
	bs := &controllers.BridgeService{
		ConfigPath:  mobilebridge.Path(cfg.DataDir),
		DefaultPort: mobilebridge.DefaultPort,
		Devices:     accessDevices,
		Codes:       pairingCodes,
	}
	// HostID is assigned below, once the identity file has been read.
	mc := &controllers.MobileController{Bridge: bs}
	// Session search: a local, read-only index over past sessions. It starts
	// its own bounded backfill and sweep, so a slow transcript read can never
	// delay the daemon's first response.
	sessionSearchSvc := startSessionSearch(ctx, store, cfg.StateDir, log)

	// Standalone shell terminals: user-opened shells with no agent session
	// behind them. They reuse the same runtime adapter (and therefore the same
	// terminal mux) as session panes, but keep their own ids, storage, and
	// lifetime — see internal/service/shellterm.
	shellTermSvc := startShellTerminals(ctx, cfg, runtimeAdapter, store, projectSvc, sessionSvc, termMgr, log)
	var shellTrackers []shelltermsvc.TerminalTracker
	// Agents started by hand in a shell give its tab their logo and status.
	if rt, ok := runtimeAdapter.(shellagent.Runtime); ok {
		shellAgents := shellagent.NewManager(ctx, rt, agents, log)
		shellTrackers = append(shellTrackers, shellAgents)
		termMgr.SetShellAgents(shellAgents)
	}
	// Titles are followed whether or not any terminal UI is open.
	if rt, ok := runtimeAdapter.(ports.TerminalTitleWatcher); ok {
		titles := terminaltitle.NewManager(ctx, rt, store, log)
		shellTrackers = append(shellTrackers, titles)
		go titles.Run(ctx, cdcPipe.Broadcaster)
	}
	shellTermSvc.DispatchGate = gate
	shellTermSvc.SetTerminalTrackers(ctx, shellTrackers...)
	agentAuthSvc := agentauth.NewWithAgentResolver(hostCommands, agentSvc, shellTermSvc, cfg.DataDir)
	defer agentAuthSvc.Close()
	agentSvc.SetCodexAccountLoginTerminalOpener(shellTermSvc)
	agentAccountSvc.SetTerminals(shellTermSvc)
	// Replace the teardown-only closer used during startup with the service
	// that also tracks live terminals and coordinates new shell creation.
	sessMgr.SetShellTerminalCloser(shellTermSvc)
	var (
		usageCollector *usagesvc.Collector
		usagePipeline  *usagepipeline.Pipeline
	)

	if roots, rootsErr := usagesvc.DefaultSourceRoots(ctx); rootsErr != nil {
		log.Warn("usage collection disabled", "err", rootsErr)
	} else {
		usageCollector = usagesvc.NewCollector(store, roots, func(reconcile bool) {
			if usagePipeline == nil {
				return
			}
			if reconcile {
				usagePipeline.NotifySourcesChanged()
			} else {
				usagePipeline.NotifyInventoryChanged()
			}
		})

		ingestor := usagepipeline.NewIngestor(store, usagepipeline.IngestorConfig{})
		usagePipeline = usagepipeline.NewPipeline(store, ingestor, usagePipelineWatchRoots(roots), usagepipeline.CoordinatorConfig{
			Logger:     log,
			Initialize: usageCollector.BackfillActive,
			Reconcile: func(reconcileCtx context.Context) error {
				return usageCollector.ReconcileSources(reconcileCtx, 0)
			},
			ReconcilePath: usageCollector.ReconcilePath,
		})
		// Safety-net reconcile tick. The pipeline is event-driven otherwise:
		// a silently lost fsnotify watch or a resume transcript that arrived
		// without a hook would otherwise never be re-checked. NotifySourcesChanged
		// fans into the coordinator's refresh, which reconciles sources (registering
		// continuation transcripts) and rebuilds the watch set. Survives
		// coordinator restarts because the pipeline forwards to the live instance.
		go func() {
			ticker := time.NewTicker(usageReconcileTick)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					usagePipeline.NotifySourcesChanged()
				}
			}
		}()
		lcStack.LCM.SetUsageFinalizer(usageCollector)
		if wired, ok := sessMgr.(interface {
			SetBackgroundTaskUsage(sessionmanager.BackgroundTaskUsage)
		}); ok {
			wired.SetBackgroundTaskUsage(usageCollector)
		}
		if wired, ok := sessMgr.(interface {
			SetUsageFlusher(sessionmanager.UsageFlusher)
		}); ok {
			wired.SetUsageFlusher(usagePipeline)
		}
	}
	lcStack.scmDone = startSCMObserver(ctx, store, lcStack.LCM, sessionSvc, cfg.GitLab, reviewRefresher, log)

	// Codex switch recovery is best effort and never blocks unrelated daemon
	// startup. Its own credential gate still protects any local mutation.
	if reconcileErr := agentSvc.ReconcileCodexAccountSwitches(ctx); reconcileErr != nil {
		log.Warn("Codex account switch recovery deferred", "err", reconcileErr)
	}

	// Durable interface-transition recovery is the startup
	// safety boundary. The in-memory input fence disappeared with the previous
	// daemon; every active saga must be closed or explicitly quarantined before
	// binding a usable API, without accidentally reopening input. Runtime/worktree
	// restoration follows in the background after the listener is live.
	if reconcileErr := sessMgr.ReconcileStartupSafety(ctx); reconcileErr != nil {
		stop()
		lcStack.Stop()
		if cdcErr := cdcPipe.Stop(); cdcErr != nil {
			log.Error("cdc pipeline shutdown", "err", cdcErr)
		}
		return fmt.Errorf("reconcile sessions on boot: %w", reconcileErr)
	}
	agentSvc.WarmCodexAccounts()
	scheduledAgents, _ := wiredSessMgr.(automationsvc.AgentSettings)
	automationSvc, automationDone := startAutomations(ctx, hostIdentity.HostID, store, sessionSvc, automationobserver.Config{Logger: log}, gate, scheduledAgents, providerReaders(ctx, store, cfg.DataDir, hostIdentity.HostID, log)...)
	// Stop admissions before waiting on the background group. Also drain
	// on startup errors after the observer has begun dispatching.
	drainSessionWorkers := sync.OnceFunc(func() {
		stop()
		<-automationDone
		backgroundStopCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()
		if err := sessMgr.WaitBackgroundWorkers(backgroundStopCtx); err != nil {
			log.Error("session background worker shutdown", "err", err)
		}
	})
	defer drainSessionWorkers()
	autoReview := autoreview.New(store, nil)
	lcStack.panelReconciliationDone = workflowReview.StartPanelReconciliation(ctx, log)
	workflowSessions, ok := sessMgr.(workflowsvc.Sessions)
	if !ok {
		return errors.New("workflow session receiver unavailable")
	}
	live := workflowsvc.Host{GitHub: workflowGitHub, Versions: lcStack.ArtifactVersions, Coordinator: workflowCoordinator, Sessions: workflowSessions, DrainChatQueue: chatSvc.DrainQueued, Auto: autoReview, Review: workflowReview, Lifecycle: lcStack.LCM, Merge: taskMergeSvc}
	workflowDone := live.Start(ctx, log)
	defer func() { stop(); <-workflowDone }()
	bs.HostID = hostIdentity.HostID
	if mobilebridge.KeepAwakeSupported() {
		ka := mobilebridge.NewKeepAwake(os.Getpid())
		ka.SetLidController(mobilebridge.NewLidAwake(os.Getpid(), os.Getenv("AO_WAKE_HELPER"), cfg.DataDir))
		bs.KeepAwake = ka
	}
	awakeHost := awakesvc.NewHost(os.Getpid(), os.Getenv("AO_WAKE_HELPER"), cfg.DataDir)
	awakeSvc, stopAwake := startAwake(ctx, store, awakeHost, awakesvc.BindingFuncs{
		Session: func(ctx context.Context, id string) (bool, error) {
			row, found, err := store.GetSession(ctx, domain.SessionID(id))
			return found && !row.IsTerminated, err
		},
		Agent:       store.HasAwakeAgentActivity,
		Interrupted: chatSvc.InterruptedAwakeAgents,
		Reconnect:   sessMgr.ReconnectAwakeAgent,
		App:         awakeHost.AppAlive,
	}, log)
	defer stopAwake()

	// Terminal hooks pass the hook process gate: a Claude process other than
	// the session's own must not replace its activity or transcript.
	activity.chat, activity.jobs, activity.runtime = chatSvc, systemInstall, runtimeAdapter
	activity.auth = agentAuthSvc
	srv, err := httpd.NewWithDeps(cfg, log, termMgr, httpd.APIDeps{
		Workflows:           live.Coordinator,
		DaemonUpdate:        updates,
		DispatchGate:        gate,
		SessionForks:        sessionForkSvc,
		Awake:               awakeSvc,
		Projects:            projectSvc,
		ArtifactVersions:    lcStack.ArtifactVersions,
		HostID:              hostIdentity.HostID,
		Endpoints:           bs,
		Agents:              agentSvc,
		CodexAccounts:       agentSvc,
		AgentAccounts:       freshAccountUsage{agentAccountSvc, usagePipeline},
		SystemChecks:        systemChecks,
		Installer:           systemInstall,
		Sessions:            sessionSvc,
		TaskAutoMerge:       store,
		TaskGroups:          store,
		TaskBudgets:         budgetSvc,
		SessionInsights:     wireSessionInsights(store, sessMgr, chatSvc),
		Automations:         automationSvc,
		DesktopWorkspaces:   sessionSvc,
		PRs:                 prActions,
		Reviews:             reviewSvc,
		Notifications:       notifier,
		Reports:             reportSvc,
		Coordination:        coordinationSvc,
		WorkQueue:           workQueueSvc,
		NotificationStream:  notificationHub,
		ClientTimeZone:      clienttz.NewRecorder(ctx, cfg.DataDir),
		DeviceAccess:        bs,
		Import:              importsvc.New(),
		SessionImport:       sessionImportSvc,
		Directories:         fsbrowsersvc.New(),
		ShellTerminals:      shellTermSvc,
		PaneTerminals:       shellTermSvc,
		Cues:                cuesvc.New(cuesvc.Deps{Store: store, Sessions: sessionSvc, Terminals: shellTermSvc}),
		AgentAuth:           agentAuthSvc,
		GitHub:              newGitHubStatusService(prReader),
		Conversations:       chatSvc,
		ConversationSearch:  store,
		Settings:            settingsSvc,
		Memories:            memorySvc,
		CDC:                 store,
		Events:              cdcPipe.Broadcaster,
		Activity:            hookActivity,
		PRRefresh:           reviewRefresher,
		UsageHooks:          usageCollector,
		UsageSummary:        freshUsageSummary{usagesvc.NewSummaryReader(store), usagePipeline},
		UsageReport:         freshUsageReport{usagesvc.NewReportReader(store), usagePipeline},
		UsageLimitHistory:   usagesvc.NewLimitHistoryReader(store, agentAccountSvc),
		UsageLimitSetting:   store,
		SessionMemory:       memoryReader,
		SessionSteps:        lcStack.LCM,
		Mobile:              mc,
		Panes:               paneBroker,
		LinkPreview:         linkpreviewsvc.New(nil),
		SessionSearch:       sessionSearchSvc,
		SessionCapabilities: browserAuthority,
	})
	if err != nil {
		stop()
		lcStack.Stop()
		if cdcErr := cdcPipe.Stop(); cdcErr != nil {
			log.Error("cdc pipeline shutdown", "err", cdcErr)
		}
		return err
	}
	if cliTransport != nil {
		go func() {
			if err := cliTransport.Serve(ctx, srv.Handler()); err != nil && ctx.Err() == nil {
				log.Error("agent CLI transport stopped", "error", err)
			}
		}()
	}

	var usageDone <-chan struct{}

	// Late-bind: the LAN listener shares the exact loopback router instance so
	// the LAN surface and loopback surface never drift apart.
	lan := httpd.NewMobileLAN(srv.Handler(), hostIdentity.HostID, mobilebridge.DefaultPort, log)
	lan.UseDeviceCredentials(accessDevices, pairingCodes)
	bs.LAN = lan

	// Restore Connect Mobile across a daemon restart: if the bridge was left
	// enabled, re-arm the listener on its last port with the same password
	// hash so an already-paired phone keeps working with no new password, and
	// (via bs.RestoreOnBoot) re-apply the secure-pairing proxy against the
	// port Start actually bound. Routed through bs, not lan directly, so the
	// proxy never gets pinned to a dead port after an ephemeral fallback.
	// Saved wake ownership is restored even when Connect Mobile is off.
	// Best-effort: never blocks boot.
	if err := restoreMobileOnBoot(mobilebridge.Path(cfg.DataDir), bs); err != nil {
		log.Warn("restore mobile and awake settings on boot failed", "err", err)
	}

	if usagePipeline != nil {
		usageDone = usagePipeline.Start(ctx)
	}
	// ponytail: 5s tolerates a brief frontend restart; tune if dev hot-reload trips it.
	const supervisorGrace = 5 * time.Second

	if ln, addr, err := supervisor.Listen(cfg.RunFilePath); err != nil {
		// Non-fatal: without the link the daemon still works (e.g. headless "ao daemon"),
		// it just will not auto-stop when a frontend dies. Do not block startup on it.
		log.Warn("supervisor: listener unavailable; frontend-death auto-stop disabled", "err", err)
	} else {
		log.Info("supervisor: listening", "addr", addr)
		sup := supervisor.New(supervisorGrace, func() {
			lifecycle.Record("supervisor_link_lost", map[string]any{"graceMs": supervisorGrace.Milliseconds()})
			srv.RequestShutdownAfterDesktopExit()
		}, log)
		go func() {
			if err := sup.Serve(ctx, ln); err != nil {
				log.Warn("supervisor: serve stopped with error", "err", err)
			}
		}()
	}

	var updateDone chan struct{}
	var startupReconcileDone <-chan struct{}
	var usageLimitResumeDone <-chan struct{}
	var heapProfilesDone <-chan struct{}
	runErr := srv.RunWithReady(ctx, func() {
		heapProfilesDone = startHeapProfiles(ctx, cfg.DataDir, os.Getenv("AO_HEAP_PROFILE_INTERVAL"), log)
		// Agent-readiness warming is advisory and idempotent, and request paths
		// lazily Ensure on demand. Kick it here, after the listener is live, so its
		// bounded subprocess probes no longer contend with the synchronous
		// migration and fencing reconcile that gate the port bind.
		agentSvc.WarmReadiness()
		if updates != nil {
			updateDone = make(chan struct{})
			go func() { defer close(updateDone); updates.Run(ctx) }()
		}
		done := make(chan struct{})
		startupReconcileDone = done
		go func() {
			defer close(done)
			if gate.Wait(ctx) != nil {
				close(persistentHostsReconciled)
				close(reviewerChatsRecovered)
				return
			}
			reconciled := true
			defer lcStack.StartReaperLoop()
			if reconcileErr := reconcilePersistentChatHosts(ctx, cfg.DataDir, store, cfg.AppRunID); reconcileErr != nil {
				reconciled = false
				log.Error("persistent chat host reconciliation on boot failed", "err", reconcileErr)
			}
			close(persistentHostsReconciled)
			// Reviewer-owned Chat controllers wait for persistent host reconciliation.
			// Recover them only after the listener is ready and the gate is closed, or
			// startup can deadlock before the daemon binds its port.
			if reconcileErr := reviewSvc.RecoverChatReviewers(ctx); reconcileErr != nil {
				reconciled = false
				log.Warn("reviewer chat recovery deferred", "err", reconcileErr)
			}
			close(reviewerChatsRecovered)
			if reconcileErr := sessMgr.ReconcileBackground(ctx); reconcileErr != nil {
				reconciled = false
				log.Error("background session reconciliation on boot failed", "err", reconcileErr)
			}
			if reconcileErr := lcStack.ReconcileRuntime(ctx); reconcileErr != nil {
				reconciled = false
				log.Error("background agent-process reconciliation on boot failed", "err", reconcileErr)
			}
			activity.reconciled.Store(reconciled)
		}()
		go func() {
			// The session operation gate skips reconciliation in progress, so
			// a slow provider reconnect must not stall hibernation of others.
			ticker := time.NewTicker(chatHibernateSweepTick)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if !settingsSvc.ChatHibernationEnabled() {
						continue
					}
					if err := sessMgr.HibernateIdleChats(ctx); err != nil && ctx.Err() == nil {
						log.Warn("idle Chat hibernation failed", "err", err)
					}
				}
			}
		}()
		go func() {
			// Boot restore and reconciliation settle which terminated sessions
			// are coming back before this pass looks at any of them.
			select {
			case <-done:
			case <-ctx.Done():
				return
			}
			ticker := time.NewTicker(workspaceCleanupSweepTick)
			defer ticker.Stop()
			for {
				if err := sessMgr.ReconcileWorkspaceCleanup(ctx); err != nil && ctx.Err() == nil {
					log.Warn("workspace cleanup reconcile failed", "err", err)
				}
				reapForkSeeds(ctx, store, log)
				if settings, err := settingsSvc.Get(ctx); err != nil {
					log.Warn("read session retention", "err", err)
				} else if err := sessionSvc.DeleteExpired(ctx, settings.SessionRetentionDays); err != nil && ctx.Err() == nil {
					log.Warn("delete expired sessions failed", "err", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
		resumeDone := make(chan struct{})
		usageLimitResumeDone = resumeDone
		go func() {
			defer close(resumeDone)
			var sweeps sync.WaitGroup
			defer sweeps.Wait()
			// Recovery must attach existing provider work before scheduled retries
			// inspect controller readiness. The durable opt-in survives shutdown.
			select {
			case <-done:
			case <-ctx.Done():
				return
			}
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for {
				if ctx.Err() != nil {
					return
				}
				// The service bounds overlapping scans and provider attempts. A wake
				// must not stop the next tick discovering another session's deadline.
				sweeps.Go(func() {
					if err := chatSvc.ResumeUsageLimitedTurns(ctx); err != nil && ctx.Err() == nil {
						log.Warn("usage-limit auto-resume failed", "err", err)
					}
				})
				sweeps.Go(func() {
					if err := chatSvc.HandoffUsageLimitedTurns(ctx); err != nil && ctx.Err() == nil {
						log.Warn("usage-limit account handoff failed", "err", err)
					}
				})
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
		go func() {
			runHarnessMaintenance(ctx, systemInstall)
		}()
	})

	shutdownFields := map[string]any{"stopAgents": srv.StopAgentsRequested()}
	if cause := context.Cause(ctx); cause != nil && ctx.Err() != nil {
		shutdownFields["cause"] = "signal"
		shutdownFields["signal"] = cause.Error()
	} else if runErr != nil {
		shutdownFields["cause"] = "server_error"
	} else {
		shutdownFields["cause"] = "requested"
	}
	lifecycle.RecordError("daemon_shutdown_begin", runErr, shutdownFields)

	// Both graceful shutdown paths (SIGTERM and POST /shutdown) funnel through
	// srv.Run returning. Desktop exit, including loss of its supervisor, requests
	// agent shutdown; daemon replacement preserves processes for the next boot.

	// Shut the background goroutines down in order: cancel the context FIRST so
	// their loops exit, then wait for them to drain. Doing this explicitly (not
	// via defer) avoids the LIFO trap where a Stop() that blocks on ctx-cancel
	// runs before the cancel: a non-signal exit path would hang otherwise.
	// stop only cancels workers; deferred stopSignals keeps a second automatic
	// SIGTERM from terminating the process while installer restoration runs.
	stop()
	if heapProfilesDone != nil {
		<-heapProfilesDone
	}
	if updateDone != nil {
		<-updateDone
	}
	if usageLimitResumeDone != nil {
		<-usageLimitResumeDone
	}
	installStopCtx, installStopCancel := context.WithTimeout(context.Background(), installerShutdownTimeout)
	if err := systemInstall.Close(installStopCtx); err != nil {
		log.Error("harness installer shutdown", "err", err)
	}
	installStopCancel()
	if startupReconcileDone != nil {
		<-startupReconcileDone
	}
	drainSessionWorkers()
	switchStopCtx, switchCancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	if err := sessMgr.WaitAgentSwitchWorkers(switchStopCtx); err != nil {
		log.Error("interface recovery worker shutdown", "err", err)
	}
	switchCancel()
	codexSwitchStopCtx, codexSwitchCancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	if err := agentSvc.WaitCodexAccountSwitchWorkers(codexSwitchStopCtx); err != nil {
		log.Error("Codex account switch worker shutdown", "err", err)
	}
	codexSwitchCancel()
	// Daemon replacement detaches providers. Desktop exit stops processes
	// while keeping the sessions and worktrees available for resume.
	<-memorySyncDone
	<-workQueueDone
	<-coordinationDone
	queueShutdownCtx, queueShutdownCancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	if err := workQueueSvc.PrepareShutdown(queueShutdownCtx); err != nil {
		log.Error("work queue recovery checkpoint", "err", err)
	}
	queueShutdownCancel()
	chatStopTimeout := cfg.ShutdownTimeout
	if srv.StopAgentsRequested() {
		chatStopTimeout = max(chatStopTimeout, 30*time.Second)
	}
	chatStopCtx, chatCancel := context.WithTimeout(context.Background(), chatStopTimeout)
	if srv.StopAgentsRequested() {
		if err := sessMgr.StopAgentsForQuit(chatStopCtx); err != nil {
			log.Error("desktop quit agent shutdown", "err", err)
		}
		if err := chatSvc.TerminateAll(chatStopCtx); err != nil {
			log.Error("desktop quit chat shutdown", "err", err)
		}
	} else {
		chatSvc.StopAll(chatStopCtx)
	}
	chatCancel()
	if usageDone != nil {
		<-usageDone
	}

	lcStack.Stop()
	bs.ShutdownKeepAwake()
	lanStopCtx, lanCancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer lanCancel()
	if err := lan.Stop(lanStopCtx); err != nil {
		log.Error("mobile LAN listener shutdown", "err", err)
	}
	if err := cdcPipe.Stop(); err != nil {
		log.Error("cdc pipeline shutdown", "err", err)
	}
	return runErr
}

type reportSemanticSession interface {
	SendSemanticWithOptions(context.Context, domain.SessionID, string, string, ports.MessageDeliveryOptions) error
	InterruptTUI(context.Context, domain.SessionID) error
}

type reportSemanticDelivery struct {
	chat     *chatsvc.Service
	sessions reportSemanticSession
	store    interface {
		GetSession(context.Context, domain.SessionID) (domain.SessionRecord, bool, error)
	}
}

func (d reportSemanticDelivery) Submit(ctx context.Context, id domain.SessionID, message, idempotencyKey string, metadata *domain.MessageMetadata) error {
	if d.sessions == nil {
		return reportsvc.ErrReportDeliveryModeUnsupported
	}
	err := d.sessions.SendSemanticWithOptions(ctx, id, message, idempotencyKey, ports.MessageDeliveryOptions{MessageMetadata: metadata})
	if errors.Is(err, sessionmanager.ErrComposerBusy) {
		return fmt.Errorf("%w: %w", reportsvc.ErrOrchestratorBusy, err)
	}
	return err
}

func (d reportSemanticDelivery) Interrupt(ctx context.Context, id domain.SessionID) error {
	if d.store == nil {
		return reportsvc.ErrReportDeliveryModeUnsupported
	}
	rec, ok, err := d.store.GetSession(ctx, id)
	if err != nil {
		return err
	}
	if !ok {
		return sessionmanager.ErrNotFound
	}
	if domain.NormalizeSessionMode(rec.Mode) != domain.SessionModeChat {
		if d.sessions == nil {
			return reportsvc.ErrReportDeliveryModeUnsupported
		}
		return d.sessions.InterruptTUI(ctx, id)
	}
	if d.chat == nil {
		return reportsvc.ErrReportDeliveryModeUnsupported
	}
	err = d.chat.Interrupt(ctx, id)
	if errors.Is(err, chatsvc.ErrNoActiveTurn) {
		return nil
	}
	return err
}

func installedAgentHarness(target systeminstall.Target) (string, bool) {
	if target == systeminstall.TargetClaude {
		return "claude-code", true
	}
	if systeminstall.IsAgentTarget(target) {
		return string(target), true
	}
	return "", false
}

// harnessBinaryCache holds agent plugins that cache the executable they resolved.
type harnessBinaryCache interface {
	InvalidateBinaryResolution(harness domain.AgentHarness)
}

// resolverBinaryCache is the plugins an AgentResolver hands out.
type resolverBinaryCache struct{ agents ports.AgentResolver }

func (c resolverBinaryCache) InvalidateBinaryResolution(harness domain.AgentHarness) {
	if agent, ok := c.agents.Agent(harness); ok {
		if invalidator, ok := agent.(ports.AgentBinaryResolutionInvalidator); ok {
			invalidator.InvalidateBinaryResolution()
		}
	}
}

// pluginBinaryCache is one harness's plugin held outside any resolver.
type pluginBinaryCache struct {
	harness domain.AgentHarness
	plugin  ports.AgentBinaryResolutionInvalidator
}

func (c pluginBinaryCache) InvalidateBinaryResolution(harness domain.AgentHarness) {
	if harness == c.harness {
		c.plugin.InvalidateBinaryResolution()
	}
}

// invalidateHarnessBinary makes the harness's executable resolve again
// everywhere. Launches and install verification, the agent service, Chat
// drivers and model discovery each hold their own plugin instances, each
// caching the path it found: missing one leaves it on the binary from before
// the install.
func invalidateHarnessBinary(readiness ports.AgentReadinessProvider, harness string, caches ...harnessBinaryCache) {
	readiness.InvalidateAgentInstallation(harness)
	for _, cache := range caches {
		cache.InvalidateBinaryResolution(domain.AgentHarness(harness))
	}
}

func usagePipelineWatchRoots(roots usagesvc.SourceRoots) []string {
	return []string{
		roots.ClaudeProjects,
		roots.CodexSessions,
		roots.CodexArchived,
		roots.DeepSeekSessions,
		roots.GrokSessions,
		roots.GrokLegacySessions,
	}
}

// newDaemonLogger returns the daemon's slog logger. It writes to stderr so
// supervisors can capture it separately from any structured stdout protocol
// added later, and, from when openFile is called, to $AO_DATA_DIR/daemon.log so
// the log outlives the process that read it. Run opens the file only after it
// holds the data-dir lock (see deferredLogFile).
func newDaemonLogger() (*slog.Logger, func(dataDir string) func()) {
	file := &deferredLogFile{}
	log := slog.New(slog.NewTextHandler(teeLogWriter{stderr: os.Stderr, file: file}, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return log, func(dataDir string) func() {
		rotating, err := openRotatingLogFile(filepath.Join(dataDir, daemonLogName), maxDaemonLogBytes)
		if err != nil {
			log.Warn("daemon log file unavailable; logging to stderr only", "error", err)
			return func() {}
		}
		file.attach(rotating)
		return func() {
			file.attach(nil)
			rotating.close()
		}
	}
}

// dataDirTakeoverWait covers the capped shutdown stages plus one ordinary
// stage of margin. Installer draining can outlast an ordinary shutdown stage.
func dataDirTakeoverWait(shutdownTimeout, installerShutdownTimeout time.Duration) time.Duration {
	return 8*shutdownTimeout + max(shutdownTimeout, installerShutdownTimeout) + 18*time.Second
}

// lockDataDir takes the data-dir lock. When another AO process holds it, as a
// predecessor still shutting down during a takeover does, it logs and waits up
// to wait for that process to exit, then refuses to start. On a file system
// that cannot lock it returns a nil lock (Release is a no-op) and no error.
func lockDataDir(ctx context.Context, dataDir string, wait time.Duration, log *slog.Logger) (*datadirlock.Lock, error) {
	lock, err := datadirlock.Acquire(ctx, dataDir, 0)
	if errors.Is(err, datadirlock.ErrUnsupported) {
		// Some NFS, SMB and FUSE mounts cannot lock files. Start unguarded, as AO
		// did before the lock, rather than refuse to run on them.
		log.Warn("data dir file system cannot lock files; starting without the single-daemon guard", "err", err)
		return nil, nil
	}
	if !errors.Is(err, datadirlock.ErrLocked) {
		return lock, err
	}
	log.Warn("waiting for another AO process to release the data dir", "err", err, "wait", wait)
	start := time.Now()
	lock, err = datadirlock.Acquire(ctx, dataDir, wait)
	if errors.Is(err, datadirlock.ErrLocked) {
		return nil, fmt.Errorf("%w; waited %s for it to exit, refusing to start", err, wait)
	}
	if err != nil {
		return nil, err
	}
	log.Info("data dir lock acquired", "waited", time.Since(start).Round(time.Millisecond))
	return lock, nil
}

func stabilizeWorkingDirectory(dataDir string) error {
	if dataDir == "" {
		return fmt.Errorf("daemon working directory: data dir is required")
	}
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return fmt.Errorf("daemon working directory: create %s: %w", dataDir, err)
	}
	if err := os.Chdir(dataDir); err != nil {
		return fmt.Errorf("daemon working directory: chdir %s: %w", dataDir, err)
	}
	return nil
}

// newAgentAccounts builds the Claude Code and Codex account catalog. Each
// account is a config folder under the state dir; "This computer" is the CLI's
// own folder, which AO never changes the login of.
func newAgentAccounts(cfg config.Config, store *sqlite.Store, codexHome string, codexAccounts ports.CodexAccountClientFactory, log *slog.Logger) *agentaccounts.Service {
	claudeHome, claudeConfig := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")), ""
	if claudeHome != "" {
		claudeConfig = filepath.Join(claudeHome, ".claude.json")
	} else if home, err := os.UserHomeDir(); err == nil {
		claudeHome, claudeConfig = filepath.Join(home, ".claude"), filepath.Join(home, ".claude.json")
	}
	claudePlugin := claudecodeagent.New()
	providers := []ports.AgentAccountProviderCLI{
		&agentaccount.Claude{
			Binary: claudePlugin.ResolveBinary, DeviceHome: claudeHome, DeviceConfig: claudeConfig,
			// The daemon exports AO's saved keys to itself; the account check
			// must not see one Claude Code's sessions never get.
			DeviceEnv: func(ctx context.Context) map[string]string {
				return claudePlugin.RuntimeCredentialEnv(cfg.DataDir, providerkeys.HoldBack(ctx, nil, cfg.DataDir, "claude-code"))
			},
		},
		&agentaccount.Codex{Binary: codexagent.New().ResolveBinary, Accounts: codexAccounts, DeviceHome: codexHome},
	}
	return agentaccounts.New(store, providers, filepath.Join(cfg.StateDir, "agent-accounts"), nil, log)
}

// claudeModelGate marks Claude models the installed Claude Code is too old to
// use. Other agents' catalogs pass through unchanged.
func claudeModelGate(ctx context.Context, agentID string, catalog ports.AgentModelCatalog) ports.AgentModelCatalog {
	if agentID != string(domain.HarnessClaudeCode) {
		return catalog
	}
	binary := catalog.Metadata["binary"]
	if binary == "" {
		resolved, err := claudecodeagent.New().ResolveBinary(ctx)
		if err != nil {
			return catalog
		}
		binary = resolved
	}
	return claudecodeagent.GateModelCatalog(ctx, binary, catalog)
}

func checkWorkflowAgentReadiness(ctx context.Context, provider ports.AgentReadinessProvider, harness string) error {
	ready, err := provider.EnsureAgentReadiness(ctx, harness, domain.AgentReadinessPurposeLaunch)
	if err != nil {
		return err
	}
	if ready.EffectiveReadiness == domain.AgentReadinessNotReady {
		return flow.ErrReviewerUnavailable
	}
	return nil
}

func workflowAgentSettings(cfg ports.SpawnConfig, project domain.ProjectConfig, models ports.AgentModelCatalog) (flow.TaskAgentSettings, error) {
	var out flow.TaskAgentSettings
	resolved, err := sessionmanager.ResolveSpawnAgentCatalog(cfg, project, models)
	if err != nil {
		return out, err
	}
	out.Model, out.Effort = resolved.Model, resolved.Effort
	for _, model := range models.Models {
		if model.ID == out.Model || out.Model == "" && model.IsDefault {
			out.Model = model.ID
			out.Effort = cmp.Or(out.Effort, model.DefaultEffort)
			return out, nil
		}
	}
	if models.CustomModelEntry == "none" && out.Model != "" {
		return out, fmt.Errorf("model %s unavailable for %s", out.Model, cfg.Harness)
	}
	return out, nil
}
