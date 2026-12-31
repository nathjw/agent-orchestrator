// Package review holds the core code-review logic: triggering a reviewer over a
// worker's worktree, recording review runs, and accepting submitted results.
//
// It is independent of any transport. The daemon's HTTP service
// (internal/service/review) is a thin boundary over this engine today, and the
// same engine can back an in-process CLI trigger later without going through the
// API. Transport-specific concerns (DTOs, error→status mapping) stay in the
// service/controller layers; the orchestration and run-id generation live here.
package review

import (
	stdctx "context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ownedstop"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// ErrInvalid and ErrNotFound let the transport layer map failures to 422/404.
// ErrConflict marks a trigger the caller asked to reject rather than reuse; the
// specific conflicts wrap it so the transport can name which one occurred.
var (
	ErrInvalid  = errors.New("review: invalid input")
	ErrNotFound = errors.New("review: not found")
	ErrConflict = errors.New("review: conflict")

	ErrReviewAlreadyRunning = fmt.Errorf("%w: review already running", ErrConflict)
	// ErrAutoBatchChanged proves that the locked target set no longer
	// matched the selection and no review runs were inserted.
	ErrAutoBatchChanged    = fmt.Errorf("%w: automatic review targets changed", ErrConflict)
	ErrFeedbackOutstanding = fmt.Errorf("%w: outstanding review feedback", ErrConflict)
	ErrHeadAlreadyReviewed = fmt.Errorf("%w: head already reviewed", ErrConflict)
	// ErrPROwnedElsewhere means a named PR belongs to another active session,
	// which a review trigger never takes over.
	ErrPROwnedElsewhere = fmt.Errorf("%w: pull request owned by another session", ErrConflict)
	// ErrHarnessInstallActive means the reviewer's harness is being installed,
	// updated or removed, so a reviewer cannot start on it now.
	ErrHarnessInstallActive = fmt.Errorf("%w: reviewer harness is being updated", ErrConflict)
)

// HarnessUseGate keeps reviewer launches from racing a harness update. The
// release must be called once the reviewer's handle is recorded, so an update
// that starts afterwards sees the reviewer as live.
type HarnessUseGate interface {
	TryBeginHarnessUse(harness domain.AgentHarness) (release func(), ok bool)
}

// Store is the persistence surface the engine needs. *sqlite.Store satisfies it
// in production; tests use a fake.
type Store interface {
	TryAcquireTaskMutation(ctx stdctx.Context, id domain.SessionID) (stdctx.Context, func(), error)
	RecordFailedReviewerLaunch(stdctx.Context, domain.SessionID, domain.ReviewerLaunchFailure, time.Time) error
	SettleReviewerStop(stdctx.Context, domain.SessionID, domain.ReviewerStop, time.Time) error
	ListStoppedTaskReviewers(stdctx.Context) ([]domain.Review, error)
	SetReviewLaunchConfig(ctx stdctx.Context, id, launchID string, config domain.AgentConfig, now time.Time) (bool, error)
	UpsertReview(ctx stdctx.Context, r domain.Review) error
	SetReviewInterfaceMode(ctx stdctx.Context, id string, mode domain.ReviewerInterfaceMode, updatedAt time.Time) (bool, error)
	RestoreReviewLaunchState(ctx stdctx.Context, review domain.Review, now time.Time) (bool, error)
	SetSessionReviewerConfig(ctx stdctx.Context, id domain.SessionID, harness domain.ReviewerHarness, config domain.AgentConfig, updatedAt time.Time) (bool, error)
	GetReviewBySession(ctx stdctx.Context, id domain.SessionID) (domain.Review, bool, error)
	GetReviewBySessionAndHarness(ctx stdctx.Context, id domain.SessionID, harness domain.ReviewerHarness) (domain.Review, bool, error)
	ListReviewsBySession(ctx stdctx.Context, id domain.SessionID) ([]domain.Review, error)
	InsertReviewRun(ctx stdctx.Context, r domain.ReviewRun) error
	UpdateReviewRunResult(ctx stdctx.Context, id string, status domain.ReviewRunStatus, verdict domain.ReviewVerdict, body, githubReviewID string, autoInjectReview bool) (bool, error)
	UpdateReviewAgentSessionID(ctx stdctx.Context, id, agentSessionID string) (bool, error)
	SupersedeStaleRunningReviewRuns(ctx stdctx.Context, sessionID domain.SessionID, prURL, targetSHA, body string) (int64, error)
	CancelRunningReviewRunsBySession(ctx stdctx.Context, sessionID domain.SessionID, body string) (int64, error)
	CancelRunningReviewRunsBySessionAndHarness(ctx stdctx.Context, sessionID domain.SessionID, harness domain.ReviewerHarness, body string) (int64, error)
	GetReviewRun(ctx stdctx.Context, id string) (domain.ReviewRun, bool, error)
	GetReviewRunBySessionPRAndSHA(ctx stdctx.Context, id domain.SessionID, prURL, targetSHA string) (domain.ReviewRun, bool, error)
	GetReviewRunBySessionPRSHAAndHarness(ctx stdctx.Context, id domain.SessionID, prURL, targetSHA string, harness domain.ReviewerHarness) (domain.ReviewRun, bool, error)
	ListReviewRunsBySession(ctx stdctx.Context, id domain.SessionID) ([]domain.ReviewRun, error)
	ListRunningReviewRunsBySession(ctx stdctx.Context, id domain.SessionID) ([]domain.ReviewRun, error)
	ListRecoverableChatReviews(ctx stdctx.Context) ([]domain.Review, error)
	RecordReviewChatControllerError(ctx stdctx.Context, id, message string, now time.Time) (bool, error)
}

// Sessions resolves the worker session under review.
type Sessions interface {
	GetSession(ctx stdctx.Context, id domain.SessionID) (domain.SessionRecord, bool, error)
}

// PRs resolves the PR a worker owns.
type PRs interface {
	ListPRsBySession(ctx stdctx.Context, id domain.SessionID) ([]domain.PullRequest, error)
}

// Projects resolves the per-project reviewer config.
type Projects interface {
	GetProject(ctx stdctx.Context, id string) (domain.ProjectRecord, bool, error)
}

// Deps wires the engine.
type Deps struct {
	// FeedbackCheck verifies fresh provider feedback at the launch boundary.
	FeedbackCheck func(stdctx.Context, domain.PullRequest) error
	// HarnessUse, when set, is held across each reviewer launch.
	HarnessUse HarnessUseGate
	Store      Store
	Sessions   Sessions
	PRs        PRs
	Projects   Projects
	Launcher   Launcher
	// ChatRecoveryDone gates operations that could mistake a recovering reviewer for an exited one.
	ChatRecoveryDone <-chan struct{}
	// ChatHostAbsent checks durable provider ownership, independently of the in-memory controller.
	ChatHostAbsent func(string) bool

	// Clock and NewID are injectable for deterministic tests.
	Clock func() time.Time
	NewID func() string
}

// Engine is the core code-review engine.
type Engine struct {
	ownerStops    ownedstop.Group
	feedbackCheck func(stdctx.Context, domain.PullRequest) error
	harnessUse    HarnessUseGate
	store         Store
	sessions      Sessions
	prs           PRs
	projects      Projects
	launcher      Launcher
	clock         func() time.Time
	newID         func() string

	chatRecoveryDone <-chan struct{}
	chatHostAbsent   func(string) bool

	// triggerMu guards triggerLocks; triggerLocks holds one mutex per worker
	// session so concurrent Trigger calls for the same worker serialise (see
	// lockWorker). Distinct workers never contend.
	triggerMu    sync.Mutex
	triggerLocks map[domain.SessionID]*sync.Mutex
	// resumedChats protects an explicitly reopened conversation from automatic
	// retirement for this live generation. Guarded by triggerMu.
	resumedChats map[string]string
}

const autoReviewFailedRetryLimit = domain.AutoReviewFailedRetryLimit

// New wires an Engine from its dependencies, defaulting the clock and id source.
func New(d Deps) *Engine {
	clock := d.Clock
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	newID := d.NewID
	if newID == nil {
		newID = uuid.NewString
	}
	return &Engine{
		store:         d.Store,
		feedbackCheck: d.FeedbackCheck,
		harnessUse:    d.HarnessUse,
		sessions:      d.Sessions,
		prs:           d.PRs,
		projects:      d.Projects,
		launcher:      d.Launcher,
		clock:         clock,
		newID:         newID,
		triggerLocks:  make(map[domain.SessionID]*sync.Mutex),
		resumedChats:  make(map[string]string),

		chatRecoveryDone: d.ChatRecoveryDone,
		chatHostAbsent:   d.ChatHostAbsent,
	}
}

// lockWorker serialises Trigger calls for a single worker session and returns
// the unlock func. Without it, two concurrent triggers for the same worker can
// both pass the per-commit idempotency check and each spawn a reviewer against
// the same deterministic handle, leaving two running runs for one commit (#242).
//
// The per-worker mutex is created on first use and kept for the lifetime of the
// engine; the entry is a single pointer, so the unbounded-by-session-count map
// is a negligible, bounded-in-practice cost.
func (e *Engine) lockWorker(id domain.SessionID) func() {
	e.triggerMu.Lock()
	mu, ok := e.triggerLocks[id]
	if !ok {
		mu = &sync.Mutex{}
		e.triggerLocks[id] = mu
	}
	e.triggerMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

// waitForChatRecovery keeps a missing startup controller from being treated as
// proof of exit. Recovery itself bypasses this gate; provider result callbacks
// must also remain available while native conversations reconnect.
func (e *Engine) waitForChatRecovery(ctx stdctx.Context) error {
	if e.chatRecoveryDone == nil {
		return nil
	}
	select {
	case <-e.chatRecoveryDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// TriggerResult is the outcome of a trigger: the (new or existing) run, the live
// reviewer pane's handle so the UI can attach its terminal, and whether a new
// pass was started (false when an existing run for the same commit was reused).
type TriggerResult struct {
	// NotAccepted is proof that a workflow batch failed before run
	// creation or panel dispatch. A missing run ID alone is inconclusive.
	NotAccepted      bool `json:"-"`
	Run              domain.ReviewRun
	ReviewerHandleID string
	Created          bool
	Reviews          []PRReviewState
	Runs             []domain.ReviewRun
	CreatedRuns      []domain.ReviewRun
	ReviewerSurface  domain.ReviewerSurface
	// SkipReason is set only for a normal automatic-trigger policy race, such
	// as the worker becoming active after the coordinator's initial read.
	SkipReason string
}

// SessionReviews is a worker's review state: the live reviewer handle plus its
// recorded passes, newest first.
type SessionReviews struct {
	ReviewerHandleID      string
	ReviewerHarness       domain.ReviewerHarness
	ReviewerActivityState domain.ActivityState
	Runs                  []domain.ReviewRun
	Reviews               []PRReviewState
	ReviewerSurface       domain.ReviewerSurface
	// ActiveReviewers lists every reviewer with a live pane or running pass,
	// selected reviewer first, so clients can open each of several reviewers
	// working on the same worker at once.
	ActiveReviewers []domain.ReviewerSurface
}

// CancelResult is the review state after a reviewer pane cancellation.
type CancelResult struct {
	ReviewerHandleID string
	Reviews          []PRReviewState
	CancelledRuns    []domain.ReviewRun
}

// TerminateResult reports the reviewer pane hard-teardown performed because
// the owning worker session is leaving its live lifecycle.
type TerminateResult struct {
	ReviewerHandleID string
	CancelledRuns    []domain.ReviewRun
}

// RestoreReviewerResult reports an idle reviewer pane restored alongside its
// worker session.
type RestoreReviewerResult struct {
	ReviewerHandleID string
	Restored         bool
}

// AutoBatch pins the eligible heads for a workflow-selected native pass.
type AutoBatch struct {
	EffectKey     string
	PanelBatchID  string
	Heads         map[string]string
	ReconcileOnly bool
}

// WorkflowBatchID correlates the persisted primary runs with one native
// launch, including when the workflow loses its response.
func WorkflowBatchID(effectKey string) string { return "native-" + effectKey }

// TriggerOptions selects the reviewer, its surface, and the same-commit policy
// for one trigger.
type TriggerOptions struct {
	Expected        *AutoBatch
	RequestedReview *domain.ReviewRequest
	// Harness and Config override the resolved reviewer for this pass only.
	Harness domain.ReviewerHarness
	Config  domain.AgentConfig
	Source  domain.ReviewTriggerSource
	// InterfaceMode chooses Chat or Terminal for the reviewer; empty keeps the
	// reviewer's persisted surface or the adapter default.
	InterfaceMode domain.ReviewerInterfaceMode
	// PRURL restricts the pass to one of the worker's PRs; empty reviews every
	// eligible PR on the session.
	PRURL string
	// RejectReviewedHead turns "nothing new to review" into an error instead of
	// a silent reuse: ErrReviewAlreadyRunning when a pass is already running on
	// a PR head, ErrHeadAlreadyReviewed when every head already has a review.
	RejectReviewedHead bool
	// Rerun reviews every open PR head again even when it already has a review,
	// and lets a different reviewer run alongside one that is still running.
	// The same reviewer is never started twice on one head at the same time:
	// a person's rerun reuses that running pass, an agent's rerun is told so.
	Rerun bool
	// BranchPRLookupFoundNone reports that the caller looked up open PRs from
	// the worker's branch just before this trigger and found none, so a
	// no-PR error may say so.
	BranchPRLookupFoundNone bool
}

// TriggerWithOptions starts reviews for every PR on the worker session that needs review.
// It reuses running/up-to-date runs, retries failed/current changes-requested
// heads, and uses one reviewer pane for every new run in the batch. Automatic
// retries against the same PR head stop after three failed auto-review runs.
//
// An empty override keeps the project's configured reviewer. A known one runs
// this pass under it without editing project config, so picking a reviewer for
// one session cannot change what any other session in the project runs. The
// harness-change path below already handles the swap by respawning the pane.
func (e *Engine) TriggerWithOptions(ctx stdctx.Context, workerID domain.SessionID, opts TriggerOptions) (out TriggerResult, triggerErr error) {
	if opts.Source == domain.ReviewTriggerAuto && (opts.Expected == nil || opts.Expected.EffectKey == "") && !opts.Rerun && !opts.RejectReviewedHead {
		return TriggerResult{SkipReason: "workflow_owned"}, nil
	}
	return e.triggerBatch(ctx, workerID, opts)
}

func (e *Engine) triggerBatch(ctx stdctx.Context, workerID domain.SessionID, opts TriggerOptions) (out TriggerResult, triggerErr error) {
	// Classify admission failures at their source. The same errors can
	// also surface after a run insert or a synthesis launch.
	started := false
	if opts.Expected != nil {
		defer func() {
			if triggerErr != nil && !started {
				out.NotAccepted = true
			}
		}()
	}
	if opts.RequestedReview != nil && !domain.PRReviewWorkflowEnabled {
		return TriggerResult{}, fmt.Errorf("%w: PR Review is temporarily disabled", ErrInvalid)
	}
	override, overrideConfig, source, mode := opts.Harness, opts.Config, opts.Source, opts.InterfaceMode
	if source == "" {
		source = domain.ReviewTriggerManual
	}
	if (opts.Rerun || opts.RejectReviewedHead) && source == domain.ReviewTriggerAuto {
		return TriggerResult{}, fmt.Errorf("%w: automatic review cannot request a rerun or same-commit rejection", ErrInvalid)
	}
	if workerID == "" {
		return TriggerResult{}, fmt.Errorf("%w: worker session id is required", ErrInvalid)
	}
	if override != "" && !override.IsKnown() {
		return TriggerResult{}, fmt.Errorf("%w: unknown reviewer harness %q", ErrInvalid, override)
	}
	switch source {
	case domain.ReviewTriggerManual, domain.ReviewTriggerAgent, domain.ReviewTriggerAuto:
	default:
		return TriggerResult{}, fmt.Errorf("%w: unknown review trigger source %q", ErrInvalid, source)
	}
	if mode != "" && mode != domain.ReviewerInterfaceChat && mode != domain.ReviewerInterfaceTUI {
		return TriggerResult{}, fmt.Errorf("%w: unknown reviewer interface mode %q", ErrInvalid, mode)
	}
	if source == domain.ReviewTriggerAuto && mode != "" {
		return TriggerResult{}, fmt.Errorf("%w: automatic review cannot override interface mode", ErrInvalid)
	}

	// Serialise concurrent triggers for this worker so the idempotency check
	// below (and the reviewer spawn that follows it) can't be raced into a
	// double-spawn. Held across the spawn deliberately: the loser then re-reads
	// the freshly-recorded run and short-circuits to Created:false.
	if err := e.waitForChatRecovery(ctx); err != nil {
		return TriggerResult{}, err
	}
	unlock := e.lockWorker(workerID)
	defer unlock()

	worker, ok, err := e.sessions.GetSession(ctx, workerID)
	if err != nil {
		return TriggerResult{}, err
	}
	if !ok {
		return TriggerResult{}, fmt.Errorf("%w: worker session %q", ErrNotFound, workerID)
	}
	if err := worker.TaskType.Require(worker.TaskType.Eligibility().ImplementationReview || opts.RequestedReview != nil && worker.TaskType.Eligibility().RequestedPRReview); err != nil {
		return TriggerResult{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if opts.RequestedReview != nil {
		request := opts.RequestedReview
		if request.TaskID != workerID || source == domain.ReviewTriggerAuto {
			return TriggerResult{}, ErrInvalid
		}
		if run, found, err := e.store.GetReviewRun(ctx, request.ID); err != nil {
			return TriggerResult{}, err
		} else if found {
			return TriggerResult{Run: run, Runs: []domain.ReviewRun{run}}, nil
		}
	}
	if worker.ExecutionBlocked() {
		return TriggerResult{}, fmt.Errorf("%w: session execution is paused", ErrInvalid)
	}
	if source == domain.ReviewTriggerAuto {
		if reason := autoReviewSessionReason(worker, e.clock()); reason != "" {
			return TriggerResult{SkipReason: reason}, nil
		}
	}
	if worker.IsTerminated {
		return TriggerResult{}, fmt.Errorf("%w: worker session %q is terminated", ErrInvalid, workerID)
	}
	if worker.Metadata.WorkspacePath == "" {
		return TriggerResult{}, fmt.Errorf("%w: worker session %q has no workspace to review", ErrInvalid, workerID)
	}

	prs, err := e.reviewPRs(ctx, workerID)
	if err != nil {
		return TriggerResult{}, err
	}
	if opts.RequestedReview != nil {
		prs = []domain.PullRequest{opts.RequestedReview.PR}
	}
	if len(prs) == 0 {
		return TriggerResult{}, fmt.Errorf("%w: %s", ErrInvalid, noTrackedPRMessage(worker, opts.BranchPRLookupFoundNone))
	}
	// Only closed or merged PRs are tracked: say so the same way, not just
	// that no PR head is open, unless the caller named one of them.
	noOpenPR := ""
	if strings.TrimSpace(opts.PRURL) == "" && !hasOpenPR(prs) {
		noOpenPR = noTrackedPRMessage(worker, opts.BranchPRLookupFoundNone)
	}
	if want := strings.TrimSpace(opts.PRURL); want != "" {
		// A targeted pass reviews only the named PR, matched by API or web URL.
		var only []domain.PullRequest
		for _, pr := range prs {
			if pr.URL == want || pr.HTMLURL == want {
				only = append(only, pr)
			}
		}
		if len(only) == 0 {
			return TriggerResult{}, fmt.Errorf("%w: pull request %s is not tracked for worker %q", ErrNotFound, want, workerID)
		}
		prs = only
	}
	runs, err := e.store.ListReviewRunsBySession(ctx, workerID)
	if err != nil {
		return TriggerResult{}, err
	}

	for _, run := range runs {
		if strings.HasPrefix(run.ID, WorkflowPrefix) && run.Status == domain.ReviewRunRunning {
			return TriggerResult{}, ErrReviewAlreadyRunning
		}
	}
	if err := overrideConfig.Validate(); err != nil {
		return TriggerResult{}, fmt.Errorf("%w: reviewer config: %w", ErrInvalid, err)
	}

	harness, config, err := e.reviewerSelection(ctx, worker)
	if err != nil {
		return TriggerResult{}, err
	}
	if opts.Expected != nil && (source != domain.ReviewTriggerAuto || opts.Rerun || override != harness) {
		return TriggerResult{}, ErrInvalid
	}
	// Reconcile only this worker under its existing lock and account gate.
	// A global panel sweep here could launch unrelated reviewers.
	if opts.Expected != nil && opts.Expected.ReconcileOnly {
		if len(opts.Expected.Heads) != 0 {
			return TriggerResult{}, ErrInvalid
		}
		for _, root := range runs {
			if root.Status != domain.ReviewRunRunning || root.ParentRunID != "" || root.PanelSnapshot == "" || root.Harness != harness {
				continue
			}
			if root.BatchID != opts.Expected.PanelBatchID {
				continue
			}
			store, ok := e.store.(panelStore)
			if !ok || root.SessionID != workerID {
				return TriggerResult{}, ErrInvalid
			}
			started = true
			if err := e.advanceReviewPanel(ctx, store, root); err != nil {
				return TriggerResult{}, err
			}
			return TriggerResult{Run: root, SkipReason: "panel_reconciled"}, nil
		}
		if opts.Expected.PanelBatchID != "" {
			return TriggerResult{SkipReason: "panel_retired"}, nil
		}
	}
	_, hasTaskSettings, err := e.savedTaskReviewerSettings(ctx, workerID)
	if err != nil {
		return TriggerResult{}, err
	}
	if hasTaskSettings && (source == domain.ReviewTriggerAuto || override == "" && overrideConfig.IsZero() && mode == "") {
		rows, err := e.store.ListReviewsBySession(ctx, workerID)
		if err != nil {
			return TriggerResult{}, err
		}
		for i := range rows {
			if rows[i].Slot != "" {
				continue
			}
			if _, err := e.reconcileExitedReviewer(ctx, &rows[i], runs); err != nil {
				return TriggerResult{}, err
			}
		}
		runs, err = e.store.ListReviewRunsBySession(ctx, workerID)
		if err != nil {
			return TriggerResult{}, err
		}
		for _, run := range runs {
			if run.ParentRunID == "" && run.Status == domain.ReviewRunRunning {
				if opts.RejectReviewedHead || opts.Rerun && source == domain.ReviewTriggerAgent {
					return TriggerResult{}, nothingToReviewError(Plan(prs, runs), runs, run.Harness, opts.Rerun, noOpenPR)
				}
				result := TriggerResult{Run: run, Runs: runs, Reviews: Plan(prs, runs)}
				for _, row := range rows {
					if row.ID == run.ReviewID {
						result.ReviewerSurface, result.ReviewerHandleID = reviewerSurface(row), legacyReviewerHandle(row)
					}
				}
				return result, nil
			}
		}
	}
	resolvedHarness := harness
	resolvedConfig := config
	hasHarnessOverride := override != ""
	hasConfigOverride := false
	if hasHarnessOverride {
		harness = override
		if override == resolvedHarness {
			config = mergeReviewerAgentConfig(resolvedConfig, overrideConfig)
			hasConfigOverride = !config.Equal(resolvedConfig)
		} else if !overrideConfig.IsZero() {
			config = mergeReviewerAgentConfig(domain.AgentConfig{}, overrideConfig)
		} else {
			config = domain.AgentConfig{}
		}
	} else if !overrideConfig.IsZero() {
		config = mergeReviewerAgentConfig(config, overrideConfig)
		hasConfigOverride = !config.Equal(resolvedConfig)
	}
	for _, run := range runs {
		if run.ParentRunID == "" && run.PanelSnapshot != "" && run.Status == domain.ReviewRunRunning && (harness != run.Harness || hasConfigOverride || opts.InterfaceMode != "") {
			return TriggerResult{}, fmt.Errorf("%w: cancel the active review panel before changing its main reviewer", ErrReviewAlreadyRunning)
		}
	}
	reviewRows, err := e.store.ListReviewsBySession(ctx, workerID)
	if err != nil {
		return TriggerResult{}, err
	}
	reviewRow, hasReview, err := e.store.GetReviewBySessionAndHarness(ctx, workerID, harness)
	if err != nil {
		return TriggerResult{}, err
	}
	previousReview := reviewRow
	selectedMode := mode
	if selectedMode == "" && hasReview {
		selectedMode = reviewRow.InterfaceMode
	}
	if selectedMode == "" {
		selectedMode = e.launcher.InterfaceMode(harness)
	}
	if selectedMode == domain.ReviewerInterfaceChat && e.launcher.InterfaceMode(harness) != domain.ReviewerInterfaceChat {
		if mode != "" {
			return TriggerResult{}, fmt.Errorf("%w: reviewer %q does not support Chat", ErrInvalid, harness)
		}
		selectedMode = domain.ReviewerInterfaceTUI
	}
	// Another reviewer that is still working keeps running: a worker may ask
	// several reviewers for opinions on the same commit at once. Only idle
	// panes of other reviewers are released.
	if err := e.destroyIdleOtherReviewerHandles(ctx, workerID, harness, reviewRows, runs); err != nil {
		return TriggerResult{}, err
	}
	modeChanging := hasReview && reviewRow.InterfaceMode != "" && reviewRow.InterfaceMode != selectedMode
	secondOpinionOverride := hasConfigOverride || (modeChanging && mode != "")
	if modeChanging {
		hasConfigOverride = true
	}
	if stale, err := e.cancelStaleRunningRuns(ctx, workerID, harness, reviewRow, hasReview, runs); err != nil {
		return TriggerResult{}, err
	} else if stale {
		runs, err = e.store.ListReviewRunsBySession(ctx, workerID)
		if err != nil {
			return TriggerResult{}, err
		}
	}
	hadRunningReviewer := reviewRunsContainRunningForHarness(runs, harness)
	// Compare with the running context, not only the defaults: returning to a
	// default after a one-off override must also replace the idle reviewer.
	if hasReview && !hadRunningReviewer && !reviewRow.AgentConfig.Equal(config) {
		hasConfigOverride = true
	}

	var activePanel domain.ReviewRun
	for _, run := range runs {
		if run.ReviewID == reviewRow.ID && run.ParentRunID == "" && run.PanelSnapshot != "" && run.Status == domain.ReviewRunRunning {
			activePanel = run
			break
		}
	}
	reviews := Plan(prs, runs)
	if source == domain.ReviewTriggerAuto || opts.Rerun || activePanel.ID != "" {
		reviews = Plan(prs, reviewRunsForHarness(runs, harness))
		// Automatic sweeps may discover another eligible PR while this harness is
		// already reviewing one. Reconciliation above has proved the reviewer
		// terminal is still alive, so do not append work to its active batch. A
		// later sweep can start the remaining PR after the current run terminates.
		// Panels also own the main reviewer while collecting reports, so manual
		// triggers must not replace that surface or append a competing panel.
		if hadRunningReviewer {
			// A person's rerun reuses the pass already running for this reviewer;
			// an agent asked for new work and must hear that none started.
			if opts.Rerun && source == domain.ReviewTriggerAgent {
				return TriggerResult{}, nothingToReviewError(reviews, runs, harness, true, noOpenPR)
			}
			reused := firstReusableRun(reviews)
			if activePanel.ID != "" {
				// A targeted request for another PR has no reusable run in its
				// plan. Return the owning panel without creating work for that PR.
				reused = activePanel
			}
			return TriggerResult{
				Run:              reused,
				ReviewerHandleID: legacyReviewerHandle(reviewRow),
				Created:          false,
				Reviews:          reviews,
				Runs:             runs,
				ReviewerSurface:  reviewerSurface(reviewRow),
			}, nil
		}
	}

	due := func(reviewState PRReviewState) bool {
		// A PR that is already up to date has nothing due — unless the caller asked
		// for a different reviewer than the one that produced that verdict. Picking
		// another agent is precisely a request for a second opinion on this commit,
		// so refusing it makes the reviewer choice inert exactly when it is most
		// useful. Ineligible PRs stay excluded: nothing can review those.
		eligible := reviewState.Status == ReviewStateNeedsReview || (source != domain.ReviewTriggerAuto && reviewState.Status == ReviewStateChangesRequested) || (opts.Rerun && reviewState.Status != ReviewStateIneligible)
		if source == domain.ReviewTriggerAuto && autoReviewHeadBlocked(runs, reviewState.PRURL, reviewState.TargetSHA, harness) {
			eligible = false
		}
		switch {
		case reviewState.Status == ReviewStateIneligible:
			return false
		case opts.Rerun:
			// An explicit rerun reviews the head again, except that one reviewer
			// is never started twice on the same head concurrently.
			if headRunningForHarness(runs, reviewState.PRURL, reviewState.TargetSHA, harness) {
				return false
			}
		case opts.RejectReviewedHead:
			// Any pass on this head, running or complete, by any reviewer, means
			// it is not due; the caller asked to hear about that, not reuse it.
			if headHasReview(runs, reviewState.PRURL, reviewState.TargetSHA) {
				return false
			}
		case !eligible && !secondOpinionWanted(reviewState, hasHarnessOverride, secondOpinionOverride, harness):
			return false
		}
		return true
	}
	// Validate the entire requested batch before creating any running rows.
	// A blocked second PR must not strand a phantom run for the first.
	for _, reviewState := range reviews {
		if !due(reviewState) {
			continue
		}
		if e.feedbackCheck != nil && opts.RequestedReview == nil {
			for _, prior := range runs {
				if prior.PRURL == reviewState.PRURL && prior.ParentRunID == "" && prior.Status == domain.ReviewRunRunning && prior.TargetSHA != reviewState.TargetSHA {
					return TriggerResult{}, fmt.Errorf("%w: preceding review %s is still running; wait for its complete feedback", ErrFeedbackOutstanding, prior.ID)
				}
			}
			for _, pr := range prs {
				if pr.URL == reviewState.PRURL {
					if err := e.feedbackCheck(ctx, pr); err != nil {
						return TriggerResult{}, err
					}
				}
			}
		}
	}

	if batch := opts.Expected; batch != nil {
		if batch.ReconcileOnly {
			return TriggerResult{SkipReason: "panel_reconciled"}, nil
		}
		count := 0
		for _, state := range reviews {
			if !due(state) {
				continue
			}
			if batch.Heads[state.PRURL] != state.TargetSHA || state.TargetSHA == "" {
				return TriggerResult{}, ErrAutoBatchChanged
			}
			count++
		}
		if count == 0 || count != len(batch.Heads) {
			return TriggerResult{}, ErrAutoBatchChanged
		}
	}
	now := e.clock()
	// Planning a pass can be a no-op (including after a stop). Do not
	// revive a saved surface until a launch or notification is actually due.
	if !hasReview {
		reviewRow, err = e.upsertReview(ctx, worker, harness, "", "", "", domain.ActivityIdle, now)
		if err != nil {
			return TriggerResult{}, err
		}
	}

	// From this point creation may be partial or a prior run restarted.
	started = true
	var created []domain.ReviewRun
	type staleSupersede struct {
		prURL     string
		targetSHA string
	}
	var pendingSupersedes []staleSupersede
	var restarted []domain.ReviewRun
	batchID := ""
	if opts.Expected != nil {
		batchID = WorkflowBatchID(opts.Expected.EffectKey)
	}
	for _, reviewState := range reviews {
		if !due(reviewState) {
			continue
		}

		if hasConfigOverride {
			pendingSupersedes = append(pendingSupersedes, staleSupersede{prURL: reviewState.PRURL, targetSHA: reviewState.TargetSHA})
			if reviewState.LatestRun != nil && reviewState.LatestRun.Status == domain.ReviewRunRunning && (reviewState.LatestRun.Harness == harness || reviewState.LatestRun.Harness == "") {
				restarted = append(restarted, *reviewState.LatestRun)
				continue
			}
		} else if _, err := e.store.SupersedeStaleRunningReviewRuns(ctx, workerID, reviewState.PRURL, reviewState.TargetSHA, "superseded by a review trigger for a newer commit"); err != nil {
			return TriggerResult{}, err
		}
		if batchID == "" {
			batchID = e.newID()
		}
		run := domain.ReviewRun{
			ID:            e.newID(),
			ReviewID:      reviewRow.ID,
			SessionID:     workerID,
			BatchID:       batchID,
			Harness:       harness,
			TriggerSource: source,
			PRURL:         reviewState.PRURL,
			TargetSHA:     reviewState.TargetSHA,
			Status:        domain.ReviewRunRunning,
			Verdict:       domain.VerdictNone,
			CreatedAt:     now,
			// Completion refreshes this snapshot before delivery. Keeping the
			// trigger-time value also makes a running pass truthful in the API.
			AutoInjectReview: worker.AutoInjectReview,
		}
		if opts.RequestedReview != nil {
			run.ID = opts.RequestedReview.ID
			run.AutoInjectReview = false
		}
		if err := e.store.InsertReviewRun(ctx, run); err != nil {
			if errors.Is(err, domain.ErrDuplicateReviewRun) {
				if existing, ok, getErr := e.store.GetReviewRunBySessionPRSHAAndHarness(ctx, workerID, reviewState.PRURL, reviewState.TargetSHA, harness); getErr != nil {
					return TriggerResult{}, getErr
				} else if ok {
					reviews = replaceReviewLatestRun(reviews, reviewState.PRURL, reviewState.TargetSHA, existing)
					continue
				}
			}
			return TriggerResult{}, err
		}
		created = append(created, run)
		reviews = replaceReviewLatestRun(reviews, reviewState.PRURL, reviewState.TargetSHA, run)
	}
	if len(created) == 0 && len(restarted) == 0 {
		if modeChanging && mode == "" {
			if err := e.stopReviewChatWork(ctx, reviewRow); err != nil {
				return TriggerResult{}, err
			}
			if err := e.setReviewerInterfaceMode(ctx, reviewRow.ID, selectedMode, now); err != nil {
				return TriggerResult{}, err
			}
			if _, err := e.store.UpdateReviewAgentSessionID(ctx, reviewRow.ID, ""); err != nil {
				return TriggerResult{}, err
			}
			reviewRow.InterfaceMode = selectedMode
			reviewRow.ReviewerHandleID = ""
			reviewRow.AgentSessionID = ""
			reviewRow.ProviderConversationID = ""
			reviewRow.ControllerGeneration = ""
		}
		if opts.RejectReviewedHead || (opts.Rerun && source == domain.ReviewTriggerAgent) {
			return TriggerResult{}, nothingToReviewError(reviews, runs, harness, opts.Rerun, noOpenPR)
		}
		return TriggerResult{Run: firstReusableRun(reviews), ReviewerHandleID: legacyReviewerHandle(reviewRow), Created: false, Reviews: reviews, Runs: runs, ReviewerSurface: reviewerSurface(reviewRow)}, nil
	}

	// Cancellation can interrupt prompt readiness after Create. Complete
	// the failed run even when the caller has already gone away.
	markFailed := func(runs []domain.ReviewRun, cause error) error {
		if len(runs) == 0 {
			return cause
		}
		cleanup, cancel := stdctx.WithTimeout(stdctx.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		for _, run := range runs {
			if _, err := e.store.UpdateReviewRunResult(cleanup, run.ID, domain.ReviewRunFailed, domain.VerdictNone, cause.Error(), "", run.AutoInjectReview); err != nil {
				cause = errors.Join(cause, err)
			}
		}
		return cause
	}
	failRuns := func(start int, err error) error { return markFailed(created[start:], err) }

	additional, err := e.additionalReviewers(ctx, worker)
	if err != nil {
		return TriggerResult{}, failRuns(0, err)
	}
	if len(additional) > 0 && len(created) > 0 && len(restarted) == 0 {
		result, panelErr := e.startReviewPanel(ctx, worker, reviewRow, config, selectedMode, created, additional)
		if panelErr != nil {
			return TriggerResult{}, failRuns(0, panelErr)
		}
		return result, nil
	}
	previousHandleID := reviewRow.ReviewerHandleID
	previousAgentSessionID := reviewRow.AgentSessionID
	previousLaunchID := reviewRow.ReviewerLaunchID
	replacingPane := previousHandleID != "" && !modeChanging && selectedMode == domain.ReviewerInterfaceTUI
	deferInitialMessage := modeChanging && previousHandleID != ""
	handleID := ""
	previousStopped := false
	spawned := false
	reviewID := reviewRow.ID
	var replacement LaunchResult
	rollbackReplacement := func(cause error) error {
		rollbackNow := e.clock()
		// Spawn already attempted cleanup on a partial launch. A deferred
		// prompt can fail after Spawn succeeded and published the new pane.
		if spawned {
			cleanup, cancel := stdctx.WithTimeout(stdctx.WithoutCancel(ctx), 10*time.Second)
			cleanupErr := e.launcher.Destroy(cleanup, replacement.HandleID)
			cancel()
			replacement.StopConfirmed = cleanupErr == nil
			if cleanupErr != nil {
				cause = errors.Join(cause, fmt.Errorf("cleanup replacement reviewer: %w", cleanupErr))
			}
		}
		if previousStopped {
			previousReview.ControllerGeneration = ""
			previousReview.ReviewerHandleID = ""
			previousReview.ReviewerActivityState = domain.ActivityExited
		}
		if replacement.HandleID != "" {
			// Keep the replacement visible to Stop until shutdown is confirmed.
			var restore *domain.Review
			if hasReview && (previousReview.RuntimeReleased() || previousReview.IsArchived || modeChanging || replacingPane) {
				restore = &previousReview
			}
			cause = errors.Join(cause, e.recordFailedLaunch(ctx, workerID, reviewID, replacement, restore))
		} else if hasReview {
			var rollbackActivity domain.ActivityState
			if previousReview.RuntimeReleased() || replacingPane {
				// A failed stop must not turn an idle owner into fresh activity.
				rollbackActivity = previousReview.ReviewerActivityState
			}
			rollbackCtx, cancel := stdctx.WithTimeout(stdctx.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if previousReview.IsArchived || modeChanging || (hasConfigOverride && selectedMode == domain.ReviewerInterfaceChat) {
				if ok, rollbackErr := e.store.RestoreReviewLaunchState(rollbackCtx, previousReview, rollbackNow); rollbackErr != nil {
					cause = errors.Join(cause, fmt.Errorf("restore previous reviewer surface: %w", rollbackErr))
				} else if !ok {
					cause = errors.Join(cause, fmt.Errorf("%w: reviewer %q", ErrNotFound, previousReview.ID))
				}
			} else if _, rollbackErr := e.upsertReview(rollbackCtx, worker, harness, previousHandleID, previousAgentSessionID, previousLaunchID, rollbackActivity, now); rollbackErr != nil {
				cause = errors.Join(cause, fmt.Errorf("rollback review row: %w", rollbackErr))
			}
		}
		if previousStopped && !errors.Is(cause, domain.ErrTaskChanged) {
			if replacingPane {
				// A new head can leave work from the prior head outside
				// restarted. Only fail unfinished passes captured for this pane.
				var displaced []domain.ReviewRun
				for _, run := range runs {
					if run.ReviewID == reviewID && run.Status == domain.ReviewRunRunning && run.Verdict == domain.VerdictNone && run.ParentRunID == "" {
						displaced = append(displaced, run)
					}
				}
				cause = markFailed(displaced, cause)
			} else {
				cause = markFailed(restarted, cause)
			}
		}
		return failRuns(0, cause)
	}

	queueRuns := append([]domain.ReviewRun{}, restarted...)
	queueRuns = append(queueRuns, created...)
	queue := reviewQueue(queueRuns)
	launchRun := queueRuns[0]
	launchAgentSessionID := reviewRow.AgentSessionID
	if hasConfigOverride || selectedMode == domain.ReviewerInterfaceChat {
		launchAgentSessionID = ""
	}
	persistedAgentSessionID := launchAgentSessionID
	if !hasConfigOverride && reviewRow.ReviewerHandleID != "" && reviewerPaneReusable(reviewRow, hadRunningReviewer) {
		alive, err := e.launcher.Alive(ctx, reviewRow.ReviewerHandleID, reviewRow.ReviewerLaunchID)
		if err != nil {
			return TriggerResult{}, failRuns(0, err)
		}
		if alive {
			handleID = reviewRow.ReviewerHandleID
		}
	}
	if handleID == "" {
		// Each pass gets a fresh reviewer process on the same stable terminal
		// handle when there is no resumable live agent session to notify.
		releaseHarness, err := e.beginHarnessUse(harness)
		if err != nil {
			return TriggerResult{}, failRuns(0, err)
		}
		defer releaseHarness()
		if err := e.launcher.Preflight(ctx, harness, worker.Metadata.WorkspacePath, selectedMode); err != nil {
			return TriggerResult{}, failRuns(0, fmt.Errorf("reviewer preflight: %w", err))
		}
		// A review owns one Chat controller. Stop it while its durable fence
		// still belongs to it before a config replacement claims a new epoch.
		if hasConfigOverride && !modeChanging && selectedMode == domain.ReviewerInterfaceChat {
			if err := e.stopReviewChatWork(ctx, reviewRow); err != nil {
				return TriggerResult{}, failRuns(0, err)
			}
			previousStopped = true
		}
		launchID := e.newID()
		reviewRow, err = e.upsertReview(ctx, worker, harness, reviewRow.ReviewerHandleID, launchAgentSessionID, launchID, domain.ActivityActive, now)
		if err != nil {
			return TriggerResult{}, rollbackReplacement(err)
		}
		if reviewRow.IsArchived {
			// Chat must be active before its controller can claim ownership. Only
			// reopen once launch work is due; rollback restores the archive on failure.
			reviewRow.IsArchived = false
			reviewRow.ReviewerActivityState = domain.ActivityActive
			if err := e.store.UpsertReview(ctx, reviewRow); err != nil {
				return TriggerResult{}, rollbackReplacement(err)
			}
		}
		if err := e.setReviewerInterfaceMode(ctx, reviewRow.ID, selectedMode, now); err != nil {
			return TriggerResult{}, rollbackReplacement(err)
		}
		projectEnv, err := e.projectEnv(ctx, worker.ProjectID)
		if err != nil {
			return TriggerResult{}, rollbackReplacement(err)
		}
		launchSpec := reviewLaunchSpec(worker, harness, config, launchRun, queue, launchAgentSessionID, launchID)
		if opts.RequestedReview != nil {
			launchSpec.InternalOnly = !opts.RequestedReview.Publish
			launchSpec.ReviewBrief = opts.RequestedReview.Brief
		}
		launchSpec.ProjectEnv = projectEnv
		launchSpec.InterfaceMode = selectedMode
		if replacingPane {
			launchSpec.PreviousPaneID = previousHandleID
		}
		launchSpec.DeferInitialMessage = deferInitialMessage
		if selectedMode == domain.ReviewerInterfaceChat && !hasConfigOverride {
			launchSpec.ProviderConversationID = reviewRow.ProviderConversationID
		}
		replacement, err = e.guardedSpawn(ctx, launchSpec)
		if selectedMode == domain.ReviewerInterfaceTUI {
			// SetReviewInterfaceMode retains the old Chat controller fence
			// until that controller finishes its own shutdown.
			replacement.ControllerGeneration = reviewRow.ControllerGeneration
			// The cleared pane and its replacement can use different backends.
			if replacingPane && (previousHandleID == replacement.ClearedHandleID || previousHandleID == replacement.HandleID) {
				previousStopped = true
				if err != nil && replacement.HandleID == "" {
					// Create failed without a replacement. Settle the cleared
					// pane under the same launch fence as a failed first prompt.
					replacement.HandleID = replacement.ClearedHandleID
					replacement.StopConfirmed = true
				}
			}
		}
		if err != nil {
			return TriggerResult{}, rollbackReplacement(fmt.Errorf("launch reviewer: %w", err))
		}
		spawned = true
		handleID = replacement.HandleID
		if replacement.LaunchID != "" {
			reviewRow.ReviewerLaunchID = replacement.LaunchID
		}
		if replacement.AgentSessionID != "" {
			persistedAgentSessionID = replacement.AgentSessionID
		}
	} else {
		reviewRow, err = e.upsertReview(ctx, worker, harness, handleID, reviewRow.AgentSessionID, reviewRow.ReviewerLaunchID, domain.ActivityActive, now)
		if err != nil {
			return TriggerResult{}, failRuns(0, err)
		}
		launchSpec := reviewLaunchSpec(worker, harness, config, launchRun, queue, reviewRow.AgentSessionID, reviewRow.ReviewerLaunchID)
		launchSpec.InterfaceMode = selectedMode
		if opts.RequestedReview != nil {
			launchSpec.InternalOnly = !opts.RequestedReview.Publish
			launchSpec.ReviewBrief = opts.RequestedReview.Brief
		}
		if err := e.guardedNotify(ctx, handleID, launchSpec); err != nil {
			return TriggerResult{}, failRuns(0, fmt.Errorf("notify reviewer: %w", err))
		}
	}
	for _, stale := range pendingSupersedes {
		if _, err := e.store.SupersedeStaleRunningReviewRuns(ctx, workerID, stale.prURL, stale.targetSHA, "superseded by a review trigger for a newer commit"); err != nil {
			if previousReview.IsArchived || modeChanging {
				return TriggerResult{}, rollbackReplacement(err)
			}
			if handleID != "" {
				_ = e.launcher.Destroy(ctx, handleID)
			}
			return TriggerResult{}, failRuns(0, err)
		}
	}
	if hasConfigOverride && persistedAgentSessionID == "" && reviewRow.ID != "" {
		if _, err := e.store.UpdateReviewAgentSessionID(ctx, reviewRow.ID, ""); err != nil {
			if previousReview.IsArchived || modeChanging {
				return TriggerResult{}, rollbackReplacement(err)
			}
			if handleID != "" {
				_ = e.launcher.Destroy(ctx, handleID)
			}
			return TriggerResult{}, failRuns(0, err)
		}
	}
	reviewRow, err = e.upsertReview(ctx, worker, harness, handleID, persistedAgentSessionID, reviewRow.ReviewerLaunchID, "", now)
	if err != nil {
		if previousReview.IsArchived || modeChanging {
			return TriggerResult{}, rollbackReplacement(err)
		}
		if handleID != "" {
			_ = e.launcher.Destroy(ctx, handleID)
		}
		return TriggerResult{}, err
	}
	if hasConfigOverride && !previousStopped && previousHandleID != "" && previousHandleID != handleID {
		if err := e.launcher.Destroy(ctx, previousHandleID); err != nil {
			if modeChanging {
				return TriggerResult{}, rollbackReplacement(fmt.Errorf("destroy previous reviewer: %w", err))
			}
			if _, rollbackErr := e.upsertReview(ctx, worker, harness, previousHandleID, previousAgentSessionID, "", "", now); rollbackErr != nil {
				return TriggerResult{}, failRuns(0, fmt.Errorf("destroy previous reviewer: %w; rollback review row: %w", err, rollbackErr))
			}
			if handleID != "" {
				if destroyNewErr := e.launcher.Destroy(ctx, handleID); destroyNewErr != nil {
					return TriggerResult{}, failRuns(0, fmt.Errorf("destroy previous reviewer: %w; cleanup replacement reviewer: %w", err, destroyNewErr))
				}
			}
			return TriggerResult{}, failRuns(0, fmt.Errorf("destroy previous reviewer: %w", err))
		}
		previousStopped = true
		if deferInitialMessage {
			launchSpec := reviewLaunchSpec(worker, harness, config, launchRun, queue, persistedAgentSessionID, reviewRow.ReviewerLaunchID)
			launchSpec.InterfaceMode = selectedMode
			if opts.RequestedReview != nil {
				launchSpec.InternalOnly = !opts.RequestedReview.Publish
				launchSpec.ReviewBrief = opts.RequestedReview.Brief
			}
			if err := e.guardedNotify(ctx, handleID, launchSpec); err != nil {
				return TriggerResult{}, rollbackReplacement(fmt.Errorf("notify replacement reviewer: %w", err))
			}
		}
	}
	if spawned {
		saved, err := e.store.SetReviewLaunchConfig(ctx, reviewRow.ID, reviewRow.ReviewerLaunchID, config, e.clock())
		if err != nil {
			return TriggerResult{}, rollbackReplacement(err)
		}
		if !saved {
			return TriggerResult{}, rollbackReplacement(fmt.Errorf("%w: reviewer launch changed before saving config", ErrConflict))
		}
		reviewRow.AgentConfig = config
	}
	for i := range created {
		created[i].ReviewID = reviewRow.ID
	}
	triggerRuns := append([]domain.ReviewRun{}, created...)
	triggerRuns = append(triggerRuns, runs...)
	resultRun := launchRun
	createdFlag := len(created) > 0 || len(restarted) > 0
	return TriggerResult{Run: resultRun, ReviewerHandleID: legacyReviewerHandle(reviewRow), Created: createdFlag, Reviews: reviews, Runs: triggerRuns, CreatedRuns: created, ReviewerSurface: reviewerSurface(reviewRow)}, nil
}

func autoReviewSessionReason(worker domain.SessionRecord, now time.Time) string {
	switch {
	case worker.ExecutionBlocked():
		return "execution_paused"
	case !worker.AutoReviewEnabled:
		return "disabled"
	case worker.Kind != domain.KindWorker:
		return "not_worker"
	case worker.IsTerminated:
		return "terminated"
	case worker.Activity.State != domain.ActivityIdle:
		return "not_idle"
	case worker.Activity.LastActivityAt.IsZero() || now.Sub(worker.Activity.LastActivityAt) < time.Minute:
		return "idle_threshold_not_met"
	default:
		return ""
	}
}

// noTrackedPRMessage explains a trigger with no PR to review and gives the
// exact retry command, since the PR may simply not be discovered yet. It says
// the worker's branch has no open PR only when a lookup found none.
func noTrackedPRMessage(worker domain.SessionRecord, branchLookupFoundNone bool) string {
	retry := fmt.Sprintf("`ao review trigger %s --pr <url>`", worker.ID)
	if branch := strings.TrimSpace(worker.Metadata.Branch); branch != "" && branchLookupFoundNone {
		return fmt.Sprintf("Orchestrator is not tracking an open PR for worker %q yet and found no open PR from its branch %q; if you just opened one, run %s with that PR's URL", worker.ID, branch, retry)
	}
	return fmt.Sprintf("Orchestrator is not tracking an open PR for worker %q yet; if you just opened one, run %s with that PR's URL", worker.ID, retry)
}

// headHasReview reports whether any reviewer has a running or completed pass
// on the PR head. Failed and cancelled passes never produced a review.
func headHasReview(runs []domain.ReviewRun, prURL, targetSHA string) bool {
	for _, run := range runs {
		if run.ParentRunID != "" || run.PRURL != prURL || run.TargetSHA != targetSHA {
			continue
		}
		if run.Status == domain.ReviewRunRunning || run.Verdict == domain.VerdictApproved || run.Verdict == domain.VerdictChangesRequested {
			return true
		}
	}
	return false
}

func headRunningForHarness(runs []domain.ReviewRun, prURL, targetSHA string, harness domain.ReviewerHarness) bool {
	for _, run := range runs {
		if run.ParentRunID == "" && run.PRURL == prURL && run.TargetSHA == targetSHA && run.Status == domain.ReviewRunRunning && (run.Harness == harness || run.Harness == "") {
			return true
		}
	}
	return false
}

// nothingToReviewError explains why a trigger that asked not to reuse silently
// started nothing. It names the first reviewable PR head, so the caller sees
// which commit is already covered and what to do next. noOpenPR, when set,
// explains a session whose tracked PRs are all closed or merged.
func nothingToReviewError(reviews []PRReviewState, runs []domain.ReviewRun, harness domain.ReviewerHarness, rerun bool, noOpenPR string) error {
	for _, review := range reviews {
		if review.Status == ReviewStateIneligible {
			continue
		}
		sha := shortSHA(review.TargetSHA)
		if rerun {
			return fmt.Errorf("%w: %s is already reviewing PR #%d head %s; wait for it, cancel it with `ao review cancel`, or choose another reviewer with --agent", ErrReviewAlreadyRunning, harness, review.PRNumber, sha)
		}
		for _, run := range runs {
			if run.PRURL == review.PRURL && run.TargetSHA == review.TargetSHA && run.Status == domain.ReviewRunRunning {
				return fmt.Errorf("%w: %s is already reviewing PR #%d head %s; wait for its result, or pass --rerun to add another reviewer", ErrReviewAlreadyRunning, run.Harness, review.PRNumber, sha)
			}
		}
		verdict := "reviewed"
		if review.LatestRun != nil && review.LatestRun.Verdict != domain.VerdictNone {
			verdict = string(review.LatestRun.Verdict)
		}
		return fmt.Errorf("%w: PR #%d head %s was already reviewed (%s); push new commits, or pass --rerun to review this commit again. If you just pushed, wait a few seconds and run it again", ErrHeadAlreadyReviewed, review.PRNumber, sha, verdict)
	}
	if noOpenPR != "" {
		return fmt.Errorf("%w: %s", ErrInvalid, noOpenPR)
	}
	return fmt.Errorf("%w: no open PR head to review", ErrInvalid)
}

// hasOpenPR reports whether any of prs is neither closed nor merged.
func hasOpenPR(prs []domain.PullRequest) bool {
	for _, pr := range prs {
		if !pr.Merged && !pr.Closed {
			return true
		}
	}
	return false
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// SwitchReviewer serializes reviewer preference changes with trigger/restore
// and returns the authoritative post-switch review state.
func (e *Engine) SwitchReviewer(
	ctx stdctx.Context,
	workerID domain.SessionID,
	harness domain.ReviewerHarness,
	config domain.AgentConfig,
) (SessionReviews, error) {
	if workerID == "" {
		return SessionReviews{}, fmt.Errorf("%w: worker session id is required", ErrInvalid)
	}
	if harness != "" && !harness.IsKnown() {
		return SessionReviews{}, fmt.Errorf("%w: unknown reviewer harness %q", ErrInvalid, harness)
	}
	if err := config.Validate(); err != nil {
		return SessionReviews{}, fmt.Errorf("%w: reviewer config: %w", ErrInvalid, err)
	}
	if err := e.waitForChatRecovery(ctx); err != nil {
		return SessionReviews{}, err
	}
	unlock := e.lockWorker(workerID)
	defer unlock()

	worker, ok, err := e.sessions.GetSession(ctx, workerID)
	if err != nil {
		return SessionReviews{}, err
	}
	if !ok {
		return SessionReviews{}, fmt.Errorf("%w: worker session %q", ErrNotFound, workerID)
	}
	previousSelected, previousConfig, err := e.reviewerSelection(ctx, worker)
	if err != nil {
		return SessionReviews{}, err
	}
	if ok, err := e.store.SetSessionReviewerConfig(ctx, workerID, harness, config, e.clock()); err != nil {
		if errors.Is(err, domain.ErrWorkflowReviewRunning) {
			return SessionReviews{}, ErrReviewAlreadyRunning
		}
		return SessionReviews{}, err
	} else if !ok {
		return SessionReviews{}, fmt.Errorf("%w: worker session %q", ErrNotFound, workerID)
	}
	if worker.WorkQueueOwned {
		// A cleared queue preference may still select the running reviewer.
		// Resolve the saved choice before releasing any reviewer handles.
		worker, ok, err = e.sessions.GetSession(ctx, workerID)
		if err != nil {
			return SessionReviews{}, err
		}
		if !ok {
			return SessionReviews{}, fmt.Errorf("%w: worker session %q", ErrNotFound, workerID)
		}
	} else {
		worker.ReviewerHarness = harness
		worker.ReviewerConfig = config
	}
	selected, selectedConfig, err := e.reviewerSelection(ctx, worker)
	if err != nil {
		return SessionReviews{}, err
	}
	reviewRows, err := e.store.ListReviewsBySession(ctx, workerID)
	if err != nil {
		return SessionReviews{}, err
	}
	if err := e.destroyOtherReviewerHandles(ctx, workerID, selected, reviewRows); err != nil {
		return SessionReviews{}, err
	}
	if previousSelected == selected && !previousConfig.Equal(selectedConfig) {
		if err := e.resetReviewerRuntimeLocked(ctx, workerID, selected); err != nil {
			return SessionReviews{}, err
		}
	}
	if _, err := e.restoreReviewerLocked(ctx, workerID, worker, selected, selectedConfig, false); err != nil {
		return SessionReviews{}, err
	}
	return e.listLocked(ctx, workerID, selected)
}

func reviewerPaneReusable(reviewRow domain.Review, hadRunningReviewer bool) bool {
	if strings.TrimSpace(reviewRow.AgentSessionID) != "" {
		return true
	}
	return hadRunningReviewer
}

func reviewRunsContainRunningForHarness(runs []domain.ReviewRun, harness domain.ReviewerHarness) bool {
	for _, run := range runs {
		if run.ParentRunID == "" && (run.Harness == harness || run.Harness == "") && run.Status == domain.ReviewRunRunning {
			return true
		}
	}
	return false
}

func (e *Engine) destroyOtherReviewerHandles(ctx stdctx.Context, workerID domain.SessionID, selected domain.ReviewerHarness, reviews []domain.Review) error {
	for _, review := range reviews {
		if review.Harness == selected || review.ReviewerHandleID == "" {
			continue
		}
		if err := e.launcher.Destroy(ctx, review.ReviewerHandleID); err != nil {
			return err
		}
		if err := e.releaseReviewer(ctx, review, false); err != nil {
			return err
		}
		if _, err := e.store.CancelRunningReviewRunsBySessionAndHarness(ctx, workerID, review.Harness, "cancelled because reviewer agent was switched"); err != nil {
			return err
		}
	}
	return nil
}

// destroyIdleOtherReviewerHandles releases other reviewers' panes that have no
// running pass, while leaving any reviewer that is still working alone.
func (e *Engine) destroyIdleOtherReviewerHandles(ctx stdctx.Context, workerID domain.SessionID, selected domain.ReviewerHarness, reviews []domain.Review, runs []domain.ReviewRun) error {
	idle := make([]domain.Review, 0, len(reviews))
	for _, review := range reviews {
		if review.Harness != selected && !reviewRunsContainRunningForReview(runs, review) {
			idle = append(idle, review)
		}
	}
	return e.destroyOtherReviewerHandles(ctx, workerID, selected, idle)
}

func reviewRunsContainRunningForReview(runs []domain.ReviewRun, review domain.Review) bool {
	for _, run := range runs {
		if run.Status == domain.ReviewRunRunning && (run.ReviewID == review.ID || run.Harness == review.Harness) {
			return true
		}
	}
	return false
}

func (e *Engine) resetReviewerRuntimeLocked(ctx stdctx.Context, workerID domain.SessionID, harness domain.ReviewerHarness) error {
	review, ok, err := e.store.GetReviewBySessionAndHarness(ctx, workerID, harness)
	if err != nil || !ok {
		return err
	}
	if review.ReviewerHandleID != "" {
		if err := e.launcher.Destroy(ctx, review.ReviewerHandleID); err != nil {
			return err
		}
		if err := e.releaseReviewer(ctx, review, false); err != nil {
			return err
		}
	}
	if _, err := e.store.UpdateReviewAgentSessionID(ctx, review.ID, ""); err != nil {
		return err
	}
	return nil
}

// RestoreReviewer relaunches the reviewer terminal for a restored worker when
// that worker already has review history. It does not create review_run rows or
// start a review; explicit trigger remains the only path that starts review
// work.
func (e *Engine) RestoreReviewer(ctx stdctx.Context, workerID domain.SessionID) (RestoreReviewerResult, error) {
	return e.restoreReviewer(ctx, workerID, false)
}

// ResumeReviewer explicitly reopens the selected reviewer for a human follow-up.
// Its live Chat generation stays available while the user reads or composes.
func (e *Engine) ResumeReviewer(ctx stdctx.Context, workerID domain.SessionID) (RestoreReviewerResult, error) {
	return e.restoreReviewer(ctx, workerID, true)
}

func (e *Engine) restoreReviewer(ctx stdctx.Context, workerID domain.SessionID, explicitResume bool) (RestoreReviewerResult, error) {
	if workerID == "" {
		return RestoreReviewerResult{}, fmt.Errorf("%w: worker session id is required", ErrInvalid)
	}
	if err := e.waitForChatRecovery(ctx); err != nil {
		return RestoreReviewerResult{}, err
	}
	unlock := e.lockWorker(workerID)
	defer unlock()
	worker, ok, err := e.sessions.GetSession(ctx, workerID)
	if err != nil {
		return RestoreReviewerResult{}, err
	}
	if !ok {
		return RestoreReviewerResult{}, fmt.Errorf("%w: worker session %q", ErrNotFound, workerID)
	}
	if (!worker.TaskType.Eligibility().ImplementationReview && !worker.TaskType.Eligibility().RequestedPRReview) || worker.IsTerminated || worker.Metadata.WorkspacePath == "" {
		return RestoreReviewerResult{}, nil
	}
	harness, config, err := e.reviewerSelection(ctx, worker)
	if err != nil {
		return RestoreReviewerResult{}, err
	}
	return e.restoreReviewerLocked(ctx, workerID, worker, harness, config, explicitResume)
}

// RecoverChatReviewers restores each durable chat reviewer by its persisted
// review row. The worker's current preference must not replace its harness,
// identity or model: that preference may have changed since this reviewer started.
// A matching selected reviewer's explicit approval policy still applies.
func (e *Engine) RecoverChatReviewers(ctx stdctx.Context) error {
	reviews, err := e.store.ListRecoverableChatReviews(ctx)
	if err != nil {
		return err
	}
	var recoveryErrors []error
	if err := e.recoverStoppedTaskReviewers(ctx); err != nil {
		recoveryErrors = append(recoveryErrors, err)
	}
	for _, review := range reviews {
		if _, restoreErr := e.restoreRecoverableChatReviewer(ctx, review); restoreErr != nil {
			if _, recordErr := e.store.RecordReviewChatControllerError(ctx, review.ID, restoreErr.Error(), e.clock()); recordErr != nil {
				recoveryErrors = append(recoveryErrors, fmt.Errorf("record reviewer %s recovery error: %w", review.ID, recordErr))
			}
			recoveryErrors = append(recoveryErrors, fmt.Errorf("recover reviewer %s: %w", review.ID, restoreErr))
		}
	}
	return errors.Join(recoveryErrors...)
}

func (e *Engine) restoreRecoverableChatReviewer(ctx stdctx.Context, review domain.Review) (RestoreReviewerResult, error) {
	unlock := e.lockWorker(review.SessionID)
	defer unlock()
	rows, err := e.store.ListReviewsBySession(ctx, review.SessionID)
	if err != nil {
		return RestoreReviewerResult{}, err
	}
	current, exists := domain.Review{}, false
	for _, row := range rows {
		if row.ID == review.ID {
			current, exists = row, true
			break
		}
	}
	if !exists || current.IsArchived || current.InterfaceMode != domain.ReviewerInterfaceChat ||
		!current.SameRuntime(review) {
		return RestoreReviewerResult{}, nil
	}

	review = current
	worker, ok, err := e.sessions.GetSession(ctx, review.SessionID)
	if err != nil {
		return RestoreReviewerResult{}, err
	}
	if !ok {
		return RestoreReviewerResult{}, fmt.Errorf("%w: worker session %q", ErrNotFound, review.SessionID)
	}
	if (!worker.TaskType.Eligibility().ImplementationReview && !worker.TaskType.Eligibility().RequestedPRReview) || worker.IsTerminated || worker.Metadata.WorkspacePath == "" {
		return RestoreReviewerResult{}, nil
	}
	runs, err := e.store.ListReviewRunsBySession(ctx, review.SessionID)
	if err != nil {
		return RestoreReviewerResult{}, err
	}
	retired, err := e.retireFinishedChatReviewer(ctx, review, runs)
	if errors.Is(err, ports.ErrChatRecoveryInconclusive) {
		// A settled detached provider may still own background work. Preserve
		// its ownership without recreating a completed reviewer runtime.
		return RestoreReviewerResult{}, nil
	}
	if err != nil || retired {
		return RestoreReviewerResult{}, err
	}
	return e.restorePersistedChatReviewerLocked(ctx, worker, review, reviewRunsForReview(runs, review.ID))
}

// retireFinishedChatReviewer retains the saved surface and conversation while
// releasing its provider. Callers hold the worker lock, so a new trigger cannot
// race the running-pass check and shutdown.
func (e *Engine) retireFinishedChatReviewer(ctx stdctx.Context, review domain.Review, runs []domain.ReviewRun) (bool, error) {
	for _, run := range runs {
		if run.ReviewID == review.ID && run.Status == domain.ReviewRunRunning {
			return false, nil
		}
	}
	if review.RuntimeReleased() {
		return true, nil
	}
	e.triggerMu.Lock()
	resumed, keep := e.resumedChats[review.ID]
	if keep && resumed == review.ReviewerLaunchID {
		e.triggerMu.Unlock()
		return false, nil
	}
	delete(e.resumedChats, review.ID)
	e.triggerMu.Unlock()
	if stopped, err := e.launcher.RetireIdleChat(ctx, review.ID); err != nil || !stopped {
		return false, err
	}
	err := e.store.SettleReviewerStop(ctx, review.SessionID, domain.ReviewerStop{Reviews: []domain.Review{review}, IdleOnly: true}, e.clock())
	if errors.Is(err, domain.ErrTaskChanged) {
		return false, ports.ErrChatRecoveryInconclusive
	}
	return err == nil, err
}

// reapFinishedChatReviewers runs on the existing review sweep. Wait for idle
// Chat quiescence after submission so the reviewer can finish its response.
// Recovery also checks durable unfinished turns before retiring an old host.
func (e *Engine) reapFinishedChatReviewers(ctx stdctx.Context) error {
	reviews, err := e.store.ListRecoverableChatReviews(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, candidate := range reviews {
		unlock := e.lockWorker(candidate.SessionID)
		rows, readErr := e.store.ListReviewsBySession(ctx, candidate.SessionID)
		if readErr == nil {
			for _, row := range rows {
				if !row.SameRuntime(candidate) || row.IsArchived || row.InterfaceMode != domain.ReviewerInterfaceChat || row.RuntimeReleased() {
					continue
				}
				runs, runErr := e.store.ListReviewRunsBySession(ctx, row.SessionID)
				if runErr != nil {
					readErr = runErr
					break
				}
				_, readErr = e.retireFinishedChatReviewer(ctx, row, runs)
				if errors.Is(readErr, ports.ErrChatRecoveryInconclusive) {
					readErr = nil // Defer automatic cleanup; this is not proof of death.
				}
				break
			}
		}
		unlock()
		if readErr != nil {
			errs = append(errs, fmt.Errorf("retire reviewer %s: %w", candidate.ID, readErr))
		}
	}
	return errors.Join(errs...)
}

func (e *Engine) restorePersistedChatReviewerLocked(ctx stdctx.Context, worker domain.SessionRecord, review domain.Review, previousRuns []domain.ReviewRun) (RestoreReviewerResult, error) {
	for _, run := range previousRuns {
		if run.Status == domain.ReviewRunRunning && run.PanelSnapshot != "" && !run.PanelDispatched {
			var snapshot panelSnapshot
			if err := json.Unmarshal([]byte(run.PanelSnapshot), &snapshot); err != nil || !snapshot.Parallel {
				return RestoreReviewerResult{}, nil
			}
		}
	}

	if review.ReviewerHandleID != "" {
		alive, err := e.launcher.Alive(ctx, review.ReviewerHandleID, review.ReviewerLaunchID)
		if err != nil {
			return RestoreReviewerResult{}, err
		}
		if alive {
			return RestoreReviewerResult{ReviewerHandleID: review.ReviewerHandleID}, nil
		}
	}
	if review.InterfaceMode == domain.ReviewerInterfaceChat && e.launcher.InterfaceMode(review.Harness) != domain.ReviewerInterfaceChat {
		if err := e.stopReviewChatWork(ctx, review); err != nil {
			return RestoreReviewerResult{}, err
		}
		if _, err := e.store.CancelRunningReviewRunsBySessionAndHarness(ctx, worker.ID, review.Harness, "cancelled because reviewer Chat is unavailable"); err != nil {
			return RestoreReviewerResult{}, err
		}
		if err := e.setReviewerInterfaceMode(ctx, review.ID, domain.ReviewerInterfaceTUI, e.clock()); err != nil {
			return RestoreReviewerResult{}, err
		}
		if _, err := e.store.UpdateReviewAgentSessionID(ctx, review.ID, ""); err != nil {
			return RestoreReviewerResult{}, err
		}
		review.InterfaceMode = domain.ReviewerInterfaceTUI
		review.AgentSessionID = ""
		review.ProviderConversationID = ""
	}
	launchID := e.newID()
	projectEnv, err := e.projectEnv(ctx, worker.ProjectID)
	if err != nil {
		return RestoreReviewerResult{}, err
	}
	releaseHarness, err := e.beginHarnessUse(review.Harness)
	if err != nil {
		return RestoreReviewerResult{}, err
	}
	defer releaseHarness()
	// Recover this review's identity and model from its own persisted history.
	// Apply the configured approval policy only when this is still the selected
	// reviewer; never copy another reviewer's settings or the worker's permissions.
	selected, selectedConfig, err := e.reviewerSelection(ctx, worker)
	if err != nil {
		return RestoreReviewerResult{}, err
	}
	config := review.AgentConfig
	if review.Slot == "" && selected == review.Harness {
		config.Permissions = selectedConfig.Permissions
	}
	spec, err := e.restoredReviewPolicy(ctx, worker, LaunchSpec{ReviewerSlot: review.Slot, ReportOnly: review.Slot != "", ReviewSessionID: review.ID, LaunchID: launchID, WorkerID: worker.ID, ProjectID: worker.ProjectID, ProjectEnv: projectEnv, Harness: review.Harness, AgentConfig: config, WorkspacePath: worker.Metadata.WorkspacePath, AgentSessionID: review.AgentSessionID, ProviderConversationID: review.ProviderConversationID, PreviousRuns: previousRuns, InterfaceMode: review.InterfaceMode})
	if err != nil {
		return RestoreReviewerResult{}, err
	}
	if review.InterfaceMode == domain.ReviewerInterfaceTUI {
		// A Chat downgrade may create a pane before prompt delivery fails.
		// Publish its own launch fence before Create, including for old rows
		// that never had a launch ID.
		review.ReviewerLaunchID = spec.LaunchID
		review.ReviewerHandleID, review.ControllerGeneration = "", ""
		review.ReviewerActivityState = domain.ActivityIdle
		review.UpdatedAt = e.clock()
		if err := e.store.UpsertReview(ctx, review); err != nil {
			return RestoreReviewerResult{}, err
		}
	}
	launch, err := e.guardedRestoreTerminal(ctx, spec)
	if err != nil {
		if launch.HandleID != "" {
			err = errors.Join(err, e.recordFailedLaunch(ctx, worker.ID, review.ID, launch, nil))
		}
		return RestoreReviewerResult{}, fmt.Errorf("restore reviewer: %w", err)
	}
	agentSessionID := review.AgentSessionID
	if launch.AgentSessionID != "" {
		agentSessionID = launch.AgentSessionID
	}
	// RestoreTerminal may already have claimed a new controller. Preserve
	// that claim instead of writing the pre-restore generation back over it.
	review.ControllerGeneration = ""
	review.ReviewerHandleID, review.AgentSessionID, review.ReviewerLaunchID = launch.HandleID, agentSessionID, launch.LaunchID
	review.UpdatedAt = e.clock()
	if err := e.store.UpsertReview(ctx, review); err != nil {
		_ = e.launcher.Destroy(ctx, launch.HandleID)
		return RestoreReviewerResult{}, err
	}
	return RestoreReviewerResult{ReviewerHandleID: launch.HandleID, Restored: true}, nil
}

func (e *Engine) restoreReviewerLocked(
	ctx stdctx.Context,
	workerID domain.SessionID,
	worker domain.SessionRecord,
	harness domain.ReviewerHarness,
	config domain.AgentConfig,
	explicitResume bool,
) (RestoreReviewerResult, error) {
	if err := worker.TaskType.Require(worker.TaskType.Eligibility().ImplementationReview || worker.TaskType.Eligibility().RequestedPRReview); err != nil {
		return RestoreReviewerResult{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	reviewRows, err := e.store.ListReviewsBySession(ctx, workerID)
	if err != nil {
		return RestoreReviewerResult{}, err
	}
	runs, err := e.store.ListReviewRunsBySession(ctx, workerID)
	if err != nil {
		return RestoreReviewerResult{}, err
	}
	// Restoring the selected reviewer must not cancel another reviewer that is
	// still running alongside it; only idle panes of other reviewers go. One
	// whose pane did not survive cannot finish, so its passes are cancelled
	// rather than left looking like a review still in progress.
	if err := e.destroyIdleOtherReviewerHandles(ctx, workerID, harness, reviewRows, runs); err != nil {
		return RestoreReviewerResult{}, err
	}
	for _, other := range reviewRows {
		if other.Harness == harness || !reviewRunsContainRunningForReview(runs, other) {
			continue
		}
		// A Chat reviewer has no pane by design; RecoverChatReviewers restores
		// its durable conversation, so a missing handle is not a dead reviewer.
		if other.InterfaceMode == domain.ReviewerInterfaceChat {
			continue
		}
		if _, err := e.cancelStaleRunningRuns(ctx, workerID, other.Harness, other, true, runs); err != nil {
			return RestoreReviewerResult{}, err
		}
	}
	reviewRow, hasReview, err := e.store.GetReviewBySessionAndHarness(ctx, workerID, harness)
	if err != nil {
		return RestoreReviewerResult{}, err
	}
	if hasReview && reviewRow.IsArchived {
		return RestoreReviewerResult{}, nil
	}
	previousRuns := reviewRunsForHarness(runs, harness)
	if !hasReview && len(previousRuns) == 0 {
		return RestoreReviewerResult{}, nil
	}
	if hasReview && reviewRow.ReviewerHandleID != "" {
		alive, err := e.launcher.Alive(ctx, reviewRow.ReviewerHandleID, reviewRow.ReviewerLaunchID)
		if err != nil {
			return RestoreReviewerResult{}, err
		}
		if alive {
			if explicitResume {
				e.rememberReviewerResume(reviewRow)
			}
			return RestoreReviewerResult{ReviewerHandleID: reviewRow.ReviewerHandleID, Restored: false}, nil
		}
	}
	agentSessionID := ""
	if hasReview {
		agentSessionID = reviewRow.AgentSessionID
	} else {
		reviewRow, err = e.upsertReview(ctx, worker, harness, "", "", "", domain.ActivityIdle, e.clock())
		if err != nil {
			return RestoreReviewerResult{}, err
		}
	}
	if !hasReview {
		reviewRow.InterfaceMode = e.launcher.InterfaceMode(harness)
		if err := e.setReviewerInterfaceMode(ctx, reviewRow.ID, reviewRow.InterfaceMode, e.clock()); err != nil {
			return RestoreReviewerResult{}, err
		}
	} else if reviewRow.InterfaceMode == domain.ReviewerInterfaceChat && e.launcher.InterfaceMode(harness) != domain.ReviewerInterfaceChat {
		if err := e.stopReviewChatWork(ctx, reviewRow); err != nil {
			return RestoreReviewerResult{}, err
		}
		if _, err := e.store.CancelRunningReviewRunsBySessionAndHarness(ctx, worker.ID, harness, "cancelled because reviewer Chat is unavailable"); err != nil {
			return RestoreReviewerResult{}, err
		}
		if err := e.setReviewerInterfaceMode(ctx, reviewRow.ID, domain.ReviewerInterfaceTUI, e.clock()); err != nil {
			return RestoreReviewerResult{}, err
		}
		if _, err := e.store.UpdateReviewAgentSessionID(ctx, reviewRow.ID, ""); err != nil {
			return RestoreReviewerResult{}, err
		}
		reviewRow.InterfaceMode = domain.ReviewerInterfaceTUI
		reviewRow.AgentSessionID = ""
		reviewRow.ReviewerHandleID = ""
		reviewRow.ReviewerActivityState = domain.ActivityExited
		agentSessionID = ""
	}
	launchID := e.newID()
	// A reviewer being relaunched is no longer "exited". Clear that before the
	// launch so clients stop offering Restore for a reviewer that is back, while
	// state the new process reports through its hooks during launch still wins
	// (the finalizing upsert below preserves it).
	restoredActivity := domain.ActivityState("")
	wasExited := reviewRow.ReviewerActivityState == domain.ActivityExited
	if wasExited {
		restoredActivity = domain.ActivityIdle
	}
	reviewRow, err = e.upsertReview(ctx, worker, harness, reviewRow.ReviewerHandleID, agentSessionID, launchID, restoredActivity, e.clock())
	if err != nil {
		return RestoreReviewerResult{}, err
	}
	projectEnv, err := e.projectEnv(ctx, worker.ProjectID)
	if err != nil {
		return RestoreReviewerResult{}, err
	}
	releaseHarness, err := e.beginHarnessUse(harness)
	if err != nil {
		return RestoreReviewerResult{}, err
	}
	defer releaseHarness()
	spec, err := e.restoredReviewPolicy(ctx, worker, LaunchSpec{
		ReviewSessionID:      reviewRow.ID,
		LaunchID:             launchID,
		WorkerID:             worker.ID,
		ProjectID:            worker.ProjectID,
		ProjectEnv:           projectEnv,
		Harness:              harness,
		AgentConfig:          config,
		WorkspacePath:        worker.Metadata.WorkspacePath,
		AgentSessionID:       agentSessionID,
		RequireNativeHistory: harness == domain.ReviewerCodex && strings.TrimSpace(agentSessionID) != "",
		PreviousRuns:         previousRuns,
		InterfaceMode:        reviewRow.InterfaceMode,
	})
	if err != nil {
		return RestoreReviewerResult{}, err
	}
	launch, err := e.guardedRestoreTerminal(ctx, spec)
	if err != nil {
		restoreErr := fmt.Errorf("restore reviewer: %w", err)
		if launch.HandleID != "" {
			restoreErr = errors.Join(restoreErr, e.recordFailedLaunch(ctx, worker.ID, reviewRow.ID, launch, nil))
		} else if wasExited {
			// The relaunch failed before creating a runtime.
			if _, markErr := e.upsertReview(ctx, worker, harness, reviewRow.ReviewerHandleID, agentSessionID, launchID, domain.ActivityExited, e.clock()); markErr != nil {
				restoreErr = errors.Join(restoreErr, markErr)
			}
		}
		if failErr := e.failRunningRestoredRuns(ctx, previousRuns, restoreErr.Error()); failErr != nil {
			return RestoreReviewerResult{}, errors.Join(restoreErr, failErr)
		}
		return RestoreReviewerResult{}, restoreErr
	}
	if !launch.NativeResumed {
		const reason = "reviewer native conversation was unavailable during restore; retry the review"
		if err := e.failRunningRestoredRuns(ctx, previousRuns, reason); err != nil {
			_ = e.launcher.Destroy(ctx, launch.HandleID)
			return RestoreReviewerResult{}, err
		}
	}
	if launch.AgentSessionID != "" {
		agentSessionID = launch.AgentSessionID
	}
	reviewRow, err = e.upsertReview(ctx, worker, harness, launch.HandleID, agentSessionID, launch.LaunchID, "", e.clock())
	if err != nil {
		_ = e.launcher.Destroy(ctx, launch.HandleID)
		return RestoreReviewerResult{}, err
	}
	if explicitResume {
		e.rememberReviewerResume(reviewRow)
	}
	return RestoreReviewerResult{ReviewerHandleID: launch.HandleID, Restored: true}, nil
}

// Explicit Resume keeps this live Chat available for a human follow-up.
// Worker restore, switching and automatic recovery never grant this exemption.
func (e *Engine) rememberReviewerResume(review domain.Review) {
	if review.InterfaceMode != domain.ReviewerInterfaceChat {
		return
	}
	e.triggerMu.Lock()
	e.resumedChats[review.ID] = review.ReviewerLaunchID
	e.triggerMu.Unlock()
}

func (e *Engine) failRunningRestoredRuns(ctx stdctx.Context, runs []domain.ReviewRun, body string) error {
	for _, run := range runs {
		if run.Status != domain.ReviewRunRunning {
			continue
		}
		if _, err := e.store.UpdateReviewRunResult(ctx, run.ID, domain.ReviewRunFailed, domain.VerdictNone, body, "", run.AutoInjectReview); err != nil {
			return fmt.Errorf("fail review run %q after reviewer restore: %w", run.ID, err)
		}
	}
	return nil
}

// TeardownReviewerTerminal destroys reviewer panes before shutdown removes the
// worker worktree, but preserves review rows and native agent session ids so
// worker restore can recreate the reviewer terminal later.
func (e *Engine) TeardownReviewerTerminal(ctx stdctx.Context, workerID domain.SessionID) error {
	if workerID == "" {
		return fmt.Errorf("%w: worker session id is required", ErrInvalid)
	}
	if err := e.waitForChatRecovery(ctx); err != nil {
		return err
	}
	unlock := e.lockWorker(workerID)
	defer unlock()
	reviews, err := e.store.ListReviewsBySession(ctx, workerID)
	if err != nil {
		return err
	}
	for _, review := range reviews {
		if review.ReviewerHandleID == "" {
			continue
		}
		if err := e.launcher.Destroy(ctx, review.ReviewerHandleID); err != nil {
			return err
		}
		if err := e.releaseReviewer(ctx, review, false); err != nil {
			return err
		}
	}
	return nil
}

func autoReviewHeadBlocked(runs []domain.ReviewRun, prURL, targetSHA string, harness domain.ReviewerHarness) bool {
	failedAutoRuns := 0
	for _, run := range runs {
		if run.ParentRunID != "" || run.PRURL != prURL || run.TargetSHA != targetSHA || (run.Harness != harness && run.Harness != "") {
			continue
		}
		if run.Status == domain.ReviewRunRunning || run.Status == domain.ReviewRunCancelled || run.Verdict == domain.VerdictApproved || run.Verdict == domain.VerdictChangesRequested {
			return true
		}
		if run.Status == domain.ReviewRunFailed && run.TriggerSource == domain.ReviewTriggerAuto {
			failedAutoRuns++
			if failedAutoRuns >= autoReviewFailedRetryLimit {
				return true
			}
		}
	}
	return false
}

func reviewRunsForHarness(runs []domain.ReviewRun, harness domain.ReviewerHarness) []domain.ReviewRun {
	out := make([]domain.ReviewRun, 0, len(runs))
	for _, run := range runs {
		if run.ParentRunID == "" && run.Harness == harness {
			out = append(out, run)
		}
	}
	return out
}

func reviewRunsForReview(runs []domain.ReviewRun, reviewID string) []domain.ReviewRun {
	out := make([]domain.ReviewRun, 0, len(runs))
	for _, run := range runs {
		if run.ReviewID == reviewID {
			out = append(out, run)
		}
	}
	return out
}

// cancelStaleRunningRuns fails this reviewer's running passes when its pane is
// gone. It is scoped to one reviewer so a dead pane cannot cancel another
// reviewer that is still working on the same worker.
func (e *Engine) cancelStaleRunningRuns(ctx stdctx.Context, workerID domain.SessionID, harness domain.ReviewerHarness, reviewRow domain.Review, hasReview bool, runs []domain.ReviewRun) (bool, error) {
	for _, run := range runs {
		if run.ReviewID == reviewRow.ID && run.Status == domain.ReviewRunRunning && run.PanelSnapshot != "" && !run.PanelDispatched {
			return false, nil
		}
	}

	hasRunning := false
	for _, run := range runs {
		if run.ParentRunID == "" && run.SessionID == workerID && run.Status == domain.ReviewRunRunning && run.Verdict == domain.VerdictNone && (run.Harness == harness || run.Harness == "") {
			hasRunning = true
			break
		}
	}
	if !hasRunning {
		return false, nil
	}
	if hasReview && reviewRow.ReviewerHandleID != "" {
		alive, err := e.launcher.Alive(ctx, reviewRow.ReviewerHandleID, reviewRow.ReviewerLaunchID)
		if err != nil {
			return false, err
		}
		if alive {
			return false, nil
		}
	}
	for _, h := range []domain.ReviewerHarness{harness, ""} {
		// Legacy rows predate per-harness runs and belong to whichever reviewer
		// is current, so they go with it.
		if _, err := e.store.CancelRunningReviewRunsBySessionAndHarness(ctx, workerID, h, "cancelled because reviewer terminal is unavailable"); err != nil {
			return false, err
		}
	}
	return true, nil
}

func reviewLaunchSpec(
	worker domain.SessionRecord,
	harness domain.ReviewerHarness,
	config domain.AgentConfig,
	run domain.ReviewRun,
	queue []ports.ReviewTask,
	agentSessionID string,
	launchID string,
) LaunchSpec {
	return LaunchSpec{
		Independent: worker.TaskType == domain.TaskPRReview,

		RunID:           run.ID,
		BatchID:         run.BatchID,
		ReviewSessionID: run.ReviewID,
		LaunchID:        launchID,
		WorkerID:        worker.ID,
		ProjectID:       worker.ProjectID,
		Harness:         harness,
		AgentConfig:     config,
		WorkspacePath:   worker.Metadata.WorkspacePath,
		AgentSessionID:  agentSessionID,
		PreviousRuns:    nil,
		PRURL:           run.PRURL,
		TargetSHA:       run.TargetSHA,
		ReviewQueue:     queue,
		ReviewIndex:     0,
	}
}

func reviewQueue(runs []domain.ReviewRun) []ports.ReviewTask {
	queue := make([]ports.ReviewTask, 0, len(runs))
	for _, run := range runs {
		queue = append(queue, ports.ReviewTask{
			RunID:     run.ID,
			PRURL:     run.PRURL,
			TargetSHA: run.TargetSHA,
		})
	}
	return queue
}

// secondOpinionWanted reports whether an explicit manual override makes an
// otherwise up-to-date PR worth running again. A config-only override (for
// example, picking a model under the same harness) always requests another
// pass. A harness-only override only does so when it actually changes the
// reviewer whose pass is currently authoritative; re-picking the same harness
// must still reuse. That remains true even while another harness is already
// running: a different reviewer is a second opinion, not a restart. Legacy
// runs may have an empty harness, which means "the same resolved harness as
// today" for this comparison.
func secondOpinionWanted(state PRReviewState, hasHarnessOverride, hasConfigOverride bool, harness domain.ReviewerHarness) bool {
	if state.Status == ReviewStateIneligible {
		return false
	}
	if state.LatestRun == nil {
		return false
	}
	if hasConfigOverride {
		return true
	}
	if !hasHarnessOverride {
		return false
	}
	latestHarness := state.LatestRun.Harness
	if latestHarness == "" {
		latestHarness = harness
	}
	return latestHarness != harness
}

func replaceReviewLatestRun(reviews []PRReviewState, prURL, targetSHA string, run domain.ReviewRun) []PRReviewState {
	for i := range reviews {
		if reviews[i].PRURL == prURL && reviews[i].TargetSHA == targetSHA {
			reviews[i].LatestRun = &run
			if run.Status == domain.ReviewRunRunning {
				reviews[i].Status = ReviewStateRunning
			}
			break
		}
	}
	return reviews
}

func firstReusableRun(reviews []PRReviewState) domain.ReviewRun {
	// Reviews holds the per-PR state. Pick the first available run for reuse.
	for _, review := range reviews {
		if review.LatestRun != nil {
			return *review.LatestRun
		}
	}
	return domain.ReviewRun{}
}

// List returns a worker's review state: the live reviewer handle and its passes.
func (e *Engine) List(ctx stdctx.Context, workerID domain.SessionID) (SessionReviews, error) {
	if workerID == "" {
		return SessionReviews{}, fmt.Errorf("%w: worker session id is required", ErrInvalid)
	}
	if err := e.waitForChatRecovery(ctx); err != nil {
		return SessionReviews{}, err
	}
	unlock := e.lockWorker(workerID)
	defer unlock()

	worker, ok, err := e.sessions.GetSession(ctx, workerID)
	if err != nil {
		return SessionReviews{}, err
	}
	if !ok {
		return SessionReviews{}, fmt.Errorf("%w: worker session %q", ErrNotFound, workerID)
	}
	selectedHarness, _, err := e.reviewerSelection(ctx, worker)
	if err != nil {
		return SessionReviews{}, err
	}
	if _, saved, err := e.savedTaskReviewerSettings(ctx, workerID); err != nil {
		return SessionReviews{}, err
	} else if saved {
		runs, err := e.store.ListReviewRunsBySession(ctx, workerID)
		if err != nil {
			return SessionReviews{}, err
		}
		for _, run := range runs {
			if run.ParentRunID == "" && run.Status == domain.ReviewRunRunning {
				selectedHarness = run.Harness
				break
			}
		}
	}
	return e.listLocked(ctx, workerID, selectedHarness)
}

func (e *Engine) listLocked(ctx stdctx.Context, workerID domain.SessionID, selectedHarness domain.ReviewerHarness) (SessionReviews, error) {
	runs, err := e.store.ListReviewRunsBySession(ctx, workerID)
	if err != nil {
		return SessionReviews{}, err
	}
	var reviewRow domain.Review
	reviewerHarness := selectedHarness
	if review, ok, err := e.store.GetReviewBySessionAndHarness(ctx, workerID, selectedHarness); err != nil {
		return SessionReviews{}, err
	} else if ok {
		reviewRow = review
		reviewerHarness = review.Harness
	} else if review, ok, err := e.store.GetReviewBySession(ctx, workerID); err != nil {
		return SessionReviews{}, err
	} else if ok {
		reviewRow = review
		reviewerHarness = review.Harness
	}
	if changed, err := e.reconcileExitedReviewer(ctx, &reviewRow, runs); err != nil {
		return SessionReviews{}, err
	} else if changed {
		runs, err = e.store.ListReviewRunsBySession(ctx, workerID)
		if err != nil {
			return SessionReviews{}, err
		}
	}
	reviewRows, err := e.store.ListReviewsBySession(ctx, workerID)
	if err != nil {
		return SessionReviews{}, err
	}
	active := []domain.ReviewerSurface{}
	if reviewerRowActive(reviewRow, runs, reviewRows) {
		active = append(active, reviewerSurface(reviewRow))
	}
	for i := range reviewRows {
		other := reviewRows[i]
		if other.ID == reviewRow.ID {
			continue
		}
		// Other reviewers can be running alongside the selected one; a pane that
		// died mid-pass must fail its runs the same way the selected one does.
		if changed, err := e.reconcileExitedReviewer(ctx, &other, runs); err != nil {
			return SessionReviews{}, err
		} else if changed {
			runs, err = e.store.ListReviewRunsBySession(ctx, workerID)
			if err != nil {
				return SessionReviews{}, err
			}
		}
		if reviewerRowActive(other, runs, reviewRows) {
			// Archived supporting Chat runtimes keep their latest panel's saved
			// conversation available without being restarted during recovery.
			other.IsArchived = false
			active = append(active, reviewerSurface(other))
		}
	}
	prs, err := e.reviewPRs(ctx, workerID)
	if err != nil {
		return SessionReviews{}, err
	}
	return SessionReviews{
		ReviewerHandleID:      legacyReviewerHandle(reviewRow),
		ReviewerHarness:       reviewerHarness,
		ReviewerActivityState: reviewRow.ReviewerActivityState,
		Runs:                  runs,
		Reviews:               Plan(prs, runs),
		ReviewerSurface:       reviewerSurface(reviewRow),
		ActiveReviewers:       active,
	}, nil
}

// reviewerRowActive includes live reviewers and the latest panel’s retained
// supporting Chat histories while their primary remains unarchived. Archived
// runtimes are never restarted for viewing.
func reviewerRowActive(review domain.Review, runs []domain.ReviewRun, reviewRows []domain.Review) bool {
	if review.ID == "" {
		return false
	}
	if review.IsArchived {
		if review.Slot == "" || review.InterfaceMode != domain.ReviewerInterfaceChat || review.ProviderConversationID == "" {
			return false
		}
		var latest domain.ReviewRun
		for _, run := range runs {
			if run.ParentRunID == "" && run.PanelSnapshot != "" && (latest.ID == "" || run.CreatedAt.After(latest.CreatedAt)) {
				latest = run
			}
		}
		// Every PR has a root snapshot, but reports link to the panel's
		// canonical root regardless of the ordering of tied PR runs.
		var snapshot panelSnapshot
		if err := json.Unmarshal([]byte(latest.PanelSnapshot), &snapshot); err != nil || snapshot.Main.RunID == "" {
			return false
		}
		parentUnarchived := false
		for _, parent := range reviewRows {
			if parent.ID == latest.ReviewID && !parent.IsArchived {
				parentUnarchived = true
				break
			}
		}
		if !parentUnarchived {
			return false
		}
		for _, run := range runs {
			if run.ReviewID == review.ID && run.ParentRunID == snapshot.Main.RunID {
				return true
			}
		}
		return false
	}

	if review.InterfaceMode == domain.ReviewerInterfaceChat && review.ProviderConversationID != "" {
		return true // Saved Chat history remains readable after its provider retires.
	}
	if review.ReviewerHandleID != "" && review.ReviewerActivityState != domain.ActivityExited {
		return true
	}
	for _, run := range runs {
		if run.ReviewID == review.ID && run.Status == domain.ReviewRunRunning {
			return true
		}
	}
	return false
}

const reviewerExitedBeforeSubmission = "reviewer process exited before submitting a result"

// reconcileExitedReviewer converts a definitively dead active reviewer into
// durable failed-run facts. Probe errors are intentionally ignored: an unknown
// runtime state is not proof that the reviewer exited.
func (e *Engine) reconcileExitedReviewer(ctx stdctx.Context, review *domain.Review, runs []domain.ReviewRun) (bool, error) {
	for _, run := range runs {
		if run.ReviewID == review.ID && run.Status == domain.ReviewRunRunning && run.PanelSnapshot != "" && !run.PanelDispatched {
			var snapshot panelSnapshot
			if err := json.Unmarshal([]byte(run.PanelSnapshot), &snapshot); err != nil {
				return false, fmt.Errorf("decode review panel: %w", err)
			}
			if !snapshot.Parallel {
				return false, nil
			}
		}
	}

	if review.ID == "" || review.ReviewerHandleID == "" || review.ReviewerActivityState != domain.ActivityActive {
		return false, nil
	}
	hasRunning := false
	for _, run := range runs {
		if run.ReviewID == review.ID && run.Status == domain.ReviewRunRunning {
			hasRunning = true
			break
		}
	}
	if !hasRunning {
		return false, nil
	}
	alive, err := e.launcher.Alive(ctx, review.ReviewerHandleID, review.ReviewerLaunchID)
	if err != nil {
		// An unavailable probe is unknown, not evidence that the reviewer died.
		alive = true
	}
	if alive {
		return false, nil
	}
	for _, run := range runs {
		if run.ReviewID != review.ID || run.Status != domain.ReviewRunRunning {
			continue
		}
		if _, err := e.store.UpdateReviewRunResult(ctx, run.ID, domain.ReviewRunFailed, domain.VerdictNone, reviewerExitedBeforeSubmission, "", run.AutoInjectReview); err != nil {
			return false, err
		}
	}
	review.ReviewerActivityState = domain.ActivityExited
	review.UpdatedAt = e.clock()
	if err := e.store.UpsertReview(ctx, *review); err != nil {
		return false, err
	}
	return true, nil
}

func reviewerSurface(review domain.Review) domain.ReviewerSurface {
	if review.ID == "" || review.IsArchived {
		return domain.ReviewerSurface{}
	}
	handleID := review.ReviewerHandleID
	if review.InterfaceMode == domain.ReviewerInterfaceChat {
		handleID = ""
	}
	return domain.ReviewerSurface{
		Mode: review.InterfaceMode, ReviewID: review.ID, Harness: review.Harness,
		HandleID: handleID, ControllerError: review.ControllerError,
	}
}

func legacyReviewerHandle(review domain.Review) string {
	if review.IsArchived || review.InterfaceMode == domain.ReviewerInterfaceChat {
		return ""
	}
	return review.ReviewerHandleID
}

// Cancel interrupts the live reviewer pane for a worker and marks running
// review runs as cancelled so they no longer block a fresh trigger.
func (e *Engine) Cancel(ctx stdctx.Context, workerID domain.SessionID) (CancelResult, error) {
	if workerID == "" {
		return CancelResult{}, fmt.Errorf("%w: worker session id is required", ErrInvalid)
	}
	if err := e.waitForChatRecovery(ctx); err != nil {
		return CancelResult{}, err
	}
	unlock := e.lockWorker(workerID)
	defer unlock()

	worker, ok, err := e.sessions.GetSession(ctx, workerID)
	if err != nil {
		return CancelResult{}, err
	}
	if !ok {
		return CancelResult{}, fmt.Errorf("%w: worker session %q", ErrNotFound, workerID)
	}
	harness, _, err := e.reviewerSelection(ctx, worker)
	if err != nil {
		return CancelResult{}, err
	}
	running, err := e.store.ListRunningReviewRunsBySession(ctx, workerID)
	if err != nil {
		return CancelResult{}, err
	}
	if len(running) == 0 {
		review, ok, err := e.currentReviewForSession(ctx, workerID, harness)
		if err != nil {
			return CancelResult{}, err
		}
		handle := ""
		if ok {
			handle = review.ReviewerHandleID
		}
		prs, err := e.reviewPRs(ctx, workerID)
		if err != nil {
			return CancelResult{}, err
		}
		runs, err := e.store.ListReviewRunsBySession(ctx, workerID)
		if err != nil {
			return CancelResult{}, err
		}
		return CancelResult{ReviewerHandleID: handle, Reviews: Plan(prs, runs)}, nil
	}
	// Several reviewers may be running on this worker at once; cancel stops
	// all of them. The selected reviewer is cancelled first and its handle is
	// the one reported, so single-reviewer clients see what they did before.
	reviewers, err := e.runningReviewersForCancel(ctx, workerID, harness, running)
	if err != nil {
		return CancelResult{}, err
	}

	for _, review := range reviewers {
		if err := e.launcher.Cancel(ctx, review.ReviewerHandleID, review.Harness); err != nil {
			alive, aliveErr := e.launcher.Alive(ctx, review.ReviewerHandleID, review.ReviewerLaunchID)
			if aliveErr != nil {
				return CancelResult{}, err
			}
			if alive {
				return CancelResult{}, err
			}
		}
		if _, err := e.store.CancelRunningReviewRunsBySessionAndHarness(ctx, workerID, review.Harness, "cancelled by user"); err != nil {
			return CancelResult{}, err
		}
	}
	primary := domain.Review{}
	if len(reviewers) > 0 {
		primary = reviewers[0]
	}
	if _, err := e.store.CancelRunningReviewRunsBySession(ctx, workerID, "cancelled by user"); err != nil {
		return CancelResult{}, err
	}
	cancelled := make([]domain.ReviewRun, 0, len(running))
	for _, run := range running {
		run.Status = domain.ReviewRunCancelled
		run.Verdict = domain.VerdictNone
		run.Body = "cancelled by user"
		run.GithubReviewID = ""
		cancelled = append(cancelled, run)
	}
	prs, err := e.reviewPRs(ctx, workerID)
	if err != nil {
		return CancelResult{}, err
	}
	runs, err := e.store.ListReviewRunsBySession(ctx, workerID)
	if err != nil {
		return CancelResult{}, err
	}
	return CancelResult{ReviewerHandleID: primary.ReviewerHandleID, Reviews: Plan(prs, runs), CancelledRuns: cancelled}, nil
}

// runningReviewersForCancel returns every reviewer row with a live handle that
// owns a running pass, selected reviewer first. Legacy runs with no harness
// resolve to the selected reviewer.
func (e *Engine) runningReviewersForCancel(ctx stdctx.Context, workerID domain.SessionID, selected domain.ReviewerHarness, running []domain.ReviewRun) ([]domain.Review, error) {

	rows, err := e.store.ListReviewsBySession(ctx, workerID)
	if err != nil {
		return nil, err
	}
	var out []domain.Review
	for _, row := range rows {
		if row.ReviewerHandleID == "" {
			continue
		}
		for _, run := range running {
			if run.ReviewID == row.ID || (run.ReviewID == "" && row.Slot == "" && (run.Harness == row.Harness || (run.Harness == "" && row.Harness == selected))) {
				out = append(out, row)
				break
			}
		}
	}
	// Retain selected-main-first behavior for existing clients.
	for i, row := range out {
		if row.Harness == selected && row.Slot == "" {
			out[0], out[i] = out[i], out[0]
			break
		}
	}
	return out, nil
}

func (e *Engine) currentReviewForSession(ctx stdctx.Context, workerID domain.SessionID, selected domain.ReviewerHarness) (domain.Review, bool, error) {
	if selected != "" {
		review, ok, err := e.store.GetReviewBySessionAndHarness(ctx, workerID, selected)
		if err != nil || ok {
			return review, ok, err
		}
	}
	return e.store.GetReviewBySession(ctx, workerID)
}

// TerminateReviewer destroys the live reviewer pane for a worker and cancels
// any running review runs. Unlike Cancel, this does not ask the reviewer
// adapter for a graceful interrupt sequence: worker termination/restore must
// remove the terminal pane itself.
func (e *Engine) TerminateReviewer(ctx stdctx.Context, workerID domain.SessionID, body string) (TerminateResult, error) {
	return e.terminateReviewer(ctx, workerID, body, false)
}

// ArchiveReviewer retires all reviewer surfaces but retains conversations and results.
func (e *Engine) ArchiveReviewer(ctx stdctx.Context, workerID domain.SessionID) error {
	_, err := e.terminateReviewer(ctx, workerID, "cancelled because reviewer was archived", true)
	return err
}

func (e *Engine) terminateReviewer(ctx stdctx.Context, workerID domain.SessionID, body string, archive bool) (TerminateResult, error) {
	if workerID == "" {
		return TerminateResult{}, fmt.Errorf("%w: worker session id is required", ErrInvalid)
	}
	if err := e.waitForChatRecovery(ctx); err != nil {
		return TerminateResult{}, err
	}
	return e.stopReviewerOwners(ctx, workerID, body, archive)
}

// StopReviewerBeforeRecovery is for fenced owners during single-threaded
// startup. Waiting for restoration here would deadlock startup. Destroy
// confirms the persisted pane or provider host even without a controller.
func (e *Engine) StopReviewerBeforeRecovery(ctx stdctx.Context, workerID domain.SessionID, body string) error {
	if workerID == "" {
		return ErrInvalid
	}
	_, err := e.stopReviewerOwners(ctx, workerID, body, false)
	return err
}

func (e *Engine) stopReviewerOwners(ctx stdctx.Context, workerID domain.SessionID, body string, archive bool) (TerminateResult, error) {
	unlock := e.lockWorker(workerID)
	defer unlock()
	reviews, err := e.store.ListReviewsBySession(ctx, workerID)
	if err != nil {
		return TerminateResult{}, err
	}
	running, err := e.store.ListRunningReviewRunsBySession(ctx, workerID)
	if err != nil {
		return TerminateResult{}, err
	}
	destroyedHandle := ""
	failures := make([]error, len(reviews))
	var stops sync.WaitGroup
	for index, review := range reviews {
		if destroyedHandle == "" {
			destroyedHandle = review.ReviewerHandleID
		}
		if review.RuntimeReleased() {
			continue
		}
		stops.Go(func() {
			// A retry must not join an older generation's pending stop.
			key := review.ID + "\x00" + review.ReviewerLaunchID + "\x00" + review.ControllerGeneration + "\x00" + review.ReviewerHandleID
			failures[index] = e.ownerStops.Do(ctx, key, 2*time.Minute, func(stopCtx stdctx.Context) error {
				handle := review.ReviewerHandleID
				if review.InterfaceMode == domain.ReviewerInterfaceChat {
					// Chat owns a provider independently of the optional UI handle.
					handle = reviewerChatHandlePrefix + review.ID
				} else if handle == "" {
					// Legacy clears lost the pane ID. Never destroy another
					// launch that may now occupy the stable handle.
					return e.confirmPaneAbsent(stopCtx, review)
				}
				if err := e.launcher.Destroy(stopCtx, handle); err != nil {
					return fmt.Errorf("stop reviewer %s: %w", review.ID, err)
				}
				return nil
			})
		})
	}
	stops.Wait()
	// Keep ownership and running receipts until the complete panel is confirmed.
	// A failed owner must not prevent stop attempts for the remaining reviewers.
	if err := errors.Join(failures...); err != nil {
		return TerminateResult{}, err
	}

	if body == "" {
		body = "cancelled by worker session lifecycle"
	}
	if len(reviews) != 0 || len(running) != 0 {
		stop := domain.ReviewerStop{Reviews: reviews, CancelRuns: running, Reason: body, Archive: archive}
		if err := e.store.SettleReviewerStop(ctx, workerID, stop, e.clock()); err != nil {
			return TerminateResult{}, err
		}
	}
	if archive {
		return TerminateResult{}, nil
	}
	cancelled := make([]domain.ReviewRun, 0, len(running))
	for _, run := range running {
		run.Status = domain.ReviewRunCancelled
		run.Verdict = domain.VerdictNone
		run.Body = body
		run.GithubReviewID = ""
		cancelled = append(cancelled, run)
	}
	return TerminateResult{ReviewerHandleID: destroyedHandle, CancelledRuns: cancelled}, nil
}

// reviewerSelection resolves which reviewer reviews the worker's PR: a
// persisted session preference wins, then the project's reviewer config, then
// the project's default worker config, then the worker's own harness when
// supported, otherwise claude-code.
func (e *Engine) reviewerSelection(ctx stdctx.Context, worker domain.SessionRecord) (domain.ReviewerHarness, domain.AgentConfig, error) {
	settings, found, err := e.savedTaskReviewerSettings(ctx, worker.ID)
	if err != nil {
		return "", domain.AgentConfig{}, err
	}
	if found && !settings.PrimaryFromSession && len(settings.Reviewers) > 0 {
		return settings.Reviewers[0].Harness, settings.Reviewers[0].AgentConfig, nil
	}
	return e.defaultReviewerSelection(ctx, worker)
}

func (e *Engine) defaultReviewerSelection(
	ctx stdctx.Context,
	worker domain.SessionRecord,
) (domain.ReviewerHarness, domain.AgentConfig, error) {
	if worker.ReviewerHarness != "" || !worker.ReviewerConfig.IsZero() {
		harness := worker.ReviewerHarness
		projectHarness, projectConfig, err := e.projectReviewerSelection(ctx, worker)
		if err != nil {
			return "", domain.AgentConfig{}, err
		}
		if harness == "" {
			harness = projectHarness
		}
		baseConfig := domain.AgentConfig{}
		if harness == projectHarness {
			baseConfig = projectConfig
		}
		return harness, mergeReviewerAgentConfig(baseConfig, worker.ReviewerConfig), nil
	}
	return e.projectReviewerSelection(ctx, worker)
}

func mergeReviewerAgentConfig(base, override domain.AgentConfig) domain.AgentConfig {
	if override.UseMemories != nil {
		base.UseMemories = override.UseMemories
	}
	if override.Model != "" {
		base.Model = override.Model
	}
	if override.Effort != "" {
		base.Effort = override.Effort
	}
	if override.Mode != "" {
		base.Mode = override.Mode
	}
	if override.Permissions != "" {
		base.Permissions = override.Permissions
	}
	return base
}

func (e *Engine) projectReviewerSelection(
	ctx stdctx.Context,
	worker domain.SessionRecord,
) (domain.ReviewerHarness, domain.AgentConfig, error) {
	if worker.WorkQueueOwned {
		if worker.ReviewerHarness != "" {
			return worker.ReviewerHarness, worker.ReviewerConfig, nil
		}
		if inherited := worker.WorkQueueInheritedReviewer; inherited.Harness != "" {
			return inherited.Harness, inherited.AgentConfig, nil
		}
	}
	var cfg domain.ProjectConfig
	if e.projects != nil {
		if proj, ok, err := e.projects.GetProject(ctx, string(worker.ProjectID)); err != nil {
			return "", domain.AgentConfig{}, err
		} else if ok {
			cfg = proj.Config
		}
	}
	reviewer := cfg.ResolveReviewer(worker.Harness)
	return reviewer.Harness, reviewer.AgentConfig, nil
}

func (e *Engine) projectEnv(ctx stdctx.Context, id domain.ProjectID) (map[string]string, error) {
	if e.projects == nil {
		return nil, nil
	}
	project, ok, err := e.projects.GetProject(ctx, string(id))
	if err != nil || !ok {
		return nil, err
	}
	return project.Config.Env, nil
}

func (e *Engine) upsertReview(ctx stdctx.Context, worker domain.SessionRecord, harness domain.ReviewerHarness, handleID, agentSessionID, reviewerLaunchID string, activityState domain.ActivityState, now time.Time) (domain.Review, error) {
	existing, ok, err := e.store.GetReviewBySessionAndHarness(ctx, worker.ID, harness)
	if err != nil {
		return domain.Review{}, err
	}
	agentSessionID = strings.TrimSpace(agentSessionID)
	review := domain.Review{
		ID:                    e.newID(),
		SessionID:             worker.ID,
		ProjectID:             worker.ProjectID,
		Harness:               harness,
		PRURL:                 "",
		ReviewerHandleID:      handleID,
		AgentSessionID:        agentSessionID,
		ReviewerLaunchID:      strings.TrimSpace(reviewerLaunchID),
		ReviewerActivityState: activityState,
		InterfaceMode:         domain.ReviewerInterfaceTUI,
		CreatedAt:             now,
		UpdatedAt:             now,
	}
	if ok {
		// Reuse the existing row's identity and creation time; UpsertReview
		// refreshes harness/pr_url/reviewer_handle_id/updated_at.
		review.ID = existing.ID
		review.AgentConfig = existing.AgentConfig
		review.IsArchived = existing.IsArchived
		if existing.IsArchived {
			review.ReviewerActivityState = existing.ReviewerActivityState
		}
		review.CreatedAt = existing.CreatedAt
		if review.ReviewerLaunchID == "" {
			review.ReviewerLaunchID = existing.ReviewerLaunchID
		}
		if review.ReviewerActivityState == "" {
			review.ReviewerActivityState = existing.ReviewerActivityState
		}
		review.InterfaceMode = existing.InterfaceMode
		review.ProviderConversationID = existing.ProviderConversationID
		review.ControllerGeneration = existing.ControllerGeneration
		review.ControllerError = existing.ControllerError
	}
	if err := e.store.UpsertReview(ctx, review); err != nil {
		return domain.Review{}, err
	}
	return review, nil
}

func (e *Engine) setReviewerInterfaceMode(ctx stdctx.Context, reviewID string, mode domain.ReviewerInterfaceMode, now time.Time) error {
	ok, err := e.store.SetReviewInterfaceMode(ctx, reviewID, mode, now)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: reviewer %q", ErrNotFound, reviewID)
	}
	return nil
}

// stopReviewChatWork settles durable work even when no controller survived a
// daemon restart. It runs before replacing the review controller fence.
func (e *Engine) stopReviewChatWork(ctx stdctx.Context, review domain.Review) error {
	if review.InterfaceMode != domain.ReviewerInterfaceChat {
		return nil
	}
	if err := e.launcher.Destroy(ctx, reviewerChatHandlePrefix+review.ID); err != nil {
		return fmt.Errorf("stop previous reviewer Chat: %w", err)
	}
	return e.releaseReviewer(ctx, review, false)
}

// beginHarnessUse holds the harness against updates until the caller records
// the reviewer it launches.
func (e *Engine) beginHarnessUse(harness domain.ReviewerHarness) (func(), error) {
	if e.harnessUse == nil {
		return func() {}, nil
	}
	release, ok := e.harnessUse.TryBeginHarnessUse(domain.AgentHarness(harness))
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrHarnessInstallActive, harness)
	}
	return release, nil
}

// Re-read after preflight, project lookup and panel preparation. A hold
// acquired in that interval must also fence restores and reused reviewers.
func (e *Engine) reviewerAdmission(ctx stdctx.Context, spec LaunchSpec) error {
	worker, found, err := e.sessions.GetSession(ctx, spec.WorkerID)
	if err != nil {
		return err
	}
	if !found || worker.TaskCostLimitReached {
		return domain.ErrTaskCostLimitReached
	}
	return nil
}

func (e *Engine) guardedSpawn(ctx stdctx.Context, spec LaunchSpec) (LaunchResult, error) {
	if err := e.reviewerAdmission(ctx, spec); err != nil {
		return LaunchResult{}, err
	}
	return e.launcher.Spawn(ctx, spec)
}

func (e *Engine) guardedRestoreTerminal(ctx stdctx.Context, spec LaunchSpec) (LaunchResult, error) {
	if err := e.reviewerAdmission(ctx, spec); err != nil {
		return LaunchResult{}, err
	}
	return e.launcher.RestoreTerminal(ctx, spec)
}

func (e *Engine) guardedNotify(ctx stdctx.Context, handle string, spec LaunchSpec) error {
	if err := e.reviewerAdmission(ctx, spec); err != nil {
		return err
	}
	return e.launcher.Notify(ctx, handle, spec)
}
