package review

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// panelStore keeps the roster and dispatch intent durable without changing the
// existing single-reviewer path or requiring its consumers to implement panels.
type panelStore interface {
	CreateReviewPanel(context.Context, []string, string, []domain.Review, []domain.ReviewRun) error
	ClaimReviewPanel(context.Context, string) (bool, error)
	ListActiveReviewPanels(context.Context) ([]domain.ReviewRun, error)
	ReviewQueueSettings(context.Context, domain.SessionID) (domain.WorkQueueSettings, bool, error)
}

type panelSnapshot struct {
	Main            LaunchSpec
	ExpectedReports int
}

func (e *Engine) additionalReviewers(ctx context.Context, worker domain.SessionRecord) ([]domain.ReviewerConfig, error) {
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
	mainSpec := reviewLaunchSpec(worker, main.Harness, config, runs[0], reviewQueue(runs), 0, "", e.newID())
	mainSpec.InterfaceMode = mode
	snapshot, err := json.Marshal(panelSnapshot{Main: mainSpec, ExpectedReports: len(roster) * len(runs)})
	if err != nil {
		return TriggerResult{}, err
	}
	var rows []domain.Review
	var reports []domain.ReviewRun
	var specs []LaunchSpec
	for _, member := range roster {
		row := domain.Review{ID: e.newID(), SessionID: worker.ID, ProjectID: worker.ProjectID, Harness: member.Harness, Slot: e.newID(), AgentConfig: member.AgentConfig, InterfaceMode: e.launcher.InterfaceMode(member.Harness), ReviewerLaunchID: e.newID(), ReviewerActivityState: domain.ActivityActive, CreatedAt: e.clock(), UpdatedAt: e.clock()}
		var tasks []domain.ReviewRun
		for _, run := range runs {
			report := domain.ReviewRun{ID: e.newID(), ReviewID: row.ID, SessionID: worker.ID, BatchID: e.newID(), ParentRunID: runs[0].ID, Harness: member.Harness, TriggerSource: run.TriggerSource, PRURL: run.PRURL, TargetSHA: run.TargetSHA, Status: domain.ReviewRunRunning, CreatedAt: e.clock()}
			// One Chat turn covers the member's complete PR queue.
			if len(tasks) > 0 {
				report.BatchID = tasks[0].BatchID
			}
			tasks = append(tasks, report)
		}
		spec := reviewLaunchSpec(worker, member.Harness, member.AgentConfig, tasks[0], reviewQueue(tasks), 0, "", row.ReviewerLaunchID)
		spec.ReviewerSlot, spec.ReportOnly, spec.InterfaceMode = row.Slot, true, row.InterfaceMode
		rows, reports, specs = append(rows, row), append(reports, tasks...), append(specs, spec)
	}
	ids := make([]string, len(runs))
	for i := range runs {
		ids[i] = runs[i].ID
	}
	if err := store.CreateReviewPanel(ctx, ids, string(snapshot), rows, reports); err != nil {
		return TriggerResult{}, err
	}
	for i, spec := range specs {
		launchErr := e.launchPanelReviewer(ctx, worker, &rows[i], spec)
		if launchErr != nil {
			// Preserve each failed member as a terminal fact. Other members finish
			// normally; the barrier will fail rather than silently omit this report.
			for _, run := range reports {
				if run.ReviewID == rows[i].ID {
					if _, err := e.store.UpdateReviewRunResult(ctx, run.ID, domain.ReviewRunFailed, domain.VerdictNone, launchErr.Error(), "", false); err != nil {
						return TriggerResult{}, fmt.Errorf("record additional reviewer launch failure: %w", err)
					}
				}
			}
		}
	}
	all, err := e.store.ListReviewRunsBySession(ctx, worker.ID)
	if err != nil {
		return TriggerResult{}, err
	}
	prs, err := e.prs.ListPRsBySession(ctx, worker.ID)
	if err != nil {
		return TriggerResult{}, err
	}
	return TriggerResult{Run: runs[0], Created: true, CreatedRuns: append(runs, reports...), Runs: all, Reviews: Plan(prs, all), ReviewerSurface: reviewerSurface(main)}, nil
}

func (e *Engine) launchPanelReviewer(ctx context.Context, worker domain.SessionRecord, row *domain.Review, spec LaunchSpec) error {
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
	launch, err := e.launcher.Spawn(ctx, spec)
	if err != nil {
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
	for _, root := range pending {
		if seen[root.BatchID] {
			continue
		}
		seen[root.BatchID] = true
		unlock := e.lockWorker(root.SessionID)
		err := e.advanceReviewPanel(ctx, store, root)
		unlock()
		if err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) advanceReviewPanel(ctx context.Context, store panelStore, root domain.ReviewRun) error {
	current, found, err := e.store.GetReviewRun(ctx, root.ID)
	if err != nil || !found {
		return err
	}
	var snapshot panelSnapshot
	if err := json.Unmarshal([]byte(root.PanelSnapshot), &snapshot); err != nil {
		return err
	}
	worker, found, err := e.sessions.GetSession(ctx, root.SessionID)
	if err != nil || !found {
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
	if current.Status != domain.ReviewRunRunning || current.PanelDispatched {
		if err := e.retirePanelMembers(ctx, snapshot.Main.RunID, rows, runs); err != nil {
			return err
		}
		if current.Status != domain.ReviewRunRunning {
			return nil
		}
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
			_, err := e.reconcileExitedReviewer(ctx, &rows[i], runs)
			return err
		}
		return fmt.Errorf("main review identity missing")
	}
	for i := range rows {
		if rows[i].Slot != "" && rows[i].ReviewerHandleID == "" {
			for _, run := range runs {
				if run.ReviewID == rows[i].ID && run.Status == domain.ReviewRunRunning {
					if _, err := e.store.UpdateReviewRunResult(ctx, run.ID, domain.ReviewRunFailed, domain.VerdictNone, "additional reviewer dispatch interrupted before launch", "", false); err != nil {
						return err
					}
				}
			}
		}
		if rows[i].Slot != "" {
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
			return nil
		}
		if run.Status != domain.ReviewRunComplete {
			failure = "additional reviewer failed or was cancelled; rerun the review panel"
		}
	}
	if len(reports) != snapshot.ExpectedReports {
		failure = "review panel is missing supporting reports"
	}
	prs, err := e.prs.ListPRsBySession(ctx, worker.ID)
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
	if err := e.launchPanelReviewer(ctx, worker, &main, snapshot.Main); err != nil {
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

// retirePanelMembers releases optional runtimes after synthesis has started (or
// the attempt stopped). Reports and native conversations remain durable history.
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
		if row.ReviewerHandleID != "" {
			if err := e.launcher.Destroy(ctx, row.ReviewerHandleID); err != nil {
				return err
			}
		}
		row.IsArchived, row.ReviewerActivityState = true, domain.ActivityExited
		row.ReviewerHandleID = ""
		row.UpdatedAt = e.clock()
		if err := e.store.UpsertReview(ctx, row); err != nil {
			return err
		}
	}
	return nil
}
