package review

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// panelStore keeps the roster and dispatch intent durable without changing the
// existing single-reviewer path or requiring its consumers to implement panels.
type panelStore interface {
	CreateReviewPanel(context.Context, []string, string, []domain.Review, []domain.ReviewRun) error
	ClaimReviewPanel(context.Context, string) (bool, error)
	ListActiveReviewPanels(context.Context) ([]domain.ReviewRun, error)
	ReviewPanelDispatchExists(context.Context, string, string) (bool, error)
	RecordReviewPanelDispatch(context.Context, string, string) error
	ReviewQueueSettings(context.Context, domain.SessionID) (domain.WorkQueueSettings, bool, error)
}

type panelSnapshot struct {
	Main             LaunchSpec
	ExpectedReports  int
	Parallel         bool
	SynthesisSent    bool
	MemberSettings   map[string]string
	SkippedReviewers map[string]bool
}

// PanelSynthesisRecorded verifies the original primary, not a supporting
// draft. ClaimReviewPanel marks dispatch intent before the launcher runs.
// Only the saved post-launch receipt or final result confirms synthesis.
func PanelSynthesisRecorded(run domain.ReviewRun) bool {
	if run.ParentRunID != "" || run.ID == "" || run.BatchID == "" {
		return false
	}
	var snapshot panelSnapshot
	if json.Unmarshal([]byte(run.PanelSnapshot), &snapshot) != nil || snapshot.Main.RunID != run.ID || snapshot.Main.BatchID != run.BatchID || snapshot.Main.WorkerID != run.SessionID {
		return false
	}
	return run.PanelDispatched && snapshot.SynthesisSent || run.Status == domain.ReviewRunComplete || run.Status == domain.ReviewRunDelivered
}

func (e *Engine) additionalReviewers(ctx context.Context, worker domain.SessionRecord) ([]domain.ReviewerConfig, error) {
	settings, found, err := e.savedTaskReviewerSettings(ctx, worker.ID)
	if err != nil {
		return nil, err
	}
	if !found {
		return e.defaultAdditionalReviewers(ctx, worker)
	}
	var roster []domain.ReviewerConfig
	for _, member := range settings.Reviewers[1:] {
		if !member.Disabled {
			roster = append(roster, domain.ReviewerConfig{Harness: member.Harness, AgentConfig: member.AgentConfig})
		}
	}
	return roster, nil
}

func (e *Engine) defaultAdditionalReviewers(ctx context.Context, worker domain.SessionRecord) ([]domain.ReviewerConfig, error) {
	if worker.WorkQueueOwned {
		store, ok := e.store.(panelStore)
		if !ok {
			return nil, fmt.Errorf("review panel storage unavailable")
		}
		settings, found, err := store.ReviewQueueSettings(ctx, worker.ID)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, fmt.Errorf("queue review settings missing")
		}
		return settings.AdditionalReviewers, nil
	}
	if e.projects == nil {
		return nil, nil
	}
	project, found, err := e.projects.GetProject(ctx, string(worker.ProjectID))
	if err != nil || !found {
		return nil, err
	}
	return project.Config.AdditionalReviewers, nil
}

func (e *Engine) startReviewPanel(ctx context.Context, worker domain.SessionRecord, main domain.Review, config domain.AgentConfig, mode domain.ReviewerInterfaceMode, runs []domain.ReviewRun, roster []domain.ReviewerConfig) (TriggerResult, error) {
	store, ok := e.store.(panelStore)
	if !ok {
		return TriggerResult{}, fmt.Errorf("review panel storage unavailable")
	}
	if err := domain.ValidateAdditionalReviewers(roster); err != nil {
		return TriggerResult{}, err
	}
	// Stop a previous main surface before the barrier starts. Reusing it could
	// let stale task context publish while supporting reviewers are still working.
	if main.ReviewerHandleID != "" {
		if err := e.launcher.Destroy(ctx, main.ReviewerHandleID); err != nil {
			return TriggerResult{}, err
		}
	}
	main.ReviewerHandleID, main.ProviderConversationID, main.AgentSessionID = "", "", ""
	main.ReviewerLaunchID, main.ControllerGeneration = "", ""
	main.AgentConfig, main.InterfaceMode = config, mode
	main.ReviewerActivityState = domain.ActivityIdle
	main.IsArchived = false
	if _, err := e.store.RestoreReviewLaunchState(ctx, main, e.clock()); err != nil {
		return TriggerResult{}, err
	}
	if _, err := e.store.UpdateReviewAgentSessionID(ctx, main.ID, ""); err != nil {
		return TriggerResult{}, err
	}
	if err := e.setReviewerInterfaceMode(ctx, main.ID, mode, e.clock()); err != nil {
		return TriggerResult{}, err
	}
	mainSpec := reviewLaunchSpec(worker, main.Harness, config, runs[0], reviewQueue(runs), "", e.newID())
	if targets, ok := e.store.(ports.ReviewTargetStore); ok && mainSpec.Independent {
		req, found, err := targets.GetReviewRequest(ctx, runs[0].ID)
		if err != nil {
			return TriggerResult{}, err
		}
		if !found {
			return TriggerResult{}, ErrInvalid
		}
		mainSpec.InternalOnly = !req.Publish
		mainSpec.ReviewBrief = req.Brief
	}

	mainSpec.InterfaceMode = mode
	settings, err := e.taskReviewerSettings(ctx, worker)
	if err != nil {
		return TriggerResult{}, err
	}
	var enabledIDs []string
	for _, member := range settings.Reviewers {
		if !member.Disabled {
			enabledIDs = append(enabledIDs, member.ID)
		}
	}
	snapshot := panelSnapshot{Main: mainSpec, ExpectedReports: (len(roster) + 1) * len(runs), Parallel: true, MemberSettings: map[string]string{}}
	var rows []domain.Review
	var reports []domain.ReviewRun
	var specs []LaunchSpec
	// The primary's independent draft is an internal report linked to the same
	// final run as the supporting reports. It cannot affect readiness.
	members := append([]domain.ReviewerConfig{{Harness: main.Harness, AgentConfig: config}}, roster...)
	for index, member := range members {
		row := domain.Review{ID: e.newID(), SessionID: worker.ID, ProjectID: worker.ProjectID, Harness: member.Harness, Slot: e.newID(), AgentConfig: member.AgentConfig, InterfaceMode: e.launcher.InterfaceMode(member.Harness), ReviewerLaunchID: e.newID(), ReviewerActivityState: domain.ActivityActive, CreatedAt: e.clock(), UpdatedAt: e.clock()}
		if index == 0 {
			row = main
			row.ReviewerLaunchID = mainSpec.LaunchID
		}
		snapshot.MemberSettings[row.ID] = enabledIDs[index]
		var tasks []domain.ReviewRun
		for _, run := range runs {
			report := domain.ReviewRun{ID: e.newID(), ReviewID: row.ID, SessionID: worker.ID, BatchID: e.newID(), ParentRunID: runs[0].ID, Harness: member.Harness, TriggerSource: run.TriggerSource, PRURL: run.PRURL, TargetSHA: run.TargetSHA, Status: domain.ReviewRunRunning, CreatedAt: e.clock()}
			// One Chat turn covers the member's complete PR queue.
			if len(tasks) > 0 {
				report.BatchID = tasks[0].BatchID
			}
			tasks = append(tasks, report)
		}
		spec := reviewLaunchSpec(worker, member.Harness, member.AgentConfig, tasks[0], reviewQueue(tasks), "", row.ReviewerLaunchID)
		spec.ReviewerSlot, spec.ReportOnly, spec.InterfaceMode = row.Slot, true, row.InterfaceMode
		spec.PrimaryDraft = index == 0
		spec.ReviewBrief = mainSpec.ReviewBrief
		rows, reports, specs = append(rows, row), append(reports, tasks...), append(specs, spec)
	}
	ids := make([]string, len(runs))
	for i := range runs {
		ids[i] = runs[i].ID
	}
	previousRows, err := e.store.ListReviewsBySession(ctx, worker.ID)
	if err != nil {
		return TriggerResult{}, err
	}
	for _, previous := range previousRows {
		if previous.Slot == "" || previous.IsArchived {
			continue
		}
		if previous.ReviewerHandleID != "" {
			if err := e.launcher.Destroy(ctx, previous.ReviewerHandleID); err != nil {
				return TriggerResult{}, err
			}
		}
		previous.IsArchived, previous.ReviewerHandleID = true, ""
		if err := e.store.UpsertReview(ctx, previous); err != nil {
			return TriggerResult{}, err
		}
	}
	encodedSnapshot, err := json.Marshal(snapshot)
	if err != nil {
		return TriggerResult{}, err
	}
	if err := store.CreateReviewPanel(ctx, ids, string(encodedSnapshot), rows, reports); err != nil {
		return TriggerResult{}, err
	}
	// Spawns may block on harness startup; dispatch every member independently.
	var launches sync.WaitGroup
	launchErrors := make([]error, len(specs))
	for i, spec := range specs {
		launches.Go(func() { launchErrors[i] = e.launchPanelReviewer(ctx, worker, &rows[i], spec) })
	}
	launches.Wait()
	main = rows[0]
	// All reports were persisted before dispatch. Cancellation during
	// readiness must not leave a failed member running behind a terminal parent.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	var writeErrors []error
	for i, launchErr := range launchErrors {
		if launchErr == nil {
			continue
		}
		for _, run := range reports {
			if run.ReviewID != rows[i].ID {
				continue
			}
			if _, err := e.store.UpdateReviewRunResult(cleanup, run.ID, domain.ReviewRunFailed, domain.VerdictNone, launchErr.Error(), "", false); err != nil {
				writeErrors = append(writeErrors, fmt.Errorf("record launch failure for report %s: %w", run.ID, err))
			}
		}
	}
	cancel()
	if err := errors.Join(writeErrors...); err != nil {
		return TriggerResult{}, err
	}
	all, err := e.store.ListReviewRunsBySession(ctx, worker.ID)
	if err != nil {
		return TriggerResult{}, err
	}
	prs, err := e.reviewPRs(ctx, worker.ID)
	if err != nil {
		return TriggerResult{}, err
	}
	return TriggerResult{Run: runs[0], Created: true, CreatedRuns: append(runs, reports...), Runs: all, Reviews: Plan(prs, all), ReviewerSurface: reviewerSurface(main), ReviewerHandleID: legacyReviewerHandle(main)}, nil
}

func (e *Engine) launchPanelReviewer(ctx context.Context, worker domain.SessionRecord, row *domain.Review, spec LaunchSpec) error {
	if err := worker.TaskType.Require(worker.TaskType.Eligibility().ImplementationReview || worker.TaskType.Eligibility().RequestedPRReview); err != nil {
		return err
	}
	release, err := e.beginHarnessUse(row.Harness)
	if err != nil {
		return err
	}
	defer release()
	if err := e.launcher.Preflight(ctx, row.Harness, worker.Metadata.WorkspacePath, row.InterfaceMode); err != nil {
		return err
	}
	spec.ProjectEnv, err = e.projectEnv(ctx, worker.ProjectID)
	if err != nil {
		return err
	}
	// Persist the deterministic handle before spawning so startup can reconcile
	// an interrupted dispatch without treating a missing process as success.
	row.ReviewerHandleID = reviewerSpecHandleID(spec)
	if row.InterfaceMode == domain.ReviewerInterfaceChat {
		row.ReviewerHandleID = reviewerChatHandlePrefix + row.ID
	}
	row.ReviewerActivityState = domain.ActivityActive
	row.ReviewerLaunchID = spec.LaunchID
	if err := e.store.UpsertReview(ctx, *row); err != nil {
		return err
	}
	launch, err := e.guardedSpawn(ctx, spec)
	if err != nil {
		if launch.HandleID != "" {
			err = errors.Join(err, e.recordFailedLaunch(ctx, worker.ID, row.ID, launch, nil))
		}
		return err
	}
	row.ReviewerHandleID, row.AgentSessionID = launch.HandleID, launch.AgentSessionID
	if launch.LaunchID != "" {
		row.ReviewerLaunchID = launch.LaunchID
	}
	row.UpdatedAt = e.clock()
	return e.store.UpsertReview(ctx, *row)
}

// ReconcileReviewPanels is called after submissions and by the daemon sweep.
// The worker lock and durable claim prevent duplicate dispatch. Incomplete or
// ambiguous crash outcomes fail closed, using the normal explicit rerun path.
func (e *Engine) ReconcileReviewPanels(ctx context.Context) error {
	store, ok := e.store.(panelStore)
	if !ok {
		return nil
	}
	if err := e.waitForChatRecovery(ctx); err != nil {
		return err
	}
	pending, err := store.ListActiveReviewPanels(ctx)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var panelErrors []error
	for _, root := range pending {
		if seen[root.BatchID] {
			continue
		}
		seen[root.BatchID] = true
		unlock := e.lockWorker(root.SessionID)
		err := e.advanceReviewPanel(ctx, store, root)
		unlock()
		if err != nil {
			panelErrors = append(panelErrors, fmt.Errorf("advance review panel %s: %w", root.ID, err))
		}
	}
	return errors.Join(append(panelErrors, e.reapFinishedChatReviewers(ctx))...)
}

func (e *Engine) advanceReviewPanel(ctx context.Context, store panelStore, root domain.ReviewRun) error {
	current, found, err := e.store.GetReviewRun(ctx, root.ID)
	if err != nil || !found {
		return err
	}
	var snapshot panelSnapshot
	if err := json.Unmarshal([]byte(current.PanelSnapshot), &snapshot); err != nil {
		return err
	}
	worker, found, err := e.sessions.GetSession(ctx, root.SessionID)
	if err != nil || !found || (!worker.TaskType.Eligibility().ImplementationReview && !worker.TaskType.Eligibility().RequestedPRReview) {
		return err
	}
	runs, err := e.store.ListReviewRunsBySession(ctx, root.SessionID)
	if err != nil {
		return err
	}
	rows, err := e.store.ListReviewsBySession(ctx, root.SessionID)
	if err != nil {
		return err
	}
	if current.TriggerSource == domain.ReviewTriggerAuto && !strings.HasPrefix(current.BatchID, WorkflowBatchID("")) {
		if snapshot.Main.RunID == "" || current.BatchID == "" || snapshot.Main.BatchID != current.BatchID || snapshot.Main.WorkerID != current.SessionID {
			return ErrInvalid
		}
		// No pre-upgrade automatic report can be submitted or synthesized.
		// Settle every pending member, even if a prior sweep already failed
		// the parent. Reports use separate batches and share the first parent.
		for i, run := range runs {
			member := run.ParentRunID == snapshot.Main.RunID
			main := run.ParentRunID == "" && run.BatchID == current.BatchID
			if (!member && !main) || run.Status != domain.ReviewRunRunning {
				continue
			}
			if _, err := e.store.UpdateReviewRunResult(ctx, run.ID, domain.ReviewRunFailed, domain.VerdictNone, "Review interrupted by upgrade. Check published results before requesting a fresh review.", "", run.AutoInjectReview); err != nil {
				return err
			}
			runs[i].Status = domain.ReviewRunFailed
		}
		return e.retirePanelMembers(ctx, snapshot.Main.RunID, rows, runs)
	}
	if current.Status != domain.ReviewRunRunning {
		if err := e.retirePanelMembers(ctx, snapshot.Main.RunID, rows, runs); err != nil {
			return err
		}
		return nil
	}
	if current.PanelDispatched {
		for i := range rows {
			if rows[i].ID != current.ReviewID {
				continue
			}
			if rows[i].ReviewerHandleID == "" {
				for _, run := range runs {
					if run.BatchID == current.BatchID && run.ParentRunID == "" {
						if _, err := e.store.UpdateReviewRunResult(ctx, run.ID, domain.ReviewRunFailed, domain.VerdictNone, "main reviewer dispatch interrupted before launch; rerun the review panel", "", run.AutoInjectReview); err != nil {
							return err
						}
					}
				}
				return nil
			}
			if snapshot.Parallel && !snapshot.SynthesisSent {
				dispatched := false
				if rows[i].InterfaceMode == domain.ReviewerInterfaceChat {
					var err error
					dispatched, err = store.ReviewPanelDispatchExists(ctx, rows[i].ID, BatchMessageID(snapshot.Main.BatchID))
					if err != nil {
						return err
					}
				}
				if !dispatched {
					for _, run := range runs {
						if run.BatchID == current.BatchID && run.ParentRunID == "" {
							if _, err := e.store.UpdateReviewRunResult(ctx, run.ID, domain.ReviewRunFailed, domain.VerdictNone, "primary synthesis dispatch interrupted; rerun the review panel", "", run.AutoInjectReview); err != nil {
								return err
							}
						}
					}
					return nil
				}
			}
			_, err := e.reconcileExitedReviewer(ctx, &rows[i], runs)
			return err
		}
		return fmt.Errorf("main review identity missing")
	}
	for i := range rows {
		if (rows[i].Slot != "" || snapshot.Parallel && rows[i].ID == current.ReviewID) && rows[i].ReviewerHandleID == "" {
			for _, run := range runs {
				if run.ReviewID == rows[i].ID && run.Status == domain.ReviewRunRunning {
					if _, err := e.store.UpdateReviewRunResult(ctx, run.ID, domain.ReviewRunFailed, domain.VerdictNone, "additional reviewer dispatch interrupted before launch", "", run.AutoInjectReview); err != nil {
						return err
					}
				}
			}
		}
		if rows[i].Slot != "" || snapshot.Parallel && rows[i].ID == current.ReviewID {
			if _, err := e.reconcileExitedReviewer(ctx, &rows[i], runs); err != nil {
				return err
			}
		}
	}
	runs, err = e.store.ListReviewRunsBySession(ctx, root.SessionID)
	if err != nil {
		return err
	}
	var reports []domain.ReviewRun
	var mainRuns []domain.ReviewRun
	failure := ""
	for _, run := range runs {
		if run.BatchID == root.BatchID && run.ParentRunID == "" {
			mainRuns = append(mainRuns, run)
		}
		if run.ParentRunID != snapshot.Main.RunID {
			continue
		}
		reports = append(reports, run)
		if run.Status == domain.ReviewRunRunning {
			continue
		}
		if run.Status != domain.ReviewRunComplete && !snapshot.SkippedReviewers[run.ReviewID] {
			failure = fmt.Sprintf("review panel cannot synthesize: report %s (%s, reviewer %s) is %s: %s. Inspect the reviewer transcript for submission errors, then have the task owner rerun the panel through the normal review control; internal drafts cannot record the final provider review", run.ID, run.Harness, run.ReviewID, run.Status, run.Body)
		}
	}
	if len(reports) != snapshot.ExpectedReports {
		failure = "review panel is missing supporting reports"
	}
	prs, err := e.reviewPRs(ctx, worker.ID)
	if err != nil {
		return err
	}
	for _, run := range mainRuns {
		valid := false
		for _, pr := range prs {
			if pr.URL == run.PRURL && pr.HeadSHA == run.TargetSHA && !pr.Merged && !pr.Closed {
				valid = true
			}
		}
		if !valid || run.Status != domain.ReviewRunRunning {
			failure = "review panel was superseded by PR or lifecycle changes"
		}
	}
	if worker.IsTerminated || worker.ExecutionBlocked() || worker.Metadata.WorkspacePath != snapshot.Main.WorkspacePath {
		failure = "review panel stopped with its worker"
	}
	if failure != "" {
		for _, run := range mainRuns {
			if _, err := e.store.UpdateReviewRunResult(ctx, run.ID, domain.ReviewRunFailed, domain.VerdictNone, failure, "", run.AutoInjectReview); err != nil {
				return err
			}
		}
		return nil
	}
	for _, report := range reports {
		if report.Status == domain.ReviewRunRunning && !snapshot.SkippedReviewers[report.ReviewID] {
			return nil
		}
	}
	claimed, err := store.ClaimReviewPanel(ctx, root.ID)
	if err != nil || !claimed {
		return err
	}

	main, found, err := e.store.GetReviewBySessionAndHarness(ctx, worker.ID, snapshot.Main.Harness)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("main reviewer missing")
	}
	snapshot.Main.SupportingReports = reports
	main.AgentConfig, main.InterfaceMode = snapshot.Main.AgentConfig, snapshot.Main.InterfaceMode
	var launchErr error
	if snapshot.Parallel {
		// Queue the synthesis in the original conversation, after its draft turn.
		// The draft uses its own batch; the final keeps the main run batch
		// as its durable, idempotent Chat dispatch identity.
		snapshot.Main.LaunchID = main.ReviewerLaunchID
		if main.InterfaceMode == domain.ReviewerInterfaceChat || e.launcher.Reusable(main.Harness) {
			launchErr = e.guardedNotify(ctx, main.ReviewerHandleID, snapshot.Main)
		} else {
			launchErr = e.launcher.Destroy(ctx, main.ReviewerHandleID)
			if launchErr == nil {
				snapshot.Main.LaunchID = e.newID()
				snapshot.Main.AgentSessionID = main.AgentSessionID
				launchErr = e.launchPanelReviewer(ctx, worker, &main, snapshot.Main)
			}
		}
	} else {
		launchErr = e.launchPanelReviewer(ctx, worker, &main, snapshot.Main)
	}
	if launchErr == nil && snapshot.Parallel {
		snapshot.SynthesisSent = true
		snapshot.Main.SupportingReports = nil
		encoded, err := json.Marshal(snapshot)
		if err != nil {
			return err
		}
		if err := store.RecordReviewPanelDispatch(ctx, current.BatchID, string(encoded)); err != nil {
			return err
		}
	}
	if err := launchErr; err != nil {
		for _, run := range mainRuns {
			if _, updateErr := e.store.UpdateReviewRunResult(ctx, run.ID, domain.ReviewRunFailed, domain.VerdictNone, err.Error(), "", run.AutoInjectReview); updateErr != nil {
				return fmt.Errorf("record main reviewer launch failure: %w", updateErr)
			}
		}
		return err
	}
	return nil
}

// AdditionalReviewersUseCodex lets the service retain the existing account
// operation gate for a Codex supporting reviewer selected independently of main.
func (e *Engine) AdditionalReviewersUseCodex(ctx context.Context, id domain.SessionID) (bool, error) {
	worker, found, err := e.sessions.GetSession(ctx, id)
	if err != nil || !found {
		return false, err
	}
	roster, err := e.additionalReviewers(ctx, worker)
	if err != nil {
		return false, err
	}
	for _, member := range roster {
		if member.Harness == domain.ReviewerCodex {
			return true, nil
		}
	}
	return false, nil
}

// retirePanelMembers releases supporting Chat runtimes after the attempt
// stops. Reports and native conversations remain available for inspection.
func (e *Engine) retirePanelMembers(ctx context.Context, parent string, rows []domain.Review, runs []domain.ReviewRun) error {
	members := map[string]bool{}
	for _, run := range runs {
		if run.ParentRunID != parent {
			continue
		}
		if run.Status == domain.ReviewRunRunning {
			return nil
		}
		members[run.ReviewID] = true
	}
	for _, row := range rows {
		if !members[row.ID] || row.Slot == "" || row.IsArchived {
			continue
		}
		if row.InterfaceMode != domain.ReviewerInterfaceChat {
			continue
		}
		// Idle retirement or a daemon restart can leave a saved conversation
		// without a handle. Confirm typed host shutdown before archival anyway.
		if !row.RuntimeReleased() {
			if err := e.launcher.Destroy(ctx, reviewerChatHandlePrefix+row.ID); err != nil {
				return err
			}
		}
		if err := e.releaseReviewer(ctx, row, true); err != nil {
			return err
		}
	}
	return nil
}
